//go:build wireinject
// +build wireinject

package main

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/wire"
)

func initializeWorkerApplication(cfg *config.Config, buildInfo handler.BuildInfo) (*WorkerApplication, error) {
	wire.Build(
		// Read-only schema-verified DB & Redis infrastructure
		repository.ProvideEntForWorker,
		repository.ProvideSQLDB,
		repository.ProvideRedis,
		repository.NewLeaderLockCache,
		repository.ProvideSchedulerCache,

		// Narrow repository & cache set for WP4-1B migrated workers
		repository.ProvideConcurrencyCache,
		repository.NewUserMsgQueueCache,
		repository.NewRPMCache,
		repository.NewAccountRepository,
		repository.NewProxyRepository,
		repository.NewSettingRepository,
		repository.NewIdempotencyRepository,
		repository.ProvideGitHubReleaseClient,

		// Zero-side-effect worker constructors (started explicitly via BackgroundRuntime)
		service.ProvideWorkerConcurrencyService,
		service.ProvideWorkerUserMessageQueueService,
		service.ProvideWorkerAccountExpiryService,
		service.ProvideWorkerIdempotencyCleanupService,
		service.ProvideWorkerOpenAICodexVersionSyncService,
		service.ProvideWorkerClaudeCodeVersionSyncService,
		service.ProvideWorkerProxyExpiryService,

		// Explicit lifecycle runtime & private internal health server
		provideWorkerBackgroundRuntime,
		provideWorkerHealth,
		provideWorkerHealthServer,

		NewRedisDispatchPubSub,
		service.NewWorkerDispatchRuntime, wire.Struct(new(WorkerApplication), "DB", "Dispatch", "Health", "HealthServer", "Runtime"),
	)
	return nil, nil
}
