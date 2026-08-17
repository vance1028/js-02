package task

import (
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"dispatch.ejinabanner/internal/app"
	"dispatch.ejinabanner/internal/domain"
	"dispatch.ejinabanner/internal/store"
)

func newTaskService(t *testing.T) (*app.Service, *domain.ManualClock, *store.Store) {
	t.Helper()
	st, err := store.New("")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	clk := domain.NewManualClock(time.Date(2026, 8, 16, 20, 0, 0, 0, time.UTC))
	cfg := app.Config{
		CabinMaxTemp:  domain.DefaultCabinMaxTemp,
		VoltageDevPct: domain.DefaultVoltageDeviation,
		SLAs: map[domain.Urgency]time.Duration{
			domain.UrgencyCritical: 1 * time.Minute,
			domain.UrgencyHigh:     5 * time.Minute,
			domain.UrgencyNormal:   30 * time.Minute,
		},
		RestockQty:      20,
		RestockLeadTime: 0,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := app.NewService(st, clk, cfg, log)
	return svc, clk, st
}

func seedCabin(t *testing.T, svc *app.Service) domain.BatteryCabin {
	t.Helper()
	c, err := svc.Inspection.RegisterCabin(1, "CAB-1", 3.200)
	if err != nil {
		t.Fatalf("register cabin: %v", err)
	}
	return c
}

func TestWorkerEscalation(t *testing.T) {
	svc, clk, st := newTaskService(t)
	cabin := seedCabin(t, svc)

	// Manually open a critical work order and assign it.
	wo, err := svc.WorkOrder.Create(cabin.ID, "manual-test", domain.UrgencyCritical, "create-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.WorkOrder.Assign(wo.ID, "crew-X", "assign-key"); err != nil {
		t.Fatal(err)
	}

	workers := NewWorkers(svc, nil, time.Second)
	// Before the SLA deadline nothing escalates.
	if n := workers.TickEscalation(); n != 0 {
		t.Fatalf("expected 0 escalations before deadline, got %d", n)
	}
	// Advance past the 1-minute critical SLA.
	clk.Advance(2 * time.Minute)
	if n := workers.TickEscalation(); n != 1 {
		t.Fatalf("expected 1 escalation, got %d", n)
	}
	got, _ := st.GetWorkOrder(wo.ID)
	if got.Status != domain.WOEscalated || !got.Escalated {
		t.Fatalf("work order should be escalated, got status=%s escalated=%v", got.Status, got.Escalated)
	}
	// The escalation must notify the duty supervisor and carbon-copy the grid
	// dispatch center.
	var audiences []string
	for _, n := range st.ListNotifications() {
		if n.Kind == domain.NotifyEscalation && n.SubjectID == wo.ID {
			audiences = append(audiences, n.Audience...)
		}
	}
	if !contains(audiences, "duty_supervisor") || !contains(audiences, "grid_dispatch_center") {
		t.Fatalf("escalation audiences missing required parties: %v", audiences)
	}
}

func TestWorkerRetryRecovery(t *testing.T) {
	svc, clk, st := newTaskService(t)
	cabin := seedCabin(t, svc)
	plan, err := svc.Inspection.CreateNightlyPlan(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Inspection.DispatchPlan(plan.ID, "disp-key"); err != nil {
		t.Fatal(err)
	}

	// Simulate a communication failure during the inspection upload.
	st.SetFaulty(true)
	reading := domain.Reading{TemperatureC: 50.0, CellVoltage: 3.200, InternalResistance: 1.5}
	rec, err := svc.Inspection.CheckIn(plan.ID, cabin.ID, "elec-1", "rec-1", reading)
	if !errors.Is(err, store.ErrCommsFailed) {
		t.Fatalf("expected ErrCommsFailed, got %v", err)
	}
	if rec.Status != domain.InspectionPendingRetry {
		t.Fatalf("record status = %s, want pending_retry", rec.Status)
	}
	// The record and its work order are cached locally but NOT yet persisted.
	if got := len(st.ListPendingCommits()); got != 1 {
		t.Fatalf("pending commits = %d, want 1", got)
	}
	if len(st.ListWorkOrders()) != 0 {
		t.Fatalf("work order should not be persisted while upload is pending, got %d", len(st.ListWorkOrders()))
	}
	if _, ok := st.GetRecord("rec-1"); ok {
		t.Fatal("record should not be persisted while upload is pending")
	}

	// Recover the channel; the retry worker retransmits the cached commit.
	st.SetFaulty(false)
	workers := NewWorkers(svc, nil, time.Second)
	clk.Advance(1 * time.Second)
	if n := workers.TickRetry(); n != 1 {
		t.Fatalf("expected 1 replayed record, got %d", n)
	}
	if got := len(st.ListPendingCommits()); got != 0 {
		t.Fatalf("pending commits = %d, want 0 after retry", got)
	}
	persisted, ok := st.GetRecord("rec-1")
	if !ok {
		t.Fatal("record should be persisted after retry")
	}
	if persisted.Breach == nil || persisted.WorkOrderID == "" {
		t.Fatalf("persisted record should carry breach + work order, got %+v", persisted)
	}
	wo, ok := st.GetWorkOrder(persisted.WorkOrderID)
	if !ok || wo.Urgency != domain.UrgencyCritical {
		t.Fatalf("spawned work order should be critical, got ok=%v urgency=%s", ok, wo.Urgency)
	}

	// A second retry tick is a no-op (idempotent).
	if n := workers.TickRetry(); n != 0 {
		t.Fatalf("second retry tick should replay nothing, got %d", n)
	}
	if len(st.ListWorkOrders()) != 1 {
		t.Fatalf("replay should not duplicate work orders, got %d", len(st.ListWorkOrders()))
	}
}

func TestWorkerRestockFulfillment(t *testing.T) {
	svc, clk, _ := newTaskService(t)
	if _, err := svc.Parts.RegisterPart("FUSE", "fuse", 4, 4); err != nil {
		t.Fatal(err)
	}
	req, triggered, err := svc.Parts.Request("FUSE", 2, "wo1", "crew-A")
	if err != nil || !triggered || req.Status != domain.SpareQueued {
		t.Fatalf("expected queued+restock, got status=%s triggered=%v err=%v", req.Status, triggered, err)
	}
	restocks := svc.Store.ListPendingRestocks()
	if len(restocks) != 1 {
		t.Fatalf("expected one pending restock, got %d", len(restocks))
	}

	workers := NewWorkers(svc, nil, time.Second)
	clk.Advance(1 * time.Second)
	if n := workers.TickRestock(); n != 1 {
		t.Fatalf("expected 1 restock received, got %d", n)
	}
	got, _ := svc.Parts.GetPart("FUSE")
	// 4 + 20 restock - 2 fulfilled = 22
	if got.Stock != 22 {
		t.Fatalf("stock = %d, want 22", got.Stock)
	}
	rq, _ := svc.Store.GetRequest(req.ID)
	if rq.Status != domain.SpareFulfilled {
		t.Fatalf("queued request should be fulfilled, got %s", rq.Status)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
