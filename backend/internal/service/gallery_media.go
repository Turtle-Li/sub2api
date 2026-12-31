package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/google/uuid"
)

const (
	galleryLocalURL              = "/api/v1/gallery/media/"
	galleryImmutableCacheControl = "public, max-age=31536000, immutable"
)

type galleryCacheControlStore interface {
	UploadFileWithCacheControl(ctx context.Context, key, filePath, contentType, cacheControl string) (int64, error)
}

func (s *GalleryService) galleryBucket(ctx context.Context) (BackupObjectStore, error) {
	c := s.cfg
	if c.R2AccountID == "" && c.R2Endpoint == "" && c.R2AccessKeyID == "" && c.R2SecretAccessKey == "" {
		return nil, nil
	}
	endpoint := c.R2Endpoint
	if endpoint == "" && c.R2AccountID != "" {
		endpoint = "https://" + c.R2AccountID + ".r2.cloudflarestorage.com"
	}
	base, err := url.Parse(c.PublicBaseURL)
	if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || endpoint == "" || c.R2Bucket == "" || c.R2AccessKeyID == "" || c.R2SecretAccessKey == "" {
		return nil, ErrGalleryUnavailable
	}
	return s.factory(ctx, &BackupS3Config{Endpoint: endpoint, Region: "auto", Bucket: c.R2Bucket, AccessKeyID: c.R2AccessKeyID, SecretAccessKey: c.R2SecretAccessKey, ForcePathStyle: true})
}

type galleryObject struct{ key, mime string }

func galleryObjects(id, kind string) []galleryObject {
	if kind == "image" {
		return []galleryObject{{"community/public/images/" + id + ".webp", "image/webp"}}
	}
	return []galleryObject{{"community/public/videos/" + id + ".mp4", "video/mp4"}, {"community/public/posters/" + id + ".webp", "image/webp"}}
}

func galleryLocalPath(key string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ttapi", "gallery", filepath.FromSlash(key)), nil
}

func galleryMoveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".gallery-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, copyErr := io.Copy(tmp, in)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Remove(src)
	return nil
}

func (s *GalleryService) LocalMedia(ctx context.Context, id, name string) (*os.File, string, error) {
	item, err := s.Detail(ctx, id, 0)
	if err != nil || item.Status != "published" || !strings.HasPrefix(item.MediaURL, galleryLocalURL) {
		return nil, "", ErrGalleryNotFound
	}
	for _, obj := range galleryObjects(id, item.MediaType) {
		if filepath.Base(obj.key) != name {
			continue
		}
		p, err := galleryLocalPath(obj.key)
		if err != nil {
			return nil, "", err
		}
		f, err := os.Open(p)
		return f, obj.mime, err
	}
	return nil, "", ErrGalleryNotFound
}

func (s *GalleryService) removeMedia(ctx context.Context, item GalleryItem) error {
	if item.SourceType == "official" {
		return nil
	}
	if !strings.HasPrefix(item.PublicID, "gal_") || uuid.Validate(strings.TrimPrefix(item.PublicID, "gal_")) != nil {
		return ErrGalleryInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var bucket BackupObjectStore
	if !strings.HasPrefix(item.MediaURL, galleryLocalURL) {
		var err error
		bucket, err = s.galleryBucket(ctx)
		if err != nil || bucket == nil {
			return ErrGalleryUnavailable
		}
	}
	var result error
	for _, obj := range galleryObjects(item.PublicID, item.MediaType) {
		if bucket != nil {
			result = errors.Join(result, bucket.Delete(ctx, obj.key))
			continue
		}
		p, err := galleryLocalPath(obj.key)
		if err == nil {
			err = os.Remove(p)
		}
		if !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}
	return result
}

func galleryCopy(out io.Writer, in io.Reader) (string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, canvasrender.GalleryMaxBytes+1))
	if err != nil {
		return "", err
	}
	if n <= 0 || n > canvasrender.GalleryMaxBytes {
		return "", ErrGallerySource
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func galleryRatio(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	for _, pair := range [][2]int{{16, 9}, {9, 16}, {3, 4}, {4, 3}, {1, 1}} {
		d := w*pair[1] - h*pair[0]
		if abs := max(d, -d); abs*100 <= 2*h*pair[0] {
			return fmt.Sprintf("%d:%d", pair[0], pair[1])
		}
	}
	a, b := w, h
	for b != 0 {
		a, b = b, a%b
	}
	return fmt.Sprintf("%d:%d", w/a, h/a)
}

func (s *GalleryService) prepareMedia(ctx context.Context, item *GalleryItem, src GallerySource) error {
	if s.cfg.WatermarkMode != "dynamic_dual" {
		return ErrGalleryUnavailable
	}
	timeout := time.Duration(s.render.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	bucket, err := s.galleryBucket(ctx)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "ttapi-gallery-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "source")
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	reader, err := s.openSource(ctx, *item, src)
	if err != nil || reader == nil {
		_ = f.Close()
		return ErrGallerySource
	}
	digest, err := galleryCopy(f, reader)
	_ = reader.Close()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if item.SourceType == "digital_asset" {
		expected := src.OriginalDigest
		if src.Kind == "image" {
			original, err := s.openSource(ctx, GalleryItem{UserID: item.UserID, SourceType: "image_job", SourceID: src.OriginalID}, src)
			if err != nil || original == nil {
				return ErrGallerySource
			}
			expected, err = galleryCopy(io.Discard, original)
			_ = original.Close()
			if err != nil {
				return ErrGallerySource
			}
		}
		if digest != expected {
			return ErrGallerySource
		}
	}
	var result canvasrender.GalleryResult
	mode := strings.ToLower(strings.TrimSpace(s.render.Mode))
	if mode == "remote" || mode == "auto" && s.render.RemoteURL != "" {
		result, err = s.remoteGallery(ctx, dir, path, item.MediaType, digest)
	}
	// Automatic mode can recover a worker outage without ever exposing the original.
	if mode != "remote" && (result.Media == "" || err != nil) && ctx.Err() == nil {
		result, err = canvasrender.RenderGalleryMedia(ctx, dir, path, item.MediaType, canvasrender.ExecuteOptions{Threads: 2, Timeout: timeout})
	}
	if err != nil {
		return err
	}
	item.Ratio = galleryRatio(result.Width, result.Height)
	if result.DurationMS > 0 {
		item.DurationMS = result.DurationMS
	}
	item.Watermark = "dynamic_dual"
	if item.MediaType == "image" {
		item.Watermark = "main"
	}
	files := []string{result.Media, result.Poster}
	for i, obj := range galleryObjects(item.PublicID, item.MediaType) {
		location := strings.TrimRight(s.cfg.PublicBaseURL, "/") + "/" + obj.key
		if bucket == nil {
			location = galleryLocalURL + item.PublicID + "/" + filepath.Base(obj.key)
		}
		if i == 0 {
			item.MediaURL = location
			item.PosterURL = location
		} else {
			item.PosterURL = location
		}
		if bucket == nil {
			var dst string
			dst, err = galleryLocalPath(obj.key)
			if err == nil {
				err = os.MkdirAll(filepath.Dir(dst), 0700)
			}
			if err == nil {
				err = galleryMoveFile(files[i], dst)
			}
		} else if ccBucket, ok := bucket.(galleryCacheControlStore); ok {
			_, err = ccBucket.UploadFileWithCacheControl(ctx, obj.key, files[i], obj.mime, galleryImmutableCacheControl)
		} else {
			_, err = bucket.UploadFile(ctx, obj.key, files[i], obj.mime)
		}
		if err != nil {
			_ = s.removeMedia(context.WithoutCancel(ctx), *item)
			return err
		}
	}
	return nil
}

func (s *GalleryService) remoteGallery(ctx context.Context, dir, path, kind, digest string) (canvasrender.GalleryResult, error) {
	var result canvasrender.GalleryResult
	secret := strings.TrimSpace(s.render.RemoteSecret)
	if secret == "" || s.render.RemoteURL == "" {
		return result, ErrGalleryUnavailable
	}
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer func() { _ = f.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.render.RemoteURL, "/")+"/gallery?kind="+kind, f)
	if err != nil {
		return result, err
	}
	ts, sig := canvasrender.SignPayload(secret, time.Now(), canvasrender.GalleryPayload(kind, digest))
	req.Header.Set(canvasrender.HeaderTimestamp, ts)
	req.Header.Set(canvasrender.HeaderSignature, sig)
	req.Header.Set(canvasrender.GalleryDigestHeader, digest)
	req.Header.Set("Content-Type", "application/octet-stream")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer func() { _ = resp.Body.Close() }()
	media, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || resp.StatusCode != http.StatusOK || media != "multipart/form-data" || params["boundary"] == "" {
		return result, ErrGalleryUnavailable
	}
	result.DurationMS, _ = strconv.ParseInt(resp.Header.Get(canvasrender.HeaderDurationMS), 10, 64)
	result.Width, _ = strconv.Atoi(resp.Header.Get("X-Gallery-Width"))
	result.Height, _ = strconv.Atoi(resp.Header.Get("X-Gallery-Height"))
	if result.Width <= 0 || result.Height <= 0 {
		return result, ErrGalleryUnavailable
	}
	mr := multipart.NewReader(resp.Body, params["boundary"])
	result.Media = filepath.Join(dir, "public.webp")
	if kind == "video" {
		result.Media = filepath.Join(dir, "public.mp4")
		result.Poster = filepath.Join(dir, "poster.webp")
	}
	for _, dst := range []string{result.Media, result.Poster} {
		if dst == "" {
			continue
		}
		part, err := mr.NextPart()
		if err != nil || part.FileName() != filepath.Base(dst) {
			return result, ErrGalleryUnavailable
		}
		out, err := os.Create(dst)
		if err != nil {
			return result, err
		}
		_, err = galleryCopy(out, part)
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return result, err
		}
	}
	if _, err = mr.NextPart(); err != io.EOF {
		return result, ErrGalleryUnavailable
	}
	return result, nil
}

type galleryBoundedReadCloser struct {
	io.Reader
	io.Closer
}

func galleryDownloadFilename(item GalleryItem) string {
	ext := "mp4"
	if item.MediaType == "image" {
		ext = "webp"
	}
	raw := strings.TrimSpace(item.Title)
	if raw == "" {
		raw = item.PublicID
	}
	var b strings.Builder
	count := 0
	for _, r := range raw {
		if count >= 48 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || (r >= 0x4e00 && r <= 0x9fa5) {
			_, _ = b.WriteRune(r)
		} else {
			_ = b.WriteByte('_')
		}
		count++
	}
	name := strings.Trim(b.String(), "_")
	if name == "" {
		name = "ttapi-gallery"
	}
	return name + "." + ext
}

// OpenDownload opens a published/authorized gallery item's public watermarked asset
// for same-origin attachment download. Strictly validates origin against configured
// GalleryConfig.PublicBaseURL (or local gallery storage) and never follows redirects.
func (s *GalleryService) OpenDownload(ctx context.Context, publicID string, viewer int64) (io.ReadCloser, string, string, int64, error) {
	item, err := s.Detail(ctx, publicID, viewer)
	if err != nil || item.Status != "published" || strings.TrimSpace(item.MediaURL) == "" {
		if err != nil {
			return nil, "", "", 0, err
		}
		return nil, "", "", 0, ErrGalleryNotFound
	}
	filename := galleryDownloadFilename(item)
	fallbackMIME := "video/mp4"
	if item.MediaType == "image" {
		fallbackMIME = "image/webp"
	}
	if strings.HasPrefix(item.MediaURL, galleryLocalURL) {
		fileName := filepath.Base(item.MediaURL)
		f, mediaMIME, err := s.LocalMedia(ctx, item.PublicID, fileName)
		if err != nil {
			return nil, "", "", 0, ErrGalleryNotFound
		}
		var size int64
		if fi, statErr := f.Stat(); statErr == nil && fi.Size() > 0 {
			size = fi.Size()
		}
		if mediaMIME == "" {
			mediaMIME = fallbackMIME
		}
		return f, mediaMIME, filename, size, nil
	}
	base, err := url.Parse(strings.TrimSpace(s.cfg.PublicBaseURL))
	if err != nil || base.Host == "" || base.User != nil {
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	target, err := url.Parse(strings.TrimSpace(item.MediaURL))
	if err != nil || target.Host == "" || target.User != nil || !strings.EqualFold(target.Host, base.Host) || target.Scheme != base.Scheme {
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	isLocalHTTP := target.Scheme == "http" && (target.Hostname() == "127.0.0.1" || target.Hostname() == "localhost")
	if target.Scheme != "https" && !isLocalHTTP {
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	basePrefix := strings.TrimRight(base.Path, "/") + "/"
	if !strings.HasPrefix(target.Path, basePrefix) {
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	client := http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > canvasrender.GalleryMaxBytes {
		_ = resp.Body.Close()
		return nil, "", "", 0, ErrGalleryUnavailable
	}
	contentType := fallbackMIME
	if ct, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); parseErr == nil {
		if strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "image/") {
			contentType = ct
		}
	}
	return galleryBoundedReadCloser{
		Reader: io.LimitReader(resp.Body, canvasrender.GalleryMaxBytes),
		Closer: resp.Body,
	}, contentType, filename, resp.ContentLength, nil
}
