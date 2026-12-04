package dblock

import (
	"context"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/stretchr/testify/require"
)

func TestAdvisoryLockExclusiveSessionAndLossPG(t *testing.T) {
	pool := testpg.Open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	key := int64(-4298020513)
	lease, claimed, err := AdvisoryLock(ctx, pool, key, 100*time.Millisecond)
	require.NoError(t, err)
	require.True(t, claimed)
	defer lease.Release()
	other, claimed, err := AdvisoryLock(ctx, pool, key, 100*time.Millisecond)
	require.NoError(t, err)
	require.False(t, claimed)
	require.Nil(t, other)
	keyBits := uint64(key)
	var pid int
	require.NoError(t, pool.QueryRow(ctx, `SELECT pid FROM pg_locks WHERE locktype='advisory' AND classid::bigint=$1 AND objid::bigint=$2 AND objsubid=1 AND mode='ExclusiveLock' AND granted`, int64(uint32(keyBits>>32)), int64(uint32(keyBits))).Scan(&pid))
	// Observe a completed heartbeat before simulating connection loss. This
	// also proves the high/low halves of the negative int64 matched pg_locks.
	require.Eventually(t, func() bool {
		var checked bool
		e := pool.QueryRow(ctx, `SELECT state='idle' AND query LIKE 'SELECT EXISTS (SELECT 1 FROM pg_locks%' FROM pg_stat_activity WHERE pid=$1`, pid).Scan(&checked)
		return e == nil && checked
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, lease.Work.Err())
	var terminated bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT pg_terminate_backend($1,5000)`, pid).Scan(&terminated))
	require.True(t, terminated)
	select {
	case <-lease.Work.Done():
		require.ErrorIs(t, context.Cause(lease.Work), ErrLockLost)
	case <-time.After(5 * time.Second):
		t.Fatal("work context not canceled after connection loss")
	}
	lease.Release()
	next, claimed, err := AdvisoryLock(ctx, pool, key, 100*time.Millisecond)
	require.NoError(t, err)
	require.True(t, claimed)
	next.Release()
}

func TestAdvisoryTransactionLockPG(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Open(t)
	a, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = a.Rollback(ctx) }()
	b, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = b.Rollback(ctx) }()
	ok, err := TryAdvisoryXactLock(ctx, a, 9920027)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = TryAdvisoryXactLock(ctx, b, 9920027)
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, a.Commit(ctx))
	ok, err = TryAdvisoryXactLock(ctx, b, 9920027)
	require.NoError(t, err)
	require.True(t, ok)
}
