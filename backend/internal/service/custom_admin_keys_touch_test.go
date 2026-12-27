package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type adminTouchRepo struct {
	ScopedAdminKeyRepository
	item           ScopedAdminKey
	reads, touches int
	touchErr       error
}

func (r *adminTouchRepo) GetScopedAdminKey(context.Context, string) (*ScopedAdminKey, error) {
	r.reads++
	copy := r.item
	return &copy, nil
}
func (r *adminTouchRepo) TouchScopedAdminKey(_ context.Context, _, _ string, _ time.Time, ip string, now time.Time) error {
	r.touches++
	if r.touchErr == nil {
		r.item.LastUsedAt = &now
		r.item.LastUsedIP = ip
	}
	return r.touchErr
}

func TestCustomAdminKeyDebouncesOnlyTelemetry(t *testing.T) {
	repo := &adminTouchRepo{}
	repo.item.ID = "abcdef012345abcdef012345"
	repo.item.Enabled = true
	key, hash, err := generateScopedAdminKey(repo.item.ID)
	require.NoError(t, err)
	repo.item.Hash = hash
	s := &SettingService{scopedAdminKeyRepo: repo}
	check := func(ip string, touches int, wantErr error) {
		t.Helper()
		_, err := s.AuthenticateScopedAdminKey(context.Background(), key, ip)
		require.ErrorIs(t, err, wantErr)
		require.Equal(t, touches, repo.touches)
	}
	check("192.0.2.1", 1, nil)
	check("192.0.2.1", 1, nil)
	check("192.0.2.2", 2, nil)
	stale := time.Now().Add(-61 * time.Second)
	repo.item.LastUsedAt = &stale
	check("192.0.2.2", 3, nil)
	repo.item.AllowedIPs = []string{"192.0.2.1"}
	check("192.0.2.2", 3, ErrScopedAdminKeyInvalid)
	repo.touchErr = errors.New("store unavailable")
	check("192.0.2.1", 4, nil)
	repo.touchErr = ErrScopedAdminKeyNotFound
	check("192.0.2.1", 5, ErrScopedAdminKeyInvalid)
	repo.item.AllowedIPs = nil
	repo.item.ExpiresAt = &stale
	check("192.0.2.2", 5, ErrScopedAdminKeyInvalid)
	repo.item.ExpiresAt = nil
	repo.item.RevokedAt = &stale
	check("192.0.2.2", 5, ErrScopedAdminKeyInvalid)
	require.Equal(t, 9, repo.reads)
}
