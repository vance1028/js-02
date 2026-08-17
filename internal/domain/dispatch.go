package domain

import "time"

// DispatchKind identifies what a dispatch message carries.
type DispatchKind string

const (
	DispatchInspectionPlan DispatchKind = "inspection_plan"
	DispatchWorkOrder      DispatchKind = "work_order"
)

// DispatchStatus tracks delivery of a dispatcher message.
type DispatchStatus string

const (
	DispatchSent      DispatchStatus = "sent"
	DispatchDelivered DispatchStatus = "delivered"
	DispatchFailed    DispatchStatus = "failed"
)

// DispatchMessage is an outbound notification from the dispatch center. Lost
// messages can be re-sent by the dispatcher; the downstream effect is guarded
// by IdempotencyKey so a resend never duplicates work.
type DispatchMessage struct {
	ID             string         `json:"id"`
	Kind           DispatchKind   `json:"kind"`
	TargetID       string         `json:"target_id"`
	IdempotencyKey string         `json:"idempotency_key,omitempty"`
	Status         DispatchStatus `json:"status"`
	Payload        string         `json:"payload"`
	CreatedAt      time.Time      `json:"created_at"`
	SentCount      int            `json:"sent_count"`
	LastSentAt     *time.Time     `json:"last_sent_at,omitempty"`
}

// Clone returns a deep copy.
func (m DispatchMessage) Clone() DispatchMessage {
	if m.LastSentAt != nil {
		t := *m.LastSentAt
		m.LastSentAt = &t
	}
	return m
}

// NotificationKind classifies an outbound notification (escalation, restock,
// etc.) recorded for auditability.
type NotificationKind string

const (
	NotifyEscalation NotificationKind = "escalation"
	NotifyRestock    NotificationKind = "restock"
	NotifyDispatch   NotificationKind = "dispatch"
)

// Notification is an audit record that a side-effect reached an external party
// (duty supervisor, grid dispatch center, supplier).
type Notification struct {
	ID        string           `json:"id"`
	Kind      NotificationKind `json:"kind"`
	SubjectID string           `json:"subject_id"`
	Audience  []string         `json:"audience"`
	Detail    string           `json:"detail"`
	CreatedAt time.Time        `json:"created_at"`
}

// Clone returns a deep copy.
func (n Notification) Clone() Notification {
	if n.Audience != nil {
		a := make([]string, len(n.Audience))
		copy(a, n.Audience)
		n.Audience = a
	}
	return n
}
