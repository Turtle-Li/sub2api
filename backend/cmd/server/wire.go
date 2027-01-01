//go:build wireinject
// +build wireinject

package main

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
)

type AppLifecycle struct {
	// StopBackground stops periodic schedulers and queue consumers immediately when
	// a retiring worker begins draining, while keeping request-serving dependencies
	// (DB, Redis, usage/billing worker pools, audit sinks) alive until all streams end.
	StopBackground func()
	Cleanup        func(ingressDrained bool) error
}

type Application struct {
	DB            *sql.DB
	Dispatch      *service.DispatchRuntime
	Server        *http.Server
	Health        *server.HealthService
	OpenAIHandler *handler.OpenAIGatewayHandler
	PromptAudit   *securityaudit.PromptService
	PluginManager *service.PluginManager
	Lifecycle     *AppLifecycle
	Cleanup       func(ingressDrained bool) error
}

func initializeApplication(cfg *config.Config, buildInfo handler.BuildInfo) (*Application, error) {
	wire.Build(
		// Business layer ProviderSets (cfg is loaded and validated once in main.go)
		repository.ProviderSet,
		service.ProviderSet,
		service.ProvideAffiliateSettlementService,
		securityaudit.ProviderSet,
		payment.ProviderSet,
		ratelimit.NewRateLimiter,
		middleware.ProviderSet,
		handler.ProviderSet,
		forkProviderSet, // Fork workers and the internal API / ext bridge dependency bundle.

		// Server layer ProviderSet
		server.ProviderSet,

		// Privacy client factory for OpenAI training opt-out
		providePrivacyClientFactory,

		// BuildInfo provider
		provideServiceBuildInfo,
		providePluginHostInfo,

		// Cleanup function provider
		provideAppLifecycle,
		provideCleanupFromLifecycle,

		// Application struct
		wire.Struct(new(Application), "DB", "Dispatch", "Server", "Health", "OpenAIHandler", "PromptAudit", "PluginManager", "Lifecycle", "Cleanup"),
	)
	return nil, nil
}

func providePrivacyClientFactory() service.PrivacyClientFactory {
	return repository.CreatePrivacyReqClient
}

func provideServiceBuildInfo(buildInfo handler.BuildInfo) service.BuildInfo {
	return service.BuildInfo{
		Version:   buildInfo.Version,
		BuildType: buildInfo.BuildType,
	}
}

func providePluginHostInfo(buildInfo handler.BuildInfo) service.PluginHostInfo {
	return service.PluginHostInfo{
		Version:   buildInfo.Version,
		BuildType: buildInfo.BuildType,
	}
}

func provideCleanupFromLifecycle(lifecycle *AppLifecycle) func(bool) error {
	return lifecycle.Cleanup
}

func provideAppLifecycle(
	entClient *ent.Client,
	rdb *redis.Client,
	opsMetricsCollector *service.OpsMetricsCollector,
	opsAggregation *service.OpsAggregationService,
	opsAlertEvaluator *service.OpsAlertEvaluatorService,
	opsCleanup *service.OpsCleanupService,
	opsScheduledReport *service.OpsScheduledReportService,
	opsSystemLogSink *service.OpsSystemLogSink,
	opsService *service.OpsService,
	opsIngressReject *service.OpsIngressRejectAggregator,
	apiKeyService *service.APIKeyService,
	authCacheInvalidationWorker *service.AuthCacheInvalidationWorker,
	schedulerSnapshot *service.SchedulerSnapshotService,
	tokenRefresh *service.TokenRefreshService,
	accountExpiry *service.AccountExpiryService,
	cnProviderBalanceCheck *service.CNProviderBalanceCheckService,
	codexVersionSync *service.OpenAICodexVersionSyncService,
	claudeCodeVersionSync *service.ClaudeCodeVersionSyncService,
	proxyExpiry *service.ProxyExpiryService,
	forkWorkers *forkext.WorkerRegistry,
	subscriptionExpiry *service.SubscriptionExpiryService,
	usageCleanup *service.UsageCleanupService,
	idempotencyCleanup *service.IdempotencyCleanupService,
	geminiCachedContent *service.GeminiCachedContentService,
	batchImageCleanup *service.BatchImageCleanupService,
	batchImageWorker *service.BatchImageWorkerRuntime,
	pricing *service.PricingService,
	emailQueue *service.EmailQueueService,
	billingCache *service.BillingCacheService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	usageBillingLanes *service.UsageBillingLaneCombiner,
	balanceNotify *service.BalanceNotifyService,
	digestSessions *service.DigestSessionStore,
	subscriptionService *service.SubscriptionService,
	oauth *service.OAuthService,
	openaiOAuth *service.OpenAIOAuthService,
	geminiOAuth *service.GeminiOAuthService,
	antigravityOAuth *service.AntigravityOAuthService,
	grokOAuth *service.GrokOAuthService,
	openAIGateway *service.OpenAIGatewayService,
	scheduledTestRunner *service.ScheduledTestRunnerService,
	backupSvc *service.BackupService,
	paymentOrderExpiry *service.PaymentOrderExpiryService,
	unifiedGateway *unifiedpay.Gateway,
	channelMonitorRunner *service.ChannelMonitorRunner,
	channelMonitorV2Aggregator *service.ChannelMonitorV2Aggregator,
	quotaFlusher *service.UserPlatformQuotaUsageFlusher,
	upstreamBillingProbe *service.UpstreamBillingProbeService,
	ollamaCloudUsage *service.OllamaCloudUsageService,
	opencodeGoUsage *service.OpenCodeGoUsageService,
	auditLog *service.AuditLogService,
	openAIAutoReset *service.OpenAIQuotaAutoResetService,
	promptAudit *securityaudit.PromptService,
	pluginManager *service.PluginManager,
	concurrencySvc *service.ConcurrencyService,
	userMsgQueue *service.UserMessageQueueService,
	deferredSvc *service.DeferredService,
	timingWheel *service.TimingWheelService,
	audioStudio *service.AudioStudioService,
	gallerySvc *service.GalleryService,
) *AppLifecycle {
	return newPhasedLifecycle(func(ctx context.Context) []cleanupStep {
		backgroundSteps := []cleanupStep{
			{"DigitalHumanJobs", func() error {
				if openAIGateway != nil {
					return openAIGateway.StopDigitalHumanJobs(ctx)
				}
				return nil
			}},
			{"CanvasBGM", func() error { return audioStudio.StopBGMWorker(ctx) }},
			{"GalleryPublishWorker", func() error { return gallerySvc.StopPublishWorker(ctx) }},
			{"ConcurrencySlotCleanup", func() error {
				if concurrencySvc != nil {
					concurrencySvc.StopSlotCleanupWorker()
				}
				return nil
			}},
			{"OpenAIQuotaAutoResetService", func() error {
				if openAIAutoReset != nil {
					openAIAutoReset.Stop()
				}
				return nil
			}},
			{"OpsScheduledReportService", func() error {
				if opsScheduledReport != nil {
					opsScheduledReport.Stop()
				}
				return nil
			}},
			{"OpsCleanupService", func() error {
				if opsCleanup != nil {
					opsCleanup.Stop()
				}
				return nil
			}},
			{"OpsAlertEvaluatorService", func() error {
				if opsAlertEvaluator != nil {
					opsAlertEvaluator.Stop()
				}
				return nil
			}},
			{"OpsAggregationService", func() error {
				if opsAggregation != nil {
					opsAggregation.Stop()
				}
				return nil
			}},
			{"UsageCleanupService", func() error {
				if usageCleanup != nil {
					usageCleanup.Stop()
				}
				return nil
			}},
			{"IdempotencyCleanupService", func() error {
				if idempotencyCleanup != nil {
					idempotencyCleanup.Stop()
				}
				return nil
			}},
			{"BatchImageCleanupService", func() error {
				if batchImageCleanup != nil {
					batchImageCleanup.Stop()
				}
				return nil
			}},
			{"BatchImageWorkerRuntime", func() error {
				if batchImageWorker != nil {
					batchImageWorker.Stop()
				}
				return nil
			}},
			{"AccountExpiryService", func() error {
				if accountExpiry != nil {
					accountExpiry.Stop()
				}
				return nil
			}},
			{"CNProviderBalanceCheckService", func() error {
				if cnProviderBalanceCheck != nil {
					cnProviderBalanceCheck.Stop()
				}
				return nil
			}},
			{"OpenAICodexVersionSyncService", func() error {
				if codexVersionSync != nil {
					codexVersionSync.Stop()
				}
				return nil
			}},
			{"ClaudeCodeVersionSyncService", func() error {
				if claudeCodeVersionSync != nil {
					claudeCodeVersionSync.Stop()
				}
				return nil
			}},
			{"ProxyExpiryService", func() error {
				if proxyExpiry != nil {
					proxyExpiry.Stop()
				}
				return nil
			}},
			{"SubscriptionExpiryService", func() error {
				if subscriptionExpiry != nil {
					subscriptionExpiry.Stop()
				}
				return nil
			}},
			{"ScheduledTestRunnerService", func() error {
				if scheduledTestRunner != nil {
					scheduledTestRunner.Stop()
				}
				return nil
			}},
			{"BackupService", func() error {
				if backupSvc != nil {
					backupSvc.Stop()
				}
				return nil
			}},
			{"PaymentOrderExpiryService", func() error {
				if paymentOrderExpiry != nil {
					paymentOrderExpiry.Stop()
				}
				return nil
			}},
			{"ChannelMonitorV2Aggregator", func() error {
				if channelMonitorV2Aggregator != nil {
					channelMonitorV2Aggregator.Stop()
				}
				return nil
			}},
			{"ChannelMonitorRunner", func() error {
				if channelMonitorRunner != nil {
					channelMonitorRunner.Stop()
				}
				return nil
			}},
			{"UpstreamBillingProbeService", func() error {
				if upstreamBillingProbe != nil {
					upstreamBillingProbe.Stop()
				}
				return nil
			}},
			{"OllamaCloudUsageService", func() error {
				if ollamaCloudUsage != nil {
					ollamaCloudUsage.Stop()
				}
				return nil
			}},
			{"OpenCodeGoUsageService", func() error {
				if opencodeGoUsage != nil {
					opencodeGoUsage.Stop()
				}
				return nil
			}},
		}
		for _, step := range forkWorkers.Steps(forkext.StageParallel) {
			backgroundSteps = append(backgroundSteps, cleanupStep{step.Name, func() error { return step.Fn(ctx) }})
		}
		return backgroundSteps
	}, func(ctx context.Context, ingressDrained bool, joinBackground cleanupStep) error {
		// Phase 1 joins the early stop within the cleanup deadline. Services needed by
		// live requests must not close on a failed HTTP / WS drain.
		producerSteps := []cleanupStep{joinBackground}
		if ingressDrained {
			producerSteps = append(producerSteps, liveObserverCleanup(ctx, openAIGateway.StopLiveObservers))
			for _, step := range forkWorkers.Steps(forkext.StagePostIngress) {
				producerSteps = append(producerSteps, cleanupStep{step.Name, func() error { return step.Fn(ctx) }})
			}
			producerSteps = append(producerSteps, []cleanupStep{
				{"UserMessageQueueService", func() error {
					if userMsgQueue != nil {
						userMsgQueue.Stop()
					}
					return nil
				}},
				{"DigestSessionStore", func() error {
					if digestSessions != nil {
						digestSessions.Close()
					}
					return nil
				}},
				{"PluginManager", func() error {
					if pluginManager != nil {
						pluginManager.Stop()
					}
					return nil
				}},
				{"AuthCacheInvalidationWorker", func() error {
					if authCacheInvalidationWorker != nil {
						authCacheInvalidationWorker.Stop()
					}
					return nil
				}},
				{"AuthCacheInvalidationSubscriber", func() error {
					if apiKeyService != nil {
						apiKeyService.StopAuthCacheInvalidationSubscriber()
					}
					return nil
				}},
				{"OpsRuntimeSettingsRefresh", func() error {
					if opsService != nil {
						opsService.StopRuntimeSettingsRefresh()
					}
					return nil
				}},
				{"PromptAuditService", func() error {
					if promptAudit != nil {
						return promptAudit.Shutdown(ctx)
					}
					return nil
				}},
				{"OpsMetricsCollector", func() error {
					if opsMetricsCollector != nil {
						opsMetricsCollector.Stop()
					}
					return nil
				}},
				{"SchedulerSnapshotService", func() error {
					if schedulerSnapshot != nil {
						schedulerSnapshot.Stop()
					}
					return nil
				}},
				{"GeminiCachedContentService", func() error {
					if geminiCachedContent != nil {
						geminiCachedContent.Stop()
					}
					return nil
				}},
				{"TokenRefreshService", func() error {
					if tokenRefresh != nil {
						tokenRefresh.Stop()
					}
					return nil
				}},
				{"SubscriptionService", func() error {
					if subscriptionService != nil {
						subscriptionService.Stop()
					}
					return nil
				}},
				{"PricingService", func() error {
					if pricing != nil {
						pricing.Stop()
					}
					return nil
				}},
				{"OAuthService", func() error {
					if oauth != nil {
						oauth.Stop()
					}
					return nil
				}},
				{"OpenAIOAuthService", func() error {
					if openaiOAuth != nil {
						openaiOAuth.Stop()
					}
					return nil
				}},
				{"GeminiOAuthService", func() error {
					if geminiOAuth != nil {
						geminiOAuth.Stop()
					}
					return nil
				}},
				{"AntigravityOAuthService", func() error {
					if antigravityOAuth != nil {
						antigravityOAuth.Stop()
					}
					return nil
				}},
				{"GrokOAuthService", func() error {
					if grokOAuth != nil {
						grokOAuth.Stop()
					}
					return nil
				}},
				{"OpenAIWSPool", func() error {
					if openAIGateway != nil {
						openAIGateway.CloseOpenAIWSPool()
					}
					return nil
				}},
			}...)
		}
		// Phase 2a: drain usage settlement workers FIRST so any final ScheduleLastUsed /
		// BillingCache / Rewards.OfferUsage callbacks are enqueued before Phase 2b flushers run.
		usageConsumerSteps := []cleanupStep{
			{"UsageRecordWorkerPool", func() error {
				if usageRecordWorkerPool != nil {
					usageRecordWorkerPool.Stop()
				}
				return nil
			}},
			{"UsageBillingLaneCombiner", func() error {
				if usageBillingLanes != nil {
					usageBillingLanes.Stop()
				}
				return nil
			}},
		}

		// Phase 2b: drain local buffered writers, flushers, and log sinks AFTER usage consumers finish.
		flushSteps := []cleanupStep{
			{"DeferredService", func() error {
				if deferredSvc != nil {
					return deferredSvc.StopWithError()
				}
				return nil
			}},
			{"UserPlatformQuotaUsageFlusher", func() error {
				if quotaFlusher != nil {
					quotaFlusher.Stop()
				}
				return nil
			}},
			{"BillingCacheService", func() error {
				if billingCache != nil {
					billingCache.Stop()
				}
				return nil
			}},
			{"EmailQueueService", func() error {
				if emailQueue != nil {
					emailQueue.Stop()
				}
				return nil
			}},
			{"BalanceNotifyService", func() error {
				if balanceNotify != nil {
					balanceNotify.Stop()
				}
				return nil
			}},
			{"AuditLogService", func() error {
				if auditLog != nil {
					auditLog.Stop()
				}
				return nil
			}},
			{"OpsSystemLogSink", func() error {
				if opsSystemLogSink != nil {
					opsSystemLogSink.Stop()
				}
				return nil
			}},
			{"OpsIngressRejectAggregator", func() error {
				if opsIngressReject != nil {
					opsIngressReject.Stop()
				}
				return nil
			}},
		}

		// Phase 3: stop TimingWheel after scheduled flushers cancelled, then pre-infra hooks (RewardsCardDropSink), Redis, and Ent.
		var infraSteps []cleanupStep
		infraSteps = append(infraSteps, cleanupStep{"TimingWheelService", func() error {
			if timingWheel != nil {
				timingWheel.Stop()
			}
			return nil
		}})
		for _, step := range forkWorkers.Steps(forkext.StagePreInfra) {
			s := step
			infraSteps = append(infraSteps, cleanupStep{s.Name, func() error { return s.Fn(ctx) }})
		}
		infraSteps = append(infraSteps,
			cleanupStep{"UnifiedPayment", func() error { unifiedGateway.Close(); return nil }},
			cleanupStep{"Redis", func() error {
				if rdb == nil {
					return nil
				}
				return rdb.Close()
			}},
			cleanupStep{"Ent", func() error {
				if entClient == nil {
					return nil
				}
				return entClient.Close()
			}},
		)

		return executePhasedCleanup(ctx, ingressDrained, producerSteps, usageConsumerSteps, flushSteps, infraSteps)
	})
}
