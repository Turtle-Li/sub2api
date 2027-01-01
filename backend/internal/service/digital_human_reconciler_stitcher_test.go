//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type recordingFeishuSender struct {
	mu       sync.Mutex
	messages []string
}

func (s *recordingFeishuSender) SendText(_ context.Context, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, text)
	return nil
}

func (s *recordingFeishuSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages)
}

func (s *recordingFeishuSender) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) == 0 {
		return ""
	}
	return s.messages[len(s.messages)-1]
}

func TestDigitalHumanColabCompatProtocolAndPortraitSkip(t *testing.T) {
	var colabCalls, rhCalls atomic.Int32
	var seenA1Body map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/digital-human/lipsync":
			colabCalls.Add(1)
			require.Equal(t, "Bearer compat-secret", r.Header.Get("Authorization"))
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			// Enforce strict extra="forbid" schema of live cvs-upscale-pool:20261220-dh.
			allowed := map[string]bool{
				"engine": true, "video_url": true, "audio_url": true, "output_put_url": true,
				"bundle_url": true, "bundle_sha256": true, "inference_steps": true,
				"guidance_scale": true, "loop_video": true, "chunk_seconds": true,
				"fps": true, "enhance_face": true, "prompt": true,
				"avatar_cache_id": true, "request_id": true,
			}
			for k := range body {
				require.Truef(t, allowed[k], "unexpected extra field %q violates colab extra=forbid", k)
			}
			seenA1Body = body
			io.WriteString(w, `{"engine":"latentsync16","width":720,"height":1280,"fps":25,"duration_sec":10.0,"bytes":512000,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","hydrate_ms":10,"prep_ms":20,"infer_ms":900,"upload_ms":30,"total_ms":960,"chunks":1,"gpu_name":"NVIDIA L4","worker":"cvs-dh-1","cold_start":false}`)
		case strings.HasPrefix(r.URL.Path, "/openapi/v2/run/workflow/"):
			rhCalls.Add(1)
			io.WriteString(w, `{"code":0,"data":{"taskId":"rh-i2v-1"}}`)
		case r.URL.Path == "/openapi/v2/query":
			io.WriteString(w, `{"code":0,"data":{"taskId":"rh-i2v-1","status":"SUCCESS","results":[{"url":"https://media.example/i2v.mp4","outputType":"mp4"}]}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := config.DefaultDigitalHumanConfig()
	c.Enabled = true
	c.ColabEnabled = true
	c.ColabBaseURL = srv.URL
	c.ColabToken = "compat-secret"
	c.ColabLatentSyncBundleURL = "https://storage.googleapis.com/bucket/latentsync16.tar.zst"
	c.ColabLatentSyncBundleSHA256 = strings.Repeat("b", 64)
	c.RunningHubEnabled = true
	c.RunningHubBaseURL = srv.URL
	c.RunningHubAPIKey = "rh-key"
	c.RunningHubAPIMode = "v2"
	c.RunningHubTargetType = "workflow"
	c.RunningHubImageWorkflowID = "wf-img-1"
	c.RunningHubImageNodeID = "133:image"
	c.RunningHubImageAudioNodeID = "125:audio"
	c.RunningHubPollIntervalMillis = 1

	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)

	// 1. A1 plate video goes to colab_l4 with strict compat schema + bundle metadata.
	resA1, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:         DigitalHumanTierA1,
		InputKind:    DigitalHumanInputPlateVideo,
		VideoURL:     "https://media.example/plate.mp4",
		AudioURL:     "https://media.example/voice.wav",
		OutputPutURL: "https://media.example/out.mp4?sig=ok",
		RequestID:    "job_123-abc",
		LoopVideo:    true,
	})
	require.NoError(t, err)
	require.Equal(t, "colab_l4", resA1.Provider)
	require.Equal(t, "https://storage.googleapis.com/bucket/latentsync16.tar.zst", seenA1Body["bundle_url"])
	require.Equal(t, strings.Repeat("b", 64), seenA1Body["bundle_sha256"])
	require.Equal(t, 20.0, seenA1Body["chunk_seconds"])
	require.Nil(t, seenA1Body["gpu_tier"])

	// 2. Portrait image in compat mode cleanly skips colab_big with ZERO cooldown and ZERO Failed count,
	//    advancing directly to RunningHub I2V.
	resI2V, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:         DigitalHumanTierB1Fast,
		InputKind:    DigitalHumanInputPortraitImage,
		VideoURL:     "https://media.example/portrait.png",
		AudioURL:     "https://media.example/voice.wav",
		OutputPutURL: "https://media.example/out_i2v.mp4?sig=ok",
	})
	require.NoError(t, err)
	require.Equal(t, "runninghub", resI2V.Provider)
	require.Contains(t, resI2V.FallbackTrace, "colab_big:UNSUPPORTED_INPUT")
	require.EqualValues(t, 1, colabCalls.Load())
	require.EqualValues(t, 1, rhCalls.Load())
	snap := d.Snapshot()
	require.Equal(t, 0, snap.Providers["colab_big"].CooldownRemainingSec)
	require.EqualValues(t, 0, snap.Providers["colab_big"].Failed)
	require.EqualValues(t, 1, snap.Providers["colab_big"].Fallbacks)
}

func TestDigitalHumanLongClipTieredPricing(t *testing.T) {
	require.Equal(t, 10.0, DigitalHumanEffectiveBilledSeconds(10, 60, 1.25))
	require.Equal(t, 60.0, DigitalHumanEffectiveBilledSeconds(60, 60, 1.25))
	// 90s = 60*1.0 + 30*1.25 = 97.5 weighted seconds
	require.InDelta(t, 97.5, DigitalHumanEffectiveBilledSeconds(90, 60, 1.25), 1e-9)
	// 180s = 60*1.0 + 120*1.25 = 210.0 weighted seconds
	require.InDelta(t, 210.0, DigitalHumanEffectiveBilledSeconds(180, 60, 1.25), 1e-9)

	g := &Group{
		ID:                   50,
		Platform:             PlatformOpenAI,
		SubscriptionType:     SubscriptionTypeStandard,
		Status:               StatusActive,
		AllowImageGeneration: true,
		ModelAllowlist:       GroupModelAllowlist{Enabled: true, Models: []string{DigitalHumanModelInfiniteTalkFast}},
	}
	cfg := &config.Config{
		DigitalHuman: config.DefaultDigitalHumanConfig(),
	}
	cfg.DigitalHuman.Enabled = true
	cfg.Gateway.VideoStudioUnifiedGroupID = g.ID
	gw := &OpenAIGatewayService{cfg: cfg, billingService: &BillingService{}}
	key := &APIKey{ID: 1, UserID: 10, GroupID: &g.ID, Group: g}

	m := studioModel(DigitalHumanModelInfiniteTalkFast)
	m.KeyID, m.GroupID = key.ID, g.ID
	require.True(t, gw.priceVideoStudioModel(context.Background(), key, &m, 1.0))
	require.Equal(t, 180, m.MaxSeconds)
	require.Equal(t, 60, m.LongClipThresholdSeconds)
	require.Equal(t, 1.25, m.LongClipSurchargeMultiplier)

	// 480x480 default rate is ¥0.18/s -> 60s = ¥10.80, 90s = 97.5*0.18 = ¥17.55
	q60, ok := m.QuoteFor("480x480", 60)
	require.True(t, ok)
	require.InDelta(t, 10.80, q60, 1e-6)

	q90, ok := m.QuoteFor("480x480", 90)
	require.True(t, ok)
	require.InDelta(t, 17.55, q90, 1e-6)
	plaza := &ModelPlazaMediaService{openAIGateway: gw}
	cm, ok := plaza.buildCachedVideoModel(context.Background(), g, key, m, nil, MediaStudioPolicy{}, gw.billingService.currentCurrencyPolicy())
	require.True(t, ok)
	require.Equal(t, 60, cm.model.Pricing.LongClipThresholdSeconds)
	require.Equal(t, 1.25, cm.model.Pricing.LongClipSurchargeMultiplier)
	cm.videoExampleSecs = 90
	q, ok := m.QuoteFor(cm.videoExampleRes, 90)
	require.True(t, ok)
	out := materializeMediaPlazaModel(g, MediaPlazaKindDigitalHuman, &cm, 1)
	require.NotNil(t, out.Example)
	require.InDelta(t, q, out.Example.Amount, 1e-6)
}

func TestDigitalHumanReconcilerRecoverRefundRunningAndLowCoins(t *testing.T) {
	var queryMode atomic.Value
	queryMode.Store("success")
	remainCoins := "85.50"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openapi/v2/query":
			var req struct {
				TaskID string `json:"taskId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.TaskID {
			case "rh-task-ok":
				io.WriteString(w, `{"code":0,"data":{"taskId":"rh-task-ok","status":"SUCCESS","results":[{"url":"https://media.example/late_video.mp4","outputType":"mp4"}]}}`)
			case "rh-task-timeout":
				io.WriteString(w, `{"code":0,"data":{"taskId":"rh-task-timeout","status":"FAILED","errorCode":"1006"}}`)
			case "rh-task-running":
				io.WriteString(w, `{"code":0,"data":{"taskId":"rh-task-running","status":"RUNNING"}}`)
			default:
				w.WriteHeader(404)
			}
		case "/uc/openapi/accountStatus":
			io.WriteString(w, `{"code":0,"data":{"remainCoins":"`+remainCoins+`","currentTaskCounts":"1"}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	dhCfg := config.DefaultDigitalHumanConfig()
	dhCfg.Enabled = true
	dhCfg.RunningHubEnabled = true
	dhCfg.RunningHubBaseURL = srv.URL
	dhCfg.RunningHubAPIKey = "rh-key"
	dhCfg.RunningHubAPIMode = "v2"
	dhCfg.RunningHubWorkflowID = "wf-1"
	dhCfg.RunningHubVideoNodeID = "13:video"
	dhCfg.RunningHubAudioNodeID = "32:audio"
	dhCfg.RunningHubLowCoinsThreshold = 200

	dispatcher, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)

	repo := newFakeDHJobRepo()
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)

	repo.jobs["job-ok"] = &DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "job-ok", PublicID: "dhv_11111111111111111111111111111111",
			NativeID: "rh-task-ok", Model: DigitalHumanModelInfiniteTalkFast,
			Seconds: 45, State: "review", UserID: 10, CreatedAt: now.Add(-35 * time.Minute),
		},
		Provider: "runninghub", Size: "480x480", UpdatedAt: now.Add(-5 * time.Minute),
	}
	repo.jobs["job-fail"] = &DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "job-fail", PublicID: "dhv_22222222222222222222222222222222",
			NativeID: "rh-task-timeout", Model: DigitalHumanModelInfiniteTalkPro,
			Seconds: 55, State: "review", UserID: 10, CreatedAt: now.Add(-40 * time.Minute),
		},
		Provider: "runninghub", Size: "720x1280", UpdatedAt: now.Add(-10 * time.Minute),
	}
	repo.jobs["job-run"] = &DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "job-run", PublicID: "dhv_33333333333333333333333333333333",
			NativeID: "rh-task-running", Model: DigitalHumanModelInfiniteTalkFast,
			Seconds: 60, State: "review", UserID: 10, CreatedAt: now.Add(-70 * time.Minute),
		},
		Provider: "runninghub", Size: "480x480", UpdatedAt: now.Add(-10 * time.Minute),
	}

	feishu := &recordingFeishuSender{}
	cfg := &config.Config{DigitalHuman: dhCfg}
	gw := &OpenAIGatewayService{
		cfg:              cfg,
		usageBillingRepo: repo,
		dhNow:            func() time.Time { return now },
	}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return dispatcher })
	gw.SetDigitalHumanAlertSender(feishu)
	gw.mediaCloud = NewMediaCloudService(&dhTestMediaCloudStore{}, newFakeDHObjectStore(), nil, cfg)
	origFetch := dhMediaFetch
	defer func() { dhMediaFetch = origFetch }()
	dhMediaFetch = func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("0000ftypisomtest-video"))}, nil
	}

	sum := gw.ReconcileDigitalHumanJobsOnce(context.Background())
	require.Equal(t, 3, sum.ReviewScanned)
	require.Equal(t, 1, sum.Recovered)
	require.Equal(t, 1, sum.Refunded)
	require.Equal(t, 1, sum.StillRunning)
	require.True(t, sum.CoinChecked)
	require.InDelta(t, 85.5, sum.RunningHubCoins, 1e-6)
	require.Equal(t, 4, feishu.count()) // recovered + refunded + long-running + low-coins

	require.Equal(t, "completed", repo.jobs["job-ok"].State)
	require.Equal(t, "failed", repo.jobs["job-fail"].State)
	require.Equal(t, "runninghub_1006", repo.jobs["job-fail"].FailureCode)
	require.Equal(t, "review", repo.jobs["job-run"].State) // NOT falsely refunded while still running!

	// No duplicate claims before next_poll_at. Once due, probes still dedupe alerts.
	require.Zero(t, gw.ReconcileDigitalHumanJobsOnce(context.Background()).ReviewScanned)
	repo.jobs["job-run"].NextPollAt = time.Time{}
	sum2 := gw.ReconcileDigitalHumanJobsOnce(context.Background())
	require.Equal(t, 1, sum2.ReviewScanned)
	require.Equal(t, 1, sum2.StillRunning)
	require.Equal(t, 0, sum2.AlertsSent)
	require.False(t, sum2.CoinChecked)
}

func TestDigitalHumanRunningHubBalanceUsesRemainPointAndRemainMoney(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantChecked bool
		wantCoins   float64
		wantAlerts  int
		wantSubstr  string
	}{
		{
			name:        "international_normal_account_uses_remain_point_without_false_alert",
			body:        `{"code":0,"msg":"success","data":{"remainCoins":"0","currentTaskCounts":"0","remainMoney":null,"remainPoint":6532.57,"currency":null,"apiType":"NORMAL"}}`,
			wantChecked: true,
			wantCoins:   6532.57,
			wantAlerts:  0,
		},
		{
			name:        "international_low_remain_point_triggers_alert",
			body:        `{"code":0,"msg":"success","data":{"remainCoins":"0","currentTaskCounts":"2","remainMoney":null,"remainPoint":120.5,"currency":null,"apiType":"NORMAL"}}`,
			wantChecked: true,
			wantCoins:   120.5,
			wantAlerts:  1,
			wantSubstr:  "remainPoint）：120.50",
		},
		{
			name:        "positive_remain_money_wallet_avoids_false_alert",
			body:        `{"code":0,"msg":"success","data":{"remainCoins":"0","currentTaskCounts":"0","remainMoney":"50.00","remainPoint":0,"currency":"CNY","apiType":"ENTERPRISE"}}`,
			wantChecked: true,
			wantCoins:   0,
			wantAlerts:  0,
		},
		{
			name:        "missing_all_balance_fields_does_not_throttle_retry",
			body:        `{"code":0,"msg":"success","data":{"currentTaskCounts":"0"}}`,
			wantChecked: false,
			wantCoins:   0,
			wantAlerts:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/uc/openapi/accountStatus" {
					_, _ = io.WriteString(w, tc.body)
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			dhCfg := config.DefaultDigitalHumanConfig()
			dhCfg.Enabled = true
			dhCfg.RunningHubEnabled = true
			dhCfg.RunningHubBaseURL = srv.URL
			dhCfg.RunningHubAPIKey = "rh-key"
			dhCfg.RunningHubWorkflowID = "wf-1"
			dhCfg.RunningHubVideoNodeID = "13:video"
			dhCfg.RunningHubAudioNodeID = "32:audio"
			dhCfg.RunningHubLowCoinsThreshold = 200

			d, err := NewDigitalHumanDispatcher(dhCfg)
			require.NoError(t, err)

			feishu := &recordingFeishuSender{}
			gw := &OpenAIGatewayService{cfg: &config.Config{DigitalHuman: dhCfg}}
			gw.SetDigitalHumanAlertSender(feishu)

			var sum DigitalHumanReconcileSummary
			gw.checkRunningHubCoinsIfDue(context.Background(), d, time.Now(), &sum)
			require.Equal(t, tc.wantChecked, sum.CoinChecked)
			require.InDelta(t, tc.wantCoins, sum.RunningHubCoins, 1e-6)
			require.Equal(t, tc.wantAlerts, sum.AlertsSent)
			require.Equal(t, tc.wantAlerts, feishu.count())
			if tc.wantSubstr != "" {
				feishu.mu.Lock()
				msg := feishu.messages[0]
				feishu.mu.Unlock()
				require.Contains(t, msg, tc.wantSubstr)
			}
		})
	}
}

func TestDigitalHumanPlanSegmentsSilenceAndAlignment(t *testing.T) {
	silences := []dhSilenceInterval{
		{Start: 43.2, End: 44.0}, // midpoint 43.6 near nominal 45s
		{Start: 87.5, End: 88.5}, // midpoint 88.0 near nominal 90s
	}

	// V2V 90s clip -> 2 balanced segments snapped to silence around 43.6s with 0.40s symmetric overlap.
	v2v := planDigitalHumanSegments(90.0, silences, 45.0, 0.40, 25, false, false)
	require.Len(t, v2v, 2)
	require.InDelta(t, 43.6, v2v[0].CoreEnd, 0.05)
	require.InDelta(t, 0.40, v2v[1].FadeInSec, 1e-6)
	require.InDelta(t, 0.40, v2v[0].End-v2v[1].Start, 1e-6)

	// A1 LatentSync 120s clip -> cuts strictly quantized to 16-frame multiples (0.64s @ 25fps).
	a1 := planDigitalHumanSegments(120.0, silences, 40.0, 0.40, 25, false, true)
	require.Len(t, a1, 3)
	for _, w := range a1[:len(a1)-1] {
		rem := math.Mod(w.CoreEnd, 0.64)
		require.True(t, rem < 1e-6 || math.Abs(rem-0.64) < 1e-6, "A1 cut %.4f not 16-frame aligned", w.CoreEnd)
	}

	// I2V 90s clip -> chained tail-frame handoff at exact seg[0].HandoffSec == seg[1].Start.
	i2v := planDigitalHumanSegments(90.0, silences, 45.0, 0.20, 25, true, false)
	require.Len(t, i2v, 2)
	require.InDelta(t, i2v[1].Start, i2v[0].HandoffSec, 1e-6)
	require.InDelta(t, 0.20, i2v[1].FadeInSec, 1e-6)
}

func TestDigitalHumanRealFFmpegPingPongAndSeamlessStitch(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ffprobeBin, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}

	dir := t.TempDir()
	ctx := context.Background()

	// 1. Synthesize a 7.0s master audio with speech-like tone [0..3.1s], clear silence [3.1..3.9s], tone [3.9..7.0s].
	masterAudio := filepath.Join(dir, "master.wav")
	_, err = runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
		"-y",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3.1",
		"-f", "lavfi", "-i", "anullsrc=channel_layout=mono:sample_rate=48000:d=0.8",
		"-f", "lavfi", "-i", "sine=frequency=520:sample_rate=48000:duration=3.1",
		"-filter_complex", "[0:a][1:a][2:a]concat=n=3:v=0:a=1[aout]",
		"-map", "[aout]", "-c:a", "pcm_s16le", masterAudio,
	)
	require.NoError(t, err)

	silences := detectAudioSilences(ctx, ffmpegBin, masterAudio, 7.0)
	require.NotEmpty(t, silences, "expected silencedetect to find the 3.1s-3.9s silence gap")
	require.InDelta(t, 3.5, (silences[0].Start+silences[0].End)*0.5, 0.35)

	// 2. Synthesize a 2.5s base plate video and expand to 7.0s via seamless ping-pong loop.
	shortPlate := filepath.Join(dir, "short_plate.mp4")
	_, err = runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
		"-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=2.5",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", shortPlate,
	)
	require.NoError(t, err)

	continuous, err := prepareContinuousPlateVideo(ctx, ffmpegBin, ffprobeBin, shortPlate, dir, 7.0, 25)
	require.NoError(t, err)
	contProbe, err := probeMediaFile(ctx, ffprobeBin, continuous)
	require.NoError(t, err)
	require.GreaterOrEqual(t, contProbe.Duration, 7.0)

	// 3. Create 2 rendered segments with intentional brightness drift (+10 luma) and 0.40s overlap,
	//    verify handoff frame extraction + luma-aligned xfade stitch + master audio remux.
	seg0 := filepath.Join(dir, "seg0.mp4")
	seg1 := filepath.Join(dir, "seg1.mp4")
	_, err = runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
		"-y", "-ss", "0", "-i", continuous, "-t", "3.70",
		"-vf", "drawbox=c=gray:t=fill",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", seg0,
	)
	require.NoError(t, err)
	_, err = runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
		"-y", "-ss", "3.30", "-i", continuous, "-t", "3.70",
		"-vf", "drawbox=c=gray:t=fill,eq=brightness=0.04",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", seg1,
	)
	require.NoError(t, err)

	handoffPNG := filepath.Join(dir, "handoff.png")
	require.NoError(t, extractHandoffFramePNG(ctx, ffmpegBin, seg0, 3.50, handoffPNG))

	windows := []dhSegmentWindow{
		{Index: 0, CoreStart: 0, CoreEnd: 3.5, Start: 0, End: 3.7, FadeInSec: 0},
		{Index: 1, CoreStart: 3.5, CoreEnd: 7.0, Start: 3.3, End: 7.0, FadeInSec: 0.40},
	}
	stitched := filepath.Join(dir, "stitched.mp4")
	require.NoError(t, stitchDigitalHumanSegments(ctx, ffmpegBin, ffprobeBin, []string{seg0, seg1}, windows, masterAudio, stitched, 25))

	outProbe, err := probeMediaFile(ctx, ffprobeBin, stitched)
	require.NoError(t, err)
	require.Equal(t, 320, outProbe.Width)
	require.Equal(t, 240, outProbe.Height)
	require.InDelta(t, 25.0, outProbe.FPS, 0.5)
	require.InDelta(t, 7.0, outProbe.Duration, 0.1)
	require.InDelta(t, 7.0, outProbe.AudioDuration, 0.1)
	require.InDelta(t, 7.0, outProbe.VideoDuration, 0.1)
	prev := measureClipBoundaryLuma(ctx, ffmpegBin, seg0, false, 3.7)
	next := measureClipBoundaryLuma(ctx, ffmpegBin, seg1, true, 3.7)
	before := measureClipBoundaryLuma(ctx, ffmpegBin, stitched, false, 3.3)
	after := measureClipBoundaryLuma(ctx, ffmpegBin, stitched, false, 4.0)
	require.True(t, prev.OK && next.OK && before.OK && after.OK)
	require.Greater(t, math.Abs(prev.YAvg-next.YAvg), 5.0)
	require.Less(t, math.Abs(before.YAvg-after.YAvg), math.Abs(prev.YAvg-next.YAvg)/2)
	verifyRecoveredFilm(t, stitched)
}

func TestDigitalHumanReconcilerModalPrivateStagingRecoveryAndLedgerSync(t *testing.T) {
	payload := []byte("modal-private-staging-mp4-bytes")
	sumHex := sha256.Sum256(payload)
	payloadSHA := hex.EncodeToString(sumHex[:])

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer modal-reconcile-tok", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/status/modal-ok":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":             "completed",
				"output_url":         "https://private-cos.example/digital-human-staging/u10/mjob-ok/output_modal_attempt2.mp4",
				"billed_sec":         120.0,
				"estimated_cost_usd": 0.16,
				"bytes":              len(payload),
				"sha256":             payloadSHA,
			})
		case "/status/modal-fail":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": "oom"})
		case "/status/modal-run":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "running"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	dhCfg := config.DefaultDigitalHumanConfig()
	dhCfg.Enabled = true
	dhCfg.ModalEnabled = true
	dhCfg.ModalEndpointURL = srvURL
	dhCfg.ModalToken = "modal-reconcile-tok"
	dhCfg.ModalMonthlyFreeBudgetUSD = 25.0

	dispatcher, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)

	repo := newFakeDHJobRepo()
	repo.monthlyCostByProvider = map[string]float64{"modal": 19.25}
	now := time.Date(2026, 12, 24, 4, 0, 0, 0, time.UTC)
	dispatcher.now = func() time.Time { return now }

	stageKey := "digital-human-staging/u10/mjob-ok/output_modal_attempt2.mp4"
	repo.jobs["mjob-ok"] = &DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "mjob-ok", PublicID: "dhv_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			NativeID: "modal-ok", Model: DigitalHumanModelLatentSyncLite,
			Seconds: 30, State: "review", UserID: 10, CreatedAt: now.Add(-15 * time.Minute),
		},
		Tier: DigitalHumanTierA1, Provider: "modal", Size: "original", StagedOutputKey: stageKey, UpdatedAt: now.Add(-5 * time.Minute),
	}
	repo.jobs["mjob-fail"] = &DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "mjob-fail", PublicID: "dhv_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			NativeID: "modal-fail", Model: DigitalHumanModelInfiniteTalkFast,
			Seconds: 30, State: "review", UserID: 10, CreatedAt: now.Add(-15 * time.Minute),
		},
		Provider: "modal", Size: "480x480", UpdatedAt: now.Add(-5 * time.Minute),
	}
	repo.jobs["mjob-run"] = &DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "mjob-run", PublicID: "dhv_cccccccccccccccccccccccccccccccc",
			NativeID: "modal-run", Model: DigitalHumanModelInfiniteTalkFast,
			Seconds: 30, State: "review", UserID: 10, CreatedAt: now.Add(-15 * time.Minute),
		},
		Provider: "modal", Size: "480x480", UpdatedAt: now.Add(-5 * time.Minute),
	}

	objStore := newFakeDHObjectStore()
	objStore.objects[stageKey] = payload

	cfg := &config.Config{DigitalHuman: dhCfg}
	gw := &OpenAIGatewayService{
		cfg:              cfg,
		usageBillingRepo: repo,
		dhNow:            func() time.Time { return now },
	}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return dispatcher })
	gw.mediaCloud = NewMediaCloudService(&dhTestMediaCloudStore{}, objStore, nil, cfg)

	// Unsigned public fetch must NOT be needed when private staging object matches.
	origFetch := dhMediaFetch
	defer func() { dhMediaFetch = origFetch }()
	dhMediaFetch = func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader("forbidden"))}, nil
	}

	sum := gw.ReconcileDigitalHumanJobsOnce(context.Background())
	require.Equal(t, 3, sum.ReviewScanned)
	require.Equal(t, 1, sum.Recovered)
	require.Equal(t, 1, sum.Refunded)
	require.Equal(t, 1, sum.StillRunning)

	require.Equal(t, "completed", repo.jobs["mjob-ok"].State)
	require.NotEmpty(t, repo.jobs["mjob-ok"].MediaObjectKey)
	require.Equal(t, "failed", repo.jobs["mjob-fail"].State)
	require.Equal(t, "review", repo.jobs["mjob-run"].State)
	require.Contains(t, objStore.deleted, stageKey, "recovered Modal staging object should be cleaned up")

	// DB monthly ledger sync must restore historical spend ($19.25) plus the newly recovered job ($0.16).
	snap := dispatcher.Snapshot()
	require.InDelta(t, 19.41, snap.ModalSpentUSD, 1e-6)
}
