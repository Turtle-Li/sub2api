package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type nonStreamTeamConcurrencyCache struct {
	service.ConcurrencyCache
	teamAcquired atomic.Int32
	teamReleased atomic.Int32
}

func (c *nonStreamTeamConcurrencyCache) AcquireUserSlot(_ context.Context, _ int64, _ int, _ string) (bool, error) {
	return true, nil
}

func (c *nonStreamTeamConcurrencyCache) ReleaseUserSlot(_ context.Context, _ int64, _ string) error {
	return nil
}

func (c *nonStreamTeamConcurrencyCache) AcquireTeamSlots(_ context.Context, _ int64, _ []service.TeamRequestScope, _ string) (bool, error) {
	c.teamAcquired.Add(1)
	return true, nil
}

func (c *nonStreamTeamConcurrencyCache) RenewTeamSlots(_ context.Context, _ int64, _ []service.TeamRequestScope, _ string) (bool, error) {
	return true, nil
}

func (c *nonStreamTeamConcurrencyCache) ReleaseTeamSlots(_ context.Context, _ int64, _ []service.TeamRequestScope, _ string) error {
	c.teamReleased.Add(1)
	return nil
}

func TestNonStreamDisconnectDrainRetainsTeamConcurrencySlotUntilSlotCtxDone(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cache := &nonStreamTeamConcurrencyCache{}
	concSvc := service.NewConcurrencyService(cache)
	helper := NewConcurrencyHelper(concSvc, SSEPingFormatClaude, time.Second)
	cfg := &config.Config{}
	cfg.Gateway.NonStreamClientDisconnectTimeout = 60
	h := &GatewayHandler{cfg: cfg, concurrencyHelper: helper}

	reqCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(reqCtx)
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
		ID:     11,
		UserID: 22,
		Team: &service.APIKeyTeamSnapshot{
			TeamID:   33,
			KeyScope: "service",
			Binding:  service.TeamScopeLimits{ConcurrencyLimit: 2},
		},
	})

	slotCtx, _, cleanup := h.prepareNonStreamDisconnectDrain(c, zap.NewNop(), false)
	streamStarted := false
	release, err := helper.AcquireUserSlotWithWaitForOwner(c, slotCtx, 22, 4, false, &streamStarted)
	require.NoError(t, err)
	require.NotNil(t, release)
	require.Equal(t, int32(1), cache.teamAcquired.Load())

	// Simulate client disconnect while the non-stream request continues draining upstream.
	cancelClient()
	time.Sleep(40 * time.Millisecond)
	require.Equal(t, int32(0), cache.teamReleased.Load(), "team slot must stay held during non-stream disconnect drain")

	// When drain finishes and handler cleanup runs, slotCtx cancels and releases the team slot.
	cleanup()
	require.Eventually(t, func() bool {
		return cache.teamReleased.Load() == 1
	}, time.Second, 10*time.Millisecond, "team slot must release when slotCtx ends")

	// Explicit deferred release must remain idempotent.
	release()
	require.Equal(t, int32(1), cache.teamReleased.Load())
}

// singleSlotConcurrencyCache tracks active user and account slots with real
// concurrency enforcement (maxConcurrency check) for video_read slot-ownership tests.
type singleSlotConcurrencyCache struct {
	service.ConcurrencyCache
	mu               sync.Mutex
	userActive       map[int64]map[string]struct{}
	acctActive       map[int64]map[string]struct{}
	acctWaitCnt      map[int64]int
	waitEnteredCh    chan struct{}
	waitEnteredOnce  sync.Once
	userReleaseCount atomic.Int32
	acctReleaseCount atomic.Int32
}

func newSingleSlotConcurrencyCache() *singleSlotConcurrencyCache {
	return &singleSlotConcurrencyCache{
		userActive:    make(map[int64]map[string]struct{}),
		acctActive:    make(map[int64]map[string]struct{}),
		acctWaitCnt:   make(map[int64]int),
		waitEnteredCh: make(chan struct{}),
	}
}

func (c *singleSlotConcurrencyCache) AcquireUserSlot(_ context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.userActive[userID] == nil {
		c.userActive[userID] = make(map[string]struct{})
	}
	if len(c.userActive[userID]) >= maxConcurrency {
		return false, nil
	}
	c.userActive[userID][requestID] = struct{}{}
	return true, nil
}

func (c *singleSlotConcurrencyCache) ReleaseUserSlot(_ context.Context, userID int64, requestID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, existed := c.userActive[userID][requestID]; existed {
		delete(c.userActive[userID], requestID)
		c.userReleaseCount.Add(1)
	}
	return nil
}

func (c *singleSlotConcurrencyCache) AcquireAccountSlot(_ context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.acctActive[accountID] == nil {
		c.acctActive[accountID] = make(map[string]struct{})
	}
	if len(c.acctActive[accountID]) >= maxConcurrency {
		return false, nil
	}
	c.acctActive[accountID][requestID] = struct{}{}
	return true, nil
}

func (c *singleSlotConcurrencyCache) ReleaseAccountSlot(_ context.Context, accountID int64, requestID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, existed := c.acctActive[accountID][requestID]; existed {
		delete(c.acctActive[accountID], requestID)
		c.acctReleaseCount.Add(1)
	}
	return nil
}

func (c *singleSlotConcurrencyCache) IncrementAccountWaitCount(_ context.Context, accountID int64, maxWait int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.acctWaitCnt[accountID] >= maxWait {
		return false, nil
	}
	c.acctWaitCnt[accountID]++
	c.waitEnteredOnce.Do(func() { close(c.waitEnteredCh) })
	return true, nil
}

func (c *singleSlotConcurrencyCache) DecrementAccountWaitCount(_ context.Context, accountID int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.acctWaitCnt[accountID] > 0 {
		c.acctWaitCnt[accountID]--
	}
	return nil
}

func TestVideoReadDisconnectRetainsUserAndAccountSlotsUntilTurnFinishes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		userID    int64 = 77
		accountID int64 = 88
	)

	cases := []struct {
		name string
		mode string // "preacquired", "fast", "queued"
	}{
		{name: "pre-acquired account slot", mode: "preacquired"},
		{name: "fast-acquired account slot", mode: "fast"},
		{name: "queued account slot", mode: "queued"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := newSingleSlotConcurrencyCache()
			concSvc := service.NewConcurrencyService(cache)
			helper := NewConcurrencyHelper(concSvc, SSEPingFormatComment, time.Second)
			h := &OpenAIGatewayHandler{
				gatewayService:    &service.OpenAIGatewayService{},
				concurrencyHelper: helper,
			}

			reqCtx, cancelClient := context.WithCancel(context.Background())
			defer cancelClient()
			slotOwnerCtx, cancelVideoSlot := context.WithCancel(context.WithoutCancel(reqCtx))
			defer cancelVideoSlot()

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(reqCtx)

			streamStarted := false
			userRelease, ok := h.acquireResponsesUserSlot(c, userID, 1, false, &streamStarted, zap.NewNop(), slotOwnerCtx)
			require.True(t, ok)
			require.NotNil(t, userRelease)

			var selection *service.AccountSelectionResult
			switch tc.mode {
			case "preacquired":
				preRes, err := concSvc.AcquireAccountSlot(context.Background(), accountID, 1)
				require.NoError(t, err)
				require.True(t, preRes.Acquired)
				selection = &service.AccountSelectionResult{
					Account:     &service.Account{ID: accountID, Platform: service.PlatformOpenAI, Concurrency: 1},
					Acquired:    true,
					ReleaseFunc: preRes.ReleaseFunc,
				}
			case "fast":
				selection = &service.AccountSelectionResult{
					Account:  &service.Account{ID: accountID, Platform: service.PlatformOpenAI, Concurrency: 1},
					Acquired: false,
					WaitPlan: &service.AccountWaitPlan{
						AccountID:      accountID,
						MaxConcurrency: 1,
						Timeout:        time.Second,
						MaxWaiting:     2,
					},
				}
			case "queued":
				// Occupy the account slot until IncrementAccountWaitCount confirms the
				// WaitPlan queue path was actually entered (no Sleep timing luck).
				blocker, err := concSvc.AcquireAccountSlot(context.Background(), accountID, 1)
				require.NoError(t, err)
				require.True(t, blocker.Acquired)
				go func() {
					select {
					case <-cache.waitEnteredCh:
						blocker.ReleaseFunc()
					case <-time.After(2 * time.Second):
						blocker.ReleaseFunc()
					}
				}()
				selection = &service.AccountSelectionResult{
					Account:  &service.Account{ID: accountID, Platform: service.PlatformOpenAI, Concurrency: 1},
					Acquired: false,
					WaitPlan: &service.AccountWaitPlan{
						AccountID:      accountID,
						MaxConcurrency: 1,
						Timeout:        2 * time.Second,
						MaxWaiting:     2,
					},
				}
			}

			accountRelease, slotRes := h.acquireResponsesAccountSlot(c, nil, "", selection, false, &streamStarted, zap.NewNop(), slotOwnerCtx)
			require.Equal(t, openAISlotAcquireOK, slotRes)
			require.NotNil(t, accountRelease)
			if tc.mode == "queued" {
				select {
				case <-cache.waitEnteredCh:
				default:
					t.Fatal("queued test case did not enter WaitPlan queue path")
				}
			}

			// Register a probe AfterFunc on reqCtx so we deterministically wait until
			// reqCtx cancellation callbacks have had a chance to run before asserting.
			clientCancelObserved := make(chan struct{})
			stopProbe := context.AfterFunc(reqCtx, func() { close(clientCancelObserved) })
			defer stopProbe()

			baseUserReleases := cache.userReleaseCount.Load()
			baseAcctReleases := cache.acctReleaseCount.Load()

			// Client disconnects while video_read inference turn is still running.
			cancelClient()
			select {
			case <-clientCancelObserved:
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for client cancellation propagation")
			}
			require.Never(t, func() bool {
				return cache.userReleaseCount.Load() > baseUserReleases || cache.acctReleaseCount.Load() > baseAcctReleases
			}, 60*time.Millisecond, 5*time.Millisecond, "slots must not release on client cancel while video_read turn is active")

			// Neither the user slot nor the account slot may be re-acquired while the turn is active.
			secondUser, err := concSvc.AcquireUserSlot(context.Background(), userID, 1)
			require.NoError(t, err)
			require.False(t, secondUser.Acquired, "user concurrency slot must remain held after video_read client disconnect")

			secondAcct, err := concSvc.AcquireAccountSlot(context.Background(), accountID, 1)
			require.NoError(t, err)
			require.False(t, secondAcct.Acquired, "account concurrency slot must remain held after video_read client disconnect")

			// Once the active video_read turn finishes and releases slots, re-acquisition succeeds immediately.
			accountRelease()
			userRelease()
			cancelVideoSlot()

			afterAcct, err := concSvc.AcquireAccountSlot(context.Background(), accountID, 1)
			require.NoError(t, err)
			require.True(t, afterAcct.Acquired, "account slot must be available after turn release")
			afterAcct.ReleaseFunc()

			afterUser, err := concSvc.AcquireUserSlot(context.Background(), userID, 1)
			require.NoError(t, err)
			require.True(t, afterUser.Acquired, "user slot must be available after turn release")
			afterUser.ReleaseFunc()
		})
	}
}

func TestVideoReadSingleTurnPartialResultMandatoryBillingOnOverflow(t *testing.T) {
	pool := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{
		WorkerCount:    1,
		QueueSize:      1,
		OverflowPolicy: "drop",
		TaskTimeout:    5 * time.Second,
	})
	defer pool.Stop()

	// Fill both the single active worker and the single queue slot so subsequent non-mandatory submits drop.
	workerStarted := make(chan struct{})
	unblockWorker := make(chan struct{})
	defer close(unblockWorker)
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, pool.Submit(func(context.Context) {
		close(workerStarted)
		<-unblockWorker
	}))
	<-workerStarted
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, pool.Submit(func(context.Context) {}))

	h := &OpenAIGatewayHandler{
		usageRecordWorkerPool: pool,
	}

	// Control: ordinary text request without TurnUsages drops under full drop pool.
	var regularRuns atomic.Int32
	h.submitOpenAIUsageRecordTask(context.Background(), &service.OpenAIForwardResult{
		Model: "gpt-5.4",
	}, func(context.Context) {
		regularRuns.Add(1)
	})
	require.Equal(t, int32(0), regularRuns.Load(), "ordinary task should drop on full drop-policy pool")

	// Partial video_read result with only 1 TurnUsages and VideoCount=0 must execute synchronously once.
	var partialVideoRuns atomic.Int32
	partialResult := &service.OpenAIForwardResult{
		Model:      "gpt-5.4",
		VideoCount: 0,
		TurnUsages: []service.OpenAIUsage{
			{InputTokens: 320, OutputTokens: 80},
		},
	}
	h.submitOpenAIUsageRecordTask(context.Background(), partialResult, func(context.Context) {
		partialVideoRuns.Add(1)
	})
	require.Equal(t, int32(1), partialVideoRuns.Load(), "single-turn billable video_read partial result must not drop on pool overflow")
}

func TestVideoReadInflightEstimateExtractsNormalizedReasoningEffortFromRawBody(t *testing.T) {
	t.Run("minimal effort stays preserved for conservative minimal+none candidate expansion", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-5.4","reasoning":{"effort":"minimal"},"input":[{"role":"user","content":"inspect video"}]}`)
		req := videoReadInflightEstimate("gpt-5.4", raw)
		require.Equal(t, "minimal", req.ReasoningEffort)
		require.True(t, req.ReasoningEffortExplicit)
	})

	t.Run("legacy reasoning.mode=pro normalizes to max", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-5.4","reasoning":{"mode":"pro"},"input":[{"role":"user","content":"inspect video"}]}`)
		req := videoReadInflightEstimate("gpt-5.4", raw)
		require.Equal(t, "max", req.ReasoningEffort)
		require.True(t, req.ReasoningEffortExplicit)
	})

	t.Run("client model suffix effort is not treated as explicit body effort", func(t *testing.T) {
		raw := []byte(`{"model":"custom-video-low","input":[{"role":"user","content":"inspect video"}]}`)
		req := videoReadInflightEstimate("custom-video-low", raw)
		require.Equal(t, "low", req.ReasoningEffort)
		require.False(t, req.ReasoningEffortExplicit)
	})
}
