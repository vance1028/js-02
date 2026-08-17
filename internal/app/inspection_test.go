package app

import (
	"errors"
	"testing"

	"dispatch.ejinabanner/internal/domain"
)

func TestInspectionNightlyRotation(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedCabins(t, svc.Inspection.svc, 4)

	plan0, err := svc.Inspection.CreateNightlyPlan(0)
	if err != nil {
		t.Fatal(err)
	}
	plan1, err := svc.Inspection.CreateNightlyPlan(1)
	if err != nil {
		t.Fatal(err)
	}
	if plan0.CabinOrder[0] == plan1.CabinOrder[0] {
		t.Fatal("nightly rotation should shift the starting cabin")
	}
	// A full rotation cycle returns to the original starting cabin.
	plan4, err := svc.Inspection.CreateNightlyPlan(4)
	if err != nil {
		t.Fatal(err)
	}
	if plan4.CabinOrder[0] != plan0.CabinOrder[0] {
		t.Fatalf("4-night cycle should return to start: %v vs %v", plan4.CabinOrder, plan0.CabinOrder)
	}
}

func TestInspectionCheckInNormal(t *testing.T) {
	svc, _, _ := newTestService(t)
	cabins := seedCabins(t, svc.Inspection.svc, 1)
	cabin := cabins[0]

	plan, err := svc.Inspection.CreateNightlyPlan(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Inspection.DispatchPlan(plan.ID, "key-1"); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	reading := domain.Reading{TemperatureC: 30.0, CellVoltage: 3.200, InternalResistance: 1.2}
	rec, err := svc.Inspection.CheckIn(plan.ID, cabin.ID, "elec-1", "rec-1", reading)
	if err != nil {
		t.Fatalf("checkin: %v", err)
	}
	if rec.Status != domain.InspectionCompleted {
		t.Fatalf("status = %s, want completed", rec.Status)
	}
	if rec.Breach != nil {
		t.Fatal("normal reading should not raise a breach")
	}
	if rec.WorkOrderID != "" {
		t.Fatal("normal reading should not spawn a work order")
	}
}

func TestInspectionCheckInAbnormalCreatesWorkOrder(t *testing.T) {
	svc, _, _ := newTestService(t)
	cabins := seedCabins(t, svc.Inspection.svc, 1)
	cabin := cabins[0]

	plan, err := svc.Inspection.CreateNightlyPlan(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Inspection.DispatchPlan(plan.ID, "key-1"); err != nil {
		t.Fatal(err)
	}
	// Temperature breach => critical work order.
	reading := domain.Reading{TemperatureC: 50.0, CellVoltage: 3.200, InternalResistance: 1.5}
	rec, err := svc.Inspection.CheckIn(plan.ID, cabin.ID, "elec-1", "rec-1", reading)
	if err != nil {
		t.Fatalf("checkin: %v", err)
	}
	if rec.Breach == nil || rec.Breach.Kind != domain.BreachTemperature {
		t.Fatalf("expected temperature breach, got %v", rec.Breach)
	}
	if rec.WorkOrderID == "" {
		t.Fatal("abnormal reading should spawn a work order")
	}
	wo, ok := svc.WorkOrder.Get(rec.WorkOrderID)
	if !ok {
		t.Fatal("spawned work order not found")
	}
	if wo.Urgency != domain.UrgencyCritical {
		t.Fatalf("temperature breach urgency = %s, want critical", wo.Urgency)
	}
	if wo.Status != domain.WOOpen {
		t.Fatalf("work order status = %s, want open", wo.Status)
	}

	// Voltage breach => high urgency.
	reading2 := domain.Reading{TemperatureC: 30.0, CellVoltage: 3.300, InternalResistance: 1.5}
	rec2, err := svc.Inspection.CheckIn(plan.ID, cabin.ID, "elec-1", "rec-2", reading2)
	if err != nil {
		t.Fatalf("checkin2: %v", err)
	}
	wo2, ok := svc.WorkOrder.Get(rec2.WorkOrderID)
	if !ok || wo2.Urgency != domain.UrgencyHigh {
		t.Fatalf("voltage breach should spawn high-urgency work order, got ok=%v urgency=%s", ok, wo2.Urgency)
	}
}

func TestInspectionDispatchIdempotent(t *testing.T) {
	svc, _, _ := newTestService(t)
	seedCabins(t, svc.Inspection.svc, 2)
	plan, err := svc.Inspection.CreateNightlyPlan(0)
	if err != nil {
		t.Fatal(err)
	}
	msg1, err := svc.Inspection.DispatchPlan(plan.ID, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	msg2, err := svc.Inspection.DispatchPlan(plan.ID, "key-1")
	if err != nil {
		t.Fatalf("idempotent re-dispatch should not error: %v", err)
	}
	if msg1.ID != msg2.ID {
		t.Fatal("re-dispatch with same key should return the same message")
	}
	if _, err := svc.Inspection.DispatchPlan(plan.ID, "key-2"); !errors.Is(err, ErrAlreadyDispatched) {
		t.Fatalf("dispatch with a different key should be rejected, got %v", err)
	}
}
