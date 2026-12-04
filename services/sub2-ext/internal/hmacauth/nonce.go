package hmacauth

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PGNonceStore struct{ Pool *pgxpool.Pool }

func (s PGNonceStore) Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return false, errors.New("nonce TTL must be positive")
	}
	tag, err := s.Pool.Exec(ctx, `INSERT INTO ext_internal_nonces (service,nonce,expires_at)
 VALUES ($1,$2,clock_timestamp()+($3 * interval '1 microsecond'))
 ON CONFLICT (service,nonce) DO UPDATE SET expires_at=clock_timestamp()+($3 * interval '1 microsecond')
 WHERE ext_internal_nonces.expires_at <= clock_timestamp()`, service, nonce, ttl.Microseconds())
	return tag.RowsAffected() == 1, err
}

func (s PGNonceStore) Clean(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM ext_internal_nonces WHERE expires_at <= statement_timestamp()`)
	return tag.RowsAffected(), err
}

func (s PGNonceStore) RunCleanup(ctx context.Context, onError func(error)) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanup, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, err := s.Clean(cleanup)
			cancel()
			if err != nil && ctx.Err() == nil && onError != nil {
				onError(err)
			}
		}
	}
}

type nonceKey struct{ service, nonce string }
type MemNonceStore struct {
	mu      sync.Mutex
	entries map[nonceKey]time.Time
	Now     func() time.Time
}

func (s *MemNonceStore) Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if ttl <= 0 {
		return false, errors.New("nonce TTL must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[nonceKey]time.Time)
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	k := nonceKey{service, nonce}
	if now.Before(s.entries[k]) {
		return false, nil
	}
	s.entries[k] = now.Add(ttl)
	return true, nil
}
