//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestDigitalHumanStrictRunningHubSnapshots(t *testing.T) {
	for _, tc := range []struct {
		mode, body string
		want       RunningHubTaskState
	}{
		{"v2", `{"status":"SUCCESS","results":[{"taskId":"other","url":"https://media.example/out.mp4"}]}`, RunningHubTaskStateUnknown},
		{"v2", `{"taskId":"other","data":{"taskId":"task","status":"FAILED"}}`, RunningHubTaskStateUnknown},
		{"v2", `{"taskId":"task","data":{"taskId":"other","status":"FAILED"}}`, RunningHubTaskStateUnknown},
		{"v2", `{"status":"SUCCESS","errorCode":"0","results":[{"url":"https://media.example/video.mp4"}]}`, RunningHubTaskStateSuccess},
		{"v2", `{"status":"SUCCESS","errorCode":"805","results":[{"url":"https://media.example/video.mp4"}]}`, RunningHubTaskStateUnknown},
		{"v2", `{"status":"SUCCESS","errorCode":"0"}`, RunningHubTaskStateUnknown},
		{"v2", `{"status":"FAILED","errorCode":"1504"}`, RunningHubTaskStateUnknown},
		{"v2", `{"code":805,"status":"FAILED"}`, RunningHubTaskStateUnknown},
		{"v2", `{"code":1504}`, RunningHubTaskStateUnknown},
		{"v2", `{"code":1006,"status":"RUNNING"}`, RunningHubTaskStateUnknown},
		{"v2", `{"code":1006,"results":[{"url":"https://media.example/out.mp4"}]}`, RunningHubTaskStateUnknown},
		{"v2", `{"code":1006}`, RunningHubTaskStateFailed},
		{"v2", `{"status":"FAILED","data":{"status":"SUCCESS"}}`, RunningHubTaskStateUnknown},
		{"v2", `{"status":"ERROR"}`, RunningHubTaskStateUnknown},
		{"v2", `{"status":"TIMED_OUT"}`, RunningHubTaskStateFailed},
		{"v1", `{"code":805}`, RunningHubTaskStateUnknown},
		{"v1", `{"code":1504}`, RunningHubTaskStateUnknown},
		{"v1", `{"code":1006,"data":"SUCCESS"}`, RunningHubTaskStateUnknown},
		{"v1", `{"code":1006}`, RunningHubTaskStateFailed},
		{"v1", `{"data":"FAILED","taskId":"other"}`, RunningHubTaskStateUnknown},
		{"v1", `{"code":0,"data":"CANCELLED"}`, RunningHubTaskStateFailed},
	} {
		t.Run(tc.mode+tc.body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, tc.body) }))
			defer srv.Close()
			c := dhTestConfig(srv.URL)
			c.RunningHubAPIMode = tc.mode
			d, err := NewDigitalHumanDispatcher(c)
			require.NoError(t, err)
			snap, err := d.QueryRunningHubTask(context.Background(), "task")
			require.NoError(t, err)
			require.Equal(t, tc.want, snap.State)
		})
	}
}

func TestDigitalHumanSubmissionRecordedBeforeFirstPoll(t *testing.T) {
	for _, mode := range []string{"v1", "v2"} {
		t.Run(mode, func(t *testing.T) {
			var recorded, polls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/create") || strings.Contains(r.URL.Path, "/run/") {
					_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"receipt"}}`)
					return
				}
				polls.Add(1)
				if recorded.Load() != 1 {
					t.Error("poll before durable receipt")
				}
				switch {
				case strings.HasSuffix(r.URL.Path, "/status"):
					_, _ = io.WriteString(w, `{"code":0,"data":"SUCCESS"}`)
				case strings.HasSuffix(r.URL.Path, "/outputs"):
					_, _ = io.WriteString(w, `{"code":0,"data":[{"fileUrl":"https://example.com/video.mp4"}]}`)
				default:
					_, _ = io.WriteString(w, `{"status":"SUCCESS","results":[{"url":"https://example.com/video.mp4"}]}`)
				}
			}))
			defer srv.Close()
			c := dhTestConfig(srv.URL)
			c.RunningHubAPIMode = mode
			c.B1Providers = []string{"runninghub"}
			d, err := NewDigitalHumanDispatcher(c)
			require.NoError(t, err)
			req := dhTestRequest()
			req.onSubmission = func(provider, id, _ string) error {
				require.Equal(t, "runninghub", provider)
				require.Equal(t, "receipt", id)
				recorded.Add(1)
				return nil
			}
			_, err = d.Dispatch(context.Background(), req)
			require.NoError(t, err)
			require.Equal(t, int32(1), recorded.Load())
			require.Positive(t, polls.Load())
			previous := polls.Load()
			req.onSubmission = func(string, string, string) error { return errors.New("ledger unavailable") }
			_, err = d.Dispatch(context.Background(), req)
			var de *DigitalHumanError
			require.ErrorAs(t, err, &de)
			require.True(t, de.UncertainPaidSubmission)
			require.Equal(t, previous, polls.Load())
		})
	}
}

func TestDigitalHumanColabReloadAndDynamicSecret(t *testing.T) {
	c := config.DefaultDigitalHumanConfig()
	c.Enabled = true
	c.ColabEnabled = true
	up := config.ImageUpscaleConfig{ColabBaseURL: "https://compute.example", ColabTokenVaultRef: "vault://secret/data/test-colab#token"}
	d, err := NewDigitalHumanDispatcher(c, up)
	require.NoError(t, err)
	require.NoError(t, d.ReloadConfig(c))
	require.Equal(t, up.ColabTokenVaultRef, d.Config().ColabTokenVaultRef)
	other := d.Config()
	other.ColabBaseURL = "https://isolated.example"
	require.NoError(t, d.ReloadConfig(other))
	require.Empty(t, d.Config().ColabTokenVaultRef)
	a := &dhAdapter{cfg: &c, name: "colab_l4"}
	require.Empty(t, a.safeID("job-ephemeral-value", "ephemeral-value"))
	require.Equal(t, "ok", a.safeID("ok", "ephemeral-value"))
	for _, r := range []DigitalHumanRequest{{TargetSize: "480x480", OutputPutURL: "https://media.example/put"}, {CropMode: "avatar_square", OutputPutURL: "https://media.example/put"}} {
		_, err := a.colab(context.Background(), r)
		var de *DigitalHumanError
		require.ErrorAs(t, err, &de)
		require.Equal(t, "UNSUPPORTED_INPUT", de.Code)
		require.Zero(t, de.CooldownHint)
		require.True(t, de.RetryableNextProvider)
	}
}

func TestDigitalHumanSegmentParentNeverSettlesSingleReceipt(t *testing.T) {
	var queries atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries.Add(1)
		_, _ = io.WriteString(w, `{"status":"FAILED"}`)
	}))
	defer srv.Close()
	c := dhTestConfig(srv.URL)
	c.RunningHubAPIMode = "v2"
	c.RunningHubLowCoinsThreshold = 0
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	repo := newFakeDHJobRepo()
	gw := &OpenAIGatewayService{cfg: &config.Config{DigitalHuman: c}, usageBillingRepo: repo}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d })
	gw.SetDigitalHumanAlertSender(&recordingFeishuSender{})
	for _, id := range []string{"segmented", "legacy"} {
		j := &DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: id, PublicID: id, UserID: 1, State: "review", NativeID: "wrong-parent", Seconds: 90}, Provider: "runninghub"}
		repo.jobs[id] = j
	}
	repo.jobs["segmented"].IsSegmented = true
	repo.jobs["segmented"].Seconds = 50
	repo.segments = map[string][]DigitalHumanSegment{"segmented": {{Index: 0, Provider: "runninghub", NativeID: "part1", State: "staged", BilledSec: 35}, {Index: 1, Provider: "runninghub", NativeID: "part2", State: "review"}}}
	summary := gw.ReconcileDigitalHumanJobsOnce(context.Background())
	require.Zero(t, summary.Recovered)
	require.Zero(t, summary.Refunded)
	require.Equal(t, 2, summary.AlertsSent)
	require.Equal(t, int32(1), queries.Load())
	require.Equal(t, "failed", repo.segments["segmented"][1].State)
	require.Equal(t, "review", repo.jobs["segmented"].State)
	require.Equal(t, "review", repo.jobs["legacy"].State)
}

type dhCASStore struct {
	dhTestMediaCloudStore
	winner *VideoStudioArchiveMetadata
}

func (s *dhCASStore) SaveVideoStudioArchive(_ context.Context, m VideoStudioArchiveMetadata) (bool, error) {
	if s.winner != nil {
		return false, nil
	}
	s.winner = &m
	return true, nil
}
func (s *dhCASStore) ExistingDigitalHumanArchive(context.Context, VideoStudioJob) (*VideoStudioArchiveMetadata, error) {
	return s.winner, nil
}
func TestDigitalHumanArchiveCASRecovery(t *testing.T) {
	ctx := context.Background()
	store := &dhCASStore{}
	objects := newFakeDHObjectStore()
	cloud := NewMediaCloudService(store, objects, nil, &config.Config{})
	j := VideoStudioJob{ID: "job", UserID: 1, Receipt: "dhv_test", Lane: VideoLaneDigitalHuman}
	file, err := os.CreateTemp(t.TempDir(), "film-*")
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	_, err = file.WriteString("film")
	require.NoError(t, err)
	save := func() (*VideoStudioArchiveMetadata, error) {
		return cloud.ArchiveVideoWithProbe(ctx, j, file, 4, "video/mp4", nil, nil)
	}
	first, err := save()
	require.NoError(t, err)
	second, err := save()
	require.NoError(t, err)
	require.Equal(t, first.MediaObjectKey, second.MediaObjectKey)
	require.Len(t, objects.objects, 1)
	j.Receipt = "mismatch"
	_, err = save()
	require.Error(t, err)
	j.Receipt = "dhv_test"
	objects.objects[first.MediaObjectKey] = []byte("fake")
	_, err = save()
	require.Error(t, err)
	gw := &OpenAIGatewayService{}
	_, err = gw.archiveDigitalHumanResult(ctx, DigitalHumanVideoJob{}, &DigitalHumanResult{OutputURL: "https://example.com/preview.mp4"}, "")
	require.ErrorIs(t, err, ErrMediaCloudUnavailable)
}

func TestDigitalHumanMediaBoundsAndTimeouts(t *testing.T) {
	for _, bad := range []float64{0, math.NaN(), math.Inf(1), 61.001, 180} {
		require.Error(t, validateDHDuration(bad, 61))
	}
	require.NoError(t, validateDHDuration(180.25, 180))
	require.Error(t, validateDHDuration(180.251, 180))
	for _, u := range []string{"http://public.example/input", "https://localhost/a", "https://127.0.0.1/a", "https://[::1]/a", "https://169.254.169.254/test"} {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		require.NoError(t, err)
		_, err = dhMediaFetch(req)
		require.Error(t, err)
	}
	gw := &OpenAIGatewayService{cfg: &config.Config{DigitalHuman: config.DefaultDigitalHumanConfig()}}
	require.Greater(t, gw.digitalHumanExecuteTimeout(180, DigitalHumanInputPortraitImage), 315*time.Minute)
	require.Greater(t, gw.digitalHumanExecuteTimeout(180, DigitalHumanInputPlateVideo), 195*time.Minute)
	require.Len(t, planDigitalHumanSegments(180.25, nil, 30, .4, 25, true, false), 6)
	for _, duration := range []float64{8.3, 61, 91.3, 180.25} {
		for _, win := range planDigitalHumanSegments(duration, nil, 40, .4, 25, false, true) {
			frames := (win.End - win.Start) * 25
			require.InDelta(t, math.Round(frames/16)*16, frames, 1e-6)
		}
	}
	require.InDelta(t, .2, planDigitalHumanSegments(90, nil, 40, .4, 25, true, false)[1].FadeInSec, 1e-6)
}

func TestDigitalHumanRejectsUnderdeclaredAudioBeforePaidDispatch(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("unexpected paid dispatch"); w.WriteHeader(400) }))
	defer srv.Close()
	c := dhTestConfig(srv.URL)
	cfg := &config.Config{DigitalHuman: c}
	objects := newFakeDHObjectStore()
	repo := newFakeDHJobRepo()
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	gw := &OpenAIGatewayService{cfg: cfg, mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, objects, nil, cfg)}
	job := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "test", UserID: 1, Seconds: 61, State: "pending"}}
	repo.jobs[job.ID] = &job
	key := "digital-human-staging/u1/test/audio.wav"
	objects.objects[key] = makeTestWAV(62)
	req := dhTestRequest()
	req.audioStageKey = key
	gw.executeDigitalHumanJob(repo, d, job, req, "", []string{key})
	require.Equal(t, "failed", job.State)
	require.Empty(t, d.Snapshot().RecentEvents)
	require.Empty(t, objects.objects)
}

func TestDigitalHumanRealFFmpegBoundedReverse(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "plate.mp4")
	ctx := context.Background()
	_, err := runFFmpegCmd(ctx, "ffmpeg", time.Minute, "-y", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=6.4", "-c:v", "libx264", src)
	require.NoError(t, err)
	out, err := prepareContinuousPlateVideo(ctx, "ffmpeg", "ffprobe", src, dir, 9, 25, "480x480")
	require.NoError(t, err)
	probe, err := probeMediaFile(ctx, "ffprobe", out)
	require.NoError(t, err)
	require.Equal(t, 480, probe.Width)
	require.Equal(t, 480, probe.Height)
	parts, err := filepath.Glob(filepath.Join(dir, "rev_*.mp4"))
	require.NoError(t, err)
	require.Len(t, parts, 3)
	for _, p := range parts {
		pr, err := probeMediaFile(ctx, "ffprobe", p)
		require.NoError(t, err)
		require.LessOrEqual(t, pr.Duration, 3.0)
	}
}

func verifyRecoveredFilm(t *testing.T, film string) {
	t.Helper()
	ctx := context.Background()
	objects := newFakeDHObjectStore()
	store := &dhCASStore{}
	gw := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(store, objects, nil, &config.Config{})}
	repo := newFakeDHJobRepo()
	key := "digital-human-staging/u1/parent/stitched_test.mp4"
	data, err := os.ReadFile(film)
	require.NoError(t, err)
	objects.objects[key] = data
	j := &DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "parent", PublicID: "dhv_test", UserID: 1, Seconds: 7, State: "review"}, Provider: "segmented", IsSegmented: true, StitchedStageKey: key, MasterDurationMS: 7000, Size: "320x240"}
	repo.jobs[j.ID] = j
	repo.segments = map[string][]DigitalHumanSegment{j.ID: {{State: "staged", BilledSec: 3.7}, {Index: 1, State: "staged", BilledSec: 3.7}}}
	bad := *j
	bad.Size = "480x480"
	_, err = gw.archiveDigitalHumanResult(ctx, bad, nil, key)
	require.Error(t, err)
	bad = *j
	bad.MasterDurationMS = 6000
	_, err = gw.archiveDigitalHumanResult(ctx, bad, nil, key)
	require.Error(t, err)
	require.Nil(t, store.winner)
	var summary DigitalHumanReconcileSummary
	gw.reconcileDHSegments(ctx, repo, nil, j, &summary)
	require.Equal(t, 1, summary.Recovered)
	require.Equal(t, "completed", j.State)
	require.InDelta(t, 7.4, j.BilledSec, 1e-5)
	require.NotEmpty(t, j.MediaObjectKey)
	_, err = gw.archiveDigitalHumanResult(ctx, bad, nil, key)
	require.Error(t, err, "recovered CAS winner must also match the master")
}

func TestDigitalHumanBalanceFailureDoesNotThrottleRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(500)
			return
		}
		_, _ = io.WriteString(w, `{"code":0,"data":{"remainCoins":"333","currentTaskCounts":"1"}}`)
	}))
	defer srv.Close()
	cfg := dhTestConfig(srv.URL)
	cfg.RunningHubLowCoinsThreshold = 200
	d, err := NewDigitalHumanDispatcher(cfg)
	require.NoError(t, err)
	gw := &OpenAIGatewayService{}
	now := time.Now()
	for i, want := range []bool{false, true, false} {
		var summary DigitalHumanReconcileSummary
		gw.checkRunningHubCoinsIfDue(context.Background(), d, now.Add(time.Duration(i)*time.Second), &summary)
		require.Equal(t, want, summary.CoinChecked)
	}
	require.EqualValues(t, 2, calls.Load())
}

func TestDigitalHumanUsageWeightedSeconds(t *testing.T) {
	cfg := &config.Config{DigitalHuman: config.DefaultDigitalHumanConfig()}
	gw := &OpenAIGatewayService{cfg: cfg, billingService: &BillingService{cfg: cfg}}
	cost := func(n int) float64 {
		return gw.calculateOpenAIVideoCost(context.Background(), DigitalHumanModelInfiniteTalkFast, &APIKey{Group: &Group{}}, &OpenAIForwardResult{VideoCount: 1, VideoDurationSeconds: n, VideoResolution: "480p"}, 1).ActualCost
	}
	base := cost(60)
	require.Positive(t, base)
	for n, sec := range map[int]float64{60: 60, 61: 61.25, 90: 97.5, 180: 210} {
		require.InDelta(t, sec, 60*cost(n)/base, 1e-5)
	}
	cfg.DigitalHuman.LongClipSurchargeMultiplier = 1
	require.InDelta(t, 3*base, cost(180), 1e-6)
}

func TestDigitalHumanI2VPartialFailureKeepsPaidSegment(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "first.mp4")
	_, err := runFFmpegCmd(ctx, "ffmpeg", time.Minute, "-y", "-f", "lavfi", "-i", "color=c=gray:s=160x160:d=32:r=25", "-c:v", "libx264", "-preset", "ultrafast", file)
	require.NoError(t, err)
	fileBytes, err := os.ReadFile(file)
	require.NoError(t, err)
	fileSum := sha256.Sum256(fileBytes)
	fileSHA := hex.EncodeToString(fileSum[:])
	objects := newFakeDHObjectStore()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if calls.Add(1) == 1 {
			if putURL, ok := body["output_put_url"].(string); ok && putURL != "" {
				if key := strings.TrimPrefix(strings.SplitN(putURL, "?", 2)[0], "https://signed.example.com/"); key != "" {
					objects.mu.Lock()
					objects.objects[key] = append([]byte(nil), fileBytes...)
					objects.mu.Unlock()
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output_url":         "https://media.example/first.mp4",
				"billed_sec":         31,
				"estimated_cost_usd": 0.34,
				"bytes":              len(fileBytes),
				"sha256":             fileSHA,
			})
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	cfg := &config.Config{DigitalHuman: dhTestConfig(srv.URL)}
	cfg.DigitalHuman.RunningHubEnabled = false
	cfg.DigitalHuman.ColabEnabled = false
	cfg.DigitalHuman.AI302Enabled = false
	cfg.DigitalHuman.PPIOEnabled = false
	d, err := NewDigitalHumanDispatcher(cfg.DigitalHuman)
	require.NoError(t, err)
	prev := dhMediaFetch
	defer func() { dhMediaFetch = prev }()
	dhMediaFetch = func(*http.Request) (*http.Response, error) {
		f, err := os.Open(file)
		return &http.Response{StatusCode: 200, Body: f}, err
	}
	gw := &OpenAIGatewayService{cfg: cfg, mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, objects, nil, cfg)}
	repo := newFakeDHJobRepo()
	j := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "parent", UserID: 1, Seconds: 61, State: "pending"}, InputKind: DigitalHumanInputPortraitImage}
	repo.jobs[j.ID] = &j
	req := dhTestRequest()
	req.InputKind = j.InputKind
	req.audioStageKey = "digital-human-staging/u1/parent/audio.wav"
	objects.objects[req.audioStageKey] = makeTestWAV(61)
	gw.executeDigitalHumanJob(repo, d, j, req, "", []string{req.audioStageKey})
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, "review", j.State)
	require.Empty(t, j.NativeID)
	segs := repo.segments[j.ID]
	require.Len(t, segs, 2)
	require.Equal(t, "staged", segs[0].State)
	require.Equal(t, 31.0, segs[0].BilledSec)
	require.Positive(t, segs[0].EstimatedCostUSD)
	require.NotEmpty(t, objects.objects[segs[0].StagedOutputKey])
	require.NotEmpty(t, objects.objects[req.audioStageKey])
}
