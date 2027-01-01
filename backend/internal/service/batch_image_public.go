package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	defaultBatchImageMaxItems           = 50
	defaultBatchImageMaxOutputImages    = 50
	defaultBatchImageMaxOutputImages2K  = 15
	defaultBatchImageMaxOutputImages4K  = 10
	defaultBatchImageMaxOutputCount     = 4
	defaultBatchImageMaxPromptChars     = 24000
	defaultBatchImageResponseMime       = "image/png"
	defaultBatchImageImageSize          = "1K"
	defaultBatchImageDiscountMultiplier = 0.5
	defaultBatchImageHoldMultiplier     = 0.6
	maxBatchImagePublicErrorChars       = 500
	maxBatchImageReferenceImageBytes    = 10 * 1024 * 1024
	defaultBatchImageMaxReferenceImages = 1000
	defaultBatchImageMaxReferenceBytes  = 128 * 1024 * 1024
	defaultBatchImageProviderSubmitTime = 10 * time.Minute
	defaultBatchImageCancelLockTTL      = 5 * time.Minute
)

const batchImageSafetyBlockedPublicMessage = "Image generation was blocked by the provider's content safety policy. Revise the prompt or reference images and try again."

type BatchImageAccountSelectionRepository interface {
	GetByID(ctx context.Context, id int64) (*Account, error)
	GetByIDs(ctx context.Context, ids []int64) ([]*Account, error)
	ListSchedulableByPlatform(ctx context.Context, platform string) ([]Account, error)
	ListSchedulableUngroupedByPlatform(ctx context.Context, platform string) ([]Account, error)
	ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]Account, error)
}

type BatchImageGroupPricingRepository interface {
	GetByIDLite(ctx context.Context, id int64) (*Group, error)
}

type BatchImageUserGroupRateRepository interface {
	GetByUserAndGroup(ctx context.Context, userID, groupID int64) (*float64, error)
}

type BatchImageSubmitRequest struct {
	Lane                  string                           `json:"lane,omitempty"`
	Model                 string                           `json:"model"`
	TaskName              string                           `json:"task_name"`
	ParentBatchID         string                           `json:"parent_batch_id"`
	Provider              string                           `json:"provider"`
	SharedReferenceImages []BatchImageSharedReferenceInput `json:"shared_reference_images,omitempty"`
	Items                 []BatchImageSubmitItem           `json:"items"`
	ResponseMimeType      string                           `json:"response_mime_type"`
	Quality               string                           `json:"quality,omitempty"`
	Complexity            string                           `json:"complexity,omitempty"`
	Background            string                           `json:"background,omitempty"`
	FrameCount            *int                             `json:"frame_count,omitempty"`
	FrameDurationMS       *int                             `json:"frame_duration_ms,omitempty"`
	AspectRatio           string                           `json:"aspect_ratio"`
	ImageSize             string                           `json:"image_size"`
	Metadata              map[string]string                `json:"metadata"`
	SessionID             *string                          `json:"-"`
}

type BatchImageSubmitItem struct {
	CustomID        string                     `json:"custom_id"`
	Prompt          string                     `json:"prompt"`
	OutputCount     int                        `json:"output_count,omitempty"`
	ReferenceImages []BatchImageReferenceInput `json:"reference_images,omitempty"`
}

type BatchImageReferenceInput struct {
	ID                string `json:"id,omitempty"`
	Type              string `json:"type,omitempty"`
	SharedReferenceID string `json:"shared_reference_id,omitempty"`
	MimeType          string `json:"mime_type,omitempty"`
	Data              []byte `json:"data,omitempty"`
	FileURI           string `json:"file_uri,omitempty"`
}

type BatchImageSharedReferenceInput struct {
	SharedReferenceID string `json:"shared_reference_id"`
	MimeType          string `json:"mime_type"`
	Data              []byte `json:"data,omitempty"`
	FileURI           string `json:"file_uri,omitempty"`
}

type BatchImageOwner struct {
	UserID           int64
	APIKeyID         int64
	GroupID          *int64
	StudioWallet     bool
	AggregatedWallet bool
	StudioAccountIDs []int64
}

func (o BatchImageOwner) usesStudioWalletRouting() bool {
	return o.StudioWallet || o.AggregatedWallet
}

type BatchImagePublicService struct {
	Repo              BatchImageRepository
	AccountRepo       BatchImageAccountSelectionRepository
	GroupRepo         BatchImageGroupPricingRepository
	UserGroupRateRepo BatchImageUserGroupRateRepository
	Queue             BatchImageQueue
	ProviderRegistry  *BatchImageProviderRegistry
	Pricing           BatchImagePricingResolver
	BillingRepo       UsageBillingRepository
	AuthCache         APIKeyAuthCacheInvalidator
	Config            *config.Config
}

type BatchImagePricingSnapshot struct {
	Currency                string
	BaseUnitPrice           float64
	GroupRateMultiplier     float64
	AccountRateMultiplier   float64
	BatchDiscountMultiplier float64
	HoldMultiplier          float64
	BillableUnitPrice       float64
	HoldUnitPrice           float64
	EstimatedCost           float64
	HoldAmount              float64
}

type BatchImagePublicBatch struct {
	ID              string                 `json:"id"`
	Object          string                 `json:"object"`
	TaskName        string                 `json:"task_name"`
	ParentBatchID   *string                `json:"parent_batch_id,omitempty"`
	Status          string                 `json:"status"`
	Model           string                 `json:"model"`
	ImageSize       string                 `json:"image_size"`
	Provider        string                 `json:"provider"`
	ItemCount       int                    `json:"item_count"`
	SuccessCount    int                    `json:"success_count"`
	FailCount       int                    `json:"fail_count"`
	EstimatedCost   float64                `json:"estimated_cost"`
	HoldAmount      float64                `json:"hold_amount"`
	ActualCost      *float64               `json:"actual_cost"`
	CreatedAt       int64                  `json:"created_at"`
	SubmittedAt     *int64                 `json:"submitted_at"`
	SettledAt       *int64                 `json:"settled_at"`
	DownloadedAt    *int64                 `json:"downloaded_at,omitempty"`
	OutputExpiresAt *int64                 `json:"output_expires_at,omitempty"`
	OutputDeletedAt *int64                 `json:"output_deleted_at,omitempty"`
	Error           *BatchImagePublicError `json:"error"`
}

type BatchImagePublicItem struct {
	CustomID      string                 `json:"custom_id"`
	Status        string                 `json:"status"`
	PromptPreview *string                `json:"prompt_preview,omitempty"`
	MimeType      *string                `json:"mime_type"`
	FileExtension *string                `json:"file_extension"`
	ImageCount    int                    `json:"image_count"`
	PreviewSize   *BatchImagePreviewSize `json:"preview_size,omitempty"`
	MediaRef      *MediaAssetRef         `json:"media_ref,omitempty"`
	MediaRefs     []MediaAssetRef        `json:"media_refs,omitempty"`
	Error         *BatchImagePublicError `json:"error"`
}

type BatchImagePublicError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Source  string `json:"source,omitempty"`
}

type BatchImagePublicItemsResponse struct {
	Object  string                 `json:"object"`
	Data    []BatchImagePublicItem `json:"data"`
	HasMore bool                   `json:"has_more"`
}

type BatchImagePublicListResponse struct {
	Object  string                   `json:"object"`
	Data    []*BatchImagePublicBatch `json:"data"`
	HasMore bool                     `json:"has_more"`
}

type BatchImagePublicModel struct {
	OfficialPrices map[string]MediaStudioOfficialPrice  `json:"official_prices,omitempty"`
	Prices         map[string]BatchImageModelPriceRange `json:"prices,omitempty"`
	Capabilities   *BatchImageModelCapabilities         `json:"capabilities,omitempty"`
	ID             string                               `json:"id"`
	Object         string                               `json:"object"`
	Provider       string                               `json:"provider"`
}

type BatchImagePublicModelsResponse struct {
	Object string                  `json:"object"`
	Data   []BatchImagePublicModel `json:"data"`
}

type BatchImageJobsQuery struct {
	Status     string
	TaskName   string
	Downloaded string
	From       string
	To         string
	Limit      int
	Cursor     string
}

type BatchImageItemsQuery struct {
	CustomIDs []string
	Status    string
	Limit     int
	Cursor    string
}

func NewBatchImagePublicService(repo BatchImageRepository, accountRepo AccountRepository, groupRepo GroupRepository, userGroupRateRepo UserGroupRateRepository, queue BatchImageQueue, pricing *BatchImageModelPricingResolver, billingRepo UsageBillingRepository, authCache APIKeyAuthCacheInvalidator, cfg *config.Config) *BatchImagePublicService {
	return &BatchImagePublicService{
		Repo:              repo,
		AccountRepo:       accountRepo,
		GroupRepo:         groupRepo,
		UserGroupRateRepo: userGroupRateRepo,
		Queue:             queue,
		ProviderRegistry:  NewBatchImageProviderRegistryFromConfig(cfg),
		Pricing:           pricing,
		BillingRepo:       billingRepo,
		AuthCache:         authCache,
		Config:            cfg,
	}
}

// ValidateSubmitRequest performs the side-effect-free request checks used by
// Submit. Handlers call it before slow security-audit work so malformed
// requests fail fast without selecting an account, reserving balance, or
// contacting an upstream provider.
func (s *BatchImagePublicService) ValidateSubmitRequest(req BatchImageSubmitRequest) error {
	if s == nil || s.Config == nil || !s.Config.BatchImage.Enabled {
		return ErrBatchImageDisabled
	}
	_, err := s.validateSubmitRequest(req)
	return err
}

// FindIdempotentSubmit resolves a previously persisted request before the
// handler repeats the slow prompt audit. A local pre-provider row is not an
// accepted Gemini submission: callers must keep confirming until a provider
// job name exists or the row reaches a terminal failure.
func (s *BatchImagePublicService) FindIdempotentSubmit(
	ctx context.Context,
	owner BatchImageOwner,
	req BatchImageSubmitRequest,
	idempotencyKey string,
) (*BatchImagePublicBatch, error) {
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if idempotencyKey == "" {
		return nil, nil
	}
	if !s.enabled() {
		return nil, ErrBatchImageDisabled
	}
	taskNameProvided := strings.TrimSpace(req.TaskName) != ""
	normalized, err := s.validateSubmitRequest(req)
	if err != nil {
		return nil, err
	}
	requestHash := hashBatchImageIdempotencyRequest(normalized, taskNameProvided)
	existing, err := s.getIdempotentBatchImageSubmission(
		ctx,
		owner,
		idempotencyKey,
		requestHash,
		normalized,
		taskNameProvided,
	)
	if errors.Is(err, ErrBatchImageJobNotFound) {
		return nil, nil
	}
	return existing, err
}

func (s *BatchImagePublicService) Submit(ctx context.Context, owner BatchImageOwner, req BatchImageSubmitRequest, idempotencyKey string) (*BatchImagePublicBatch, error) {
	if !s.enabled() {
		return nil, ErrBatchImageDisabled
	}
	taskNameProvided := strings.TrimSpace(req.TaskName) != ""
	normalized, err := s.validateSubmitRequest(req)
	if err != nil {
		return nil, err
	}
	if err := s.ensureBatchImageOwnerGroup(ctx, owner, normalized.Model); err != nil {
		return nil, err
	}
	requestHash := hashBatchImageIdempotencyRequest(normalized, taskNameProvided)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if idempotencyKey != "" {
		existing, err := s.getIdempotentBatchImageSubmission(
			ctx,
			owner,
			idempotencyKey,
			requestHash,
			normalized,
			taskNameProvided,
		)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, ErrBatchImageJobNotFound) {
			return nil, err
		}
	}

	provider, account, err := s.selectProviderAndAccountForRequest(ctx, owner, normalized)
	if err != nil {
		return nil, err
	}
	if err := checkAccountModerationHook(ctx, account.ID); err != nil {
		return nil, err
	}
	pricingSnapshot, err := s.resolvePricingSnapshot(ctx, owner, normalized, provider.Name(), account)
	if err != nil {
		return nil, err
	}
	parentBatchID := batchImageOptionalStringPtr(normalized.ParentBatchID)
	if parentBatchID != nil {
		parent, parentErr := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, *parentBatchID)
		if parentErr != nil {
			return nil, parentErr
		}
		if parent.ParentBatchID != nil && strings.TrimSpace(*parent.ParentBatchID) != "" {
			parentBatchID = batchImageOptionalStringPtr(*parent.ParentBatchID)
		}
	}
	batchID, err := NewBatchImageID()
	if err != nil {
		return nil, err
	}
	apiKeyID := owner.APIKeyID
	var studioGroupID *int64
	if owner.StudioWallet {
		studioGroupID = owner.GroupID
	}
	var entryGroupID, executionGroupID *int64
	if decision, ok := BundleDecisionFromContext(ctx); ok {
		entryGroupID, executionGroupID = &decision.EntryGroupID, &decision.LeafGroupID
	}
	accountID := account.ID
	holdID := BatchImageHoldRequestID(batchID)
	// Quotes and request hashes retain their original precision. Quantize
	// the aggregate once, before both job persistence and wallet reservation.
	holdAmount := QuantizeUsageBillingAmount(pricingSnapshot.HoldAmount)
	var billingUserIDPtr, teamIDPtr *int64
	if bUID, tid := EffectiveCLIBillingUserID(ctx, owner.UserID); tid != nil && *tid > 0 && bUID > 0 {
		billingUserIDPtr = &bUID
		teamIDPtr = tid
	}
	var inflightLimit int
	if provider.Name() == BatchImageProviderOpenAIBatch {
		inflightLimit = openAIBatchInflightLimit(s.Config)
	}
	job, err := s.Repo.CreateBatchImageJob(ctx, CreateBatchImageJobParams{
		MaxInflightPerAccount:   inflightLimit,
		BatchID:                 batchID,
		UserID:                  owner.UserID,
		BillingUserID:           billingUserIDPtr,
		TeamID:                  teamIDPtr,
		APIKeyID:                &apiKeyID,
		StudioGroupID:           studioGroupID,
		EntryGroupID:            entryGroupID,
		ExecutionGroupID:        executionGroupID,
		AccountID:               &accountID,
		Provider:                provider.Name(),
		Model:                   normalized.Model,
		ImageSize:               normalized.ImageSize,
		TaskName:                normalized.TaskName,
		ParentBatchID:           parentBatchID,
		Status:                  BatchImageJobStatusCreated,
		ItemCount:               len(normalized.Items),
		EstimatedCost:           pricingSnapshot.EstimatedCost,
		HoldAmount:              &holdAmount,
		BaseUnitPrice:           pricingSnapshot.BaseUnitPrice,
		GroupRateMultiplier:     pricingSnapshot.GroupRateMultiplier,
		AccountRateMultiplier:   pricingSnapshot.AccountRateMultiplier,
		BatchDiscountMultiplier: pricingSnapshot.BatchDiscountMultiplier,
		HoldMultiplier:          pricingSnapshot.HoldMultiplier,
		BillableUnitPrice:       pricingSnapshot.BillableUnitPrice,
		HoldUnitPrice:           pricingSnapshot.HoldUnitPrice,
		PricingSnapshotVersion:  1,
		Currency:                pricingSnapshot.Currency,
		HoldID:                  &holdID,
		IdempotencyKey:          batchImageOptionalStringPtr(idempotencyKey),
		RequestHash:             batchImageStringPtr(requestHash),
		SessionID:               normalized.SessionID,
	})
	if err != nil {
		// The unique owner/key index closes the race between the lookup above
		// and this insert. Recover the winner exactly as a normal idempotent
		// retry instead of surfacing a persistence conflict or submitting twice.
		if idempotencyKey != "" && errors.Is(err, ErrBatchImageJobExists) {
			existing, recoveryErr := s.getIdempotentBatchImageSubmission(
				ctx,
				owner,
				idempotencyKey,
				requestHash,
				normalized,
				taskNameProvided,
			)
			if recoveryErr == nil {
				return existing, nil
			}
			if !errors.Is(recoveryErr, ErrBatchImageJobNotFound) {
				return nil, recoveryErr
			}
		}
		return nil, err
	}
	// A durable batch now exists. Provider creation and all related state
	// transitions must outlive the HTTP client connection: a client-side
	// timeout means "confirm by idempotency key", not "cancel the upstream
	// submit". A server-owned deadline still bounds a genuinely stuck submit.
	submitCtx, submitCancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		s.providerSubmitTimeout(),
	)
	defer submitCancel()

	if err := reserveBatchImageBalanceHold(submitCtx, s.BillingRepo, job, requestHash); err != nil {
		code := "BILLING_HOLD_FAILED"
		if errors.Is(err, ErrBatchImageInsufficientBalance) {
			code = "INSUFFICIENT_BALANCE"
		}
		_ = s.Repo.RecordBatchImageJobSubmitFailure(submitCtx, job.BatchID, code, sanitizeBatchImagePublicMessage(err.Error()), true)
		s.hidePreUpstreamSubmitFailure(submitCtx, owner, job)
		return nil, err
	}
	s.invalidateAuthCache(submitCtx, owner.UserID)
	if err := s.createPendingItems(submitCtx, job.BatchID, requestHash, normalized.Items); err != nil {
		if releaseErr := s.releaseFailedSubmitHold(submitCtx, job, requestHash); releaseErr != nil {
			return nil, releaseErr
		}
		_ = s.Repo.RecordBatchImageJobSubmitFailure(submitCtx, job.BatchID, "ITEM_CREATE_FAILED", sanitizeBatchImagePublicMessage(err.Error()), true)
		s.hidePreUpstreamSubmitFailure(submitCtx, owner, job)
		return nil, ErrBatchImageQueueFailed
	}

	input := BatchImageInput{
		BatchID:             job.BatchID,
		Model:               normalized.Model,
		DisplayName:         job.BatchID,
		ResponseMimeType:    normalized.ResponseMimeType,
		Quality:             normalized.Quality,
		Complexity:          normalized.Complexity,
		Background:          normalized.Background,
		FrameCount:          normalized.FrameCount,
		FrameDurationMS:     normalized.FrameDurationMS,
		AspectRatio:         normalized.AspectRatio,
		ImageSize:           defaultBatchImageImageSize,
		ExplicitImageConfig: true,
		Metadata:            normalized.Metadata,
		Items:               make([]BatchImageInputItem, 0, len(normalized.Items)),
	}
	if isImageBridgeProvider(job.Provider) {
		input.ImageSize = normalized.ImageSize
	}
	// Both supported upstream families always receive an explicit source-tier
	// image config. The durable job retains the requested 1K/2K/4K tier; the
	// common finalizer performs any required 2K/4K post-upscale and settlement.
	for _, item := range normalized.Items {
		refs := make([]BatchImageReference, 0, len(item.ReferenceImages))
		for _, ref := range item.ReferenceImages {
			refs = append(refs, BatchImageReference{
				ID:       ref.ID,
				Type:     ref.Type,
				MimeType: ref.MimeType,
				Data:     ref.Data,
				FileURI:  ref.FileURI,
			})
		}
		input.Items = append(input.Items, BatchImageInputItem{
			CustomID:        item.CustomID,
			Prompt:          item.Prompt,
			ReferenceImages: refs,
		})
	}

	// 上游提交（上传参考图 + 创建批任务）可能长达数分钟且不刷新 updated_at，
	// 会被 stale 恢复扫描误判为滞留并退款。提交前转入 uploading 刷新时间戳，
	// 提交期间用心跳持续续期。
	if err := s.Repo.TransitionBatchImageJobStatus(submitCtx, job.BatchID, BatchImageJobStatusUploading, BatchImageTransitionOptions{
		EventType:    "upload_started",
		EventPayload: map[string]any{"batch_id": job.BatchID},
	}); err != nil {
		if releaseErr := s.releaseFailedSubmitHold(submitCtx, job, requestHash); releaseErr != nil {
			return nil, releaseErr
		}
		// 并发 Cancel 等导致的非法转换：job 已处于终态，不再覆盖其状态。
		if !errors.Is(err, ErrBatchImageInvalidTransition) {
			_ = s.Repo.RecordBatchImageJobSubmitFailure(submitCtx, job.BatchID, "UPLOAD_TRANSITION_FAILED", sanitizeBatchImagePublicMessage(err.Error()), true)
			s.hidePreUpstreamSubmitFailure(submitCtx, owner, job)
		}
		return nil, err
	}
	job.Status = BatchImageJobStatusUploading

	hbCtx, hbCancel := context.WithCancel(submitCtx)
	hbDone := make(chan struct{})
	go s.runSubmitHeartbeat(hbCtx, job.BatchID, hbDone)
	var providerJob *BatchProviderJob
	_, reconcilable := provider.(BatchImageProviderSubmitReconciler)
	if staged, ok := provider.(BatchImageProviderSubmitWithCheckpoint); ok {
		providerJob, err = staged.SubmitWithCheckpoint(submitCtx, job, account, input, func(ctx context.Context, ref string) error {
			if updater, ok := s.Repo.(BatchImageProviderInputRefUpdater); ok {
				return updater.UpdateBatchImageJobProviderInputRef(ctx, job.BatchID, ref)
			}
			return nil
		})
	} else {
		providerJob, err = provider.Submit(submitCtx, job, account, input)
	}
	hbCancel()
	<-hbDone
	if reconcilable && (uncertainBatchImageSubmit(err) || (err == nil && (providerJob == nil || strings.TrimSpace(providerJob.ProviderJobName) == ""))) {
		return nil, ErrBatchImageSubmitPending
	}
	if err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(submitCtx), 15*time.Second)
		defer cleanupCancel()
		if releaseErr := s.releaseFailedSubmitHold(cleanupCtx, job, requestHash); releaseErr != nil {
			return nil, releaseErr
		}
		publicErr := batchImageProviderSubmitPublicError(err)
		reason := batchImageProviderSubmitRecordCode(publicErr)
		_ = s.Repo.RecordBatchImageJobSubmitFailure(cleanupCtx, job.BatchID, reason, sanitizeBatchImagePublicMessage(err.Error()), true)
		s.hidePreUpstreamSubmitFailure(cleanupCtx, owner, job)
		return nil, publicErr
	}
	if providerJob == nil || strings.TrimSpace(providerJob.ProviderJobName) == "" {
		if releaseErr := s.releaseFailedSubmitHold(submitCtx, job, requestHash); releaseErr != nil {
			return nil, releaseErr
		}
		_ = s.Repo.RecordBatchImageJobSubmitFailure(submitCtx, job.BatchID, "PROVIDER_SUBMIT_FAILED", "provider job name missing", true)
		s.hidePreUpstreamSubmitFailure(submitCtx, owner, job)
		return nil, ErrBatchImageProviderSubmitFailed
	}

	postSubmitCtx := submitCtx
	if err := s.Repo.UpdateBatchImageJobProviderSubmit(submitCtx, UpdateBatchImageJobProviderSubmitParams{
		BatchID:           job.BatchID,
		ProviderJobName:   providerJob.ProviderJobName,
		ProviderInputRef:  providerJob.ProviderInputRef,
		ProviderOutputRef: providerJob.ProviderOutputRef,
		GCSInputURI:       batchImageGCSRef(provider.Name(), providerJob.ProviderInputRef),
		GCSOutputURI:      batchImageGCSRef(provider.Name(), providerJob.ProviderOutputRef),
		EventPayload:      map[string]any{"provider": provider.Name()},
	}); err != nil {
		if reconcilable && !errors.Is(err, ErrBatchImageProviderSubmitCommitUncertain) {
			// The remote batch exists. Stale recovery must adopt it, never cancel and refund it.
			return nil, ErrBatchImageSubmitPending
		}
		if !errors.Is(err, ErrBatchImageProviderSubmitCommitUncertain) {
			// The repository guarantees that Commit was never attempted for an
			// unmarked error, so this provider job is definitely orphaned.
			cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(submitCtx), 30*time.Second)
			defer cleanupCancel()
			s.abortOrphanProviderJob(cleanupCtx, provider, job, account, providerJob)
			return nil, err
		}

		// Commit 可能已在数据库生效，但客户端丢失了确认。在证明未落库前
		// 不能删除 deterministic manifest，否则已提交的 job 会永久失去执行输入。
		confirmCtx, confirmCancel := context.WithTimeout(context.WithoutCancel(submitCtx), 30*time.Second)
		defer confirmCancel()
		persisted, confirmErr := s.confirmProviderSubmitPersistence(confirmCtx, job.BatchID, providerJob)
		if persisted {
			postSubmitCtx = confirmCtx
			logger.L().Warn("batch_image.provider_submit_commit_confirmed_after_error",
				zap.String("batch_id", job.BatchID),
				zap.String("provider", provider.Name()),
				zap.Error(err),
			)
		} else {
			logger.L().Warn("batch_image.provider_submit_commit_outcome_uncertain",
				zap.String("batch_id", job.BatchID),
				zap.String("provider", provider.Name()),
				zap.Error(err),
				zap.NamedError("confirmation_error", confirmErr),
			)
			// 即使当前读到旧的 uploading 行，Commit 仍可能正在服务端收敛。
			// 入队是可重复的，并且任何未确认结果都必须保留 provider 对象。
			if s.Queue != nil {
				if enqueueErr := s.Queue.Enqueue(confirmCtx, job.BatchID); enqueueErr != nil && !errors.Is(enqueueErr, ErrBatchImageAlreadyQueued) {
					logger.L().Warn("batch_image.provider_submit_uncertain_enqueue_failed",
						zap.String("batch_id", job.BatchID),
						zap.Error(enqueueErr),
					)
				}
			}
			return nil, ErrBatchImageSubmitPending
		}
	}

	if s.Queue != nil {
		if err := s.Queue.Enqueue(postSubmitCtx, job.BatchID); err != nil && !errors.Is(err, ErrBatchImageAlreadyQueued) {
			_ = s.Repo.RecordBatchImageJobSubmitFailure(postSubmitCtx, job.BatchID, "QUEUE_FAILED", sanitizeBatchImagePublicMessage(err.Error()), false)
			return nil, ErrBatchImageQueueFailed
		}
	}

	created, err := s.Repo.GetBatchImageJobByBatchID(postSubmitCtx, job.BatchID)
	if err != nil {
		return nil, err
	}
	return BatchImageJobToPublic(created), nil
}

func (s *BatchImagePublicService) confirmProviderSubmitPersistence(
	ctx context.Context,
	batchID string,
	providerJob *BatchProviderJob,
) (bool, error) {
	if s == nil || s.Repo == nil || providerJob == nil {
		return false, errors.New("batch image provider submit confirmation unavailable")
	}
	stored, err := s.Repo.GetBatchImageJobByBatchID(ctx, batchID)
	if err != nil {
		return false, err
	}
	if stored == nil {
		return false, ErrBatchImageJobNotFound
	}

	providerJobName := strings.TrimSpace(providerJob.ProviderJobName)
	if providerJobName != "" &&
		strings.TrimSpace(batchImageDerefString(stored.ProviderJobName)) == providerJobName &&
		strings.TrimSpace(batchImageDerefString(stored.ProviderInputRef)) == strings.TrimSpace(providerJob.ProviderInputRef) &&
		strings.TrimSpace(batchImageDerefString(stored.ProviderOutputRef)) == strings.TrimSpace(providerJob.ProviderOutputRef) {
		return true, nil
	}
	return false, nil
}

func (s *BatchImagePublicService) getIdempotentBatchImageSubmission(
	ctx context.Context,
	owner BatchImageOwner,
	idempotencyKey string,
	requestHash string,
	normalized BatchImageSubmitRequest,
	taskNameProvided bool,
) (*BatchImagePublicBatch, error) {
	existing, err := s.Repo.GetBatchImageJobByIdempotencyKey(ctx, owner.UserID, owner.APIKeyID, idempotencyKey)
	if err != nil {
		return nil, err
	}
	existingHash := batchImageDerefString(existing.RequestHash)
	hashMatches := existingHash == requestHash
	if !hashMatches && !taskNameProvided {
		// Before generated task names were excluded from the idempotency hash,
		// retries could conflict as soon as the wall clock moved to the next
		// second. Match legacy rows using the task name persisted by the winner.
		legacyRequest := normalized
		legacyRequest.TaskName = strings.TrimSpace(existing.TaskName)
		hashMatches = existingHash == HashBatchImageSubmitRequest(legacyRequest)
	}
	if !hashMatches {
		return nil, ErrBatchImageIdempotencyConflict
	}
	if existing.ProviderJobName == nil || strings.TrimSpace(*existing.ProviderJobName) == "" {
		switch existing.Status {
		case BatchImageJobStatusCreated, BatchImageJobStatusUploading, BatchImageJobStatusSubmitted:
			return nil, ErrBatchImageSubmitPending
		default:
			return nil, ErrBatchImagePreviousSubmitFailed
		}
	}
	if existing.Status == BatchImageJobStatusSubmitted && s.Queue != nil {
		if enqueueErr := s.Queue.Enqueue(ctx, existing.BatchID); enqueueErr != nil && !errors.Is(enqueueErr, ErrBatchImageAlreadyQueued) {
			_ = s.Repo.RecordBatchImageJobSubmitFailure(ctx, existing.BatchID, "QUEUE_FAILED", sanitizeBatchImagePublicMessage(enqueueErr.Error()), false)
			return nil, ErrBatchImageQueueFailed
		}
	}
	return BatchImageJobToPublic(existing), nil
}

func (s *BatchImagePublicService) releaseFailedSubmitHold(ctx context.Context, job *BatchImageJob, requestHash string) error {
	if err := releaseBatchImageBalanceHold(ctx, s.BillingRepo, job, requestHash); err != nil {
		_ = s.Repo.RecordBatchImageJobSubmitFailure(ctx, job.BatchID, "BILLING_RELEASE_FAILED", sanitizeBatchImagePublicMessage(err.Error()), true)
		s.enqueueBillingRetry(ctx, job.BatchID)
		return ErrBatchImageBillingHoldFailed
	}
	s.invalidateAuthCache(ctx, job.UserID)
	return nil
}

// runSubmitHeartbeat 在 provider.Submit 期间周期性刷新 job 的 updated_at，
// 使 stale 恢复扫描能区分"仍在慢提交"与"进程死亡后的滞留"。
func (s *BatchImagePublicService) runSubmitHeartbeat(ctx context.Context, batchID string, done chan<- struct{}) {
	defer close(done)
	interval := s.submitHeartbeatInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Repo.TouchBatchImageJobSubmitting(ctx, batchID); err != nil && ctx.Err() == nil {
				logger.L().Warn("batch_image.submit_heartbeat_failed",
					zap.String("batch_id", batchID),
					zap.Error(err),
				)
			}
		}
	}
}

func (s *BatchImagePublicService) submitHeartbeatInterval() time.Duration {
	staleAfter := 10 * time.Minute
	if s != nil && s.Config != nil && s.Config.BatchImage.StaleActiveAfterSeconds > 0 {
		staleAfter = time.Duration(s.Config.BatchImage.StaleActiveAfterSeconds) * time.Second
	}
	interval := staleAfter / 3
	if interval < 15*time.Second {
		interval = 15 * time.Second
	}
	return interval
}

func (s *BatchImagePublicService) providerSubmitTimeout() time.Duration {
	if s != nil && s.Config != nil && s.Config.BatchImage.ProviderSubmitTimeoutSeconds > 0 {
		return time.Duration(s.Config.BatchImage.ProviderSubmitTimeoutSeconds) * time.Second
	}
	return defaultBatchImageProviderSubmitTime
}

// abortOrphanProviderJob 在上游任务创建成功但本地状态推进失败时，
// 尽力取消上游批任务并清理已上传的输入文件，避免孤儿任务持续产生成本。
func (s *BatchImagePublicService) abortOrphanProviderJob(ctx context.Context, provider BatchImageProvider, job *BatchImageJob, account *Account, providerJob *BatchProviderJob) {
	if s == nil || provider == nil || job == nil || providerJob == nil {
		return
	}
	orphan := *job
	orphan.ProviderJobName = batchImageOptionalStringPtr(providerJob.ProviderJobName)
	orphan.ProviderInputRef = batchImageOptionalStringPtr(providerJob.ProviderInputRef)
	orphan.GCSInputURI = batchImageOptionalStringPtr(batchImageGCSRef(provider.Name(), providerJob.ProviderInputRef))
	if err := provider.Cancel(ctx, &orphan, account); err != nil {
		logger.L().Warn("batch_image.orphan_provider_job_cancel_failed",
			zap.String("batch_id", job.BatchID),
			zap.String("provider", provider.Name()),
			zap.Error(err),
		)
	}
	if err := provider.Cleanup(ctx, &orphan, account, CleanupTargetInput); err != nil {
		logger.L().Warn("batch_image.orphan_provider_job_cleanup_failed",
			zap.String("batch_id", job.BatchID),
			zap.String("provider", provider.Name()),
			zap.Error(err),
		)
	}
	if err := s.Repo.AppendBatchImageEvent(ctx, job.BatchID, "provider_job_aborted_after_submit", map[string]any{
		"batch_id": job.BatchID,
		"provider": provider.Name(),
	}); err != nil {
		logger.L().Warn("batch_image.orphan_provider_job_event_failed",
			zap.String("batch_id", job.BatchID),
			zap.Error(err),
		)
	}
}

func (s *BatchImagePublicService) createPendingItems(ctx context.Context, batchID, requestHash string, items []BatchImageSubmitItem) error {
	if s == nil || s.Repo == nil || len(items) == 0 {
		return nil
	}
	params := make([]CreateBatchImageItemParams, 0, len(items))
	for _, item := range items {
		preview := truncateBatchImageMessage(item.Prompt, s.maxPromptChars())
		params = append(params, CreateBatchImageItemParams{
			JobID:         batchID,
			CustomID:      item.CustomID,
			Status:        BatchImageItemStatusPending,
			RequestHash:   batchImageStringPtr(requestHash),
			PromptPreview: batchImageStringPtr(preview),
			ImageCount:    0,
		})
	}
	return s.Repo.BulkCreateBatchImageItems(ctx, params)
}

func (s *BatchImagePublicService) enqueueBillingRetry(ctx context.Context, batchID string) {
	if s == nil || s.Queue == nil {
		return
	}
	if err := s.Queue.Enqueue(ctx, batchID); err != nil && !errors.Is(err, ErrBatchImageAlreadyQueued) {
		logger.L().Warn("batch_image.billing_retry_enqueue_failed",
			zap.String("batch_id", batchID),
			zap.Error(err),
		)
		if eventErr := s.Repo.AppendBatchImageEvent(ctx, batchID, "billing_retry_enqueue_failed", map[string]any{
			"batch_id": batchID,
			"error":    sanitizeBatchImagePublicMessage(err.Error()),
		}); eventErr != nil {
			logger.L().Warn("batch_image.billing_retry_event_failed",
				zap.String("batch_id", batchID),
				zap.Error(eventErr),
			)
		}
	}
}

func (s *BatchImagePublicService) hidePreUpstreamSubmitFailure(ctx context.Context, owner BatchImageOwner, job *BatchImageJob) {
	if s == nil || s.Repo == nil || job == nil || job.ProviderJobName != nil {
		return
	}
	if err := s.Repo.MarkBatchImageJobUserDeleted(ctx, owner.UserID, owner.APIKeyID, job.BatchID, time.Now()); err != nil {
		logger.L().Warn("batch_image.hide_pre_upstream_failure_failed",
			zap.String("batch_id", job.BatchID),
			zap.Error(err),
		)
	}
}

func (s *BatchImagePublicService) Get(ctx context.Context, owner BatchImageOwner, batchID string) (*BatchImagePublicBatch, error) {
	job, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	return BatchImageJobToPublic(job), nil
}

func (s *BatchImagePublicService) List(ctx context.Context, owner BatchImageOwner, query BatchImageJobsQuery) (*BatchImagePublicListResponse, error) {
	filter := BatchImageJobFilter{Limit: query.Limit, Offset: parseBatchImageCursor(query.Cursor), ExcludeDeleted: true}
	filter.TaskNameLike = strings.TrimSpace(query.TaskName)
	switch strings.TrimSpace(query.Status) {
	case "", "all":
	case "submitting":
		filter.Status = BatchImageJobStatusUploading
	case "queued":
		filter.Status = BatchImageJobStatusSubmitted
	case "processing_results":
		filter.Status = BatchImageJobStatusIndexing
	case "completed":
		filter.Status = BatchImageJobStatusCompleted
	case "failed":
		filter.Status = BatchImageJobStatusFailed
	case "cancelled":
		filter.Status = BatchImageJobStatusCancelled
	case "output_deleted":
		filter.Status = BatchImageJobStatusOutputDeleted
	default:
		filter.Status = strings.TrimSpace(query.Status)
	}
	switch strings.TrimSpace(strings.ToLower(query.Downloaded)) {
	case "", "all":
	case "true", "1", "yes", "downloaded":
		downloaded := true
		filter.Downloaded = &downloaded
	case "false", "0", "no", "not_downloaded":
		downloaded := false
		filter.Downloaded = &downloaded
	default:
		return nil, ErrBatchImageInvalidItems
	}
	if from := parseBatchImageListTime(query.From); from != nil {
		filter.CreatedAfter = from
	}
	if to := parseBatchImageListTime(query.To); to != nil {
		filter.CreatedBefore = to
	}
	if filter.Limit <= 0 || filter.Limit > 100 {
		filter.Limit = 20
	}
	jobs, err := s.Repo.ListBatchImageJobsForOwner(ctx, owner.UserID, owner.APIKeyID, filter)
	if err != nil {
		return nil, err
	}
	data := make([]*BatchImagePublicBatch, 0, len(jobs))
	for _, job := range jobs {
		data = append(data, BatchImageJobToPublic(job))
	}
	return &BatchImagePublicListResponse{
		Object:  "list",
		Data:    data,
		HasMore: len(data) == filter.Limit,
	}, nil
}

func (s *BatchImagePublicService) MarkDownloaded(ctx context.Context, owner BatchImageOwner, batchID string) error {
	job, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return err
	}
	return s.Repo.MarkBatchImageDownloaded(ctx, job.BatchID, time.Now())
}

func (s *BatchImagePublicService) DeleteRecord(ctx context.Context, owner BatchImageOwner, batchID string) error {
	job, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return err
	}
	if !isBatchImageProcessorDoneStatus(job.Status) {
		return ErrBatchImageRecordDeleteNotReady
	}
	return s.Repo.MarkBatchImageJobUserDeleted(ctx, owner.UserID, owner.APIKeyID, job.BatchID, time.Now())
}

func (s *BatchImagePublicService) ListModels(ctx context.Context, owner BatchImageOwner) (*BatchImagePublicModelsResponse, error) {
	if !s.enabled() {
		return nil, ErrBatchImageDisabled
	}
	if s.Pricing == nil {
		return nil, ErrBatchImageSettlementPricingMissing
	}
	s = s.catalogueRequest()
	if err := s.ensureBatchImageOwnerGroup(ctx, owner, ""); err != nil {
		return nil, err
	}

	modelsByProvider := make(map[string]map[string]struct{})
	pricesByProvider := make(map[string]map[string]map[string]BatchImageModelPriceRange)
	priceTemplates := make(map[string]map[string]BatchImageModelPriceRange)
	accountsByPlatform := make(map[string][]Account)
	groupPlatform, err := s.batchImageGroupPlatform(ctx, owner.GroupID)
	if err != nil {
		return nil, err
	}
	listAccounts, err := s.batchImageAccountsForOwner(ctx, owner)
	if err != nil {
		return nil, err
	}
	for _, providerName := range batchImageProviderSelectionOrder("") {
		if !owner.usesStudioWalletRouting() && groupPlatform != "" && batchImageProviderPlatform(providerName) != groupPlatform {
			continue
		}
		provider, ok := s.ProviderRegistry.Get(providerName)
		if !ok || provider == nil || !batchImageProviderSubmissionAvailable(provider) {
			continue
		}
		platform := batchImageProviderPlatform(providerName)
		accounts, loaded := accountsByPlatform[platform]
		if !loaded {
			accounts, err = listAccounts(platform)
			if err != nil {
				return nil, err
			}
			accountsByPlatform[platform] = accounts
		}
		for i := range accounts {
			account := accounts[i]
			if !account.IsSchedulable() || account.IsPaidFallback() || !provider.SupportsAccount(&account) {
				continue
			}
			for _, model := range batchImageModelsFromAccountMapping(&account) {
				if isImageBridgeProvider(providerName) && s.bridgeModel(model) == nil {
					continue
				}
				modelPlatform, ok := batchImageModelPlatform(model)
				if !ok || modelPlatform != batchImageProviderPlatform(providerName) {
					continue
				}
				identity := providerName + ":" + model
				template, priced := priceTemplates[identity]
				if !priced {
					template = s.cataloguePrices(ctx, owner, providerName, model, nil)
					priceTemplates[identity] = template
				}
				// Admission uses the same group/size quote as submission. A global
				// token price need not have a flat conversion when a group card exists.
				if len(template) == 0 {
					continue
				}
				if providerName == BatchImageProviderMuse || providerName == BatchImageProviderWorkBuddy || isImageBridgeProvider(providerName) {
					if !s.nativeImageCatalogPriceAvailable(ctx, owner, providerName, model, &account) {
						continue
					}
				}
				if !batchImageAccountSupportsProviderModel(providerName, &account, model) {
					continue
				}
				if modelsByProvider[providerName] == nil {
					modelsByProvider[providerName] = make(map[string]struct{})
				}
				modelsByProvider[providerName][model] = struct{}{}
				if pricesByProvider[providerName] == nil {
					pricesByProvider[providerName] = make(map[string]map[string]BatchImageModelPriceRange)
				}
				if pricesByProvider[providerName][model] == nil {
					pricesByProvider[providerName][model] = make(map[string]BatchImageModelPriceRange)
				}
				accountPrices := make(map[string]BatchImageModelPriceRange, len(template))
				for size, price := range template {
					rate := math.Max(0, account.BillingRateMultiplier())
					minPrice, maxPrice := price.Min*rate, price.Max*rate
					if math.IsNaN(minPrice) || math.IsInf(minPrice, 0) || math.IsNaN(maxPrice) || math.IsInf(maxPrice, 0) {
						continue
					}
					accountPrices[size] = BatchImageModelPriceRange{Min: minPrice, Max: maxPrice}
				}
				mergeBatchImagePrices(pricesByProvider[providerName][model], accountPrices)
			}
		}
	}

	out := make([]BatchImagePublicModel, 0)
	for _, providerName := range batchImageProviderSelectionOrder("") {
		models := make([]string, 0, len(modelsByProvider[providerName]))
		for model := range modelsByProvider[providerName] {
			models = append(models, model)
		}
		sort.Strings(models)
		for _, model := range models {
			prices := pricesByProvider[providerName][model]
			caps := s.modelCapabilities(model)
			if owner.usesStudioWalletRouting() {
				caps = s.imageStudioWalletCapabilities(model, prices)
				if len(caps.ImageSizes) == 0 {
					continue
				}
			}
			out = append(out, BatchImagePublicModel{
				ID:           model,
				Object:       "image.batch.model",
				Provider:     providerName,
				Capabilities: caps,
				Prices:       prices,
			})
		}
	}
	return &BatchImagePublicModelsResponse{Object: "list", Data: out}, nil
}

func (s *BatchImagePublicService) nativeImageCatalogPriceAvailable(ctx context.Context, owner BatchImageOwner, provider, model string, account *Account) bool {
	caps := s.modelCapabilities(model)
	if caps == nil {
		return false
	}
	for _, size := range caps.ImageSizes {
		if _, err := s.resolvePricingSnapshot(ctx, owner, BatchImageSubmitRequest{Model: model, ImageSize: size}, provider, account); err == nil {
			return true
		}
	}
	return false
}

func (s *BatchImagePublicService) ListItems(ctx context.Context, owner BatchImageOwner, batchID string, query BatchImageItemsQuery) (*BatchImagePublicItemsResponse, error) {
	filter := BatchImageItemFilter{Limit: query.Limit, Offset: parseBatchImageCursor(query.Cursor)}
	if len(query.CustomIDs) > 100 {
		return nil, ErrBatchImageInvalidItems
	}
	filter.CustomIDs = query.CustomIDs
	switch strings.TrimSpace(query.Status) {
	case "", "all":
	case "succeeded", "success":
		filter.Status = BatchImageItemStatusSuccess
	case "pending":
		filter.Status = BatchImageItemStatusPending
	case "result_available":
		filter.Status = BatchImageItemStatusResultAvailable
	case "failed":
		filter.Status = BatchImageItemStatusFailed
	default:
		return nil, ErrBatchImageInvalidItems
	}
	if filter.Limit <= 0 || filter.Limit > 500 {
		filter.Limit = 100
	}
	items, err := s.Repo.ListBatchImageItemsForOwner(ctx, owner.UserID, owner.APIKeyID, batchID, filter)
	if err != nil {
		return nil, err
	}
	job, _ := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	now := time.Now().UTC()
	data := make([]BatchImagePublicItem, 0, len(items))
	for _, item := range items {
		data = append(data, BatchImageItemToPublicForJob(job, item, now))
	}
	return &BatchImagePublicItemsResponse{
		Object:  "list",
		Data:    data,
		HasMore: len(data) == filter.Limit,
	}, nil
}

func (s *BatchImagePublicService) Cancel(ctx context.Context, owner BatchImageOwner, batchID string) (*BatchImagePublicBatch, error) {
	job, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	if isBatchImageProcessorDoneStatus(job.Status) {
		if job.Status == BatchImageJobStatusFailed || job.Status == BatchImageJobStatusCancelled {
			if err := releaseBatchImageBalanceHold(ctx, s.BillingRepo, job, batchImageDerefString(job.RequestHash)); err != nil {
				s.enqueueBillingRetry(ctx, job.BatchID)
				return nil, ErrBatchImageCancelFailed
			}
			s.invalidateAuthCache(ctx, owner.UserID)
		}
		return BatchImageJobToPublic(job), nil
	}
	if job.Provider == BatchImageProviderOpenAIBatch && strings.TrimSpace(batchImageDerefString(job.ProviderJobName)) == "" {
		return nil, ErrBatchImageSubmitPending
	}
	if job.ProviderJobName != nil && strings.TrimSpace(*job.ProviderJobName) != "" {
		provider, ok := s.ProviderRegistry.Get(job.Provider)
		if !ok || provider == nil {
			return nil, ErrBatchImageUnsupportedProvider
		}
		durableCancelPersisted := false
		if job.Status != BatchImageJobStatusIndexing {
			if durableCanceller, ok := provider.(BatchImageProviderDurableCancelIntent); ok {
				if err := durableCanceller.PersistCancelIntent(ctx, job); err != nil {
					return nil, ErrBatchImageCancelFailed
				}
				durableCancelPersisted = true
			}
		}

		queueFencer, lock, lockTTL, acquired, err := s.acquireBatchImageCancelLock(ctx, job.BatchID)
		if err != nil || !acquired {
			if durableCancelPersisted {
				s.appendBatchImageCancelRequestedEvent(ctx, job)
				return BatchImageJobToPublic(job), nil
			}
			return nil, ErrBatchImageCancelFailed
		}
		defer func() {
			if releaseErr := lock.Release(context.WithoutCancel(ctx)); releaseErr != nil {
				logger.L().Warn("batch_image.cancel_lock_release_failed",
					zap.String("batch_id", batchID),
					zap.Error(releaseErr),
				)
			}
		}()
		lockGuard, err := startBatchImageCancelLockRefresh(ctx, job.BatchID, lock, lockTTL)
		if err != nil {
			return nil, ErrBatchImageCancelFailed
		}
		defer lockGuard.Stop()
		ctx = lockGuard.Context()

		// The worker and queue reconciler use the same per-job lock. Reload after
		// acquiring it so cancellation never acts on a state the worker already
		// advanced while this request was waiting for the lock.
		job, err = s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		if err != nil {
			return nil, err
		}
		if isBatchImageProcessorDoneStatus(job.Status) {
			if job.Status == BatchImageJobStatusFailed || job.Status == BatchImageJobStatusCancelled {
				if err := releaseBatchImageBalanceHold(ctx, s.BillingRepo, job, batchImageDerefString(job.RequestHash)); err != nil {
					s.enqueueBillingRetry(ctx, job.BatchID)
					return nil, ErrBatchImageCancelFailed
				}
				s.invalidateAuthCache(ctx, owner.UserID)
			}
			return BatchImageJobToPublic(job), nil
		}
		// Indexing means the provider has already produced a result. Cancellation
		// must not destroy that result; make the durable post-processing work
		// reachable and let the normal worker finish delivery and settlement.
		if job.Status == BatchImageJobStatusIndexing {
			if _, err := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, nil); err != nil {
				return nil, ErrBatchImageCancelFailed
			}
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			updated, err := s.reloadBatchImagePublicBatch(ctx, owner, batchID)
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			return updated, err
		}
		if strings.TrimSpace(batchImageDerefString(job.ProviderJobName)) == "" {
			return nil, ErrBatchImageCancelFailed
		}

		if job.AccountID == nil {
			if durableCancelPersisted {
				s.appendBatchImageCancelRequestedEvent(ctx, job)
				if _, err := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, nil); err != nil {
					return nil, ErrBatchImageCancelFailed
				}
				return s.reloadBatchImagePublicBatch(ctx, owner, batchID)
			}
			return nil, ErrBatchImageCancelFailed
		}
		account, err := s.AccountRepo.GetByID(ctx, *job.AccountID)
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		if err != nil {
			if durableCancelPersisted {
				s.appendBatchImageCancelRequestedEvent(ctx, job)
				if _, ensureErr := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, nil); ensureErr != nil {
					return nil, ErrBatchImageCancelFailed
				}
				return s.reloadBatchImagePublicBatch(ctx, owner, batchID)
			}
			return nil, ErrBatchImageCancelFailed
		}

		providerStatus, getErr := provider.Get(ctx, job, account)
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		if getErr == nil && isTerminalBatchProviderStatus(providerStatus) {
			if _, err := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, providerStatus); err != nil {
				return nil, ErrBatchImageCancelFailed
			}
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			updated, err := s.reloadBatchImagePublicBatch(ctx, owner, batchID)
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			return updated, err
		}

		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		if cancelErr := provider.Cancel(ctx, job, account); cancelErr != nil {
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			// A provider can complete between the preflight Get and Cancel. Confirm
			// the state once more before returning a generic failure so an existing
			// successful result is recovered instead of being trapped in an
			// infinite cancellation loop.
			confirmed, confirmErr := provider.Get(ctx, job, account)
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			if confirmErr == nil && isTerminalBatchProviderStatus(confirmed) {
				if _, err := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, confirmed); err != nil {
					return nil, ErrBatchImageCancelFailed
				}
				if lockGuard.Err() != nil {
					return nil, ErrBatchImageCancelFailed
				}
				updated, err := s.reloadBatchImagePublicBatch(ctx, owner, batchID)
				if lockGuard.Err() != nil {
					return nil, ErrBatchImageCancelFailed
				}
				return updated, err
			}
			// Even when cancellation genuinely failed, repair queue reachability so
			// the worker can observe a later provider transition. Provider errors
			// remain private and are never persisted or returned to the caller.
			if _, err := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, nil); err != nil {
				return nil, ErrBatchImageCancelFailed
			}
			if lockGuard.Err() != nil {
				return nil, ErrBatchImageCancelFailed
			}
			return nil, ErrBatchImageCancelFailed
		}
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		s.appendBatchImageCancelRequestedEvent(ctx, job)
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		if _, err := s.ensureBatchImageCancelContinuation(ctx, queueFencer, job, nil); err != nil {
			return nil, ErrBatchImageCancelFailed
		}
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		updated, err := s.reloadBatchImagePublicBatch(ctx, owner, batchID)
		if lockGuard.Err() != nil {
			return nil, ErrBatchImageCancelFailed
		}
		return updated, err
	}
	if err := s.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusCancelled, BatchImageTransitionOptions{
		EventType:    "job_cancelled",
		EventPayload: map[string]any{"batch_id": job.BatchID},
	}); err != nil {
		return nil, err
	}
	if err := releaseBatchImageBalanceHold(ctx, s.BillingRepo, job, batchImageDerefString(job.RequestHash)); err != nil {
		s.enqueueBillingRetry(ctx, job.BatchID)
		return nil, ErrBatchImageCancelFailed
	}
	s.invalidateAuthCache(ctx, owner.UserID)
	updated, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	return BatchImageJobToPublic(updated), nil
}

func (s *BatchImagePublicService) acquireBatchImageCancelLock(ctx context.Context, batchID string) (BatchImageJobLockQueueFencer, BatchImageJobLock, time.Duration, bool, error) {
	if s == nil || s.Queue == nil {
		return nil, nil, 0, false, ErrBatchImageCancelFailed
	}
	ensurer, ok := s.Queue.(BatchImageQueueEnsurer)
	if !ok || ensurer == nil {
		return nil, nil, 0, false, ErrBatchImageCancelFailed
	}
	lockTTL := defaultBatchImageCancelLockTTL
	if s.Config != nil && s.Config.BatchImage.JobLockTTLSeconds > 0 {
		lockTTL = time.Duration(s.Config.BatchImage.JobLockTTLSeconds) * time.Second
	}
	lock, acquired, err := ensurer.TryAcquireJobLock(ctx, batchID, lockTTL)
	if err != nil {
		return nil, nil, lockTTL, false, ErrBatchImageCancelFailed
	}
	if !acquired || lock == nil {
		return nil, nil, lockTTL, false, nil
	}
	queueFencer, ok := lock.(BatchImageJobLockQueueFencer)
	if !ok || queueFencer == nil {
		_ = lock.Release(context.WithoutCancel(ctx))
		return nil, nil, lockTTL, false, ErrBatchImageCancelFailed
	}
	return queueFencer, lock, lockTTL, true, nil
}

func (s *BatchImagePublicService) appendBatchImageCancelRequestedEvent(ctx context.Context, job *BatchImageJob) {
	if s == nil || s.Repo == nil || job == nil {
		return
	}
	if eventErr := s.Repo.AppendBatchImageEvent(ctx, job.BatchID, "job_cancel_requested", map[string]any{"batch_id": job.BatchID}); eventErr != nil {
		logger.L().Warn("batch_image.cancel_event_failed",
			zap.String("batch_id", job.BatchID),
			zap.Error(eventErr),
		)
	}
}

type batchImageCancelLockGuard struct {
	ctx             context.Context
	operationCancel context.CancelFunc
	refreshCancel   context.CancelFunc
	done            chan struct{}
	mu              sync.Mutex
	err             error
}

func startBatchImageCancelLockRefresh(ctx context.Context, batchID string, lock BatchImageJobLock, ttl time.Duration) (*batchImageCancelLockGuard, error) {
	refresher, ok := lock.(BatchImageJobLockRefresher)
	if !ok || refresher == nil {
		return nil, ErrBatchImageCancelFailed
	}
	if ttl <= 0 {
		ttl = defaultBatchImageCancelLockTTL
	}
	interval := ttl / 3
	if interval <= 0 {
		interval = time.Millisecond
	}
	operationCtx, operationCancel := context.WithCancel(ctx)
	refreshCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	guard := &batchImageCancelLockGuard{
		ctx:             operationCtx,
		operationCancel: operationCancel,
		refreshCancel:   cancel,
		done:            make(chan struct{}),
	}
	go func() {
		defer close(guard.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-refreshCtx.Done():
				return
			case <-ticker.C:
				refreshCallCtx, refreshCallCancel := context.WithTimeout(refreshCtx, interval)
				err := refresher.Refresh(refreshCallCtx, ttl)
				refreshCallCancel()
				if err != nil && refreshCtx.Err() == nil {
					logger.L().Warn("batch_image.cancel_lock_refresh_failed",
						zap.String("batch_id", batchID),
						zap.Error(err),
					)
					guard.fail(err)
					return
				}
			}
		}
	}()
	return guard, nil
}

func (g *batchImageCancelLockGuard) Context() context.Context {
	if g == nil || g.ctx == nil {
		return context.Background()
	}
	return g.ctx
}

func (g *batchImageCancelLockGuard) fail(err error) {
	if g == nil || err == nil {
		return
	}
	g.mu.Lock()
	firstFailure := g.err == nil
	if firstFailure {
		g.err = err
	}
	g.mu.Unlock()
	if firstFailure && g.operationCancel != nil {
		g.operationCancel()
	}
}

func (g *batchImageCancelLockGuard) Err() error {
	if g == nil {
		return ErrBatchImageCancelFailed
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.err
}

func (g *batchImageCancelLockGuard) Stop() {
	if g == nil {
		return
	}
	if g.refreshCancel != nil {
		g.refreshCancel()
	}
	if g.done != nil {
		<-g.done
	}
	if g.operationCancel != nil {
		g.operationCancel()
	}
}

func (s *BatchImagePublicService) ensureBatchImageCancelContinuation(
	ctx context.Context,
	queueFencer BatchImageJobLockQueueFencer,
	job *BatchImageJob,
	providerStatus *BatchProviderStatus,
) (bool, error) {
	if s == nil || s.Repo == nil || queueFencer == nil || job == nil {
		return false, ErrBatchImageCancelFailed
	}
	if providerStatus != nil {
		outputRef := strings.TrimSpace(providerStatus.ProviderOutputRef)
		if outputRef != "" && outputRef != strings.TrimSpace(batchImageDerefString(job.ProviderOutputRef)) {
			if err := s.Repo.UpdateBatchImageJobProviderOutputRef(ctx, job.BatchID, outputRef); err != nil {
				return false, ErrBatchImageCancelFailed
			}
			job.ProviderOutputRef = &outputRef
		}
	}
	restored, err := queueFencer.EnsureEnqueued(ctx)
	if err != nil {
		return false, ErrBatchImageCancelFailed
	}
	if restored && providerStatus != nil {
		if eventErr := s.Repo.AppendBatchImageEvent(ctx, job.BatchID, "provider_terminal_queue_recovered", map[string]any{
			"provider_state": string(providerStatus.InternalState),
			"source":         "cancel_reconciliation",
		}); eventErr != nil {
			logger.L().Warn("batch_image.cancel_recovery_event_failed",
				zap.String("batch_id", job.BatchID),
				zap.Error(eventErr),
			)
		}
	}
	return restored, nil
}

func (s *BatchImagePublicService) reloadBatchImagePublicBatch(ctx context.Context, owner BatchImageOwner, batchID string) (*BatchImagePublicBatch, error) {
	updated, err := s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, batchID)
	if err != nil {
		return nil, err
	}
	return BatchImageJobToPublic(updated), nil
}

func isTerminalBatchProviderStatus(status *BatchProviderStatus) bool {
	if status == nil {
		return false
	}
	switch status.InternalState {
	case BatchProviderStateSucceeded, BatchProviderStateFailed, BatchProviderStateExpired, BatchProviderStateCancelled:
		return true
	default:
		return false
	}
}

func (s *BatchImagePublicService) validateSubmitRequest(req BatchImageSubmitRequest) (BatchImageSubmitRequest, error) {
	req.Model = strings.TrimSpace(req.Model)
	req.TaskName = strings.TrimSpace(req.TaskName)
	req.ParentBatchID = strings.TrimSpace(req.ParentBatchID)
	req.Provider = strings.TrimSpace(req.Provider)
	req.Lane = strings.ToLower(strings.TrimSpace(req.Lane))
	switch req.Lane {
	case "":
	case "realtime":
		if req.Provider == BatchImageProviderOpenAIBatch {
			return req, ErrBatchImageUnsupportedProvider
		}
	case "economy":
		if req.Provider != "" && req.Provider != BatchImageProviderOpenAIBatch {
			return req, ErrBatchImageUnsupportedProvider
		}
		req.Provider = BatchImageProviderOpenAIBatch
	default:
		return req, ErrBatchImageInvalidItems
	}
	if req.Provider == BatchImageProviderOpenAIBatch {
		if !IsGPTImageGenerationModel(req.Model) {
			return req, ErrBatchImageUnsupportedProvider
		}
		if batchImageRequestHasReferences(req) || strings.TrimSpace(req.Complexity) != "" || req.FrameCount != nil || req.FrameDurationMS != nil || batchImageGenerationOnlyMime(normalizeBatchImageOutputMime(req.ResponseMimeType)) {
			return req, ErrBatchImageProviderInvalidInput
		}
	}
	req.ResponseMimeType = strings.TrimSpace(req.ResponseMimeType)
	req.AspectRatio = strings.TrimSpace(req.AspectRatio)
	req.ImageSize = strings.TrimSpace(req.ImageSize)
	if req.Model == "" {
		return req, ErrBatchImageInvalidModel
	}
	modelPlatform, ok := batchImageModelPlatform(req.Model)
	if !ok {
		return req, ErrBatchImageInvalidModel
	}
	if (isWorkBuddyImageModel(req.Model) && req.Provider != "" && req.Provider != BatchImageProviderWorkBuddy) || (req.Provider == BatchImageProviderWorkBuddy && !isWorkBuddyImageModel(req.Model)) {
		return req, ErrBatchImageUnsupportedProvider
	}
	if (req.Model == "muse-image" && req.Provider != "" && req.Provider != BatchImageProviderMuse) || (req.Provider == BatchImageProviderMuse && req.Model != "muse-image") {
		return req, ErrBatchImageUnsupportedProvider
	}
	if req.TaskName == "" {
		req.TaskName = defaultBatchImageTaskName(time.Now())
	}
	if len(req.TaskName) > 255 {
		req.TaskName = truncateBatchImageMessage(req.TaskName, 255)
	}
	if req.Provider != "" && !IsSupportedBatchImageProvider(req.Provider) {
		return req, ErrBatchImageUnsupportedProvider
	}
	if req.Provider != "" && batchImageProviderPlatform(req.Provider) != modelPlatform {
		return req, ErrBatchImageUnsupportedProvider
	}
	if len(req.Items) == 0 {
		return req, ErrBatchImageInvalidItems
	}
	maxItems := s.maxItems()
	if req.Provider == BatchImageProviderOpenAIBatch {
		if req.ImageSize == "" {
			req.ImageSize = s.defaultImageSize()
		}
		if strings.EqualFold(req.ImageSize, "1K") {
			maxItems = 500
			if s != nil && s.Config != nil && s.Config.BatchImage.OpenAIBatchMaxItemsPerJob1K > 0 {
				maxItems = min(50000, s.Config.BatchImage.OpenAIBatchMaxItemsPerJob1K)
			}
		}
	}
	if len(req.Items) > maxItems {
		return req, ErrBatchImageInvalidItems
	}
	// Validation is called more than once across preflight, idempotency lookup,
	// and durable submission. Clone slice-backed fields before normalization so
	// one pass cannot append shared references into the caller's request and
	// make a later pass apply them a second time.
	req.Items = append([]BatchImageSubmitItem(nil), req.Items...)
	for index := range req.Items {
		req.Items[index].ReferenceImages = append(
			[]BatchImageReferenceInput(nil),
			req.Items[index].ReferenceImages...,
		)
	}
	req.SharedReferenceImages = append(
		[]BatchImageSharedReferenceInput(nil),
		req.SharedReferenceImages...,
	)
	bridge := s.bridgeModel(req.Model)
	if imageBridgeProviderForModel(req.Model) != "" {
		if bridge == nil || (req.Provider != "" && req.Provider != imageBridgeProviderForModel(req.Model)) {
			return req, ErrBatchImageInvalidModel
		}
		if req.ImageSize == "" {
			req.ImageSize = bridge.DefaultImageSize
		}
		if req.AspectRatio == "" {
			req.AspectRatio = bridge.DefaultAspectRatio
		}
	}
	if req.ResponseMimeType == "" {
		req.ResponseMimeType = s.defaultResponseMimeType()
	}
	if req.ImageSize == "" {
		req.ImageSize = s.defaultImageSize()
	}
	if isWorkBuddyImageModel(req.Model) && (req.AspectRatio != "" || req.ImageSize != "1K" || req.ResponseMimeType != "image/png") {
		return req, ErrBatchImageInvalidItems
	}
	if req.Model == "muse-image" && (req.AspectRatio != "" || req.ImageSize != "1K" || req.ResponseMimeType != "image/png") {
		return req, ErrBatchImageInvalidItems
	}
	req.ImageSize = strings.ToUpper(req.ImageSize)
	native := OpenAIImageBatchItemRequest{
		Model: req.Model, ImageSize: req.ImageSize, ResponseMimeType: req.ResponseMimeType,
		Quality:         req.Quality,
		Complexity:      req.Complexity,
		Background:      req.Background,
		FrameCount:      req.FrameCount,
		FrameDurationMS: req.FrameDurationMS,
	}
	isOpenAIGPT := modelPlatform == PlatformOpenAI && bridge == nil && isOpenAIImageBatchModel(req.Model)
	if !native.normalizeOptions(isOpenAIGPT, batchImageRequestHasReferences(req)) {
		return req, ErrBatchImageInvalidItems
	}
	req.Quality, req.Complexity, req.Background = native.Quality, native.Complexity, native.Background
	if isOpenAIGPT {
		req.ResponseMimeType = native.ResponseMimeType
	}
	if bridge != nil {
		if bridge.size(req.ImageSize, req.AspectRatio) == "" || !slices.Contains(bridge.ResponseMimeTypes, req.ResponseMimeType) {
			return req, ErrBatchImageInvalidItems
		}
	} else {
		switch req.ImageSize {
		case "1K":
		case "2K", "4K":
			if !isImage25SupportedAspectRatio(req.AspectRatio) {
				return req, ErrBatchImageInvalidItems
			}
			if s == nil || s.Config == nil || !s.Config.ImageUpscale.Active() {
				return req, ErrBatchImageUpscaleUnavailable
			}
		default:
			return req, ErrBatchImageInvalidItems
		}
	}
	if modelPlatform == PlatformOpenAI && bridge == nil {
		if _, err := batchImageOpenAI1KSizeForAspectRatio(req.AspectRatio); err != nil {
			return req, infraerrors.Newf(
				http.StatusBadRequest,
				"BATCH_IMAGE_INVALID_ITEMS",
				"unsupported aspect ratio %q for %s; supported aspect ratios: 1:1, 2:3, 3:2, 3:4, 4:3, 4:5, 5:4, 9:16, 16:9, 21:9",
				strings.TrimSpace(req.AspectRatio),
				strings.TrimSpace(req.Model),
			)
		}
	}
	req.Metadata = sanitizeBatchImageMetadata(req.Metadata)
	sharedReferences, err := normalizeBatchImageSharedReferenceInputs(
		req.SharedReferenceImages,
	)
	if err != nil {
		return req, err
	}
	usedSharedReferences := make(map[string]struct{}, len(sharedReferences))

	seen := make(map[string]struct{}, len(req.Items))
	totalReferenceImages := 0
	totalInlineReferenceBytes := 0
	maxOutputs := s.maxOutputImagesPerJob(req.ImageSize)
	if req.Provider == BatchImageProviderOpenAIBatch && req.ImageSize == "1K" {
		maxOutputs = maxItems
	}
	totalOutputImages := 0
	expandedItems := make([]BatchImageSubmitItem, 0, len(req.Items))
	for i := range req.Items {
		resolvedReferences, resolveErr := resolveBatchImageReferenceInputs(
			req.Items[i].ReferenceImages,
			sharedReferences,
			usedSharedReferences,
		)
		if resolveErr != nil {
			return req, resolveErr
		}
		if bridge != nil && (len(resolvedReferences) > bridge.MaxReferenceImages || utf8.RuneCountInString(req.Items[i].Prompt) > 6000 || req.Items[i].OutputCount > 1) {
			return req, ErrBatchImageInvalidItems
		}
		if isWorkBuddyImageModel(req.Model) {
			if len(resolvedReferences) != workBuddyImageReferenceCount(req.Model) || req.Items[i].OutputCount > 1 {
				return req, ErrBatchImageInvalidItems
			}
			for _, ref := range resolvedReferences {
				if len(ref.Data) > 8<<20 {
					return req, ErrBatchImageInvalidItems
				}
			}
		}
		if req.Model == "muse-image" && (len(resolvedReferences) > 1 || req.Items[i].OutputCount > 1) {
			return req, ErrBatchImageInvalidItems
		}
		req.Items[i].ReferenceImages = resolvedReferences
		req.Items[i].CustomID = strings.TrimSpace(req.Items[i].CustomID)
		if req.Items[i].CustomID == "" {
			req.Items[i].CustomID = fmt.Sprintf("item_%06d", i+1)
		}
		outputCount := req.Items[i].OutputCount
		if outputCount == 0 {
			outputCount = 1
		}
		if outputCount < 1 || outputCount > s.maxOutputImagesPerItem() {
			return req, ErrBatchImageInvalidItems
		}
		totalOutputImages += outputCount
		if totalOutputImages > maxOutputs {
			return req, ErrBatchImageTooManyOutputImages
		}
		req.Items[i].Prompt = strings.TrimSpace(req.Items[i].Prompt)
		if req.Items[i].Prompt == "" {
			return req, ErrBatchImageInvalidItems
		}
		if utf8.RuneCountInString(req.Items[i].Prompt) > s.maxPromptChars() {
			return req, ErrBatchImagePromptTooLong
		}
		referenceCount, inlineReferenceBytes, err := normalizeBatchImageReferenceInputs(req.Model, &req.Items[i])
		if err != nil {
			return req, err
		}
		totalReferenceImages += referenceCount * outputCount
		if totalReferenceImages > s.maxReferenceImagesPerJob() {
			return req, ErrBatchImageTooManyReferenceImages
		}
		totalInlineReferenceBytes += inlineReferenceBytes * outputCount
		if totalInlineReferenceBytes > s.maxReferenceInlineBytesPerJob() {
			return req, ErrBatchImageReferenceImagesTooLarge
		}
		for repeatIndex := 1; repeatIndex <= outputCount; repeatIndex++ {
			expanded := req.Items[i]
			expanded.OutputCount = 0
			if outputCount > 1 {
				expanded.CustomID = fmt.Sprintf("%s_%0*d", req.Items[i].CustomID, batchImageRepeatSuffixWidth(outputCount), repeatIndex)
			}
			if _, ok := seen[expanded.CustomID]; ok {
				return req, ErrBatchImageDuplicateCustomIDInRequest
			}
			seen[expanded.CustomID] = struct{}{}
			expandedItems = append(expandedItems, expanded)
		}
	}
	if len(usedSharedReferences) != len(sharedReferences) {
		return req, ErrBatchImageInvalidReferenceImage
	}
	// Shared references are a compact transport representation only. Clear
	// them after expansion so legacy and compact requests have the same
	// semantic request hash and therefore the same idempotency behavior.
	req.SharedReferenceImages = nil
	req.Items = expandedItems
	return req, nil
}

func normalizeBatchImageReferenceInputs(model string, item *BatchImageSubmitItem) (int, int, error) {
	if item == nil || len(item.ReferenceImages) == 0 {
		return 0, 0, nil
	}
	maxRefs := maxBatchImageReferenceImagesForModel(model)
	if maxRefs <= 0 || len(item.ReferenceImages) > maxRefs {
		return 0, 0, ErrBatchImageTooManyReferenceImages
	}
	out := make([]BatchImageReferenceInput, 0, len(item.ReferenceImages))
	inlineBytes := 0
	for _, ref := range item.ReferenceImages {
		normalized, err := normalizeBatchImageReferenceInput(ref)
		if err != nil {
			return 0, 0, err
		}
		// gs:// references are a Gemini/Vertex transport. OpenAI Images receives
		// only server-validated inline bytes so a private object URI can never be
		// forwarded as if it were a public image URL.
		if (isWorkBuddyImageModel(model) || model == "muse-image" || imageBridgeProviderForModel(model) != "" || IsGPTImageGenerationModel(model)) && strings.TrimSpace(normalized.FileURI) != "" {
			return 0, 0, ErrBatchImageInvalidReferenceImage
		}
		inlineBytes += len(normalized.Data)
		out = append(out, normalized)
	}
	item.ReferenceImages = out
	return len(out), inlineBytes, nil
}

func normalizeBatchImageSharedReferenceInputs(
	inputs []BatchImageSharedReferenceInput,
) (map[string]BatchImageReferenceInput, error) {
	if len(inputs) == 0 {
		return map[string]BatchImageReferenceInput{}, nil
	}
	out := make(map[string]BatchImageReferenceInput, len(inputs))
	for _, shared := range inputs {
		sharedID := strings.TrimSpace(shared.SharedReferenceID)
		if sharedID == "" || len(sharedID) > 100 {
			return nil, ErrBatchImageInvalidReferenceImage
		}
		if _, exists := out[sharedID]; exists {
			return nil, ErrBatchImageInvalidReferenceImage
		}
		normalized, err := normalizeBatchImageReferenceInput(
			BatchImageReferenceInput{
				MimeType: shared.MimeType,
				Data:     shared.Data,
				FileURI:  shared.FileURI,
			},
		)
		if err != nil {
			return nil, err
		}
		out[sharedID] = normalized
	}
	return out, nil
}

func resolveBatchImageReferenceInputs(
	inputs []BatchImageReferenceInput,
	shared map[string]BatchImageReferenceInput,
	used map[string]struct{},
) ([]BatchImageReferenceInput, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	out := make([]BatchImageReferenceInput, 0, len(inputs))
	for _, ref := range inputs {
		sharedID := strings.TrimSpace(ref.SharedReferenceID)
		if sharedID == "" {
			out = append(out, ref)
			continue
		}
		if len(ref.Data) > 0 ||
			strings.TrimSpace(ref.FileURI) != "" ||
			strings.TrimSpace(ref.MimeType) != "" {
			return nil, ErrBatchImageInvalidReferenceImage
		}
		payload, exists := shared[sharedID]
		if !exists {
			return nil, ErrBatchImageInvalidReferenceImage
		}
		ref.SharedReferenceID = ""
		ref.MimeType = payload.MimeType
		ref.Data = payload.Data
		ref.FileURI = payload.FileURI
		used[sharedID] = struct{}{}
		out = append(out, ref)
	}
	return out, nil
}

func normalizeBatchImageReferenceInput(
	ref BatchImageReferenceInput,
) (BatchImageReferenceInput, error) {
	ref.ID = truncateBatchImageMessage(strings.TrimSpace(ref.ID), 80)
	ref.Type = truncateBatchImageMessage(strings.TrimSpace(ref.Type), 40)
	ref.SharedReferenceID = strings.TrimSpace(ref.SharedReferenceID)
	ref.MimeType = normalizeBatchImageReferenceMimeType(ref.MimeType)
	ref.FileURI = strings.TrimSpace(ref.FileURI)
	if ref.SharedReferenceID != "" ||
		ref.MimeType == "" ||
		(len(ref.Data) == 0 && ref.FileURI == "") ||
		(len(ref.Data) > 0 && ref.FileURI != "") ||
		len(ref.Data) > maxBatchImageReferenceImageBytes ||
		(ref.FileURI != "" && !strings.HasPrefix(ref.FileURI, "gs://")) {
		return ref, ErrBatchImageInvalidReferenceImage
	}
	return ref, nil
}

func normalizeBatchImageReferenceMimeType(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "image/jpeg", "image/jpg":
		return "image/jpeg"
	case "image/png":
		return "image/png"
	case "image/webp":
		return "image/webp"
	default:
		return ""
	}
}

func batchImageRepeatSuffixWidth(count int) int {
	if count < 10 {
		return 2
	}
	return len(strconv.Itoa(count))
}

func maxBatchImageReferenceImagesForModel(model string) int {
	if isWorkBuddyImageModel(model) {
		return workBuddyImageReferenceCount(model)
	}
	if strings.TrimSpace(model) == KieSeedream55Model {
		return kieImageMaxReferenceCount
	}
	if imageBridgeProviderForModel(model) != "" {
		return 14
	}
	if model == "muse-image" {
		return 1
	}
	model = strings.ToLower(strings.TrimSpace(model))
	if IsGPTImageGenerationModel(model) {
		return 16
	}
	if model == "gemini-nano-banana-3" || strings.HasPrefix(model, "gemini-nano-banana-3-") ||
		strings.Contains(model, "gemini-3.1-flash-image") ||
		strings.Contains(model, "gemini-3.1-flash-lite-image") ||
		strings.Contains(model, "gemini-3-pro-image") {
		return 14
	}
	if strings.Contains(model, "gemini-2.5-flash-image") {
		return 3
	}
	return 0
}

func (s *BatchImagePublicService) selectProviderAndAccountForRequest(ctx context.Context, owner BatchImageOwner, req BatchImageSubmitRequest) (BatchImageProvider, *Account, error) {
	requestedProvider, model := req.Provider, req.Model
	listAccounts, err := s.batchImageAccountsForOwner(ctx, owner)
	if err != nil {
		return nil, nil, err
	}
	providers := batchImageProviderSelectionOrder(requestedProvider, model)
	for _, providerName := range providers {
		provider, ok := s.ProviderRegistry.Get(providerName)
		if !ok || provider == nil || !batchImageProviderSubmissionAvailable(provider) {
			continue
		}
		accounts, err := listAccounts(batchImageProviderPlatform(providerName))
		if err != nil {
			return nil, nil, err
		}
		// 与普通账号调度一致：priority 数值越小越优先；OpenAI 同优先级优先显式映射的 API Key 账号，再按 ID 排序。
		sort.SliceStable(accounts, func(i, j int) bool {
			if providerName == BatchImageProviderOpenAI {
				return compareOpenAIBatchImageAccountOrder(accounts[i], accounts[j], model) < 0
			}
			if accounts[i].Priority != accounts[j].Priority {
				return accounts[i].Priority < accounts[j].Priority
			}
			return accounts[i].ID < accounts[j].ID
		})
		eligible := make([]Account, 0, len(accounts))
		for i := range accounts {
			account := accounts[i]
			if !account.IsSchedulable() || account.IsPaidFallback() || !batchImageAccountSupportsProviderModel(providerName, &account, model) {
				continue
			}
			if providerName == BatchImageProviderOpenAIBatch {
				if _, ok := openAIBatchAccountSupportsModel(&account, model, s.Config); !ok || !supportsBatchImageSourceSize(&account, req.AspectRatio) || !provider.SupportsAccount(&account) {
					continue
				}
				eligible = append(eligible, account)
				continue
			}
			if providerName == BatchImageProviderOpenAI && !supportsBatchImageSourceSize(&account, req.AspectRatio) {
				continue
			}
			if provider.SupportsAccount(&account) {
				eligible = append(eligible, account)
			}
		}
		if providerName == BatchImageProviderOpenAIBatch && len(eligible) > 0 {
			selected, ok, err := s.pickOpenAIBatchAccount(ctx, eligible)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				return provider, &selected, nil
			}
			continue
		}
		if providerName == BatchImageProviderWan {
			eligible = orderWanImageAccounts(ctx, provider, eligible, model, batchImageRequestHasReferences(req))
		}
		if len(eligible) > 0 {
			selected := eligible[0]
			if providerName == BatchImageProviderOpenAI {
				selected = pickOpenAIBatchImageTopTierAccount(eligible, model)
			}
			return provider, &selected, nil
		}
	}
	if requestedProvider != "" {
		return nil, nil, ErrBatchImageNoAccountAvailable
	}
	return nil, nil, ErrBatchImageNoAccountAvailable
}

func (s *BatchImagePublicService) pickOpenAIBatchAccount(ctx context.Context, eligible []Account) (Account, bool, error) {
	if len(eligible) == 0 {
		return Account{}, false, nil
	}
	counter, hasCounter := s.Repo.(BatchImageAccountInflightCounter)
	if !hasCounter {
		return eligible[0], true, nil
	}
	limit := openAIBatchInflightLimit(s.Config)
	for i := 0; i < len(eligible); {
		prio := eligible[i].Priority
		bestIdx := -1
		bestInflight := 0
		for ; i < len(eligible) && eligible[i].Priority == prio; i++ {
			n, err := counter.CountInflightBatchImageJobsByAccountAndProvider(ctx, eligible[i].ID, BatchImageProviderOpenAIBatch)
			if err != nil {
				return Account{}, false, err
			}
			if n >= limit {
				continue
			}
			if bestIdx < 0 || n < bestInflight {
				bestIdx = i
				bestInflight = n
			}
		}
		if bestIdx >= 0 {
			return eligible[bestIdx], true, nil
		}
	}
	return Account{}, false, nil
}

func (s *BatchImagePublicService) listCandidateAccounts(ctx context.Context, groupID *int64, platform string) ([]Account, error) {
	if s.AccountRepo == nil {
		return nil, ErrBatchImageNoAccountAvailable
	}
	if groupID != nil && *groupID > 0 {
		return s.AccountRepo.ListSchedulableByGroupIDAndPlatform(ctx, *groupID, platform)
	}
	if s.Config.SimpleModeGroupIsolationEnabled() {
		return s.AccountRepo.ListSchedulableUngroupedByPlatform(ctx, platform)
	}
	return s.AccountRepo.ListSchedulableByPlatform(ctx, platform)
}

func (s *BatchImagePublicService) ensureGroupAllowsBatchImage(ctx context.Context, groupID *int64, models ...string) error {
	if groupID == nil || *groupID <= 0 {
		return nil
	}
	if s.GroupRepo == nil {
		return ErrBatchImageSettlementPricingMissing
	}
	group, err := s.GroupRepo.GetByIDLite(ctx, *groupID)
	if err != nil || group == nil {
		return ErrBatchImageSettlementPricingMissing
	}
	if !group.AllowBatchImageGeneration {
		return ErrBatchImageGroupDisabled
	}
	platform := NormalizeGroupPlatform(group.Platform)
	if platform != PlatformGemini && platform != PlatformOpenAI {
		return ErrBatchImageGroupDisabled
	}
	if len(models) > 0 && strings.TrimSpace(models[0]) != "" {
		modelPlatform, ok := batchImageModelPlatform(models[0])
		if !ok || platform != modelPlatform || !group.ModelAllowlist.Allows(models[0]) {
			return ErrBatchImageGroupDisabled
		}
	}
	return nil
}

func (s *BatchImagePublicService) batchImageGroupPlatform(ctx context.Context, groupID *int64) (string, error) {
	if groupID == nil || *groupID <= 0 {
		return "", nil
	}
	if s == nil || s.GroupRepo == nil {
		return "", ErrBatchImageSettlementPricingMissing
	}
	group, err := s.GroupRepo.GetByIDLite(ctx, *groupID)
	if err != nil || group == nil {
		return "", ErrBatchImageSettlementPricingMissing
	}
	return NormalizeGroupPlatform(group.Platform), nil
}

// batchImageUsesOpenAIWalletPricing reports whether the configured group image
// card is already expressed in the wallet's internal unit. Subscription and
// legacy missing-type groups intentionally keep the legacy normalization rules;
// this mirrors the ordinary OpenAI usage finalization boundary.
func batchImageUsesOpenAIWalletPricing(provider string, group *Group) bool {
	return batchImageProviderTraits(provider).OpenAIWalletPricing &&
		group != nil &&
		NormalizeGroupPlatform(group.Platform) == PlatformOpenAI &&
		group.SubscriptionType == SubscriptionTypeStandard
}

func (s *BatchImagePublicService) resolvePricingSnapshot(ctx context.Context, owner BatchImageOwner, req BatchImageSubmitRequest, provider string, account *Account) (*BatchImagePricingSnapshot, error) {
	unit := -1.0
	groupMultiplier := 1.0
	discountMultiplier := defaultBatchImageDiscountMultiplier
	holdMultiplier := defaultBatchImageHoldMultiplier
	var group *Group
	if owner.GroupID != nil && *owner.GroupID > 0 {
		if s.GroupRepo == nil {
			return nil, ErrBatchImageSettlementPricingMissing
		}
		var err error
		group, err = s.GroupRepo.GetByIDLite(ctx, *owner.GroupID)
		if err != nil || group == nil {
			return nil, ErrBatchImageSettlementPricingMissing
		}
		if (!owner.StudioWallet && !group.AllowBatchImageGeneration) ||
			(owner.usesStudioWalletRouting() && (!isImageStudioWalletGroup(group) || !group.ModelAllowlist.Allows(req.Model))) {
			return nil, ErrBatchImageGroupDisabled
		}
		groupDefaultMultiplier := group.RateMultiplier
		if groupDefaultMultiplier < 0 {
			groupDefaultMultiplier = 0
		}
		effectiveGroupMultiplier := groupDefaultMultiplier
		if s.UserGroupRateRepo != nil {
			userRate, rateErr := s.UserGroupRateRepo.GetByUserAndGroup(ctx, owner.UserID, group.ID)
			if rateErr != nil {
				return nil, ErrBatchImageSettlementPricingMissing
			}
			if userRate != nil {
				effectiveGroupMultiplier = *userRate
			}
		}
		groupMultiplier = effectiveGroupMultiplier
		if group.ImageRateIndependent {
			groupMultiplier = group.ImageRateMultiplier
		}
		if groupMultiplier < 0 {
			groupMultiplier = 0
		}
		discountMultiplier = group.BatchImageDiscountMultiplier
		if discountMultiplier < 0 {
			discountMultiplier = 0
		}
		if group.BatchImageHoldMultiplier >= 0 {
			holdMultiplier = group.BatchImageHoldMultiplier
		}
		if owner.usesStudioWalletRouting() {
			unit, err = imageStudioWalletUnitPrice(group, req.Model, req.ImageSize)
			if err != nil {
				return nil, err
			}
			discountMultiplier = 1
		} else {
			if configuredUnit := group.GetImagePrice(req.ImageSize); configuredUnit != nil && *configuredUnit >= 0 {
				unit = *configuredUnit
			}
			if modelUnit, configured, err := batchImageNativeModelPrice(group, req, provider); err != nil {
				return nil, err
			} else if configured {
				unit = modelUnit
			}
		}
	}
	if unit < 0 {
		if s.Pricing == nil {
			return nil, ErrBatchImageSettlementPricingMissing
		}
		resolvedUnit, err := s.Pricing.BatchImageUnitPrice(ctx, &BatchImageJob{
			Provider:  provider,
			Model:     req.Model,
			ImageSize: req.ImageSize,
		})
		if err != nil || resolvedUnit < 0 {
			return nil, ErrBatchImageSettlementPricingMissing
		}
		unit = resolvedUnit
	}
	if (provider == BatchImageProviderMuse || provider == BatchImageProviderWorkBuddy || isImageBridgeProvider(provider)) && (unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0)) {
		return nil, ErrBatchImageSettlementPricingMissing
	}
	// Customer pricing is independent of the discount on the upstream invoice.
	traits := batchImageProviderTraits(provider)
	if traits.OpenAIWalletPricing && !traits.UserBatchDiscountByDefault {
		discountMultiplier = 1
		if provider == BatchImageProviderOpenAIBatch && s.Config != nil {
			if d := s.Config.BatchImage.OpenAIBatchUserDiscountMultiplier; d > 0 && d <= 1 {
				discountMultiplier = d
			}
		}
		holdMultiplier = math.Max(holdMultiplier, discountMultiplier)
	}
	// 定价不变式：hold 比例不得低于 discount 比例，否则成功率足够高时
	// actualCost > holdAmount，结算永远失败、冻结余额无法解冻。
	// 管理端已校验新配置，此处兜底钳制存量脏数据。
	if holdMultiplier < discountMultiplier {
		logger.L().Warn("batch_image.hold_multiplier_below_discount_clamped",
			zap.Float64("hold_multiplier", holdMultiplier),
			zap.Float64("discount_multiplier", discountMultiplier),
		)
		holdMultiplier = discountMultiplier
	}
	accountMultiplier := 1.0
	if account != nil {
		accountMultiplier = account.BillingRateMultiplier()
	}
	if accountMultiplier < 0 {
		accountMultiplier = 0
	}
	currency := "USD"
	if resolver, ok := s.Pricing.(*BatchImageModelPricingResolver); ok && resolver.Resolver != nil {
		policy := resolver.Resolver.billingService.currentCurrencyPolicy()
		currency = policy.SettlementCurrency
		if currency == "CNY" && !owner.usesStudioWalletRouting() && !batchImageUsesOpenAIWalletPricing(provider, group) {
			unit *= policy.USDToCNYRate
		}
	}
	standardUnitPrice := unit * groupMultiplier * accountMultiplier
	billableUnitPrice := standardUnitPrice * discountMultiplier
	holdUnitPrice := standardUnitPrice * holdMultiplier
	return &BatchImagePricingSnapshot{
		Currency:                currency,
		BaseUnitPrice:           unit,
		GroupRateMultiplier:     groupMultiplier,
		AccountRateMultiplier:   accountMultiplier,
		BatchDiscountMultiplier: discountMultiplier,
		HoldMultiplier:          holdMultiplier,
		BillableUnitPrice:       billableUnitPrice,
		HoldUnitPrice:           holdUnitPrice,
		EstimatedCost:           billableUnitPrice * float64(len(req.Items)),
		HoldAmount:              holdUnitPrice * float64(len(req.Items)),
	}, nil
}

func (s *BatchImagePublicService) enabled() bool {
	return s != nil && s.Repo != nil && s.AccountRepo != nil && s.Config != nil && s.Config.BatchImage.Enabled
}

func (s *BatchImagePublicService) invalidateAuthCache(ctx context.Context, userID int64) {
	if s != nil && s.AuthCache != nil && userID > 0 {
		s.AuthCache.InvalidateAuthCacheByUserID(ctx, userID)
	}
}

func (s *BatchImagePublicService) maxItems() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxItemsPerJobDefault > 0 {
		return s.Config.BatchImage.MaxItemsPerJobDefault
	}
	return defaultBatchImageMaxItems
}

func (s *BatchImagePublicService) maxOutputImagesPerJob(imageSize string) int {
	globalLimit := defaultBatchImageMaxOutputImages
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxOutputImagesPerJob > 0 {
		globalLimit = s.Config.BatchImage.MaxOutputImagesPerJob
	}

	tierLimit := globalLimit
	switch strings.ToUpper(strings.TrimSpace(imageSize)) {
	case "1K":
		tierLimit = defaultBatchImageMaxOutputImages
		if s != nil && s.Config != nil && s.Config.BatchImage.MaxOutputImagesPerJob1K > 0 {
			tierLimit = s.Config.BatchImage.MaxOutputImagesPerJob1K
		}
	case "2K":
		tierLimit = defaultBatchImageMaxOutputImages2K
		if s != nil && s.Config != nil && s.Config.BatchImage.MaxOutputImagesPerJob2K > 0 {
			tierLimit = s.Config.BatchImage.MaxOutputImagesPerJob2K
		}
	case "4K":
		tierLimit = defaultBatchImageMaxOutputImages4K
		if s != nil && s.Config != nil && s.Config.BatchImage.MaxOutputImagesPerJob4K > 0 {
			tierLimit = s.Config.BatchImage.MaxOutputImagesPerJob4K
		}
	}
	if globalLimit < tierLimit {
		return globalLimit
	}
	return tierLimit
}

func (s *BatchImagePublicService) maxOutputImagesPerItem() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxOutputImagesPerItem > 0 {
		return s.Config.BatchImage.MaxOutputImagesPerItem
	}
	return defaultBatchImageMaxOutputCount
}

func (s *BatchImagePublicService) maxPromptChars() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxPromptCharsPerItem > 0 {
		return s.Config.BatchImage.MaxPromptCharsPerItem
	}
	return defaultBatchImageMaxPromptChars
}

func (s *BatchImagePublicService) maxReferenceImagesPerJob() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxReferenceImagesPerJob > 0 {
		return s.Config.BatchImage.MaxReferenceImagesPerJob
	}
	return defaultBatchImageMaxReferenceImages
}

func (s *BatchImagePublicService) maxReferenceInlineBytesPerJob() int {
	if s != nil && s.Config != nil && s.Config.BatchImage.MaxReferenceInlineBytesPerJob > 0 {
		return s.Config.BatchImage.MaxReferenceInlineBytesPerJob
	}
	return defaultBatchImageMaxReferenceBytes
}

func (s *BatchImagePublicService) defaultResponseMimeType() string {
	if s != nil && s.Config != nil && strings.TrimSpace(s.Config.BatchImage.DefaultResponseMimeType) != "" {
		return strings.TrimSpace(s.Config.BatchImage.DefaultResponseMimeType)
	}
	return defaultBatchImageResponseMime
}

func (s *BatchImagePublicService) defaultImageSize() string {
	if s != nil && s.Config != nil && strings.TrimSpace(s.Config.BatchImage.DefaultImageSize) != "" {
		return strings.TrimSpace(s.Config.BatchImage.DefaultImageSize)
	}
	return defaultBatchImageImageSize
}

func BatchImageJobToPublic(job *BatchImageJob) *BatchImagePublicBatch {
	if job == nil {
		return nil
	}
	holdAmount := job.EstimatedCost
	if job.HoldAmount != nil {
		holdAmount = *job.HoldAmount
	}
	var publicError *BatchImagePublicError
	if code := strings.TrimSpace(batchImageDerefString(job.LastErrorCode)); code != "" {
		message := batchImagePublicErrorMessage(
			code,
			batchImageDerefString(job.LastErrorMessage),
		)
		if message == "" {
			message = code
		}
		publicError = &BatchImagePublicError{
			Code:    code,
			Message: message,
			Source:  "service",
		}
	}
	return &BatchImagePublicBatch{
		ID:              job.BatchID,
		Object:          "image.batch",
		TaskName:        batchImagePublicTaskName(job),
		ParentBatchID:   job.ParentBatchID,
		Status:          PublicBatchImageStatus(job.Status),
		Model:           job.Model,
		ImageSize:       job.ImageSize,
		Provider:        job.Provider,
		ItemCount:       job.ItemCount,
		SuccessCount:    job.SuccessCount,
		FailCount:       job.FailCount,
		EstimatedCost:   job.EstimatedCost,
		HoldAmount:      holdAmount,
		ActualCost:      job.ActualCost,
		CreatedAt:       job.CreatedAt.Unix(),
		SubmittedAt:     batchImageUnixPtr(job.SubmittedAt),
		SettledAt:       batchImageUnixPtr(job.SettledAt),
		DownloadedAt:    batchImageUnixPtr(job.DownloadedAt),
		OutputExpiresAt: batchImageUnixPtr(job.OutputExpiresAt),
		OutputDeletedAt: batchImageUnixPtr(job.OutputDeletedAt),
		Error:           publicError,
	}
}

func BatchImageItemToPublic(item *BatchImageItem) BatchImagePublicItem {
	return BatchImageItemToPublicForJob(nil, item, time.Now().UTC())
}

// BatchImageItemToPublicForJob builds the public item representation and attaches a
// composite media_ref (batch_id + custom_id + output_index). PreviewSize comes from
// thumbnails and is intentionally NOT copied into MediaProbe.
func BatchImageItemToPublicForJob(job *BatchImageJob, item *BatchImageItem, now time.Time) BatchImagePublicItem {
	out := BatchImagePublicItem{
		CustomID:      item.CustomID,
		Status:        "failed",
		PromptPreview: item.PromptPreview,
		MimeType:      item.MimeType,
		FileExtension: item.FileExtension,
		ImageCount:    item.ImageCount,
	}
	batchID := strings.TrimSpace(item.JobID)
	if job != nil && strings.TrimSpace(job.BatchID) != "" {
		batchID = strings.TrimSpace(job.BatchID)
	}
	if batchID != "" && strings.TrimSpace(item.CustomID) != "" {
		// Mirror BatchImageDownloadService.getCompletedJob / resolveDownloadableItem:
		// only completed jobs with non-deleted, non-expired outputs can be fetched.
		jobOutputAvailable := job != nil &&
			job.Status == BatchImageJobStatusCompleted &&
			job.OutputDeletedAt == nil &&
			(job.OutputExpiresAt == nil || now.Before(*job.OutputExpiresAt))
		isArchived := IsArchivedBatchImageItem(item)
		parentID := ""
		if job != nil && job.ParentBatchID != nil && strings.TrimSpace(*job.ParentBatchID) != "" {
			parentID = strings.TrimSpace(*job.ParentBatchID)
		}
		mime := strings.TrimSpace(batchImageDerefString(item.MimeType))
		buildRef := func(outputIdx int) MediaAssetRef {
			idxCopy := outputIdx
			var fetchable bool
			var fetchPath string
			var deliveryMode string
			switch {
			case item.Status == BatchImageItemStatusResultAvailable && isArchived:
				deliveryMode = "result_archive"
				fetchable = jobOutputAvailable
				if fetchable {
					fetchPath = "/image/jobs/" + url.PathEscape(batchID) + "/result-files"
				}
			case item.Status == BatchImageItemStatusSuccess:
				deliveryMode = "direct"
				fetchable = jobOutputAvailable && item.ImageCount > outputIdx
				if fetchable {
					fetchPath = "/image/jobs/" + url.PathEscape(batchID) + "/items/" + url.PathEscape(item.CustomID) + "/content"
					if outputIdx > 0 {
						fetchPath += "?image_index=" + strconv.Itoa(outputIdx)
					}
				}
			}
			return MediaAssetRef{
				ResourceType:     MediaResourceTypeImage,
				ResourceID:       batchID + ":" + item.CustomID + ":" + strconv.Itoa(outputIdx),
				TakeID:           item.CustomID + ":" + strconv.Itoa(outputIdx),
				MimeType:         mime,
				Fetchable:        fetchable,
				FetchPath:        fetchPath,
				DeliveryMode:     deliveryMode,
				ParentResourceID: parentID,
				BatchID:          batchID,
				CustomID:         item.CustomID,
				OutputIndex:      &idxCopy,
				Variant:          "original",
			}
		}
		first := buildRef(0)
		out.MediaRef = &first
		if item.Status == BatchImageItemStatusSuccess && item.ImageCount > 1 {
			refs := make([]MediaAssetRef, 0, item.ImageCount)
			for i := 0; i < item.ImageCount; i++ {
				refs = append(refs, buildRef(i))
			}
			out.MediaRefs = refs
		}
	}
	if item.Status == BatchImageItemStatusPending {
		out.Status = "pending"
		return out
	}
	if item.Status == BatchImageItemStatusSuccess {
		out.Status = "succeeded"
		out.PreviewSize = item.PreviewSize
		return out
	}
	if item.Status == BatchImageItemStatusResultAvailable {
		out.Status = BatchImageItemStatusResultAvailable
		return out
	}
	out.Error = &BatchImagePublicError{
		Code:    batchImageDerefString(item.ErrorCode),
		Message: batchImagePublicErrorMessage(batchImageDerefString(item.ErrorCode), batchImageDerefString(item.ErrorMessage)),
		Source:  batchImageItemErrorSource(item),
	}
	return out
}

func batchImageItemErrorSource(item *BatchImageItem) string {
	if item == nil || item.ErrorCode == nil {
		return ""
	}
	code := strings.TrimSpace(*item.ErrorCode)
	if batchImageDerefString(item.ProviderSourceObject) != "" {
		return "provider"
	}
	switch code {
	case "EMPTY_IMAGE_OUTPUT", "PROVIDER_ITEM_FAILED", "SAFETY_BLOCKED":
		return "provider"
	case "INDEX_OUTPUT_MISSING", "INDEX_PARSE_FAILED", "DUPLICATE_CUSTOM_ID_IN_OUTPUT":
		return "system"
	default:
		return ""
	}
}

func PublicBatchImageStatus(status string) string {
	switch status {
	case BatchImageJobStatusCreated, BatchImageJobStatusUploading:
		return "submitting"
	case BatchImageJobStatusSubmitted:
		return "queued"
	case BatchImageJobStatusRunning:
		return "running"
	case BatchImageJobStatusIndexing:
		return "processing_results"
	case BatchImageJobStatusSettling:
		return "settling"
	case BatchImageJobStatusCompleted:
		return "completed"
	case BatchImageJobStatusFailed:
		return "failed"
	case BatchImageJobStatusCancelled:
		return "cancelled"
	case BatchImageJobStatusOutputDeleted:
		return "output_deleted"
	default:
		return status
	}
}

func HashBatchImageSubmitRequest(req BatchImageSubmitRequest) string {
	req.Metadata = sanitizeBatchImageMetadata(req.Metadata)
	b, _ := json.Marshal(req)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hashBatchImageIdempotencyRequest(req BatchImageSubmitRequest, taskNameProvided bool) string {
	if !taskNameProvided {
		// The display-only default is based on wall-clock time and therefore
		// cannot be part of a stable Idempotency-Key fingerprint.
		req.TaskName = ""
	}
	return HashBatchImageSubmitRequest(req)
}

func batchImageProviderPlatform(provider string) string {
	return batchImageProviderTraits(provider).Platform
}

func batchImageProviderSelectionOrder(requestedProvider string, models ...string) []string {
	if strings.TrimSpace(requestedProvider) != "" {
		return []string{strings.TrimSpace(requestedProvider)}
	}
	if len(models) > 0 {
		if p := imageBridgeProviderForModel(models[0]); p != "" {
			return []string{p}
		}
		if isWorkBuddyImageModel(models[0]) {
			return []string{BatchImageProviderWorkBuddy}
		}
		if models[0] == "muse-image" {
			return []string{BatchImageProviderMuse}
		}
		switch platform, ok := batchImageModelPlatform(models[0]); {
		case !ok:
			return nil
		case platform == PlatformOpenAI:
			return []string{BatchImageProviderOpenAI}
		default:
			return []string{BatchImageProviderGeminiAPI, BatchImageProviderVertex}
		}
	}
	return []string{BatchImageProviderGeminiAPI, BatchImageProviderVertex, BatchImageProviderOpenAI, BatchImageProviderMuse, BatchImageProviderWorkBuddy, BatchImageProviderWan, BatchImageProviderSeedream}
}

func batchImageModelPlatform(model string) (string, bool) {
	if isWorkBuddyImageModel(model) || model == "muse-image" || imageBridgeProviderForModel(model) != "" || isOpenAIImageBatchModel(model) {
		return PlatformOpenAI, true
	}
	if isGeminiCompatibleImageModel(model) {
		return PlatformGemini, true
	}
	return "", false
}

var openAIImageBatchModels = [...]string{
	"gpt-image-2",
	"gpt-image-2.5-flare",
	"gpt-image-2.5-flare-2026-09-08",
	"gpt-image-2.5-sunburst",
	"gpt-image-2.5-sunburst-2026-09-08",
	"gpt-image-2.6-flare",
	"gpt-image-2.6-sunburst",
}

func isOpenAIImageBatchModel(model string) bool {
	return slices.Contains(openAIImageBatchModels[:], strings.ToLower(strings.TrimSpace(model)))
}

// isOpenAIImageBatchMappedModel validates that an OpenAI account's mapped model
// stays inside the same GPT Image family. Community/free relays such as
// rainflow expose bare "gpt-image-2.6" / "gpt-image-2.5" upstream while public
// catalogs keep only the concrete flare/sunburst identifiers.
func isOpenAIImageBatchMappedModel(requestedModel, mappedModel string) bool {
	requested := strings.ToLower(strings.TrimSpace(requestedModel))
	mapped := strings.ToLower(strings.TrimSpace(mappedModel))
	if !isOpenAIImageBatchModel(requested) {
		return false
	}
	if isOpenAIImageBatchModel(mapped) {
		return true
	}
	if strings.HasPrefix(requested, "gpt-image-2.6-") && mapped == "gpt-image-2.6" {
		return true
	}
	if strings.HasPrefix(requested, "gpt-image-2.5-") && mapped == "gpt-image-2.5" {
		return true
	}
	return false
}

func batchImageModelsFromAccountMapping(account *Account) []string {
	if account == nil {
		return nil
	}
	mapping := account.GetModelMapping()
	if len(mapping) == 0 {
		return nil
	}
	models := make(map[string]struct{})
	for model := range mapping {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if strings.ContainsAny(model, "*?") {
			for _, candidate := range defaultBatchImageModelCandidates() {
				if matchWildcard(model, candidate) {
					models[candidate] = struct{}{}
				}
			}
			continue
		}
		models[model] = struct{}{}
	}
	out := make([]string, 0, len(models))
	for model := range models {
		out = append(out, model)
	}
	sort.Strings(out)
	return out
}

func batchImageAccountSupportsProviderModel(providerName string, account *Account, requestedModel string) bool {
	if account == nil || !account.IsModelSupported(requestedModel) {
		return false
	}
	if isImageBridgeProvider(providerName) {
		if imageBridgeProviderForModel(requestedModel) != providerName || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
			return false
		}
		if isKieImageAccount(account, requestedModel) {
			return true
		}
		if account.GetModelMapping()[requestedModel] == requestedModel {
			return true
		}
		return providerName == BatchImageProviderWan && isGoodPutWanImageAccount(account, requestedModel)
	}
	if imageBridgeProviderForModel(requestedModel) != "" {
		return false
	}
	if providerName == BatchImageProviderWorkBuddy {
		return isWorkBuddyImageModel(requestedModel) && workBuddyImageAccountReady(account) && account.GetModelMapping()[requestedModel] == requestedModel
	}
	if isWorkBuddyImageModel(requestedModel) {
		return false
	}
	if providerName == BatchImageProviderMuse {
		return requestedModel == "muse-image" && account.Platform == PlatformOpenAI && account.Type == AccountTypeAPIKey && account.GetModelMapping()[requestedModel] == "muse-image"
	}
	if requestedModel == "muse-image" {
		return false
	}
	if providerName == BatchImageProviderOpenAI {
		return isOpenAIImageBatchMappedModel(requestedModel, account.GetMappedModel(requestedModel))
	}
	return true
}

func defaultBatchImageModelCandidates() []string {
	return append(openAIImageBatchModels[:],
		"gemini-2.5-flash-image",
		"gemini-3-pro-image",
		"gemini-3.1-flash-image",
		"gemini-3.1-flash-lite-image",
		"gemini-nano-banana-3",
	)
}

func batchImageGCSRef(provider, ref string) string {
	if provider == BatchImageProviderVertex && strings.HasPrefix(strings.TrimSpace(ref), "gs://") {
		return strings.TrimSpace(ref)
	}
	return ""
}

func batchImageProviderSubmitPublicError(err error) error {
	reason := strings.TrimSpace(infraerrors.Reason(err))
	switch reason {
	case "VERTEX_MANAGED_GCS_BUCKET_MISSING":
		return ErrBatchImageVertexGCSBucketMissing
	case "BATCH_IMAGE_PROVIDER_MISSING_API_KEY":
		return ErrBatchImageProviderMissingAPIKey
	case "BATCH_IMAGE_PROVIDER_MISSING_SERVICE_ACCOUNT":
		return ErrBatchImageProviderMissingServiceAccount
	case "BATCH_IMAGE_PROVIDER_UNSUPPORTED_ACCOUNT":
		return ErrBatchImageProviderUnsupportedAccount
	default:
		return ErrBatchImageProviderSubmitFailed
	}
}

func batchImagePublicTaskName(job *BatchImageJob) string {
	if job == nil {
		return ""
	}
	if strings.TrimSpace(job.TaskName) != "" {
		return strings.TrimSpace(job.TaskName)
	}
	return defaultBatchImageTaskName(job.CreatedAt)
}

func defaultBatchImageTaskName(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	return now.Format("2006-01-02 15:04:05")
}

func batchImageProviderSubmitRecordCode(err error) string {
	reason := strings.TrimSpace(infraerrors.Reason(err))
	if reason == "" || reason == "BATCH_IMAGE_PROVIDER_SUBMIT_FAILED" {
		return "PROVIDER_SUBMIT_FAILED"
	}
	return reason
}

func parseBatchImageListTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if unix, err := strconv.ParseInt(raw, 10, 64); err == nil && unix > 0 {
		t := time.Unix(unix, 0)
		return &t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return &t
	}
	return nil
}

func sanitizeBatchImageMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		key := strings.TrimSpace(k)
		if key == "" || len(key) > 64 {
			continue
		}
		value := strings.TrimSpace(in[k])
		if len(value) > 256 {
			value = value[:256]
		}
		out[key] = value
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func sanitizeBatchImagePublicMessage(message string) string {
	message = strings.TrimSpace(message)
	for _, marker := range []string{"gs://", "files/", "projects/"} {
		if strings.Contains(message, marker) {
			message = "upstream provider operation failed"
			break
		}
	}
	if len(message) > maxBatchImagePublicErrorChars {
		message = message[:maxBatchImagePublicErrorChars]
	}
	return message
}

func batchImagePublicErrorMessage(code, message string) string {
	if strings.EqualFold(strings.TrimSpace(code), "SAFETY_BLOCKED") {
		return batchImageSafetyBlockedPublicMessage
	}
	return sanitizeBatchImagePublicMessage(message)
}

func batchImageUnixPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}

func parseBatchImageCursor(cursor string) int {
	offset, err := strconv.Atoi(strings.TrimSpace(cursor))
	if err != nil || offset < 0 {
		return 0
	}
	return offset
}
