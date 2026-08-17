package app

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"dispatch.ejinabanner/internal/domain"
)

func TestPartsRequestFulfill(t *testing.T) {
	svc, clk, _ := newTestService(t)
	if _, err := svc.Parts.RegisterPart("FUSE", "fuse", 10, 4); err != nil {
		t.Fatal(err)
	}
	req, triggered, err := svc.Parts.Request("FUSE", 2, "wo1", "crew-A")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if req.Status != domain.SpareFulfilled {
		t.Fatalf("status = %s, want fulfilled", req.Status)
	}
	if triggered {
		t.Fatal("restock should not be triggered when within safety floor")
	}
	if p, _ := svc.Parts.GetPart("FUSE"); p.Stock != 8 {
		t.Fatalf("stock = %d, want 8", p.Stock)
	}
	if clk.Now().IsZero() {
		t.Fatal("clock unused")
	}
}

func TestPartsRequestSafetyFloorQueuesAndRestocks(t *testing.T) {
	svc, _, _ := newTestService(t)
	if _, err := svc.Parts.RegisterPart("FUSE", "fuse", 5, 4); err != nil {
		t.Fatal(err)
	}
	// 5 - 2 = 3 < safety floor 4 => release blocked, queued, restock triggered.
	req, triggered, err := svc.Parts.Request("FUSE", 2, "wo1", "crew-A")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if req.Status != domain.SpareQueued {
		t.Fatalf("status = %s, want queued", req.Status)
	}
	if !triggered {
		t.Fatal("restock should be triggered on safety-floor breach")
	}
	if p, _ := svc.Parts.GetPart("FUSE"); p.Stock != 5 {
		t.Fatalf("stock should be unchanged at 5, got %d", p.Stock)
	}
	restocks := svc.Store.ListPendingRestocks()
	if len(restocks) != 1 || restocks[0].PartSKU != "FUSE" {
		t.Fatalf("expected one pending restock, got %v", restocks)
	}
}

func TestPartsConcurrentFirstComeFirstServed(t *testing.T) {
	svc, _, _ := newTestService(t)
	// stock 10, floor 4 => only 6 units releasable => at most 3 requests of 2.
	if _, err := svc.Parts.RegisterPart("FUSE", "fuse", 10, 4); err != nil {
		t.Fatal(err)
	}
	const goroutines = 5
	var wg sync.WaitGroup
	var fulfilled, queued int64
	results := make([]domain.SpareRequest, goroutines)
	var mu sync.Mutex
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req, _, err := svc.Parts.Request("FUSE", 2, "wo", "crew")
			if err != nil {
				t.Errorf("request %d: %v", idx, err)
				return
			}
			mu.Lock()
			results[idx] = req
			mu.Unlock()
			switch req.Status {
			case domain.SpareFulfilled:
				atomic.AddInt64(&fulfilled, 1)
			case domain.SpareQueued:
				atomic.AddInt64(&queued, 1)
			}
		}(i)
	}
	wg.Wait()

	if got := atomic.LoadInt64(&fulfilled); got != 3 {
		t.Fatalf("fulfilled = %d, want 3 (safety floor bounds releases)", got)
	}
	if got := atomic.LoadInt64(&queued); got != 2 {
		t.Fatalf("queued = %d, want 2", got)
	}
	// Stock must never drop below the safety floor.
	if p, _ := svc.Parts.GetPart("FUSE"); p.Stock != 4 {
		t.Fatalf("final stock = %d, want exactly 4 (safety floor)", p.Stock)
	}
	// Exactly one restock order should have been triggered despite many queues.
	if got := len(svc.Store.ListPendingRestocks()); got != 1 {
		t.Fatalf("pending restocks = %d, want 1", got)
	}
}

func TestPartsRestockFulfillsQueued(t *testing.T) {
	svc, _, _ := newTestService(t)
	if _, err := svc.Parts.RegisterPart("FUSE", "fuse", 4, 4); err != nil {
		t.Fatal(err)
	}
	req, _, err := svc.Parts.Request("FUSE", 2, "wo1", "crew-A")
	if err != nil || req.Status != domain.SpareQueued {
		t.Fatalf("expected queued request, got %v err=%v", req.Status, err)
	}
	restocks := svc.Store.ListPendingRestocks()
	if len(restocks) != 1 {
		t.Fatalf("expected one pending restock, got %d", len(restocks))
	}
	if err := svc.Parts.ReceiveRestock(restocks[0].ID); err != nil {
		t.Fatalf("receive restock: %v", err)
	}
	updated, ok := svc.Parts.GetPart("FUSE")
	if !ok {
		t.Fatal("part missing")
	}
	// 4 + 20 restock - 2 fulfilled = 22
	if updated.Stock != 22 {
		t.Fatalf("stock = %d, want 22", updated.Stock)
	}
	got, ok := svc.Store.GetRequest(req.ID)
	if !ok || got.Status != domain.SpareFulfilled {
		t.Fatalf("queued request should be fulfilled after restock, got %v ok=%v", got.Status, ok)
	}
}

func TestPartsRequestUnknownPart(t *testing.T) {
	svc, _, _ := newTestService(t)
	_, _, err := svc.Parts.Request("NOPE", 1, "wo", "crew")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
