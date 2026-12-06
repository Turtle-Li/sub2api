package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/stretchr/testify/require"
)

type phase4FakeLeaderLock struct {
	mu       sync.Mutex
	acquired bool
	err      error
	keys     []string
	released int
}

func (f *phase4FakeLeaderLock) TryAcquireLeaderLock(_ context.Context, key, _ string, _ time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	if f.err != nil {
		return false, f.err
	}
	return f.acquired, nil
}

func (f *phase4FakeLeaderLock) ReleaseLeaderLock(_ context.Context, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released++
	return nil
}

type phase4ConcurrencyCacheSpy struct {
	ConcurrencyCache
	staleCleanupCalls   atomic.Int64
	expiredCleanupCalls atomic.Int64
	verifyErr           error
	verifyCalls         atomic.Int64
}

func (c *phase4ConcurrencyCacheSpy) VerifyClusterSlotTTL(_ context.Context) error {
	c.verifyCalls.Add(1)
	return c.verifyErr
}

func (c *phase4ConcurrencyCacheSpy) CleanupStaleProcessSlots(_ context.Context, _ string) error {
	c.staleCleanupCalls.Add(1)
	return nil
}

func (c *phase4ConcurrencyCacheSpy) CleanupExpiredAccountSlotKeys(_ context.Context) error {
	c.expiredCleanupCalls.Add(1)
	return nil
}

type phase4UMQCacheSpy struct {
	reconcileCalls atomic.Int64
}

func (c *phase4UMQCacheSpy) AcquireLock(_ context.Context, _ int64, _ string, _ int) (bool, error) {
	return true, nil
}
func (c *phase4UMQCacheSpy) ReleaseLock(_ context.Context, _ int64, _ string) (bool, error) {
	return true, nil
}
func (c *phase4UMQCacheSpy) GetLastCompletedMs(_ context.Context, _ int64) (int64, error) {
	return 0, nil
}
func (c *phase4UMQCacheSpy) GetCurrentTimeMs(_ context.Context) (int64, error) { return 0, nil }
func (c *phase4UMQCacheSpy) ReconcileExpiredLockCandidates(_ context.Context, _ int) (int, error) {
	c.reconcileCalls.Add(1)
	return 0, nil
}

type phase4AccountRepoSpy struct {
	AccountRepository
	pauseCalls atomic.Int64
}

func (r *phase4AccountRepoSpy) AutoPauseExpiredAccounts(_ context.Context, _ time.Time) (int64, error) {
	r.pauseCalls.Add(1)
	return 1, nil
}

type phase4IdempotencyRepoSpy struct {
	IdempotencyRepository
	deleteCalls atomic.Int64
}

func (r *phase4IdempotencyRepoSpy) DeleteExpired(_ context.Context, _ time.Time, _ int) (int64, error) {
	r.deleteCalls.Add(1)
	return 2, nil
}

type phase4ProxyRepoSpy struct {
	ProxyRepository
	sweepCalls atomic.Int64
}

func (r *phase4ProxyRepoSpy) SweepExpiredProxies(_ context.Context, _ time.Time) (int64, error) {
	r.sweepCalls.Add(1)
	return 1, nil
}

type phase4AuditLogRepoSpy struct {
	AuditLogRepository
	deleteBeforeCalls atomic.Int64
}

func (r *phase4AuditLogRepoSpy) DeleteBefore(_ context.Context, _ time.Time, _ int) (int64, error) {
	r.deleteBeforeCalls.Add(1)
	return 0, nil
}

type phase4SettingRepoStub struct {
	SettingRepository
	mu     sync.Mutex
	values map[string]string
}

func (r *phase4SettingRepoStub) Get(_ context.Context, key string) (*Setting, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.values[key]
	if !ok {
		return nil, ErrSettingNotFound
	}
	return &Setting{Key: key, Value: v}, nil
}

func (r *phase4SettingRepoStub) GetValue(ctx context.Context, key string) (string, error) {
	s, err := r.Get(ctx, key)
	if err != nil {
		return "", err
	}
	return s.Value, nil
}

func (r *phase4SettingRepoStub) Set(_ context.Context, key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.values == nil {
		r.values = make(map[string]string)
	}
	r.values[key] = value
	return nil
}

func (r *phase4SettingRepoStub) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type phase4GitHubClientStub struct {
	GitHubReleaseClient
	release     *GitHubRelease
	latestErr   error
	recentErr   error
	calls       atomic.Int64
	blockUntil  <-chan struct{}
	ctxCanceled atomic.Bool
}

func (c *phase4GitHubClientStub) FetchLatestRelease(ctx context.Context, _ string) (*GitHubRelease, error) {
	c.calls.Add(1)
	if c.blockUntil != nil {
		select {
		case <-ctx.Done():
			c.ctxCanceled.Store(true)
			return nil, ctx.Err()
		case <-c.blockUntil:
		}
	}
	if c.latestErr != nil {
		return nil, c.latestErr
	}
	return c.release, nil
}

func (c *phase4GitHubClientStub) FetchRecentReleases(ctx context.Context, _ string, _ int) ([]*GitHubRelease, error) {
	c.calls.Add(1)
	if c.blockUntil != nil {
		select {
		case <-ctx.Done():
			c.ctxCanceled.Store(true)
			return nil, ctx.Err()
		case <-c.blockUntil:
		}
	}
	if c.recentErr != nil {
		return nil, c.recentErr
	}
	if c.release == nil {
		return nil, nil
	}
	return []*GitHubRelease{c.release}, nil
}

func writeBackgroundStateFile(t *testing.T, state string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "background-state")
	require.NoError(t, os.WriteFile(path, []byte(state+"\n"), 0o600))
	t.Setenv(runtimegate.StateFileEnv, path)
	return path
}

func TestPhase4_C1_ConcurrencyProviderNeverPrefixSweepsAndHonorsRole(t *testing.T) {
	t.Setenv(runtimegate.StateFileEnv, "")
	runtimegate.SetProcessActive(true)

	// Gateway mode: never calls CleanupStaleProcessSlots, never starts slot cleanup worker,
	// and never mutates runtimegate.SharedWorkAllowed() (C2).
	gwCache := &phase4ConcurrencyCacheSpy{}
	gwCfg := &config.Config{
		ProcessMode: string(config.ProcessModeGateway),
		Gateway: config.GatewayConfig{
			Scheduling: config.GatewaySchedulingConfig{SlotCleanupInterval: 15 * time.Millisecond},
		},
	}
	gwLock := &phase4FakeLeaderLock{acquired: true}
	gwSvc, err := ProvidePhase4ConcurrencyService(gwCache, nil, gwCfg, gwLock, nil)
	require.NoError(t, err)
	defer gwSvc.StopSlotCleanupWorker()

	time.Sleep(50 * time.Millisecond)
	require.EqualValues(t, 1, gwCache.verifyCalls.Load(), "C-1: gateway startup must verify cluster slot TTL contract")
	require.Zero(t, gwCache.staleCleanupCalls.Load(), "C1: startup must never prefix-sweep peer slots")
	require.Zero(t, gwCache.expiredCleanupCalls.Load(), "gateway mode must not start migrated slot cleanup worker")
	require.True(t, runtimegate.SharedWorkAllowed(), "C2: gateway role must not disable runtimegate.SharedWorkAllowed")

	// All mode: still never calls CleanupStaleProcessSlots, DOES start gated slot cleanup worker.
	allCache := &phase4ConcurrencyCacheSpy{}
	allCfg := &config.Config{
		ProcessMode: string(config.ProcessModeAll),
		Gateway: config.GatewayConfig{
			Scheduling: config.GatewaySchedulingConfig{SlotCleanupInterval: 15 * time.Millisecond},
		},
	}
	allLock := &phase4FakeLeaderLock{acquired: true}
	allSvc, err := ProvidePhase4ConcurrencyService(allCache, nil, allCfg, allLock, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return allCache.expiredCleanupCalls.Load() >= 1
	}, time.Second, 10*time.Millisecond)
	allSvc.StopSlotCleanupWorker()
	require.Zero(t, allCache.staleCleanupCalls.Load(), "C1: all mode must never prefix-sweep peer slots")
	require.GreaterOrEqual(t, allLock.released, 1)

	// C-1 fail-closed startup when cluster slot TTL mismatches (including restricted standby!).
	mismatchCache := &phase4ConcurrencyCacheSpy{verifyErr: errors.New("cluster slot TTL mismatch")}
	_, err = ProvidePhase4ConcurrencyService(mismatchCache, nil, allCfg, allLock, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "cluster slot TTL mismatch")

	standbyCfg := &config.Config{
		ProcessMode: string(config.ProcessModeGateway),
		Gateway: config.GatewayConfig{
			OpenAIStandby: config.OpenAIStandbyConfig{Enabled: true, AccountIDs: []int64{1}},
		},
	}
	_, err = ProvidePhase4ConcurrencyService(mismatchCache, nil, standbyCfg, allLock, nil)
	require.Error(t, err, "C-1: restricted standby startup MUST NOT bypass cluster slot TTL verification")
	require.Contains(t, err.Error(), "cluster slot TTL mismatch")

	_, err = ProvideWorkerConcurrencyService(mismatchCache, allCfg, allLock, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "cluster slot TTL mismatch")
}

func TestPhase4_UMQCleanupHonorsRoleGateLockAndBlockingStop(t *testing.T) {
	t.Setenv(runtimegate.StateFileEnv, "")
	runtimegate.SetProcessActive(true)

	// Gateway mode must not start UMQ cleanup worker.
	gwCache := &phase4UMQCacheSpy{}
	gwCfg := &config.Config{
		ProcessMode: string(config.ProcessModeGateway),
		Gateway: config.GatewayConfig{
			UserMessageQueue: config.UserMessageQueueConfig{CleanupIntervalSeconds: 1},
		},
	}
	gwSvc := ProvidePhase4UserMessageQueueService(gwCache, nil, gwCfg, &phase4FakeLeaderLock{acquired: true}, nil)
	gwSvc.Stop()
	require.Zero(t, gwCache.reconcileCalls.Load())

	// Worker/all: standby state blocks execution; peer-held lock blocks execution; active + acquired runs.
	cache := &phase4UMQCacheSpy{}
	svc := NewUserMessageQueueService(cache, nil, &config.UserMessageQueueConfig{})
	lock := &phase4FakeLeaderLock{acquired: true}
	svc.SetCleanupLeaderLock(lock, nil, 30*time.Second)

	writeBackgroundStateFile(t, runtimegate.StateStandby)
	svc.runCleanupOnce(context.Background())
	require.Zero(t, cache.reconcileCalls.Load(), "standby must not run UMQ cleanup")

	writeBackgroundStateFile(t, runtimegate.StateActive)
	lock.acquired = false
	svc.runCleanupOnce(context.Background())
	require.Zero(t, cache.reconcileCalls.Load(), "lock held by peer must skip UMQ cleanup")

	lock.err = errors.New("redis unavailable")
	svc.runCleanupOnce(context.Background())
	require.Zero(t, cache.reconcileCalls.Load(), "redis lock error must fail closed")

	lock.err = nil
	lock.acquired = true
	var observed atomic.Int64
	svc.SetCleanupObserver(func(outcome string, err error) {
		if outcome == "success" && err == nil {
			observed.Add(1)
		}
	})
	svc.StartCleanupWorker(15 * time.Millisecond)
	require.Eventually(t, func() bool {
		return cache.reconcileCalls.Load() >= 1 && observed.Load() >= 1
	}, time.Second, 10*time.Millisecond)
	svc.Stop()
}

func TestPhase4_H4_HardenedWorkersHonorGateAndLeaderLock(t *testing.T) {
	runtimegate.SetProcessActive(true)

	t.Run("AccountExpiry", func(t *testing.T) {
		repo := &phase4AccountRepoSpy{}
		svc := NewAccountExpiryService(repo, time.Minute)
		lock := &phase4FakeLeaderLock{acquired: true}
		svc.SetLeaderLock(lock, nil)

		writeBackgroundStateFile(t, runtimegate.StateStandby)
		svc.runOnce()
		require.Zero(t, repo.pauseCalls.Load())

		writeBackgroundStateFile(t, runtimegate.StateActive)
		lock.acquired = false
		svc.runOnce()
		require.Zero(t, repo.pauseCalls.Load())

		lock.acquired = true
		svc.runOnce()
		require.EqualValues(t, 1, repo.pauseCalls.Load())
	})

	t.Run("IdempotencyCleanup", func(t *testing.T) {
		repo := &phase4IdempotencyRepoSpy{}
		svc := NewIdempotencyCleanupService(repo, &config.Config{})
		lock := &phase4FakeLeaderLock{acquired: true}
		svc.SetLeaderLock(lock, nil)

		writeBackgroundStateFile(t, runtimegate.StateStandby)
		svc.cleanupOnce()
		require.Zero(t, repo.deleteCalls.Load())

		writeBackgroundStateFile(t, runtimegate.StateActive)
		lock.err = errors.New("redis partition")
		svc.cleanupOnce()
		require.Zero(t, repo.deleteCalls.Load())

		lock.err = nil
		svc.Start()
		require.Eventually(t, func() bool {
			return repo.deleteCalls.Load() >= 1
		}, time.Second, 10*time.Millisecond)
		svc.Stop()
	})

	t.Run("ClaudeAndCodexVersionSyncWithNilSettingService", func(t *testing.T) {
		writeBackgroundStateFile(t, runtimegate.StateActive)
		settings := &phase4SettingRepoStub{values: map[string]string{}}

		claudeGH := &phase4GitHubClientStub{release: &GitHubRelease{TagName: "v9.9.9"}}
		claudeSvc := ProvideWorkerClaudeCodeVersionSyncService(settings, claudeGH, &phase4FakeLeaderLock{acquired: true}, nil)
		// Standby skips even initial sync check.
		writeBackgroundStateFile(t, runtimegate.StateStandby)
		claudeSvc.runInitial()
		require.Zero(t, claudeGH.calls.Load())

		writeBackgroundStateFile(t, runtimegate.StateActive)
		claudeSvc.runOnce()
		require.Equal(t, "9.9.9", settings.values[SettingKeyClaudeCodeClientVersionSynced])

		codexGH := &phase4GitHubClientStub{release: &GitHubRelease{TagName: "rust-v9.9.9"}}
		codexSvc := ProvideWorkerOpenAICodexVersionSyncService(settings, codexGH, &phase4FakeLeaderLock{acquired: true}, nil)
		codexSvc.runOnce()
		require.Equal(t, "9.9.9", settings.values[SettingKeyOpenAICodexClientVersionSynced])
	})

	t.Run("AuditLogRetentionGatedAndSplit", func(t *testing.T) {
		repo := &phase4AuditLogRepoSpy{}
		settings := &phase4SettingRepoStub{values: map[string]string{
			SettingKeyAuditLogRetentionDays: "7",
		}}
		settingSvc := NewSettingService(settings, &config.Config{})
		svc := NewAuditLogService(repo, settingSvc)
		lock := &phase4FakeLeaderLock{acquired: true}
		svc.SetRetentionLeaderLock(lock, nil)

		writeBackgroundStateFile(t, runtimegate.StateStandby)
		svc.runRetentionOnce()
		require.Zero(t, repo.deleteBeforeCalls.Load())

		writeBackgroundStateFile(t, runtimegate.StateActive)
		lock.acquired = false
		svc.runRetentionOnce()
		require.Zero(t, repo.deleteBeforeCalls.Load())

		lock.acquired = true
		svc.runRetentionOnce()
		require.EqualValues(t, 1, repo.deleteBeforeCalls.Load())

		// Split StartWriter works independently without retention.
		svc.StartWriter()
		svc.Stop()
	})

	t.Run("GatewayModeSkipsMigratedProviders", func(t *testing.T) {
		writeBackgroundStateFile(t, runtimegate.StateActive)
		gwCfg := &config.Config{ProcessMode: string(config.ProcessModeGateway)}
		lock := &phase4FakeLeaderLock{acquired: true}

		accRepo := &phase4AccountRepoSpy{}
		accSvc := ProvidePhase4AccountExpiryService(accRepo, gwCfg, lock, nil)
		defer accSvc.Stop()

		idemRepo := &phase4IdempotencyRepoSpy{}
		idemSvc := ProvidePhase4IdempotencyCleanupService(idemRepo, gwCfg, lock, nil)
		defer idemSvc.Stop()

		proxyRepo := &phase4ProxyRepoSpy{}
		proxySvc := ProvidePhase4ProxyExpiryService(proxyRepo, gwCfg, lock, nil)
		defer proxySvc.Stop()

		time.Sleep(40 * time.Millisecond)
		require.Zero(t, accRepo.pauseCalls.Load(), "gateway must not start account-expiry")
		require.Zero(t, idemRepo.deleteCalls.Load(), "gateway must not start idempotency-cleanup")
		require.Zero(t, proxyRepo.sweepCalls.Load(), "gateway must not start proxy-expiry")
	})
}

func TestPhase4_M3_StrictLocklessFailClosedAndObserverAccuracy(t *testing.T) {
	writeBackgroundStateFile(t, runtimegate.StateActive)
	runtimegate.SetProcessActive(true)

	t.Run("StrictLocklessFailClosed_NoBackendNeverExecutes", func(t *testing.T) {
		accRepo := &phase4AccountRepoSpy{}
		accSvc := NewAccountExpiryService(accRepo, time.Minute)
		accSvc.SetLeaderLock(nil, nil)
		var outcome string
		accSvc.SetObserver(func(o string, _ error) { outcome = o })
		accSvc.runOnce()
		require.Zero(t, accRepo.pauseCalls.Load(), "M-3: strict lockless service must fail closed when both cache and db are nil")
		require.Equal(t, string(lockOutcomeUnconfigured), outcome)

		umqCache := &phase4UMQCacheSpy{}
		umqSvc := NewUserMessageQueueService(umqCache, nil, &config.UserMessageQueueConfig{})
		umqSvc.SetCleanupLeaderLock(nil, nil, 30*time.Second)
		var umqOutcome string
		umqSvc.SetCleanupObserver(func(o string, _ error) { umqOutcome = o })
		umqSvc.runCleanupOnce(context.Background())
		require.Zero(t, umqCache.reconcileCalls.Load())
		require.Equal(t, string(lockOutcomeUnconfigured), umqOutcome)
	})

	t.Run("VersionSyncFetchFailureReportsErrorNotSuccess", func(t *testing.T) {
		settings := &phase4SettingRepoStub{values: map[string]string{}}
		lock := &phase4FakeLeaderLock{acquired: true}

		codexGH := &phase4GitHubClientStub{
			latestErr: errors.New("github 502"),
			recentErr: errors.New("github fallback 503"),
		}
		codexSvc := ProvideWorkerOpenAICodexVersionSyncService(settings, codexGH, lock, nil)
		var codexOutcome string
		var codexErr error
		codexSvc.SetObserver(func(o string, err error) {
			codexOutcome = o
			codexErr = err
		})
		codexSvc.runOnce()
		require.Equal(t, "error", codexOutcome)
		require.Error(t, codexErr)

		claudeGH := &phase4GitHubClientStub{
			latestErr: errors.New("github 502"),
			recentErr: errors.New("github fallback 503"),
		}
		claudeSvc := ProvideWorkerClaudeCodeVersionSyncService(settings, claudeGH, lock, nil)
		var claudeOutcome string
		var claudeErr error
		claudeSvc.SetObserver(func(o string, err error) {
			claudeOutcome = o
			claudeErr = err
		})
		claudeSvc.runOnce()
		require.Equal(t, "error", claudeOutcome)
		require.Error(t, claudeErr)
	})

	t.Run("StopCancelsInFlightSlowWorkerCallPromptly", func(t *testing.T) {
		settings := &phase4SettingRepoStub{values: map[string]string{}}
		lock := &phase4FakeLeaderLock{acquired: true}
		blockCh := make(chan struct{})
		defer close(blockCh)

		gh := &phase4GitHubClientStub{blockUntil: blockCh}
		svc := NewOpenAICodexVersionSyncService(settings, nil, gh, time.Hour)
		svc.SetLeaderLock(lock, nil)
		svc.Start()
		require.Eventually(t, func() bool {
			return gh.calls.Load() >= 1
		}, time.Second, 5*time.Millisecond)

		start := time.Now()
		svc.Stop()
		require.Less(t, time.Since(start), 2*time.Second, "H-3: Stop must cancel in-flight worker call promptly instead of waiting 30s timeout")
		require.True(t, gh.ctxCanceled.Load(), "in-flight GitHub request context must be canceled by Stop")
	})

	t.Run("RewardsExpiryLockAndSplitShutdownOrdering", func(t *testing.T) {
		// 1. Strict lockless fail-closed & standby skip on runExpiryCycle (db is nil; reaching SweepExpired would panic).
		s := newRewardsService(nil, nil, nil, nil)
		s.SetExpiryLeaderLock(nil, nil)
		lastPrune := ""
		require.NotPanics(t, func() {
			s.runExpiryCycle(context.Background(), &lastPrune)
		})

		lock := &phase4FakeLeaderLock{acquired: false}
		s.SetExpiryLeaderLock(lock, nil)
		require.NotPanics(t, func() {
			s.runExpiryCycle(context.Background(), &lastPrune)
		})

		// 2. H-4 split shutdown: StopBackgroundLoops stops expiryLoop while keeping RemoteCardDropSink open until StopCardDropSink.
		extCfg := config.ExtBridgeConfig{
			Enabled:       true,
			TargetBaseURL: "http://127.0.0.1:1",
			TimeoutSec:    1,
			Modules:       map[string]config.ExtBridgeModuleConfig{"rewards": {State: "ext"}},
		}
		sink, err := newRemoteCardDropSink(s, extCfg)
		require.NoError(t, err)
		s.remoteCards = sink
		s.startExpiryLoop()

		s.StopBackgroundLoops()
		select {
		case <-s.done:
		default:
			t.Fatal("StopBackgroundLoops must wait for expiryLoop completion")
		}
		sink.mu.RLock()
		closedAfterLoops := sink.closed
		sink.mu.RUnlock()
		require.False(t, closedAfterLoops, "H-4: StopBackgroundLoops must keep RemoteCardDropSink open while usage workers drain")

		s.StopCardDropSink()
		sink.mu.RLock()
		closedAfterSink := sink.closed
		sink.mu.RUnlock()
		require.True(t, closedAfterSink, "H-4: StopCardDropSink must close RemoteCardDropSink in StagePreInfra")
	})

	t.Run("M4_CrossProcessVersionSyncCacheTTLContract", func(t *testing.T) {
		// M-4 contract: worker writes synced versions to PostgreSQL settings without
		// a Gateway SettingService handle; Gateway's in-process cache TTL is strictly
		// bounded to 60s so version updates naturally converge within <=60s across processes
		// without calling Invalidate* manually.
		require.Equal(t, 60*time.Second, openAICodexClientVersionCacheTTL)
		require.Equal(t, 60*time.Second, claudeCodeClientVersionCacheTTL)

		settingsRepo := &phase4SettingRepoStub{values: map[string]string{
			SettingKeyOpenAICodexClientVersionSynced: "8.8.8",
			SettingKeyClaudeCodeClientVersionSynced:  "8.8.8",
		}}
		gatewaySettings := NewSettingService(settingsRepo, &config.Config{})
		lock := &phase4FakeLeaderLock{acquired: true}

		// Warm Gateway's in-process caches with the old version.
		require.Equal(t, "8.8.8", gatewaySettings.GetOpenAICodexClientVersion(context.Background()))
		require.Equal(t, "8.8.8", gatewaySettings.GetClaudeCodeClientVersion(context.Background()))

		// Worker updates shared repository with nil SettingService (no cross-process invalidation).
		codexGH := &phase4GitHubClientStub{release: &GitHubRelease{TagName: "rust-v9.9.9"}}
		codexWorker := ProvideWorkerOpenAICodexVersionSyncService(settingsRepo, codexGH, lock, nil)
		require.True(t, codexWorker.HasStrictLeaderLock())
		codexWorker.runOnce()

		claudeGH := &phase4GitHubClientStub{release: &GitHubRelease{TagName: "v9.9.9"}}
		claudeWorker := ProvideWorkerClaudeCodeVersionSyncService(settingsRepo, claudeGH, lock, nil)
		require.True(t, claudeWorker.HasStrictLeaderLock())
		claudeWorker.runOnce()

		// Within the 60s cache window, Gateway still serves its warm cached value.
		require.Equal(t, "8.8.8", gatewaySettings.GetOpenAICodexClientVersion(context.Background()))
		require.Equal(t, "8.8.8", gatewaySettings.GetClaudeCodeClientVersion(context.Background()))

		// Simulate 60s cache TTL expiry without calling Invalidate* and verify natural convergence.
		past := time.Now().Add(-time.Second).UnixNano()
		if cur, ok := gatewaySettings.openAICodexVersionCache.Load().(*cachedOpenAICodexClientVersion); ok && cur != nil {
			gatewaySettings.openAICodexVersionCache.Store(&cachedOpenAICodexClientVersion{
				version:   cur.version,
				expiresAt: past,
			})
		}
		if cur, ok := gatewaySettings.claudeCodeVersionCache.Load().(*cachedClaudeCodeClientVersion); ok && cur != nil {
			gatewaySettings.claudeCodeVersionCache.Store(&cachedClaudeCodeClientVersion{
				version:   cur.version,
				expiresAt: past,
			})
		}
		require.Equal(t, "9.9.9", gatewaySettings.GetOpenAICodexClientVersion(context.Background()))
		require.Equal(t, "9.9.9", gatewaySettings.GetClaudeCodeClientVersion(context.Background()))
	})
}

type phase4DeferredAccountRepoSpy struct {
	AccountRepository
	mu             sync.Mutex
	inFlight       atomic.Int32
	maxConcurrent  atomic.Int32
	calls          int
	firstStarted   chan struct{}
	releaseFirst   chan struct{}
	firstErr       error
	flushedBatches []map[int64]time.Time
}

func (r *phase4DeferredAccountRepoSpy) BatchUpdateLastUsed(_ context.Context, updates map[int64]time.Time) error {
	cur := r.inFlight.Add(1)
	defer r.inFlight.Add(-1)
	for {
		prev := r.maxConcurrent.Load()
		if cur <= prev || r.maxConcurrent.CompareAndSwap(prev, cur) {
			break
		}
	}

	r.mu.Lock()
	r.calls++
	callNum := r.calls
	copied := make(map[int64]time.Time, len(updates))
	for k, v := range updates {
		copied[k] = v
	}
	r.flushedBatches = append(r.flushedBatches, copied)
	r.mu.Unlock()

	if callNum == 1 && r.firstStarted != nil {
		close(r.firstStarted)
		<-r.releaseFirst
		return r.firstErr
	}
	return nil
}

func TestPhase4_DeferredService_StopWaitsForInFlightFlushAndSerializesFinalDrain(t *testing.T) {
	tw, err := NewTimingWheelService()
	require.NoError(t, err)
	tw.Start()
	defer tw.Stop()

	repo := &phase4DeferredAccountRepoSpy{
		firstStarted: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		firstErr:     errors.New("transient db timeout"),
	}
	svc := NewDeferredService(repo, tw, time.Hour)
	svc.Start()

	// Seed an initial update and trigger an in-flight scheduled flush callback.
	svc.ScheduleLastUsedUpdate(42)
	scheduledDone := make(chan struct{})
	go func() {
		defer close(scheduledDone)
		svc.flushLastUsed()
	}()
	<-repo.firstStarted

	// While the first flush is in flight, a newer update arrives and Stop() is called.
	svc.ScheduleLastUsedUpdate(42)
	newestVal, ok := svc.lastUsedUpdates.Load(int64(42))
	require.True(t, ok)
	newestTS, ok := newestVal.(time.Time)
	require.True(t, ok)

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		svc.Stop()
	}()

	// Stop() MUST wait until the in-flight scheduled flush completes.
	select {
	case <-stopDone:
		t.Fatal("DeferredService.Stop returned before in-flight scheduled flush completed")
	case <-time.After(30 * time.Millisecond):
	}

	close(repo.releaseFirst)
	<-scheduledDone
	<-stopDone

	require.Equal(t, int32(1), repo.maxConcurrent.Load(), "scheduled flush and Stop final flush must never execute concurrently")
	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.Equal(t, 2, len(repo.flushedBatches))
	require.True(t, repo.flushedBatches[1][42].Equal(newestTS),
		"failed earlier flush must not overwrite newer scheduled last_used timestamp")
}

func TestPhase4_DeferredService_M3LoadAndDeleteAndM4FinalFlushErrorPropagation(t *testing.T) {
	t.Run("M3 concurrent ScheduleLastUsedUpdate during flush never drops latest timestamp", func(t *testing.T) {
		tw, err := NewTimingWheelService()
		require.NoError(t, err)
		tw.Start()
		defer tw.Stop()

		repo := &phase4DeferredAccountRepoSpy{}
		svc := NewDeferredService(repo, tw, time.Hour)
		svc.Start()

		// Interleave concurrent ScheduleLastUsedUpdate and flushLastUsed across many rounds.
		stopCh := make(chan struct{})
		var flusherWG sync.WaitGroup
		flusherWG.Add(1)
		go func() {
			defer flusherWG.Done()
			for {
				select {
				case <-stopCh:
					return
				default:
					svc.flushLastUsed()
				}
			}
		}()

		const accountID = int64(77)
		var finalExpected time.Time
		for range 500 {
			now := time.Now()
			svc.lastUsedUpdates.Store(accountID, now)
			finalExpected = now
		}
		close(stopCh)
		flusherWG.Wait()

		require.NoError(t, svc.StopWithError())

		repo.mu.Lock()
		defer repo.mu.Unlock()
		var maxFlushed time.Time
		for _, batch := range repo.flushedBatches {
			if ts, ok := batch[accountID]; ok && ts.After(maxFlushed) {
				maxFlushed = ts
			}
		}
		require.True(t, maxFlushed.Equal(finalExpected),
			"M-3: LoadAndDelete must never drop the latest scheduled timestamp (maxFlushed=%v, finalExpected=%v)",
			maxFlushed, finalExpected)
	})

	t.Run("M4 StopWithError surfaces final persistence failure instead of reporting clean shutdown", func(t *testing.T) {
		tw, err := NewTimingWheelService()
		require.NoError(t, err)
		tw.Start()
		defer tw.Stop()

		expectedErr := errors.New("postgres connection closed")
		repo := &phase4DeferredAccountRepoSpy{
			firstStarted: make(chan struct{}),
			releaseFirst: make(chan struct{}),
			firstErr:     expectedErr,
		}
		close(repo.releaseFirst)
		svc := NewDeferredService(repo, tw, time.Hour)
		svc.Start()
		svc.ScheduleLastUsedUpdate(99)

		err = svc.StopWithError()
		require.ErrorIs(t, err, expectedErr, "M-4: final flush failure must propagate to shutdown cleanup aggregator")
	})
}
