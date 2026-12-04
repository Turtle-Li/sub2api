package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type stubBatchDispatchRepo struct {
	OpsRepository
	summary *OpsDispatchBatchImageSummary
	calls   atomic.Int64
}

func (r *stubBatchDispatchRepo) GetBatchImageDispatchSummary(_ context.Context, _ time.Time) (*OpsDispatchBatchImageSummary, error) {
	r.calls.Add(1)
	return r.summary, nil
}

type fakeSocketFileInfo struct{ os.FileInfo }

func (fakeSocketFileInfo) Mode() os.FileMode { return os.ModeSocket }

func TestImageUpscaleMetricsRingAndPercentiles(t *testing.T) {
	m := newImageUpscaleMetrics()
	for i := 1; i <= upscaleMetricsRingCapacity+25; i++ {
		m.RecordEvent(UpscaleDispatchEvent{
			WorkClass:  "batch",
			Scale:      2,
			FinalLayer: "colab",
			Status:     "ok",
			TotalMs:    int64(i * 10),
			RouteTrace: []string{"colab:ok"},
		}, "colab_batch_overflow")
	}
	m.RecordEvent(UpscaleDispatchEvent{
		WorkClass:  "interactive",
		Scale:      2,
		FinalLayer: "none",
		Status:     "client_error",
		ErrorCode:  "COLAB_REJECTED",
		TotalMs:    50,
	}, "")
	m.RecordCircuitTrip()

	stats := m.SnapshotStats()
	if stats.TotalRequests != int64(upscaleMetricsRingCapacity+26) {
		t.Fatalf("expected total=%d, got %d", upscaleMetricsRingCapacity+26, stats.TotalRequests)
	}
	if stats.Succeeded != int64(upscaleMetricsRingCapacity+25) || stats.ClientRejected4xx != 1 || stats.Failed5xx != 0 {
		t.Fatalf("unexpected outcome counts: %+v", stats)
	}
	if stats.ByLayer["colab"] != int64(upscaleMetricsRingCapacity+25) || stats.Routes["colab_batch_overflow"] != int64(upscaleMetricsRingCapacity+25) {
		t.Fatalf("unexpected layer/route stats: %+v", stats)
	}
	if stats.ColabCircuitTrips != 1 {
		t.Fatalf("expected 1 circuit trip, got %d", stats.ColabCircuitTrips)
	}
	if stats.Latency.ColabP50Ms <= 0 || stats.Latency.ColabP95Ms < stats.Latency.ColabP50Ms {
		t.Fatalf("unexpected latency percentiles: %+v", stats.Latency)
	}

	events := m.RecentEvents(500)
	if len(events) != upscaleMetricsRingCapacity {
		t.Fatalf("expected ring capped at %d, got %d", upscaleMetricsRingCapacity, len(events))
	}
	if events[0].Status != "client_error" || events[0].ErrorCode != "COLAB_REJECTED" {
		t.Fatalf("expected newest event first, got %+v", events[0])
	}
}

func TestOpsDispatchOverviewProbesCacheAndEventsFilter(t *testing.T) {
	var miniProbes atomic.Int64
	miniSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		miniProbes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","comfy_up":true,"queue_depth":2,"worker_concurrency":1}`))
	}))
	defer miniSrv.Close()

	var colabProbes atomic.Int64
	colabSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/upscale/status" || r.Header.Get("Authorization") != "Bearer secret-dispatch-probe-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		colabProbes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"enabled":true,"driver":"colab_cli","state":"warm","active_worker":"cvs-up-abc123","in_flight":1,"queue_depth":3,"idle_remaining_sec":420.5,"session_age_sec":180.0,"cooldown_remaining_sec":0,"total_completed":19,"total_failed":1,"last_error_code":null}`))
	}))
	defer colabSrv.Close()

	cfg := &config.Config{
		ImageUpscale: config.ImageUpscaleConfig{
			Enabled:                true,
			BaseURL:                miniSrv.URL,
			APIKeyVaultRef:         "vault://secret/data/infrastructure/office-mini-upscale-api-public-key-20260928#api_key",
			VaultAgentSocket:       "/run/sub2api-upscale-vault/public.sock",
			MaxConcurrent:          1,
			MaxQueue:               8,
			AliyunEnabled:          true,
			AliyunAgentSocket:      config.ImageUpscaleAliyunHostAgentSocket,
			ColabEnabled:           true,
			ColabBaseURL:           colabSrv.URL,
			ColabTokenVaultRef:     "vault://secret/data/sub2api/colab-image-upscale#token",
			ColabAgentSocket:       config.ImageUpscaleColabHostAgentSocket,
			ColabMaxConcurrent:     1,
			ColabMaxQueue:          8,
			ColabPreferForBatch:    true,
			CentralDispatchEnabled: true,
			CentralMaxQueue:        16,
			ColabMinSavingSeconds:  12,
		},
	}

	upscaler := NewImageUpscaleService(cfg)
	upscaler.metrics.RecordEvent(UpscaleDispatchEvent{
		WorkClass:  "batch",
		Scale:      2,
		FinalLayer: "mini",
		Status:     "ok",
		Fallback:   true,
		RouteTrace: []string{"colab:COLAB_BAD_STATUS", "mini:ok"},
		TotalMs:    12340,
	}, "colab_fallback_to_mini")
	upscaler.metrics.RecordEvent(UpscaleDispatchEvent{
		WorkClass:  "batch",
		Scale:      4,
		FinalLayer: "colab",
		Status:     "ok",
		Fallback:   false,
		RouteTrace: []string{"colab:ok"},
		TotalMs:    20500,
	}, "colab_batch_overflow")

	repo := &stubBatchDispatchRepo{
		summary: &OpsDispatchBatchImageSummary{
			Available: true,
			Queue: OpsDispatchBatchImageQueue{
				Queued:           3,
				Running:          2,
				Indexing:         1,
				CompletedInRange: 14,
				FailedInRange:    1,
			},
			Providers: []OpsDispatchBatchProviderStat{
				{Provider: "gemini", JobsTotal: 10, JobsCompleted: 10, ItemsSucceeded: 40, AvgDurationMs: 9100},
			},
			RecentFailures: []OpsDispatchBatchFailureItem{
				{BatchID: "bi_fail_1", Provider: "openai", Model: "gpt-image-1", Status: "failed", ItemCount: 4, FailCount: 4, ErrorCode: "UPSTREAM_429", UpdatedAt: time.Now().UTC()},
			},
		},
	}

	opsSvc := &OpsService{cfg: cfg, opsRepo: repo}
	mon := newOpsDispatchMonitor()
	mon.client = colabSrv.Client()
	mon.upscalerFn = func(*config.Config) *ImageUpscaleService { return upscaler }
	mon.socketStat = func(string) (os.FileInfo, error) { return fakeSocketFileInfo{}, nil }
	mon.tokenLoad = func(context.Context, config.ImageUpscaleConfig) ([]byte, error) {
		return []byte("secret-dispatch-probe-token"), nil
	}
	opsSvc.dispatchMonitor = mon

	ov1, err := opsSvc.GetDispatchOverview(context.Background(), "1h")
	if err != nil {
		t.Fatalf("GetDispatchOverview failed: %v", err)
	}
	if !ov1.Upscale.Mini.Reachable || !ov1.Upscale.Mini.ComfyUp || ov1.Upscale.Mini.RemoteQueueDepth != 2 {
		t.Fatalf("unexpected mini probe: %+v", ov1.Upscale.Mini)
	}
	if !ov1.Upscale.Colab.Reachable || ov1.Upscale.Colab.PoolState != "warm" || ov1.Upscale.Colab.ActiveWorker != "cvs-up-abc123" || ov1.Upscale.Colab.RemoteTotalCompleted != 19 {
		t.Fatalf("unexpected colab probe: %+v", ov1.Upscale.Colab)
	}
	if ov1.Upscale.Dispatcher == nil || !ov1.Upscale.Dispatcher.Enabled || ov1.Upscale.Dispatcher.CentralMaxQueue != 16 || ov1.Upscale.Dispatcher.MinSavingSec != 12 {
		t.Fatalf("unexpected central dispatcher snapshot: %+v", ov1.Upscale.Dispatcher)
	}
	if !ov1.BatchImage.Available || ov1.BatchImage.Queue.Queued != 3 || len(ov1.BatchImage.Providers) != 1 {
		t.Fatalf("unexpected batch summary: %+v", ov1.BatchImage)
	}
	for _, dep := range ov1.Dependencies {
		if dep.Status != "ok" {
			t.Fatalf("expected all deps ok, got %+v", dep)
		}
	}

	// Second call within 5s must hit cache without re-probing Mini, Colab, or DB.
	ov2, err := opsSvc.GetDispatchOverview(context.Background(), "1h")
	if err != nil || ov2 != ov1 {
		t.Fatalf("expected cached overview pointer reuse")
	}
	if miniProbes.Load() != 1 || colabProbes.Load() != 1 || repo.calls.Load() != 1 {
		t.Fatalf("cache did not coalesce probes: mini=%d colab=%d repo=%d", miniProbes.Load(), colabProbes.Load(), repo.calls.Load())
	}

	// Events filter checks
	fbEvents, err := opsSvc.GetDispatchEvents(context.Background(), OpsDispatchEventsFilter{
		Domain: "upscale",
		Status: "fallback",
	})
	if err != nil || len(fbEvents.UpscaleEvents) != 1 || fbEvents.UpscaleEvents[0].FinalLayer != "mini" {
		t.Fatalf("expected 1 fallback upscale event, got err=%v events=%+v", err, fbEvents)
	}
	allEvents, err := opsSvc.GetDispatchEvents(context.Background(), OpsDispatchEventsFilter{
		Domain: "all",
	})
	if err != nil || len(allEvents.UpscaleEvents) != 2 || len(allEvents.BatchFailures) != 1 {
		t.Fatalf("unexpected all events: err=%v resp=%+v", err, allEvents)
	}
}
