package domain

import (
	"errors"
	"testing"
	"time"
)

func newTestWorkOrder(now time.Time) WorkOrder {
	return WorkOrder{
		ID:          "wo_1",
		CabinID:     "cabin_1",
		Trigger:     "manual",
		Urgency:     UrgencyHigh,
		Status:      WOOpen,
		SLADeadline: now.Add(2 * time.Hour),
		CreatedAt:   now,
		UpdatedAt:   now,
		AppliedKeys: map[string]bool{},
	}
}

func TestWorkOrderTransitionHappyPath(t *testing.T) {
	now := time.Now()
	wo := newTestWorkOrder(now)
	steps := []WorkOrderStatus{WOAssigned, WOInProgress, WOResolved, WOClosed}
	for _, want := range steps {
		if err := wo.Transition(want, now); err != nil {
			t.Fatalf("transition to %s: %v", want, err)
		}
		if wo.Status != want {
			t.Fatalf("status = %s, want %s", wo.Status, want)
		}
	}
	if wo.ClosedAt == nil {
		t.Fatal("expected ClosedAt to be set after closing")
	}
}

func TestWorkOrderTransitionInvalidRejected(t *testing.T) {
	now := time.Now()
	wo := newTestWorkOrder(now)
	// open -> in_progress is not a legal single step.
	err := wo.Transition(WOInProgress, now)
	if err == nil {
		t.Fatal("expected error transitioning open -> in_progress")
	}
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition, got %v", err)
	}
	if wo.Status != WOOpen {
		t.Fatalf("status should remain open, got %s", wo.Status)
	}
}

func TestWorkOrderTransitionIdempotent(t *testing.T) {
	now := time.Now()
	wo := newTestWorkOrder(now)
	if err := wo.Transition(WOAssigned, now); err != nil {
		t.Fatal(err)
	}
	// Re-asserting the current status is a no-op success: duplicate command
	// re-delivery has no extra effect.
	if err := wo.Transition(WOAssigned, now); err != nil {
		t.Fatalf("idempotent re-transition failed: %v", err)
	}
	if wo.Status != WOAssigned {
		t.Fatalf("status = %s, want assigned", wo.Status)
	}
}

func TestWorkOrderEscalate(t *testing.T) {
	now := time.Now()
	wo := newTestWorkOrder(now)
	if err := wo.Transition(WOAssigned, now); err != nil {
		t.Fatal(err)
	}
	if err := wo.Escalate(now); err != nil {
		t.Fatalf("escalate: %v", err)
	}
	if wo.Status != WOEscalated || !wo.Escalated || wo.EscalatedAt == nil {
		t.Fatalf("escalation state wrong: status=%s escalated=%v", wo.Status, wo.Escalated)
	}
	// Escalating again is idempotent.
	if err := wo.Escalate(now); err != nil {
		t.Fatalf("re-escalate: %v", err)
	}
	// From escalated we can re-assign.
	if err := wo.Transition(WOAssigned, now); err != nil {
		t.Fatalf("re-assign after escalate: %v", err)
	}
}

func TestWorkOrderSLABreached(t *testing.T) {
	now := time.Now()
	wo := newTestWorkOrder(now)
	wo.SLADeadline = now.Add(-1 * time.Minute)
	if !wo.SLABreached(now) {
		t.Fatal("expected SLA to be breached")
	}
	// A closed order is never considered breached.
	wo.Status = WOClosed
	if wo.SLABreached(now) {
		t.Fatal("closed order should not be SLA-breached")
	}
}

func TestWorkOrderApplyKey(t *testing.T) {
	wo := newTestWorkOrder(time.Now())
	if !wo.ApplyKey("k1") {
		t.Fatal("first application of key should succeed")
	}
	if wo.ApplyKey("k1") {
		t.Fatal("second application of same key should be a no-op")
	}
	if !wo.ApplyKey("k2") {
		t.Fatal("different key should succeed")
	}
}
