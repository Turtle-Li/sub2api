//go:build integration

package routes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

type shopPGRedisNonces struct {
	redis  *redis.Client
	prefix string
}

func (r shopPGRedisNonces) Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error) {
	return r.redis.SetNX(ctx, r.prefix+service+":"+nonce, 1, ttl).Result()
}

type shopInternalSenderFixture struct {
	mu         sync.Mutex
	mail, chat []string
}

func (m *shopInternalSenderFixture) SendEmail(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mail = append(m.mail, to+"|"+subject+"|"+body)
	return nil
}
func (m *shopInternalSenderFixture) SendText(_ context.Context, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.chat = append(m.chat, text)
	return nil
}

// The environment may point to a disposable loopback PostgreSQL and Redis;
// when unset (such as in GitHub CI), launch disposable local containers so
// the integration test never skips.
func TestShopInternalRoutesPostgres18Redis84(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn, addr := os.Getenv("SHOP_TEST_PG_DSN"), os.Getenv("SHOP_TEST_REDIS_ADDR")
	if dsn == "" {
		pgContainer, err := tcpostgres.Run(ctx, "postgres:18-alpine",
			tcpostgres.WithDatabase("postgres"),
			tcpostgres.WithUsername("postgres"),
			tcpostgres.WithPassword("postgres"),
			tcpostgres.BasicWaitStrategies(),
		)
		require.NoError(t, err)
		t.Cleanup(func() { _ = pgContainer.Terminate(context.Background()) })
		dsn, err = pgContainer.ConnectionString(ctx, "sslmode=disable")
		require.NoError(t, err)
	}
	if addr == "" {
		redisContainer, err := tcredis.Run(ctx, "redis:8.4-alpine")
		require.NoError(t, err)
		t.Cleanup(func() { _ = redisContainer.Terminate(context.Background()) })
		addr, err = redisContainer.Endpoint(ctx, "")
		require.NoError(t, err)
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"127.0.0.1", "localhost"}, parsed.Hostname(), "run on a disposable local PostgreSQL fixture")
	require.True(t, strings.HasPrefix(addr, "127.0.0.1:") || strings.HasPrefix(addr, "localhost:"), "run on a disposable local Redis fixture")
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	dbName := "shop_http_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.ExecContext(ctx, "CREATE DATABASE "+dbName)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = root.ExecContext(context.Background(), "DROP DATABASE "+dbName+" WITH (FORCE)") })
	parsed.Path = "/" + dbName
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	var version int
	require.NoError(t, db.QueryRowContext(ctx, "SHOW server_version_num").Scan(&version))
	require.Equal(t, 18, version/10000)
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	redisClient := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = redisClient.Close() })
	redisInfo, err := redisClient.Info(ctx, "server").Result()
	require.NoError(t, err)
	require.Contains(t, redisInfo, "redis_version:8.4.")

	const caller = "sub2-ext"
	const wrongScope = "sub2-monitor"
	secret := strings.Repeat("s", 32)
	enabled := true
	cfg := &config.Config{InternalAPI: config.InternalAPIConfig{Enabled: true, AllowedCIDRs: []string{"127.0.0.1/32"}, MaxTimestampSkewSec: 45, NonceTTLSec: 120,
		Services: map[string]config.InternalServiceCredential{
			caller:     {Secret: secret, Enabled: &enabled, Scopes: []string{middleware.InternalShopScope}},
			wrongScope: {Secret: secret, Enabled: &enabled, Scopes: []string{middleware.InternalMonitorScope}},
		}}}
	require.NoError(t, cfg.InternalAPI.Validate())
	settingRepo := repository.NewSettingRepository(client)
	require.NoError(t, settingRepo.Set(ctx, service.SettingKeyFrontendURL, "https://shop.example.test"))
	settings := service.NewSettingService(settingRepo, cfg)
	senders := &shopInternalSenderFixture{}
	shop := service.NewShopServiceWithNotificationSenders(client, nil, cfg, settings, senders, senders)
	hmac := middleware.NewInternalHMAC(cfg.InternalAPI, cfg.InternalAPI, shopPGRedisNonces{redisClient, dbName + ":"})
	r := gin.New()
	registerInternalShopRoutes(RootScope{Engine: r, Handlers: &handler.Handlers{Shop: handler.NewShopHandler(shop, nil, nil, nil, settings)}, Cfg: cfg, InternalDeps: &ForkInternalServerDeps{HMAC: hmac}})
	require.Len(t, r.Routes(), 6)
	invoke := func(method, path, identity string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			require.NoError(t, err)
		}
		req := httptest.NewRequest(method, service.ExtShopInternalPrefix+path, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:33221"
		if identity != "" {
			require.NoError(t, internalrequest.Sign(req, body, identity, secret, "", time.Now()))
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	require.Equal(t, 401, invoke("GET", "/orders/sync", "", nil).Code)
	require.Equal(t, 403, invoke("GET", "/orders/sync", wrongScope, nil).Code)
	replayReq := httptest.NewRequest("GET", service.ExtShopInternalPrefix+"/orders/sync", nil)
	replayReq.RemoteAddr = "127.0.0.1:33221"
	require.NoError(t, internalrequest.Sign(replayReq, nil, caller, secret, "", time.Now()))
	nonce := replayReq.Header.Get("X-Sub2-Nonce")
	firstNonce := httptest.NewRecorder()
	r.ServeHTTP(firstNonce, replayReq)
	require.Equal(t, 200, firstNonce.Code, firstNonce.Body.String())
	require.EqualValues(t, 1, redisClient.Exists(ctx, dbName+":"+caller+":"+nonce).Val())
	secondNonce := httptest.NewRecorder()
	r.ServeHTTP(secondNonce, replayReq)
	require.Equal(t, 401, secondNonce.Code, secondNonce.Body.String())

	user := client.User.Create().SetEmail("buyer@example.test").SetPasswordHash("fixture-only").SetUsername("shop buyer").SaveX(ctx)
	updated := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	paid := updated.Add(-time.Minute)
	create := func(orderType string) *dbent.PaymentOrder {
		return client.PaymentOrder.Create().SetUserID(user.ID).SetUserEmail(user.Email).SetUserName(user.Username).
			SetAmount(0).SetPayAmount(108).SetFeeRate(0).SetRechargeCode(uuid.NewString()).SetOutTradeNo("shop_" + uuid.NewString()).
			SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetOrderType(orderType).SetStatus(service.OrderStatusPaid).
			SetPaidAt(paid).SetExpiresAt(updated.Add(time.Hour)).SetClientIP("127.0.0.1").SetSrcHost("shop.example.test").SetUpdatedAt(updated).SaveX(ctx)
	}
	one := create(payment.OrderTypeManualShop)
	other := create(payment.OrderTypeBalance)
	held := create(payment.OrderTypeManualShop)
	_, err = db.ExecContext(ctx, "INSERT INTO unified_payment_refund_events(id,order_id,action,detail) VALUES ($1,$2,$3,'{}')", uuid.NewString(), held.ID, "UNIFIED_PAYMENT_EVENT_REJECTED")
	require.NoError(t, err)
	orderPath := func(id int64, suffix string) string { return fmt.Sprintf("/orders/%d/%s", id, suffix) }
	status := func(rec *httptest.ResponseRecorder, code int, reason string) {
		t.Helper()
		require.Equal(t, code, rec.Code, rec.Body.String())
		if reason != "" {
			require.Contains(t, rec.Body.String(), reason)
		}
	}
	t.Run("stable sync and live fence", func(t *testing.T) {
		for _, query := range []string{"?limit=0", "?limit=201", "?after_id=-1", "?updated_after=now", "?limit=1&limit=2"} {
			status(invoke("GET", "/orders/sync"+query, caller, nil), 400, "INVALID_REQUEST")
		}
		first := invoke("GET", "/orders/sync?limit=1", caller, nil)
		status(first, 200, "")
		var page service.ExtShopSyncPage
		require.NoError(t, json.Unmarshal(first.Body.Bytes(), &page))
		require.Len(t, page.Orders, 1)
		require.Equal(t, one.ID, page.Orders[0].OrderID)
		require.True(t, page.HasMore)
		require.False(t, page.Orders[0].FinancialReviewHeld)
		require.Equal(t, "https://shop.example.test", page.FrontendURL)
		require.Equal(t, one.ID, page.NextAfterID)
		require.True(t, page.NextUpdatedAfter.Equal(updated))
		cursor := "?limit=1&updated_after=" + url.QueryEscape(page.NextUpdatedAfter.Format(time.RFC3339Nano)) + fmt.Sprintf("&after_id=%d", page.NextAfterID)
		next := invoke("GET", "/orders/sync"+cursor, caller, nil)
		status(next, 200, "")
		require.NoError(t, json.Unmarshal(next.Body.Bytes(), &page))
		require.Len(t, page.Orders, 1)
		require.Equal(t, held.ID, page.Orders[0].OrderID)
		require.True(t, page.Orders[0].FinancialReviewHeld)
		require.False(t, page.HasMore)
		state := invoke("GET", orderPath(held.ID, "state"), caller, nil)
		status(state, 200, "")
		var projection service.ExtShopState
		require.NoError(t, json.Unmarshal(state.Body.Bytes(), &projection))
		require.Equal(t, held.ID, projection.OrderID)
		require.True(t, projection.FinancialReviewHeld)
		require.Equal(t, page.FrontendURL, projection.FrontendURL)
		status(invoke("GET", orderPath(other.ID, "state"), caller, nil), 404, "NOT_FOUND")
		status(invoke("GET", orderPath(0, "state"), caller, nil), 400, "INVALID_REQUEST")
	})
	t.Run("complete transactional idempotency and fence", func(t *testing.T) {
		payload := service.ExtShopCompleteRequest{IdempotencyKey: "fixture-complete", ExpectedPaidAt: paid, CompletedAt: updated, AuditEvent: "SHOP_EXT_COMPLETED", AuditActor: "admin:1", AuditDetail: map[string]any{"revision": 1}}
		wrong := payload
		wrong.ExpectedPaidAt = paid.Add(time.Microsecond)
		status(invoke("POST", orderPath(one.ID, "complete"), caller, wrong), 409, "SHOP_PAYMENT_NOT_ACTIONABLE")
		status(invoke("POST", orderPath(other.ID, "complete"), caller, payload), 404, "NOT_FOUND")
		status(invoke("POST", orderPath(held.ID, "complete"), caller, payload), 409, "SHOP_FINANCIAL_REVIEW")
		require.Equal(t, service.OrderStatusPaid, client.PaymentOrder.GetX(ctx, held.ID).Status)
		require.Zero(t, client.PaymentAuditLog.Query().CountX(ctx))
		invalid := payload
		invalid.AuditEvent = strings.Repeat("e", 51)
		status(invoke("POST", orderPath(one.ID, "complete"), caller, invalid), 400, "INVALID_REQUEST")
		replies := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			go func() { replies <- invoke("POST", orderPath(one.ID, "complete"), caller, payload) }()
		}
		first, replay := <-replies, <-replies
		status(first, 200, "COMPLETED")
		status(replay, 200, "COMPLETED")
		require.JSONEq(t, first.Body.String(), replay.Body.String())
		changed := payload
		changed.AuditDetail = map[string]any{"revision": 2}
		status(invoke("POST", orderPath(one.ID, "complete"), caller, changed), 409, "IDEMPOTENCY_KEY_CONFLICT")
		status(invoke("POST", orderPath(held.ID, "complete"), caller, payload), 409, "IDEMPOTENCY_KEY_CONFLICT")
		require.Equal(t, 1, client.PaymentAuditLog.Query().CountX(ctx))
		completed := client.PaymentOrder.GetX(ctx, one.ID)
		require.Equal(t, service.OrderStatusCompleted, completed.Status)
		require.True(t, completed.CompletedAt.Equal(updated))
		var ttl int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT round(extract(epoch FROM (expires_at-updated_at)))::int FROM idempotency_records WHERE scope='ext:shop:complete'`).Scan(&ttl))
		require.Equal(t, 604800, ttl)
	})
	t.Run("audit and notifications narrow and idempotent", func(t *testing.T) {
		audit := service.ExtShopAuditRequest{IdempotencyKey: "fixture-audit", Event: "SHOP_EXT_INPUT_REVEALED_1", Actor: "admin:1", Detail: map[string]any{"input_revision": 1}}
		status(invoke("POST", orderPath(other.ID, "audit"), caller, audit), 404, "NOT_FOUND")
		for range 2 {
			status(invoke("POST", orderPath(one.ID, "audit"), caller, audit), 200, `"recorded":true`)
		}
		audit.Detail = map[string]any{"revision": 2}
		status(invoke("POST", orderPath(one.ID, "audit"), caller, audit), 409, "IDEMPOTENCY_KEY_CONFLICT")
		require.Equal(t, 2, client.PaymentAuditLog.Query().CountX(ctx))
		email := service.ExtShopEmailRequest{OrderID: one.ID, IdempotencyKey: "fixture-email", Subject: "Delivered", HTMLBody: "<p>test</p>"}
		status(invoke("POST", "/notifications/email", caller, map[string]any{"order_id": one.ID, "to": "attacker@example.test", "subject": "test", "html_body": "test", "idempotency_key": "invalid"}), 400, "INVALID_REQUEST")
		invalidEmail := email
		invalidEmail.Subject = strings.Repeat("s", 257)
		status(invoke("POST", "/notifications/email", caller, invalidEmail), 400, "INVALID_REQUEST")
		invalidEmail = email
		invalidEmail.HTMLBody = strings.Repeat("x", (128<<10)+1)
		status(invoke("POST", "/notifications/email", caller, invalidEmail), 400, "INVALID_REQUEST")
		invalidEmail = email
		invalidEmail.OrderID = other.ID
		status(invoke("POST", "/notifications/email", caller, invalidEmail), 404, "NOT_FOUND")
		msg := service.ExtShopFeishuRequest{OrderID: one.ID, IdempotencyKey: "fixture-feishu", Message: "Delivered test order"}
		invalidFeishu := msg
		invalidFeishu.Message = "bad\x00text"
		status(invoke("POST", "/notifications/feishu", caller, invalidFeishu), 400, "INVALID_REQUEST")
		invalidFeishu = msg
		invalidFeishu.OrderID = other.ID
		status(invoke("POST", "/notifications/feishu", caller, invalidFeishu), 404, "NOT_FOUND")
		for range 2 {
			status(invoke("POST", "/notifications/email", caller, email), 200, `"sent":true`)
			status(invoke("POST", "/notifications/feishu", caller, msg), 200, `"sent":true`)
		}
		senders.mu.Lock()
		defer senders.mu.Unlock()
		require.Equal(t, []string{"buyer@example.test|Delivered|<p>test</p>"}, senders.mail)
		require.Equal(t, []string{msg.Message}, senders.chat)
	})
}
