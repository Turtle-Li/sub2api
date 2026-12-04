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
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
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
	require.NoError(t, cfg.ExtBridge.Validate())
	require.NoError(t, cfg.InternalAPI.Validate())
	settings := service.NewSettingService(settingsRepo, cfg)
	auth := service.NewAuthService(client, repo, nil, nil, cfg, settings, nil, nil, nil, nil, nil, nil, nil)
	members := repository.NewMembershipRepository(db)
	rates := repository.NewUserGroupRateRepository(db)
	tokens := gin.H{}
	for _, role := range []string{service.RoleUser, service.RoleAdmin} {
		email := role + "-ext-phase1a@example.invalid"
		u, err := repo.GetByEmail(ctx, email)
		if err != nil {
			require.ErrorIs(t, err, service.ErrUserNotFound)
			u = &service.User{Email: email, PasswordHash: "fixture-password-not-a-login", Role: role, Status: service.StatusActive, Concurrency: 2}
			require.NoError(t, repo.Create(ctx, u))
		}
		token, err := auth.GenerateToken(ctx, u)
		require.NoError(t, err)
		tokens[role] = token
		tokens[role+"_id"] = u.ID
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
	routes.RegisterForkRootRoutes(routes.RootScope{Engine: r, V1: r.Group("/api/v1"), Handlers: &handler.Handlers{Shop: &handler.ShopHandler{}},
		JWTAuth: middleware.NewJWTAuthMiddleware(auth, userSvc, settings, nil), AdminAuth: middleware.NewAdminAuthMiddleware(auth, userSvc, settings, nil),
		AuditLog: func(c *gin.Context) { c.Next() }, PanelRateLimiter: middleware.NewPanelRateLimiter(rdb, settings), SettingService: settings, Cfg: cfg, InternalDeps: deps})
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
