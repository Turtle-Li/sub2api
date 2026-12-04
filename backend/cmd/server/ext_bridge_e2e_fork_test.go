package main

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// This opt-in test binary is the Core process used by the independent ext module's E2E.
// It runs the fork routes, production JWT/admin/HMAC middleware and the actual
// introspection handler with real Core PostgreSQL repositories and nonce Redis.
func TestExtBridgeCoreFixtureProcess(t *testing.T) {
	dsn := os.Getenv("PHASE1A_CORE_FIXTURE_DSN")
	if dsn == "" {
		t.Skip("opt-in cross-process fixture")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Equal(t, "/phase1a", u.Path)
	h, _, err := net.SplitHostPort(os.Getenv("PHASE1A_CORE_FIXTURE_REDIS"))
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", h)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := repository.NewUserRepository(client, db)
	settingsRepo := repository.NewSettingRepository(client)
	userSvc := service.NewUserService(repo, settingsRepo, nil, nil)
	enabled := true
	cfg := &config.Config{JWT: config.JWTConfig{Secret: strings.Repeat("fixture-jwt-", 4), ExpireHour: 1},
		InternalAPI: config.InternalAPIConfig{Enabled: true, MaxTimestampSkewSec: 60, NonceTTLSec: 120, AllowedCIDRs: []string{"127.0.0.1/32"}, Services: map[string]config.InternalServiceCredential{"sub2-ext": {Enabled: &enabled, Secret: strings.Repeat("ext-outbound-", 3), Scopes: []string{"auth:introspect"}}}},
		ExtBridge:   config.ExtBridgeConfig{Enabled: true, TargetBaseURL: os.Getenv("PHASE1A_CORE_FIXTURE_EXT"), BridgeServiceName: "core-bridge", BridgeSecret: strings.Repeat("core-bridge-", 3), TimeoutSec: 2, CircuitFailureThreshold: 2, CircuitOpenSec: 15, Modules: map[string]config.ExtBridgeModuleConfig{"echo": {State: os.Getenv("PHASE1A_CORE_FIXTURE_MODE")}}},
	}
	monitorState := os.Getenv("PHASE1C_MONITOR_STATE")
	if monitorState != "" {
		require.Contains(t, []string{"core", "frozen", "ext"}, monitorState)
		cfg.ExtBridge.Modules[service.ExtMonitorV3Module] = config.ExtBridgeModuleConfig{State: monitorState}
		credential := cfg.InternalAPI.Services["sub2-ext"]
		credential.Scopes = append(credential.Scopes, "monitor:operate")
		cfg.InternalAPI.Services["sub2-ext"] = credential
		// Never overwrite a subsequent /mode write on restart.
		_, err = db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES ($1,'v3'),($2,'true') ON CONFLICT (key) DO NOTHING`, service.SettingKeyChannelMonitorMode, service.SettingKeyChannelMonitorEnabled)
		require.NoError(t, err)
	}
	rewardsState := os.Getenv("PHASE1B_REWARDS_STATE")
	var verifier *fixtureTurnstileVerifier
	if rewardsState != "" {
		require.Contains(t, []string{"core", "frozen", "ext"}, rewardsState)
		cfg.ExtBridge.Modules["rewards"] = config.ExtBridgeModuleConfig{State: rewardsState}
		cfg.ExtBridge.WebhookServiceName = "core-webhook"
		cfg.ExtBridge.WebhookSecret = os.Getenv("PHASE1B_WEBHOOK_SECRET")
		cfg.ExtBridge.TimeoutSec = 12
		cfg.ExtBridge.CircuitFailureThreshold = 10
		credential := cfg.InternalAPI.Services["sub2-ext"]
		credential.Scopes = append(credential.Scopes, "rewards:operate")
		cfg.InternalAPI.Services["sub2-ext"] = credential
		verifier = &fixtureTurnstileVerifier{}
		require.NoError(t, settingsRepo.SetMultiple(ctx, map[string]string{
			service.SettingKeyTurnstileEnabled: "true", service.SettingKeyTurnstileSecretKey: "fixture-turnstile-secret",
			service.SettingKeyTurnstileSiteKey: "fixture-turnstile-site",
		}))
	}
	require.NoError(t, cfg.ExtBridge.Validate())
	require.NoError(t, cfg.InternalAPI.Validate())
	settings := service.NewSettingService(settingsRepo, cfg)
	var turnstile *service.TurnstileService
	if verifier != nil {
		turnstile = service.NewTurnstileService(settings, verifier)
	}
	auth := service.NewAuthService(client, repo, nil, nil, cfg, settings, nil, turnstile, nil, nil, nil, nil, nil)
	members := repository.NewMembershipRepository(db)
	rates := repository.NewUserGroupRateRepository(db)
	tokens := gin.H{}
	identities := []string{service.RoleUser, service.RoleAdmin}
	if rewardsState != "" {
		identities = append(identities, "replay", "native", "fresh", "untouched", "drain")
	}
	for _, identity := range identities {
		role := service.RoleUser
		if identity == service.RoleAdmin {
			role = service.RoleAdmin
		}
		email := identity + "-ext-phase1a@example.invalid"
		u, err := repo.GetByEmail(ctx, email)
		if err != nil {
			require.ErrorIs(t, err, service.ErrUserNotFound)
			u = &service.User{Email: email, PasswordHash: "fixture-password-not-a-login", Role: role, Status: service.StatusActive, Concurrency: 2}
			require.NoError(t, repo.Create(ctx, u))
		}
		token, err := auth.GenerateToken(ctx, u)
		require.NoError(t, err)
		tokens[identity] = token
		tokens[identity+"_id"] = u.ID
	}
	rdb := redis.NewClient(&redis.Options{Addr: os.Getenv("PHASE1A_CORE_FIXTURE_REDIS")})
	defer func() { _ = rdb.Close() }()
	require.NoError(t, rdb.Ping(ctx).Err())
	intAuth := ProvideInternalAuthHandler(cfg, auth, userSvc, settings, members)
	deps := provideForkInternalServerDeps(cfg, NewRedisInternalNonceStore(rdb), intAuth, userSvc, members, rates)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	r.Use(middleware.SessionBindingContext(cfg), gin.Recovery())
	r.GET("/fixture-tokens", func(c *gin.Context) { c.JSON(http.StatusOK, tokens) })
	r.GET("/fixture-circuit", func(c *gin.Context) { c.JSON(http.StatusOK, deps.ExtBridge.Snapshot("echo")) })
	v1 := r.Group("/api/v1")
	handlers := &handler.Handlers{Shop: &handler.ShopHandler{}}
	jwtAuth := middleware.NewJWTAuthMiddleware(auth, userSvc, settings, nil)
	adminAuth := middleware.NewAdminAuthMiddleware(auth, userSvc, settings, nil)
	audit := func(c *gin.Context) { c.Next() }
	limiter := middleware.NewPanelRateLimiter(rdb, settings)
	if rewardsState != "" {
		// Only the local harness controls X-Forwarded-For, allowing the assertion's
		// end-user IP to differ from the immediate Core ↔ extension hop.
		require.NoError(t, r.SetTrustedProxies([]string{"127.0.0.1/32"}))
		level := 1
		for _, identity := range identities {
			m, err := members.SetOverride(ctx, tokens[identity+"_id"].(int64), tokens["admin_id"].(int64), &level, "rewards fixture eligibility")
			require.NoError(t, err)
			require.Equal(t, level, m.Level)
		}
		_, err := settings.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{
			AdminUserID: tokens["admin_id"].(int64), Language: "en", Phrase: service.AdminComplianceAckPhraseEN,
			IPAddress: "127.0.0.1", UserAgent: "disposable fixture",
		})
		require.NoError(t, err)
		settings.SetScopedAdminKeyRepository(repository.NewScopedAdminKeyRepository(db))
		key, _, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{
			Name: "rewards fixture (accounts only)", Enabled: true,
			Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.read"}, AllGroups: true}}},
		}, tokens["admin_id"].(int64))
		require.NoError(t, err)
		tokens["restricted_admin_key"] = key
		billing := service.ProvideBillingCacheService(repository.NewBillingCache(rdb), repo,
			repository.NewUserSubscriptionRepository(client), repository.NewAPIKeyRepository(client, db),
			repository.NewUserRPMCache(rdb), rates, cfg, nil)
		defer billing.Stop()
		cards := service.ProvideCardCollectionService(db, rdb, nil, nil)
		defer cards.Stop()
		idem := service.ProvideIdempotencyCoordinator(repository.NewIdempotencyRepository(client, db), cfg)
		rewards, err := service.ProvideRewardsService(db, rdb, members, auth, settings, billing, cards, cfg, idem, nil, nil)
		require.NoError(t, err)
		defer rewards.Stop()
		handlers.Rewards = handler.NewRewardsHandler(rewards)
		handlers.OpenAIGateway = &handler.OpenAIGatewayHandler{}
		handlers.Admin = &handler.AdminHandlers{Account: &admin.AccountHandler{}}
		// Register production route groups (including their auth/limits). Stubbed
		// unrelated handlers are not callable through this fixture.
		onlyRewards := v1.Group("", func(c *gin.Context) {
			path := c.FullPath()
			if !strings.HasPrefix(path, "/api/v1/rewards/") && !strings.HasPrefix(path, "/api/v1/admin/rewards/") {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			c.Next()
		})
		routes.RegisterUserRoutes(onlyRewards, handlers, jwtAuth, audit, settings, limiter, nil, nil, cfg, deps.ExtBridge)
		routes.RegisterAdminRoutes(onlyRewards, handlers, adminAuth, audit,
			func(c *gin.Context) { c.Next() }, settings, limiter, deps.ExtBridge)
		r.POST("/fixture-offer-usage", func(c *gin.Context) {
			var ev service.CardUsageEvent
			if err := c.ShouldBindJSON(&ev); err != nil || ev.UserID < 1 || ev.IdemKey == "" || ev.Amount <= 0 {
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			ev.At = time.Now()
			rewards.OfferUsage(ev)
			c.Status(http.StatusAccepted)
		})
		r.GET("/fixture-rewards-metrics", func(c *gin.Context) { c.JSON(200, rewards.ExtMetricsSnapshot()) })
		r.GET("/fixture-captcha", func(c *gin.Context) {
			verifier.mu.Lock()
			defer verifier.mu.Unlock()
			c.JSON(200, gin.H{"verified_client_ips": verifier.verified})
		})
	}
	if monitorState != "" {
		registerMonitorV3Fixture(t, ctx, r, v1, db, client, rdb, cfg, settings, repo, rates, auth, userSvc, handlers, deps, jwtAuth, adminAuth, audit, limiter, tokens)
	}
	routes.RegisterForkRootRoutes(routes.RootScope{Engine: r, V1: v1, Handlers: handlers,
		JWTAuth: jwtAuth, AdminAuth: adminAuth, AuditLog: audit, PanelRateLimiter: limiter, SettingService: settings, Cfg: cfg, InternalDeps: deps})
	sock := os.Getenv("PHASE1A_CORE_FIXTURE_LISTEN")
	h, p, err := net.SplitHostPort(sock)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", h)
	_, err = strconv.ParseUint(p, 10, 16)
	require.NoError(t, err)
	lis, err := net.Listen("tcp", sock)
	require.NoError(t, err)
	require.NoError(t, http.Serve(lis, r))
}

const fixtureRewardClientIP = "203.0.113.41"

type fixtureTurnstileVerifier struct {
	mu       sync.Mutex
	verified []string
}

func (v *fixtureTurnstileVerifier) VerifyToken(_ context.Context, secret, token, ip string) (*service.TurnstileVerifyResponse, error) {
	ok := secret == "fixture-turnstile-secret" && token == "fixture-proof-for-"+fixtureRewardClientIP && ip == fixtureRewardClientIP
	if ok {
		v.mu.Lock()
		v.verified = append(v.verified, ip)
		v.mu.Unlock()
	}
	return &service.TurnstileVerifyResponse{Success: ok}, nil
}

// A separate route-only fixture mounts the same registration, middleware,
// service and repositories as Core. No upstream/account credential is issued:
// exercising a real claim stops at the fixture's intentionally absent gateway.
func registerMonitorV3Fixture(t *testing.T, ctx context.Context, r *gin.Engine, v1 *gin.RouterGroup,
	db *sql.DB, client *dbent.Client, rdb *redis.Client, cfg *config.Config, settings *service.SettingService,
	users service.UserRepository, rates service.UserGroupRateRepository, auth *service.AuthService, userSvc *service.UserService,
	handlers *handler.Handlers, deps *routes.ForkInternalServerDeps, jwtAuth middleware.JWTAuthMiddleware,
	adminAuth middleware.AdminAuthMiddleware, audit middleware.AuditLogMiddleware, limiter *middleware.PanelRateLimiter, tokens gin.H) {
	t.Helper()
	groups := repository.NewGroupRepository(client, db)
	monitorRepo := repository.NewChannelMonitorV3Repository(db)
	ext := service.ProvideExtMonitorV3(cfg, db, rdb, nil, nil)
	monitor := service.ProvideChannelMonitorV3Service(monitorRepo, groups, ext)
	access := service.NewAPIKeyService(repository.NewAPIKeyRepository(client, db), users, groups, repository.NewUserSubscriptionRepository(client), rates, nil, cfg)
	handlers.ChannelMonitorV3 = handler.NewChannelMonitorV3Handler(monitor, access, settings)
	handlers.ModelPlaza = handler.NewModelPlazaHandler(nil, access, settings, monitor)
	handlers.OpenAIGateway = &handler.OpenAIGatewayHandler{}
	handlers.Admin = &handler.AdminHandlers{Account: &admin.AccountHandler{}}
	require.NoError(t, r.SetTrustedProxies([]string{"127.0.0.1/32"}))
	adminID := tokens["admin_id"].(int64)
	_, err := settings.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{
		AdminUserID: adminID, Language: "en", Phrase: service.AdminComplianceAckPhraseEN, IPAddress: "127.0.0.1", UserAgent: "disposable monitor fixture",
	})
	require.NoError(t, err)
	settings.SetScopedAdminKeyRepository(repository.NewScopedAdminKeyRepository(db))
	key, _, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{
		Name: "monitor fixture (accounts only)", Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.read"}, AllGroups: true}}},
	}, adminID)
	require.NoError(t, err)
	tokens["restricted_admin_key"] = key
	onlyMonitor := v1.Group("", func(c *gin.Context) {
		path := c.FullPath()
		if path != "/api/v1/model-status" && !strings.Contains(path, "/channel-monitor-v3/") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	})
	routes.RegisterAuthRoutes(onlyMonitor, handlers, jwtAuth, audit, rdb, settings, limiter, deps.ExtBridge)
	routes.RegisterUserRoutes(onlyMonitor, handlers, jwtAuth, audit, settings, limiter, nil, nil, cfg, deps.ExtBridge)
	routes.RegisterAdminRoutes(onlyMonitor, handlers, adminAuth, audit, func(c *gin.Context) { c.Next() }, settings, limiter, deps.ExtBridge)
	routes.RegisterModelPlazaRoutes(onlyMonitor, handlers, middleware.NewOptionalJWTAuthMiddleware(auth, userSvc, settings, nil), settings, limiter)
	prober := service.NewChannelMonitorV3GroupProber(monitorRepo, groups, settings, nil, nil, nil, db, nil, nil, ext)
	r.POST("/fixture-run-probe-due", func(c *gin.Context) {
		offset, e := strconv.Atoi(c.DefaultQuery("offset", "0"))
		if e != nil || offset < 0 || offset > 2 {
			c.Status(http.StatusBadRequest)
			return
		}
		check, cancel := context.WithTimeout(c.Request.Context(), 500*time.Millisecond)
		defer cancel()
		// Refresh the real receipt cache after the rehearsal ages the SQL row.
		// Production refreshes it in the background on its own cadence.
		if ext.ModuleState() == "ext" {
			if err := ext.RefreshProbeConfig(check); err != nil {
				c.Status(http.StatusInternalServerError)
				return
			}
		}
		prober.RunDue(check, time.Now().UTC().Add(time.Duration(offset)*service.ChannelMonitorV3ProbeInterval))
		c.Status(http.StatusNoContent)
	})
	r.GET("/fixture-monitor-metrics", func(c *gin.Context) { c.JSON(http.StatusOK, ext.MetricsSnapshot()) })
}
