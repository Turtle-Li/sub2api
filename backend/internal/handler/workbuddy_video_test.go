//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	testWorkBuddyOrigin = "https://workbuddy-relay.example"
	testKlingGroupID    = 25
)

// The fixture deliberately gives the cash route better normal account priority.
// H3 must still use the preferred capability before it can reach that route.
type workBuddyRouteJobs struct {
	goodPutVideoTestJobs
	workBuddy *workBuddyRouteLedger
	cache     *grokMediaSlotBindings
}

func (r *workBuddyRouteJobs) WorkBuddyVideoJobs() service.WorkBuddyVideoJobRepository {
	return r.workBuddy
}

type workBuddyRouteLedger struct {
	goodPutVideoTestJobs
	releases   int
	releaseErr error
	attachErr  error
}

func (r *workBuddyRouteLedger) ReleaseWorkBuddyVideoForFallback(_ context.Context, id string) (bool, error) {
	if r.releaseErr != nil {
		return false, r.releaseErr
	}
	if r.job.ID != id || r.job.NativeID != "" {
		return false, nil
	}
	r.releases++
	return true, nil
}
func (r *workBuddyRouteLedger) AttachVideoReceipt(ctx context.Context, id, publicID, nativeID string) error {
	if r.attachErr != nil {
		return r.attachErr
	}
	return r.goodPutVideoTestJobs.AttachVideoReceipt(ctx, id, publicID, nativeID)
}
func (*workBuddyRouteLedger) CompleteWorkBuddyVideoJob(context.Context, string, int) (bool, error) {
	return false, nil // The handler must not settle; the separate worker tests cover it.
}
func (*workBuddyRouteLedger) ReviewWorkBuddyVideoJob(context.Context, string, string) (bool, error) {
	return false, nil
}
func (*workBuddyRouteLedger) ResolveWorkBuddyVideoReview(context.Context, service.WorkBuddyVideoReviewCommand) (*service.DurableVideoJob, bool, error) {
	return nil, false, errors.New("the media handler must not resolve an Ops review")
}

func newWorkBuddyVideoRouteHandler(t *testing.T, withPreferred bool) (*OpenAIGatewayHandler, *workBuddyRouteJobs, *grokMediaSlotsCache, *grokMediaSlotUpstream) {
	t.Helper()
	account := func(id int64, base, key string, maps map[string]any) service.Account {
		return service.Account{ID: id, Priority: int(id), GroupIDs: []int64{24}, Platform: service.PlatformOpenAI,
			Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 5,
			Credentials: map[string]any{"base_url": base, "api_key": key, "model_mapping": maps}}
	}
	goodput := account(1, "https://api.goodputai.cn/v1", "standby-test-key", map[string]any{service.GoodPutH3Model: service.GoodPutH3Model, service.GoodPutH3FastModel: service.GoodPutH3FastModel})
	wb := account(2, testWorkBuddyOrigin+"/v1", "preferred-test-key", map[string]any{service.GoodPutH3Model: "cn:minimax-video-h3", service.KlingVideoModel: "cn:kling-video-v3"})
	wb.GroupIDs = append(wb.GroupIDs, testKlingGroupID)
	accounts := []service.Account{goodput}
	if withPreferred {
		accounts = append(accounts, wb)
	}
	cfg := &config.Config{RunMode: config.RunModeSimple, Gateway: config.GatewayConfig{
		GoodPutVideoPublicGroupID: 24, WorkBuddyVideoPreferH3: true, WorkBuddyVideoBaseURL: testWorkBuddyOrigin,
		VideoStudioKlingGroupID: testKlingGroupID, WorkBuddyVideoKlingEnabled: true,
	}}
	repo := grokMediaSlotRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}}
	slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	concurrency := service.NewConcurrencyService(slots)
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	prices := service.NewBillingService(cfg, nil)
	jobs := &workBuddyRouteJobs{workBuddy: &workBuddyRouteLedger{}, cache: &grokMediaSlotBindings{}}
	upstream := &grokMediaSlotUpstream{}
	gateway := service.NewOpenAIGatewayService(repo, grokMediaSlotUsage{bindings: &grokMediaSlotBindings{}}, jobs, nil, nil, nil,
		jobs.cache, cfg, nil, concurrency, prices, nil, nil, upstream, service.NewDeferredService(repo, nil, 0), nil,
		service.NewGrokTokenProvider(repo, nil), service.NewModelPricingResolver(nil, prices), nil, nil, nil, nil)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	return NewOpenAIGatewayHandler(gateway, concurrency, billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg), jobs, slots, upstream
}

func klingVideoTestContext(t *testing.T, receipt string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, w := goodPutVideoTestContext(t, service.KlingVideoModel, receipt)
	key, ok := middleware.GetAPIKeyFromContext(c)
	require.True(t, ok)
	key.Group.ID = testKlingGroupID
	*key.GroupID = testKlingGroupID
	return c, w
}

func relayFixtureResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func TestWorkBuddyVideoH3PriorityAndFallbackFence(t *testing.T) {
	const noAccount = `{"error":{"type":"api_error","code":"no_account","message":"secret upstream text"}}`
	for _, tc := range []struct {
		name, body                         string
		status, want                       int
		missing, attachFails, releaseFails bool
		wantWorkBuddy, wantStandby         int
		wantRelease                        int
	}{
		{name: "preferred", body: `{"id":"123-WandVideo-H3","status":"queued","model":"cn:minimax-video-h3"}`, status: 200, want: 202, wantWorkBuddy: 1},
		{name: "explicit no account", body: noAccount, status: 503, want: 202, wantWorkBuddy: 1, wantStandby: 1, wantRelease: 1},
		{name: "explicit model unavailable", body: `{"error":{"type":"api_error","code":"model_unavailable"}}`, status: 400, want: 202, wantWorkBuddy: 1, wantStandby: 1, wantRelease: 1},
		{name: "no configured account", missing: true, want: 202, wantStandby: 1},
		{name: "lost response", want: 502, wantWorkBuddy: 1},
		{name: "accepted without ID", status: 200, body: `{"status":"queued"}`, want: 502, wantWorkBuddy: 1},
		{name: "503 alone is not proof", status: 503, body: `{"error":{"type":"api_error","code":"upstream_error"}}`, want: 502, wantWorkBuddy: 1},
		{name: "must not switch after task id", status: 503, body: `{"task_id":"123-WandVideo-H3","error":{"type":"api_error","code":"no_account"}}`, want: 502, wantWorkBuddy: 1},
		{name: "cannot release hold", status: 503, body: noAccount, releaseFails: true, want: 502, wantWorkBuddy: 1},
		{name: "cannot save accepted receipt", status: 200, body: `{"id":"123-WandVideo-H3","status":"queued"}`, attachFails: true, want: 502, wantWorkBuddy: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, jobs, slots, upstream := newWorkBuddyVideoRouteHandler(t, !tc.missing)
			if tc.attachFails {
				jobs.workBuddy.attachErr = errors.New("simulated persistence outage")
			}
			if tc.releaseFails {
				jobs.workBuddy.releaseErr = errors.New("simulated uncertain release")
			}
			var wb, gp int
			upstream.call = func(req *http.Request, accountID int64) (*http.Response, error) {
				switch req.URL.Path {
				case "/v1/videos/generations":
					wb++
					require.Equal(t, int64(2), accountID)
					require.Equal(t, testWorkBuddyOrigin+"/v1/videos/generations", req.URL.String())
					require.Equal(t, "Bearer preferred-test-key", req.Header.Get("Authorization"))
					require.True(t, service.HTTPUpstreamRedirectsDisabled(req.Context()))
					require.Nil(t, req.GetBody)
					b, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.JSONEq(t, `{"model":"cn:minimax-video-h3","prompt":"Sunrise over a mountain","seconds":5,"resolution":"768P","image":"https://media.example/start.png","last_image":"https://media.example/end.png","enable_audio":true,"watermark":true,"wait":false}`, string(b))
					if tc.status == 0 {
						return nil, io.ErrUnexpectedEOF
					}
					return relayFixtureResponse(tc.status, tc.body), nil
				case "/api/v1/public/models":
					return relayFixtureResponse(200, goodPutVideoTestCatalog(service.GoodPutH3Model, "0.09")), nil
				case "/v1/videos":
					gp++
					require.Equal(t, int64(1), accountID)
					b, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.JSONEq(t, goodPutVideoTestPayload(service.GoodPutH3Model, `5`), string(b))
					return relayFixtureResponse(200, `{"id":"video_standby","status":"queued"}`), nil
				default:
					t.Fatalf("unexpected upstream request: %s", req.URL.Path)
					return nil, nil
				}
			}
			c, w := goodPutVideoTestContext(t, service.GoodPutH3Model, "")
			h.GoodPutVideoGeneration(c)
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.Equal(t, tc.wantWorkBuddy, wb)
			require.Equal(t, tc.wantStandby, gp)
			require.Equal(t, tc.wantRelease, jobs.workBuddy.releases)
			require.NotContains(t, w.Body.String(), "secret upstream text")
			require.NotContains(t, w.Body.String(), "WandVideo")
			if w.Code == http.StatusBadGateway {
				require.Contains(t, w.Body.String(), "do not resubmit")
			}
			slots.assertReleased(t)
		})
	}
}

func TestWorkBuddyVideoKlingIsolatedAndOwnerBound(t *testing.T) {
	h, jobs, slots, upstream := newWorkBuddyVideoRouteHandler(t, true)
	const native, mp4 = "123-WandVideo-Kling", "\x00\x00\x00\x18ftypmp42fixture"
	var posts, downloads int
	upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
		require.Equal(t, int64(2), id)
		require.Equal(t, "Bearer preferred-test-key", req.Header.Get("Authorization"))
		switch req.URL.Path {
		case "/v1/videos/generations":
			posts++
			b, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"cn:kling-video-v3","prompt":"a quiet lake","seconds":5,"resolution":"720P","aspect_ratio":"9:16","enable_audio":true,"watermark":true,"wait":false}`, string(b))
			return relayFixtureResponse(202, `{"id":"`+native+`","status":"queued","model":"cn:kling-video-v3"}`), nil
		case "/v1/videos/" + native + "/content":
			downloads++
			resp := relayFixtureResponse(200, mp4)
			resp.Header.Set("Content-Type", "video/mp4")
			return resp, nil
		default:
			t.Fatalf("unexpected upstream request %s", req.URL.Path)
			return nil, nil
		}
	}
	c, w := klingVideoTestContext(t, "")
	c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"kling-video-v3","prompt":"a quiet lake","size":"720x1280","seconds":5}`))
	key, _ := middleware.GetAPIKeyFromContext(c)
	price := .32 // Synthetic independent quote, not a production tariff.
	key.Group.ModelPricing[0].PerRequestPrice = &price
	h.KlingVideoGeneration(c)
	require.Equal(t, 202, w.Code, w.Body.String())
	var receipt struct{ ID, Model string }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &receipt))
	require.Equal(t, service.KlingVideoModel, receipt.Model)
	require.True(t, service.IsWorkBuddyVideoTaskID(receipt.ID))
	require.NotContains(t, w.Body.String(), native)
	require.InDelta(t, 1.6, jobs.workBuddy.job.HoldAmount, 1e-8)
	jobs.workBuddy.job.CreatedAt = time.Now()
	jobs.workBuddy.job.State = "completed"
	jobs.workBuddy.job.BilledSeconds = 5
	h.cfg.Gateway.WorkBuddyVideoKlingEnabled = false
	stopped, rejected := klingVideoTestContext(t, "")
	h.KlingVideoGeneration(stopped)
	require.Equal(t, 403, rejected.Code, rejected.Body.String())
	for _, wrong := range []string{"key", "user", "group", "model"} {
		c, w := klingVideoTestContext(t, receipt.ID)
		key, _ := middleware.GetAPIKeyFromContext(c)
		switch wrong {
		case "key":
			key.ID++
		case "user":
			key.UserID++
		case "group":
			*key.GroupID++
		case "model":
			key.Group.ModelAllowlist.Models[0] = service.GoodPutH3Model
		}
		h.WorkBuddyVideoContent(c)
		require.Equal(t, 404, w.Code, wrong)
	}
	t.Run("status does not need an account slot", func(t *testing.T) {
		slots.mu.Lock()
		slots.full = true
		slots.mu.Unlock()
		defer func() {
			slots.mu.Lock()
			slots.full = false
			slots.mu.Unlock()
		}()
		c, w := klingVideoTestContext(t, receipt.ID)
		h.WorkBuddyVideoStatus(c)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.Contains(t, w.Body.String(), `"duration_seconds":5`)
		require.Contains(t, w.Body.String(), "/v1/videos/"+receipt.ID+"/content")
		require.Zero(t, downloads)
	})
	c, w = klingVideoTestContext(t, receipt.ID)
	jobs.workBuddy.job.RelayOrigin = "https://different-relay.invalid"
	h.WorkBuddyVideoContent(c)
	require.Equal(t, http.StatusBadGateway, w.Code, "content still requires the original relay origin")
	require.Zero(t, downloads)
	jobs.workBuddy.job.RelayOrigin = testWorkBuddyOrigin
	c, w = klingVideoTestContext(t, receipt.ID)
	h.WorkBuddyVideoContent(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, mp4, w.Body.String())
	require.Equal(t, 1, posts)
	require.Equal(t, 1, downloads)
	slots.assertReleased(t)
}

func TestWorkBuddyVideoStudioCatalogKeepsOneH3AndLegacyFast(t *testing.T) {
	h, _, _, upstream := newWorkBuddyVideoRouteHandler(t, true)
	upstream.call = func(req *http.Request, _ int64) (*http.Response, error) {
		t.Fatalf("catalogue and completed history must not call %s", req.URL.Path)
		return nil, nil
	}
	h3, store, _, run := studioJourney(t, h, service.GoodPutH3Model)
	h3.Group.ModelAllowlist.Models = append(h3.Group.ModelAllowlist.Models, service.GoodPutH3FastModel)
	h3.Group.ModelPricing[0].Models = append(h3.Group.ModelPricing[0].Models, service.GoodPutH3FastModel)
	klingCtx, _ := klingVideoTestContext(t, "")
	kling, _ := middleware.GetAPIKeyFromContext(klingCtx)
	kling.Status, kling.Group.Status = service.StatusActive, service.StatusActive
	kling.User = h3.User
	h3.User.AllowedGroups = append(h3.User.AllowedGroups, testKlingGroupID)
	card := kling.Group.ModelPricing
	kling.Group.ModelPricing = nil
	groupDefault := .25
	kling.Group.VideoPrice720P = &groupDefault
	keys := []*service.APIKey{h3, kling}
	models, err := h.gatewayService.VideoStudioModels(t.Context(), keys)
	require.NoError(t, err)
	require.Len(t, models, 1, "group default must not enable Kling")
	require.Equal(t, service.GoodPutH3Model, models[0].ID)
	require.Equal(t, "h3", models[0].Provider)
	require.True(t, models[0].SupportsFrames)
	price := .32 // Synthetic price; a distinct group card is required.
	card[0].PerRequestPrice = &price
	kling.Group.ModelPricing = card
	models, err = h.gatewayService.VideoStudioModels(t.Context(), keys)
	require.NoError(t, err)
	require.Len(t, models, 2)
	require.Equal(t, service.GoodPutH3Model, models[0].ID)
	require.InDelta(t, .75, models[0].Quotes[5], 1e-8)
	require.Equal(t, service.KlingVideoModel, models[1].ID)
	require.Equal(t, "kling", models[1].Provider)
	require.InDelta(t, 1.6, models[1].Quotes[5], 1e-8)
	h.cfg.Gateway.WorkBuddyVideoKlingEnabled = false
	models, err = h.gatewayService.VideoStudioModels(t.Context(), keys)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, service.GoodPutH3Model, models[0].ID)

	id := uuid.NewString()
	charged, currency := .75, "USD"
	store.rows[id] = service.VideoStudioJob{ID: id, UserID: h3.UserID, GroupID: *h3.GroupID, KeyID: service.VideoStudioWalletSlot,
		Model: service.GoodPutH3FastModel, Receipt: "gpv_7c87252eeed84303ac217c3eca45132a", Status: "completed", CreatedAt: time.Now(),
		ChargedAmount: &charged, ChargedCurrency: &currency}
	legacy := run("GET", "jobs/"+id, nil)
	require.Equal(t, 200, legacy.Code, legacy.Body.String())
	require.Contains(t, legacy.Body.String(), service.GoodPutH3FastModel)
}
