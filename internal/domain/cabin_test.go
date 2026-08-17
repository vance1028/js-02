package domain

import (
	"math"
	"testing"
	"time"
)

func testCabin() BatteryCabin {
	return BatteryCabin{
		ID:              "cabin_1",
		Number:          1,
		BaselineVoltage: 3.200,
		MaxTemperature:  45.0,
		VoltageDevPct:   0.005,
		CreatedAt:       time.Now(),
	}
}

func TestCabinTemperatureBreach(t *testing.T) {
	c := testCabin()
	r := Reading{CabinID: c.ID, TemperatureC: 46.0, CellVoltage: 3.200}
	b, ok := c.IsAbnormal(r)
	if !ok {
		t.Fatal("expected temperature breach")
	}
	if b.Kind != BreachTemperature {
		t.Fatalf("breach kind = %s, want temperature", b.Kind)
	}
	if UrgencyForBreach(b) != UrgencyCritical {
		t.Fatal("temperature breach should be critical urgency")
	}
}

func TestCabinVoltageBreach(t *testing.T) {
	c := testCabin()
	// 0.6% deviation from a 3.2V baseline => 3.2192V exceeds 0.5%.
	r := Reading{CabinID: c.ID, TemperatureC: 30.0, CellVoltage: 3.2192}
	b, ok := c.IsAbnormal(r)
	if !ok {
		t.Fatal("expected voltage breach")
	}
	if b.Kind != BreachVoltage {
		t.Fatalf("breach kind = %s, want voltage", b.Kind)
	}
	if UrgencyForBreach(b) != UrgencyHigh {
		t.Fatal("voltage breach should be high urgency")
	}
}

func TestCabinNormalReading(t *testing.T) {
	c := testCabin()
	// Exactly at the temperature threshold is NOT a breach (must be >).
	r := Reading{CabinID: c.ID, TemperatureC: 45.0, CellVoltage: 3.215}
	if _, ok := c.IsAbnormal(r); ok {
		t.Fatal("reading at thresholds should not be abnormal")
	}
}

func TestCabinVoltageBreachBoundary(t *testing.T) {
	c := testCabin()
	// deviation exactly equal to threshold (0.5%) is NOT a breach.
	dev := c.VoltageDevPct
	v := c.BaselineVoltage * (1 + dev)
	r := Reading{CabinID: c.ID, TemperatureC: 25.0, CellVoltage: v}
	if _, ok := c.IsAbnormal(r); ok {
		t.Fatalf("deviation equal to threshold should not breach; got %v", math.Abs(v-c.BaselineVoltage)/c.BaselineVoltage)
	}
	// just above the threshold is a breach.
	vAbove := c.BaselineVoltage * (1 + dev + 0.0001)
	r2 := Reading{CabinID: c.ID, TemperatureC: 25.0, CellVoltage: vAbove}
	if _, ok := c.IsAbnormal(r2); !ok {
		t.Fatal("deviation above threshold should breach")
	}
}

func TestRotateCabinOrder(t *testing.T) {
	ids := []string{"c1", "c2", "c3", "c4"}
	got := RotateCabinOrder(ids, 0)
	if len(got) != 4 || got[0] != "c1" {
		t.Fatalf("night 0 rotation wrong: %v", got)
	}
	got = RotateCabinOrder(ids, 1)
	if got[0] != "c2" || got[1] != "c3" || got[2] != "c4" || got[3] != "c1" {
		t.Fatalf("night 1 rotation wrong: %v", got)
	}
	got = RotateCabinOrder(ids, 5) // 5 % 4 == 1
	if got[0] != "c2" {
		t.Fatalf("night 5 rotation wrong: %v", got)
	}
	if len(RotateCabinOrder(nil, 3)) != 0 {
		t.Fatal("empty rotation should be empty")
	}
}
