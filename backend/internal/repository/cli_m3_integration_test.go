//go:build integration

package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type m3Upstream struct {
	service.HTTPUpstream
	calls                   atomic.Int32
	mode                    int
	account                 int64
	host, contentType, body string
}

func (u *m3Upstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	expectedHost := u.host
	if expectedHost == "" {
		expectedHost = "dashscope.aliyuncs.com"
	}
	if req.URL.Host != expectedHost || id != u.account {
		return nil, errors.New("unexpected account or host")
	}
	u.calls.Add(1)
	if u.mode == 1 {
		return nil, context.DeadlineExceeded
	}
	if u.contentType != "" {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{u.contentType}}, Body: io.NopCloser(strings.NewReader(u.body))}, nil
	}
	status := 200
	body := `{"output":{"audio":{"data":"UklGRg=="}},"usage":{"characters":17}}`
	if strings.Contains(req.URL.Path, "customization") {
		body = `{"output":{"voice":"fixture-clone"}}`
	}
	if u.mode == 2 {
		status = 422
		body = `{"message":"invalid sample"}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

const m3model = "qwen3-tts-vc"

type m3Fixture struct {
	r             *gin.Engine
	uid, gid, aid int64
	token         string
	up            *m3Upstream
	settings      *service.SettingService
	gateway       *handler.OpenAIGatewayHandler
	w             service.AudioStudioWalletConfig
	keys          *service.APIKeyService
	repo          service.APIKeyRepository
}

func newM3(t *testing.T) *m3Fixture {
	t.Helper()
	ctx := t.Context()
	c := testEntClient(t)
	db := integrationDB
	u := mustCreateUser(t, c, &service.User{Balance: 5})
	g := mustCreateGroup(t, c, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1})
	a := mustCreateAccount(t, c, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://dashscope.aliyuncs.com/compatible-mode/v1", "model_mapping": map[string]any{m3model: m3model}}})
	cleanupCommittedGroup(t, g.ID)
	cleanupCommittedAccount(t, a.ID)
	cleanupCommittedUser(t, u.ID)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	users := NewUserRepository(c, db)
	groups := NewGroupRepository(c, db)
	as := NewAccountRepository(c, db, nil)
	repo := NewAPIKeyRepository(c, db)
	keys := service.NewAPIKeyService(repo, users, groups, nil, nil, nil, cfg)
	settings := service.NewSettingService(NewSettingRepository(c), cfg)
	old, e := settings.AudioStudioWalletConfig(ctx)
	require.NoError(t, e)
	w := service.DefaultAudioWallet()
	w.GroupID = g.ID
	w.AccountIDs = []int64{a.ID}
	w.VoiceEnrollmentPrice = .25
	_, e = settings.SetAudioStudioWalletConfig(ctx, old, w)
	require.NoError(t, e)
	_, e = settings.SetAudioStudioWalletConfig(ctx, old, w)
	require.ErrorIs(t, e, service.ErrAudioWalletChanged)
	t.Cleanup(func() { _, e := db.Exec(`DELETE FROM settings WHERE key='audio_studio_wallet'`); require.NoError(t, e) })
	price := service.NewBillingService(cfg, nil)
	con := service.NewConcurrencyService(NewConcurrencyCache(integrationRedis, 2, 15))
	bc := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(bc.Stop)
	up := &m3Upstream{account: a.ID}
	gw := service.NewOpenAIGatewayService(as, NewUsageLogRepository(c, db), NewUsageBillingRepository(c, db), users, nil, nil, NewGatewayCache(integrationRedis), cfg, nil, con, price, nil, bc, up, service.NewDeferredService(as, nil, time.Minute), nil, nil, service.NewModelPricingResolver(nil, price), nil, nil, settings, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	oa := service.NewCLIOAuthService(NewCLIOAuthRepository(db), users)
	og := handler.NewOpenAIGatewayHandler(gw, con, bc, keys, nil, nil, nil, nil, cfg)
	og.SetCustomVoiceService(service.NewCustomVoiceService(NewCustomVoiceRepository(db)))
	gemSvc := service.NewGeminiMessagesCompatService(as, groups, nil, nil, nil, nil, up, nil, cfg)
	general := service.NewGatewayService(as, groups, NewUsageLogRepository(c, db), NewUsageBillingRepository(c, db), users, nil, nil, NewGatewayCache(integrationRedis), cfg, nil, con, price, nil, bc, nil, up, service.NewDeferredService(as, nil, time.Minute), nil, nil, nil, nil, settings, nil, nil, service.NewModelPricingResolver(nil, price), nil, nil, nil)
	gem := handler.NewGatewayHandler(general, gw, gemSvc, nil, nil, con, bc, nil, keys, nil, nil, nil, nil, cfg, settings)
	membershipRepo := NewMembershipRepository(db)
	silverLevel := 1
	_, e = membershipRepo.SetOverride(ctx, u.ID, u.ID, &silverLevel, "m3 fixture")
	require.NoError(t, e)
	caps := service.NewCreativeCapabilityService(settings, nil, gw, keys, cfg, membershipRepo)
	h := &handler.Handlers{Gateway: gem, CLIOAuth: handler.NewCLIOAuthHandler(oa, caps, settings, cfg), OpenAIGateway: og}
	r := gin.New()
	routes.RegisterCLIRoutes(r, r.Group("/api/v1"), h, func(c *gin.Context) { c.Next() }, settings, middleware.NewPanelRateLimiter(integrationRedis, settings), keys, nil, cfg, integrationRedis)
	r.Any("/admin-wallet-test", h.CLIOAuth.AdminAudioWallet(og))
	token := issueM2Token(t, oa, u.ID, "account:read", "media:audio:tts", "voice:enroll", "voice:delete")
	return &m3Fixture{r, u.ID, g.ID, a.ID, token, up, settings, og, w, keys, repo}
}
func (f *m3Fixture) enroll(t *testing.T, key string) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	p, e := mw.CreateFormFile("file", "voice.wav")
	require.NoError(t, e)
	_, e = p.Write([]byte("RIFF\x18\x00\x00\x00WAVEfmt \x10\x00\x00\x00"))
	require.NoError(t, e)
	require.NoError(t, mw.WriteField("target_model", m3model))
	require.NoError(t, mw.Close())
	req := httptest.NewRequest("POST", "/api/v1/cli/v1/voices", &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	f.r.ServeHTTP(w, req)
	return w
}
func (f *m3Fixture) scalar(t *testing.T, q string) int {
	t.Helper()
	var n int
	require.NoError(t, integrationDB.QueryRow(q, f.uid).Scan(&n))
	return n
}
func TestCLIM3VoiceJourney(t *testing.T) {
	f := newM3(t)
	quote := m2Call(f.r, "POST", "/api/v1/cli/v1/voices/enroll/quote", f.token, "", `{"target_model":"`+m3model+`"}`)
	require.Equal(t, 200, quote.Code, quote.Body.String())
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM api_keys WHERE user_id=$1`))
	w := f.enroll(t, "enroll-key-1")
	require.Equal(t, 201, w.Code, w.Body.String())
	public := gjson.Get(w.Body.String(), "data.public_id").String()
	require.NotEmpty(t, public)
	w = f.enroll(t, "enroll-key-1")
	require.Equal(t, 201, w.Code)
	require.Equal(t, "true", w.Header().Get("X-Idempotency-Replayed"))
	require.EqualValues(t, 1, f.up.calls.Load())
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM usage_logs WHERE user_id=$1 AND api_key_id>0 AND actual_cost=.25 AND bonus_cost=0`))
	n, e := f.repo.CountByUserID(t.Context(), f.uid)
	require.NoError(t, e)
	require.Zero(t, n)
	ks, _, e := f.repo.ListByUserID(t.Context(), f.uid, pagination.PaginationParams{Page: 1, PageSize: 10}, service.APIKeyListFilters{})
	require.NoError(t, e)
	require.Empty(t, ks)
	_, e = integrationDB.Exec(`UPDATE accounts SET schedulable=false WHERE id=$1`, f.aid)
	require.NoError(t, e)
	w = m2Call(f.r, "POST", "/api/v1/cli/v1/audio/tts/quote", f.token, "", fmt.Sprintf(`{"model":%q,"input":"test","voice":%q}`, m3model, public))
	require.Equal(t, 503, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "CUSTOM_VOICE_ACCOUNT_UNAVAILABLE")
	w = m2Call(f.r, "DELETE", "/api/v1/cli/v1/voices/"+public, f.token, "", "")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "disabled_locally")
	require.EqualValues(t, 1, f.up.calls.Load())
}
func TestCLIM3UncertainEnrollment(t *testing.T) {
	f := newM3(t)
	f.up.mode = 1
	w := f.enroll(t, "same-key-timeout")
	require.Equal(t, 503, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "VOICE_ENROLL_PENDING_RECONCILE")
	public := gjson.Get(w.Body.String(), "voice_public_id").String()
	require.NotEmpty(t, public)
	w = f.enroll(t, "same-key-timeout")
	require.Equal(t, 503, w.Code)
	require.Equal(t, public, gjson.Get(w.Body.String(), "voice_public_id").String())
	require.EqualValues(t, 1, f.up.calls.Load())
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM user_custom_voices WHERE user_id=$1 AND status='pending_reconcile'`))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM usage_logs WHERE user_id=$1`))
}
func TestCLIM3TTSFundingAndBinaryReceipt(t *testing.T) {
	f := newM3(t)
	_, e := integrationDB.Exec(`UPDATE users SET balance=0,bonus_balance=5 WHERE id=$1`, f.uid)
	require.NoError(t, e)
	_, e = integrationDB.Exec(`INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at) VALUES($1,'test',5,5,now()+interval '1 day')`, f.uid)
	require.NoError(t, e)
	body := `{"model":"` + m3model + `","input":"<speak>你好 A</speak>"}`
	call := func(path, key string) *httptest.ResponseRecorder {
		return m2Call(f.r, "POST", "/api/v1/cli/v1/audio/tts"+path, f.token, key, body)
	}
	w := call("/quote", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.False(t, gjson.Get(w.Body.String(), "data.billing.sufficient").Bool())
	require.Equal(t, "INSUFFICIENT_BALANCE", gjson.Get(w.Body.String(), "data.billing.insufficient_code").String())
	w = call("", "bonus-tts-blocked")
	require.Equal(t, 402, w.Code, w.Body.String())
	w = f.enroll(t, "bonus-enroll")
	require.Equal(t, 402, w.Code, w.Body.String())
	require.Zero(t, f.up.calls.Load())
	_, e = integrationDB.Exec(`UPDATE users SET balance=5 WHERE id=$1`, f.uid)
	require.NoError(t, e)
	w = call("?dry_run=true", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.True(t, gjson.Get(w.Body.String(), "data.billing.sufficient").Bool())
	require.EqualValues(t, 6, gjson.Get(w.Body.String(), "data.estimated_chars").Int())
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM api_keys WHERE user_id=$1`))
	w = call("", "once-only-tts")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "RIFF", w.Body.String())
	require.Equal(t, "17", w.Header().Get("X-TTAPI-Billed-Chars"))
	require.Equal(t, "upstream", w.Header().Get("X-TTAPI-Char-Source"))
	w = call("", "once-only-tts")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "audio_replayable")
	require.EqualValues(t, 1, f.up.calls.Load())
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM usage_logs WHERE user_id=$1 AND api_key_id>0 AND actual_cost>0 AND bonus_cost=0`))
	require.Equal(t, 1, f.scalar(t, `SELECT (remaining_amount=5)::int FROM bonus_balance_buckets WHERE user_id=$1`))
}

func TestCLIM3EnrollmentOutcomes(t *testing.T) {
	f := newM3(t)
	f.up.mode = 2
	w := f.enroll(t, "rejected-sample")
	require.Equal(t, 422, w.Code, w.Body.String())
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM user_custom_voices WHERE user_id=$1 AND `+occupiedVoice))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM usage_logs WHERE user_id=$1`))
	next := f.w
	next.VoiceEnrollmentPrice = 0
	_, e := f.settings.SetAudioStudioWalletConfig(t.Context(), f.w, next)
	require.NoError(t, e)
	f.up.mode = 0
	w = f.enroll(t, "free-sample-ok")
	require.Equal(t, 201, w.Code, w.Body.String())
	public := gjson.Get(w.Body.String(), "data.public_id").String()
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM usage_logs WHERE user_id=$1 AND api_key_id>0 AND actual_cost=0 AND bonus_cost=0 AND model='voice_enrollment'`))
	w = m2Call(f.r, "DELETE", "/api/v1/cli/v1/voices/"+public, f.token, "", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.True(t, gjson.Get(w.Body.String(), "data.upstream_erased").Bool())
	require.Equal(t, "deleted", gjson.Get(w.Body.String(), "data.status").String())
	require.EqualValues(t, 3, f.up.calls.Load())
	w = f.enroll(t, "rate-limited")
	require.Equal(t, 429, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "VOICE_ENROLL_RATE_LIMIT")
	require.EqualValues(t, 3, f.up.calls.Load())
}
func TestCLIM3DailyEnrollmentLimit(t *testing.T) {
	f := newM3(t)
	f.up.mode = 2
	for n := 0; n < 10; n++ {
		w := f.enroll(t, fmt.Sprintf("daily-quota-attempt-%d", n))
		require.Equal(t, 422, w.Code, w.Body.String())
		_, e := integrationDB.Exec(`UPDATE cli_idempotency_keys SET created_at=now()-interval '1 hour' WHERE user_id=$1`, f.uid)
		require.NoError(t, e)
		if n == 6 { // Model the next Redis minute without changing the PostgreSQL day.
			var grant string
			require.NoError(t, integrationDB.QueryRow(`SELECT grant_id FROM cli_idempotency_keys WHERE user_id=$1 LIMIT 1`, f.uid).Scan(&grant))
			require.NoError(t, integrationRedis.Del(t.Context(), fmt.Sprintf("rate_limit:cli:paid:user:%d", f.uid), "rate_limit:cli:paid:grant:"+grant).Err())
		}
	}
	w := f.enroll(t, "eleventh-attempt")
	require.Equal(t, 429, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "VOICE_ENROLL_RATE_LIMIT")
	require.EqualValues(t, 10, f.up.calls.Load())
}
func TestCLIM3ConcurrentReservations(t *testing.T) {
	for _, boundary := range []string{"user", "account"} {
		t.Run(boundary, func(t *testing.T) {
			f := newM3(t)
			ctx := t.Context()
			store := NewCLIOAuthRepository(integrationDB).(service.VoiceEnrollmentStore)
			ledgers := f.repo.(interface {
				EnsureAudioLedgerID(context.Context, int64, int64) (int64, error)
			})
			ledger, e := ledgers.EnsureAudioLedgerID(ctx, f.uid, f.gid)
			require.NoError(t, e)
			w := f.w
			w.MaxVoicesPerUser = 1
			w.AccountVoiceSoftLimit = 1
			v := service.VoiceSlot{UserID: f.uid, LedgerID: ledger, Wallet: w, MaxCustomVoices: 1, Model: m3model, EligibleIDs: []int64{f.aid}}
			other := v
			if boundary == "account" {
				user := mustCreateUser(t, testEntClient(t), &service.User{Balance: 5})
				cleanupCommittedUser(t, user.ID)
				other.UserID = user.ID
				other.LedgerID, e = ledgers.EnsureAudioLedgerID(ctx, user.ID, f.gid)
				require.NoError(t, e)
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, slot := range []service.VoiceSlot{v, other} {
				go func(slot service.VoiceSlot) {
					<-start
					slot.Operation = uuid.NewString()
					slot.PublicID = service.GenerateCustomVoicePublicID()
					_, e := store.ReserveVoice(ctx, slot)
					results <- e
				}(slot)
			}
			close(start)
			a, b := <-results, <-results
			if a == nil {
				a, b = b, a
			}
			require.NoError(t, b)
			if boundary == "account" {
				require.ErrorIs(t, a, service.ErrVoiceCapacity)
			} else {
				require.ErrorIs(t, a, service.ErrVoiceQuota)
			}
			second := mustCreateAccount(t, testEntClient(t), &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
			cleanupCommittedAccount(t, second.ID)
			v.MaxCustomVoices = 5
			v.Wallet.AccountVoiceSoftLimit = 2
			v.EligibleIDs = append(v.EligibleIDs, second.ID)
			v.Operation = uuid.NewString()
			v.PublicID = service.GenerateCustomVoicePublicID()
			id, e := store.ReserveVoice(ctx, v)
			require.NoError(t, e)
			require.Equal(t, second.ID, id)
		})
	}
}
func TestCLIM3GatewayBearerAndFunding(t *testing.T) {
	f := newM3(t)
	ctx := t.Context()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	r := gin.New()
	g := r.Group("", gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(f.keys, nil, cfg)))
	g.POST("/v1/audio/speech", f.gateway.AudioSpeech)
	g.POST("/v1/custom-voices", f.gateway.CustomVoicesCreate)
	r.GET("/studio", middleware.StudioAgentAuth(f.keys, cfg, "image", true), func(c *gin.Context) { c.Status(200) })
	_, e := f.repo.(interface {
		EnsureAudioLedgerID(context.Context, int64, int64) (int64, error)
	}).EnsureAudioLedgerID(ctx, f.uid, f.gid)
	require.NoError(t, e)
	var raw string
	require.NoError(t, integrationDB.QueryRow(`SELECT key FROM api_keys WHERE user_id=$1 AND group_id=$2`, f.uid, f.gid).Scan(&raw))
	for _, call := range [][2]string{{"POST", "/v1/audio/speech"}, {"GET", "/studio"}} {
		w := m2Call(r, call[0], call[1], raw, "", "{}")
		require.Equal(t, 401, w.Code, w.Body.String())
	}
	ordinary := mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: f.uid, GroupID: &f.gid})
	_, e = integrationDB.Exec(`UPDATE users SET balance=0,bonus_balance=9 WHERE id=$1`, f.uid)
	require.NoError(t, e)
	_, e = integrationDB.Exec(`INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at) VALUES($1,'bonus-only',9,9,now()+interval '1 day')`, f.uid)
	require.NoError(t, e)
	for _, p := range []string{"/v1/audio/speech", "/v1/custom-voices"} {
		w := m2Call(r, "POST", p, ordinary.Key, "", `{"model":"qwen3-tts-vc","input":"hello"}`)
		require.Contains(t, []int{402, 403}, w.Code, w.Body.String())
		require.Contains(t, strings.ToLower(w.Body.String()), "balance")
	}
	require.Zero(t, f.up.calls.Load())
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM bonus_balance_buckets WHERE user_id=$1 AND remaining_amount=9`))
}

func TestCLIM3CompositeDispatch(t *testing.T) {
	for _, tc := range []struct{ platform, host, model, ctype, body string }{
		{service.PlatformOpenAI, "api.openai.com", "tts-1", "audio/wav", "RIFF"},
		{service.PlatformGrok, "api.x.ai", "grok-tts", "audio/wav", "RIFF"},
		{service.PlatformGemini, "generativelanguage.googleapis.com", "gemini-3.8-flash-tts", "application/json", `{"steps":[{"type":"model_output","content":[{"type":"audio","mime_type":"audio/wav","data":"UklGRiYAAABXQVZFZm10IBAAAAABAAEAwF0AAIC7AAACABAAZGF0YQIAAAAAAA=="}]}]}`},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			f := newM3(t)
			c := testEntClient(t)
			g := mustCreateGroup(t, c, &service.Group{Name: uuid.NewString(), Platform: service.PlatformComposite, RateMultiplier: 1})
			a := mustCreateAccount(t, c, &service.Account{Name: uuid.NewString(), Platform: tc.platform, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://" + tc.host, "model_mapping": map[string]any{tc.model: tc.model}}})
			cleanupCommittedGroup(t, g.ID)
			cleanupCommittedAccount(t, a.ID)
			w := f.w
			w.GroupID = g.ID
			w.AccountIDs = []int64{a.ID}
			_, e := f.settings.SetAudioStudioWalletConfig(t.Context(), f.w, w)
			require.NoError(t, e)
			f.up.host, f.up.account, f.up.contentType, f.up.body = tc.host, a.ID, tc.ctype, tc.body
			body := fmt.Sprintf(`{"model":%q,"input":"你好","response_format":"wav"}`, tc.model)
			quote := m2Call(f.r, "POST", "/api/v1/cli/v1/audio/tts/quote", f.token, "", body)
			require.Equal(t, 200, quote.Code, quote.Body.String())
			require.EqualValues(t, 2, gjson.Get(quote.Body.String(), "data.estimated_chars").Int())
			require.Zero(t, f.up.calls.Load())
			res := m2Call(f.r, "POST", "/api/v1/cli/v1/audio/tts", f.token, "multi-platform", body)
			require.Equal(t, 200, res.Code, res.Body.String())
			require.True(t, strings.HasPrefix(res.Body.String(), "RIFF"))
			require.Equal(t, "2", res.Header().Get("X-TTAPI-Billed-Chars"))
			require.EqualValues(t, 1, f.up.calls.Load())
			var cost float64
			require.NoError(t, integrationDB.QueryRow(`SELECT actual_cost FROM usage_logs WHERE user_id=$1 AND account_id=$2 AND group_id=$3 AND api_key_id>0 AND bonus_cost=0`, f.uid, a.ID, g.ID).Scan(&cost))
			require.InDelta(t, gjson.Get(quote.Body.String(), "data.estimated_max_cost").Float(), cost, 1e-8)
		})
	}
}

func TestCLIM3WalletAdminHandler(t *testing.T) {
	f := newM3(t)
	call := func(method string, data any, restricted bool) *httptest.ResponseRecorder {
		b, err := json.Marshal(data)
		require.NoError(t, err)
		r := httptest.NewRequest(method, "/admin-wallet-test", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		if restricted {
			r = r.WithContext(adminaccess.WithPrincipal(r.Context(), &adminaccess.Principal{}))
		}
		res := httptest.NewRecorder()
		f.r.ServeHTTP(res, r)
		return res
	}
	require.Equal(t, 403, call("GET", nil, true).Code)
	changed := f.w
	changed.AccountVoiceSoftLimit = 23
	body := map[string]any{"expected": f.w, "config": changed}
	require.Equal(t, 403, call("PUT", body, true).Code)
	require.Equal(t, 201, f.enroll(t, "admin-stats-sample").Code)
	res := call("GET", nil, false)
	require.Equal(t, 200, res.Code, res.Body.String())
	require.EqualValues(t, 1, gjson.Get(res.Body.String(), fmt.Sprintf("data.account_voice_counts.%d", f.aid)).Int())
	res = call("PUT", body, false)
	require.Equal(t, 200, res.Code, res.Body.String())
	require.EqualValues(t, 23, gjson.Get(res.Body.String(), "data.config.account_voice_soft_limit").Int())
	require.Equal(t, 409, call("PUT", body, false).Code)
}

// Apply the real legacy and M3 scripts to a transaction-local fixture schema,
// independent of the already-migrated database used by the HTTP journeys.
func TestCLIM3UpgradeExistingVoices(t *testing.T) {
	tx, err := integrationDB.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	schema := "m3_upgrade_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec := func(q string) { t.Helper(); _, err := tx.ExecContext(t.Context(), q); require.NoError(t, err) }
	exec("CREATE SCHEMA " + schema)
	exec("SET LOCAL search_path TO " + schema)
	exec(`CREATE TABLE users(id bigint primary key); CREATE TABLE accounts(id bigint primary key); CREATE TABLE groups(id bigint primary key); CREATE TABLE api_keys(id bigint primary key,user_id bigint, group_id bigint,key text,deleted_at timestamptz); INSERT INTO users VALUES(1); INSERT INTO accounts VALUES(1)`)
	apply := func(name string) { b, err := migrations.FS.ReadFile(name); require.NoError(t, err); exec(string(b)) }
	apply("fork_202612082115_user_custom_voices.sql")
	exec(`INSERT INTO user_custom_voices(public_id,user_id,account_id,provider,platform,upstream_voice_id,status,deleted_at) VALUES('legacy',1,1,'dashscope','openai','old','ready',NULL),('removed',1,1,'dashscope','openai','old','deleted',now())`)
	apply("fork_202612100105_audio_studio_voice_enrollment.sql")
	var n int
	require.NoError(t, tx.QueryRowContext(t.Context(), `SELECT count(*) FROM user_custom_voices WHERE enrollment_cost=0 AND enrollment_operation_id IS NULL AND enrollment_currency='USD' AND upstream_voice_id='old'`).Scan(&n))
	require.Equal(t, 2, n)
	exec(`INSERT INTO user_custom_voices(public_id,user_id,account_id,provider,platform,upstream_voice_id,status,enrollment_operation_id) VALUES('new1',1,1,'dashscope','openai','','pending','op1'),('new2',1,1,'dashscope','openai','','pending_reconcile','op2')`)
	require.NoError(t, tx.QueryRowContext(t.Context(), `SELECT count(*) FROM user_custom_voices WHERE `+occupiedVoice).Scan(&n))
	require.Equal(t, 3, n)
	_, err = tx.ExecContext(t.Context(), `UPDATE user_custom_voices SET enrollment_operation_id='op1' WHERE public_id='new2'`)
	require.ErrorContains(t, err, "idx_voice_enrollment_operation")
}
