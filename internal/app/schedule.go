package app

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"dispatch.ejinabanner/internal/domain"
)

// ErrWindowNotHeld is returned when a release/transition targets a window the
// caller does not own or that is not currently reserved.
var ErrWindowNotHeld = errors.New("maintenance window is not held by the caller")

// ScheduleService manages the shared maintenance calendar. Outage repairs and
// black-start drills draw from the same calendar, so windows must never
// overlap; conflicting requests are serialised first-come-first-served, with
// later arrivals queued until a slot frees.
type ScheduleService struct {
	svc *Service
	mu  sync.Mutex
}

// LockWindow reserves a maintenance window for a dispatcher. When the requested
// range overlaps an already-locked or active window the request is recorded as
// queued (and ErrWindowOverlap is returned alongside it); otherwise the window
// is locked for the caller.
func (s *ScheduleService) LockWindow(wtype domain.WindowType, start, end time.Time, owner string) (domain.MaintenanceWindow, error) {
	if owner == "" {
		return domain.MaintenanceWindow{}, errors.New("window owner is required")
	}
	if !start.Before(end) {
		return domain.MaintenanceWindow{}, errors.New("window start must precede end")
	}
	switch wtype {
	case domain.WindowOutage, domain.WindowBlackstart:
	default:
		return domain.MaintenanceWindow{}, fmt.Errorf("unknown window type %q", wtype)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.svc.Clock.Now()
	w := domain.MaintenanceWindow{
		ID:        domain.NewID("win"),
		Type:      wtype,
		Start:     start,
		End:       end,
		Owner:     owner,
		Status:    domain.WindowLocked,
		CreatedAt: now,
	}

	for _, existing := range s.svc.Store.ListWindows() {
		if !existing.IsActiveReservation() {
			continue
		}
		if w.Overlaps(existing) {
			w.Status = domain.WindowQueued
			w.LockedAt = nil
			s.svc.Store.PutWindow(w)
			s.svc.Log.Info("maintenance window queued (overlap)", "id", w.ID, "owner", owner, "conflict", existing.ID)
			return w, fmt.Errorf("%w: conflicts with %s", domain.ErrWindowOverlap, existing.ID)
		}
	}

	lockedAt := now
	w.LockedAt = &lockedAt
	s.svc.Store.PutWindow(w)
	s.svc.Log.Info("maintenance window locked", "id", w.ID, "type", wtype, "owner", owner)
	return w, nil
}

// ReleaseWindow frees a held reservation and promotes the earliest compatible
// queued window(s) into the freed slot.
func (s *ScheduleService) ReleaseWindow(windowID, owner string) (domain.MaintenanceWindow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	w, ok := s.svc.Store.GetWindow(windowID)
	if !ok {
		return domain.MaintenanceWindow{}, fmt.Errorf("%w: window %s", ErrNotFound, windowID)
	}
	if owner != "" && w.Owner != owner {
		return domain.MaintenanceWindow{}, ErrWindowNotHeld
	}
	if !w.IsActiveReservation() {
		return domain.MaintenanceWindow{}, ErrWindowNotHeld
	}
	w.Status = domain.WindowCancelled
	w.LockedAt = nil
	s.svc.Store.PutWindow(w)
	s.promoteQueuedLocked()
	return w, nil
}

// StartWindow transitions a locked window to active (maintenance in progress).
func (s *ScheduleService) StartWindow(windowID, owner string) (domain.MaintenanceWindow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.svc.Store.GetWindow(windowID)
	if !ok {
		return domain.MaintenanceWindow{}, fmt.Errorf("%w: window %s", ErrNotFound, windowID)
	}
	if owner != "" && w.Owner != owner {
		return domain.MaintenanceWindow{}, ErrWindowNotHeld
	}
	if w.Status != domain.WindowLocked {
		return domain.MaintenanceWindow{}, fmt.Errorf("window %s is %s, not locked", windowID, w.Status)
	}
	w.Status = domain.WindowActive
	s.svc.Store.PutWindow(w)
	return w, nil
}

// FinishWindow transitions an active window to completed and promotes queued
// successors.
func (s *ScheduleService) FinishWindow(windowID, owner string) (domain.MaintenanceWindow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.svc.Store.GetWindow(windowID)
	if !ok {
		return domain.MaintenanceWindow{}, fmt.Errorf("%w: window %s", ErrNotFound, windowID)
	}
	if owner != "" && w.Owner != owner {
		return domain.MaintenanceWindow{}, ErrWindowNotHeld
	}
	if w.Status != domain.WindowActive {
		return domain.MaintenanceWindow{}, fmt.Errorf("window %s is %s, not active", windowID, w.Status)
	}
	w.Status = domain.WindowCompleted
	w.LockedAt = nil
	s.svc.Store.PutWindow(w)
	s.promoteQueuedLocked()
	return w, nil
}

// promoteQueuedLocked grants freed slots to the earliest queued windows that no
// longer conflict with any active reservation. Caller must hold s.mu.
func (s *ScheduleService) promoteQueuedLocked() {
	now := s.svc.Clock.Now()
	queued := make([]domain.MaintenanceWindow, 0)
	for _, w := range s.svc.Store.ListWindows() {
		if w.Status == domain.WindowQueued {
			queued = append(queued, w)
		}
	}
	sort.Slice(queued, func(i, j int) bool { return queued[i].CreatedAt.Before(queued[j].CreatedAt) })
	for _, w := range queued {
		conflict := false
		for _, existing := range s.svc.Store.ListWindows() {
			if !existing.IsActiveReservation() || existing.ID == w.ID {
				continue
			}
			if w.Overlaps(existing) {
				conflict = true
				break
			}
		}
		if conflict {
			continue
		}
		lockedAt := now
		w.Status = domain.WindowLocked
		w.LockedAt = &lockedAt
		s.svc.Store.PutWindow(w)
		s.svc.notify(domain.NotifyDispatch, w.ID, "queued maintenance window promoted to locked", w.Owner)
	}
}

// ListWindows returns all maintenance windows.
func (s *ScheduleService) ListWindows() []domain.MaintenanceWindow {
	return s.svc.Store.ListWindows()
}

// GetWindow returns a window by id.
func (s *ScheduleService) GetWindow(id string) (domain.MaintenanceWindow, bool) {
	return s.svc.Store.GetWindow(id)
}
