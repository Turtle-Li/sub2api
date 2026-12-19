//go:build integration

package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func issueM2Token(t *testing.T, s *service.CLIOAuthService, user int64, scopes ...string) string {
	t.Helper()
	v := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(v))
	a := service.CLIOAuthAuthorizeInput{ClientID: service.CLIClientID, ResponseType: "code", RedirectURI: "http://127.0.0.1:3132/callback", Scope: strings.Join(scopes, " "), State: "state", CodeChallengeMethod: "S256", CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), DeviceName: "CLI test"}
	raw, e := s.Decide(t.Context(), user, service.CLIOAuthConsentInput{Authorization: a, Approved: true, Scopes: scopes})
	require.NoError(t, e)
	redirect, e := url.Parse(raw)
	require.NoError(t, e)
	pair, e := s.Token(t.Context(), service.CLIOAuthTokenInput{GrantType: "authorization_code", ClientID: service.CLIClientID, Code: redirect.Query().Get("code"), CodeVerifier: v, RedirectURI: a.RedirectURI})
	require.NoError(t, e)
	return pair.AccessToken
}

func m2Call(r *gin.Engine, method, path, token, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func cleanupCommittedUser(t *testing.T, id int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM usage_logs WHERE user_id=$1`,
			`DELETE FROM user_custom_voices WHERE user_id=$1`,
			`DELETE FROM cli_idempotency_keys WHERE user_id=$1`,
			`DELETE FROM cli_oauth_grants WHERE user_id=$1`,
			`DELETE FROM bonus_balance_buckets WHERE user_id=$1`,
			`DELETE FROM user_membership_overrides WHERE user_id=$1`,
			`DELETE FROM user_allowed_groups WHERE user_id=$1`,
			`DELETE FROM creative_canvases WHERE user_id=$1`,
			`DELETE FROM video_studio_jobs WHERE user_id=$1`,
			`DELETE FROM batch_image_jobs WHERE user_id=$1`,
			`DELETE FROM api_keys WHERE user_id=$1`,
			`DELETE FROM users WHERE id=$1`,
		} {
			_, err := integrationDB.ExecContext(ctx, q, id)
			require.NoError(t, err, q)
		}
	})
}

func cleanupCommittedAccount(t *testing.T, id int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM usage_logs WHERE account_id=$1`,
			`DELETE FROM user_custom_voices WHERE account_id=$1`,
			`DELETE FROM account_groups WHERE account_id=$1`,
			`DELETE FROM accounts WHERE id=$1`,
		} {
			_, err := integrationDB.ExecContext(ctx, q, id)
			require.NoError(t, err, q)
		}
	})
}

func cleanupCommittedGroup(t *testing.T, id int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM usage_logs WHERE group_id=$1`,
			`DELETE FROM user_custom_voices WHERE group_id=$1`,
			`DELETE FROM account_groups WHERE group_id=$1`,
			`DELETE FROM user_allowed_groups WHERE group_id=$1`,
			`DELETE FROM api_keys WHERE group_id=$1`,
			`DELETE FROM groups WHERE id=$1`,
		} {
			_, err := integrationDB.ExecContext(ctx, q, id)
			require.NoError(t, err, q)
		}
	})
}

func TestCLIPaidConcurrentPostgresGate(t *testing.T) {
	u := mustCreateUser(t, testEntClient(t), &service.User{})
	cleanupCommittedUser(t, u.ID)
	s := service.NewCLIOAuthService(NewCLIOAuthRepository(integrationDB), NewUserRepository(integrationEntClient, integrationDB))
	token := issueM2Token(t, s, u.ID, "media:image:create")
	r := gin.New()
	entered, release := make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	group := r.Group("/", middleware.CLIOAuthAuth(s), middleware.RequireCLIScope("media:image:create"))
	group.POST("/pay", handler.CLIPaidGate(s.PaidStore(), "image:create", false), handler.CLIDispatch(func(c *gin.Context) {
		if count.Add(1) == 1 {
			close(entered)
			<-release
		}
		c.JSON(202, gin.H{"id": "batch-test", "status": "queued"})
	}))
	call := func(body string) *httptest.ResponseRecorder {
		return m2Call(r, "POST", "/pay", token, "same-key", body)
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- call(`{"model":"test"}`) }()
	select {
	case <-entered:
	case w := <-result:
		t.Fatalf("first request %d %s", w.Code, w.Body.String())
	case <-t.Context().Done():
		t.Fatal("no claim")
	}
	w := call(`{"model":"test"}`)
	close(release)
	require.Equal(t, 409, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
	first := <-result
	require.Equal(t, 202, first.Code)
	w = call(`{ "model": "test" }`)
	require.Equal(t, "true", w.Header().Get("X-Idempotency-Replayed"))
	require.JSONEq(t, first.Body.String(), w.Body.String())
	w = call(`{"model":"different"}`)
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "IDEMPOTENCY_CONFLICT")
	require.EqualValues(t, 1, count.Load())
	db, e := sql.Open("postgres", integrationDSN)
	require.NoError(t, e)
	require.NoError(t, db.Close())
	group.POST("/offline", handler.CLIPaidGate(&cliOAuthRepository{db: db}, "image:create", false), func(c *gin.Context) { t.Error("unclaimed dispatch") })
	w = m2Call(r, "POST", "/offline", token, "same-key", `{}`)
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), "CLI_IDEMPOTENCY_UNAVAILABLE")
}

func TestCLIPaidMediaAndCanvasHTTP(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	c := testEntClient(t)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.VideoStudioShareConfiguredGroups = true
	cfg.BatchImage.Enabled = true
	cfg.Gateway.CreativeCanvasEnabled = true
	users := NewUserRepository(c, db)
	groups := NewGroupRepository(c, db)
	accounts := NewAccountRepository(c, db, nil)
	keys := service.NewAPIKeyService(NewAPIKeyRepository(c, db), users, groups, nil, nil, nil, cfg)
	ledger := NewUsageBillingRepository(c, db)
	settings := service.NewSettingService(NewSettingRepository(c), cfg)
	u := mustCreateUser(t, c, &service.User{})
	sqlExec := func(q string, args ...any) {
		t.Helper()
		_, e := db.ExecContext(ctx, q, args...)
		require.NoError(t, e)
	}
	const imageModel = "gpt-image-2.6-flare"
	group := func(model, host string, exclusive bool) (int64, int64) {
		g := mustCreateGroup(t, c, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, IsExclusive: exclusive, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{model}}})
		a := mustCreateAccount(t, c, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture", "base_url": host, "model_mapping": map[string]any{model: model}}, Concurrency: 5})
		mustBindAccountToGroup(t, c, a.ID, g.ID, 1)
		cleanupCommittedGroup(t, g.ID)
		cleanupCommittedAccount(t, a.ID)
		sqlExec(`UPDATE groups SET allow_image_generation=true,allow_batch_image_generation=true,image_price_1k=.2,batch_image_hold_multiplier=1,video_price_720p=.15 WHERE id=$1`, g.ID)
		return g.ID, a.ID
	}
	ig, ia := group(imageModel, "https://openai.example/v1", false)
	vg, va := group(service.MuseVideoModel, "https://studio-muse.invalid/v1", true)
	cleanupCommittedUser(t, u.ID)
	cfg.Gateway.VideoStudioMuseGroupID = vg
	old, e := settings.ImageStudioWalletConfig(ctx)
	require.NoError(t, e)
	wallet := service.ImageStudioWalletConfig{GroupID: ig, AccountIDs: []int64{ia}}
	_, e = settings.SetImageStudioWalletConfig(ctx, old, wallet)
	require.NoError(t, e)
	t.Cleanup(func() {
		_, err := settings.SetImageStudioWalletConfig(context.Background(), wallet, old)
		require.NoError(t, err)
	})
	sqlExec(`UPDATE users SET balance=0,bonus_balance=5 WHERE id=$1`, u.ID)
	sqlExec(`INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at) VALUES($1,'m2',5,5,now()+interval '1 day')`, u.ID)
	gp := service.NewBillingService(cfg, nil)
	mp := service.NewModelPricingResolver(nil, gp)
	con := service.NewConcurrencyService(NewConcurrencyCache(integrationRedis, 2, 15))
	bc := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(bc.Stop)
	up := &localMuseStudioUpstream{account: va, native: "task_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]}
	gw := service.NewOpenAIGatewayService(accounts, NewUsageLogRepository(c, db), ledger, users, nil, nil, NewGatewayCache(integrationRedis), cfg, nil, con, gp, nil, bc, up, nil, nil, nil, mp, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	image := &agentImageFixture{name: service.BatchImageProviderOpenAI}
	bs := service.NewBatchImagePublicService(NewBatchImageRepository(db, nil), accounts, groups, nil, NewBatchImageQueue(integrationRedis, cfg), &service.BatchImageModelPricingResolver{Resolver: mp}, ledger, nil, cfg)
	bs.ProviderRegistry = service.NewBatchImageProviderRegistry(image)
	oauth := service.NewCLIOAuthService(NewCLIOAuthRepository(db), users)
	h := &handler.Handlers{CLIOAuth: handler.NewCLIOAuthHandler(oauth, nil, settings, cfg), OpenAIGateway: handler.NewOpenAIGatewayHandler(gw, con, bc, keys, nil, nil, nil, nil, cfg), BatchImage: handler.NewBatchImageHandler(bs, nil, nil), CreativeCanvas: handler.NewCreativeCanvasHandler(NewCreativeCanvasRepository(db), keys, gw, nil, cfg)}
	r := gin.New()
	routes.RegisterCLIRoutes(r, r.Group("/api/v1"), h, func(c *gin.Context) { c.Next() }, settings, middleware.NewPanelRateLimiter(integrationRedis, settings), keys, nil, cfg, integrationRedis)
	token := issueM2Token(t, oauth, u.ID, "canvas:write", "media:image:create", "media:video:create")
	const root = "/api/v1/cli/v1/"
	call := func(path, key, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := m2Call(r, "POST", root+path, token, key, body)
		require.Equal(t, status, w.Code, "%s: %s", path, w.Body.String())
		return w
	}
	img := `{"model":"gpt-image-2.6-flare","image_size":"1K","items":[{"prompt":"cube"}]}`
	for _, path := range []string{"image/jobs/quote", "image/jobs?dry_run=true"} {
		w := call(path, "", img, 200)
		require.True(t, gjson.Get(w.Body.String(), "data.bonus_balance_allowed").Bool())
		require.InDelta(t, .2, gjson.Get(w.Body.String(), "data.estimated_max_cost").Float(), 1e-8)
	}
	vid := map[string]any{"model": service.MuseVideoModel, "prompt": "cube", "resolution": "720p", "extra": "soft light", "timeout": 120}
	body := func() string { b, e := json.Marshal(vid); require.NoError(t, e); return string(b) }
	call("video/jobs/quote", "", body(), 403)
	sqlExec(`INSERT INTO user_allowed_groups(user_id,group_id) VALUES($1,$2)`, u.ID, vg)
	wInsuff := call("video/jobs/quote", "", body(), 200)
	require.False(t, gjson.Get(wInsuff.Body.String(), "data.billing.sufficient").Bool())
	require.Equal(t, "INSUFFICIENT_BALANCE", gjson.Get(wInsuff.Body.String(), "data.billing.insufficient_code").String())
	require.Greater(t, gjson.Get(wInsuff.Body.String(), "data.estimated_max_cost").Float(), 0.0)
	sqlExec(`UPDATE users SET balance=3 WHERE id=$1`, u.ID)
	var revision string
	for _, path := range []string{"video/jobs/quote", "video/jobs?dry_run=true"} {
		w := call(path, "", body(), 200)
		require.False(t, gjson.Get(w.Body.String(), "data.bonus_balance_allowed").Bool())
		require.True(t, gjson.Get(w.Body.String(), "data.billing.sufficient").Bool())
		revision = gjson.Get(w.Body.String(), "data.pricing_revision").String()
		require.Len(t, revision, 64)
	}
	w := call("canvases", "", `{"title":"CLI board"}`, 200)
	id := gjson.Get(w.Body.String(), "data.id").String()
	require.NotEmpty(t, id)
	w = m2Call(r, "PUT", root+"canvases/"+id, token, "", `{"title":"stale","revision":10,"document":{"viewport":{"zoom":1},"nodes":[],"edges":[]}}`)
	require.Equal(t, 409, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "CANVAS_REVISION_CONFLICT")
	var count int
	for _, table := range []string{"cli_idempotency_keys", "batch_image_jobs", "video_studio_jobs", "api_keys"} {
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM `+table+` WHERE user_id=$1`, u.ID).Scan(&count))
		require.Zero(t, count, table)
	}
	var cash, bonus, frozen float64
	require.NoError(t, db.QueryRow(`SELECT balance,bonus_balance,frozen_balance FROM users WHERE id=$1`, u.ID).Scan(&cash, &bonus, &frozen))
	require.Equal(t, []float64{3, 5, 0}, []float64{cash, bonus, frozen})
	require.Zero(t, up.creates.Load())
	require.Zero(t, image.posts)
	// /quote endpoints are intentionally exempt from the strict CLIPaid() write bucket;
	// only dry_run on the write path (2 calls above) plus actual paid writes consume it.
	// A transport that loses the receipt must leave BOTH the job and the claim discoverable.
	vid["quote_id"], vid["request_id"] = revision, uuid.NewString()
	up.ambiguous.Store(true)
	w = call("video/jobs", "ambiguous", body(), 409)
	require.Contains(t, w.Body.String(), "poll_only")
	w = call("video/jobs", "ambiguous", body(), 409)
	require.Contains(t, w.Body.String(), vid["request_id"])
	// Exhaust the remaining 4 slots in the 8/min account-wide paid write bucket without creating new upstream jobs.
	for range 4 {
		w = call("video/jobs", "ambiguous", body(), 409)
		require.Contains(t, w.Body.String(), vid["request_id"])
	}
	require.EqualValues(t, 1, up.creates.Load())
	require.Contains(t, call("video/jobs", "other-key", body(), 429).Body.String(), "RATE")
	// Even while the paid write bucket is saturated, zero-cost /quote endpoints remain available.
	call("video/jobs/quote", "", body(), 200)
	// A different owner has an independent write budget and its own price revision.
	other := mustCreateUser(t, c, &service.User{Balance: 4})
	cleanupCommittedUser(t, other.ID)
	token = issueM2Token(t, oauth, other.ID, "media:image:create", "media:video:create")
	sqlExec(`INSERT INTO user_allowed_groups(user_id,group_id) VALUES($1,$2)`, other.ID, vg)
	up.ambiguous.Store(false)
	delete(vid, "quote_id")
	vid["request_id"] = uuid.NewString()
	w = call("video/jobs/quote", "", body(), 200)
	vid["quote_id"] = gjson.Get(w.Body.String(), "data.pricing_revision").String()
	for _, pair := range []struct {
		path, body string
		code       int
	}{{"image/jobs", img, 200}, {"video/jobs", body(), 202}} {
		first := call(pair.path, "ownerkey", pair.body, pair.code)
		again := call(pair.path, "ownerkey", pair.body, pair.code)
		require.Equal(t, "true", again.Header().Get("X-Idempotency-Replayed"))
		require.JSONEq(t, first.Body.String(), again.Body.String())
	}
	require.EqualValues(t, 2, up.creates.Load())
	require.Equal(t, 1, image.posts)
}
