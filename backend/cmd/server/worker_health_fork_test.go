package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestWorkerHealth_EndpointsAndFailClosedAuth(t *testing.T) {
	t.Setenv(runtimegate.StateFileEnv, "")
	runtimegate.SetProcessActive(true)
	// Even if Gateway's traffic state file is set to draining/invalid, WorkerHealth
	// does not read it and remains decoupled from Gateway HTTP traffic admission.
	t.Setenv("SUB2API_TRAFFIC_STATE_FILE", "/nonexistent/gateway-traffic-state")

	rt := forkext.NewBackgroundRuntime()
	require.NoError(t, rt.Register(forkext.ManagedJob{
		ID:    "sample-job",
		Phase: forkext.PhaseSharedWorker,
	}))
	require.NoError(t, rt.StartAll(context.Background()))
	rt.RecordTick("sample-job", nil)

	t.Run("WithoutTokenFile_LoopbackAllowed_NonLoopbackForbidden", func(t *testing.T) {
		h := newWorkerHealth(nil, nil, rt, handler.BuildInfo{Version: "test-v1", BuildType: "test"}, "")
		mux := h.Handler()

		// /internal/livez is always 200.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/internal/livez", nil)
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		// /internal/readyz stays 503 before SetStarted(true) AND when DB/Redis are nil.
		require.False(t, h.Ready(context.Background()))
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/internal/readyz", nil)
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)

		h.SetStarted(true)
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/internal/readyz", nil)
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)

		// /internal/worker-status allows loopback when no token file is set.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/internal/worker-status", nil)
		req.RemoteAddr = "127.0.0.1:43210"
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		var payload workerStatusPayload
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		require.Equal(t, "worker", payload.Mode)
		require.True(t, payload.SharedWorkAllowed)
		require.Len(t, payload.Jobs, 1)
		require.Equal(t, "sample-job", payload.Jobs[0].ID)
		require.Equal(t, forkext.JobStateRunning, payload.Jobs[0].State)
		require.NotNil(t, payload.Jobs[0].LastSuccessAt)

		// Non-loopback caller fails closed with 403.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/internal/worker-status", nil)
		req.RemoteAddr = "10.0.0.5:43210"
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("WithTokenFile_StrictPermissionsAndConstantTimeMatch", func(t *testing.T) {
		tokenPath := filepath.Join(t.TempDir(), "health-token")
		require.NoError(t, os.WriteFile(tokenPath, []byte("secret-worker-token-12345\n"), 0o600))

		h := newWorkerHealth(nil, nil, rt, handler.BuildInfo{Version: "test-v1"}, tokenPath)
		mux := h.Handler()

		// Missing header -> 403 even on loopback.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/internal/worker-status", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code)

		// Matching header -> 200.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/internal/worker-status", nil)
		req.RemoteAddr = "10.0.0.9:1234"
		req.Header.Set(workerHealthTokenHeader, "secret-worker-token-12345")
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		// Over-permissive token file (0644) -> fail closed 403.
		require.NoError(t, os.Chmod(tokenPath, 0o644))
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/internal/worker-status", nil)
		req.Header.Set(workerHealthTokenHeader, "secret-worker-token-12345")
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})
}

func TestProvideWorkerBackgroundRuntime_RegistersExpected7JobsAndStopsCleanly(t *testing.T) {
	cfg := &config.Config{
		ProcessMode: string(config.ProcessModeWorker),
		Gateway: config.GatewayConfig{
			Scheduling: config.GatewaySchedulingConfig{
				SlotCleanupInterval: 30 * time.Second,
			},
			UserMessageQueue: config.UserMessageQueueConfig{
				CleanupIntervalSeconds: 60,
			},
		},
	}

	concSvc, err := service.ProvideWorkerConcurrencyService(nil, cfg, nil, nil)
	require.NoError(t, err)

	rt, err := provideWorkerBackgroundRuntime(
		cfg,
		nil,
		nil,
		concSvc,
		service.ProvideWorkerUserMessageQueueService(nil, nil, cfg, nil, nil),
		service.ProvideWorkerAccountExpiryService(nil, nil, nil),
		service.ProvideWorkerIdempotencyCleanupService(nil, cfg, nil, nil),
		service.ProvideWorkerOpenAICodexVersionSyncService(nil, nil, nil, nil),
		service.ProvideWorkerClaudeCodeVersionSyncService(nil, nil, nil, nil),
		service.ProvideWorkerProxyExpiryService(nil, nil, nil),
	)
	require.NoError(t, err)

	snaps := rt.Snapshots()
	ids := make([]string, 0, len(snaps))
	for _, s := range snaps {
		ids = append(ids, s.ID)
	}
	require.Equal(t, []string{
		"concurrency-slot-cleanup",
		"user-msg-queue-cleanup",
		"openai-codex-version-sync",
		"claude-code-version-sync",
		"account-expiry",
		"idempotency-cleanup",
		"proxy-expiry",
		"ent",
		"redis",
	}, ids)

	require.NoError(t, rt.StartAll(context.Background()))
	failures := rt.StopAll(context.Background())
	require.Empty(t, failures)
}
