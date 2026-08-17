package domain

import (
	"errors"
	"time"
)

// ErrInsufficientStock is returned when a part cannot be released.
var ErrInsufficientStock = errors.New("insufficient stock to release")

// ErrBelowSafetyFloor is returned when releasing would breach the safety floor.
var ErrBelowSafetyFloor = errors.New("stock at or below safety floor; release blocked and restock triggered")

// SparePart is a stocked spare component.
type SparePart struct {
	ID          string    `json:"id"`
	SKU         string    `json:"sku"`
	Name        string    `json:"name"`
	Stock       int       `json:"stock"`
	SafetyFloor int       `json:"safety_floor"`
	Reserved    int       `json:"reserved"`
	CreatedAt   time.Time `json:"created_at"`
}

// Available returns the units that can be drawn without double-counting
// reservations.
func (s SparePart) Available() int {
	return s.Stock - s.Reserved
}

// CanRelease reports whether deducting qty keeps stock at or above the safety
// floor. A zero-quantity release is always allowed.
func (s SparePart) CanRelease(qty int) bool {
	if qty <= 0 {
		return true
	}
	return s.Stock-qty >= s.SafetyFloor
}

// Release deducts qty from stock. The caller must have validated CanRelease.
func (s *SparePart) Release(qty int) {
	s.Stock -= qty
	if s.Stock < 0 {
		s.Stock = 0
	}
}

// BelowSafety reports whether the part is currently under its safety water level.
func (s SparePart) BelowSafety() bool {
	return s.Stock < s.SafetyFloor
}

// Clone returns a deep copy.
func (s SparePart) Clone() SparePart { return s }

// SpareRequestStatus tracks a part pick request through the FCFS queue.
type SpareRequestStatus string

const (
	SpareQueued    SpareRequestStatus = "queued"
	SpareFulfilled SpareRequestStatus = "fulfilled"
	SpareDenied    SpareRequestStatus = "denied"
	SpareReleased  SpareRequestStatus = "released"
)

// SpareRequest is a team's attempt to draw parts for a work order.
type SpareRequest struct {
	ID          string             `json:"id"`
	PartSKU     string             `json:"part_sku"`
	Quantity    int                `json:"quantity"`
	WorkOrderID string             `json:"work_order_id,omitempty"`
	Team        string             `json:"team"`
	Status      SpareRequestStatus `json:"status"`
	CreatedAt   time.Time          `json:"created_at"`
	FulfilledAt *time.Time         `json:"fulfilled_at,omitempty"`
}

// Clone returns a deep copy.
func (r SpareRequest) Clone() SpareRequest {
	if r.FulfilledAt != nil {
		t := *r.FulfilledAt
		r.FulfilledAt = &t
	}
	return r
}

// RestockStatus tracks a procurement order.
type RestockStatus string

const (
	RestockPending   RestockStatus = "pending"
	RestockReceived  RestockStatus = "received"
	RestockCancelled RestockStatus = "cancelled"
)

// RestockOrder is a replenishment order triggered when stock would breach the
// safety floor.
type RestockOrder struct {
	ID         string        `json:"id"`
	PartSKU    string        `json:"part_sku"`
	Quantity   int           `json:"quantity"`
	Status     RestockStatus `json:"status"`
	CreatedAt  time.Time     `json:"created_at"`
	ReceivedAt *time.Time    `json:"received_at,omitempty"`
}

// Clone returns a deep copy.
func (o RestockOrder) Clone() RestockOrder {
	if o.ReceivedAt != nil {
		t := *o.ReceivedAt
		o.ReceivedAt = &t
	}
	return o
}
