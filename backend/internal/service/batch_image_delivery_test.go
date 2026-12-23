//go:build unit

package service

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type fakeBatchImageDeliveryProvider struct {
	*fakeProcessorProvider
	sources []BatchImageSignedResultSource
}

func (p *fakeBatchImageDeliveryProvider) SignedResultSources(context.Context, *BatchImageJob, *Account, time.Duration) ([]BatchImageSignedResultSource, error) {
	return append([]BatchImageSignedResultSource(nil), p.sources...), nil
}

type fakeBatchImageDeliveryStore struct {
	headSize     int64
	headType     string
	headErr      error
	presignedGet string
	presignErr   error
	putKeys      []string
	getKeys      []string
	getTTLs      []time.Duration
	headKeys     []string
	deletedKeys  []string
}

func (s *fakeBatchImageDeliveryStore) PresignPut(_ context.Context, key string, _ time.Duration) (string, error) {
	s.putKeys = append(s.putKeys, key)
	return "https://image-1309919944.cos.ap-shanghai.myqcloud.com/" + key + "?q-signature=secret", nil
}

func (s *fakeBatchImageDeliveryStore) PresignGet(_ context.Context, key, _ string, ttl time.Duration) (string, error) {
	s.getKeys = append(s.getKeys, key)
	s.getTTLs = append(s.getTTLs, ttl)
	if s.presignErr != nil {
		return "", s.presignErr
	}
	return s.presignedGet, nil
}

func (s *fakeBatchImageDeliveryStore) Head(_ context.Context, key string) (int64, string, error) {
	s.headKeys = append(s.headKeys, key)
	if s.headErr != nil {
		return 0, "", s.headErr
	}
	return s.headSize, s.headType, nil
}

func (s *fakeBatchImageDeliveryStore) Delete(_ context.Context, keys []string) error {
	s.deletedKeys = append(s.deletedKeys, keys...)
	return nil
}

func TestBatchImagePumpHMACMatchesWorkerCanonicalRequest(t *testing.T) {
	signature := signBatchImagePumpRequest(
		"0123456789abcdef0123456789abcdef",
		http.MethodPost,
		"/v1/jobs",
		"1700000000",
		"0123456789abcdef",
		[]byte(`{"version":1}`),
	)
	require.Equal(t, "9f014133b3f1c34e21c1f34683ff4f4418da0fd00bf8ab7d6362e21a6c0cc76a", signature)
}

func TestGCSV4SignedURLHasVerifiableExactObjectSignature(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	now := time.Date(2026, 7, 23, 10, 11, 12, 0, time.UTC)
	signed, err := signGCSV4GetURL(
		"safe-bucket",
		"batch-image/prod/imgbatch_0123456789abcdef0123456789abcdef/output/predictions_1.jsonl",
		"svc@example.iam.gserviceaccount.com",
		privateKey,
		now,
		time.Hour,
	)
	require.NoError(t, err)
	parsed, err := url.Parse(signed)
	require.NoError(t, err)
	require.Equal(t, "https", parsed.Scheme)
	require.Equal(t, gcsSignedURLHost, parsed.Host)
	require.Equal(t, "3600", parsed.Query().Get("X-Goog-Expires"))

	query := parsed.Query()
	signature, err := hex.DecodeString(query.Get("X-Goog-Signature"))
	require.NoError(t, err)
	query.Del("X-Goog-Signature")
	scope := "20260723/auto/storage/goog4_request"
	canonical := strings.Join([]string{
		http.MethodGet,
		parsed.EscapedPath(),
		query.Encode(),
		"host:" + gcsSignedURLHost + "\n",
		"host",
		"UNSIGNED-PAYLOAD",
	}, "\n")
	canonicalHash := sha256.Sum256([]byte(canonical))
	stringToSign := strings.Join([]string{
		gcsV4Algorithm,
		"20260723T101112Z",
		scope,
		hex.EncodeToString(canonicalHash[:]),
	}, "\n")
	digest := sha256.Sum256([]byte(stringToSign))
	require.NoError(t, rsa.VerifyPKCS1v15(&privateKey.PublicKey, crypto.SHA256, digest[:], signature))
}

func TestBatchImagePumpControlErrorsRetainOnlyContractCodes(t *testing.T) {
	for _, tc := range []struct {
		name, method, body, detail string
		status                     int
	}{
		{"source policy", http.MethodPost, `{"code":"SOURCE_PATH_NOT_ALLOWED","detail":"private-capability"}`, "SOURCE_PATH_NOT_ALLOWED", http.StatusForbidden},
		{"unknown code", http.MethodPost, `{"code":"private-capability"}`, "HTTP 403", http.StatusForbidden},
		{"edge not found", http.MethodGet, `<html>private-capability</html>`, "HTTP 404", http.StatusNotFound},
		{"create not found", http.MethodPost, `{"code":"NOT_FOUND","detail":"private-capability"}`, "HTTP 404", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			delivery := &BatchImageDeliveryService{Config: &config.Config{BatchImage: config.BatchImageConfig{DeliveryWorkerURL: server.URL}}, HTTPClient: server.Client()}
			_, _, err := delivery.pumpRequest(context.Background(), tc.method, "/v1/jobs", nil)
			require.ErrorIs(t, err, ErrBatchImageDeliveryFailed)
			require.ErrorContains(t, err, tc.detail)
			require.NotContains(t, err.Error(), "private-capability")
		})
	}
}

func TestBatchImageDeliveryArchivesRawJSONLAndUsesVertexCompletionStats(t *testing.T) {
	const (
		batchID  = "imgbatch_0123456789abcdef0123456789abcdef"
		customID = "cover"
		secret   = "0123456789abcdef0123456789abcdef"
	)
	success, failed, incomplete := 1, 0, 0
	repo := newFakeBatchImageRepository()
	repo.jobs[batchID] = &BatchImageJob{
		BatchID:   batchID,
		Provider:  BatchImageProviderVertex,
		Status:    BatchImageJobStatusIndexing,
		ItemCount: 1,
	}
	repo.items[batchID] = []CreateBatchImageItemParams{{
		JobID: batchID, CustomID: customID, Status: BatchImageItemStatusPending,
	}}
	store := &fakeBatchImageDeliveryStore{
		headSize: 128,
		headType: batchImageCOSArchiveContentType,
	}

	var observedRequest batchImagePumpRequest
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		expected := signBatchImagePumpRequest(
			secret,
			request.Method,
			request.URL.Path,
			request.Header.Get(batchImagePumpTimestampHeader),
			request.Header.Get(batchImagePumpNonceHeader),
			body,
		)
		require.Equal(t, expected, request.Header.Get(batchImagePumpSignatureHeader))
		writer.Header().Set("Content-Type", "application/json")
		if request.Method == http.MethodGet {
			writer.WriteHeader(http.StatusNotFound)
			_, _ = writer.Write([]byte(`{"code":"NOT_FOUND"}`))
			return
		}
		require.NoError(t, json.Unmarshal(body, &observedRequest))
		require.Len(t, observedRequest.Files, 1)
		output := batchImagePumpOutput{
			Version:     2,
			RunID:       observedRequest.RunID,
			JobID:       batchID,
			Status:      "completed",
			SourceBytes: 128,
			Files: []batchImagePumpArchivedFile{{
				Index:       0,
				SourceID:    observedRequest.Files[0].SourceID,
				ObjectKey:   observedRequest.Files[0].ObjectKey,
				Size:        128,
				ContentType: batchImageCOSArchiveContentType,
				ETag:        "archive-etag",
			}},
		}
		writer.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(writer).Encode(batchImagePumpStatus{
			RunID:  observedRequest.RunID,
			Status: "complete",
			Output: &output,
		})
	}))
	defer server.Close()

	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryEnabled:             true,
		DeliveryWorkerURL:           server.URL,
		DeliverySharedSecret:        secret,
		DeliverySourceURLTTLSeconds: 3600,
		DeliveryUploadURLTTLSeconds: 3600,
		DeliveryPollSeconds:         10,
		DeliveryCOSPrefix:           "sub2-batch-image/prod/",
	}}
	delivery := NewBatchImageDeliveryService(repo, store, cfg)
	delivery.HTTPClient = server.Client()
	provider := &fakeBatchImageDeliveryProvider{
		fakeProcessorProvider: &fakeProcessorProvider{status: &BatchProviderStatus{
			InternalState:   BatchProviderStateSucceeded,
			SuccessfulCount: &success,
			FailedCount:     &failed,
			IncompleteCount: &incomplete,
		}},
		sources: []BatchImageSignedResultSource{{
			ID:  "result-001.jsonl",
			URL: "https://storage.googleapis.com/safe-bucket/output.jsonl?X-Goog-Signature=secret",
		}},
	}
	result, requeue, err := delivery.Process(context.Background(), repo.jobs[batchID], provider, &Account{})
	require.NoError(t, err)
	require.Zero(t, requeue)
	require.Equal(t, 1, result.SuccessCount)
	require.Len(t, store.putKeys, 1)
	require.Len(t, store.headKeys, 1)
	require.Equal(t, BatchImageItemStatusResultAvailable, repo.items[batchID][0].Status)
	fileCount, ok := batchImageCOSArchiveFileCount(&BatchImageItem{
		ProviderSourceObject: repo.items[batchID][0].ProviderSourceObject,
	})
	require.True(t, ok)
	require.Equal(t, 1, fileCount)
}

func TestBatchImageDeliveryRetriesOnlyTransportAfterVerifiedErroredReceipt(t *testing.T) {
	const batchID = "imgbatch_0123456789abcdef0123456789abcdef"
	job := &BatchImageJob{BatchID: batchID, Provider: BatchImageProviderVertex, Status: BatchImageJobStatusIndexing, ItemCount: 1}
	repo := &testBatchImagePumpAttemptRepo{fakeBatchImageRepository: newFakeBatchImageRepository()}
	repo.items[batchID] = []CreateBatchImageItemParams{{JobID: batchID, CustomID: "image-1", Status: BatchImageItemStatusPending}}
	store := &fakeBatchImageDeliveryStore{headSize: 128, headType: batchImageCOSArchiveContentType, headErr: errors.New("COS timeout")}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{DeliveryEnabled: true, DeliveryWorkerURL: "https://pump.example.test", DeliveryCOSPrefix: "sub2-batch-image/prod/"}}
	success, failed := 1, 0
	provider := &fakeBatchImageDeliveryProvider{
		fakeProcessorProvider: &fakeProcessorProvider{status: &BatchProviderStatus{
			InternalState: BatchProviderStateSucceeded, SuccessfulCount: &success, FailedCount: &failed,
		}},
		sources: []BatchImageSignedResultSource{{ID: "same-gcs-source", URL: "https://storage.googleapis.com/test/result.jsonl"}},
	}
	initialRun := batchImageDeliveryRunID(batchID, 0)
	secondRun := batchImageDeliveryRunID(batchID, 1)
	require.NotEqual(t, initialRun, secondRun)
	var archive *batchImagePumpOutput
	var submissions int
	var transientControlError = true
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		response := func(status int, value any) (*http.Response, error) {
			body, err := json.Marshal(value)
			require.NoError(t, err)
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
		}
		if transientControlError {
			transientControlError = false
			return response(http.StatusServiceUnavailable, map[string]string{"code": "WORKFLOW_UNAVAILABLE"})
		}
		if req.Method == http.MethodPost {
			submissions++
			var request batchImagePumpRequest
			require.NoError(t, json.NewDecoder(req.Body).Decode(&request))
			require.Equal(t, batchID, request.JobID)
			require.Equal(t, secondRun, request.RunID)
			require.Len(t, request.Files, 1)
			require.Equal(t, "same-gcs-source", request.Files[0].SourceID)
			archive = &batchImagePumpOutput{
				Version: 2, RunID: secondRun, JobID: batchID, Status: "completed", SourceBytes: 128,
				Files: []batchImagePumpArchivedFile{{Index: 0, SourceID: request.Files[0].SourceID, ObjectKey: request.Files[0].ObjectKey, Size: 128, ContentType: batchImageCOSArchiveContentType}},
			}
			return response(http.StatusAccepted, batchImagePumpStatus{RunID: secondRun, Status: "queued"})
		}
		if strings.HasSuffix(req.URL.Path, initialRun) {
			return response(http.StatusOK, batchImagePumpStatus{RunID: initialRun, Status: "errored"})
		}
		require.True(t, strings.HasSuffix(req.URL.Path, secondRun))
		if archive == nil {
			return response(http.StatusNotFound, map[string]string{"code": "NOT_FOUND"})
		}
		return response(http.StatusOK, batchImagePumpStatus{RunID: secondRun, Status: "complete", Output: archive})
	})}
	process := func() (*BatchImageIndexResult, error) {
		// Rebuild the service between every poll. The run epoch belongs to the job.
		delivery := NewBatchImageDeliveryService(repo, store, cfg)
		delivery.HTTPClient = client
		result, _, err := delivery.Process(t.Context(), job, provider, &Account{})
		return result, err
	}
	_, err := process()
	require.ErrorContains(t, err, "VERTEX_ARCHIVE_CONTROL_FAILED")
	require.Zero(t, repo.attempt)
	_, err = process()
	require.ErrorContains(t, err, "VERTEX_ARCHIVE_TRANSPORT_RETRY")
	require.Equal(t, 1, repo.attempt)
	result, err := process()
	require.NoError(t, err)
	require.Nil(t, result, "the restarted transport is queued")
	_, err = process()
	require.ErrorContains(t, err, "VERTEX_ARCHIVE_VERIFY_FAILED")
	require.Equal(t, 1, repo.attempt, "a HEAD timeout must not create another run")
	store.headErr = nil
	result, err = process()
	require.NoError(t, err)
	require.Equal(t, 1, result.SuccessCount)
	require.Equal(t, 1, submissions)
}

type testBatchImagePumpAttemptRepo struct {
	*fakeBatchImageRepository
	attempt int
}

func (r *testBatchImagePumpAttemptRepo) BatchImagePumpAttempt(context.Context, string) (int, error) {
	return r.attempt, nil
}

func (r *testBatchImagePumpAttemptRepo) AdvanceBatchImagePumpAttempt(_ context.Context, _ string, previous int) error {
	if previous != r.attempt {
		return ErrBatchImageIndexStateConflict
	}
	r.attempt++
	return nil
}

func TestArchivedResultReturnsShortLivedFileCapabilitiesAndRequiresClientDecode(t *testing.T) {
	const batchID = "imgbatch_0123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(1)
	deadline := time.Now().Add(2 * time.Minute)
	repo := newFakeBatchImageRepository()
	repo.jobs[batchID] = &BatchImageJob{
		BatchID:         batchID,
		UserID:          1,
		APIKeyID:        &apiKeyID,
		Provider:        BatchImageProviderVertex,
		Status:          BatchImageJobStatusCompleted,
		SuccessCount:    1,
		ItemCount:       1,
		OutputExpiresAt: &deadline,
	}
	repo.items[batchID] = []CreateBatchImageItemParams{{
		JobID:                batchID,
		CustomID:             "cover",
		Status:               BatchImageItemStatusResultAvailable,
		ProviderSourceObject: &marker,
		ImageCount:           1,
	}}
	store := &fakeBatchImageDeliveryStore{
		headSize:     128,
		headType:     batchImageCOSArchiveContentType,
		presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/object?q-signature=short-lived",
	}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryEnabled:            true,
		DeliveryDownloadTTLSeconds: 300,
		DeliveryCOSPrefix:          "sub2-batch-image/prod/",
	}}
	service := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg}
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}

	files, err := service.ResultFiles(context.Background(), owner, batchID)
	require.NoError(t, err)
	require.Len(t, files.Data, 1)
	require.Contains(t, files.Data[0].URL, "q-signature=short-lived")
	require.Equal(t, int64(128), files.Data[0].Size)
	require.Equal(t, deadline.Unix(), files.ExpiresAt)
	require.Len(t, store.getTTLs, 1)
	require.LessOrEqual(t, store.getTTLs[0], 2*time.Minute)

	_, err = service.OpenItemContent(context.Background(), owner, batchID, "cover", 0)
	require.ErrorIs(t, err, ErrBatchImageArchiveClientRequired)

	_, err = service.StreamZip(context.Background(), owner, batchID, BatchImageZipOptions{}, io.Discard)
	require.ErrorIs(t, err, ErrBatchImageArchiveClientRequired)

	deadline = time.Now().Add(-time.Second)
	_, err = service.ResultFiles(t.Context(), owner, batchID)
	require.ErrorIs(t, err, ErrBatchImageOutputDeleted)
	_, err = service.StreamZip(t.Context(), owner, batchID, BatchImageZipOptions{}, io.Discard)
	require.ErrorIs(t, err, ErrBatchImageOutputDeleted)
	require.Len(t, store.getTTLs, 1, "expired jobs must not create another capability")
}

func TestResultFilesReturnsArchiveUnavailableForLegacyCompletedJob(t *testing.T) {
	const batchID = "imgbatch_1123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	repo := newFakeBatchImageRepository()
	repo.jobs[batchID] = &BatchImageJob{
		BatchID:      batchID,
		UserID:       1,
		APIKeyID:     &apiKeyID,
		Provider:     BatchImageProviderVertex,
		Status:       BatchImageJobStatusCompleted,
		SuccessCount: 1,
		ItemCount:    1,
	}
	repo.items[batchID] = []CreateBatchImageItemParams{{
		JobID:      batchID,
		CustomID:   "cover",
		Status:     BatchImageItemStatusSuccess,
		ImageCount: 1,
	}}
	service := &BatchImageDownloadService{
		Repo:   repo,
		Config: &config.Config{BatchImage: config.BatchImageConfig{DeliveryEnabled: false}},
	}
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}

	_, err := service.ResultFiles(context.Background(), owner, batchID)
	require.ErrorIs(t, err, ErrBatchImageResultArchiveUnavailable)
}

func TestResultFilesFailsClosedForArchivedJobWithoutDelivery(t *testing.T) {
	const batchID = "imgbatch_2123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(1)
	repo := newFakeBatchImageRepository()
	repo.jobs[batchID] = &BatchImageJob{
		BatchID:      batchID,
		UserID:       1,
		APIKeyID:     &apiKeyID,
		Provider:     BatchImageProviderVertex,
		Status:       BatchImageJobStatusCompleted,
		SuccessCount: 1,
		ItemCount:    1,
	}
	repo.items[batchID] = []CreateBatchImageItemParams{{
		JobID:                batchID,
		CustomID:             "cover",
		Status:               BatchImageItemStatusResultAvailable,
		ProviderSourceObject: &marker,
		ImageCount:           1,
	}}
	service := &BatchImageDownloadService{
		Repo:   repo,
		Config: &config.Config{BatchImage: config.BatchImageConfig{DeliveryEnabled: false}},
	}
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}

	_, err := service.ResultFiles(context.Background(), owner, batchID)
	require.ErrorIs(t, err, ErrBatchImageDeliveryNotConfigured)
}

func TestResultFilesArchiveFailuresNeverReturnLegacyFallback(t *testing.T) {
	const batchID = "imgbatch_3123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(1)
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryEnabled:   true,
		DeliveryCOSPrefix: "sub2-batch-image/prod/",
	}}

	tests := []struct {
		name  string
		store *fakeBatchImageDeliveryStore
		want  error
	}{
		{
			name:  "head not found",
			store: &fakeBatchImageDeliveryStore{headErr: ErrBatchImageDeliveryObjectMissing},
			want:  ErrBatchImageResultMissing,
		},
		{
			name:  "head transient timeout or 5xx",
			store: &fakeBatchImageDeliveryStore{headErr: ErrBatchImageDeliveryTransient},
			want:  ErrBatchImageDeliveryFailed,
		},
		{
			name:  "head generic error treated as transient",
			store: &fakeBatchImageDeliveryStore{headErr: errors.New("network reset")},
			want:  ErrBatchImageDeliveryFailed,
		},
		{
			name:  "head canceled",
			store: &fakeBatchImageDeliveryStore{headErr: context.Canceled},
			want:  context.Canceled,
		},
		{
			name:  "empty object",
			store: &fakeBatchImageDeliveryStore{headType: batchImageCOSArchiveContentType},
			want:  ErrBatchImageResultMissing,
		},
		{
			name:  "invalid content type",
			store: &fakeBatchImageDeliveryStore{headSize: 128, headType: "application/octet-stream"},
			want:  ErrBatchImageResultMissing,
		},
		{
			name: "presign error",
			store: &fakeBatchImageDeliveryStore{
				headSize:   128,
				headType:   batchImageCOSArchiveContentType,
				presignErr: errors.New("presign failed"),
			},
			want: ErrBatchImageDownloadFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeBatchImageRepository()
			repo.jobs[batchID] = &BatchImageJob{
				BatchID:      batchID,
				UserID:       1,
				APIKeyID:     &apiKeyID,
				Provider:     BatchImageProviderVertex,
				Status:       BatchImageJobStatusCompleted,
				SuccessCount: 1,
				ItemCount:    1,
			}
			repo.items[batchID] = []CreateBatchImageItemParams{{
				JobID:                batchID,
				CustomID:             "cover",
				Status:               BatchImageItemStatusResultAvailable,
				ProviderSourceObject: &marker,
				ImageCount:           1,
			}}
			service := &BatchImageDownloadService{Repo: repo, DeliveryStore: tt.store, Config: cfg}

			_, err := service.ResultFiles(context.Background(), owner, batchID)
			require.ErrorIs(t, err, tt.want)
			require.False(t, errors.Is(err, ErrBatchImageResultArchiveUnavailable))
		})
	}
}

type fakeSummaryBatchImageRepo struct {
	*fakeBatchImageRepository
	summary    *BatchImageArchiveSingleFileSummary
	summaryErr error
	calls      int
}

func (r *fakeSummaryBatchImageRepo) SummarizeBatchImageSingleFileArchive(_ context.Context, _, _ string) (*BatchImageArchiveSingleFileSummary, error) {
	r.calls++
	if r.summaryErr != nil {
		return nil, r.summaryErr
	}
	return r.summary, nil
}

func TestResultFilesSingleShardUsesPublishedDBSummaryWithoutHead(t *testing.T) {
	const batchID = "imgbatch_4123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(1)
	repo := &fakeSummaryBatchImageRepo{
		fakeBatchImageRepository: newFakeBatchImageRepository(),
		summary: &BatchImageArchiveSingleFileSummary{
			TotalItems:        3,
			MatchingMarker:    3,
			PositiveByteItems: 3,
			TotalBytes:        18140481,
		},
	}
	repo.jobs[batchID] = &BatchImageJob{
		BatchID:      batchID,
		UserID:       1,
		APIKeyID:     &apiKeyID,
		Provider:     BatchImageProviderVertex,
		Status:       BatchImageJobStatusCompleted,
		SuccessCount: 3,
		ItemCount:    3,
	}
	repo.items[batchID] = []CreateBatchImageItemParams{{
		JobID:                batchID,
		CustomID:             "item-1",
		Status:               BatchImageItemStatusResultAvailable,
		ProviderSourceObject: &marker,
		ImageCount:           1,
	}}
	store := &fakeBatchImageDeliveryStore{
		headErr:      errors.New("must not call Head when DB summary is complete"),
		presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/archive?q-signature=fast",
	}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryEnabled:            true,
		DeliveryDownloadTTLSeconds: 300,
		DeliveryCOSPrefix:          "sub2-batch-image/prod/",
	}}
	svc := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg}

	files, err := svc.ResultFiles(t.Context(), BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}, batchID)
	require.NoError(t, err)
	require.Equal(t, 1, repo.calls)
	require.Empty(t, store.headKeys)
	require.Len(t, files.Data, 1)
	require.Equal(t, int64(18140481), files.Data[0].Size)
	require.Equal(t, batchImageCOSArchiveContentType, files.Data[0].ContentType)
}

func TestResultFilesSingleShardFallsBackToHeadAndCachesPositiveMetadata(t *testing.T) {
	const batchID = "imgbatch_5123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(1)
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}

	for _, tc := range []struct {
		name    string
		summary *BatchImageArchiveSingleFileSummary
	}{
		{
			name:    "legacy zero byte rows",
			summary: &BatchImageArchiveSingleFileSummary{TotalItems: 2, MatchingMarker: 2, PositiveByteItems: 0, TotalBytes: 0},
		},
		{
			name:    "mixed markers",
			summary: &BatchImageArchiveSingleFileSummary{TotalItems: 2, MatchingMarker: 1, PositiveByteItems: 2, TotalBytes: 1024},
		},
		{
			name:    "row count mismatch",
			summary: &BatchImageArchiveSingleFileSummary{TotalItems: 1, MatchingMarker: 1, PositiveByteItems: 1, TotalBytes: 1024},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeSummaryBatchImageRepo{
				fakeBatchImageRepository: newFakeBatchImageRepository(),
				summary:                  tc.summary,
			}
			repo.jobs[batchID] = &BatchImageJob{
				BatchID:      batchID,
				UserID:       1,
				APIKeyID:     &apiKeyID,
				Provider:     BatchImageProviderVertex,
				Status:       BatchImageJobStatusCompleted,
				SuccessCount: 2,
				ItemCount:    2,
			}
			repo.items[batchID] = []CreateBatchImageItemParams{{
				JobID:                batchID,
				CustomID:             "item-1",
				Status:               BatchImageItemStatusResultAvailable,
				ProviderSourceObject: &marker,
				ImageCount:           1,
			}}
			store := &fakeBatchImageDeliveryStore{
				headSize:     4096,
				headType:     batchImageCOSArchiveContentType,
				presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/archive?q-signature=cached",
			}
			cfg := &config.Config{BatchImage: config.BatchImageConfig{
				DeliveryEnabled:            true,
				DeliveryDownloadTTLSeconds: 300,
				DeliveryCOSEndpoint:        "https://cos.ap-shanghai.myqcloud.com",
				DeliveryCOSBucket:          "bucket-a",
				DeliveryCOSPrefix:          "sub2-batch-image/prod/",
			}}
			svc := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg}

			first, err := svc.ResultFiles(t.Context(), owner, batchID)
			require.NoError(t, err)
			require.Equal(t, int64(4096), first.Data[0].Size)
			require.Len(t, store.headKeys, 1)

			second, err := svc.ResultFiles(t.Context(), owner, batchID)
			require.NoError(t, err)
			require.Equal(t, int64(4096), second.Data[0].Size)
			require.Len(t, store.headKeys, 1, "second call must reuse positive short-TTL cache")

			// Switching bucket namespace must isolate cache entries.
			cfg.BatchImage.DeliveryCOSBucket = "bucket-b"
			_, err = svc.ResultFiles(t.Context(), owner, batchID)
			require.NoError(t, err)
			require.Len(t, store.headKeys, 2)
		})
	}
}

func TestResultFilesMultiShardUsesHeadAndDoesNotCacheErrors(t *testing.T) {
	const batchID = "imgbatch_6123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(2)
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}

	repo := &fakeSummaryBatchImageRepo{
		fakeBatchImageRepository: newFakeBatchImageRepository(),
		summary:                  &BatchImageArchiveSingleFileSummary{TotalItems: 2, MatchingMarker: 2, PositiveByteItems: 2, TotalBytes: 2048},
	}
	repo.jobs[batchID] = &BatchImageJob{
		BatchID:      batchID,
		UserID:       1,
		APIKeyID:     &apiKeyID,
		Provider:     BatchImageProviderVertex,
		Status:       BatchImageJobStatusCompleted,
		SuccessCount: 2,
		ItemCount:    2,
	}
	repo.items[batchID] = []CreateBatchImageItemParams{{
		JobID:                batchID,
		CustomID:             "item-1",
		Status:               BatchImageItemStatusResultAvailable,
		ProviderSourceObject: &marker,
		ImageCount:           1,
	}}
	store := &fakeBatchImageDeliveryStore{
		headErr:      ErrBatchImageDeliveryTransient,
		presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/archive?q-signature=multi",
	}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryEnabled:            true,
		DeliveryDownloadTTLSeconds: 300,
		DeliveryCOSPrefix:          "sub2-batch-image/prod/",
	}}
	svc := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg}

	_, err := svc.ResultFiles(t.Context(), owner, batchID)
	require.ErrorIs(t, err, ErrBatchImageDeliveryFailed)
	require.Zero(t, repo.calls, "multi-shard archive must skip single-file summary")
	require.Len(t, store.headKeys, 1)

	store.headErr = nil
	store.headSize = 1024
	store.headType = batchImageCOSArchiveContentType
	files, err := svc.ResultFiles(t.Context(), owner, batchID)
	require.NoError(t, err)
	require.Len(t, files.Data, 2)
	require.Len(t, store.headKeys, 3, "transient error must not be cached")
}

func TestPresignItemContentCoversDirectPolicyTTLAndRateLimit(t *testing.T) {
	const batchID = "imgbatch_7123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	upscaleMarker := batchImageUpscaleMarker
	archiveMarker := batchImageCOSArchiveMarker(1)
	mimePNG := "image/png"
	extPNG := "png"
	owner := BatchImageOwner{UserID: 77, APIKeyID: apiKeyID}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryCOSBucket:          "image-1309919944",
		DeliveryCOSEndpoint:        "https://cos.ap-shanghai.myqcloud.com",
		DeliveryEnabled:            true,
		DeliveryDownloadTTLSeconds: 600,
		DeliveryCOSPrefix:          "sub2-batch-image/prod/",
	}}

	newSvc := func(job *BatchImageJob, items []CreateBatchImageItemParams, store BatchImageDeliveryObjectStore) (*BatchImageDownloadService, *fakeBatchImageRepository) {
		repo := newFakeBatchImageRepository()
		repo.jobs[batchID] = job
		repo.items[batchID] = items
		return &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg}, repo
	}

	t.Run("single COS image presigns offline with clamped TTL", func(t *testing.T) {
		outputExp := time.Now().Add(45 * time.Second)
		credExp := time.Now().Add(20 * time.Second)
		store := &fakeBatchImageDeliveryStore{
			headErr:      errors.New("must not call Head during direct presign"),
			presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/upscaled.png?X-Amz-Signature=sig",
		}
		svc, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1, OutputExpiresAt: &outputExp,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, store)

		res, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, &credExp)
		require.NoError(t, err)
		require.True(t, res.Direct)
		require.Equal(t, store.presignedGet, res.URL)
		require.Equal(t, "image/png", res.ContentType)
		require.Equal(t, "hero.png", res.Filename)
		require.Empty(t, store.headKeys)
		require.Len(t, store.getTTLs, 1)
		require.LessOrEqual(t, store.getTTLs[0], 20*time.Second)
		require.GreaterOrEqual(t, store.getTTLs[0], 15*time.Second)
	})

	t.Run("max TTL capped at 2 minutes", func(t *testing.T) {
		outputExp := time.Now().Add(24 * time.Hour)
		store := &fakeBatchImageDeliveryStore{
			presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/upscaled.png?X-Amz-Signature=sig",
		}
		svc, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1, OutputExpiresAt: &outputExp,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, store)

		res, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
		require.NoError(t, err)
		require.True(t, res.Direct)
		require.Len(t, store.getTTLs, 1)
		require.LessOrEqual(t, store.getTTLs[0], batchImageDirectContentMaxTTL)
	})

	t.Run("rejects sub-second credential or output windows", func(t *testing.T) {
		store := &fakeBatchImageDeliveryStore{presignedGet: "https://example.invalid/x?s=1"}
		shortCred := time.Now().Add(200 * time.Millisecond)
		longOutput := time.Now().Add(time.Hour)
		svc, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1, OutputExpiresAt: &longOutput,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, store)

		_, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, &shortCred)
		require.ErrorIs(t, err, ErrBatchImageDownloadFailed)
		require.Empty(t, store.getKeys)

		shortOutput := time.Now().Add(200 * time.Millisecond)
		svc2, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1, OutputExpiresAt: &shortOutput,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, store)
		_, err = svc2.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
		require.ErrorIs(t, err, ErrBatchImageOutputDeleted)
		require.Empty(t, store.getKeys)
	})

	t.Run("non-COS and multi-image index > 0 return Direct=false", func(t *testing.T) {
		store := &fakeBatchImageDeliveryStore{presignedGet: "https://example.invalid/x?s=1"}
		svc, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 2, ItemCount: 2,
		}, []CreateBatchImageItemParams{
			{
				JobID: batchID, CustomID: "legacy", Status: BatchImageItemStatusSuccess,
				MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
			},
			{
				JobID: batchID, CustomID: "multi", Status: BatchImageItemStatusSuccess,
				ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 2,
			},
		}, store)

		resLegacy, err := svc.PresignItemContent(t.Context(), owner, batchID, "legacy", 0, nil)
		require.NoError(t, err)
		require.False(t, resLegacy.Direct)
		require.Empty(t, resLegacy.URL)

		resIndex1, err := svc.PresignItemContent(t.Context(), owner, batchID, "multi", 1, nil)
		require.NoError(t, err)
		require.False(t, resIndex1.Direct)
		require.Empty(t, store.getKeys)
	})

	t.Run("archive item, missing store, wrong owner fail closed", func(t *testing.T) {
		svcArchive, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "arch", Status: BatchImageItemStatusResultAvailable,
			ProviderSourceObject: &archiveMarker, ImageCount: 1,
		}}, &fakeBatchImageDeliveryStore{})
		_, err := svcArchive.PresignItemContent(t.Context(), owner, batchID, "arch", 0, nil)
		require.ErrorIs(t, err, ErrBatchImageArchiveClientRequired)

		svcNoStore, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, nil)
		_, err = svcNoStore.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
		require.ErrorIs(t, err, ErrBatchImageDeliveryNotConfigured)

		_, err = svcNoStore.PresignItemContent(t.Context(), BatchImageOwner{UserID: 999, APIKeyID: apiKeyID}, batchID, "hero", 0, nil)
		require.ErrorIs(t, err, ErrBatchImageJobNotFound)
	})

	t.Run("per-user rate limiter caps presign bursts", func(t *testing.T) {
		store := &fakeBatchImageDeliveryStore{
			presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/upscaled.png?X-Amz-Signature=sig",
		}
		svc, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, store)

		for i := 0; i < batchImagePresignRateLimitMaxPerUser; i++ {
			res, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
			require.NoError(t, err)
			require.True(t, res.Direct)
		}
		_, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
		require.ErrorIs(t, err, ErrBatchImageDownloadLimited)
	})

	t.Run("unsupported COS origin or incompatible config degrades cleanly to Direct=false", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			cfg    *config.Config
			signed string
		}{
			{
				name:   "other bucket origin",
				cfg:    cfg,
				signed: "https://other-bucket.cos.ap-shanghai.myqcloud.com/hero.png?X-Amz-Signature=sig",
			},
			{
				name:   "non-https origin",
				cfg:    cfg,
				signed: "http://image-1309919944.cos.ap-shanghai.myqcloud.com/hero.png?X-Amz-Signature=sig",
			},
			{
				name:   "non-default port",
				cfg:    cfg,
				signed: "https://image-1309919944.cos.ap-shanghai.myqcloud.com:8443/hero.png?X-Amz-Signature=sig",
			},
			{
				name: "force path style config",
				cfg: &config.Config{BatchImage: config.BatchImageConfig{
					DeliveryEnabled:           true,
					DeliveryCOSForcePathStyle: true,
					DeliveryCOSPrefix:         "sub2-batch-image/prod/",
				}},
				signed: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/hero.png?X-Amz-Signature=sig",
			},
			{
				name: "different configured bucket",
				cfg: &config.Config{BatchImage: config.BatchImageConfig{
					DeliveryEnabled:     true,
					DeliveryCOSEndpoint: "https://cos.ap-beijing.myqcloud.com",
					DeliveryCOSBucket:   "other-bucket",
					DeliveryCOSPrefix:   "sub2-batch-image/prod/",
				}},
				signed: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/hero.png?X-Amz-Signature=sig",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				store := &fakeBatchImageDeliveryStore{presignedGet: tc.signed}
				repo := newFakeBatchImageRepository()
				repo.jobs[batchID] = &BatchImageJob{
					BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
					SuccessCount: 1, ItemCount: 1,
				}
				repo.items[batchID] = []CreateBatchImageItemParams{{
					JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
					ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
				}}
				svc := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: tc.cfg}

				res, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
				require.NoError(t, err)
				require.False(t, res.Direct)
				require.Empty(t, res.URL)
			})
		}
	})

	t.Run("prefers shared presign rate limiter when injected", func(t *testing.T) {
		store := &fakeBatchImageDeliveryStore{
			presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/upscaled.png?X-Amz-Signature=sig",
		}
		svc, _ := newSvc(&BatchImageJob{
			BatchID: batchID, UserID: 77, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
			SuccessCount: 1, ItemCount: 1,
		}, []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
		}}, store)
		shared := &fakeSharedPresignLimiter{allow: false}
		svc.Limiter = shared

		_, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
		require.ErrorIs(t, err, ErrBatchImageDownloadLimited)
		require.Equal(t, 1, shared.calls)
		require.Empty(t, store.getKeys)

		shared.allow = true
		res, err := svc.PresignItemContent(t.Context(), owner, batchID, "hero", 0, nil)
		require.NoError(t, err)
		require.True(t, res.Direct)
		require.Equal(t, 2, shared.calls)
	})
}

func TestPresignItemContentRechecksDeadlineAfterSharedLimiter(t *testing.T) {
	const batchID = "imgbatch_7123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	upscaleMarker := batchImageUpscaleMarker
	mimePNG, extPNG := "image/png", "png"
	owner := BatchImageOwner{UserID: 77, APIKeyID: apiKeyID}
	for _, tc := range []struct {
		name          string
		outputTTL     time.Duration
		credentialTTL time.Duration
		delay         time.Duration
		cancel        bool
		wantErr       error
	}{
		{
			name: "output has less than one second remaining", outputTTL: 1200 * time.Millisecond,
			credentialTTL: time.Minute, delay: 400 * time.Millisecond, wantErr: ErrBatchImageOutputDeleted,
		},
		{
			name: "credential expires while waiting", outputTTL: time.Minute,
			credentialTTL: 1200 * time.Millisecond, delay: 1300 * time.Millisecond, wantErr: ErrBatchImageDownloadFailed,
		},
		{
			name: "signature uses remaining output lifetime", outputTTL: 10 * time.Second,
			credentialTTL: time.Minute, delay: 400 * time.Millisecond,
		},
		{
			name: "signature uses remaining credential lifetime", outputTTL: time.Minute,
			credentialTTL: 10 * time.Second, delay: 400 * time.Millisecond,
		},
		{
			name: "request canceled while waiting", outputTTL: time.Minute,
			credentialTTL: time.Minute, delay: 400 * time.Millisecond, cancel: true, wantErr: context.Canceled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				outputExpiry, credentialExpiry := start.Add(tc.outputTTL), start.Add(tc.credentialTTL)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				repo := newFakeBatchImageRepository()
				repo.jobs[batchID] = &BatchImageJob{
					BatchID: batchID, UserID: owner.UserID, APIKeyID: &apiKeyID, Status: BatchImageJobStatusCompleted,
					SuccessCount: 1, ItemCount: 1, OutputExpiresAt: &outputExpiry,
				}
				repo.items[batchID] = []CreateBatchImageItemParams{{
					JobID: batchID, CustomID: "hero", Status: BatchImageItemStatusSuccess,
					ProviderSourceObject: &upscaleMarker, MimeType: &mimePNG, FileExtension: &extPNG, ImageCount: 1,
				}}
				store := &fakeBatchImageDeliveryStore{
					presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/upscaled.png?X-Amz-Signature=sig",
				}
				limiter := &fakeSharedPresignLimiter{allow: true, beforeReturn: func() {
					time.Sleep(tc.delay)
					if tc.cancel {
						cancel()
					}
				}}
				svc := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Limiter: limiter,
					Config: &config.Config{BatchImage: config.BatchImageConfig{
						DeliveryCOSBucket: "image-1309919944", DeliveryCOSEndpoint: "https://cos.ap-shanghai.myqcloud.com",
						DeliveryEnabled: true, DeliveryCOSPrefix: "sub2-batch-image/prod/",
					}},
				}

				res, err := svc.PresignItemContent(ctx, owner, batchID, "hero", 0, &credentialExpiry)
				require.Equal(t, 1, limiter.calls)
				if tc.wantErr != nil {
					require.ErrorIs(t, err, tc.wantErr)
					require.Nil(t, res)
					require.Empty(t, store.getKeys)
					return
				}
				require.NoError(t, err)
				require.True(t, res.Direct)
				require.Len(t, store.getTTLs, 1)
				require.Equal(t, start.Add(min(tc.outputTTL, tc.credentialTTL)).Unix(), res.ExpiresAt)
				require.Equal(t, min(tc.outputTTL, tc.credentialTTL)-tc.delay, store.getTTLs[0])
			})
		})
	}
}

func TestBatchImagePresignRateLimiterPreservesActiveUsersAtCapacity(t *testing.T) {
	var limiter batchImagePresignRateLimiter
	start := time.Now()
	const existingUser int64 = 1
	const newUser int64 = batchImagePresignRateLimiterMaxUsers + 1
	for range batchImagePresignRateLimitMaxPerUser {
		require.True(t, limiter.allow(existingUser, start))
	}
	for userID := existingUser + 1; userID < newUser; userID++ {
		require.True(t, limiter.allow(userID, start), "user %d", userID)
	}

	lastActive := start.Add(batchImagePresignRateLimitWindow - time.Nanosecond)
	require.False(t, limiter.allow(newUser, lastActive))
	require.False(t, limiter.allow(existingUser, lastActive))

	expired := start.Add(batchImagePresignRateLimitWindow)
	require.True(t, limiter.allow(newUser, expired))
	for range batchImagePresignRateLimitMaxPerUser {
		require.True(t, limiter.allow(existingUser, expired))
	}
	require.False(t, limiter.allow(existingUser, expired))
}

type fakeSharedPresignLimiter struct {
	allow        bool
	err          error
	calls        int
	beforeReturn func()
}

func (l *fakeSharedPresignLimiter) Acquire(context.Context, string, string) (BatchImageDownloadPermit, error) {
	return nil, nil
}

func (l *fakeSharedPresignLimiter) AllowPresign(context.Context, string, int, time.Duration) (bool, error) {
	l.calls++
	if l.beforeReturn != nil {
		l.beforeReturn()
	}
	return l.allow, l.err
}

type blockingHeadDeliveryStore struct {
	fakeBatchImageDeliveryStore
	started      chan struct{}
	release      chan struct{}
	headCalls    atomic.Int32
	lastDeadline atomic.Int64
}

func (s *blockingHeadDeliveryStore) Head(ctx context.Context, key string) (int64, string, error) {
	s.headCalls.Add(1)
	if dl, ok := ctx.Deadline(); ok {
		s.lastDeadline.Store(dl.UnixNano())
	}
	if s.started != nil {
		select {
		case s.started <- struct{}{}:
		default:
		}
	}
	if s.release != nil {
		select {
		case <-s.release:
		case <-ctx.Done():
			return 0, "", ctx.Err()
		}
	}
	return s.headSize, s.headType, s.headErr
}

func TestResultFilesHeadRespectsRemainingBudgetAndWaiterCancel(t *testing.T) {
	const batchID = "imgbatch_8123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := batchImageCOSArchiveMarker(1)
	owner := BatchImageOwner{UserID: 1, APIKeyID: apiKeyID}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryEnabled:            true,
		DeliveryDownloadTTLSeconds: 300,
		DeliveryCOSPrefix:          "sub2-batch-image/prod/",
	}}

	t.Run("canceled context never starts Head", func(t *testing.T) {
		store := &blockingHeadDeliveryStore{
			fakeBatchImageDeliveryStore: fakeBatchImageDeliveryStore{
				headSize: 2048, headType: batchImageCOSArchiveContentType,
			},
		}
		svc := &BatchImageDownloadService{DeliveryStore: store, Config: cfg}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := svc.resolveArchiveFileSizeViaHead(ctx, batchID, 0, "k-canceled")
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, store.headCalls.Load())
	})

	t.Run("attempt timeout is clamped to remaining budget", func(t *testing.T) {
		store := &blockingHeadDeliveryStore{
			fakeBatchImageDeliveryStore: fakeBatchImageDeliveryStore{
				headSize: 2048, headType: batchImageCOSArchiveContentType,
			},
		}
		svc := &BatchImageDownloadService{DeliveryStore: store, Config: cfg}
		budgetCtx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		expectedMaxDeadline, _ := budgetCtx.Deadline()

		size, err := svc.resolveArchiveFileSizeViaHead(budgetCtx, batchID, 0, "k-clamped")
		require.NoError(t, err)
		require.Equal(t, int64(2048), size)
		gotDeadline := time.Unix(0, store.lastDeadline.Load())
		require.False(t, gotDeadline.After(expectedMaxDeadline.Add(50*time.Millisecond)),
			"Head attempt deadline must not exceed caller remaining budget")
	})

	t.Run("canceling one waiter does not abort peer and caches inside flight", func(t *testing.T) {
		store := &blockingHeadDeliveryStore{
			fakeBatchImageDeliveryStore: fakeBatchImageDeliveryStore{
				headSize:     4096,
				headType:     batchImageCOSArchiveContentType,
				presignedGet: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/archive?X-Amz-Signature=sig",
			},
			started: make(chan struct{}, 1),
			release: make(chan struct{}),
		}
		repo := newFakeBatchImageRepository()
		repo.jobs[batchID] = &BatchImageJob{
			BatchID: batchID, UserID: 1, APIKeyID: &apiKeyID, Provider: BatchImageProviderVertex,
			Status: BatchImageJobStatusCompleted, SuccessCount: 2, ItemCount: 2,
		}
		repo.items[batchID] = []CreateBatchImageItemParams{{
			JobID: batchID, CustomID: "item-1", Status: BatchImageItemStatusResultAvailable,
			ProviderSourceObject: &marker, ImageCount: 1,
		}}
		svc := &BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg}

		ctxA, cancelA := context.WithCancel(t.Context())
		defer cancelA()
		var wg sync.WaitGroup
		wg.Add(2)
		var errA, errB error
		var filesB *BatchImageResultFiles
		go func() {
			defer wg.Done()
			_, errA = svc.ResultFiles(ctxA, owner, batchID)
		}()
		<-store.started
		go func() {
			defer wg.Done()
			filesB, errB = svc.ResultFiles(t.Context(), owner, batchID)
		}()
		time.Sleep(20 * time.Millisecond)
		cancelA()
		close(store.release)
		wg.Wait()

		require.ErrorIs(t, errA, context.Canceled)
		require.NoError(t, errB)
		require.Equal(t, int64(4096), filesB.Data[0].Size)
		require.Equal(t, int32(1), store.headCalls.Load())

		// Immediate follow-up request must hit the cache populated inside flight.
		filesC, errC := svc.ResultFiles(t.Context(), owner, batchID)
		require.NoError(t, errC)
		require.Equal(t, int64(4096), filesC.Data[0].Size)
		require.Equal(t, int32(1), store.headCalls.Load())
	})
}
