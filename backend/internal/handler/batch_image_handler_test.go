//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
