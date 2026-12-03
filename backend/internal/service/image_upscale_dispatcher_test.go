//go:build unit

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func testSHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type testMemCheckpointStore struct {
	mu   sync.Mutex
	data map[string]BatchImageResultCheckpoint
}

func newTestMemCheckpointStore() *testMemCheckpointStore {
	return &testMemCheckpointStore{data: make(map[string]BatchImageResultCheckpoint)}
}

func (s *testMemCheckpointStore) key(batchID, customID, stage string) string {
	return batchID + "|" + customID + "|" + stage
}

func (s *testMemCheckpointStore) GetBatchImageCheckpoint(_ context.Context, batchID, customID, stage string) (*BatchImageResultCheckpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp, ok := s.data[s.key(batchID, customID, stage)]
	if !ok {
		return nil, nil
	}
	cpCopy := cp
	cpCopy.Data = append([]byte(nil), cp.Data...)
	return &cpCopy, nil
}

func (s *testMemCheckpointStore) ListBatchImageCheckpointIDs(_ context.Context, batchID, stage string) (map[string]struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]struct{})
	prefix := batchID + "|"
	suffix := "|" + stage
	for k := range s.data {
		if strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
			mid := strings.TrimSuffix(strings.TrimPrefix(k, prefix), suffix)
			out[mid] = struct{}{}
		}
	}
	return out, nil
}

func (s *testMemCheckpointStore) SaveBatchImageCheckpoint(_ context.Context, batchID, customID, stage string, cp BatchImageResultCheckpoint) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.key(batchID, customID, stage)
	if _, exists := s.data[k]; exists {
		return false, nil
	}
	cpCopy := cp
	cpCopy.Data = append([]byte(nil), cp.Data...)
	s.data[k] = cpCopy
	return true, nil
}

func (s *testMemCheckpointStore) BatchImageCheckpointCapacityAvailable(context.Context) (bool, error) {
	return true, nil
}

type testStreamBatchProvider struct {
	payload []byte
}

func (p *testStreamBatchProvider) Name() string                  { return BatchImageProviderOpenAI }
func (p *testStreamBatchProvider) SupportsAccount(*Account) bool { return true }
func (p *testStreamBatchProvider) Submit(context.Context, *BatchImageJob, *Account, BatchImageInput) (*BatchProviderJob, error) {
	return nil, nil
}
func (p *testStreamBatchProvider) Get(context.Context, *BatchImageJob, *Account) (*BatchProviderStatus, error) {
	return nil, nil
}
func (p *testStreamBatchProvider) Cancel(context.Context, *BatchImageJob, *Account) error { return nil }
func (p *testStreamBatchProvider) Cleanup(context.Context, *BatchImageJob, *Account, CleanupTarget) error {
	return nil
}
func (p *testStreamBatchProvider) OpenResult(context.Context, *BatchImageJob, *Account) (io.ReadCloser, string, error) {
	return io.NopCloser(bytes.NewReader(p.payload)), "output.jsonl", nil
}

func newTestCentralUpscaleService(
	t *testing.T,
	miniHandler http.HandlerFunc,
	colabFn func(context.Context, []byte, int, int, int, time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error),
	prewarmFn func(context.Context) (*colabPoolStatusSnapshot, int, error),
	statusFn func(context.Context) (*colabPoolStatusSnapshot, int, error),
	cloudFn func(context.Context, []byte, int, func() error) (*ImageUpscaleResult, error),
) *ImageUpscaleService {
	t.Helper()
	miniSrv := httptest.NewServer(miniHandler)
	t.Cleanup(miniSrv.Close)

	cfg := config.ImageUpscaleConfig{
		Enabled:                    true,
		BaseURL:                    miniSrv.URL,
		APIKeyVaultRef:             "vault://secret/data/test#key",
		VaultAgentSocket:           imageUpscaleVaultSocket,
		RequestTimeoutSeconds:      5,
		JobTimeoutSeconds:          30,
		PollIntervalMillis:         5,
		RetryMax:                   0,
		MaxConcurrent:              1,
		MaxQueue:                   8,
		MaxResultBytes:             16 * 1024 * 1024,
		ColabEnabled:               true,
		ColabMaxConcurrent:         1,
		ColabMaxQueue:              16,
		ColabRequestTimeoutSeconds: 5,
		ColabCooldownSeconds:       90,
		CentralDispatchEnabled:     true,
		CentralMaxQueue:            16,
		ColabMinSavingSeconds:      12,
		AliyunEnabled:              cloudFn != nil,
	}
	s := &ImageUpscaleService{
		cfg:                  cfg,
		httpClient:           miniSrv.Client(),
		loadAPIKey:           func(context.Context) ([]byte, error) { return []byte("mini-test-key"), nil },
		slots:                make(chan struct{}, 1),
		colabSlots:           make(chan struct{}, 1),
		failoverSourceSlots:  make(chan struct{}, 4),
		colabUpscaleDetailed: colabFn,
		colabUpscale: func(ctx context.Context, src []byte, w, h, sc int) (*ImageUpscaleResult, error) {
			res, _, err := colabFn(ctx, src, w, h, sc, 0)
			return res, err
		},
		metrics: newImageUpscaleMetrics(),
	}
	if cloudFn != nil {
		s.cloudSlots = make(chan struct{}, 1)
		s.cloudUpscale = cloudFn
	}
	s.dispatcher = newCentralUpscaleDispatcher(
		cfg, 1, 1,
		s.isColabCircuitOpen,
		s.applyRemoteColabCooldown,
		prewarmFn,
		statusFn,
	)
	s.dispatcher.prewarmPollInterval = 5 * time.Millisecond
	s.dispatcher.prewarmMaxWait = 500 * time.Millisecond
	return s
}

func testMiniOKHandler(delay time.Duration, outPNG []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/upscale":
			if delay > 0 {
				select {
				case <-time.After(delay):
				case <-r.Context().Done():
					w.WriteHeader(http.StatusRequestTimeout)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"job":{"id":"mini-job-1"}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/jobs/") && strings.HasSuffix(r.URL.Path, "/result"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(outPNG)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/jobs/"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"job":{"state":"completed","result_ready":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestCentralDispatcherMakespanThresholdAndStall(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	cfg := config.ImageUpscaleConfig{
		CentralDispatchEnabled: true,
		CentralMaxQueue:        16,
		ColabMinSavingSeconds:  12,
	}
	d := newCentralUpscaleDispatcher(
		cfg, 1, 1,
		func() bool { return false },
		nil,
		func(context.Context) (*colabPoolStatusSnapshot, int, error) { return nil, 202, nil },
		nil,
	)
	d.now = func() time.Time { return now }

	// Occupy Mini with 1 in-flight 2K task started at t=0.
	d.miniInFlight = []activeExecution{{id: 1, startedAt: now, scaleHint: 2}}

	// 1 queued 2K (total 2 images): T_mini=36s, T_hybrid=36s, saving=0s < 12s -> no prewarm.
	d.interactiveQueue = []*centralUpscaleWaiter{{scaleHint: 2, eligibleMini: true, eligibleColab: true}}
	require.False(t, d.evaluatePrewarmLocked(now, false))
	require.Equal(t, "mini_only", d.lastDecision.Action)
	require.Equal(t, 0.0, d.lastDecision.SavingSec)

	// 2 queued 2K (total 3 images): T_mini=54s, T_hybrid=46s, saving=8s < 12s -> no prewarm.
	d.interactiveQueue = append(d.interactiveQueue, &centralUpscaleWaiter{scaleHint: 2, eligibleMini: true, eligibleColab: true})
	require.False(t, d.evaluatePrewarmLocked(now, false))
	require.Equal(t, "mini_only", d.lastDecision.Action)
	require.Equal(t, 8.0, d.lastDecision.SavingSec)

	// 3 queued 2K (total 4 images): T_mini=72s, T_hybrid=54s, saving=18s >= 12s -> trigger prewarm!
	d.interactiveQueue = append(d.interactiveQueue, &centralUpscaleWaiter{scaleHint: 2, eligibleMini: true, eligibleColab: true})
	require.True(t, d.evaluatePrewarmLocked(now, false))
	require.Equal(t, "prewarm", d.lastDecision.Action)
	require.Equal(t, 18.0, d.lastDecision.SavingSec)
	require.Equal(t, int64(1), d.prewarmTriggersTotal)

	// Reset prewarm flag and verify 4K: 1 in-flight 4K + 2 queued 4K -> saving=30s >= 12s -> trigger prewarm.
	d.colabPrewarming = false
	d.miniInFlight = []activeExecution{{id: 2, startedAt: now, scaleHint: 4}}
	d.interactiveQueue = []*centralUpscaleWaiter{
		{scaleHint: 4, eligibleMini: true, eligibleColab: true},
		{scaleHint: 4, eligibleMini: true, eligibleColab: true},
	}
	require.True(t, d.evaluatePrewarmLocked(now, false))
	require.Equal(t, "prewarm", d.lastDecision.Action)
	require.Equal(t, 30.0, d.lastDecision.SavingSec)

	// Mini-only waiters (W_M, e.g., Shanghai with existing MiniJobID) never trigger prewarm.
	d.colabPrewarming = false
	d.interactiveQueue = []*centralUpscaleWaiter{
		{scaleHint: 2, eligibleMini: true, eligibleColab: false},
		{scaleHint: 2, eligibleMini: true, eligibleColab: false},
		{scaleHint: 2, eligibleMini: true, eligibleColab: false},
	}
	require.False(t, d.evaluatePrewarmLocked(now, false))

	// Stalled Mini (> max(2.5*18, 45) = 45s elapsed) with even 1 flexible waiter triggers prewarm.
	d.miniInFlight = []activeExecution{{id: 3, startedAt: now.Add(-50 * time.Second), scaleHint: 2}}
	d.interactiveQueue = []*centralUpscaleWaiter{{scaleHint: 2, eligibleMini: true, eligibleColab: true}}
	require.True(t, d.evaluatePrewarmLocked(now, false))
	require.True(t, d.lastDecision.MiniStalled)
	require.Equal(t, "prewarm", d.lastDecision.Action)
}

func TestCentralDispatcherWorkStealingInteractiveBurst(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 32)
	out2x := batchImageUpscaleTestPNG(64, 64)

	var prewarmCalls atomic.Int32
	var colabCalls atomic.Int32
	var miniCalls atomic.Int32
	warmReady := make(chan struct{})

	miniHandler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/upscale" {
			miniCalls.Add(1)
		}
		testMiniOKHandler(45*time.Millisecond, out2x)(w, r)
	}
	prewarmFn := func(context.Context) (*colabPoolStatusSnapshot, int, error) {
		if prewarmCalls.Add(1) == 1 {
			go func() {
				time.Sleep(25 * time.Millisecond)
				close(warmReady)
			}()
		}
		return &colabPoolStatusSnapshot{Enabled: true, State: "booting"}, http.StatusAccepted, nil
	}
	statusFn := func(context.Context) (*colabPoolStatusSnapshot, int, error) {
		select {
		case <-warmReady:
			return &colabPoolStatusSnapshot{Enabled: true, State: "warm", IdleRemainingSec: 180}, http.StatusOK, nil
		default:
			return &colabPoolStatusSnapshot{Enabled: true, State: "booting"}, http.StatusOK, nil
		}
	}
	colabFn := func(_ context.Context, _ []byte, w, h, scale int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
		colabCalls.Add(1)
		time.Sleep(10 * time.Millisecond)
		return &ImageUpscaleResult{Data: append([]byte(nil), out2x...), MimeType: "image/png", Width: w * scale, Height: h * scale, Scale: scale},
			colabUpscaleMeta{coldStart: false}, nil
	}

	svc := newTestCentralUpscaleService(t, miniHandler, colabFn, prewarmFn, statusFn, nil)

	const total = 8
	var wg sync.WaitGroup
	errs := make([]error, total)
	for i := range total {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.Upscale(t.Context(), source, 2)
			if err != nil {
				errs[idx] = err
				return
			}
			if res.Width != 64 || res.Height != 64 {
				errs[idx] = fmt.Errorf("unexpected dimensions %dx%d", res.Width, res.Height)
			}
		}()
	}
	wg.Wait()
	for i, err := range errs {
		require.NoError(t, err, "request %d failed", i)
	}
	require.Equal(t, int32(1), prewarmCalls.Load(), "single-flight prewarm should trigger once")
	require.Greater(t, miniCalls.Load(), int32(0), "Mini should process initial requests")
	require.Greater(t, colabCalls.Load(), int32(0), "Colab T4 should steal queued interactive requests once warm")
	require.Equal(t, int32(total), miniCalls.Load()+colabCalls.Load())

	snap := svc.DispatcherSnapshot()
	require.True(t, snap.Enabled)
	require.Zero(t, snap.CentralQueueDepth)
	require.Zero(t, snap.SourcePermitsInUse)
	require.Zero(t, snap.MiniInFlight)
	require.Zero(t, snap.ColabInFlight)
	require.True(t, snap.ColabWarmCached)
	require.Greater(t, svc.MetricsSnapshot().Routes["colab_central_steal"], int64(0))
}

func TestCentralDispatcherNonStrandingAndCircuitFallback(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 32)
	out2x := batchImageUpscaleTestPNG(64, 64)

	colabStarted := make(chan struct{})
	releaseColabFail := make(chan struct{})
	var aliyunCalls atomic.Int32

	// Mini always fails with 503 so requests must fall back to Colab -> Aliyun.
	miniFail := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	colabFn := func(_ context.Context, _ []byte, _, _, _ int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
		select {
		case <-colabStarted:
		default:
			close(colabStarted)
		}
		<-releaseColabFail
		// Trip Colab circuit with 503.
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_BAD_STATUS", http.StatusServiceUnavailable, true, nil)
	}
	cloudFn := func(_ context.Context, _ []byte, scale int, _ func() error) (*ImageUpscaleResult, error) {
		aliyunCalls.Add(1)
		return &ImageUpscaleResult{Data: append([]byte(nil), out2x...), MimeType: "image/png", Width: 64, Height: 64, Scale: scale}, nil
	}

	svc := newTestCentralUpscaleService(t, miniFail, colabFn, nil, nil, cloudFn)

	done1 := make(chan error, 1)
	done2 := make(chan error, 1)
	go func() {
		_, err := svc.Upscale(t.Context(), source, 2)
		done1 <- err
	}()
	// Wait until req1 has failed Mini and entered Colab slot.
	<-colabStarted

	// Req2 also fails Mini and requeues waiting for Colab while Colab is busy.
	go func() {
		_, err := svc.Upscale(t.Context(), source, 2)
		done2 <- err
	}()
	require.Eventually(t, func() bool {
		return svc.DispatcherSnapshot().CentralQueueRequeue == 1
	}, time.Second, 2*time.Millisecond)

	// Trip Colab circuit: req2 must NOT strand for 90s; it must immediately receive grantAliyun.
	close(releaseColabFail)
	select {
	case err := <-done1:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("req1 hung instead of falling back to Aliyun")
	}
	select {
	case err := <-done2:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("req2 stranded in central queue after Colab circuit opened")
	}
	require.Equal(t, int32(2), aliyunCalls.Load())
	snap := svc.DispatcherSnapshot()
	require.Zero(t, snap.SourcePermitsInUse)
	require.Zero(t, snap.CentralQueueDepth)
}

func TestColabErrorClassificationAndBackpressureNoCircuitTrip(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 48)
	out2x := batchImageUpscaleTestPNG(64, 96)

	// 1. Direct client classification tests.
	for _, tc := range []struct {
		name       string
		status     int
		remoteCode string
		wantCode   string
		tripsOpen  bool
	}{
		{"400 bad input is terminal", http.StatusBadRequest, "INVALID_SCALE", "COLAB_REJECTED", false},
		{"413 too large is terminal", http.StatusRequestEntityTooLarge, "SOURCE_LIMIT_EXCEEDED", "COLAB_REJECTED", false},
		{"415 unsupported is terminal", http.StatusUnsupportedMediaType, "INVALID_SOURCE_IMAGE", "COLAB_REJECTED", false},
		{"401 auth failure trips circuit", http.StatusUnauthorized, "UNAUTHORIZED", "COLAB_PROVIDER_REJECTED", true},
		{"429 rate limit trips circuit", http.StatusTooManyRequests, "", "COLAB_PROVIDER_REJECTED", true},
		{"503 backpressure does NOT trip circuit", http.StatusServiceUnavailable, "COLAB_BACKPRESSURE", "COLAB_BACKPRESSURE", false},
		{"503 low balance trips circuit", http.StatusServiceUnavailable, "COLAB_LOW_BALANCE", "COLAB_LOW_BALANCE", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.remoteCode != "" {
					w.Header().Set("X-Colab-Error", tc.remoteCode)
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			client := newColabUpscaleTestClient(t, srv.URL, srv.Client().Transport)
			_, _, err := client.upscaleDetailed(t.Context(), source, 32, 48, 2, 0)
			requireImageUpscaleError(t, err, tc.wantCode)

			svc := &ImageUpscaleService{cfg: config.ImageUpscaleConfig{ColabCooldownSeconds: 90}, metrics: newImageUpscaleMetrics()}
			svc.recordColabResult(err)
			require.Equal(t, tc.tripsOpen, svc.isColabCircuitOpen())
		})
	}

	// 2. End-to-end: warm Colab returns 401 -> trips circuit and falls back seamlessly to Mini!
	var miniHit atomic.Int32
	miniHandler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/upscale" {
			miniHit.Add(1)
		}
		testMiniOKHandler(0, out2x)(w, r)
	}
	colab401 := func(_ context.Context, _ []byte, _, _, _ int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
		return nil, colabUpscaleMeta{}, classifyColabHTTPError(http.StatusUnauthorized, "UNAUTHORIZED")
	}
	svc := newTestCentralUpscaleService(t, miniHandler, colab401, nil, nil, nil)
	// Force warm cache and occupy Mini briefly so Colab steals first, then fails 401 and falls back to Mini.
	svc.dispatcher.mu.Lock()
	svc.dispatcher.colabWarmUntil = time.Now().Add(5 * time.Minute)
	svc.dispatcher.miniInFlight = []activeExecution{{id: 99, startedAt: time.Now(), scaleHint: 2}}
	svc.dispatcher.mu.Unlock()
	go func() {
		time.Sleep(15 * time.Millisecond)
		svc.dispatcher.releaseMini(99, false)
	}()

	res, err := svc.Upscale(t.Context(), source, 2)
	require.NoError(t, err)
	require.Equal(t, 64, res.Width)
	require.Equal(t, int32(1), miniHit.Load())
	require.True(t, svc.isColabCircuitOpen())
	require.Equal(t, int64(1), svc.MetricsSnapshot().Routes["colab_fallback_to_mini"])
}

func TestCentralDispatcherPureEMAAndWarmCacheHeal(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	d := newCentralUpscaleDispatcher(
		config.ImageUpscaleConfig{CentralDispatchEnabled: true, CentralMaxQueue: 16, ColabMinSavingSeconds: 12},
		1, 1, func() bool { return false }, nil, nil, nil,
	)
	d.now = func() time.Time { return now }

	// Busy warm remote card reports idle_remaining_sec=0 with in_flight=1 -> must stay warm for 120s.
	d.mu.Lock()
	d.applyRemoteWarmStatusLocked(now, &colabPoolStatusSnapshot{State: "warm", InFlight: 1, IdleRemainingSec: 0})
	d.mu.Unlock()
	snap := d.Snapshot()
	require.True(t, snap.ColabWarmCached)
	require.InDelta(t, 120.0, snap.ColabWarmRemainingSec, 0.5)

	// Cold-start completion (coldHint=true) heals warm cache without polluting warm 2K EMA.
	initialWarm2K := d.emaColabWarm2K
	d.recordColabSuccess(2, 42*time.Second, colabUpscaleMeta{coldStart: true}, true)
	snap = d.Snapshot()
	require.InDelta(t, 540.0, snap.ColabWarmRemainingSec, 0.5)
	require.Equal(t, initialWarm2K, d.emaColabWarm2K)

	// Prewarmed slot's first warm steal (coldHint=false, remote coldStart=true) MUST update warm EMA
	// and align warm cache to X-Upscale-Idle-Remaining-Sec (respecting 3600s max session age).
	d.recordColabSuccess(2, 10*time.Second, colabUpscaleMeta{coldStart: true, hasIdleHeader: true, idleRemainingSec: 120}, false)
	expectedWarm := 0.3*10.0 + 0.7*initialWarm2K
	require.InDelta(t, expectedWarm, d.emaColabWarm2K, 0.01)
	require.InDelta(t, 110.0, d.Snapshot().ColabWarmRemainingSec, 0.5)

	// Warm completion with outlier sample (999s) is clamped to 3x EMA before smoothing.
	d.recordColabSuccess(2, 999*time.Second, colabUpscaleMeta{coldStart: false}, false)
	expectedOutlier := 0.3*(expectedWarm*3.0) + 0.7*expectedWarm
	require.InDelta(t, expectedOutlier, d.emaColabWarm2K, 0.01)

	// Warm status with zero idle remaining and zero in_flight must back off (never tight-loop prewarm).
	done, backoff := d.handlePrewarmSnapshot(&colabPoolStatusSnapshot{State: "warm", InFlight: 0, IdleRemainingSec: 0}, false)
	require.True(t, done)
	require.True(t, backoff)
	require.False(t, d.Snapshot().ColabWarmCached)
}

func TestCentralDispatcherPrewarmBackoffAndRemoteStates(t *testing.T) {
	var remoteCooldown float64
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	d := newCentralUpscaleDispatcher(
		config.ImageUpscaleConfig{CentralDispatchEnabled: true, CentralMaxQueue: 16, ColabMinSavingSeconds: 12},
		1, 1,
		func() bool { return false },
		func(sec float64) { remoteCooldown = sec },
		func(context.Context) (*colabPoolStatusSnapshot, int, error) {
			return &colabPoolStatusSnapshot{State: "booting"}, http.StatusAccepted, nil
		},
		func(context.Context) (*colabPoolStatusSnapshot, int, error) {
			return &colabPoolStatusSnapshot{State: "cooldown", CooldownRemainingSec: 75}, http.StatusOK, nil
		},
	)
	d.now = func() time.Time { return now }
	d.prewarmPollInterval = 2 * time.Millisecond
	d.prewarmMaxWait = 200 * time.Millisecond

	d.mu.Lock()
	d.colabPrewarming = true
	d.mu.Unlock()
	d.runPrewarm()

	require.Equal(t, 75.0, remoteCooldown)
	snap := d.Snapshot()
	require.False(t, snap.ColabPrewarming)
	require.False(t, snap.ColabWarmCached)
	require.InDelta(t, 30.0, snap.PrewarmBackoffSec, 0.5)
}

func TestShanghaiColabStealWriteFenceAndNoPoisonCheckpoint(t *testing.T) {
	sourcePNG := batchImageUpscaleTestPNG(32, 32)
	colabPNG := batchImageUpscaleTestPNG(64, 64)
	miniPNG := batchImageUpscaleTestPNG(64, 64)

	sourceLine := string(batchImageUpscaleTestResultLine("item-1", sourcePNG))

	runCase := func(t *testing.T, raceMutator func(slot *shanghaidelivery.Slot)) (stagedImage *shanghaidelivery.Image, putCount int, finalSaved bool, err error) {
		var mu sync.Mutex
		slotState := shanghaidelivery.Slot{}
		var puts int

		shanghaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/slots/"):
				_ = json.NewEncoder(w).Encode(slotState)
			case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/data"):
				puts++
				raw, _ := io.ReadAll(r.Body)
				sum := testSHA256Hex(raw)
				slotState.Image = &shanghaidelivery.Image{
					MimeType: "image/png", Width: 64, Height: 64, Bytes: int64(len(raw)), SHA256: sum,
				}
				_ = json.NewEncoder(w).Encode(slotState)
			default:
				w.WriteHeader(http.StatusConflict)
			}
		}))
		defer shanghaiSrv.Close()

		checkpoints := newTestMemCheckpointStore()
		_, _ = checkpoints.SaveBatchImageCheckpoint(t.Context(), "batch_sh_1", "item-1", BatchImageCheckpointSource,
			BatchImageResultCheckpoint{Data: []byte(sourceLine), MimeType: "application/json"})

		colabFn := func(_ context.Context, _ []byte, w, h, sc int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
			if raceMutator != nil {
				mu.Lock()
				raceMutator(&slotState)
				mu.Unlock()
			}
			return &ImageUpscaleResult{Data: append([]byte(nil), colabPNG...), MimeType: "image/png", Width: w * sc, Height: h * sc, Scale: sc},
				colabUpscaleMeta{coldStart: false}, nil
		}
		// Mini slot occupied so warm Colab steals cleanly.
		svc := newTestCentralUpscaleService(t, testMiniOKHandler(0, miniPNG), colabFn, nil, nil, nil)
		svc.dispatcher.mu.Lock()
		svc.dispatcher.colabWarmUntil = time.Now().Add(5 * time.Minute)
		svc.dispatcher.miniInFlight = []activeExecution{{id: 1, startedAt: time.Now(), scaleHint: 2}}
		svc.dispatcher.mu.Unlock()

		slot := &batchImageShanghaiSlot{endpoint: shanghaiSrv.URL + "/v1/slots/slot-1", id: "slot-1", client: shanghaiSrv.Client()}
		delivery := batchImageUpscaleDelivery{
			upscaler:    svc,
			writeFencer: noopBatchImageUpscaleWriteFencer{},
			checkpoints: checkpoints,
		}
		attempt := &shanghaiUpscaleAttempt{
			slot:        slot,
			batchID:     "batch_sh_1",
			writeFencer: noopBatchImageUpscaleWriteFencer{},
		}
		job := &BatchImageJob{BatchID: "batch_sh_1", ImageSize: ImageBillingSize2K}
		img, stageErr := delivery.stageShanghaiResult(t.Context(), job, "item-1", attempt)
		finalCP, _ := checkpoints.GetBatchImageCheckpoint(t.Context(), "batch_sh_1", "item-1", BatchImageCheckpointFinal)
		mu.Lock()
		gotPuts := puts
		mu.Unlock()
		return img, gotPuts, finalCP != nil, stageErr
	}

	t.Run("clean slot stages directly via PUT /data without writing final checkpoint", func(t *testing.T) {
		img, puts, finalSaved, err := runCase(t, nil)
		require.NoError(t, err)
		require.NotNil(t, img)
		require.Equal(t, 64, img.Width)
		require.Equal(t, 1, puts)
		require.False(t, finalSaved, "Colab Shanghai path must not poison BatchImageCheckpointFinal")
	})

	t.Run("concurrent Mini /prepare during Colab discards Colab bytes without PUT or final checkpoint", func(t *testing.T) {
		img, puts, finalSaved, err := runCase(t, func(slot *shanghaidelivery.Slot) {
			exp := time.Now().Add(time.Minute)
			slot.MiniExpires = &exp
		})
		require.Error(t, err)
		require.Nil(t, img)
		require.Zero(t, puts)
		require.False(t, finalSaved)
		var df *batchImageDeliveryFailure
		require.ErrorAs(t, err, &df)
		require.Equal(t, "SHANGHAI_STAGE_CONFLICT", df.code)
	})

	t.Run("concurrent Mini image upload during Colab reuses existing slot.Image", func(t *testing.T) {
		miniSum := testSHA256Hex(miniPNG)
		img, puts, finalSaved, err := runCase(t, func(slot *shanghaidelivery.Slot) {
			slot.Image = &shanghaidelivery.Image{
				MimeType: "image/png", Width: 64, Height: 64, Bytes: int64(len(miniPNG)), SHA256: miniSum,
			}
		})
		require.NoError(t, err)
		require.NotNil(t, img)
		require.Equal(t, miniSum, img.SHA256)
		require.Zero(t, puts)
		require.False(t, finalSaved)
	})

	t.Run("fresh MiniFailed slot routes exclusively to Aliyun claimCloud and never Colab", func(t *testing.T) {
		exp := time.Now().Add(time.Minute)
		slotState := shanghaidelivery.Slot{MiniExpires: &exp, MiniFailed: true}
		var cloudClaimed atomic.Int32
		shanghaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(slotState)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cloud"):
				cloudClaimed.Add(1)
				slotState.CloudClaimed = true
				w.WriteHeader(http.StatusOK)
			default:
				w.WriteHeader(http.StatusConflict)
			}
		}))
		defer shanghaiSrv.Close()

		var colabCalled atomic.Int32
		colabFn := func(_ context.Context, _ []byte, _, _, _ int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
			colabCalled.Add(1)
			return nil, colabUpscaleMeta{}, nil
		}
		var aliyunCalled atomic.Int32
		cloudFn := func(_ context.Context, _ []byte, sc int, beforePaid func() error) (*ImageUpscaleResult, error) {
			if beforePaid != nil {
				if err := beforePaid(); err != nil {
					return nil, err
				}
			}
			aliyunCalled.Add(1)
			return &ImageUpscaleResult{Data: append([]byte(nil), miniPNG...), MimeType: "image/png", Width: 64, Height: 64, Scale: sc}, nil
		}
		svc := newTestCentralUpscaleService(t, testMiniOKHandler(0, miniPNG), colabFn, nil, nil, cloudFn)
		svc.dispatcher.mu.Lock()
		svc.dispatcher.colabWarmUntil = time.Now().Add(5 * time.Minute)
		svc.dispatcher.mu.Unlock()

		slot := &batchImageShanghaiSlot{endpoint: shanghaiSrv.URL + "/v1/slots/slot-1", id: "slot-1", client: shanghaiSrv.Client()}
		attempt := &shanghaiUpscaleAttempt{slot: slot, batchID: "batch_sh_2", writeFencer: noopBatchImageUpscaleWriteFencer{}}
		res, err := svc.routeUpscale(t.Context(), imageUpscaleWorkBatch, upscaleSourceRequest{
			tier: ImageBillingSize2K, owned: true, shanghai: attempt,
		}, func(context.Context) ([]byte, error) {
			return append([]byte(nil), sourcePNG...), nil
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Zero(t, colabCalled.Load(), "MiniFailed slot must never run on Colab")
		require.Equal(t, int32(1), cloudClaimed.Load())
		require.Equal(t, int32(1), aliyunCalled.Load())
	})
}

type rowLockingBatchImageTestRepo struct {
	*fakeBatchImageRepository
	*testMemCheckpointStore
	rowMu             sync.Mutex
	rowLockContention atomic.Int32
}

type rowLockingTestPermit struct {
	repo *rowLockingBatchImageTestRepo
	once sync.Once
}

func (p *rowLockingTestPermit) Release() error {
	p.once.Do(func() { p.repo.rowMu.Unlock() })
	return nil
}

func newRowLockingBatchImageTestRepo(t *testing.T) *rowLockingBatchImageTestRepo {
	t.Helper()
	return &rowLockingBatchImageTestRepo{
		fakeBatchImageRepository: newFakeBatchImageRepository(),
		testMemCheckpointStore:   newTestMemCheckpointStore(),
	}
}

func (r *rowLockingBatchImageTestRepo) BeginBatchImageUpscaleWrite(_ context.Context, _ string) (BatchImageUpscaleWritePermit, error) {
	if !r.rowMu.TryLock() {
		r.rowLockContention.Add(1)
		r.rowMu.Lock()
	}
	return &rowLockingTestPermit{repo: r}, nil
}

func (r *rowLockingBatchImageTestRepo) SaveBatchImageCheckpoint(ctx context.Context, batchID, customID, stage string, cp BatchImageResultCheckpoint) (bool, error) {
	if !r.rowMu.TryLock() {
		r.rowLockContention.Add(1)
		r.rowMu.Lock()
	}
	defer r.rowMu.Unlock()
	return r.testMemCheckpointStore.SaveBatchImageCheckpoint(ctx, batchID, customID, stage, cp)
}

func TestBatchImageIndexerBoundedConcurrentUpscaleAndOrderedPublish(t *testing.T) {
	sourcePNG := batchImageUpscaleTestPNG(32, 32)
	out2x := batchImageUpscaleTestPNG(64, 64)

	var lines bytes.Buffer
	for i := 1; i <= 6; i++ {
		cid := fmt.Sprintf("req-%02d", i)
		lines.Write(batchImageUpscaleTestResultLine(cid, sourcePNG))
		lines.WriteByte('\n')
	}

	var activeUpscale atomic.Int32
	var peakUpscale atomic.Int32
	recordPeak := func() func() {
		cur := activeUpscale.Add(1)
		for {
			prev := peakUpscale.Load()
			if cur <= prev || peakUpscale.CompareAndSwap(prev, cur) {
				break
			}
		}
		return func() { activeUpscale.Add(-1) }
	}

	miniHandler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/upscale" {
			done := recordPeak()
			defer done()
		}
		testMiniOKHandler(35*time.Millisecond, out2x)(w, r)
	}
	colabFn := func(_ context.Context, _ []byte, w, h, scale int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
		done := recordPeak()
		defer done()
		time.Sleep(20 * time.Millisecond)
		return &ImageUpscaleResult{Data: append([]byte(nil), out2x...), MimeType: "image/png", Width: w * scale, Height: h * scale, Scale: scale},
			colabUpscaleMeta{coldStart: false}, nil
	}

	svc := newTestCentralUpscaleService(t, miniHandler, colabFn, nil, nil, nil)
	svc.dispatcher.mu.Lock()
	svc.dispatcher.colabWarmUntil = time.Now().Add(5 * time.Minute)
	svc.dispatcher.mu.Unlock()

	repo := newRowLockingBatchImageTestRepo(t)
	job := &BatchImageJob{
		BatchID:   "batch_concurrent_1",
		Provider:  BatchImageProviderOpenAI,
		Model:     "gpt-image-2.6-flare",
		ImageSize: ImageBillingSize2K,
		Status:    BatchImageJobStatusIndexing,
		ItemCount: 6,
	}
	repo.jobs[job.BatchID] = job
	initItems := make([]CreateBatchImageItemParams, 0, 6)
	for i := 1; i <= 6; i++ {
		initItems = append(initItems, CreateBatchImageItemParams{
			JobID:    job.BatchID,
			CustomID: fmt.Sprintf("req-%02d", i),
			Status:   BatchImageItemStatusPending,
		})
	}
	repo.items[job.BatchID] = initItems

	// Verify publish (BeginBatchImageUpscaleWrite + Put) is strictly single-threaded & ordered,
	// and never contends with SaveBatchImageCheckpoint on the job row lock.
	var publishOrder []string
	var publishActive atomic.Int32
	store := &scriptedBatchImageUpscalePutStore{
		batchImageUpscaleTestStore: newBatchImageUpscaleTestStore(),
		put: func(_ context.Context, key, _ string, _ io.Reader, _ int64) error {
			require.Equal(t, int32(1), publishActive.Add(1), "publish must stay single-threaded")
			defer publishActive.Add(-1)
			time.Sleep(15 * time.Millisecond) // Hold FOR UPDATE row lock across COS Put while sibling items finish upscaling
			publishOrder = append(publishOrder, key)
			return nil
		},
	}

	cfg := &config.Config{BatchImage: config.BatchImageConfig{DeliveryCOSPrefix: "batch-test"}}
	indexer := &BatchImageResultIndexer{
		Repo:               repo,
		Config:             cfg,
		Upscaler:           svc,
		UpscaleStore:       store,
		UpscaleWriteFencer: repo,
	}
	res, err := indexer.Index(t.Context(), job, &testStreamBatchProvider{payload: lines.Bytes()}, nil)
	require.NoError(t, err)
	require.Equal(t, 6, res.SuccessCount)
	require.Equal(t, 6, res.TotalCount)
	require.Equal(t, int32(2), peakUpscale.Load(), "Mini and warm Colab T4 should run in parallel within the batch")
	require.Len(t, publishOrder, 6)
	require.Zero(t, repo.rowLockContention.Load(), "SaveBatchImageCheckpoint must never contend with publish FOR UPDATE row lock")

	savedItems := repo.items[job.BatchID]
	require.Len(t, savedItems, 6)
	for i := range 6 {
		require.Equal(t, fmt.Sprintf("req-%02d", i+1), savedItems[i].CustomID)
		require.Equal(t, BatchImageItemStatusSuccess, savedItems[i].Status)
	}
}

func TestOpenAIImagesResponseConcurrentUpscaleDeterministicOrder(t *testing.T) {
	src := batchImageUpscaleTestPNG(32, 32)
	b64Src := base64.StdEncoding.EncodeToString(src)
	body := fmt.Sprintf(`{"created":1,"data":[{"b64_json":%q},{"b64_json":%q},{"b64_json":%q},{"b64_json":%q}]}`, b64Src, b64Src, b64Src, b64Src)

	out2x := batchImageUpscaleTestPNG(64, 64)
	colabFn := func(_ context.Context, _ []byte, w, h, scale int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
		time.Sleep(15 * time.Millisecond)
		return &ImageUpscaleResult{Data: append([]byte(nil), out2x...), MimeType: "image/png", Width: w * scale, Height: h * scale, Scale: scale},
			colabUpscaleMeta{coldStart: false}, nil
	}
	svc := newTestCentralUpscaleService(t, testMiniOKHandler(20*time.Millisecond, out2x), colabFn, nil, nil, nil)
	svc.dispatcher.mu.Lock()
	svc.dispatcher.colabWarmUntil = time.Now().Add(5 * time.Minute)
	svc.dispatcher.mu.Unlock()

	gw := &OpenAIGatewayService{imageUpscaler: svc}
	rewritten, err := gw.upscaleOpenAIImagesResponse(t.Context(), nil, &OpenAIImagesRequest{Size: "2K", N: 4}, []byte(body))
	require.NoError(t, err)
	require.Equal(t, "64x64", gjson.GetBytes(rewritten, "size").String())
	for i := range 4 {
		require.Equal(t, "64x64", gjson.GetBytes(rewritten, fmt.Sprintf("data.%d.size", i)).String())
		require.NotEmpty(t, gjson.GetBytes(rewritten, fmt.Sprintf("data.%d.b64_json", i)).String())
	}
}

func TestCentralDispatchRollbackSwitch(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 32)
	out2x := batchImageUpscaleTestPNG(64, 64)
	colabFn := func(_ context.Context, _ []byte, w, h, scale int, _ time.Duration) (*ImageUpscaleResult, colabUpscaleMeta, error) {
		return &ImageUpscaleResult{Data: append([]byte(nil), out2x...), MimeType: "image/png", Width: w * scale, Height: h * scale, Scale: scale},
			colabUpscaleMeta{}, nil
	}
	svc := newTestCentralUpscaleService(t, testMiniOKHandler(0, out2x), colabFn, nil, nil, nil)
	svc.cfg.CentralDispatchEnabled = false
	require.False(t, svc.DispatcherSnapshot().Enabled)

	res, err := svc.Upscale(t.Context(), source, 2)
	require.NoError(t, err)
	require.Equal(t, 64, res.Width)
}
