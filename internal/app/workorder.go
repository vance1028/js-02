package app

import (
	"errors"
	"fmt"
	"time"

	"dispatch.ejinabanner/internal/domain"
)

// WorkOrderService owns the work-order lifecycle: creation from breaches,
// state-machine transitions, dispatch (with resend) and SLA escalation.
type WorkOrderService struct {
	svc *Service
}

// createForBreach spawns a work order for an inspection breach. It is
// idempotent on the trigger (record) id: a replay returns the existing order.
func (s *WorkOrderService) createForBreach(cabin domain.BatteryCabin, breach domain.Breach, triggerRecordID string) (domain.WorkOrder, error) {
	for _, wo := range s.svc.Store.ListWorkOrders() {
		if wo.Trigger == triggerRecordID {
			return wo, nil
		}
	}
	now := s.svc.Clock.Now()
	urgency := domain.UrgencyForBreach(breach)
	wo := domain.WorkOrder{
		ID:          domain.NewID("wo"),
		CabinID:     cabin.ID,
		Trigger:     triggerRecordID,
		Urgency:     urgency,
		Status:      domain.WOOpen,
		SLADeadline: now.Add(s.svc.SLAFor(urgency)),
		CreatedAt:   now,
		UpdatedAt:   now,
		AppliedKeys: map[string]bool{},
		Notes:       []string{fmt.Sprintf("raised from %s breach: %s", breach.Kind, breach.Detail)},
	}
	// NOTE: the work order is not persisted here. The inspection check-in
	// commits the record and its spawned work order atomically (or caches both
	// for retry on communication failure).
	return wo, nil
}

// Create manually opens a work order. The idempotency key deduplicates
// re-submission of the same request.
func (s *WorkOrderService) Create(cabinID, trigger string, urgency domain.Urgency, key string) (domain.WorkOrder, error) {
	if key != "" {
		for _, wo := range s.svc.Store.ListWorkOrders() {
			if wo.AppliedKeys[key] {
				return wo, nil
			}
		}
	}
	if _, ok := s.svc.Store.GetCabin(cabinID); !ok {
		return domain.WorkOrder{}, fmt.Errorf("%w: cabin %s", ErrNotFound, cabinID)
	}
	now := s.svc.Clock.Now()
	wo := domain.WorkOrder{
		ID:          domain.NewID("wo"),
		CabinID:     cabinID,
		Trigger:     trigger,
		Urgency:     urgency,
		Status:      domain.WOOpen,
		SLADeadline: now.Add(s.svc.SLAFor(urgency)),
		CreatedAt:   now,
		UpdatedAt:   now,
		AppliedKeys: map[string]bool{},
	}
	if key != "" {
		wo.AppliedKeys[key] = true
	}
	s.svc.Store.PutWorkOrder(wo)
	return wo, nil
}

// Transition applies a state-machine transition. Re-asserting the current
// status is a no-op success (idempotent re-delivery).
func (s *WorkOrderService) Transition(woID string, to domain.WorkOrderStatus) (domain.WorkOrder, error) {
	wo, ok := s.svc.Store.GetWorkOrder(woID)
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("%w: work order %s", ErrNotFound, woID)
	}
	if err := wo.Transition(to, s.svc.Clock.Now()); err != nil {
		return domain.WorkOrder{}, err
	}
	s.svc.Store.PutWorkOrder(wo)
	return wo, nil
}

// Assign dispatches a work order to a maintainer and moves it to the assigned
// state. Dispatch is idempotent by key.
func (s *WorkOrderService) Assign(woID, assignee, key string) (domain.WorkOrder, domain.DispatchMessage, error) {
	wo, ok := s.svc.Store.GetWorkOrder(woID)
	if !ok {
		return domain.WorkOrder{}, domain.DispatchMessage{}, fmt.Errorf("%w: work order %s", ErrNotFound, woID)
	}
	now := s.svc.Clock.Now()
	changed := wo.Assign(assignee, key, now)
	if err := wo.Transition(domain.WOAssigned, now); err != nil {
		return domain.WorkOrder{}, domain.DispatchMessage{}, err
	}
	s.svc.Store.PutWorkOrder(wo)

	var msg domain.DispatchMessage
	if changed || key == "" {
		msg = s.svc.recordDispatch(domain.DispatchWorkOrder, woID, key, fmt.Sprintf("assign work order %s to %s", woID, assignee))
		s.svc.notify(domain.NotifyDispatch, msg.ID, "work order dispatched", "maintenance_crew")
	} else if existing, ok := s.svc.findDispatch(domain.DispatchWorkOrder, woID, key); ok {
		msg = existing
	}
	return wo, msg, nil
}

// ResendDispatch re-sends a lost work-order dispatch message. The downstream
// assign effect is idempotent, so a resend never duplicates work.
func (s *WorkOrderService) ResendDispatch(woID string) (domain.DispatchMessage, error) {
	wo, ok := s.svc.Store.GetWorkOrder(woID)
	if !ok {
		return domain.DispatchMessage{}, fmt.Errorf("%w: work order %s", ErrNotFound, woID)
	}
	// Find the most recent dispatch for this work order.
	var latest domain.DispatchMessage
	found := false
	for _, m := range s.svc.Store.ListDispatches() {
		if m.Kind == domain.DispatchWorkOrder && m.TargetID == woID {
			if !found || m.CreatedAt.After(latest.CreatedAt) {
				latest = m
				found = true
			}
		}
	}
	if !found {
		return domain.DispatchMessage{}, errors.New("no dispatch message to resend")
	}
	now := s.svc.Clock.Now()
	latest.SentCount++
	latest.Status = domain.DispatchSent
	latest.LastSentAt = &now
	s.svc.Store.PutDispatch(latest)
	// Re-assert the assigned state idempotently.
	if wo.AssignedTo != "" {
		_, _ = s.Transition(woID, domain.WOAssigned)
	}
	s.svc.notify(domain.NotifyDispatch, latest.ID, "work order dispatch re-sent", "maintenance_crew")
	return latest, nil
}

// EscalateOverdue scans open work orders past their SLA deadline and escalates
// them to the duty supervisor with a carbon-copy to the grid dispatch center.
// It returns the number of orders escalated.
func (s *WorkOrderService) EscalateOverdue() int {
	now := s.svc.Clock.Now()
	escalated := 0
	for _, wo := range s.svc.Store.ListOpenWorkOrders() {
		if !wo.SLABreached(now) {
			continue
		}
		if err := wo.Escalate(now); err != nil {
			continue
		}
		wo.AppendNote(fmt.Sprintf("escalated at %s; duty supervisor + grid dispatch center notified", now.Format(time.RFC3339)))
		s.svc.Store.PutWorkOrder(wo)
		s.svc.notify(domain.NotifyEscalation, wo.ID,
			fmt.Sprintf("work order %s breached SLA (urgency %s)", wo.ID, wo.Urgency),
			"duty_supervisor", "grid_dispatch_center")
		escalated++
	}
	return escalated
}

// Get returns a work order by id.
func (s *WorkOrderService) Get(woID string) (domain.WorkOrder, bool) {
	return s.svc.Store.GetWorkOrder(woID)
}

// List returns all work orders.
func (s *WorkOrderService) List() []domain.WorkOrder {
	return s.svc.Store.ListWorkOrders()
}
