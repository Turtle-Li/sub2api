package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	batchImageOpenAIManifestVersion   = 1
	batchImageOpenAIInputMaxBytes     = 256 * 1024 * 1024
	batchImageOpenAIResultMaxBytes    = 32 * 1024 * 1024
	batchImageOpenAIMaxItems          = 10000
	batchImageOpenAIContinueDelay     = 250 * time.Millisecond
	batchImageOpenAIAccountBusyDelay  = 2 * time.Second
	batchImageOpenAIItemTimeout       = 20 * time.Minute
	batchImageOpenAIProviderJobPrefix = "openai-images:"
)

var (
	errBatchImageOpenAIAccountBusy           = errors.New("OpenAI image batch account is busy")
	errBatchImageOpenAICancelled             = errors.New("OpenAI image batch was cancelled before the next upstream attempt")
	errBatchImageOpenAIAttemptAlreadyClaimed = errors.New("OpenAI image batch item attempt was already claimed")
)

type openAIImageBatchExecutionContextKey struct{}

func withOpenAIImageBatchExecution(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIImageBatchExecutionContextKey{}, true)
}

func isOpenAIImageBatchExecution(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	value, _ := ctx.Value(openAIImageBatchExecutionContextKey{}).(bool)
	return value
}

type OpenAIImageBatchItemRequest struct {
	BatchID          string
	GroupID          *int64
	StateKey         string
	CustomID         string
	Model            string
	Prompt           string
	ResponseMimeType string
	Quality          string `json:"quality,omitempty"`
	Complexity       string `json:"complexity,omitempty"`
	Background       string `json:"background,omitempty"`
	FrameCount       *int   `json:"frame_count,omitempty"`
	FrameDurationMS  *int   `json:"frame_duration_ms,omitempty"`
	AspectRatio      string
	ImageSize        string
	ReferenceImages  []BatchImageReference
}

func (input BatchImageInput) openAIItemRequest(item BatchImageInputItem) OpenAIImageBatchItemRequest {
	return OpenAIImageBatchItemRequest{
		Model: input.Model, ImageSize: input.ImageSize, AspectRatio: input.AspectRatio,
		ResponseMimeType: input.ResponseMimeType,
		Quality:          input.Quality,
		Complexity:       input.Complexity,
		Background:       input.Background,
		FrameCount:       input.FrameCount,
		FrameDurationMS:  input.FrameDurationMS,
		CustomID:         item.CustomID, Prompt: item.Prompt, ReferenceImages: item.ReferenceImages,
	}
}

func batchImageOpenAIMimeTypes(model string) []string {
	types := []string{"image/png", "image/jpeg", "image/webp"}
	if isGPTImage26Model(model) {
		types = append(types, "image/gif", "image/svg+xml")
	}
	return types
}

func batchImageGenerationOnlyMime(mime string) bool {
	return mime == "image/gif" || mime == "image/svg+xml"
}

// Use the same restrictions before billing, at manifest creation and before forwarding.
func (r *OpenAIImageBatchItemRequest) normalizeOptions(gpt, hasReferences bool) bool {
	r.Quality = strings.ToLower(strings.TrimSpace(r.Quality))
	r.Complexity = strings.ToLower(strings.TrimSpace(r.Complexity))
	r.Background = strings.ToLower(strings.TrimSpace(r.Background))
	rawMime := strings.TrimSpace(r.ResponseMimeType)
	normalizedMime := normalizeBatchImageOutputMime(rawMime)
	if !gpt {
		return r.Quality == "" && r.Complexity == "" && r.Background == "" &&
			r.FrameCount == nil && r.FrameDurationMS == nil && !batchImageGenerationOnlyMime(normalizedMime)
	}
	mime := normalizedMime
	if rawMime == "" {
		mime = "image/png"
	}
	if !slices.Contains(batchImageOpenAIMimeTypes(r.Model), mime) ||
		(batchImageGenerationOnlyMime(mime) && (hasReferences || r.ImageSize != "1K")) {
		return false
	}
	r.ResponseMimeType = mime
	switch r.Quality {
	case "", "auto", "low", "medium", "high":
	case "xhigh", "max":
		if !isGPTImage26Model(r.Model) {
			return false
		}
	default:
		return false
	}
	switch r.Complexity {
	case "":
	case "low", "medium", "high":
		if !isGPTImage26Model(r.Model) && !strings.HasPrefix(strings.ToLower(r.Model), "gpt-image-2.5-") {
			return false
		}
	default:
		return false
	}
	switch r.Background {
	case "", "auto", "opaque":
	case "transparent":
		if mime != "image/png" && mime != "image/webp" {
			return false
		}
	default:
		return false
	}
	if r.FrameCount != nil && (mime != "image/gif" || *r.FrameCount < 2 || *r.FrameCount > 16) {
		return false
	}
	if r.FrameDurationMS != nil && (mime != "image/gif" || *r.FrameDurationMS < 20 || *r.FrameDurationMS > 2000) {
		return false
	}
	return true
}

type OpenAIImageBatchItemResult struct {
	Base64Data string
	MimeType   string
}

// OpenAIImageBatchItemExecutor runs exactly one n=1 image request. The hook is
// invoked after account concurrency admission and immediately before any
// non-idempotent upstream work.
type OpenAIImageBatchItemExecutor interface {
	Execute(
		ctx context.Context,
		account *Account,
		request OpenAIImageBatchItemRequest,
		beforeUpstream func() error,
	) (*OpenAIImageBatchItemResult, error)
}

type resumableImageBatchItemExecutor interface {
	Resume(context.Context, *Account, OpenAIImageBatchItemRequest) (*OpenAIImageBatchItemResult, error)
}

var errImageBatchItemPending = errors.New("image task pending")

type openAIImageBatchManifest struct {
	Version int             `json:"version"`
	Input   BatchImageInput `json:"input"`
}

type OpenAIImagesBatchProvider struct {
	providerName         string
	store                BatchImageProviderObjectStore
	executor             OpenAIImageBatchItemExecutor
	objectPrefix         string
	itemExecutionTimeout time.Duration
	checkpoints          BatchImageResultCheckpointStore
	config               *config.Config
}

func NewOpenAIImagesBatchProvider(store BatchImageProviderObjectStore, executor OpenAIImageBatchItemExecutor, objectPrefix string) *OpenAIImagesBatchProvider {
	return &OpenAIImagesBatchProvider{
		store:                store,
		executor:             executor,
		objectPrefix:         strings.Trim(strings.TrimSpace(objectPrefix), "/"),
		itemExecutionTimeout: batchImageOpenAIItemTimeout,
	}
}

func (p *OpenAIImagesBatchProvider) Name() string {
	if p.providerName != "" {
		return p.providerName
	}
	return BatchImageProviderOpenAI
}

func (p *OpenAIImagesBatchProvider) SupportsAccount(account *Account) bool {
	if account == nil || account.Platform != PlatformOpenAI {
		return false
	}
	if p.Name() == BatchImageProviderWorkBuddy {
		return workBuddyImageAccountReady(account)
	}
	if isImageBridgeProvider(p.Name()) {
		if account.Type != AccountTypeAPIKey || batchImageProviderAPIKey(account) == "" || account.GetCredential("base_url") == "" {
			return false
		}
		if e, ok := p.executor.(*bridgeImageExecutor); ok {
			if p.Name() == BatchImageProviderWan && isGoodPutWanImageAccount(account, GoodPutWanImageModel) {
				return e.goodPutWanImageAvailable()
			}
			if isKieImageProviderAccount(p.Name(), account) {
				return e.kieImageAvailable()
			}
			return e.pythonBridgeAvailable()
		}
		return true
	}
	if p.Name() == BatchImageProviderMuse {
		return account.Type == AccountTypeAPIKey && batchImageProviderAPIKey(account) != "" && strings.TrimSpace(account.GetCredential("base_url")) != ""
	}
	switch account.Type {
	case AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey:
		return true
	default:
		return false
	}
}

func (p *OpenAIImagesBatchProvider) SubmissionAvailable() bool {
	if p != nil && p.Name() == BatchImageProviderWorkBuddy {
		e, ok := p.executor.(*workBuddyImageExecutor)
		if !ok || e.gateway == nil || e.gateway.httpUpstream == nil || e.gateway.concurrencyService == nil {
			return false
		}
	}
	if p != nil && isImageBridgeProvider(p.Name()) {
		e, ok := p.executor.(*bridgeImageExecutor)
		if !ok || !e.available() {
			return false
		}
	}
	if p != nil && p.Name() == BatchImageProviderMuse {
		e, ok := p.executor.(*museImageBatchExecutor)
		if !ok || e.gateway == nil || e.gateway.httpUpstream == nil || e.gateway.concurrencyService == nil {
			return false
		}
	}
	return p != nil && p.store != nil && p.hasSafeObjectPrefix()
}

func (p *OpenAIImagesBatchProvider) Submit(ctx context.Context, job *BatchImageJob, account *Account, input BatchImageInput) (*BatchProviderJob, error) {
	if !p.SupportsAccount(account) {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	if p == nil || p.store == nil || !p.hasSafeObjectPrefix() {
		return nil, ErrBatchImageProviderStorageUnavailable
	}
	if input.BatchID == "" && job != nil {
		input.BatchID = job.BatchID
	}
	if input.Model == "" && job != nil {
		input.Model = job.Model
	}
	if (p.Name() == BatchImageProviderMuse || p.Name() == BatchImageProviderWorkBuddy) && !batchImageAccountSupportsProviderModel(p.Name(), account, input.Model) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	if !isSafeOpenAIImageBatchID(input.BatchID) || !p.supportsModel(input.Model) || len(input.Items) == 0 || len(input.Items) > batchImageOpenAIMaxItems {
		return nil, ErrBatchImageProviderInvalidInput
	}
	native := input.openAIItemRequest(BatchImageInputItem{})
	hasRefs := slices.ContainsFunc(input.Items, func(item BatchImageInputItem) bool { return len(item.ReferenceImages) > 0 })
	isOpenAIProvider := p.Name() == BatchImageProviderOpenAI
	if !native.normalizeOptions(isOpenAIProvider, hasRefs) ||
		(batchImageGenerationOnlyMime(native.ResponseMimeType) && batchImageJobRequiresUpscale(job)) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	input.Quality, input.Complexity, input.Background = native.Quality, native.Complexity, native.Background
	if isOpenAIProvider {
		input.ResponseMimeType = native.ResponseMimeType
	}
	if _, err := batchImageOpenAI1KSizeForAspectRatio(input.AspectRatio); err != nil && !isImageBridgeProvider(p.Name()) {
		return nil, err
	}
	if p.Name() == BatchImageProviderMuse && (input.AspectRatio != "" || (input.ImageSize != "" && input.ImageSize != "1K") || (input.ResponseMimeType != "" && input.ResponseMimeType != "image/png")) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	for _, item := range input.Items {
		if p.Name() == BatchImageProviderWorkBuddy {
			if err := validateWorkBuddyImageRequest(OpenAIImageBatchItemRequest{Model: input.Model, ImageSize: input.ImageSize, AspectRatio: input.AspectRatio, ResponseMimeType: input.ResponseMimeType, ReferenceImages: item.ReferenceImages}); err != nil {
				return nil, err
			}
		}
		if e, ok := p.executor.(*bridgeImageExecutor); ok {
			if !batchImageAccountSupportsProviderModel(p.Name(), account, input.Model) {
				return nil, ErrBatchImageProviderInvalidInput
			}
			if p.Name() == BatchImageProviderWan && isGoodPutWanImageAccount(account, input.Model) && len(item.ReferenceImages) > 0 {
				return nil, ErrBatchImageProviderUnsupportedAccount
			}
			if err := e.validate(OpenAIImageBatchItemRequest{Model: input.Model, Prompt: item.Prompt, ImageSize: input.ImageSize, AspectRatio: input.AspectRatio, ResponseMimeType: input.ResponseMimeType, ReferenceImages: item.ReferenceImages}); err != nil {
				return nil, err
			}
		}
		if p.Name() == BatchImageProviderMuse && len(item.ReferenceImages) > 1 {
			return nil, ErrBatchImageProviderInvalidInput
		}
		if strings.TrimSpace(item.CustomID) == "" || strings.TrimSpace(item.Prompt) == "" {
			return nil, ErrBatchImageProviderInvalidInput
		}
		for _, ref := range item.ReferenceImages {
			if len(ref.Data) == 0 || strings.TrimSpace(ref.FileURI) != "" {
				return nil, ErrBatchImageProviderInvalidInput
			}
		}
	}

	payload, err := json.Marshal(openAIImageBatchManifest{Version: batchImageOpenAIManifestVersion, Input: input})
	if err != nil || len(payload) == 0 || len(payload) > batchImageOpenAIInputMaxBytes {
		return nil, ErrBatchImageProviderInvalidInput.WithCause(err)
	}
	inputKey := p.inputKey(input.BatchID)
	if err := p.store.Put(ctx, inputKey, "application/json", bytes.NewReader(payload), int64(len(payload))); err != nil {
		return nil, ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return &BatchProviderJob{
		ProviderJobName:  batchImageOpenAIProviderJobPrefix + input.BatchID,
		ProviderInputRef: inputKey,
		RawState:         "QUEUED",
	}, nil
}

func (p *OpenAIImagesBatchProvider) Get(ctx context.Context, job *BatchImageJob, account *Account) (*BatchProviderStatus, error) {
	return p.status(ctx, job, account, false)
}

func (p *OpenAIImagesBatchProvider) Advance(ctx context.Context, job *BatchImageJob, account *Account) (*BatchProviderStatus, error) {
	status, err := p.status(ctx, job, account, true)
	var failure *batchImageDeliveryFailure
	if p != nil && p.checkpoints != nil && job != nil && ctx.Err() == nil &&
		errors.Is(err, ErrBatchImageProviderStorageUnavailable) && !errors.As(err, &failure) {
		staged, checkErr := p.checkpoints.ListBatchImageCheckpointIDs(ctx, job.BatchID, BatchImageCheckpointSource)
		if checkErr == nil && len(staged) > 0 {
			return nil, batchImageDeliveryError("provider_archive", "PROVIDER_RESULT_ARCHIVE_RETRY", err)
		}
	}
	return status, err
}

func (p *OpenAIImagesBatchProvider) status(ctx context.Context, job *BatchImageJob, account *Account, advance bool) (*BatchProviderStatus, error) {
	if !p.SupportsAccount(account) {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	if p == nil || p.store == nil || !p.hasSafeObjectPrefix() {
		return nil, ErrBatchImageProviderStorageUnavailable
	}
	batchID, err := batchImageOpenAIJobBatchID(job)
	if err != nil {
		return nil, err
	}
	if batchImageUsesShanghai(job) {
		return batchImageOpenAISucceededStatus(BatchImageShanghaiSourceRef), nil
	}
	if batchImageUsesDirectCheckpoints(job) {
		return batchImageOpenAISucceededStatus(BatchImageDirectCheckpointRef), nil
	}
	shanghai := p.checkpoints != nil && batchImageProviderOutputRef(job) == "" && batchImageShanghaiAdmitsNewJob(p.config, job)
	if shanghai {
		ready, err := p.checkpoints.ListBatchImageCheckpointIDs(ctx, batchID, BatchImageCheckpointSource)
		if err != nil {
			return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_READ_FAILED", err)
		}
		if len(ready) == 1 {
			return batchImageOpenAISucceededStatus(BatchImageShanghaiSourceRef), nil
		}
	}
	outputKey := p.outputKey(batchID)
	if exists, existsErr := p.store.Exists(ctx, outputKey); existsErr != nil {
		return nil, ErrBatchImageProviderStorageUnavailable.WithCause(existsErr)
	} else if exists {
		if cleanupErr := p.cleanupItemObjects(ctx, batchID, job.ItemCount); cleanupErr != nil {
			return nil, cleanupErr
		}
		return batchImageOpenAISucceededStatus(outputKey), nil
	}
	if p.usesDirectCheckpoints(job, shanghai) {
		return p.advanceDirectCheckpoints(ctx, job, batchID, account, advance)
	}
	var staged map[string]struct{}
	if p.checkpoints != nil {
		staged, err = p.checkpoints.ListBatchImageCheckpointIDs(ctx, batchID, BatchImageCheckpointSource)
		if err != nil {
			return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_READ_FAILED", err)
		}
	}
	cancelled, err := p.cancelRequested(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if cancelled && len(staged) == 0 {
		return &BatchProviderStatus{RawState: "CANCELLED", InternalState: BatchProviderStateCancelled, Done: true}, nil
	}

	manifest, err := p.openManifest(ctx, job, batchID)
	if err != nil {
		return nil, err
	}
	for itemIndex, item := range manifest.Input.Items {
		if _, ok := staged[item.CustomID]; ok {
			continue
		}
		resultKey := p.itemResultKey(batchID, itemIndex)
		if exists, existsErr := p.store.Exists(ctx, resultKey); existsErr != nil {
			return nil, ErrBatchImageProviderStorageUnavailable.WithCause(existsErr)
		} else if exists {
			continue
		}

		if cancelled {
			if !advance {
				return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
			}
			// A cancel stops new paid work, not delivery of results already in hand.
			line := batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_BATCH_CANCELLED", "cancelled before a result was available")
			if _, putErr := p.putResultLine(ctx, resultKey, line); putErr != nil {
				return nil, putErr
			}
			continue
		}

		attemptKey := p.itemAttemptKey(batchID, itemIndex)
		previouslyStarted := false
		resumable, canResume := p.executor.(resumableImageBatchItemExecutor)
		if started, startedErr := p.store.Exists(ctx, attemptKey); startedErr != nil {
			return nil, ErrBatchImageProviderStorageUnavailable.WithCause(startedErr)
		} else if started && canResume {
			previouslyStarted = true
		} else if started {
			if !advance {
				return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
			}
			line := batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_ATTEMPT_OUTCOME_UNKNOWN", "the previous upstream attempt ended before its result was durably recorded")
			if _, putErr := p.putResultLine(ctx, resultKey, line); putErr != nil {
				return nil, putErr
			}
			return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
		}

		if !advance {
			return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
		}
		if p.executor == nil {
			return nil, ErrBatchImageProviderSubmitFailed
		}
		if cancelled, cancelErr := p.cancelRequested(ctx, batchID); cancelErr != nil {
			return nil, cancelErr
		} else if cancelled {
			if len(staged) > 0 {
				return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
			}
			return &BatchProviderStatus{RawState: "CANCELLED", InternalState: BatchProviderStateCancelled, Done: true}, nil
		}

		if p.checkpoints != nil && !previouslyStarted && len(staged) == 0 {
			available, capacityErr := p.checkpoints.BatchImageCheckpointCapacityAvailable(ctx)
			if capacityErr != nil {
				return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_UNAVAILABLE", capacityErr)
			}
			if !available {
				return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_BACKLOG", nil)
			}
		}
		started := previouslyStarted
		executionTimeout := p.itemExecutionTimeout
		if executionTimeout <= 0 {
			executionTimeout = batchImageOpenAIItemTimeout
		}
		itemCtx, cancelItem := context.WithTimeout(ctx, executionTimeout)
		execute := p.executor.Execute
		if previouslyStarted {
			execute = func(ctx context.Context, a *Account, r OpenAIImageBatchItemRequest, _ func() error) (*OpenAIImageBatchItemResult, error) {
				return resumable.Resume(ctx, a, r)
			}
		}
		request := manifest.Input.openAIItemRequest(item)
		request.StateKey = attemptKey + ".upstream"
		request.BatchID = batchID
		request.GroupID = batchImageJobFallbackGroupID(job)
		canSubmit := func() error {
			if err := itemCtx.Err(); err != nil {
				return err
			}
			cancelled, cancelErr := p.cancelRequested(itemCtx, batchID)
			if cancelErr != nil {
				return cancelErr
			}
			if cancelled {
				return errBatchImageOpenAICancelled
			}
			return itemCtx.Err()
		}
		var result *OpenAIImageBatchItemResult
		var executeErr error
		for attempt := 0; ; attempt++ {
			result, executeErr = execute(itemCtx, account, request, func() error {
				if err := canSubmit(); err != nil {
					return err
				}
				if attempt > 0 {
					// The original claim stays in place, even during backoff. A
					// replacement worker can reconcile it, but cannot submit.
					slog.InfoContext(itemCtx, "batch_image.upstream_submit_retry", "batch_id", batchID, "provider", p.Name(), "model", request.Model, "retry", attempt)
					return nil
				}
				marker := []byte(time.Now().UTC().Format(time.RFC3339Nano))
				claimed, claimErr := p.store.PutIfAbsent(itemCtx, attemptKey, "text/plain", bytes.NewReader(marker), int64(len(marker)))
				if claimErr != nil {
					return ErrBatchImageProviderStorageUnavailable.WithCause(claimErr)
				}
				if !claimed {
					return errBatchImageOpenAIAttemptAlreadyClaimed
				}
				if err := canSubmit(); err != nil {
					if deleteErr := p.store.Delete(ctx, []string{attemptKey}); deleteErr != nil {
						return ErrBatchImageProviderStorageUnavailable.WithCause(deleteErr)
					}
					return err
				}
				started = true
				return nil
			})
			if !started || previouslyStarted || result != nil {
				break
			}
			delay, retry := batchImageSubmitRetryDelay(itemCtx, attempt, executeErr)
			if !retry {
				break
			}
			if executeErr = sleepWithContext(itemCtx, delay); executeErr != nil {
				break
			}
			if executeErr = canSubmit(); executeErr != nil {
				break
			}
		}
		itemTimedOut := errors.Is(executeErr, context.DeadlineExceeded) && ctx.Err() == nil
		cancelItem()
		if p.checkpoints != nil && executeErr == nil && result != nil {
			line, lineErr := batchImageOpenAISuccessLine(item.CustomID, result)
			if lineErr == nil && len(line) < batchImageOpenAIResultMaxBytes {
				line = append(line, '\n')
				_, stageErr := checkpointBatchImageResult(ctx, p.checkpoints, batchID, item.CustomID, BatchImageCheckpointSource,
					BatchImageResultCheckpoint{Data: line, MimeType: "application/x-ndjson"})
				if stageErr != nil {
					return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_WRITE_FAILED", stageErr)
				}
				if shanghai {
					return batchImageOpenAISucceededStatus(BatchImageShanghaiSourceRef), nil
				}
				return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
			}
		}
		// A parent cancellation means the worker lost its lease or is shutting
		// down. Leave durable state for the new owner to reconcile.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(executeErr, errImageBatchItemPending) {
			return batchImageOpenAIRunningStatus(2 * time.Second), nil
		}
		if errors.Is(executeErr, errBatchImageOpenAIAccountBusy) && !started {
			return batchImageOpenAIRunningStatus(batchImageOpenAIAccountBusyDelay), nil
		}
		if errors.Is(executeErr, errBatchImageOpenAICancelled) {
			if len(staged) > 0 {
				return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
			}
			return &BatchProviderStatus{RawState: "CANCELLED", InternalState: BatchProviderStateCancelled, Done: true}, nil
		}
		if errors.Is(executeErr, errBatchImageOpenAIAttemptAlreadyClaimed) && !started {
			return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
		}
		// Admission/cache failures happen before the durable attempt marker and
		// therefore before any non-idempotent upstream request. Leave the item
		// pending so a healthy worker can retry it instead of cementing a false
		// per-item failure.
		if executeErr != nil && !started {
			return nil, executeErr
		}
		var line []byte
		if itemTimedOut {
			line = batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_ITEM_TIMEOUT", "the upstream image request exceeded its per-item execution deadline")
		} else if executeErr != nil {
			line = batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_ITEM_FAILED", sanitizeBatchImagePublicMessage(executeErr.Error()))
		} else {
			line, err = batchImageOpenAISuccessLine(item.CustomID, result)
			if err != nil {
				line = batchImageOpenAIFailureLine(item.CustomID, "EMPTY_IMAGE_OUTPUT", "OpenAI Images returned no usable image output")
			}
		}
		if _, putErr := p.putResultLine(ctx, resultKey, line); putErr != nil {
			return nil, putErr
		}
		return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
	}

	if err := p.combineResults(ctx, batchID, manifest.Input.Items, outputKey, staged); err != nil {
		return nil, err
	}
	if err := p.cleanupItemObjects(ctx, batchID, len(manifest.Input.Items)); err != nil {
		return nil, err
	}
	return batchImageOpenAISucceededStatus(outputKey), nil
}

func (p *OpenAIImagesBatchProvider) Cancel(ctx context.Context, job *BatchImageJob, account *Account) error {
	if !p.SupportsAccount(account) {
		return ErrBatchImageProviderUnsupportedAccount
	}
	return p.PersistCancelIntent(ctx, job)
}

func (p *OpenAIImagesBatchProvider) PersistCancelIntent(ctx context.Context, job *BatchImageJob) error {
	if p == nil || p.store == nil || !p.hasSafeObjectPrefix() {
		return ErrBatchImageProviderStorageUnavailable
	}
	batchID, err := batchImageOpenAIJobBatchID(job)
	if err != nil {
		return err
	}
	marker := []byte(time.Now().UTC().Format(time.RFC3339Nano))
	if err := p.store.Put(ctx, p.cancelKey(batchID), "text/plain", bytes.NewReader(marker), int64(len(marker))); err != nil {
		return ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return nil
}

func (p *OpenAIImagesBatchProvider) cancelRequested(ctx context.Context, batchID string) (bool, error) {
	cancelled, err := p.store.Exists(ctx, p.cancelKey(batchID))
	if err != nil {
		return false, ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return cancelled, nil
}

func (p *OpenAIImagesBatchProvider) OpenResult(ctx context.Context, job *BatchImageJob, account *Account) (io.ReadCloser, string, error) {
	if !p.SupportsAccount(account) {
		return nil, "", ErrBatchImageProviderUnsupportedAccount
	}
	if p == nil || p.store == nil || !p.hasSafeObjectPrefix() {
		return nil, "", ErrBatchImageProviderStorageUnavailable
	}
	ref := batchImageProviderOutputRef(job)
	if ref == "" || ref == BatchImageShanghaiSourceRef || ref == BatchImageShanghaiAckedRef || ref == BatchImageDirectCheckpointRef {
		return nil, "", ErrBatchImageProviderMissingResultRef
	}
	body, _, contentType, err := p.store.Open(ctx, ref)
	if err != nil {
		return nil, "", ErrBatchImageProviderMissingResultRef.WithCause(err)
	}
	return body, contentType, nil
}

func (p *OpenAIImagesBatchProvider) Cleanup(ctx context.Context, job *BatchImageJob, account *Account, target CleanupTarget) error {
	if account != nil && !p.SupportsAccount(account) {
		return ErrBatchImageProviderUnsupportedAccount
	}
	return p.CleanupWithoutAccount(ctx, job, target)
}

func (p *OpenAIImagesBatchProvider) CleanupWithoutAccount(ctx context.Context, job *BatchImageJob, target CleanupTarget) error {
	if p == nil || p.store == nil || !p.hasSafeObjectPrefix() {
		return ErrBatchImageProviderStorageUnavailable
	}
	batchID, err := batchImageOpenAICleanupBatchID(job)
	if err != nil {
		return err
	}
	keys := make([]string, 0, 3)
	switch target {
	case CleanupTargetInput:
		keys = append(keys, p.inputKey(batchID), p.cancelKey(batchID))
	case CleanupTargetOutput:
		keys = append(keys, p.outputKey(batchID))
	case CleanupTargetAll:
		keys = append(keys, p.inputKey(batchID), p.outputKey(batchID), p.cancelKey(batchID))
	default:
		return ErrUnsupportedCleanupTarget
	}
	if err := p.cleanupItemObjects(ctx, batchID, job.ItemCount); err != nil {
		return err
	}
	if err := p.store.Delete(ctx, keys); err != nil {
		return ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return nil
}

func (p *OpenAIImagesBatchProvider) openManifest(ctx context.Context, job *BatchImageJob, batchID string) (*openAIImageBatchManifest, error) {
	ref := batchImageProviderInputRef(job)
	if ref == "" {
		ref = p.inputKey(batchID)
	}
	body, size, _, err := p.store.Open(ctx, ref)
	if err != nil {
		return nil, ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	defer func() { _ = body.Close() }()
	if size <= 0 || size > batchImageOpenAIInputMaxBytes {
		return nil, ErrBatchImageProviderInvalidInput
	}
	payload, err := io.ReadAll(io.LimitReader(body, batchImageOpenAIInputMaxBytes+1))
	if err != nil || len(payload) == 0 || len(payload) > batchImageOpenAIInputMaxBytes {
		return nil, ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	var manifest openAIImageBatchManifest
	if err := json.Unmarshal(payload, &manifest); err != nil || manifest.Version != batchImageOpenAIManifestVersion || manifest.Input.BatchID != batchID {
		return nil, ErrBatchImageProviderInvalidInput.WithCause(err)
	}
	return &manifest, nil
}

func (p *OpenAIImagesBatchProvider) putResultLine(ctx context.Context, key string, line []byte) (bool, error) {
	line = append(bytes.TrimSpace(line), '\n')
	if len(line) <= 1 || len(line) > batchImageOpenAIResultMaxBytes {
		return false, ErrBatchImageProviderInvalidInput
	}
	var err error
	// Retain completed bytes while retrying only the conditional result write.
	// The upstream-attempt claim and generation call must never be replayed.
	for attempt := range 3 {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		var created bool
		created, err = p.store.PutIfAbsent(ctx, key, "application/x-ndjson", bytes.NewReader(line), int64(len(line)))
		if err == nil {
			return created, nil
		}
		if attempt == 2 {
			break
		}
		timer := time.NewTimer(250 * time.Millisecond * time.Duration(1<<attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, ctx.Err()
		case <-timer.C:
		}
	}
	return false, ErrBatchImageProviderStorageUnavailable.WithCause(err)
}

func (p *OpenAIImagesBatchProvider) combineResults(ctx context.Context, batchID string, items []BatchImageInputItem, outputKey string, staged map[string]struct{}) error {
	// COS requires a seekable body for signing and retries. This private spool
	// is disposable: the committed DB lines and legacy item objects stay intact.
	temporary, err := os.CreateTemp("", "sub2api-openai-batch-results-*")
	if err != nil {
		return ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporary.Name())
	}()
	var totalSize int64
	for itemIndex, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := staged[item.CustomID]; ok {
			checkpoint, readErr := p.checkpoints.GetBatchImageCheckpoint(ctx, batchID, item.CustomID, BatchImageCheckpointSource)
			if readErr != nil || checkpoint == nil {
				return batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_READ_FAILED", readErr)
			}
			written, writeErr := temporary.Write(checkpoint.Data)
			if writeErr != nil {
				return ErrBatchImageProviderStorageUnavailable.WithCause(writeErr)
			}
			totalSize += int64(written)
			continue
		}
		body, size, _, openErr := p.store.Open(ctx, p.itemResultKey(batchID, itemIndex))
		if openErr != nil {
			return ErrBatchImageProviderStorageUnavailable.WithCause(openErr)
		}
		if size <= 0 || size > batchImageOpenAIResultMaxBytes {
			_ = body.Close()
			return ErrBatchImageProviderInvalidInput
		}
		copied, copyErr := io.Copy(temporary, io.LimitReader(body, size+1))
		closeErr := body.Close()
		if copyErr != nil || closeErr != nil || copied != size {
			return ErrBatchImageProviderStorageUnavailable.WithCause(errors.Join(copyErr, closeErr, io.ErrUnexpectedEOF))
		}
		totalSize += copied
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		return ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	if err := p.store.Put(ctx, outputKey, "application/x-ndjson", temporary, totalSize); err != nil {
		return ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return nil
}

func (p *OpenAIImagesBatchProvider) cleanupItemObjects(ctx context.Context, batchID string, itemCount int) error {
	if itemCount < 1 || itemCount > batchImageOpenAIMaxItems {
		return ErrBatchImageProviderInvalidInput
	}
	keys := make([]string, 0, itemCount*2)
	for itemIndex := 0; itemIndex < itemCount; itemIndex++ {
		keys = append(keys,
			p.itemAttemptKey(batchID, itemIndex),
			p.itemAttemptKey(batchID, itemIndex)+".upstream",
			p.itemResultKey(batchID, itemIndex),
		)
	}
	if err := p.store.Delete(ctx, keys); err != nil {
		return ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return nil
}

func (p *OpenAIImagesBatchProvider) hasSafeObjectPrefix() bool {
	return p != nil && p.objectPrefix != "" && !strings.Contains(p.objectPrefix, "..")
}

func batchImageOpenAIJobBatchID(job *BatchImageJob) (string, error) {
	if job == nil || !isSafeOpenAIImageBatchID(job.BatchID) {
		return "", ErrBatchImageProviderMissingJobName
	}
	jobName := batchImageProviderJobName(job)
	if jobName != batchImageOpenAIProviderJobPrefix+job.BatchID {
		return "", ErrBatchImageProviderMissingJobName
	}
	return job.BatchID, nil
}

func batchImageOpenAICleanupBatchID(job *BatchImageJob) (string, error) {
	if job == nil || (job.Provider != BatchImageProviderOpenAI && job.Provider != BatchImageProviderMuse && job.Provider != BatchImageProviderWorkBuddy && !isImageBridgeProvider(job.Provider)) || !isSafeOpenAIImageBatchID(job.BatchID) {
		return "", ErrBatchImageProviderMissingJobName
	}
	jobName := batchImageProviderJobName(job)
	if jobName == "" {
		// OpenAI input keys are deterministic from the public batch ID. This
		// permits retention cleanup after a crash between manifest upload and
		// persisting provider_job_name, without granting ListBucket permission.
		return job.BatchID, nil
	}
	if jobName != batchImageOpenAIProviderJobPrefix+job.BatchID {
		return "", ErrBatchImageProviderUnsafeCleanupPath
	}
	return job.BatchID, nil
}

func isSafeOpenAIImageBatchID(batchID string) bool {
	batchID = strings.TrimSpace(batchID)
	if !strings.HasPrefix(batchID, "imgbatch_") || len(batchID) > 64 || len(batchID) == len("imgbatch_") {
		return false
	}
	for _, char := range batchID {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '_', char == '-':
		default:
			return false
		}
	}
	return true
}

func batchImageOpenAIRunningStatus(delay time.Duration) *BatchProviderStatus {
	return &BatchProviderStatus{
		RawState:              "RUNNING",
		InternalState:         BatchProviderStateRunning,
		SuggestedRequeueAfter: delay,
	}
}

func batchImageOpenAISucceededStatus(outputKey string) *BatchProviderStatus {
	return &BatchProviderStatus{
		RawState:          "SUCCEEDED",
		InternalState:     BatchProviderStateSucceeded,
		Done:              true,
		ProviderOutputRef: outputKey,
	}
}

func batchImageOpenAISuccessLine(customID string, result *OpenAIImageBatchItemResult) ([]byte, error) {
	if result == nil || strings.TrimSpace(result.Base64Data) == "" {
		return nil, errors.New("missing image output")
	}
	mimeType := normalizeBatchImageOutputMime(result.MimeType)
	if mimeType == "" {
		mimeType = "image/png"
	}
	return json.Marshal(map[string]any{
		"key": customID,
		"response": map[string]any{"candidates": []any{map[string]any{
			"content": map[string]any{"parts": []any{map[string]any{
				"inlineData": map[string]any{"mimeType": mimeType, "data": strings.TrimSpace(result.Base64Data)},
			}}},
		}}},
	})
}

func batchImageOpenAIFailureLine(customID, code, message string) []byte {
	line, _ := json.Marshal(map[string]any{
		"key": customID,
		"error": map[string]any{
			"code":    truncateBatchImageMessage(strings.TrimSpace(code), 80),
			"message": truncateBatchImageMessage(sanitizeBatchImagePublicMessage(message), batchImageMaxErrorMessageLength),
		},
	})
	return line
}

func (p *OpenAIImagesBatchProvider) inputKey(batchID string) string {
	return p.baseKey(batchID) + "/input/manifest.json"
}

func (p *OpenAIImagesBatchProvider) outputKey(batchID string) string {
	return p.baseKey(batchID) + "/output/results.jsonl"
}

func (p *OpenAIImagesBatchProvider) cancelKey(batchID string) string {
	return p.baseKey(batchID) + "/control/cancelled"
}

func (p *OpenAIImagesBatchProvider) itemAttemptKey(batchID string, itemIndex int) string {
	return fmt.Sprintf("%s/items/%06d.started", p.baseKey(batchID), itemIndex)
}

func (p *OpenAIImagesBatchProvider) itemResultKey(batchID string, itemIndex int) string {
	return fmt.Sprintf("%s/items/%06d.jsonl", p.baseKey(batchID), itemIndex)
}

func (p *OpenAIImagesBatchProvider) baseKey(batchID string) string {
	return path.Join(p.objectPrefix, "provider", "openai", strings.TrimSpace(batchID))
}

type GatewayOpenAIImageBatchItemExecutor struct {
	Gateway *OpenAIGatewayService
}

func (e *GatewayOpenAIImageBatchItemExecutor) Execute(
	ctx context.Context,
	account *Account,
	request OpenAIImageBatchItemRequest,
	beforeUpstream func() error,
) (*OpenAIImageBatchItemResult, error) {
	if e == nil || e.Gateway == nil || account == nil {
		return nil, errors.New("OpenAI image batch executor is not configured")
	}
	if !isOpenAIImageBatchMappedModel(request.Model, account.GetMappedModel(request.Model)) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	// A queued account may have changed tiers since submission. Re-select before
	// claiming the attempt, without interpreting a local mismatch as an HTTP failure.
	if !supportsBatchImageSourceSize(account, request.AspectRatio) {
		candidates := e.fallbackOpenAIImageAccounts(ctx, request.GroupID, account.ID, request.Model, request.AspectRatio)
		if len(candidates) == 0 {
			return nil, ErrBatchImageNoAccountAvailable
		}
		account = &candidates[0]
	}
	triedIDs := map[int64]struct{}{account.ID: {}}
	lastTriedAccount := account
	result, recorderCode, recorderBody, err := e.executeSingleAccount(ctx, account, request, beforeUpstream)
	if err == nil {
		return result, nil
	}
	if errors.Is(err, errBatchImageOpenAIAccountBusy) {
		// Only spill over across accounts within the same priority tier when the
		// primary account's concurrency slots are full (beforeUpstream has not
		// run yet). Higher-priority tiers (e.g. a free community relay) still
		// wait rather than prematurely spending paid tiers.
		sameTierCandidates := e.fallbackOpenAIImageAccounts(ctx, request.GroupID, account.ID, request.Model, request.AspectRatio)
		for i := range sameTierCandidates {
			if ctx.Err() != nil {
				break
			}
			candidate := sameTierCandidates[i]
			if !sameOpenAIBatchImageTier(*account, candidate, request.Model) {
				continue
			}
			triedIDs[candidate.ID] = struct{}{}
			fbRes, fbCode, fbBody, fbErr := e.executeSingleAccount(ctx, &candidate, request, beforeUpstream)
			if fbErr == nil {
				return fbRes, nil
			}
			if errors.Is(fbErr, errBatchImageOpenAIAccountBusy) {
				continue
			}
			lastTriedAccount = &candidate
			recorderCode, recorderBody, err = fbCode, fbBody, fbErr
			break
		}
		if errors.Is(err, errBatchImageOpenAIAccountBusy) {
			return nil, err
		}
	}
	if !isOpenAIImageAccountFailoverEligible(lastTriedAccount, err, recorderCode, recorderBody) {
		return nil, err
	}
	slog.WarnContext(ctx, "batch_image.openai_account_fallback_triggered",
		"batch_id", request.BatchID,
		"model", request.Model,
		"primary_account_id", lastTriedAccount.ID,
		"third_party_relay", isOpenAIImageThirdPartyRelayAccount(lastTriedAccount),
		"upstream_status", openAIImageFailoverStatusCode(err, recorderCode),
	)
	// When the primary account (e.g. a daily free-quota relay like rainflow)
	// deterministically rejects the request before producing an image (401/402/
	// 403/404/405/429, 400 model_not_found/unsupported_size, insufficient_balance,
	// pre-connect unreachable, or explicit unavailable/overloaded 408/502/503;
	// plus 502/503/504/520-524 gateway failures on third-party relays), fail over
	// within the same group/wallet pool across all remaining schedulable
	// accounts in priority order (free relay -> gifted API key -> all remaining
	// subscription accounts), keeping paid_fallback isolated.
	candidates := e.fallbackOpenAIImageAccounts(ctx, request.GroupID, account.ID, request.Model, request.AspectRatio)
	if len(candidates) == 0 {
		return nil, err
	}
	const maxFallbackAttempts = 16
	attempted := 0
	for i := range candidates {
		if ctx.Err() != nil || attempted >= maxFallbackAttempts {
			break
		}
		candidate := candidates[i]
		if _, alreadyTried := triedIDs[candidate.ID]; alreadyTried {
			continue
		}
		triedIDs[candidate.ID] = struct{}{}
		fallbackRes, fbCode, fbBody, fbErr := e.executeSingleAccount(ctx, &candidate, request, nil)
		if fbErr == nil {
			slog.InfoContext(ctx, "batch_image.openai_account_fallback_succeeded",
				"batch_id", request.BatchID,
				"model", request.Model,
				"primary_account_id", lastTriedAccount.ID,
				"fallback_account_id", candidate.ID,
			)
			return fallbackRes, nil
		}
		if errors.Is(fbErr, errBatchImageOpenAIAccountBusy) {
			continue
		}
		attempted++
		if !isOpenAIImageAccountFailoverEligible(&candidate, fbErr, fbCode, fbBody) {
			return nil, fbErr
		}
	}
	return nil, err
}

func (e *GatewayOpenAIImageBatchItemExecutor) executeSingleAccount(
	ctx context.Context,
	account *Account,
	request OpenAIImageBatchItemRequest,
	beforeUpstream func() error,
) (*OpenAIImageBatchItemResult, int, []byte, error) {
	body, parsed, err := buildOpenAIImageBatchItemPayload(request, account.Type)
	if err != nil {
		return nil, 0, nil, err
	}
	if !account.SupportsOpenAIImageSizeTier(parsed.SizeTier) {
		return nil, 0, nil, ErrBatchImageNoAccountAvailable
	}
	slot, err := e.Gateway.tryAcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil {
		return nil, 0, nil, err
	}
	if slot == nil || !slot.Acquired {
		return nil, 0, nil, errBatchImageOpenAIAccountBusy
	}
	if slot.ReleaseFunc != nil {
		defer slot.ReleaseFunc()
	}
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	executionCtx := withOpenAIImageBatchExecution(WithOpenAIImagesEndpoint(WithOpenAIImageGenerationIntent(ctx)))
	httpRequest, err := http.NewRequestWithContext(executionCtx, http.MethodPost, parsed.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, nil, err
	}
	httpRequest.Header.Set("Content-Type", parsed.ContentType)
	ginContext.Request = httpRequest
	if beforeUpstream != nil {
		if err := beforeUpstream(); err != nil {
			return nil, 0, nil, err
		}
	}

	forwarded, err := e.Gateway.ForwardImages(executionCtx, ginContext, account, body, parsed, "")
	respBytes := recorder.Body.Bytes()
	if err != nil {
		return nil, recorder.Code, respBytes, err
	}
	if forwarded == nil || forwarded.ImageCount < 1 || recorder.Code >= http.StatusBadRequest {
		return nil, recorder.Code, respBytes, errors.New("OpenAI Images returned no image output")
	}
	res, err := parseOpenAIImageBatchItemResponse(respBytes, request.ResponseMimeType)
	return res, recorder.Code, respBytes, err
}

func openAIImageBodyHasResultMarker(body []byte) bool {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return false
	}
	return gjson.GetBytes(body, "data").Exists() ||
		gjson.GetBytes(body, "output").Exists() ||
		gjson.GetBytes(body, "task_id").Exists()
}

func isOpenAIImageExplicitPreExecutionRejectionBody(status int, body []byte) bool {
	if len(bytes.TrimSpace(body)) == 0 || openAIImageBodyHasResultMarker(body) || isOpenAIImageSafetyRefusal(body) {
		return false
	}
	if gjson.ValidBytes(body) {
		errType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "error.type").String()))
		if errType == "" {
			errType = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "type").String()))
		}
		switch errType {
		case "rate_limit_error", "service_unavailable_error", "upstream_unavailable":
			return true
		}
		errCode := strings.ToLower(strings.TrimSpace(extractUpstreamErrorCode(body)))
		switch errCode {
		case "rate_limit_exceeded", "slow_down", "server_is_overloaded",
			"upstream_unavailable", "service_unavailable", "no_available_accounts",
			"insufficient_quota", "model_not_found":
			return true
		}
	}
	msg := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	if msg == "" && !gjson.ValidBytes(body) {
		raw := bytes.TrimSpace(body)
		if len(raw) > 512 {
			raw = raw[:512]
		}
		msg = strings.ToLower(string(raw))
	}
	if msg == "" {
		return false
	}
	switch status {
	case http.StatusServiceUnavailable:
		for _, marker := range []string{
			"overloaded", "no available", "too many requests", "rate limit", "rate_limit",
			"temporarily unavailable", "service unavailable", "upstream unavailable",
			"capacity", "channel unavailable", "无可用",
		} {
			if strings.Contains(msg, marker) {
				return true
			}
		}
	case http.StatusRequestTimeout:
		for _, marker := range []string{
			"throttled", "rate limit", "rate_limit", "too many requests",
			"overloaded", "no available", "channel unavailable", "无可用",
		} {
			if strings.Contains(msg, marker) {
				return true
			}
		}
	}
	return false
}

const openAIImagesIncompleteErrorBodyHeader = "X-Sub2API-Incomplete-Error-Body"

// shouldFailoverOpenAIImageHTTPResponse enforces image-specific anti-double-charge
// failover rules directly on raw upstream HTTP responses (shared by sync and batch).
func (s *OpenAIGatewayService) shouldFailoverOpenAIImageHTTPResponse(
	account *Account,
	statusCode int,
	upstreamMsg string,
	respBody []byte,
	completeBody bool,
) bool {
	if !completeBody || openAIImageBodyHasResultMarker(respBody) || isOpenAIImageSafetyRefusal(respBody) {
		return false
	}
	if isOpenAIImagesInsufficientBalance(respBody) {
		return true
	}
	if isOpenAIHTTPUpstreamAccessStateError(statusCode, upstreamMsg, respBody) {
		return true
	}
	if isOpenAIRequestBodyTooLargeError(statusCode, upstreamMsg, respBody) {
		return true
	}
	switch statusCode {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
		http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusTooManyRequests:
		return true
	case http.StatusBadRequest:
		if s != nil && s.accountRepo != nil && account != nil {
			if account.IsOpenAICompatible() && isOpenAICompatibleModelNotFound400(respBody) {
				return true
			}
			if account.Type == AccountTypeAPIKey && isOpenAIImageUnsupportedSize400(respBody) {
				return true
			}
		}
		return false
	case http.StatusRequestTimeout, http.StatusServiceUnavailable:
		if isOpenAIImageExplicitPreExecutionRejectionBody(statusCode, respBody) {
			return true
		}
	}
	// Third-party/community relays (non-official endpoints) may fail over on real,
	// complete gateway error responses (408/502/503/504/520-524) when no result
	// marker or safety refusal is present. Official OpenAI endpoints must never
	// blindly replay on ambiguous 5xx/524 responses.
	if s != nil && s.accountRepo != nil && isOpenAIImageThirdPartyRelayAccount(account) &&
		isOpenAIImageRelayGatewayFailoverStatus(statusCode) {
		return true
	}
	return false
}

// IsOpenAIImageFailoverAllowed is the shared replay-safety gate enforced by both
// the synchronous /v1/images/* handler and the async batch image executor before
// any same-account retry or cross-account failover.
func IsOpenAIImageFailoverAllowed(account *Account, failover *UpstreamFailoverError) bool {
	if failover == nil {
		return false
	}
	if failover.ResponseHeaders != nil && failover.ResponseHeaders.Get(openAIImagesIncompleteErrorBodyHeader) == "1" {
		return false
	}
	if openAIImageBodyHasResultMarker(failover.ResponseBody) || isOpenAIImageSafetyRefusal(failover.ResponseBody) {
		return false
	}
	if failover.Reason == openAITransportReachabilityReason || failover.Reason == openAITransportProxyAuthReason {
		return true
	}
	// Synthetic mid-request transport errors (e.g. io.ErrUnexpectedEOF) are ambiguous.
	if bytes.Equal(failover.ResponseBody, openAITransportFailoverBody) {
		return false
	}
	// OAuth SSE stream-level server_error / empty-output frames (before any output)
	// remain eligible for subscription account failover, never for official pay-per-image API keys.
	if failover.StreamFailedFrame != nil || failover.Reason == openAIImagesOAuthStreamFailoverReason {
		return account != nil && account.IsOpenAIOAuthLike()
	}
	if failover.HiddenUpstreamBalance || isOpenAIImagesInsufficientBalance(failover.ResponseBody) {
		return true
	}
	switch failover.StatusCode {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
		http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge,
		http.StatusTooManyRequests:
		return true
	case http.StatusBadRequest:
		return isOpenAICompatibleModelNotFound400(failover.ResponseBody) || isOpenAIImageUnsupportedSize400(failover.ResponseBody)
	case http.StatusRequestTimeout, http.StatusServiceUnavailable:
		if isOpenAIImageExplicitPreExecutionRejectionBody(failover.StatusCode, failover.ResponseBody) {
			return true
		}
	}
	if isOpenAIImageThirdPartyRelayAccount(account) && isOpenAIImageRelayGatewayFailoverStatus(failover.StatusCode) {
		return true
	}
	return false
}

// isOpenAIImageThirdPartyRelayAccount reports whether an OpenAI API-key account
// targets a non-official third-party/community relay base_url rather than direct
// OpenAI/ChatGPT/Azure official endpoints.
func isOpenAIImageThirdPartyRelayAccount(account *Account) bool {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return false
	}
	rawBaseURL := strings.TrimSpace(account.GetCredential("base_url"))
	if rawBaseURL == "" {
		return false
	}
	u, err := url.Parse(rawBaseURL)
	if err != nil || u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	if host == "api.openai.com" || strings.HasSuffix(host, ".openai.com") ||
		host == "chatgpt.com" || strings.HasSuffix(host, ".chatgpt.com") ||
		strings.HasSuffix(host, ".openai.azure.com") {
		return false
	}
	return true
}

func isOpenAIImageRelayGatewayFailoverStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusRequestTimeout,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
		520, 521, 522, 523, 524:
		return true
	default:
		return false
	}
}

func openAIImageFailoverStatusCode(err error, recorderCode int) int {
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) && failover.StatusCode > 0 {
		return failover.StatusCode
	}
	return recorderCode
}

func isOpenAIImageAccountFailoverEligible(account *Account, err error, recorderCode int, recorderBody []byte) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errBatchImageOpenAIAccountBusy) {
		return false
	}
	if openAIImageBodyHasResultMarker(recorderBody) || isOpenAIImageSafetyRefusal(recorderBody) {
		return false
	}
	var rejection *batchImageTemporarySubmitRejection
	if errors.As(err, &rejection) {
		return true
	}
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) {
		return IsOpenAIImageFailoverAllowed(account, failover)
	}
	var upErr *OpenAIImagesUpstreamError
	if errors.As(err, &upErr) {
		if upErr.NonReplayable || upErr.HasResultMarker || upErr.SafetyRefusal || !upErr.UpstreamResponseComplete || upErr.FromPassthroughRule || upErr.RawUpstreamStatusCode <= 0 {
			return false
		}
		switch upErr.RawUpstreamStatusCode {
		case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
			http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge,
			http.StatusTooManyRequests:
			return len(recorderBody) > 0
		case http.StatusBadRequest:
			return isOpenAICompatibleModelNotFound400(recorderBody) || isOpenAIImageUnsupportedSize400(recorderBody)
		}
		if isOpenAIImageThirdPartyRelayAccount(account) && isOpenAIImageRelayGatewayFailoverStatus(upErr.RawUpstreamStatusCode) {
			return true
		}
		return false
	}
	return isDeterministicOpenAIImageAccountRejection(err, recorderCode, recorderBody)
}

func isDeterministicOpenAIImageAccountRejection(err error, recorderCode int, recorderBody []byte) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errBatchImageOpenAIAccountBusy) {
		return false
	}
	if openAIImageBodyHasResultMarker(recorderBody) || isOpenAIImageSafetyRefusal(recorderBody) {
		return false
	}
	var rejection *batchImageTemporarySubmitRejection
	if errors.As(err, &rejection) {
		return true
	}
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) {
		return IsOpenAIImageFailoverAllowed(nil, failover)
	}
	switch recorderCode {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
		http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusTooManyRequests:
		return len(recorderBody) > 0
	case http.StatusBadRequest:
		return isOpenAICompatibleModelNotFound400(recorderBody) || isOpenAIImageUnsupportedSize400(recorderBody)
	}
	return false
}

var (
	openAIBatchImageSelectCursor   atomic.Uint64
	openAIBatchImageFallbackCursor atomic.Uint64
)

func openAIBatchImageHasExplicitModelMapping(account Account, model string) bool {
	model = strings.TrimSpace(model)
	if model == "" {
		return false
	}
	mapping := account.GetModelMapping()
	return len(mapping) > 0 && mappingSupportsRequestedModel(mapping, model)
}

func sameOpenAIBatchImageTier(a, b Account, model string) bool {
	return (a.Type == AccountTypeAPIKey) == (b.Type == AccountTypeAPIKey) &&
		a.Priority == b.Priority &&
		openAIBatchImageHasExplicitModelMapping(a, model) == openAIBatchImageHasExplicitModelMapping(b, model)
}

// compareOpenAIBatchImageAccountOrder aligns batch/Studio/CLI OpenAI image
// ordering with real-time gateway scheduling: API-Key accounts run first in
// ascending Priority order (e.g. free community relay -> gifted API key ->
// subscription relay API keys), followed by remaining OAuth/subscription
// accounts in ascending Priority order.
func compareOpenAIBatchImageAccountOrder(a, b Account, model string) int {
	aAPIKey := a.Type == AccountTypeAPIKey
	bAPIKey := b.Type == AccountTypeAPIKey
	if aAPIKey != bAPIKey {
		if aAPIKey {
			return -1
		}
		return 1
	}
	if a.Priority != b.Priority {
		if a.Priority < b.Priority {
			return -1
		}
		return 1
	}
	aMapped := openAIBatchImageHasExplicitModelMapping(a, model)
	bMapped := openAIBatchImageHasExplicitModelMapping(b, model)
	if aMapped != bMapped {
		if aMapped {
			return -1
		}
		return 1
	}
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}

// pickOpenAIBatchImageTopTierAccount returns the sole highest-tier account
// deterministically when only one exists, or round-robins across all accounts
// sharing the top available tier (e.g. all remaining subscription accounts).
func pickOpenAIBatchImageTopTierAccount(eligible []Account, model string) Account {
	if len(eligible) <= 1 {
		return eligible[0]
	}
	tierEnd := 1
	for tierEnd < len(eligible) && sameOpenAIBatchImageTier(eligible[0], eligible[tierEnd], model) {
		tierEnd++
	}
	if tierEnd == 1 {
		return eligible[0]
	}
	idx := int((openAIBatchImageSelectCursor.Add(1) - 1) % uint64(tierEnd))
	return eligible[idx]
}

// rotateOpenAIBatchImageAccountTiers keeps strict tier precedence while
// distributing fallback attempts across accounts within the same tier.
func rotateOpenAIBatchImageAccountTiers(accounts []Account, model string) {
	if len(accounts) <= 1 {
		return
	}
	cursor := openAIBatchImageFallbackCursor.Add(1) - 1
	for start := 0; start < len(accounts); {
		end := start + 1
		for end < len(accounts) && sameOpenAIBatchImageTier(accounts[start], accounts[end], model) {
			end++
		}
		tierLen := end - start
		if tierLen > 1 {
			shift := int(cursor % uint64(tierLen))
			if shift > 0 {
				tier := accounts[start:end]
				rotated := make([]Account, tierLen)
				copy(rotated, tier[shift:])
				copy(rotated[tierLen-shift:], tier[:shift])
				copy(tier, rotated)
			}
		}
		start = end
	}
}

func batchImageJobFallbackGroupID(job *BatchImageJob) *int64 {
	if job == nil {
		return nil
	}
	for _, candidate := range []*int64{job.ExecutionGroupID, job.StudioGroupID, job.EntryGroupID} {
		if candidate != nil && *candidate > 0 {
			return candidate
		}
	}
	return nil
}

func (e *GatewayOpenAIImageBatchItemExecutor) fallbackOpenAIImageAccounts(
	ctx context.Context,
	groupID *int64,
	excludeAccountID int64,
	model, aspectRatio string,
) []Account {
	if e == nil || e.Gateway == nil || e.Gateway.accountRepo == nil || groupID == nil || *groupID <= 0 {
		return nil
	}
	accounts, err := e.Gateway.accountRepo.ListSchedulableByGroupIDAndPlatform(ctx, *groupID, PlatformOpenAI)
	if err != nil {
		return nil
	}
	seen := make(map[int64]struct{}, len(accounts)+1)
	seen[excludeAccountID] = struct{}{}
	merged := make([]Account, 0, len(accounts))
	addCandidate := func(acc Account) {
		if acc.ID <= 0 {
			return
		}
		if _, dup := seen[acc.ID]; dup {
			return
		}
		if !acc.IsSchedulable() || acc.IsPaidFallback() || !supportsBatchImageSourceSize(&acc, aspectRatio) || !batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &acc, model) {
			return
		}
		seen[acc.ID] = struct{}{}
		merged = append(merged, acc)
	}
	for i := range accounts {
		addCandidate(accounts[i])
	}
	if e.Gateway.settingService != nil {
		if walletCfg, cfgErr := e.Gateway.settingService.ImageStudioWalletConfig(ctx); cfgErr == nil && walletCfg.GroupID == *groupID && len(walletCfg.AccountIDs) > 0 {
			if walletAccounts, walletErr := e.Gateway.accountRepo.GetByIDs(ctx, walletCfg.AccountIDs); walletErr == nil {
				for _, acc := range walletAccounts {
					if acc != nil && acc.Platform == PlatformOpenAI {
						addCandidate(*acc)
					}
				}
			}
		}
	}
	slices.SortStableFunc(merged, func(a, b Account) int {
		return compareOpenAIBatchImageAccountOrder(a, b, model)
	})
	rotateOpenAIBatchImageAccountTiers(merged, model)
	return merged
}

func buildOpenAIImageBatchItemPayload(request OpenAIImageBatchItemRequest, accountType string) ([]byte, *OpenAIImagesRequest, error) {
	if !isOpenAIImageBatchModel(request.Model) || strings.TrimSpace(request.Prompt) == "" || !request.normalizeOptions(true, len(request.ReferenceImages) > 0) {
		return nil, nil, ErrBatchImageProviderInvalidInput
	}
	sourceSize, err := batchImageOpenAI1KSizeForAspectRatio(request.AspectRatio)
	if err != nil {
		return nil, nil, err
	}
	prompt, imageURLs, err := batchImageOpenAIReferencePayload(
		request.Prompt,
		request.ReferenceImages,
		accountType != AccountTypeAPIKey,
	)
	if err != nil {
		return nil, nil, err
	}
	endpoint := openAIImagesGenerationsEndpoint
	payload := map[string]any{
		"model":  strings.TrimSpace(request.Model),
		"prompt": prompt,
		"n":      1,
		"size":   sourceSize,
	}
	outputFormat := batchImageOpenAIOutputFormat(request.ResponseMimeType)
	payload["output_format"] = outputFormat
	if request.Quality != "" {
		payload["quality"] = request.Quality
	}
	if request.Complexity != "" {
		payload["complexity"] = request.Complexity
	}
	if request.Background != "" {
		payload["background"] = request.Background
	}
	if request.FrameCount != nil {
		payload["frame_count"] = *request.FrameCount
	}
	if request.FrameDurationMS != nil {
		payload["frame_duration_ms"] = *request.FrameDurationMS
	}
	if len(request.ReferenceImages) > 0 {
		endpoint = openAIImagesEditsEndpoint
	}
	parsed := &OpenAIImagesRequest{
		Endpoint: endpoint, ContentType: "application/json",
		Model: strings.TrimSpace(request.Model), ExplicitModel: true, Prompt: prompt, N: 1,
		Size: sourceSize, ExplicitSize: true, SizeTier: normalizeOpenAIImageSizeTier(sourceSize),
		ResponseFormat: "b64_json", OutputFormat: outputFormat,
		Quality: request.Quality, Complexity: request.Complexity, Background: request.Background,
		FrameCount: request.FrameCount, FrameDurationMS: request.FrameDurationMS,
		HasNativeOptions: true, RequiredCapability: OpenAIImagesCapabilityNative, InputImageURLs: imageURLs,
	}
	if len(request.ReferenceImages) > 0 && accountType == AccountTypeAPIKey {
		return buildOpenAIImageBatchMultipartPayload(request, parsed, payload)
	}
	if len(imageURLs) > 0 {
		images := make([]map[string]string, 0, len(imageURLs))
		for _, imageURL := range imageURLs {
			images = append(images, map[string]string{"image_url": imageURL})
		}
		payload["images"] = images
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	parsed.Body = body
	return body, parsed, nil
}

func buildOpenAIImageBatchMultipartPayload(
	request OpenAIImageBatchItemRequest,
	parsed *OpenAIImagesRequest,
	fields map[string]any,
) ([]byte, *OpenAIImagesRequest, error) {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for _, name := range []string{"model", "prompt", "n", "size", "output_format", "quality", "complexity", "background"} {
		value, ok := fields[name]
		if !ok {
			continue
		}
		if err := writer.WriteField(name, fmt.Sprint(value)); err != nil {
			return nil, nil, err
		}
	}

	uploads := make([]OpenAIImagesUpload, 0, len(request.ReferenceImages))
	for index, ref := range request.ReferenceImages {
		mimeType := normalizeBatchImageReferenceMimeType(ref.MimeType)
		extension := batchImageFileExtension(mimeType)
		if mimeType == "" || extension == "" || len(ref.Data) == 0 || strings.TrimSpace(ref.FileURI) != "" {
			return nil, nil, ErrBatchImageProviderInvalidInput
		}
		fileName := fmt.Sprintf("reference-%02d.%s", index+1, extension)
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image[]"; filename="%s"`, fileName))
		header.Set("Content-Type", mimeType)
		part, err := writer.CreatePart(header)
		if err != nil {
			return nil, nil, err
		}
		if _, err := part.Write(ref.Data); err != nil {
			return nil, nil, err
		}
		uploads = append(uploads, OpenAIImagesUpload{
			FieldName:   "image[]",
			FileName:    fileName,
			ContentType: mimeType,
			Data:        append([]byte(nil), ref.Data...),
		})
	}
	if err := writer.Close(); err != nil {
		return nil, nil, err
	}
	parsed.Body = buffer.Bytes()
	parsed.ContentType = writer.FormDataContentType()
	parsed.Multipart = true
	parsed.Uploads = uploads
	return parsed.Body, parsed, nil
}

func supportsBatchImageSourceSize(account *Account, aspectRatio string) bool {
	size, err := batchImageOpenAI1KSizeForAspectRatio(aspectRatio)
	return err == nil && account.SupportsOpenAIImageSizeTier(normalizeOpenAIImageSizeTier(size))
}

func batchImageOpenAI1KSizeForAspectRatio(aspectRatio string) (string, error) {
	switch strings.TrimSpace(aspectRatio) {
	case "":
		return "1024x1024", nil
	case "1:1":
		return "1024x1024", nil
	case "2:3":
		return "672x1008", nil
	case "3:2":
		return "1008x672", nil
	case "3:4":
		return "768x1024", nil
	case "4:3":
		return "1024x768", nil
	case "4:5":
		return "768x960", nil
	case "5:4":
		return "960x768", nil
	case "16:9":
		return "1280x720", nil
	case "9:16":
		return "720x1280", nil
	case "21:9":
		return "1344x576", nil
	default:
		return "", ErrBatchImageProviderInvalidInput
	}
}

func batchImageOpenAIReferencePayload(prompt string, refs []BatchImageReference, includeDataURLs bool) (string, []string, error) {
	prompt = strings.TrimSpace(prompt)
	if len(refs) == 0 {
		return prompt, nil, nil
	}
	var guide strings.Builder
	_, _ = guide.WriteString(prompt)
	_, _ = guide.WriteString("\n\nReference image authority. Images are supplied in this exact order:")
	var urls []string
	if includeDataURLs {
		urls = make([]string, 0, len(refs))
	}
	for index, ref := range refs {
		mimeType := normalizeBatchImageReferenceMimeType(ref.MimeType)
		if mimeType == "" || len(ref.Data) == 0 || strings.TrimSpace(ref.FileURI) != "" {
			return "", nil, ErrBatchImageProviderInvalidInput
		}
		roleGuide, ok := batchImageReferenceRoleGuide(ref.Type)
		if !ok {
			roleGuide = "The reference image has no authority beyond the explicit user prompt."
		}
		roleGuide = strings.Replace(roleGuide, "The immediately following image", fmt.Sprintf("Reference image %d", index+1), 1)
		_, _ = fmt.Fprintf(&guide, "\nReference image %d: %s", index+1, roleGuide)
		if includeDataURLs {
			urls = append(urls, "data:"+mimeType+";base64,"+base64.StdEncoding.EncodeToString(ref.Data))
		}
	}
	return guide.String(), urls, nil
}

func batchImageOpenAIOutputFormat(mimeType string) string {
	switch normalizeBatchImageOutputMime(mimeType) {
	case "image/gif":
		return "gif"
	case "image/svg+xml":
		return "svg"
	case "image/jpeg":
		return "jpeg"
	case "image/webp":
		return "webp"
	default:
		return "png"
	}
}

func parseOpenAIImageBatchItemResponse(body []byte, expectedMimeType string) (*OpenAIImageBatchItemResult, error) {
	item := gjson.GetBytes(body, "data.0")
	encoded := strings.TrimSpace(item.Get("b64_json").String())
	format := batchImageFirstNonEmptyString(item.Get("output_format").String(), gjson.GetBytes(body, "output_format").String())
	declaredMimeType := ""
	if format != "" {
		declaredMimeType = openAIImageOutputMIMEType(format)
	}
	if encoded == "" {
		dataURL := strings.TrimSpace(item.Get("url").String())
		if strings.HasPrefix(dataURL, "data:") {
			comma := strings.IndexByte(dataURL, ',')
			if comma > len("data:") && strings.Contains(dataURL[:comma], ";base64") {
				encoded = strings.TrimSpace(dataURL[comma+1:])
				declaredMimeType = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(dataURL[:comma], "data:"), ";base64"))
			}
		}
	}
	if encoded == "" {
		return nil, errors.New("OpenAI Images response is missing inline image data")
	}
	mimeType := detectOpenAIImageBatchMimeType(encoded, declaredMimeType, expectedMimeType)
	return &OpenAIImageBatchItemResult{Base64Data: encoded, MimeType: mimeType}, nil
}

func normalizeBatchImageOutputMime(value string) string {
	mime := strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
	if batchImageGenerationOnlyMime(mime) {
		return mime
	}
	return normalizeUpscaleMime(mime)
}

// Inspect only the root element, ignoring an optional BOM, XML declaration and comments.
func batchImageIsSVG(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch t := token.(type) {
		case xml.StartElement:
			return t.Name.Local == "svg"
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				return false
			}
		}
	}
}

func detectOpenAIImageBatchMimeType(encoded, declaredMimeType, expectedMimeType string) string {
	prefix := make([]byte, 4096)
	read, err := io.ReadFull(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)), prefix)
	if err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
		if mimeType := normalizeBatchImageOutputMime(http.DetectContentType(prefix[:read])); mimeType != "" {
			return mimeType
		}
		if batchImageIsSVG(prefix[:read]) {
			return "image/svg+xml"
		}
	}
	for _, candidate := range []string{declaredMimeType, expectedMimeType} {
		if mimeType := normalizeBatchImageOutputMime(candidate); mimeType != "" {
			return mimeType
		}
	}
	return "image/png"
}

func (p *OpenAIImagesBatchProvider) supportsModel(model string) bool {
	if p.Name() == BatchImageProviderWorkBuddy {
		return isWorkBuddyImageModel(model)
	}
	if e, ok := p.executor.(*bridgeImageExecutor); ok {
		_, ok := e.models[model]
		return ok
	}
	if p.Name() == BatchImageProviderMuse {
		return model == "muse-image"
	}
	return isOpenAIImageBatchModel(model)
}
