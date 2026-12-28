package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// WorkerApplication holds the narrow dependency root for --mode=worker:
// zero public gateway routes, zero setup wizard, zero schema mutations/seeds.
type WorkerApplication struct {
	DB           *sql.DB
	Dispatch     *service.DispatchRuntime
	Health       *WorkerHealth
	HealthServer *http.Server
	Runtime      *forkext.BackgroundRuntime
}

func provideWorkerBackgroundRuntime(
	cfg *config.Config,
	entClient *ent.Client,
	rdb *redis.Client,
	concurrency *service.ConcurrencyService,
	userMsgQueue *service.UserMessageQueueService,
	accountExpiry *service.AccountExpiryService,
	idempotencyCleanup *service.IdempotencyCleanupService,
	codexVersionSync *service.OpenAICodexVersionSyncService,
	claudeVersionSync *service.ClaudeCodeVersionSyncService,
	proxyExpiry *service.ProxyExpiryService,
) (*forkext.BackgroundRuntime, error) {
	rt := forkext.NewBackgroundRuntime()
	requireStrictLocks := entClient != nil || rdb != nil
	checkStrictLock := func(id string, ok bool) error {
		if requireStrictLocks && !ok {
			return fmt.Errorf("worker job %q missing configured strict leader lock (refusing lockless startup)", id)
		}
		return nil
	}

	slotInterval := time.Duration(0)
	umqInterval := time.Duration(0)
	if cfg != nil {
		slotInterval = cfg.Gateway.Scheduling.SlotCleanupInterval
		umqInterval = time.Duration(cfg.Gateway.UserMessageQueue.CleanupIntervalSeconds) * time.Second
	}

	if concurrency != nil && slotInterval > 0 {
		if err := checkStrictLock("concurrency-slot-cleanup", concurrency.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		concurrency.SetSlotCleanupObserver(func(outcome string, err error) {
			rt.RecordOutcome("concurrency-slot-cleanup", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "concurrency-slot-cleanup",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				concurrency.StartSlotCleanupWorker(nil, slotInterval)
				return nil
			},
			Stop: func(context.Context) error {
				concurrency.StopSlotCleanupWorker()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	if userMsgQueue != nil && umqInterval > 0 {
		if err := checkStrictLock("user-msg-queue-cleanup", userMsgQueue.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		userMsgQueue.SetCleanupObserver(func(outcome string, err error) {
			rt.RecordOutcome("user-msg-queue-cleanup", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "user-msg-queue-cleanup",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				userMsgQueue.StartCleanupWorker(umqInterval)
				return nil
			},
			Stop: func(context.Context) error {
				userMsgQueue.Stop()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	if codexVersionSync != nil {
		if err := checkStrictLock("openai-codex-version-sync", codexVersionSync.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		codexVersionSync.SetObserver(func(outcome string, err error) {
			rt.RecordOutcome("openai-codex-version-sync", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "openai-codex-version-sync",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				codexVersionSync.Start()
				return nil
			},
			Stop: func(context.Context) error {
				codexVersionSync.Stop()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	if claudeVersionSync != nil {
		if err := checkStrictLock("claude-code-version-sync", claudeVersionSync.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		claudeVersionSync.SetObserver(func(outcome string, err error) {
			rt.RecordOutcome("claude-code-version-sync", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "claude-code-version-sync",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				claudeVersionSync.Start()
				return nil
			},
			Stop: func(context.Context) error {
				claudeVersionSync.Stop()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	if accountExpiry != nil {
		if err := checkStrictLock("account-expiry", accountExpiry.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		accountExpiry.SetObserver(func(outcome string, err error) {
			rt.RecordOutcome("account-expiry", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "account-expiry",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				accountExpiry.Start()
				return nil
			},
			Stop: func(context.Context) error {
				accountExpiry.Stop()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	if idempotencyCleanup != nil {
		if err := checkStrictLock("idempotency-cleanup", idempotencyCleanup.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		idempotencyCleanup.SetObserver(func(outcome string, err error) {
			rt.RecordOutcome("idempotency-cleanup", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "idempotency-cleanup",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				idempotencyCleanup.Start()
				return nil
			},
			Stop: func(context.Context) error {
				idempotencyCleanup.Stop()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	if proxyExpiry != nil {
		if err := checkStrictLock("proxy-expiry", proxyExpiry.HasStrictLeaderLock()); err != nil {
			return nil, err
		}
		proxyExpiry.SetObserver(func(outcome string, err error) {
			rt.RecordOutcome("proxy-expiry", outcome, err)
		})
		if err := rt.Register(forkext.ManagedJob{
			ID:    "proxy-expiry",
			Phase: forkext.PhaseSharedWorker,
			Start: func(context.Context) error {
				proxyExpiry.Start()
				return nil
			},
			Stop: func(context.Context) error {
				proxyExpiry.Stop()
				return nil
			},
		}); err != nil {
			return nil, err
		}
	}

	// Register infrastructure resources in reverse shutdown order:
	// StopAll closes PhaseInfra in reverse registration order -> Redis closes before Ent.
	if err := rt.Register(forkext.ManagedJob{
		ID:    "ent",
		Phase: forkext.PhaseInfra,
		Stop: func(context.Context) error {
			if entClient == nil {
				return nil
			}
			return entClient.Close()
		},
	}); err != nil {
		return nil, err
	}
	if err := rt.Register(forkext.ManagedJob{
		ID:    "redis",
		Phase: forkext.PhaseInfra,
		Stop: func(context.Context) error {
			if rdb == nil {
				return nil
			}
			return rdb.Close()
		},
	}); err != nil {
		return nil, err
	}

	return rt, nil
}

func provideWorkerHealth(
	db *sql.DB,
	rdb *redis.Client,
	rt *forkext.BackgroundRuntime,
	buildInfo handler.BuildInfo,
) *WorkerHealth {
	return newWorkerHealth(db, rdb, rt, buildInfo, os.Getenv(workerHealthTokenFileEnv))
}

func provideWorkerHealthServer(cfg *config.Config, health *WorkerHealth) *http.Server {
	return newWorkerHealthHTTPServer(cfg.EffectiveWorkerHealthAddr(), health)
}
