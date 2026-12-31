package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	galleryPublishPollInterval = 3 * time.Second
	galleryPublishLeaseTTL     = 5 * time.Minute
	galleryPublishDefaultMax   = 5
)

var galleryPublishRetryBackoffs = []time.Duration{
	15 * time.Second,
	45 * time.Second,
	2 * time.Minute,
	5 * time.Minute,
}

func (s *GalleryService) notifyPublishWorker() {
	if s == nil || s.wakeCh == nil {
		return
	}
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// StartPublishWorker launches the background asynchronous publish scheduler.
// Safe to call repeatedly; starts at most one scheduler per service instance.
func (s *GalleryService) StartPublishWorker() {
	if !s.Enabled() || s.repo == nil {
		return
	}
	s.workerMu.Lock()
	defer s.workerMu.Unlock()
	if s.workerStop != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.workerStop = cancel
	s.workerDone = done
	go func() {
		defer close(done)
		s.runPublishWorker(ctx)
	}()
}

// StopPublishWorker cancels the scheduler and waits for in-flight publish jobs
// to finish or ctx to expire.
func (s *GalleryService) StopPublishWorker(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.workerMu.Lock()
	cancel := s.workerStop
	done := s.workerDone
	s.workerStop = nil
	s.workerDone = nil
	s.workerMu.Unlock()
	if cancel == nil || done == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *GalleryService) runPublishWorker(ctx context.Context) {
	ticker := time.NewTicker(galleryPublishPollInterval)
	defer ticker.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()

	dispatch := func() {
		for ctx.Err() == nil {
			// Acquire a render concurrency slot BEFORE claiming a DB lease so we
			// never hoard leases beyond local processing capacity.
			select {
			case s.slots <- struct{}{}:
			default:
				return
			}
			claimCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			job, err := s.repo.ClaimNextProcessing(claimCtx, galleryPublishLeaseTTL)
			cancel()
			if err != nil {
				<-s.slots
				if ctx.Err() == nil {
					slog.Warn("gallery.publish_worker_claim_failed", "error", err)
				}
				return
			}
			if job == nil {
				<-s.slots
				return
			}
			wg.Add(1)
			go func(claimed GalleryPublishJob) {
				defer wg.Done()
				defer func() { <-s.slots }()
				s.processClaimedPublishSafe(ctx, claimed)
			}(*job)
		}
	}

	dispatch()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wakeCh:
			dispatch()
		case <-ticker.C:
			dispatch()
		}
	}
}

// ProcessNextPublish synchronously claims and processes a single due publish job.
// Returns (true, nil) when a job was claimed and processed, or (false, nil) when
// the queue is currently empty. Primarily useful for deterministic tests and CLI tooling.
func (s *GalleryService) ProcessNextPublish(ctx context.Context) (bool, error) {
	if !s.Enabled() || s.repo == nil {
		return false, ErrGalleryNotFound
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	job, err := s.repo.ClaimNextProcessing(ctx, galleryPublishLeaseTTL)
	if err != nil || job == nil {
		return false, err
	}
	s.processClaimedPublishSafe(ctx, *job)
	return true, nil
}

func (s *GalleryService) processClaimedPublishSafe(ctx context.Context, job GalleryPublishJob) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("gallery.publish_worker_panic", "public_id", job.Item.PublicID, "panic_type", fmt.Sprintf("%T", recovered), "stack", string(debug.Stack()))
			s.handlePublishAttemptFailure(context.WithoutCancel(ctx), job, errors.New("internal render panic"), false)
		}
	}()
	s.processClaimedPublish(ctx, job)
}

func (s *GalleryService) processClaimedPublish(ctx context.Context, job GalleryPublishJob) {
	item := job.Item
	if item.PublicID == "" || item.UserID <= 0 {
		return
	}
	status, err := s.repo.Status(ctx, item.UserID)
	if err != nil {
		s.handlePublishAttemptFailure(context.WithoutCancel(ctx), job, err, false)
		return
	}
	if status.Banned {
		s.handlePublishAttemptFailure(context.WithoutCancel(ctx), job, ErrGalleryBanned, true)
		return
	}
	src, err := s.repo.SourceForProcessing(ctx, item.UserID, item.SourceType, item.SourceID, item.PublicID)
	if err != nil {
		permanent := errors.Is(err, ErrGallerySource) || errors.Is(err, ErrGalleryBanned)
		s.handlePublishAttemptFailure(context.WithoutCancel(ctx), job, err, permanent)
		return
	}
	item.MediaType = src.Kind
	if item.Model == "" {
		item.Model = src.Model
	}
	if item.DurationMS <= 0 && src.DurationMS > 0 {
		item.DurationMS = src.DurationMS
	}
	item.Channel = normalizeGalleryChannelForMedia(item.Channel, src.Kind)
	if item.PromptPublic && item.Prompt == "" {
		item.Prompt = src.Prompt
	}

	if err = s.prepareMedia(ctx, &item, src); err != nil {
		permanent := errors.Is(err, ErrGallerySource)
		s.handlePublishAttemptFailure(context.WithoutCancel(ctx), job, err, permanent)
		return
	}

	// Recompute canonical tags with full source prompt & final duration metadata.
	promptForTag := src.Prompt
	if promptForTag == "" {
		promptForTag = item.Prompt
	}
	item.Tags = ClassifyGalleryTags(GalleryClassifyInput{
		Title:      item.Title,
		Subtitle:   item.Subtitle,
		Prompt:     promptForTag,
		Channel:    item.Channel,
		MediaType:  item.MediaType,
		DurationMS: item.DurationMS,
	})
	item.Status = "published"

	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	completed, err := s.repo.CompletePublish(finishCtx, &item)
	if err != nil {
		_ = s.removeMedia(finishCtx, item)
		s.handlePublishAttemptFailure(finishCtx, job, err, false)
		return
	}
	if !completed {
		// Item was withdrawn, removed, or banned while rendering; never leave orphaned objects.
		_ = s.removeMedia(finishCtx, item)
		return
	}
}

func (s *GalleryService) handlePublishAttemptFailure(ctx context.Context, job GalleryPublishJob, cause error, permanent bool) {
	persistCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	maxAttempts := job.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = galleryPublishDefaultMax
	}
	msg := sanitizeGalleryPublishError(cause)
	if permanent || job.Attempts >= maxAttempts {
		if err := s.repo.MarkPublishFailed(persistCtx, job.Item.PublicID, msg); err != nil {
			slog.Warn("gallery.publish_mark_failed_error", "public_id", job.Item.PublicID, "error", err)
		}
		return
	}
	delay := galleryPublishBackoff(job.Attempts)
	nextAt := time.Now().Add(delay)
	if err := s.repo.ReschedulePublish(persistCtx, job.Item.PublicID, nextAt, msg); err != nil {
		slog.Warn("gallery.publish_reschedule_error", "public_id", job.Item.PublicID, "error", err)
	}
}

func galleryPublishBackoff(attempts int) time.Duration {
	idx := max(0, attempts-1)
	if idx >= len(galleryPublishRetryBackoffs) {
		idx = len(galleryPublishRetryBackoffs) - 1
	}
	return galleryPublishRetryBackoffs[idx]
}

func sanitizeGalleryPublishError(err error) string {
	if err == nil {
		return "处理失败，请稍后重试"
	}
	switch {
	case errors.Is(err, ErrGallerySource):
		return "源作品已过期或不可读取，无法完成发布"
	case errors.Is(err, ErrGalleryBanned):
		return "当前账号已被限制发布作品"
	case errors.Is(err, context.DeadlineExceeded):
		return "视频处理超时，系统将自动重试"
	default:
		msg := strings.TrimSpace(err.Error())
		if msg == "" {
			return "媒体处理暂时失败"
		}
		if utf8.RuneCountInString(msg) > 200 {
			msg = string([]rune(msg)[:200])
		}
		return msg
	}
}
