package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/redis/go-redis/v9"
)

const (
	workerHealthTokenFileEnv   = "SUB2API_INTERNAL_HEALTH_TOKEN_FILE"
	workerHealthTokenHeader    = "X-Sub2API-Health-Token"
	workerHealthMaxTokenSize   = 4096
	workerHealthProbeTimeout   = 2 * time.Second
	workerShutdownGraceTimeout = 15 * time.Second
)

// WorkerHealth provides liveness, dependency readiness, and job status probes
// strictly scoped to --mode=worker. It intentionally does NOT read Gateway's
// SUB2API_TRAFFIC_STATE_FILE so gateway draining and worker readiness remain decoupled.
type WorkerHealth struct {
	db        *sql.DB
	rdb       *redis.Client
	runtime   *forkext.BackgroundRuntime
	buildInfo handler.BuildInfo
	tokenFile string
	started   atomic.Bool
	accepting atomic.Bool
}

type workerStatusPayload struct {
	Mode                       string                `json:"mode"`
	Version                    string                `json:"version,omitempty"`
	BuildType                  string                `json:"build_type,omitempty"`
	Ready                      bool                  `json:"ready"`
	SharedWorkAllowed          bool                  `json:"shared_work_allowed"`
	DurableRecoveryWorkAllowed bool                  `json:"durable_recovery_work_allowed"`
	Jobs                       []forkext.JobSnapshot `json:"jobs"`
}

func newWorkerHealth(
	db *sql.DB,
	rdb *redis.Client,
	rt *forkext.BackgroundRuntime,
	buildInfo handler.BuildInfo,
	tokenFile string,
) *WorkerHealth {
	h := &WorkerHealth{
		db:        db,
		rdb:       rdb,
		runtime:   rt,
		buildInfo: buildInfo,
		tokenFile: strings.TrimSpace(tokenFile),
	}
	h.accepting.Store(true)
	return h
}

func (h *WorkerHealth) SetStarted(started bool) {
	if h == nil {
		return
	}
	h.started.Store(started)
}

func (h *WorkerHealth) SetAccepting(accepting bool) {
	if h == nil {
		return
	}
	h.accepting.Store(accepting)
}

func (h *WorkerHealth) Ready(ctx context.Context) bool {
	if h == nil || !h.started.Load() || !h.accepting.Load() || h.db == nil || h.rdb == nil {
		return false
	}
	if h.runtime != nil {
		for _, snap := range h.runtime.Snapshots() {
			if snap.Phase == forkext.PhaseSharedWorker && snap.State == forkext.JobStateFailed {
				return false
			}
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, workerHealthProbeTimeout)
	defer cancel()

	results := make(chan error, 2)
	go func() { results <- h.db.PingContext(probeCtx) }()
	go func() { results <- h.rdb.Ping(probeCtx).Err() }()
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				return false
			}
		case <-probeCtx.Done():
			return false
		}
	}
	return true
}

func (h *WorkerHealth) authorizedStatus(r *http.Request) bool {
	if h == nil || r == nil {
		return false
	}
	if h.tokenFile != "" {
		provided := strings.TrimSpace(r.Header.Get(workerHealthTokenHeader))
		return verifyWorkerHealthTokenFile(h.tokenFile, provided)
	}
	// Without a configured token file, fail closed for any non-loopback caller.
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func verifyWorkerHealthTokenFile(path, provided string) bool {
	if path == "" || provided == "" {
		return false
	}
	info, err := os.Lstat(path) //nolint:gosec // G703: deployment-configured health token path, never user input.
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > workerHealthMaxTokenSize {
		return false
	}
	data, err := os.ReadFile(path) //nolint:gosec // G703: deployment-configured health token path, never user input.
	if err != nil {
		return false
	}
	expected := strings.TrimSpace(string(data))
	if expected == "" || len(expected) > workerHealthMaxTokenSize || len(expected) != len(provided) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

func (h *WorkerHealth) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/livez", func(w http.ResponseWriter, _ *http.Request) {
		writeWorkerJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"mode":   string(config.ProcessModeWorker),
		})
	})
	mux.HandleFunc("GET /internal/readyz", func(w http.ResponseWriter, r *http.Request) {
		if h.Ready(r.Context()) {
			writeWorkerJSON(w, http.StatusOK, map[string]any{
				"status": "ready",
				"mode":   string(config.ProcessModeWorker),
			})
			return
		}
		writeWorkerJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "not_ready",
			"mode":   string(config.ProcessModeWorker),
		})
	})
	mux.HandleFunc("GET /internal/worker-status", func(w http.ResponseWriter, r *http.Request) {
		if !h.authorizedStatus(r) {
			writeWorkerJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
			return
		}
		ready := h.Ready(r.Context())
		var jobs []forkext.JobSnapshot
		if h.runtime != nil {
			jobs = h.runtime.Snapshots()
		}
		writeWorkerJSON(w, http.StatusOK, workerStatusPayload{
			Mode:                       string(config.ProcessModeWorker),
			Version:                    h.buildInfo.Version,
			BuildType:                  h.buildInfo.BuildType,
			Ready:                      ready,
			SharedWorkAllowed:          runtimegate.SharedWorkAllowed(),
			DurableRecoveryWorkAllowed: runtimegate.DurableRecoveryWorkAllowed(),
			Jobs:                       jobs,
		})
	})
	return mux
}

func writeWorkerJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func newWorkerHealthHTTPServer(addr string, health *WorkerHealth) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           health.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}
