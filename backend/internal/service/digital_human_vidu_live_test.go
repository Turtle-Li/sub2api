//go:build manual

package service

import (
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func viduLiveDispatcher(t *testing.T) *DigitalHumanDispatcher {
	t.Helper()
	c := config.DefaultDigitalHumanConfig()
	c.ViduAPIKey = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_VIDU_API_KEY"))
	if c.ViduAPIKey == "" {
		t.Skip("DIGITAL_HUMAN_VIDU_API_KEY required")
	}
	c.Enabled, c.ViduEnabled = true, true
	c.ViduBaseURL = firstNonEmpty(os.Getenv("DIGITAL_HUMAN_VIDU_BASE_URL"), c.ViduBaseURL)
	c.ViduModel = firstNonEmpty(os.Getenv("DIGITAL_HUMAN_VIDU_TEST_MODEL"), os.Getenv("DIGITAL_HUMAN_VIDU_MODEL"), c.ViduModel)
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	return d
}

func TestViduLiveAccountProbe(t *testing.T) {
	status, err := viduLiveDispatcher(t).ProbeViduAccount(t.Context())
	require.NoError(t, err)
	t.Logf("Vidu credits=%.2f/%.2f packages=%d max_concurrency=%d", status.TotalRemainCredits, status.TotalCreditAmount, status.PackageCount, status.MaxConcurrency)
}

func TestViduLiveQueryTask(t *testing.T) {
	id := strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_VIDU_TEST_TASK_ID"))
	if id == "" {
		t.Skip("DIGITAL_HUMAN_VIDU_TEST_TASK_ID required")
	}
	snap, err := viduLiveDispatcher(t).QueryViduTask(t.Context(), id)
	require.NoError(t, err)
	t.Logf("Vidu task_id=%s state=%s code=%s credits=%.2f output_available=%t", snap.TaskID, snap.State, snap.ErrorCode, snap.Credits, snap.OutputURL != "")
}

func TestViduLiveDispatch(t *testing.T) {
	if os.Getenv("DIGITAL_HUMAN_VIDU_LIVE_CONFIRM") != "1" {
		t.Skip("paid generation requires DIGITAL_HUMAN_VIDU_LIVE_CONFIRM=1")
	}
	d := viduLiveDispatcher(t)
	get := func(k string) string { return strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_VIDU_TEST_" + k)) }
	seconds, err := strconv.Atoi(firstNonEmpty(get("SECONDS"), "5"))
	require.NoError(t, err)
	require.True(t, seconds >= DigitalHumanMinSeconds && seconds <= DigitalHumanMaxSeconds)
	r := DigitalHumanRequest{Tier: DigitalHumanTierC1, InputKind: DigitalHumanInputPortraitImage, VideoURL: get("IMAGE_URL"), AudioURL: get("AUDIO_URL"), AudioSeconds: seconds, Prompt: get("PROMPT"), TargetSize: get("RESOLUTION")}
	require.True(t, dhMediaURL(r.VideoURL) && dhMediaURL(r.AudioURL), "provide HTTPS DIGITAL_HUMAN_VIDU_TEST_IMAGE_URL and DIGITAL_HUMAN_VIDU_TEST_AUDIO_URL")
	r.onSubmission = func(_, id, _ string) error {
		t.Logf("Vidu accepted task_id=%s; query this task instead of resubmitting", id)
		return nil
	}
	start := time.Now()
	res, err := d.Dispatch(t.Context(), r)
	require.NoError(t, err)
	t.Logf("Vidu elapsed=%s task_id=%s estimated_cost_cny=%.4f", time.Since(start).Round(time.Millisecond), res.ExternalJobID, res.EstimatedCostCNY)
	if path := get("SAVE_OUTPUT"); path != "" {
		ctx, cancel := context.WithTimeout(t.Context(), digitalHumanOutputFetchTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.OutputURL, nil)
		if err != nil {
			t.Fatal("invalid output URL")
		}
		resp, err := dhMediaFetch(req)
		if err != nil {
			t.Fatal("output download failed; query existing task")
		}
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		require.NoError(t, err)
		n, copyErr := io.Copy(file, io.LimitReader(resp.Body, digitalHumanOutputDownloadMaxBytes+1))
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil || n <= 0 || n > digitalHumanOutputDownloadMaxBytes {
			_ = os.Remove(path)
			t.Fatal("incomplete or oversized output; query existing task")
		}
		t.Logf("saved %d bytes to %s", n, path)
	}
}
