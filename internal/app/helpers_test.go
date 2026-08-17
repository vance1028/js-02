package app

import (
	"log/slog"
	"testing"
	"time"

	"dispatch.ejinabanner/internal/domain"
	"dispatch.ejinabanner/internal/store"
)

// newTestService builds an app.Service backed by an in-memory store, a manual
// clock and short SLAs so escalation can be exercised without real waiting.
func newTestService(t *testing.T) (*Service, *domain.ManualClock, *store.Store) {
	t.Helper()
	st, err := store.New("")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	clk := domain.NewManualClock(time.Date(2026, 8, 16, 20, 0, 0, 0, time.UTC))
	cfg := Config{
		CabinMaxTemp:  domain.DefaultCabinMaxTemp,
		VoltageDevPct: domain.DefaultVoltageDeviation,
		SLAs: map[domain.Urgency]time.Duration{
			domain.UrgencyCritical: 1 * time.Minute,
			domain.UrgencyHigh:     5 * time.Minute,
			domain.UrgencyNormal:   30 * time.Minute,
		},
		RestockQty:      20,
		RestockLeadTime: 0,
	}
	svc := NewService(st, clk, cfg, slog.New(slog.NewTextHandler(&discardWriter{}, nil)))
	return svc, clk, st
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// seedCabins registers n cabins with a 3.2V baseline for use in tests.
func seedCabins(t *testing.T, svc *Service, n int) []domain.BatteryCabin {
	t.Helper()
	out := make([]domain.BatteryCabin, 0, n)
	for i := 1; i <= n; i++ {
		c, err := svc.Inspection.RegisterCabin(i, "CAB-"+itoa(i), 3.200)
		if err != nil {
			t.Fatalf("register cabin %d: %v", i, err)
		}
		out = append(out, c)
	}
	return out
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
