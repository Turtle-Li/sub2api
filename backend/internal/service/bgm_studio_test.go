package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type bgmDualPollStore struct {
	CanvasBGMStore
	job           BGMJob
	lease         string
	first, second *CanvasAudioAsset
}

func (s *bgmDualPollStore) AcquireBGMPoll(_ context.Context, id, token string) (*BGMJob, error) {
	if id != s.job.AssetID || s.lease != "" || s.first != nil {
		return nil, nil
	}
	s.lease = token
	return &s.job, nil
}

func (s *bgmDualPollStore) DeferBGMPoll(_ context.Context, id, token string) error {
	if id == s.job.AssetID && token == s.lease {
		s.lease = ""
	}
	return nil
}

func (s *bgmDualPollStore) FinishBGM(_ context.Context, a, b *CanvasAudioAsset, spare *BGMSpare, token string) (bool, error) {
	if token == "" || token != s.lease || a.ID != s.job.AssetID || spare != nil || s.first != nil {
		return false, errors.New("unexpected settlement")
	}
	s.first, s.second = a, b
	return true, nil
}

func TestManagedBGMDualWaitsForCompleteDelivery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remaining time.Duration
		complete  bool
	}{
		{"second take arrives", time.Minute, true},
		{"single take near deadline", 10 * time.Second, false},
		{"single take until timeout", -time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			assets, blobs := newMemAudioAssetStore(), newMemAudioBlobStore()
			a := &CanvasAudioAsset{ID: "dual", UserID: 42, Status: CanvasAudioStatusProcessing,
				Metadata: &CanvasAudioMetadata{BGMMode: BGMModeCustomDual, UpstreamTask: "original", TakeLabel: "A"}}
			require.NoError(t, assets.Create(ctx, a))
			store := &bgmDualPollStore{job: BGMJob{AssetID: a.ID, UserID: a.UserID, AccountID: 11, Deadline: time.Now().Add(time.Minute)}}
			polls := 0
			p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(11, 1)}}
			p.api = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, http.MethodGet, r.Method)
				require.Equal(t, "original", r.URL.Query().Get("taskId"))
				polls++
				takes := `{"audioUrl":"https://media.example.com/a"}`
				if polls > 1 && tc.complete {
					takes += `,{"audioUrl":"https://media.example.com/b"}`
				}
				return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[`+takes+`]}}}`), nil
			})}
			p.audio = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
				media := make([]byte, 417*2)
				for _, offset := range []int{0, 417} {
					copy(media[offset:], []byte{255, 251, 144, 0})
				}
				return bgmMockResponse(r, 200, string(media)), nil
			})}
			s := &AudioStudioService{store: assets, blobs: blobs, bgmStore: store, bgmPricing: &bgmPricingService{kie: p}}
			got, err := s.pollManagedBGM(ctx, a)
			require.NoError(t, err)
			require.Equal(t, CanvasAudioStatusProcessing, got.Status)
			require.Empty(t, store.lease)
			require.Nil(t, store.first)
			require.Empty(t, blobs.files)
			store.job.Deadline = time.Now().Add(tc.remaining)
			got, err = s.pollManagedBGM(ctx, got)
			require.NoError(t, err)
			require.Same(t, got, store.first)
			if tc.remaining < 0 {
				require.Equal(t, 1, polls)
			} else {
				require.Equal(t, 2, polls)
			}
			if tc.complete {
				require.Equal(t, CanvasAudioStatusCompleted, got.Status)
				require.NotNil(t, store.second)
				require.Equal(t, store.second.ID, got.Metadata.SiblingAssetID)
				require.Equal(t, got.ID, store.second.Metadata.SiblingAssetID)
				require.Equal(t, "B", store.second.Metadata.TakeLabel)
				require.Len(t, blobs.files, 2)
			} else {
				require.Equal(t, CanvasAudioStatusFailed, got.Status)
				require.Contains(t, got.ErrorMessage, "退回冻结余额")
				require.Nil(t, store.second)
				require.Empty(t, blobs.files)
			}
		})
	}
}

func TestManagedBGMDualHandlesZeroTakesAndPartialDownloadOutage(t *testing.T) {
	t.Run("zero takes keeps polling until deadline window then refunds", func(t *testing.T) {
		ctx := t.Context()
		assets, blobs := newMemAudioAssetStore(), newMemAudioBlobStore()
		a := &CanvasAudioAsset{ID: "dual-zero", UserID: 42, Status: CanvasAudioStatusProcessing,
			Metadata: &CanvasAudioMetadata{BGMMode: BGMModeCustomDual, UpstreamTask: "zero-task", TakeLabel: "A"}}
		require.NoError(t, assets.Create(ctx, a))
		store := &bgmDualPollStore{job: BGMJob{AssetID: a.ID, UserID: a.UserID, AccountID: 11, Deadline: time.Now().Add(time.Minute)}}
		polls := 0
		p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(11, 1)}}
		p.api = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
			polls++
			if polls == 1 {
				return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[]}}}`), nil
			}
			return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[{"audioUrl":"https://media.example.com/a"},{"audioUrl":"https://media.example.com/b"}]}}}`), nil
		})}
		p.audio = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
			media := make([]byte, 417*2)
			for _, offset := range []int{0, 417} {
				copy(media[offset:], []byte{255, 251, 144, 0})
			}
			return bgmMockResponse(r, 200, string(media)), nil
		})}
		s := &AudioStudioService{store: assets, blobs: blobs, bgmStore: store, bgmPricing: &bgmPricingService{kie: p}}
		got, err := s.pollManagedBGM(ctx, a)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusProcessing, got.Status)
		require.Nil(t, store.first)

		got, err = s.pollManagedBGM(ctx, got)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusCompleted, got.Status)
		require.NotNil(t, store.second)
		require.Len(t, blobs.files, 2)
	})

	t.Run("partial 503 near deadline fails and refunds instead of stalling", func(t *testing.T) {
		ctx := t.Context()
		assets, blobs := newMemAudioAssetStore(), newMemAudioBlobStore()
		a := &CanvasAudioAsset{ID: "dual-503", UserID: 42, Status: CanvasAudioStatusProcessing,
			Metadata: &CanvasAudioMetadata{BGMMode: BGMModeCustomDual, UpstreamTask: "partial-503", TakeLabel: "A"}}
		require.NoError(t, assets.Create(ctx, a))
		store := &bgmDualPollStore{job: BGMJob{AssetID: a.ID, UserID: a.UserID, AccountID: 11, Deadline: time.Now().Add(time.Minute)}}
		p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(11, 1)}}
		p.api = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
			return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[{"audioUrl":"https://media.example.com/a"},{"audioUrl":"https://media.example.com/b"}]}}}`), nil
		})}
		p.audio = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/b" {
				return bgmMockResponse(r, 503, "temporarily unavailable"), nil
			}
			media := make([]byte, 417*2)
			for _, offset := range []int{0, 417} {
				copy(media[offset:], []byte{255, 251, 144, 0})
			}
			return bgmMockResponse(r, 200, string(media)), nil
		})}
		s := &AudioStudioService{store: assets, blobs: blobs, bgmStore: store, bgmPricing: &bgmPricingService{kie: p}}
		got, err := s.pollManagedBGM(ctx, a)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusProcessing, got.Status)
		require.Nil(t, store.first)

		store.job.Deadline = time.Now().Add(10 * time.Second)
		got, err = s.pollManagedBGM(ctx, got)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusFailed, got.Status)
		require.Contains(t, got.ErrorMessage, "退回冻结余额")
		require.Same(t, got, store.first)
		require.Nil(t, store.second)
		require.Empty(t, blobs.files)
	})
}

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

func TestPollManagedBGMRecordsTerminalBillingAmount(t *testing.T) {
	t.Run("completed async BGM records charged_amount and currency", func(t *testing.T) {
		activityRepo := &stubMediaActivityRepo{}
		rec := NewMediaActivityRecorder(activityRepo)
		t.Cleanup(func() { SetGlobalMediaActivityRecorder(nil) })

		ctx := t.Context()
		assets, blobs := newMemAudioAssetStore(), newMemAudioBlobStore()
		a := &CanvasAudioAsset{
			ID:        "30720a30-c584-452b-8ed2-e7106c003ec9",
			UserID:    89,
			Status:    CanvasAudioStatusProcessing,
			CreatedAt: time.Now().UTC().Add(-30 * time.Second),
			Metadata:  &CanvasAudioMetadata{BGMMode: BGMModePresetPool, PresetTag: "ambient-zen", UpstreamTask: "task-ok"},
		}
		require.NoError(t, assets.Create(ctx, a))
		store := &bgmDualPollStore{
			job: BGMJob{
				AssetID:    a.ID,
				UserID:     a.UserID,
				AccountID:  266,
				HoldAmount: 0.42,
				Currency:   "CNY",
				Deadline:   time.Now().Add(time.Minute),
			},
		}
		p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(266, 1)}}
		p.api = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
			return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[{"audioUrl":"https://media.example.com/a"}]}}}`), nil
		})}
		p.audio = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
			media := make([]byte, 417*2)
			for _, offset := range []int{0, 417} {
				copy(media[offset:], []byte{255, 251, 144, 0})
			}
			return bgmMockResponse(r, 200, string(media)), nil
		})}

		s := &AudioStudioService{store: assets, blobs: blobs, bgmStore: store, bgmPricing: &bgmPricingService{kie: p}}
		got, err := s.pollManagedBGM(ctx, a)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusCompleted, got.Status)

		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, rec.Stop(stopCtx))

		activityRepo.mu.Lock()
		defer activityRepo.mu.Unlock()
		require.Len(t, activityRepo.updates, 1)
		u := activityRepo.updates[0]
		require.Equal(t, a.ID, u.ResourceID)
		require.Equal(t, MediaActivityOpBGM, u.Operation)
		require.Equal(t, MediaActivityStatusSucceeded, u.Status)
		require.NotNil(t, u.ChargedAmount)
		require.InDelta(t, 0.42, *u.ChargedAmount, 1e-9)
		require.Equal(t, "CNY", u.Currency)
		require.Equal(t, MediaActivityRefundNone, u.RefundState)
	})

	t.Run("timed out BGM records zero charged_amount and full refund with currency", func(t *testing.T) {
		activityRepo := &stubMediaActivityRepo{}
		rec := NewMediaActivityRecorder(activityRepo)
		t.Cleanup(func() { SetGlobalMediaActivityRecorder(nil) })

		ctx := t.Context()
		assets, blobs := newMemAudioAssetStore(), newMemAudioBlobStore()
		a := &CanvasAudioAsset{
			ID:        "0d703023-2b48-4ae9-a5e3-55208c5c2002",
			UserID:    89,
			Status:    CanvasAudioStatusProcessing,
			CreatedAt: time.Now().UTC().Add(-25 * time.Minute),
			Metadata:  &CanvasAudioMetadata{BGMMode: BGMModePresetPool, PresetTag: "ambient-zen", UpstreamTask: "task-timeout"},
		}
		require.NoError(t, assets.Create(ctx, a))
		store := &bgmDualPollStore{
			job: BGMJob{
				AssetID:    a.ID,
				UserID:     a.UserID,
				AccountID:  266,
				HoldAmount: 0.42,
				Currency:   "CNY",
				Deadline:   time.Now().Add(-time.Minute),
			},
		}

		s := &AudioStudioService{store: assets, blobs: blobs, bgmStore: store}
		got, err := s.pollManagedBGM(ctx, a)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusFailed, got.Status)

		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, rec.Stop(stopCtx))

		activityRepo.mu.Lock()
		defer activityRepo.mu.Unlock()
		require.Len(t, activityRepo.updates, 1)
		u := activityRepo.updates[0]
		require.Equal(t, MediaActivityStatusFailed, u.Status)
		require.NotNil(t, u.ChargedAmount)
		require.InDelta(t, 0.0, *u.ChargedAmount, 1e-9)
		require.Equal(t, "CNY", u.Currency)
		require.Equal(t, MediaActivityRefundFull, u.RefundState)
	})
}
