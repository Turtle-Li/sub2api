package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type bgmSparePurgeStore struct {
	CanvasBGMStore
	stock, pending []BGMSpare
	cutoff         time.Time
}

func (s *bgmSparePurgeStore) PurgeExpiredBGMSpares(_ context.Context, cutoff time.Time, limit int) ([]BGMSpare, error) {
	s.cutoff = cutoff
	batch := s.stock[:min(limit, len(s.stock))]
	s.pending = append(s.pending, batch...)
	s.stock = s.stock[len(batch):]
	return batch, nil
}

func (s *bgmSparePurgeStore) PendingBGMSpareBlobDeletes(_ context.Context, limit int) ([]BGMSpare, error) {
	return append([]BGMSpare(nil), s.pending[:min(limit, len(s.pending))]...), nil
}

func (s *bgmSparePurgeStore) CompleteBGMSpareBlobDelete(_ context.Context, id string) error {
	for i, spare := range s.pending {
		if spare.ID == id {
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			break
		}
	}
	return nil
}

type bgmSparePurgeBlobs struct {
	CanvasAudioBlobStore
	failKey string
	deleted []string
}

func (b *bgmSparePurgeBlobs) Delete(_ context.Context, key string) error {
	if key == b.failKey {
		return errors.New("fixture storage outage")
	}
	b.deleted = append(b.deleted, key)
	return nil
}

func TestPurgeExpiredBGMSparesRetriesBlobWithoutReexposingIt(t *testing.T) {
	store := &bgmSparePurgeStore{stock: []BGMSpare{{ID: "1", StorageKey: "failing.mp3"}, {ID: "2", StorageKey: "ready.mp3"}}}
	blobs := &bgmSparePurgeBlobs{failKey: "failing.mp3"}
	s := &AudioStudioService{bgmStore: store, blobs: blobs}
	n, err := s.PurgeExpiredBGMSpares(t.Context())
	require.ErrorContains(t, err, "fixture storage outage")
	require.Equal(t, 1, n)
	require.WithinDuration(t, time.Now().Add(-30*24*time.Hour), store.cutoff, time.Second)
	require.Empty(t, store.stock)
	require.Equal(t, []BGMSpare{{ID: "1", StorageKey: "failing.mp3"}}, store.pending)
	require.Equal(t, []string{"ready.mp3"}, blobs.deleted)
	blobs.failKey = ""
	n, err = s.PurgeExpiredBGMSpares(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Empty(t, store.pending)
	require.Equal(t, []string{"ready.mp3", "failing.mp3"}, blobs.deleted)
}

type bgmReplayStore struct {
	CanvasBGMStore
	storedHash string
	asset      *CanvasAudioAsset
}

func (s *bgmReplayStore) FindBGMRequest(_ context.Context, _ int64, _ string, hash string) (*CanvasAudioAsset, error) {
	if hash == s.storedHash {
		return s.asset, nil
	}
	return nil, ErrBGMIdempotencyConflict
}

func TestBGMModeUpgradeReplaysLegacyButNotAnExplicitNewDualOrder(t *testing.T) {
	r := BGMGenerationRequest{RequestID: "same", Prompt: "A corporate video", Instrumental: true}
	legacy, err := normalizeBGMRequestForReplay(r, true)
	require.NoError(t, err)
	require.Equal(t, BGMModeCustomDual, legacy.Mode)
	store := &bgmReplayStore{storedHash: bgmRequestDigest(legacy, nil), asset: &CanvasAudioAsset{ID: "old-asset"}}
	s := &AudioStudioService{bgmStore: store}
	a, err := s.submitManagedBGM(t.Context(), 1, nil, "", r)
	require.NoError(t, err)
	require.Equal(t, "old-asset", a.ID)
	store.storedHash = "v2:" + store.storedHash
	_, err = s.submitManagedBGM(t.Context(), 1, nil, "", r)
	require.ErrorIs(t, err, ErrBGMIdempotencyConflict)
}

type bgmPublicUserRepo struct {
	UserRepository
	users map[int64]*User
}

func (r bgmPublicUserRepo) GetByID(_ context.Context, id int64) (*User, error) {
	u, ok := r.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	return u, nil
}

type bgmPublicGroupRepo struct {
	GroupRepository
	groups map[int64]*Group
}

func (r bgmPublicGroupRepo) GetByID(_ context.Context, id int64) (*Group, error) {
	g, ok := r.groups[id]
	if !ok {
		return nil, ErrGroupNotFound
	}
	return g, nil
}

type bgmPublicAccountSource struct {
	accounts []Account
}

func (s bgmPublicAccountSource) ListSchedulable(context.Context) ([]Account, error) {
	return s.accounts, nil
}

func (s bgmPublicAccountSource) GetByID(_ context.Context, id int64) (*Account, error) {
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			return &s.accounts[i], nil
		}
	}
	return nil, ErrAccountNotFound
}

func TestBGMPricingAllowsNonExclusivePublicGroupForAllActiveUsers(t *testing.T) {
	const groupID int64 = 55
	acc := Account{
		ID:          266,
		Platform:    PlatformOpenAI,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 5,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{"api_key": "sk-kie", "base_url": "https://api.kie.ai"},
		Extra:       map[string]any{"bgm_provider": kieBGMProviderID},
	}
	newUser := &User{ID: 999, Status: StatusActive, Balance: 10, AllowedGroups: nil}
	publicGroup := &Group{ID: groupID, Status: StatusActive, IsExclusive: false, RateMultiplier: 1}
	exclusiveGroup := &Group{ID: groupID, Status: StatusActive, IsExclusive: true, RateMultiplier: 1}

	pricing := &bgmPricingService{
		kie:     &KieSunoBGMProvider{accounts: bgmPublicAccountSource{accounts: []Account{acc}}},
		users:   bgmPublicUserRepo{users: map[int64]*User{newUser.ID: newUser}},
		groups:  bgmPublicGroupRepo{groups: map[int64]*Group{groupID: publicGroup}},
		billing: &BillingService{},
	}

	// Non-exclusive public BGM group is automatically accessible to newly registered users.
	u, res, ids, err := pricing.price(t.Context(), newUser.ID, "suno-v6")
	require.NoError(t, err)
	require.Equal(t, newUser.ID, u.ID)
	require.Equal(t, groupID, res.GroupID)
	require.Equal(t, []int64{acc.ID}, ids)

	// Exclusive BGM group still respects explicit AllowedGroups authorization.
	pricing.groups = bgmPublicGroupRepo{groups: map[int64]*Group{groupID: exclusiveGroup}}
	_, _, _, err = pricing.price(t.Context(), newUser.ID, "suno-v6")
	require.ErrorIs(t, err, ErrBGMProviderNotConfigured)
}
