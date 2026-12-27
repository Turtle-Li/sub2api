package repository

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestBillingCacheDeductRejectsConcurrentStaleRefill(t *testing.T) {
	for _, hit := range []bool{true, false} {
		name := "miss"
		if hit {
			name = "hit"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			defer func() { _ = client.Close() }()
			c := &billingCache{rdb: client}
			const id = 74
			old, err := c.CaptureBalanceCacheFence(ctx, id)
			require.NoError(t, err)
			require.NoError(t, client.Set(ctx, billingBalanceV2FenceKey(id), "old", time.Minute).Err())
			if hit {
				for _, key := range []string{billingBalanceKey(id), billingBalanceV2Key(id)} {
					require.NoError(t, client.Set(ctx, key, "23.75", time.Minute).Err())
				}
			}
			read, refill := make(chan struct{}), make(chan struct{})
			type result struct {
				ok  bool
				err error
			}
			done := make(chan result, 1)
			go func() {
				snapshot := 23.75
				close(read)
				select {
				case <-refill:
				case <-ctx.Done():
					return
				}
				ok, e := c.SetUserBalanceIfFence(ctx, id, snapshot, old)
				done <- result{ok, e}
			}()
			<-read
			require.NoError(t, c.DeductUserBalance(ctx, id, 3.25))
			close(refill)
			r := <-done
			require.NoError(t, r.err)
			require.False(t, r.ok)
			for _, key := range []string{billingBalanceFenceKey(id), billingBalanceV2FenceKey(id)} {
				generation, err := client.Get(ctx, key).Result()
				require.NoError(t, err)
				require.NotEqual(t, old, generation)
				require.NotEqual(t, "old", generation)
				require.Equal(t, billingBalanceFenceTTL, server.TTL(key))
			}
			for _, key := range []string{billingBalanceKey(id), billingBalanceV2Key(id)} {
				if hit {
					require.Equal(t, "20.5", client.Get(ctx, key).Val())
					require.Equal(t, time.Minute, server.TTL(key))
				} else {
					require.False(t, server.Exists(key))
				}
			}
		})
	}
}
