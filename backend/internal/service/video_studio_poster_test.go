//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type stubPosterCache struct {
	GatewayCache
	mu     sync.Mutex
	values map[string][]byte
	ttls   map[string]time.Duration
}

func newStubPosterCache() *stubPosterCache {
	return &stubPosterCache{
		values: make(map[string][]byte),
		ttls:   make(map[string]time.Duration),
	}
}

func (c *stubPosterCache) ClaimStudioPoster(_ context.Context, key, lease string, ttl time.Duration) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.values[key]; exists {
		return false, nil
	}
	c.values[key] = []byte(lease)
	c.ttls[key] = ttl
	return true, nil
}

func (c *stubPosterCache) SaveStudioPoster(_ context.Context, key, lease string, image []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if string(c.values[key]) != lease {
		return nil
	}
	cp := make([]byte, len(image))
	copy(cp, image)
	c.values[key] = cp
	c.ttls[key] = ttl
	return nil
}

func (c *stubPosterCache) StudioPosterSizes(_ context.Context, keys []string) ([]int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]int64, len(keys))
	for i, k := range keys {
		out[i] = int64(len(c.values[k]))
	}
	return out, nil
}

func (c *stubPosterCache) StudioPosterBytes(_ context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.values[key], nil
}

func TestCaptureVideoStudioMediaArchiveNotBlockedByCachedPoster(t *testing.T) {
	const movie = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41"
	cache := newStubPosterCache()
	cos := newFakeMediaCloudObjectStore()
	cfg := &config.Config{}
	cfg.BatchImage.DeliveryCOSPrefix = "sub2-batch-image/prod/"
	gw := &OpenAIGatewayService{
		cfg:   cfg,
		cache: cache,
	}
	gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{saveResult: true}, cos, nil, cfg))

	job := VideoStudioJob{
		ID:        "job-archive-retry",
		UserID:    1,
		GroupID:   50,
		KeyID:     VideoStudioWalletSlot,
		Model:     CCVideoModel,
		Status:    "completed",
		Receipt:   "ccv_cached_poster_1",
		CreatedAt: time.Now(),
	}
	// Pre-populate the 24h poster cache key, simulating an earlier run where
	// poster extraction succeeded while COS archiving failed transiently.
	cache.values[job.posterKey()] = []byte("cached-jpeg-placeholder")
	cache.ttls[job.posterKey()] = 24 * time.Hour

	downloads := 0
	src := &StudioPosterSource{
		receipt: job.Receipt,
		open: func(context.Context) (*http.Response, error) {
			downloads++
			res := ccTestHTTP(movie)
			res.Header.Set("Content-Type", "video/mp4")
			return res, nil
		},
	}

	gw.CaptureVideoStudioMedia(t.Context(), &job, src, nil)
	require.Equal(t, 1, downloads)
	require.NotEmpty(t, job.MediaObjectKey)
	require.True(t, strings.HasPrefix(job.MediaObjectKey, "sub2-batch-image/prod/"))
	require.Equal(t, int64(len(movie)), job.MediaSizeBytes)
	// Archive lock key uses short dedup TTL and is never overwritten with 24h poster TTL.
	require.LessOrEqual(t, cache.ttls[job.posterKey()+":archive"], 6*time.Minute)

	rc, size, ct, err := gw.OpenArchivedVideoStudioContent(t.Context(), job)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, int64(len(movie)), size)
	require.Equal(t, "video/mp4", ct)
	require.Equal(t, movie, string(got))
}
