package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestImageTaskStoreRoundTripAndTTL(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	store := NewImageTaskStore(rdb)
	task := &service.ImageTaskRecord{
		ID:        "imgtask_123",
		UserID:    7,
		APIKeyID:  9,
		Status:    service.ImageTaskStatusProcessing,
		CreatedAt: 100,
		ExpiresAt: 200,
	}

	require.NoError(t, store.Save(context.Background(), task, 24*time.Hour))
	got, err := store.Get(context.Background(), task.ID)
	require.NoError(t, err)
	require.Equal(t, task, got)
	require.Equal(t, 24*time.Hour, mr.TTL(imageTaskKey(task.ID)))
}

func TestImageTaskStoreRetryCanPublishOnlyOneTerminalResult(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	store := NewImageTaskStore(rdb)
	svc := service.NewImageTaskServiceWithResultTTL(store, time.Hour, time.Minute, 10*time.Minute)
	owner := service.ImageTaskOwner{UserID: 9007199254740993, APIKeyID: 9}
	ctx := t.Context()
	task, err := svc.Create(ctx, owner)
	require.NoError(t, err)
	require.NoError(t, svc.MarkRetrying(ctx, task.ID, 2))
	before, err := store.Get(ctx, task.ID)
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusRetrying, before.Status)
	wrongGroup := *before
	wrongGroup.ExecutionGroupID++
	changed, err := store.CompareAndSwap(ctx, before, &wrongGroup, time.Hour)
	require.ErrorIs(t, err, service.ErrImageTaskUnavailable)
	require.False(t, changed)
	require.NoError(t, svc.MarkRetrying(ctx, task.ID, 3))
	require.NoError(t, svc.CompleteStored(ctx, task.ID, 200, []byte(`{"data":[{"url":"https://storage.test/result"}]}`)))
	changed, err = store.CompareAndSwap(ctx, before, before, time.Hour)
	require.NoError(t, err)
	require.False(t, changed)
	final, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusCompleted, final.Status)
	require.Equal(t, 3, final.Attempt)
	require.Equal(t, 10*time.Minute, mr.TTL(imageTaskKey(task.ID)))
}

func TestImageTaskStoreMissing(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	store := NewImageTaskStore(rdb)

	_, err := store.Get(context.Background(), "imgtask_missing")
	require.ErrorIs(t, err, service.ErrImageTaskNotFound)
}
