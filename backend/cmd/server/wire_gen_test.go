package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestProvideServiceBuildInfo(t *testing.T) {
	in := handler.BuildInfo{
		Version:   "v-test",
		BuildType: "release",
	}
	out := provideServiceBuildInfo(in)
	require.Equal(t, in.Version, out.Version)
	require.Equal(t, in.BuildType, out.BuildType)
}

func TestProvideCleanup_WithMinimalDependencies_NoPanic(t *testing.T) {
	cfg := &config.Config{}

	oauthSvc := service.NewOAuthService(nil, nil)
	openAIOAuthSvc := service.NewOpenAIOAuthService(nil, nil)
	geminiOAuthSvc := service.NewGeminiOAuthService(nil, nil, nil, nil, cfg)
	antigravityOAuthSvc := service.NewAntigravityOAuthService(nil)

	tokenRefreshSvc := service.NewTokenRefreshService(
		nil,
		oauthSvc,
		openAIOAuthSvc,
		geminiOAuthSvc,
		antigravityOAuthSvc,
		nil,
		nil,
		cfg,
		nil,
	)
	accountExpirySvc := service.NewAccountExpiryService(nil, time.Second)
	codexVersionSyncSvc := service.NewOpenAICodexVersionSyncService(nil, nil, nil, time.Second)
	claudeCodeVersionSyncSvc := service.NewClaudeCodeVersionSyncService(nil, nil, nil, time.Second)
	proxyExpirySvc := service.NewProxyExpiryService(nil, time.Second)
	subscriptionExpirySvc := service.NewSubscriptionExpiryService(nil, time.Second)
	pricingSvc := service.NewPricingService(cfg, nil)
	emailQueueSvc := service.NewEmailQueueService(nil, 1)
	billingCacheSvc := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	idempotencyCleanupSvc := service.NewIdempotencyCleanupService(nil, cfg)
	schedulerSnapshotSvc := service.NewSchedulerSnapshotService(nil, nil, nil, nil, cfg)
	opsSystemLogSinkSvc := service.NewOpsSystemLogSink(nil)

	lifecycle := provideAppLifecycle(
		nil, // entClient
		nil, // redis
		&service.OpsMetricsCollector{},
		&service.OpsAggregationService{},
		&service.OpsAlertEvaluatorService{},
		&service.OpsCleanupService{},
		&service.OpsScheduledReportService{},
		opsSystemLogSinkSvc,
		nil, // opsService
		nil, // opsIngressRejectAggregator
		nil, // apiKeyService
		nil, // authCacheInvalidationWorker
		schedulerSnapshotSvc,
		tokenRefreshSvc,
		accountExpirySvc,
		nil, // cnProviderBalanceCheck
		codexVersionSyncSvc,
		claudeCodeVersionSyncSvc,
		proxyExpirySvc,
		nil, // forkWorkers
		subscriptionExpirySvc,
		&service.UsageCleanupService{},
		idempotencyCleanupSvc,
		service.NewGeminiCachedContentService(nil, nil, cfg),
		&service.BatchImageCleanupService{},
		nil, // batchImageWorker
		pricingSvc,
		emailQueueSvc,
		billingCacheSvc,
		&service.UsageRecordWorkerPool{},
		nil, // usageBillingLanes
		service.ProvideBalanceNotifyService(nil, nil, nil, nil),
		service.NewDigestSessionStore(),
		&service.SubscriptionService{},
		oauthSvc,
		openAIOAuthSvc,
		geminiOAuthSvc,
		antigravityOAuthSvc,
		nil, // grokOAuth
		nil, // openAIGateway
		nil, // scheduledTestRunner
		nil, // backupSvc
		nil, // paymentOrderExpiry
		nil, // unifiedGateway
		nil, // channelMonitorRunner
		nil, // channelMonitorV2Aggregator
		nil, // quotaFlusher
		nil, // upstreamBillingProbe
		nil, // ollamaCloudUsage
		nil, // opencodeGoUsage
		nil, // auditLog
		nil, // openAIAutoReset
		nil, // promptAudit
		nil, // pluginManager
		nil, // concurrencySvc
		nil, // userMsgQueue
		nil, // deferredSvc
		nil, // timingWheel
		nil, // audioStudio
		nil, // gallerySvc
	)

	require.NotPanics(t, func() {
		lifecycle.StopBackground()
		require.NoError(t, lifecycle.Cleanup(true))
		require.NoError(t, provideCleanupFromLifecycle(lifecycle)(true))
	})
}

func TestExecutePhasedCleanup_HaltsDownstreamOnIngressOrPhaseTimeout(t *testing.T) {
	t.Run("incomplete HTTP/WS ingress drain skips usage consumers, flushers, and infra", func(t *testing.T) {
		var producerCalled, usageCalled, deferredCalled, rewardsSinkCalled, redisCalled atomic.Bool

		err := executePhasedCleanup(
			context.Background(),
			false, // ingress drain timed out (in-flight HTTP or WS turn still settling)
			[]cleanupStep{{
				name: "bg-producer",
				fn: func() error {
					producerCalled.Store(true)
					return nil
				},
			}},
			[]cleanupStep{{
				name: "UsageRecordWorkerPool",
				fn: func() error {
					usageCalled.Store(true)
					return nil
				},
			}},
			[]cleanupStep{{
				name: "DeferredService",
				fn: func() error {
					deferredCalled.Store(true)
					return nil
				},
			}},
			[]cleanupStep{
				{
					name: "RewardsCardDropSink",
					fn: func() error {
						rewardsSinkCalled.Store(true)
						return nil
					},
				},
				{
					name: "Redis",
					fn: func() error {
						redisCalled.Store(true)
						return nil
					},
				},
			},
		)
		require.Error(t, err)
		require.True(t, producerCalled.Load(), "background producers still stop to release locks")
		require.False(t, usageCalled.Load(), "H-3/H-4: must not stop usage consumers while HTTP/WS ingress drain is incomplete")
		require.False(t, deferredCalled.Load(), "must not close DeferredService while ingress drain is incomplete")
		require.False(t, rewardsSinkCalled.Load(), "must not close RewardsCardDropSink while ingress drain is incomplete")
		require.False(t, redisCalled.Load(), "must not close Redis while ingress drain is incomplete")
		require.Contains(t, err.Error(), "skipped=[UsageRecordWorkerPool, DeferredService, RewardsCardDropSink, Redis]")
	})

	t.Run("strict causal order: producers -> usage consumers -> DeferredService -> RewardsCardDropSink -> Redis -> Ent", func(t *testing.T) {
		var order []string
		record := func(name string) cleanupStep {
			return cleanupStep{
				name: name,
				fn: func() error {
					order = append(order, name)
					return nil
				},
			}
		}

		err := executePhasedCleanup(
			context.Background(),
			true,
			[]cleanupStep{record("RewardsServiceLoops")},
			[]cleanupStep{record("UsageRecordWorkerPool")},
			[]cleanupStep{record("DeferredService")},
			[]cleanupStep{record("TimingWheelService"), record("RewardsCardDropSink"), record("Redis"), record("Ent")},
		)
		require.NoError(t, err)
		require.Equal(t, []string{
			"RewardsServiceLoops",
			"UsageRecordWorkerPool",
			"DeferredService",
			"TimingWheelService",
			"RewardsCardDropSink",
			"Redis",
			"Ent",
		}, order)
	})

	t.Run("producer timeout skips usage consumers, flush, and infra", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()

		var usageCalled, flushCalled, infraCalled atomic.Bool
		releaseProducer := make(chan struct{})
		defer close(releaseProducer)

		err := executePhasedCleanup(
			ctx,
			true,
			[]cleanupStep{{
				name: "slow-producer",
				fn: func() error {
					<-releaseProducer
					return nil
				},
			}},
			[]cleanupStep{{
				name: "UsageRecordWorkerPool",
				fn: func() error {
					usageCalled.Store(true)
					return nil
				},
			}},
			[]cleanupStep{{
				name: "DeferredService",
				fn: func() error {
					flushCalled.Store(true)
					return nil
				},
			}},
			[]cleanupStep{{
				name: "Redis",
				fn: func() error {
					infraCalled.Store(true)
					return nil
				},
			}},
		)
		require.Error(t, err)
		require.Contains(t, err.Error(), "timed_out=[slow-producer]")
		require.Contains(t, err.Error(), "skipped=[UsageRecordWorkerPool, DeferredService, Redis]")
		require.False(t, usageCalled.Load(), "usage consumer phase must not run after producer timeout")
		require.False(t, flushCalled.Load(), "flush phase must not run after producer timeout")
		require.False(t, infraCalled.Load(), "infra phase must not run after producer timeout")
	})

	t.Run("infra step timeout skips remaining infra steps", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()

		var entCalled atomic.Bool
		releaseRedis := make(chan struct{})
		defer close(releaseRedis)

		err := executePhasedCleanup(
			ctx,
			true,
			nil,
			nil,
			nil,
			[]cleanupStep{
				{
					name: "Redis",
					fn: func() error {
						<-releaseRedis
						return nil
					},
				},
				{
					name: "Ent",
					fn: func() error {
						entCalled.Store(true)
						return nil
					},
				},
			},
		)
		require.Error(t, err)
		require.Contains(t, err.Error(), "timed_out=[Redis]")
		require.Contains(t, err.Error(), "skipped=[Ent]")
		require.False(t, entCalled.Load(), "Ent close must not run after Redis close times out")
	})

	t.Run("M-2 single WS session finalize error keeps ingressDrained=true so Phase 2a/2b still flush while exitCode=1", func(t *testing.T) {
		ingressDrained, exitCode := evaluateIngressDrainOutcome(nil, nil, nil, service.ErrLiveFinalizeFailed)
		require.True(t, ingressDrained, "M-2: single Live finalize error must NOT flip ingressDrained=false")
		require.Equal(t, 1, exitCode, "M-2: single Live finalize error must still fail shutdown with non-zero exitCode")

		var usageFlushed, deferredFlushed, infraClosed atomic.Bool
		err := executePhasedCleanup(
			context.Background(),
			ingressDrained,
			nil,
			[]cleanupStep{{
				name: "UsageRecordWorkerPool",
				fn: func() error {
					usageFlushed.Store(true)
					return nil
				},
			}},
			[]cleanupStep{{
				name: "DeferredService",
				fn: func() error {
					deferredFlushed.Store(true)
					return nil
				},
			}},
			[]cleanupStep{{
				name: "Redis",
				fn: func() error {
					infraClosed.Store(true)
					return nil
				},
			}},
		)
		require.NoError(t, err)
		require.True(t, usageFlushed.Load(), "M-2: UsageRecordWorkerPool must still flush other queued requests")
		require.True(t, deferredFlushed.Load(), "M-2: DeferredService must still flush other deferred updates")
		require.True(t, infraClosed.Load())

		// Conversely, an actual WS drain timeout MUST flip ingressDrained=false and exitCode=1.
		drainedTimeout, exitTimeout := evaluateIngressDrainOutcome(nil, context.DeadlineExceeded, nil, nil)
		require.False(t, drainedTimeout)
		require.Equal(t, 1, exitTimeout)
	})
}
