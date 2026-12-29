//go:build unit

package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type studioPlainKeyRepoStub struct {
	*apiKeyRepoStub
	mu      sync.Mutex
	nextID  int64
	keys    []APIKey
	created int
}

func (s *studioPlainKeyRepoStub) ListAllByUserID(ctx context.Context, userID int64, filters APIKeyListFilters) ([]APIKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]APIKey, 0, len(s.keys))
	for _, k := range s.keys {
		if k.UserID != userID {
			continue
		}
		if filters.Status != "" && k.Status != filters.Status {
			continue
		}
		if filters.GroupID != nil && (k.GroupID == nil || *k.GroupID != *filters.GroupID) {
			continue
		}
		out = append(out, k)
	}
	return out, nil
}

func (s *studioPlainKeyRepoStub) ListByUserID(ctx context.Context, userID int64, params pagination.PaginationParams, filters APIKeyListFilters) ([]APIKey, *pagination.PaginationResult, error) {
	items, err := s.ListAllByUserID(ctx, userID, filters)
	return items, &pagination.PaginationResult{Total: int64(len(items)), Page: 1, PageSize: len(items)}, err
}

func (s *studioPlainKeyRepoStub) CountByUserID(ctx context.Context, userID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, k := range s.keys {
		if k.UserID == userID {
			n++
		}
	}
	return n, nil
}

func (s *studioPlainKeyRepoStub) Create(ctx context.Context, key *APIKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	key.ID = s.nextID
	if key.CreatedAt.IsZero() {
		key.CreatedAt = time.Now()
	}
	s.keys = append(s.keys, *key)
	s.created++
	return nil
}

type studioPlainGroupRepoStub struct {
	*groupRepoStub
	groups map[int64]*Group
}

func (s *studioPlainGroupRepoStub) GetByID(ctx context.Context, id int64) (*Group, error) {
	if g, ok := s.groups[id]; ok {
		cp := *g
		return &cp, nil
	}
	return nil, ErrGroupNotFound
}

func TestFindStudioAgentPlainKeyFiltersUnusableAndPicksNewest(t *testing.T) {
	gid := int64(45)
	otherGID := int64(41)
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(24 * time.Hour)
	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-10 * time.Minute)

	repo := &studioPlainKeyRepoStub{
		apiKeyRepoStub: &apiKeyRepoStub{},
		keys: []APIKey{
			{ID: 1, UserID: 9, GroupID: &gid, Status: StatusActive, Key: StudioAgentLedgerPrefix + "ledger-1", CreatedAt: newer},
			{ID: 2, UserID: 9, GroupID: &gid, Status: StatusActive, Key: "sk-expired-1234567890", ExpiresAt: &past, CreatedAt: newer},
			{ID: 3, UserID: 9, GroupID: &gid, Status: StatusActive, Key: "sk-exhausted-12345678", Quota: 10, QuotaUsed: 10, CreatedAt: newer},
			{ID: 4, UserID: 9, GroupID: &otherGID, Status: StatusActive, Key: "sk-other-group-123456", CreatedAt: newer},
			{ID: 5, UserID: 9, GroupID: &gid, Status: StatusActive, Key: "sk-older-usable-12345", ExpiresAt: &future, CreatedAt: older},
			{ID: 6, UserID: 9, GroupID: &gid, Status: StatusActive, Key: "sk-newest-usable-1234", Quota: 10, QuotaUsed: 3, CreatedAt: newer},
		},
	}
	svc := &APIKeyService{apiKeyRepo: repo}

	got, err := svc.FindStudioAgentPlainKey(context.Background(), 9, gid)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, int64(6), got.ID)
	require.Equal(t, "sk-newest-usable-1234", got.Key)
}

func TestEnsureStudioAgentPlainKeyCreatesOnceAndReusesConcurrently(t *testing.T) {
	gid := int64(45)
	repo := &studioPlainKeyRepoStub{apiKeyRepoStub: &apiKeyRepoStub{}, nextID: 100}
	groupRepo := &studioPlainGroupRepoStub{
		groupRepoStub: &groupRepoStub{},
		groups: map[int64]*Group{
			gid: {
				ID:                        gid,
				Name:                      "生图",
				Platform:                  PlatformOpenAI,
				Status:                    StatusActive,
				SubscriptionType:          SubscriptionTypeStandard,
				AllowImageGeneration:      true,
				AllowBatchImageGeneration: true,
			},
		},
	}
	svc := &APIKeyService{
		apiKeyRepo: repo,
		userRepo:   &userRepoStub{user: &User{ID: 12, Status: StatusActive}},
		groupRepo:  groupRepo,
		cache:      &apiKeyCacheStub{},
		cfg:        &config.Config{},
	}

	const workers = 6
	var wg sync.WaitGroup
	wg.Add(workers)
	keys := make([]*APIKey, workers)
	createdFlags := make([]bool, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			k, created, err := svc.EnsureStudioAgentPlainKey(context.Background(), 12, "image", gid)
			keys[idx] = k
			createdFlags[idx] = created
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	createdCount := 0
	for i := 0; i < workers; i++ {
		require.NoError(t, errs[i])
		require.NotNil(t, keys[i])
		require.Equal(t, keys[0].ID, keys[i].ID)
		require.Equal(t, keys[0].Key, keys[i].Key)
		require.Equal(t, "生图-AI接入", keys[i].Name)
		if createdFlags[i] {
			createdCount++
		}
	}
	require.Equal(t, 1, createdCount)
	require.Equal(t, 1, repo.created)

	// Calling again after creation must reuse without creating another key.
	reused, created, err := svc.EnsureStudioAgentPlainKey(context.Background(), 12, "image", gid)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, keys[0].ID, reused.ID)
	require.Equal(t, 1, repo.created)
}
