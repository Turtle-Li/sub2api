//go:build manual

package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func runningHubLiveConfigFromEnv(t *testing.T) config.DigitalHumanConfig {
	t.Helper()
	apiKey := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_API_KEY"))
	if apiKey == "" {
		t.Skip("DIGITAL_HUMAN_RUNNINGHUB_API_KEY is required")
	}
	c := config.DefaultDigitalHumanConfig()
	c.Enabled = true
	c.RunningHubEnabled = true
	c.RunningHubAPIKey = apiKey
	if v := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_BASE_URL")); v != "" {
		c.RunningHubBaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_API_MODE")); v != "" {
		c.RunningHubAPIMode = v
	}
	if v := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TARGET_TYPE")); v != "" {
		c.RunningHubTargetType = v
	}
	c.RunningHubUploadMedia = strings.EqualFold(strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_UPLOAD_MEDIA")), "true")
	if v := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_INSTANCE_TYPE")); v != "" {
		c.RunningHubInstanceType = v
	}
	c.RunningHubWorkflowID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_WORKFLOW_ID"))
	c.RunningHubFastWorkflowID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_FAST_WORKFLOW_ID"))
	c.RunningHubImageWorkflowID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_WORKFLOW_ID"))
	c.RunningHubFastImageWorkflowID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_FAST_IMAGE_WORKFLOW_ID"))
	c.RunningHubA1WorkflowID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_A1_WORKFLOW_ID"))
	c.RunningHubVideoNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_VIDEO_NODE_ID"))
	c.RunningHubImageNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_NODE_ID"))
	c.RunningHubAudioNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_AUDIO_NODE_ID"))
	c.RunningHubImageAudioNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_AUDIO_NODE_ID"))
	c.RunningHubPromptNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_PROMPT_NODE_ID"))
	c.RunningHubImagePromptNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_PROMPT_NODE_ID"))
	c.RunningHubWidthNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_WIDTH_NODE_ID"))
	c.RunningHubHeightNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_HEIGHT_NODE_ID"))
	c.RunningHubImageWidthNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_WIDTH_NODE_ID"))
	c.RunningHubImageHeightNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_HEIGHT_NODE_ID"))
	c.RunningHubStepsNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_STEPS_NODE_ID"))
	c.RunningHubImageStepsNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_STEPS_NODE_ID"))
	c.RunningHubCropModeNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_CROP_MODE_NODE_ID"))
	c.RunningHubAudioScaleNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_AUDIO_SCALE_NODE_ID"))
	c.RunningHubImageAudioScaleNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_IMAGE_AUDIO_SCALE_NODE_ID"))
	c.RunningHubFPSNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_FPS_NODE_ID"))
	c.RunningHubA1VideoNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_A1_VIDEO_NODE_ID"))
	c.RunningHubA1AudioNodeID = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_A1_AUDIO_NODE_ID"))
	c.A1Providers = []string{"runninghub"}
	c.B1Providers = []string{"runninghub"}
	return c
}

// TestRunningHubLiveAccountProbe performs a ZERO-COST connectivity & balance probe.
// Run manually:
//
//	DIGITAL_HUMAN_RUNNINGHUB_API_KEY=... go test -tags=manual -v -run TestRunningHubLiveAccountProbe ./internal/service
func TestRunningHubLiveAccountProbe(t *testing.T) {
	c := runningHubLiveConfigFromEnv(t)
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := d.ProbeRunningHubAccount(ctx)
	require.NoError(t, err)
	t.Logf("RunningHub account OK: remainCoins=%s remainPoint=%s remainMoney=%s %s currentTaskCounts=%s apiType=%s",
		st.RemainCoins, st.RemainPoint, st.RemainMoney, st.Currency, st.CurrentTaskCounts, st.APIType)
}

// TestRunningHubLiveDispatch runs ONE real billable RunningHub generation job.
// Requires explicit DIGITAL_HUMAN_RUNNINGHUB_LIVE_CONFIRM=1 plus visual/audio URLs or local file paths.
func TestRunningHubLiveDispatch(t *testing.T) {
	if strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_LIVE_CONFIRM")) != "1" {
		t.Skip("set DIGITAL_HUMAN_RUNNINGHUB_LIVE_CONFIRM=1 to run a real billable RunningHub task")
	}
	visualURL := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_VISUAL_URL"))
	audioURL := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_AUDIO_URL"))
	visualFile := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_VISUAL_FILE"))
	audioFile := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_AUDIO_FILE"))

	if visualFile != "" || audioFile != "" {
		files := map[string]string{}
		if visualFile != "" {
			files["/"+filepath.Base(visualFile)] = visualFile
		}
		if audioFile != "" {
			files["/"+filepath.Base(audioFile)] = audioFile
		}
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := files[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, p)
		}))
		defer srv.Close()

		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pool.AddCert(srv.Certificate())
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		origClient := dhClient
		dhClient = &http.Client{
			Transport:     tr,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		defer func() { dhClient = origClient }()

		if visualFile != "" {
			visualURL = srv.URL + "/" + filepath.Base(visualFile)
		}
		if audioFile != "" {
			audioURL = srv.URL + "/" + filepath.Base(audioFile)
		}
	}

	require.NotEmpty(t, visualURL, "DIGITAL_HUMAN_RUNNINGHUB_TEST_VISUAL_URL or _FILE is required")
	require.NotEmpty(t, audioURL, "DIGITAL_HUMAN_RUNNINGHUB_TEST_AUDIO_URL or _FILE is required")

	c := runningHubLiveConfigFromEnv(t)
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)

	tier := DigitalHumanTier(strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_TIER")))
	if tier == "" {
		tier = DigitalHumanTierB1Fast
	}
	inputKind := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_INPUT_KIND"))
	if inputKind == "" {
		inputKind = DigitalHumanInputPlateVideo
	}
	req := DigitalHumanRequest{
		Tier:       tier,
		InputKind:  inputKind,
		VideoURL:   visualURL,
		AudioURL:   audioURL,
		Prompt:     strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_PROMPT")),
		TargetSize: strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_SIZE")),
		CropMode:   strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_CROP_MODE")),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	start := time.Now()
	res, err := d.Dispatch(ctx, req)
	require.NoError(t, err)
	require.NotEmpty(t, res.OutputURL)
	t.Logf("RunningHub dispatch OK in %s: provider=%s job=%s output=%s", time.Since(start).Round(time.Second), res.Provider, res.ExternalJobID, res.OutputURL)

	if savePath := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_TEST_SAVE_OUTPUT")); savePath != "" {
		resp, err := http.Get(res.OutputURL)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(savePath, raw, 0o644))
		t.Logf("Saved output MP4 to %s (%d bytes)", savePath, len(raw))
	}
}
