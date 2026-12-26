package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func heygenTestDispatcher(t *testing.T, h http.HandlerFunc) *DigitalHumanDispatcher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "heygen-test-key" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected HeyGen authentication")
			w.WriteHeader(401)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c := config.DefaultDigitalHumanConfig()
	c.Enabled, c.HeyGenEnabled = true, true
	c.HeyGenBaseURL, c.HeyGenAPIKey, c.HeyGenPollIntervalMillis = srv.URL, "heygen-test-key", 1
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	return d
}

func heygenRequest() DigitalHumanRequest {
	return DigitalHumanRequest{Tier: DigitalHumanTierD1, InputKind: DigitalHumanInputPortraitImage, VideoURL: "https://media.example/head.jpg", AudioURL: "https://media.example/audio.wav", RequestID: "test_123", AudioSeconds: 180}
}

func TestHeyGenRouting(t *testing.T) {
	d := heygenTestDispatcher(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	c := d.Config()
	require.NoError(t, d.ReloadConfig(c))
	c.D1Providers[0] = "vidu"
	d.Config().D1Providers[0] = "modal"
	d.Snapshot().D1Providers[0] = "runninghub"
	require.Equal(t, []string{"heygen"}, d.Config().D1Providers)
	require.Equal(t, DigitalHumanHeyGenAvatar6, dhEngineForTier(DigitalHumanTierD1))
	for name, p := range d.providers {
		require.Equal(t, name == "heygen", p.SupportsEngine(DigitalHumanHeyGenAvatar6), name)
	}
	require.Equal(t, 17*time.Minute, dhProviderMinRequiredWindow(c, "heygen"))
	require.Equal(t, 900, dhChainSerialTimeoutSeconds(c, []string{"heygen"}))
	m := studioModel(DigitalHumanModelAria)
	require.True(t, m.SupportsPortraitImage && m.SupportsPlateVideo && isVideoStudioCatalogueModel(m.ID))
	require.Equal(t, []string{"video", "image", "audio"}, m.ReferenceKinds)
	require.Equal(t, 1, m.MaxReferenceVideos)
	require.Equal(t, []string{"1080p"}, m.Sizes)
	require.Equal(t, 0.68, DigitalHumanDefaultRateForTier(m.ID, VideoBillingResolution1080P))
	for _, bad := range []func(*DigitalHumanRequest){
		func(r *DigitalHumanRequest) { r.CropMode = "avatar_square" }, func(r *DigitalHumanRequest) { r.TargetSize = "2k" }, func(r *DigitalHumanRequest) { r.TargetSize = "720p" }, func(r *DigitalHumanRequest) { r.VideoURL = "http://invalid.example" }, func(r *DigitalHumanRequest) { r.InputKind = "other" }, func(r *DigitalHumanRequest) { r.AudioURL = "" }, func(r *DigitalHumanRequest) { r.ProviderOverride = "vidu" }, func(r *DigitalHumanRequest) { r.Engine = DigitalHumanViduS3 },
	} {
		r := heygenRequest()
		bad(&r)
		_, err := d.Dispatch(t.Context(), r)
		require.Error(t, err)
	}
	_, _, err := NormalizeDigitalHumanFraming(m.ID, "2k", "")
	require.Error(t, err)
	_, _, err = NormalizeDigitalHumanFraming(m.ID, "1080p", "avatar_square")
	require.Error(t, err)
}

func TestHeyGenAcceptsStylizedPlateAndMapsRealisticHuman422(t *testing.T) {
	parsed, err := ParseDigitalHumanVideoRequest(t.Context(), []byte(`{"model":"dh-aria","seconds":180,"video_url":"https://media.example/anime-plate.mp4","audio_url":"https://media.example/in.wav"}`))
	require.NoError(t, err)
	require.Equal(t, DigitalHumanModelAria, parsed.Model)
	require.Equal(t, DigitalHumanInputPlateVideo, parsed.InputKind)
	require.Equal(t, "https://media.example/anime-plate.mp4", parsed.VisualSource)

	r := heygenRequest()
	r.InputKind, r.VideoURL = DigitalHumanInputPlateVideo, "https://media.example/anime-plate.mp4"
	c := config.DefaultDigitalHumanConfig()
	_, err = r.prepare(c)
	require.NoError(t, err)
	payload, err := buildHeyGenAvatarPayload(&c, r)
	require.NoError(t, err)
	require.Nil(t, payload["reference_images"])
	require.Equal(t, []map[string]any{{"type": "url", "url": "https://media.example/anime-plate.mp4"}}, payload["reference_videos"])

	d := heygenTestDispatcher(t, func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
		require.Nil(t, body["reference_images"])
		require.Equal(t, []any{map[string]any{"type": "url", "url": r.VideoURL}}, body["reference_videos"])
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"error":{"code":"realistic_human_reference_not_allowed","message":"real human video is not allowed"}}`)
	})
	_, err = d.Dispatch(t.Context(), r)
	var de *DigitalHumanError
	require.ErrorAs(t, err, &de)
	require.Equal(t, "REALISTIC_HUMAN_VIDEO_NOT_ALLOWED", de.Code)
	require.Equal(t, "REALISTIC_HUMAN_VIDEO_NOT_ALLOWED", de.UpstreamCode)
	require.True(t, de.RefundEligible)
	require.Equal(t, "user_input", de.Category)
	msg := digitalHumanFailureMessage(de.Code)
	require.Contains(t, msg, "动画")
	require.Contains(t, msg, "不支持真人视频")
	require.NotRegexp(t, `(?i)heygen`, msg)
}

func TestHeyGenSubmitAndPoll(t *testing.T) {
	for _, tc := range []struct {
		status  int
		receipt string
		fast    bool
	}{
		{202, `{"data":{"video_id":"abc"},"error":null}`, false},
		{201, `{"data":{"id":"abc"}}`, true},
		{200, `{"video_id":"abc"}`, false},
		{422, `{"data":{"video_id":"abc"},"error":{"code":"bad_request"}}`, false},
		{429, `{"id":"abc","error":{"code":"rate_limit"}}`, true},
		{503, `{"data":{"video_id":"abc"},"id":"abc"}`, false},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			var posts, gets, receipts atomic.Int32
			payload := make(chan map[string]any, 1)
			d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/v3/models/avatars" {
					if posts.Add(1) != 1 {
						t.Error("replayed")
						return
					}
					var body map[string]any
					if json.NewDecoder(r.Body).Decode(&body) != nil {
						t.Error("invalid json")
					}
					payload <- body
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.receipt)
					return
				}
				if r.Method != "GET" || r.URL.Path != "/v3/models/videos/abc" || receipts.Load() != 1 {
					t.Error("unexpected poll or missing durable receipt")
				}
				switch gets.Add(1) {
				case 1:
					w.WriteHeader(502)
				case 2:
					_, _ = io.WriteString(w, `{"status":"processing"}`)
				case 3:
					_, _ = io.WriteString(w, `{"status":"success","id":"different","video_url":"https://wrong.example/film"}`)
				default:
					_, _ = io.WriteString(w, `{"data":{"video_id":"abc","status":"COMPLETED","video_url":"https://media.example/out.mp4","duration":12.5}}`)
				}
			})
			r := heygenRequest()
			if tc.fast {
				r.Prompt = "  " + strings.Repeat("跳", 1201) + "  "
				c := d.Config()
				c.HeyGenServiceTier = "fast"
				c.HeyGenMotionExpressiveness = "less"
				require.NoError(t, d.ReloadConfig(c))
			}
			r.onSubmission = func(p, id, key string) error {
				require.Equal(t, "heygen", p)
				require.Equal(t, "abc", id)
				require.Empty(t, key)
				receipts.Add(1)
				return nil
			}
			res, err := d.Dispatch(t.Context(), r)
			require.NoError(t, err)
			want := map[string]any{"model": "heygen-avatar-6-turbo", "resolution": "1080p", "audio": map[string]any{"type": "url", "url": r.AudioURL}, "reference_images": []any{map[string]any{"type": "url", "url": r.VideoURL}}}
			cost := 0.625
			if tc.fast {
				want["service_tier"] = "fast"
				want["motion_expressiveness"] = "less"
				want["motion_prompt"] = strings.Repeat("跳", 1200)
				cost *= 2
			}
			require.Equal(t, want, <-payload)
			require.Equal(t, "abc", res.ExternalJobID)
			require.Equal(t, "https://media.example/out.mp4", res.OutputURL)
			require.Equal(t, 12.5, res.DurationSec)
			require.Equal(t, 12.5, res.BilledSec)
			require.Equal(t, cost, res.EstimatedCostUSD)
			require.EqualValues(t, 1, posts.Load())
			require.EqualValues(t, 4, gets.Load())
		})
	}
}

func TestHeyGenSubmissionSafety(t *testing.T) {
	for i, tc := range []struct {
		status     int
		body, code string
		refund     bool
		hint       string
		cooldown   time.Duration
	}{
		{429, "busy", "QUOTA_EXCEEDED", true, "14", 14 * time.Second},
		{503, "gateway", "503", true, "", time.Minute},
		{401, "unauthorized", "UNAUTHORIZED", true, "", 0},
		{402, "payment", "CREDIT_INSUFFICIENT", true, "", time.Minute},
		{403, "denied", "FORBIDDEN", true, "", 0},
		{429, `{"error":{"code":"rate_limit"}}`, "QUOTA_EXCEEDED", true, "9999", 10 * time.Minute},
		{429, `{}`, "QUOTA_EXCEEDED", true, "0", time.Second},
		{400, `{"error":{"code":"concurrency_limit"}}`, "QUOTA_EXCEEDED", true, "", time.Minute},
		{400, `{"error":{"code":"insufficient_balance"}}`, "CREDIT_INSUFFICIENT", true, "", time.Minute},
		{422, `{"error":{"code":"concurrency_limit"}}`, "BAD_REQUEST", true, "", 0},
		{422, `{"error":{"code":"insufficient_balance"}}`, "BAD_REQUEST", true, "", 0},
		{422, `{"detail":[{"msg":"private"}]}`, "BAD_REQUEST", true, "", 0},
		{422, "unprocessable entity", "BAD_REQUEST", true, "", 0},
		{422, "", "BAD_REQUEST", true, "", 0},
		{422, `{"video_id":"bad/secret"}`, "INVALID_RESPONSE", false, "", 0},
		{400, `{"error":{"code":"safety_policy","message":"private"}}`, "AUDIT_REJECTED", true, "", 0},
		{422, `{"code":"invalid_parameter"}`, "BAD_REQUEST", true, "", 0},
		{502, `{"code":"bad_request"}`, "SUBMIT_FAILED", false, "", 0},
		{200, `{"error":{"code":"quota"}}`, "INVALID_RESPONSE", false, "", 0},
		{429, `{"id":"bad/secret"}`, "INVALID_RESPONSE", false, "", 0},
		{401, `{"data":{"id":"a","video_id":"b"}}`, "INVALID_RESPONSE", false, "", 0},
		{503, `{"data":{"id":"a"},"video_id":"b"}`, "INVALID_RESPONSE", false, "", 0},
		{403, `{"id":"heygen-test-key"}`, "INVALID_RESPONSE", false, "", 0},
		{429, `{"data":{"video_id":"accepted","video_id":""}}`, "INVALID_RESPONSE", false, "", 0},
		{429, "gateway video_id incomplete", "INVALID_RESPONSE", false, "", 0},
		{503, `{"video_id":`, "INVALID_RESPONSE", false, "", 0},
		{503, strings.Repeat("x", 1<<20+1), "INVALID_RESPONSE", false, "", 0},
		{202, `{"data":{"video_id":"accepted"}}`, "SUBMISSION_PERSIST_FAILED", false, "", 0},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			var calls atomic.Int32
			d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 || r.Method != "POST" {
					t.Error("unexpected poll/retry")
				}
				if tc.hint != "" {
					w.Header().Set("Retry-After", tc.hint)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			req := heygenRequest()
			req.onSubmission = func(_, id, _ string) error { require.Equal(t, "accepted", id); return errors.New("private") }
			_, err := d.Dispatch(t.Context(), req)
			var e *DigitalHumanError
			require.ErrorAs(t, err, &e)
			require.Equal(t, tc.code, e.Code)
			require.Equal(t, tc.refund, e.RefundEligible)
			require.Equal(t, !tc.refund, e.UncertainPaidSubmission)
			if tc.refund {
				require.Equal(t, "submit", e.Stage)
				if tc.status == 422 {
					require.Equal(t, "BAD_REQUEST", e.UpstreamCode)
				}
			}
			require.Equal(t, tc.cooldown, e.CooldownHint)
			require.EqualValues(t, 1, calls.Load())
			require.NotContains(t, err.Error(), "private")
			require.NotContains(t, err.Error(), "heygen-test-key")
		})
	}
}

func TestHeyGenReadAndTerminalStates(t *testing.T) {
	for _, tc := range []struct {
		reply, code string
		refund      bool
	}{
		{`{"status":"completed","video_url":"http://insecure.example"}`, "INVALID_OUTPUT", false},
		{`{"data":{"status":"success"}}`, "INVALID_OUTPUT", false},
		{`{"status":"failed","failure_code":"moderation_rejected"}`, "AUDIT_REJECTED", true},
		{`{"status":"cancelled","failure_message":"private"}`, "HEYGEN_FAILED", true},
		{`{"status":"canceled","failure_code":"quota_exceeded"}`, "QUOTA_EXCEEDED", true},
		{`{"status":"failed","failure_code":"insufficient_credit"}`, "CREDIT_INSUFFICIENT", true},
		{`{"status":"failed","failure_code":"invalid_audio"}`, "BAD_REQUEST", true},
		{`{"id":"wrong","data":{"id":"task","status":"failed"}}`, "POLL_TIMEOUT", false},
		{`{"status":"failed","video_url":"https://media.example/a"}`, "POLL_TIMEOUT", false},
		{`{"status":"completed","data":{"status":"failed"}}`, "POLL_TIMEOUT", false},
		{`{"video_url":"https://media.example/film","data":{"status":"failed"}}`, "POLL_TIMEOUT", false},
		{`{"status":"unexpected"}`, "POLL_TIMEOUT", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v3/models/videos/task" {
					t.Error("unexpected query")
				}
				_, _ = io.WriteString(w, tc.reply)
			})
			_, err := d.QueryHeyGenTask(t.Context(), "../unsafe")
			require.Error(t, err)
			a, ok := d.providers["heygen"].(*dhAdapter)
			require.True(t, ok)
			a.transientBudget = 5 * time.Millisecond
			_, err = a.pollHeyGen(t.Context(), "task", 10)
			var e *DigitalHumanError
			require.ErrorAs(t, err, &e)
			require.Equal(t, tc.code, e.Code)
			require.Equal(t, "task", e.ExternalJobID)
			require.Equal(t, tc.refund, e.RefundEligible)
			require.NotContains(t, err.Error(), "private")
		})
	}
}

func TestHeyGenAccountAndEstimate(t *testing.T) {
	for _, tc := range []struct {
		data  string
		want  HeyGenAccountStatus
		alert bool
	}{
		{`"billing_type":"wallet","wallet":{"currency":"USD","remaining_balance":3.5,"auto_reload":{"enabled":true}}`, HeyGenAccountStatus{BillingType: "wallet", Currency: "USD", RemainingBalanceUSD: 3.5, AutoReloadEnabled: true}, true},
		{`"billing_type":"subscription","subscription":{"credits":{"premium_credits":{"remaining":5},"add_on_credits":{"remaining":12.5}}}`, HeyGenAccountStatus{BillingType: "subscription", SubscriptionCredits: 17.5}, false},
		{`"billing_type":"usage_based","usage_based":{"spending_current_usd":16,"spending_cap_usd":20}`, HeyGenAccountStatus{BillingType: "usage_based", Currency: "USD", RemainingBalanceUSD: 4}, true},
		{`"billing_type":"usage_based","usage_based":{"spending_current_usd":25,"spending_cap_usd":20}`, HeyGenAccountStatus{BillingType: "usage_based", Currency: "USD"}, true},
		{`"billing_type":"usage_based","usage_based":{"spending_current_usd":10,"spending_cap_usd":0}`, HeyGenAccountStatus{BillingType: "usage_based"}, false},
	} {
		t.Run(tc.want.BillingType, func(t *testing.T) {
			var probes atomic.Int32
			d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v3/users/me" {
					t.Error("unexpected request")
				}
				probes.Add(1)
				_, _ = fmt.Fprintf(w, `{"data":{"username":"private","email":"private","first_name":"private","last_name":"private",%s}}`, tc.data)
			})
			st, err := d.ProbeHeyGenAccount(t.Context())
			require.NoError(t, err)
			require.Equal(t, tc.want, *st)
			b, err := json.Marshal(st)
			require.NoError(t, err)
			require.NotContains(t, string(b), "private")
			gw, _, alerts := viduTestGateway(t, d)
			now := time.Now()
			gw.dhNow = func() time.Time { return now }
			gw.dhLastCoinCheckAt = now
			gw.dhLastViduCreditCheckAt = now
			summary := gw.ReconcileDigitalHumanJobsOnce(t.Context())
			require.True(t, summary.HeyGenBalanceChecked)
			require.Equal(t, tc.want.RemainingBalanceUSD, summary.HeyGenBalanceUSD)
			require.Equal(t, tc.alert, strings.Contains(strings.Join(alerts.messages, " "), "HeyGen 算力余额预警"))
			now = now.Add(29 * time.Minute)
			require.False(t, gw.ReconcileDigitalHumanJobsOnce(t.Context()).HeyGenBalanceChecked)
			now = now.Add(time.Minute)
			require.True(t, gw.ReconcileDigitalHumanJobsOnce(t.Context()).HeyGenBalanceChecked)
			require.EqualValues(t, 3, probes.Load())
		})
	}
	for _, tc := range []struct {
		status int
		reply  string
		want   HeyGenPricingEstimate
	}{
		{200, `{"data":{"estimated_cost":0.123,"cost_unit":"usd"}}`, HeyGenPricingEstimate{EstimatedCost: 0.123, CostUnit: "usd"}},
		{200, `{"estimated_cost":3,"cost_unit":"api_credit"}`, HeyGenPricingEstimate{EstimatedCost: 3, CostUnit: "api_credit"}},
		{422, `{"error":{"code":"not_estimable"}}`, HeyGenPricingEstimate{NotEstimable: true}},
	} {
		d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				Type            string         `json:"type"`
				DurationSeconds int            `json:"duration_seconds"`
				Body            map[string]any `json:"body"`
			}
			if r.Method != "POST" || r.URL.Path != "/v3/pricing/estimate" || json.NewDecoder(r.Body).Decode(&input) != nil || input.Type != "POST /v3/models/avatars" || input.DurationSeconds != 180 || input.Body["reference_images"] == nil || input.Body["resolution"] != "1080p" {
				t.Error("unexpected estimate request")
			}
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.reply)
		})
		est, err := d.EstimateHeyGenTask(t.Context(), heygenRequest())
		require.NoError(t, err)
		require.Equal(t, tc.want, *est)
	}
}

func TestHeyGenReconcile(t *testing.T) {
	d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("reconciler replayed a task")
		}
		switch r.URL.Path {
		case "/v3/models/videos/ok":
			_, _ = io.WriteString(w, `{"status":"success","video_url":"https://media.example/out.mp4","duration":179.5}`)
		case "/v3/models/videos/bad":
			_, _ = io.WriteString(w, `{"status":"failed","failure_code":"moderation_rejected"}`)
		case "/v3/models/videos/run":
			_, _ = io.WriteString(w, `{"status":"pending"}`)
		case "/v3/models/videos/other":
			_, _ = io.WriteString(w, `{"data":{"video_id":"wrong","status":"failed"}}`)
		case "/v3/models/videos/missing":
			_, _ = io.WriteString(w, `{"status":"completed"}`)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	})
	gw, repo, _ := viduTestGateway(t, d)
	now := time.Now()
	gw.dhHeyGenBalanceCheckedAt = now
	for i, id := range []string{"ok", "bad", "run", "other", "missing"} {
		repo.jobs[id] = &DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: id, NativeID: id, PublicID: fmt.Sprintf("dhv_%032d", i+1), UserID: 42, Model: DigitalHumanModelAria, State: "review", Seconds: 180, CreatedAt: now.Add(-time.Hour)}, Provider: "heygen", Size: "1080p", Tier: DigitalHumanTierD1}
	}
	s := gw.ReconcileDigitalHumanJobsOnce(t.Context())
	require.Equal(t, 5, s.ReviewScanned)
	require.Equal(t, 1, s.Recovered)
	require.Equal(t, 1, s.Refunded)
	require.Equal(t, 1, s.StillRunning)
	require.Equal(t, "completed", repo.jobs["ok"].State)
	require.Equal(t, 179.5, repo.jobs["ok"].BilledSec)
	require.InDelta(t, 8.975, repo.jobs["ok"].EstimatedCostUSD, 1e-6)
	require.Equal(t, "AUDIT_REJECTED", repo.jobs["bad"].FailureCode)
	for _, id := range []string{"run", "other", "missing"} {
		require.Equal(t, "review", repo.jobs[id].State)
	}
}

func TestHeyGenLongSingleJob(t *testing.T) {
	var posts atomic.Int32
	d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			w.WriteHeader(202)
			_, _ = io.WriteString(w, `{"data":{"video_id":"native"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":"completed","video_url":"https://media.example/video.mp4"}`)
	})
	heygenStubMaster(t)
	gw, repo, _ := viduTestGateway(t, d)
	g := &Group{ID: 88, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{DigitalHumanModelAria}}}
	key := &APIKey{ID: VideoStudioWalletSlot, UserID: 42, GroupID: &g.ID, Group: g}
	req, err := ParseDigitalHumanVideoRequest(t.Context(), []byte(`{"model":"dh-aria","seconds":180,"image_url":"https://media.example/head.jpg","audio_url":"https://media.example/in.wav"}`))
	require.NoError(t, err)
	require.Equal(t, DigitalHumanInputPortraitImage, req.InputKind)
	require.Equal(t, "1080p", req.Size)
	gw.cfg.DigitalHuman.HeyGenEnabled = false
	require.False(t, gw.CanSubmitDigitalHumanVideo(g, req.Model))
	gw.cfg.DigitalHuman.HeyGenEnabled = true
	gw.cfg.DigitalHuman.HeyGenAPIKey = "  "
	require.False(t, gw.CanSubmitDigitalHumanVideo(g, req.Model))
	gw.cfg.DigitalHuman.HeyGenAPIKey = d.Config().HeyGenAPIKey
	job, err := gw.SubmitDigitalHumanVideoJob(t.Context(), key, req)
	require.NoError(t, err)
	select {
	case outcome := <-repo.doneCh:
		require.Equal(t, "completed:"+job.ID, outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("job timeout")
	}
	require.EqualValues(t, 1, posts.Load())
	require.Empty(t, repo.segments)
	stored := repo.jobs[job.ID]
	require.False(t, stored.IsSegmented)
	require.NotEmpty(t, stored.MediaObjectKey)
	require.Equal(t, "native", stored.NativeID)
	require.Equal(t, 180.0, stored.BilledSec)
	require.Equal(t, 9.0, stored.EstimatedCostUSD)
	require.InDelta(t, 122.4, stored.HoldAmount, 1e-6)
	require.InDelta(t, 122.4, stored.ReferenceAmount, 1e-6)
	estimate := EstimateDigitalHumanDuration(MediaActivityDigitalHumanDispatch{Model: req.Model, State: "pending", Seconds: req.Seconds, ActiveProvider: "heygen"}, time.Now())
	require.Contains(t, estimate.EstimateBasis, "HeyGen Avatar 6")
	require.NotContains(t, estimate.EstimateBasis, "拼接")
}

func heygenStubMaster(t *testing.T) {
	t.Helper()
	orig := dhPrepareMaster
	dhPrepareMaster = func(_ *OpenAIGatewayService, _ context.Context, _ DigitalHumanRequest, dir string, n int) (string, float64, error) {
		path := filepath.Join(dir, "master.wav")
		return path, float64(n), os.WriteFile(path, []byte("test-audio"), 0600)
	}
	t.Cleanup(func() { dhPrepareMaster = orig })
}

func TestHeyGenTransportAndHandoff(t *testing.T) {
	var posts atomic.Int32
	var ready atomic.Bool
	d := heygenTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			_, _ = io.WriteString(w, `{"data":{"video_id":"accepted"}}`)
			return
		}
		if !ready.Load() {
			w.WriteHeader(429)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"id":"accepted","status":"completed","video_url":"https://media.example/out.mp4"}}`)
	})
	c := d.Config()
	c.HeyGenLowBalanceUSDThreshold = 0
	require.NoError(t, d.ReloadConfig(c))
	a, ok := d.providers["heygen"].(*dhAdapter)
	require.True(t, ok)
	a.transientBudget = time.Millisecond
	heygenStubMaster(t)
	gw, repo, _ := viduTestGateway(t, d)
	job := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "job", PublicID: "dhv_00000000000000000000000000000001", UserID: 42, Model: DigitalHumanModelAria, State: "pending", Seconds: 180, CreatedAt: time.Now()}, Tier: DigitalHumanTierD1, Size: "1080p", InputKind: DigitalHumanInputPortraitImage}
	require.NoError(t, repo.ReserveDigitalHumanJob(t.Context(), job, true))
	gw.executeDigitalHumanJob(repo, d, job, heygenRequest(), "", nil)
	require.Equal(t, "handoff_poll", repo.jobs[job.ID].ReviewReason)
	require.Equal(t, "accepted", repo.jobs[job.ID].NativeID)
	ready.Store(true)
	summary := gw.ReconcileDigitalHumanJobsOnce(t.Context())
	require.Equal(t, 1, summary.Recovered)
	require.False(t, summary.HeyGenBalanceChecked)
	require.EqualValues(t, 1, posts.Load())
}

func TestHeyGenDialVersusTruncatedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "200")
		w.WriteHeader(429)
		_, _ = io.WriteString(w, "private")
	}))
	t.Cleanup(srv.Close)
	c := config.DefaultDigitalHumanConfig()
	c.Enabled, c.HeyGenEnabled = true, true
	c.HeyGenBaseURL, c.HeyGenAPIKey = srv.URL, "heygen-test-key"
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	_, err = d.Dispatch(t.Context(), heygenRequest())
	var e *DigitalHumanError
	require.ErrorAs(t, err, &e)
	require.True(t, e.UncertainPaidSubmission)
	require.False(t, e.RefundEligible)
	srv.Close()
	_, err = d.Dispatch(t.Context(), heygenRequest())
	require.ErrorAs(t, err, &e)
	require.Equal(t, "UNREACHABLE", e.Code)
	require.True(t, e.RefundEligible)
	require.False(t, e.UncertainPaidSubmission)
}
