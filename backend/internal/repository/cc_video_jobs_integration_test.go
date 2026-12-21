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
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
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
	cleanupCatalog, fixtureErr := service.InstallCCCatalogFixture(t.Context(), integrationDB)
	require.NoError(t, fixtureErr)
	t.Cleanup(cleanupCatalog)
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
		require.Equal(t, "false", card.Get("supports_combined_frames_and_references").Raw)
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
		if i == 1 {
			require.Contains(t, call("video/jobs/quote", "", 400), "首尾帧")
			payload["media"] = payload["media"].(service.CCMediaList)[2:]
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
	cleanupCatalog, fixtureErr := service.InstallCCCatalogFixture(t.Context(), integrationDB)
	require.NoError(t, fixtureErr)
	t.Cleanup(cleanupCatalog)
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
	price := 0.30
	g := &service.Group{ID: group.ID, Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.CCVideoModel, service.MuseVideoModel}}, ModelPricing: []service.ChannelModelPricing{{Models: []string{service.CCVideoModel}, Platform: service.PlatformOpenAI, Currency: service.PricingCurrencyCNY, BillingMode: service.BillingModeVideo, Intervals: []service.PricingInterval{{TierLabel: "480p", PerRequestPrice: &price}}}}}
	setPrice := func(n float64) {
		t.Helper()
		price = n
		b, err := json.Marshal(g.ModelPricing)
		require.NoError(t, err)
		exec(`UPDATE groups SET is_exclusive=false,allow_image_generation=true,rate_multiplier=1,video_rate_independent=false,models_list_config='{"enabled":true,"models":["seedance-2.5","muse-video","seedance-2.6"]}',model_pricing=$1::jsonb WHERE id=$2`, string(b), g.ID)
	}
	price4K := 0.63
	g.ModelPricing[0].Intervals = append(g.ModelPricing[0].Intervals, service.PricingInterval{TierLabel: "4k", PerRequestPrice: &price4K})
	setPrice(0.30)
	accounts, err := videoCatalogueAccounts(ctx, integrationDB, []int64{g.ID}, false)
	require.NoError(t, err)
	require.Len(t, accounts[g.ID], 1)
	require.Empty(t, accounts[g.ID][0].GetCredential("api_key"))
	checkWallet := func(t *testing.T, b, f float64) {
		t.Helper()
		var balance, frozen float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance,frozen_balance FROM users WHERE id=$1", user.ID).Scan(&balance, &frozen))
		require.InDelta(t, b, balance, 1e-8)
		require.InDelta(t, f, frozen, 1e-8)
	}
	makeJobForSize := func(t *testing.T, size string) service.DurableVideoJob {
		t.Helper()
		plan, quote, ok := service.ResolveCCVideoQuote(&service.APIKey{UserID: user.ID, Group: g}, service.CCVideoModel, size, 10, true, 1, accounts[g.ID])
		require.True(t, ok)
		return service.DurableVideoJob{ID: uuid.NewString(), PublicID: "ccv_" + strings.ReplaceAll(uuid.NewString(), "-", ""), CCPlan: plan, CCQuoteID: quote, Model: plan.LogicalModel, UserID: user.ID, APIKeyID: key.ID, GroupID: g.ID, AccountID: account.ID, RelayOrigin: service.CCVideoOrigin, Resolution: plan.Resolution, Seconds: plan.Seconds, Multiplier: 1, Currency: plan.Currency, HoldAmount: plan.FinalAmount, ReferenceAmount: plan.FinalAmount, AccountRate: 1}
	}
	t.Run("4k reservation and release", func(t *testing.T) {
		j := makeJobForSize(t, "3840x2160")
		require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
		var resolution string
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT resolution FROM cc_video_jobs WHERE id=$1`, j.ID).Scan(&resolution))
		require.Equal(t, "4k", resolution)
		checkWallet(t, 13.70, 6.30)
		applied, err := repo.FinishVideoJob(ctx, j.ID, "failed")
		require.NoError(t, err)
		require.True(t, applied)
		checkWallet(t, 20, 0)
	})
	t.Run("overload retry owns one dispatch and one hold", func(t *testing.T) {
		j := makeJobForSize(t, "832x480")
		payload := []byte(`{"prompt":"waves"}`)
		require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
		require.NoError(t, repo.AttachCCPendingReceipt(ctx, j, "retry-first", payload))
		j.State, j.NativeID = "pending", "retry-first"
		for attempt := 1; attempt <= 2; attempt++ {
			ok, err := repo.ScheduleCCOverloadRetry(ctx, j, 5*time.Second)
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = repo.ScheduleCCOverloadRetry(ctx, j, 5*time.Second)
			require.NoError(t, err)
			require.False(t, ok)
			early, err := repo.ClaimCCOverloadRetry(ctx)
			require.NoError(t, err)
			require.Nil(t, early)
			exec(`UPDATE cc_video_jobs SET next_poll_at=NOW()-INTERVAL '1 second' WHERE id=$1`, j.ID)
			poll, err := repo.ClaimVideoJob(ctx)
			require.NoError(t, err)
			require.Nil(t, poll, "ordinary poll must not quarantine a scheduled retry")
			claimed, err := repo.ClaimCCOverloadRetry(ctx)
			require.NoError(t, err)
			require.NotNil(t, claimed)
			require.Equal(t, j.ID, claimed.ID)
			require.Equal(t, "submitting", claimed.State)
			require.Empty(t, claimed.NativeID)
			require.Empty(t, claimed.ReviewReason)
			require.Equal(t, attempt, claimed.OverloadRetryCount)
			require.Equal(t, payload, claimed.RetryPayload)
			other, err := repo.ClaimCCOverloadRetry(ctx)
			require.NoError(t, err)
			require.Nil(t, other)
			ok, err = repo.FinishCCFailure(ctx, j)
			require.NoError(t, err)
			require.False(t, ok, "stale poll cannot refund a new dispatch")
			checkWallet(t, 17, 3)
			j = *claimed
			native := "retry-" + uuid.NewString()
			require.NoError(t, repo.AttachCCPendingReceipt(ctx, j, native, payload))
			j.State, j.NativeID = "pending", native
		}
		var cleared bool
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT retry_payload IS NULL FROM cc_video_jobs WHERE id=$1`, j.ID).Scan(&cleared))
		require.True(t, cleared)
		ok, err := repo.ScheduleCCOverloadRetry(ctx, j, 5*time.Second)
		require.NoError(t, err)
		require.False(t, ok)
		j.FailureCode, j.FailureMessage = "upstream_overloaded", service.VideoOverloadedMessage
		ok, err = repo.FinishCCFailure(ctx, j)
		require.NoError(t, err)
		require.True(t, ok)
		ok, err = repo.FinishCCFailure(ctx, j)
		require.NoError(t, err)
		require.False(t, ok)
		checkWallet(t, 20, 0)
	})
	t.Run("retry input expires and is erased at settlement", func(t *testing.T) {
		for _, expire := range []bool{false, true} {
			j := makeJobForSize(t, "832x480")
			require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
			ok, err := repo.ConsumeCCOverloadRetry(ctx, j.ID, 0)
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = repo.ConsumeCCOverloadRetry(ctx, j.ID, 0)
			require.NoError(t, err)
			require.False(t, ok)
			j.OverloadRetryCount = 1
			require.NoError(t, repo.AttachCCPendingReceipt(ctx, j, "retry-"+uuid.NewString(), []byte(`{"prompt":"waves"}`)))
			checkCleared := func(want bool) {
				t.Helper()
				var cleared bool
				require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT retry_payload IS NULL FROM cc_video_jobs WHERE id=$1`, j.ID).Scan(&cleared))
				require.Equal(t, want, cleared)
			}
			checkCleared(false)
			if expire {
				exec(`UPDATE cc_video_jobs SET created_at=NOW()-INTERVAL '31 minutes' WHERE id=$1`, j.ID)
				_, err := repo.ClaimCCCleanup(ctx)
				require.NoError(t, err)
				checkCleared(true)
			}
			ok, err = repo.FinishVideoJob(ctx, j.ID, "failed")
			require.NoError(t, err)
			require.True(t, ok)
			checkCleared(true)
			checkWallet(t, 20, 0)
		}
	})
	wallet := func(b, f float64) { t.Helper(); checkWallet(t, b, f) }
	makeJob := func() service.DurableVideoJob { return makeJobForSize(t, "832x480") }
	studio := &apiKeyRepository{sql: integrationDB}
	makeStudio := func() service.DurableVideoJob {
		j := makeJob()
		j.APIKeyID = 0
		j.StudioRequestID = uuid.NewString()
		ok, e := studio.ClaimVideoStudioJob(ctx, service.VideoStudioJob{ID: j.StudioRequestID, Lane: service.VideoLaneCC, UserID: j.UserID, GroupID: g.ID, Model: j.Model, Seconds: j.Seconds, Size: "832x480", Fingerprint: "test"})
		require.NoError(t, e)
		require.True(t, ok)
		pending, e := studio.FindVideoStudioJob(ctx, j.UserID, j.StudioRequestID)
		require.NoError(t, e)
		require.Empty(t, pending.Receipt)
		require.Equal(t, service.VideoLaneCC, pending.Lane)
		return j
	}
	t.Run("overload refund reaches studio snapshot", func(t *testing.T) {
		j := makeStudio()
		require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
		require.NoError(t, repo.AttachCCPendingReceipt(ctx, j, "retry-studio", []byte(`{"prompt":"waves"}`)))
		j.State, j.NativeID = "pending", "retry-studio"
		j.FailureCode, j.FailureMessage = "upstream_overloaded", service.VideoOverloadedMessage
		ok, err := repo.FinishCCFailure(ctx, j)
		require.NoError(t, err)
		require.True(t, ok)
		checkWallet(t, 20, 0)
		read, err := studio.FindVideoStudioJob(ctx, j.UserID, j.StudioRequestID)
		require.NoError(t, err)
		view := read.Visible(time.Now())
		require.Equal(t, "failed", view.Status)
		require.NotNil(t, view.Error)
		require.Equal(t, "upstream_overloaded", view.Error.Code)
		require.Equal(t, service.VideoOverloadedMessage, view.Message)
		require.Equal(t, "retry_after_delay", view.RetryPolicy)
		require.NotNil(t, view.Charged)
		require.False(t, *view.Charged)
	})
	for _, makeReservation := range []func() service.DurableVideoJob{makeJob, makeStudio} {
		var held []string
		for range 5 {
			j := makeReservation()
			require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
			var revision, sku string
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT registry_revision,spec_snapshot->'sku'->>'id' FROM cc_video_jobs WHERE id=$1`, j.ID).Scan(&revision, &sku))
			require.NotEmpty(t, revision)
			require.Equal(t, j.CCPlan.RegistryRevision, revision)
			require.Equal(t, j.CCPlan.UpstreamModel, sku)
			held = append(held, j.ID)
		}
		require.ErrorIs(t, repo.ReserveVideoJob(ctx, makeReservation(), true), service.ErrGoodPutVideoLimit)
		wallet(5, 15)
		for _, id := range held {
			ok, e := repo.FinishVideoJob(ctx, id, "failed")
			require.NoError(t, e)
			require.True(t, ok)
		}
		wallet(20, 0)
	}
	archive := func(j service.DurableVideoJob) string {
		t.Helper()
		ok, e := repo.MarkCCUpstreamSucceeded(ctx, j.ID, time.Now().Add(2*time.Hour))
		require.NoError(t, e)
		require.True(t, ok)
		token := uuid.NewString()
		claimed, e := repo.ClaimCCArchiveJob(ctx, token, time.Minute)
		require.NoError(t, e)
		require.NotNil(t, claimed)
		require.Equal(t, j.ID, claimed.ID)
		return token
	}
	timedOut := makeJob()
	require.NoError(t, repo.ReserveVideoJob(ctx, timedOut, true))
	require.NoError(t, repo.AttachVideoReceipt(ctx, timedOut.ID, timedOut.PublicID, "native-timeout"))
	lease := archive(timedOut)
	exec(`UPDATE cc_video_jobs SET archive_deadline_at=NOW()-INTERVAL '1 second' WHERE id=$1`, timedOut.ID)
	// Even the escalation scanner cannot steal a live lease or discard a generated hold.
	admin := &userRepository{sql: integrationDB}
	due, err := repo.ClaimCCSettleJob(ctx)
	require.NoError(t, err)
	require.Nil(t, due)
	ok, err := repo.ParkCCDelivery(ctx, timedOut.ID, "", "", "")
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = repo.FinishVideoJob(ctx, timedOut.ID, "failed")
	require.NoError(t, err)
	require.False(t, ok)
	require.ErrorIs(t, admin.RequeueCCArchive(ctx, user.ID, timedOut.ID), service.ErrFrozenHoldConflict)
	exec(`UPDATE cc_video_jobs SET created_at=NOW()-INTERVAL '25 hours',archive_attempts=2,archive_lease_until=NOW()-INTERVAL '1 second',archive_lease_token='',failure_message='https://redacted.invalid/?sig=private' WHERE id=$1`, timedOut.ID)
	t.Cleanup(func() {
		_, err := integrationDB.Exec("DELETE FROM ops_alert_events WHERE cc_video_job_id IN (SELECT id FROM cc_video_jobs WHERE user_id=$1)", user.ID)
		require.NoError(t, err)
	})
	ops := &opsRepository{db: integrationDB}
	rule := &service.OpsAlertRule{Severity: "P0", Name: "CC Video"}
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM ops_alert_rules WHERE metric_type='cc_video_incident' AND NOT notify_email AND notify_feishu`).Scan(&rule.ID))
	scan := func(n int) {
		t.Helper()
		events, e := ops.SyncCCVideoAlerts(ctx, rule, &g.ID)
		require.NoError(t, e)
		require.Len(t, events, n)
		for _, ev := range events {
			require.NotContains(t, ev.Description, "private")
			if ev.Dimensions["incident"] == "submit_review" || ev.Dimensions["incident"] == "generation_stalled" {
				require.Contains(t, ev.Description, "提交或生成待核实")
				require.NotContains(t, ev.Description, "上游成本已发生")
			} else {
				require.Contains(t, ev.Description, "上游成本已发生")
			}
			ev.DeliveryPlan = []service.OpsAlertDeliveryTarget{{Channel: service.OpsAlertDeliveryFeishu, Target: service.OpsAlertFeishuTarget}, {Channel: service.OpsAlertDeliveryEmail, Target: "test@example.invalid"}}
			require.NoError(t, ops.QueueCCVideoAlert(ctx, ev))
			require.NoError(t, ops.QueueCCVideoAlert(ctx, ev))
		}
	}
	scan(1)
	scan(0)
	due, err = repo.ClaimCCSettleJob(ctx)
	require.NoError(t, err)
	require.NotNil(t, due)
	require.Equal(t, timedOut.ID, due.ID)
	ok, err = repo.ParkCCDelivery(ctx, timedOut.ID, "", "download_incomplete", "media transfer interrupted")
	require.NoError(t, err)
	require.True(t, ok)
	wallet(17, 3)
	scan(2)
	scan(0)
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_deliveries d JOIN ops_alert_events e ON e.id=d.event_id WHERE e.cc_video_job_id=$1`, timedOut.ID).Scan(&count))
	require.Equal(t, 6, count)
	delayed, err := repo.FindVideoJob(ctx, timedOut.PublicID, user.ID, key.ID, g.ID)
	require.NoError(t, err)
	require.True(t, delayed.CCDeliveryDelayed())
	report, e := admin.GetUserFrozenHolds(ctx, user.ID)
	require.NoError(t, e)
	require.NotEmpty(t, report.Items)
	require.True(t, report.Items[0].AllowRetryArchive)
	require.False(t, report.Items[0].Releasable)
	require.Equal(t, 2, report.Items[0].ArchiveAttempts)
	release := service.ReleaseFrozenHoldInput{Source: service.FrozenHoldSourceCCVideo, RecordID: timedOut.ID, Action: service.FrozenHoldActionReleaseToBalance, Reason: "permanent loss verified"}
	_, err = admin.ReleaseUserFrozenHold(ctx, user.ID, release)
	require.ErrorIs(t, err, service.ErrFrozenHoldConflict)
	release.ConfirmUnrecoverable = true
	cold, err := repo.ClaimCCArchiveJob(ctx, "early", time.Minute)
	require.NoError(t, err)
	require.Nil(t, cold)
	exec(`UPDATE cc_video_jobs SET archive_next_attempt_at=NOW() WHERE id=$1`, timedOut.ID)
	cold, err = repo.ClaimCCArchiveJob(ctx, "cold", time.Minute)
	require.NoError(t, err)
	require.NotNil(t, cold)
	require.True(t, cold.CCDeliveryDelayed())
	_, err = admin.ReleaseUserFrozenHold(ctx, user.ID, release)
	require.ErrorIs(t, err, service.ErrFrozenHoldConflict)
	ok, err = repo.ParkCCDelivery(ctx, timedOut.ID, "cold", "not_video", "not a video")
	require.NoError(t, err)
	require.True(t, ok)
	_, err = admin.ReleaseUserFrozenHold(ctx, user.ID, release)
	require.NoError(t, err)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_events WHERE cc_video_job_id=$1 AND status='firing'`, timedOut.ID).Scan(&count))
	require.Zero(t, count)
	wallet(20, 0)
	// Generated holds reserve real funds, not generation slots. Repeat for both lanes.
	for _, makeHeld := range []func() service.DurableVideoJob{makeJob, makeStudio} {
		var ids []string
		for range 5 {
			j := makeHeld()
			require.NoError(t, repo.ReserveVideoJob(ctx, j, true))
			marked, e := repo.AttachCCGeneratedReceipt(ctx, j.ID, j.PublicID, uuid.NewString(), time.Now().Add(20*time.Minute))
			require.NoError(t, e)
			require.True(t, marked)
			tok := uuid.NewString()
			claimed, e := repo.ClaimCCArchiveJob(ctx, tok, time.Minute)
			require.NoError(t, e)
			require.NotNil(t, claimed)
			require.Equal(t, j.ID, claimed.ID)
			require.NotNil(t, claimed.UpstreamSucceededAt)
			parked, e := repo.ParkCCDelivery(ctx, j.ID, tok, "not_video", "invalid video")
			require.NoError(t, e)
			require.True(t, parked)
			ids = append(ids, j.ID)
		}
		wallet(5, 15)
		extra := makeHeld()
		require.NoError(t, repo.ReserveVideoJob(ctx, extra, true))
		wallet(2, 18)
		require.Error(t, repo.ReserveVideoJob(ctx, makeHeld(), true))
		wallet(2, 18)
		applied, e := repo.FinishVideoJob(ctx, extra.ID, "failed")
		require.NoError(t, e)
		require.True(t, applied)
		for _, id := range ids {
			release.RecordID = id
			_, e = admin.ReleaseUserFrozenHold(ctx, user.ID, release)
			require.NoError(t, e)
		}
		wallet(20, 0)
	}
	job := makeJob()
	setPrice(0.35)
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrCCQuoteChanged)
	wallet(20, 0)
	setPrice(0.30)
	exec("UPDATE groups SET rate_multiplier=2 WHERE id=$1", g.ID)
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrCCQuoteChanged)
	setPrice(0.30)
	exec("UPDATE accounts SET extra='{}' WHERE id=$1", account.ID)
	require.ErrorIs(t, repo.ReserveVideoJob(ctx, job, true), service.ErrCCQuoteChanged)
	wallet(20, 0)
	exec(`UPDATE accounts SET extra='{"openai_cc_video_supported":true}' WHERE id=$1`, account.ID)
	require.NoError(t, repo.ReserveVideoJob(ctx, job, true))
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`DELETE FROM cc_video_jobs WHERE id=$1`, job.ID)
	})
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
	require.JSONEq(t, job.CCPlan.SpecSnapshot, claimed.CCPlan.SpecSnapshot)
	wantPlan := job.CCPlan
	wantPlan.SpecSnapshot = claimed.CCPlan.SpecSnapshot
	require.Equal(t, wantPlan, claimed.CCPlan)
	require.Equal(t, service.VideoLaneCC, claimed.Lane)
	checkDelay()
	setPrice(0.5)
	exec(`UPDATE groups SET models_list_config='{"enabled":true,"models":["seedance-2.6"]}' WHERE id=$1`, g.ID)
	found, err := repo.FindVideoJob(ctx, job.PublicID, user.ID, key.ID, g.ID)
	require.NoError(t, err)
	require.NotNil(t, found)
	require.True(t, found.IsCCLane())
	for _, other := range [][3]int64{{user.ID + 1, key.ID, g.ID}, {user.ID, key.ID + 1, g.ID}, {user.ID, key.ID, g.ID + 1}} {
		otherJob, e := repo.FindVideoJob(ctx, job.PublicID, other[0], other[1], other[2])
		require.NoError(t, e)
		require.Nil(t, otherJob)
	}
	applied, err := repo.FinishVideoJob(ctx, job.ID, "completed")
	require.NoError(t, err)
	require.False(t, applied)
	wallet(17, 3)
	exec(`UPDATE cc_video_jobs SET created_at=NOW()-INTERVAL '1 hour' WHERE id=$1`, job.ID)
	_, err = (&userRepository{sql: integrationDB}).ReleaseUserFrozenHold(ctx, user.ID, service.ReleaseFrozenHoldInput{Source: service.FrozenHoldSourceCCVideo, RecordID: job.ID, Action: service.FrozenHoldActionConfirmCaptured, Reason: "delivery verification"})
	require.Equal(t, 409, infraerrors.Code(err))
	require.Contains(t, err.Error(), "FROZEN_HOLD_NO_DELIVERY_ARCHIVE")
	lease = archive(job)
	ok, err = repo.ParkCCDelivery(ctx, job.ID, lease, "upstream_temporary", "missing signed media URL")
	require.NoError(t, err)
	require.True(t, ok)
	exec(`UPDATE cc_video_jobs SET created_at=NOW()-INTERVAL '30 hours',upstream_succeeded_at=NOW()-INTERVAL '29 hours' WHERE id=$1`, job.ID)
	require.ErrorIs(t, admin.RequeueCCArchive(ctx, user.ID+1, job.ID), service.ErrFrozenHoldConflict)
	require.NoError(t, admin.RequeueCCArchive(ctx, user.ID, job.ID))
	require.ErrorIs(t, admin.RequeueCCArchive(ctx, user.ID, job.ID), service.ErrFrozenHoldConflict)
	lease = uuid.NewString()
	retry, e := repo.ClaimCCArchiveJob(ctx, lease, time.Minute)
	require.NoError(t, e)
	require.NotNil(t, retry)
	require.Equal(t, 1, retry.ArchiveAttempts)
	require.Greater(t, time.Since(*retry.UpstreamSucceededAt), 24*time.Hour)
	exec(`UPDATE cc_video_jobs SET archive_deadline_at=NOW()-INTERVAL '1 hour' WHERE id=$1`, job.ID)
	ok, err = repo.SaveCCPreSettlementDelivery(ctx, job.ID, "wrong-lease", "video/mp4", "", []byte("movie"))
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = repo.SaveCCPreSettlementDelivery(ctx, job.ID, lease, "video/mp4", "", []byte("movie"))
	require.NoError(t, err)
	require.True(t, ok)
	wallet(17, 3)
	exec(`UPDATE cc_video_jobs SET cleanup_at=NOW() WHERE id=$1`, job.ID)
	pendingCleanup, err := repo.ClaimCCCleanup(ctx)
	require.NoError(t, err)
	require.Nil(t, pendingCleanup)
	require.NoError(t, repo.FinishCCCleanup(ctx, job.ID))
	require.NoError(t, admin.RequeueCCArchive(ctx, user.ID, job.ID))
	exec(`UPDATE cc_video_jobs SET archive_deadline_at=NOW()-INTERVAL '1 hour' WHERE id=$1`, job.ID)
	applied, err = repo.FinishVideoJob(ctx, job.ID, "completed")
	require.NoError(t, err)
	require.True(t, applied)
	wallet(17, 0)
	applied, err = repo.FinishVideoJob(ctx, job.ID, "failed")
	require.NoError(t, err)
	require.False(t, applied)
	wallet(17, 0)
	recovered, err := repo.FindVideoJob(ctx, job.PublicID, user.ID, key.ID, g.ID)
	require.NoError(t, err)
	require.NotNil(t, recovered)
	require.NotNil(t, recovered.ArchivedAt)
	applied, err = repo.FinishVideoJob(ctx, job.ID, "completed")
	require.NoError(t, err)
	require.False(t, applied)
	data, err := repo.ReadCCDelivery(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "movie", string(data))
	setPrice(0.30)
	// A successful Studio archive must not cancel an outstanding deletion
	// retry for its signed inputs. The archive itself belongs to MediaCloud.
	archived := makeStudio()
	archived.CCInputCount = 52
	require.NoError(t, repo.ReserveVideoJob(ctx, archived, true))
	_, err = integrationDB.ExecContext(ctx, `UPDATE cc_video_jobs SET input_count=53 WHERE id=$1`, archived.ID)
	require.ErrorContains(t, err, "cc_video_jobs_input_count_check")
	require.NoError(t, repo.AttachVideoReceipt(ctx, archived.ID, archived.PublicID, "native-cleanup"))
	lease = archive(archived)
	ok, err = repo.SaveCCPreSettlementDelivery(ctx, archived.ID, lease, "studio", "result-key", nil)
	require.NoError(t, err)
	require.True(t, ok)
	applied, err = repo.FinishVideoJob(ctx, archived.ID, "completed")
	require.NoError(t, err)
	require.False(t, applied)
	wallet(14, 3)
	exec(`UPDATE video_studio_jobs SET media_object_key='result-key',media_size_bytes=100,media_archived_at=NOW(),media_expires_at=NOW()+INTERVAL '1 day' WHERE id=$1`, archived.StudioRequestID)
	applied, err = repo.FinishVideoJob(ctx, archived.ID, "completed")
	require.NoError(t, err)
	require.True(t, applied)
	exec(`UPDATE cc_video_jobs SET cleanup_at=NOW() WHERE id=$1`, archived.ID)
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
			scan(1)
			var incident string
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT cc_video_incident FROM ops_alert_events WHERE cc_video_job_id=$1 AND status='firing'`, j.ID).Scan(&incident))
			require.Equal(t, "submit_review", incident)
		}
	}

	// A cold Studio probe succeeds after a full day. Its byte receipt and billing
	// projection survive the original creation window, with no second charge.
	held := makeStudio()
	require.NoError(t, repo.ReserveVideoJob(ctx, held, true))
	require.NoError(t, repo.AttachVideoReceipt(ctx, held.ID, held.PublicID, "cold-studio"))
	lease = archive(held)
	exec(`UPDATE cc_video_jobs SET upstream_succeeded_at=NOW()-INTERVAL '4 minutes' WHERE id=$1`, held.ID)
	scan(0)
	exec(`UPDATE cc_video_jobs SET upstream_succeeded_at=NOW()-INTERVAL '11 minutes' WHERE id=$1`, held.ID)
	scan(1)
	ok, err = repo.ParkCCDelivery(ctx, held.ID, lease, "upstream_temporary", "media unavailable")
	require.NoError(t, err)
	require.True(t, ok)
	exec(`UPDATE cc_video_jobs SET created_at=NOW()-INTERVAL '27 hours',upstream_succeeded_at=NOW()-INTERVAL '26 hours',archive_next_attempt_at=NOW(),archive_deadline_at=NOW()-INTERVAL '25 hours' WHERE id=$1`, held.ID)
	exec(`UPDATE video_studio_jobs SET created_at=NOW()-INTERVAL '27 hours' WHERE id=$1`, held.StudioRequestID)
	cold, err = repo.ClaimCCArchiveJob(ctx, "cold-studio-lease", time.Minute)
	require.NoError(t, err)
	require.NotNil(t, cold)
	require.Equal(t, held.ID, cold.ID)
	ok, err = repo.SaveCCPreSettlementDelivery(ctx, held.ID, "cold-studio-lease", "video/mp4", "", []byte("movie"))
	require.NoError(t, err)
	require.True(t, ok)
	scan(0)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_events WHERE cc_video_job_id=$1 AND status='firing'`, held.ID).Scan(&count))
	require.Equal(t, 1, count, "archiving alone cannot resolve a held job")
	exec(`UPDATE cc_video_jobs SET archived_at=NOW()-INTERVAL '4 minutes' WHERE id=$1`, held.ID)
	scan(1)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_events WHERE cc_video_job_id=$1 AND status='firing' AND cc_video_incident='settle_stalled'`, held.ID).Scan(&count))
	require.Equal(t, 1, count)
	exec(`UPDATE cc_video_jobs SET archived_at=NOW() WHERE id=$1`, held.ID)
	capture := service.ReleaseFrozenHoldInput{Source: service.FrozenHoldSourceCCVideo, RecordID: held.ID, Action: service.FrozenHoldActionConfirmCaptured, Reason: "verified"}
	_, err = admin.ReleaseUserFrozenHold(ctx, user.ID, capture)
	require.NoError(t, err)
	scan(0)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM ops_alert_events WHERE cc_video_job_id=$1 AND status='firing'`, held.ID).Scan(&count))
	require.Zero(t, count)
	wallet(8, 3)
	applied, err = repo.FinishVideoJob(ctx, held.ID, "completed")
	require.NoError(t, err)
	require.False(t, applied)
	wallet(8, 3)
	visible, e := repo.CCStudioJob(ctx, user.ID, held.StudioRequestID)
	require.NoError(t, e)
	require.Equal(t, service.VideoLaneCC, visible.Lane)
	require.Equal(t, "completed", visible.Visible(time.Now()).Status)
	require.NotNil(t, visible.ChargedAmount)
	require.Equal(t, 3.0, *visible.ChargedAmount)
}
