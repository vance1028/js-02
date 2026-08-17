package domain

import (
	"fmt"
	"math"
	"time"
)

// DefaultCabinMaxTemp is the cabin temperature alert threshold in Celsius.
const DefaultCabinMaxTemp = 45.0

// DefaultVoltageDeviation is the per-cell voltage deviation fraction that
// triggers an alert (0.5% => 0.005).
const DefaultVoltageDeviation = 0.005

// BatteryCabin models a single energy-storage battery cabin under dispatch.
type BatteryCabin struct {
	ID              string    `json:"id"`
	Number          int       `json:"number"`
	Name            string    `json:"name"`
	BaselineVoltage float64   `json:"baseline_voltage"`
	MaxTemperature  float64   `json:"max_temperature"`
	VoltageDevPct   float64   `json:"voltage_dev_pct"`
	CreatedAt       time.Time `json:"created_at"`
}

// NewBatteryCabin constructs a cabin with sane alert thresholds.
func NewBatteryCabin(number int, name string, baselineVoltage float64, now time.Time) BatteryCabin {
	return BatteryCabin{
		ID:              NewID("cabin"),
		Number:          number,
		Name:            name,
		BaselineVoltage: baselineVoltage,
		MaxTemperature:  DefaultCabinMaxTemp,
		VoltageDevPct:   DefaultVoltageDeviation,
		CreatedAt:       now,
	}
}

// Reading captures the metrics an electrician records during a per-cabin scan.
type Reading struct {
	CabinID            string    `json:"cabin_id"`
	TemperatureC       float64   `json:"temperature_c"`
	CellVoltage        float64   `json:"cell_voltage"`
	InternalResistance float64   `json:"internal_resistance"`
	CapturedAt         time.Time `json:"captured_at"`
}

// BreachKind classifies a threshold breach.
type BreachKind string

const (
	BreachNone        BreachKind = ""
	BreachTemperature BreachKind = "temperature"
	BreachVoltage     BreachKind = "voltage"
)

// Breach describes a single threshold violation detected from a reading.
type Breach struct {
	Kind      BreachKind `json:"kind"`
	CabinID   string     `json:"cabin_id"`
	Detail    string     `json:"detail"`
	Value     float64    `json:"value"`
	Threshold float64    `json:"threshold"`
}

// IsAbnormal evaluates a reading against the cabin thresholds. When a breach
// is found it returns the breach and ok=true. A reading is abnormal when the
// cabin temperature exceeds MaxTemperature or the cell voltage deviates from
// the baseline by more than VoltageDevPct.
func (c BatteryCabin) IsAbnormal(r Reading) (Breach, bool) {
	if c.BaselineVoltage <= 0 {
		return Breach{}, false
	}
	if r.TemperatureC > c.MaxTemperature {
		return Breach{
			Kind:      BreachTemperature,
			CabinID:   c.ID,
			Detail:    fmt.Sprintf("cabin temperature %.2fC exceeds %.2fC", r.TemperatureC, c.MaxTemperature),
			Value:     r.TemperatureC,
			Threshold: c.MaxTemperature,
		}, true
	}
	deviation := math.Abs(r.CellVoltage-c.BaselineVoltage) / c.BaselineVoltage
	if deviation > c.VoltageDevPct {
		return Breach{
			Kind:      BreachVoltage,
			CabinID:   c.ID,
			Detail:    fmt.Sprintf("cell voltage %.4fV deviates %.4f%% from baseline %.4fV", r.CellVoltage, deviation*100, c.BaselineVoltage),
			Value:     r.CellVoltage,
			Threshold: c.BaselineVoltage,
		}, true
	}
	return Breach{}, false
}

// UrgencyForBreach maps a breach kind to a work-order urgency. Temperature
// breaches are critical because they indicate thermal runaway risk; voltage
// deviations are high urgency.
func UrgencyForBreach(b Breach) Urgency {
	switch b.Kind {
	case BreachTemperature:
		return UrgencyCritical
	case BreachVoltage:
		return UrgencyHigh
	default:
		return UrgencyNormal
	}
}

// Clone returns a copy. BatteryCabin has no mutable reference fields.
func (c BatteryCabin) Clone() BatteryCabin { return c }
