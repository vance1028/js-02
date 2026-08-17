package app

import (
	"errors"
	"fmt"
	"sort"

	"dispatch.ejinabanner/internal/domain"
)

// ErrNotFound is returned when a referenced entity does not exist.
var ErrNotFound = errors.New("entity not found")

// ErrAlreadyDispatched is returned when a plan is dispatched twice with
// different idempotency keys.
var ErrAlreadyDispatched = errors.New("inspection plan already dispatched")

// InspectionService implements the nightly rotation roster, plan dispatch and
// per-cabin check-in workflow.
type InspectionService struct {
	svc *Service
}

// RegisterCabin creates a battery cabin.
func (s *InspectionService) RegisterCabin(number int, name string, baselineVoltage float64) (domain.BatteryCabin, error) {
	if number <= 0 {
		return domain.BatteryCabin{}, errors.New("cabin number must be positive")
	}
	if baselineVoltage <= 0 {
		return domain.BatteryCabin{}, errors.New("baseline voltage must be positive")
	}
	if _, ok := s.svc.Store.GetCabinByNumber(number); ok {
		return domain.BatteryCabin{}, fmt.Errorf("cabin number %d already registered", number)
	}
	c := domain.NewBatteryCabin(number, name, baselineVoltage, s.svc.Clock.Now())
	if s.svc.Cfg.CabinMaxTemp > 0 {
		c.MaxTemperature = s.svc.Cfg.CabinMaxTemp
	}
	if s.svc.Cfg.VoltageDevPct > 0 {
		c.VoltageDevPct = s.svc.Cfg.VoltageDevPct
	}
	s.svc.Store.PutCabin(c)
	return c, nil
}

// CreateNightlyPlan builds a rotation roster for the given night across all
// registered cabins, ordered by cabin number and rotated by the night index.
func (s *InspectionService) CreateNightlyPlan(night int) (domain.InspectionPlan, error) {
	cabins := s.svc.Store.ListCabins()
	if len(cabins) == 0 {
		return domain.InspectionPlan{}, errors.New("no cabins registered")
	}
	sort.Slice(cabins, func(i, j int) bool { return cabins[i].Number < cabins[j].Number })
	ids := make([]string, len(cabins))
	for i, c := range cabins {
		ids[i] = c.ID
	}
	plan := domain.InspectionPlan{
		ID:         domain.NewID("plan"),
		Night:      night,
		CabinOrder: domain.RotateCabinOrder(ids, night),
		Status:     domain.InspectionDraft,
		IssuedAt:   s.svc.Clock.Now(),
	}
	s.svc.Store.PutPlan(plan)
	return plan, nil
}

// DispatchPlan activates a plan and emits a dispatch message to the inspection
// teams. It is idempotent: re-dispatching with the same key is a no-op, and a
// different key on an already-dispatched plan is rejected.
func (s *InspectionService) DispatchPlan(planID, key string) (domain.DispatchMessage, error) {
	if key == "" {
		return domain.DispatchMessage{}, errors.New("dispatch idempotency key is required")
	}
	plan, ok := s.svc.Store.GetPlan(planID)
	if !ok {
		return domain.DispatchMessage{}, fmt.Errorf("%w: plan %s", ErrNotFound, planID)
	}
	if plan.DispatchKey == key {
		if msg, ok := s.svc.findDispatch(domain.DispatchInspectionPlan, planID, key); ok {
			return msg, nil
		}
	}
	if plan.Status == domain.InspectionDispatched && plan.DispatchKey != key {
		return domain.DispatchMessage{}, ErrAlreadyDispatched
	}
	now := s.svc.Clock.Now()
	plan.Status = domain.InspectionDispatched
	plan.DispatchKey = key
	plan.DispatchedAt = &now
	s.svc.Store.PutPlan(plan)

	msg := s.svc.recordDispatch(domain.DispatchInspectionPlan, planID, key, fmt.Sprintf("night %d inspection rotation dispatched", plan.Night))
	s.svc.notify(domain.NotifyDispatch, msg.ID, "inspection plan dispatched", "inspection_teams")
	return msg, nil
}

// CheckIn records an electrician's per-cabin scan. When a threshold breach is
// detected it spawns a work order. The operation is idempotent by recordID: a
// replayed check-in returns the already-stored record without duplicating the
// work order. On communication failure the record is cached for automatic
// retry.
func (s *InspectionService) CheckIn(planID, cabinID, electricianID, recordID string, r domain.Reading) (domain.InspectionRecord, error) {
	plan, ok := s.svc.Store.GetPlan(planID)
	if !ok {
		return domain.InspectionRecord{}, fmt.Errorf("%w: plan %s", ErrNotFound, planID)
	}
	if plan.Status != domain.InspectionDispatched && plan.Status != domain.InspectionActive {
		return domain.InspectionRecord{}, fmt.Errorf("plan %s is not dispatched (status %s)", planID, plan.Status)
	}
	cabin, ok := s.svc.Store.GetCabin(cabinID)
	if !ok {
		return domain.InspectionRecord{}, fmt.Errorf("%w: cabin %s", ErrNotFound, cabinID)
	}
	if recordID == "" {
		recordID = domain.NewID("rec")
	}
	// Idempotency: if this record was already committed (or is pending retry),
	// return the existing copy without creating a duplicate work order.
	if existing, ok := s.svc.Store.GetRecord(recordID); ok {
		return existing, nil
	}
	if pc, ok := s.svc.Store.GetPendingCommit(recordID); ok {
		return pc.Record, nil
	}

	now := s.svc.Clock.Now()
	r.CabinID = cabinID
	r.CapturedAt = now
	rec := domain.InspectionRecord{
		ID:            recordID,
		PlanID:        planID,
		CabinID:       cabinID,
		ElectricianID: electricianID,
		Reading:       r,
		Status:        domain.InspectionActive,
		SubmittedAt:   now,
	}
	var wo *domain.WorkOrder
	if breach, bad := cabin.IsAbnormal(r); bad {
		rec.Breach = &breach
		created, err := s.svc.WorkOrder.createForBreach(cabin, breach, recordID)
		if err != nil {
			return domain.InspectionRecord{}, err
		}
		rec.WorkOrderID = created.ID
		rec.Status = domain.InspectionActive
		wo = &created
	} else {
		rec.Status = domain.InspectionCompleted
	}

	if err := s.svc.Store.CommitInspection(rec, wo); err != nil {
		// Communication failed: the record is now cached for automatic retry.
		// Surface the failure so the caller knows the upload is pending.
		rec.Status = domain.InspectionPendingRetry
		s.svc.Log.Warn("inspection upload cached for retry", "record", rec.ID, "err", err)
		return rec, err
	}
	if rec.Breach != nil {
		s.svc.Log.Info("inspection breach raised work order", "record", rec.ID, "work_order", rec.WorkOrderID, "breach", rec.Breach.Kind)
	}
	return rec, nil
}

// ListRecords returns the inspection records filed under a plan.
func (s *InspectionService) ListRecords(planID string) []domain.InspectionRecord {
	return s.svc.Store.ListRecordsByPlan(planID)
}
