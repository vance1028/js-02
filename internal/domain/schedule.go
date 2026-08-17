package domain

import (
	"errors"
	"time"
)

// WindowType distinguishes the two maintenance activities that share a single
// scheduling calendar and therefore must never overlap in time.
type WindowType string

const (
	WindowOutage     WindowType = "outage"     // 停电检修
	WindowBlackstart WindowType = "blackstart" // 黑启动演练
)

// WindowStatus tracks a maintenance window reservation.
type WindowStatus string

const (
	WindowQueued    WindowStatus = "queued" // later arrival, waiting for a slot
	WindowLocked    WindowStatus = "locked" // dispatcher holds the slot
	WindowActive    WindowStatus = "active" // maintenance in progress
	WindowCompleted WindowStatus = "completed"
	WindowCancelled WindowStatus = "cancelled"
)

// ErrWindowOverlap is returned when a requested window overlaps an already
// locked or active window.
var ErrWindowOverlap = errors.New("maintenance window overlaps an existing reservation")

// MaintenanceWindow is a reservation on the shared maintenance calendar.
type MaintenanceWindow struct {
	ID        string       `json:"id"`
	Type      WindowType   `json:"type"`
	Start     time.Time    `json:"start"`
	End       time.Time    `json:"end"`
	Owner     string       `json:"owner"`
	Status    WindowStatus `json:"status"`
	QueuePos  int          `json:"queue_pos"`
	CreatedAt time.Time    `json:"created_at"`
	LockedAt  *time.Time   `json:"locked_at,omitempty"`
}

// Overlaps reports whether two time ranges share any instant. Touching edges
// (one ends exactly when the other starts) are allowed, so this only reports a
// true overlap where the ranges share a non-zero duration.
func (w MaintenanceWindow) Overlaps(other MaintenanceWindow) bool {
	return w.End.After(other.Start) && other.End.After(w.Start)
}

// IsActiveReservation reports whether the window currently blocks the calendar.
func (w MaintenanceWindow) IsActiveReservation() bool {
	return w.Status == WindowLocked || w.Status == WindowActive
}

// Clone returns a deep copy.
func (w MaintenanceWindow) Clone() MaintenanceWindow {
	if w.LockedAt != nil {
		t := *w.LockedAt
		w.LockedAt = &t
	}
	return w
}
