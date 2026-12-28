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

func viduTestDispatcher(t *testing.T, h http.HandlerFunc) *DigitalHumanDispatcher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token vidu-test-key" {
			t.Error("bad Vidu auth")
			w.WriteHeader(401)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c := config.DefaultDigitalHumanConfig()
	c.Enabled = true
	c.ViduEnabled = true
	c.ViduBaseURL = srv.URL
	c.ViduAPIKey = "vidu-test-key"
	c.ViduPollIntervalMillis = 1
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	return d
}

func viduTestRequest() DigitalHumanRequest {
	return DigitalHumanRequest{Tier: DigitalHumanTierC1, InputKind: DigitalHumanInputPortraitImage, VideoURL: "https://media.example/head.jpg", AudioURL: "https://media.example/audio.wav", RequestID: "request_123", AudioSeconds: 180, Prompt: " 点头 "}
}

func TestViduTimeline(t *testing.T) {
	require.Empty(t, buildViduTimeline(" \n", 30))
	require.JSONEq(t, `{"actions":[{"text":"点头","time_range":[0,5]}]}`, buildViduTimeline(" 点头 ", 2))
	raw := `{ "actions": [{"text":"点头","time_range":[0,1.5]}, {"text":"挥手","time_range":[2,8]}],"extra":true }`
	require.JSONEq(t, raw, buildViduTimeline(raw, 10))
	for _, prompt := range []string{`{}`, `{"actions":[]}`, `{"actions":[{"text":" ","time_range":[0,1]}]}`, `{"actions":[{"text":"a","time_range":[null,1]}]}`, `{"actions":[{"text":"a","time_range":[-1,2]}]}`, `{"actions":[{"text":"a","time_range":[1,1]}]}`, `{"actions":[{"text":"a","time_range":[1,2,3]}]}`, strings.Repeat("中", 2001)} {
		var out struct {
			Actions []struct {
				Text string
				Span []int `json:"time_range"`
			}
		}
		require.NoError(t, json.Unmarshal([]byte(buildViduTimeline(prompt, 20)), &out))
		require.Len(t, out.Actions, 1)
		require.Equal(t, []int{0, 20}, out.Actions[0].Span)
		require.Equal(t, string([]rune(prompt)[:min(2000, len([]rune(prompt)))]), out.Actions[0].Text)
	}
}

func TestViduRoutingAndFraming(t *testing.T) {
	d := viduTestDispatcher(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	c := d.Config()
	require.NoError(t, d.ReloadConfig(c))
	c.C1Providers[0] = "modal"
	d.Config().C1Providers[0] = "ppio"
	d.Snapshot().C1Providers[0] = "runninghub"
	require.Equal(t, []string{"vidu"}, d.Config().C1Providers)
	require.Equal(t, DigitalHumanViduS3, dhEngineForTier(DigitalHumanTierC1))
	for name, p := range d.providers {
		require.Equal(t, name == "vidu", p.SupportsEngine(DigitalHumanViduS3), name)
	}
	require.False(t, d.providers["vidu"].SupportsEngine(DigitalHumanInfiniteTalk))
	require.Equal(t, 17*time.Minute, dhProviderMinRequiredWindow(c, "vidu"))
	require.Equal(t, 900, dhChainSerialTimeoutSeconds(c, []string{"vidu"}))
	require.True(t, isVideoStudioCatalogueModel(DigitalHumanModelNova))
	m := studioModel(DigitalHumanModelNova)
	require.Equal(t, []string{"image", "audio"}, m.ReferenceKinds)
	require.Zero(t, m.MaxReferenceVideos)
	require.False(t, m.SupportsPlateVideo)
	require.True(t, m.SupportsPortraitImage)
	for size, rate := range map[string]float64{"": 0.48, "540p": 0.24, "720p": 0.36, "1080p": 0.48} {
		s, cm, err := NormalizeDigitalHumanFraming(m.ID, size, "")
		require.NoError(t, err)
		require.Equal(t, firstNonEmpty(size, "1080p"), s)
		require.Equal(t, "none", cm)
		require.Equal(t, rate, DigitalHumanDefaultRateForTier(m.ID, DigitalHumanTierForSize(m.ID, s)))
		r := viduTestRequest()
		r.TargetSize = size
		chain, err := r.prepare(d.Config())
		require.NoError(t, err)
		require.Equal(t, []string{"vidu"}, chain)
	}
	for _, pair := range [][2]string{{"480p", ""}, {"480x480", ""}, {"720p", "avatar_square"}} {
		_, _, err := NormalizeDigitalHumanFraming(m.ID, pair[0], pair[1])
		require.Error(t, err)
		r := viduTestRequest()
		r.TargetSize, r.CropMode = pair[0], pair[1]
		_, err = d.Dispatch(t.Context(), r)
		require.ErrorContains(t, err, "INVALID_INPUT")
	}
	_, err := ParseDigitalHumanVideoRequest(t.Context(), []byte(`{"model":"dh-nova","video_url":"https://media.example/v.mp4","audio_url":"https://media.example/a.wav","seconds":5}`))
	require.ErrorContains(t, err, "仅支持单张正面人像图")
	r := viduTestRequest()
	r.InputKind = DigitalHumanInputPlateVideo
	_, err = d.Dispatch(t.Context(), r)
	var invalid *DigitalHumanError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, "INVALID_INPUT", invalid.Code)
	require.ErrorContains(t, err, "数字人 Nova 仅支持单张正面人像图")
	r = viduTestRequest()
	r.ProviderOverride = "modal"
	_, err = d.Dispatch(t.Context(), r)
	require.ErrorContains(t, err, "INVALID_OVERRIDE")
	c = d.Config()
	c.ViduEnabled = false
	require.NoError(t, d.ReloadConfig(c))
	_, err = d.Dispatch(t.Context(), viduTestRequest())
	require.ErrorContains(t, err, "DISABLED")
	_, err = d.ProbeViduAccount(t.Context())
	require.ErrorContains(t, err, "DISABLED")
	_, err = d.QueryViduTask(t.Context(), "task")
	require.ErrorContains(t, err, "DISABLED")
}

func TestViduAcceptedOnceAndTransientPolling(t *testing.T) {
	var posts, gets atomic.Int32
	var persisted atomic.Bool
	d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /ent/s_avatar/offline":
			posts.Add(1)
			b, _ := io.ReadAll(r.Body)
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("bad content type")
			}
			var data map[string]any
			tl, ok := "", false
			if json.Unmarshal(b, &data) == nil {
				tl, ok = data["timeline"].(string)
			}
			if !ok || len(data) != 6 || data["model"] != "vidu-s3" || data["resolution"] != "1080p" || data["payload"] != "request_123" || data["image"] != viduTestRequest().VideoURL || data["audio"] != viduTestRequest().AudioURL || !strings.Contains(tl, `"time_range":[0,180]`) {
				t.Error("wrong payload or non-string timeline")
			}
			w.WriteHeader(503)
			_, _ = io.WriteString(w, `{"task_id":"task-1","state":"created"}`)
		case "GET /ent/v2/tasks/task-1/creations":
			if !persisted.Load() {
				t.Error("GET before persistence")
			}
			switch gets.Add(1) {
			case 1:
				w.WriteHeader(500)
			case 2:
				w.WriteHeader(429)
			case 3:
				_, _ = io.WriteString(w, `{"state":"processing"}`)
			case 4:
				_, _ = io.WriteString(w, `{"state":"failed","task_id":"other"}`)
			case 5:
				_, _ = io.WriteString(w, `{"state":"failed","creations":[{"url":"https://media.example/conflict"}]}`)
			default:
				_, _ = io.WriteString(w, `{"id":"task-1","task_id":"task-1","state":"success","credits":32.5,"creations":[{"url":"http://invalid","watermarked_url":"https://media.example/marked"},{"url":"https://media.example/result.mp4"}]}`)
			}
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	})
	req := viduTestRequest()
	req.TargetSize = "1080P"
	req.onSubmission = func(p, id, key string) error {
		require.Equal(t, "vidu", p)
		require.Equal(t, "task-1", id)
		require.Empty(t, key)
		require.False(t, persisted.Swap(true))
		return nil
	}
	res, err := d.Dispatch(t.Context(), req)
	require.NoError(t, err)
	require.EqualValues(t, 1, posts.Load())
	require.EqualValues(t, 6, gets.Load())
	require.Equal(t, "https://media.example/result.mp4", res.OutputURL)
	require.Equal(t, "task-1", res.ExternalJobID)
	require.Equal(t, 32.5*0.03125, res.EstimatedCostCNY)
	require.Equal(t, DigitalHumanViduS3, res.Engine)
}

func TestViduSubmitSafety(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body, code string
		refund     bool
	}{
		{"quota", 429, `{}`, "QUOTA_EXCEEDED", true},
		{"quota_plain", 429, `Too Many Requests`, "QUOTA_EXCEEDED", true},
		{"quota_code", 400, `{"code":"QuotaExceeded"}`, "QUOTA_EXCEEDED", true},
		{"busy", 503, `{}`, "503", true},
		{"busy_plain", 503, `Service Unavailable`, "503", true},
		{"credit", 400, `{"err_code":"CreditInsufficient"}`, "CREDIT_INSUFFICIENT", true},
		{"audit", 400, `{"err_code":"AuditSubmitIllegal","err_msg":"secret-diagnostic"}`, "AUDIT_REJECTED", true},
		{"bad", 400, `{}`, "BAD_REQUEST", true},
		{"bad_code", 422, `{"code":"BadRequest"}`, "BAD_REQUEST", true},
		{"unauthorized", 401, `{}`, "UNAUTHORIZED", true}, {"unauthorized_plain", 401, `Unauthorized`, "UNAUTHORIZED", true}, {"forbidden", 403, `{}`, "FORBIDDEN", true},
		{"server", 500, `{}`, "SUBMIT_FAILED", false}, {"broken", 503, `{"err_code":`, "INVALID_RESPONSE", false},
		{"oversized", 400, strings.Repeat(" ", 1<<20) + "{}", "INVALID_RESPONSE", false},
		{"unsafe_id", 400, `{"id":"vidu-test-key"}`, "INVALID_RESPONSE", false},
		{"no_id", 200, `{"state":"created"}`, "INVALID_RESPONSE", false},
		{"redirect", 307, `{}`, "SUBMIT_FAILED", false},
		{"persist", 429, `{"id":"accepted"}`, "SUBMISSION_PERSIST_FAILED", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > 1 {
					t.Error("unexpected retry")
					return
				}
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			r := viduTestRequest()
			r.onSubmission = func(_, id, _ string) error { require.Equal(t, "accepted", id); return errors.New("secret-diagnostic") }
			_, err := d.Dispatch(t.Context(), r)
			var e *DigitalHumanError
			require.ErrorAs(t, err, &e)
			require.Equal(t, tc.code, e.Code)
			require.Equal(t, tc.refund, e.RefundEligible)
			require.Equal(t, !tc.refund, e.UncertainPaidSubmission)
			require.EqualValues(t, 1, calls.Load())
			require.NotContains(t, fmt.Sprint(e, d.Snapshot()), "secret-diagnostic")
			if !tc.refund {
				require.False(t, dhMayAdvance(e))
			}
			switch tc.code {
			case "AUDIT_REJECTED":
				require.Equal(t, "user_input", e.Category)
				require.Contains(t, digitalHumanFailureMessage(e.Code), "安全审核")
			case "CREDIT_INSUFFICIENT", "QUOTA_EXCEEDED":
				require.Equal(t, "upstream_capacity", e.Category)
				require.Equal(t, e.Code, e.UpstreamCode)
				require.Positive(t, d.Snapshot().Providers["vidu"].CooldownRemainingSec)
			case "SUBMISSION_PERSIST_FAILED":
				require.Equal(t, "accepted", e.ExternalJobID)
			}
		})
	}
}

func TestViduTransportAndPollTimeout(t *testing.T) {
	d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = io.WriteString(w, `{"task_id":"accepted"}`)
			return
		}
		w.WriteHeader(503)
	})
	a, ok := d.providers["vidu"].(*dhAdapter)
	require.True(t, ok)
	a.transientBudget = time.Millisecond
	_, err := d.Dispatch(t.Context(), viduTestRequest())
	var e *DigitalHumanError
	require.ErrorAs(t, err, &e)
	require.Equal(t, "POLL_TIMEOUT", e.Code)
	require.True(t, e.UncertainPaidSubmission)
	require.False(t, e.RefundEligible)
	require.Equal(t, "accepted", e.ExternalJobID)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "200")
		w.WriteHeader(400)
		_, _ = io.WriteString(w, "{}")
	}))
	c := d.Config()
	c.ViduBaseURL = broken.URL
	require.NoError(t, d.ReloadConfig(c))
	_, err = d.Dispatch(t.Context(), viduTestRequest())
	broken.Close()
	require.ErrorAs(t, err, &e)
	require.True(t, e.UncertainPaidSubmission)
	require.False(t, e.RefundEligible)
	_, err = d.Dispatch(t.Context(), viduTestRequest())
	require.ErrorAs(t, err, &e)
	require.Equal(t, "UNREACHABLE", e.Code)
	require.True(t, e.RefundEligible)
}

func TestViduTaskReadAndTerminalStates(t *testing.T) {
	for _, tc := range []struct {
		id, body string
		state    ViduTaskState
		code     string
	}{
		{"created", `{"state":"created"}`, ViduTaskStateRunning, ""},
		{"queueing", `{"state":"queueing"}`, ViduTaskStateRunning, ""},
		{"other", `{"state":"failed","id":"another"}`, ViduTaskStateUnknown, ""},
		{"conflict", `{"state":"failed","creations":[{"url":"https://media.example/ok"}]}`, ViduTaskStateUnknown, ""},
		{"unknown", `{"state":"expired"}`, ViduTaskStateUnknown, ""},
		{"no-output", `{"state":"success","creations":[{"cover_url":"https://media.example/cover","watermarked_url":"https://media.example/marked"}]}`, ViduTaskStateUnknown, "INVALID_OUTPUT"},
		{"audit", `{"state":"failed","err_code":"AuditSubmitIllegal"}`, ViduTaskStateFailed, "AUDIT_REJECTED"},
		{"credit", `{"state":"failed","err_code":"CreditInsufficient"}`, ViduTaskStateFailed, "CREDIT_INSUFFICIENT"},
		{"quota", `{"state":"failed","err_code":"QuotaExceeded"}`, ViduTaskStateFailed, "QUOTA_EXCEEDED"},
		{"bad", `{"state":"failed","err_code":"BadRequest"}`, ViduTaskStateFailed, "BAD_REQUEST"},
		{"failure", `{"state":"failed","err_code":"private-123","err_msg":"secret"}`, ViduTaskStateFailed, "VIDU_FAILED"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			var posts atomic.Int32
			d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
					_, _ = fmt.Fprintf(w, `{"id":%q}`, tc.id)
					return
				}
				if r.URL.Path != "/ent/v2/tasks/"+tc.id+"/creations" {
					t.Error("unexpected lookup path")
				}
				_, _ = io.WriteString(w, tc.body)
			})
			_, err := d.QueryViduTask(t.Context(), "../bad")
			require.Error(t, err)
			_, err = d.QueryViduTask(t.Context(), "vidu-test-key")
			require.Error(t, err)
			snap, err := d.QueryViduTask(t.Context(), tc.id)
			require.NoError(t, err)
			require.Equal(t, tc.state, snap.State)
			require.Empty(t, snap.OutputURL)
			require.Zero(t, posts.Load())
			if tc.code != "" {
				_, err = d.Dispatch(t.Context(), viduTestRequest())
				var e *DigitalHumanError
				require.ErrorAs(t, err, &e)
				require.Equal(t, tc.id, e.ExternalJobID)
				require.Equal(t, tc.code, e.Code)
				require.Equal(t, tc.state == ViduTaskStateFailed, e.RefundEligible)
				require.Equal(t, !e.RefundEligible, e.UncertainPaidSubmission)
				require.EqualValues(t, 1, posts.Load())
			}
		})
	}
}

type viduAlertSink struct{ messages []string }

func (s *viduAlertSink) SendText(_ context.Context, text string) error {
	s.messages = append(s.messages, text)
	return nil
}

func viduTestGateway(t *testing.T, d *DigitalHumanDispatcher) (*OpenAIGatewayService, *fakeDHJobRepo, *viduAlertSink) {
	t.Helper()
	cfg := &config.Config{DigitalHuman: d.Config()}
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.DigitalHumanGroupID = 88
	repo := newFakeDHJobRepo()
	alerts := &viduAlertSink{}
	billing := NewBillingService(cfg, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 6.75})
	gw := &OpenAIGatewayService{cfg: cfg, usageBillingRepo: repo, billingService: billing, mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, newFakeDHObjectStore(), nil, cfg)}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d })
	gw.SetDigitalHumanAlertSender(alerts)
	fetch := dhMediaFetch
	dhMediaFetch = func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "media.example" {
			return nil, errors.New("unexpected media host")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("0000ftypisomtest-video"))}, nil
	}
	t.Cleanup(func() { _ = gw.StopDigitalHumanJobs(context.Background()); dhMediaFetch = fetch })
	return gw, repo, alerts
}

func TestViduReconcileAndCredits(t *testing.T) {
	var probes atomic.Int32
	d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("reconcile must be GET-only")
		}
		switch r.URL.Path {
		case "/ent/v2/credits":
			probes.Add(1)
			_, _ = io.WriteString(w, `{"remains":[{"credit_remain":32.5,"credit_amount":100,"concurrency":3},{"credit_remain":1,"credit_amount":200,"concurrency_limit":6}]}`)
		case "/ent/v2/tasks/ok/creations":
			_, _ = io.WriteString(w, `{"state":"success","credits":32,"creations":[{"url":"https://media.example/out.mp4"}]}`)
		case "/ent/v2/tasks/bad/creations":
			_, _ = io.WriteString(w, `{"state":"failed","err_code":"AuditSubmitIllegal"}`)
		case "/ent/v2/tasks/running/creations":
			_, _ = io.WriteString(w, `{"state":"processing"}`)
		case "/ent/v2/tasks/mismatch/creations":
			_, _ = io.WriteString(w, `{"state":"failed","task_id":"wrong"}`)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	})
	status, err := d.ProbeViduAccount(t.Context())
	require.NoError(t, err)
	require.Equal(t, &ViduAccountStatus{TotalRemainCredits: 33.5, TotalCreditAmount: 300, MaxConcurrency: 6, PackageCount: 2}, status)
	gw, repo, alerts := viduTestGateway(t, d)
	now := time.Now()
	gw.dhNow = func() time.Time { return now }
	gw.dhLastCoinCheckAt = now
	for i, id := range []string{"ok", "bad", "running", "mismatch"} {
		repo.jobs[id] = &DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: id, NativeID: id, PublicID: fmt.Sprintf("dhv_%032d", i+1), UserID: 42, Model: DigitalHumanModelNova, State: "review", Seconds: 180, CreatedAt: now.Add(-70 * time.Minute)}, Provider: "vidu", Size: "720p", Tier: DigitalHumanTierC1}
	}
	repo.jobs["ok"].Model = "dh-nova" // An existing native long clip must still be polled, not stitched.
	summary := gw.ReconcileDigitalHumanJobsOnce(t.Context())
	require.Equal(t, 4, summary.ReviewScanned)
	require.Equal(t, 1, summary.Recovered)
	require.Equal(t, 1, summary.Refunded)
	require.Equal(t, 1, summary.StillRunning)
	require.True(t, summary.ViduCreditsChecked)
	require.Equal(t, 33.5, summary.ViduCredits)
	require.False(t, summary.CoinChecked)
	require.Equal(t, "completed", repo.jobs["ok"].State)
	require.Equal(t, "AUDIT_REJECTED", repo.jobs["bad"].FailureCode)
	require.Equal(t, "review", repo.jobs["mismatch"].State)
	require.Equal(t, "review", repo.jobs["running"].State)
	require.Equal(t, 5, len(alerts.messages))
	require.Contains(t, alerts.messages[len(alerts.messages)-1], "Vidu 算力余额预警")
	require.Contains(t, strings.Join(alerts.messages, " "), "Vidu taskId：mismatch")
	now = now.Add(29 * time.Minute)
	require.False(t, gw.ReconcileDigitalHumanJobsOnce(t.Context()).ViduCreditsChecked)
	require.EqualValues(t, 2, probes.Load())
	now = now.Add(time.Minute)
	require.True(t, gw.ReconcileDigitalHumanJobsOnce(t.Context()).ViduCreditsChecked)
	require.EqualValues(t, 3, probes.Load())
}

func TestViduLongSingleJob(t *testing.T) {
	var posts atomic.Int32
	d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			b, _ := io.ReadAll(r.Body)
			var data map[string]any
			tl, _ := "", false
			if json.Unmarshal(b, &data) == nil {
				tl, _ = data["timeline"].(string)
			}
			if !strings.Contains(tl, `"time_range":[0,180]`) || data["resolution"] != "1080p" {
				t.Error("expected full duration string timeline and default resolution")
			}
			_, _ = io.WriteString(w, `{"id":"native"}`)
			return
		}
		_, _ = io.WriteString(w, `{"state":"success","creations":[{"url":"https://media.example/video.mp4"}]}`)
	})
	orig := dhPrepareMaster
	dhPrepareMaster = func(_ *OpenAIGatewayService, _ context.Context, _ DigitalHumanRequest, dir string, n int) (string, float64, error) {
		path := filepath.Join(dir, "master.wav")
		return path, float64(n), os.WriteFile(path, []byte("test-audio"), 0600)
	}
	t.Cleanup(func() { dhPrepareMaster = orig })
	gw, repo, _ := viduTestGateway(t, d)
	g := &Group{ID: 88, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{DigitalHumanModelNova}}}
	key := &APIKey{ID: VideoStudioWalletSlot, UserID: 42, GroupID: &g.ID, Group: g}
	req, err := ParseDigitalHumanVideoRequest(t.Context(), []byte(`{"model":"dh-nova","seconds":180,"prompt":"点头","image_url":"https://media.example/head.jpg","audio_url":"https://media.example/in.wav"}`))
	require.NoError(t, err)
	gw.cfg.DigitalHuman.ViduEnabled = false
	require.Equal(t, "nova", req.Model)
	require.False(t, gw.CanSubmitDigitalHumanVideo(g, req.Model))
	gw.cfg.DigitalHuman.ViduEnabled = true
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
	require.False(t, repo.jobs[job.ID].IsSegmented)
	require.Equal(t, "nova", repo.jobs[job.ID].Model)
	require.InDelta(t, 86.4, repo.jobs[job.ID].HoldAmount, 1e-6)
	require.InDelta(t, 86.4, repo.jobs[job.ID].ReferenceAmount, 1e-6)
	require.Equal(t, "native", repo.jobs[job.ID].NativeID)
	require.NotEmpty(t, repo.jobs[job.ID].MediaObjectKey)
	estimate := EstimateDigitalHumanDuration(MediaActivityDigitalHumanDispatch{Model: req.Model, State: "pending", Seconds: req.Seconds, ActiveProvider: "vidu"}, time.Now())
	require.Equal(t, "Vidu Official (S3)", estimate.ProviderLabel)
	require.Contains(t, estimate.EstimateBasis, "Vidu S3 参考区间")
	require.NotContains(t, estimate.EstimateBasis, "拼接")
	require.Equal(t, 428, estimate.EstimatedSec)
}

func TestViduHandoffResumesWithoutReplay(t *testing.T) {
	var posts atomic.Int32
	var ready atomic.Bool
	d := viduTestDispatcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "timeline") || strings.Contains(string(b), "payload") || !strings.Contains(string(b), `"resolution":"540p"`) {
				t.Error("optional fields leaked or default resolution ignored")
			}
			_, _ = io.WriteString(w, `{"id":"accepted"}`)
			return
		}
		if !ready.Load() {
			w.WriteHeader(429)
			return
		}
		_, _ = io.WriteString(w, `{"id":"accepted","state":"success","creations":[{"url":"https://media.example/out.mp4"}]}`)
	})
	c := d.Config()
	c.ViduLowCreditsThreshold = 0
	c.ViduDefaultResolution = "540p"
	require.NoError(t, d.ReloadConfig(c))
	a, ok := d.providers["vidu"].(*dhAdapter)
	require.True(t, ok)
	a.transientBudget = time.Millisecond
	gw, repo, _ := viduTestGateway(t, d)
	job := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "job", PublicID: "dhv_00000000000000000000000000000001", UserID: 42, Model: DigitalHumanModelNova, State: "pending", Seconds: 180, CreatedAt: time.Now()}, Tier: DigitalHumanTierC1, Size: "540p", InputKind: DigitalHumanInputPortraitImage}
	require.NoError(t, repo.ReserveDigitalHumanJob(t.Context(), job, true))
	req := viduTestRequest()
	req.RequestID = "vidu-test-key"
	req.Prompt = " "
	orig := dhPrepareMaster
	dhPrepareMaster = func(_ *OpenAIGatewayService, _ context.Context, _ DigitalHumanRequest, dir string, n int) (string, float64, error) {
		path := filepath.Join(dir, "master.wav")
		return path, float64(n), os.WriteFile(path, []byte("test-audio"), 0600)
	}
	defer func() { dhPrepareMaster = orig }()
	gw.executeDigitalHumanJob(repo, d, job, req, "", nil)
	require.Equal(t, "handoff_poll", repo.jobs[job.ID].ReviewReason)
	require.Equal(t, "accepted", repo.jobs[job.ID].NativeID)
	ready.Store(true)
	summary := gw.ReconcileDigitalHumanJobsOnce(t.Context())
	require.Equal(t, 1, summary.Recovered)
	require.False(t, summary.ViduCreditsChecked)
	require.EqualValues(t, 1, posts.Load())
}
