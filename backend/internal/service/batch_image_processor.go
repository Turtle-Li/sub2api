package service

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	BatchImageParsedStatusSucceeded = "succeeded"
	BatchImageParsedStatusFailed    = "failed"

	defaultBatchImageProcessorRequeue              = 30 * time.Second
	batchImageProviderErrorRequeue                 = time.Minute
	batchImageMaxErrorMessageLength                = 1000
	batchImageIndexReview                          = "INDEX_REVIEW_REQUIRED"
	defaultBatchImageHighResolutionFinalizeRequeue = 15 * time.Second
)

type batchImageHighResolutionFinalizer interface {
	TryAcquire() (release func(), ok bool)
}

type batchImageHighResolutionFinalizeSlots struct {
	slots chan struct{}
}

func newBatchImageHighResolutionFinalizeSlots(concurrency int) *batchImageHighResolutionFinalizeSlots {
	if concurrency <= 0 {
		concurrency = 1
	}
	return &batchImageHighResolutionFinalizeSlots{slots: make(chan struct{}, concurrency)}
}

func (g *batchImageHighResolutionFinalizeSlots) TryAcquire() (func(), bool) {
	if g == nil {
		return func() {}, true
	}
	select {
	case g.slots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-g.slots }) }, true
	default:
		return nil, false
	}
}

type BatchImageAccountResolver interface {
	ResolveBatchImageAccount(ctx context.Context, accountID int64) (*Account, error)
}

type BatchImageAccountLookup interface {
	GetByID(ctx context.Context, id int64) (*Account, error)
}

type BatchImageAccountRepositoryResolver struct {
	Repo BatchImageAccountLookup
}

func (r *BatchImageAccountRepositoryResolver) ResolveBatchImageAccount(ctx context.Context, accountID int64) (*Account, error) {
	if r == nil || r.Repo == nil {
		return nil, ErrAccountNotFound
	}
	return r.Repo.GetByID(ctx, accountID)
}

type BatchImageProviderProcessor struct {
	Repo                          BatchImageRepository
	ProviderRegistry              *BatchImageProviderRegistry
	AccountResolver               BatchImageAccountResolver
	Indexer                       *BatchImageResultIndexer
	Delivery                      BatchImageResultDelivery
	BillingRepo                   UsageBillingRepository
	AuthCache                     APIKeyAuthCacheInvalidator
	DefaultRequeue                time.Duration
	HighResolutionFinalizer       batchImageHighResolutionFinalizer
	HighResolutionFinalizeRequeue time.Duration
	Alerts                        *OperationalAlerts
}

func (p *BatchImageProviderProcessor) Process(ctx context.Context, batchID string) (BatchImageProcessResult, error) {
	if p == nil || p.Repo == nil || p.ProviderRegistry == nil || p.AccountResolver == nil {
		return BatchImageProcessResult{}, infraerrors.New(http.StatusInternalServerError, "BATCH_IMAGE_PROCESSOR_NOT_CONFIGURED", "batch image processor is not configured")
	}

	job, err := p.Repo.GetBatchImageJobByBatchID(ctx, batchID)
	if err != nil {
		return BatchImageProcessResult{}, err
	}
	if isBatchImageProcessorDoneStatus(job.Status) {
		if err := p.releaseTerminalHold(ctx, job); err != nil {
			return BatchImageProcessResult{}, err
		}
		return BatchImageProcessResult{Terminal: true}, nil
	}
	if job.Status == BatchImageJobStatusIndexing && batchImageDerefString(job.LastErrorCode) == batchImageIndexReview {
		// Recovery may enqueue nonterminal rows again after an ACK.
		return BatchImageProcessResult{Terminal: true}, nil
	}

	if delay, err := p.deliveryDelay(ctx, batchID); err != nil || delay > 0 {
		return BatchImageProcessResult{RequeueAfter: delay}, err
	}
	if job.Status == BatchImageJobStatusIndexing && job.SuccessCount > 0 {
		// ReplaceBatchImageItemsForJob committed, but the state transition may
		// have lost its reply. No provider or account is needed to resume it.
		if job.FailCount < 0 || job.SuccessCount+job.FailCount != job.ItemCount {
			return p.reviewIndex(ctx, job, "INDEX_INCONSISTENT_COUNTS")
		}
		return p.startSettlement(ctx, job, &BatchImageIndexResult{SuccessCount: job.SuccessCount, FailCount: job.FailCount, TotalCount: job.ItemCount})
	}
	if (batchImageUsesShanghai(job) || batchImageUsesDirectCheckpoints(job)) &&
		(job.Status == BatchImageJobStatusSubmitted || job.Status == BatchImageJobStatusRunning || job.Status == BatchImageJobStatusIndexing) {
		if job.Status != BatchImageJobStatusIndexing {
			if err := p.startIndexing(ctx, job, "SUCCEEDED"); err != nil {
				return p.retryDelivery(ctx, job, &batchImageDeliveryFailure{stage: "result_index", code: "INDEXING_STATE_SAVE_FAILED", cause: err})
			}
		}
		return p.indexAndSettle(ctx, job, nil, nil)
	}

	provider, ok := p.ProviderRegistry.Get(job.Provider)
	if !ok || provider == nil {
		return BatchImageProcessResult{}, ErrBatchImageUnsupportedProvider
	}
	if job.AccountID == nil || *job.AccountID <= 0 {
		return BatchImageProcessResult{}, ErrBatchImageMissingAccountID
	}
	account, err := p.AccountResolver.ResolveBatchImageAccount(ctx, *job.AccountID)
	if err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			if _, cleanupWithoutAccount := provider.(BatchImageProviderAccountlessCleanup); cleanupWithoutAccount {
				return p.failForMissingAccount(ctx, job)
			}
		}
		return BatchImageProcessResult{}, err
	}
	if !provider.SupportsAccount(account) {
		return BatchImageProcessResult{}, ErrBatchImageProviderUnsupportedAccount
	}
	if strings.TrimSpace(batchImageDerefString(job.ProviderJobName)) == "" {
		return BatchImageProcessResult{}, ErrBatchImageMissingProviderJobName
	}

	if job.Status == BatchImageJobStatusIndexing {
		return p.indexAndSettle(ctx, job, provider, account)
	}

	var status *BatchProviderStatus
	if advancer, ok := provider.(BatchImageProviderAdvancer); ok {
		status, err = advancer.Advance(ctx, job, account)
	} else {
		status, err = provider.Get(ctx, job, account)
	}
	// Gemini reports unsupported inline output to callers alongside the final
	// status. Polling cannot turn that completed operation into a file result.
	terminalInline := errors.Is(err, ErrBatchImageProviderInlineResultUnsupported) && status != nil && status.InternalState == BatchProviderStateFailed
	if err != nil && !terminalInline {
		var failure *batchImageDeliveryFailure
		if errors.As(err, &failure) {
			return p.retryDelivery(ctx, job, failure)
		}
		logger.L().Warn("batch_image.provider_status_check_failed",
			zap.String("batch_id", job.BatchID),
			zap.String("provider", job.Provider),
			zap.String("provider_job_name", batchImageDerefString(job.ProviderJobName)),
			zap.Error(err),
		)
		return BatchImageProcessResult{RequeueAfter: batchImageProviderErrorRequeue}, nil
	}
	if status == nil {
		return BatchImageProcessResult{RequeueAfter: p.requeueDelay(0)}, nil
	}
	if err := p.persistProviderOutputRef(ctx, job, status.ProviderOutputRef); err != nil {
		return p.retryDelivery(ctx, job, &batchImageDeliveryFailure{stage: "result_index", code: "PROVIDER_OUTPUT_REFERENCE_SAVE_FAILED", cause: err})
	}

	switch status.InternalState {
	case BatchProviderStateQueued:
		return BatchImageProcessResult{RequeueAfter: p.requeueDelay(status.SuggestedRequeueAfter)}, nil
	case BatchProviderStateRunning:
		if job.Status != BatchImageJobStatusRunning {
			if err := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusRunning, BatchImageTransitionOptions{
				EventType:    "provider_status_checked",
				EventPayload: map[string]any{"provider_state": status.RawState},
			}); err != nil {
				return BatchImageProcessResult{}, err
			}
			job.Status = BatchImageJobStatusRunning
		}
		return BatchImageProcessResult{RequeueAfter: p.requeueDelay(status.SuggestedRequeueAfter)}, nil
	case BatchProviderStateSucceeded:
		if job.Status != BatchImageJobStatusIndexing {
			if err := p.startIndexing(ctx, job, status.RawState); err != nil {
				return p.retryDelivery(ctx, job, &batchImageDeliveryFailure{stage: "result_index", code: "INDEXING_STATE_SAVE_FAILED", cause: err})
			}
		}
		return p.indexAndSettle(ctx, job, provider, account)
	case BatchProviderStateFailed, BatchProviderStateExpired:
		code := strings.TrimSpace(status.ErrorCode)
		if code == "" && status.InternalState == BatchProviderStateExpired {
			code = "PROVIDER_BATCH_EXPIRED"
		}
		if code == "" {
			code = "PROVIDER_BATCH_FAILED"
		}
		msg := truncateBatchImageMessage(status.ErrorMessage, batchImageMaxErrorMessageLength)
		if err := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusFailed, BatchImageTransitionOptions{
			EventType:    "job_failed",
			EventPayload: map[string]any{"provider_state": status.RawState, "error_code": code},
			ErrorCode:    batchImageStringPtr(code),
			ErrorMessage: batchImageOptionalStringPtr(msg),
		}); err != nil {
			return BatchImageProcessResult{}, err
		}
		job.Status = BatchImageJobStatusFailed
		if err := p.releaseTerminalHold(ctx, job); err != nil {
			return BatchImageProcessResult{}, err
		}
		return BatchImageProcessResult{Terminal: true}, nil
	case BatchProviderStateCancelled:
		if err := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusCancelled, BatchImageTransitionOptions{
			EventType:    "job_cancelled",
			EventPayload: map[string]any{"provider_state": status.RawState, "error_code": "PROVIDER_BATCH_CANCELLED"},
		}); err != nil {
			return BatchImageProcessResult{}, err
		}
		job.Status = BatchImageJobStatusCancelled
		if err := p.releaseTerminalHold(ctx, job); err != nil {
			return BatchImageProcessResult{}, err
		}
		return BatchImageProcessResult{Terminal: true}, nil
	default:
		return BatchImageProcessResult{RequeueAfter: p.requeueDelay(status.SuggestedRequeueAfter)}, nil
	}
}

func (p *BatchImageProviderProcessor) startIndexing(ctx context.Context, job *BatchImageJob, rawState string) error {
	err := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusIndexing, BatchImageTransitionOptions{
		EventType:    "indexing_started",
		EventPayload: map[string]any{"provider_state": rawState},
	})
	if err == nil {
		job.Status = BatchImageJobStatusIndexing
	}
	return err
}

func (p *BatchImageProviderProcessor) failForMissingAccount(ctx context.Context, job *BatchImageJob) (BatchImageProcessResult, error) {
	if store, ok := p.Repo.(BatchImageResultCheckpointStore); ok {
		staged, err := store.ListBatchImageCheckpointIDs(ctx, job.BatchID, BatchImageCheckpointSource)
		if err != nil {
			return BatchImageProcessResult{}, err
		}
		if len(staged) > 0 || job.Status == BatchImageJobStatusIndexing {
			return p.retryDelivery(ctx, job, &batchImageDeliveryFailure{stage: "provider_archive", code: "BATCH_IMAGE_ACCOUNT_REMOVED"})
		}
	}
	const (
		code    = "BATCH_IMAGE_ACCOUNT_REMOVED"
		message = "batch image provider account is no longer available"
	)
	if err := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusFailed, BatchImageTransitionOptions{
		EventType:    "job_failed_account_missing",
		EventPayload: map[string]any{"error_code": code},
		ErrorCode:    batchImageStringPtr(code),
		ErrorMessage: batchImageStringPtr(message),
	}); err != nil {
		return BatchImageProcessResult{}, err
	}
	job.Status = BatchImageJobStatusFailed
	if err := p.releaseTerminalHold(ctx, job); err != nil {
		return BatchImageProcessResult{}, err
	}
	return BatchImageProcessResult{Terminal: true}, nil
}

func (p *BatchImageProviderProcessor) indexAndSettle(ctx context.Context, job *BatchImageJob, provider BatchImageProvider, account *Account) (BatchImageProcessResult, error) {
	if batchImageJobRequiresUpscale(job) && p.HighResolutionFinalizer != nil {
		release, ok := p.HighResolutionFinalizer.TryAcquire()
		if !ok {
			delay := p.HighResolutionFinalizeRequeue
			if delay <= 0 {
				delay = defaultBatchImageHighResolutionFinalizeRequeue
			}
			return BatchImageProcessResult{RequeueAfter: delay}, nil
		}
		if release != nil {
			defer release()
		}
	}
	var (
		result       *BatchImageIndexResult
		err          error
		deliveryMode bool
	)
	if p.Delivery != nil && p.Delivery.Applies(job) {
		deliveryMode = true
		var requeueAfter time.Duration
		result, requeueAfter, err = p.Delivery.Process(ctx, job, provider, account)
		if err == nil && result == nil {
			if requeueAfter <= 0 {
				requeueAfter = p.requeueDelay(0)
			}
			return BatchImageProcessResult{RequeueAfter: requeueAfter}, nil
		}
	} else {
		indexer := p.Indexer
		if indexer == nil {
			indexer = &BatchImageResultIndexer{Repo: p.Repo}
		}
		if indexer.Repo == nil {
			indexer.Repo = p.Repo
		}
		result, err = indexer.Index(ctx, job, provider, account)
	}
	if err != nil {
		if ctx.Err() != nil {
			return BatchImageProcessResult{}, ctx.Err()
		}
		if errors.Is(err, ErrBatchImageIndexOutputMissing) {
			return p.retryDelivery(ctx, job, &batchImageDeliveryFailure{stage: "result_read", code: "BATCH_IMAGE_INDEX_OUTPUT_MISSING"})
		}
		if errors.Is(err, ErrBatchImageUpscaleCleanupFailed) || errors.Is(err, ErrBatchImageUpscaleWriteFenceFailed) {
			var failure *batchImageDeliveryFailure
			if !errors.As(err, &failure) {
				return BatchImageProcessResult{}, err
			}
		}
		// job 状态已被并发方推进（如已进入 settling/终态）：不是索引数据问题，
		// 短延迟 requeue 让下一轮按最新状态处理，不能误转 failed。
		if errors.Is(err, ErrBatchImageIndexStateConflict) {
			return BatchImageProcessResult{RequeueAfter: time.Millisecond}, nil
		}
		var failure *batchImageDeliveryFailure
		if errors.As(err, &failure) {
			switch failure.code {
			case "IMAGE_OBJECT_KEY_INVALID", "IMAGE_FINAL_CHECKPOINT_INVALID", "VERTEX_ARCHIVE_WORKFLOW_TERMINAL", "VERTEX_ARCHIVE_WORKFLOW_TERMINATED", "VERTEX_ARCHIVE_REQUEST_INVALID":
				return p.reviewIndex(ctx, job, failure.code)
			}
			return p.retryDelivery(ctx, job, failure)
		}
		code := "INDEX_PARSE_FAILED"
		if errors.Is(err, ErrBatchImageDuplicateCustomID) {
			code = "DUPLICATE_CUSTOM_ID_IN_OUTPUT"
		} else if deliveryMode {
			code = "RESULT_DELIVERY_FAILED"
		}
		p.Alerts.observeBatchImage(ctx, job.BatchID, "result_index", code)
		if job.SuccessCount > 0 || errors.Is(err, ErrBatchImageDeliveryPending) {
			return p.reviewIndex(ctx, job, code)
		}
		msg := truncateBatchImageMessage(err.Error(), batchImageMaxErrorMessageLength)
		transitionErr := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusFailed, BatchImageTransitionOptions{
			EventType:    "indexing_failed",
			EventPayload: map[string]any{"error_code": code},
			ErrorCode:    batchImageStringPtr(code),
			ErrorMessage: batchImageOptionalStringPtr(msg),
		})
		if errors.Is(transitionErr, ErrBatchImageDeliveryPending) {
			return p.reviewIndex(ctx, job, code)
		}
		if transitionErr != nil {
			return BatchImageProcessResult{}, transitionErr
		}
		job.Status = BatchImageJobStatusFailed
		if err := p.releaseTerminalHold(ctx, job); err != nil {
			return BatchImageProcessResult{}, err
		}
		return BatchImageProcessResult{Terminal: true}, nil
	}
	return p.startSettlement(ctx, job, result)
}

func (p *BatchImageProviderProcessor) reviewIndex(ctx context.Context, job *BatchImageJob, code string) (BatchImageProcessResult, error) {
	// The non-failing queue-error path persists a marker without changing
	// status, releasing the hold or making checkpoints eligible for cleanup.
	if err := p.Repo.RecordBatchImageJobSubmitFailure(ctx, job.BatchID, batchImageIndexReview, code, false); err != nil {
		return BatchImageProcessResult{}, err
	}
	p.Alerts.observeBatchImage(ctx, job.BatchID, "index_review", code)
	logger.L().Error("batch_image.index_review_required", zap.String("batch_id", job.BatchID), zap.String("code", code))
	return BatchImageProcessResult{Terminal: true}, nil
}

func (p *BatchImageProviderProcessor) startSettlement(ctx context.Context, job *BatchImageJob, result *BatchImageIndexResult) (BatchImageProcessResult, error) {
	if err := p.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusSettling, BatchImageTransitionOptions{
		EventType: "indexing_completed",
		EventPayload: map[string]any{
			"success_count": result.SuccessCount,
			"fail_count":    result.FailCount,
			"total_count":   result.TotalCount,
		},
	}); err != nil {
		return p.retryDelivery(ctx, job, &batchImageDeliveryFailure{stage: "result_index", code: "SETTLING_STATE_SAVE_FAILED", cause: err})
	}
	return BatchImageProcessResult{RequeueAfter: time.Millisecond}, nil
}

func (p *BatchImageProviderProcessor) releaseTerminalHold(ctx context.Context, job *BatchImageJob) error {
	if p == nil || job == nil {
		return nil
	}
	if job.Status != BatchImageJobStatusFailed && job.Status != BatchImageJobStatusCancelled {
		return nil
	}
	if err := releaseBatchImageBalanceHold(ctx, p.BillingRepo, job, batchImageDerefString(job.RequestHash)); err != nil {
		return err
	}
	if p.AuthCache != nil && job.UserID > 0 {
		p.AuthCache.InvalidateAuthCacheByUserID(ctx, job.UserID)
	}
	return nil
}

func (p *BatchImageProviderProcessor) persistProviderOutputRef(ctx context.Context, job *BatchImageJob, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" || job == nil || batchImageDerefString(job.ProviderOutputRef) == ref {
		return nil
	}
	if err := p.Repo.UpdateBatchImageJobProviderOutputRef(ctx, job.BatchID, ref); err != nil {
		return err
	}
	job.ProviderOutputRef = &ref
	return nil
}

func (p *BatchImageProviderProcessor) requeueDelay(suggested time.Duration) time.Duration {
	if suggested > 0 {
		return suggested
	}
	if p != nil && p.DefaultRequeue > 0 {
		return p.DefaultRequeue
	}
	return defaultBatchImageProcessorRequeue
}

func isBatchImageProcessorDoneStatus(status string) bool {
	if status == BatchImageJobStatusSettling {
		return true
	}
	return IsTerminalBatchImageJobStatus(status)
}

type BatchImageIndexResult struct {
	SuccessCount int
	FailCount    int
	TotalCount   int
}

type BatchImageResultIndexer struct {
	Repo               BatchImageRepository
	Config             *config.Config
	Upscaler           *ImageUpscaleService
	UpscaleStore       BatchImageUpscaleObjectStore
	UpscaleWriteFencer BatchImageUpscaleWriteFencer
	Thumbnails         *BatchImageThumbnailService
	Alerts             *OperationalAlerts
}

func (i *BatchImageResultIndexer) Index(ctx context.Context, job *BatchImageJob, provider BatchImageProvider, account *Account) (*BatchImageIndexResult, error) {
	if i == nil || i.Repo == nil || job == nil || (provider == nil && !batchImageUsesShanghai(job) && !batchImageUsesDirectCheckpoints(job)) {
		return nil, ErrBatchImageIndexOutputMissing
	}
	checkpoints, _ := i.Repo.(BatchImageResultCheckpointStore)
	expected, err := i.listExpectedCustomIDs(ctx, job.BatchID)
	if err != nil {
		return nil, batchImageDeliveryError("result_index", "RESULT_ITEM_LIST_FAILED", err)
	}

	thumbnails := &batchImageThumbnailCapture{service: i.Thumbnails, parent: ctx, remaining: 10 * time.Second}
	writeFencer := i.UpscaleWriteFencer
	if writeFencer == nil {
		writeFencer, _ = i.Repo.(BatchImageUpscaleWriteFencer)
	}
	upscaleDelivery := batchImageUpscaleDelivery{
		config: i.Config, upscaler: i.Upscaler, store: i.UpscaleStore,
		writeFencer: writeFencer, checkpoints: checkpoints, thumbnails: thumbnails,
	}
	if (batchImageJobRequiresUpscale(job) || batchImageUsesDirectCheckpoints(job)) && writeFencer == nil {
		return nil, ErrBatchImageUpscaleWriteFenceFailed
	}
	if batchImageUsesShanghai(job) {
		return i.indexShanghai(ctx, job, expected, upscaleDelivery)
	}
	if batchImageUsesDirectCheckpoints(job) {
		return i.indexDirectCheckpoints(ctx, job, expected, upscaleDelivery)
	}

	r, _, err := provider.OpenResult(ctx, job, account)
	if err != nil {
		// Once every final image is staged, the originals are no longer needed
		// for delivery. This also works after a provider's source URL expires.
		if batchImageJobRequiresUpscale(job) && checkpoints != nil && len(expected) == job.ItemCount && len(expected) > 0 {
			if result, recoverErr := i.recoverFinalCheckpoints(ctx, job, expected, upscaleDelivery, false); recoverErr != nil || result != nil {
				return result, recoverErr
			}
		}
		return nil, ErrBatchImageIndexOutputMissing.WithCause(err)
	}
	defer func() { _ = r.Close() }()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), batchImageDownloadScannerMaxLineBytes)
	recoverInvalidOutput := func(parseErr error) (*BatchImageIndexResult, error) {
		// Scan can return a truncated last token before reporting a read error.
		// Never finalize a partial batch on a transient stream interruption.
		if readErr := scanner.Err(); readErr != nil && !errors.Is(readErr, bufio.ErrTooLong) {
			return nil, batchImageDeliveryError("result_read", "RESULT_STREAM_READ_FAILED", readErr)
		}
		if checkpoints != nil && batchImageJobRequiresUpscale(job) && len(expected) == job.ItemCount && len(expected) > 0 {
			if recovered, recoverErr := i.recoverFinalCheckpoints(ctx, job, expected, upscaleDelivery, true); recoverErr != nil || recovered != nil {
				i.Alerts.observeBatchImage(ctx, job.BatchID, "result_index", "INDEX_INVALID_PROVIDER_OUTPUT")
				return recovered, recoverErr
			}
		}
		return nil, parseErr
	}

	seen := make(map[string]int)
	unknownCount := 0
	var items []CreateBatchImageItemParams
	result := &BatchImageIndexResult{}

	upscaleCtx := ctx
	cancelUpscale := func() {}
	if batchImageJobRequiresUpscale(job) && i.Upscaler != nil {
		upscaleCtx, cancelUpscale = imageUpscaleOperationContext(ctx, i.Upscaler.cfg, len(expected))
	}
	defer cancelUpscale()
	lineNumber := 0
	now := time.Now()
	sourceObject := batchImageDerefString(job.ProviderOutputRef)
	if sourceObject == "" {
		sourceObject = batchImageDerefString(job.ProviderJobName)
	}

	type batchUpscaleOutcome struct {
		checkpoint     *BatchImageResultCheckpoint
		fromCheckpoint bool
		err            error
	}
	type batchUpscaleFuture struct {
		itemIdx  int
		customID string
		done     chan batchUpscaleOutcome
	}

	var pendingUpscale []batchUpscaleFuture
	applyUpscaleFailure := func(itemIdx int, upscaleErr error) error {
		var deliveryFailure *batchImageDeliveryFailure
		if ctx.Err() != nil || errors.As(upscaleErr, &deliveryFailure) || errors.Is(upscaleErr, ErrBatchImageIndexStateConflict) || errors.Is(upscaleErr, ErrBatchImageUpscaleWriteFenceFailed) {
			return upscaleErr
		}
		code, message := batchImageUpscaleFailure(upscaleErr)
		if checkpoints != nil && safeBatchImageUpscaleRetry(upscaleErr) {
			return batchImageDeliveryError("upscale", code, upscaleErr)
		}
		i.Alerts.observeBatchImage(ctx, job.BatchID, "upscale", code)
		items[itemIdx].ImageCount = 0
		items[itemIdx].ErrorCode = batchImageOptionalStringPtr(code)
		items[itemIdx].ErrorMessage = batchImageOptionalStringPtr(message)
		result.FailCount++
		return nil
	}
	drainPendingForError := func() {
		// Fast-fail stops dispatching new items while letting already in-flight
		// workers finish pure upscaling and durably persisting their final
		// checkpoints serially on the main goroutine (avoiding FOR UPDATE row-lock
		// contention while preserving any paid fallback work).
		for _, fut := range pendingUpscale {
			out := <-fut.done
			if out.err == nil && out.checkpoint != nil {
				cp := out.checkpoint
				if !out.fromCheckpoint && upscaleDelivery.checkpoints != nil {
					if saved, saveErr := upscaleDelivery.persistCheckpoint(ctx, job, fut.customID, cp); saveErr == nil && saved != nil {
						cp = saved
					} else {
						cp = nil
					}
				}
				if cp != nil {
					clearBytes(cp.Data)
				}
			} else if out.checkpoint != nil {
				clearBytes(out.checkpoint.Data)
			}
		}
		pendingUpscale = nil
	}
	consumeNextUpscale := func() error {
		fut := pendingUpscale[0]
		pendingUpscale = pendingUpscale[1:]
		out := <-fut.done
		if out.err != nil {
			if out.checkpoint != nil {
				clearBytes(out.checkpoint.Data)
			}
			return applyUpscaleFailure(fut.itemIdx, out.err)
		}
		cp := out.checkpoint
		if !out.fromCheckpoint {
			var saveErr error
			cp, saveErr = upscaleDelivery.persistCheckpoint(ctx, job, fut.customID, cp)
			if saveErr != nil {
				return applyUpscaleFailure(fut.itemIdx, saveErr)
			}
		}
		defer clearBytes(cp.Data)
		output, publishErr := upscaleDelivery.publish(ctx, job, fut.customID, cp)
		if publishErr != nil {
			return applyUpscaleFailure(fut.itemIdx, publishErr)
		}
		items[fut.itemIdx].Status = BatchImageItemStatusSuccess
		items[fut.itemIdx].ProviderSourceObject = batchImageOptionalStringPtr(batchImageUpscaleMarker)
		items[fut.itemIdx].SourceByteLength = batchImagePositiveInt64Ptr(output.sizeBytes)
		items[fut.itemIdx].MimeType = batchImageOptionalStringPtr(output.mimeType)
		items[fut.itemIdx].FileExtension = batchImageOptionalStringPtr(output.extension)
		items[fut.itemIdx].ImageCount = output.imageCount
		items[fut.itemIdx].PreviewSize = output.previewSize
		result.SuccessCount++
		return nil
	}

	_, jobUpscaleRequired := RequestedImageUpscaleScale(job.ImageSize)
	upscaleMaxConc := i.Upscaler.batchUpscaleConcurrency()

	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parsed, err := ParseBatchImageResultLine([]byte(line), lineNumber)
		if err != nil {
			drainPendingForError()
			return recoverInvalidOutput(err)
		}
		// 与提交时的 custom_id 集对账：provider 输出中未知/多余的行不能进入 item 表，
		// 否则 success+fail > item_count 会让结算永远校验失败。
		if len(expected) > 0 {
			if _, ok := expected[parsed.CustomID]; !ok {
				unknownCount++
				continue
			}
		}
		if firstLine, ok := seen[parsed.CustomID]; ok {
			drainPendingForError()
			return recoverInvalidOutput(ErrBatchImageDuplicateCustomID.WithCause(fmt.Errorf("custom id %q duplicated at lines %d and %d", parsed.CustomID, firstLine, lineNumber)))
		}
		seen[parsed.CustomID] = lineNumber

		lineNo := parsed.SourceLineNumber
		item := CreateBatchImageItemParams{
			JobID:                job.BatchID,
			CustomID:             parsed.CustomID,
			Status:               BatchImageItemStatusFailed,
			ProviderSourceObject: batchImageOptionalStringPtr(sourceObject),
			SourceLineNumber:     &lineNo,
			ImageCount:           parsed.ImageCount,
			IndexedAt:            &now,
		}
		itemIdx := len(items)
		items = append(items, item)
		result.TotalCount++

		if parsed.Status == BatchImageParsedStatusSucceeded {
			if jobUpscaleRequired {
				// Bound in-flight pure-upscale concurrency to upscaleMaxConc
				// (4 when central Mini+Colab dispatch is enabled, 1 on single-slot Mini)
				// so Mini and Colab steal work concurrently while preserving memory bounds
				// and single-threaded ordered publish/write-fence execution.
				for len(pendingUpscale) >= upscaleMaxConc {
					if err := consumeNextUpscale(); err != nil {
						drainPendingForError()
						return nil, err
					}
				}
				parts, extractErr := ExtractBatchImagePartsFromResultLine([]byte(line))
				if extractErr != nil || strings.TrimSpace(parts.CustomID) == "" || len(parts.Images) != batchImageUpscaleImagesPerLine {
					var sourceErr error
					if extractErr != nil || strings.TrimSpace(parts.CustomID) == "" {
						sourceErr = imageUpscaleError("SOURCE_RESULT_INVALID", 0, false, extractErr)
					} else {
						sourceErr = imageUpscaleError("SOURCE_RESULT_INVALID", 0, false,
							fmt.Errorf("result line contains %d images, expected %d", len(parts.Images), batchImageUpscaleImagesPerLine))
					}
					// Drain earlier items first so item failure order stays deterministic.
					for len(pendingUpscale) > 0 {
						if err := consumeNextUpscale(); err != nil {
							drainPendingForError()
							return nil, err
						}
					}
					if err := applyUpscaleFailure(itemIdx, sourceErr); err != nil {
						return nil, err
					}
					continue
				}
				customID := parts.CustomID
				encoded := parts.Images[0].Base64Data
				ch := make(chan batchUpscaleOutcome, 1)
				go func(cid, b64 string, outCh chan<- batchUpscaleOutcome) {
					cp, fromCP, upErr := upscaleDelivery.computeUpscale(ctx, upscaleCtx, job, cid, b64)
					outCh <- batchUpscaleOutcome{checkpoint: cp, fromCheckpoint: fromCP, err: upErr}
				}(customID, encoded, ch)
				pendingUpscale = append(pendingUpscale, batchUpscaleFuture{
					itemIdx:  itemIdx,
					customID: customID,
					done:     ch,
				})
			} else {
				items[itemIdx].Status = BatchImageItemStatusSuccess
				items[itemIdx].SourceByteLength = batchImagePositiveInt64Ptr(int64(len(line)))
				items[itemIdx].MimeType = batchImageOptionalStringPtr(parsed.MimeType)
				items[itemIdx].FileExtension = batchImageOptionalStringPtr(parsed.FileExtension)
				items[itemIdx].PreviewSize = parsed.PreviewSize
				thumbnails.persistLine(ctx, job, []byte(line))
				result.SuccessCount++
			}
		} else {
			items[itemIdx].ErrorCode = batchImageOptionalStringPtr(parsed.ErrorCode)
			items[itemIdx].ErrorMessage = batchImageOptionalStringPtr(parsed.ErrorMessage)
			result.FailCount++
		}
	}
	for len(pendingUpscale) > 0 {
		if err := consumeNextUpscale(); err != nil {
			drainPendingForError()
			return nil, err
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return recoverInvalidOutput(err)
		}
		if checkpoints != nil || errors.Is(err, context.DeadlineExceeded) {
			return nil, batchImageDeliveryError("result_read", "RESULT_STREAM_READ_FAILED", err)
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrBatchImageIndexParseFailed.WithCause(err)
		}
		return nil, err
	}
	if result.TotalCount == 0 && checkpoints != nil && batchImageJobRequiresUpscale(job) {
		return recoverInvalidOutput(ErrBatchImageIndexNoResultLines)
	}
	// 输出中漏掉的已提交项必须补失败记录，而不是静默消失：
	// 否则用户看不到该项，且只按成功数计费会掩盖 provider 的丢单。
	missingCount := 0
	if len(expected) > 0 {
		missingIDs := make([]string, 0)
		for customID := range expected {
			if _, ok := seen[customID]; !ok {
				missingIDs = append(missingIDs, customID)
			}
		}
		sort.Strings(missingIDs)
		for _, customID := range missingIDs {
			items = append(items, CreateBatchImageItemParams{
				JobID:                job.BatchID,
				CustomID:             customID,
				Status:               BatchImageItemStatusFailed,
				ProviderSourceObject: batchImageOptionalStringPtr(sourceObject),
				ErrorCode:            batchImageStringPtr("PROVIDER_RESULT_MISSING"),
				ErrorMessage:         batchImageStringPtr("provider output did not include a result for this item"),
				IndexedAt:            &now,
			})
			result.FailCount++
			result.TotalCount++
		}
		missingCount = len(missingIDs)
	}
	if result.TotalCount == 0 {
		return nil, ErrBatchImageIndexNoResultLines
	}
	if unknownCount > 0 || missingCount > 0 {
		logger.L().Warn("batch_image.index_reconciled",
			zap.String("batch_id", job.BatchID),
			zap.Int("unknown_custom_ids", unknownCount),
			zap.Int("missing_custom_ids", missingCount),
		)
		if err := i.Repo.AppendBatchImageEvent(ctx, job.BatchID, "index_reconciled", map[string]any{
			"batch_id":           job.BatchID,
			"unknown_custom_ids": unknownCount,
			"missing_custom_ids": missingCount,
		}); err != nil {
			logger.L().Warn("batch_image.index_reconcile_event_failed",
				zap.String("batch_id", job.BatchID),
				zap.Error(err),
			)
		}
	}
	return i.commitItems(ctx, job, items, result)
}

func (i *BatchImageResultIndexer) commitItems(ctx context.Context, job *BatchImageJob, items []CreateBatchImageItemParams, result *BatchImageIndexResult) (*BatchImageIndexResult, error) {
	// A changed/truncated source must never turn an earlier paid final into a
	// failed item. The settlement transaction would then discard its bytes.
	if store, ok := i.Repo.(BatchImageResultCheckpointStore); ok && result.FailCount > 0 && batchImageJobRequiresUpscale(job) {
		finals, err := store.ListBatchImageCheckpointIDs(ctx, job.BatchID, BatchImageCheckpointFinal)
		if err != nil {
			return nil, batchImageDeliveryError("final_checkpoint", "IMAGE_FINAL_CHECKPOINT_READ_FAILED", err)
		}
		matched := 0
		for _, item := range items {
			if _, found := finals[item.CustomID]; found && item.Status == BatchImageItemStatusSuccess {
				matched++
			}
		}
		if matched != len(finals) {
			return nil, ErrBatchImageDeliveryPending
		}
	}
	if err := i.Repo.ReplaceBatchImageItemsForJob(ctx, job.BatchID, items, BatchImageCounts{
		SuccessCount: result.SuccessCount,
		FailCount:    result.FailCount,
	}); err != nil {
		if _, ok := i.Repo.(BatchImageResultCheckpointStore); ok && !errors.Is(err, ErrBatchImageIndexStateConflict) {
			return nil, batchImageDeliveryError("result_index", "RESULT_ITEM_SAVE_FAILED", err)
		}
		return nil, err
	}
	return result, nil
}

func (i *BatchImageResultIndexer) recoverFinalCheckpoints(ctx context.Context, job *BatchImageJob, expected map[string]struct{}, delivery batchImageUpscaleDelivery, allowPartial bool) (*BatchImageIndexResult, error) {
	staged, err := delivery.checkpoints.ListBatchImageCheckpointIDs(ctx, job.BatchID, BatchImageCheckpointFinal)
	if err != nil {
		return nil, batchImageDeliveryError("final_checkpoint", "IMAGE_FINAL_CHECKPOINT_READ_FAILED", err)
	}
	if len(staged) == 0 {
		return nil, nil
	}
	for id := range staged {
		if _, ok := expected[id]; !ok {
			return nil, ErrBatchImageDeliveryPending
		}
	}
	if allowPartial && len(staged) < len(expected) {
		sources, err := delivery.checkpoints.ListBatchImageCheckpointIDs(ctx, job.BatchID, BatchImageCheckpointSource)
		if err != nil {
			return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_READ_FAILED", err)
		}
		for id := range sources {
			if _, done := staged[id]; !done {
				return nil, ErrBatchImageDeliveryPending
			}
		}
	}
	ids := make([]string, 0, len(expected))
	for id := range expected {
		if _, ok := staged[id]; !ok && !allowPartial {
			return nil, nil
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	now := time.Now()
	items := make([]CreateBatchImageItemParams, 0, len(ids))
	for _, id := range ids {
		if _, ok := staged[id]; !ok {
			items = append(items, CreateBatchImageItemParams{JobID: job.BatchID, CustomID: id, Status: BatchImageItemStatusFailed, ErrorCode: batchImageStringPtr("INVALID_PROVIDER_OUTPUT"), IndexedAt: &now})
			continue
		}
		checkpoint, readErr := delivery.checkpoints.GetBatchImageCheckpoint(ctx, job.BatchID, id, BatchImageCheckpointFinal)
		if readErr != nil || checkpoint == nil {
			return nil, batchImageDeliveryError("final_checkpoint", "IMAGE_FINAL_CHECKPOINT_READ_FAILED", readErr)
		}
		if !validBatchImageFinalCheckpoint(checkpoint) {
			clearBytes(checkpoint.Data)
			return nil, ErrBatchImageDeliveryPending
		}
		output, publishErr := delivery.publish(ctx, job, id, checkpoint)
		clearBytes(checkpoint.Data)
		if publishErr != nil {
			return nil, publishErr
		}
		items = append(items, CreateBatchImageItemParams{
			JobID: job.BatchID, CustomID: id, Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: batchImageOptionalStringPtr(batchImageUpscaleMarker),
			SourceByteLength:     batchImagePositiveInt64Ptr(output.sizeBytes),
			MimeType:             batchImageOptionalStringPtr(output.mimeType), FileExtension: batchImageOptionalStringPtr(output.extension),
			ImageCount: output.imageCount, PreviewSize: output.previewSize, IndexedAt: &now,
		})
	}
	return i.commitItems(ctx, job, items, &BatchImageIndexResult{SuccessCount: len(staged), FailCount: len(items) - len(staged), TotalCount: len(items)})
}

// listExpectedCustomIDs 返回该 job 当前 item 表中的全部 custom_id 集合，
// 即提交时预创建（或上一轮索引重建）的完整条目清单，用于与 provider 输出对账。
func (i *BatchImageResultIndexer) listExpectedCustomIDs(ctx context.Context, batchID string) (map[string]struct{}, error) {
	const pageSize = 500
	expected := make(map[string]struct{})
	offset := 0
	for {
		page, err := i.Repo.ListBatchImageItems(ctx, batchID, BatchImageItemFilter{Limit: pageSize, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, item := range page {
			if item != nil {
				expected[item.CustomID] = struct{}{}
			}
		}
		if len(page) < pageSize {
			return expected, nil
		}
		offset += len(page)
	}
}

type ParsedBatchImageResult struct {
	CustomID      string
	Status        string
	MimeType      string
	FileExtension string
	ImageCount    int
	PreviewSize   *BatchImagePreviewSize

	ErrorCode    string
	ErrorMessage string

	SourceLineNumber int
}

func ParseBatchImageResultLine(line []byte, lineNumber int) (*ParsedBatchImageResult, error) {
	var obj map[string]any
	if err := json.Unmarshal(line, &obj); err != nil {
		return nil, ErrBatchImageIndexParseFailed.WithCause(fmt.Errorf("line %d: %w", lineNumber, err))
	}

	customID := batchImageFirstNonEmptyString(
		batchImageMapString(obj, "key"),
		batchImageMapString(obj, "custom_id"),
		batchImageMapString(obj, "customId"),
		batchImageNestedString(obj, "request", "key"),
	)
	if customID == "" {
		return nil, ErrBatchImageIndexParseFailed.WithCause(fmt.Errorf("line %d: missing custom id", lineNumber))
	}

	parsed := &ParsedBatchImageResult{
		CustomID:         customID,
		SourceLineNumber: lineNumber,
	}
	imageCount, mimeType, previewSize := batchImageFindImageParts(obj)
	if imageCount > 0 {
		parsed.Status = BatchImageParsedStatusSucceeded
		parsed.ImageCount = imageCount
		parsed.MimeType = mimeType
		parsed.FileExtension = batchImageFileExtension(mimeType)
		parsed.PreviewSize = previewSize
		return parsed, nil
	}

	if code, message, ok := batchImageFailureFromProviderFields(obj); ok {
		parsed.Status = BatchImageParsedStatusFailed
		parsed.ErrorCode = code
		parsed.ErrorMessage = truncateBatchImageMessage(message, batchImageMaxErrorMessageLength)
		return parsed, nil
	}

	if _, hasResponse := obj["response"]; hasResponse || batchImageHasCandidates(obj) {
		parsed.Status = BatchImageParsedStatusFailed
		parsed.ErrorCode = "EMPTY_IMAGE_OUTPUT"
		parsed.ErrorMessage = "provider response contained no image output"
		return parsed, nil
	}

	parsed.Status = BatchImageParsedStatusFailed
	parsed.ErrorCode = "PROVIDER_ITEM_FAILED"
	parsed.ErrorMessage = "provider result line contained no image output"
	return parsed, nil
}

func batchImageFindImageParts(obj map[string]any) (int, string, *BatchImagePreviewSize) {
	images := batchImageFinalImages(obj)
	if len(images) == 0 {
		return 0, "", nil
	}
	preview := readBatchImagePreviewSize(base64.NewDecoder(base64.StdEncoding, strings.NewReader(images[0].Base64Data)))
	return len(images), images[0].MimeType, preview
}

func batchImageFailureFromProviderFields(obj map[string]any) (string, string, bool) {
	if status, ok := obj["status"].(map[string]any); ok {
		message := batchImageFirstNonEmptyString(batchImageMapString(status, "message"), batchImageMapString(status, "details"))
		code := batchImageFirstNonEmptyString(batchImageMapString(status, "code"), batchImageMapString(status, "status"))
		return batchImageMapFailureCode(code, message), message, true
	}
	if errObj, ok := obj["error"].(map[string]any); ok {
		message := batchImageFirstNonEmptyString(batchImageMapString(errObj, "message"), batchImageMapString(errObj, "details"))
		code := batchImageFirstNonEmptyString(batchImageMapString(errObj, "code"), batchImageMapString(errObj, "status"))
		return batchImageMapFailureCode(code, message), message, true
	}
	return "", "", false
}

func batchImageMapFailureCode(code, message string) string {
	text := strings.ToLower(strings.TrimSpace(code + " " + message))
	switch {
	case strings.Contains(text, "safety"), strings.Contains(text, "policy"), strings.Contains(text, "blocked"), strings.Contains(text, "prohibited"):
		return "SAFETY_BLOCKED"
	case strings.Contains(text, "invalid_argument"), strings.Contains(text, "invalid argument"), strings.Contains(text, "bad request"):
		return "INVALID_ARGUMENT"
	case strings.Contains(text, "quota"), strings.Contains(text, "rate"), strings.Contains(text, "resource_exhausted"), strings.Contains(text, "too many requests"):
		return "PROVIDER_RATE_LIMITED"
	default:
		return "PROVIDER_ITEM_FAILED"
	}
}

func batchImageFileExtension(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	default:
		return ""
	}
}

func batchImageHasCandidates(obj map[string]any) bool {
	if _, ok := obj["candidates"]; ok {
		return true
	}
	_, ok := batchImageNestedAny(obj, "response", "candidates").([]any)
	return ok
}

func batchImageMapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	switch v := m[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatInt(int64(v), 10)
	default:
		return ""
	}
}

func batchImageNestedString(m map[string]any, keys ...string) string {
	if nested, ok := batchImageNestedAny(m, keys...).(string); ok {
		return strings.TrimSpace(nested)
	}
	return ""
}

func batchImageNestedAny(m map[string]any, keys ...string) any {
	var current any = m
	for _, key := range keys {
		cm, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = cm[key]
	}
	return current
}

func firstMap(values ...any) (map[string]any, bool) {
	for _, value := range values {
		if m, ok := value.(map[string]any); ok {
			return m, true
		}
	}
	return nil, false
}

func batchImageFirstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func batchImageDerefString(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func batchImageStringPtr(v string) *string {
	return &v
}

func batchImageOptionalStringPtr(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return &v
}

func truncateBatchImageMessage(message string, limit int) string {
	message = strings.TrimSpace(message)
	if limit <= 0 || len(message) <= limit {
		return message
	}
	return message[:limit]
}
