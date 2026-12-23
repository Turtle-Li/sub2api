//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type fakeMediaCloudObjectStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	deleted []string
}

func newFakeMediaCloudObjectStore() *fakeMediaCloudObjectStore {
	return &fakeMediaCloudObjectStore{
		objects: make(map[string][]byte),
		types:   make(map[string]string),
	}
}

func (f *fakeMediaCloudObjectStore) Put(_ context.Context, key, contentType string, body io.Reader, _ int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = data
	f.types[key] = contentType
	return nil
}

func (f *fakeMediaCloudObjectStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.objects[key]
	if !ok {
		return nil, 0, "", ErrStudioThumbnailObjectMissing
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), f.types[key], nil
}

func (f *fakeMediaCloudObjectStore) Delete(_ context.Context, keys []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range keys {
		delete(f.objects, k)
		delete(f.types, k)
		f.deleted = append(f.deleted, k)
	}
	return nil
}

type fakeMediaCloudStore struct {
	mu              sync.Mutex
	policy          MediaCloudPolicy
	usage           UserMediaCloudUsage
	saveErr         error
	saveResult      bool
	savedMeta       []VideoStudioArchiveMetadata
	expiredVideos   []MediaCloudAsset
	overQuotaUsers  []int64
	evictableAssets map[int64][]MediaCloudAsset
	deletedVideos   []struct {
		userID int64
		jobID  string
		reason string
	}
}

func (s *fakeMediaCloudStore) UserMediaCloudPolicy(_ context.Context, _ int64) (MediaCloudPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy, nil
}

func (s *fakeMediaCloudStore) UserMediaCloudUsage(_ context.Context, _ int64, _ time.Time) (*UserMediaCloudUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage
	return &u, nil
}

func TestMediaCloudUsagePreservesPersonalDigitalAssets(t *testing.T) {
	store := &fakeMediaCloudStore{usage: UserMediaCloudUsage{ImageBytes: 10, VideoBytes: 20, UsedBytes: 47}}
	svc := NewMediaCloudService(store, nil, nil, nil)
	usage, err := svc.GetUserUsage(t.Context(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(47), usage.UsedBytes)
}

func (s *fakeMediaCloudStore) SaveVideoStudioArchive(_ context.Context, meta VideoStudioArchiveMetadata) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return false, s.saveErr
	}
	s.savedMeta = append(s.savedMeta, meta)
	return s.saveResult, nil
}

func (s *fakeMediaCloudStore) ListExpiredVideoArchives(_ context.Context, _ time.Time, _ int) ([]MediaCloudAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]MediaCloudAsset(nil), s.expiredVideos...), nil
}

func (s *fakeMediaCloudStore) MarkVideoArchiveDeleted(_ context.Context, userID int64, jobID, reason string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletedVideos = append(s.deletedVideos, struct {
		userID int64
		jobID  string
		reason string
	}{userID: userID, jobID: jobID, reason: reason})
	return nil
}

func (s *fakeMediaCloudStore) ListOverQuotaUserIDs(_ context.Context, _ time.Time, _ int) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int64(nil), s.overQuotaUsers...), nil
}

func (s *fakeMediaCloudStore) ListUserEvictableMediaAssets(_ context.Context, userID int64, _ time.Time, _ time.Duration, _ int) ([]MediaCloudAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]MediaCloudAsset(nil), s.evictableAssets[userID]...), nil
}

type fakeImageCleaner struct {
	mu      sync.Mutex
	cleaned []struct {
		batchID string
		reason  string
	}
}

func (c *fakeImageCleaner) CleanupOutput(_ context.Context, batchID string, reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cleaned = append(c.cleaned, struct {
		batchID string
		reason  string
	}{batchID: batchID, reason: reason})
	return nil
}

func validTestPosterJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{R: 20, G: 120, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	return buf.Bytes()
}

func TestMediaCloudArchiveVideoSuccessAndOrphanCleanup(t *testing.T) {
	objStore := newFakeMediaCloudObjectStore()
	store := &fakeMediaCloudStore{
		policy:     MediaCloudPolicy{MembershipLevel: 2, QuotaMB: 2048, RetentionDays: 30},
		saveResult: true,
	}
	cfg := &config.Config{}
	cfg.BatchImage.DeliveryCOSPrefix = "prod-media"
	svc := NewMediaCloudService(store, objStore, nil, cfg)
	require.True(t, svc.ArchiveEnabled())

	tmpFile, err := os.CreateTemp(t.TempDir(), "vid-*.mp4")
	require.NoError(t, err)
	defer func() { _ = tmpFile.Close() }()
	payload := []byte("0000ftypisom-mock-video-bytes-for-cos-archive")
	_, err = tmpFile.Write(payload)
	require.NoError(t, err)

	poster := validTestPosterJPEG(t)
	job := VideoStudioJob{ID: "job-001", UserID: 42, Status: "completed"}

	meta, err := svc.ArchiveVideo(t.Context(), job, tmpFile, int64(len(payload)), "video/mp4", poster)
	require.NoError(t, err)
	require.NotNil(t, meta)
	require.Regexp(t, `^prod-media/video-studio/u42/job-001/video-[a-f0-9]{12}\.mp4$`, meta.MediaObjectKey)
	require.Regexp(t, `^prod-media/video-studio/u42/job-001/poster-[a-f0-9]{12}\.jpg$`, meta.PosterObjectKey)
	require.Equal(t, int64(len(payload)), meta.MediaSizeBytes)
	require.InDelta(t, (30 * 24 * time.Hour).Seconds(), meta.ExpiresAt.Sub(meta.ArchivedAt).Seconds(), 2)

	// Verify round-trip read from archived video and poster.
	reader, size, ct, err := svc.OpenArchivedVideo(t.Context(), meta.MediaObjectKey)
	require.NoError(t, err)
	gotBytes, err := io.ReadAll(reader)
	_ = reader.Close()
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)), size)
	require.Equal(t, "video/mp4", ct)
	require.Equal(t, payload, gotBytes)

	gotPoster, err := svc.ReadArchivedPoster(t.Context(), meta.PosterObjectKey)
	require.NoError(t, err)
	require.Equal(t, poster, gotPoster)

	// The commit outcome is unknown; preserve both objects until reconciled.
	store.saveErr = errors.New("db write failed")
	job2 := VideoStudioJob{ID: "job-002", UserID: 42, Status: "completed"}
	meta2, err := svc.ArchiveVideo(t.Context(), job2, tmpFile, int64(len(payload)), "video/mp4", poster)
	require.Error(t, err)
	require.Nil(t, meta2)
	require.Len(t, objStore.objects, 4)

	// When DB save returns saved=false (already archived/deleted concurrently), redundant COS objects must also be deleted.
	store.saveErr = nil
	store.saveResult = false
	meta3, err := svc.ArchiveVideo(t.Context(), job, tmpFile, int64(len(payload)), "video/mp4", poster)
	require.NoError(t, err)
	require.Nil(t, meta3)
	require.Len(t, objStore.objects, 4)
	require.Contains(t, objStore.objects, meta.MediaObjectKey)
	require.Contains(t, objStore.objects, meta.PosterObjectKey)
}

func TestMediaCloudEnforceUserQuotaMixedFIFOAndProtection(t *testing.T) {
	objStore := newFakeMediaCloudObjectStore()
	objStore.objects["k/v1.mp4"] = []byte("v1")
	objStore.objects["k/v1.jpg"] = []byte("p1")
	objStore.objects["k/v3.mp4"] = []byte("v3")

	const mb = 1024 * 1024
	now := time.Now()
	store := &fakeMediaCloudStore{
		usage: UserMediaCloudUsage{
			MembershipLevel: 0,
			QuotaMB:         100, // 100 MB quota
			RetentionDays:   7,
			ImageBytes:      50 * mb,
			VideoBytes:      85 * mb, // total 135 MB => 35 MB excess
		},
		evictableAssets: map[int64][]MediaCloudAsset{
			7: {
				{Kind: "video", ID: "vid-oldest", UserID: 7, SizeBytes: 20 * mb, CreatedAt: now.Add(-4 * time.Hour), MediaObjectKey: "k/v1.mp4", PosterObjectKey: "k/v1.jpg"},
				{Kind: "image", ID: "img-protected", UserID: 7, SizeBytes: 25 * mb, CreatedAt: now.Add(-3 * time.Hour)},
				{Kind: "image", ID: "img-second", UserID: 7, SizeBytes: 25 * mb, CreatedAt: now.Add(-2 * time.Hour)},
				{Kind: "video", ID: "vid-newest", UserID: 7, SizeBytes: 65 * mb, CreatedAt: now.Add(-1 * time.Hour), MediaObjectKey: "k/v3.mp4"},
			},
		},
	}
	cleaner := &fakeImageCleaner{}
	svc := NewMediaCloudService(store, objStore, cleaner, nil)

	vEvicted, iEvicted, freed, err := svc.EnforceUserQuota(t.Context(), 7, now, "img-protected")
	require.NoError(t, err)
	require.Equal(t, 1, vEvicted)
	require.Equal(t, 1, iEvicted)
	require.Equal(t, int64(45*mb), freed)

	// Oldest video deleted from COS + DB; protected image skipped; next oldest image cleaned; newest video untouched.
	require.NotContains(t, objStore.objects, "k/v1.mp4")
	require.NotContains(t, objStore.objects, "k/v1.jpg")
	require.Contains(t, objStore.objects, "k/v3.mp4")
	require.Len(t, store.deletedVideos, 1)
	require.Equal(t, "vid-oldest", store.deletedVideos[0].jobID)
	require.Equal(t, "quota_fifo", store.deletedVideos[0].reason)
	require.Len(t, cleaner.cleaned, 1)
	require.Equal(t, "img-second", cleaner.cleaned[0].batchID)
	require.Equal(t, "quota_fifo", cleaner.cleaned[0].reason)
}

func TestMediaCloudRunCleanupOnceExpiredAndOverQuota(t *testing.T) {
	objStore := newFakeMediaCloudObjectStore()
	objStore.objects["k/exp.mp4"] = []byte("exp")
	objStore.objects["k/old.mp4"] = []byte("old")
	objStore.objects["k/new.mp4"] = []byte("new")

	const mb = 1024 * 1024
	now := time.Now()
	store := &fakeMediaCloudStore{
		usage: UserMediaCloudUsage{
			MembershipLevel: 0,
			QuotaMB:         50,
			RetentionDays:   7,
			VideoBytes:      80 * mb,
		},
		expiredVideos: []MediaCloudAsset{
			{Kind: "video", ID: "vid-exp", UserID: 9, SizeBytes: 12 * mb, MediaObjectKey: "k/exp.mp4"},
		},
		overQuotaUsers: []int64{10},
		evictableAssets: map[int64][]MediaCloudAsset{
			10: {
				{Kind: "video", ID: "vid-old", UserID: 10, SizeBytes: 40 * mb, CreatedAt: now.Add(-2 * time.Hour), MediaObjectKey: "k/old.mp4"},
				{Kind: "video", ID: "vid-new", UserID: 10, SizeBytes: 40 * mb, CreatedAt: now.Add(-1 * time.Hour), MediaObjectKey: "k/new.mp4"},
			},
		},
	}
	svc := NewMediaCloudService(store, objStore, nil, nil)
	res, err := svc.RunCleanupOnce(t.Context(), now)
	require.NoError(t, err)
	require.Equal(t, 1, res.ExpiredVideosCleaned)
	require.Equal(t, 1, res.QuotaVideosEvicted)
	require.Equal(t, 1, res.UsersChecked)
	require.Equal(t, int64(52*mb), res.BytesFreed)
	require.NotContains(t, objStore.objects, "k/exp.mp4")
	require.NotContains(t, objStore.objects, "k/old.mp4")
	require.Contains(t, objStore.objects, "k/new.mp4")
}

func TestVideoStudioJobVisibleArchivedVsLegacy(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// 1. Legacy unarchived WorkBuddy job expires after 12h.
	legacyWB := VideoStudioJob{
		ID:        "wb-legacy",
		Model:     KlingVideoModel,
		Status:    "completed",
		Receipt:   "vjob_0123456789abcdef0123456789abcdef",
		CreatedAt: now.Add(-20 * time.Hour),
	}
	visLegacy := legacyWB.Visible(now)
	require.Equal(t, "expired", visLegacy.Status)
	require.False(t, visLegacy.MediaArchived)

	// 2. COS-archived job survives well beyond 12h/24h up to MediaExpiresAt (e.g. 30 days).
	exp30d := now.Add(29 * 24 * time.Hour)
	archived := VideoStudioJob{
		ID:             "wb-archived",
		Model:          KlingVideoModel,
		Status:         "completed",
		Receipt:        "vjob_0123456789abcdef0123456789abcdef",
		CreatedAt:      now.Add(-20 * time.Hour),
		MediaObjectKey: "video-studio/u1/wb-archived/video.mp4",
		MediaExpiresAt: &exp30d,
	}
	visArchived := archived.Visible(now)
	require.Equal(t, "completed", visArchived.Status)
	require.True(t, visArchived.MediaArchived)
	require.NotNil(t, visArchived.ExpiresAt)
	require.True(t, visArchived.ExpiresAt.Equal(exp30d))

	// 3. Archived job past MediaExpiresAt turns expired.
	expPast := now.Add(-time.Minute)
	archivedExpired := archived
	archivedExpired.MediaExpiresAt = &expPast
	require.Equal(t, "expired", archivedExpired.Visible(now).Status)

	// 4. Evicted job (MediaDeletedAt set) turns expired immediately even if MediaExpiresAt is in the future.
	deletedAt := now.Add(-5 * time.Minute)
	evicted := archived
	evicted.MediaDeletedAt = &deletedAt
	evicted.MediaDeleteReason = "quota_fifo"
	visEvicted := evicted.Visible(now)
	require.Equal(t, "expired", visEvicted.Status)
	require.False(t, visEvicted.MediaArchived)
	require.NotNil(t, visEvicted.ExpiresAt)
	require.True(t, visEvicted.ExpiresAt.Equal(deletedAt))
}

func TestBatchImageResultIndexerPersistsSourceByteLength(t *testing.T) {
	repo := newFakeBatchImageRepository()
	job := &BatchImageJob{
		BatchID:   "imgbatch_bytes_check",
		UserID:    11,
		Provider:  BatchImageProviderGeminiAPI,
		Model:     "gemini-3-pro-image-preview",
		ImageSize: "1K",
		Status:    BatchImageJobStatusIndexing,
		ItemCount: 1,
	}
	repo.jobs[job.BatchID] = job
	repo.items[job.BatchID] = []CreateBatchImageItemParams{{JobID: job.BatchID, CustomID: "shot-01", Status: BatchImageItemStatusPending}}

	line := `{"key":"shot-01","response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="}}]}}]}}`
	indexer := &BatchImageResultIndexer{Repo: repo}
	res, err := indexer.Index(t.Context(), job, &fakeProcessorProvider{result: line + "\n"}, &Account{ID: 1})
	require.NoError(t, err)
	require.Equal(t, 1, res.SuccessCount)
	require.Len(t, repo.items[job.BatchID], 1)
	require.NotNil(t, repo.items[job.BatchID][0].SourceByteLength)
	require.Equal(t, int64(len(line)), *repo.items[job.BatchID][0].SourceByteLength)
}

func TestBatchImageSettlementUsesMembershipRetention(t *testing.T) {
	expectedDays := []int{3, 7, 14, 21, 30, 30, 30}
	for lvl, want := range expectedDays {
		require.Equal(t, want, DefaultMediaRetentionDays(lvl), "level %d default retention days", lvl)
	}

	store := &fakeMediaCloudStore{
		policy: MediaCloudPolicy{MembershipLevel: 3, QuotaMB: 5120, RetentionDays: 21},
	}
	mc := NewMediaCloudService(store, nil, nil, nil)
	settlement := &BatchImageSettlementService{
		Config:     &config.Config{},
		MediaCloud: mc,
	}
	require.Equal(t, 21*24*time.Hour, settlement.outputRetentionAfterTerminalForUser(t.Context(), 99))

	// Without MediaCloud, falls back to config default.
	fallback := &BatchImageSettlementService{Config: &config.Config{}}
	require.Equal(t, config.DefaultBatchImageOutputRetentionHours*time.Hour, fallback.outputRetentionAfterTerminalForUser(t.Context(), 99))
}

type competingCCArchiveStore struct {
	*fakeMediaCloudStore
	arrived sync.WaitGroup
}

func (s *competingCCArchiveStore) SaveVideoStudioArchive(_ context.Context, meta VideoStudioArchiveMetadata) (bool, error) {
	s.arrived.Done()
	s.arrived.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.savedMeta = append(s.savedMeta, meta)
	return len(s.savedMeta) == 1, nil
}

func TestCCVideoConcurrentArchiveKeepsOnlyWinner(t *testing.T) {
	store := &competingCCArchiveStore{fakeMediaCloudStore: &fakeMediaCloudStore{policy: MediaCloudPolicy{RetentionDays: 30}}}
	store.arrived.Add(2)
	obj := newFakeMediaCloudObjectStore()
	svc := NewMediaCloudService(store, obj, nil, &config.Config{})
	poster := validTestPosterJPEG(t)
	job := VideoStudioJob{ID: "same-job", UserID: 42, Status: "running"}
	payload := []byte("0000ftypisom-mock-video")
	var workers sync.WaitGroup
	for range 2 {
		f, err := os.CreateTemp(t.TempDir(), "*.mp4")
		require.NoError(t, err)
		_, err = f.Write(payload)
		require.NoError(t, err)
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer f.Close()
			if _, err := svc.ArchiveVideo(t.Context(), job, f, int64(len(payload)), "video/mp4", poster); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
	require.Len(t, store.savedMeta, 2)
	winner, loser := store.savedMeta[0], store.savedMeta[1]
	require.NotEqual(t, winner.MediaObjectKey, loser.MediaObjectKey)
	require.NotEqual(t, winner.PosterObjectKey, loser.PosterObjectKey)
	require.Equal(t, map[string][]byte{winner.MediaObjectKey: payload, winner.PosterObjectKey: poster}, obj.objects)
	require.ElementsMatch(t, []string{loser.MediaObjectKey, loser.PosterObjectKey}, obj.deleted)
}
