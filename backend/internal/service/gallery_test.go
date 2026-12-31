package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type galleryFixture struct {
	GalleryStore
	mu           sync.Mutex
	st           GalleryStatus
	seeds        []GalleryItem
	saved        GalleryItem
	hasSaved     bool
	attempts     int
	maxAttempts  int
	nextAttempt  time.Time
	lastErr      string
	query        GalleryQuery
	insertErr    error
	sourcePrompt string
	completeFail bool
}

func (r *galleryFixture) Seed(_ context.Context, items []GalleryItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seeds = items
	return nil
}

func (r *galleryFixture) Status(context.Context, int64) (GalleryStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st, nil
}

func (r *galleryFixture) Source(_ context.Context, user int64, kind, id string) (GallerySource, error) {
	if user != 17 || kind != "canvas_export" || id != "export" {
		return GallerySource{}, ErrGallerySource
	}
	prompt := r.sourcePrompt
	if prompt == "" {
		prompt = "private prompt"
	}
	return GallerySource{Kind: "video", Key: "private/export", Prompt: prompt, Author: "alice@example.test", Ratio: "16:9", DurationMS: 12000}, nil
}

func (r *galleryFixture) SourceForProcessing(ctx context.Context, user int64, kind, id, _ string) (GallerySource, error) {
	return r.Source(ctx, user, kind, id)
}

func (r *galleryFixture) Insert(_ context.Context, item *GalleryItem, v string, accept bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.insertErr != nil {
		return r.insertErr
	}
	if accept {
		r.st.Version = v
	}
	r.saved = *item
	r.hasSaved = true
	r.attempts = 0
	if r.maxAttempts <= 0 {
		r.maxAttempts = galleryPublishDefaultMax
	}
	r.nextAttempt = time.Now().Add(-time.Second)
	r.lastErr = ""
	return nil
}

func (r *galleryFixture) ClaimNextProcessing(_ context.Context, _ time.Duration) (*GalleryPublishJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.hasSaved || r.saved.Status != "processing" {
		return nil, nil
	}
	r.attempts++
	return &GalleryPublishJob{
		Item:        r.saved,
		Attempts:    r.attempts,
		MaxAttempts: r.maxAttempts,
	}, nil
}

func (r *galleryFixture) CompletePublish(_ context.Context, item *GalleryItem) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.completeFail || !r.hasSaved || r.saved.PublicID != item.PublicID || r.saved.Status != "processing" {
		return false, nil
	}
	r.saved.Status = "published"
	r.saved.Channel = item.Channel
	r.saved.Tags = append([]string(nil), item.Tags...)
	r.saved.Model = item.Model
	r.saved.Ratio = item.Ratio
	r.saved.DurationMS = item.DurationMS
	r.saved.Prompt = item.Prompt
	r.saved.MediaType = item.MediaType
	r.saved.MediaURL = item.MediaURL
	r.saved.PosterURL = item.PosterURL
	r.saved.Watermark = item.Watermark
	r.saved.PublishError = ""
	return true, nil
}

func (r *galleryFixture) ReschedulePublish(_ context.Context, publicID string, nextAt time.Time, lastErr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saved.PublicID == publicID && r.saved.Status == "processing" {
		r.nextAttempt = nextAt
		r.lastErr = lastErr
	}
	return nil
}

func (r *galleryFixture) MarkPublishFailed(_ context.Context, publicID string, lastErr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saved.PublicID == publicID && r.saved.Status == "processing" {
		r.saved.Status = "failed"
		r.saved.PublishError = lastErr
		r.lastErr = lastErr
	}
	return nil
}

func (r *galleryFixture) List(_ context.Context, q GalleryQuery) ([]GalleryItem, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.query = q
	if !r.hasSaved {
		return nil, 0, nil
	}
	if q.Status != "" && r.saved.Status != q.Status {
		return nil, 0, nil
	}
	if q.Owner > 0 && r.saved.UserID != q.Owner {
		return nil, 0, nil
	}
	if q.PublicID != "" && r.saved.PublicID != q.PublicID {
		return nil, 0, nil
	}
	return []GalleryItem{r.saved}, 1, nil
}

func (r *galleryFixture) Mutate(_ context.Context, _ string, _ GalleryMutation) (GalleryItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved.Status = "withdrawn"
	return r.saved, nil
}

type galleryBlobFixture struct{ CanvasExportBlobStore }

func (galleryBlobFixture) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	if key != "private/export" {
		return nil, 0, "", ErrGallerySource
	}
	return io.NopCloser(strings.NewReader("original")), 8, "video/mp4", nil
}

type galleryBucketFixture struct {
	BackupObjectStore
	objects      map[string]string
	cacheControl map[string]string
}

func (b galleryBucketFixture) UploadFile(_ context.Context, k, path, ct string) (int64, error) {
	return b.UploadFileWithCacheControl(context.Background(), k, path, ct, "")
}

func (b galleryBucketFixture) UploadFileWithCacheControl(_ context.Context, k, path, ct, cc string) (int64, error) {
	data, err := os.ReadFile(path)
	b.objects[k] = ct + ":" + string(data)
	if b.cacheControl != nil {
		b.cacheControl[k] = cc
	}
	return int64(len(data)), err
}

func (b galleryBucketFixture) Delete(_ context.Context, k string) error {
	delete(b.objects, k)
	return nil
}

func TestGalleryPublishAsyncRemoteAndCleanup(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "original" || r.URL.RequestURI() != "/gallery?kind=video" {
			t.Error("invalid render input")
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(body))
		if r.Header.Get(canvasrender.GalleryDigestHeader) != digest || !canvasrender.VerifyPayload("testing", r.Header.Get(canvasrender.HeaderTimestamp), r.Header.Get(canvasrender.HeaderSignature), canvasrender.GalleryPayload("video", digest), time.Now()) {
			t.Error("invalid signature")
		}
		mp := multipart.NewWriter(w)
		w.Header().Set("Content-Type", mp.FormDataContentType())
		w.Header().Set("X-Gallery-Width", "848")
		w.Header().Set("X-Gallery-Height", "480")
		w.Header().Set(canvasrender.HeaderDurationMS, "12345")
		for _, name := range []string{"public.mp4", "poster.webp"} {
			part, _ := mp.CreateFormFile("file", name)
			_, _ = part.Write([]byte("marked-" + name))
		}
		_ = mp.Close()
	}))
	defer remote.Close()
	cfg := &config.Config{Gallery: config.GalleryConfig{Enabled: true, GuidelineVersion: "v1", WatermarkMode: "dynamic_dual", PublicBaseURL: "https://example.test", R2AccountID: "test", R2Bucket: "gallery", R2AccessKeyID: "test", R2SecretAccessKey: "test"}}
	cfg.Gateway.CanvasExport = config.CanvasExportConfig{Mode: "remote", RemoteURL: remote.URL, RemoteSecret: "testing"}
	repo := &galleryFixture{sourcePrompt: "顶级国风仙侠剑修御剑飞行"}
	bucket := galleryBucketFixture{objects: map[string]string{}, cacheControl: map[string]string{}}
	svc := NewGalleryService(cfg, repo, nil, nil, galleryBlobFixture{}, func(_ context.Context, c *BackupS3Config) (BackupObjectStore, error) {
		require.Equal(t, "auto", c.Region)
		require.True(t, c.ForcePathStyle)
		require.Equal(t, "gallery", c.Bucket)
		require.Equal(t, "https://test.r2.cloudflarestorage.com", c.Endpoint)
		return bucket, nil
	})
	ctx := t.Context()
	p := GalleryPublish{SourceType: "canvas_export", SourceID: "export", Channel: "canvas", Title: "剑修破苍穹", Tags: []string{"电商产品"}}
	_, err := svc.Publish(ctx, 17, p)
	require.ErrorIs(t, err, ErrGalleryGuidelines)
	repo.st.Banned = true
	p.Accept = true
	_, err = svc.Publish(ctx, 17, p)
	require.ErrorIs(t, err, ErrGalleryBanned)
	repo.st.Banned = false
	_, err = svc.Publish(ctx, 18, p)
	require.ErrorIs(t, err, ErrGallerySource)

	// Publish returns immediately with processing status and server-classified tags (ignoring user-supplied mismatched tags).
	queued, err := svc.Publish(ctx, 17, p)
	require.NoError(t, err)
	require.Equal(t, "v1", repo.st.Version)
	require.Equal(t, "processing", queued.Status)
	require.Equal(t, "al***", queued.Author)
	require.Empty(t, queued.MediaURL)
	require.Equal(t, []string{"国风仙侠"}, queued.Tags)
	require.Empty(t, repo.saved.Prompt)
	require.Empty(t, bucket.objects)

	// Author can view their own processing item; anonymous viewers cannot.
	_, err = svc.Detail(ctx, queued.PublicID, 0)
	require.ErrorIs(t, err, ErrGalleryNotFound)
	mineDetail, err := svc.Detail(ctx, queued.PublicID, 17)
	require.NoError(t, err)
	require.Equal(t, "processing", mineDetail.Status)

	// Background worker processes the queued item, uploads with immutable cache-control, and marks published.
	processed, err := svc.ProcessNextPublish(ctx)
	require.NoError(t, err)
	require.True(t, processed)
	item := repo.saved
	require.Equal(t, "published", item.Status)
	require.Equal(t, "16:9", item.Ratio)
	require.EqualValues(t, 12345, item.DurationMS)
	require.Equal(t, "https://example.test/community/public/videos/"+item.PublicID+".mp4", item.MediaURL)
	require.Equal(t, "video/mp4:marked-public.mp4", bucket.objects["community/public/videos/"+item.PublicID+".mp4"])
	require.Equal(t, "image/webp:marked-poster.webp", bucket.objects["community/public/posters/"+item.PublicID+".webp"])
	require.Equal(t, galleryImmutableCacheControl, bucket.cacheControl["community/public/posters/"+item.PublicID+".webp"])
	require.Equal(t, galleryImmutableCacheControl, bucket.cacheControl["community/public/videos/"+item.PublicID+".mp4"])

	repo.saved.Prompt = "should not leak"
	page, err := svc.List(ctx, GalleryQuery{Status: "removed", Limit: 100})
	require.NoError(t, err)
	require.Equal(t, 60, repo.query.Limit)
	require.Equal(t, "published", repo.query.Status)
	require.Empty(t, page.Items[0].SourceID)
	require.Empty(t, page.Items[0].UserID)
	require.Empty(t, page.Items[0].Prompt)

	p.Accept = false
	repo.insertErr = ErrGalleryDuplicate
	_, err = svc.Publish(ctx, 17, p)
	require.ErrorIs(t, err, ErrGalleryDuplicate)
	require.Len(t, bucket.objects, 2)
	_, err = svc.Mutate(ctx, item.PublicID, GalleryMutation{Actor: 17, Action: "withdraw"})
	require.NoError(t, err)
	require.Empty(t, bucket.objects)

	// The local fallback serves only the published derivative, gated by public status.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	repo.insertErr = nil
	cfg.Gallery.R2AccountID = ""
	cfg.Gallery.R2AccessKeyID = ""
	cfg.Gallery.R2SecretAccessKey = ""
	local := NewGalleryService(cfg, repo, nil, nil, galleryBlobFixture{}, nil)
	localQueued, err := local.Publish(ctx, 17, p)
	require.NoError(t, err)
	require.Equal(t, "processing", localQueued.Status)
	processed, err = local.ProcessNextPublish(ctx)
	require.NoError(t, err)
	require.True(t, processed)
	localItem := repo.saved
	require.True(t, strings.HasPrefix(localItem.MediaURL, galleryLocalURL))
	f, ct, err := local.LocalMedia(ctx, localItem.PublicID, localItem.PublicID+".mp4")
	require.NoError(t, err)
	data, err := io.ReadAll(f)
	_ = f.Close()
	require.NoError(t, err)
	require.Equal(t, "video/mp4", ct)
	require.Equal(t, "marked-public.mp4", string(data))
	_, _, err = local.LocalMedia(ctx, localItem.PublicID, "../source")
	require.ErrorIs(t, err, ErrGalleryNotFound)
	_, err = local.Mutate(ctx, localItem.PublicID, GalleryMutation{Actor: 17, Action: "withdraw"})
	require.NoError(t, err)
	_, err = os.Stat(f.Name())
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestGalleryAsyncRetryThenSucceedAndWithdrawCleanup(t *testing.T) {
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		mp := multipart.NewWriter(w)
		w.Header().Set("Content-Type", mp.FormDataContentType())
		w.Header().Set("X-Gallery-Width", "540")
		w.Header().Set("X-Gallery-Height", "960")
		w.Header().Set(canvasrender.HeaderDurationMS, "8000")
		for _, name := range []string{"public.mp4", "poster.webp"} {
			part, _ := mp.CreateFormFile("file", name)
			_, _ = part.Write([]byte("ok-" + name))
		}
		_ = mp.Close()
	}))
	defer remote.Close()

	cfg := &config.Config{Gallery: config.GalleryConfig{Enabled: true, GuidelineVersion: "v1", WatermarkMode: "dynamic_dual", PublicBaseURL: "https://example.test", R2AccountID: "test", R2Bucket: "gallery", R2AccessKeyID: "test", R2SecretAccessKey: "test"}}
	cfg.Gateway.CanvasExport = config.CanvasExportConfig{Mode: "remote", RemoteURL: remote.URL, RemoteSecret: "testing"}
	repo := &galleryFixture{st: GalleryStatus{Version: "v1"}, maxAttempts: 3}
	bucket := galleryBucketFixture{objects: map[string]string{}}
	svc := NewGalleryService(cfg, repo, nil, nil, galleryBlobFixture{}, func(context.Context, *BackupS3Config) (BackupObjectStore, error) {
		return bucket, nil
	})
	ctx := t.Context()

	queued, err := svc.Publish(ctx, 17, GalleryPublish{SourceType: "canvas_export", SourceID: "export", Channel: "video", Title: "普通测试视频"})
	require.NoError(t, err)
	require.Equal(t, "processing", queued.Status)
	require.Empty(t, queued.Tags)

	// First attempt fails transiently -> stays processing and reschedules with backoff.
	ok, err := svc.ProcessNextPublish(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "processing", repo.saved.Status)
	require.NotEmpty(t, repo.lastErr)
	require.True(t, repo.nextAttempt.After(time.Now()))

	// Second attempt succeeds -> transitions to published.
	ok, err = svc.ProcessNextPublish(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "published", repo.saved.Status)
	require.Equal(t, "9:16", repo.saved.Ratio)
	require.Len(t, bucket.objects, 2)

	// If withdrawn mid-render (CompletePublish returns false), uploaded objects are cleaned up immediately.
	bucket.objects = map[string]string{}
	repo.hasSaved = false
	repo.completeFail = true
	_, err = svc.Publish(ctx, 17, GalleryPublish{SourceType: "canvas_export", SourceID: "export", Channel: "video", Title: "撤回测试"})
	require.NoError(t, err)
	ok, err = svc.ProcessNextPublish(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, bucket.objects)

	// Exceeding max attempts marks item failed.
	repo.completeFail = false
	repo.maxAttempts = 1
	svcFail := NewGalleryService(cfg, repo, nil, nil, galleryBlobFixture{}, func(context.Context, *BackupS3Config) (BackupObjectStore, error) {
		return nil, errors.New("r2 outage")
	})
	_, err = svcFail.Publish(ctx, 17, GalleryPublish{SourceType: "canvas_export", SourceID: "export", Channel: "video", Title: "重试耗尽测试"})
	require.NoError(t, err)
	ok, err = svcFail.ProcessNextPublish(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "failed", repo.saved.Status)
	require.NotEmpty(t, repo.saved.PublishError)
}

func TestGallerySeedCasesAndValidation(t *testing.T) {
	cases := gallerySeeds("https://example.test/")
	require.Len(t, cases, 14)
	seen := map[string]bool{}
	for _, c := range cases {
		require.False(t, seen[c.PublicID])
		seen[c.PublicID] = true
		require.True(t, c.Featured && c.PromptPublic)
		require.NotEmpty(t, c.Prompt)
		require.Equal(t, "https://example.test/case-library/videos/"+c.PublicID+".mp4", c.MediaURL)
		require.Equal(t, "https://example.test/case-library/posters/"+c.PublicID+".webp", c.PosterURL)
	}
	require.True(t, seen["t1_kling_beasts_20s"] && seen["f4_flash_atlantis_15s"])
	for _, tags := range [][]string{{"a", "b", "c", "d"}, {strings.Repeat("图", 17)}, {"  "}} {
		p := GalleryPublish{Title: "title", Channel: "image", SourceType: "image_job", SourceID: "id", Tags: tags}
		require.ErrorIs(t, p.validate(), ErrGalleryInvalid)
	}
	p := GalleryPublish{SourceType: "official"}
	require.ErrorIs(t, p.validate(), ErrGallerySource)
	require.NotContains(t, galleryAuthor("ab@private.example"), "@")
	b := new(bytes.Buffer)
	_, err := galleryCopy(b, strings.NewReader(""))
	require.ErrorIs(t, err, ErrGallerySource)
}
