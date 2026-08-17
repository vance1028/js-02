package domain

import "time"

// InspectionStatus tracks a plan or per-cabin record through its lifecycle.
type InspectionStatus string

const (
	InspectionDraft        InspectionStatus = "draft"
	InspectionDispatched   InspectionStatus = "dispatched"
	InspectionActive       InspectionStatus = "active"
	InspectionCompleted    InspectionStatus = "completed"
	InspectionFailed       InspectionStatus = "failed"
	InspectionPendingRetry InspectionStatus = "pending_retry"
)

// InspectionPlan is the nightly per-cabin rotation roster. CabinOrder lists
// cabin IDs in the dispatch order for the night; the rotation offset shifts
// the starting cabin each night so coverage is balanced.
type InspectionPlan struct {
	ID           string           `json:"id"`
	Night        int              `json:"night"`
	CabinOrder   []string         `json:"cabin_order"`
	Status       InspectionStatus `json:"status"`
	IssuedAt     time.Time        `json:"issued_at"`
	DispatchedAt *time.Time       `json:"dispatched_at,omitempty"`
	DispatchKey  string           `json:"dispatch_key,omitempty"`
}

// RotateCabinOrder returns the cabin IDs rotated so that the cabin at offset
// night%len becomes first. This realises the "rotate by cabin number each
// night" requirement.
func RotateCabinOrder(sortedCabinIDs []string, night int) []string {
	n := len(sortedCabinIDs)
	if n == 0 {
		return nil
	}
	offset := night % n
	if offset < 0 {
		offset += n
	}
	out := make([]string, 0, n)
	out = append(out, sortedCabinIDs[offset:]...)
	out = append(out, sortedCabinIDs[:offset]...)
	return out
}

// Clone returns a deep copy of the plan.
func (p InspectionPlan) Clone() InspectionPlan {
	if p.CabinOrder != nil {
		order := make([]string, len(p.CabinOrder))
		copy(order, p.CabinOrder)
		p.CabinOrder = order
	}
	if p.DispatchedAt != nil {
		t := *p.DispatchedAt
		p.DispatchedAt = &t
	}
	return p
}

// InspectionRecord is a single per-cabin scan result. A record may carry an
// optional breach and the work order spawned from it.
type InspectionRecord struct {
	ID            string           `json:"id"`
	PlanID        string           `json:"plan_id"`
	CabinID       string           `json:"cabin_id"`
	ElectricianID string           `json:"electrician_id"`
	Reading       Reading          `json:"reading"`
	Status        InspectionStatus `json:"status"`
	SubmittedAt   time.Time        `json:"submitted_at"`
	Breach        *Breach          `json:"breach,omitempty"`
	WorkOrderID   string           `json:"work_order_id,omitempty"`
}

// Clone returns a deep copy of the record.
func (r InspectionRecord) Clone() InspectionRecord {
	if r.Breach != nil {
		b := *r.Breach
		r.Breach = &b
	}
	return r
}
