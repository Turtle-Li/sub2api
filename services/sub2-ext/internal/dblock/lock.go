package dblock

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrLockLost = errors.New("PostgreSQL advisory lock lost")

// AdvisoryLock acquires a dedicated session. The caller must stop work when Work is canceled and call Release.
// Every session operation after acquisition belongs to the monitor; Release never races a query.
func AdvisoryLock(ctx context.Context, pool *pgxpool.Pool, key int64, heartbeat time.Duration) (*Lease, bool, error) {
	if heartbeat <= 0 {
		heartbeat = 15 * time.Second
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	var acquired bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&acquired); err != nil {
		discard(conn)
		return nil, false, err
	}
	if !acquired {
		conn.Release()
		return nil, false, nil
	}
	work, cancel := context.WithCancelCause(ctx)
	l := &Lease{Work: work, cancel: cancel, done: make(chan struct{})}
	go l.monitor(conn, key, heartbeat)
	return l, true, nil
}

type Lease struct {
	Work   context.Context
	cancel context.CancelCauseFunc
	done   chan struct{}
}

func (l *Lease) Release() { l.cancel(context.Canceled); <-l.done }

func (l *Lease) monitor(conn *pgxpool.Conn, key int64, heartbeat time.Duration) {
	defer close(l.done)
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-l.Work.Done():
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			var unlocked bool
			err := conn.QueryRow(ctx, `SELECT pg_advisory_unlock($1)`, key).Scan(&unlocked)
			cancel()
			if err == nil && unlocked {
				conn.Release()
			} else {
				discard(conn)
			}
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(l.Work, 3*time.Second)
			var healthy bool
			err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks
    WHERE locktype='advisory' AND pid=pg_backend_pid() AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
    AND classid::bigint=$1 AND objid::bigint=$2 AND objsubid=1 AND mode='ExclusiveLock' AND granted)`, int64(uint32(uint64(key)>>32)), int64(uint32(key))).Scan(&healthy)
			cancel()
			if err != nil || !healthy {
				l.cancel(ErrLockLost)
				discard(conn)
				return
			}
		}
	}
}

func discard(c *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.Hijack().Close(ctx)
}

func TryAdvisoryXactLock(ctx context.Context, tx pgx.Tx, key int64) (bool, error) {
	var acquired bool
	err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, key).Scan(&acquired)
	return acquired, err
}
