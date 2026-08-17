package domain

import (
	"errors"
	"fmt"
	"time"
)

// Urgency ranks work-order priority. Lower numeric value means more urgent.
type Urgency int

const (
	UrgencyCritical Urgency = 1
	UrgencyHigh     Urgency = 2
	UrgencyNormal   Urgency = 3
)

func (u Urgency) String() string {
	switch u {
	case UrgencyCritical:
		return "critical"
	case UrgencyHigh:
		return "high"
	case UrgencyNormal:
		return "normal"
	default:
		return fmt.Sprintf("urgency(%d)", int(u))
	}
}

// WorkOrderStatus enumerates the work-order lifecycle states.
type WorkOrderStatus string

const (
	WOOpen       WorkOrderStatus = "open"
	WOAssigned   WorkOrderStatus = "assigned"
	WOInProgress WorkOrderStatus = "in_progress"
	WOResolved   WorkOrderStatus = "resolved"
	WOClosed     WorkOrderStatus = "closed"
	WOEscalated  WorkOrderStatus = "escalated"
)

// IsTerminal reports whether the status is a final, non-escalating state.
func (s WorkOrderStatus) IsTerminal() bool {
	return s == WOClosed
}

// WorkOrder models a repair ticket derived from an inspection breach or a
// manual dispatcher action. Its state machine guarantees transitions are only
// applied from a valid source state, which makes re-delivered (duplicate)
// commands idempotent: re-asserting the current target is a no-op success.
type WorkOrder struct {
	ID          string          `json:"id"`
	CabinID     string          `json:"cabin_id"`
	Trigger     string          `json:"trigger"`
	Urgency     Urgency         `json:"urgency"`
	Status      WorkOrderStatus `json:"status"`
	SLADeadline time.Time       `json:"sla_deadline"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	ClosedAt    *time.Time      `json:"closed_at,omitempty"`
	Escalated   bool            `json:"escalated"`
	EscalatedAt *time.Time      `json:"escalated_at,omitempty"`
	AssignedTo  string          `json:"assigned_to"`
	DispatchKey string          `json:"dispatch_key,omitempty"`
	Dispatched  bool            `json:"dispatched"`
	AppliedKeys map[string]bool `json:"applied_keys,omitempty"`
	Notes       []string        `json:"notes,omitempty"`
}

// allowedTransitions defines the legal single-step transitions. Escalation is
// permitted from any non-terminal, non-escalated state.
func allowedTransitions(from WorkOrderStatus) []WorkOrderStatus {
	switch from {
	case WOOpen:
		return []WorkOrderStatus{WOAssigned, WOEscalated}
	case WOAssigned:
		return []WorkOrderStatus{WOInProgress, WOEscalated}
	case WOInProgress:
		return []WorkOrderStatus{WOResolved, WOEscalated}
	case WOResolved:
		return []WorkOrderStatus{WOClosed}
	case WOEscalated:
		return []WorkOrderStatus{WOAssigned, WOInProgress, WOResolved}
	default:
		return nil
	}
}

// ErrInvalidTransition is returned when a transition is not permitted from the
// current state.
var ErrInvalidTransition = errors.New("invalid work-order transition")

// Transition moves the work order to the target status. It is idempotent:
// transitioning to the current status is a no-op success, so duplicate
// re-delivery of a command has no extra effect.
func (w *WorkOrder) Transition(to WorkOrderStatus, now time.Time) error {
	if w.Status == to {
		w.UpdatedAt = now
		return nil
	}
	for _, allowed := range allowedTransitions(w.Status) {
		if allowed == to {
			w.Status = to
			w.UpdatedAt = now
			if to == WOClosed {
				closed := now
				w.ClosedAt = &closed
			}
			return nil
		}
	}
	return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, w.Status, to)
}

// ApplyKey records an idempotency key as processed. If the key was already
// applied it returns false (caller should treat the operation as a no-op).
func (w *WorkOrder) ApplyKey(key string) bool {
	if key == "" {
		return true
	}
	if w.AppliedKeys == nil {
		w.AppliedKeys = map[string]bool{}
	}
	if w.AppliedKeys[key] {
		return false
	}
	w.AppliedKeys[key] = true
	return true
}

// Escalate marks the work order as escalated to the duty supervisor and grid
// dispatch center. It records the escalation time and transitions to the
// escalated state when applicable.
func (w *WorkOrder) Escalate(now time.Time) error {
	if w.Status == WOEscalated {
		w.UpdatedAt = now
		return nil
	}
	if w.Status.IsTerminal() {
		return fmt.Errorf("%w: cannot escalate terminal order %s", ErrInvalidTransition, w.Status)
	}
	at := now
	w.Escalated = true
	w.EscalatedAt = &at
	w.Status = WOEscalated
	w.UpdatedAt = now
	return nil
}

// Assign records the assignee and flips Dispatched. Re-assigning with the same
// dispatch key is idempotent.
func (w *WorkOrder) Assign(assignee, dispatchKey string, now time.Time) bool {
	if dispatchKey != "" && w.DispatchKey == dispatchKey && w.Dispatched {
		return false
	}
	w.AssignedTo = assignee
	w.DispatchKey = dispatchKey
	w.Dispatched = true
	w.UpdatedAt = now
	return true
}

// SLABreached reports whether the configured closure deadline has passed.
func (w *WorkOrder) SLABreached(now time.Time) bool {
	if w.Status.IsTerminal() {
		return false
	}
	return now.After(w.SLADeadline)
}

// AppendNote adds a timeline note.
func (w *WorkOrder) AppendNote(note string) {
	w.Notes = append(w.Notes, note)
}

// Clone returns a deep copy safe for handing to callers without aliasing the
// mutable slice/map fields.
func (w WorkOrder) Clone() WorkOrder {
	if w.AppliedKeys != nil {
		keys := make(map[string]bool, len(w.AppliedKeys))
		for k, v := range w.AppliedKeys {
			keys[k] = v
		}
		w.AppliedKeys = keys
	}
	if w.Notes != nil {
		notes := make([]string, len(w.Notes))
		copy(notes, w.Notes)
		w.Notes = notes
	}
	if w.ClosedAt != nil {
		c := *w.ClosedAt
		w.ClosedAt = &c
	}
	if w.EscalatedAt != nil {
		e := *w.EscalatedAt
		w.EscalatedAt = &e
	}
	return w
}
