package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const mediaPNG = "\x89PNG\r\n\x1a\nfixture"

type stubMediaToolsQuotaCache struct {
	mu      sync.Mutex
	counts  map[string]int
	expUnix map[string]int64
	failed  bool
}

func newStubMediaToolsQuotaCache() *stubMediaToolsQuotaCache {
	return &stubMediaToolsQuotaCache{counts: make(map[string]int), expUnix: make(map[string]int64)}
}

func (c *stubMediaToolsQuotaCache) GetUsed(_ context.Context, imageKey, sttKey string) (int, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed {
		return 0, 0, errors.New("cache unavailable")
	}
	return c.counts[imageKey], c.counts[sttKey], nil
}

func (c *stubMediaToolsQuotaCache) Reserve(_ context.Context, minuteKey, dailyKey string, perMinuteLimit, dailyLimit int, expireAtUnix int64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed {
		return 0, errors.New("cache unavailable")
	}
	if c.counts[minuteKey] >= perMinuteLimit {
		return -1, nil
	}
	if c.counts[dailyKey] >= dailyLimit {
		return -2, nil
	}
	c.counts[minuteKey]++
	c.counts[dailyKey]++
	c.expUnix[dailyKey] = expireAtUnix
	return c.counts[dailyKey], nil
}

func (c *stubMediaToolsQuotaCache) Refund(_ context.Context, dailyKey string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed {
		return errors.New("cache unavailable")
	}
	if c.counts[dailyKey] > 0 {
		c.counts[dailyKey]--
	}
	return nil
}

func TestMediaToolsModelNames(t *testing.T) {
	cfg := mediaConfig("http://localhost")
	cfg.MediaTools.APIKey = "private-token"
	s := NewMediaToolsService(cfg, nil)
	for _, name := range []string{"ZhengPeng7/BiRefNet", "big-lama", "GFPGANv1.4", "MLX Whisper large-v3-turbo", "SenseVoiceSmall (sherpa-onnx int8)", strings.Repeat("x", 80)} {
		require.True(t, s.safeModel(name), name)
	}
	for _, name := range []string{"https://host/model", "foo 10.0.0.1/bar", "v127.0.0.1x", "test/private-token", "a/../b", "a\nb", "a\tb", strings.Repeat("x", 81)} {
		require.False(t, s.safeModel(name), name)
	}
}

func TestMediaToolsAudioBrands(t *testing.T) {
	for brand, ext := range map[string]string{"qt  ": "mov", "M4P ": "m4a", "mp4a": "m4a", "3gp4": "3gp", "3gp5": "3gp", "3gp6": "3gp", "heic": ""} {
		require.Equal(t, ext, mediaExtension([]byte("\x00\x00\x00\x18ftyp"+brand), true), brand)
	}
}

func mediaInput() MediaToolsInput { return MediaToolsInput{Tool: "remove-bg", Image: []byte(mediaPNG)} }
func mediaConfig(base string) *config.Config {
	return &config.Config{MediaTools: config.MediaToolsConfig{Enabled: true, BaseURL: base, RequestTimeoutSeconds: 5, MaxConcurrent: 1, MaxQueue: 1, ImageDailyLimit: 20, STTDailyLimit: 10, PerMinuteLimit: 6, MaxImageBytes: 128, MaxAudioBytes: 256}}
}

func TestMediaToolsWindows(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(fmt.Sprintf("cache=%t", remote), func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(2026, 12, 26, 15, 58, 0, 0, time.UTC)
			var cache *stubMediaToolsQuotaCache
			var store MediaToolsQuotaCache
			if remote {
				cache = newStubMediaToolsQuotaCache()
				store = cache
			}
			cfg := mediaConfig("https://example.invalid")
			cfg.MediaTools.ImageDailyLimit = 1
			cfg.MediaTools.PerMinuteLimit = 2
			s := NewMediaToolsService(cfg, store)
			s.now = func() time.Time { return now }
			key, _, err := s.reserve(ctx, 7, false)
			require.NoError(t, err)
			require.Equal(t, "media_tools:quota:image:7:20261226", key)
			if remote {
				require.Equal(t, now.Add(62*time.Minute).Unix(), cache.expUnix[key])
			}
			_, _, err = s.reserve(ctx, 7, false)
			require.ErrorIs(t, err, ErrMediaToolsQuotaExceeded)
			_, _, err = s.reserve(ctx, 7, true)
			require.NoError(t, err)
			_, _, err = s.reserve(ctx, 7, true)
			require.ErrorIs(t, err, ErrMediaToolsRateLimited)
			_, _, err = s.reserve(ctx, 8, false)
			require.NoError(t, err)
			q, err := s.QuotaSnapshot(ctx, 7)
			require.NoError(t, err)
			require.Equal(t, 0, q.Image.Remaining)
			require.Equal(t, 9, q.STT.Remaining)
			require.Equal(t, "2026-12-27T00:00:00+08:00", q.ResetAt.Format(time.RFC3339))
			now = now.Add(time.Minute)
			_, _, err = s.reserve(ctx, 7, true)
			require.NoError(t, err)
			now = now.Add(time.Minute)
			_, _, err = s.reserve(ctx, 7, false)
			require.NoError(t, err)
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			require.NoError(t, s.refund(cancelled, key))
			q, err = s.QuotaSnapshot(ctx, 7)
			require.NoError(t, err)
			require.Equal(t, 1, q.Image.Used)
			require.Zero(t, q.STT.Used)
		})
	}
}

func TestMediaToolsAtomicReservation(t *testing.T) {
	for _, remote := range []bool{false, true} {
		var store MediaToolsQuotaCache
		if remote {
			store = newStubMediaToolsQuotaCache()
		}
		cfg := mediaConfig("https://example.invalid")
		cfg.MediaTools.PerMinuteLimit = 100
		s := NewMediaToolsService(cfg, store)
		var wg sync.WaitGroup
		var admitted atomic.Int32
		for range 50 {
			wg.Go(func() {
				_, _, err := s.reserve(context.Background(), 1, false)
				if err == nil {
					admitted.Add(1)
				} else if err != ErrMediaToolsQuotaExceeded {
					t.Errorf("unexpected error %v", err)
				}
			})
		}
		wg.Wait()
		require.EqualValues(t, 20, admitted.Load())
	}
}

func TestMediaToolsQueueAndCancel(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(mediaPNG))
	}))
	defer server.Close()
	defer close(release)
	s := NewMediaToolsService(mediaConfig(server.URL), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 2)
	run := func(ctx context.Context) { _, err := s.Run(ctx, 1, mediaInput()); done <- err }
	go run(context.Background())
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream not reached")
	}
	go run(ctx)
	require.Eventually(t, func() bool { q, _ := s.QuotaSnapshot(ctx, 1); return q.QueueDepth == 1 }, time.Second, time.Millisecond)
	_, err := s.Run(ctx, 1, mediaInput())
	require.ErrorIs(t, err, ErrMediaToolsBusy)
	_, err = s.Run(ctx, 1, MediaToolsInput{Tool: "remove-bg"})
	require.ErrorIs(t, err, ErrMediaToolsInvalidInput)
	cancel()
	require.ErrorIs(t, <-done, ErrMediaToolsUnavailable)
	q, _ := s.QuotaSnapshot(context.Background(), 1)
	require.Zero(t, q.QueueDepth)
	require.Equal(t, 1, q.Image.Used)
	release <- struct{}{}
	require.NoError(t, <-done)
}

func TestMediaToolsRefundAndFailClosed(t *testing.T) {
	cache := newStubMediaToolsQuotaCache()
	ctx := context.Background()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "secret traceback", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	cfg := mediaConfig(server.URL)
	cfg.MediaTools.PerMinuteLimit = 2
	s := NewMediaToolsService(cfg, cache)
	for i := 0; i < 2; i++ {
		_, err := s.Run(ctx, 3, mediaInput())
		require.ErrorIs(t, err, ErrMediaToolsUnavailable)
		server.Close()
	}
	q, err := s.QuotaSnapshot(ctx, 3)
	require.NoError(t, err)
	require.Zero(t, q.Image.Used)
	_, err = s.Run(ctx, 3, mediaInput())
	require.ErrorIs(t, err, ErrMediaToolsRateLimited)
	cache.mu.Lock()
	cache.failed = true
	cache.mu.Unlock()
	_, err = s.Run(ctx, 4, mediaInput())
	require.ErrorIs(t, err, ErrMediaToolsUnavailable)
	_, err = s.QuotaSnapshot(ctx, 4)
	require.ErrorIs(t, err, ErrMediaToolsUnavailable)
	require.EqualValues(t, 1, calls.Load())
	require.Empty(t, s.counts)
}

func TestMediaToolsValidation(t *testing.T) {
	cfg := mediaConfig("https://example.invalid")
	s := NewMediaToolsService(cfg, nil)
	ctx := context.Background()
	for _, in := range []MediaToolsInput{{Tool: "bad"}, {Tool: "remove-bg", Image: []byte("bad")}, {Tool: "inpaint", Image: []byte(mediaPNG)}, {Tool: "face-restore", Image: []byte(mediaPNG), Weight: math.NaN()}, {Tool: "face-restore", Image: []byte(mediaPNG), Weight: 1.01}, {Tool: "transcribe", File: []byte("fLaC"), Engine: "bad", Language: "en"}, {Tool: "transcribe", File: []byte("OggS"), Engine: "whisper", Language: "en/xx"}, {Tool: "transcribe", File: []byte(mediaPNG), Engine: "whisper", Language: "auto"}} {
		_, err := s.Run(ctx, 1, in)
		require.ErrorIs(t, err, ErrMediaToolsInvalidInput)
	}
	for _, in := range []MediaToolsInput{{Tool: "inpaint", Mask: make([]byte, 129)}, {Tool: "transcribe", File: make([]byte, 257)}} {
		_, err := s.Run(ctx, 1, in)
		require.ErrorIs(t, err, ErrMediaToolsFileTooLarge)
	}
	for _, b := range []string{"ID3x", "fLaC", "OggS", "RIFFxxxxWAVE", "xxxxftypM4A ", "xxxxftypmp42", "\x1a\x45\xdf\xa3\x9f\x42\x82\x84webm"} {
		require.NotEmpty(t, mediaExtension([]byte(b), true), "%q", b)
	}
	for _, b := range []string{mediaPNG, "\xff\xd8\xffx", "RIFFxxxxWEBPVP8 "} {
		require.NotEmpty(t, mediaExtension([]byte(b), false))
	}
	require.Empty(t, s.counts)
	cfg.MediaTools.Enabled = false
	_, err := NewMediaToolsService(cfg, nil).Run(ctx, 1, mediaInput())
	require.ErrorIs(t, err, ErrMediaToolsDisabled)
}

func TestMediaToolsTokenFileAndRedirect(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer file-value" {
			t.Error("wrong bearer")
		}
		http.Redirect(w, r, "/forbidden", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	cfg := mediaConfig(server.URL)
	cfg.MediaTools.APIKey = "fallback"
	cfg.MediaTools.APIKeyFile = filepath.Join(t.TempDir(), "token")
	s := NewMediaToolsService(cfg, nil)
	require.ErrorIs(t, s.Availability(), ErrMediaToolsUnavailable)
	require.NoError(t, os.WriteFile(cfg.MediaTools.APIKeyFile, []byte(" file-value\n"), 0600))
	s = NewMediaToolsService(cfg, nil)
	_, err := s.Run(context.Background(), 1, mediaInput())
	require.ErrorIs(t, err, ErrMediaToolsUnavailable)
	require.EqualValues(t, 1, calls.Load())
	q, _ := s.QuotaSnapshot(context.Background(), 1)
	require.Zero(t, q.Image.Used)
}
