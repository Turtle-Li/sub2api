//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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

func TestDigitalHumanTransientThenConfirmedRefund(t *testing.T) {
	var gets, posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			var input map[string]any
			_ = json.NewDecoder(r.Body).Decode(&input)
			if sec, ok := input["deadline_sec"].(float64); !ok || sec < 3230 || sec > 3240 {
				t.Error("missing worker deadline")
			}
			w.WriteHeader(202)
			_, _ = io.WriteString(w, `{"job_id":"fc-paid"}`)
			return
		}
		if r.URL.Path != "/status/fc-paid" {
			t.Error("unexpected status endpoint")
		}
		switch gets.Add(1) {
		case 1:
			w.WriteHeader(503)
		case 2:
			w.WriteHeader(429)
		case 3:
			_, _ = io.WriteString(w, `{"status":"unknown"}`)
		case 4:
			_, _ = io.WriteString(w, `{"status":"uploading"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"failed","stage":"upload","error_code":"MODAL_UPLOAD_TIMEOUT","detail":"https://bad.example/?secret=leak"}`)
		}
	}))
	defer server.Close()
	c := dhTestConfig(server.URL)
	c.B1Providers = []string{"modal", "ppio"}
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	d.providers["modal"].(*dhAdapter).pollInterval = time.Millisecond
	repo := newFakeDHJobRepo()
	cfg := &config.Config{DigitalHuman: c}
	gw := &OpenAIGatewayService{cfg: cfg, mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, newFakeDHObjectStore(), nil, cfg), usageBillingRepo: repo}
	job := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "job", UserID: 7, State: "pending", Seconds: 10}, Tier: DigitalHumanTierB1}
	saved := job
	repo.jobs[job.ID] = &saved
	orig := dhPrepareMaster
	t.Cleanup(func() { dhPrepareMaster = orig })
	dhPrepareMaster = func(*OpenAIGatewayService, context.Context, DigitalHumanRequest, string, int) (string, float64, error) {
		return "", 10, nil
	}
	req := dhTestRequest()
	req.audioStageKey = "digital-human-staging/u7/job/audio.wav"
	observer := &failingDHObserver{
		DigitalHumanVideoJobRepository: repo,
		started:                        make(chan struct{}),
		release:                        make(chan struct{}),
		done:                           make(chan DigitalHumanDispatchPatch, 4),
	}
	close(observer.release) // Even a failed preparing write must not suppress later attempts.
	gw.executeDigitalHumanJob(observer, d, job, req, "", nil)
	for _, phase := range []string{"start", "submitted", "failed"} {
		select {
		case patch := <-observer.done:
			require.Equal(t, phase, patch.Current.Status)
			if phase == "failed" {
				require.Equal(t, saved.FailureCode, patch.Current.Code)
				require.Equal(t, saved.NativeID, patch.Current.ExternalJobID)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %s observation", phase)
		}
	}
	require.EqualValues(t, 1, posts.Load())
	require.EqualValues(t, 5, gets.Load())
	require.Equal(t, "failed", saved.State)
	require.Equal(t, "fc-paid", saved.NativeID)
	require.Equal(t, "MODAL_UPLOAD_TIMEOUT", saved.FailureCode)
	event := d.Snapshot().RecentEvents[0]
	require.Equal(t, "upload", event.Stage)
	require.Equal(t, "transfer_network", event.Category)
	require.Equal(t, saved.FailureCode, event.UpstreamCode)
	require.False(t, event.UncertainPaidSubmission)
	raw, _ := json.Marshal(event)
	require.NotContains(t, string(raw), "leak")
}
func TestDigitalHumanUncertainLedgerReadmitsWithRoom(t *testing.T) {
	var n atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"job_id":"fc-original"}`)
			return
		}
		_, _ = io.WriteString(w, `{"output_url":"https://media.example/out.mp4","billed_sec":10,"bytes":10,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	}))
	defer server.Close()
	c := dhTestConfig(server.URL)
	c.B1Providers = []string{"modal"}
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	d.RequireModalLedger()
	d.SetModalLedgerSync(func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
		return DigitalHumanMonthlyLedgerSnapshot{InFlightB1: 1}, nil
	})
	_, err = d.Dispatch(t.Context(), dhTestRequest())
	var de *DigitalHumanError
	require.ErrorAs(t, err, &de)
	require.True(t, de.UncertainPaidSubmission)
	require.NoError(t, d.SyncModalLedger(t.Context()))
	_, err = d.Dispatch(t.Context(), dhTestRequest())
	require.NoError(t, err)
	require.EqualValues(t, 2, n.Load())
}
func TestDigitalHumanModalLostAndExpiredUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := "lost"
		if strings.Contains(r.URL.Path, "unknown") {
			status = "unknown"
		}
		_, _ = fmt.Fprintf(w, `{"status":%q}`, status)
	}))
	defer server.Close()
	c := dhTestConfig(server.URL)
	c.RunningHubEnabled = false
	cfg := &config.Config{DigitalHuman: c}
	d, err := NewDigitalHumanDispatcher(c)
	require.NoError(t, err)
	repo := newFakeDHJobRepo()
	objects := newFakeDHObjectStore()
	gw := &OpenAIGatewayService{cfg: cfg, usageBillingRepo: repo, mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, objects, nil, cfg)}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return d })
	for _, id := range []string{"lost-found", "lost-missing", "unknown-missing", "unknown-fresh", "pre-submit"} {
		job := &DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: id, PublicID: id, UserID: 1, NativeID: id, Seconds: 10, State: "review", CreatedAt: time.Now().Add(-8 * time.Hour)}, Provider: "modal", StagedOutputKey: "digital-human-staging/u1/" + id + "/attempt_modal_a1_t.mp4"}
		repo.jobs[id] = job
		switch id {
		case "lost-found":
			objects.objects[job.StagedOutputKey] = []byte("0000ftypisomvideo")
		case "unknown-fresh":
			job.CreatedAt = time.Now()
			job.ReviewReason = "handoff_poll"
		case "pre-submit":
			job.NativeID = ""
			job.ReviewReason = "expired_before_submit"
		}
	}
	sum := gw.ReconcileDigitalHumanJobsOnce(t.Context())
	require.Equal(t, 1, sum.Recovered)
	require.Equal(t, 3, sum.Refunded)
	require.Equal(t, "completed", repo.jobs["lost-found"].State)
	require.Equal(t, "review", repo.jobs["unknown-fresh"].State)
	require.Equal(t, "MODAL_LOST", repo.jobs["unknown-missing"].FailureCode)
	require.Equal(t, "MODAL_LOST", repo.jobs["lost-missing"].FailureCode)
}

type dhTicketRepo struct {
	*fakeDHJobRepo
	claimed bool
	receipt DigitalHumanUploadReceipt
}

func (r *dhTicketRepo) DigitalHumanVideoJobs() DigitalHumanVideoJobRepository { return r }
func (r *dhTicketRepo) ClaimDigitalHumanUpload(context.Context, string, int64, string, string) (time.Time, bool, error) {
	if r.claimed {
		return time.Time{}, false, nil
	}
	r.claimed = true
	return time.Now(), true, nil
}
func (r *dhTicketRepo) FinishDigitalHumanUpload(_ context.Context, _ string, _ time.Time, m DigitalHumanUploadReceipt) error {
	r.claimed = m.OK
	r.receipt = m
	return nil
}
func (r *dhTicketRepo) DigitalHumanUploadDigest(context.Context, string) (DigitalHumanUploadReceipt, error) {
	return r.receipt, nil
}
func TestDigitalHumanTokyoTicketRetryAndReplay(t *testing.T) {
	c := dhTestConfig("https://example.com")
	cfg := &config.Config{DigitalHuman: c}
	objects := newFakeDHObjectStore()
	cloud := NewMediaCloudService(&dhTestMediaCloudStore{}, objects, nil, cfg)
	repo := &dhTicketRepo{fakeDHJobRepo: newFakeDHJobRepo()}
	gw := &OpenAIGatewayService{cfg: cfg, usageBillingRepo: repo, mediaCloud: cloud}
	sign := func() (string, string, error) {
		return cloud.PresignDigitalHumanAttemptOutputPut(t.Context(), 7, "job", "modal", 1)
	}
	_, u, err := sign()
	require.NoError(t, err)
	require.Contains(t, u, "signed.example.com")
	cfg.DigitalHuman.TokyoIngestEnabled = true
	cfg.DigitalHuman.TokyoIngestBaseURL = "https://tokyo.example"
	_, _, err = sign()
	require.Error(t, err)
	cfg.DigitalHuman.TokyoIngestSecret = strings.Repeat("k", 32)
	key, u, err := sign()
	require.NoError(t, err)
	token := strings.TrimPrefix(u, "https://tokyo.example"+DigitalHumanUploadPrefix)
	require.NotEqual(t, u, token)
	film := "0000ftypisomabc"
	put := func(token, body string, n int64) int {
		_, code := gw.IngestDigitalHumanUpload(t.Context(), token, strings.NewReader(body), n)
		return code
	}
	require.Equal(t, 403, put(token+"x", film, -1))
	signed := func(ticket dhUploadTicket) string {
		data, err := json.Marshal(ticket)
		require.NoError(t, err)
		payload := base64.RawURLEncoding.EncodeToString(data)
		return payload + "." + dhTicketMAC(cfg.DigitalHuman.TokyoIngestSecret, payload)
	}
	ticket, valid := cloud.verifyDigitalHumanUpload(token)
	require.True(t, valid)
	expired := ticket
	expired.Exp = time.Now().Unix() - 1
	require.Equal(t, 403, put(signed(expired), film, -1))
	foreign := ticket
	foreign.UserID = 8
	require.Equal(t, 403, put(signed(foreign), film, -1))
	small := ticket
	small.MaxBytes = 12
	require.Equal(t, 413, put(signed(small), film, -1))
	func() {
		for i := 0; i < 2; i++ {
			dhUploadSlots <- struct{}{}
			defer func() { <-dhUploadSlots }()
		}
		require.Equal(t, 429, put(token, film, -1))
	}()
	require.Equal(t, 413, put(token, film, 300000001))
	require.Equal(t, 415, put(token, "not-a-video-xxxx", -1))
	require.Equal(t, 400, put(token, film, 100))
	objects.putErr = errors.New("temporary")
	require.Equal(t, 502, put(token, film, -1))
	objects.putErr = nil
	require.Equal(t, 200, put(token, film, -1))
	require.Equal(t, key, repo.receipt.StageKey)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(film))), repo.receipt.SHA256)
	require.Equal(t, 409, put(token, film+"changed", -1))
	require.Equal(t, film, string(objects.objects[key]))
}
func TestDigitalHumanSegmentOutcome(t *testing.T) {
	clean := errors.New("rejected")
	confirmed := &DigitalHumanError{RefundEligible: true, ExternalJobID: "seg", Code: "MODAL_UPLOAD_TIMEOUT"}
	unknown := &DigitalHumanError{UncertainPaidSubmission: true}
	require.ErrorIs(t, dhSegmentOutcome(clean, false, nil, nil), clean)
	require.True(t, dhSegmentOutcome(clean, false, nil, confirmed).(*DigitalHumanError).RefundEligible)
	require.Same(t, unknown, dhSegmentOutcome(clean, false, unknown, confirmed))
	require.True(t, dhSegmentOutcome(confirmed, true, nil, confirmed).(*DigitalHumanError).UncertainPaidSubmission)
}

func TestDigitalHumanModalSubmitRefusalRequiresNoReceipt(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		refused bool
	}{{500, "service unavailable", true}, {503, "temporary overload", true}, {500, `{"job_id":"fc-accepted"}`, false}, {503, `{"job_id":"fc-accepted"}`, false}} {
		t.Run(fmt.Sprint(tc.status, tc.refused), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c := dhTestConfig(srv.URL)
			c.B1Providers = []string{"modal"}
			d, err := NewDigitalHumanDispatcher(c)
			require.NoError(t, err)
			req := dhTestRequest()
			var saved string
			req.onSubmission = func(_, id, _ string) error { saved = id; return nil }
			_, err = d.Dispatch(t.Context(), req)
			var failure *DigitalHumanError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, tc.refused, dhMayAdvance(failure))
			require.Equal(t, !tc.refused, failure.UncertainPaidSubmission)
			if !tc.refused {
				require.Equal(t, "fc-accepted", saved)
			} else {
				require.Empty(t, saved)
			}
		})
	}
}

type dhCopyOnly struct {
	*fakeDHObjectStore
	copies  int
	copyErr error
	opens   int
	ct      string
}

func (s *dhCopyOnly) CopyObject(ctx context.Context, src, dst, ct string, metadata map[string]string) error {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Minute || metadata["bytes"] != "42" || !dhSHA256Pattern.MatchString(metadata["sha256"]) {
		return errors.New("invalid copy")
	}
	s.copies++
	s.ct = ct
	return s.copyErr
}

func (s *dhCopyOnly) Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	s.opens++
	return s.fakeDHObjectStore.Open(ctx, key)
}

func TestDigitalHumanCopyWithoutDownloadingFilm(t *testing.T) {
	cfg := &config.Config{DigitalHuman: dhTestConfig("https://example.com")}
	store := &dhCopyOnly{fakeDHObjectStore: newFakeDHObjectStore()}
	repo := &dhTicketRepo{fakeDHJobRepo: newFakeDHJobRepo()}
	gw := &OpenAIGatewayService{cfg: cfg, usageBillingRepo: repo, mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, store, nil, cfg)}
	j := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "job", PublicID: "receipt", UserID: 7, Seconds: 10}, Provider: "modal", StagedOutputKey: "digital-human-staging/u7/job/attempt_modal_a1_t.mp4"}
	result := &DigitalHumanResult{Provider: "modal", OutputBytes: 42, OutputSHA256: strings.Repeat("a", 64)}
	k, err := gw.archiveDigitalHumanResult(t.Context(), j, result, j.StagedOutputKey)
	require.NoError(t, err)
	require.NotEmpty(t, k)
	require.Equal(t, 1, store.copies)
	repo.receipt = DigitalHumanUploadReceipt{OK: true, StageKey: j.StagedOutputKey, Bytes: 42, SHA256: strings.Repeat("b", 64), ContentType: "video/webm"}
	_, err = gw.archiveDigitalHumanResult(t.Context(), j, result, j.StagedOutputKey)
	require.Error(t, err)
	require.Equal(t, 1, store.copies)
	k, err = gw.recoverLostModal(t.Context(), &j)
	require.NoError(t, err)
	require.NotEmpty(t, k)
	require.Equal(t, 2, store.copies)
	require.Equal(t, "video/webm", store.ct)
	require.Zero(t, store.opens)
}

func TestDigitalHumanCopyPrivateStagingFallback(t *testing.T) {
	film := []byte("0000ftypisom" + strings.Repeat("x", 30))
	result := &DigitalHumanResult{Provider: "modal", OutputBytes: int64(len(film)), OutputSHA256: fmt.Sprintf("%x", sha256.Sum256(film))}
	job := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "job", PublicID: "receipt", UserID: 7, Seconds: 10}, Provider: "modal", StagedOutputKey: "digital-human-staging/u7/job/attempt_modal_a1_t.mp4"}
	for _, tc := range []struct {
		name    string
		copyErr error
		missing bool
	}{
		{"unsupported copy", errors.New("copy rejected"), false},
		{"missing source", fmt.Errorf("source HEAD: %w", ErrBatchImageDeliveryObjectMissing), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{DigitalHuman: dhTestConfig("https://example.com")}
			store := &dhCopyOnly{fakeDHObjectStore: newFakeDHObjectStore(), copyErr: tc.copyErr}
			// Keep the object readable even in the missing case to detect accidental fallback.
			store.objects[job.StagedOutputKey] = film
			gw := &OpenAIGatewayService{cfg: cfg, usageBillingRepo: newFakeDHJobRepo(), mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, store, nil, cfg)}
			key, err := gw.archiveDigitalHumanResult(t.Context(), job, result, job.StagedOutputKey)
			require.Equal(t, 1, store.copies)
			if tc.missing {
				require.ErrorIs(t, err, ErrBatchImageDeliveryObjectMissing)
				require.Empty(t, key)
				require.Zero(t, store.opens)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, store.opens)
			require.NotEmpty(t, key)
			require.NotEqual(t, job.StagedOutputKey, key)
			require.Equal(t, film, store.objects[key])
		})
	}
}

func TestDigitalHumanIngestSpoolReservesActiveWriters(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	if os.TempDir() != tmp {
		t.Skip("OS does not use a per-test temp directory")
	}
	dir := filepath.Join(tmp, "sub2-dh-ingest")
	require.NoError(t, os.Mkdir(dir, 0700))
	for i := 0; i < 7; i++ {
		require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("video-%d", i)), nil, 0600))
	}
	_, err := dhUploadTemp()
	require.Error(t, err)
	past := time.Now().Add(-5 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "video-0"), past, past))
	f, err := dhUploadTemp()
	require.NoError(t, err)
	require.NoError(t, f.Close())
}
