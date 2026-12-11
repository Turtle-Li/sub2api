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
