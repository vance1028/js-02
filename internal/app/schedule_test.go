package app

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dispatch.ejinabanner/internal/domain"
)

func baseTime() time.Time {
	return time.Date(2026, 8, 17, 10, 0, 0, 0, time.UTC)
}

func TestScheduleLockNonOverlappingSucceeds(t *testing.T) {
	svc, _, _ := newTestService(t)
	a, err := svc.Schedule.LockWindow(domain.WindowOutage, baseTime(), baseTime().Add(time.Hour), "disp-1")
	if err != nil {
		t.Fatalf("lock A: %v", err)
	}
	if a.Status != domain.WindowLocked {
		t.Fatalf("A status = %s, want locked", a.Status)
	}
	// Touching edges are allowed: B starts when A ends.
	b, err := svc.Schedule.LockWindow(domain.WindowBlackstart, baseTime().Add(time.Hour), baseTime().Add(2*time.Hour), "disp-2")
	if err != nil {
		t.Fatalf("lock B: %v", err)
	}
	if b.Status != domain.WindowLocked {
		t.Fatalf("B status = %s, want locked", b.Status)
	}
}

func TestScheduleOverlapQueues(t *testing.T) {
	svc, _, _ := newTestService(t)
	if _, err := svc.Schedule.LockWindow(domain.WindowOutage, baseTime(), baseTime().Add(time.Hour), "disp-1"); err != nil {
		t.Fatal(err)
	}
	// Overlapping outage/blackstart share the calendar and must not overlap.
	b, err := svc.Schedule.LockWindow(domain.WindowBlackstart, baseTime().Add(30*time.Minute), baseTime().Add(90*time.Minute), "disp-2")
	if !errors.Is(err, domain.ErrWindowOverlap) {
		t.Fatalf("expected ErrWindowOverlap, got %v", err)
	}
	if b.Status != domain.WindowQueued {
		t.Fatalf("overlapping window should be queued, got %s", b.Status)
	}
}

func TestScheduleConcurrentLockFirstWins(t *testing.T) {
	svc, _, _ := newTestService(t)
	var wg sync.WaitGroup
	var locked, queued int64
	lock := func(owner string, start time.Time) {
		defer wg.Done()
		w, err := svc.Schedule.LockWindow(domain.WindowOutage, start, start.Add(time.Hour), owner)
		switch w.Status {
		case domain.WindowLocked:
			atomic.AddInt64(&locked, 1)
		case domain.WindowQueued:
			atomic.AddInt64(&queued, 1)
		}
		_ = err
	}
	wg.Add(2)
	go lock("disp-A", baseTime())
	go lock("disp-B", baseTime().Add(30*time.Minute)) // overlaps A
	wg.Wait()

	if got := atomic.LoadInt64(&locked); got != 1 {
		t.Fatalf("locked = %d, want 1", got)
	}
	if got := atomic.LoadInt64(&queued); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
}

func TestScheduleReleasePromotesQueued(t *testing.T) {
	svc, _, _ := newTestService(t)
	a, err := svc.Schedule.LockWindow(domain.WindowOutage, baseTime(), baseTime().Add(time.Hour), "disp-1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Schedule.LockWindow(domain.WindowBlackstart, baseTime().Add(30*time.Minute), baseTime().Add(90*time.Minute), "disp-2")
	if !errors.Is(err, domain.ErrWindowOverlap) || b.Status != domain.WindowQueued {
		t.Fatalf("expected B queued, got status=%s err=%v", b.Status, err)
	}
	// Release A; the queued B should be promoted into the freed slot.
	if _, err := svc.Schedule.ReleaseWindow(a.ID, "disp-1"); err != nil {
		t.Fatalf("release A: %v", err)
	}
	promoted, ok := svc.Schedule.GetWindow(b.ID)
	if !ok || promoted.Status != domain.WindowLocked {
		t.Fatalf("queued window should be promoted after release, got %s", promoted.Status)
	}
	// A notification should have been recorded for the promotion.
	found := false
	for _, n := range svc.Store.ListNotifications() {
		if n.SubjectID == b.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("expected a promotion notification")
	}
}

func TestScheduleInvalidWindow(t *testing.T) {
	svc, _, _ := newTestService(t)
	start := baseTime()
	if _, err := svc.Schedule.LockWindow(domain.WindowOutage, start, start, "disp-1"); err == nil {
		t.Fatal("expected error for zero-length window")
	}
	if _, err := svc.Schedule.LockWindow("bogus", start, start.Add(time.Hour), "disp-1"); err == nil {
		t.Fatal("expected error for unknown window type")
	}
}
