package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

// This is a short-lived media cache, independent of the durable receipt and billing stores.
type VideoStudioPosterCache interface {
	ClaimStudioPoster(context.Context, string, string, time.Duration) (bool, error)
	SaveStudioPoster(context.Context, string, string, []byte, time.Duration) error
	StudioPosterSizes(context.Context, []string) ([]int64, error)
	StudioPosterBytes(context.Context, string) ([]byte, error)
}

// videoStudioPosterLeaseReleaser is an optional extension implemented by Redis
// poster caches so failed COS archive attempts release their dedup lease
// immediately instead of blocking background retries for the full lease TTL.
type videoStudioPosterLeaseReleaser interface {
	ReleaseStudioPoster(context.Context, string, string) error
}

const (
	studioPosterLifetime = 24 * time.Hour
	StudioPosterMaxBytes = 128 << 10
)

var studioPosterSlots = make(chan struct{}, 4)
var studioArchiveInFlight sync.Map // studio job IDs queued or running in this process

// A poll returns only the verified download inputs. Returning unwinds the
// account slot and receipt response before the queue can start a download.
type studioArchiveTask struct {
	job    VideoStudioJob
	source StudioPosterSource
}

func studioArchiveFor(j *DurableVideoJob, src *StudioPosterSource) *studioArchiveTask {
	if j.APIKeyID != VideoStudioWalletSlot || j.StudioRequestID == "" || src == nil || src.open == nil || src.receipt != j.PublicID {
		return nil
	}
	return &studioArchiveTask{job: VideoStudioJob{
		ID: j.StudioRequestID, UserID: j.UserID, GroupID: j.GroupID, KeyID: j.APIKeyID,
		Model: j.Model, Receipt: j.PublicID, CreatedAt: j.CreatedAt, Status: "completed",
	}, source: *src}
}

func studioArchiveAccount(a *Account) *Account {
	snapshot := *a
	snapshot.Credentials = maps.Clone(a.Credentials)
	switch mapping := a.Credentials["model_mapping"].(type) {
	case map[string]any:
		snapshot.Credentials["model_mapping"] = maps.Clone(mapping)
	case map[string]string:
		snapshot.Credentials["model_mapping"] = maps.Clone(mapping)
	}
	if a.Proxy != nil {
		proxy := *a.Proxy
		snapshot.Proxy = &proxy
	}
	return &snapshot
}

// One queue per gateway lifecycle, shared by all three providers. The Redis
// lease is still claimed only when a worker actually begins capture.
type studioArchiveQueue struct {
	mu      sync.Mutex
	stopped bool
	jobs    chan *studioArchiveTask
	cancel  context.CancelFunc
	workers sync.WaitGroup
	done    chan struct{}
}

func (s *OpenAIGatewayService) newStudioArchiveQueue(workers, capacity int) *studioArchiveQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &studioArchiveQueue{jobs: make(chan *studioArchiveTask, capacity), cancel: cancel, done: make(chan struct{})}
	for range workers {
		q.workers.Go(func() {
			for task := range q.jobs {
				if ctx.Err() == nil {
					s.captureVideoStudioMedia(ctx, &task.job, &task.source, s.studioMediaWriter(), ctx)
				}
				studioArchiveInFlight.Delete(task.job.ID)
			}
		})
	}
	go func() {
		q.workers.Wait()
		close(q.done)
	}()
	return q
}

func (q *studioArchiveQueue) afterPoll(poll func(context.Context) *studioArchiveTask) func(context.Context) {
	return func(ctx context.Context) {
		if task := poll(ctx); task != nil {
			q.submit(task)
		}
	}
}

func (q *studioArchiveQueue) submit(task *studioArchiveTask) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	id := task.job.ID
	if q.stopped {
		return false
	}
	if _, duplicate := studioArchiveInFlight.LoadOrStore(id, struct{}{}); duplicate {
		return false
	}
	select {
	case q.jobs <- task:
		return true
	default:
		studioArchiveInFlight.Delete(id)
		slog.Warn("video studio archive queue full", "job_id", id, "capacity", cap(q.jobs))
		return false
	}
}

func (q *studioArchiveQueue) stop() {
	q.mu.Lock()
	if !q.stopped {
		q.stopped = true
		q.cancel()
		close(q.jobs)
	}
	q.mu.Unlock()
	select {
	case <-q.done:
	case <-time.After(10 * time.Second):
		slog.Warn("video studio archive shutdown timed out")
	}
}

func (s *OpenAIGatewayService) SetMediaCloud(mc *MediaCloudService) {
	if s == nil {
		return
	}
	s.mediaCloud = mc
}

func (s *OpenAIGatewayService) MediaCloudArchiveEnabled() bool {
	return s != nil && s.mediaCloud != nil && s.mediaCloud.ArchiveEnabled()
}

func (s *OpenAIGatewayService) OpenArchivedVideoStudioContent(ctx context.Context, j VideoStudioJob) (io.ReadCloser, int64, string, error) {
	if j.Status != "completed" || !s.MediaCloudArchiveEnabled() || j.MediaObjectKey == "" || j.MediaDeletedAt != nil {
		return nil, 0, "", ErrMediaCloudUnavailable
	}
	return s.mediaCloud.OpenArchivedVideo(ctx, j.MediaObjectKey)
}

const videoStudioDirectMaxTTL = 15 * time.Minute

type VideoStudioContentURLResult struct {
	Direct      bool   `json:"direct"`
	URL         string `json:"url,omitempty"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Filename    string `json:"filename,omitempty"`
}

func (s *OpenAIGatewayService) PresignArchivedVideoStudioContent(
	ctx context.Context,
	j VideoStudioJob,
	credentialExpiresAt *time.Time,
) (*VideoStudioContentURLResult, error) {
	if j.Status != "completed" || !s.MediaCloudArchiveEnabled() || j.MediaObjectKey == "" || j.MediaDeletedAt != nil {
		return &VideoStudioContentURLResult{Direct: false}, nil
	}
	now := time.Now()
	expiresAt := now.Add(videoStudioDirectMaxTTL)
	if j.MediaExpiresAt != nil && j.MediaExpiresAt.Before(expiresAt) {
		expiresAt = *j.MediaExpiresAt
	}
	if credentialExpiresAt != nil && credentialExpiresAt.Before(expiresAt) {
		expiresAt = *credentialExpiresAt
	}
	ttl := expiresAt.Sub(now)
	if ttl < time.Second {
		return &VideoStudioContentURLResult{Direct: false}, nil
	}
	contentType := strings.TrimSpace(j.MediaContentType)
	if contentType == "" {
		contentType = "video/mp4"
	}
	filename := "video-" + j.ID + videoExtensionForContentType(contentType)
	signed, err := s.mediaCloud.PresignArchivedVideo(ctx, j.MediaObjectKey, filename, ttl)
	if err != nil {
		return &VideoStudioContentURLResult{Direct: false}, nil
	}
	return &VideoStudioContentURLResult{
		Direct:      true,
		URL:         signed,
		ExpiresAt:   expiresAt.Unix(),
		ContentType: contentType,
		Filename:    filename,
	}, nil
}

func (j VideoStudioJob) posterTTL(now time.Time) time.Duration {
	if j.Status != "completed" || j.Receipt == "" || j.CreatedAt.IsZero() || j.UserID <= 0 || j.GroupID <= 0 || j.KeyID < 0 {
		return 0
	}
	lifetime := studioPosterLifetime
	if IsWorkBuddyVideoTaskID(j.Receipt) {
		lifetime = workBuddyVideoReceiptWindow
	}
	start := j.CreatedAt
	if j.IsCCLane() && j.MediaArchivedAt != nil {
		start = *j.MediaArchivedAt
	}
	ttl := start.Add(lifetime).Sub(now)
	if ttl <= 0 {
		return 0
	}
	return min(lifetime, ttl)
}

func (j VideoStudioJob) posterKey() string {
	return fmt.Sprintf("%d:%d:%d:%s:%s", j.UserID, j.GroupID, j.KeyID, j.ID, j.Receipt)
}

type studioPosterSourceKey struct{}

// Populated only inside a session operation by the adapter that verified the completed receipt.
// Never persist a URL, copy a key into the decoder, or perform another status observation.
type StudioPosterSource struct {
	receipt string
	open    func(context.Context) (*http.Response, error)
}

func WatchStudioPosterSource(ctx context.Context) (context.Context, *StudioPosterSource) {
	p := &StudioPosterSource{}
	return context.WithValue(ctx, studioPosterSourceKey{}, p), p
}

func (s *OpenAIGatewayService) bindMuseStudioPoster(ctx context.Context, id string, a *Account, base, proxy, filename string) {
	p, _ := ctx.Value(studioPosterSourceKey{}).(*StudioPosterSource)
	if p == nil || !museVideoFilename.MatchString(filename) {
		return
	}
	p.receipt = id
	p.open = func(ctx context.Context) (*http.Response, error) {
		return s.doMuseRequest(WithHTTPUpstreamRedirectsDisabled(ctx), a, http.MethodGet, base+"/media/"+filename, proxy, "", "", nil)
	}
}

func (s *OpenAIGatewayService) BindGoodPutStudioPoster(ctx context.Context, a *Account, t GoodPutVideoTask) {
	p, _ := ctx.Value(studioPosterSourceKey{}).(*StudioPosterSource)
	if p == nil || !t.Completed() || !goodPutNativeVideoID.MatchString(t.nativeID) {
		return
	}
	p.receipt = t.ID()
	p.open = func(ctx context.Context) (*http.Response, error) {
		return s.doGoodPutVideoRequest(ctx, a, http.MethodGet, goodPutVideoOrigin+"/v1/videos/"+t.nativeID+"/content", nil)
	}
}

// Optional work follows the durable state/settlement transition, never playback or a history read.
// There is no waiting queue. Failure to get a frame must not change the receipt or hide the video.
func (s *OpenAIGatewayService) CaptureVideoStudioPoster(ctx context.Context, j VideoStudioJob, src *StudioPosterSource, writer VideoStudioDurationWriter) int64 {
	return s.CaptureVideoStudioMedia(ctx, &j, src, writer)
}

// CaptureVideoStudioMedia extracts the first-frame poster, probes duration, and—when private COS
// media archiving is enabled—persists the completed video and poster to COS so playback outlives
// the short upstream download window. Updates *j in place when archive metadata or duration is recorded.
func (s *OpenAIGatewayService) CaptureVideoStudioMedia(ctx context.Context, j *VideoStudioJob, src *StudioPosterSource, writer VideoStudioDurationWriter) int64 {
	// Synchronous callers retain the original detached upload budget. Workers
	// use their shutdown context for both transfer stages.
	return s.captureVideoStudioMedia(ctx, j, src, writer, nil)
}

func (s *OpenAIGatewayService) captureVideoStudioMedia(ctx context.Context, j *VideoStudioJob, src *StudioPosterSource, writer VideoStudioDurationWriter, archiveRoot context.Context) int64 {
	if !runtimegate.SharedWorkAllowed() || j == nil || src == nil || src.open == nil || src.receipt != j.Receipt {
		return 0
	}
	wantArchive := s.MediaCloudArchiveEnabled() && j.KeyID == VideoStudioWalletSlot && j.MediaObjectKey == "" && j.MediaDeletedAt == nil && j.Status == "completed"
	ttl := j.posterTTL(time.Now())
	if ttl <= 0 && !wantArchive {
		return 0
	}
	cache, hasCache := s.cache.(VideoStudioPosterCache)
	if !hasCache && !wantArchive {
		return 0
	}
	if wantArchive {
		waitTimer := time.NewTimer(time.Second)
		select {
		case studioPosterSlots <- struct{}{}:
			waitTimer.Stop()
			defer func() { <-studioPosterSlots }()
		case <-waitTimer.C:
			return 0
		case <-ctx.Done():
			waitTimer.Stop()
			return 0
		}
	} else {
		select {
		case studioPosterSlots <- struct{}{}:
			defer func() { <-studioPosterSlots }()
		default:
			return 0
		}
	}
	timeout := 6 * time.Second
	if wantArchive {
		timeout = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var key, lease, archiveClaimKey string
	if hasCache && ttl > 0 {
		key, lease = j.posterKey(), uuid.NewString()
		claimKey := key
		claimTTL := min(2*time.Minute, ttl)
		if wantArchive {
			// Keep COS archive dedup separate from the 24h poster cache key so a
			// cached poster never permanently blocks COS archive retries after a
			// transient upload failure.
			claimKey = key + ":archive"
			claimTTL = min(6*time.Minute, ttl)
		}
		got, err := cache.ClaimStudioPoster(ctx, claimKey, lease, claimTTL)
		if err != nil {
			slog.Warn("video studio poster cache unavailable", "job_id", j.ID)
			if !wantArchive {
				return 0
			}
			hasCache = false
		} else if !got {
			return 0
		} else if wantArchive {
			archiveClaimKey = claimKey
		}
	}
	if archiveClaimKey != "" {
		if releaser, ok := cache.(videoStudioPosterLeaseReleaser); ok {
			defer func() {
				if j.MediaObjectKey != "" || j.MediaDeletedAt != nil {
					return
				}
				relCtx, relCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer relCancel()
				if err := releaser.ReleaseStudioPoster(relCtx, archiveClaimKey, lease); err != nil {
					slog.Warn("video studio archive lease release failed", "job_id", j.ID, "error", err)
				}
			}()
		}
	}

	var (
		onArchive  func(*os.File, int64, string, []byte, *MediaStreamProbe)
		archiveWon bool
	)
	if wantArchive {
		jobSnapshot := *j
		jobSnapshot.MediaProbe = nil
		onArchive = func(file *os.File, size int64, contentType string, posterJPEG []byte, probe *MediaStreamProbe) {
			root := archiveRoot
			if root == nil {
				root = context.WithoutCancel(ctx)
			}
			archiveCtx, archiveCancel := context.WithTimeout(root, 240*time.Second)
			defer archiveCancel()
			snap := jobSnapshot
			snap.MediaProbe = nil
			var candidateProbe *MediaStreamProbe
			if probe != nil && probe.Measured {
				candidateProbe = probe.Clone()
			}
			meta, archiveErr := s.mediaCloud.ArchiveVideoWithProbe(archiveCtx, snap, file, size, contentType, posterJPEG, candidateProbe)
			if archiveErr != nil {
				slog.Warn("video studio COS archive failed", "job_id", jobSnapshot.ID, "error", archiveErr)
				return
			}
			if meta == nil {
				// Another worker won the archive CAS with its own object key; do not
				// attach this attempt's probe or duration to the winner's row.
				return
			}
			archiveWon = true
			j.MediaObjectKey = meta.MediaObjectKey
			j.MediaContentType = meta.MediaContentType
			j.MediaSizeBytes = meta.MediaSizeBytes
			j.MediaSHA256 = meta.MediaSHA256
			// Always overwrite in-memory probe & duration with the winning archive's
			// measured values (clearing any stale pre-archive metadata when unprobed).
			j.MediaProbe = meta.MediaProbe.Clone()
			j.ActualDurationMS = meta.MediaProbe.EffectiveDurationMS()
			j.PosterObjectKey = meta.PosterObjectKey
			archivedAt := meta.ArchivedAt
			expiresAt := meta.ExpiresAt
			j.MediaArchivedAt = &archivedAt
			j.MediaExpiresAt = &expiresAt
		}
	}

	preview, err := decodeStudioVideoMedia(ctx, src.open, onArchive)
	if err != nil {
		slog.Info("video studio frame unavailable", "job_id", j.ID, "model", j.Model, "error", sanitizeCCDiagnostic(err.Error()))
		return 0
	}
	// When archiving was requested but did not win (CAS lost, upload failure, uncertain DB
	// error, or incomplete download before onArchive fired), never backfill metadata or
	// return candidate duration from these unarchived bytes.
	if wantArchive && !archiveWon {
		return 0
	}
	if hasCache {
		if saveTTL := j.posterTTL(time.Now()); saveTTL > 0 {
			saveLease := lease
			if wantArchive {
				saveLease = uuid.NewString()
				got, claimErr := cache.ClaimStudioPoster(ctx, key, saveLease, min(2*time.Minute, saveTTL))
				if claimErr != nil || !got {
					saveLease = ""
				}
			}
			if saveLease != "" {
				if err := cache.SaveStudioPoster(ctx, key, saveLease, preview.jpeg, saveTTL); err != nil {
					slog.Warn("video studio poster write unavailable", "job_id", j.ID)
				}
			}
		}
	}
	// If the job was already archived by another worker (!wantArchive && MediaObjectKey != ""),
	// src.open read unverified upstream bytes rather than the archived object; never backfill
	// duration or media_probe onto the already-archived row.
	if !wantArchive && j.MediaObjectKey != "" {
		return 0
	}
	if preview.durationMS > 0 {
		j.ActualDurationMS = preview.durationMS
	}
	if preview.probe != nil && preview.probe.Measured {
		j.MediaProbe = preview.probe.Clone()
	}
	if writer != nil && (preview.durationMS > 0 || (preview.probe != nil && preview.probe.Measured)) {
		if err := recordVideoStudioMediaMetadata(ctx, writer, *j, preview.durationMS, preview.probe); err != nil {
			slog.Warn("video studio media metadata write unavailable", "job_id", j.ID)
		}
	}
	return preview.durationMS
}

// Archive the already verified file first. No decoder shares the transfer budget.
func (s *OpenAIGatewayService) archiveCCStudioFile(ctx context.Context, j *VideoStudioJob, file *ccVideoFile) error {
	if !runtimegate.SharedWorkAllowed() || !s.MediaCloudArchiveEnabled() {
		return ErrMediaCloudUnavailable
	}
	snap := *j
	snap.MediaProbe = nil
	meta, err := s.mediaCloud.ArchiveVideoWithProbe(ctx, snap, file.File, file.size, file.contentType, nil, nil)
	if err != nil {
		return err
	}
	if meta == nil {
		return ErrMediaCloudUnavailable
	}
	j.MediaObjectKey = meta.MediaObjectKey
	j.MediaContentType = meta.MediaContentType
	j.MediaSizeBytes = meta.MediaSizeBytes
	j.MediaSHA256 = meta.MediaSHA256
	j.MediaProbe = meta.MediaProbe.Clone()
	j.ActualDurationMS = meta.MediaProbe.EffectiveDurationMS()
	j.MediaArchivedAt = &meta.ArchivedAt
	j.MediaExpiresAt = &meta.ExpiresAt
	return nil
}

// Called only after committing the receipt and attempting settlement. The same
// anonymous file is still open, so no extra upstream fetch is necessary.
func (s *OpenAIGatewayService) previewCCStudioFile(ctx context.Context, j VideoStudioJob, file *ccVideoFile) {
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	format := "mov"
	if file.contentType == "video/webm" {
		format = "matroska"
	}
	binary, lookupErr := exec.LookPath("ffmpeg")
	frame, err := encodeStudioFrame(ctx, file.File, format, binary, lookupErr)
	if err == nil {
		if cache, ok := s.cache.(VideoStudioPosterCache); ok {
			if ttl := j.posterTTL(time.Now()); ttl > 0 {
				key, lease := j.posterKey(), uuid.NewString()
				if claimed, _ := cache.ClaimStudioPoster(ctx, key, lease, min(ttl, 2*time.Minute)); claimed {
					_ = cache.SaveStudioPoster(ctx, key, lease, frame, ttl)
				}
			}
		}
	}
	probe := probeStudioVideoMedia(ctx, file.File, format)
	ms := probe.EffectiveDurationMS()
	if ms == 0 {
		ms = studioFileDurationMS(ctx, file.File, format)
	}
	if ms > 0 || (probe != nil && probe.Measured) {
		if writer := s.studioMediaWriter(); writer != nil {
			_ = recordVideoStudioMediaMetadata(ctx, writer, j, ms, probe)
		}
	}
}

func recordVideoStudioMediaMetadata(ctx context.Context, writer VideoStudioDurationWriter, j VideoStudioJob, durationMS int64, probe *MediaStreamProbe) error {
	if writer == nil {
		return nil
	}
	if metaWriter, ok := writer.(VideoStudioMediaMetadataWriter); ok {
		return metaWriter.RecordVideoStudioMediaMetadata(ctx, j, durationMS, probe)
	}
	if durationMS > 0 {
		return writer.RecordVideoStudioDuration(ctx, j, durationMS)
	}
	return nil
}

var ccPreviewSlots = make(chan struct{}, 2)

func (s *OpenAIGatewayService) previewCCStudioObject(j VideoStudioJob) {
	select {
	case ccPreviewSlots <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-ccPreviewSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if !runtimegate.SharedWorkAllowed() {
			return
		}
		file, err := downloadCCVideo(ctx, func(ctx context.Context) (*http.Response, error) {
			body, size, _, err := s.mediaCloud.OpenArchivedVideo(ctx, j.MediaObjectKey)
			if err != nil {
				return nil, err
			}
			if size != j.MediaSizeBytes {
				_ = body.Close()
				return nil, errors.New("archive size mismatch")
			}
			return &http.Response{Body: body, ContentLength: size, StatusCode: http.StatusOK}, nil
		}, 15*time.Second)
		if err != nil {
			return
		}
		defer func() { _ = file.Close() }()
		s.previewCCStudioFile(ctx, j, file)
	}()
}

func (s *OpenAIGatewayService) studioMediaWriter() VideoStudioDurationWriter {
	repo := s.usageBillingRepo
	if c, ok := repo.(*UsageBillingLaneCombiner); ok && c != nil {
		repo = c.repo
	}
	w, _ := repo.(VideoStudioDurationWriter)
	return w
}

// The collection reads byte lengths in one cache round trip, never the images or upstream tasks.
func (s *OpenAIGatewayService) MarkVideoStudioPosters(ctx context.Context, jobs []VideoStudioJob) {
	now := time.Now()
	archiveEnabled := s.MediaCloudArchiveEnabled()
	var keys []string
	var ix []int
	for i, j := range jobs {
		jobs[i].HasPoster = false
		jobs[i].PosterExpiresAt = nil
		if archiveEnabled && j.Status == "completed" && j.MediaDeletedAt == nil && j.PosterObjectKey != "" &&
			(j.MediaExpiresAt == nil || now.Before(*j.MediaExpiresAt)) {
			jobs[i].HasPoster = true
			if j.MediaExpiresAt != nil {
				expiry := *j.MediaExpiresAt
				jobs[i].PosterExpiresAt = &expiry
			}
			continue
		}
		if j.posterTTL(now) > 0 {
			keys = append(keys, j.posterKey())
			ix = append(ix, i)
		}
	}
	if len(keys) == 0 {
		return
	}
	cache, ok := s.cache.(VideoStudioPosterCache)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	sizes, err := cache.StudioPosterSizes(ctx, keys)
	if err != nil || len(sizes) != len(ix) {
		return
	}
	for i, n := range sizes {
		if n > 64 && n <= StudioPosterMaxBytes {
			j := &jobs[ix[i]]
			expiry := now.Add(j.posterTTL(now))
			j.HasPoster = true
			j.PosterExpiresAt = &expiry
		}
	}
}

// A cached frame must not outlive the authorization required to open its original video.
func (s *OpenAIGatewayService) ReadVideoStudioPoster(ctx context.Context, j VideoStudioJob, k *APIKey) ([]byte, error) {
	if k == nil || k.GroupID == nil || j.UserID != k.UserID || j.KeyID != k.ID || j.GroupID != *k.GroupID {
		return nil, ErrVideoStudioNotFound
	}
	if j.PosterObjectKey != "" && j.MediaDeletedAt == nil && j.Status == "completed" && s.MediaCloudArchiveEnabled() {
		now := time.Now()
		if j.MediaExpiresAt != nil && !now.Before(*j.MediaExpiresAt) {
			return nil, ErrVideoStudioNotFound
		}
		cache, hasCache := s.cache.(VideoStudioPosterCache)
		if hasCache {
			if cached, err := cache.StudioPosterBytes(ctx, j.posterKey()); err == nil && validStudioJPEG(cached) {
				return cached, nil
			}
		}
		body, err := s.mediaCloud.ReadArchivedPoster(ctx, j.PosterObjectKey)
		if err != nil {
			if errors.Is(err, ErrStudioThumbnailObjectMissing) || errors.Is(err, ErrVideoStudioNotFound) {
				return nil, ErrVideoStudioNotFound
			}
			return nil, err
		}
		if hasCache {
			fillTTL := studioPosterLifetime
			if j.MediaExpiresAt != nil {
				if rem := j.MediaExpiresAt.Sub(now); rem > 0 && rem < fillTTL {
					fillTTL = rem
				}
			}
			key, lease := j.posterKey(), uuid.NewString()
			if got, claimErr := cache.ClaimStudioPoster(ctx, key, lease, min(2*time.Minute, fillTTL)); claimErr == nil && got {
				_ = cache.SaveStudioPoster(ctx, key, lease, body, fillTTL)
			}
		}
		return body, nil
	}
	if j.posterTTL(time.Now()) <= 0 {
		return nil, ErrVideoStudioNotFound
	}
	cache, ok := s.cache.(VideoStudioPosterCache)
	if !ok {
		return nil, ErrVideoStudioNotFound
	}
	if j.IsCCLane() {
		job, err := s.FindCCVideoJob(ctx, k, j.Receipt)
		if err != nil {
			return nil, err
		}
		if job == nil || job.State != "completed" || job.Model != j.Model || job.PublicID != j.Receipt || job.StudioRequestID != j.ID || j.MediaDeletedAt != nil {
			return nil, ErrVideoStudioNotFound
		}
		b, err := cache.StudioPosterBytes(ctx, j.posterKey())
		if err != nil || !validStudioJPEG(b) {
			return nil, ErrVideoStudioNotFound
		}
		return b, nil
	}
	var accountID int64
	var err error
	cap := OpenAIEndpointCapabilityMuseVideo
	if IsWorkBuddyVideoTaskID(j.Receipt) {
		// Standard H3 has two receipt types. A cached frame follows the account
		// and relay of the original delivery, not today's dispatch preference.
		cap = OpenAIEndpointCapabilityWorkBuddyVideo
		job, err := s.FindWorkBuddyVideoJob(ctx, k, j.Receipt)
		if err != nil {
			return nil, err
		}
		if job == nil || j.KeyID != VideoStudioWalletSlot || job.StudioRequestID != j.ID ||
			job.PublicID != j.Receipt || job.UserID != j.UserID || job.APIKeyID != j.KeyID || job.GroupID != j.GroupID || job.Model != j.Model ||
			job.AccountID <= 0 || !workBuddyNativeVideoID.MatchString(job.NativeID) || job.RelayOrigin != s.workBuddyVideoOrigin() ||
			(job.State != "completed" && (job.State != "review" || job.ReviewReason != GoodPutReviewUsageUnverified)) {
			return nil, ErrVideoStudioNotFound
		}
		accountID = job.AccountID
	} else if IsGoodPutVideoModel(j.Model) {
		cap = OpenAIEndpointCapabilityGoodPutVideo
		if !IsGoodPutVideoTaskID(j.Receipt) {
			return nil, ErrVideoStudioNotFound
		}
		job, findErr := s.FindGoodPutVideoJob(ctx, k, j.Receipt)
		if findErr != nil {
			return nil, findErr
		}
		if job != nil {
			if job.AccountID <= 0 || job.PublicID != j.Receipt || job.UserID != j.UserID || job.APIKeyID != j.KeyID || job.GroupID != j.GroupID || job.Model != j.Model || job.State == "failed" {
				return nil, ErrVideoStudioNotFound
			}
			accountID = job.AccountID
		} else if IsGoodPutWanVideoModel(j.Model) {
			return nil, ErrVideoStudioNotFound
		} else {
			pending, loadErr := s.LoadGrokVideoPendingBilling(ctx, j.Receipt, k.UserID, k.ID)
			if loadErr != nil || pending == nil || pending.Model != j.Model {
				return nil, ErrVideoStudioNotFound
			}
		}
	} else if j.Model != MuseVideoModel || !IsMuseVideoTaskID(j.Receipt) {
		return nil, ErrVideoStudioNotFound
	} else if j.KeyID == VideoStudioWalletSlot {
		job, err := s.FindMuseStudioJob(ctx, k, j.Receipt)
		if err != nil {
			return nil, err
		}
		if job == nil || job.State == "failed" || job.AccountID <= 0 {
			return nil, ErrVideoStudioNotFound
		}
		accountID = job.AccountID
	}
	if accountID == 0 {
		accountID, err = s.ResolveGrokMediaVideoRequestAccount(ctx, k.GroupID, j.Receipt, j.UserID, j.KeyID)
		if err != nil || accountID <= 0 {
			return nil, ErrVideoStudioNotFound
		}
	}
	hash := StudioBoundVideoHash(j.Receipt, k)
	selection, _, err := s.SelectMediaVideoRequestAccount(ctx, k.GroupID, hash, accountID, j.Model, PlatformOpenAI, cap)
	if selection != nil && selection.ReleaseFunc != nil {
		defer selection.ReleaseFunc()
	}
	if err != nil || selection == nil || selection.Account == nil || selection.Account.ID != accountID {
		return nil, ErrVideoStudioNotFound
	}
	if cap == OpenAIEndpointCapabilityWorkBuddyVideo {
		if !s.WorkBuddyVideoAccountMatches(selection.Account, j.Model) {
			return nil, ErrVideoStudioNotFound
		}
	} else if selection.Account.GetModelMapping()[j.Model] != j.Model {
		return nil, ErrVideoStudioNotFound
	}
	body, err := cache.StudioPosterBytes(ctx, j.posterKey())
	if err != nil {
		return nil, fmt.Errorf("read cached studio poster: %w", err)
	}
	if !validStudioJPEG(body) {
		return nil, ErrVideoStudioNotFound
	}
	return body, nil
}

var errStudioFrameUnavailable = errors.New("no usable video frame")
