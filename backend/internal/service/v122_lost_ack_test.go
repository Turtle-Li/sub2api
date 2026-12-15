package service

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

type v122StubAudioStore struct {
	createErr    error
	byBilling    *CanvasAudioAsset
	byBillingErr error
	byID         *CanvasAudioAsset
	byIDErr      error
}

func (s *v122StubAudioStore) Create(_ context.Context, _ *CanvasAudioAsset) error { return s.createErr }
func (s *v122StubAudioStore) GetByIDForUser(_ context.Context, _ int64, _ string) (*CanvasAudioAsset, error) {
	return s.byID, s.byIDErr
}
func (s *v122StubAudioStore) GetByBillingRequestID(_ context.Context, _ int64, _ string) (*CanvasAudioAsset, error) {
	return s.byBilling, s.byBillingErr
}
func (s *v122StubAudioStore) ListForUser(_ context.Context, _ int64, _ CanvasAudioAssetFilter) ([]*CanvasAudioAsset, error) {
	return nil, nil
}
func (s *v122StubAudioStore) UpdateStatusAndContent(_ context.Context, _ *CanvasAudioAsset) error {
	return nil
}
func (s *v122StubAudioStore) DeleteForUser(_ context.Context, _ int64, _ string) (*CanvasAudioAsset, error) {
	return nil, nil
}

type v122StubAudioBlobs struct {
	puts    []string
	deletes []string
}

func (b *v122StubAudioBlobs) Put(_ context.Context, key, _ string, _ []byte) error {
	b.puts = append(b.puts, key)
	return nil
}
func (b *v122StubAudioBlobs) Open(_ context.Context, _ string) (io.ReadCloser, int64, string, error) {
	return nil, 0, "", errors.New("unused")
}
func (b *v122StubAudioBlobs) Delete(_ context.Context, key string) error {
	b.deletes = append(b.deletes, key)
	return nil
}

func v122MinimalWAV() []byte {
	// 44-byte valid RIFF/WAVE header with 2 bytes of PCM silence.
	wav := make([]byte, 46)
	copy(wav[0:4], "RIFF")
	wav[4] = 38
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	wav[16] = 16
	wav[20] = 1
	wav[22] = 1
	wav[24] = 0x80
	wav[25] = 0x3e
	wav[28] = 0x00
	wav[29] = 0x7d
	wav[32] = 2
	wav[34] = 16
	copy(wav[36:40], "data")
	wav[40] = 2
	return wav
}

func TestSaveCompletedAudioLostACKHandling(t *testing.T) {
	billingID := "req-lost-ack-1"
	dbErr := errors.New("connection reset by peer")

	t.Run("lookup failure preserves blob instead of deleting", func(t *testing.T) {
		store := &v122StubAudioStore{
			createErr:    dbErr,
			byBillingErr: errors.New("db still unreachable"),
		}
		blobs := &v122StubAudioBlobs{}
		svc := NewAudioStudioService(store, blobs, nil)

		got, err := svc.SaveCompletedAudio(context.Background(), 42, nil, CanvasAudioKindTTS, CanvasAudioSourceTTSGenerated, "voice", v122MinimalWAV(), "audio/wav", "qwen", "Ethan", &billingID, nil)
		require.ErrorIs(t, err, dbErr)
		require.Nil(t, got)
		require.Len(t, blobs.puts, 1)
		require.Empty(t, blobs.deletes, "must not delete blob when DB commit status cannot be verified")
	})

	t.Run("confirmed absent in DB deletes orphan blob", func(t *testing.T) {
		store := &v122StubAudioStore{
			createErr: dbErr,
		}
		blobs := &v122StubAudioBlobs{}
		svc := NewAudioStudioService(store, blobs, nil)

		got, err := svc.SaveCompletedAudio(context.Background(), 42, nil, CanvasAudioKindTTS, CanvasAudioSourceTTSGenerated, "voice", v122MinimalWAV(), "audio/wav", "qwen", "Ethan", &billingID, nil)
		require.ErrorIs(t, err, dbErr)
		require.Nil(t, got)
		require.Len(t, blobs.puts, 1)
		require.Equal(t, blobs.puts, blobs.deletes)
	})

	t.Run("committed row found by ID without billing key returns existing and keeps blob", func(t *testing.T) {
		existing := &CanvasAudioAsset{ID: "committed-id", StorageKey: "kept-key", Status: CanvasAudioStatusCompleted}
		store := &v122StubAudioStore{
			createErr: dbErr,
			byID:      existing,
		}
		blobs := &v122StubAudioBlobs{}
		svc := NewAudioStudioService(store, blobs, nil)

		got, err := svc.SaveCompletedAudio(context.Background(), 42, nil, CanvasAudioKindTTS, CanvasAudioSourceUserUpload, "voice", v122MinimalWAV(), "audio/wav", "", "", nil, nil)
		require.NoError(t, err)
		require.Equal(t, existing, got)
		// Since existing.StorageKey != newly generated storageKey, only the redundant new key is cleaned.
		require.Len(t, blobs.deletes, 1)
		require.NotEqual(t, existing.StorageKey, blobs.deletes[0])
	})
}
