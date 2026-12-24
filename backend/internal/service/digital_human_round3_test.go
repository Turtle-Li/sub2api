//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestDigitalHumanR3_05_MandatoryIntegrityAndNoPublicGetFallback(t *testing.T) {
	t.Run("colab and modal responses missing bytes or valid sha256 are rejected without replay", func(t *testing.T) {
		cases := []struct {
			name     string
			provider string
			body     string
		}{
			{"modal missing bytes", "modal", `{"output_url":"https://media.example/m.mp4","billed_sec":10,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`},
			{"modal zero bytes", "modal", `{"output_url":"https://media.example/m.mp4","billed_sec":10,"bytes":0,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`},
			{"modal missing sha256", "modal", `{"output_url":"https://media.example/m.mp4","billed_sec":10,"bytes":1024}`},
			{"modal invalid sha256", "modal", `{"output_url":"https://media.example/m.mp4","billed_sec":10,"bytes":1024,"sha256":"not-a-sha"}`},
			{"colab missing sha256", "colab_l4", `{"engine":"latentsync16","duration_sec":5.0,"bytes":1024}`},
			{"colab invalid sha256", "colab_l4", `{"engine":"latentsync16","duration_sec":5.0,"bytes":1024,"sha256":"zzzz"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var rhCalls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/modal", "/v1/digital-human/lipsync":
						_, _ = io.WriteString(w, tc.body)
					case "/task/openapi/create":
						rhCalls.Add(1)
						_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"rh-unexpected"}}`)
					}
				}))
				defer srv.Close()

				c := dhTestConfig(srv.URL)
				c.A1Providers = []string{tc.provider, "runninghub"}
				d, err := NewDigitalHumanDispatcher(c)
				require.NoError(t, err)
				_, err = d.Dispatch(context.Background(), DigitalHumanRequest{
					Tier:         DigitalHumanTierA1,
					VideoURL:     "https://media.example/in.mp4",
					AudioURL:     "https://media.example/in.wav",
					OutputPutURL: "https://media.example/out.mp4?sig=1",
				})
				var de *DigitalHumanError
				require.ErrorAs(t, err, &de)
				require.Equal(t, "INVALID_RESPONSE", de.Code)
				if tc.provider == "modal" {
					require.True(t, de.UncertainPaidSubmission)
					require.Zero(t, rhCalls.Load(), "paid modal invalid response must never fail over to runninghub")
				}
			})
		}
	})

	t.Run("archiveDigitalHumanResult refuses missing staging object or sha mismatch without public GET fallback", func(t *testing.T) {
		payload := []byte("real-private-staged-mp4-bytes")
		sum := sha256.Sum256(payload)
		validSHA := hex.EncodeToString(sum[:])

		objStore := newFakeDHObjectStore()
		stageKey := "digital-human-staging/u77/job-r305/attempt_modal_a1_1234.mp4"
		cfg := &config.Config{}
		gw := &OpenAIGatewayService{
			cfg:        cfg,
			mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, objStore, nil, cfg),
		}
		var publicGets atomic.Int32
		origFetch := dhMediaFetch
		defer func() { dhMediaFetch = origFetch }()
		dhMediaFetch = func(*http.Request) (*http.Response, error) {
			publicGets.Add(1)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("public-tampered"))}, nil
		}

		job := DigitalHumanVideoJob{
			DurableVideoJob: DurableVideoJob{ID: "job-r305", PublicID: "dhv_11111111111111111111111111111111", UserID: 77, Seconds: 15, Model: DigitalHumanModelLatentSyncLite},
			Provider:        "modal",
		}
		// 1. Missing private staging object -> fails directly, zero public GET.
		_, err := gw.archiveDigitalHumanResult(context.Background(), job, &DigitalHumanResult{
			Provider:     "modal",
			OutputURL:    "https://external.example/unrelated.mp4",
			OutputBytes:  int64(len(payload)),
			OutputSHA256: validSHA,
		}, stageKey)
		require.Error(t, err)
		require.Zero(t, publicGets.Load(), "missing staging object must never fall back to public HTTP GET")

		// 2. Corrupt/tampered staging object (SHA256 mismatch) -> fails directly, zero public GET.
		objStore.objects[stageKey] = []byte("corrupted-same-length-bytes!!")
		_, err = gw.archiveDigitalHumanResult(context.Background(), job, &DigitalHumanResult{
			Provider:     "modal",
			OutputURL:    "https://external.example/unrelated.mp4",
			OutputBytes:  int64(len(objStore.objects[stageKey])),
			OutputSHA256: validSHA,
		}, stageKey)
		require.Error(t, err)
		require.Contains(t, err.Error(), "sha256 mismatch")
		require.Zero(t, publicGets.Load())
	})

	t.Run("verifyDHSegmentFileIntegrity enforces bytes and sha256 for segmented outputs", func(t *testing.T) {
		tmp := filepath.Join(t.TempDir(), "seg.mp4")
		raw := []byte("segment-mp4-data")
		require.NoError(t, os.WriteFile(tmp, raw, 0o600))
		sum := sha256.Sum256(raw)
		validSHA := hex.EncodeToString(sum[:])

		require.NoError(t, verifyDHSegmentFileIntegrity(tmp, int64(len(raw)), validSHA, true))
		require.Error(t, verifyDHSegmentFileIntegrity(tmp, int64(len(raw))+1, validSHA, true))
		require.Error(t, verifyDHSegmentFileIntegrity(tmp, int64(len(raw)), strings.Repeat("0", 64), true))
		require.Error(t, verifyDHSegmentFileIntegrity(tmp, 0, validSHA, true))
		require.Error(t, verifyDHSegmentFileIntegrity(tmp, int64(len(raw)), "", true))
	})
}

func TestDigitalHumanR3_06_ModalStatus503AndUnknownNeverRefund(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status/modal-503":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"status":"unknown","error_type":"ConnectionError"}`)
		case "/status/modal-200-unknown":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"unknown","error_type":"OutputExpiredError"}`)
		case "/status/modal-200-bad-completed":
			w.WriteHeader(http.StatusOK)
			// Missing sha256/bytes must map to unknown, never completed or failed.
			_, _ = io.WriteString(w, `{"status":"completed","output_url":"https://media.example/x.mp4","billed_sec":12}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dhCfg := config.DefaultDigitalHumanConfig()
	dhCfg.Enabled = true
	dhCfg.ModalEnabled = true
	dhCfg.ModalEndpointURL = srv.URL
	dhCfg.ModalToken = "tok-r306"
	d, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)

	// Direct QueryModalTask assertions
	snap503, err503 := d.QueryModalTask(context.Background(), "modal-503")
	require.Error(t, err503)
	require.NotNil(t, snap503)
	require.Equal(t, "unknown", snap503.State)

	snapUnk, errUnk := d.QueryModalTask(context.Background(), "modal-200-unknown")
	require.NoError(t, errUnk)
	require.Equal(t, "unknown", snapUnk.State)

	snapBad, errBad := d.QueryModalTask(context.Background(), "modal-200-bad-completed")
	require.Error(t, errBad)
	require.Equal(t, "unknown", snapBad.State)

	// Reconciler must keep all 3 jobs frozen in review with 0 refunds.
	repo := newFakeDHJobRepo()
	now := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	for i, native := range []string{"modal-503", "modal-200-unknown", "modal-200-bad-completed"} {
		id := "job-r306-" + string(rune('a'+i))
		repo.jobs[id] = &DigitalHumanVideoJob{
			DurableVideoJob: DurableVideoJob{
				ID: id, PublicID: "dhv_2222222222222222222222222222222" + string(rune('a'+i)),
				NativeID: native, Model: DigitalHumanModelLatentSyncLite,
				Seconds: 20, State: "review", UserID: 15, CreatedAt: now.Add(-10 * time.Minute),
			},
			Tier:            DigitalHumanTierA1,
			Provider:        "modal",
			StagedOutputKey: "digital-human-staging/u15/" + id + "/attempt_modal_a1_test.mp4",
			UpdatedAt:       now.Add(-5 * time.Minute),
		}
	}
	cfg := &config.Config{DigitalHuman: dhCfg}
	gw := &OpenAIGatewayService{
		cfg:              cfg,
		usageBillingRepo: repo,
		mediaCloud:       NewMediaCloudService(&dhTestMediaCloudStore{}, newFakeDHObjectStore(), nil, cfg),
		dhNow:            func() time.Time { return now },
	}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d })

	sum := gw.ReconcileDigitalHumanJobsOnce(context.Background())
	require.Equal(t, 3, sum.ReviewScanned)
	require.Zero(t, sum.Refunded, "HTTP 503 / unknown Modal status must NEVER trigger refund")
	require.Zero(t, sum.Recovered)
	for _, j := range repo.jobs {
		require.Equal(t, "review", j.State)
	}
}

func TestDigitalHumanR3_07_PresignTo202RestartReconcilePrivateArchiveSettle(t *testing.T) {
	payload := []byte("authentic-modal-private-mp4-video-stream-payload")
	payloadSum := sha256.Sum256(payload)
	payloadSHA := hex.EncodeToString(payloadSum[:])

	objStore := newFakeDHObjectStore()
	mcStore := &dhTestMediaCloudStore{}
	repo := newFakeDHJobRepo()

	var modalPosts atomic.Int32
	var phase atomic.Int32 // 0=pre-restart (202 + poll 503), 1=post-restart (status completed)
	var capturedPutKey string
	var putMu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/modal":
			modalPosts.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			putURL, _ := body["output_put_url"].(string)
			key := strings.TrimPrefix(strings.SplitN(putURL, "?", 2)[0], "https://signed.example.com/")
			putMu.Lock()
			capturedPutKey = key
			putMu.Unlock()
			w.Header().Set("Location", "/status/fc-e2e-restart")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"job_id":"fc-e2e-restart","status":"queued","status_url":"/status/fc-e2e-restart"}`)
		case "/status/fc-e2e-restart":
			if phase.Load() == 0 {
				// Simulate transient disconnect / process restart during polling.
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"status":"unknown","error_type":"ConnectionError"}`)
				return
			}
			// Return a completely unrelated external output_url and intentionally under-reported cost
			// to prove reconciler uses ONLY the persisted StagedOutputKey and enforces the 70% cost floor.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":             "completed",
				"output_url":         "https://untrusted-external.example/should-never-be-parsed-or-fetched.mp4",
				"billed_sec":         100.0,
				"estimated_cost_usd": 0.0001,
				"bytes":              len(payload),
				"sha256":             payloadSHA,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dhCfg := dhTestConfig(srv.URL)
	dhCfg.A1Providers = []string{"modal"}
	dhCfg.ColabEnabled = false
	dhCfg.RunningHubEnabled = false
	dhCfg.ModalEndpointURL = srv.URL + "/modal"
	dhCfg.ModalMonthlyFreeBudgetUSD = 25.0

	cfg := &config.Config{DigitalHuman: dhCfg}
	now := time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)

	// Step 1: Process #1 submits job -> presigns attempt key -> receives 202 -> persists receipt + exact key -> enters review.
	d1, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)
	d1.now = func() time.Time { return now }
	gw1 := &OpenAIGatewayService{
		cfg:              cfg,
		usageBillingRepo: repo,
		mediaCloud:       NewMediaCloudService(mcStore, objStore, nil, cfg),
		dhNow:            func() time.Time { return now },
	}
	gw1.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d1 })
	d1 = gw1.digitalHumanDispatcher()

	origPrepare := dhPrepareMaster
	defer func() { dhPrepareMaster = origPrepare }()
	dhPrepareMaster = func(_ *OpenAIGatewayService, _ context.Context, _ DigitalHumanRequest, dir string, _ int) (string, float64, error) {
		p := filepath.Join(dir, "master.wav")
		require.NoError(t, os.WriteFile(p, makeTestWAV(10), 0o600))
		return p, 10.0, nil
	}

	job := DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "job-r307-e2e", PublicID: "dhv_33333333333333333333333333333333",
			UserID: 42, APIKeyID: 9, GroupID: 1, Model: DigitalHumanModelLatentSyncLite,
			Seconds: 10, State: "pending", CreatedAt: now,
		},
		Tier:      DigitalHumanTierA1,
		Size:      "original",
		InputKind: DigitalHumanInputPlateVideo,
	}
	repo.jobs[job.ID] = &job
	req := DigitalHumanRequest{
		Tier:          DigitalHumanTierA1,
		Engine:        DigitalHumanLatentSync,
		VideoURL:      "https://media.example/plate.mp4",
		AudioURL:      "https://media.example/audio.wav",
		audioStageKey: "digital-human-staging/u42/job-r307-e2e/audio.wav",
	}
	gw1.executeDigitalHumanJob(repo, d1, job, req, "", []string{req.audioStageKey})

	require.EqualValues(t, 1, modalPosts.Load())
	persisted := repo.jobs[job.ID]
	require.Equal(t, "review", persisted.State)
	require.Equal(t, "modal", persisted.Provider)
	require.Equal(t, "fc-e2e-restart", persisted.NativeID)
	putMu.Lock()
	exactStageKey := capturedPutKey
	putMu.Unlock()
	require.True(t, strings.HasPrefix(exactStageKey, "digital-human-staging/u42/job-r307-e2e/attempt_modal_a1_"), "attempt staging key must stay under strict u<uid>/<jobID>/ ownership prefix, got %s", exactStageKey)
	require.Equal(t, exactStageKey, persisted.StagedOutputKey, "202 receipt must persist exact staging key")

	// Step 2: Modal finishes in background and deposits MP4 into private staging.
	objStore.mu.Lock()
	objStore.objects[exactStageKey] = payload
	objStore.mu.Unlock()
	phase.Store(1)

	// Step 3: Process #2 (fresh dispatcher & gateway simulating full restart) reconciles strictly from persisted key.
	var publicGets atomic.Int32
	origFetch := dhMediaFetch
	defer func() { dhMediaFetch = origFetch }()
	dhMediaFetch = func(*http.Request) (*http.Response, error) {
		publicGets.Add(1)
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader("forbidden"))}, nil
	}

	d2, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)
	d2.now = func() time.Time { return now.Add(2 * time.Minute) }
	gw2 := &OpenAIGatewayService{
		cfg:              cfg,
		usageBillingRepo: repo,
		mediaCloud:       NewMediaCloudService(mcStore, objStore, nil, cfg),
		dhNow:            func() time.Time { return now.Add(2 * time.Minute) },
	}
	gw2.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d2 })

	sum := gw2.ReconcileDigitalHumanJobsOnce(context.Background())
	require.Equal(t, 1, sum.ReviewScanned)
	require.Equal(t, 1, sum.Recovered)
	require.Zero(t, sum.Refunded)
	require.Zero(t, publicGets.Load(), "reconciler must never perform unauthenticated public GET")
	require.EqualValues(t, 1, modalPosts.Load(), "reconciler must never resubmit paid work")

	require.Equal(t, "completed", persisted.State)
	require.NotEmpty(t, persisted.MediaObjectKey)
	require.InDelta(t, 100*dhModalL4RateUSDPerSec, persisted.EstimatedCostUSD, 1e-9, "reconciler must apply the same 70% engine-rate cost floor")
	require.Contains(t, objStore.deleted, exactStageKey)
	require.InDelta(t, 100*dhModalL4RateUSDPerSec, d2.Snapshot().ModalSpentUSD, 1e-9)

	// Step 4: Ownership verification blocks foreign-user persisted staging key.
	_, ownErr := gw2.validateDigitalHumanStagingKeyForJob(*persisted, "digital-human-staging/u999/job-r307-e2e/attempt_modal_a1_evil.mp4")
	require.Error(t, ownErr)
}

func TestDigitalHumanR3_08_Modal202ReceiptPersistFailureStopsAndReviews(t *testing.T) {
	var modalPosts, modalPolls, rhPosts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/modal":
			modalPosts.Add(1)
			w.Header().Set("Location", "/status/fc-persist-fail")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"job_id":"fc-persist-fail","status":"queued","status_url":"/status/fc-persist-fail"}`)
		case "/status/fc-persist-fail":
			modalPolls.Add(1)
			_, _ = io.WriteString(w, `{"status":"running"}`)
		case "/task/openapi/create":
			rhPosts.Add(1)
			_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"rh-should-not-run"}}`)
		}
	}))
	defer srv.Close()

	dhCfg := dhTestConfig(srv.URL)
	dhCfg.A1Providers = []string{"modal", "runninghub"}
	dhCfg.ColabEnabled = false
	d, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)

	repo := newFakeDHJobRepo()
	repo.recordSubmissionErr = errors.New("postgres write timeout")
	objStore := newFakeDHObjectStore()
	cfg := &config.Config{DigitalHuman: dhCfg}
	gw := &OpenAIGatewayService{
		cfg:              cfg,
		usageBillingRepo: repo,
		mediaCloud:       NewMediaCloudService(&dhTestMediaCloudStore{}, objStore, nil, cfg),
	}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d })
	var alertSent atomic.Int32
	gw.SetDigitalHumanAlertSender(fakeFeishuAlertSender(func(_ context.Context, text string) error {
		if strings.Contains(text, "fc-persist-fail") {
			alertSent.Add(1)
		}
		return nil
	}))

	origPrepare := dhPrepareMaster
	defer func() { dhPrepareMaster = origPrepare }()
	dhPrepareMaster = func(_ *OpenAIGatewayService, _ context.Context, _ DigitalHumanRequest, dir string, _ int) (string, float64, error) {
		p := filepath.Join(dir, "master.wav")
		require.NoError(t, os.WriteFile(p, makeTestWAV(8), 0o600))
		return p, 8.0, nil
	}

	job := DigitalHumanVideoJob{
		DurableVideoJob: DurableVideoJob{
			ID: "job-r308", PublicID: "dhv_44444444444444444444444444444444",
			UserID: 12, Model: DigitalHumanModelLatentSyncLite, Seconds: 8, State: "pending",
		},
		Tier:      DigitalHumanTierA1,
		InputKind: DigitalHumanInputPlateVideo,
	}
	repo.jobs[job.ID] = &job
	gw.executeDigitalHumanJob(repo, gw.digitalHumanDispatcher(), job, DigitalHumanRequest{
		Tier:          DigitalHumanTierA1,
		Engine:        DigitalHumanLatentSync,
		VideoURL:      "https://media.example/plate.mp4",
		AudioURL:      "https://media.example/audio.wav",
		audioStageKey: "digital-human-staging/u12/job-r308/audio.wav",
	}, "", []string{"digital-human-staging/u12/job-r308/audio.wav"})

	require.EqualValues(t, 1, modalPosts.Load())
	require.Zero(t, modalPolls.Load(), "failed 202 receipt persistence must abort polling immediately")
	require.Zero(t, rhPosts.Load(), "failed 202 receipt persistence must NEVER fail over to RunningHub")
	require.Equal(t, "review", repo.jobs[job.ID].State, "must freeze in review and never refund")
	require.Equal(t, "fc-persist-fail", repo.jobs[job.ID].NativeID)
	require.Equal(t, "SUBMISSION_PERSIST_FAILED", repo.jobs[job.ID].FailureCode)
	require.EqualValues(t, 1, alertSent.Load())
}

type fakeFeishuAlertSender func(ctx context.Context, text string) error

func (f fakeFeishuAlertSender) SendText(ctx context.Context, text string) error { return f(ctx, text) }

func TestDigitalHumanR3_09_ModalBudgetFailClosedRestartInFlightAndConcurrency(t *testing.T) {
	var modalPosts, rhPosts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/modal":
			modalPosts.Add(1)
			time.Sleep(15 * time.Millisecond)
			_, _ = io.WriteString(w, `{"output_url":"https://media.example/m.mp4","billed_sec":10,"bytes":1024,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
		case "/task/openapi/create":
			rhPosts.Add(1)
			_, _ = io.WriteString(w, `{"code":0,"data":{"taskId":"rh-fallback"}}`)
		case "/task/openapi/status":
			_, _ = io.WriteString(w, `{"code":0,"data":"SUCCESS"}`)
		case "/task/openapi/outputs":
			_, _ = io.WriteString(w, `{"code":0,"data":[{"fileUrl":"https://media.example/rh.mp4","fileType":"mp4"}]}`)
		}
	}))
	defer srv.Close()

	baseCfg := dhTestConfig(srv.URL)
	baseCfg.A1Providers = []string{"modal", "runninghub"}
	baseCfg.ColabEnabled = false
	baseCfg.RunningHubA1WorkflowID = "wf-a1"
	baseCfg.ModalMonthlyFreeBudgetUSD = 25.0
	baseCfg.ModalTimeoutSeconds = 2400 // A1 L4 reserve = 2400 * 0.000270 = $0.648

	reqA1 := DigitalHumanRequest{
		Tier:         DigitalHumanTierA1,
		VideoURL:     "https://media.example/in.mp4",
		AudioURL:     "https://media.example/in.wav",
		OutputPutURL: "https://media.example/out.mp4?sig=1",
	}

	// 1. Fresh OpsService dispatcher before ledger sync is bound -> fail closed, falls back to RunningHub.
	ops := &OpsService{cfg: &config.Config{DigitalHuman: baseCfg}}
	res, err := ops.DigitalHumanDispatcher().Dispatch(context.Background(), reqA1)
	require.NoError(t, err)
	require.Equal(t, "runninghub", res.Provider)
	require.Contains(t, res.FallbackTrace, "modal:BUDGET_LEDGER_UNSYNCED")
	require.Zero(t, modalPosts.Load())

	// 2. Ledger query failure -> fail closed, falls back to RunningHub.
	dFail, err := NewDigitalHumanDispatcher(baseCfg)
	require.NoError(t, err)
	dFail.SetModalLedgerSync(func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
		return DigitalHumanMonthlyLedgerSnapshot{}, errors.New("db unreachable")
	})
	res, err = dFail.Dispatch(context.Background(), reqA1)
	require.NoError(t, err)
	require.Equal(t, "runninghub", res.Provider)
	require.Contains(t, res.FallbackTrace, "modal:BUDGET_LEDGER_UNSYNCED")
	require.Zero(t, modalPosts.Load())

	// 3. Restart with $24.99 / $25.00 persisted in DB -> refuses Modal on very first request.
	dSpent, err := NewDigitalHumanDispatcher(baseCfg)
	require.NoError(t, err)
	dSpent.SetModalLedgerSync(func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
		return DigitalHumanMonthlyLedgerSnapshot{SettledUSD: 24.99}, nil
	})
	res, err = dSpent.Dispatch(context.Background(), reqA1)
	require.NoError(t, err)
	require.Equal(t, "runninghub", res.Provider)
	require.Contains(t, res.FallbackTrace, "modal:BUDGET_EXHAUSTED")
	require.Zero(t, modalPosts.Load())

	// 4. Restart with $24.00 settled + 1 unbilled in-flight/review A1 Modal job ($0.648 reserve)
	//    -> 24.00 + 0.648 + 0.648 = 25.296 > 25.00 -> refuses Modal.
	dInFlight, err := NewDigitalHumanDispatcher(baseCfg)
	require.NoError(t, err)
	dInFlight.SetModalLedgerSync(func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
		return DigitalHumanMonthlyLedgerSnapshot{SettledUSD: 24.00, InFlightA1: 1}, nil
	})
	res, err = dInFlight.Dispatch(context.Background(), reqA1)
	require.NoError(t, err)
	require.Equal(t, "runninghub", res.Provider)
	require.Contains(t, res.FallbackTrace, "modal:BUDGET_EXHAUSTED")
	require.Zero(t, modalPosts.Load())

	// 5. Concurrent admission against $1.50 remaining budget (reserve=$0.648 each -> at most 2 concurrent admissions).
	cConc := baseCfg
	cConc.A1Providers = []string{"modal"}
	cConc.ModalMonthlyFreeBudgetUSD = 1.50
	dConc, err := NewDigitalHumanDispatcher(cConc)
	require.NoError(t, err)
	dConc.SetModalLedgerSync(func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
		return DigitalHumanMonthlyLedgerSnapshot{SettledUSD: 0}, nil
	})
	var admitted, rejected atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := dConc.Dispatch(context.Background(), reqA1); err == nil {
				admitted.Add(1)
			} else {
				rejected.Add(1)
			}
		}()
	}
	wg.Wait()
	require.LessOrEqual(t, admitted.Load(), int32(2), "concurrent in-flight reservations must never exceed $1.50 budget")
	require.GreaterOrEqual(t, rejected.Load(), int32(10))
}

func TestDigitalHumanR3_10_StrictPaidDeadlineWindowAndSegmentedSerialBudget(t *testing.T) {
	var modalPosts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		modalPosts.Add(1)
		_, _ = io.WriteString(w, `{"output_url":"https://media.example/m.mp4","billed_sec":10,"bytes":1024,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	}))
	defer srv.Close()

	c := dhTestConfig(srv.URL)
	c.A1Providers = []string{"modal"}
	c.ModalTimeoutSeconds = 2700
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)

	// 1100s remaining < 2700s + 120s required -> must refuse paid Modal admission.
	shortCtx, cancelShort := context.WithTimeout(context.Background(), 1100*time.Second)
	defer cancelShort()
	_, err = d.Dispatch(shortCtx, DigitalHumanRequest{
		Tier:         DigitalHumanTierA1,
		VideoURL:     "https://media.example/in.mp4",
		AudioURL:     "https://media.example/in.wav",
		OutputPutURL: "https://media.example/out.mp4?sig=1",
	})
	var de *DigitalHumanError
	require.ErrorAs(t, err, &de)
	require.Equal(t, "DEADLINE_INSUFFICIENT", de.Code)
	require.Zero(t, modalPosts.Load())

	// 3000s remaining > 2700s + 120s required -> admitted cleanly.
	longCtx, cancelLong := context.WithTimeout(context.Background(), 3000*time.Second)
	defer cancelLong()
	res, err := d.Dispatch(longCtx, DigitalHumanRequest{
		Tier:         DigitalHumanTierA1,
		VideoURL:     "https://media.example/in.mp4",
		AudioURL:     "https://media.example/in.wav",
		OutputPutURL: "https://media.example/out.mp4?sig=1",
	})
	require.NoError(t, err)
	require.Equal(t, "modal", res.Provider)
	require.EqualValues(t, 1, modalPosts.Load())

	// 180s portrait I2V (5 sequential segments @ 40s target) with Colab 2400s -> Modal 2700s:
	// outer execution budget must cover 5 * (2400 + 2700) seconds plus stitching/archive headroom.
	cfg := &config.Config{DigitalHuman: config.DefaultDigitalHumanConfig()}
	cfg.DigitalHuman.Enabled = true
	cfg.DigitalHuman.ColabEnabled = true
	cfg.DigitalHuman.ModalEnabled = true
	cfg.DigitalHuman.RunningHubEnabled = false
	cfg.DigitalHuman.ColabRequestTimeoutSeconds = 2400
	cfg.DigitalHuman.ModalTimeoutSeconds = 2700
	cfg.DigitalHuman.B1Providers = []string{"colab_big", "modal"}
	cfg.DigitalHuman.SegmentTargetSeconds = 40
	gw := &OpenAIGatewayService{cfg: cfg}
	budget := gw.digitalHumanExecuteTimeout(180, DigitalHumanInputPortraitImage)
	minExpected := 5*time.Duration(2400+2700)*time.Second + 20*time.Minute
	require.GreaterOrEqual(t, budget, minExpected, "180s 5-segment I2V outer budget must cover worst-case serial Colab->Modal chain per segment")
}
