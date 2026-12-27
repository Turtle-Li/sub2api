package service

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBillingCacheDeductSyncAsyncAndClosedQueueUseSameStore(t *testing.T) {
	cache := &billingCacheWorkerStub{}
	s := &BillingCacheService{cache: cache}
	s.startCacheWriteWorkers()
	t.Cleanup(s.Stop)
	require.NoError(t, s.DeductBalanceCache(t.Context(), 42, 1))
	s.QueueDeductBalance(42, 1)
	s.Stop()
	require.Equal(t, int64(2), atomic.LoadInt64(&cache.balanceUpdates))
	s.QueueDeductBalance(42, 1)
	require.Equal(t, int64(3), atomic.LoadInt64(&cache.balanceUpdates))
}
