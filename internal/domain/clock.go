package domain

import (
	"sync"
	"time"
)

// Clock abstracts time so background workers and services can be driven
// deterministically in tests without sleeping.
type Clock interface {
	Now() time.Time
}

// RealClock returns wall-clock time.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

// ManualClock is a controllable clock used by tests. It is safe for concurrent
// use.
type ManualClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewManualClock creates a ManualClock anchored at the given instant.
func NewManualClock(t time.Time) *ManualClock {
	return &ManualClock{t: t}
}

func (m *ManualClock) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.t
}

// Advance moves the clock forward by d.
func (m *ManualClock) Advance(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.t = m.t.Add(d)
}

// Set replaces the clock's current instant.
func (m *ManualClock) Set(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.t = t
}
