//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubMarkDownloadedRepo struct {
	service.BatchImageRepository
	getCtxErr     error
	markCtxErr    error
	markHasDL     bool
	markRemaining time.Duration
	markedBatchID string
}

func (s *stubMarkDownloadedRepo) GetBatchImageJobByBatchIDForOwner(ctx context.Context, _, _ int64, batchID string) (*service.BatchImageJob, error) {
	s.getCtxErr = ctx.Err()
	return &service.BatchImageJob{BatchID: batchID}, nil
}

func (s *stubMarkDownloadedRepo) MarkBatchImageDownloaded(ctx context.Context, batchID string, _ time.Time) error {
	s.markCtxErr = ctx.Err()
	if dl, ok := ctx.Deadline(); ok {
		s.markHasDL = true
		s.markRemaining = time.Until(dl)
	}
	s.markedBatchID = batchID
	return nil
}

func TestBatchImageHandler_MarkDownloadedBestEffort_IgnoresCanceledRequestContext(t *testing.T) {
	gin.SetMode(gin.TestMode)

	repo := &stubMarkDownloadedRepo{}
	h := &BatchImageHandler{
		service: &service.BatchImagePublicService{Repo: repo},
	}

	reqCtx, cancel := context.WithCancel(context.Background())
	cancel()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/batches/bimg_123/download", nil).WithContext(reqCtx)
	c.Params = gin.Params{{Key: "id", Value: "bimg_123"}}

	h.markDownloadedBestEffort(c, service.BatchImageOwner{UserID: 1, APIKeyID: 2})

	require.NoError(t, repo.getCtxErr)
	require.NoError(t, repo.markCtxErr)
	require.True(t, repo.markHasDL, "detached markDownloaded context must enforce a bounded deadline")
	require.Greater(t, repo.markRemaining, time.Duration(0))
	require.LessOrEqual(t, repo.markRemaining, 3*time.Second)
	require.Equal(t, "bimg_123", repo.markedBatchID)
}

type stubItemContentURLRepo struct {
	service.BatchImageRepository
	job         *service.BatchImageJob
	item        *service.BatchImageItem
	markedCount int
}

func (r *stubItemContentURLRepo) GetBatchImageJobByBatchIDForOwner(_ context.Context, _, _ int64, _ string) (*service.BatchImageJob, error) {
	return r.job, nil
}

func (r *stubItemContentURLRepo) GetBatchImageJobForDownload(_ context.Context, _, _ int64, _ string) (*service.BatchImageJob, error) {
	return r.job, nil
}

func (r *stubItemContentURLRepo) GetBatchImageItemForDownload(_ context.Context, _, _ string) (*service.BatchImageItem, error) {
	return r.item, nil
}

func (r *stubItemContentURLRepo) ListBatchImageItemsForDownload(_ context.Context, _ string, _ string, _ int) ([]*service.BatchImageItem, error) {
	if r.item == nil {
		return nil, nil
	}
	return []*service.BatchImageItem{r.item}, nil
}

func (r *stubItemContentURLRepo) MarkBatchImageDownloaded(_ context.Context, _ string, _ time.Time) error {
	r.markedCount++
	return nil
}

type stubHandlerDeliveryStore struct {
	signedURL string
	lastTTL   time.Duration
	headErr   error
}

func (s *stubHandlerDeliveryStore) PresignPut(_ context.Context, _ string, _ time.Duration) (string, error) {
	return "", nil
}

func (s *stubHandlerDeliveryStore) PresignGet(_ context.Context, _, _ string, ttl time.Duration) (string, error) {
	s.lastTTL = ttl
	return s.signedURL, nil
}

func (s *stubHandlerDeliveryStore) Head(_ context.Context, _ string) (int64, string, error) {
	return 0, "", s.headErr
}

func (s *stubHandlerDeliveryStore) Delete(_ context.Context, _ []string) error {
	return nil
}

func TestBatchImageHandler_ItemContentURL(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const batchID = "imgbatch_0123456789abcdef0123456789abcdef"
	apiKeyID := int64(2)
	marker := "cos-upscaled:v1"
	mime := "image/png"
	ext := "png"
	repo := &stubItemContentURLRepo{
		job: &service.BatchImageJob{
			BatchID:      batchID,
			UserID:       1,
			APIKeyID:     &apiKeyID,
			Status:       service.BatchImageJobStatusCompleted,
			SuccessCount: 1,
			ItemCount:    1,
		},
		item: &service.BatchImageItem{
			JobID:                batchID,
			CustomID:             "hero",
			Status:               service.BatchImageItemStatusSuccess,
			ProviderSourceObject: &marker,
			MimeType:             &mime,
			FileExtension:        &ext,
			ImageCount:           1,
		},
	}
	store := &stubHandlerDeliveryStore{
		signedURL: "https://image-1309919944.cos.ap-shanghai.myqcloud.com/hero.png?X-Amz-Signature=sig",
	}
	cfg := &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryCOSBucket:          "image-1309919944",
		DeliveryCOSEndpoint:        "https://cos.ap-shanghai.myqcloud.com",
		DeliveryEnabled:            true,
		DeliveryDownloadTTLSeconds: 600,
		DeliveryCOSPrefix:          "sub2-batch-image/prod/",
	}}
	h := &BatchImageHandler{
		service:  &service.BatchImagePublicService{Repo: repo},
		download: &service.BatchImageDownloadService{Repo: repo, DeliveryStore: store, Config: cfg},
	}

	t.Run("sets no-store headers, clamps credential expiry, and skips download_completed", func(t *testing.T) {
		keyExp := time.Now().Add(40 * time.Second)
		subExp := time.Now().Add(25 * time.Second)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/batches/"+batchID+"/items/hero/direct?image_index=0", nil)
		c.Params = gin.Params{{Key: "id", Value: batchID}, {Key: "custom_id", Value: "hero"}}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: apiKeyID, UserID: 1, ExpiresAt: &keyExp})
		c.Set(string(middleware.ContextKeySubscription), &service.UserSubscription{ID: 9, ExpiresAt: subExp})

		h.ItemContentURL(c)

		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
		require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
		require.Zero(t, repo.markedCount)
		require.LessOrEqual(t, store.lastTTL, 25*time.Second)
		require.GreaterOrEqual(t, store.lastTTL, 20*time.Second)

		var payload service.BatchImageContentURL
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.True(t, payload.Direct)
		require.Equal(t, store.signedURL, payload.URL)
		require.Equal(t, "image/png", payload.ContentType)
	})

	t.Run("invalid image_index returns 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/batches/"+batchID+"/items/hero/direct?image_index=bad", nil)
		c.Params = gin.Params{{Key: "id", Value: batchID}, {Key: "custom_id", Value: "hero"}}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: apiKeyID, UserID: 1})

		h.ItemContentURL(c)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("canceled request on ResultFiles returns 499 instead of 500", func(t *testing.T) {
		archiveMarker := "cos-jsonl:v1:1"
		archiveRepo := &stubItemContentURLRepo{
			job: &service.BatchImageJob{
				BatchID:      batchID,
				UserID:       1,
				APIKeyID:     &apiKeyID,
				Status:       service.BatchImageJobStatusCompleted,
				SuccessCount: 1,
				ItemCount:    2,
			},
			item: &service.BatchImageItem{
				JobID:                batchID,
				CustomID:             "hero",
				Status:               service.BatchImageItemStatusResultAvailable,
				ProviderSourceObject: &archiveMarker,
				ImageCount:           1,
			},
		}
		cancelStore := &stubHandlerDeliveryStore{headErr: context.Canceled}
		cancelHandler := &BatchImageHandler{
			service:  &service.BatchImagePublicService{Repo: archiveRepo},
			download: &service.BatchImageDownloadService{Repo: archiveRepo, DeliveryStore: cancelStore, Config: cfg},
		}
		reqCtx, cancel := context.WithCancel(context.Background())
		cancel()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/batches/"+batchID+"/result-files", nil).WithContext(reqCtx)
		c.Params = gin.Params{{Key: "id", Value: batchID}}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: apiKeyID, UserID: 1})

		cancelHandler.ResultFiles(c)
		require.Equal(t, 499, w.Code)
	})
}
