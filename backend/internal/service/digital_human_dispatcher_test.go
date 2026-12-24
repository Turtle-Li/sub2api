//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func dhTestConfig(origin string) config.DigitalHumanConfig {
	c := config.DefaultDigitalHumanConfig()
	c.Enabled = true
	c.ColabProtocolMode = "extended"
	c.ColabEnabled, c.ModalEnabled, c.RunningHubEnabled, c.PPIOEnabled, c.AI302Enabled = true, true, true, true, true
	c.ColabBaseURL, c.ModalEndpointURL, c.RunningHubBaseURL, c.PPIOEndpointURL, c.AI302BaseURL = origin, origin+"/modal", origin, origin+"/ppio", origin
	c.ColabToken, c.ModalToken, c.RunningHubAPIKey, c.PPIOAPIKey, c.AI302APIKey = "mock-colab", "mock-modal", "mock-runninghub", "mock-ppio", "mock-ai302"
	c.RunningHubWorkflowID, c.RunningHubVideoNodeID, c.RunningHubAudioNodeID, c.RunningHubPromptNodeID = "123", "1", "2", "3"
	c.RunningHubPollIntervalMillis, c.AI302PollIntervalMillis = 1, 1
	return c
}

func dhTestRequest() DigitalHumanRequest {
	return DigitalHumanRequest{
		Tier:         DigitalHumanTierB1,
		Engine:       DigitalHumanInfiniteTalk,
		VideoURL:     "https://media.example/v?private-input",
		AudioURL:     "https://media.example/a",
		OutputPutURL: "https://media.example/out.mp4?sig=1",
		Prompt:       "private-prompt",
		RequestID:    "private-request",
	}
}

func TestDigitalHumanWaterfallBudgetAndReload(t *testing.T) {
	var boots, modal atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/digital-human/lipsync":
			boots.Add(1)
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["engine"] != "infinitetalk14b" || body["gpu_tier"] != "big_only" || body["boot_timeout_seconds"] != 45.0 || body["guidance_scale"] != 1.5 || body["audio_guide_scale"] != nil || body["inference_steps"] != 6.0 || body["fps"] != 25.0 || body["lora"] != "lightx2v_i2v_r64" || body["sample_shift"] != 5.0 || body["color_correction_strength"] != 0.0 || body["smooth_anchor"] != true || body["audio_room_tone_dither"] != true || r.Header.Get("Authorization") != "Bearer mock-colab" {
				t.Error("wrong B1 payload or auth")
			}
			w.WriteHeader(503)
		case "/modal":
			modal.Add(1)
			io.WriteString(w, `{"output_url":"https://media.example/out","billed_sec":14,"infer_ms":900,"gpu_name":"G4","cold_start":true,"bytes":1024,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
		case "/task/openapi/create":
			io.WriteString(w, `{"code":0,"data":{"taskId":"rh-id"}}`)
		case "/task/openapi/status":
			io.WriteString(w, `{"code":0,"data":"SUCCESS"}`)
		case "/task/openapi/outputs":
			io.WriteString(w, `{"code":0,"data":[{"fileUrl":"https://media.example/out","fileType":"mp4"}]}`)
		case "/ppio":
			io.WriteString(w, `{"output_url":"https://media.example/out","bytes":1024,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := dhTestConfig(srv.URL)
	c.ModalRateUSDPerSec = 1
	c.ModalTimeoutSeconds = 14
	now := time.Date(2026, 1, 31, 23, 59, 59, 0, time.UTC)
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	d.now = func() time.Time { return now }
	req := dhTestRequest()
	run := func(want string) *DigitalHumanResult {
		t.Helper()
		res, err := d.Dispatch(context.Background(), req)
		require.NoError(t, err)
		require.Equal(t, want, res.Provider)
		return res
	}
	first := run("modal")
	require.Equal(t, 14.0, first.EstimatedCostUSD)
	require.True(t, first.ColdStart)
	require.Equal(t, "G4", first.GPUName)
	require.Equal(t, 900, d.Snapshot().Providers["colab_big"].CooldownRemainingSec)
	require.Contains(t, run("modal").FallbackTrace, "colab_big:COOLDOWN")
	require.Equal(t, 28.0, d.Snapshot().ModalSpentUSD)
	require.Contains(t, run("runninghub").FallbackTrace, "modal:BUDGET_EXHAUSTED")
	c.B1Providers = []string{"colab_big", "modal", "ppio", "runninghub"}
	require.NoError(t, d.ReloadConfig(c))
	c.B1Providers[2] = "invalid"
	require.Error(t, d.ReloadConfig(c))
	run("ppio")
	require.Equal(t, int32(2), modal.Load())
	require.Equal(t, int32(1), boots.Load())
	now = now.Add(time.Second)
	require.Equal(t, 28.0, d.Snapshot().ModalRemainingUSD)
	run("modal")
	now = now.Add(15 * time.Minute)
	run("modal")
	require.Equal(t, int32(2), boots.Load())
	req.ProviderOverride = "colab_l4"
	_, err = d.Dispatch(context.Background(), req)
	require.Error(t, err)
	require.Equal(t, int32(2), boots.Load())
}

func TestDigitalHumanConcurrentDispatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/digital-human/lipsync" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if (body["engine"] == "latentsync16") != (body["gpu_tier"] == "any") {
				t.Error("tier mismatch")
			}
			w.WriteHeader(503)
			return
		}
		io.WriteString(w, `{"output_url":"https://media.example/out","billed_sec":1,"bytes":1024,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	}))
	defer srv.Close()
	c := dhTestConfig(srv.URL)
	c.ModalMonthlyFreeBudgetUSD = 1000
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := dhTestRequest()
			if i%2 == 0 {
				req.Tier, req.Engine = DigitalHumanTierA1, DigitalHumanLatentSync
			}
			if i%7 == 0 {
				if d.ReloadConfig(c) != nil {
					t.Error("reload")
				}
			}
			d.Snapshot()
			if _, err := d.Dispatch(context.Background(), req); err != nil {
				t.Error(err)
			}
			d.Snapshot()
		}()
	}
	wg.Wait()
	snap := d.Snapshot()
	require.Equal(t, 0, snap.Providers["modal"].InFlight)
	require.EqualValues(t, 64, snap.Providers["modal"].Completed)
	require.InDelta(t, 32*dhModalL4RateUSDPerSec+32*c.ModalRateUSDPerSec, snap.ModalSpentUSD, 1e-8)
	require.Len(t, snap.RecentEvents, dhEventCapacity)
}

func TestDigitalHumanOpsOverview(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/modal" {
			io.WriteString(w, `{"output_url":"https://media.example/out?private-output","billed_sec":10,"bytes":1024,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
			return
		}
		w.WriteHeader(503)
		io.WriteString(w, `{"code":"mock-colab"}`)
	}))
	defer srv.Close()
	for _, enabled := range []bool{false, true} {
		c := dhTestConfig(srv.URL)
		c.Enabled = enabled
		s := &OpsService{cfg: &config.Config{DigitalHuman: c}}
		if enabled {
			s.DigitalHumanDispatcher().SetModalLedgerSync(func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
				return DigitalHumanMonthlyLedgerSnapshot{}, nil
			})
			_, err := s.DigitalHumanDispatcher().Dispatch(context.Background(), dhTestRequest())
			require.NoError(t, err)
		}
		view, err := s.GetDispatchOverview(context.Background(), "1h")
		require.NoError(t, err)
		data, err := json.Marshal(view)
		require.NoError(t, err)
		require.Equal(t, enabled, strings.Contains(string(data), `"digital_human"`))
		for _, s := range []string{"private-", "mock-", srv.URL} {
			require.False(t, strings.Contains(string(data), s))
		}
		if enabled {
			require.Positive(t, view.DigitalHuman.Providers["colab_big"].CooldownRemainingSec)
			require.NotEmpty(t, view.DigitalHuman.RecentEvents)
			require.InDelta(t, 28-10*c.ModalRateUSDPerSec, view.DigitalHuman.ModalRemainingUSD, 1e-8)
		}
	}
}
