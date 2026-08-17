package app

import (
	"log/slog"
	"time"

	"dispatch.ejinabanner/internal/domain"
	"dispatch.ejinabanner/internal/store"
)

// Config holds tunable dispatch parameters.
type Config struct {
	CabinMaxTemp    float64
	VoltageDevPct   float64
	SLAs            map[domain.Urgency]time.Duration
	RestockQty      int
	RestockLeadTime time.Duration
}

// DefaultConfig returns production-ish defaults. SLA windows are short enough
// to exercise escalation in tests via a manual clock.
func DefaultConfig() Config {
	return Config{
		CabinMaxTemp:  domain.DefaultCabinMaxTemp,
		VoltageDevPct: domain.DefaultVoltageDeviation,
		SLAs: map[domain.Urgency]time.Duration{
			domain.UrgencyCritical: 30 * time.Minute,
			domain.UrgencyHigh:     2 * time.Hour,
			domain.UrgencyNormal:   8 * time.Hour,
		},
		RestockQty:      20,
		RestockLeadTime: 5 * time.Minute,
	}
}

// Service is the application root. It owns the shared store, clock and config,
// and wires the four sub-services that implement the dispatch workflow.
type Service struct {
	Store      *store.Store
	Clock      domain.Clock
	Cfg        Config
	Log        *slog.Logger
	Inspection *InspectionService
	WorkOrder  *WorkOrderService
	Parts      *PartsService
	Schedule   *ScheduleService
}

// NewService wires the dispatch service graph.
func NewService(st *store.Store, clk domain.Clock, cfg Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{Store: st, Clock: clk, Cfg: cfg, Log: log}
	s.Inspection = &InspectionService{svc: s}
	s.WorkOrder = &WorkOrderService{svc: s}
	s.Parts = &PartsService{svc: s}
	s.Schedule = &ScheduleService{svc: s}
	return s
}

// SLAFor returns the closure deadline duration for a given urgency.
func (s *Service) SLAFor(u domain.Urgency) time.Duration {
	if d, ok := s.Cfg.SLAs[u]; ok {
		return d
	}
	return 8 * time.Hour
}

// notify records an audit notification destined for the named audiences.
func (s *Service) notify(kind domain.NotificationKind, subjectID, detail string, audience ...string) {
	n := domain.Notification{
		ID:        domain.NewID("note"),
		Kind:      kind,
		SubjectID: subjectID,
		Audience:  audience,
		Detail:    detail,
		CreatedAt: s.Clock.Now(),
	}
	s.Store.PutNotification(n)
	s.Log.Info("notification sent", "kind", kind, "subject", subjectID, "audience", audience)
}
