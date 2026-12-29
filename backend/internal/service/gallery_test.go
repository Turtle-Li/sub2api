package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type galleryFixture struct {
	GalleryStore
	st        GalleryStatus
	seeds     []GalleryItem
	saved     GalleryItem
	query     GalleryQuery
	insertErr error
}

func (r *galleryFixture) Seed(_ context.Context, items []GalleryItem) error {
	r.seeds = items
	return nil
}

func (r *galleryFixture) Status(context.Context, int64) (GalleryStatus, error) { return r.st, nil }

func (r *galleryFixture) Source(_ context.Context, user int64, kind, id string) (GallerySource, error) {
	if user != 17 || kind != "canvas_export" || id != "export" {
		return GallerySource{}, ErrGallerySource
	}
	return GallerySource{Kind: "video", Key: "private/export", Prompt: "private prompt", Author: "alice@example.test"}, nil
}

func (r *galleryFixture) Insert(_ context.Context, item *GalleryItem, v string, accept bool) error {
	if r.insertErr != nil {
		return r.insertErr
	}
	if accept {
		r.st.Version = v
	}
	r.saved = *item
	return nil
}

func (r *galleryFixture) List(_ context.Context, q GalleryQuery) ([]GalleryItem, int, error) {
	r.query = q
	return []GalleryItem{r.saved}, 1, nil
}

func (r *galleryFixture) Mutate(_ context.Context, _ string, m GalleryMutation) (GalleryItem, error) {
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
	objects map[string]string
}

func (b galleryBucketFixture) UploadFile(_ context.Context, k, path, ct string) (int64, error) {
	data, err := os.ReadFile(path)
	b.objects[k] = ct + ":" + string(data)
	return int64(len(data)), err
}

func (b galleryBucketFixture) Delete(_ context.Context, k string) error {
	delete(b.objects, k)
	return nil
}

func TestGalleryPublishRemoteAndCleanup(t *testing.T) {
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
	repo := &galleryFixture{}
	bucket := galleryBucketFixture{objects: map[string]string{}}
	svc := NewGalleryService(cfg, repo, nil, nil, galleryBlobFixture{}, func(_ context.Context, c *BackupS3Config) (BackupObjectStore, error) {
		require.Equal(t, "auto", c.Region)
		require.True(t, c.ForcePathStyle)
		require.Equal(t, "gallery", c.Bucket)
		require.Equal(t, "https://test.r2.cloudflarestorage.com", c.Endpoint)
		return bucket, nil
	})
	ctx := t.Context()
	p := GalleryPublish{SourceType: "canvas_export", SourceID: "export", Channel: "canvas", Title: "first"}
	_, err := svc.Publish(ctx, 17, p)
	require.ErrorIs(t, err, ErrGalleryGuidelines)
	repo.st.Banned = true
	p.Accept = true
	_, err = svc.Publish(ctx, 17, p)
	require.ErrorIs(t, err, ErrGalleryBanned)
	repo.st.Banned = false
	_, err = svc.Publish(ctx, 18, p)
	require.ErrorIs(t, err, ErrGallerySource)
	item, err := svc.Publish(ctx, 17, p)
	require.NoError(t, err)
	require.Equal(t, "v1", repo.st.Version)
	require.Equal(t, "published", item.Status)
	require.Equal(t, "al***", item.Author)
	require.Empty(t, repo.saved.Prompt)
	require.Equal(t, "16:9", item.Ratio)
	require.EqualValues(t, 12345, item.DurationMS)
	require.Equal(t, "https://example.test/community/public/videos/"+item.PublicID+".mp4", item.MediaURL)
	require.Equal(t, "video/mp4:marked-public.mp4", bucket.objects["community/public/videos/"+item.PublicID+".mp4"])
	require.Equal(t, "image/webp:marked-poster.webp", bucket.objects["community/public/posters/"+item.PublicID+".webp"])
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

	// The local fallback serves only the derivative, gated by public status.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	repo.insertErr = nil
	cfg.Gallery.R2AccountID = ""
	cfg.Gallery.R2AccessKeyID = ""
	cfg.Gallery.R2SecretAccessKey = ""
	local := NewGalleryService(cfg, repo, nil, nil, galleryBlobFixture{}, nil)
	localItem, err := local.Publish(ctx, 17, p)
	require.NoError(t, err)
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
