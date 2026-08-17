package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"dispatch.ejinabanner/internal/app"
	"dispatch.ejinabanner/internal/domain"
	"dispatch.ejinabanner/internal/store"
	"dispatch.ejinabanner/internal/task"
	"dispatch.ejinabanner/internal/transport"
)

// fileConfig is the on-disk project configuration (config.json). Environment
// variables override individual fields at runtime.
type fileConfig struct {
	Port            int               `json:"port"`
	SnapshotPath    string            `json:"snapshot_path"`
	WorkerInterval  string            `json:"worker_interval"`
	RestockQty      int               `json:"restock_qty"`
	RestockLeadTime string            `json:"restock_lead_time"`
	CabinMaxTemp    float64           `json:"cabin_max_temp"`
	VoltageDevPct   float64           `json:"voltage_dev_pct"`
	SLA             map[string]string `json:"sla"`
}

func defaultFileConfig() fileConfig {
	return fileConfig{
		Port:            48002,
		WorkerInterval:  "5s",
		RestockQty:      20,
		RestockLeadTime: "5m",
		CabinMaxTemp:    domain.DefaultCabinMaxTemp,
		VoltageDevPct:   domain.DefaultVoltageDeviation,
		SLA: map[string]string{
			"critical": "30m",
			"high":     "2h",
			"normal":   "8h",
		},
	}
}

func loadFileConfig(path string) fileConfig {
	cfg := defaultFileConfig()
	if path == "" {
		path = "config.json"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg // fall back to defaults when no config file is present
	}
	_ = json.Unmarshal(raw, &cfg)
	return cfg
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	fc := loadFileConfig(os.Getenv("DISPATCH_CONFIG"))

	port := envInt("DISPATCH_PORT", fc.Port)
	snapshot := os.Getenv("DISPATCH_SNAPSHOT")
	if snapshot == "" {
		snapshot = fc.SnapshotPath
	}
	interval := envDuration("DISPATCH_WORKER_INTERVAL", parseDuration(fc.WorkerInterval, 5*time.Second))
	restockLead := parseDuration(fc.RestockLeadTime, 5*time.Minute)

	st, err := store.New(snapshot)
	if err != nil {
		log.Error("failed to open store", "err", err)
		os.Exit(1)
	}
	seedIfEmpty(st, log)

	cfg := app.Config{
		CabinMaxTemp:    fc.CabinMaxTemp,
		VoltageDevPct:   fc.VoltageDevPct,
		RestockQty:      fc.RestockQty,
		RestockLeadTime: restockLead,
		SLAs: map[domain.Urgency]time.Duration{
			domain.UrgencyCritical: parseDuration(fc.SLA["critical"], 30*time.Minute),
			domain.UrgencyHigh:     parseDuration(fc.SLA["high"], 2*time.Hour),
			domain.UrgencyNormal:   parseDuration(fc.SLA["normal"], 8*time.Hour),
		},
	}
	if cfg.CabinMaxTemp == 0 {
		cfg.CabinMaxTemp = domain.DefaultCabinMaxTemp
	}
	if cfg.VoltageDevPct == 0 {
		cfg.VoltageDevPct = domain.DefaultVoltageDeviation
	}

	svc := app.NewService(st, domain.RealClock{}, cfg, log)
	workers := task.NewWorkers(svc, log, interval)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go workers.Start(ctx)

	srv := &http.Server{
		Addr:         ":" + strconv.Itoa(port),
		Handler:      transport.NewServer(svc, log).Handler(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Info("dispatch center listening", "port", port, "snapshot", snapshot)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("shutdown signal received")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "err", err)
	}
	if err := st.Snapshot(); err != nil {
		log.Warn("final snapshot failed", "err", err)
	}
	log.Info("dispatch center stopped")
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func parseDuration(s string, def time.Duration) time.Duration {
	if s == "" {
		return def
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return def
	}
	return d
}

// seedIfEmpty provisions a minimal, representative dataset on first run so the
// service is usable immediately without external configuration.
func seedIfEmpty(st *store.Store, log *slog.Logger) {
	if len(st.ListCabins()) > 0 {
		return
	}
	now := time.Now()
	cabins := []domain.BatteryCabin{
		domain.NewBatteryCabin(1, "EJN-CAB-01", 3.200, now),
		domain.NewBatteryCabin(2, "EJN-CAB-02", 3.200, now),
		domain.NewBatteryCabin(3, "EJN-CAB-03", 3.200, now),
		domain.NewBatteryCabin(4, "EJN-CAB-04", 3.200, now),
	}
	for _, c := range cabins {
		st.PutCabin(c)
	}
	if _, ok := st.GetPartBySKU("FUSE-100A"); !ok {
		st.PutPart(domain.SparePart{
			ID:          domain.NewID("part"),
			SKU:         "FUSE-100A",
			Name:        "100A DC fuse",
			Stock:       10,
			SafetyFloor: 4,
			CreatedAt:   now,
		})
	}
	log.Info("seeded default dataset", "cabins", len(cabins))
}
