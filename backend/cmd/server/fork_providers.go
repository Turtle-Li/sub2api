package main

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
)

//nolint:unused // The wireinject build consumes this set when generating wire_gen.go.
var forkProviderSet = wire.NewSet(
	NewRedisVideoBreakdownStore,
	ProvideVideoBreakdownService,
	handler.NewVideoBreakdownHandler,
	provideForkWorkers,
	NewRedisInternalNonceStore,
	ProvideInternalAuthHandler,
	service.NewModelPlazaMediaService,
	handler.NewModelPlazaMediaHandler,
	service.NewForkModelCatalogService,
	handler.NewForkModelCatalogHandler,
	repository.NewMediaPublishRepository,
	service.NewMediaPublishService,
	NewRedisDispatchPubSub,
	service.NewDispatchRuntime, provideDispatchHandler,
	provideForkServerDeps,
)

func ProvideVideoBreakdownService(
	cfg *config.Config,
	rdb service.VideoBreakdownRedis,
	media *service.MediaToolsService,
	canvas service.CreativeCanvasStore,
	gateway *service.OpenAIGatewayService,
	keys *service.APIKeyService,
	settings *service.SettingService,
	users service.UserRepository,
	accounts service.AccountRepository,
	billing service.UsageBillingRepository,
	billingCache *service.BillingCacheService,
) *service.VideoBreakdownService {
	s := service.NewVideoBreakdownService(cfg, rdb, media, canvas, gateway, keys, settings)
	s.SetBillingDeps(users, accounts, billing, billingCache)
	return s
}

func provideDispatchHandler(s *service.MediaPublishService, r *service.DispatchRuntime, catalog *service.ForkModelCatalogService) *handler.MediaPublishHandler {
	s.SetForkCatalogCache(catalog)
	h := handler.NewMediaPublishHandler(s)
	h.Dispatch = r
	return h
}

// Inputs retain the relative order of the generated fork worker constructors.
func provideForkWorkers(
	subscriptionCacheInvalidation *service.SubscriptionCacheInvalidationWorker,
	modelTrace *service.ModelTraceService,
	operationalAlerts *service.OperationalAlerts,
	mediaCloud *service.MediaCloudService,
	rewards *service.RewardsService,
	paymentRefundReconciliation *service.PaymentRefundReconciliationService,
	proxyTimezoneBackfill *service.ProxyTimezoneBackfillService,
	paymentMonthlyResetCardDelivery *service.PaymentMonthlyResetCardDeliveryService,
	affiliateSettlement *service.AffiliateSettlementService,
	invoiceNotifications *service.InvoiceNotificationService,
	teamBudgetAlerts *repository.TeamBudgetAlertWorker,
	feishuPaymentIncidents *service.FeishuPaymentIncidentService,
	paidFallbackOps *service.PaidFallbackOpsService,
	channelMonitorV3GroupProber *service.ChannelMonitorV3GroupProber,
	mediaActivityRecorder *service.MediaActivityRecorder,
	voiceUpstreamReaper *service.VoiceUpstreamReaper,
) *forkext.WorkerRegistry {
	r := forkext.NewWorkerRegistry()
	forkext.RegisterStopper(r, "SubscriptionCacheInvalidationWorker", forkext.StageParallel, subscriptionCacheInvalidation)
	forkext.RegisterStopper(r, "ProxyTimezoneBackfillService", forkext.StageParallel, proxyTimezoneBackfill)
	forkext.RegisterStopper(r, "MediaCloudService", forkext.StageParallel, mediaCloud)
	forkext.RegisterStopper(r, "ModelTraceService", forkext.StagePostIngress, modelTrace)
	forkext.RegisterStopper(r, "PaymentMonthlyResetCardDeliveryService", forkext.StageParallel, paymentMonthlyResetCardDelivery)
	forkext.RegisterStopper(r, "AffiliateSettlementService", forkext.StageParallel, affiliateSettlement)
	forkext.RegisterStopper(r, "PaymentRefundReconciliationService", forkext.StageParallel, paymentRefundReconciliation)
	forkext.RegisterStopper(r, "InvoiceNotificationService", forkext.StageParallel, invoiceNotifications)
	forkext.RegisterStopper(r, "TeamBudgetAlertWorker", forkext.StageParallel, teamBudgetAlerts)
	forkext.RegisterStopper(r, "OperationalAlerts", forkext.StageParallel, operationalAlerts)
	forkext.RegisterStopper(r, "FeishuPaymentIncidentService", forkext.StageParallel, feishuPaymentIncidents)
	forkext.RegisterStopper(r, "PaidFallbackOpsService", forkext.StageParallel, paidFallbackOps)
	forkext.RegisterStopper(r, "ChannelMonitorV3GroupProber", forkext.StageParallel, channelMonitorV3GroupProber)
	forkext.RegisterStopper(r, "VoiceUpstreamReaper", forkext.StageParallel, voiceUpstreamReaper)
	if mediaActivityRecorder != nil {
		r.Register("MediaActivityRecorder", forkext.StagePreInfra, mediaActivityRecorder.Stop)
	}
	if rewards != nil {
		// Phase 1: stop reward background polling/expiry loops alongside other producers.
		r.Register("RewardsServiceLoops", forkext.StageParallel, func(context.Context) error {
			rewards.StopBackgroundLoops()
			return nil
		})
		// Phase 3 (StagePreInfra): close RemoteCardDropSink only after Phase 2 UsageRecordWorkerPool
		// has drained settled usage notifications, and before Redis/Ent close (H-4).
		r.Register("RewardsCardDropSink", forkext.StagePreInfra, func(context.Context) error {
			rewards.StopCardDropSink()
			return nil
		})
	}
	return r
}

type redisInternalNonceStore struct{ rdb *redis.Client }

type redisVideoBreakdownStore struct{ rdb *redis.Client }

func NewRedisVideoBreakdownStore(rdb *redis.Client) service.VideoBreakdownRedis {
	if rdb == nil {
		return nil
	}
	return redisVideoBreakdownStore{rdb: rdb}
}

func (s redisVideoBreakdownStore) EvalText(ctx context.Context, script string, keys []string, args ...any) (string, error) {
	return s.rdb.Eval(ctx, script, keys, args...).Text()
}

func (s redisVideoBreakdownStore) EvalErr(ctx context.Context, script string, keys []string, args ...any) error {
	return s.rdb.Eval(ctx, script, keys, args...).Err()
}

func (s redisVideoBreakdownStore) GetInt(ctx context.Context, key string) (int, error) {
	n, err := s.rdb.Get(ctx, key).Int()
	if errors.Is(err, redis.Nil) {
		return 0, service.ErrBreakdownRedisNil
	}
	return n, err
}

func (s redisVideoBreakdownStore) GetBytes(ctx context.Context, key string) ([]byte, error) {
	raw, err := s.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, service.ErrBreakdownRedisNil
	}
	return raw, err
}

func (s redisVideoBreakdownStore) LRange(ctx context.Context, key string, start, stop int64) ([]string, error) {
	return s.rdb.LRange(ctx, key, start, stop).Result()
}

func (s redisVideoBreakdownStore) MGet(ctx context.Context, keys ...string) ([]any, error) {
	return s.rdb.MGet(ctx, keys...).Result()
}

type redisDispatchPubSub struct{ rdb *redis.Client }

func NewRedisDispatchPubSub(rdb *redis.Client) service.DispatchPubSub {
	if rdb == nil {
		return nil
	}
	return redisDispatchPubSub{rdb: rdb}
}

func (p redisDispatchPubSub) Publish(ctx context.Context, channel, payload string) error {
	return p.rdb.Publish(ctx, channel, payload).Err()
}

func (p redisDispatchPubSub) SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	return p.rdb.SetNX(ctx, key, value, ttl).Result()
}

func (p redisDispatchPubSub) Subscribe(ctx context.Context, channels ...string) (<-chan string, func() error) {
	ps := p.rdb.Subscribe(ctx, channels...)
	out := make(chan string, 16)
	go func() {
		defer close(out)
		for msg := range ps.Channel() {
			if msg == nil {
				continue
			}
			select {
			case out <- msg.Channel:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, ps.Close
}

func NewRedisInternalNonceStore(rdb *redis.Client) middleware.InternalNonceStore {
	if rdb == nil {
		return nil
	}
	return redisInternalNonceStore{rdb: rdb}
}

func (s redisInternalNonceStore) Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error) {
	if ttl <= 0 || ttl%time.Second != 0 {
		return false, errors.New("internal nonce TTL must be whole positive seconds")
	}
	return s.rdb.SetNX(ctx, "sub2:internal:nonce:"+service+":"+nonce, 1, ttl).Result()
}

func ProvideInternalAuthHandler(cfg *config.Config, auth *service.AuthService, users *service.UserService, settings *service.SettingService, members service.MembershipStore) *handler.InternalAuthHandler {
	var (
		tokenValidator handler.InternalTokenValidator
		userReader     handler.InternalUserReader
		authSettings   handler.InternalAuthSettings
		activity       handler.InternalActivityToucher
		revoke         bool
	)
	if auth != nil {
		tokenValidator = auth
	}
	if users != nil {
		userReader = users
		activity = users
	}
	if settings != nil {
		authSettings = settings
	}
	if cfg != nil {
		revoke = cfg.InternalAPI.IntrospectRevokeOnBindingMismatch
	}
	return handler.NewInternalAuthHandler(tokenValidator, userReader, authSettings, members, activity, revoke)
}

func provideForkInternalServerDeps(cfg *config.Config, nonces middleware.InternalNonceStore, auth *handler.InternalAuthHandler, users *service.UserService, members service.MembershipStore, rates service.UserGroupRateRepository) *routes.ForkInternalServerDeps {
	if cfg == nil || (!cfg.InternalAPI.Enabled && !cfg.ExtBridge.Enabled) {
		return nil
	}
	deps := &routes.ForkInternalServerDeps{}
	if cfg.InternalAPI.Enabled {
		deps.HMAC = middleware.NewInternalHMAC(cfg.InternalAPI, cfg.InternalAPI, nonces)
		deps.Auth = auth
	}
	if cfg.ExtBridge.Enabled {
		deps.ExtBridge = middleware.NewExtBridgeProxy(cfg.ExtBridge, users, members, rates)
	}
	return deps
}

func provideForkServerDeps(
	cfg *config.Config,
	nonces middleware.InternalNonceStore,
	auth *handler.InternalAuthHandler,
	users *service.UserService,
	members service.MembershipStore,
	rates service.UserGroupRateRepository,
	modelPlazaMedia *handler.ModelPlazaMediaHandler,
	modelCatalog *handler.ForkModelCatalogHandler,
	mediaPublish *handler.MediaPublishHandler,
) *routes.ForkInternalServerDeps {
	deps := provideForkInternalServerDeps(cfg, nonces, auth, users, members, rates)
	if deps == nil {
		deps = &routes.ForkInternalServerDeps{}
	}
	deps.ModelPlazaMedia = modelPlazaMedia
	deps.ModelCatalog = modelCatalog
	deps.MediaPublish = mediaPublish
	return deps
}
