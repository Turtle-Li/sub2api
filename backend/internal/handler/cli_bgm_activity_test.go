package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type captureMediaActivityRepo struct {
	mu      sync.Mutex
	inserts []service.MediaActivityEntry
}

func (c *captureMediaActivityRepo) InsertBatch(_ context.Context, entries []service.MediaActivityEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inserts = append(c.inserts, entries...)
	return nil
}

func (c *captureMediaActivityRepo) UpdateTerminalBatch(context.Context, []service.MediaActivityTerminalUpdate) ([]service.MediaActivityHourlyDelta, error) {
	return nil, nil
}

func (c *captureMediaActivityRepo) UpsertHourlyBatch(context.Context, []service.MediaActivityHourlyDelta) error {
	return nil
}

func (c *captureMediaActivityRepo) List(context.Context, service.MediaActivityListFilter) (*service.MediaActivityListResult, error) {
	return &service.MediaActivityListResult{}, nil
}

func (c *captureMediaActivityRepo) Stats(context.Context, service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
	return &service.MediaActivityStats{}, nil
}

func (c *captureMediaActivityRepo) GetDetail(context.Context, time.Time, int64, *int64, bool) (*service.MediaActivityEntry, error) {
	return nil, nil
}

func (c *captureMediaActivityRepo) ReconcileOpenBatch(context.Context, time.Duration, int) (int, error) {
	return 0, nil
}

func (c *captureMediaActivityRepo) MaintainPartitions(context.Context, time.Time, int) error {
	return nil
}

func TestCLIMediaActivityMiddlewareBGMSyncAndAsyncBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("sync spare-pool BGM records charged_amount, currency, succeeded status, and finished_at", func(t *testing.T) {
		repo := &captureMediaActivityRepo{}
		rec := service.NewMediaActivityRecorder(repo)
		t.Cleanup(func() { service.SetGlobalMediaActivityRecorder(nil) })

		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set("cli_oauth_principal", &service.CLIPrincipal{
				User:  &service.User{ID: 89},
				Grant: &service.CLIOAuthGrant{ID: "grant-bgm-1"},
			})
			c.Next()
		})
		r.POST("/api/v1/cli/v1/audio/bgm", CLIMediaActivityMiddleware(), func(c *gin.Context) {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				hold := 0.42
				charged := 0.42
				m.Model = "suno-v6"
				m.ResourceID = "a88f0938-699f-4c60-8d4f-b021bc8a0d9b"
				m.OperationID = "op-spare-1"
				m.Currency = "CNY"
				m.HoldAmount = &hold
				m.ChargedAmount = &charged
				m.Status = service.MediaActivityStatusSucceeded
			})
			c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"id": "a88f0938-699f-4c60-8d4f-b021bc8a0d9b", "status": "completed"}})
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/audio/bgm", bytes.NewBufferString(`{"model":"suno-v6","instrumental":true}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)

		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, rec.Stop(stopCtx))

		repo.mu.Lock()
		defer repo.mu.Unlock()
		require.Len(t, repo.inserts, 1)
		got := repo.inserts[0]
		require.Equal(t, service.MediaActivityOpBGM, got.Operation)
		require.Equal(t, service.MediaActivityStatusSucceeded, got.Status)
		require.NotNil(t, got.FinishedAt)
		require.NotNil(t, got.HoldAmount)
		require.InDelta(t, 0.42, *got.HoldAmount, 1e-9)
		require.NotNil(t, got.ChargedAmount)
		require.InDelta(t, 0.42, *got.ChargedAmount, 1e-9)
		require.Equal(t, "CNY", got.Currency)
	})

	t.Run("async BGM submit records hold_amount and currency while staying in_progress", func(t *testing.T) {
		repo := &captureMediaActivityRepo{}
		rec := service.NewMediaActivityRecorder(repo)
		t.Cleanup(func() { service.SetGlobalMediaActivityRecorder(nil) })

		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set("cli_oauth_principal", &service.CLIPrincipal{
				User:  &service.User{ID: 89},
				Grant: &service.CLIOAuthGrant{ID: "grant-bgm-2"},
			})
			c.Next()
		})
		r.POST("/api/v1/cli/v1/audio/bgm", CLIMediaActivityMiddleware(), func(c *gin.Context) {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				hold := 0.42
				m.Model = "suno-v6"
				m.ResourceID = "30720a30-c584-452b-8ed2-e7106c003ec9"
				m.OperationID = "op-async-1"
				m.Currency = "CNY"
				m.HoldAmount = &hold
			})
			c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"id": "30720a30-c584-452b-8ed2-e7106c003ec9", "status": "processing"}})
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/audio/bgm", bytes.NewBufferString(`{"model":"suno-v6","instrumental":true}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)

		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, rec.Stop(stopCtx))

		repo.mu.Lock()
		defer repo.mu.Unlock()
		require.Len(t, repo.inserts, 1)
		got := repo.inserts[0]
		require.Equal(t, service.MediaActivityOpBGM, got.Operation)
		require.Equal(t, service.MediaActivityStatusInProgress, got.Status)
		require.Nil(t, got.FinishedAt)
		require.NotNil(t, got.HoldAmount)
		require.InDelta(t, 0.42, *got.HoldAmount, 1e-9)
		require.Nil(t, got.ChargedAmount)
		require.Equal(t, "CNY", got.Currency)
	})
}
