package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

const (
	VideoArchiveMaxBytes               = 100_000_000
	CCVideoArchiveMaxBytes             = 300_000_000
	defaultMediaCloudCleanupInterval   = 30 * time.Minute
	defaultMediaCloudCleanupBatchSize  = 100
	defaultMediaCloudOverQuotaUsers    = 50
	defaultMediaCloudEvictBatchSize    = 100
	defaultMediaCloudImageProtectGrace = 10 * time.Minute
)

var (
	ErrMediaCloudUnavailable = errors.New("media cloud storage unavailable")
)

type MediaCloudPolicy struct {
	MembershipLevel int   `json:"membership_level"`
	QuotaMB         int   `json:"quota_mb"`
	QuotaBytes      int64 `json:"quota_bytes"`
	RetentionDays   int   `json:"retention_days"`
}

type UserMediaCloudUsage struct {
	MembershipLevel int   `json:"membership_level"`
	QuotaMB         int   `json:"quota_mb"`
	QuotaBytes      int64 `json:"quota_bytes"`
	RetentionDays   int   `json:"retention_days"`
	UsedBytes       int64 `json:"used_bytes"`
	ImageBytes      int64 `json:"image_bytes"`
	VideoBytes      int64 `json:"video_bytes"`
	ImageCount      int64 `json:"image_count"`
	VideoCount      int64 `json:"video_count"`
	ArchiveEnabled  bool  `json:"archive_enabled"`
}

type VideoStudioArchiveMetadata struct {
	DigitalHumanReceipt string
	UserID              int64
	JobID               string
	MediaObjectKey      string
	MediaContentType    string
	MediaSizeBytes      int64
	MediaSHA256         string
	MediaProbe          *MediaStreamProbe
	PosterObjectKey     string
	ArchivedAt          time.Time
	ExpiresAt           time.Time
}

type MediaCloudAsset struct {
	Kind            string // "video" or "image"
	ID              string // video UUID or batch_id
	UserID          int64
	SizeBytes       int64
	CreatedAt       time.Time
	MediaObjectKey  string
	PosterObjectKey string
}

type MediaCloudCleanupResult struct {
	ExpiredVideosCleaned int
	QuotaVideosEvicted   int
	QuotaImagesEvicted   int
	BytesFreed           int64
	UsersChecked         int
}

type MediaCloudImageCleaner interface {
	CleanupOutput(ctx context.Context, batchID string, reason string) error
}

type MediaCloudStore interface {
	UserMediaCloudPolicy(ctx context.Context, userID int64) (MediaCloudPolicy, error)
	UserMediaCloudUsage(ctx context.Context, userID int64, now time.Time) (*UserMediaCloudUsage, error)
	SaveVideoStudioArchive(ctx context.Context, meta VideoStudioArchiveMetadata) (bool, error)
	ListExpiredVideoArchives(ctx context.Context, now time.Time, limit int) ([]MediaCloudAsset, error)
	MarkVideoArchiveDeleted(ctx context.Context, userID int64, jobID, reason string, deletedAt time.Time) error
	ListOverQuotaUserIDs(ctx context.Context, now time.Time, limit int) ([]int64, error)
	ListUserEvictableMediaAssets(ctx context.Context, userID int64, now time.Time, imageGrace time.Duration, limit int) ([]MediaCloudAsset, error)
}

type MediaCloudService struct {
	store        MediaCloudStore
	objectStore  BatchImageUpscaleObjectStore
	imageCleaner MediaCloudImageCleaner
	cfg          *config.Config
	leaderLock   *singletonJobLock

	mu           sync.Mutex
	sweepRunning map[int64]bool
	cancel       context.CancelFunc
	done         chan struct{}
}

func NewMediaCloudService(
	store MediaCloudStore,
	objectStore BatchImageUpscaleObjectStore,
	imageCleaner MediaCloudImageCleaner,
	cfg *config.Config,
) *MediaCloudService {
	return &MediaCloudService{
		store:        store,
		objectStore:  objectStore,
		imageCleaner: imageCleaner,
		cfg:          cfg,
		sweepRunning: make(map[int64]bool),
	}
}

func (s *MediaCloudService) ArchiveEnabled() bool {
	return s != nil && s.store != nil && s.objectStore != nil
}

func (s *MediaCloudService) cosPrefix() string {
	if s == nil || s.cfg == nil {
		return "video-studio"
	}
	base := strings.Trim(strings.TrimSpace(s.cfg.BatchImage.DeliveryCOSPrefix), "/")
	if base == "" {
		return "video-studio"
	}
	return path.Join(base, "video-studio")
}

func (s *MediaCloudService) digitalAssetPrefix() string {
	if s == nil || s.cfg == nil {
		return "digital-assets"
	}
	base := strings.Trim(strings.TrimSpace(s.cfg.BatchImage.DeliveryCOSPrefix), "/")
	if base == "" {
		return "digital-assets"
	}
	return path.Join(base, "digital-assets")
}

func (s *MediaCloudService) digitalHumanStagingPrefix() string {
	if s == nil || s.cfg == nil {
		return "digital-human-staging"
	}
	base := strings.Trim(strings.TrimSpace(s.cfg.BatchImage.DeliveryCOSPrefix), "/")
	if base == "" {
		return "digital-human-staging"
	}
	return path.Join(base, "digital-human-staging")
}

func (s *MediaCloudService) refreshDigitalHumanInputs(ctx context.Context, r *DigitalHumanRequest) error {
	for _, input := range []struct {
		key    string
		target *string
	}{{r.audioStageKey, &r.AudioURL}, {r.visualStageKey, &r.VideoURL}} {
		if input.key == "" {
			continue
		}
		signer, ok := s.objectStore.(mediaCloudPresigner)
		if !ok || !strings.HasPrefix(input.key, s.digitalHumanStagingPrefix()+"/") || path.Clean(input.key) != input.key {
			return ErrMediaCloudUnavailable
		}
		signed, err := signer.PresignGet(ctx, input.key, path.Base(input.key), 3*time.Hour)
		if err != nil || !dhMediaURL(signed) {
			return ErrMediaCloudUnavailable
		}
		*input.target = signed
	}
	return nil
}

// StageDigitalHumanInput uploads inline media bytes to an isolated private staging
// prefix and mints a short-lived signed GET URL for downstream inference workers.
func (s *MediaCloudService) StageDigitalHumanInput(ctx context.Context, userID int64, jobID, role, contentType string, data []byte) (string, string, error) {
	if len(data) == 0 {
		return "", "", errors.New("invalid digital human staging input")
	}
	return s.StageDigitalHumanInputReader(ctx, userID, jobID, role, contentType, bytes.NewReader(data), int64(len(data)))
}

// StageDigitalHumanInputReader streams a staged media file to private object storage
// without buffering the entire payload in memory, minting a 2-hour signed GET URL.
func (s *MediaCloudService) StageDigitalHumanInputReader(ctx context.Context, userID int64, jobID, role, contentType string, r io.Reader, size int64) (string, string, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	key, err := s.stageDigitalHumanObject(ctx, userID, jobID, role, contentType, r, size)
	if err != nil {
		return "", "", err
	}
	ext := path.Ext(key)
	presigner, ok := s.objectStore.(mediaCloudPresigner)
	if !ok || presigner == nil {
		_ = s.objectStore.Delete(ctx, []string{key})
		return "", "", ErrMediaCloudUnavailable
	}
	signed, err := presigner.PresignGet(ctx, key, role+ext, 3*time.Hour)
	if err != nil || strings.TrimSpace(signed) == "" {
		_ = s.objectStore.Delete(ctx, []string{key})
		return "", "", ErrMediaCloudUnavailable
	}
	return key, signed, nil
}

func (s *MediaCloudService) stageDigitalHumanObject(ctx context.Context, userID int64, jobID, role, contentType string, r io.Reader, size int64) (string, error) {
	if !s.DigitalAssetObjectStoreEnabled() {
		return "", ErrMediaCloudUnavailable
	}
	if userID <= 0 || strings.TrimSpace(jobID) == "" || r == nil || size <= 0 {
		return "", errors.New("invalid digital human staging input")
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" || strings.Contains(role, "/") || strings.Contains(role, "..") {
		return "", errors.New("invalid digital human staging role")
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	ext := digitalHumanMediaExt(ct)
	key := path.Join(s.digitalHumanStagingPrefix(), fmt.Sprintf("u%d/%s/%s_%s%s", userID, strings.TrimSpace(jobID), role, uuid.NewString(), ext))
	if err := s.objectStore.Put(ctx, key, ct, r, size); err != nil {
		return "", err
	}
	return key, nil
}

type mediaCloudPutPresigner interface {
	PresignPut(ctx context.Context, key string, expires time.Duration) (string, error)
}

// PresignDigitalHumanOutputPut optionally mints a short-lived PUT URL so workers
// that support direct upload can deposit MP4 output directly into private staging.
func (s *MediaCloudService) PresignDigitalHumanOutputPut(ctx context.Context, userID int64, jobID string) (string, string, error) {
	return s.presignDigitalHumanOutputKey(ctx, userID, jobID, fmt.Sprintf("output_%s.mp4", uuid.NewString()))
}

// PresignDigitalHumanAttemptOutputPut mints an attempt-isolated PUT URL strictly
// scoped under <stagingPrefix>/u<userID>/<jobID>/ so ownership checks and crash
// recovery use the exact persisted key without ever mutating the jobID directory.
func (s *MediaCloudService) PresignDigitalHumanAttemptOutputPut(ctx context.Context, userID int64, jobID, attemptTag string, attempt int) (string, string, error) {
	if attempt <= 0 {
		attempt = 1
	}
	tag := sanitizeDigitalHumanStageToken(attemptTag)
	if tag == "" {
		tag = "worker"
	}
	filename := fmt.Sprintf("attempt_%s_a%d_%s.mp4", tag, attempt, uuid.NewString())
	if s != nil && s.cfg != nil && s.cfg.DigitalHuman.TokyoIngestEnabled {
		return s.signDigitalHumanUpload(userID, jobID, filename, attempt)
	}
	return s.presignDigitalHumanOutputKey(ctx, userID, jobID, filename)
}

func sanitizeDigitalHumanStageToken(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			_, _ = b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *MediaCloudService) presignDigitalHumanOutputKey(ctx context.Context, userID int64, jobID, filename string) (string, string, error) {
	jobID = strings.TrimSpace(jobID)
	if !s.DigitalAssetObjectStoreEnabled() || userID <= 0 || jobID == "" || strings.ContainsAny(jobID, "/\\") || strings.Contains(jobID, "..") {
		return "", "", ErrMediaCloudUnavailable
	}
	signer, ok := s.objectStore.(mediaCloudPutPresigner)
	if !ok || signer == nil {
		return "", "", ErrMediaCloudUnavailable
	}
	key := path.Join(s.digitalHumanStagingPrefix(), fmt.Sprintf("u%d/%s/%s", userID, jobID, filename))
	putURL, err := signer.PresignPut(ctx, key, 3*time.Hour)
	if err != nil || strings.TrimSpace(putURL) == "" {
		return "", "", ErrMediaCloudUnavailable
	}
	return key, putURL, nil
}

// OpenDigitalHumanStagingObject opens a staged object under digital-human-staging/.
func (s *MediaCloudService) OpenDigitalHumanStagingObject(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	if !s.DigitalAssetObjectStoreEnabled() {
		return nil, 0, "", ErrMediaCloudUnavailable
	}
	prefix := s.digitalHumanStagingPrefix() + "/"
	if !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		return nil, 0, "", errors.New("invalid digital human staging key")
	}
	return s.objectStore.Open(ctx, key)
}

// DeleteDigitalHumanStaging removes temporary staging files after job completion.
func (s *MediaCloudService) DeleteDigitalHumanStaging(ctx context.Context, keys []string) {
	if !s.DigitalAssetObjectStoreEnabled() || len(keys) == 0 {
		return
	}
	prefix := s.digitalHumanStagingPrefix() + "/"
	safe := make([]string, 0, len(keys))
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if strings.HasPrefix(k, prefix) && !strings.Contains(k, "..") {
			safe = append(safe, k)
		}
	}
	if len(safe) > 0 {
		_ = s.objectStore.Delete(ctx, safe)
	}
}

func digitalHumanMediaExt(contentType string) string {
	switch contentType {
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/aac":
		return ".m4a"
	case "audio/ogg":
		return ".ogg"
	case "audio/flac":
		return ".flac"
	case "audio/webm":
		return ".webm"
	default:
		return ".bin"
	}
}

// DigitalAssetObjectStoreEnabled reports whether private object storage is wired
// for uploading and reading digital asset media files.
func (s *MediaCloudService) DigitalAssetObjectStoreEnabled() bool {
	return s != nil && s.objectStore != nil
}

// BuildDigitalAssetObjectKey constructs an isolated private object key scoped strictly to
// either a personal owner (u<user_id>) or a team owner (t<team_id>), preventing path traversal
// or cross-tenant key overlap.
func (s *MediaCloudService) BuildDigitalAssetObjectKey(space DigitalAssetSpace, ownerID int64, assetPublicID, slot, ext string) (string, error) {
	if ownerID <= 0 {
		return "", ErrDigitalAssetInvalid
	}
	assetPublicID = strings.TrimSpace(assetPublicID)
	slot = strings.ToLower(strings.TrimSpace(slot))
	if assetPublicID == "" || strings.Contains(assetPublicID, "/") || strings.Contains(assetPublicID, "..") {
		return "", ErrDigitalAssetInvalid
	}
	if slot == "" || strings.Contains(slot, "/") || strings.Contains(slot, "..") {
		return "", ErrDigitalAssetInvalid
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	if strings.Contains(ext, "/") || strings.Contains(ext, "..") || len(ext) > 12 {
		return "", ErrDigitalAssetInvalid
	}
	var scopeDir string
	switch space {
	case DigitalAssetSpacePersonal:
		scopeDir = fmt.Sprintf("personal/u%d", ownerID)
	case DigitalAssetSpaceTeam:
		scopeDir = fmt.Sprintf("team/t%d", ownerID)
	default:
		return "", ErrDigitalAssetInvalid
	}
	return path.Join(s.digitalAssetPrefix(), scopeDir, assetPublicID, fmt.Sprintf("%s_%s%s", slot, uuid.NewString(), ext)), nil
}

// ValidateDigitalAssetObjectKey verifies that an object key belongs strictly to the expected
// personal or team space prefix (defense-in-depth against cross-space/cross-user key tampering).
func (s *MediaCloudService) ValidateDigitalAssetObjectKey(key string, space DigitalAssetSpace, ownerID int64, assetPublicID string) bool {
	key = strings.TrimSpace(key)
	if key == "" || ownerID <= 0 || strings.Contains(key, "..") || strings.HasPrefix(key, "/") {
		return false
	}
	var expectedPrefix string
	switch space {
	case DigitalAssetSpacePersonal:
		expectedPrefix = path.Join(s.digitalAssetPrefix(), fmt.Sprintf("personal/u%d", ownerID), assetPublicID) + "/"
	case DigitalAssetSpaceTeam:
		expectedPrefix = path.Join(s.digitalAssetPrefix(), fmt.Sprintf("team/t%d", ownerID), assetPublicID) + "/"
	default:
		return false
	}
	return strings.HasPrefix(key, expectedPrefix)
}

func (s *MediaCloudService) PutDigitalAssetObject(ctx context.Context, key, contentType string, body io.Reader, size int64) error {
	if !s.DigitalAssetObjectStoreEnabled() {
		return ErrMediaCloudUnavailable
	}
	prefix := s.digitalAssetPrefix() + "/"
	if !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		return ErrDigitalAssetInvalid
	}
	return s.objectStore.Put(ctx, key, contentType, body, size)
}

func (s *MediaCloudService) OpenDigitalAssetObject(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	if !s.DigitalAssetObjectStoreEnabled() {
		return nil, 0, "", ErrMediaCloudUnavailable
	}
	prefix := s.digitalAssetPrefix() + "/"
	if !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		return nil, 0, "", ErrDigitalAssetNotFound
	}
	return s.objectStore.Open(ctx, key)
}

// PresignDigitalAssetObject mints a short-lived signed GET URL (capped at 15 minutes)
// so downstream inference providers or authorized clients can read reference media directly
// from private object storage without re-uploading.
func (s *MediaCloudService) PresignDigitalAssetObject(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	if !s.DigitalAssetObjectStoreEnabled() {
		return "", ErrMediaCloudUnavailable
	}
	prefix := s.digitalAssetPrefix() + "/"
	if !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		return "", ErrDigitalAssetNotFound
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > 15*time.Minute {
		ttl = 15 * time.Minute
	}
	presigner, ok := s.objectStore.(mediaCloudPresigner)
	if !ok || presigner == nil {
		return "", ErrMediaCloudUnavailable
	}
	signed, err := presigner.PresignGet(ctx, key, filename, ttl)
	if err != nil || strings.TrimSpace(signed) == "" {
		return "", ErrMediaCloudUnavailable
	}
	return signed, nil
}

func (s *MediaCloudService) DeleteDigitalAssetObjects(ctx context.Context, keys []string) error {
	if !s.DigitalAssetObjectStoreEnabled() || len(keys) == 0 {
		return nil
	}
	prefix := s.digitalAssetPrefix() + "/"
	safeKeys := make([]string, 0, len(keys))
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if strings.HasPrefix(k, prefix) && !strings.Contains(k, "..") {
			safeKeys = append(safeKeys, k)
		}
	}
	if len(safeKeys) == 0 {
		return nil
	}
	return s.objectStore.Delete(ctx, safeKeys)
}

func videoExtensionForContentType(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0])) {
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "video/3gpp":
		return ".3gp"
	default:
		return ".mp4"
	}
}

func (s *MediaCloudService) GetUserPolicy(ctx context.Context, userID int64) (MediaCloudPolicy, error) {
	if s == nil || s.store == nil || userID <= 0 {
		return defaultMediaCloudPolicy(0), nil
	}
	p, err := s.store.UserMediaCloudPolicy(ctx, userID)
	if err != nil {
		return defaultMediaCloudPolicy(0), err
	}
	return normalizeMediaCloudPolicy(p), nil
}

func defaultMediaCloudPolicy(level int) MediaCloudPolicy {
	quotaMB := DefaultMediaStorageQuotaMB(level)
	days := DefaultMediaRetentionDays(level)
	return MediaCloudPolicy{
		MembershipLevel: level,
		QuotaMB:         quotaMB,
		QuotaBytes:      int64(quotaMB) * 1024 * 1024,
		RetentionDays:   days,
	}
}

func normalizeMediaCloudPolicy(p MediaCloudPolicy) MediaCloudPolicy {
	if !ValidMembershipLevel(p.MembershipLevel) {
		p.MembershipLevel = 0
	}
	if p.QuotaMB < MinMediaStorageQuotaMB {
		p.QuotaMB = DefaultMediaStorageQuotaMB(p.MembershipLevel)
	}
	if p.RetentionDays < MinMediaRetentionDays {
		p.RetentionDays = DefaultMediaRetentionDays(p.MembershipLevel)
	}
	p.QuotaBytes = int64(p.QuotaMB) * 1024 * 1024
	return p
}

// RetentionForUser returns the retention duration for the user's effective membership tier.
func (s *MediaCloudService) RetentionForUser(ctx context.Context, userID int64) (time.Duration, bool) {
	if s == nil || s.store == nil || userID <= 0 {
		return 0, false
	}
	policy, err := s.GetUserPolicy(ctx, userID)
	if err != nil || policy.RetentionDays <= 0 {
		return 0, false
	}
	return time.Duration(policy.RetentionDays) * 24 * time.Hour, true
}

func (s *MediaCloudService) GetUserUsage(ctx context.Context, userID int64) (*UserMediaCloudUsage, error) {
	if s == nil || s.store == nil {
		return nil, ErrMediaCloudUnavailable
	}
	usage, err := s.store.UserMediaCloudUsage(ctx, userID, time.Now())
	if err != nil {
		return nil, err
	}
	policy := normalizeMediaCloudPolicy(MediaCloudPolicy{
		MembershipLevel: usage.MembershipLevel,
		QuotaMB:         usage.QuotaMB,
		RetentionDays:   usage.RetentionDays,
	})
	usage.MembershipLevel = policy.MembershipLevel
	usage.QuotaMB = policy.QuotaMB
	usage.QuotaBytes = policy.QuotaBytes
	usage.RetentionDays = policy.RetentionDays
	// The repository total also includes personal digital assets.
	if usage.UsedBytes == 0 {
		usage.UsedBytes = usage.ImageBytes + usage.VideoBytes
	}
	usage.ArchiveEnabled = s.ArchiveEnabled()
	return usage, nil
}

// ArchiveVideo uploads a completed video file (and optional JPEG poster) to private COS
// and persists the archive metadata on video_studio_jobs, then asynchronously triggers
// oldest-first FIFO quota cleanup if the user exceeds their membership tier quota.
// ArchiveVideo persists a completed video file without inheriting any prior probe
// metadata from VideoStudioJob. Callers that probed the exact same candidate file
// must use ArchiveVideoWithProbe and pass that probe explicitly.
func (s *MediaCloudService) ArchiveVideo(
	ctx context.Context,
	j VideoStudioJob,
	videoFile *os.File,
	videoSize int64,
	contentType string,
	posterJPEG []byte,
) (*VideoStudioArchiveMetadata, error) {
	return s.ArchiveVideoWithProbe(ctx, j, videoFile, videoSize, contentType, posterJPEG, nil)
}

type dhObjectCopier interface {
	CopyObject(context.Context, string, string, string, map[string]string) error
}

// ValidDigitalHumanCopy restricts the storage capability to a same-owner,
// staging-to-studio promotion. The caller also checks exact job/receipt identity.
func ValidDigitalHumanCopy(prefix, src, dst string) bool {
	if path.Clean(src) != src || path.Clean(dst) != dst || strings.ContainsAny(src+dst, "\\\r\n") {
		return false
	}
	a, ok := strings.CutPrefix(src, path.Join(prefix, "digital-human-staging")+"/")
	b, valid := strings.CutPrefix(dst, path.Join(prefix, "video-studio")+"/")
	x, y := strings.Split(a, "/"), strings.Split(b, "/")
	if !ok || !valid || len(x) != 3 || len(y) != 3 || x[0] != y[0] || !strings.HasPrefix(x[0], "u") || !strings.HasPrefix(y[2], "video-") {
		return false
	}
	uid, err := strconv.ParseInt(x[0][1:], 10, 64)
	return err == nil && uid > 0 && dhJobID.MatchString(x[1]) && dhJobID.MatchString(y[1]) && (strings.HasPrefix(x[2], "attempt_") || strings.HasPrefix(x[2], "output_"))
}
func (s *MediaCloudService) CopyObject(ctx context.Context, src, dst, ct string, metadata map[string]string) error {
	copier, ok := s.objectStore.(dhObjectCopier)
	if !ok || !ValidDigitalHumanCopy(strings.TrimSuffix(s.cosPrefix(), "video-studio"), src, dst) {
		return ErrMediaCloudUnavailable
	}
	copyCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return copier.CopyObject(copyCtx, src, dst, ct, metadata)
}

func (s *MediaCloudService) ArchiveVideoWithProbe(
	ctx context.Context,
	j VideoStudioJob,
	videoFile *os.File,
	videoSize int64,
	contentType string,
	posterJPEG []byte,
	candidateProbe *MediaStreamProbe,
) (*VideoStudioArchiveMetadata, error) {
	if !s.ArchiveEnabled() {
		return nil, ErrMediaCloudUnavailable
	}
	limit := int64(VideoArchiveMaxBytes)
	if j.IsCCLane() || j.Lane == VideoLaneDigitalHuman {
		limit = CCVideoArchiveMaxBytes
	}
	if j.UserID <= 0 || j.ID == "" || videoFile == nil || videoSize <= 0 || videoSize > limit {
		return nil, errors.New("invalid video archive input")
	}
	ct := strings.TrimSpace(strings.Split(contentType, ";")[0])
	if ct == "" {
		ct = "video/mp4"
	}
	ext := videoExtensionForContentType(ct)
	baseDir := path.Join(s.cosPrefix(), fmt.Sprintf("u%d/%s", j.UserID, j.ID))
	// Use a unique per-attempt object key so concurrent archive workers never
	// overwrite or delete a winner's persisted COS object on race loss.
	attemptID := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	mediaKey := path.Join(baseDir, "video-"+attemptID+ext)
	var posterKey string
	var uploadedKeys []string

	if _, err := videoFile.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek video archive file: %w", err)
	}
	hasher := sha256.New()
	if hashedBytes, hashErr := io.CopyN(hasher, videoFile, videoSize); hashErr != nil || hashedBytes != videoSize {
		return nil, fmt.Errorf("hash video archive file: %w", hashErr)
	}
	mediaSHA256 := hex.EncodeToString(hasher.Sum(nil))
	if _, err := videoFile.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind video archive file: %w", err)
	}
	if err := s.objectStore.Put(ctx, mediaKey, ct, videoFile, videoSize); err != nil {
		if j.IsCCLane() {
			return nil, ccArchiveError{"cos_put_failed", "video object upload failed", false}
		}
		return nil, fmt.Errorf("upload video archive to COS: %w", err)
	}
	uploadedKeys = append(uploadedKeys, mediaKey)

	if validStudioJPEG(posterJPEG) {
		pk := path.Join(baseDir, "poster-"+attemptID+".jpg")
		if err := s.objectStore.Put(ctx, pk, "image/jpeg", bytes.NewReader(posterJPEG), int64(len(posterJPEG))); err != nil {
			slog.Warn("video studio poster COS upload failed; video archive kept", "job_id", j.ID, "error", err)
		} else {
			posterKey = pk
			uploadedKeys = append(uploadedKeys, pk)
		}
	}

	var probeCopy *MediaStreamProbe
	if candidateProbe != nil && candidateProbe.Measured {
		probeCopy = candidateProbe.Clone()
	}
	return s.recordVideoArchive(ctx, j, mediaKey, ct, videoSize, mediaSHA256, probeCopy, posterKey, uploadedKeys)
}

// Both upload paths use the same CAS, retention and race-loser cleanup. Never
// remove the candidate when the database commit result is ambiguous.
func (s *MediaCloudService) recordVideoArchive(ctx context.Context, j VideoStudioJob, mediaKey, ct string, videoSize int64, mediaSHA256 string, mediaProbe *MediaStreamProbe, posterKey string, uploadedKeys []string) (*VideoStudioArchiveMetadata, error) {
	policy, err := s.GetUserPolicy(ctx, j.UserID)
	if err != nil {
		policy = defaultMediaCloudPolicy(0)
	}
	now := time.Now().UTC()
	meta := VideoStudioArchiveMetadata{
		UserID:           j.UserID,
		JobID:            j.ID,
		MediaObjectKey:   mediaKey,
		MediaContentType: ct,
		MediaSizeBytes:   videoSize,
		MediaSHA256:      NormalizeSHA256Hex(mediaSHA256),
		MediaProbe:       mediaProbe.Clone(),
		PosterObjectKey:  posterKey,
		ArchivedAt:       now,
		ExpiresAt:        now.Add(time.Duration(policy.RetentionDays) * 24 * time.Hour),
	}
	if j.Lane == VideoLaneDigitalHuman {
		meta.DigitalHumanReceipt = j.Receipt
	}
	saved, err := s.store.SaveVideoStudioArchive(ctx, meta)
	if err != nil {
		// On uncertain DB error, do NOT delete the uploaded object immediately:
		// the commit may have succeeded on the server before the transport error.
		slog.Warn("video studio archive metadata persist uncertain; retaining uploaded object", "job_id", j.ID, "media_key", mediaKey, "error", err)
		return nil, fmt.Errorf("persist video archive metadata: %w", err)
	}
	if !saved {
		// Only one-off uploads are disposable. An attempt key is shared by all
		// retries and the other writer may have committed exactly the same key.
		same := j.MediaObjectKey != "" && j.MediaObjectKey == mediaKey && j.MediaDeletedAt == nil
		protected := false
		if guard, ok := s.store.(interface {
			VideoStudioArchiveMatches(context.Context, VideoStudioArchiveMetadata) (bool, error)
			VideoArchiveKeyProtected(context.Context, VideoStudioArchiveMetadata) (bool, error)
		}); ok {
			same, err = guard.VideoStudioArchiveMatches(ctx, meta)
			if err != nil {
				return nil, err
			}
			if !same && len(uploadedKeys) > 0 {
				protected, err = guard.VideoArchiveKeyProtected(ctx, meta)
				if err != nil {
					return nil, err
				}
			}
		}
		if same {
			return &meta, nil
		}
		var winner *VideoStudioArchiveMetadata
		if j.Lane == VideoLaneDigitalHuman {
			winner, err = s.existingDigitalHumanArchive(ctx, j)
			if err != nil {
				return nil, err
			}
			if winner != nil && winner.MediaObjectKey == mediaKey {
				return winner, nil
			}
		}
		if len(uploadedKeys) > 0 && !protected {
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = s.objectStore.Delete(cleanCtx, uploadedKeys)
			cancel()
		}
		return winner, nil
	}
	// Only sweep user quota for already-completed jobs; pre-settlement staged
	// archives trigger quota sweep after settlement commits.
	if j.Status == "completed" {
		s.ScheduleUserQuotaSweep(j.UserID, j.ID)
	}
	return &meta, nil
}

func (s *MediaCloudService) OpenArchivedVideo(ctx context.Context, objectKey string) (io.ReadCloser, int64, string, error) {
	if !s.ArchiveEnabled() || strings.TrimSpace(objectKey) == "" {
		return nil, 0, "", ErrMediaCloudUnavailable
	}
	return s.objectStore.Open(ctx, objectKey)
}

type mediaCloudPresigner interface {
	PresignGet(ctx context.Context, key, filename string, expires time.Duration) (string, error)
}

// PresignArchivedVideo signs a short-lived domestic CDN (or private COS) GET URL
// so clients play and download archived videos directly without routing large MP4
// traffic back through the overseas AWS host.
func (s *MediaCloudService) PresignArchivedVideo(ctx context.Context, objectKey, filename string, ttl time.Duration) (string, error) {
	if !s.ArchiveEnabled() || strings.TrimSpace(objectKey) == "" || ttl < time.Second {
		return "", ErrMediaCloudUnavailable
	}
	hosts := configuredBrowserDirectHosts(s.cfg)
	if hosts.cos == "" {
		return "", ErrMediaCloudUnavailable
	}
	presigner, ok := s.objectStore.(mediaCloudPresigner)
	if !ok || presigner == nil {
		return "", ErrMediaCloudUnavailable
	}
	signed, err := presigner.PresignGet(ctx, objectKey, filename, ttl)
	if err != nil || !hosts.allows(signed) {
		return "", ErrMediaCloudUnavailable
	}
	return signed, nil
}

func (s *MediaCloudService) ReadArchivedPoster(ctx context.Context, objectKey string) ([]byte, error) {
	if !s.ArchiveEnabled() || strings.TrimSpace(objectKey) == "" {
		return nil, ErrMediaCloudUnavailable
	}
	reader, size, _, err := s.objectStore.Open(ctx, objectKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	if size > StudioPosterMaxBytes {
		return nil, ErrVideoStudioNotFound
	}
	body, err := io.ReadAll(io.LimitReader(reader, StudioPosterMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if !validStudioJPEG(body) {
		return nil, ErrVideoStudioNotFound
	}
	return body, nil
}

// ScheduleUserQuotaSweep runs an asynchronous, per-user deduplicated FIFO check after
// a new media asset is archived or settled so over-quota storage is reclaimed promptly.
func (s *MediaCloudService) ScheduleUserQuotaSweep(userID int64, protectID string) {
	if s == nil || s.store == nil || userID <= 0 || !runtimegate.SharedWorkAllowed() {
		return
	}
	s.mu.Lock()
	if s.sweepRunning[userID] {
		s.mu.Unlock()
		return
	}
	s.sweepRunning[userID] = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.sweepRunning, userID)
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		leaseCtx, release, acquired := s.leaderLock.try(ctx)
		if !acquired {
			return
		}
		defer release()
		if _, _, _, err := s.EnforceUserQuota(leaseCtx, userID, time.Now(), protectID); err != nil {
			slog.Warn("media cloud user quota sweep failed", "user_id", userID, "error", err)
		}
	}()
}

// EnforceUserQuota evicts the user's oldest media assets (videos + images) until total
// usage is within their membership tier quota. The newest asset (and protectID if given)
// is always kept so newly created work is never immediately evicted.
func (s *MediaCloudService) EnforceUserQuota(
	ctx context.Context,
	userID int64,
	now time.Time,
	protectID string,
) (videosEvicted int, imagesEvicted int, bytesFreed int64, err error) {
	if s == nil || s.store == nil || userID <= 0 {
		return 0, 0, 0, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	usage, err := s.GetUserUsage(ctx, userID)
	if err != nil {
		return 0, 0, 0, err
	}
	if usage.UsedBytes <= usage.QuotaBytes {
		return 0, 0, 0, nil
	}
	excess := usage.UsedBytes - usage.QuotaBytes
	assets, err := s.store.ListUserEvictableMediaAssets(ctx, userID, now, defaultMediaCloudImageProtectGrace, defaultMediaCloudEvictBatchSize)
	if err != nil {
		return 0, 0, 0, err
	}
	if len(assets) <= 1 {
		// Always retain at least the user's single newest asset.
		return 0, 0, 0, nil
	}
	// Assets are ordered oldest-first; keep the last (newest) asset protected.
	candidates := assets[:len(assets)-1]
	for _, asset := range candidates {
		if excess <= 0 {
			break
		}
		if protectID != "" && asset.ID == protectID {
			continue
		}
		switch asset.Kind {
		case "video":
			if delErr := s.deleteVideoArchiveAsset(ctx, asset, "quota_fifo", now); delErr != nil {
				slog.Warn("media cloud FIFO video eviction failed", "user_id", userID, "job_id", asset.ID, "error", delErr)
				continue
			}
			videosEvicted++
			bytesFreed += asset.SizeBytes
			excess -= asset.SizeBytes
		case "image":
			if s.imageCleaner == nil {
				continue
			}
			if delErr := s.imageCleaner.CleanupOutput(ctx, asset.ID, "quota_fifo"); delErr != nil {
				slog.Warn("media cloud FIFO image eviction failed", "user_id", userID, "batch_id", asset.ID, "error", delErr)
				continue
			}
			imagesEvicted++
			bytesFreed += asset.SizeBytes
			excess -= asset.SizeBytes
		}
	}
	return videosEvicted, imagesEvicted, bytesFreed, nil
}

func (s *MediaCloudService) deleteVideoArchiveAsset(ctx context.Context, asset MediaCloudAsset, reason string, now time.Time) error {
	keys := make([]string, 0, 2)
	if k := strings.TrimSpace(asset.MediaObjectKey); k != "" {
		keys = append(keys, k)
	}
	if k := strings.TrimSpace(asset.PosterObjectKey); k != "" {
		keys = append(keys, k)
	}
	if len(keys) > 0 && s.objectStore != nil {
		if err := s.objectStore.Delete(ctx, keys); err != nil {
			return fmt.Errorf("delete COS video objects: %w", err)
		}
	}
	return s.store.MarkVideoArchiveDeleted(ctx, asset.UserID, asset.ID, reason, now)
}

func (s *MediaCloudService) RunCleanupOnce(ctx context.Context, now time.Time) (MediaCloudCleanupResult, error) {
	if s == nil || s.store == nil {
		return MediaCloudCleanupResult{}, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	leaseCtx, release, acquired := s.leaderLock.try(ctx)
	if !acquired {
		return MediaCloudCleanupResult{}, nil
	}
	defer release()
	ctx = leaseCtx

	var result MediaCloudCleanupResult
	expired, err := s.store.ListExpiredVideoArchives(ctx, now, defaultMediaCloudCleanupBatchSize)
	if err != nil {
		return result, err
	}
	for _, asset := range expired {
		if delErr := s.deleteVideoArchiveAsset(ctx, asset, "expired", now); delErr != nil {
			slog.Warn("media cloud expired video cleanup failed", "user_id", asset.UserID, "job_id", asset.ID, "error", delErr)
			continue
		}
		result.ExpiredVideosCleaned++
		result.BytesFreed += asset.SizeBytes
	}

	overQuotaUsers, err := s.store.ListOverQuotaUserIDs(ctx, now, defaultMediaCloudOverQuotaUsers)
	if err != nil {
		return result, err
	}
	for _, uid := range overQuotaUsers {
		result.UsersChecked++
		vEvicted, iEvicted, freed, enfErr := s.EnforceUserQuota(ctx, uid, now, "")
		if enfErr != nil {
			slog.Warn("media cloud periodic quota enforcement failed", "user_id", uid, "error", enfErr)
			continue
		}
		result.QuotaVideosEvicted += vEvicted
		result.QuotaImagesEvicted += iEvicted
		result.BytesFreed += freed
	}
	return result, nil
}

func (s *MediaCloudService) Start() {
	if s == nil || s.store == nil {
		return
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(defaultMediaCloudCleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !runtimegate.SharedWorkAllowed() {
					continue
				}
				runCtx, runCancel := context.WithTimeout(ctx, 2*time.Minute)
				res, err := s.RunCleanupOnce(runCtx, time.Now())
				runCancel()
				if err != nil {
					slog.Warn("media cloud periodic cleanup failed", "error", err)
				} else if res.ExpiredVideosCleaned > 0 || res.QuotaVideosEvicted > 0 || res.QuotaImagesEvicted > 0 {
					slog.Info("media cloud periodic cleanup completed",
						"expired_videos", res.ExpiredVideosCleaned,
						"quota_videos", res.QuotaVideosEvicted,
						"quota_images", res.QuotaImagesEvicted,
						"bytes_freed", res.BytesFreed)
				}
			}
		}
	}()
}

func (s *MediaCloudService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	done := s.done
	s.cancel = nil
	s.done = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// The ledger and archive commit separately. Reuse only verified bytes belonging
// to this exact Studio receipt, even if the upstream URL has since expired.
func (s *MediaCloudService) existingDigitalHumanArchive(ctx context.Context, j VideoStudioJob) (*VideoStudioArchiveMetadata, error) {
	lookup, ok := s.store.(interface {
		ExistingDigitalHumanArchive(context.Context, VideoStudioJob) (*VideoStudioArchiveMetadata, error)
	})
	if !ok {
		return nil, nil
	}
	m, err := lookup.ExistingDigitalHumanArchive(ctx, j)
	if err != nil || m == nil {
		return nil, err
	}
	prefix := path.Join(s.cosPrefix(), fmt.Sprintf("u%d/%s", j.UserID, j.ID)) + "/"
	if m.UserID != j.UserID || m.JobID != j.ID || j.Receipt == "" || m.DigitalHumanReceipt != j.Receipt || !strings.HasPrefix(m.MediaObjectKey, prefix) || path.Clean(m.MediaObjectKey) != m.MediaObjectKey || m.MediaSizeBytes <= 0 || m.MediaSizeBytes > CCVideoArchiveMaxBytes || !m.ExpiresAt.After(time.Now()) {
		return nil, ErrMediaCloudUnavailable
	}
	rc, n, _, err := s.OpenArchivedVideo(ctx, m.MediaObjectKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	h := sha256.New()
	var sink io.Writer = h
	var film *os.File
	if j.ActualDurationMS > 0 {
		film, err = os.CreateTemp("", "dh-winner-*.mp4")
		if err != nil {
			return nil, err
		}
		defer func() {
			_ = film.Close()
			_ = os.Remove(film.Name())
		}()
		sink = io.MultiWriter(h, film)
	}
	written, err := io.Copy(sink, io.LimitReader(rc, m.MediaSizeBytes+1))
	if err != nil || n != m.MediaSizeBytes || written != n || hex.EncodeToString(h.Sum(nil)) != m.MediaSHA256 {
		return nil, ErrMediaCloudUnavailable
	}
	if film != nil {
		if err := verifyDHFilm(ctx, film.Name(), j.Size, float64(j.ActualDurationMS)/1000); err != nil {
			return nil, err
		}
	}
	return m, nil
}
