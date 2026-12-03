//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type stubVideoListRepo struct {
	service.APIKeyRepository
	jobs []service.VideoStudioJob
}

func (r *stubVideoListRepo) RecordVideoStudioDuration(context.Context, service.VideoStudioJob, int64) error {
	return nil
}
func (r *stubVideoListRepo) VideoStudioCatalogueGroups(context.Context, int64, int64, []int64) ([]service.VideoStudioCatalogueGroup, error) {
	return nil, nil
}
func (r *stubVideoListRepo) VideoStudioGroupIDs(context.Context, int64) ([]int64, error) {
	return nil, nil
}
func (r *stubVideoListRepo) ClaimVideoStudioJob(context.Context, service.VideoStudioJob) (bool, error) {
	return false, nil
}
func (r *stubVideoListRepo) FindVideoStudioJob(context.Context, int64, string) (service.VideoStudioJob, error) {
	return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
}
func (r *stubVideoListRepo) UpdateVideoStudioJob(context.Context, int64, string, string, string, bool) error {
	return nil
}
func (r *stubVideoListRepo) ListVideoStudioJobs(_ context.Context, _ int64, cursor string, limit int) ([]service.VideoStudioJob, error) {
	start := 0
	if cursor != "" {
		for i, job := range r.jobs {
			if job.ID == cursor {
				start = i + 1
				break
			}
		}
	}
	if start >= len(r.jobs) {
		return []service.VideoStudioJob{}, nil
	}
	end := start + limit
	if end > len(r.jobs) {
		end = len(r.jobs)
	}
	out := make([]service.VideoStudioJob, end-start)
	copy(out, r.jobs[start:end])
	return out, nil
}

func TestVideoStudioList_StatusFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now()
	freshID := uuid.NewString()
	apiJobID := uuid.NewString()
	expiredID1 := uuid.NewString()
	expiredID2 := uuid.NewString()
	olderFreshID := uuid.NewString()

	repo := &stubVideoListRepo{
		jobs: []service.VideoStudioJob{
			{ID: freshID, UserID: 7, KeyID: 0, GroupID: 46, Model: service.GoodPutH3Model, Status: "completed", Receipt: "gpv_fresh", CreatedAt: now.Add(-2 * time.Hour)},
			{ID: apiJobID, UserID: 7, KeyID: 88, GroupID: 46, Model: service.GoodPutH3Model, Status: "completed", Receipt: "gpv_api_fresh", CreatedAt: now.Add(-3 * time.Hour)},
			{ID: expiredID1, UserID: 7, KeyID: 0, GroupID: 46, Model: service.GoodPutH3Model, Status: "completed", Receipt: "gpv_old1", CreatedAt: now.Add(-36 * time.Hour)},
			{ID: expiredID2, UserID: 7, KeyID: 0, GroupID: 46, Model: service.KlingVideoModel, Status: "completed", Receipt: "vjob_0123456789abcdef0123456789abcdef", CreatedAt: now.Add(-20 * time.Hour)},
			{ID: olderFreshID, UserID: 7, KeyID: 0, GroupID: 46, Model: service.GoodPutH3Model, Status: "failed", Receipt: "", CreatedAt: now.Add(-48 * time.Hour)},
		},
	}
	keys := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, nil)
	h := &OpenAIGatewayHandler{
		apiKeyService:  keys,
		gatewayService: &service.OpenAIGatewayService{},
	}

	r := gin.New()
	r.GET("/jobs", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		h.VideoStudioList(c)
	})

	getIDs := func(query string) (int, []string, string) {
		req := httptest.NewRequest(http.MethodGet, "/jobs"+query, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			return w.Code, nil, ""
		}
		var resp struct {
			Data struct {
				Items      []service.VideoStudioJob `json:"items"`
				NextCursor string                   `json:"next_cursor"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		ids := make([]string, 0, len(resp.Data.Items))
		for _, item := range resp.Data.Items {
			ids = append(ids, item.ID)
		}
		return w.Code, ids, resp.Data.NextCursor
	}

	code, ids, next := getIDs("?status=current")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []string{freshID, apiJobID, olderFreshID}, ids)
	require.Empty(t, next)

	code, ids, next = getIDs("?status=current&scope=wallet")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []string{freshID, olderFreshID}, ids)
	require.Empty(t, next)

	code, ids, next = getIDs("?status=expired&scope=wallet")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []string{expiredID1, expiredID2}, ids)
	require.Empty(t, next)

	code, ids, _ = getIDs("")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []string{freshID, apiJobID, expiredID1, expiredID2, olderFreshID}, ids)

	code, _, _ = getIDs("?status=invalid")
	require.Equal(t, http.StatusBadRequest, code)

	code, _, _ = getIDs("?scope=invalid")
	require.Equal(t, http.StatusBadRequest, code)
}
