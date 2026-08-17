package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"dispatch.ejinabanner/internal/domain"
)

func TestStoreSnapshotRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 16, 20, 0, 0, 0, time.UTC)
	cabin := domain.NewBatteryCabin(7, "CAB-7", 3.2, now)
	st.PutCabin(cabin)
	st.PutPart(domain.SparePart{ID: "p1", SKU: "FUSE", Name: "fuse", Stock: 9, SafetyFloor: 4, CreatedAt: now})
	st.PutWindow(domain.MaintenanceWindow{ID: "w1", Type: domain.WindowOutage, Start: now, End: now.Add(time.Hour), Owner: "disp", Status: domain.WindowLocked, CreatedAt: now})

	if err := st.Snapshot(); err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	st2, err := New(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := st2.GetCabin(cabin.ID)
	if !ok || got.Number != 7 {
		t.Fatalf("cabin not persisted: ok=%v number=%d", ok, got.Number)
	}
	p, ok := st2.GetPartBySKU("FUSE")
	if !ok || p.Stock != 9 {
		t.Fatalf("part not persisted: ok=%v stock=%d", ok, p.Stock)
	}
	w, ok := st2.GetWindow("w1")
	if !ok || w.Status != domain.WindowLocked {
		t.Fatalf("window not persisted: ok=%v status=%s", ok, w.Status)
	}
}

func TestStoreRetryCacheCommit(t *testing.T) {
	st, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	rec := domain.InspectionRecord{ID: "rec-1", PlanID: "plan-1", CabinID: "c-1", Status: domain.InspectionActive, SubmittedAt: now}
	wo := domain.WorkOrder{ID: "wo-1", CabinID: "c-1", Status: domain.WOOpen, CreatedAt: now}

	// Communication failure caches the commit instead of persisting.
	st.SetFaulty(true)
	if err := st.CommitInspection(rec, &wo); !errors.Is(err, ErrCommsFailed) {
		t.Fatalf("expected ErrCommsFailed, got %v", err)
	}
	if len(st.ListPendingCommits()) != 1 {
		t.Fatalf("expected 1 pending commit, got %d", len(st.ListPendingCommits()))
	}
	if _, ok := st.GetRecord("rec-1"); ok {
		t.Fatal("record must not be persisted while upload is pending")
	}
	if _, ok := st.GetWorkOrder("wo-1"); ok {
		t.Fatal("work order must not be persisted while upload is pending")
	}

	// After recovery the replay persists both idempotently.
	st.SetFaulty(false)
	st.ReplayPendingCommit(rec, &wo)
	if _, ok := st.GetRecord("rec-1"); !ok {
		t.Fatal("record should be persisted after replay")
	}
	if _, ok := st.GetWorkOrder("wo-1"); !ok {
		t.Fatal("work order should be persisted after replay")
	}
	// A second replay is idempotent (upsert, no duplicate).
	st.ReplayPendingCommit(rec, &wo)
	if len(st.ListRecordsByPlan("plan-1")) != 1 {
		t.Fatalf("replay should not duplicate records, got %d", len(st.ListRecordsByPlan("plan-1")))
	}
	// Ack removes the cached commit.
	st.AckPendingCommit("rec-1")
	if len(st.ListPendingCommits()) != 0 {
		t.Fatalf("pending commits should be empty after ack, got %d", len(st.ListPendingCommits()))
	}
}

func TestStoreCloneOnRead(t *testing.T) {
	st, _ := New("")
	wo := domain.WorkOrder{
		ID:          "wo-1",
		Status:      domain.WOOpen,
		Notes:       []string{"initial"},
		AppliedKeys: map[string]bool{"k1": true},
	}
	st.PutWorkOrder(wo)

	got, _ := st.GetWorkOrder("wo-1")
	got.Notes = append(got.Notes, "mutated-by-caller")
	got.AppliedKeys["k2"] = true

	again, _ := st.GetWorkOrder("wo-1")
	if len(again.Notes) != 1 || again.Notes[0] != "initial" {
		t.Fatalf("internal notes aliased by caller: %v", again.Notes)
	}
	if _, ok := again.AppliedKeys["k2"]; ok {
		t.Fatal("internal AppliedKeys map aliased by caller")
	}
}
