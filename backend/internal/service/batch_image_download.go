package service

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

const (
	defaultBatchImageZipMaxItems            = 200
	defaultBatchImageZipMaxBytes            = 512 * 1024 * 1024
	defaultBatchImageDownloadDuration       = 10 * time.Minute
	defaultBatchImageDownloadConcurrency    = 1
	batchImageDownloadScannerMaxLineBytes   = batchImageOpenAIResultMaxBytes
	batchImageUpscaleObjectReadTimeout      = 10 * time.Minute
	batchImageResultFilesHeadTotalTimeout   = 20 * time.Second
	batchImageResultFilesHeadAttemptTimeout = 12 * time.Second
	batchImageArchiveMetaCacheTTL           = 5 * time.Minute
	batchImageArchiveMetaCacheMaxEntries    = 512
	batchImageDirectContentMaxTTL           = 2 * time.Minute
	batchImagePresignRateLimitWindow        = time.Minute
	batchImagePresignRateLimitMaxPerUser    = 60
	batchImagePresignRateLimiterMaxUsers    = 4096
)

var errBatchImageDownloadSizeExceeded = errors.New("batch image download size limit exceeded")

type BatchImageDownloadLimiter interface {
	Acquire(ctx context.Context, userID string, kind string) (BatchImageDownloadPermit, error)
}

// BatchImagePresignRateLimiter enforces a cross-instance per-user rate limit for
// offline direct-URL presigning (backed by shared Redis when available).
type BatchImagePresignRateLimiter interface {
	AllowPresign(ctx context.Context, userID string, maxPerWindow int, window time.Duration) (bool, error)
}

type browserDirectHosts struct{ cos, cdn string }

func (hosts browserDirectHosts) allows(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.RawQuery != "" &&
		!strings.Contains(raw, "#") && u.Host != "" && (u.Host == hosts.cos || u.Host == hosts.cdn)
}

func browserDirectOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsAny(raw, "?#%") ||
		(u.Path != "" && u.Path != "/") || !shanghaidelivery.ValidFetchHost(u.Host) {
		return ""
	}
	switch u.Host[strings.LastIndexByte(u.Host, '.')+1:] {
	case "internal", "localhost", "local", "lan", "home", "arpa", "corp", "intranet", "localdomain":
		return ""
	}
	for _, suffix := range []string{".ts.net", ".internal", ".localhost", ".local", ".lan", ".home", ".arpa", ".corp", ".intranet", ".localdomain"} {
		if strings.HasSuffix(u.Host, suffix) {
			return ""
		}
	}
	return u.Host
}

func configuredBrowserDirectHosts(cfg *config.Config) browserDirectHosts {
	if cfg == nil || cfg.BatchImage.DeliveryCOSForcePathStyle {
		return browserDirectHosts{}
	}
	b := cfg.BatchImage
	bucket := strings.TrimSpace(b.DeliveryCOSBucket)
	endpoint := browserDirectOrigin(b.DeliveryCOSEndpoint)
	if endpoint == "" || !shanghaidelivery.ValidFetchHost(bucket+"."+endpoint) {
		return browserDirectHosts{}
	}
	if !strings.HasPrefix(endpoint, bucket+".") {
		endpoint = bucket + "." + endpoint
	}
	return browserDirectHosts{cos: endpoint, cdn: browserDirectOrigin(b.DeliveryCDNBaseURL)}
}

type BatchImageDownloadPermit interface {
	Release(ctx context.Context) error
}

type BatchImageContentStream struct {
	Reader        io.ReadCloser
	RedirectURL   string
	ContentType   string
	Filename      string
	ContentLength *int64
}

type BatchImageZipOptions struct {
	Status          string
	MaxItems        int
	IncludeManifest bool
}

type BatchImageZipResult struct {
	FileCount  int
	ErrorCount int
}

type BatchImageResultFile struct {
	Index       int    `json:"index"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
}

type BatchImageResultFiles struct {
	Object    string                 `json:"object"`
	BatchID   string                 `json:"batch_id"`
	ExpiresAt int64                  `json:"expires_at"`
	Data      []BatchImageResultFile `json:"data"`
}

type BatchImageContentURL struct {
	Direct      bool   `json:"direct"`
	URL         string `json:"url,omitempty"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Filename    string `json:"filename,omitempty"`
}

type batchImageArchiveMetaEntry struct {
	size        int64
	contentType string
	expiresAt   time.Time
}

type batchImageArchiveMetaCache struct {
	mu      sync.Mutex
	entries map[string]batchImageArchiveMetaEntry
	flight  singleflight.Group
}

func (c *batchImageArchiveMetaCache) get(key string, now time.Time) (int64, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return 0, "", false
	}
	entry, ok := c.entries[key]
	if !ok {
		return 0, "", false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return 0, "", false
	}
	return entry.size, entry.contentType, true
}

func (c *batchImageArchiveMetaCache) put(key string, size int64, contentType string, now time.Time) {
	if size <= 0 || strings.TrimSpace(contentType) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]batchImageArchiveMetaEntry)
	}
	if len(c.entries) >= batchImageArchiveMetaCacheMaxEntries {
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= batchImageArchiveMetaCacheMaxEntries {
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	c.entries[key] = batchImageArchiveMetaEntry{
		size:        size,
		contentType: contentType,
		expiresAt:   now.Add(batchImageArchiveMetaCacheTTL),
	}
}

// batchImagePresignRateLimiter is a single-instance fallback limiter used only
// when no shared Redis BatchImagePresignRateLimiter is configured or reachable.
type batchImagePresignRateLimiter struct {
	mu      sync.Mutex
	buckets map[int64][]time.Time
}

func (l *batchImagePresignRateLimiter) allow(userID int64, now time.Time) bool {
	if userID <= 0 {
		return true
	}
	cutoff := now.Add(-batchImagePresignRateLimitWindow)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = make(map[int64][]time.Time)
	}
	if len(l.buckets) >= batchImagePresignRateLimiterMaxUsers {
		for uid, stamps := range l.buckets {
			if len(stamps) == 0 || !stamps[len(stamps)-1].After(cutoff) {
				delete(l.buckets, uid)
			}
		}
		if _, exists := l.buckets[userID]; !exists && len(l.buckets) >= batchImagePresignRateLimiterMaxUsers {
			// Fail closed for untracked users while the active table is full,
			// never evicting active in-window rate-limit state.
			return false
		}
	}
	stamps := l.buckets[userID]
	keep := 0
	for _, ts := range stamps {
		if ts.After(cutoff) {
			stamps[keep] = ts
			keep++
		}
	}
	stamps = stamps[:keep]
	if len(stamps) >= batchImagePresignRateLimitMaxPerUser {
		l.buckets[userID] = stamps
		return false
	}
	l.buckets[userID] = append(stamps, now)
	return true
}

type BatchImageLineImages struct {
	CustomID     string
	Images       []BatchImageInlineImage
	ErrorCode    string
	ErrorMessage string
}

type BatchImageInlineImage struct {
	MimeType   string
	Extension  string
	Base64Data string
}

type BatchImageDownloadService struct {
	thumbnails       batchImageThumbnailCache
	thumbnailLock    *singletonJobLock
	archiveMeta      batchImageArchiveMetaCache
	presignLimiter   batchImagePresignRateLimiter
	Repo             BatchImageRepository
	ProviderRegistry *BatchImageProviderRegistry
	AccountResolver  BatchImageAccountResolver
	Limiter          BatchImageDownloadLimiter
	DeliveryStore    BatchImageDeliveryObjectStore
	Config           *config.Config
}

type batchImageDownloadLimitWriter struct {
	w       io.Writer
	limit   int64
	written int64
}

func (w *batchImageDownloadLimitWriter) Write(p []byte) (int, error) {
	if w == nil || w.w == nil {
		return 0, io.ErrClosedPipe
	}
	if w.limit > 0 && w.written+int64(len(p)) > w.limit {
		return 0, errBatchImageDownloadSizeExceeded
	}
	n, err := w.w.Write(p)
	w.written += int64(n)
	return n, err
}

func NewBatchImageDownloadService(repo BatchImageRepository, accountRepo AccountRepository, limiter BatchImageDownloadLimiter, deliveryStore BatchImageDeliveryObjectStore, cfg *config.Config) *BatchImageDownloadService {
	return &BatchImageDownloadService{
		Repo:             repo,
		ProviderRegistry: NewBatchImageProviderRegistryWithRuntime(cfg, deliveryStore, nil),
		AccountResolver:  &BatchImageAccountRepositoryResolver{Repo: accountRepo},
		Limiter:          limiter,
		DeliveryStore:    deliveryStore,
		Config:           cfg,
	}
}

func (s *BatchImageDownloadService) resolveDownloadableItem(ctx context.Context, owner BatchImageOwner, batchID string, customID string, imageIndex int) (*BatchImageJob, *BatchImageItem, error) {
	if imageIndex < 0 {
		return nil, nil, ErrBatchImageItemImageIndexOutOfRange
	}
	job, err := s.getCompletedJob(ctx, owner, batchID)
	if err != nil {
		return nil, nil, err
	}
	item, err := s.Repo.GetBatchImageItemForDownload(ctx, job.BatchID, customID)
	if err != nil {
		return nil, nil, err
	}
	if IsArchivedBatchImageItem(item) {
		return nil, nil, ErrBatchImageArchiveClientRequired
	}
	if item.Status != BatchImageItemStatusSuccess {
		return nil, nil, ErrBatchImageItemFailed
	}
	if imageIndex >= item.ImageCount {
		return nil, nil, ErrBatchImageItemImageIndexOutOfRange
	}
	return job, item, nil
}

// PresignItemContent returns a short-lived direct COS download capability for
// single-object COS items (index 0) after full ownership and lifecycle checks.
// Legacy/multi-image items return Direct=false so callers stay on the proxied
// /content endpoint without falling through to an unbounded binary response.
func (s *BatchImageDownloadService) PresignItemContent(
	ctx context.Context,
	owner BatchImageOwner,
	batchID string,
	customID string,
	imageIndex int,
	credentialExpiresAt *time.Time,
) (*BatchImageContentURL, error) {
	job, item, err := s.resolveDownloadableItem(ctx, owner, batchID, customID, imageIndex)
	if err != nil {
		return nil, err
	}
	// Keep SVG on the authenticated attachment endpoint with nosniff.
	if imageIndex != 0 || !isBatchImageUpscaledItem(item) || normalizeBatchImageOutputMime(batchImageDerefString(item.MimeType)) == "image/svg+xml" {
		return &BatchImageContentURL{Direct: false}, nil
	}
	if s.DeliveryStore == nil || s.Config == nil {
		return nil, ErrBatchImageDeliveryNotConfigured
	}
	hosts := configuredBrowserDirectHosts(s.Config)
	if hosts.cos == "" {
		return &BatchImageContentURL{Direct: false}, nil
	}
	allowed := s.allowPresign(ctx, owner.UserID)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrBatchImageDownloadLimited
	}
	extension := batchImageDerefString(item.FileExtension)
	contentType := normalizeBatchImageOutputMime(batchImageDerefString(item.MimeType))
	if contentType == "" {
		return nil, ErrBatchImageResultMissing
	}
	key, keyErr := batchImageUpscaleObjectKey(s.Config, job.BatchID, item.CustomID, imageIndex, extension)
	if keyErr != nil {
		return nil, ErrBatchImageResultMissing.WithCause(keyErr)
	}
	filename := BatchImageSafeDownloadFilename(item.CustomID, extension)
	signNow := time.Now()
	maxTTL := min(s.deliveryDownloadTTL(), batchImageDirectContentMaxTTL)
	expiresAt := signNow.Add(maxTTL)
	if job.OutputExpiresAt != nil && job.OutputExpiresAt.Before(expiresAt) {
		expiresAt = *job.OutputExpiresAt
	}
	if credentialExpiresAt != nil && credentialExpiresAt.Before(expiresAt) {
		expiresAt = *credentialExpiresAt
	}
	ttl := expiresAt.Sub(signNow)
	if ttl < time.Second {
		if job.OutputExpiresAt != nil && job.OutputExpiresAt.Sub(signNow) < time.Second {
			return nil, ErrBatchImageOutputDeleted
		}
		return nil, ErrBatchImageDownloadFailed
	}
	signed, signErr := s.DeliveryStore.PresignGet(ctx, key, filename, ttl)
	if signErr != nil || strings.TrimSpace(signed) == "" {
		return nil, ErrBatchImageDownloadFailed
	}
	if !hosts.allows(signed) {
		return &BatchImageContentURL{Direct: false}, nil
	}
	return &BatchImageContentURL{
		Direct:      true,
		URL:         signed,
		ExpiresAt:   expiresAt.Unix(),
		ContentType: contentType,
		Filename:    filename,
	}, nil
}

func (s *BatchImageDownloadService) allowPresign(ctx context.Context, userID int64) bool {
	if userID <= 0 {
		return true
	}
	if shared, ok := s.Limiter.(BatchImagePresignRateLimiter); ok && shared != nil {
		allowed, err := shared.AllowPresign(ctx, fmt.Sprintf("%d", userID), batchImagePresignRateLimitMaxPerUser, batchImagePresignRateLimitWindow)
		if err == nil {
			return allowed
		}
		logger.L().Warn("batch_image.presign_rate_limiter_fallback",
			zap.Int64("user_id", userID),
			zap.Error(err),
		)
	}
	return s.presignLimiter.allow(userID, time.Now())
}

func (s *BatchImageDownloadService) OpenItemContent(ctx context.Context, owner BatchImageOwner, batchID string, customID string, imageIndex int) (*BatchImageContentStream, error) {
	job, item, err := s.resolveDownloadableItem(ctx, owner, batchID, customID, imageIndex)
	if err != nil {
		return nil, err
	}
	permit, err := s.acquirePermit(ctx, owner.UserID, "item")
	if err != nil {
		return nil, err
	}
	releasePermit := true
	defer func() {
		if releasePermit && permit != nil {
			_ = permit.Release(ctx)
		}
	}()
	if isBatchImageUpscaledItem(item) {
		store, ok := s.DeliveryStore.(BatchImageUpscaleObjectStore)
		if !ok || store == nil || s.Config == nil {
			return nil, ErrBatchImageDeliveryNotConfigured
		}
		extension := batchImageDerefString(item.FileExtension)
		key, keyErr := batchImageUpscaleObjectKey(s.Config, job.BatchID, item.CustomID, imageIndex, extension)
		if keyErr != nil {
			return nil, ErrBatchImageResultMissing.WithCause(keyErr)
		}
		objectCtx, cancelObject := context.WithTimeout(ctx, batchImageUpscaleObjectReadTimeout)
		reader, size, contentType, openErr := store.Open(objectCtx, key)
		if openErr != nil {
			if reader != nil {
				_ = reader.Close()
			}
			cancelObject()
			return nil, ErrBatchImageResultMissing.WithCause(openErr)
		}
		expectedType := normalizeBatchImageOutputMime(batchImageDerefString(item.MimeType))
		if size <= 0 || expectedType == "" || normalizeBatchImageOutputMime(contentType) != expectedType {
			_ = reader.Close()
			cancelObject()
			return nil, ErrBatchImageResultMissing
		}
		releasePermit = false
		return &BatchImageContentStream{
			Reader: &batchImagePermitReadCloser{
				Reader: &batchImageContextReader{ctx: objectCtx, reader: reader},
				closer: reader, permit: permit, cancel: cancelObject,
			},
			ContentType:   expectedType,
			Filename:      BatchImageSafeDownloadFilename(item.CustomID, extension),
			ContentLength: &size,
		}, nil
	}

	provider, account, err := s.providerAndAccount(ctx, job)
	if err != nil {
		return nil, err
	}
	r, _, err := provider.OpenResult(ctx, job, account)
	if err != nil {
		return nil, ErrBatchImageResultMissing.WithCause(err)
	}
	defer func() { _ = r.Close() }()

	line, err := findBatchImageLineImages(r, item.CustomID)
	if err != nil {
		return nil, err
	}
	if imageIndex >= len(line.Images) {
		return nil, ErrBatchImageItemImageIndexOutOfRange
	}
	image := line.Images[imageIndex]
	if strings.TrimSpace(image.Base64Data) == "" {
		return nil, ErrBatchImageResultMissing
	}
	contentType := strings.TrimSpace(image.MimeType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	extension := strings.TrimSpace(image.Extension)
	if extension == "" {
		extension = batchImageFileExtension(contentType)
	}
	if extension == "" {
		extension = "bin"
	}

	reader := base64.NewDecoder(base64.StdEncoding, strings.NewReader(image.Base64Data))
	releasePermit = false
	return &BatchImageContentStream{
		Reader:      &batchImagePermitReadCloser{Reader: reader, permit: permit},
		ContentType: contentType,
		Filename:    BatchImageSafeDownloadFilename(item.CustomID, extension),
	}, nil
}

func (s *BatchImageDownloadService) StreamZip(ctx context.Context, owner BatchImageOwner, batchID string, opts BatchImageZipOptions, w io.Writer) (*BatchImageZipResult, error) {
	job, err := s.getCompletedJob(ctx, owner, batchID)
	if err != nil {
		return nil, err
	}
	archiveItems, err := s.Repo.ListBatchImageItemsForDownload(ctx, job.BatchID, BatchImageItemStatusResultAvailable, 1)
	if err != nil {
		return nil, err
	}
	if len(archiveItems) > 0 && IsArchivedBatchImageItem(archiveItems[0]) {
		return nil, ErrBatchImageArchiveClientRequired
	}
	maxItems := opts.MaxItems
	if cap := s.maxZipItems(); maxItems <= 0 || maxItems > cap {
		// 客户端传入的 max_items 不得放大管理员配置的 ZIP 上限。
		maxItems = cap
	}
	if job.SuccessCount > maxItems {
		return nil, ErrBatchImageZipTooManyItems
	}
	successItems, err := s.Repo.ListBatchImageItemsForDownload(ctx, job.BatchID, BatchImageItemStatusSuccess, maxItems+1)
	if err != nil {
		return nil, err
	}
	if len(successItems) > maxItems {
		return nil, ErrBatchImageZipTooManyItems
	}
	failedItems, err := s.Repo.ListBatchImageItemsForDownload(ctx, job.BatchID, BatchImageItemStatusFailed, maxItems)
	if err != nil {
		return nil, err
	}

	permit, err := s.acquirePermit(ctx, owner.UserID, "zip")
	if err != nil {
		return nil, err
	}
	if permit != nil {
		defer func() { _ = permit.Release(ctx) }()
	}

	streamCtx := ctx
	cancel := func() {}
	if d := s.maxDownloadDuration(); d > 0 {
		streamCtx, cancel = context.WithTimeout(ctx, d)
	}
	defer cancel()

	limitedWriter := &batchImageDownloadLimitWriter{w: w, limit: s.maxDownloadBytes()}
	zipWriter := zip.NewWriter(limitedWriter)
	var result *BatchImageZipResult
	var manifestFiles []batchImageZipManifestFile
	var zipErrors []batchImageZipError
	if batchImageUsesPerItemCOSObjects(job) {
		result, manifestFiles, zipErrors, err = s.writeZipUpscaledImages(streamCtx, zipWriter, job, successItems)
	} else {
		provider, account, providerErr := s.providerAndAccount(ctx, job)
		if providerErr != nil {
			_ = zipWriter.Close()
			return nil, providerErr
		}
		r, _, openErr := provider.OpenResult(ctx, job, account)
		if openErr != nil {
			_ = zipWriter.Close()
			return nil, ErrBatchImageResultMissing.WithCause(openErr)
		}
		result, manifestFiles, zipErrors, err = s.writeZipImages(streamCtx, zipWriter, r, successItems)
		_ = r.Close()
	}
	if err != nil {
		_ = zipWriter.Close()
		if errors.Is(err, errBatchImageDownloadSizeExceeded) {
			return result, ErrBatchImageDownloadTooLarge.WithCause(err)
		}
		return result, ErrBatchImageDownloadFailed.WithCause(err)
	}
	zipErrors = append(zipErrors, batchImageZipErrorsFromItems(failedItems)...)
	if err := writeBatchImageZipJSON(zipWriter, "manifest.json", batchImageZipManifest{
		BatchID:      job.BatchID,
		Model:        job.Model,
		ItemCount:    job.ItemCount,
		SuccessCount: job.SuccessCount,
		FailCount:    job.FailCount,
		Files:        manifestFiles,
	}); err != nil {
		_ = zipWriter.Close()
		if errors.Is(err, errBatchImageDownloadSizeExceeded) {
			return result, ErrBatchImageDownloadTooLarge.WithCause(err)
		}
		return result, ErrBatchImageDownloadFailed.WithCause(err)
	}
	if err := writeBatchImageZipJSON(zipWriter, "errors.json", zipErrors); err != nil {
		_ = zipWriter.Close()
		if errors.Is(err, errBatchImageDownloadSizeExceeded) {
			return result, ErrBatchImageDownloadTooLarge.WithCause(err)
		}
		return result, ErrBatchImageDownloadFailed.WithCause(err)
	}
	result.ErrorCount = len(zipErrors)
	if err := zipWriter.Close(); err != nil {
		if errors.Is(err, errBatchImageDownloadSizeExceeded) {
			return result, ErrBatchImageDownloadTooLarge.WithCause(err)
		}
		return result, ErrBatchImageDownloadFailed.WithCause(err)
	}
	return result, nil
}

// ResultFiles returns short-lived, exact-object COS capabilities after owner
// authorization. The caller downloads and decodes JSONL locally; Sub2 never
// proxies the Base64 media bytes.
func (s *BatchImageDownloadService) ResultFiles(ctx context.Context, owner BatchImageOwner, batchID string) (*BatchImageResultFiles, error) {
	job, err := s.getCompletedJob(ctx, owner, batchID)
	if err != nil {
		return nil, err
	}
	items, err := s.Repo.ListBatchImageItemsForDownload(ctx, job.BatchID, BatchImageItemStatusResultAvailable, 2)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrBatchImageResultArchiveUnavailable
	}
	fileCount, ok := batchImageCOSArchiveFileCount(items[0])
	if !ok {
		return nil, ErrBatchImageResultArchiveUnavailable
	}
	if s.DeliveryStore == nil || s.Config == nil || !s.Config.BatchImage.DeliveryEnabled {
		return nil, ErrBatchImageDeliveryNotConfigured
	}
	now := time.Now()
	expiresAt := now.Add(s.deliveryDownloadTTL())
	clampedToOutputExpiry := false
	if job.OutputExpiresAt != nil && job.OutputExpiresAt.Before(expiresAt) {
		expiresAt = *job.OutputExpiresAt
		clampedToOutputExpiry = true
	}
	if expiresAt.Sub(now) < time.Second {
		if clampedToOutputExpiry {
			return nil, ErrBatchImageOutputDeleted
		}
		return nil, ErrBatchImageDownloadFailed
	}

	singleShardPublishedBytes, hasPublishedSingleShardBytes, summaryErr := s.resolvePublishedSingleFileArchiveBytes(ctx, job, fileCount, items)
	if summaryErr != nil {
		return nil, summaryErr
	}

	var headBudgetCtx context.Context
	var cancelHeadBudget context.CancelFunc
	ensureHeadBudget := func() context.Context {
		if headBudgetCtx == nil {
			headBudgetCtx, cancelHeadBudget = context.WithTimeout(ctx, batchImageResultFilesHeadTotalTimeout)
		}
		return headBudgetCtx
	}
	defer func() {
		if cancelHeadBudget != nil {
			cancelHeadBudget()
		}
	}()

	result := &BatchImageResultFiles{
		Object:    "list",
		BatchID:   job.BatchID,
		ExpiresAt: expiresAt.Unix(),
		Data:      make([]BatchImageResultFile, 0, fileCount),
	}
	for fileIndex := 0; fileIndex < fileCount; fileIndex++ {
		key, keyErr := BatchImageDeliveryArchiveObjectKey(s.Config, job.BatchID, fileIndex)
		if keyErr != nil {
			return nil, ErrBatchImageDownloadFailed
		}
		var size int64
		if fileCount == 1 && hasPublishedSingleShardBytes {
			size = singleShardPublishedBytes
		} else {
			resolvedSize, headErr := s.resolveArchiveFileSizeViaHead(ensureHeadBudget(), job.BatchID, fileIndex, key)
			if headErr != nil {
				return nil, headErr
			}
			size = resolvedSize
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("%s-result-%04d.jsonl", job.BatchID, fileIndex+1)
		ttl := time.Until(expiresAt)
		if ttl < time.Second {
			if clampedToOutputExpiry {
				return nil, ErrBatchImageOutputDeleted
			}
			return nil, ErrBatchImageDownloadFailed
		}
		signed, signErr := s.DeliveryStore.PresignGet(ctx, key, name, ttl)
		if signErr != nil {
			return nil, ErrBatchImageDownloadFailed
		}
		result.Data = append(result.Data, BatchImageResultFile{
			Index:       fileIndex,
			Name:        name,
			Size:        size,
			ContentType: batchImageCOSArchiveContentType,
			URL:         signed,
		})
	}
	return result, nil
}

func (s *BatchImageDownloadService) resolvePublishedSingleFileArchiveBytes(
	ctx context.Context,
	job *BatchImageJob,
	fileCount int,
	sampleItems []*BatchImageItem,
) (int64, bool, error) {
	if fileCount != 1 || job == nil || job.ItemCount <= 0 {
		return 0, false, nil
	}
	marker := batchImageCOSArchiveMarker(1)
	if summaryRepo, ok := s.Repo.(BatchImageArchiveSummaryRepository); ok {
		summary, err := summaryRepo.SummarizeBatchImageSingleFileArchive(ctx, job.BatchID, marker)
		if err != nil {
			return 0, false, err
		}
		if summary != nil &&
			summary.TotalItems == job.ItemCount &&
			summary.MatchingMarker == summary.TotalItems &&
			summary.PositiveByteItems == summary.TotalItems &&
			summary.TotalBytes > 0 {
			return summary.TotalBytes, true, nil
		}
		return 0, false, nil
	}
	// Narrow fallback for repositories without the SQL aggregate helper (e.g. unit fakes):
	// safe only when ItemCount==1 and the 2-row probe proves exactly one row exists.
	if job.ItemCount == 1 && len(sampleItems) == 1 &&
		batchImageDerefString(sampleItems[0].ProviderSourceObject) == marker &&
		sampleItems[0].SourceByteLength != nil && *sampleItems[0].SourceByteLength > 0 {
		return *sampleItems[0].SourceByteLength, true, nil
	}
	return 0, false, nil
}

func (s *BatchImageDownloadService) archiveMetaCacheKey(key string) string {
	endpoint := ""
	bucket := ""
	if s != nil && s.Config != nil {
		endpoint = strings.TrimSpace(s.Config.BatchImage.DeliveryCOSEndpoint)
		bucket = strings.TrimSpace(s.Config.BatchImage.DeliveryCOSBucket)
	}
	return endpoint + "|" + bucket + "|" + key
}

func (s *BatchImageDownloadService) resolveArchiveFileSizeViaHead(
	budgetCtx context.Context,
	batchID string,
	fileIndex int,
	key string,
) (int64, error) {
	cacheKey := s.archiveMetaCacheKey(key)
	now := time.Now()
	if cachedSize, cachedType, hit := s.archiveMeta.get(cacheKey, now); hit {
		if cachedSize > 0 && normalizeBatchImageArchiveContentType(cachedType) == batchImageCOSArchiveContentType {
			return cachedSize, nil
		}
	}
	if err := budgetCtx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return 0, context.Canceled
		}
		logger.L().Warn("batch_image.result_files_head_timeout",
			zap.String("batch_id", batchID),
			zap.Int("file_index", fileIndex),
			zap.Error(err),
		)
		return 0, ErrBatchImageDeliveryFailed
	}
	attemptTimeout := batchImageResultFilesHeadAttemptTimeout
	if deadline, ok := budgetCtx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			logger.L().Warn("batch_image.result_files_head_timeout",
				zap.String("batch_id", batchID),
				zap.Int("file_index", fileIndex),
				zap.Error(context.DeadlineExceeded),
			)
			return 0, ErrBatchImageDeliveryFailed
		}
		if remaining < attemptTimeout {
			attemptTimeout = remaining
		}
	}
	ch := s.archiveMeta.flight.DoChan(cacheKey, func() (any, error) {
		if cachedSize, cachedType, hit := s.archiveMeta.get(cacheKey, time.Now()); hit {
			if cachedSize > 0 && normalizeBatchImageArchiveContentType(cachedType) == batchImageCOSArchiveContentType {
				return cachedSize, nil
			}
		}
		attemptCtx, cancel := context.WithTimeout(context.WithoutCancel(budgetCtx), attemptTimeout)
		defer cancel()
		size, contentType, err := s.DeliveryStore.Head(attemptCtx, key)
		if err != nil {
			return nil, err
		}
		if size <= 0 || normalizeBatchImageArchiveContentType(contentType) != batchImageCOSArchiveContentType {
			return nil, ErrBatchImageResultMissing
		}
		s.archiveMeta.put(cacheKey, size, contentType, time.Now())
		return size, nil
	})
	var res singleflight.Result
	select {
	case <-budgetCtx.Done():
		if errors.Is(budgetCtx.Err(), context.Canceled) {
			return 0, context.Canceled
		}
		logger.L().Warn("batch_image.result_files_head_timeout",
			zap.String("batch_id", batchID),
			zap.Int("file_index", fileIndex),
			zap.Error(budgetCtx.Err()),
		)
		return 0, ErrBatchImageDeliveryFailed
	case res = <-ch:
	}
	if res.Err != nil {
		if errors.Is(res.Err, context.Canceled) {
			return 0, context.Canceled
		}
		if errors.Is(res.Err, ErrBatchImageResultMissing) || errors.Is(res.Err, ErrBatchImageDeliveryObjectMissing) {
			return 0, ErrBatchImageResultMissing
		}
		logger.L().Warn("batch_image.result_files_head_failed",
			zap.String("batch_id", batchID),
			zap.Int("file_index", fileIndex),
			zap.Error(res.Err),
		)
		return 0, ErrBatchImageDeliveryFailed
	}
	size, ok := res.Val.(int64)
	if !ok || size <= 0 {
		return 0, ErrBatchImageResultMissing
	}
	return size, nil
}

func (s *BatchImageDownloadService) writeZipImages(ctx context.Context, zipWriter *zip.Writer, resultReader io.Reader, successItems []*BatchImageItem) (*BatchImageZipResult, []batchImageZipManifestFile, []batchImageZipError, error) {
	successByID := make(map[string]*BatchImageItem, len(successItems))
	missing := make(map[string]struct{}, len(successItems))
	for _, item := range successItems {
		if item == nil {
			continue
		}
		successByID[item.CustomID] = item
		missing[item.CustomID] = struct{}{}
	}
	scanner := bufio.NewScanner(resultReader)
	scanner.Buffer(make([]byte, 0, 64*1024), batchImageDownloadScannerMaxLineBytes)

	result := &BatchImageZipResult{}
	var manifestFiles []batchImageZipManifestFile
	var zipErrors []batchImageZipError
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return result, manifestFiles, zipErrors, err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		images, err := ExtractBatchImagePartsFromResultLine([]byte(line))
		if err != nil {
			return result, manifestFiles, zipErrors, err
		}
		item := successByID[images.CustomID]
		if item == nil {
			continue
		}
		delete(missing, images.CustomID)
		if len(images.Images) == 0 {
			zipErrors = append(zipErrors, batchImageZipError{CustomID: images.CustomID, Code: "EMPTY_IMAGE_OUTPUT", Message: "provider response contained no image output"})
			continue
		}
		for idx, image := range images.Images {
			extension := image.Extension
			if extension == "" {
				extension = "bin"
			}
			filename := batchImageZipImageFilename(item.CustomID, idx, extension)
			entry, err := zipWriter.CreateHeader(&zip.FileHeader{Name: filename, Method: zip.Deflate})
			if err != nil {
				return result, manifestFiles, zipErrors, err
			}
			decoder := base64.NewDecoder(base64.StdEncoding, strings.NewReader(image.Base64Data))
			if _, err := io.Copy(entry, decoder); err != nil {
				zipErrors = append(zipErrors, batchImageZipError{CustomID: item.CustomID, Code: "IMAGE_DECODE_FAILED", Message: "image data could not be decoded"})
				continue
			}
			result.FileCount++
			manifestFiles = append(manifestFiles, batchImageZipManifestFile{
				CustomID:   item.CustomID,
				Filename:   filename,
				MimeType:   image.MimeType,
				ImageIndex: idx,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return result, manifestFiles, zipErrors, err
	}
	missingIDs := make([]string, 0, len(missing))
	for customID := range missing {
		missingIDs = append(missingIDs, customID)
	}
	sort.Strings(missingIDs)
	for _, customID := range missingIDs {
		zipErrors = append(zipErrors, batchImageZipError{CustomID: customID, Code: "RESULT_MISSING", Message: "provider result was not found for item"})
	}
	return result, manifestFiles, zipErrors, nil
}

func (s *BatchImageDownloadService) writeZipUpscaledImages(ctx context.Context, zipWriter *zip.Writer, job *BatchImageJob, successItems []*BatchImageItem) (*BatchImageZipResult, []batchImageZipManifestFile, []batchImageZipError, error) {
	result := &BatchImageZipResult{}
	var manifestFiles []batchImageZipManifestFile
	var zipErrors []batchImageZipError
	store, ok := s.DeliveryStore.(BatchImageUpscaleObjectStore)
	if !ok || store == nil || s.Config == nil {
		return result, nil, nil, ErrBatchImageDeliveryNotConfigured
	}
	for _, item := range successItems {
		if err := ctx.Err(); err != nil {
			return result, manifestFiles, zipErrors, err
		}
		if !isBatchImageUpscaledItem(item) {
			zipErrors = append(zipErrors, batchImageZipError{CustomID: item.CustomID, Code: "RESULT_MISSING", Message: "upscaled result marker is missing"})
			continue
		}
		extension := batchImageDerefString(item.FileExtension)
		expectedType := normalizeBatchImageOutputMime(batchImageDerefString(item.MimeType))
		for imageIndex := 0; imageIndex < item.ImageCount; imageIndex++ {
			key, err := batchImageUpscaleObjectKey(s.Config, job.BatchID, item.CustomID, imageIndex, extension)
			if err != nil {
				return result, manifestFiles, zipErrors, err
			}
			objectCtx, cancelObject := context.WithTimeout(ctx, batchImageUpscaleObjectReadTimeout)
			reader, size, contentType, err := store.Open(objectCtx, key)
			if err != nil || size <= 0 || expectedType == "" || normalizeBatchImageOutputMime(contentType) != expectedType {
				if reader != nil {
					_ = reader.Close()
				}
				cancelObject()
				zipErrors = append(zipErrors, batchImageZipError{CustomID: item.CustomID, Code: "RESULT_MISSING", Message: "upscaled image object is missing"})
				continue
			}
			filename := batchImageZipImageFilename(item.CustomID, imageIndex, extension)
			entry, createErr := zipWriter.CreateHeader(&zip.FileHeader{Name: filename, Method: zip.Deflate})
			if createErr != nil {
				_ = reader.Close()
				cancelObject()
				return result, manifestFiles, zipErrors, createErr
			}
			_, copyErr := io.Copy(entry, &batchImageContextReader{ctx: objectCtx, reader: reader})
			closeErr := reader.Close()
			cancelObject()
			if copyErr != nil || closeErr != nil {
				zipErrors = append(zipErrors, batchImageZipError{CustomID: item.CustomID, Code: "RESULT_READ_FAILED", Message: "upscaled image object could not be read"})
				continue
			}
			result.FileCount++
			manifestFiles = append(manifestFiles, batchImageZipManifestFile{CustomID: item.CustomID, Filename: filename, MimeType: expectedType, ImageIndex: imageIndex})
		}
	}
	return result, manifestFiles, zipErrors, nil
}

type batchImageContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *batchImageContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (s *BatchImageDownloadService) getCompletedJob(ctx context.Context, owner BatchImageOwner, batchID string) (*BatchImageJob, error) {
	if s == nil || s.Repo == nil {
		return nil, ErrBatchImageDownloadFailed
	}
	job, err := s.Repo.GetBatchImageJobForDownload(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	switch job.Status {
	case BatchImageJobStatusCompleted:
		if job.OutputDeletedAt != nil || (job.OutputExpiresAt != nil && !job.OutputExpiresAt.After(time.Now())) {
			return nil, ErrBatchImageOutputDeleted
		}
		return job, nil
	case BatchImageJobStatusOutputDeleted:
		return nil, ErrBatchImageOutputDeleted
	default:
		return nil, ErrBatchImageNotReady
	}
}

func (s *BatchImageDownloadService) providerAndAccount(ctx context.Context, job *BatchImageJob) (BatchImageProvider, *Account, error) {
	if s == nil || s.ProviderRegistry == nil || s.AccountResolver == nil || job == nil {
		return nil, nil, ErrBatchImageDownloadFailed
	}
	provider, ok := s.ProviderRegistry.Get(job.Provider)
	if !ok || provider == nil {
		return nil, nil, ErrBatchImageUnsupportedProvider
	}
	if job.AccountID == nil || *job.AccountID <= 0 {
		return nil, nil, ErrBatchImageMissingAccountID
	}
	account, err := s.AccountResolver.ResolveBatchImageAccount(ctx, *job.AccountID)
	if err != nil {
		return nil, nil, ErrBatchImageDownloadFailed
	}
	if !provider.SupportsAccount(account) {
		return nil, nil, ErrBatchImageProviderUnsupportedAccount
	}
	return provider, account, nil
}

func (s *BatchImageDownloadService) acquirePermit(ctx context.Context, userID int64, kind string) (BatchImageDownloadPermit, error) {
	if s == nil || s.Limiter == nil {
		return nil, nil
	}
	permit, err := s.Limiter.Acquire(ctx, fmt.Sprintf("%d", userID), kind)
	if err != nil {
		if infraerrors.Code(err) == http.StatusTooManyRequests {
			return nil, ErrBatchImageDownloadLimited
		}
		return nil, ErrBatchImageDownloadLimited.WithCause(err)
	}
	return permit, nil
}

func (s *BatchImageDownloadService) maxZipItems() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxDownloadItemsZip > 0 {
		return s.Config.BatchImage.MaxDownloadItemsZip
	}
	return defaultBatchImageZipMaxItems
}

func (s *BatchImageDownloadService) maxDownloadBytes() int64 {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxDownloadBytesPerRequest > 0 {
		return s.Config.BatchImage.MaxDownloadBytesPerRequest
	}
	return defaultBatchImageZipMaxBytes
}

func (s *BatchImageDownloadService) maxDownloadDuration() time.Duration {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxDownloadDurationSeconds > 0 {
		return time.Duration(s.Config.BatchImage.MaxDownloadDurationSeconds) * time.Second
	}
	return defaultBatchImageDownloadDuration
}

func (s *BatchImageDownloadService) deliveryDownloadTTL() time.Duration {
	if s != nil && s.Config != nil && s.Config.BatchImage.DeliveryDownloadTTLSeconds > 0 {
		return time.Duration(s.Config.BatchImage.DeliveryDownloadTTLSeconds) * time.Second
	}
	return 5 * time.Minute
}

func ExtractBatchImagePartsFromResultLine(line []byte) (*BatchImageLineImages, error) {
	var obj map[string]any
	if err := json.Unmarshal(line, &obj); err != nil {
		return nil, ErrBatchImageIndexParseFailed.WithCause(err)
	}
	customID := batchImageFirstNonEmptyString(
		batchImageMapString(obj, "key"),
		batchImageMapString(obj, "custom_id"),
		batchImageMapString(obj, "customId"),
		batchImageNestedString(obj, "request", "key"),
	)
	if customID == "" {
		return nil, ErrBatchImageIndexParseFailed.WithCause(fmt.Errorf("missing custom id"))
	}
	out := &BatchImageLineImages{CustomID: customID}
	out.Images = batchImageFinalImages(obj)
	if len(out.Images) > 0 {
		return out, nil
	}
	if code, message, ok := batchImageFailureFromProviderFields(obj); ok {
		out.ErrorCode = code
		out.ErrorMessage = truncateBatchImageMessage(message, batchImageMaxErrorMessageLength)
		return out, nil
	}
	if _, hasResponse := obj["response"]; hasResponse || batchImageHasCandidates(obj) {
		out.ErrorCode = "EMPTY_IMAGE_OUTPUT"
		out.ErrorMessage = "provider response contained no image output"
		return out, nil
	}
	out.ErrorCode = "PROVIDER_ITEM_FAILED"
	out.ErrorMessage = "provider result line contained no image output"
	return out, nil
}

func batchImageFinalImages(obj map[string]any) []BatchImageInlineImage {
	images := extractBatchImageInlineImages(batchImageNestedAny(obj, "response", "candidates"))
	if len(images) != 0 {
		return images
	}
	return extractBatchImageInlineImages(obj["candidates"])
}

func extractBatchImageInlineImages(raw any) []BatchImageInlineImage {
	candidates, ok := raw.([]any)
	if !ok {
		return nil
	}
	var finalImages []BatchImageInlineImage
	for _, candidateRaw := range candidates {
		candidate, ok := candidateRaw.(map[string]any)
		if !ok {
			continue
		}
		parts, ok := batchImageNestedAny(candidate, "content", "parts").([]any)
		if !ok {
			continue
		}
		for _, partRaw := range parts {
			part, ok := partRaw.(map[string]any)
			if !ok {
				continue
			}
			inline, ok := firstMap(part["inlineData"], part["inline_data"])
			if !ok {
				continue
			}
			data := strings.TrimSpace(batchImageMapString(inline, "data"))
			mime := strings.TrimSpace(batchImageFirstNonEmptyString(batchImageMapString(inline, "mimeType"), batchImageMapString(inline, "mime_type")))
			if data == "" || !strings.HasPrefix(strings.ToLower(mime), "image/") {
				continue
			}
			img := BatchImageInlineImage{
				MimeType:   mime,
				Extension:  batchImageFileExtension(mime),
				Base64Data: data,
			}
			if isThought, _ := part["thought"].(bool); !isThought {
				finalImages = append(finalImages, img)
			}
		}
	}
	return finalImages
}

func findBatchImageLineImages(r io.Reader, customID string) (*BatchImageLineImages, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), batchImageDownloadScannerMaxLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parsed, err := ExtractBatchImagePartsFromResultLine([]byte(line))
		if err != nil {
			return nil, err
		}
		if parsed.CustomID != customID {
			continue
		}
		if len(parsed.Images) == 0 {
			if parsed.ErrorCode != "" {
				return nil, ErrBatchImageItemFailed
			}
			return nil, ErrBatchImageResultMissing
		}
		return parsed, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, ErrBatchImageDownloadFailed.WithCause(err)
	}
	return nil, ErrBatchImageResultMissing
}

func BatchImageSafeDownloadFilename(customID, extension string) string {
	base := sanitizeBatchImageFilenameBase(customID)
	extension = sanitizeBatchImageFilenameExtension(extension)
	if extension == "" {
		extension = "bin"
	}
	return base + "." + extension
}

func BatchImageContentDispositionAttachment(filename string) string {
	filename = strings.ReplaceAll(filename, "\\", "_")
	filename = strings.ReplaceAll(filename, `"`, "_")
	filename = sanitizeBatchImageFilenameBase(strings.TrimSuffix(filename, filepath.Ext(filename))) + filepath.Ext(filename)
	return `attachment; filename="` + filename + `"`
}

func sanitizeBatchImageFilenameBase(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "image"
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == 0:
			_ = b.WriteByte('_')
		case unicode.IsControl(r):
			_ = b.WriteByte('_')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.':
			_, _ = b.WriteRune(r)
		default:
			_ = b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ". ")
	for strings.Contains(out, "..") {
		out = strings.ReplaceAll(out, "..", "_")
	}
	out = strings.Trim(out, ". ")
	if out == "" {
		out = "image"
	}
	if len(out) > 120 {
		out = strings.TrimRight(out[:120], ". ")
	}
	if out == "" {
		out = "image"
	}
	return out
}

func sanitizeBatchImageFilenameExtension(extension string) string {
	extension = strings.TrimPrefix(strings.TrimSpace(strings.ToLower(extension)), ".")
	var b strings.Builder
	for _, r := range extension {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			_, _ = b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func batchImageZipImageFilename(customID string, imageIndex int, extension string) string {
	base := sanitizeBatchImageFilenameBase(customID)
	if imageIndex > 0 {
		base = fmt.Sprintf("%s_%d", base, imageIndex+1)
	}
	return "images/" + BatchImageSafeDownloadFilename(base, extension)
}

func writeBatchImageZipJSON(zipWriter *zip.Writer, name string, value any) error {
	entry, err := zipWriter.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(entry)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

type batchImageZipManifest struct {
	BatchID      string                      `json:"batch_id"`
	Model        string                      `json:"model"`
	ItemCount    int                         `json:"item_count"`
	SuccessCount int                         `json:"success_count"`
	FailCount    int                         `json:"fail_count"`
	Files        []batchImageZipManifestFile `json:"files"`
}

type batchImageZipManifestFile struct {
	CustomID   string `json:"custom_id"`
	Filename   string `json:"filename"`
	MimeType   string `json:"mime_type"`
	ImageIndex int    `json:"image_index"`
}

type batchImageZipError struct {
	CustomID string `json:"custom_id"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

func batchImageZipErrorsFromItems(items []*BatchImageItem) []batchImageZipError {
	out := make([]batchImageZipError, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		out = append(out, batchImageZipError{
			CustomID: item.CustomID,
			Code:     batchImageDerefString(item.ErrorCode),
			Message:  sanitizeBatchImagePublicMessage(batchImageDerefString(item.ErrorMessage)),
		})
	}
	return out
}

type batchImagePermitReadCloser struct {
	io.Reader
	closer io.Closer
	permit BatchImageDownloadPermit
	cancel context.CancelFunc
	once   sync.Once
	err    error
}

func (r *batchImagePermitReadCloser) Close() error {
	r.once.Do(func() {
		if r.closer != nil {
			r.err = r.closer.Close()
		}
		if r.cancel != nil {
			r.cancel()
		}
		if r.permit != nil {
			if err := r.permit.Release(context.Background()); r.err == nil {
				r.err = err
			}
		}
	})
	return r.err
}
