package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func buildTestWAV(durationSec int, sampleRate uint32) []byte {
	channels := uint16(1)
	bitsPerSample := uint16(16)
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample) / 8
	blockAlign := channels * bitsPerSample / 8
	dataSize := byteRate * uint32(durationSec)

	buf := &bytes.Buffer{}
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	_, _ = buf.WriteString("WAVE")
	_, _ = buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, channels)
	_ = binary.Write(buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(buf, binary.LittleEndian, byteRate)
	_ = binary.Write(buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(buf, binary.LittleEndian, bitsPerSample)
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataSize)
	_, _ = buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

type memAudioAssetStore struct {
	mu     sync.Mutex
	assets map[string]*CanvasAudioAsset
}

func newMemAudioAssetStore() *memAudioAssetStore {
	return &memAudioAssetStore{assets: make(map[string]*CanvasAudioAsset)}
}

func (s *memAudioAssetStore) Create(_ context.Context, asset *CanvasAudioAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *asset
	s.assets[asset.ID] = &cp
	return nil
}

func (s *memAudioAssetStore) GetByIDForUser(_ context.Context, userID int64, assetID string) (*CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assets[assetID]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	cp := *a
	return &cp, nil
}

func (s *memAudioAssetStore) GetByBillingRequestID(_ context.Context, userID int64, billingRequestID string) (*CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.assets {
		if a.UserID == userID && a.BillingRequestID != nil && *a.BillingRequestID == billingRequestID {
			cp := *a
			return &cp, nil
		}
	}
	return nil, nil
}

func (s *memAudioAssetStore) ListForUser(_ context.Context, userID int64, filter CanvasAudioAssetFilter) ([]*CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*CanvasAudioAsset, 0)
	for _, a := range s.assets {
		if a.UserID != userID {
			continue
		}
		if filter.BoardID != "" && (a.BoardID == nil || *a.BoardID != filter.BoardID) {
			continue
		}
		if filter.Kind != "" && a.Kind != filter.Kind {
			continue
		}
		cp := *a
		out = append(out, &cp)
	}
	return out, nil
}

func (s *memAudioAssetStore) UpdateStatusAndContent(_ context.Context, asset *CanvasAudioAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.assets[asset.ID]
	if !ok || cur.UserID != asset.UserID {
		return ErrAudioAssetStateConflict
	}
	if cur.Status != CanvasAudioStatusPending && cur.Status != CanvasAudioStatusProcessing {
		return ErrAudioAssetStateConflict
	}
	cp := *asset
	if asset.Metadata != nil {
		mc := *asset.Metadata
		cp.Metadata = &mc
	}
	s.assets[asset.ID] = &cp
	return nil
}

func (s *memAudioAssetStore) DeleteForUser(_ context.Context, userID int64, assetID string) (*CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assets[assetID]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	delete(s.assets, assetID)
	cp := *a
	return &cp, nil
}

type memAudioBlobStore struct {
	mu    sync.Mutex
	files map[string][]byte
	mimes map[string]string
}

func newMemAudioBlobStore() *memAudioBlobStore {
	return &memAudioBlobStore{files: make(map[string][]byte), mimes: make(map[string]string)}
}

func (b *memAudioBlobStore) Put(_ context.Context, key, contentType string, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[key] = append([]byte(nil), data...)
	b.mimes[key] = contentType
	return nil
}

func (b *memAudioBlobStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, ok := b.files[key]
	if !ok {
		return nil, 0, "", os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), int64(len(raw)), b.mimes[key], nil
}

func (b *memAudioBlobStore) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, key)
	delete(b.mimes, key)
	return nil
}

type stubBGMProvider struct {
	id         string
	taskID     string
	audioBytes []byte
}

func (p *stubBGMProvider) ID() string { return p.id }

func (p *stubBGMProvider) CatalogModels(_ context.Context) []AudioStudioModel {
	return []AudioStudioModel{{ID: "suno-v5", Name: "Suno V5", Provider: p.id}}
}

func (p *stubBGMProvider) Submit(_ context.Context, _ BGMGenerationRequest) (string, error) {
	return p.taskID, nil
}

func (p *stubBGMProvider) Poll(_ context.Context, taskID string) (BGMTaskStatus, error) {
	if taskID != p.taskID {
		return BGMTaskStatus{Status: CanvasAudioStatusFailed, ErrorMessage: "not found"}, nil
	}
	return BGMTaskStatus{
		Status:     CanvasAudioStatusCompleted,
		AudioBytes: p.audioBytes,
		MimeType:   "audio/wav",
		DurationMS: 2000,
	}, nil
}

func TestSniffAudioMIMEAndWAVDuration(t *testing.T) {
	wav := buildTestWAV(2, 16000)
	mime, ext, ok := SniffAudioMIME(wav, "")
	require.True(t, ok)
	require.Equal(t, "audio/wav", mime)
	require.Equal(t, "wav", ext)
	require.Equal(t, 2000, ProbeAudioDurationMS(context.Background(), wav, mime))

	mp3 := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 128)...)
	mime, ext, ok = SniffAudioMIME(mp3, "")
	require.True(t, ok)
	require.Equal(t, "audio/mpeg", mime)
	require.Equal(t, "mp3", ext)

	// Non-audio payload (HTML/script smuggling) must be rejected.
	_, _, ok = SniffAudioMIME([]byte("<html><script>alert(1)</script></html>"), "audio/mpeg")
	require.False(t, ok)
}

func TestIsAudioStudioTTSModel(t *testing.T) {
	require.True(t, IsAudioStudioTTSModel("qwen-audio-3.1-tts-plus"))
	require.True(t, IsAudioStudioTTSModel("gpt-4o-mini-tts"))
	require.True(t, IsAudioStudioTTSModel("tts-1-hd"))
	require.True(t, IsAudioStudioTTSModel("gemini-2.5-flash-preview-tts"))
	require.True(t, IsAudioStudioTTSModel("grok-tts"))

	require.False(t, IsAudioStudioTTSModel("gpt-4o-realtime-preview"))
	require.False(t, IsAudioStudioTTSModel("qwen-tts-realtime"))
	require.False(t, IsAudioStudioTTSModel("whisper-1"))
	require.False(t, IsAudioStudioTTSModel("gpt-4o-transcribe"))
	require.False(t, IsAudioStudioTTSModel("gpt-6.2"))
}

func TestAudioStudioServiceTenantIsolationAndBGMPluginSlot(t *testing.T) {
	ctx := context.Background()
	store := newMemAudioAssetStore()
	blobs := newMemAudioBlobStore()
	svc := NewAudioStudioService(store, blobs, nil)

	// Without registered BGM provider, SubmitBGM returns ErrBGMProviderNotConfigured.
	require.False(t, svc.BGMRegistry().Enabled())
	_, err := svc.SubmitBGM(ctx, 101, nil, "配乐", BGMGenerationRequest{Prompt: "cinematic orchestral"})
	require.ErrorIs(t, err, ErrBGMProviderNotConfigured)

	// Save audio for user 101 and verify user 202 cannot read or delete it.
	wav := buildTestWAV(1, 16000)
	reqID := "tts-req-001"
	asset, err := svc.SaveCompletedAudio(ctx, 101, nil, CanvasAudioKindTTS, CanvasAudioSourceTTSGenerated, "镜1旁白", wav, "audio/wav", "qwen-audio-3.1-tts-plus", "Cherry", &reqID, &CanvasAudioMetadata{Text: "你好世界"})
	require.NoError(t, err)
	require.Equal(t, 1000, asset.DurationMS)
	require.Equal(t, CanvasAudioStatusCompleted, asset.Status)

	// Same user can read; foreign user gets ErrAudioAssetNotFound.
	found, err := svc.GetAssetForUser(ctx, 101, asset.ID)
	require.NoError(t, err)
	require.Equal(t, asset.ID, found.ID)

	_, err = svc.GetAssetForUser(ctx, 202, asset.ID)
	require.ErrorIs(t, err, ErrAudioAssetNotFound)

	_, _, _, _, err = svc.OpenAssetContent(ctx, 202, asset.ID)
	require.ErrorIs(t, err, ErrAudioAssetNotFound)

	require.ErrorIs(t, svc.DeleteAssetForUser(ctx, 202, asset.ID), ErrAudioAssetNotFound)

	// Registering a future BGMProvider activates the plugin slot end-to-end.
	svc.BGMRegistry().Register(&stubBGMProvider{id: "suno", taskID: "bgm-task-1", audioBytes: buildTestWAV(2, 16000)})
	require.True(t, svc.BGMRegistry().Enabled())
	bgmAsset, err := svc.SubmitBGM(ctx, 101, nil, "霓虹夜景", BGMGenerationRequest{Model: "suno-v5", Prompt: "cyberpunk synthwave", Instrumental: true})
	require.NoError(t, err)
	require.Equal(t, CanvasAudioStatusProcessing, bgmAsset.Status)

	polled, err := svc.GetAssetForUser(ctx, 101, bgmAsset.ID)
	require.NoError(t, err)
	require.Equal(t, CanvasAudioStatusCompleted, polled.Status)
	require.Equal(t, 2000, polled.DurationMS)
	require.Greater(t, polled.ByteSize, int64(44))
}
