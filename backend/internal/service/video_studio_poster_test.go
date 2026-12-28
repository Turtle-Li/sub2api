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

func (c *stubPosterCache) ReleaseStudioPoster(_ context.Context, key, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if string(c.values[key]) == token {
		delete(c.values, key)
		delete(c.ttls, key)
	}
	return nil
}

func TestCCVideoArchiveWithoutFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	gw := &OpenAIGatewayService{cfg: &config.Config{}}
	gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{saveResult: true}, newFakeMediaCloudObjectStore(), nil, gw.cfg))
	j := VideoStudioJob{ID: "stage", UserID: 1, Model: CCVideoModel, Status: "running"}
	file, err := downloadCCVideo(t.Context(), func(context.Context) (*http.Response, error) { return ccTestHTTP("0000ftypisomtestvideo"), nil }, 45*time.Second)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	key := "u1/stage/video-test.mp4"
	info, err := gw.putVideoAttempt(t.Context(), key, file)
	require.NoError(t, err)
	require.NoError(t, gw.recordVideoAttempt(t.Context(), &j, key, info))
	require.NotEmpty(t, j.MediaObjectKey)
	require.Empty(t, j.PosterObjectKey)
	require.False(t, j.Visible(time.Now()).MediaArchived)
	_, _, _, err = gw.OpenArchivedVideoStudioContent(t.Context(), j)
	require.ErrorIs(t, err, ErrMediaCloudUnavailable)
	j.Status = "completed"
	require.True(t, j.Visible(time.Now()).MediaArchived)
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

	gw.CaptureVideoStudioMedia(t.Context(), &job, &StudioPosterSource{receipt: job.Receipt, open: func(context.Context) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }}, nil)
	require.NotContains(t, cache.values, job.posterKey()+":archive")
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

type stubPresignMediaStore struct {
	*fakeMediaCloudObjectStore
	signedURL string
	signErr   error
}

func (s *stubPresignMediaStore) PresignGet(_ context.Context, key, filename string, expires time.Duration) (string, error) {
	if s.signErr != nil {
		return "", s.signErr
	}
	return s.signedURL, nil
}

func TestPresignArchivedVideoStudioContentAndCCVideoURL(t *testing.T) {
	cfg := &config.Config{}
	cfg.BatchImage.DeliveryCOSPrefix = "sub2-batch-image/prod/"
	cfg.BatchImage.DeliveryCOSBucket = "image-1309919944"
	cfg.BatchImage.DeliveryCDNBaseURL = "https://img.totools.cn"
	cfg.BatchImage.DeliveryCOSEndpoint = "https://cos.ap-shanghai.myqcloud.com"

	t.Run("signs trusted domestic CDN URL and clamps TTL", func(t *testing.T) {
		store := &stubPresignMediaStore{
			fakeMediaCloudObjectStore: newFakeMediaCloudObjectStore(),
			signedURL:                 "https://img.totools.cn/sub2-batch-image/prod/video-studio/u1/job-1/video.mp4?sign=ok",
		}
		gw := &OpenAIGatewayService{cfg: cfg}
		gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{saveResult: true}, store, nil, cfg))

		exp := time.Now().Add(5 * time.Minute)
		res, err := gw.PresignArchivedVideoStudioContent(t.Context(), VideoStudioJob{
			ID:               "job-1",
			Status:           "completed",
			MediaObjectKey:   "sub2-batch-image/prod/video-studio/u1/job-1/video.mp4",
			MediaContentType: "video/mp4",
			MediaExpiresAt:   &exp,
		}, nil)
		require.NoError(t, err)
		require.True(t, res.Direct)
		require.Equal(t, store.signedURL, res.URL)
		require.Equal(t, "video/mp4", res.ContentType)
		require.Equal(t, "video-job-1.mp4", res.Filename)
		require.LessOrEqual(t, res.ExpiresAt, exp.Unix()+1)

		ccRes, err := gw.PresignCCVideoURL(t.Context(), &DurableVideoJob{
			ID:             "cc-id-1",
			PublicID:       "ccv_0123456789abcdef0123456789abcdef",
			State:          "completed",
			CCDeliveryType: "cos",
			CreatedAt:      time.Now(),
		}, nil)
		require.NoError(t, err)
		require.True(t, ccRes.Direct)
		require.Equal(t, store.signedURL, ccRes.URL)
	})

	t.Run("rejects untrusted host or unarchived job with direct=false", func(t *testing.T) {
		store := &stubPresignMediaStore{
			fakeMediaCloudObjectStore: newFakeMediaCloudObjectStore(),
			signedURL:                 "https://evil.example.com/video.mp4?sign=bad",
		}
		gw := &OpenAIGatewayService{cfg: cfg}
		gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{saveResult: true}, store, nil, cfg))

		res, err := gw.PresignArchivedVideoStudioContent(t.Context(), VideoStudioJob{
			ID:             "job-2",
			Status:         "completed",
			MediaObjectKey: "sub2-batch-image/prod/video-studio/u1/job-2/video.mp4",
		}, nil)
		require.NoError(t, err)
		require.False(t, res.Direct)
		require.Empty(t, res.URL)

		unarchived, err := gw.PresignArchivedVideoStudioContent(t.Context(), VideoStudioJob{
			ID:     "job-3",
			Status: "completed",
		}, nil)
		require.NoError(t, err)
		require.False(t, unarchived.Direct)
	})
}
