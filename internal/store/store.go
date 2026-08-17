package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"dispatch.ejinabanner/internal/domain"
)

// ErrCommsFailed simulates an upload failure so the failure-recovery path can
// be exercised deterministically in tests.
var ErrCommsFailed = errors.New("inspection upload failed: communication interrupted")

// PendingCommit is an inspection record (and its spawned work order) that has
// been computed but could not yet be persisted because the upload channel was
// unavailable. It is the durable local cache that the retry worker drains.
type PendingCommit struct {
	Record    domain.InspectionRecord `json:"record"`
	WorkOrder *domain.WorkOrder       `json:"work_order,omitempty"`
}

// Store is the persistence boundary. It is a thread-safe in-memory database
// optionally backed by a JSON snapshot file so the dispatch center state
// survives restarts. All accessors return deep copies so callers cannot alias
// internal mutable state.
type Store struct {
	mu     sync.RWMutex
	path   string
	save   sync.Mutex
	data   *snapshotData
	faulty bool
}

type snapshotData struct {
	Cabins         map[string]domain.BatteryCabin      `json:"cabins"`
	Plans          map[string]domain.InspectionPlan    `json:"plans"`
	Records        map[string]domain.InspectionRecord  `json:"records"`
	WorkOrders     map[string]domain.WorkOrder         `json:"work_orders"`
	Parts          map[string]domain.SparePart         `json:"parts"`
	Requests       map[string]domain.SpareRequest      `json:"requests"`
	Restocks       map[string]domain.RestockOrder      `json:"restocks"`
	Windows        map[string]domain.MaintenanceWindow `json:"windows"`
	Dispatches     map[string]domain.DispatchMessage   `json:"dispatches"`
	Notifications  []domain.Notification               `json:"notifications"`
	PendingCommits map[string]PendingCommit            `json:"pending_commits"`
}

func newSnapshotData() *snapshotData {
	return &snapshotData{
		Cabins:         map[string]domain.BatteryCabin{},
		Plans:          map[string]domain.InspectionPlan{},
		Records:        map[string]domain.InspectionRecord{},
		WorkOrders:     map[string]domain.WorkOrder{},
		Parts:          map[string]domain.SparePart{},
		Requests:       map[string]domain.SpareRequest{},
		Restocks:       map[string]domain.RestockOrder{},
		Windows:        map[string]domain.MaintenanceWindow{},
		Dispatches:     map[string]domain.DispatchMessage{},
		PendingCommits: map[string]PendingCommit{},
	}
}

// New creates a Store. If path is non-empty the store will load from and persist
// to that JSON file; an empty path keeps state purely in memory.
func New(path string) (*Store, error) {
	s := &Store{path: path, data: newSnapshotData()}
	if path != "" {
		if err := s.load(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// SetFaulty toggles the simulated communication fault used to exercise the
// inspection retry path.
func (s *Store) SetFaulty(f bool) {
	s.mu.Lock()
	s.faulty = f
	s.mu.Unlock()
}

func (s *Store) IsFaulty() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.faulty
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	d := newSnapshotData()
	if err := json.Unmarshal(raw, d); err != nil {
		return err
	}
	s.mu.Lock()
	s.data = d
	s.mu.Unlock()
	return nil
}

// Snapshot forces a synchronous flush to disk when a path is configured.
func (s *Store) Snapshot() error {
	if s.path == "" {
		return nil
	}
	s.mu.RLock()
	raw, err := json.MarshalIndent(s.data, "", "  ")
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	s.save.Lock()
	defer s.save.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.path, raw, 0o644)
}

func (s *Store) persist() {
	if s.path == "" {
		return
	}
	_ = s.Snapshot()
}

// ---- Cabins ----

func (s *Store) PutCabin(c domain.BatteryCabin) {
	s.mu.Lock()
	s.data.Cabins[c.ID] = c
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetCabin(id string) (domain.BatteryCabin, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.data.Cabins[id]
	return c.Clone(), ok
}

func (s *Store) GetCabinByNumber(n int) (domain.BatteryCabin, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.data.Cabins {
		if c.Number == n {
			return c.Clone(), true
		}
	}
	return domain.BatteryCabin{}, false
}

func (s *Store) ListCabins() []domain.BatteryCabin {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.BatteryCabin, 0, len(s.data.Cabins))
	for _, c := range s.data.Cabins {
		out = append(out, c.Clone())
	}
	return out
}

// ---- Plans ----

func (s *Store) PutPlan(p domain.InspectionPlan) {
	s.mu.Lock()
	s.data.Plans[p.ID] = p.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetPlan(id string) (domain.InspectionPlan, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.data.Plans[id]
	return p.Clone(), ok
}

func (s *Store) ListPlans() []domain.InspectionPlan {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.InspectionPlan, 0, len(s.data.Plans))
	for _, p := range s.data.Plans {
		out = append(out, p.Clone())
	}
	return out
}

// ---- Records ----

func (s *Store) PutRecord(r domain.InspectionRecord) {
	s.mu.Lock()
	s.data.Records[r.ID] = r.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetRecord(id string) (domain.InspectionRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.data.Records[id]
	return r.Clone(), ok
}

func (s *Store) ListRecordsByPlan(planID string) []domain.InspectionRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.InspectionRecord
	for _, r := range s.data.Records {
		if r.PlanID == planID {
			out = append(out, r.Clone())
		}
	}
	return out
}

// ---- Work orders ----

func (s *Store) PutWorkOrder(w domain.WorkOrder) {
	s.mu.Lock()
	s.data.WorkOrders[w.ID] = w.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetWorkOrder(id string) (domain.WorkOrder, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	w, ok := s.data.WorkOrders[id]
	return w.Clone(), ok
}

func (s *Store) ListWorkOrders() []domain.WorkOrder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.WorkOrder, 0, len(s.data.WorkOrders))
	for _, w := range s.data.WorkOrders {
		out = append(out, w.Clone())
	}
	return out
}

func (s *Store) ListOpenWorkOrders() []domain.WorkOrder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.WorkOrder
	for _, w := range s.data.WorkOrders {
		if !w.Status.IsTerminal() {
			out = append(out, w.Clone())
		}
	}
	return out
}

// ---- Parts ----

func (s *Store) PutPart(p domain.SparePart) {
	s.mu.Lock()
	s.data.Parts[p.SKU] = p.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetPartBySKU(sku string) (domain.SparePart, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.data.Parts[sku]
	return p.Clone(), ok
}

func (s *Store) ListParts() []domain.SparePart {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.SparePart, 0, len(s.data.Parts))
	for _, p := range s.data.Parts {
		out = append(out, p.Clone())
	}
	return out
}

// ---- Spare requests ----

func (s *Store) PutRequest(r domain.SpareRequest) {
	s.mu.Lock()
	s.data.Requests[r.ID] = r.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) ListRequestsByPart(sku string) []domain.SpareRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.SpareRequest
	for _, r := range s.data.Requests {
		if r.PartSKU == sku {
			out = append(out, r.Clone())
		}
	}
	return out
}

func (s *Store) GetRequest(id string) (domain.SpareRequest, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.data.Requests[id]
	return r.Clone(), ok
}

// ---- Restock ----

func (s *Store) PutRestock(o domain.RestockOrder) {
	s.mu.Lock()
	s.data.Restocks[o.ID] = o.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) ListPendingRestocks() []domain.RestockOrder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.RestockOrder
	for _, o := range s.data.Restocks {
		if o.Status == domain.RestockPending {
			out = append(out, o.Clone())
		}
	}
	return out
}

func (s *Store) GetRestock(id string) (domain.RestockOrder, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.data.Restocks[id]
	return o.Clone(), ok
}

// ---- Maintenance windows ----

func (s *Store) PutWindow(w domain.MaintenanceWindow) {
	s.mu.Lock()
	s.data.Windows[w.ID] = w.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetWindow(id string) (domain.MaintenanceWindow, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	w, ok := s.data.Windows[id]
	return w.Clone(), ok
}

func (s *Store) ListWindows() []domain.MaintenanceWindow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.MaintenanceWindow, 0, len(s.data.Windows))
	for _, w := range s.data.Windows {
		out = append(out, w.Clone())
	}
	return out
}

func (s *Store) ListActiveWindows() []domain.MaintenanceWindow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.MaintenanceWindow
	for _, w := range s.data.Windows {
		if w.IsActiveReservation() {
			out = append(out, w.Clone())
		}
	}
	return out
}

// ---- Dispatch messages ----

func (s *Store) PutDispatch(m domain.DispatchMessage) {
	s.mu.Lock()
	s.data.Dispatches[m.ID] = m.Clone()
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetDispatch(id string) (domain.DispatchMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.data.Dispatches[id]
	return m.Clone(), ok
}

func (s *Store) ListDispatches() []domain.DispatchMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.DispatchMessage, 0, len(s.data.Dispatches))
	for _, m := range s.data.Dispatches {
		out = append(out, m.Clone())
	}
	return out
}

// ---- Notifications ----

func (s *Store) PutNotification(n domain.Notification) {
	s.mu.Lock()
	s.data.Notifications = append(s.data.Notifications, n.Clone())
	s.mu.Unlock()
	s.persist()
}

func (s *Store) ListNotifications() []domain.Notification {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Notification, len(s.data.Notifications))
	for i, n := range s.data.Notifications {
		out[i] = n.Clone()
	}
	return out
}

// ---- Retry cache (pending inspection commits) ----

func (s *Store) EnqueuePendingCommit(pc PendingCommit) {
	s.mu.Lock()
	s.data.PendingCommits[pc.Record.ID] = pc
	s.mu.Unlock()
	s.persist()
}

func (s *Store) GetPendingCommit(id string) (PendingCommit, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pc, ok := s.data.PendingCommits[id]
	return pc, ok
}

func (s *Store) ListPendingCommits() []PendingCommit {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PendingCommit, 0, len(s.data.PendingCommits))
	for _, pc := range s.data.PendingCommits {
		out = append(out, pc)
	}
	return out
}

func (s *Store) AckPendingCommit(id string) {
	s.mu.Lock()
	delete(s.data.PendingCommits, id)
	s.mu.Unlock()
	s.persist()
}

// CommitInspection persists an inspection record and, when present, its work
// order. When the (simulated) communication channel is faulty it caches the
// commit for later retry instead of persisting.
func (s *Store) CommitInspection(rec domain.InspectionRecord, wo *domain.WorkOrder) error {
	s.mu.Lock()
	if s.faulty {
		s.data.PendingCommits[rec.ID] = PendingCommit{Record: rec.Clone(), WorkOrder: wo}
		s.mu.Unlock()
		s.persist()
		return ErrCommsFailed
	}
	s.data.Records[rec.ID] = rec.Clone()
	if wo != nil {
		s.data.WorkOrders[wo.ID] = wo.Clone()
	}
	s.mu.Unlock()
	s.persist()
	return nil
}

// ReplayPendingCommit persists a previously cached commit. It is idempotent:
// upserts by record and work-order IDs so a replay never duplicates state.
func (s *Store) ReplayPendingCommit(rec domain.InspectionRecord, wo *domain.WorkOrder) {
	s.mu.Lock()
	if !s.faulty {
		s.data.Records[rec.ID] = rec.Clone()
		if wo != nil {
			s.data.WorkOrders[wo.ID] = wo.Clone()
		}
	}
	s.mu.Unlock()
	s.persist()
}
