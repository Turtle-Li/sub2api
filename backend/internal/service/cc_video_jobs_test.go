//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type ccMemoryStore struct {
	BatchImageUpscaleObjectStore
	mu             sync.Mutex
	puts, deleted  []string
	failSign       bool
	requiredPrefix string
	objects        map[string][]byte
	contentTypes   map[string]string
}

func (s *ccMemoryStore) Put(_ context.Context, k, ct string, r io.Reader, _ int64) error {
	if s.requiredPrefix != "" && !strings.HasPrefix(k, s.requiredPrefix) {
		return errors.New("COS object key is outside allowed prefix")
	}
	var b []byte
	if r != nil {
		var err error
		b, err = io.ReadAll(r)
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts = append(s.puts, k)
	if r != nil {
		if s.objects == nil {
			s.objects = map[string][]byte{}
			s.contentTypes = map[string]string{}
		}
		s.objects[k] = b
		s.contentTypes[k] = ct
	}
	return nil
}
func (s *ccMemoryStore) Open(_ context.Context, k string) (io.ReadCloser, int64, string, error) {
	if s.requiredPrefix != "" && !strings.HasPrefix(k, s.requiredPrefix) {
		return nil, 0, "", errors.New("COS object key is outside allowed prefix")
	}
	s.mu.Lock()
	b, ok := s.objects[k]
	ct := s.contentTypes[k]
	s.mu.Unlock()
	if !ok {
		return nil, 0, "", errors.New("object not found")
	}
	return io.NopCloser(strings.NewReader(string(b))), int64(len(b)), ct, nil
}
func (s *ccMemoryStore) PresignGet(_ context.Context, k, _ string, ttl time.Duration) (string, error) {
	if s.failSign || ttl != time.Hour {
		return "", errors.New("signing failed")
	}
	if s.requiredPrefix != "" && !strings.HasPrefix(k, s.requiredPrefix) {
		return "", errors.New("CDN object key is outside allowed prefix")
	}
	return "https://cos.example.org/" + k + "?sig=private", nil
}
func (s *ccMemoryStore) Delete(_ context.Context, keys []string) error {
	for _, k := range keys {
		if s.requiredPrefix != "" && !strings.HasPrefix(k, s.requiredPrefix) {
			return errors.New("COS object key is outside allowed prefix")
		}
	}
	s.mu.Lock()
	s.deleted = append(s.deleted, keys...)
	s.mu.Unlock()
	return nil
}

type ccTestLedger struct {
	archiveKey string
	UsageBillingRepository
	CCVideoJobRepository
	job                    DurableVideoJob
	reservations, finishes int
	refunded               float64
	failReceipt            bool
	retryDue               time.Time
	data                   []byte
}

func (r *ccTestLedger) ConsumeCCOverloadRetry(_ context.Context, id string, count int) (bool, error) {
	if r.job.ID != id || r.job.State != "submitting" || r.job.OverloadRetryCount != count || count >= 2 {
		return false, nil
	}
	r.job.OverloadRetryCount++
	return true, nil
}
func (r *ccTestLedger) ScheduleCCOverloadRetry(_ context.Context, j DurableVideoJob, delay time.Duration) (bool, error) {
	if r.job.ID != j.ID || r.job.State != j.State || r.job.NativeID != j.NativeID || r.job.ReviewReason != "" || r.job.OverloadRetryCount != j.OverloadRetryCount || j.OverloadRetryCount >= 2 || len(r.job.RetryPayload) == 0 {
		return false, nil
	}
	r.job.OverloadRetryCount++
	r.job.NativeID, r.job.State, r.job.ReviewReason = "", "submitting", "overload_retry"
	r.retryDue = time.Now().Add(delay)
	return true, nil
}
func (r *ccTestLedger) ClaimCCOverloadRetry(context.Context) (*DurableVideoJob, error) {
	if r.job.State != "submitting" || r.job.ReviewReason != "overload_retry" || time.Now().Before(r.retryDue) {
		return nil, nil
	}
	r.job.ReviewReason = ""
	j := r.job
	return &j, nil
}
func (r *ccTestLedger) AttachCCPendingReceipt(ctx context.Context, j DurableVideoJob, native string, payload []byte) error {
	if err := r.AttachVideoReceipt(ctx, j.ID, j.PublicID, native); err != nil {
		return err
	}
	if j.OverloadRetryCount < 2 {
		r.job.RetryPayload = payload
	} else {
		r.job.RetryPayload = nil
	}
	return nil
}
func (r *ccTestLedger) FinishCCFailure(ctx context.Context, j DurableVideoJob) (bool, error) {
	if r.job.NativeID != j.NativeID || r.job.State != j.State || r.job.OverloadRetryCount != j.OverloadRetryCount {
		return false, nil
	}
	r.job.FailureCode, r.job.FailureMessage = j.FailureCode, j.FailureMessage
	return r.FinishVideoJob(ctx, j.ID, "failed")
}

func (r *ccTestLedger) CCVideoJobs() CCVideoJobRepository { return r }
func (r *ccTestLedger) ReserveVideoJob(_ context.Context, j DurableVideoJob, _ bool) error {
	r.job = j
	r.reservations++
	return nil
}
func (r *ccTestLedger) AttachVideoReceipt(_ context.Context, _, _, native string) error {
	if r.failReceipt {
		return errors.New("lost receipt")
	}
	r.job.NativeID = native
	r.job.State = "pending"
	return nil
}
func (r *ccTestLedger) ClaimCCCleanup(context.Context) (*DurableVideoJob, error) { return nil, nil }
func (r *ccTestLedger) FinishCCCleanup(context.Context, string) error            { return nil }
func (r *ccTestLedger) ClaimVideoJob(context.Context) (*DurableVideoJob, error) {
	if r.job.State != "pending" || r.job.DeliveryPhase != "" {
		return nil, nil
	}
	j := r.job
	return &j, nil
}
func (r *ccTestLedger) AttachCCGeneratedReceipt(ctx context.Context, id, publicID, native string, deadline time.Time) (bool, error) {
	if err := r.AttachVideoReceipt(ctx, id, publicID, native); err != nil {
		return false, err
	}
	return r.MarkCCUpstreamSucceeded(ctx, id, deadline)
}
func (r *ccTestLedger) MarkCCUpstreamSucceeded(_ context.Context, id string, end time.Time) (bool, error) {
	if r.job.ID != id || r.job.DeliveryPhase != "" {
		return false, nil
	}
	r.job.DeliveryPhase, r.job.ArchiveDeadlineAt = "archiving", &end
	r.job.RetryPayload = nil
	return true, nil
}
func (r *ccTestLedger) ClaimCCArchiveJob(_ context.Context, token string, _ time.Duration) (*DurableVideoJob, error) {
	if r.job.DeliveryPhase != "archiving" || r.job.ArchiveLeaseToken != "" {
		return nil, nil
	}
	r.job.ArchiveAttempts++
	r.job.ArchiveLeaseToken = token
	j := r.job
	return &j, nil
}
func (r *ccTestLedger) ClaimCCSettleJob(context.Context) (*DurableVideoJob, error) {
	if r.job.DeliveryPhase != "archived" || r.job.State == "completed" {
		return nil, nil
	}
	j := r.job
	return &j, nil
}
func (r *ccTestLedger) MarkCCArchiveRetry(_ context.Context, id, token string, _ time.Time, code, msg string) error {
	if r.job.ID == id && r.job.ArchiveLeaseToken == token {
		r.job.ArchiveLeaseToken = ""
		r.job.FailureCode = code
		r.job.FailureMessage = msg
	}
	return nil
}
func (r *ccTestLedger) PersistCCArchiveAttempt(_ context.Context, id, token, previous, candidate string) (string, error) {
	if r.job.ID != id || token == "" || r.job.ArchiveLeaseToken != token || previous != "" && previous != r.archiveKey {
		return "", errors.New("lease or key changed")
	}
	if r.archiveKey == "" || previous != "" {
		r.archiveKey = candidate
	}
	return r.archiveKey, nil
}

func (r *ccTestLedger) SaveCCPreSettlementDelivery(_ context.Context, id, token, kind, key string, b []byte) (bool, error) {
	if r.job.ID != id || r.job.ArchiveLeaseToken != token || r.job.DeliveryPhase != "archiving" {
		return false, nil
	}
	r.job.DeliveryPhase, r.job.CCDeliveryType, r.job.CCDeliveryObjectKey, r.data = "archived", kind, key, b
	return true, nil
}
func (r *ccTestLedger) RecordCCFailureDetail(_ context.Context, _, code, msg string) error {
	r.job.FailureCode, r.job.FailureMessage = code, msg
	return nil
}
func (r *ccTestLedger) ParkCCDelivery(ctx context.Context, id, token, code, msg string) (bool, error) {
	expired := r.job.ArchiveDeadlineAt != nil && !time.Now().Before(*r.job.ArchiveDeadlineAt)
	owned := token != "" && r.job.ArchiveLeaseToken == token && r.job.DeliveryPhase == "archiving"
	if r.job.ID != id || (!owned && !expired) || (r.job.State != "pending" && r.job.State != "review") {
		return false, nil
	}
	r.job.DeliveryPhase = "delivery_failed"
	_ = r.RecordCCFailureDetail(ctx, id, code, msg)
	r.job.State = "review"
	r.job.ReviewReason = "archive_stalled"
	r.job.ArchiveLeaseToken = ""
	return true, nil
}
func (r *ccTestLedger) FinishVideoJob(_ context.Context, _, state string) (bool, error) {
	r.finishes++
	r.job.RetryPayload = nil
	r.job.State = state
	if state == "failed" {
		r.refunded += r.job.HoldAmount
	}
	return true, nil
}
func (r *ccTestLedger) FindVideoJob(context.Context, string, int64, int64, int64) (*DurableVideoJob, error) {
	return &r.job, nil
}
func (r *ccTestLedger) SaveCCDelivery(_ context.Context, _, kind string, b []byte) error {
	r.data = b
	r.job.CCDeliveryType = kind
	return nil
}
func (r *ccTestLedger) ReadCCDelivery(context.Context, string) ([]byte, error) { return r.data, nil }

type ccTestAccounts struct {
	*openAIRecordUsageAccountRepoStub
}

func (a ccTestAccounts) VideoStudioCatalogueAccounts(context.Context, []int64) (map[int64][]VideoStudioCatalogueAccount, error) {
	return map[int64][]VideoStudioCatalogueAccount{23: {{Account: *a.account, HasAPIKey: true}}}, nil
}
func ccTestGateway(repo *ccTestLedger, transport goodPutReconcileTransport) *OpenAIGatewayService {
	return &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{CCVideoEnabled: true, CCVideoGroupID: 23}}, accountRepo: ccTestAccounts{&openAIRecordUsageAccountRepoStub{account: ccTestAccount()}}, usageBillingRepo: repo, concurrencyService: NewConcurrencyService(&stubConcurrencyCacheForTest{acquireResult: true}), httpUpstream: transport}
}
func ccTestHTTP(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{}, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
}
func TestCCVideoDispatchOnceAndArchive(t *testing.T) {
	for _, tc := range []struct {
		name, create, poll, want string
		lost                     bool
	}{
		{"sync", `{"status":"SUCCEEDED","task_id":"native"}`, `{"status":"SUCCEEDED","object":"https://cdn.example.org/result.mp4"}`, "completed", false},
		{"success", `{"status":"RUNNING","task_id":"native"}`, `{"status":"SUCCEEDED","usage":{"duration_seconds":5},"object":"https://cdn.example.org/result.mp4?sig=private"}`, "completed", false},
		{"delisted", `{"status":"RUNNING","task_id":"native"}`, `{"status":"SUCCEEDED","object":"https://cdn.example.org/result.mp4"}`, "completed", false},
		{"cos", `{"status":"PENDING","task_id":"native"}`, `{"status":"SUCCEEDED","object":"https://cdn.example.org/result.mp4?sig=private"}`, "completed", false},
		{"failure", `{"status":"PENDING","task_id":"native"}`, `{"status":"FAILED: rejected"}`, "failed", false},
		{"rejected", `{"status":"FAILED: bad parameters","task_id":""}`, "", "failed", false},
		{"timeout", "", "", "review", false},
		{"disconnect", "", "", "review", false},
		{"unparseable", "not json", "", "review", false},
		{"no_receipt", `{"status":"RUNNING"}`, "", "review", false},
		{"db_error", `{"status":"RUNNING","task_id":"native"}`, "", "review", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			k, _ := ccTestCard(CCVideoModel)
			repo := &ccTestLedger{failReceipt: tc.lost}
			posts, polls, downloads := 0, 0, 0
			movie := "0000ftypisomtestvideo"
			gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(req *http.Request, id int64) (*http.Response, error) {
				require.EqualValues(t, 17, id)
				if req.URL.Host == "cdn.example.org" {
					downloads++
					require.Empty(t, req.Header.Get("Authorization"))
					require.Equal(t, "GET", req.Method)
					return ccTestHTTP(movie), nil
				}
				require.Equal(t, "api.meaicc.com", req.URL.Host)
				require.Equal(t, "Bearer dummy", req.Header.Get("Authorization"))
				if req.Method == "POST" {
					posts++
					require.Nil(t, req.GetBody)
					require.Equal(t, "/v1/videos", req.URL.Path)
					data, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.JSONEq(t, `{"model":"cc-sd2.5-t-480","input":{"prompt":"waves"},"parameters":{"resolution":"480p","ratio":"16:9","duration":30,"prompt_extend":false,"watermark":false}}`, string(data))
					if tc.name == "disconnect" {
						return nil, io.ErrUnexpectedEOF
					}
					if tc.create == "" {
						return nil, context.DeadlineExceeded
					}
					return ccTestHTTP(tc.create), nil
				}
				polls++
				require.Equal(t, "/v1/videos/native", req.URL.Path)
				require.Equal(t, "GET", req.Method)
				return ccTestHTTP(tc.poll), nil
			}})
			if tc.name == "cos" {
				gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, newFakeMediaCloudObjectStore(), nil, gw.cfg))
			}
			job, err := gw.SubmitCCVideoJob(ctx, k, &CCVideoRequest{Prompt: "waves", Size: "832x480", Seconds: 30, Model: CCVideoModel})
			require.NoError(t, err)
			require.True(t, IsCCVideoTaskID(job.PublicID))
			require.Equal(t, 1, repo.reservations)
			require.InDelta(t, 10.8, repo.job.HoldAmount, 1e-8)
			if tc.name == "delisted" {
				repo.job.Model = "seedance-legacy-delisted"
				k.Group.ModelAllowlist = GroupModelAllowlist{}
				require.Equal(t, VideoLaneCC, repo.job.Lane)
				require.False(t, gw.StudioModelGroup(k.Group, repo.job.Model))
			}
			for range 3 {
				found, err := gw.FindCCVideoJob(ctx, k, job.PublicID)
				require.NoError(t, err)
				require.NotNil(t, found)
				require.NotContains(t, CCVideoPublic(found), "task_id")
			}
			require.Zero(t, polls)
			if tc.name == "sync" {
				require.Equal(t, "archiving", job.DeliveryPhase)
			}
			gw.reconcileCCVideo(ctx)
			if tc.want == "completed" {
				require.Equal(t, "archiving", repo.job.DeliveryPhase)
				require.Zero(t, repo.finishes)
				require.True(t, gw.reconcileCCArchive(ctx))
				require.Equal(t, "archived", repo.job.DeliveryPhase)
			}
			gw.reconcileCCVideo(ctx)
			require.Equal(t, 1, posts)
			require.Equal(t, 1, repo.finishes)
			require.Equal(t, tc.want, repo.job.State)
			if tc.poll == "" {
				require.Zero(t, polls)
			} else if tc.want == "completed" && tc.name != "sync" {
				require.Equal(t, 2, polls)
			} else {
				require.Equal(t, 1, polls)
			}
			if tc.want == "completed" {
				require.Equal(t, "second", repo.job.CCPlan.BillingUnit)
				require.Equal(t, 30, repo.job.CCPlan.BillingQuantity)
				require.Equal(t, "cc-sd2.5-t-480", repo.job.CCPlan.UpstreamModel)
				require.InDelta(t, 10.8, repo.job.HoldAmount, 1e-8)
				require.Equal(t, 1, downloads)
				body, _, ct, err := gw.OpenCCVideo(ctx, &repo.job)
				require.NoError(t, err)
				defer func() { _ = body.Close() }()
				data, err := io.ReadAll(body)
				require.NoError(t, err)
				require.Equal(t, movie, string(data))
				require.Equal(t, "video/mp4", ct)
				if tc.name == "cos" {
					require.Equal(t, "cos", repo.job.CCDeliveryType)
					require.Empty(t, repo.data)
					repo.job.CreatedAt = time.Now().Add(-25 * time.Hour)
					_, _, _, err = gw.OpenCCVideo(ctx, &repo.job)
					require.ErrorIs(t, err, ErrStudioThumbnailObjectMissing)
				}
			} else {
				require.Zero(t, downloads)
			}
		})
	}
}
func TestCCVideoSubmitRejectsStaleUserPriceNotLiveCost(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	k, accounts := ccTestCard(CCVideoModel)
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .46
	_, old, ok := ResolveCCVideoQuote(k, CCVideoModel, "1280x720", 5, false, 1, accounts)
	require.True(t, ok)
	setCCVideoCatalogSnapshotForTest(t, strings.Replace(ccPricingFixture, "0.22", "0.24", 1))
	ledger := &ccTestLedger{}
	posts := 0
	gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
		posts++
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Contains(t, string(b), `"cc-sd2.5-720"`)
		return ccTestHTTP(`{"status":"PENDING","task_id":"native"}`), nil
	}})
	req := &CCVideoRequest{Model: CCVideoModel, Prompt: "waves", Size: "1280x720", Seconds: 5, QuoteID: old}
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .47
	_, err := gw.SubmitCCVideoJob(t.Context(), k, req)
	require.ErrorIs(t, err, ErrCCQuoteChanged)
	require.Zero(t, ledger.reservations)
	require.Zero(t, posts)
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .46
	_, req.QuoteID, ok = ResolveCCVideoQuote(k, CCVideoModel, req.Size, req.Seconds, false, 1, accounts)
	require.Equal(t, old, req.QuoteID)
	require.True(t, ok)
	job, err := gw.SubmitCCVideoJob(t.Context(), k, req)
	require.NoError(t, err)
	require.Equal(t, "pending", job.State)
	require.Equal(t, .46, ledger.job.CCPlan.UnitPrice)
	require.Equal(t, 2.3, ledger.job.HoldAmount)
	require.True(t, ValidCCReservation(ledger.job, k.Group, 1, accounts))
	require.Equal(t, 1, posts)
}

func TestCCVideo4xxSettlementAndCooldown(t *testing.T) {
	for code, body := range map[int]string{400: `{"error":{"code":"model_not_found","message":"Invalid model"}}`, 403: "无可用渠道", 404: `{"message":"channel unavailable"}`} {
		resetCCVideoCatalogForTest(t)
		k, _ := ccTestCard(CCVideoModel)
		r := &ccTestLedger{}
		gw := ccTestGateway(r, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
			require.Equal(t, "POST", req.Method)
			resp := ccTestHTTP(body)
			resp.StatusCode = code
			return resp, nil
		}})
		j, err := gw.SubmitCCVideoJob(t.Context(), k, &CCVideoRequest{Prompt: "waves", Size: "832x480", Seconds: 5, Model: CCVideoModel})
		require.NoError(t, err)
		require.Equal(t, "failed", j.State)
		require.Equal(t, "model_unavailable_upstream", j.FailureCode)
		require.Equal(t, j.HoldAmount, r.refunded)
		require.Len(t, ccCatalogRefresh, 1)
		_, cool := currentCCVideoCatalog()
		require.True(t, cool[j.CCPlan.UpstreamModel].After(time.Now()))
	}
	rejection, ok := ccRejectionBytes([]byte(`{"code":"model_not_found"}`), 404)
	require.True(t, ok && rejection.ChannelUnavailable)
	_, ok = ccRejectionBytes([]byte(`{"error":"model_not_found","data":{"task_id":"accepted"}}`), 404)
	require.False(t, ok)
}

type ccSlowArchiveLedger struct {
	*ccTestLedger
	entered, release, polled chan struct{}
	once                     sync.Once
}

func (r *ccSlowArchiveLedger) CCVideoJobs() CCVideoJobRepository { return r }
func (r *ccSlowArchiveLedger) ClaimCCArchiveJob(ctx context.Context, _ string, _ time.Duration) (*DurableVideoJob, error) {
	r.once.Do(func() { close(r.entered) })
	select {
	case <-r.release:
	case <-ctx.Done():
	}
	return nil, nil
}
func (r *ccSlowArchiveLedger) ClaimVideoJob(context.Context) (*DurableVideoJob, error) {
	select {
	case <-r.entered:
		select {
		case r.polled <- struct{}{}:
		default:
		}
	default:
	}
	return nil, nil
}

func TestCCVideoSlowArchiveDoesNotBlockStatus(t *testing.T) {
	r := &ccSlowArchiveLedger{ccTestLedger: &ccTestLedger{}, entered: make(chan struct{}), release: make(chan struct{}), polled: make(chan struct{}, 1)}
	gw := ccTestGateway(r.ccTestLedger, goodPutReconcileTransport{})
	gw.usageBillingRepo = r
	stop := gw.startCCVideoReconciliation()
	defer stop()
	defer close(r.release)
	signalCCArchiveWork()
	select {
	case <-r.polled:
	case <-time.After(7 * time.Second):
		t.Fatal("status worker blocked behind archive")
	}
}

func TestCCVideoArchiveRecoveryAndPark(t *testing.T) {
	for _, mode := range []string{"recovery", "deadline", "settlement-deadline", "permanent", "transient"} {
		t.Run(mode, func(t *testing.T) {
			deadline := time.Now().Add(ccArchiveDeliveryDeadline)
			r := &ccTestLedger{job: DurableVideoJob{ID: "test", NativeID: "native", RelayOrigin: CCVideoOrigin, State: "pending", AccountID: 17, APIKeyID: 9, HoldAmount: 6, DeliveryPhase: "archiving", ArchiveDeadlineAt: &deadline, CreatedAt: time.Now()}}
			gw := ccTestGateway(r, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
				require.NotContains(t, []string{"deadline", "settlement-deadline", "recovery"}, mode)
				require.Equal(t, "GET", req.Method)
				if req.URL.Host == "cdn.example.org" {
					res := ccTestHTTP("not a video file")
					if mode == "transient" {
						res.StatusCode = 503
					}
					return res, nil
				}
				return ccTestHTTP(`{"status":"SUCCEEDED","object":"https://cdn.example.org/movie.mp4"}`), nil
			}})
			switch mode {
			case "recovery":
				r.job.DeliveryPhase = "archived"
				r.job.CCDeliveryType = "video/mp4"
				r.data = []byte("movie")
				require.True(t, gw.reconcileCCSettle(t.Context()))
				require.False(t, gw.reconcileCCSettle(t.Context()))
				require.Equal(t, "completed", r.job.State)
				require.Equal(t, 1, r.finishes)
				require.Zero(t, r.refunded)
				return
			case "settlement-deadline":
				r.job.DeliveryPhase = "archived"
				deadline = time.Now().Add(-time.Second)
				require.True(t, gw.reconcileCCSettle(t.Context()))
				require.Equal(t, "completed", r.job.State)
				require.Equal(t, 1, r.finishes)
				require.Zero(t, r.refunded)
				return
			case "deadline":
				deadline = time.Now().Add(-time.Second)
				require.True(t, gw.reconcileCCArchive(t.Context()))
			default:
				if mode == "transient" {
					for range ccArchiveMaxAttempts - 1 {
						require.True(t, gw.reconcileCCArchive(t.Context()))
						require.Equal(t, "pending", r.job.State)
						require.Zero(t, r.finishes)
					}
				}
				require.True(t, gw.reconcileCCArchive(t.Context()))
			}
			require.Equal(t, "review", r.job.State)
			require.Equal(t, "archive_stalled", r.job.ReviewReason)
			require.Zero(t, r.finishes)
			require.Zero(t, r.refunded)
			require.False(t, gw.reconcileCCArchive(t.Context()))
		})
	}
}

func TestCCVideo503SettlementAndCooldown(t *testing.T) {
	const unavailable = `{"error":{"message":"当前分组 default 下对于模型 cc-sd2.5-720 无可用渠道"}}`
	for _, tc := range []struct {
		name, body, state string
	}{
		{"no channel", unavailable, "failed"},
		{"generic", `{"error":"service unavailable"}`, "review"},
		{"task", `{"error":"无可用渠道","task_id":"receipt"}`, "review"},
		{"task-hyphen", `{"error":"无可用渠道","task-id":"native-123"}`, "review"},
		{"is-accepted", `{"error":"无可用渠道","is_accepted":true}`, "review"},
		{"timeout-flag", `{"error":"无可用渠道","timeout":true}`, "review"},
		{"lookup-unknown", `{"message":"No available channel for status lookup; submission outcome unknown"}`, "review"},
		{"code-outcome-unknown", `{"error":"无可用渠道","code":"SUBMISSION_OUTCOME_UNKNOWN"}`, "review"},
		{"code-retry-later", `{"error":"无可用渠道","code":"RETRY_LATER"}`, "review"},
		{"queued", `{"error":{"message":"无可用渠道","code":"queued"}}`, "review"},
		{"html", unavailable, "review"},
		{"incomplete", unavailable, "review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetCCVideoCatalogForTest(t)
			k, accounts := ccTestCard(CCVideoModel)
			ledger := &ccTestLedger{}
			posts := 0
			gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
				require.Equal(t, http.MethodPost, req.Method)
				posts++
				resp := ccTestHTTP(tc.body)
				resp.StatusCode = http.StatusServiceUnavailable
				switch tc.name {
				case "html":
					resp.Header.Set("Content-Type", "text/html; charset=utf-8")
				case "incomplete":
					resp.ContentLength++
				}
				return resp, nil
			}})
			cos := &ccMemoryStore{}
			gw.mediaCloud = &MediaCloudService{objectStore: cos}
			frame := "data:image/png;base64," + base64.StdEncoding.EncodeToString(batchImageUpscaleTestPNG(16, 16))
			// A profitable fallback keeps the stale-quote recheck observable.
			req := &CCVideoRequest{Prompt: "waves", Model: CCVideoModel, Size: "1280x720", Seconds: 13, Media: CCMediaList{{Type: "first_frame", URL: frame}}}
			before, id, ok := ResolveCCVideoQuote(k, req.Model, req.Size, req.Seconds, false, 1, accounts)
			require.True(t, ok)
			require.Equal(t, "cc-sd2.5-720", before.UpstreamModel)
			req.QuoteID = id
			job, err := gw.SubmitCCVideoJob(t.Context(), k, req)
			require.NoError(t, err)
			require.Equal(t, tc.state, job.State)
			require.Equal(t, tc.state, ledger.job.State)
			require.Equal(t, before.FinalAmount, ledger.job.HoldAmount)
			require.Equal(t, 1, ledger.reservations)
			require.Equal(t, 1, ledger.finishes)
			require.Len(t, cos.puts, 1)
			next, newID, ok := ResolveCCVideoQuote(k, req.Model, req.Size, req.Seconds, false, 1, accounts)
			require.True(t, ok)
			if tc.state == "failed" {
				require.Equal(t, ledger.job.HoldAmount, ledger.refunded)
				require.Equal(t, cos.puts, cos.deleted)
				require.Equal(t, "cc-sd2.5-t-720", next.UpstreamModel)
				require.NotEqual(t, id, newID)
				require.Len(t, ccCatalogRefresh, 1)
				_, err = gw.SubmitCCVideoJob(t.Context(), k, req)
				require.ErrorIs(t, err, ErrCCQuoteChanged)
			} else {
				require.Zero(t, ledger.refunded)
				require.Empty(t, cos.deleted)
				require.Equal(t, before, next)
				require.Equal(t, id, newID)
				require.Empty(t, ccCatalogRefresh)
			}
			require.Equal(t, 1, posts)
		})
	}
}

func TestCCVideo503UnconfirmedOnPollOrReadFailure(t *testing.T) {
	for _, native := range []string{"", "native"} {
		gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
			resp := ccTestHTTP(`{"error":"no available channel"}`)
			resp.StatusCode = http.StatusServiceUnavailable
			if native == "" {
				resp.Body = io.NopCloser(io.MultiReader(resp.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
			}
			return resp, nil
		}})
		_, err := gw.sendCC(t.Context(), ccTestAccount(), native, []byte(`{}`))
		require.ErrorIs(t, err, errCCUnconfirmed)
	}
}

func TestCCVideoUnconfirmedKeepsFirstFrame(t *testing.T) {
	for _, tc := range []struct {
		code  int
		body  string
		lost  bool
		state string
	}{
		{503, `{"error":"service unavailable"}`, false, "review"},
		{400, `{"error":"已受理"}`, false, "review"},
		{200, `{"status":"QUEUED","task_id":"native"}`, true, "review"},
		{200, `not json`, false, "review"},
		{400, `{"status":400,"error":{"message":"invalid size"}}`, false, "failed"},
	} {
		k, _ := ccTestCard(CCVideoModel)
		repo := &ccTestLedger{failReceipt: tc.lost}
		gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(*http.Request, int64) (*http.Response, error) {
			resp := ccTestHTTP(tc.body)
			resp.StatusCode = tc.code
			return resp, nil
		}})
		cos := &ccMemoryStore{}
		gw.mediaCloud = &MediaCloudService{objectStore: cos}
		frame := "data:image/png;base64," + base64.StdEncoding.EncodeToString(batchImageUpscaleTestPNG(16, 16))
		job, err := gw.SubmitCCVideoJob(t.Context(), k, &CCVideoRequest{Prompt: "waves", Size: "832x480", Seconds: 5, Model: CCVideoModel, Media: CCMediaList{{Type: "first_frame", URL: frame}}})
		require.NoError(t, err)
		require.Equal(t, tc.state, job.State, tc.body)
		require.Len(t, cos.puts, 1)
		if tc.state == "failed" {
			require.Equal(t, cos.puts, cos.deleted)
		} else {
			require.Empty(t, cos.deleted)
		}
	}
}

func TestCCVideoInputBridgeAndCleanup(t *testing.T) {
	ctx := t.Context()
	k, a := ccTestCard(CCVideoModel)
	req, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5","prompt":"waves","size":"832x480","seconds":5,"media":[{"type":"reference_audio","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"},{"type":"reference_video","url":"https://cdn.example.org/input.mp4"}]}`))
	require.NoError(t, err)
	ledger := &ccTestLedger{}
	posts := 0
	gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
		posts++
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Contains(t, string(data), "reference_voice")
		require.Contains(t, string(data), "cc-sd2.5-480")
		require.Contains(t, string(data), "?sig=private")
		require.NotContains(t, string(data), "base64")
		return ccTestHTTP(`{"status":"FAILED: bad media"}`), nil
	}})
	_, err = gw.SubmitCCVideoJob(ctx, k, req)
	require.ErrorIs(t, err, ErrCCInputUnavailable)
	require.Zero(t, ledger.reservations)
	cos := &ccMemoryStore{}
	gw.mediaCloud = &MediaCloudService{objectStore: cos}
	table := ccPriceTable(k.Group, req.Model, 1, a).catalogue(k)
	req.QuoteID = table.QuoteID
	_, err = gw.SubmitCCVideoJob(ctx, k, req)
	require.ErrorIs(t, err, ErrCCQuoteChanged)
	require.Empty(t, cos.puts)
	require.Zero(t, ledger.reservations)
	req.QuoteID = table.ReferenceVideoQuoteID
	for _, cos.failSign = range []bool{true, false} {
		job, err := gw.SubmitCCVideoJob(ctx, k, req)
		if cos.failSign {
			require.ErrorIs(t, err, ErrCCInputUpload)
			require.Zero(t, posts)
			require.Equal(t, job.HoldAmount, ledger.refunded)
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, 1, job.CCInputCount)
		require.Equal(t, "failed", job.State)
		require.Equal(t, cos.puts, cos.deleted)
		require.True(t, strings.HasPrefix(req.Media[0].URL, "data:"))
		require.NotContains(t, job.PublicID, "private")
	}
	require.Len(t, cos.puts, 2)
	require.Equal(t, 1, posts)
}

func TestCCVideoStageFailuresNeverReachProvider(t *testing.T) {
	r := CCVideoRequest{Media: CCMediaList{{Type: "reference_audio", URL: "data:audio/wav;base64,UklGRjAwMDBXQVZF"}}}
	j := DurableVideoJob{ID: "job", CCInputCount: 1}
	store := &ccMemoryStore{requiredPrefix: "forbidden/"}
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if canceled {
			cancel()
		}
		body, err := r.body(ctx, j, store, "media")
		cancel()
		require.Nil(t, body)
		require.ErrorIs(t, err, ErrCCInputUpload)
		require.NotContains(t, err.Error(), "prefix")
	}
	// A lost release CAS is not proof of refund and must never allow retry.
	ledger := &ccTestLedger{job: DurableVideoJob{State: "other"}}
	gw := ccTestGateway(ledger, goodPutReconcileTransport{})
	job, err := gw.finishCCDispatch(t.Context(), ledger, j, ccReceipt{}, errCCNotSent, "prepare_body", ErrCCInputUpload)
	require.NoError(t, err)
	require.Equal(t, "review", job.State)
	require.Zero(t, ledger.refunded)
}

func TestOpenCCVideoClassifiesArchiveState(t *testing.T) {
	gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{})
	j := &DurableVideoJob{PublicID: "ccv_0123456789abcdef0123456789abcdef", CreatedAt: time.Now(), State: "pending"}
	for _, tc := range []struct {
		state, delivery string
		want            error
	}{
		{"pending", "", ErrVideoContentPending}, {"completed", "", ErrVideoContentPending},
		{"failed", "", ErrStudioThumbnailObjectMissing}, {"completed", "video/mp4", ErrStudioThumbnailObjectMissing},
		{"completed", "cos", ErrMediaCloudUnavailable},
	} {
		j.State, j.CCDeliveryType = tc.state, tc.delivery
		_, _, _, err := gw.OpenCCVideo(t.Context(), j)
		require.ErrorIs(t, err, tc.want)
	}
}

func TestCCVideoObjectKeysRespectDeliveryCOSPrefix(t *testing.T) {
	ctx := t.Context()
	k, a := ccTestCard(CCVideoModel)
	req, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5","prompt":"waves","size":"832x480","seconds":5,"media":[{"type":"reference_audio","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"}]}`))
	require.NoError(t, err)
	const prefix = "sub2-batch-image/prod/"
	const movie = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41"
	ledger := &ccTestLedger{}
	cos := &ccMemoryStore{requiredPrefix: prefix}
	var sentBody string
	gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
		switch r.URL.String() {
		case CCVideoOrigin + "/v1/videos":
			b, readErr := io.ReadAll(r.Body)
			require.NoError(t, readErr)
			sentBody = string(b)
			return ccTestHTTP(`{"task_id":"cc_prefixed_1","status":"PENDING"}`), nil
		case CCVideoOrigin + "/v1/videos/cc_prefixed_1":
			return ccTestHTTP(`{"task_id":"cc_prefixed_1","status":"SUCCEEDED","object":"https://cdn.example.org/out.mp4"}`), nil
		case "https://cdn.example.org/out.mp4":
			res := ccTestHTTP(movie)
			res.Header.Set("Content-Type", "video/mp4")
			return res, nil
		default:
			t.Fatalf("unexpected url %s", r.URL.String())
			return nil, nil
		}
	}})
	gw.cfg.BatchImage.DeliveryCOSPrefix = prefix
	gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, cos, nil, gw.cfg))
	table := ccPriceTable(k.Group, req.Model, 1, a).catalogue(k)
	req.QuoteID = table.QuoteID

	job, err := gw.SubmitCCVideoJob(ctx, k, req)
	require.NoError(t, err)
	require.Equal(t, "pending", job.State)
	require.Contains(t, sentBody, "https://cos.example.org/"+prefix+"cc-private/inputs/"+job.ID+"/0?sig=private")

	gw.reconcileCCVideo(ctx)
	require.True(t, gw.reconcileCCArchive(ctx))
	require.Equal(t, "completed", ledger.job.State)
	require.Equal(t, "cos", ledger.job.CCDeliveryType)
	require.Contains(t, cos.puts, prefix+"cc-private/inputs/"+job.ID+"/0")
	require.True(t, strings.HasPrefix(ledger.job.CCDeliveryObjectKey, prefix+"cc-private/results/"+job.ID+"-"))
	require.Contains(t, cos.puts, ledger.job.CCDeliveryObjectKey)
	require.Contains(t, cos.deleted, prefix+"cc-private/inputs/"+job.ID+"/0")

	rc, _, ct, err := gw.OpenCCVideo(ctx, &ledger.job)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, movie, string(got))
	require.Equal(t, "video/mp4", ct)

	gw.cleanupCC(ctx, ledger, ledger.job)
	require.Contains(t, cos.deleted, ledger.job.CCDeliveryObjectKey)
}

func TestCCVideoConcurrentInlineUploadPreservesOrder(t *testing.T) {
	ctx := t.Context()
	k, a := ccTestCard(CCVideoModel)
	req, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5","prompt":"multi","size":"832x480","seconds":5,"media":[{"type":"reference_audio","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"},{"type":"reference_audio","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"},{"type":"reference_video","url":"https://cdn.example.org/keep.mp4"},{"type":"reference_audio","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"},{"type":"reference_audio","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"}]}`))
	require.NoError(t, err)
	const prefix = "sub2-batch-image/prod/"
	ledger := &ccTestLedger{}
	cos := &ccMemoryStore{requiredPrefix: prefix}
	var sentBody string
	gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
		b, readErr := io.ReadAll(r.Body)
		require.NoError(t, readErr)
		sentBody = string(b)
		return ccTestHTTP(`{"task_id":"cc_conc_1","status":"PENDING"}`), nil
	}})
	gw.cfg.BatchImage.DeliveryCOSPrefix = prefix
	gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, cos, nil, gw.cfg))
	table := ccPriceTable(k.Group, req.Model, 1, a).catalogue(k)
	req.QuoteID = table.ReferenceVideoQuoteID

	job, err := gw.SubmitCCVideoJob(ctx, k, req)
	require.NoError(t, err)
	require.Equal(t, "pending", job.State)
	require.Equal(t, 4, job.CCInputCount)
	require.Len(t, cos.puts, 4)
	i0 := strings.Index(sentBody, prefix+"cc-private/inputs/"+job.ID+"/0?sig=private")
	i1 := strings.Index(sentBody, prefix+"cc-private/inputs/"+job.ID+"/1?sig=private")
	ik := strings.Index(sentBody, "https://cdn.example.org/keep.mp4")
	i2 := strings.Index(sentBody, prefix+"cc-private/inputs/"+job.ID+"/2?sig=private")
	i3 := strings.Index(sentBody, prefix+"cc-private/inputs/"+job.ID+"/3?sig=private")
	require.True(t, i0 > 0 && i0 < i1 && i1 < ik && ik < i2 && i2 < i3, "expected media order preserved in payload: %s", sentBody)
}

func TestCCVideoArchiveFollowsSafeHTTPSRedirectAndBlocksUnsafeTargets(t *testing.T) {
	const movie = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41"

	t.Run("follows public https 302 to r2 without auth headers", func(t *testing.T) {
		ctx := t.Context()
		k, a := ccTestCard(CCVideoModel)
		req, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5","prompt":"redirect","size":"832x480","seconds":5}`))
		require.NoError(t, err)
		ledger := &ccTestLedger{}
		cos := &ccMemoryStore{}
		var visited []string
		gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
			switch r.URL.String() {
			case CCVideoOrigin + "/v1/videos":
				return ccTestHTTP(`{"task_id":"vid_redirect_ok","status":"PENDING"}`), nil
			case CCVideoOrigin + "/v1/videos/vid_redirect_ok":
				return ccTestHTTP(`{"task_id":"vid_redirect_ok","status":"SUCCEEDED","object":"https://plcdn.meaicc.com/video/token.bin"}`), nil
			case "https://plcdn.meaicc.com/video/token.bin":
				require.Empty(t, r.Header.Get("Authorization"))
				visited = append(visited, r.URL.Host)
				res := &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://bucket.r2.cloudflarestorage.com/out.mp4?sig=ok"}}, Body: io.NopCloser(strings.NewReader(""))}
				return res, nil
			case "https://bucket.r2.cloudflarestorage.com/out.mp4?sig=ok":
				require.Empty(t, r.Header.Get("Authorization"))
				visited = append(visited, r.URL.Host)
				res := ccTestHTTP(movie)
				res.Header.Set("Content-Type", "video/mp4")
				return res, nil
			default:
				t.Fatalf("unexpected url %s", r.URL.String())
				return nil, nil
			}
		}})
		gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, cos, nil, gw.cfg))
		table := ccPriceTable(k.Group, req.Model, 1, a).catalogue(k)
		req.QuoteID = table.QuoteID

		_, err = gw.SubmitCCVideoJob(ctx, k, req)
		require.NoError(t, err)
		gw.reconcileCCVideo(ctx)
		require.True(t, gw.reconcileCCArchive(ctx))
		require.Equal(t, "completed", ledger.job.State)
		require.Equal(t, "cos", ledger.job.CCDeliveryType)
		require.Equal(t, []string{"plcdn.meaicc.com", "bucket.r2.cloudflarestorage.com"}, visited)

		rc, _, ct, err := gw.OpenCCVideo(ctx, &ledger.job)
		require.NoError(t, err)
		defer func() { _ = rc.Close() }()
		got, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.Equal(t, movie, string(got))
		require.Equal(t, "video/mp4", ct)
	})

	t.Run("blocks redirect to private ip or http scheme", func(t *testing.T) {
		for _, badLoc := range []string{
			"http://cdn.example.org/insecure.mp4",
			"https://127.0.0.1/secret.mp4",
			"https://169.254.169.254/latest/meta-data/",
		} {
			ctx := t.Context()
			acc := &Account{ID: 1, Concurrency: 1}
			calls := 0
			gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
				calls++
				require.Equal(t, "https://plcdn.meaicc.com/video/start", r.URL.String())
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{badLoc}}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}})
			resp, err := gw.openCCArchiveMedia(ctx, DurableVideoJob{ID: "j1", PublicID: "ccv_1"}, acc, "", "https://plcdn.meaicc.com/video/start")
			require.Error(t, err)
			require.Nil(t, resp)
			require.Equal(t, 1, calls)
		}
	})

	t.Run("stops after max redirect hops", func(t *testing.T) {
		ctx := t.Context()
		acc := &Account{ID: 1, Concurrency: 1}
		calls := 0
		gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://plcdn.meaicc.com/loop"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}})
		resp, err := gw.openCCArchiveMedia(ctx, DurableVideoJob{ID: "j2", PublicID: "ccv_2"}, acc, "", "https://plcdn.meaicc.com/start")
		require.Error(t, err)
		require.Nil(t, resp)
		require.Equal(t, ccArchiveMaxRedirects+1, calls)
	})
}

func TestCCVideoLongUpstreamHangWaitsNeverResubmitsAndRefundsOnTerminalFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		age       time.Duration
		finalPoll string
	}{
		{"hung_185m_then_failed", 185 * time.Minute, `{"task_id":"native_hang","status":"FAILED: upstream timeout auto-refund"}`},
		{"hung_185m_then_timeout", 185 * time.Minute, `{"task_id":"native_hang","status":"TIMEOUT"}`},
		{"hung_185m_then_cancelled", 185 * time.Minute, `{"task_id":"native_hang","status":"CANCELLED"}`},
		{"hung_12h_review_then_expired", 12 * time.Hour, `{"task_id":"native_hang","status":"EXPIRED"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			k, _ := ccTestCard(CCVideoModel)
			repo := &ccTestLedger{}
			posts, polls := 0, 0
			phase := "running"
			gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
				if req.Method == http.MethodPost {
					posts++
					return ccTestHTTP(`{"task_id":"native_hang","status":"PENDING"}`), nil
				}
				polls++
				switch phase {
				case "running":
					return ccTestHTTP(`{"task_id":"native_hang","status":"RUNNING"}`), nil
				case "transient_503":
					resp := ccTestHTTP(`{"error":"upstream overloaded"}`)
					resp.StatusCode = http.StatusServiceUnavailable
					return resp, nil
				default:
					return ccTestHTTP(tc.finalPoll), nil
				}
			}})

			job, err := gw.SubmitCCVideoJob(ctx, k, &CCVideoRequest{Prompt: "ocean", Size: "1280x720", Seconds: 5, Model: CCVideoModel})
			require.NoError(t, err)
			require.Equal(t, "pending", job.State)
			require.Equal(t, 1, posts)
			require.Equal(t, 1, repo.reservations)

			// Simulate long upstream hang (e.g. 185 minutes) with RUNNING + transient 503:
			// job stays pending (or review past 10h), NEVER re-POSTs, NEVER refunds early.
			repo.job.CreatedAt = time.Now().Add(-tc.age)
			gw.reconcileCCVideo(ctx)
			if tc.age >= 10*time.Hour {
				require.Equal(t, "review", repo.job.State)
				require.Zero(t, repo.refunded)
				// Allow test ledger to claim review row with confirmed native_id (matching claimCC SQL).
				repo.job.State = "review"
				// Manually invoke the review re-poll via a small wrapper ledger behavior:
				reviewRepo := &ccReviewClaimLedger{ccTestLedger: repo}
				gw.usageBillingRepo = reviewRepo
				phase = "failed"
				gw.reconcileCCVideo(ctx)
				require.Equal(t, "failed", repo.job.State)
				require.InDelta(t, repo.job.HoldAmount, repo.refunded, 1e-8)
				require.Equal(t, 1, posts, "must never re-submit or switch channel")
				return
			}

			require.Equal(t, "pending", repo.job.State)
			require.Zero(t, repo.refunded)

			phase = "transient_503"
			gw.reconcileCCVideo(ctx)
			require.Equal(t, "pending", repo.job.State)
			require.Zero(t, repo.refunded)

			// Upstream finally fails/times out after 180+ minutes -> atomically marks failed & refunds 100%.
			phase = "failed"
			gw.reconcileCCVideo(ctx)
			require.Equal(t, "failed", repo.job.State)
			require.InDelta(t, repo.job.HoldAmount, repo.refunded, 1e-8)
			require.Equal(t, 1, posts, "must never re-submit or switch channel")
			require.Equal(t, 3, polls)
		})
	}
}

type ccReviewClaimLedger struct {
	*ccTestLedger
}

func (r *ccReviewClaimLedger) CCVideoJobs() CCVideoJobRepository { return r }
func (r *ccReviewClaimLedger) ClaimVideoJob(context.Context) (*DurableVideoJob, error) {
	if r.job.State != "pending" && r.job.State != "review" {
		return nil, nil
	}
	j := r.job
	return &j, nil
}

func TestCCVideoUnavailableModelUsesWalletGrants(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	for _, sku := range ccSKUs[CCVideoModel] {
		markCCUpstreamModelCooldown(sku.ID, time.Minute)
	}
	k, _ := ccTestCard(CCVideoModel)
	gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{})
	var unavailable []CreativeUnavailableModel
	models, err := gw.videoStudioModelsWithAvailability(t.Context(), []videoCatalogueWallet{{key: k, factor: 1}}, &unavailable)
	require.NoError(t, err)
	require.Empty(t, models)
	require.Len(t, unavailable, 1)
	require.Equal(t, "upstream_cooling", unavailable[0].Reason)
	require.Equal(t, CCVideoModel, unavailable[0].ID)
}

func TestCCVideoUnreadableArchiveDoesNotSettle(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	r := &ccTestLedger{job: DurableVideoJob{ID: "job", NativeID: "native", RelayOrigin: CCVideoOrigin, State: "pending", AccountID: 17, APIKeyID: 9, HoldAmount: 6, DeliveryPhase: "archiving", ArchiveDeadlineAt: &deadline, CreatedAt: time.Now()}}
	gw := ccTestGateway(r, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
		require.Equal(t, "GET", req.Method)
		if req.URL.Host == "cdn.example.org" {
			return ccTestHTTP("0000ftypisomtestvideo"), nil
		}
		return ccTestHTTP(`{"status":"SUCCEEDED","object":"https://cdn.example.org/m.mp4"}`), nil
	}})
	obj := &ccUnreadableObject{newFakeMediaCloudObjectStore()}
	gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, obj, nil, gw.cfg))
	require.True(t, gw.reconcileCCArchive(t.Context()))
	require.Equal(t, "archiving", r.job.DeliveryPhase)
	require.Zero(t, r.finishes)
	require.NotEmpty(t, r.archiveKey)
	require.Contains(t, obj.objects, r.archiveKey, "a failed verification must preserve the durable attempt")
	require.Empty(t, obj.deleted)
}

type ccUnreadableObject struct{ *fakeMediaCloudObjectStore }

func (*ccUnreadableObject) Open(context.Context, string) (io.ReadCloser, int64, string, error) {
	return nil, 0, "", errors.New("object not readable")
}

func (r *ccTestLedger) CCStudioJob(context.Context, int64, string) (VideoStudioJob, error) {
	return VideoStudioJob{ID: r.job.StudioRequestID, Receipt: r.job.PublicID, UserID: r.job.UserID, GroupID: r.job.GroupID, Model: r.job.Model, CreatedAt: r.job.CreatedAt, Status: "running"}, nil
}

type ccFailedPut struct{ *fakeMediaCloudObjectStore }

func (*ccFailedPut) PutIfAbsent(context.Context, string, string, io.Reader, int64) (bool, error) {
	return false, errors.New("COS unavailable")
}

func (*ccFailedPut) Put(context.Context, string, string, io.Reader, int64) error {
	return errors.New("COS unavailable")
}

type ccCapacityLedger struct {
	*ccTestLedger
	full bool
	size int64
}

func (r *ccCapacityLedger) CheckMediaDBCapacity(_ context.Context, size int64) error {
	r.size = size
	if r.full {
		return ErrMediaDBCapacityExceeded
	}
	return nil
}

func TestCCVideoDBCapacityPreflightAndLockedRecheck(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "video")
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	_, err = f.WriteString("movie")
	require.NoError(t, err)
	file := &ccVideoFile{File: f, size: 5}
	for _, limit := range []int64{VideoArchiveMaxBytes, ccVideoDBFallbackMaxBytes} {
		for _, full := range []bool{true, false} {
			repo := &ccCapacityLedger{full: full}
			called := false
			err = saveCCDatabaseArchive(t.Context(), repo, "job", file, limit, func(data []byte) error {
				called = true
				require.Equal(t, "movie", string(data))
				return ErrMediaDBCapacityExceeded
			})
			require.Equal(t, !full, called)
			require.EqualValues(t, 5, repo.size)
			var failure ccArchiveError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, "db_capacity_exceeded", failure.code)
			require.False(t, failure.hard)
		}
	}
}

func TestCCVideoDBFallbackAndSlowDownload(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	const movie = "0000ftypisomcomplete-movie"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for _, chunk := range []string{movie[:12], movie[12:]} {
			_, _ = io.WriteString(w, chunk)
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer server.Close()
	for _, key := range []int64{0, 9} {
		for _, fail := range []bool{true, false} {
			deadline := time.Now().Add(20 * time.Minute)
			r := &ccTestLedger{job: DurableVideoJob{ID: "job", StudioRequestID: "studio", Model: CCVideoModel, PublicID: "ccv_0123456789abcdef0123456789abcdef", NativeID: "native", RelayOrigin: CCVideoOrigin, State: "pending", UserID: 7, GroupID: 23, AccountID: 17, APIKeyID: key, HoldAmount: 6, DeliveryPhase: "archiving", ArchiveDeadlineAt: &deadline, CreatedAt: time.Now()}}
			gw := ccTestGateway(r, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
				require.Equal(t, "GET", req.Method)
				if req.URL.Host == "cdn.example.org" {
					local, err := http.NewRequestWithContext(req.Context(), "GET", server.URL, nil)
					require.NoError(t, err)
					return server.Client().Do(local)
				}
				return ccTestHTTP(`{"status":"SUCCEEDED","object":"https://cdn.example.org/file.mp4"}`), nil
			}})
			obj := newFakeMediaCloudObjectStore()
			var store BatchImageUpscaleObjectStore = obj
			if fail {
				store = &ccFailedPut{obj}
			}
			gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{saveResult: true}, store, nil, gw.cfg))
			require.True(t, gw.reconcileCCArchive(t.Context()))
			require.Equal(t, "completed", r.job.State)
			require.Equal(t, 1, r.finishes)
			require.Zero(t, r.refunded)
			if fail {
				require.Equal(t, "video/mp4", r.job.CCDeliveryType)
				body, n, ct, err := gw.OpenCCVideo(t.Context(), &r.job)
				require.NoError(t, err)
				b, err := io.ReadAll(body)
				body.Close()
				require.NoError(t, err)
				require.Equal(t, movie, string(b))
				require.EqualValues(t, len(movie), n)
				require.Equal(t, "video/mp4", ct)
			} else {
				require.NotEmpty(t, r.job.CCDeliveryObjectKey)
			}
		}
	}
}

func TestCCVideoDownloadErrorsAndIdle(t *testing.T) {
	for _, tc := range []struct {
		status int
		size   int64
		code   string
		hard   bool
	}{{403, 20, "upstream_http_4xx", false}, {404, 20, "upstream_http_4xx", false}, {401, 20, "upstream_http_4xx", true}, {503, 0, "upstream_temporary", false}, {200, 100, "download_incomplete", false}, {200, CCVideoArchiveMaxBytes + 1, "too_large", true}} {
		_, err := downloadCCVideo(t.Context(), func(context.Context) (*http.Response, error) {
			resp := ccTestHTTP("0000ftypisomtestvideo")
			resp.StatusCode = tc.status
			resp.ContentLength = tc.size
			return resp, nil
		}, time.Second)
		var failure ccArchiveError
		require.ErrorAs(t, err, &failure)
		require.Equal(t, tc.code, failure.code)
		require.Equal(t, tc.hard, failure.hard)
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	_, err := downloadCCVideo(t.Context(), func(context.Context) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: -1, Body: reader}, nil
	}, 30*time.Millisecond)
	var failure ccArchiveError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "download_incomplete", failure.code)
	_, err = downloadCCVideo(t.Context(), func(context.Context) (*http.Response, error) {
		res := ccTestHTTP("0000ftypisomtestvideo")
		res.ContentLength = -1
		res.Body = io.NopCloser(io.MultiReader(res.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
		return res, nil
	}, time.Second)
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "download_incomplete", failure.code)
}

func TestCCVideoContradictoryStatusStaysHeld(t *testing.T) {
	for _, status := range []string{"FAILED", "EXPIRED"} {
		deadline := time.Now().Add(time.Minute)
		r := &ccTestLedger{job: DurableVideoJob{ID: "job", NativeID: "native", State: "pending", AccountID: 17, RelayOrigin: CCVideoOrigin, DeliveryPhase: "archiving", ArchiveDeadlineAt: &deadline, ArchiveAttempts: 5, HoldAmount: 5}}
		gw := ccTestGateway(r, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
			require.Equal(t, "GET", req.Method)
			return ccTestHTTP(`{"status":"` + status + `"}`), nil
		}})
		require.True(t, gw.reconcileCCArchive(t.Context()))
		require.Zero(t, r.finishes)
		require.Zero(t, r.refunded)
		out := CCVideoPublic(&r.job)
		require.Equal(t, "delivery_delayed", out["phase"])
		require.Equal(t, "succeeded", out["generation_status"])
		require.Equal(t, "held", out["billing_status"])
		require.Equal(t, false, out["charged"])
		require.Equal(t, "poll_only", out["retry_policy"])
		require.Equal(t, false, out["resubmit_allowed"])
	}
}

func (s *OpenAIGatewayService) reconcileCCVideo(ctx context.Context) {
	if s.ccVideoJobs() == nil {
		return
	}
	s.reconcileCCSettle(ctx)
	s.reconcileCCCleanup(ctx)
	s.reconcileCCStatusOnly(ctx)
}

func TestCCVideoHistoricalReadAfterPermanentArchive(t *testing.T) {
	prior := activeRegistry.Swap(permanentModelArchive(t))
	defer activeRegistry.Store(prior)
	r := &ccTestLedger{job: DurableVideoJob{ID: "job", Model: CCVideoModel, PublicID: "ccv_0123456789abcdef0123456789abcdef", State: "completed", UserID: 7, GroupID: 23, APIKeyID: 9, CCDeliveryType: "video/mp4", CreatedAt: time.Now()}, data: []byte("0000ftypisomcompleted")}
	gw := ccTestGateway(r, goodPutReconcileTransport{})
	key := &APIKey{ID: 9, UserID: 7, GroupID: &r.job.GroupID, Group: &Group{ID: 23}}
	job, err := gw.FindCCVideoJob(t.Context(), key, r.job.PublicID)
	require.NoError(t, err)
	require.NotNil(t, job)
	body, _, _, err := gw.OpenCCVideo(t.Context(), job)
	require.NoError(t, err)
	defer body.Close()
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	require.Equal(t, r.data, data)
	key.UserID++
	job, err = gw.FindCCVideoJob(t.Context(), key, r.job.PublicID)
	require.NoError(t, err)
	require.Nil(t, job)
}
