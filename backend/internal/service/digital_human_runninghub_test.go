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

func TestDigitalHumanRunningHubV2WorkflowAndAIAppAndNodes(t *testing.T) {
	for _, targetType := range []string{"workflow", "ai_app"} {
		t.Run(targetType, func(t *testing.T) {
			var queryCount atomic.Int32
			var capturedPath, capturedAuth string
			var capturedBody struct {
				InstanceType string `json:"instanceType"`
				NodeInfoList []struct {
					NodeID     string `json:"nodeId"`
					FieldName  string `json:"fieldName"`
					FieldValue string `json:"fieldValue"`
				} `json:"nodeInfoList"`
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/openapi/v2/run/workflow/wf-fast-99", "/openapi/v2/run/ai-app/wf-fast-99":
					capturedPath = r.URL.Path
					capturedAuth = r.Header.Get("Authorization")
					require.NoError(t, json.NewDecoder(r.Body).Decode(&capturedBody))
					io.WriteString(w, `{"taskId":"rh-v2-job-1","status":"QUEUED","errorCode":""}`)
				case "/openapi/v2/query":
					require.Equal(t, "Bearer mock-runninghub", r.Header.Get("Authorization"))
					var q map[string]string
					require.NoError(t, json.NewDecoder(r.Body).Decode(&q))
					require.Equal(t, "rh-v2-job-1", q["taskId"])
					if queryCount.Add(1) == 1 {
						io.WriteString(w, `{"taskId":"rh-v2-job-1","status":"RUNNING","errorCode":""}`)
						return
					}
					io.WriteString(w, `{"taskId":"rh-v2-job-1","status":"SUCCESS","errorCode":"","results":[{"url":"https://cdn.runninghub.example/out_v2.mp4","outputType":"mp4"}]}`)
				default:
					t.Fatalf("unexpected path: %s", r.URL.Path)
				}
			}))
			defer srv.Close()

			c := dhTestConfig(srv.URL)
			c.B1Providers = []string{"runninghub"}
			c.RunningHubAPIMode = "v2"
			c.RunningHubTargetType = targetType
			c.RunningHubFastWorkflowID = "wf-fast-99"
			c.RunningHubVideoNodeID = "12:file"
			c.RunningHubAudioNodeID = "18:audio_url"
			c.RunningHubPromptNodeID = "6:prompt"
			c.RunningHubWidthNodeID = "41:width"
			c.RunningHubHeightNodeID = "41:height"
			c.RunningHubStepsNodeID = "28:steps"
			c.RunningHubCropModeNodeID = "30:crop"
			c.RunningHubAudioScaleNodeID = "31:scale"
			c.RunningHubFPSNodeID = "32:fps"

			d, err := NewDigitalHumanDispatcher(c)
			require.NoError(t, err)

			res, err := d.Dispatch(context.Background(), DigitalHumanRequest{
				Tier:       DigitalHumanTierB1Fast,
				InputKind:  DigitalHumanInputPlateVideo,
				VideoURL:   "https://media.example/plate.mp4",
				AudioURL:   "https://media.example/speech.wav",
				Prompt:     "natural host",
				TargetSize: "720x1280",
				CropMode:   "none",
			})
			require.NoError(t, err)
			require.Equal(t, "runninghub", res.Provider)
			require.Equal(t, "rh-v2-job-1", res.ExternalJobID)
			require.Equal(t, "https://cdn.runninghub.example/out_v2.mp4", res.OutputURL)
			require.Equal(t, "Bearer mock-runninghub", capturedAuth)
			if targetType == "ai_app" {
				require.Equal(t, "/openapi/v2/run/ai-app/wf-fast-99", capturedPath)
			} else {
				require.Equal(t, "/openapi/v2/run/workflow/wf-fast-99", capturedPath)
			}
			require.Equal(t, "plus", capturedBody.InstanceType)
			require.EqualValues(t, 2, queryCount.Load())

			nodes := map[string]string{}
			for _, n := range capturedBody.NodeInfoList {
				nodes[n.NodeID+":"+n.FieldName] = n.FieldValue
			}
			require.Equal(t, "https://media.example/plate.mp4", nodes["12:file"])
			require.Equal(t, "https://media.example/speech.wav", nodes["18:audio_url"])
			require.Equal(t, "natural host", nodes["6:prompt"])
			require.Equal(t, "720", nodes["41:width"])
			require.Equal(t, "1280", nodes["41:height"])
			require.Equal(t, "4", nodes["28:steps"])
			require.Equal(t, "none", nodes["30:crop"])
			require.Equal(t, "1.5", nodes["31:scale"])
			require.Equal(t, "25", nodes["32:fps"])
		})
	}
}

func TestDigitalHumanRunningHubTiersInputKindAndMediaUpload(t *testing.T) {
	// Source media server (HTTPS TLS) simulating private signed object storage URLs.
	mediaSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/portrait.png":
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "PNG_FAKE_BINARY_DATA")
		case "/plate.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "MP4_FAKE_BINARY_DATA")
		case "/voice.wav":
			w.Header().Set("Content-Type", "audio/wav")
			io.WriteString(w, "WAV_FAKE_BINARY_DATA")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mediaSrv.Close()

	var uploadedFiles []string
	var lastSubmitPath string
	var lastNodes []struct {
		NodeID     string `json:"nodeId"`
		FieldName  string `json:"fieldName"`
		FieldValue string `json:"fieldValue"`
	}

	rhSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openapi/v2/media/upload/binary":
			require.Equal(t, "Bearer mock-runninghub", r.Header.Get("Authorization"))
			require.NoError(t, r.ParseMultipartForm(10<<20))
			f, hdr, err := r.FormFile("file")
			require.NoError(t, err)
			defer f.Close()
			raw, err := io.ReadAll(f)
			require.NoError(t, err)
			require.NotEmpty(t, raw)
			uploadedFiles = append(uploadedFiles, hdr.Filename)
			io.WriteString(w, `{"code":0,"data":{"fileName":"openapi/`+hdr.Filename+`"}}`)
		case "/task/openapi/upload":
			require.NoError(t, r.ParseMultipartForm(10<<20))
			require.Equal(t, "mock-runninghub", r.FormValue("apiKey"))
			require.Equal(t, "input", r.FormValue("fileType"))
			f, hdr, err := r.FormFile("file")
			require.NoError(t, err)
			defer f.Close()
			_, _ = io.ReadAll(f)
			uploadedFiles = append(uploadedFiles, hdr.Filename)
			io.WriteString(w, `{"code":0,"data":{"fileName":"api/`+hdr.Filename+`"}}`)
		case "/openapi/v2/run/workflow/wf-i2v", "/openapi/v2/run/workflow/wf-a1", "/openapi/v2/run/workflow/wf-v2v":
			lastSubmitPath = r.URL.Path
			var body struct {
				NodeInfoList []struct {
					NodeID     string `json:"nodeId"`
					FieldName  string `json:"fieldName"`
					FieldValue string `json:"fieldValue"`
				} `json:"nodeInfoList"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			lastNodes = body.NodeInfoList
			io.WriteString(w, `{"taskId":"rh-up-1","status":"QUEUED"}`)
		case "/openapi/v2/query":
			io.WriteString(w, `{"taskId":"rh-up-1","status":"SUCCESS","results":[{"url":"https://cdn.runninghub.example/uploaded_out.mp4","outputType":"mp4"}]}`)
		case "/task/openapi/create":
			lastSubmitPath = r.URL.Path
			var body struct {
				WorkflowID   string `json:"workflowId"`
				NodeInfoList []struct {
					NodeID     string `json:"nodeId"`
					FieldName  string `json:"fieldName"`
					FieldValue string `json:"fieldValue"`
				} `json:"nodeInfoList"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			lastNodes = body.NodeInfoList
			io.WriteString(w, `{"code":0,"data":{"taskId":"rh-v1-a1"}}`)
		case "/task/openapi/status":
			io.WriteString(w, `{"code":0,"data":"SUCCESS"}`)
		case "/task/openapi/outputs":
			io.WriteString(w, `{"code":0,"data":[{"fileUrl":"https://cdn.runninghub.example/a1_out.mp4","fileType":"mp4"}]}`)
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer rhSrv.Close()

	// Point dhClient to trust our local TLS test servers (both share httptest self-signed cert transport setup via InsecureSkipVerify).
	origClient := dhClient
	testTransport := mediaSrv.Client().Transport.(*http.Transport).Clone()
	testTransport.TLSClientConfig.InsecureSkipVerify = true
	dhClient = &http.Client{
		Transport:     testTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer func() { dhClient = origClient }()
	origFetch := dhMediaFetch
	dhMediaFetch = dhClient.Do
	defer func() { dhMediaFetch = origFetch }()

	// 1. B1 Portrait Image (I2V) unconfigured image route skips cleanly with ZERO cooldown,
	//    leaving B1 Video Plate (V2V) unaffected immediately afterwards.
	c := dhTestConfig(rhSrv.URL)
	c.A1Providers = []string{"runninghub"}
	c.B1Providers = []string{"runninghub"}
	c.RunningHubAPIMode = "v2"
	c.RunningHubUploadMedia = true
	c.RunningHubWorkflowID = "wf-v2v"
	c.RunningHubImageWorkflowID = ""
	c.RunningHubImageNodeID = ""
	c.RunningHubVideoNodeID = "10"
	c.RunningHubAudioNodeID = "20"

	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)

	_, err = d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:      DigitalHumanTierB1Fast,
		InputKind: DigitalHumanInputPortraitImage,
		VideoURL:  mediaSrv.URL + "/portrait.png",
		AudioURL:  mediaSrv.URL + "/voice.wav",
	})
	var de *DigitalHumanError
	require.ErrorAs(t, err, &de)
	require.Equal(t, "DISABLED", de.Code)
	require.Zero(t, d.Snapshot().Providers["runninghub"].CooldownRemainingSec, "unconfigured I2V route must not cool down V2V route")
	require.Empty(t, uploadedFiles)

	// 2. Configure dedicated I2V workflow + image/audio/width/height/steps/audio_scale node overrides
	//    and verify binary upload + I2V dispatch for both Pro (6 steps) and Fast (4 steps).
	c.RunningHubImageWorkflowID = "wf-i2v"
	c.RunningHubImageNodeID = "133:image"
	c.RunningHubImageAudioNodeID = "125:audio"
	c.RunningHubImageWidthNodeID = "171:width"
	c.RunningHubImageHeightNodeID = "171:height"
	c.RunningHubImageStepsNodeID = "128:steps"
	c.RunningHubImageAudioScaleNodeID = "194:audio_cfg_scale"
	c.RunningHubWidthNodeID = "67:value"
	c.RunningHubHeightNodeID = "68:value"
	c.RunningHubStepsNodeID = "10:steps"
	c.RunningHubAudioScaleNodeID = "27:audio_cfg_scale"
	require.NoError(t, d.ReloadConfig(c))

	res, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:       DigitalHumanTierB1,
		InputKind:  DigitalHumanInputPortraitImage,
		VideoURL:   mediaSrv.URL + "/portrait.png",
		AudioURL:   mediaSrv.URL + "/voice.wav",
		TargetSize: "480x480",
	})
	require.NoError(t, err)
	require.Equal(t, "https://cdn.runninghub.example/uploaded_out.mp4", res.OutputURL)
	require.Equal(t, "/openapi/v2/run/workflow/wf-i2v", lastSubmitPath)
	require.Equal(t, []string{"portrait.png", "audio.wav"}, uploadedFiles)
	nodes := map[string]string{}
	for _, n := range lastNodes {
		nodes[n.NodeID+":"+n.FieldName] = n.FieldValue
	}
	require.Equal(t, "openapi/portrait.png", nodes["133:image"])
	require.Equal(t, "openapi/audio.wav", nodes["125:audio"])
	require.Equal(t, "480", nodes["171:width"])
	require.Equal(t, "480", nodes["171:height"])
	require.Equal(t, "6", nodes["128:steps"])
	require.Equal(t, "1.5", nodes["194:audio_cfg_scale"])
	require.NotContains(t, nodes, "10:steps")
	require.NotContains(t, nodes, "27:audio_cfg_scale")

	// 2b. Verify I2V Fast tier injects 4 steps onto the dedicated I2V steps node.
	uploadedFiles = nil
	resFast, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:       DigitalHumanTierB1Fast,
		InputKind:  DigitalHumanInputPortraitImage,
		VideoURL:   mediaSrv.URL + "/portrait.png",
		AudioURL:   mediaSrv.URL + "/voice.wav",
		TargetSize: "480x480",
	})
	require.NoError(t, err)
	require.Equal(t, "https://cdn.runninghub.example/uploaded_out.mp4", resFast.OutputURL)
	fastNodes := map[string]string{}
	for _, n := range lastNodes {
		fastNodes[n.NodeID+":"+n.FieldName] = n.FieldValue
	}
	require.Equal(t, "4", fastNodes["128:steps"])
	require.Equal(t, "1.5", fastNodes["194:audio_cfg_scale"])

	// 3. Configure A1 LatentSync workflow (v1 upload + create) and verify A1 dispatch on RunningHub.
	uploadedFiles = nil
	c.RunningHubAPIMode = "v1"
	c.RunningHubA1WorkflowID = "wf-a1"
	c.RunningHubA1VideoNodeID = "7:video"
	c.RunningHubA1AudioNodeID = "8:audio"
	require.NoError(t, d.ReloadConfig(c))

	resA1, err := d.Dispatch(context.Background(), DigitalHumanRequest{
		Tier:      DigitalHumanTierA1,
		InputKind: DigitalHumanInputPlateVideo,
		VideoURL:  mediaSrv.URL + "/plate.mp4",
		AudioURL:  mediaSrv.URL + "/voice.wav",
	})
	require.NoError(t, err)
	require.Equal(t, "runninghub", resA1.Provider)
	require.Equal(t, DigitalHumanLatentSync, resA1.Engine)
	require.Equal(t, "https://cdn.runninghub.example/a1_out.mp4", resA1.OutputURL)
	require.Equal(t, []string{"plate.mp4", "audio.wav"}, uploadedFiles)
	require.Equal(t, "7", lastNodes[0].NodeID)
	require.Equal(t, "api/plate.mp4", lastNodes[0].FieldValue)
	require.Equal(t, "8", lastNodes[1].NodeID)
	require.Equal(t, "api/audio.wav", lastNodes[1].FieldValue)
}

func TestDigitalHumanRunningHubCapacity421StatusFallbackAndAccountProbe(t *testing.T) {
	t.Run("v1_queue_maxed_421_is_retryable_refusal_with_cooldown", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/task/openapi/create" {
				io.WriteString(w, `{"code":421,"msg":"TASK_QUEUE_MAXED","data":null}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		c := dhTestConfig(srv.URL)
		c.B1Providers = []string{"runninghub"}
		c.RunningHubCooldownSeconds = 45
		d, err := NewDigitalHumanDispatcher(c)
		require.NoError(t, err)

		_, err = d.Dispatch(context.Background(), dhTestRequest())
		var de *DigitalHumanError
		require.ErrorAs(t, err, &de)
		require.Equal(t, "429", de.Code)
		require.True(t, de.RetryableNextProvider)
		require.False(t, de.UncertainPaidSubmission)
		require.Positive(t, d.Snapshot().Providers["runninghub"].CooldownRemainingSec)
	})

	t.Run("v1_status_404_falls_back_to_outputs_polling_804_813", func(t *testing.T) {
		var outCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/task/openapi/create":
				io.WriteString(w, `{"code":0,"data":{"taskId":"rh-fallback-1"}}`)
			case "/task/openapi/status":
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"code":404,"msg":"deprecated"}`)
			case "/task/openapi/outputs":
				switch outCalls.Add(1) {
				case 1:
					io.WriteString(w, `{"code":813,"msg":"QUEUED"}`)
				case 2:
					io.WriteString(w, `{"code":804,"msg":"RUNNING"}`)
				default:
					io.WriteString(w, `{"code":0,"data":[{"fileUrl":"https://cdn.runninghub.example/final.mp4","fileType":"mp4"}]}`)
				}
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer srv.Close()

		c := dhTestConfig(srv.URL)
		c.B1Providers = []string{"runninghub"}
		d, err := NewDigitalHumanDispatcher(c)
		require.NoError(t, err)

		res, err := d.Dispatch(context.Background(), dhTestRequest())
		require.NoError(t, err)
		require.Equal(t, "rh-fallback-1", res.ExternalJobID)
		require.Equal(t, "https://cdn.runninghub.example/final.mp4", res.OutputURL)
		require.EqualValues(t, 3, outCalls.Load())
	})

	t.Run("account_probe_zero_cost_and_no_secret_leak", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/uc/openapi/accountStatus", r.URL.Path)
			require.Equal(t, "Bearer mock-runninghub", r.Header.Get("Authorization"))
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "mock-runninghub", body["apikey"])
			io.WriteString(w, `{"code":0,"msg":"success","data":{"remainCoins":"12345","currentTaskCounts":1,"remainMoney":"98.5","currency":"CNY","apiType":"NORMAL","remainPoint":42.25}}`)
		}))
		defer srv.Close()

		c := dhTestConfig(srv.URL)
		d, err := NewDigitalHumanDispatcher(c)
		require.NoError(t, err)

		st, err := d.ProbeRunningHubAccount(context.Background())
		require.NoError(t, err)
		require.Equal(t, "12345", st.RemainCoins)
		require.Equal(t, "1", st.CurrentTaskCounts)
		require.Equal(t, "98.5", st.RemainMoney)
		require.Equal(t, "CNY", st.Currency)
		require.Equal(t, "NORMAL", st.APIType)
		require.Equal(t, "42.25", st.RemainPoint)
		raw, _ := json.Marshal(st)
		require.False(t, strings.Contains(string(raw), "mock-runninghub"))
	})

	t.Run("v2_insufficient_balance_605_is_retryable_refusal_with_cooldown", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/openapi/v2/run/workflow/123" {
				io.WriteString(w, `{"taskId":"","status":"","errorCode":"605","errorMessage":"Your balance is insufficient."}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		c := dhTestConfig(srv.URL)
		c.B1Providers = []string{"runninghub"}
		c.RunningHubAPIMode = "v2"
		c.RunningHubCooldownSeconds = 45
		d, err := NewDigitalHumanDispatcher(c)
		require.NoError(t, err)

		_, err = d.Dispatch(context.Background(), dhTestRequest())
		var de *DigitalHumanError
		require.ErrorAs(t, err, &de)
		require.Equal(t, "INSUFFICIENT_BALANCE", de.Code)
		require.True(t, de.RetryableNextProvider)
		require.False(t, de.UncertainPaidSubmission)
		require.Positive(t, d.Snapshot().Providers["runninghub"].CooldownRemainingSec)
	})
}

func TestDigitalHumanRunningHubInstanceTypeResolution(t *testing.T) {
	// 480p tiers stay on cost-optimal default 24GB; 720p HD tiers auto-upgrade to plus 48GB.
	require.Equal(t, "default", resolveRunningHubInstanceType("", ""))
	require.Equal(t, "default", resolveRunningHubInstanceType("default", "480x480"))
	require.Equal(t, "default", resolveRunningHubInstanceType("default", "448x832"))
	require.Equal(t, "default", resolveRunningHubInstanceType("default", "832x448"))
	require.Equal(t, "plus", resolveRunningHubInstanceType("default", "720x720"))
	require.Equal(t, "plus", resolveRunningHubInstanceType("default", "720x1280"))
	require.Equal(t, "plus", resolveRunningHubInstanceType("default", "1280x720"))
	// Explicit operator overrides are preserved without downgrade.
	require.Equal(t, "plus", resolveRunningHubInstanceType("plus", "480x480"))
	require.Equal(t, "ultra", resolveRunningHubInstanceType("ultra", "480x480"))
}
