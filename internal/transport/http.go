package transport

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"dispatch.ejinabanner/internal/app"
	"dispatch.ejinabanner/internal/domain"
	"dispatch.ejinabanner/internal/store"
)

// Server exposes the dispatch center over HTTP.
type Server struct {
	svc *app.Service
	log *slog.Logger
	mux *http.ServeMux
}

// NewServer builds the HTTP server wiring all application services.
func NewServer(svc *app.Service, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{svc: svc, log: log, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/health", s.health)

	m.HandleFunc("POST /api/cabins", s.registerCabin)
	m.HandleFunc("GET /api/cabins", s.listCabins)

	m.HandleFunc("POST /api/inspection/plans", s.createPlan)
	m.HandleFunc("POST /api/inspection/plans/{id}/dispatch", s.dispatchPlan)
	m.HandleFunc("POST /api/inspection/checkin", s.checkIn)
	m.HandleFunc("GET /api/inspection/plans/{id}/records", s.listRecords)

	m.HandleFunc("GET /api/workorders", s.listWorkOrders)
	m.HandleFunc("POST /api/workorders", s.createWorkOrder)
	m.HandleFunc("POST /api/workorders/{id}/assign", s.assignWorkOrder)
	m.HandleFunc("POST /api/workorders/{id}/transition", s.transitionWorkOrder)
	m.HandleFunc("POST /api/workorders/{id}/resend", s.resendWorkOrder)

	m.HandleFunc("POST /api/spares", s.registerPart)
	m.HandleFunc("GET /api/spares", s.listParts)
	m.HandleFunc("POST /api/spares/request", s.requestParts)
	m.HandleFunc("POST /api/spares/restock", s.restock)

	m.HandleFunc("POST /api/schedule/windows", s.lockWindow)
	m.HandleFunc("GET /api/schedule/windows", s.listWindows)
	m.HandleFunc("POST /api/schedule/windows/{id}/release", s.releaseWindow)
	m.HandleFunc("POST /api/schedule/windows/{id}/start", s.startWindow)
	m.HandleFunc("POST /api/schedule/windows/{id}/finish", s.finishWindow)

	m.HandleFunc("GET /api/notifications", s.listNotifications)
}

// Handler returns the underlying mux for use with http.Server.
func (s *Server) Handler() http.Handler {
	return s.recover(s.logRequest(s.mux))
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusFor(err), errorBody{Error: err.Error()})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, app.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrCommsFailed):
		return http.StatusAccepted
	case errors.Is(err, domain.ErrInvalidTransition),
		errors.Is(err, domain.ErrWindowOverlap),
		errors.Is(err, app.ErrAlreadyDispatched),
		errors.Is(err, app.ErrWindowNotHeld),
		errors.Is(err, domain.ErrBelowSafetyFloor),
		errors.Is(err, domain.ErrInsufficientStock):
		return http.StatusConflict
	default:
		return http.StatusBadRequest
	}
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic recovered", "path", r.URL.Path, "panic", rec)
				writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal server error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.log.Info("http", "method", r.Method, "path", r.URL.Path, "elapsed", time.Since(start))
	})
}

// ---- handlers ----

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "ejina-dispatch"})
}

type registerCabinReq struct {
	Number          int     `json:"number"`
	Name            string  `json:"name"`
	BaselineVoltage float64 `json:"baseline_voltage"`
}

func (s *Server) registerCabin(w http.ResponseWriter, r *http.Request) {
	var req registerCabinReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	c, err := s.svc.Inspection.RegisterCabin(req.Number, req.Name, req.BaselineVoltage)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) listCabins(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Store.ListCabins())
}

type createPlanReq struct {
	Night int `json:"night"`
}

func (s *Server) createPlan(w http.ResponseWriter, r *http.Request) {
	var req createPlanReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	plan, err := s.svc.Inspection.CreateNightlyPlan(req.Night)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, plan)
}

type dispatchReq struct {
	Key string `json:"key"`
}

func (s *Server) dispatchPlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req dispatchReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	msg, err := s.svc.Inspection.DispatchPlan(id, req.Key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

type checkInReq struct {
	PlanID        string  `json:"plan_id"`
	CabinID       string  `json:"cabin_id"`
	ElectricianID string  `json:"electrician_id"`
	RecordID      string  `json:"record_id"`
	TemperatureC  float64 `json:"temperature_c"`
	CellVoltage   float64 `json:"cell_voltage"`
	Resistance    float64 `json:"internal_resistance"`
}

func (s *Server) checkIn(w http.ResponseWriter, r *http.Request) {
	var req checkInReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	reading := domain.Reading{
		CabinID:            req.CabinID,
		TemperatureC:       req.TemperatureC,
		CellVoltage:        req.CellVoltage,
		InternalResistance: req.Resistance,
	}
	rec, err := s.svc.Inspection.CheckIn(req.PlanID, req.CabinID, req.ElectricianID, req.RecordID, reading)
	if err != nil {
		if errors.Is(err, store.ErrCommsFailed) {
			writeJSON(w, http.StatusAccepted, rec)
			return
		}
		writeError(w, err)
		return
	}
	status := http.StatusCreated
	if rec.Breach == nil {
		status = http.StatusOK
	}
	writeJSON(w, status, rec)
}

func (s *Server) listRecords(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	writeJSON(w, http.StatusOK, s.svc.Inspection.ListRecords(id))
}

func (s *Server) listWorkOrders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.WorkOrder.List())
}

type createWorkOrderReq struct {
	CabinID string         `json:"cabin_id"`
	Trigger string         `json:"trigger"`
	Urgency domain.Urgency `json:"urgency"`
	Key     string         `json:"key"`
}

func (s *Server) createWorkOrder(w http.ResponseWriter, r *http.Request) {
	var req createWorkOrderReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	wo, err := s.svc.WorkOrder.Create(req.CabinID, req.Trigger, req.Urgency, req.Key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wo)
}

type assignReq struct {
	Assignee string `json:"assignee"`
	Key      string `json:"key"`
}

func (s *Server) assignWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req assignReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	wo, msg, err := s.svc.WorkOrder.Assign(id, req.Assignee, req.Key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"work_order": wo, "dispatch": msg})
}

type transitionReq struct {
	To domain.WorkOrderStatus `json:"to"`
}

func (s *Server) transitionWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req transitionReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	wo, err := s.svc.WorkOrder.Transition(id, req.To)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) resendWorkOrder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msg, err := s.svc.WorkOrder.ResendDispatch(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

type registerPartReq struct {
	SKU         string `json:"sku"`
	Name        string `json:"name"`
	Stock       int    `json:"stock"`
	SafetyFloor int    `json:"safety_floor"`
}

func (s *Server) registerPart(w http.ResponseWriter, r *http.Request) {
	var req registerPartReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	p, err := s.svc.Parts.RegisterPart(req.SKU, req.Name, req.Stock, req.SafetyFloor)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) listParts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Parts.ListParts())
}

type requestPartsReq struct {
	SKU  string `json:"sku"`
	Qty  int    `json:"qty"`
	WOID string `json:"work_order_id"`
	Team string `json:"team"`
}

func (s *Server) requestParts(w http.ResponseWriter, r *http.Request) {
	var req requestPartsReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	sr, _, err := s.svc.Parts.Request(req.SKU, req.Qty, req.WOID, req.Team)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if sr.Status == domain.SpareQueued {
		status = http.StatusAccepted
	}
	writeJSON(w, status, sr)
}

type restockReq struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

func (s *Server) restock(w http.ResponseWriter, r *http.Request) {
	var req restockReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	ro, err := s.svc.Parts.Restock(req.SKU, req.Qty)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ro)
}

type lockWindowReq struct {
	Type  domain.WindowType `json:"type"`
	Start time.Time         `json:"start"`
	End   time.Time         `json:"end"`
	Owner string            `json:"owner"`
}

func (s *Server) lockWindow(w http.ResponseWriter, r *http.Request) {
	var req lockWindowReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	win, err := s.svc.Schedule.LockWindow(req.Type, req.Start, req.End, req.Owner)
	if err != nil {
		if errors.Is(err, domain.ErrWindowOverlap) {
			writeJSON(w, http.StatusConflict, win)
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, win)
}

func (s *Server) listWindows(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Schedule.ListWindows())
}

func (s *Server) releaseWindow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	owner := r.URL.Query().Get("owner")
	win, err := s.svc.Schedule.ReleaseWindow(id, owner)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, win)
}

func (s *Server) startWindow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	owner := r.URL.Query().Get("owner")
	win, err := s.svc.Schedule.StartWindow(id, owner)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, win)
}

func (s *Server) finishWindow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	owner := r.URL.Query().Get("owner")
	win, err := s.svc.Schedule.FinishWindow(id, owner)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, win)
}

func (s *Server) listNotifications(w http.ResponseWriter, _ *http.Request) {
	notes := s.svc.Store.ListNotifications()
	if notes == nil {
		notes = []domain.Notification{}
	}
	writeJSON(w, http.StatusOK, notes)
}
