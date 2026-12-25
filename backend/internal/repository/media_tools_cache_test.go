package repository

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestMediaToolsQuotaCacheReserveRefundAndFailClosed(t *testing.T) {
	db := miniredis.RunT(t)
	now := time.Date(2026, 12, 26, 15, 58, 0, 0, time.UTC)
	db.SetTime(now)
	rdb := redis.NewClient(&redis.Options{Addr: db.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })

	cache := NewMediaToolsQuotaCache(rdb)
	require.NotNil(t, cache)
	require.Nil(t, NewMediaToolsQuotaCache(nil))

	ctx := context.Background()
	expireAt := now.Add(62 * time.Minute).Unix()
	minuteKey := "media_tools:rl:min:7:29972878"
	imgKey := "media_tools:quota:image:7:20261226"
	sttKey := "media_tools:quota:stt:7:20261226"

	n, err := cache.Reserve(ctx, minuteKey, imgKey, 2, 1, expireAt)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 62*time.Minute, db.TTL(imgKey))
	require.Equal(t, 90*time.Second, db.TTL(minuteKey))

	n, err = cache.Reserve(ctx, minuteKey, imgKey, 2, 1, expireAt)
	require.NoError(t, err)
	require.Equal(t, -2, n)

	n, err = cache.Reserve(ctx, minuteKey, sttKey, 2, 10, expireAt)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	n, err = cache.Reserve(ctx, minuteKey, sttKey, 2, 10, expireAt)
	require.NoError(t, err)
	require.Equal(t, -1, n)

	imgUsed, sttUsed, err := cache.GetUsed(ctx, imgKey, sttKey)
	require.NoError(t, err)
	require.Equal(t, 1, imgUsed)
	require.Equal(t, 1, sttUsed)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.NoError(t, cache.Refund(cancelled, imgKey))
	imgUsed, sttUsed, err = cache.GetUsed(ctx, imgKey, sttKey)
	require.NoError(t, err)
	require.Equal(t, 0, imgUsed)
	require.Equal(t, 1, sttUsed)

	// Refund never drops below 0 and never refunds burst counter.
	require.NoError(t, cache.Refund(ctx, imgKey))
	n, err = cache.Reserve(ctx, minuteKey, imgKey, 2, 1, expireAt)
	require.NoError(t, err)
	require.Equal(t, -1, n)

	// Atomic concurrent reservation enforces exact limit.
	var wg sync.WaitGroup
	var admitted atomic.Int32
	for range 50 {
		wg.Go(func() {
			got, rerr := cache.Reserve(ctx, "media_tools:rl:min:9:1", "media_tools:quota:image:9:20261226", 100, 20, expireAt)
			if rerr != nil {
				t.Errorf("unexpected error %v", rerr)
				return
			}
			if got > 0 {
				admitted.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 20, admitted.Load())

	// Fail closed when Redis is unreachable.
	db.Close()
	_, _, err = cache.GetUsed(ctx, imgKey, sttKey)
	require.Error(t, err)
	_, err = cache.Reserve(ctx, minuteKey, imgKey, 2, 1, expireAt)
	require.Error(t, err)
}
