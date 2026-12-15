//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

type ccCLITransport struct {
	service.HTTPUpstream
	service.BatchImageUpscaleObjectStore
	posts, puts, deletes atomic.Int32
}

func (s *ccCLITransport) Put(context.Context, string, string, io.Reader, int64) error {
	s.puts.Add(1)
	return nil
}
func (*ccCLITransport) PresignGet(context.Context, string, string, time.Duration) (string, error) {
	return "https://cos.example.org/test.mp4?sig=private", nil
}
func (s *ccCLITransport) Delete(context.Context, []string) error { s.deletes.Add(1); return nil }
func (s *ccCLITransport) Do(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if r.Method != http.MethodPost || r.URL.String() != service.CCVideoOrigin+"/v1/videos" {
		return nil, io.ErrUnexpectedEOF
	}
	s.posts.Add(1)
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"status":"FAILED: rejected"}`))}, nil
}

func TestCCVideoCLIPaidHTTP(t *testing.T) {
	ctx, db, c := t.Context(), integrationDB, testEntClient(t)
	u := mustCreateUser(t, c, &service.User{Balance: 20})
	g := mustCreateGroup(t, c, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.CCVideoModel, service.CCVideoPortraitModel}}})
	a := mustCreateAccount(t, c, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 5, Credentials: map[string]any{"api_key": "test-only", "base_url": service.CCVideoOrigin}})
	mustBindAccountToGroup(t, c, a.ID, g.ID, 1)
	cleanupCommittedGroup(t, g.ID)
	cleanupCommittedAccount(t, a.ID)
	cleanupCommittedUser(t, u.ID)
	t.Cleanup(func() { _, err := db.Exec(`DELETE FROM cc_video_jobs WHERE user_id=$1`, u.ID); require.NoError(t, err) })
	p480, p720 := 0.36, 0.55
	var cards []service.ChannelModelPricing
	for _, id := range []string{service.CCVideoModel, service.CCVideoPortraitModel} {
		cards = append(cards, service.ChannelModelPricing{Models: []string{id}, Platform: service.PlatformOpenAI, Currency: "CNY", BillingMode: service.BillingModeVideo, Intervals: []service.PricingInterval{{TierLabel: "480p", PerRequestPrice: &p480}, {TierLabel: "720p", PerRequestPrice: &p720}}})
	}
	b, err := json.Marshal(cards)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE groups SET allow_image_generation=true,is_exclusive=false,rate_multiplier=1,model_pricing=$1::jsonb WHERE id=$2`, string(b), g.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE accounts SET schedulable=true,extra='{"openai_cc_video_supported":true}' WHERE id=$1`, a.ID)
	require.NoError(t, err)
	cfg := &config.Config{RunMode: config.RunModeStandard, Gateway: config.GatewayConfig{VideoStudioEnabled: true, CCVideoEnabled: true, CCVideoGroupID: g.ID}}
	users := NewUserRepository(c, db)
	keys := service.NewAPIKeyService(NewAPIKeyRepository(c, db), users, NewGroupRepository(c, db), nil, nil, nil, cfg)
	settings := service.NewSettingService(NewSettingRepository(c), cfg)
	con := service.NewConcurrencyService(NewConcurrencyCache(integrationRedis, 2, 15))
	bc := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(bc.Stop)
	up := &ccCLITransport{}
	ledger := service.NewUsageBillingLaneCombiner(NewUsageBillingRepository(c, db))
	t.Cleanup(ledger.Stop)
	gw := service.NewOpenAIGatewayService(NewAccountRepository(c, db, nil), NewUsageLogRepository(c, db), ledger, users, nil, nil, NewGatewayCache(integrationRedis), cfg, nil, con, nil, nil, bc, up, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	gw.SetMediaCloud(service.NewMediaCloudService(nil, up, nil, cfg))
	oauth := service.NewCLIOAuthService(NewCLIOAuthRepository(db), users)
	caps := service.NewCreativeCapabilityService(settings, nil, gw, keys, cfg, nil)
	h := &handler.Handlers{CLIOAuth: handler.NewCLIOAuthHandler(oauth, caps, settings, cfg), OpenAIGateway: handler.NewOpenAIGatewayHandler(gw, con, bc, keys, nil, nil, nil, nil, cfg)}
	r := gin.New()
	routes.RegisterCLIRoutes(r, r.Group("/api/v1"), h, func(c *gin.Context) { c.Next() }, settings, middleware.NewPanelRateLimiter(integrationRedis, settings), keys, nil, cfg, integrationRedis)
	token := issueM2Token(t, oauth, u.ID, "account:read", "media:video:create")
	const root = "/api/v1/cli/v1/"
	w := m2Call(r, "GET", root+"capabilities", token, "", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	for i, id := range []string{service.CCVideoModel, service.CCVideoPortraitModel} {
		require.Contains(t, gjson.Get(w.Body.String(), "data.modules.video.models.#.id").String(), `"`+id+`"`)
		card := gjson.Get(w.Body.String(), `data.modules.video.models.#(id=="`+id+`")`)
		require.True(t, card.Get("supports_combined_frames_and_references").Bool())
		for field, limit := range map[string]int64{"max_references": 50, "max_reference_images": 30, "max_reference_audios": 10, "max_reference_videos": 10, "max_prompt_chars": 15000} {
			require.Equal(t, limit, card.Get(field).Int(), field)
		}
		payload := map[string]any{"model": id, "seconds": []int{5, 30}[i], "size": "1280x720", "prompt": "test"}
		if i == 1 {
			payload["prompt"] = strings.Repeat("镜", 15000)
			payload["media"] = service.CCMediaList{
				{Type: "first_frame", URL: "https://cdn.example.org/start"}, {Type: "last_frame", URL: "https://cdn.example.org/end"},
				{Type: "reference_image", URL: "https://cdn.example.org/ref"}, {Type: "reference_voice", URL: "data:audio/wav;base64,UklGRjAwMDBXQVZF"},
				{Type: "reference_video", URL: "https://cdn.example.org/motion"},
			}
		}
		call := func(path, key string, code int) string {
			t.Helper()
			b, e := json.Marshal(payload)
			require.NoError(t, e)
			rec := m2Call(r, "POST", root+path, token, key, string(b))
			require.Equal(t, code, rec.Code, rec.Body.String())
			return rec.Body.String()
		}
		quote := call("video/jobs/quote", "", 200)
		require.Zero(t, up.puts.Load())
		require.EqualValues(t, i, up.posts.Load())
		payload["quote_id"] = gjson.Get(quote, "data.pricing_revision").String()
		key := uuid.NewString()
		payload["request_id"] = key
		require.Equal(t, "failed", gjson.Get(call("video/jobs", key, 202), "data.status").String())
		require.EqualValues(t, i+1, up.posts.Load())
	}
	require.EqualValues(t, 1, up.puts.Load())
	require.EqualValues(t, 1, up.deletes.Load())
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM cc_video_jobs WHERE user_id=$1 AND state='failed' AND api_key_id=0 AND billing_unit='second' AND billing_quantity=seconds AND studio_request_id IS NOT NULL`, u.ID).Scan(&count))
	require.Equal(t, 2, count)
}

func TestCCVideoReservationSnapshotAndPollLease(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := (&usageBillingRepository{db: integrationDB}).CCVideoJobs()
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 20})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + uuid.NewString(), Name: "CC test"})
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI})
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	exec(`UPDATE accounts SET credentials='{"api_key":"test-only","base_url":"https://api.meaicc.com"}',extra='{"openai_cc_video_supported":true}',schedulable=true WHERE id=$1`, account.ID)
	exec(`INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, account.ID, group.ID)
	price := 0.1
	g := &service.Group{ID: group.ID, Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.CCVideoModel, service.MuseVideoModel}}, ModelPricing: []service.ChannelModelPricing{{Models: []string{service.CCVideoModel}, Platform: service.PlatformOpenAI, Currency: service.PricingCurrencyCNY, BillingMode: service.BillingModeVideo, Intervals: []service.PricingInterval{{TierLabel: "480p", PerRequestPrice: &price}}}}}
	setPrice := func(n float64) {
		t.Helper()
		price = n
		b, err := json.Marshal(g.ModelPricing)
		require.NoError(t, err)
		exec(`UPDATE groups SET is_exclusive=false,allow_image_generation=true,rate_multiplier=1,video_rate_independent=false,models_list_config='{"enabled":true,"models":["seedance-2.5","muse-video"]}',model_pricing=$1::jsonb WHERE id=$2`, string(b), g.ID)
	}
	setPrice(0.1)
	accounts, err := videoCatalogueAccounts(ctx, integrationDB, []int64{g.ID}, false)
	require.NoError(t, err)
	require.Len(t, accounts[g.ID], 1)
	require.Empty(t, accounts[g.ID][0].GetCredential("api_key"))
	wallet := func(b, f float64) {
		t.Helper()
		var balance, frozen float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance,frozen_balance FROM users WHERE id=$1", user.ID).Scan(&balance, &frozen))
		require.InDelta(t, b, balance, 1e-8)
		require.InDelta(t, f, frozen, 1e-8)
	}
	makeJob := func() service.DurableVideoJob {
		t.Helper()
		plan, quote, ok := service.ResolveCCVideoQuote(&service.APIKey{UserID: user.ID, Group: g}, service.CCVideoModel, "832x480", 30, true, 1, accounts[g.ID])
		require.True(t, ok)
		return service.DurableVideoJob{ID: uuid.NewString(), PublicID: "ccv_" + strings.ReplaceAll(uuid.NewString(), "-", ""), CCPlan: plan, CCQuoteID: quote, Model: plan.LogicalModel, UserID: user.ID, APIKeyID: key.ID, GroupID: g.ID, AccountID: account.ID, RelayOrigin: service.CCVideoOrigin, Resolution: plan.Resolution, Seconds: 30, Multiplier: 1, Currency: plan.Currency, HoldAmount: plan.FinalAmount, ReferenceAmount: plan.FinalAmount, AccountRate: 1}
	}
	job := makeJob()
	setPrice(0.15)
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrCCQuoteChanged)
	wallet(20, 0)
	setPrice(0.1)
	exec("UPDATE groups SET rate_multiplier=2 WHERE id=$1", g.ID)
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrCCQuoteChanged)
	setPrice(0.1)
	exec("UPDATE accounts SET extra='{}' WHERE id=$1", account.ID)
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrCCQuoteChanged)
	wallet(20, 0)
	exec(`UPDATE accounts SET extra='{"openai_cc_video_supported":true}' WHERE id=$1`, account.ID)
	require.NoError(t, repo.ReserveVideoJob(ctx, job, true))
	wallet(17, 3)
	require.NoError(t, repo.AttachVideoReceipt(ctx, job.ID, job.PublicID, "native-test"))
	checkDelay := func() {
		t.Helper()
		var delayed bool
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT next_poll_at >= created_at+interval '20 seconds' AND next_poll_at>now()+interval '18 seconds' FROM cc_video_jobs WHERE id=$1`, job.ID).Scan(&delayed))
		require.True(t, delayed)
		claimed, err := repo.ClaimVideoJob(ctx)
		require.NoError(t, err)
		require.Nil(t, claimed)
	}
	checkDelay()
	exec("UPDATE cc_video_jobs SET next_poll_at=NOW() WHERE id=$1", job.ID)
	claimed, err := repo.ClaimVideoJob(ctx)
	require.NoError(t, err)
	require.NotNil(t, claimed)
	require.Equal(t, job.CCPlan, claimed.CCPlan)
	checkDelay()
	setPrice(0.5)
	applied, err := repo.FinishVideoJob(ctx, job.ID, "completed")
	require.NoError(t, err)
	require.True(t, applied)
	wallet(17, 0)
	applied, err = repo.FinishVideoJob(ctx, job.ID, "failed")
	require.NoError(t, err)
	require.False(t, applied)
	wallet(17, 0)
	require.NoError(t, repo.SaveCCDelivery(ctx, job.ID, "video/mp4", []byte("movie")))
	data, err := repo.ReadCCDelivery(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "movie", string(data))
	setPrice(0.1)
	// A successful Studio archive must not cancel an outstanding deletion
	// retry for its signed inputs. The archive itself belongs to MediaCloud.
	archived := makeJob()
	archived.CCInputCount = 52
	require.NoError(t, repo.ReserveVideoJob(ctx, archived, true))
	_, err = integrationDB.ExecContext(ctx, `UPDATE cc_video_jobs SET input_count=53 WHERE id=$1`, archived.ID)
	require.ErrorContains(t, err, "cc_video_jobs_input_count_check")
	require.NoError(t, repo.AttachVideoReceipt(ctx, archived.ID, archived.PublicID, "native-cleanup"))
	applied, err = repo.FinishVideoJob(ctx, archived.ID, "completed")
	require.NoError(t, err)
	require.True(t, applied)
	exec(`UPDATE cc_video_jobs SET cleanup_at=NOW() WHERE id=$1`, archived.ID)
	require.NoError(t, repo.SaveCCDelivery(ctx, archived.ID, "studio", nil))
	cleanup, err := repo.ClaimCCCleanup(ctx)
	require.NoError(t, err)
	require.NotNil(t, cleanup)
	require.Equal(t, archived.ID, cleanup.ID)
	require.Equal(t, 52, cleanup.CCInputCount)
	require.NoError(t, repo.FinishCCCleanup(ctx, cleanup.ID))
	var cleaned bool
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT cleanup_at IS NULL AND input_count=0 AND delivery_type='studio' FROM cc_video_jobs WHERE id=$1`, archived.ID).Scan(&cleaned))
	require.True(t, cleaned)
	wallet(14, 0)
	for _, state := range []string{"failed", "review"} {
		j := makeJob()
		require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
		applied, err = repo.FinishVideoJob(ctx, j.ID, state)
		require.NoError(t, err)
		require.True(t, applied)
		if state == "failed" {
			wallet(14, 0)
		} else {
			wallet(11, 3)
		}
	}
}
