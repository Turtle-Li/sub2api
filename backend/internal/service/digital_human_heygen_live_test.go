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

func heygenLiveDispatcher(t *testing.T) *DigitalHumanDispatcher {
	t.Helper()
	c := config.DefaultDigitalHumanConfig()
	c.HeyGenAPIKey = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_HEYGEN_API_KEY"))
	if c.HeyGenAPIKey == "" {
		t.Skip("DIGITAL_HUMAN_HEYGEN_API_KEY required")
	}
	c.Enabled, c.HeyGenEnabled = true, true
	c.HeyGenBaseURL = firstNonEmpty(os.Getenv("DIGITAL_HUMAN_HEYGEN_BASE_URL"), c.HeyGenBaseURL)
	c.HeyGenModel = firstNonEmpty(os.Getenv("DIGITAL_HUMAN_HEYGEN_TEST_MODEL"), os.Getenv("DIGITAL_HUMAN_HEYGEN_MODEL"), c.HeyGenModel)
	c.HeyGenMotionExpressiveness = firstNonEmpty(os.Getenv("DIGITAL_HUMAN_HEYGEN_MOTION_EXPRESSIVENESS"), c.HeyGenMotionExpressiveness)
	c.HeyGenServiceTier = firstNonEmpty(os.Getenv("DIGITAL_HUMAN_HEYGEN_SERVICE_TIER"), c.HeyGenServiceTier)
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	return d
}

func heygenTestEnv(k string) string {
	return strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_HEYGEN_TEST_" + k))
}

func heygenLiveRequest(t *testing.T) DigitalHumanRequest {
	t.Helper()
	video := heygenTestEnv("VIDEO_URL")
	image := heygenTestEnv("IMAGE_URL")
	if (video == "" && image == "") || heygenTestEnv("AUDIO_URL") == "" {
		t.Skip("require a test portrait image (or stylized reference video) and test audio")
	}
	seconds, err := strconv.Atoi(firstNonEmpty(heygenTestEnv("SECONDS"), "5"))
	require.True(t, err == nil && seconds >= DigitalHumanMinSeconds && seconds <= DigitalHumanMaxSeconds)
	kind, visual := DigitalHumanInputPortraitImage, image
	if video != "" {
		kind, visual = DigitalHumanInputPlateVideo, video
	}
	r := DigitalHumanRequest{Tier: DigitalHumanTierD1, InputKind: kind, VideoURL: visual, AudioURL: heygenTestEnv("AUDIO_URL"), AudioSeconds: seconds, Prompt: heygenTestEnv("PROMPT")}
	require.True(t, dhMediaURL(r.AudioURL) && dhMediaURL(r.VideoURL))
	return r
}

func TestHeyGenLiveAccountProbe(t *testing.T) {
	status, err := heygenLiveDispatcher(t).ProbeHeyGenAccount(t.Context())
	require.NoError(t, err)
	t.Logf("billing=%s remaining_usd=%.2f subscription_credits=%.2f", status.BillingType, status.RemainingBalanceUSD, status.SubscriptionCredits)
}

func TestHeyGenLiveEstimate(t *testing.T) {
	est, err := heygenLiveDispatcher(t).EstimateHeyGenTask(t.Context(), heygenLiveRequest(t))
	require.NoError(t, err)
	t.Logf("not_estimable=%t cost=%.4f unit=%s", est.NotEstimable, est.EstimatedCost, est.CostUnit)
}

func TestHeyGenLiveQueryTask(t *testing.T) {
	id := firstNonEmpty(heygenTestEnv("VIDEO_ID"), heygenTestEnv("TASK_ID"))
	if id == "" {
		t.Skip("DIGITAL_HUMAN_HEYGEN_TEST_VIDEO_ID required")
	}
	snap, err := heygenLiveDispatcher(t).QueryHeyGenTask(t.Context(), id)
	require.NoError(t, err)
	t.Logf("state=%s code=%s duration=%.2f output_available=%t", snap.State, snap.ErrorCode, snap.Duration, snap.OutputURL != "")
}

func TestHeyGenLiveDispatch(t *testing.T) {
	if os.Getenv("DIGITAL_HUMAN_HEYGEN_LIVE_CONFIRM") != "1" {
		t.Skip("paid generation requires DIGITAL_HUMAN_HEYGEN_LIVE_CONFIRM=1")
	}
	d := heygenLiveDispatcher(t)
	r := heygenLiveRequest(t)
	r.onSubmission = func(_, id, _ string) error {
		t.Logf("HeyGen accepted video_id=%s; query this task instead of resubmitting", id)
		return nil
	}
	start := time.Now()
	res, err := d.Dispatch(t.Context(), r)
	require.NoError(t, err)
	t.Logf("elapsed=%s billed=%.2f estimated_usd=%.4f", time.Since(start).Round(time.Millisecond), res.BilledSec, res.EstimatedCostUSD)
	if path := heygenTestEnv("SAVE_OUTPUT"); path != "" {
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
		t.Logf("saved %d bytes", n)
	}
}
