package task

import (
	"context"
	"log/slog"
	"time"

	"dispatch.ejinabanner/internal/app"
)

// Workers runs the dispatch center's background loops: SLA escalation, failed
// inspection retransmission and restock fulfilment. Each loop exposes a
// deterministic Tick method for testing and a Start runner for production.
type Workers struct {
	svc      *app.Service
	log      *slog.Logger
	interval time.Duration
}

// NewWorkers creates the background worker set.
func NewWorkers(svc *app.Service, log *slog.Logger, interval time.Duration) *Workers {
	if log == nil {
		log = slog.Default()
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &Workers{svc: svc, log: log, interval: interval}
}

// TickEscalation escalates work orders that have breached their SLA closure
// deadline. Returns the number of orders escalated this tick.
func (w *Workers) TickEscalation() int {
	n := w.svc.WorkOrder.EscalateOverdue()
	if n > 0 {
		w.log.Info("escalated overdue work orders", "count", n)
	}
	return n
}

// TickRetry drains the local cache of inspection records that failed to upload.
// Each cached record (and its spawned work order) is replayed idempotently;
// successfully replayed records are acknowledged and removed from the cache.
// Returns the number of records retransmitted.
func (w *Workers) TickRetry() int {
	if w.svc.Store.IsFaulty() {
		return 0
	}
	pending := w.svc.Store.ListPendingCommits()
	replayed := 0
	for _, pc := range pending {
		if w.svc.Store.IsFaulty() {
			break
		}
		w.svc.Store.ReplayPendingCommit(pc.Record, pc.WorkOrder)
		w.svc.Store.AckPendingCommit(pc.Record.ID)
		replayed++
		w.log.Info("inspection record retransmitted", "record", pc.Record.ID)
	}
	return replayed
}

// TickRestock receives procurement orders whose supplier lead time has elapsed,
// replenishing stock and unblocking queued spare requests. Returns the number
// of orders received.
func (w *Workers) TickRestock() int {
	now := w.svc.Clock.Now()
	lead := w.svc.Cfg.RestockLeadTime
	received := 0
	for _, ro := range w.svc.Store.ListPendingRestocks() {
		if now.Sub(ro.CreatedAt) < lead {
			continue
		}
		if err := w.svc.Parts.ReceiveRestock(ro.ID); err != nil {
			w.log.Warn("restock receive failed", "order", ro.ID, "err", err)
			continue
		}
		received++
	}
	return received
}

// Tick runs a single pass of every background loop.
func (w *Workers) Tick() {
	w.TickEscalation()
	w.TickRetry()
	w.TickRestock()
}

// Start runs the background loops on a ticker until ctx is cancelled. It blocks
// and is intended to be run in its own goroutine.
func (w *Workers) Start(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			w.log.Info("background workers stopped")
			return
		case <-ticker.C:
			w.Tick()
		}
	}
}
