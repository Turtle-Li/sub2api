//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDigitalHumanAcceptedPaidJobNeverReplayed(t *testing.T) {
	for _, tc := range []struct {
		name, submit, receipt, poll, auth string
		status                            int
	}{
		{"runninghub", "/task/openapi/create", `{"code":0,"data":{"taskId":"job-1"}}`, "/task/openapi/status", "", 200},
		{"modal", "/modal", `{"job_id":"job-1","status":"queued","status_url":"/status/job-1"}`, "/status/job-1", "Bearer mock-modal", 202},
		{"ppio", "/ppio", `{"task_id":"job-1","status_url":"/jobs/job-1"}`, "/jobs/job-1", "Bearer mock-ppio", 202},
		{"ai302", "/ws/api/v3/wavespeed-ai/infinitetalk-fast/video-to-video", `{"code":200,"data":{"id":"job-1","status":"created"}}`, "/ws/api/v3/predictions/job-1/result", "Bearer mock-ai302", 200},
	} {
		for _, mode := range []string{"503", "cancel", "success"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				var submits, polls, other atomic.Int32
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != tc.auth {
						t.Error("unexpected authorization")
					}
					switch r.URL.Path {
					case tc.submit:
						submits.Add(1)
						if r.Method != "POST" {
							t.Error("submit method")
						}
						if tc.name == "runninghub" {
							var body struct {
								APIKey, WorkflowID, InstanceType string
								NodeInfoList                     []struct{ NodeID, FieldName, FieldValue string }
							}
							if json.NewDecoder(r.Body).Decode(&body) != nil || body.APIKey != "mock-runninghub" || body.WorkflowID != "123" || body.InstanceType != "" || len(body.NodeInfoList) != 3 || body.NodeInfoList[0].FieldValue != dhTestRequest().VideoURL || body.NodeInfoList[1].FieldName != "audio" || body.NodeInfoList[2].NodeID != "3" {
								t.Error("workflow overrides missing")
							}
						}
						w.WriteHeader(tc.status)
						io.WriteString(w, tc.receipt)
					case tc.poll:
						polls.Add(1)
						if (tc.name == "runninghub") != (r.Method == "POST") {
							t.Error("poll method")
						}
						switch mode {
						case "cancel":
							cancel()
							return
						case "503":
							w.WriteHeader(503)
							io.WriteString(w, `{"message":"private-error mock-ppio"}`)
							return
						}
						switch tc.name {
						case "runninghub":
							io.WriteString(w, `{"code":0,"data":"SUCCESS"}`)
						case "modal":
							io.WriteString(w, `{"status":"completed","output_url":"https://media.example/out","billed_sec":12.5}`)
						case "ppio":
							io.WriteString(w, `{"output_url":"https://media.example/out"}`)
						case "ai302":
							io.WriteString(w, `{"code":200,"data":{"id":"job-1","status":"completed","outputs":["https://media.example/out"]}}`)
						}
					case "/task/openapi/outputs":
						io.WriteString(w, `{"code":0,"data":[{"fileUrl":"https://media.example/out","fileType":"mp4"}]}`)
					default:
						other.Add(1)
						w.WriteHeader(400)
					}
				}))
				defer srv.Close()
				c := dhTestConfig(srv.URL)
				c.B1Providers = []string{tc.name, "modal"}
				if tc.name == "modal" {
					c.B1Providers = []string{"modal", "ppio"}
				}
				d, err := NewDigitalHumanDispatcher(c)
				require.NoError(t, err)
				res, err := d.Dispatch(ctx, dhTestRequest())
				if mode == "success" {
					require.NoError(t, err)
					require.Equal(t, "job-1", res.ExternalJobID)
					require.Equal(t, "https://media.example/out", res.OutputURL)
				} else {
					var de *DigitalHumanError
					require.ErrorAs(t, err, &de)
					require.True(t, de.UncertainPaidSubmission)
					require.False(t, de.RetryableNextProvider)
					require.Equal(t, "job-1", de.ExternalJobID)
					require.Equal(t, tc.name, de.Provider)
					data, _ := json.Marshal([]any{de, d.Snapshot()})
					for _, v := range []string{"mock-", "private-", "job-1", srv.URL} {
						require.False(t, strings.Contains(string(data)+err.Error(), v))
					}
				}
				require.EqualValues(t, 1, submits.Load())
				require.EqualValues(t, 1, polls.Load())
				require.Zero(t, other.Load())
				require.Zero(t, d.Snapshot().Providers["modal"].InFlight)
			})
		}
	}
}

func TestDigitalHumanAmbiguousSubmissionAndRedirects(t *testing.T) {
	for _, mode := range []string{"redirect", "oversized", "cross-origin", "conflicting-receipt", "dropped", "missing-billing"} {
		t.Run(mode, func(t *testing.T) {
			var other atomic.Int32
			external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
			defer external.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/ppio" && mode != "missing-billing" || mode == "missing-billing" && r.URL.Path != "/modal" {
					other.Add(1)
					w.WriteHeader(400)
					return
				}
				switch mode {
				case "redirect":
					http.Redirect(w, r, external.URL, http.StatusTemporaryRedirect)
				case "oversized":
					io.WriteString(w, strings.Repeat("x", 1<<20+1))
				case "cross-origin":
					w.Header().Set("Location", external.URL)
					w.WriteHeader(202)
					io.WriteString(w, `{"id":"job-1"}`)
				case "conflicting-receipt":
					w.WriteHeader(503)
					io.WriteString(w, `{"taskId":"job-1"}`)
				case "dropped":
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error("hijack failed")
						return
					}
					conn.Close()
				case "missing-billing":
					io.WriteString(w, `{"output_url":"https://media.example/out"}`)
				}
			}))
			defer srv.Close()
			c := dhTestConfig(srv.URL)
			c.B1Providers = []string{"ppio", "runninghub"}
			if mode == "missing-billing" {
				c.B1Providers[0] = "modal"
			}
			d, err := NewDigitalHumanDispatcher(c)
			require.NoError(t, err)
			_, err = d.Dispatch(context.Background(), dhTestRequest())
			var de *DigitalHumanError
			require.ErrorAs(t, err, &de)
			require.True(t, de.UncertainPaidSubmission)
			require.False(t, de.RetryableNextProvider)
			require.Zero(t, other.Load())
			require.Equal(t, mode == "missing-billing", d.Snapshot().ModalBillingUncertain)
		})
	}
}

func TestDigitalHumanClearRefusalsAndMissingConfig(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/v1/digital-human/lipsync":
			io.WriteString(w, `{"error":{"code":"COLAB_DH_BOOT_503"}}`)
		case "/modal":
			w.WriteHeader(429)
		case "/ppio":
			io.WriteString(w, `{"output_url":"https://media.example/out"}`)
		default:
			t.Error("disabled adapter called")
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	c := dhTestConfig(srv.URL)
	c.B1Providers = []string{"colab_big", "modal", "runninghub", "ppio"}
	c.RunningHubAPIKey = ""
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	res, err := d.Dispatch(context.Background(), dhTestRequest())
	require.NoError(t, err)
	require.Equal(t, []string{"colab_big:BOOT_503", "modal:429", "runninghub:DISABLED"}, res.FallbackTrace)
	require.EqualValues(t, 3, calls.Load())
	require.False(t, d.Snapshot().ModalBillingUncertain)
	req := dhTestRequest()
	req.Tier = DigitalHumanTierA1
	_, err = d.Dispatch(context.Background(), req)
	require.Error(t, err)
	_, err = d.providers["colab_l4"].Execute(context.Background(), dhTestRequest())
	require.Error(t, err)
	require.EqualValues(t, 3, calls.Load())
}

func TestDigitalHumanColabLipsyncContractAndA1Defaults(t *testing.T) {
	var seenA1, seenTimeout atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/digital-human/lipsync", r.URL.Path)
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		if body["engine"] == "latentsync16" {
			seenA1.Add(1)
			require.Equal(t, "any", body["gpu_tier"])
			require.Equal(t, 1.5, body["guidance_scale"])
			require.Equal(t, 20.0, body["inference_steps"])
			require.Equal(t, 25.0, body["fps"])
			require.Nil(t, body["audio_guide_scale"])
			require.Nil(t, body["boot_timeout_seconds"])
			require.Nil(t, body["request_id"])
			// Real colab-video-scheduler LipsyncResponse has no output_url field.
			io.WriteString(w, `{"engine":"latentsync16","width":720,"height":1280,"fps":25,"duration_sec":5.8,"bytes":123456,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","hydrate_ms":0,"prep_ms":10,"infer_ms":850,"upload_ms":20,"total_ms":880,"chunks":1,"gpu_name":"NVIDIA L4","worker":"cvs-dh-1","cold_start":false}`)
			return
		}
		seenTimeout.Add(1)
		w.WriteHeader(503)
		io.WriteString(w, `{"code":"COLAB_DH_BOOT_TIMEOUT","detail":"timed out"}`)
	}))
	defer srv.Close()

	c := dhTestConfig(srv.URL)
	c.ModalEnabled = false
	c.RunningHubEnabled = false
	c.PPIOEnabled = false
	c.AI302Enabled = false
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)

	// A1 request without explicit steps/scale/request_id uses 20 steps / 1.5 and fills OutputURL from OutputPutURL sans query.
	res, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:         DigitalHumanTierA1,
		VideoURL:     "https://media.example/in.mp4?sig=1",
		AudioURL:     "https://media.example/in.wav?sig=2",
		OutputPutURL: "https://media.example/out.mp4?X-Goog-Signature=secret",
		LoopVideo:    true,
	})
	require.NoError(t, err)
	require.Equal(t, "colab_l4", res.Provider)
	require.Equal(t, "https://media.example/out.mp4", res.OutputURL)
	require.Equal(t, 5.8, res.DurationSec)
	require.Equal(t, int64(850), res.InferMs)
	require.Equal(t, "NVIDIA L4", res.GPUName)
	require.EqualValues(t, 1, seenA1.Load())

	// B1 COLAB_DH_BOOT_TIMEOUT maps to retryable BOOT_503 and activates big cooldown.
	_, err = d.Dispatch(context.Background(), dhTestRequest())
	var de *DigitalHumanError
	require.ErrorAs(t, err, &de)
	require.Equal(t, "DISABLED", de.Code) // fell through all disabled paid providers after BOOT_503
	require.EqualValues(t, 1, seenTimeout.Load())
	require.Positive(t, d.Snapshot().Providers["colab_big"].CooldownRemainingSec)
	require.Equal(t, "BOOT_503", d.Snapshot().Providers["colab_big"].LastErrorCode)
}

func TestDigitalHumanThreeTierContracts(t *testing.T) {
	var seenColabFast, seenModalFast atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		switch r.URL.Path {
		case "/v1/digital-human/lipsync":
			seenColabFast.Add(1)
			require.Equal(t, "infinitetalk14b", body["engine"])
			require.Equal(t, "big_only", body["gpu_tier"])
			require.Equal(t, 4.0, body["inference_steps"])
			require.Equal(t, 1.5, body["guidance_scale"])
			require.Equal(t, "lightx2v_i2v_r64", body["lora"])
			require.Equal(t, 5.0, body["sample_shift"])
			require.Equal(t, 0.0, body["color_correction_strength"])
			require.Equal(t, true, body["smooth_anchor"])
			require.Equal(t, true, body["audio_room_tone_dither"])
			require.Equal(t, "avatar_square", body["crop_mode"])
			require.Equal(t, 0.16, body["crop_y_ratio"])
			require.Equal(t, "480x480", body["target_size"])
			w.WriteHeader(503)
			io.WriteString(w, `{"code":"COLAB_DH_BOOT_503"}`)
		case "/modal":
			seenModalFast.Add(1)
			require.Equal(t, "infinitetalk14b", body["engine"])
			require.Equal(t, 4.0, body["inference_steps"])
			require.Equal(t, 1.5, body["audio_guide_scale"])
			require.Equal(t, "lightx2v_i2v_r64", body["lora"])
			require.Equal(t, true, body["smooth_anchor"])
			require.Equal(t, true, body["audio_room_tone_dither"])
			require.Equal(t, "avatar_square", body["crop_mode"])
			require.Equal(t, 0.16, body["crop_y_ratio"])
			require.Equal(t, "480x480", body["target_size"])
			io.WriteString(w, `{"output_url":"https://media.example/out_fast.mp4","billed_sec":355.88,"duration_sec":20.88}`)
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := dhTestConfig(srv.URL)
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)

	// Tier 2 (b1_infinitetalk_fast): defaults to 4 steps + avatar_square 480x480 on both Colab and Modal.
	res, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:     DigitalHumanTierB1Fast,
		VideoURL: "https://media.example/v.mp4",
		AudioURL: "https://media.example/a.wav",
	})
	require.NoError(t, err)
	require.Equal(t, "modal", res.Provider)
	require.Equal(t, DigitalHumanInfiniteTalk, res.Engine)
	require.Equal(t, "https://media.example/out_fast.mp4", res.OutputURL)
	require.EqualValues(t, 1, seenColabFast.Load())
	require.EqualValues(t, 1, seenModalFast.Load())

	// Invalid target_size or crop_mode rejected before dispatch.
	for _, bad := range []DigitalHumanRequest{
		{Tier: DigitalHumanTierB1Fast, VideoURL: "https://media.example/v.mp4", AudioURL: "https://media.example/a.wav", TargetSize: "481x480"},
		{Tier: DigitalHumanTierB1, VideoURL: "https://media.example/v.mp4", AudioURL: "https://media.example/a.wav", CropMode: "bad_crop"},
		{Tier: DigitalHumanTierB1, VideoURL: "https://media.example/v.mp4", AudioURL: "https://media.example/a.wav", CropYRatio: 0.9},
	} {
		_, err = d.Dispatch(context.Background(), bad)
		var de *DigitalHumanError
		require.ErrorAs(t, err, &de)
		require.Equal(t, "INVALID_INPUT", de.Code)
	}
}

func TestDigitalHumanColabRuntimeFailureFallsBackToModalWithL4Cost(t *testing.T) {
	t.Run("colab 500 worker error falls through to modal and preserves modal L4 estimated_cost_usd", func(t *testing.T) {
		var colabCalls, modalCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/digital-human/lipsync":
				colabCalls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
				io.WriteString(w, `{"code":"COLAB_DH_WORKER_ERROR","detail":"Command timed out after 1200 seconds"}`)
			case "/modal":
				modalCalls.Add(1)
				var body map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				require.Equal(t, "latentsync16", body["engine"])
				// Modal L4 cost (~$0.00027/s * 100s = $0.027) is ~5x cheaper than H100 default rate.
				io.WriteString(w, `{"output_url":"https://media.example/out_l4.mp4","billed_sec":100,"duration_sec":10.0,"gpu_name":"L4","estimated_cost_usd":0.027}`)
			default:
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
		}))
		defer srv.Close()

		c := dhTestConfig(srv.URL)
		c.A1Providers = []string{"colab_l4", "modal", "runninghub"}
		d, err := NewDigitalHumanDispatcher(c)
		require.NoError(t, err)

		res, err := d.Dispatch(context.Background(), DigitalHumanRequest{
			Tier:         DigitalHumanTierA1,
			VideoURL:     "https://media.example/in.mp4",
			AudioURL:     "https://media.example/in.wav",
			OutputPutURL: "https://media.example/out_l4.mp4?sig=1",
		})
		require.NoError(t, err)
		require.Equal(t, "modal", res.Provider)
		require.Equal(t, "L4", res.GPUName)
		require.Equal(t, []string{"colab_l4:COLAB_FAILED"}, res.FallbackTrace)
		require.InDelta(t, 0.027, res.EstimatedCostUSD, 1e-9)
		require.InDelta(t, 0.027, d.Snapshot().ModalSpentUSD, 1e-9)
		require.Positive(t, d.Snapshot().Providers["colab_l4"].CooldownRemainingSec)
		require.EqualValues(t, 1, colabCalls.Load())
		require.EqualValues(t, 1, modalCalls.Load())
	})

	t.Run("colab 422 skips with zero cooldown and canceled parent context never invokes modal", func(t *testing.T) {
		var modalCalls atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var mode atomic.Int32 // 0=422, 1=cancel during colab
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/digital-human/lipsync":
				if mode.Load() == 0 {
					w.WriteHeader(http.StatusUnprocessableEntity)
					io.WriteString(w, `{"detail":"extra forbidden"}`)
					return
				}
				cancel()
				w.WriteHeader(http.StatusInternalServerError)
			case "/modal":
				modalCalls.Add(1)
				io.WriteString(w, `{"output_url":"https://media.example/out_b1.mp4","billed_sec":10}`)
			}
		}))
		defer srv.Close()

		c := dhTestConfig(srv.URL)
		d, err := NewDigitalHumanDispatcher(c)
		require.NoError(t, err)

		res, err := d.Dispatch(context.Background(), dhTestRequest())
		require.NoError(t, err)
		require.Equal(t, "modal", res.Provider)
		require.Equal(t, []string{"colab_big:UNSUPPORTED_INPUT"}, res.FallbackTrace)
		require.Zero(t, d.Snapshot().Providers["colab_big"].CooldownRemainingSec)
		require.EqualValues(t, 1, modalCalls.Load())

		mode.Store(1)
		_, err = d.Dispatch(ctx, dhTestRequest())
		var de *DigitalHumanError
		require.ErrorAs(t, err, &de)
		require.Equal(t, "CANCELED", de.Code)
		require.EqualValues(t, 1, modalCalls.Load(), "canceled context must not spill to paid modal")
	})
}
