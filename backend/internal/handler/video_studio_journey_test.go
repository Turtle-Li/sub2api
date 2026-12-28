//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type studioJourneyRepo struct {
	service.APIKeyRepository
	policy       mediaStudioPolicyReader
	key          *service.APIKey
	rows         map[string]service.VideoStudioJob
	failSave     bool
	directoryErr error
	bearerReads  int
}

type ccJourneyLedger struct {
	goodPutVideoTestJobs
	ccTestDelivery
}

// HTTP fixtures have no durable work for background workers to claim.
type ccTestDelivery struct{}

func (ccTestDelivery) ConsumeCCOverloadRetry(context.Context, string, int) (bool, error) {
	return true, nil
}
func (ccTestDelivery) ScheduleCCOverloadRetry(context.Context, service.DurableVideoJob, time.Duration) (bool, error) {
	panic("unexpected retry schedule")
}
func (ccTestDelivery) ClaimCCOverloadRetry(context.Context) (*service.DurableVideoJob, error) {
	return nil, nil
}
func (ccTestDelivery) AttachCCPendingReceipt(context.Context, service.DurableVideoJob, string, []byte) error {
	panic("unexpected receipt")
}
func (ccTestDelivery) FinishCCFailure(context.Context, service.DurableVideoJob) (bool, error) {
	panic("unexpected failure")
}
func (l *ccJourneyLedger) AttachCCPendingReceipt(ctx context.Context, j service.DurableVideoJob, native string, _ []byte) error {
	return l.AttachVideoReceipt(ctx, j.ID, j.PublicID, native)
}
func (l *ccJourneyLedger) FinishCCFailure(ctx context.Context, j service.DurableVideoJob) (bool, error) {
	l.job.State, l.job.FailureCode, l.job.FailureMessage = "failed", j.FailureCode, j.FailureMessage
	return l.FinishVideoJob(ctx, j.ID, "failed")
}

func (ccTestDelivery) AttachCCGeneratedReceipt(context.Context, string, string, string, time.Time) (bool, error) {
	return false, nil
}
func (ccTestDelivery) MarkCCUpstreamSucceeded(context.Context, string, time.Time) (bool, error) {
	return false, nil
}
func (ccTestDelivery) ClaimCCArchiveJob(context.Context, string, time.Duration) (*service.DurableVideoJob, error) {
	return nil, nil
}
func (ccTestDelivery) ClaimCCSettleJob(context.Context) (*service.DurableVideoJob, error) {
	return nil, nil
}
func (ccTestDelivery) MarkCCArchiveRetry(context.Context, string, string, time.Time, string, string) error {
	return nil
}
func (ccTestDelivery) SaveCCPreSettlementDelivery(context.Context, string, string, string, string, []byte) (bool, error) {
	return false, nil
}
func (ccTestDelivery) ParkCCDelivery(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}
func (ccTestDelivery) RecordCCFailureDetail(context.Context, string, string, string) error {
	return nil
}

func (l *ccJourneyLedger) CCVideoJobs() service.CCVideoJobRepository { return l }
func (*ccJourneyLedger) ClaimCCCleanup(context.Context) (*service.DurableVideoJob, error) {
	return nil, nil
}
func (*ccJourneyLedger) FinishCCCleanup(context.Context, string) error { return nil }
func (*ccJourneyLedger) CCStudioJob(context.Context, int64, string) (service.VideoStudioJob, error) {
	panic("unexpected archive on submit")
}
func (*ccJourneyLedger) SaveCCDelivery(context.Context, string, string, []byte) error {
	panic("unexpected delivery")
}
func (*ccJourneyLedger) ReadCCDelivery(context.Context, string) ([]byte, error) {
	panic("unexpected delivery")
}

type ccJourneyInputs struct {
	service.BatchImageUpscaleObjectStore
	puts   atomic.Int64
	putErr error
}

func (s *ccJourneyInputs) Put(_ context.Context, _ string, _ string, _ io.Reader, _ int64) error {
	s.puts.Add(1)
	return s.putErr
}
func (*ccJourneyInputs) PresignGet(context.Context, string, string, time.Duration) (string, error) {
	return "https://cos.example.org/private.mp4?sig=test", nil
}
func (*ccJourneyInputs) Delete(context.Context, []string) error { return nil }

type ccJourneyCLI struct {
	cliReceiptFault
	user *service.User
}

type ccJourneySettings struct{ service.SettingRepository }

func (ccJourneySettings) GetValue(context.Context, string) (string, error) {
	return "", service.ErrSettingNotFound
}

func (ccJourneySettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *ccJourneyCLI) Authenticate(context.Context, string) (*service.CLIPrincipal, error) {
	return &service.CLIPrincipal{User: s.user, Grant: &service.CLIOAuthGrant{ID: "test", Resource: service.CLIResource, Scopes: []string{useraccess.AccountRead, useraccess.VideoRead, useraccess.VideoCreate}}}, nil
}
func (s *ccJourneyCLI) CanFundCLI(_ context.Context, id int64, amount float64, bonus bool) (bool, error) {
	return id == s.user.ID && amount <= s.user.Balance && !bonus, nil
}

func TestCLIDigitalHumanModelLimits(t *testing.T) {
	h, _, _, _ := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, service.GoodPutH3Model)
	h.cfg.DigitalHuman.Enabled = true
	h.cfg.DigitalHuman.ViduEnabled = true
	h.cfg.DigitalHuman.ViduBaseURL = "https://api.vidu.cn"
	h.cfg.DigitalHuman.ViduAPIKey = "vidu-test-key"
	h.cfg.DigitalHuman.HeyGenEnabled = true
	h.cfg.DigitalHuman.HeyGenBaseURL = "https://api.heygen.com"
	h.cfg.DigitalHuman.HeyGenAPIKey = "heygen-test-key"
	k, _, _, _ := studioJourney(t, h, service.DigitalHumanModelLatentSyncLite)
	k.Group.AllowImageGeneration = true
	k.Group.ModelAllowlist.Models = service.DigitalHumanModels()
	h.cfg.Gateway.DigitalHumanGroupID = k.Group.ID
	r := gin.New()
	r.GET("/video/models", middleware.CLIOAuthAuth(&ccJourneyCLI{user: k.User}), middleware.RequireCLIScope(useraccess.VideoRead), h.VideoStudioModels)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/video/models", nil)
	req.Header.Set("Authorization", "Bearer s2cli_at_test")
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	var response struct {
		Data struct {
			Items []service.VideoStudioModel `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Len(t, response.Data.Items, len(service.DigitalHumanModels()))
	for _, m := range response.Data.Items {
		spec, ok := service.DigitalHumanModelSpecFor(m.ID)
		require.True(t, ok)
		require.Equal(t, service.VideoLaneDigitalHuman, m.Provider)
		require.True(t, m.SupportsMedia)
		require.Equal(t, spec.SupportsPortraitImage, m.MaxReferenceImages == 1)
		require.Equal(t, service.DigitalHumanMaxSeconds, m.MaxSeconds)
		require.Equal(t, 2, m.MaxReferences)
	}
}

func TestCCVideoCLIJourney(t *testing.T) {
	cleanup, err := service.InstallCCCatalogFixture(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	for _, model := range []string{service.CCVideoModel, service.CCVideoPortraitModel} {
		t.Run(model, func(t *testing.T) {
			// The constructor starts a live pricing poller when CC is already
			// enabled. Use only InstallCCCatalogFixture for this offline journey.
			cfg := &config.Config{Gateway: config.GatewayConfig{CCVideoGroupID: 24}}
			accounts := openAIImagesFailoverAccountRepo{accounts: []service.Account{{ID: 1, GroupIDs: []int64{24}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 5, Credentials: map[string]any{"base_url": service.CCVideoOrigin, "api_key": "fake"}, Extra: map[string]any{"openai_cc_video_supported": true}}}}
			ledger := &ccJourneyLedger{}
			inputs := &ccJourneyInputs{}
			upstreamBody := `{"status":"RUNNING","task_id":"native"}`
			upstream := &grokMediaSlotUpstream{call: func(req *http.Request, _ int64) (*http.Response, error) {
				require.Equal(t, "POST", req.Method)
				require.Equal(t, service.CCVideoOrigin+"/v1/videos", req.URL.String())
				b, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.NotContains(t, string(b), "base64")
				if ledger.job.CCPlan.HasReferenceVideo {
					require.Contains(t, string(b), "reference_video")
				}
				if ledger.job.CCInputCount > 0 {
					require.Contains(t, string(b), "sig=test")
				} else {
					require.NotContains(t, string(b), "sig=test")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(upstreamBody))}, nil
			}}
			concurrency := service.NewConcurrencyService(&grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}})
			gw := service.NewOpenAIGatewayService(accounts, nil, ledger, nil, nil, nil, nil, cfg, nil, concurrency, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
			t.Cleanup(gw.CloseOpenAIWSPool)
			cfg.Gateway.CCVideoEnabled = true
			gw.SetMediaCloud(service.NewMediaCloudService(nil, inputs, nil, cfg))
			h := NewOpenAIGatewayHandler(gw, concurrency, nil, nil, nil, nil, nil, nil, cfg)
			k, repo, _, studio := studioJourney(t, h, model)
			k.User.Balance = 100
			p480, p720 := 0.36, 0.55
			if model == service.CCVideoPortraitModel {
				// This model's reference-video path only offers the ¥4.20 flat SKU (30% floor => ¥5.46 / 5s = ¥1.092/s).
				p720 = 1.15
			}
			k.Group.ModelPricing = []service.ChannelModelPricing{{Models: []string{model}, Platform: service.PlatformOpenAI, BillingMode: service.BillingModeVideo, Currency: "CNY", Intervals: []service.PricingInterval{{TierLabel: "480p", PerRequestPrice: &p480}, {TierLabel: "720p", PerRequestPrice: &p720}}}}
			cli := &ccJourneyCLI{user: k.User}
			settings := service.NewSettingService(ccJourneySettings{}, cfg)
			caps := NewCLIOAuthHandler(nil, service.NewCreativeCapabilityService(settings, nil, gw, h.apiKeyService, cfg, nil), settings, cfg)
			r := gin.New()
			g := r.Group("/api/v1/cli/v1", middleware.CLIOAuthAuth(cli), CLIMediaActivityMiddleware())
			g.GET("/capabilities", middleware.RequireCLIScope(useraccess.AccountRead), caps.Capabilities)
			g.GET("/video/models", middleware.RequireCLIScope(useraccess.VideoRead), MediaStudioPolicyRoutes(settings), h.VideoStudioModels)
			g.GET("/me", middleware.RequireCLIScope(useraccess.AccountRead), caps.Me)
			for _, path := range []string{"/video/jobs/quote", "/video/jobs"} {
				g.POST(path, middleware.RequireCLIScope(useraccess.VideoCreate), middleware.RequestBodyLimit(VideoStudioBodyLimit, httputil.NewBodyMemoryBudget(512<<20)), CLIPaidGate(cli, "video:create", strings.HasSuffix(path, "/quote")), MediaStudioPolicyRoutes(settings), h.PrepareVideoStudioSubmit, h.VideoStudioBind(func(*gin.Context) { t.Fatal("unexpected bearer fallback") }), middleware.RequireGroupAssignment(settings, middleware.OpenAIErrorWriter), CLIDispatch(h.VideoStudioSubmit))
			}
			runFor := func(t *testing.T, method, path string, q studioSubmission, code int) map[string]any {
				t.Helper()
				b, err := json.Marshal(q)
				require.NoError(t, err)
				req := httptest.NewRequest(method, "/api/v1/cli/v1/"+path, bytes.NewReader(b))
				req.Header.Set("Authorization", "Bearer s2cli_at_test")
				req.Header.Set("Content-Type", "application/json")
				if q.ID != "" {
					req.Header.Set("Idempotency-Key", q.ID)
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, code, w.Code, w.Body.String())
				require.NotContains(t, w.Body.String(), "sig=test")
				var envelope struct {
					Data map[string]any `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
				return envelope.Data
			}
			run := func(method, path string, q studioSubmission, code int) map[string]any {
				t.Helper()
				return runFor(t, method, path, q, code)
			}
			k.User.FrozenBalance = 3.5
			me := run("GET", "me", studioSubmission{}, 200)
			require.Equal(t, 3.5, me["frozen_balance"])
			require.Equal(t, 100., me["balance"])
			require.Equal(t, 100., me["permanent_balance"])
			require.NotContains(t, me, "total_balance")
			require.Equal(t, "personal", me["balance_scope"])
			data := run("GET", "capabilities", studioSubmission{}, 200)
			models := data["modules"].(map[string]any)["video"].(map[string]any)["models"].([]any)
			require.Len(t, models, 1)
			card := models[0].(map[string]any)
			items := run("GET", "video/models", studioSubmission{}, 200)["items"].([]any)
			require.Len(t, items, 1)
			limits := items[0].(map[string]any)
			for _, field := range []string{"id", "provider", "min_seconds", "max_seconds", "max_prompt_chars", "supports_media", "supports_frames", "frame_ref_exclusive", "supports_combined_frames_and_references", "max_reference_images", "max_reference_videos", "max_reference_audios", "max_references"} {
				require.Contains(t, limits, field)
				require.Equal(t, card[field], limits[field], field)
			}
			require.NotContains(t, limits, "quote_id")
			require.Equal(t, false, card["supports_combined_frames_and_references"])
			require.Contains(t, card["best_for"], "首尾帧与参考素材互斥")
			for _, mixed := range []studioSubmission{
				{First: testStudioPNG, References: studioReferences{testStudioPNG}},
				{Media: service.CCMediaList{{Type: "first_frame", URL: testStudioPNG}, {Type: "reference_video", URL: "https://cdn.example.org/motion"}}},
			} {
				mixed.Model, mixed.Prompt, mixed.Seconds = model, "pan", 5
				mixed.ID, mixed.Quote = uuid.NewString(), strings.Repeat("a", 64)
				b, err := json.Marshal(mixed)
				require.NoError(t, err)
				w := studio("POST", "jobs", b)
				require.Equal(t, 400, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), errStudioSeedanceConflict.Error())
				run("POST", "video/jobs/quote", mixed, 400)
				run("POST", "video/jobs", mixed, 400)
				require.Empty(t, ledger.job.ID)
				require.Empty(t, repo.rows)
				require.Zero(t, inputs.puts.Load())
				require.Zero(t, upstream.calls)
			}
			require.Equal(t, 5., card["max_concurrency"])
			require.Equal(t, "group", card["concurrency_scope"])
			for field, want := range map[string]any{"id": model, "provider": "cc", "min_seconds": 5., "max_seconds": 30., "default_seconds": 5., "supports_frames": true, "reference_kinds": []any{"image", "audio", "video"}, "billing_strategy": "per_second", "delegable": true} {
				require.Equal(t, want, card[field], field)
			}
			// 720p supports reference videos on both seedance-2.5 and seedance-2.5-portrait.
			q := studioSubmission{Model: model, Prompt: "waves", Size: "1280x720"}
			if model == service.CCVideoPortraitModel {
				blocked := q
				blocked.Seconds, blocked.ID, blocked.Quote = 5, uuid.NewString(), strings.Repeat("a", 64)
				blocked.References = studioReferences{"data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte("0000ftypisomtest"))}
				p720 = .55
				body, err := json.Marshal(blocked)
				require.NoError(t, err)
				w := studio("POST", "jobs", body)
				require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), service.ErrCCMarginFloorBlocked.Error())
				api := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(api)
				c.Request = httptest.NewRequest("POST", "/v1/videos", nil)
				h.forwardCCVideo(c, k, &service.CCVideoRequest{Model: model, Size: q.Size, Seconds: 5,
					Media: service.CCMediaList{{Type: "reference_video", URL: "https://cdn.example.org/motion"}}})
				require.Equal(t, http.StatusServiceUnavailable, api.Code, api.Body.String())
				require.Contains(t, api.Body.String(), "video_tier_temporarily_unavailable")
				require.Contains(t, api.Body.String(), service.ErrCCMarginFloorBlocked.Error())
				require.Empty(t, ledger.job.ID)
				require.Empty(t, repo.rows)
				require.Zero(t, inputs.puts.Load())
				require.Zero(t, upstream.calls)
				p720 = 1.15
			}
			for _, q.Seconds = range []int{4, 31} {
				run("POST", "video/jobs/quote", q, 400)
			}
			for _, q.Seconds = range []int{5, 30} {
				q.References = nil
				text := run("POST", "video/jobs/quote", q, 200)
				q.References = studioReferences{"data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte("0000ftypisomtest"))}
				video := run("POST", "video/jobs/quote", q, 200)
				require.Equal(t, int64(upstream.calls/2), inputs.puts.Load(), "quoting must never upload inputs")
				require.NotEqual(t, text["pricing_revision"], video["pricing_revision"])
				wantCost := p720 * float64(q.Seconds)
				require.InDelta(t, wantCost, text["estimated_max_cost"], 1e-8)
				require.InDelta(t, wantCost, video["estimated_max_cost"], 1e-8)
				before := upstream.calls
				q.Quote, q.ID = text["pricing_revision"].(string), uuid.NewString()
				cli.cliReceiptFault = cliReceiptFault{}
				run("POST", "video/jobs", q, 409)
				require.Equal(t, before, upstream.calls)
				require.NotContains(t, repo.rows, q.ID)
				if q.Seconds == 5 {
					gw.SetMediaCloud(nil)
					cli.cliReceiptFault = cliReceiptFault{}
					q.ID, q.Quote = uuid.NewString(), video["pricing_revision"].(string)
					run("POST", "video/jobs", q, 422)
					require.Contains(t, string(cli.last.Body), "COS")
					require.Empty(t, ledger.job.ID)
					require.Zero(t, upstream.calls)
					gw.SetMediaCloud(service.NewMediaCloudService(nil, inputs, nil, cfg))
				}
				for _, hasVideo := range []bool{true, false} {
					cli.cliReceiptFault = cliReceiptFault{}
					q.ID = uuid.NewString()
					if hasVideo {
						q.Quote = video["pricing_revision"].(string)
					} else {
						q.Quote = text["pricing_revision"].(string)
						q.References = nil
					}
					before = upstream.calls
					for range 2 {
						require.Equal(t, q.ID, run("POST", "video/jobs", q, 202)["id"])
					}
					require.Equal(t, before+1, upstream.calls)
					require.Equal(t, hasVideo, ledger.job.CCPlan.HasReferenceVideo)
					require.Equal(t, q.Seconds, ledger.job.Seconds)
					require.Equal(t, q.Quote, ledger.job.CCQuoteID)
				}
				q.ID, q.Quote = "", ""
			}
			require.Equal(t, int64(2), inputs.puts.Load())
			require.Equal(t, 4, upstream.calls)
			require.Zero(t, repo.bearerReads)

			// Typed URL roles, not suffixes, select the tariff. Neither the CLI nor
			// the API Key handler needs a private input store for these jobs.
			gw.SetMediaCloud(nil)
			wide := studioSubmission{Model: model, Prompt: strings.Repeat("镜", 15000), Seconds: 5, Size: "1280x720", Media: service.CCMediaList{
				{Type: "reference_image", URL: "https://cdn.example.org/a.mp4"}, {Type: "reference_audio", URL: "https://cdn.example.org/b"},
			}}
			low := run("POST", "video/jobs/quote", wide, 200)
			require.InDelta(t, p720*5, low["estimated_max_cost"], 1e-8)
			wide.Media = append(wide.Media, service.CCVideoMedia{Type: "reference_video", URL: "https://cdn.example.org/opaque"})
			high := run("POST", "video/jobs/quote", wide, 200)
			require.InDelta(t, p720*5, high["estimated_max_cost"], 1e-8)
			require.NotEqual(t, low["pricing_revision"], high["pricing_revision"])
			for _, tc := range []struct {
				quote any
				code  int
			}{{low["pricing_revision"], 409}, {high["pricing_revision"], 202}} {
				cli.cliReceiptFault = cliReceiptFault{}
				wide.ID, wide.Quote = uuid.NewString(), tc.quote.(string)
				run("POST", "video/jobs", wide, tc.code)
			}
			require.Equal(t, 5, upstream.calls)
			require.Zero(t, ledger.job.CCInputCount)
			require.True(t, ledger.job.CCPlan.HasReferenceVideo)
			require.Equal(t, []string{"image", "audio", "video"}, repo.rows[wide.ID].Parameters.ReferenceKinds)
			mediaJSON, err := json.Marshal(wide.Media)
			require.NoError(t, err)
			for _, path := range []string{"/v1/videos", "/v1/videos/generations"} {
				c, w := goodPutVideoTestContext(t, model, "")
				c.Set(string(middleware.ContextKeyAPIKey), k)
				body := `{"model":"` + model + `","input":{"prompt":"pan","media":` + string(mediaJSON) + `},"parameters":{"duration":5,"resolution":"720p"}}`
				c.Request = httptest.NewRequest("POST", path, strings.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				h.CCVideoGeneration(c)
				require.Equal(t, 202, w.Code, w.Body.String())
				require.True(t, ledger.job.CCPlan.HasReferenceVideo)
				require.Zero(t, ledger.job.CCInputCount)
			}
			require.Equal(t, 7, upstream.calls)
			require.Equal(t, int64(2), inputs.puts.Load())

			// Legacy data URLs still work in either mode, with the corresponding quote.
			gw.SetMediaCloud(service.NewMediaCloudService(nil, inputs, nil, cfg))
			legacy := studioSubmission{ID: uuid.NewString(), Model: model, Seconds: 5, Size: wide.Size, Quote: wide.Quote, Prompt: wide.Prompt,
				References: studioReferences{testStudioPNG, "data:audio/wav;base64,UklGRjAwMDBXQVZF", "data:video/mp4;base64,MDAwMGZ0eXBpc29tdGVzdA=="}}
			b, err := json.Marshal(legacy)
			require.NoError(t, err)
			w := studio("POST", "jobs", b)
			require.Equal(t, 202, w.Code, w.Body.String())
			require.Equal(t, 3, ledger.job.CCInputCount)
			require.True(t, ledger.job.CCPlan.HasReferenceVideo)
			legacy.ID, legacy.Quote = uuid.NewString(), low["pricing_revision"].(string)
			legacy.First, legacy.Last, legacy.References = testStudioPNG, testStudioPNG, nil
			b, err = json.Marshal(legacy)
			require.NoError(t, err)
			w = studio("POST", "jobs", b)
			require.Equal(t, 202, w.Code, w.Body.String())
			require.Equal(t, 2, ledger.job.CCInputCount)
			require.False(t, ledger.job.CCPlan.HasReferenceVideo)
			require.Equal(t, int64(7), inputs.puts.Load())
			inputs.putErr = errors.New("https://secret.example.com/media?signature=hidden")
			legacy.ID = uuid.NewString()
			b, err = json.Marshal(legacy)
			require.NoError(t, err)
			before := upstream.calls
			w = studio("POST", "jobs", b)
			require.Equal(t, 503, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), `"reason":"video_input_upload_failed"`)
			require.Contains(t, w.Body.String(), `"charged":false`)
			require.Contains(t, w.Body.String(), `"retry_policy":"retry_after_delay"`)
			require.NotContains(t, w.Body.String(), "secret.example.com")
			require.Equal(t, before, upstream.calls)
			inputs.putErr = nil
			for _, tc := range []struct {
				err    error
				status int
				code   string
			}{{service.ErrGoodPutVideoFunds, 402, "insufficient_balance"}, {service.ErrGoodPutVideoLimit, 429, "video_limit"}} {
				ledger.reserveErr = tc.err
				c, w := goodPutVideoTestContext(t, model, "")
				h.forwardCCVideo(c, k, &service.CCVideoRequest{Model: model, Prompt: "waves", Size: "1280x720", Seconds: 5})
				require.Equal(t, tc.status, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), tc.code)
				if tc.status == 429 {
					require.Contains(t, w.Body.String(), "5")
				}
			}

			if model == service.CCVideoModel {
				for _, tc := range []struct {
					name       string
					reserveErr error
					failSave   bool
					status     int
					activity   int16
					refund     int16
				}{
					{"reservation unavailable", errors.New("reservation failed"), false, 503, service.MediaActivityStatusFailed, service.MediaActivityRefundNone},
					{"insufficient funds", service.ErrGoodPutVideoFunds, false, 402, service.MediaActivityStatusFailed, service.MediaActivityRefundNone},
					{"price changed", service.ErrCCQuoteChanged, false, 409, service.MediaActivityStatusFailed, service.MediaActivityRefundNone},
					{"limit", service.ErrGoodPutVideoLimit, false, 429, service.MediaActivityStatusFailed, service.MediaActivityRefundNone},
					{"accepted", nil, false, 202, service.MediaActivityStatusInProgress, service.MediaActivityRefundNone},
					{"pending reconcile", nil, true, 409, service.MediaActivityStatusPendingReconcile, service.MediaActivityRefundNone},
					{"rejected after hold", nil, false, 202, service.MediaActivityStatusFailed, service.MediaActivityRefundFull},
					{"overload exhausted", nil, false, 202, service.MediaActivityStatusFailed, service.MediaActivityRefundFull},
				} {
					t.Run(tc.name, func(t *testing.T) {
						activity := &captureMediaActivityRepo{}
						previous := service.GlobalMediaActivityRecorder()
						recorder := service.NewMediaActivityRecorder(activity)
						t.Cleanup(func() {
							service.SetGlobalMediaActivityRecorder(previous)
							_ = recorder.Stop(context.Background())
						})
						ledger.reserveErr, repo.failSave = tc.reserveErr, tc.failSave
						if tc.refund == service.MediaActivityRefundFull {
							previousBody := upstreamBody
							t.Cleanup(func() { upstreamBody = previousBody })
							upstreamBody = `{"status":"FAILED: rejected"}`
							if tc.name == "overload exhausted" {
								upstreamBody = `{"status":"FAILED: The requested model is temporarily overloaded."}`
							}
						}
						cli.cliReceiptFault = cliReceiptFault{}
						request := studioSubmission{ID: uuid.NewString(), Model: model, Prompt: "waves", Size: wide.Size, Seconds: 5, Quote: low["pricing_revision"].(string)}
						response := runFor(t, "POST", "video/jobs", request, tc.status)
						require.NoError(t, recorder.Stop(t.Context()))
						require.Len(t, activity.inserts, 1)
						entry := activity.inserts[0]
						require.EqualValues(t, tc.status, entry.HTTPStatus)
						require.Equal(t, tc.activity, entry.Status)
						require.Equal(t, tc.refund, entry.RefundState)
						if tc.name == "overload exhausted" {
							require.Equal(t, "upstream_overloaded", entry.ErrorCode)
							require.Equal(t, service.VideoOverloadedMessage, entry.ErrorDetail)
							require.Equal(t, "failed", response["status"])
							require.Equal(t, "retry_after_delay", response["retry_policy"])
							require.Equal(t, false, response["charged"])
							require.Equal(t, service.VideoOverloadedMessage, response["message"])
							require.Equal(t, "upstream_overloaded", response["error"].(map[string]any)["code"])
						}
						if tc.refund == service.MediaActivityRefundFull {
							require.NotNil(t, entry.ChargedAmount)
							require.Zero(t, *entry.ChargedAmount)
						}
						require.Equal(t, tc.activity == service.MediaActivityStatusFailed, entry.FinishedAt != nil)
						if tc.reserveErr != nil {
							require.Nil(t, entry.HoldAmount)
						} else {
							require.NotNil(t, entry.HoldAmount)
							require.InDelta(t, 5*p720, *entry.HoldAmount, 1e-8)
						}
					})
				}
			}
		})
	}
}

func (r *studioJourneyRepo) GetByID(_ context.Context, id int64) (*service.APIKey, error) {
	r.bearerReads++
	if id == r.key.ID {
		return r.key, nil
	}
	return nil, service.ErrAPIKeyNotFound
}
func (*studioJourneyRepo) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }
func (r *studioJourneyRepo) VideoStudioCatalogueGroups(_ context.Context, user, bound int64, _ []int64) ([]service.VideoStudioCatalogueGroup, error) {
	if r.directoryErr != nil {
		return nil, r.directoryErr
	}
	k := r.key
	if k.UserID != user || !k.User.IsActive() || (bound != 0 && bound != k.Group.ID) {
		return nil, nil
	}
	return []service.VideoStudioCatalogueGroup{{Group: k.Group, Allowed: slices.Contains(k.User.AllowedGroups, k.Group.ID), Restricted: k.User.RestrictPublicGroups}}, nil
}
func (r *studioJourneyRepo) VideoStudioGroupIDs(_ context.Context, user int64) ([]int64, error) {
	if user != r.key.UserID {
		return nil, nil
	}
	return []int64{*r.key.GroupID}, nil
}
func (r *studioJourneyRepo) ClaimVideoStudioJob(_ context.Context, j service.VideoStudioJob) (bool, error) {
	if _, ok := r.rows[j.ID]; ok {
		return false, nil
	}
	j.Status = "submitting"
	j.CreatedAt = time.Now()
	r.rows[j.ID] = j
	return true, nil
}
func (r *studioJourneyRepo) FindVideoStudioJob(_ context.Context, user int64, id string) (service.VideoStudioJob, error) {
	j, ok := r.rows[id]
	if !ok || j.UserID != user {
		return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
	}
	return j, nil
}
func (r *studioJourneyRepo) ListVideoStudioJobs(_ context.Context, user int64, _ string, _ int) ([]service.VideoStudioJob, error) {
	items := []service.VideoStudioJob{}
	for _, j := range r.rows {
		if j.UserID == user {
			items = append(items, j)
		}
	}
	return items, nil
}
func (r *studioJourneyRepo) RecordVideoStudioDuration(_ context.Context, j service.VideoStudioJob, ms int64) error {
	current, ok := r.rows[j.ID]
	if ok && j.UserID == current.UserID && j.GroupID == current.GroupID && j.KeyID == current.KeyID && j.Receipt == current.Receipt && current.ActualDurationMS == 0 && current.Status == "completed" {
		current.ActualDurationMS = ms
		r.rows[j.ID] = current
	}
	return nil
}
func (r *studioJourneyRepo) UpdateVideoStudioJob(_ context.Context, user int64, id, receipt, state string, review bool) error {
	if r.failSave {
		return errors.New("simulated persistence failure")
	}
	j := r.rows[id]
	j.Receipt = receipt
	j.Status = state
	j.BillingReview = review
	r.rows[id] = j
	return nil
}

type studioJourneyRun func(string, string, []byte) *httptest.ResponseRecorder

type studioJourneyUsers struct {
	service.UserRepository
	user *service.User
}

func (r studioJourneyUsers) GetByID(context.Context, int64) (*service.User, error) {
	return r.user, nil
}

type studioJourneyGroups struct {
	service.GroupRepository
	g *service.Group
}

func (r studioJourneyGroups) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	if id != r.g.ID {
		return nil, service.ErrGroupNotFound
	}
	return r.g, nil
}
func studioJourney(t *testing.T, h *OpenAIGatewayHandler, model string) (*service.APIKey, *studioJourneyRepo, *int64, studioJourneyRun) {
	t.Helper()
	h.cfg.Gateway.VideoStudioEnabled = true
	c, _ := goodPutVideoTestContext(t, model, "")
	k, ok := middleware.GetAPIKeyFromContext(c)
	require.True(t, ok)
	k.Status = service.StatusActive
	k.Group.Status = service.StatusActive
	k.Group.Hydrated = true
	k.User.Status = service.StatusActive
	k.User.Balance = 7
	k.User.Concurrency = 5
	k.User.AllowedGroups = []int64{*k.GroupID}
	repo := &studioJourneyRepo{key: k, rows: map[string]service.VideoStudioJob{}}
	h.apiKeyService = service.NewAPIKeyService(repo, studioJourneyUsers{user: k.User}, studioJourneyGroups{g: k.Group}, nil, nil, nil, h.cfg)
	h.cfg.RunMode = config.RunModeStandard
	h.billingCacheService = service.NewBillingCacheService(nil, studioJourneyUsers{user: k.User}, nil, nil, nil, nil, h.cfg, nil)
	t.Cleanup(h.billingCacheService.Stop)
	router := gin.New()
	user := k.UserID
	root := router.Group("/api/v1/video-studio", func(c *gin.Context) {
		if repo.policy != nil {
			c.Set(mediaStudioPolicyContext, repo.policy)
		}
		if user == 0 {
			c.AbortWithStatus(401)
			return
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user, Concurrency: 5})
	})
	bind := h.VideoStudioBind(middleware.OwnedSessionKeyAuth(h.apiKeyService, nil, h.cfg, VideoStudioKeyID))
	root.GET("/models", h.VideoStudioModels)
	root.GET("/jobs", h.VideoStudioList)
	root.POST("/jobs", middleware.RequestBodyLimit(VideoStudioMuseBodyLimit, httputil.NewBodyMemoryBudget(512<<20)), h.PrepareVideoStudioSubmit, bind, h.VideoStudioSubmit)
	root.GET("/jobs/:id", h.PrepareVideoStudioRead, bind, h.VideoStudioGet)
	root.GET("/jobs/:id/poster", h.PrepareVideoStudioRead, bind, h.VideoStudioPoster)
	root.GET("/jobs/:id/content", h.PrepareVideoStudioRead, bind, h.VideoStudioContent)
	run := func(method, path string, body []byte) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/video-studio/"+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key-ID", "99999")
		router.ServeHTTP(w, req)
		return w
	}
	return k, repo, &user, run
}

func TestVideoStudioSavedPriceInvalidatesPreviouslyIssuedQuoteBeforeReservation(t *testing.T) {
	model := service.GoodPutH3Model
	h, _, ledger, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, model)
	k, jobs, _, run := studioJourney(t, h, model)
	upstream.call = func(*http.Request, int64) (*http.Response, error) {
		t.Fatal("stale quote reached upstream")
		return nil, nil
	}
	quote := func() string {
		w := run("GET", "models", nil)
		require.Equal(t, 200, w.Code)
		var result struct {
			Data struct{ Items []service.VideoStudioModel }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Len(t, result.Data.Items, 1)
		require.Len(t, result.Data.Items[0].QuoteID, 64)
		return result.Data.Items[0].QuoteID
	}
	old, balance := quote(), k.User.Balance
	updated := 0.205
	k.Group.ModelPricing[0].PerRequestPrice = &updated
	require.NotEqual(t, old, quote())
	b, err := json.Marshal(studioSubmission{ID: uuid.NewString(), Model: model, Quote: old, Prompt: "pan", Seconds: 5})
	require.NoError(t, err)
	w := run("POST", "jobs", b)
	require.Equal(t, 409, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "重新确认")
	require.Empty(t, jobs.rows)
	require.Equal(t, service.DurableVideoJob{}, ledger.goodPut.job)
	require.Empty(t, ledger.usage)
	require.Equal(t, balance, k.User.Balance)
	jobs.directoryErr = errors.New("live grants unavailable")
	w = run("GET", "models", nil)
	require.Equal(t, 503, w.Code)
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.NotContains(t, w.Body.String(), "quote_id")
}

func TestVideoStudioHTTPBodyLimitIsolatesMuseFromOtherModels(t *testing.T) {
	bigMP4 := makeStudioVideoDataURL("video/mp4", "mp42", 19<<20)

	// Non-Muse > 24 MiB on the 60 MiB studio route must fail closed with HTTP 413.
	h3Handler, _, _, h3Upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, service.GoodPutH3Model)
	h3Upstream.call = func(*http.Request, int64) (*http.Response, error) {
		t.Fatal("oversize non-Muse request must never reach upstream")
		return nil, nil
	}
	h3Key, _, _, h3Run := studioJourney(t, h3Handler, service.GoodPutH3Model)
	h3Balance := h3Key.User.Balance
	over24NonMuse, err := json.Marshal(studioSubmission{
		ID: uuid.NewString(), Model: service.GoodPutH3Model, Quote: strings.Repeat("a", 64),
		Prompt: "pan", Seconds: 5, Size: "1344x768", References: studioReferences{bigMP4},
	})
	require.NoError(t, err)
	require.Greater(t, len(over24NonMuse), VideoStudioBodyLimit)
	w413 := h3Run("POST", "jobs", over24NonMuse)
	require.Equal(t, http.StatusRequestEntityTooLarge, w413.Code, w413.Body.String())
	require.Equal(t, h3Balance, h3Key.User.Balance)

	// Muse > 24 MiB (<= 60 MiB) passes RequestBodyLimit, memory budget reservation,
	// and JSON decode, reaching downstream quote validation instead of returning 413/400/429.
	museHandler, _, _, museUpstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, service.MuseVideoModel)
	museUpstream.call = func(*http.Request, int64) (*http.Response, error) {
		t.Fatal("stale quote request must stop before upstream")
		return nil, nil
	}
	_, _, _, museRun := studioJourney(t, museHandler, service.MuseVideoModel)
	over24Muse, err := json.Marshal(studioSubmission{
		ID: uuid.NewString(), Model: service.MuseVideoModel, Quote: strings.Repeat("a", 64),
		Prompt: "continue shot", Seconds: 15, Size: "16:9", VideoMode: "extend",
		References: studioReferences{bigMP4},
	})
	require.NoError(t, err)
	require.Greater(t, len(over24Muse), VideoStudioBodyLimit)
	require.LessOrEqual(t, len(over24Muse), VideoStudioMuseBodyLimit)
	wMuse := museRun("POST", "jobs", over24Muse)
	require.Equal(t, http.StatusConflict, wMuse.Code, wMuse.Body.String())
}

func TestVideoStudioH3SessionJourney(t *testing.T) {
	model := service.GoodPutH3Model
	h, slots, _, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, model)
	k, repo, user, run := studioJourney(t, h, model)
	posts := 0
	polls := 0
	reads := 0
	state := "in_progress"
	catalogPrice := "0.09"
	unknown := false
	mp4 := "\x00\x00\x00\x18ftypisom" + strings.Repeat("x", 24)
	upstream.call = func(req *http.Request, _ int64) (*http.Response, error) {
		res := func(b string) *http.Response {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(b)), ContentLength: int64(len(b))}
		}
		switch req.URL.Path {
		case "/api/v1/public/models":
			return res(goodPutVideoTestCatalog(model, catalogPrice)), nil
		case "/v1/videos":
			posts++
			if unknown {
				return nil, errors.New("simulated timeout after dispatch")
			}
			return res(`{"id":"video_studio","status":"queued"}`), nil
		case "/v1/videos/video_studio":
			polls++
			return res(`{"id":"video_studio","status":"` + state + `","usage":{"duration_seconds":5}}`), nil
		case "/v1/videos/video_studio/content":
			reads++
			s := res(mp4)
			s.Header.Set("Content-Type", "video/mp4")
			return s, nil
		default:
			t.Fatalf("unexpected fixture call: %s", req.URL.Path)
			return nil, nil
		}
	}
	w := run("GET", "models", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	var catalog struct {
		Data struct {
			Items []service.VideoStudioModel `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catalog))
	require.Len(t, catalog.Data.Items, 1, w.Body.String())
	m := catalog.Data.Items[0]
	require.Equal(t, 0.75, m.Quotes[5])
	require.Equal(t, "USD", m.Currency)
	require.Zero(t, posts)
	q := studioSubmission{ID: uuid.NewString(), Model: model, Quote: m.QuoteID, Prompt: "orbit", Seconds: 5, First: testStudioPNG, Last: testStudioPNG}
	submit := func() *httptest.ResponseRecorder {
		b, err := json.Marshal(q)
		require.NoError(t, err)
		return run("POST", "jobs", b)
	}
	w = submit()
	require.Equal(t, 202, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), q.ID)
	require.NotContains(t, w.Body.String(), "gpv_")
	require.Equal(t, 1, posts)
	require.Equal(t, 200, submit().Code)
	require.Equal(t, 1, posts)
	q.Prompt = "different"
	require.Equal(t, 409, submit().Code)
	require.Equal(t, 1, posts)
	q.Prompt = "orbit"
	// A manual delist must stop a fresh request using a previously issued
	// quote, but must not stop receipt replay, reconciliation or download.
	repo.policy = service.NewSettingService(&mediaHandlerSettingRepoStub{values: map[string]string{
		"media_studio_model_policy": `{"video":{"` + model + `":{"plaza_status":"delisted","official_prices":{}}}}`,
	}}, h.cfg)
	originalID := q.ID
	q.ID = uuid.NewString()
	require.Equal(t, 403, submit().Code)
	q.ID = originalID
	require.Equal(t, 200, submit().Code)
	require.Equal(t, 1, posts)
	require.Equal(t, 200, run("GET", "jobs", nil).Code)
	require.Zero(t, polls)
	require.Zero(t, reads)
	state = "completed"
	w = run("GET", "jobs/"+q.ID, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "completed")
	require.Equal(t, 1, polls)
	k.User.Balance = 0
	h.cfg.Gateway.VideoStudioEnabled = false
	require.Equal(t, 200, submit().Code, "a duplicate is a receipt read, even when new jobs are disabled and the wallet is empty")
	w = run("GET", "jobs/"+q.ID+"/content", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, mp4, w.Body.String())
	repo.policy = nil
	require.Equal(t, 1, reads)
	*user++
	require.Equal(t, 404, run("GET", "jobs/"+q.ID+"/content", nil).Code)
	*user--
	k.User.AllowedGroups = nil
	require.Equal(t, 404, run("GET", "jobs/"+q.ID+"/content", nil).Code)
	k.User.AllowedGroups = []int64{k.Group.ID}
	require.Equal(t, 1, reads)
	q.ID = uuid.NewString()
	require.Equal(t, 403, submit().Code)
	h.cfg.Gateway.VideoStudioEnabled = true
	k.User.Balance = 7
	q.Quote = strings.Repeat("0", 64)
	require.Equal(t, 409, submit().Code)
	require.Equal(t, 1, posts)
	q.Quote = m.QuoteID
	catalogPrice = "0.50"
	w = submit()
	require.Equal(t, 503, w.Code, w.Body.String())
	require.Equal(t, "failed", repo.rows[q.ID].Status)
	require.Equal(t, 1, posts)
	catalogPrice = "0.09"
	q.ID = uuid.NewString()
	unknown = true
	w = submit()
	require.Equal(t, 202, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "uncertain")
	require.Equal(t, 200, submit().Code)
	require.Equal(t, 2, posts)
	unknown = false
	q.ID = uuid.NewString()
	repo.failSave = true
	w = submit()
	require.Equal(t, 503, w.Code)
	repo.failSave = false
	require.Equal(t, 200, submit().Code)
	require.Equal(t, 3, posts)
	*user = 0
	require.Equal(t, 401, run("GET", "jobs/"+q.ID+"/content", nil).Code)
	slots.assertReleased(t)
}

type studioJourneyBilling struct {
	service.UsageBillingRepository
	bindings *grokMediaSlotBindings
}

func (r studioJourneyBilling) Apply(_ context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.bindings.museCharges = append(r.bindings.museCharges, cmd)
	return &service.UsageBillingApplyResult{Applied: true}, nil
}

func TestVideoStudioMuseSessionObservesOnlyOnDemand(t *testing.T) {
	const model = service.MuseVideoModel
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, model)
	key, repo, user, run := studioJourney(t, h, model)
	price := 0.15
	key.Group.VideoPrice720P = &price
	key.Group.ModelPricing = nil
	const nativeID = "task_0123456789abcdef0123"
	const filename = "0123456789abcdef0123456789abcdef.mp4"
	mp4 := "\x00\x00\x00\x18ftypisom" + strings.Repeat("x", 24)
	var imageBytes bytes.Buffer
	require.NoError(t, png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	second := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBytes.Bytes())
	posts, polls, reads := 0, 0, 0
	upstream.call = func(req *http.Request, accountID int64) (*http.Response, error) {
		require.Equal(t, int64(1), accountID)
		var body string
		switch req.URL.Path {
		case "/v1/videos":
			require.Equal(t, "POST", req.Method)
			posts++
			var payload map[string]any
			require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
			require.Equal(t, []any{testStudioPNG, second}, payload["images"])
			require.NotContains(t, payload, "media")
			require.NotContains(t, payload, "first_frame")
			require.NotContains(t, payload, "last_frame")
			require.Equal(t, float64(6), payload["duration"])
			body = `{"id":"` + nativeID + `","status":"completed"}`
		case "/v1/videos/" + nativeID:
			polls++
			body = `{"id":"` + nativeID + `","status":"completed","result":{"filename":"` + filename + `","bytes":36}}`
		case "/v1/media/" + filename:
			require.Empty(t, req.Header.Get("Authorization"))
			reads++
			body = mp4
		default:
			t.Fatalf("unexpected URL %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	}
	getModel := func() string {
		var cat struct {
			Data struct{ Items []service.VideoStudioModel }
		}
		w := run("GET", "models", nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cat))
		require.Len(t, cat.Data.Items, 1, w.Body.String())
		m := cat.Data.Items[0]
		require.Equal(t, model, m.ID)
		require.Equal(t, "USD", m.Currency)
		require.InDelta(t, 0.9, m.Quotes[6], 0.000001)
		return m.QuoteID
	}
	id := uuid.NewString()
	body, err := json.Marshal(studioSubmission{ID: id, Model: model, Quote: getModel(), Prompt: "slow pan", Seconds: 6, References: []string{testStudioPNG, second}})
	require.NoError(t, err)
	w := run("POST", "jobs", body)
	require.Equal(t, 202, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"status":"queued"`)
	require.Equal(t, 200, run("POST", "jobs", body).Code)
	for range 3 {
		w = run("GET", "jobs", nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), nativeID)
	}
	require.Equal(t, 1, posts)
	require.Zero(t, polls)
	require.Zero(t, reads)
	require.Empty(t, bindings.museCharges)
	for range 3 {
		w = run("GET", "jobs/"+id, nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"status":"completed"`)
		require.NotContains(t, w.Body.String(), filename)
	}
	require.Zero(t, reads)
	require.Empty(t, bindings.billed)
	require.Empty(t, bindings.museCharges, "wallet does not enter the API-key billing path")
	require.Equal(t, 1, bindings.museLedger.captures)
	require.Zero(t, bindings.museLedger.job.APIKeyID)
	require.Equal(t, key.UserID, bindings.museLedger.job.UserID)
	require.Equal(t, key.Group.ID, bindings.museLedger.job.GroupID)
	require.InDelta(t, .9, bindings.museLedger.job.HoldAmount, 1e-8)
	require.Zero(t, repo.bearerReads)
	key.User.Balance = 0
	for range 2 {
		w = run("GET", "jobs/"+id+"/content", nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, mp4, w.Body.String())
	}
	key.Group.IsExclusive = false
	require.Equal(t, 404, run("GET", "jobs/"+id+"/content", nil).Code)
	key.Group.IsExclusive = true
	*user++
	require.Equal(t, 404, run("GET", "jobs/"+id+"/content", nil).Code)
	require.Equal(t, 1, posts)
	require.Equal(t, 2, reads)
	require.Equal(t, 1, bindings.museLedger.captures)
	require.Zero(t, repo.bearerReads)
	slots.assertReleased(t)
}

// The HTTP journey never relies on a real credential. Monetary effects and racing
// settlement are covered separately against PostgreSQL, not by this transport fixture.
type journeyMuseLedger struct {
	goodPutVideoTestJobs
	captures int
}

func (r *journeyMuseLedger) AttachVideoReceipt(ctx context.Context, id, p, n string) error {
	if err := r.goodPutVideoTestJobs.AttachVideoReceipt(ctx, id, p, n); err != nil {
		return err
	}
	r.job.State = "pending"
	return nil
}
func (r *journeyMuseLedger) FinishVideoJob(_ context.Context, id, state string) (bool, error) {
	if id != r.job.ID || r.job.State != "pending" {
		return false, nil
	}
	r.job.State = state
	if state == "completed" {
		r.captures++
	}
	return true, nil
}
func (r studioJourneyBilling) MuseStudioVideoJobs() service.DurableVideoJobRepository {
	return r.bindings.museLedger
}
