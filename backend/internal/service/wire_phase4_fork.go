package service

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const clusterSlotTTLVerifyTimeout = 3 * time.Second

func slotCleanupLockTTL(interval time.Duration) time.Duration {
	ttl := 2 * interval
	if ttl < 30*time.Second {
		ttl = 30 * time.Second
	}
	return ttl
}

func verifyClusterSlotTTLOnStartup(svc *ConcurrencyService) error {
	if svc == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), clusterSlotTTLVerifyTimeout)
	defer cancel()
	if err := svc.VerifyClusterSlotTTL(ctx); err != nil {
		return fmt.Errorf("verify concurrency cluster slot TTL: %w", err)
	}
	return nil
}

// ProvidePhase4ConcurrencyService wires ConcurrencyService without destructive
// startup prefix-sweeping (C1), enforces cluster-wide slot TTL consistency (C-1),
// and gates the shared Redis index maintenance worker by process role
// (all/worker only; gateway keeps synchronous slot APIs).
func ProvidePhase4ConcurrencyService(
	cache ConcurrencyCache,
	accountRepo AccountRepository,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) (*ConcurrencyService, error) {
	svc := NewConcurrencyService(cache)
	// Enforce the cluster slot TTL contract on EVERY role including restricted standby,
	// because standby still serves synchronous traffic and executes slot Lua paths (C-1).
	if err := verifyClusterSlotTTLOnStartup(svc); err != nil {
		return nil, err
	}
	if cfg != nil && cfg.Gateway.OpenAIStandby.Enabled {
		svc.standbyFenceObserver = true
		svc.SetAccountLoadBatchCacheTTL(time.Duration(cfg.Gateway.Scheduling.LoadBatchCacheTTLMS) * time.Millisecond)
		return svc, nil // never sweep another node's active slots or rebuild its shared fence
	}
	if cfg != nil {
		svc.SetAccountLoadBatchCacheTTL(time.Duration(cfg.Gateway.Scheduling.LoadBatchCacheTTLMS) * time.Millisecond)
		interval := cfg.Gateway.Scheduling.SlotCleanupInterval
		svc.SetSlotCleanupLeaderLock(lockCache, db, slotCleanupLockTTL(interval))
		if cfg.RunsMigratedSharedWorkers() && interval > 0 {
			svc.StartSlotCleanupWorker(accountRepo, interval)
		}
	}
	return svc, nil
}

// ProvidePhase4UserMessageQueueService wires UserMessageQueueService with a
// shared leader lock and starts the expired-lock index reconciler only when
// the process owns migrated shared workers.
func ProvidePhase4UserMessageQueueService(
	cache UserMsgQueueCache,
	rpmCache RPMCache,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *UserMessageQueueService {
	svc := NewUserMessageQueueService(cache, rpmCache, &cfg.Gateway.UserMessageQueue)
	interval := time.Duration(cfg.Gateway.UserMessageQueue.CleanupIntervalSeconds) * time.Second
	svc.SetCleanupLeaderLock(lockCache, db, slotCleanupLockTTL(interval))
	if cfg.RunsMigratedSharedWorkers() && interval > 0 {
		svc.StartCleanupWorker(interval)
	}
	return svc
}

func ProvidePhase4AccountExpiryService(
	accountRepo AccountRepository,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *AccountExpiryService {
	svc := NewAccountExpiryService(accountRepo, time.Minute)
	svc.SetLeaderLock(lockCache, db)
	if cfg.RunsMigratedSharedWorkers() {
		svc.Start()
	}
	return svc
}

func ProvidePhase4IdempotencyCleanupService(
	repo IdempotencyRepository,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *IdempotencyCleanupService {
	svc := NewIdempotencyCleanupService(repo, cfg)
	svc.SetLeaderLock(lockCache, db)
	if cfg.RunsMigratedSharedWorkers() {
		svc.Start()
	}
	return svc
}

func ProvidePhase4OpenAICodexVersionSyncService(
	settingRepo SettingRepository,
	settingService *SettingService,
	githubClient GitHubReleaseClient,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *OpenAICodexVersionSyncService {
	svc := NewOpenAICodexVersionSyncService(settingRepo, settingService, githubClient, openAICodexVersionSyncInterval)
	svc.SetLeaderLock(lockCache, db)
	if cfg.RunsMigratedSharedWorkers() {
		svc.Start()
	}
	return svc
}

func ProvidePhase4ClaudeCodeVersionSyncService(
	settingRepo SettingRepository,
	settingService *SettingService,
	githubClient GitHubReleaseClient,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *ClaudeCodeVersionSyncService {
	svc := NewClaudeCodeVersionSyncService(settingRepo, settingService, githubClient, claudeCodeVersionSyncInterval)
	svc.SetLeaderLock(lockCache, db)
	if cfg.RunsMigratedSharedWorkers() {
		svc.Start()
	}
	return svc
}

func ProvidePhase4ProxyExpiryService(
	proxyRepo ProxyRepository,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *ProxyExpiryService {
	svc := NewProxyExpiryService(proxyRepo, time.Minute)
	svc.SetLeaderLock(lockCache, db)
	if cfg.RunsMigratedSharedWorkers() {
		svc.Start()
	}
	return svc
}

func ProvidePhase4AuditLogService(
	repo AuditLogRepository,
	settingService *SettingService,
	lockCache LeaderLockCache,
	db *sql.DB,
) *AuditLogService {
	svc := NewAuditLogService(repo, settingService)
	svc.SetRetentionLeaderLock(lockCache, db)
	svc.Start()
	return svc
}

func ProvidePhase4RewardsService(
	db *sql.DB,
	auth *AuthService,
	settings *SettingService,
	balances *BillingCacheService,
	cfg *config.Config,
	coordinator *IdempotencyCoordinator,
	gateway *GatewayService,
	openai *OpenAIGatewayService,
	lockCache LeaderLockCache,
) (*RewardsService, error) {
	s, err := newConfiguredRewardsService(db, auth, settings, balances, cfg, coordinator, gateway, openai)
	if err != nil {
		return nil, err
	}
	s.SetExpiryLeaderLock(lockCache, db)
	s.startExpiryLoop()
	return s, nil
}

// --- Worker-mode narrow constructors (no implicit Start(), zero gateway/migration side effects) ---

func ProvideWorkerConcurrencyService(
	cache ConcurrencyCache,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) (*ConcurrencyService, error) {
	svc := NewConcurrencyService(cache)
	if err := verifyClusterSlotTTLOnStartup(svc); err != nil {
		return nil, err
	}
	if cfg != nil {
		svc.SetSlotCleanupLeaderLock(lockCache, db, slotCleanupLockTTL(cfg.Gateway.Scheduling.SlotCleanupInterval))
	}
	return svc, nil
}

func ProvideWorkerUserMessageQueueService(
	cache UserMsgQueueCache,
	rpmCache RPMCache,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *UserMessageQueueService {
	var queueCfg *config.UserMessageQueueConfig
	var interval time.Duration
	if cfg != nil {
		queueCfg = &cfg.Gateway.UserMessageQueue
		interval = time.Duration(cfg.Gateway.UserMessageQueue.CleanupIntervalSeconds) * time.Second
	}
	svc := NewUserMessageQueueService(cache, rpmCache, queueCfg)
	svc.SetCleanupLeaderLock(lockCache, db, slotCleanupLockTTL(interval))
	return svc
}

func ProvideWorkerAccountExpiryService(
	accountRepo AccountRepository,
	lockCache LeaderLockCache,
	db *sql.DB,
) *AccountExpiryService {
	svc := NewAccountExpiryService(accountRepo, time.Minute)
	svc.SetLeaderLock(lockCache, db)
	return svc
}

func ProvideWorkerIdempotencyCleanupService(
	repo IdempotencyRepository,
	cfg *config.Config,
	lockCache LeaderLockCache,
	db *sql.DB,
) *IdempotencyCleanupService {
	svc := NewIdempotencyCleanupService(repo, cfg)
	svc.SetLeaderLock(lockCache, db)
	return svc
}

func ProvideWorkerOpenAICodexVersionSyncService(
	settingRepo SettingRepository,
	githubClient GitHubReleaseClient,
	lockCache LeaderLockCache,
	db *sql.DB,
) *OpenAICodexVersionSyncService {
	svc := NewOpenAICodexVersionSyncService(settingRepo, nil, githubClient, openAICodexVersionSyncInterval)
	svc.SetLeaderLock(lockCache, db)
	return svc
}

func ProvideWorkerClaudeCodeVersionSyncService(
	settingRepo SettingRepository,
	githubClient GitHubReleaseClient,
	lockCache LeaderLockCache,
	db *sql.DB,
) *ClaudeCodeVersionSyncService {
	svc := NewClaudeCodeVersionSyncService(settingRepo, nil, githubClient, claudeCodeVersionSyncInterval)
	svc.SetLeaderLock(lockCache, db)
	return svc
}

func ProvideWorkerProxyExpiryService(
	proxyRepo ProxyRepository,
	lockCache LeaderLockCache,
	db *sql.DB,
) *ProxyExpiryService {
	svc := NewProxyExpiryService(proxyRepo, time.Minute)
	svc.SetLeaderLock(lockCache, db)
	return svc
}
