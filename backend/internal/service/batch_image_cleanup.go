package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	defaultBatchImageInputRetentionAfterTerminal = 24 * time.Hour
	defaultBatchImageCleanupInterval             = 30 * time.Minute
	defaultBatchImageCleanupBatchSize            = 100
	maxCleanupCooldowns                          = 4096
	maxCleanupWindow                             = 1000 // repository query limit
	maxCleanupBackoff                            = 12 * time.Hour
)

type cleanupKey struct {
	batchID string
	target  CleanupTarget
}

type cleanupCooldown struct {
	until time.Time
	delay time.Duration
}

type BatchImageCleanupService struct {
	Repo             BatchImageRepository
	ProviderRegistry *BatchImageProviderRegistry
	AccountResolver  BatchImageAccountResolver
	DeliveryStore    BatchImageDeliveryObjectStore
	Config           *config.Config
	leaderLock       *singletonJobLock

	cooldownMu sync.Mutex
	cooldowns  map[cleanupKey]cleanupCooldown

	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
}

func NewBatchImageCleanupService(repo BatchImageRepository, accountRepo AccountRepository, deliveryStore BatchImageDeliveryObjectStore, cfg *config.Config) *BatchImageCleanupService {
	return &BatchImageCleanupService{
		Repo:             repo,
		ProviderRegistry: NewBatchImageProviderRegistryWithRuntime(cfg, deliveryStore, nil),
		AccountResolver:  &BatchImageAccountRepositoryResolver{Repo: accountRepo},
		DeliveryStore:    deliveryStore,
		Config:           cfg,
	}
}

// appendCleanupEvent 追加清理审计事件；事件写入失败不阻断清理流程，但必须留痕。
func (s *BatchImageCleanupService) appendCleanupEvent(ctx context.Context, batchID, eventType string, payload any) {
	if err := s.Repo.AppendBatchImageEvent(ctx, batchID, eventType, payload); err != nil {
		logger.L().Warn("batch_image.cleanup_event_failed",
			zap.String("batch_id", batchID),
			zap.String("event_type", eventType),
			zap.Error(err),
		)
	}
}

func (s *BatchImageCleanupService) DeleteOutputsForOwner(ctx context.Context, owner BatchImageOwner, batchID string) (*BatchImagePublicBatch, error) {
	job, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	if job.Status == BatchImageJobStatusOutputDeleted || job.OutputDeletedAt != nil {
		return BatchImageJobToPublic(job), nil
	}
	if job.Status != BatchImageJobStatusCompleted &&
		((job.Status != BatchImageJobStatusFailed && job.Status != BatchImageJobStatusCancelled) || !batchImageUsesPerItemCOSObjects(job)) {
		return nil, ErrBatchImageOutputDeleteNotReady
	}
	if batchImageJobRequiresUpscale(job) &&
		(job.FinishedAt == nil || time.Now().Before(job.FinishedAt.Add(BatchImageUpscaleCleanupGrace))) {
		return nil, ErrBatchImageOutputDeleteNotReady
	}
	s.appendCleanupEvent(ctx, job.BatchID, "manual_output_delete_requested", map[string]any{
		"batch_id":       job.BatchID,
		"cleanup_target": "output",
		"reason":         "manual",
	})
	if err := s.cleanupJob(ctx, job, CleanupTargetOutput, "manual"); err != nil {
		return nil, err
	}
	updated, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	return BatchImageJobToPublic(updated), nil
}

func (s *BatchImageCleanupService) CleanupInput(ctx context.Context, batchID string) error {
	job, err := s.Repo.GetBatchImageJobByBatchID(ctx, batchID)
	if err != nil {
		return err
	}
	return s.cleanupJob(ctx, job, CleanupTargetInput, "ttl")
}

func (s *BatchImageCleanupService) CleanupOutput(ctx context.Context, batchID string, reason string) error {
	job, err := s.Repo.GetBatchImageJobByBatchID(ctx, batchID)
	if err != nil {
		return err
	}
	return s.cleanupJob(ctx, job, CleanupTargetOutput, reason)
}

func (s *BatchImageCleanupService) RunOnce(ctx context.Context, now time.Time) (BatchImageCleanupRunResult, error) {
	if s == nil || s.Repo == nil {
		return BatchImageCleanupRunResult{}, ErrBatchImageCleanupFailed
	}
	if now.IsZero() {
		now = time.Now()
	}
	leaseCtx, release, acquired := s.leaderLock.try(ctx)
	if !acquired {
		return BatchImageCleanupRunResult{}, nil
	}
	defer release()
	ctx = leaseCtx
	limit := min(s.cleanupBatchSize(), maxCleanupWindow)
	// Read past cooling jobs without increasing the provider operation budget.
	s.cooldownMu.Lock()
	for key, entry := range s.cooldowns {
		if now.Sub(entry.until) > maxCleanupBackoff {
			delete(s.cooldowns, key)
		}
	}
	window := min(limit+len(s.cooldowns), maxCleanupWindow)
	s.cooldownMu.Unlock()

	result := BatchImageCleanupRunResult{}
	run := func(jobs []*BatchImageJob, target CleanupTarget, reason string) int {
		cleaned, attempted := 0, 0
		for _, job := range jobs {
			if attempted >= limit || ctx.Err() != nil {
				break
			}
			if job == nil || s.coolingDown(cleanupKey{job.BatchID, target}, now) {
				continue
			}
			attempted++
			if err := s.cleanupJobAt(ctx, job, target, reason, now); err != nil {
				result.Failures++
				continue
			}
			cleaned++
		}
		return cleaned
	}
	inputCutoff := now.Add(-s.inputRetentionAfterTerminal())
	inputJobs, err := s.Repo.ListBatchImageJobsDueForInputCleanup(ctx, inputCutoff, window)
	if err != nil {
		return result, err
	}
	result.InputCleaned = run(inputJobs, CleanupTargetInput, "ttl")
	outputJobs, err := s.Repo.ListBatchImageJobsDueForOutputCleanup(ctx, now, window)
	if err != nil {
		return result, err
	}
	result.OutputCleaned = run(outputJobs, CleanupTargetOutput, "expired")
	return result, ctx.Err()
}

func (s *BatchImageCleanupService) coolingDown(key cleanupKey, now time.Time) bool {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	return now.Before(s.cooldowns[key].until)
}

func (s *BatchImageCleanupService) recordCooldown(key cleanupKey, now time.Time) {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	if s.cooldowns == nil {
		s.cooldowns = make(map[cleanupKey]cleanupCooldown)
	}
	entry, exists := s.cooldowns[key]
	if !exists && len(s.cooldowns) >= maxCleanupCooldowns {
		// Drop a single hint, never a durable cleanup job.
		for old := range s.cooldowns {
			delete(s.cooldowns, old)
			break
		}
	}
	delay := 2 * entry.delay
	if delay == 0 {
		delay = defaultBatchImageCleanupInterval
	} else if delay > maxCleanupBackoff {
		delay = maxCleanupBackoff
	}
	s.cooldowns[key] = cleanupCooldown{until: now.Add(delay), delay: delay}
}

func (s *BatchImageCleanupService) Start() {
	if s == nil || s.Repo == nil || s.Config == nil || !s.Config.BatchImage.Enabled || s.cleanupInterval() <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(s.cleanupInterval())
		defer ticker.Stop()
		for {
			_, _ = s.RunOnce(ctx, time.Now())
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *BatchImageCleanupService) Stop() {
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

func (s *BatchImageCleanupService) cleanupJob(ctx context.Context, job *BatchImageJob, target CleanupTarget, reason string) error {
	// Explicit cleanup bypasses the scheduled cooldown.
	return s.cleanupJobAt(ctx, job, target, reason, time.Now())
}

func (s *BatchImageCleanupService) cleanupJobAt(ctx context.Context, job *BatchImageJob, target CleanupTarget, reason string, now time.Time) (err error) {
	if job == nil {
		return ErrBatchImageJobNotFound
	}
	key := cleanupKey{job.BatchID, target}
	defer func() {
		if err == nil {
			s.cooldownMu.Lock()
			delete(s.cooldowns, key)
			s.cooldownMu.Unlock()
		} else if ctx.Err() == nil {
			s.recordCooldown(key, now)
		}
	}()
	switch target {
	case CleanupTargetInput:
		if job.InputDeletedAt != nil {
			return nil
		}
		if !IsTerminalBatchImageJobStatus(job.Status) {
			return ErrBatchImageCleanupFailed
		}
		s.appendCleanupEvent(ctx, job.BatchID, "input_cleanup_started", cleanupEventPayload(job.BatchID, target, reason, nil))
	case CleanupTargetOutput:
		if job.OutputDeletedAt != nil || job.Status == BatchImageJobStatusOutputDeleted {
			return nil
		}
		if job.Status != BatchImageJobStatusCompleted && job.Status != BatchImageJobStatusFailed && job.Status != BatchImageJobStatusCancelled {
			return ErrBatchImageOutputDeleteNotReady
		}
		s.appendCleanupEvent(ctx, job.BatchID, "output_cleanup_started", cleanupEventPayload(job.BatchID, target, reason, nil))
	default:
		return ErrUnsupportedCleanupTarget
	}

	if target == CleanupTargetOutput {
		if err := s.cleanupThumbnails(ctx, job); err != nil {
			return s.recordCleanupFailure(ctx, job, target, reason, err)
		}
		if err := s.cleanupCOSDelivery(ctx, job); err != nil {
			return s.recordCleanupFailure(ctx, job, target, reason, err)
		}
	}
	if err := s.callProviderCleanup(ctx, job, target); err != nil {
		return s.recordCleanupFailure(ctx, job, target, reason, err)
	}

	deletedAt := time.Now()
	if target == CleanupTargetInput {
		return s.Repo.MarkBatchImageInputDeleted(ctx, job.BatchID, deletedAt)
	}
	return s.Repo.MarkBatchImageOutputDeleted(ctx, job.BatchID, deletedAt)
}

func (s *BatchImageCleanupService) recordCleanupFailure(ctx context.Context, job *BatchImageJob, target CleanupTarget, reason string, err error) error {
	code := cleanupFailureCode(err)
	msg := sanitizeBatchImagePublicMessage(err.Error())
	if recordErr := s.Repo.RecordBatchImageCleanupFailure(ctx, job.BatchID, code, msg); recordErr != nil {
		logger.L().Warn("batch_image.cleanup_failure_record_failed",
			zap.String("batch_id", job.BatchID),
			zap.Error(recordErr),
		)
	}
	// RecordBatchImageCleanupFailure already appends output_cleanup_failed.
	if target == CleanupTargetInput {
		s.appendCleanupEvent(ctx, job.BatchID, "input_cleanup_failed", map[string]any{"batch_id": job.BatchID, "cleanup_target": string(target), "reason": reason, "error_code": code})
	}
	if errors.Is(err, ErrBatchImageProviderUnsafeCleanupPath) {
		return ErrBatchImageCleanupUnsafePath
	}
	return ErrBatchImageProviderCleanupFailed
}

func (s *BatchImageCleanupService) cleanupCOSDelivery(ctx context.Context, job *BatchImageJob) error {
	if batchImageUsesPerItemCOSObjects(job) {
		return s.cleanupUpscaledObjects(ctx, job)
	}
	if s == nil || job == nil || s.Config == nil || !s.Config.BatchImage.DeliveryEnabled ||
		job.Provider != BatchImageProviderVertex {
		return nil
	}
	if s.DeliveryStore == nil {
		return ErrBatchImageDeliveryNotConfigured
	}
	// Archive shard keys are deterministic. Deleting the full bounded range is
	// idempotent and avoids granting the COS credential ListBucket permission.
	keys := make([]string, 0, batchImageDeliveryMaxSourceFiles)
	for fileIndex := 0; fileIndex < batchImageDeliveryMaxSourceFiles; fileIndex++ {
		key, err := BatchImageDeliveryArchiveObjectKey(s.Config, job.BatchID, fileIndex)
		if err != nil {
			return err
		}
		keys = append(keys, key)
	}
	if err := s.DeliveryStore.Delete(ctx, keys); err != nil {
		return ErrBatchImageCleanupFailed.WithCause(err)
	}
	return nil
}

func (s *BatchImageCleanupService) cleanupUpscaledObjects(ctx context.Context, job *BatchImageJob) error {
	if s == nil || s.Repo == nil || s.Config == nil || job == nil {
		return ErrBatchImageCleanupFailed
	}
	store, ok := s.DeliveryStore.(BatchImageUpscaleObjectStore)
	if !ok || store == nil {
		return ErrBatchImageDeliveryNotConfigured
	}
	const pageSize = 500
	var customIDs []string
	for offset := 0; ; offset += pageSize {
		items, err := s.Repo.ListBatchImageItems(ctx, job.BatchID, BatchImageItemFilter{Limit: pageSize, Offset: offset})
		if err != nil {
			return err
		}
		for _, item := range items {
			if item != nil {
				customIDs = append(customIDs, item.CustomID)
			}
		}
		if len(items) < pageSize {
			break
		}
	}
	keys, err := batchImageUpscaleRecoveryKeys(s.Config, job.BatchID, customIDs)
	if err != nil {
		return ErrBatchImageCleanupFailed.WithCause(err)
	}
	if err := deleteBatchImageUpscaleKeys(ctx, store, keys); err != nil {
		return ErrBatchImageCleanupFailed.WithCause(err)
	}
	return nil
}

func (s *BatchImageCleanupService) callProviderCleanup(ctx context.Context, job *BatchImageJob, target CleanupTarget) error {
	if s == nil || s.ProviderRegistry == nil || s.AccountResolver == nil {
		return ErrBatchImageCleanupFailed
	}
	provider, ok := s.ProviderRegistry.Get(job.Provider)
	if !ok || provider == nil {
		return ErrBatchImageUnsupportedProvider
	}
	if accountless, ok := provider.(BatchImageProviderAccountlessCleanup); ok {
		if err := accountless.CleanupWithoutAccount(ctx, job, target); err != nil {
			if cleanupErrorIsNotFound(err) {
				return nil
			}
			return err
		}
		return nil
	}
	if job.AccountID == nil || *job.AccountID <= 0 {
		return ErrBatchImageMissingAccountID
	}
	account, err := s.AccountResolver.ResolveBatchImageAccount(ctx, *job.AccountID)
	if err != nil {
		return err
	}
	if err := provider.Cleanup(ctx, job, account, target); err != nil {
		if cleanupErrorIsNotFound(err) {
			return nil
		}
		return err
	}
	return nil
}

func (s *BatchImageCleanupService) inputRetentionAfterTerminal() time.Duration {
	if s != nil && s.Config != nil && s.Config.BatchImage.InputRetentionAfterTerminalHours > 0 {
		return time.Duration(s.Config.BatchImage.InputRetentionAfterTerminalHours) * time.Hour
	}
	return defaultBatchImageInputRetentionAfterTerminal
}

func (s *BatchImageCleanupService) cleanupInterval() time.Duration {
	if s != nil && s.Config != nil && s.Config.BatchImage.CleanupIntervalMinutes > 0 {
		return time.Duration(s.Config.BatchImage.CleanupIntervalMinutes) * time.Minute
	}
	return defaultBatchImageCleanupInterval
}

func (s *BatchImageCleanupService) cleanupBatchSize() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.CleanupBatchSize > 0 {
		return s.Config.BatchImage.CleanupBatchSize
	}
	return defaultBatchImageCleanupBatchSize
}

type BatchImageCleanupRunResult struct {
	InputCleaned  int
	OutputCleaned int
	Failures      int
}

func cleanupEventPayload(batchID string, target CleanupTarget, reason string, deletedAt *time.Time) map[string]any {
	payload := map[string]any{
		"batch_id":       batchID,
		"cleanup_target": string(target),
		"reason":         reason,
	}
	if deletedAt != nil {
		payload["deleted_at"] = deletedAt.UTC().Format(time.RFC3339)
	}
	return payload
}

func cleanupErrorIsNotFound(err error) bool {
	if err == nil {
		return false
	}
	reason := strings.ToUpper(infraerrors.Reason(err))
	msg := strings.ToUpper(err.Error())
	return strings.Contains(reason, "NOT_FOUND") || strings.Contains(msg, "NOT FOUND") || strings.Contains(msg, "404")
}

func cleanupFailureCode(err error) string {
	if errors.Is(err, ErrBatchImageProviderUnsafeCleanupPath) {
		return "BATCH_IMAGE_CLEANUP_UNSAFE_PATH"
	}
	reason := strings.TrimSpace(infraerrors.Reason(err))
	if reason != "" {
		return reason
	}
	return "BATCH_IMAGE_PROVIDER_CLEANUP_FAILED"
}
