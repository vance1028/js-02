package app

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	"dispatch.ejinabanner/internal/domain"
)

// PartsService enforces the spare-parts concurrency boundary: requests for the
// same SKU are serialised first-come-first-served under a dedicated mutex, and
// any release that would breach the safety floor is blocked, queued and used to
// trigger an automatic restock.
type PartsService struct {
	svc *Service
	mu  sync.Mutex
}

// RegisterPart creates or replaces a stocked spare part.
func (s *PartsService) RegisterPart(sku, name string, stock, safetyFloor int) (domain.SparePart, error) {
	if sku == "" {
		return domain.SparePart{}, errors.New("part sku is required")
	}
	if stock < 0 || safetyFloor < 0 {
		return domain.SparePart{}, errors.New("stock and safety floor must be non-negative")
	}
	p := domain.SparePart{
		ID:          domain.NewID("part"),
		SKU:         sku,
		Name:        name,
		Stock:       stock,
		SafetyFloor: safetyFloor,
		CreatedAt:   s.svc.Clock.Now(),
	}
	s.svc.Store.PutPart(p)
	return p, nil
}

// Request attempts to draw qty units for a team. Returns the request (whose
// status is fulfilled or queued), whether a restock was triggered, and an
// error only when the part is unknown or the quantity is invalid. Concurrent
// requests for the same batch are serialised: the first that can be satisfied
// within the safety floor is fulfilled, later arrivals are queued.
func (s *PartsService) Request(partSKU string, qty int, woID, team string) (domain.SpareRequest, bool, error) {
	if qty <= 0 {
		return domain.SpareRequest{}, false, errors.New("quantity must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.svc.Store.GetPartBySKU(partSKU)
	if !ok {
		return domain.SpareRequest{}, false, fmt.Errorf("%w: part %s", ErrNotFound, partSKU)
	}

	now := s.svc.Clock.Now()
	req := domain.SpareRequest{
		ID:          domain.NewID("req"),
		PartSKU:     partSKU,
		Quantity:    qty,
		WorkOrderID: woID,
		Team:        team,
		Status:      domain.SpareQueued,
		CreatedAt:   now,
	}

	restockTriggered := false
	if p.CanRelease(qty) {
		p.Release(qty)
		req.Status = domain.SpareFulfilled
		req.FulfilledAt = &now
		s.svc.Store.PutPart(p)
	} else {
		// Below the safety water level (or insufficient stock): prohibit
		// outbound, queue the request and trigger a replenishment order.
		req.Status = domain.SpareQueued
		restockTriggered = s.triggerRestockLocked(partSKU)
	}
	s.svc.Store.PutRequest(req)

	if restockTriggered {
		s.svc.notify(domain.NotifyRestock, partSKU,
			fmt.Sprintf("restock triggered: releasing %d would breach safety floor %d", qty, p.SafetyFloor),
			"warehouse")
		s.svc.Log.Info("spare release blocked, restock triggered", "sku", partSKU, "qty", qty, "team", team)
	}
	return req, restockTriggered, nil
}

// triggerRestockLocked creates a pending restock order for the SKU unless one is
// already in flight. Caller must hold s.mu.
func (s *PartsService) triggerRestockLocked(partSKU string) bool {
	for _, ro := range s.svc.Store.ListPendingRestocks() {
		if ro.PartSKU == partSKU {
			return false
		}
	}
	ro := domain.RestockOrder{
		ID:        domain.NewID("restock"),
		PartSKU:   partSKU,
		Quantity:  s.svc.Cfg.RestockQty,
		Status:    domain.RestockPending,
		CreatedAt: s.svc.Clock.Now(),
	}
	s.svc.Store.PutRestock(ro)
	return true
}

// Restock manually creates a replenishment order for a part.
func (s *PartsService) Restock(partSKU string, qty int) (domain.RestockOrder, error) {
	if qty <= 0 {
		return domain.RestockOrder{}, errors.New("restock quantity must be positive")
	}
	if _, ok := s.svc.Store.GetPartBySKU(partSKU); !ok {
		return domain.RestockOrder{}, fmt.Errorf("%w: part %s", ErrNotFound, partSKU)
	}
	ro := domain.RestockOrder{
		ID:        domain.NewID("restock"),
		PartSKU:   partSKU,
		Quantity:  qty,
		Status:    domain.RestockPending,
		CreatedAt: s.svc.Clock.Now(),
	}
	s.svc.Store.PutRestock(ro)
	return ro, nil
}

// ReceiveRestock marks a procurement order received, replenishes stock and then
// fulfils queued requests for that SKU in arrival order until the safety floor
// would be breached again.
func (s *PartsService) ReceiveRestock(orderID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ro, ok := s.svc.Store.GetRestock(orderID)
	if !ok {
		return fmt.Errorf("%w: restock order %s", ErrNotFound, orderID)
	}
	if ro.Status != domain.RestockPending {
		return errors.New("restock order already processed")
	}
	now := s.svc.Clock.Now()
	ro.Status = domain.RestockReceived
	ro.ReceivedAt = &now
	s.svc.Store.PutRestock(ro)

	p, ok := s.svc.Store.GetPartBySKU(ro.PartSKU)
	if !ok {
		return nil
	}
	p.Stock += ro.Quantity
	s.svc.Store.PutPart(p)

	s.fulfillQueuedLocked(ro.PartSKU)
	s.svc.Log.Info("restock received", "order", orderID, "sku", ro.PartSKU, "qty", ro.Quantity)
	return nil
}

// fulfillQueuedLocked processes queued requests for a SKU in FIFO order. Caller
// must hold s.mu.
func (s *PartsService) fulfillQueuedLocked(partSKU string) {
	p, ok := s.svc.Store.GetPartBySKU(partSKU)
	if !ok {
		return
	}
	queued := s.svc.Store.ListRequestsByPart(partSKU)
	sort.Slice(queued, func(i, j int) bool { return queued[i].CreatedAt.Before(queued[j].CreatedAt) })
	for _, req := range queued {
		if req.Status != domain.SpareQueued {
			continue
		}
		if !p.CanRelease(req.Quantity) {
			break // safety floor reached; leave the rest queued
		}
		p.Release(req.Quantity)
		req.Status = domain.SpareFulfilled
		now := s.svc.Clock.Now()
		req.FulfilledAt = &now
		s.svc.Store.PutRequest(req)
	}
	s.svc.Store.PutPart(p)
}

// GetPart returns a part by SKU.
func (s *PartsService) GetPart(sku string) (domain.SparePart, bool) {
	return s.svc.Store.GetPartBySKU(sku)
}

// ListParts returns all stocked parts.
func (s *PartsService) ListParts() []domain.SparePart {
	return s.svc.Store.ListParts()
}

// ListRequests returns all pick requests for a part.
func (s *PartsService) ListRequests(sku string) []domain.SpareRequest {
	return s.svc.Store.ListRequestsByPart(sku)
}
