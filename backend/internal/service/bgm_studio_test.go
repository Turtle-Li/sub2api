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
	deferredID    string
	first, second *CanvasAudioAsset
	spare         *BGMSpare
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
		s.deferredID = id
		s.lease = ""
	}
	return nil
}

type bgmPollAssetStore struct {
	CanvasAudioAssetStore
	get func(int64, string) (*CanvasAudioAsset, error)
}

func (s bgmPollAssetStore) GetByIDForUser(_ context.Context, userID int64, id string) (*CanvasAudioAsset, error) {
	return s.get(userID, id)
}

func TestManagedBGMRejectsNilAssetBeforeLease(t *testing.T) {
	got, err := (&AudioStudioService{}).pollManagedBGM(t.Context(), nil)
	require.Nil(t, got)
	require.ErrorIs(t, err, ErrAudioAssetNotFound)
}

func TestManagedBGMRefreshReleasesOriginalLease(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"database unavailable", errors.New("db down")},
		{"asset missing", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &CanvasAudioAsset{ID: "original", UserID: 42}
			store := &bgmDualPollStore{job: BGMJob{AssetID: a.ID, UserID: a.UserID, Deadline: time.Now().Add(time.Hour)}}
			assets := bgmPollAssetStore{get: func(userID int64, id string) (*CanvasAudioAsset, error) {
				require.NotEmpty(t, store.lease)
				require.Equal(t, a.UserID, userID)
				require.Equal(t, a.ID, id)
				return nil, tc.err
			}}
			s := &AudioStudioService{store: assets, bgmStore: store}
			got, err := s.pollManagedBGM(t.Context(), a)
			require.Nil(t, got)
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, a.ID, store.deferredID)
			require.Empty(t, store.lease)
			require.Nil(t, store.first)
		})
	}
}

func TestBGMWorkerIsolatesPollPanicAndContinues(t *testing.T) {
	first := BGMJob{UserID: 42, AssetID: "11111111-1111-1111-1111-111111111111", Deadline: time.Now().Add(time.Hour)}
	next := BGMJob{UserID: 42, AssetID: "22222222-2222-2222-2222-222222222222"}
	store := &bgmDualPollStore{job: first}
	var reads []string
	assets := bgmPollAssetStore{get: func(userID int64, id string) (*CanvasAudioAsset, error) {
		reads = append(reads, id)
		if id == next.AssetID {
			return nil, nil
		}
		if store.lease != "" {
			panic("unexpected refresh panic")
		}
		return &CanvasAudioAsset{
			ID: id, UserID: userID, Source: CanvasAudioSourceAIBGMGenerated, Status: CanvasAudioStatusProcessing,
			Metadata: &CanvasAudioMetadata{ProviderID: kieBGMProviderID},
		}, nil
	}}
	s := &AudioStudioService{store: assets, bgmStore: store}
	for _, job := range []BGMJob{first, next} {
		s.pollBGMWorkerJob(t.Context(), job)
	}
	require.Equal(t, []string{first.AssetID, first.AssetID, next.AssetID}, reads)
	require.Equal(t, first.AssetID, store.deferredID)
	require.Empty(t, store.lease)
}

func (s *bgmDualPollStore) FinishBGM(_ context.Context, a, b *CanvasAudioAsset, spare *BGMSpare, token string) (bool, error) {
	if token == "" || token != s.lease || a.ID != s.job.AssetID || (spare != nil && a.Metadata.BGMMode != BGMModePresetPool) || s.first != nil {
		return false, errors.New("unexpected settlement")
	}
	s.first, s.second, s.spare = a, b, spare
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

	// Old auto jobs could be pooled by a keyword, or private single takes.
	p, ok := bgmPreset("gov-grand")
	require.True(t, ok)
	v2 := r
	v2.Model, v2.PresetTag, v2.Mood, v2.Title, v2.Mode = "suno-v6", p.ID, p.Mood, p.Label, BGMModePresetPool
	store.storedHash = "v2:" + bgmRequestDigest(v2, nil)
	a, err = s.submitManagedBGM(t.Context(), 1, nil, "", r)
	require.NoError(t, err)
	require.Same(t, store.asset, a)
	r.Prompt = "odd meters"
	v2 = r
	v2.Model, v2.Title, v2.Mode = "suno-v6", "背景音乐", BGMModeCustomSingle
	store.storedHash = "v2:" + bgmRequestDigest(v2, nil)
	a, err = s.submitManagedBGM(t.Context(), 1, nil, "", r)
	require.NoError(t, err)
	require.Same(t, store.asset, a)
	r.Mode = BGMModeCustomDual
	_, err = s.submitManagedBGM(t.Context(), 1, nil, "", r)
	require.ErrorIs(t, err, ErrBGMIdempotencyConflict)
}

type bgmRoutingStore struct {
	bgmEarlyExitStore
	stockReads int
}

func (s *bgmRoutingStore) BGMSpareTags(context.Context, string) (map[string]bool, error) {
	s.stockReads++
	return map[string]bool{}, nil
}

func TestBGMManagedRoutingAndDelivery(t *testing.T) {
	preset := audioBGMPresets[0]
	for _, tc := range []struct {
		name          string
		req           BGMGenerationRequest
		pool, oldPool bool
	}{
		{"preset miss", BGMGenerationRequest{Instrumental: true, Prompt: preset.Label}, true, false},
		{"classified instrumental enters pool", BGMGenerationRequest{Instrumental: true, Prompt: "电商大促带钟声"}, true, false},
		{"unmatched instrumental gets dual", BGMGenerationRequest{Instrumental: true, Prompt: "rubber ducks with odd meters"}, false, false},
		{"lyrics only", BGMGenerationRequest{Lyrics: "Verse", VocalGender: "f"}, false, false},
		{"old vocal pool job forced dual", BGMGenerationRequest{Lyrics: "Verse", PresetTag: preset.ID}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			acc := mockKieBGMAccount(11, 1)
			acc.GroupIDs = []int64{55}
			kie := &KieSunoBGMProvider{accounts: bgmMockAccounts{acc}}
			kie.api = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/chat/credit":
					return bgmMockResponse(r, 200, `{"code":200,"data":80}`), nil
				case "/api/v1/generate":
					return bgmMockResponse(r, 200, `{"code":200,"data":{"taskId":"private-task"}}`), nil
				default:
					require.Equal(t, "/api/v1/generate/record-info", r.URL.Path)
					return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[{"audioUrl":"https://media.example.com/a"},{"audioUrl":"https://media.example.com/b"}]}}}`), nil
				}
			})}
			kie.audio = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
				media := make([]byte, 417*2)
				for _, offset := range []int{0, 417} {
					copy(media[offset:], []byte{255, 251, 144, 0})
				}
				return bgmMockResponse(r, 200, string(media)), nil
			})}
			store := &bgmRoutingStore{}
			s := &AudioStudioService{store: newMemAudioAssetStore(), blobs: newMemAudioBlobStore(), bgmStore: store, bgmPricing: &bgmPricingService{
				kie: kie, billing: &BillingService{}, users: bgmPublicUserRepo{users: map[int64]*User{42: {ID: 42, Status: StatusActive, Balance: 1}}},
				groups: bgmPublicGroupRepo{groups: map[int64]*Group{55: {ID: 55, Status: StatusActive, RateMultiplier: 1}}},
			}}
			q, err := s.QuoteBGM(ctx, 42, tc.req)
			require.NoError(t, err)
			require.False(t, q.SparePoolHit)
			a, err := s.SubmitBGM(ctx, 42, nil, "private title", tc.req)
			require.NoError(t, err)
			require.Equal(t, q.Mode, a.Metadata.BGMMode)
			if tc.pool {
				require.Equal(t, BGMModePresetPool, q.Mode)
				require.Equal(t, 1, q.TakesCount)
				require.Equal(t, 1, store.stockReads)
			} else {
				require.Equal(t, BGMModeCustomDual, q.Mode)
				require.Equal(t, 2, q.TakesCount)
				require.Zero(t, store.stockReads)
			}
			if tc.oldPool {
				a.Metadata.BGMMode, a.Metadata.BatchID, a.Metadata.TakeLabel = BGMModePresetPool, "", ""
			}
			require.NoError(t, s.store.Create(ctx, a))
			poll := &bgmDualPollStore{job: BGMJob{AssetID: a.ID, UserID: 42, AccountID: 11, Deadline: time.Now().Add(time.Minute)}}
			s.bgmStore = poll
			got, err := s.pollManagedBGM(ctx, a)
			require.NoError(t, err)
			require.Equal(t, CanvasAudioStatusCompleted, got.Status)
			if tc.pool {
				require.Nil(t, poll.second)
				require.NotNil(t, poll.spare)
				require.Equal(t, preset.Label, poll.spare.Title)
				require.Equal(t, preset.DefaultPrompt, poll.spare.Prompt)
				require.Empty(t, poll.spare.UpstreamTask)
				require.Contains(t, poll.spare.StorageKey, "canvas-bgm-spare/"+preset.ID+"/")
			} else {
				require.Nil(t, poll.spare)
				require.NotNil(t, poll.second)
				require.Equal(t, "A", got.Metadata.TakeLabel)
				require.Equal(t, "B", poll.second.Metadata.TakeLabel)
				require.Equal(t, poll.second.ID, got.Metadata.SiblingAssetID)
				require.Equal(t, got.ID, poll.second.Metadata.SiblingAssetID)
				require.NotEmpty(t, got.Metadata.BatchID)
				require.Equal(t, got.Metadata.BatchID, poll.second.Metadata.BatchID)
			}
		})
	}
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
			Metadata:  &CanvasAudioMetadata{BGMMode: BGMModePresetPool, PresetTag: "ambient-zen", Instrumental: new(true), UpstreamTask: "task-ok"},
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

func TestBGMPricingDefaultMarkupFallback(t *testing.T) {
	acc := mockKieBGMAccount(11, 1)
	acc.GroupIDs = []int64{55}
	kie := &KieSunoBGMProvider{accounts: bgmMockAccounts{acc}}

	catalogModels := kie.CatalogModels(t.Context())
	require.Len(t, catalogModels, 1)
	require.InDelta(t, kieDefaultFallbackPriceUSD, catalogModels[0].PricePerRequest, 1e-9)
	require.Equal(t, "USD", catalogModels[0].Currency)

	usdBilling := &BillingService{}
	usdBilling.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: "USD", USDToCNYRate: 6.75})
	pricingUSD := &bgmPricingService{
		kie:     kie,
		billing: usdBilling,
		users:   bgmPublicUserRepo{users: map[int64]*User{42: {ID: 42, Status: StatusActive, Balance: 5}}},
		groups:  bgmPublicGroupRepo{groups: map[int64]*Group{55: {ID: 55, Status: StatusActive, RateMultiplier: 1}}},
	}
	_, resUSD, _, err := pricingUSD.price(t.Context(), 42, "suno-v6")
	require.NoError(t, err)
	require.Equal(t, "USD", resUSD.Currency)
	require.InDelta(t, 0.108, resUSD.FullCost, 1e-9)

	cnyBilling := &BillingService{}
	cnyBilling.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: "CNY", USDToCNYRate: 6.75})
	pricingCNY := &bgmPricingService{
		kie:     kie,
		billing: cnyBilling,
		users:   bgmPublicUserRepo{users: map[int64]*User{42: {ID: 42, Status: StatusActive, Balance: 5}}},
		groups:  bgmPublicGroupRepo{groups: map[int64]*Group{55: {ID: 55, Status: StatusActive, RateMultiplier: 1}}},
	}
	_, resCNY, _, err := pricingCNY.price(t.Context(), 42, "suno-v6")
	require.NoError(t, err)
	require.Equal(t, "CNY", resCNY.Currency)
	require.InDelta(t, 0.729, resCNY.FullCost, 1e-9)
}
