package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type pinTestAdminService struct {
	*stubAdminService

	setPinnedID    int64
	setPinnedValue bool
	setPinnedErr   error

	batchIDs    []int64
	batchPinned bool
	batchResult *service.BatchPinAccountsResult
	batchErr    error
}

func (s *pinTestAdminService) SetAccountPinned(_ context.Context, id int64, pinned bool) (*service.Account, error) {
	s.setPinnedID = id
	s.setPinnedValue = pinned
	if s.setPinnedErr != nil {
		return nil, s.setPinnedErr
	}
	acc := &service.Account{
		ID:       id,
		Name:     "openai-real",
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeOAuth,
		Status:   service.StatusActive,
	}
	if pinned {
		acc.Extra = map[string]any{service.AccountPinnedAtExtraKey: "2026-12-19T09:00:00.000000000Z"}
	}
	return acc, nil
}

func (s *pinTestAdminService) BatchSetAccountsPinned(_ context.Context, ids []int64, pinned bool) (*service.BatchPinAccountsResult, error) {
	s.batchIDs = append([]int64(nil), ids...)
	s.batchPinned = pinned
	if s.batchErr != nil {
		return nil, s.batchErr
	}
	if s.batchResult != nil {
		return s.batchResult, nil
	}
	return &service.BatchPinAccountsResult{
		Success:    len(ids),
		SuccessIDs: append([]int64(nil), ids...),
		FailedIDs:  []int64{},
	}, nil
}

func setupAccountPinRouter(adminSvc *pinTestAdminService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewAccountHandler(adminSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router.PUT("/api/v1/admin/accounts/:id/pin", handler.SetPinned)
	router.POST("/api/v1/admin/accounts/batch-pin", handler.BatchSetPinned)
	return router
}

func TestAccountHandler_SetPinned(t *testing.T) {
	t.Run("pins and unpins account", func(t *testing.T) {
		svc := &pinTestAdminService{stubAdminService: newStubAdminService()}
		router := setupAccountPinRouter(svc)

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/accounts/42/pin", bytes.NewBufferString(`{"pinned":true}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, int64(42), svc.setPinnedID)
		require.True(t, svc.setPinnedValue)

		var payload struct {
			Data struct {
				ID       int64   `json:"id"`
				Pinned   bool    `json:"pinned"`
				PinnedAt *string `json:"pinned_at"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		require.Equal(t, int64(42), payload.Data.ID)
		require.True(t, payload.Data.Pinned)
		require.NotNil(t, payload.Data.PinnedAt)

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/accounts/42/pin", bytes.NewBufferString(`{"pinned":false}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.False(t, svc.setPinnedValue)
	})

	t.Run("validates id, payload, and not found", func(t *testing.T) {
		svc := &pinTestAdminService{stubAdminService: newStubAdminService()}
		router := setupAccountPinRouter(svc)

		for _, tc := range []struct {
			path string
			body string
			code int
		}{
			{path: "/api/v1/admin/accounts/abc/pin", body: `{"pinned":true}`, code: http.StatusBadRequest},
			{path: "/api/v1/admin/accounts/0/pin", body: `{"pinned":true}`, code: http.StatusBadRequest},
			{path: "/api/v1/admin/accounts/42/pin", body: `{}`, code: http.StatusBadRequest},
		} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.code, rec.Code)
		}

		svc.setPinnedErr = service.ErrAccountNotFound
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/accounts/404/pin", bytes.NewBufferString(`{"pinned":true}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code)
	})
}

func TestAccountHandler_BatchSetPinned(t *testing.T) {
	t.Run("deduplicates valid ids and returns service result", func(t *testing.T) {
		svc := &pinTestAdminService{
			stubAdminService: newStubAdminService(),
			batchResult: &service.BatchPinAccountsResult{
				Success:    2,
				Failed:     1,
				SuccessIDs: []int64{5, 3},
				FailedIDs:  []int64{9},
				Errors:     []service.BatchPinAccountError{{AccountID: 9, Error: "account not found"}},
			},
		}
		router := setupAccountPinRouter(svc)

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/admin/accounts/batch-pin",
			bytes.NewBufferString(`{"account_ids":[5,3,5,0,-2,9],"pinned":true}`),
		)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, []int64{3, 5, 9}, svc.batchIDs)
		require.True(t, svc.batchPinned)

		var payload struct {
			Data service.BatchPinAccountsResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		require.Equal(t, 2, payload.Data.Success)
		require.Equal(t, 1, payload.Data.Failed)
		require.Equal(t, []int64{5, 3}, payload.Data.SuccessIDs)
		require.Equal(t, []int64{9}, payload.Data.FailedIDs)
	})

	t.Run("rejects missing pinned or empty account_ids", func(t *testing.T) {
		svc := &pinTestAdminService{stubAdminService: newStubAdminService()}
		router := setupAccountPinRouter(svc)

		for _, body := range []string{
			`{"account_ids":[1]}`,
			`{"account_ids":[],"pinned":true}`,
			`{"account_ids":[0,-1],"pinned":true}`,
		} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/batch-pin", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code)
		}
	})
}
