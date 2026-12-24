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
	"github.com/stretchr/testify/require"
)

type fakeMediaActivityRepo struct {
	detail  *service.MediaActivityEntry
	listFn  func(context.Context, service.MediaActivityListFilter) (*service.MediaActivityListResult, error)
	statsFn func(context.Context, service.MediaActivityListFilter) (*service.MediaActivityStats, error)
}

func (f *fakeMediaActivityRepo) InsertBatch(context.Context, []service.MediaActivityEntry) error {
	return nil
}
func (f *fakeMediaActivityRepo) UpdateTerminalBatch(context.Context, []service.MediaActivityTerminalUpdate) ([]service.MediaActivityHourlyDelta, error) {
	return nil, nil
}
func (f *fakeMediaActivityRepo) UpsertHourlyBatch(context.Context, []service.MediaActivityHourlyDelta) error {
	return nil
}
func (f *fakeMediaActivityRepo) List(ctx context.Context, filter service.MediaActivityListFilter) (*service.MediaActivityListResult, error) {
	if f.listFn != nil {
		return f.listFn(ctx, filter)
	}
	return &service.MediaActivityListResult{Items: []service.MediaActivityEntry{}}, nil
}
func (f *fakeMediaActivityRepo) Stats(ctx context.Context, filter service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
	if f.statsFn != nil {
		return f.statsFn(ctx, filter)
	}
	return &service.MediaActivityStats{ByOperation: []service.MediaActivityOpBreakdown{}, TopErrorCodes: []service.MediaActivityErrorBucket{}}, nil
}
func (f *fakeMediaActivityRepo) GetDetail(context.Context, time.Time, int64, *int64, bool) (*service.MediaActivityEntry, error) {
	return f.detail, nil
}

func TestMediaActivityDigitalHumanAdminProbeAndUserRedaction(t *testing.T) {
	d := &service.MediaActivityDigitalHumanDispatch{JobID: "internal", Tier: service.DigitalHumanTierA1, Seconds: 9, State: "pending", ActiveProvider: "colab_l4", ExternalJobID: "upstream1", FallbackTrace: []service.MediaActivityDigitalHumanAttempt{{Provider: "modal", Status: "skipped"}}}
	e := service.MediaActivityEntry{ID: 1, OpLabel: "digital_human", DigitalHumanDispatch: d}
	repo := &fakeMediaActivityRepo{detail: &e, listFn: func(context.Context, service.MediaActivityListFilter) (*service.MediaActivityListResult, error) {
		return &service.MediaActivityListResult{Items: []service.MediaActivityEntry{e}}, nil
	}}
	h := NewMediaActivityHandler(repo)
	calls := 0
	h.SetDigitalHumanRuntimeProbe(func(ctx context.Context, id string) *service.DigitalHumanColabLiveStatus {
		calls++
		require.Equal(t, "internal", id)
		deadline, _ := ctx.Deadline()
		require.LessOrEqual(t, time.Until(deadline), 1500*time.Millisecond)
		return &service.DigitalHumanColabLiveStatus{GPUName: "NVIDIA L4", WorkerName: "secret-worker", Stage: "inference"}
	})
	r := gin.New()
	r.GET("/admin", h.AdminList)
	r.GET("/admin/:id", h.AdminDetail)
	r.GET("/user", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 77})
		h.UserList(c)
	})
	get := func(path string) string {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 200, w.Code)
		return w.Body.String()
	}
	require.Contains(t, get("/admin"), "digital_human_dispatch")
	require.Zero(t, calls)
	detail := get("/admin/1")
	for _, s := range []string{"NVIDIA L4", "secret-worker", "upstream1", "inference", "fallback_trace", `"estimated_sec":1230`} {
		require.Contains(t, detail, s)
	}
	get("/admin/1")
	d.GPUConfirmed = false
	d.State = "review"
	get("/admin/1")
	d.State = "pending"
	d.ActiveProvider = "modal"
	get("/admin/1")
	require.Equal(t, 1, calls)
	user := get("/user")
	require.Contains(t, user, "digital_human")
	for _, s := range []string{"digital_human_dispatch", "secret-worker", "upstream1", "modal", "estimated_sec"} {
		require.NotContains(t, user, s)
	}
}
func (f *fakeMediaActivityRepo) ReconcileOpenBatch(context.Context, time.Duration, int) (int, error) {
	return 0, nil
}
func (f *fakeMediaActivityRepo) MaintainPartitions(context.Context, time.Time, int) error {
	return nil
}

func TestMediaActivityHandler_EnforcesTimeRangeAndUserScope(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var seenFilter service.MediaActivityListFilter
	repo := &fakeMediaActivityRepo{
		listFn: func(_ context.Context, filter service.MediaActivityListFilter) (*service.MediaActivityListResult, error) {
			seenFilter = filter
			return &service.MediaActivityListResult{Items: []service.MediaActivityEntry{}}, nil
		},
	}
	h := NewMediaActivityHandler(repo)

	r := gin.New()
	r.GET("/admin/media-activity", h.AdminList)
	r.GET("/usage/media-activity", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 77})
		h.UserList(c)
	})

	// Reject > 30 day window.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/media-activity?start=2026-01-01&end=2026-03-01", nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)

	// User endpoint ignores any user_id query param and always forces session UserID.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/usage/media-activity?user_id=999&operation=bgm&limit=20", nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, seenFilter.UserID)
	require.Equal(t, int64(77), *seenFilter.UserID)
	require.False(t, seenFilter.AdminView)
	require.NotNil(t, seenFilter.Operation)
	require.Equal(t, service.MediaActivityOpBGM, *seenFilter.Operation)
}

func TestMediaActivityHandler_StatsDegradesGracefullyOnError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &fakeMediaActivityRepo{
		statsFn: func(context.Context, service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
			return nil, context.DeadlineExceeded
		},
	}
	h := NewMediaActivityHandler(repo)
	r := gin.New()
	r.GET("/admin/media-activity/stats", h.AdminStats)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/media-activity/stats", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Data service.MediaActivityStats `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.True(t, body.Data.Degraded)
}

func TestMediaActivityHandler_UserEndpointsStripInternalFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	teamID := int64(7)
	repo := &fakeMediaActivityRepo{
		listFn: func(context.Context, service.MediaActivityListFilter) (*service.MediaActivityListResult, error) {
			return &service.MediaActivityListResult{
				Items: []service.MediaActivityEntry{
					{
						ID:          101,
						UserID:      77,
						UserEmail:   "secret@example.com",
						Username:    "alice",
						TeamID:      &teamID,
						TeamName:    "Design Team",
						WalletScope: "team",
						GrantID:     "grant_full_secret_1234",
						DeviceName:  "MacBook-Pro-M4",
						OperationID: "op_internal_hash",
						ResourceID:  "img_job_9921a",
						HTTPStatus:  402,
						ErrorCode:   "TEAM_BALANCE_INSUFFICIENT",
						ErrorDetail: "internal sql detail stack",
					},
				},
			}, nil
		},
		statsFn: func(context.Context, service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
			return &service.MediaActivityStats{
				TotalRequests: 5,
				ByOperation:   []service.MediaActivityOpBreakdown{},
				TopErrorCodes: []service.MediaActivityErrorBucket{{ErrorCode: "INTERNAL_ERR", Count: 2}},
			}, nil
		},
	}
	h := NewMediaActivityHandler(repo)
	r := gin.New()
	r.GET("/usage/media-activity", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 77})
		h.UserList(c)
	})
	r.GET("/usage/media-activity/stats", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 77})
		h.UserStats(c)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/usage/media-activity", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var listResp struct {
		Data service.MediaActivityListResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listResp))
	require.Len(t, listResp.Data.Items, 1)
	it := listResp.Data.Items[0]
	require.Equal(t, "MacBook-Pro-M4", it.DeviceName)
	require.Equal(t, "Design Team", it.TeamName)
	require.Equal(t, "team", it.WalletScope)
	require.Equal(t, "img_job_9921a", it.ResourceID)
	require.NotEmpty(t, it.UserErrorHint)
	require.Empty(t, it.ErrorDetail)
	require.Empty(t, it.ErrorCode)
	require.Zero(t, it.HTTPStatus)
	require.Empty(t, it.OperationID)
	require.Empty(t, it.GrantID)
	require.Nil(t, it.TeamID)
	require.Empty(t, it.UserEmail)
	require.Empty(t, it.Username)

	wStats := httptest.NewRecorder()
	r.ServeHTTP(wStats, httptest.NewRequest(http.MethodGet, "/usage/media-activity/stats", nil))
	require.Equal(t, http.StatusOK, wStats.Code)
	var statsResp struct {
		Data service.MediaActivityStats `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wStats.Body.Bytes(), &statsResp))
	require.Empty(t, statsResp.Data.TopErrorCodes)
}
