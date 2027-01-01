package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	batchImageSettlementRequestPrefix = "batch_image_settlement:"
	batchImageSettlementRetryDelay    = time.Minute
	batchImageSettlementMaxRetries    = 5
	batchImageSettlementReview        = "SETTLEMENT_REVIEW_REQUIRED"
	batchImageCostEpsilon             = 0.00000001
)

var errBatchImageCurrencyMismatch = errors.New("batch image currency differs from wallet currency")
var errBatchImageSettlementReview = errors.New("batch image settlement requires reconciliation")

type BatchImagePricingResolver interface {
	BatchImageUnitPrice(ctx context.Context, job *BatchImageJob) (float64, error)
}

type BatchImageModelPricingResolver struct {
	Resolver *ModelPricingResolver
}

func (r *BatchImageModelPricingResolver) BatchImageUnitPrice(ctx context.Context, job *BatchImageJob) (float64, error) {
	if r == nil || r.Resolver == nil || job == nil || strings.TrimSpace(job.Model) == "" {
		return 0, ErrBatchImageSettlementPricingMissing
	}
	resolved := r.Resolver.Resolve(ctx, PricingInput{Model: job.Model})
	if resolved == nil {
		return 0, ErrBatchImageSettlementPricingMissing
	}
	switch resolved.Mode {
	case BillingModeImage, BillingModePerRequest:
		if imageSize := strings.ToUpper(strings.TrimSpace(job.ImageSize)); imageSize != "" {
			if tierPrice := r.Resolver.GetRequestTierPrice(resolved, imageSize); tierPrice > 0 {
				return tierPrice, nil
			}
		}
		if resolved.DefaultPerRequestPrice > 0 {
			return resolved.DefaultPerRequestPrice, nil
		}
		if len(resolved.RequestTiers) == 1 && resolved.RequestTiers[0].PerRequestPrice != nil && *resolved.RequestTiers[0].PerRequestPrice >= 0 {
			return *resolved.RequestTiers[0].PerRequestPrice, nil
		}
	case BillingModeToken:
		if resolved.BasePricing != nil && (resolved.BasePricing.ImageOutputPriceExplicit || resolved.BasePricing.ImageOutputPricePerToken > 0) {
			if tokens, ok := batchImageOutputTokenCount(job.Model, job.ImageSize); ok {
				return resolved.BasePricing.ImageOutputPricePerToken * float64(tokens), nil
			}
		}
	}
	return 0, ErrBatchImageSettlementPricingMissing
}

type BatchImageSettlementService struct {
	Alerts        *OperationalAlerts
	Repo          BatchImageRepository
	AccountRepo   AccountQuotaReader
	BillingRepo   UsageBillingRepository
	UsageLogRepo  UsageLogRepository
	Pricing       BatchImagePricingResolver
	AuthCache     APIKeyAuthCacheInvalidator
	Config        *config.Config
	MediaCloud    *MediaCloudService
	BalanceNotify *BalanceNotifyService
	cardDrops     cardSinkPointer
}

func (s *BatchImageSettlementService) SetCardDropSink(sink CardDropSink) { s.cardDrops.set(sink) }

type BatchImageSettlementResult struct {
	BatchID        string
	SuccessCount   int
	FailCount      int
	ActualCost     float64
	ManifestHash   string
	RequestID      string
	AlreadySettled bool
}

func (s *BatchImageSettlementService) Settle(ctx context.Context, batchID string) (*BatchImageSettlementResult, error) {
	if s == nil || s.Repo == nil || s.BillingRepo == nil || s.Pricing == nil {
		return nil, ErrBatchImageSettlementBillingFailed.WithCause(errors.New("batch image settlement service is not configured"))
	}
	job, err := s.Repo.GetBatchImageJobByBatchID(ctx, batchID)
	if err != nil {
		return nil, err
	}

	manifestHash := BuildBatchImageSettlementManifestHash(job)
	result := &BatchImageSettlementResult{
		BatchID:      job.BatchID,
		SuccessCount: job.SuccessCount,
		FailCount:    job.FailCount,
		ManifestHash: manifestHash,
		RequestID:    BatchImageCaptureRequestID(job.BatchID),
	}
	if job.ActualCost != nil {
		result.ActualCost = *job.ActualCost
	}
	if job.Status == BatchImageJobStatusCompleted {
		result.AlreadySettled = true
		return result, nil
	}
	if job.Status != BatchImageJobStatusSettling {
		return nil, ErrBatchImageSettlementInvalidStatus
	}
	if batchImageDerefString(job.LastErrorCode) == batchImageSettlementReview {
		if batchImageDerefString(job.LastErrorMessage) == "SETTLEMENT_COST_EXCEEDS_HOLD" {
			return nil, errors.Join(errBatchImageSettlementReview, ErrBatchImageSettlementCostExceedsHold)
		}
		return nil, errBatchImageSettlementReview
	}
	if !validBatchImageBillingIdentity(job) {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_MISSING_API_KEY", "missing billing identity", ErrBatchImageSettlementMissingAPIKeyID)
	}
	if job.AccountID == nil || *job.AccountID <= 0 {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_MISSING_ACCOUNT", "missing billing account", ErrBatchImageSettlementMissingAccountID)
	}
	// Jobs without usable output can still take the legacy exhausted path.
	// Once output was indexed, never release its hold for a local settlement error.
	if isBatchImageSettlementRetryExhausted(job) {
		return nil, s.failExhaustedSettlement(ctx, job, "settlement retry limit reached: "+batchImageDerefString(job.LastErrorCode))
	}
	if job.SuccessCount < 0 || job.FailCount < 0 || job.ItemCount < 0 || job.SuccessCount+job.FailCount > job.ItemCount {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_INVALID_COUNTS",
			fmt.Sprintf("success=%d fail=%d item_count=%d", job.SuccessCount, job.FailCount, job.ItemCount), ErrBatchImageSettlementInvalidCounts)
	}
	if strings.TrimSpace(batchImageDerefString(job.ManifestHash)) != "" && batchImageDerefString(job.ManifestHash) != manifestHash {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_MANIFEST_CONFLICT", "manifest hash conflict", ErrBatchImageSettlementManifestConflict)
	}

	unitPrice, err := s.settlementUnitPrice(ctx, job)
	if err == nil && unitPrice < 0 {
		err = ErrBatchImageSettlementPricingMissing
	}
	if err != nil {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_PRICING_MISSING", err.Error(), err)
	}
	actualCost := float64(job.SuccessCount) * unitPrice
	result.ActualCost = actualCost
	holdAmount := job.EstimatedCost
	if job.HoldAmount != nil {
		holdAmount = *job.HoldAmount
	}
	if actualCost-holdAmount > batchImageCostEpsilon {
		msg := fmt.Sprintf("actual cost %.10f exceeds held amount %.10f", actualCost, holdAmount)
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_COST_EXCEEDS_HOLD", msg, ErrBatchImageSettlementCostExceedsHold)
	}

	account, quotaCapture, err := s.prepareAccountQuotaCapture(ctx, job, unitPrice)
	if err != nil {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_BILLING_FAILED", err.Error(), err)
	}
	captureResult, err := captureBatchImageBalanceHold(ctx, s.BillingRepo, job, actualCost, manifestHash, s.cardDrops.get(), quotaCapture)
	if err != nil {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_BILLING_FAILED", err.Error(), err)
	}
	bonusCost := captureResult.BonusDeducted
	if captureResult.Applied && captureResult.QuotaState != nil && account != nil && quotaCapture != nil && quotaCapture.Cost > 0 && s.BalanceNotify != nil {
		s.BalanceNotify.submitAccountQuotaNotification(account, quotaCapture.Cost, captureResult.QuotaState)
	}
	s.invalidateAuthCache(ctx, job.EffectiveBillingUserID())

	now := time.Now()
	isWebStudio := job.APIKeyID == nil || *job.APIKeyID <= 0
	retention := s.outputRetentionAfterTerminal()
	if isWebStudio {
		retention = s.outputRetentionAfterTerminalForUser(ctx, job.UserID)
	} else if s.MediaCloud != nil && retention > 24*time.Hour {
		retention = 24 * time.Hour
	}
	outputExpiresAt := now.Add(retention)
	if err := s.Repo.MarkBatchImageJobSettled(ctx, MarkBatchImageJobSettledParams{
		BatchID:         job.BatchID,
		ActualCost:      actualCost,
		ManifestHash:    manifestHash,
		Now:             &now,
		OutputExpiresAt: &outputExpiresAt,
		EventPayload: map[string]any{
			"batch_id":      job.BatchID,
			"request_id":    result.RequestID,
			"success_count": job.SuccessCount,
			"fail_count":    job.FailCount,
			"actual_cost":   actualCost,
			"bonus_cost":    bonusCost,
			"manifest_hash": manifestHash,
		},
	}); err != nil {
		return nil, s.settlementFailure(ctx, job, "SETTLEMENT_FINALIZATION_FAILED", "settlement state write failed", err)
	}
	s.recordUsageLog(ctx, job, actualCost, bonusCost, result.RequestID, now)
	if rec := GlobalMediaActivityRecorder(); rec != nil && job != nil {
		st := MediaActivityStatusSucceeded
		refund := MediaActivityRefundNone
		errCode, errDetail := "", ""
		if job.SuccessCount == 0 && job.FailCount > 0 {
			st = MediaActivityStatusFailed
			refund = MediaActivityRefundFull
			errCode = "JOB_FAILED"
			if job.LastErrorCode != nil && *job.LastErrorCode != "" {
				errCode = *job.LastErrorCode
			}
			if job.LastErrorMessage != nil {
				errDetail = *job.LastErrorMessage
			}
		} else if job.FailCount > 0 {
			refund = MediaActivityRefundPartial
		}
		var opID string
		if job.IdempotencyKey != nil {
			opID = *job.IdempotencyKey
		}
		charged := actualCost
		rec.RecordTerminal(MediaActivityTerminalUpdate{
			OperationID:   opID,
			ResourceID:    job.BatchID,
			Operation:     MediaActivityOpImage,
			Source:        MediaActivitySourceCLI,
			UserID:        job.UserID,
			CreatedHint:   job.CreatedAt,
			Status:        st,
			ErrorCode:     errCode,
			ErrorDetail:   errDetail,
			ChargedAmount: &charged,
			Currency:      job.Currency,
			RefundState:   refund,
			FinishedAt:    now,
		})
	}
	if isWebStudio && s.MediaCloud != nil && job.SuccessCount > 0 {
		s.MediaCloud.ScheduleUserQuotaSweep(job.UserID, job.BatchID)
	}

	return result, nil
}

func (s *BatchImageSettlementService) settlementFailure(ctx context.Context, job *BatchImageJob, code, message string, cause error) error {
	// An opposite ledger decision, currency mismatch or missing identity is
	// never safe to resolve by retrying Capture or falling back to Release.
	switch {
	case errors.Is(cause, ErrBatchImageHoldAlreadyFinalized):
		return s.requireReview(ctx, job, "SETTLEMENT_HOLD_ALREADY_FINALIZED", cause)
	case errors.Is(cause, ErrUsageBillingRequestConflict):
		return s.requireReview(ctx, job, "SETTLEMENT_LEDGER_CONFLICT", cause)
	case errors.Is(cause, errBatchImageCurrencyMismatch):
		return s.requireReview(ctx, job, "SETTLEMENT_CURRENCY_MISMATCH", cause)
	case errors.Is(cause, ErrBatchImageSettlementMissingAPIKeyID), errors.Is(cause, ErrBatchImageSettlementMissingAccountID):
		return s.requireReview(ctx, job, code, cause)
	}
	if job.SuccessCount > 0 || code == "SETTLEMENT_FINALIZATION_FAILED" {
		limit := batchImageSettlementMaxRetries
		// Allow a longer recovery window for transient billing/storage outages.
		if code == "SETTLEMENT_BILLING_FAILED" || code == "SETTLEMENT_FINALIZATION_FAILED" {
			limit *= 2
		}
		if job.RetryCount+1 >= limit {
			return s.requireReview(ctx, job, code, cause)
		}
	}
	if err := s.recordSettlementFailure(ctx, job, code, message); err != nil {
		return err
	}
	if job.SuccessCount > 0 {
		return batchImageDeliveryError("settlement", code, cause)
	}
	return cause
}

func (s *BatchImageSettlementService) requireReview(ctx context.Context, job *BatchImageJob, code string, cause error) error {
	if _, err := s.Repo.SetBatchImageJobSettlementFailed(ctx, job.BatchID, batchImageSettlementReview, code); err != nil {
		return err
	}
	s.Alerts.observeBatchImage(ctx, job.BatchID, "settlement_review", code)
	logger.L().Error("batch_image.settlement_review_required", zap.String("batch_id", job.BatchID), zap.String("code", code))
	return errors.Join(errBatchImageSettlementReview, cause)
}

func isBatchImageSettlementRetryExhausted(job *BatchImageJob) bool {
	if job == nil || job.Status != BatchImageJobStatusSettling || job.SuccessCount > 0 || job.RetryCount < batchImageSettlementMaxRetries {
		return false
	}
	code := batchImageDerefString(job.LastErrorCode)
	// Never fall back to Release after Capture has already succeeded (SETTLEMENT_FINALIZATION_FAILED),
	// otherwise a zero-success batch could double-refund held funds.
	if code == "SETTLEMENT_FINALIZATION_FAILED" || code == batchImageSettlementReview {
		return false
	}
	return strings.HasPrefix(code, "SETTLEMENT_")
}

func (s *BatchImageSettlementService) recordSettlementFailure(ctx context.Context, job *BatchImageJob, code, message string) error {
	s.Alerts.observeBatchImage(ctx, job.BatchID, "settlement", code)
	retryCount, recordErr := s.Repo.SetBatchImageJobSettlementFailed(ctx, job.BatchID, code, truncateBatchImageMessage(message, batchImageMaxErrorMessageLength))
	if recordErr != nil {
		logger.L().Warn("batch_image.settlement_failure_record_failed",
			zap.String("batch_id", job.BatchID),
			zap.String("code", code),
			zap.Error(recordErr),
		)
		return recordErr
	}
	job.RetryCount = retryCount
	job.LastErrorCode = &code
	if isBatchImageSettlementRetryExhausted(job) {
		return s.failExhaustedSettlement(ctx, job, message)
	}
	return nil
}

func (s *BatchImageSettlementService) failExhaustedSettlement(ctx context.Context, job *BatchImageJob, message string) error {
	if s == nil || s.Repo == nil {
		return ErrBatchImageSettlementBillingFailed
	}
	// 释放指纹必须与其余所有释放点（processor/Cancel/recovery）一致地使用 RequestHash：
	// 它们共享同一 request id，payloadHash 不同会触发 ErrUsageBillingRequestConflict，
	// 导致后续 Cancel/重试永远失败、terminal job 变成毒消息。
	if err := releaseBatchImageBalanceHold(ctx, s.BillingRepo, job, batchImageDerefString(job.RequestHash)); err != nil {
		msg := truncateBatchImageMessage(err.Error(), batchImageMaxErrorMessageLength)
		if _, recordErr := s.Repo.SetBatchImageJobSettlementFailed(ctx, job.BatchID, "SETTLEMENT_RELEASE_FAILED", msg); recordErr != nil {
			logger.L().Warn("batch_image.settlement_release_failure_record_failed",
				zap.String("batch_id", job.BatchID),
				zap.Error(recordErr),
			)
		}
		return ErrBatchImageSettlementBillingFailed.WithCause(err)
	}
	s.invalidateAuthCache(ctx, job.EffectiveBillingUserID())
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "settlement billing retry limit reached"
	}
	if err := s.Repo.TransitionBatchImageJobStatus(ctx, job.BatchID, BatchImageJobStatusFailed, BatchImageTransitionOptions{
		ErrorCode:    batchImageStringPtr("SETTLEMENT_BILLING_RETRY_EXHAUSTED"),
		ErrorMessage: batchImageStringPtr(msg),
		EventType:    "settlement_retry_exhausted",
		EventPayload: map[string]any{
			"batch_id":    job.BatchID,
			"retry_count": job.RetryCount,
		},
	}); err != nil {
		return err
	}
	return ErrBatchImageSettlementBillingFailed
}

func (s *BatchImageSettlementService) recordUsageLog(ctx context.Context, job *BatchImageJob, actualCost, bonusCost float64, requestID string, createdAt time.Time) {
	// Usage logs require a real API key foreign key. Session-wallet jobs are
	// accounted for by their existing job and balance hold/capture ledger.
	if s == nil || s.UsageLogRepo == nil || job == nil || job.APIKeyID == nil || *job.APIKeyID <= 0 || job.AccountID == nil {
		return
	}
	billingMode := string(BillingModeImage)
	accountRateMultiplier := job.AccountRateMultiplier
	inboundEndpoint := "/v1/images/batches"
	upstreamEndpoint := batchImageUsageUpstreamEndpoint(job.Provider)
	imageSize := strings.ToUpper(strings.TrimSpace(job.ImageSize))
	if imageSize == "" {
		imageSize = defaultBatchImageImageSize
	}
	usageLog := &UsageLog{
		EntryGroupID:          job.EntryGroupID,
		GroupID:               job.ExecutionGroupID,
		UserID:                job.UserID,
		APIKeyID:              *job.APIKeyID,
		AccountID:             *job.AccountID,
		RequestID:             strings.TrimSpace(requestID),
		Model:                 job.Model,
		Currency:              job.Currency,
		RequestedModel:        job.Model,
		InboundEndpoint:       &inboundEndpoint,
		UpstreamEndpoint:      &upstreamEndpoint,
		ImageCount:            job.SuccessCount,
		ImageOutputCost:       actualCost,
		TotalCost:             actualCost,
		ActualCost:            actualCost,
		BonusCost:             bonusCost,
		RateMultiplier:        job.GroupRateMultiplier * job.BatchDiscountMultiplier,
		AccountRateMultiplier: &accountRateMultiplier,
		BillingType:           BillingTypeBalance,
		RequestType:           RequestTypeSync,
		BillingMode:           &billingMode,
		ImageSize:             &imageSize,
		SessionID:             job.SessionID,
		CreatedAt:             createdAt,
	}
	writeUsageLogBestEffort(ctx, s.UsageLogRepo, usageLog, "service.batch_image_settlement")
}

func batchImageUsageUpstreamEndpoint(provider string) string {
	switch strings.TrimSpace(provider) {
	case BatchImageProviderGeminiAPI:
		return "gemini:v1beta/models:batchGenerateContent"
	case BatchImageProviderVertex:
		return "vertex:batchPredictionJobs"
	case BatchImageProviderOpenAI:
		return "openai:images"
	case BatchImageProviderOpenAIBatch:
		return "openai:v1/batches"
	case BatchImageProviderMuse:
		return "muse:v1/images/tasks"
	default:
		return "batch:" + strings.TrimSpace(provider)
	}
}

func (s *BatchImageSettlementService) invalidateAuthCache(ctx context.Context, userID int64) {
	if s != nil && s.AuthCache != nil && userID > 0 {
		s.AuthCache.InvalidateAuthCacheByUserID(ctx, userID)
	}
}

func (s *BatchImageSettlementService) prepareAccountQuotaCapture(
	ctx context.Context,
	job *BatchImageJob,
	settlementUnitPrice float64,
) (*Account, *batchImageAccountQuotaCapture, error) {
	if s == nil || s.AccountRepo == nil || job == nil || job.SuccessCount <= 0 || job.AccountID == nil || *job.AccountID <= 0 {
		return nil, nil, nil
	}
	account, err := s.AccountRepo.GetByID(ctx, *job.AccountID)
	if err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	if account == nil || !account.SupportsAccountQuota() || !account.HasAnyQuotaLimit() {
		return account, nil, nil
	}
	quotaCost := s.accountQuotaCost(ctx, job, account, settlementUnitPrice)
	if quotaCost <= 0 {
		return account, nil, nil
	}
	return account, &batchImageAccountQuotaCapture{
		AccountType:     account.Type,
		Cost:            quotaCost,
		HasDailyLimit:   account.GetQuotaDailyLimit() > 0,
		HasWeeklyLimit:  account.GetQuotaWeeklyLimit() > 0,
		HasMonthlyLimit: account.GetQuotaMonthlyLimit() > 0,
	}, nil
}

func (s *BatchImageSettlementService) accountQuotaUSDToCNYRate() float64 {
	if s != nil {
		if resolver, ok := s.Pricing.(*BatchImageModelPricingResolver); ok && resolver.Resolver != nil && resolver.Resolver.billingService != nil {
			return resolver.Resolver.billingService.USDToCNYRate()
		}
	}
	return 6.75
}

func (s *BatchImageSettlementService) accountQuotaCost(
	ctx context.Context,
	job *BatchImageJob,
	account *Account,
	settlementUnitPrice float64,
) float64 {
	if job == nil || account == nil || job.SuccessCount <= 0 {
		return 0
	}
	accountRate := job.AccountRateMultiplier
	if job.PricingSnapshotVersion < 1 && accountRate <= 0 {
		accountRate = account.BillingRateMultiplier()
	}
	if accountRate <= 0 {
		return 0
	}
	usdToCNYRate := s.accountQuotaUSDToCNYRate()
	provider := strings.TrimSpace(job.Provider)
	hasUpstreamBatchDiscount := batchImageProviderTraits(provider).HasUpstreamBatchDiscount

	if s != nil && s.Pricing != nil {
		if catalogUSDUnit, err := s.Pricing.BatchImageUnitPrice(ctx, job); err == nil && catalogUSDUnit > 0 {
			upstreamDiscount := 1.0
			if hasUpstreamBatchDiscount {
				upstreamDiscount = defaultBatchImageDiscountMultiplier
			}
			usdTotal := catalogUSDUnit * upstreamDiscount * accountRate * float64(job.SuccessCount)
			return QuantizeUsageBillingAmount(accountQuotaCostForAccount(usdTotal, account, usdToCNYRate))
		}
	}

	baseUnit := job.BaseUnitPrice
	if job.PricingSnapshotVersion < 1 || baseUnit <= 0 {
		baseUnit = settlementUnitPrice
	}
	if baseUnit <= 0 {
		return 0
	}
	discount := job.BatchDiscountMultiplier
	if provider == BatchImageProviderOpenAIBatch {
		discount = defaultBatchImageDiscountMultiplier
	}
	if discount <= 0 {
		if hasUpstreamBatchDiscount {
			discount = defaultBatchImageDiscountMultiplier
		} else {
			discount = 1.0
		}
	}
	unitCost := baseUnit * discount * accountRate
	total := unitCost * float64(job.SuccessCount)
	if strings.EqualFold(strings.TrimSpace(job.Currency), AccountQuotaCurrencyCNY) {
		if account.GetQuotaCurrency() == AccountQuotaCurrencyCNY {
			return QuantizeUsageBillingAmount(total)
		}
		if usdToCNYRate > 0 {
			return QuantizeUsageBillingAmount(total / usdToCNYRate)
		}
		return QuantizeUsageBillingAmount(total)
	}
	return QuantizeUsageBillingAmount(accountQuotaCostForAccount(total, account, usdToCNYRate))
}

func (s *BatchImageSettlementService) settlementUnitPrice(ctx context.Context, job *BatchImageJob) (float64, error) {
	if resolver, ok := s.Pricing.(*BatchImageModelPricingResolver); ok && resolver.Resolver != nil && job != nil {
		currency := strings.ToUpper(strings.TrimSpace(job.Currency))
		if currency == "" {
			currency = "USD"
		}
		if currency != resolver.Resolver.billingService.SettlementCurrency() {
			return 0, fmt.Errorf("%w (%s): reconcile the pre-cutover reservation before capture", errBatchImageCurrencyMismatch, currency)
		}
	}
	if job != nil && job.PricingSnapshotVersion >= 1 {
		if job.BillableUnitPrice < 0 {
			return 0, ErrBatchImageSettlementPricingMissing
		}
		return job.BillableUnitPrice, nil
	}
	unitPrice, err := s.Pricing.BatchImageUnitPrice(ctx, job)
	if err != nil {
		return 0, err
	}
	return unitPrice, nil
}

func (s *BatchImageSettlementService) outputRetentionAfterTerminalForUser(ctx context.Context, userID int64) time.Duration {
	if s != nil && s.MediaCloud != nil {
		if d, ok := s.MediaCloud.RetentionForUser(ctx, userID); ok && d > 0 {
			return d
		}
	}
	return s.outputRetentionAfterTerminal()
}

func (s *BatchImageSettlementService) outputRetentionAfterTerminal() time.Duration {
	if s != nil && s.Config != nil && s.Config.BatchImage.OutputRetentionAfterTerminalHours > 0 {
		return time.Duration(s.Config.BatchImage.OutputRetentionAfterTerminalHours) * time.Hour
	}
	return config.DefaultBatchImageOutputRetentionHours * time.Hour
}

func BatchImageSettlementRequestID(batchID string) string {
	return batchImageSettlementRequestPrefix + strings.TrimSpace(batchID)
}

func BuildBatchImageSettlementManifestHash(job *BatchImageJob) string {
	if job == nil {
		return ""
	}
	parts := []string{
		strings.TrimSpace(job.BatchID),
		strings.TrimSpace(job.Provider),
		strings.TrimSpace(job.Model),
		batchImageDerefString(job.ProviderJobName),
		batchImageDerefString(job.ProviderOutputRef),
		strconv.Itoa(job.SuccessCount),
		strconv.Itoa(job.FailCount),
		strconv.Itoa(job.ItemCount),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

type BatchImagePipelineProcessor struct {
	ProviderProcessor *BatchImageProviderProcessor
	SettlementService *BatchImageSettlementService
	RetryDelay        time.Duration
}

func (p *BatchImagePipelineProcessor) Process(ctx context.Context, batchID string) (BatchImageProcessResult, error) {
	if p == nil || p.ProviderProcessor == nil {
		return BatchImageProcessResult{}, errors.New("batch image pipeline processor is not configured")
	}
	job, err := p.ProviderProcessor.Repo.GetBatchImageJobByBatchID(ctx, batchID)
	if err != nil {
		return BatchImageProcessResult{}, err
	}
	if job.Status == BatchImageJobStatusSettling {
		if batchImageDerefString(job.LastErrorCode) == batchImageSettlementReview {
			return BatchImageProcessResult{Terminal: true}, nil
		}
		if p.SettlementService == nil {
			return BatchImageProcessResult{}, errors.New("batch image settlement service is not configured")
		}
		if delay, err := p.ProviderProcessor.deliveryDelay(ctx, batchID); err != nil || delay > 0 {
			return BatchImageProcessResult{RequeueAfter: delay}, err
		}
		_, err := p.SettlementService.Settle(ctx, batchID)
		if err != nil {
			if errors.Is(err, errBatchImageSettlementReview) {
				return BatchImageProcessResult{Terminal: true}, nil
			}
			if job.SuccessCount > 0 {
				var failure *batchImageDeliveryFailure
				if !errors.As(err, &failure) {
					failure = &batchImageDeliveryFailure{stage: "settlement", code: "SETTLEMENT_RETRY", cause: err}
				}
				return p.ProviderProcessor.retryDelivery(ctx, job, failure)
			}
			if errors.Is(err, ErrBatchImageSettlementBillingFailed) {
				updated, getErr := p.ProviderProcessor.Repo.GetBatchImageJobByBatchID(ctx, batchID)
				if getErr == nil && IsTerminalBatchImageJobStatus(updated.Status) {
					return BatchImageProcessResult{Terminal: true}, nil
				}
				delay := p.RetryDelay
				if delay <= 0 {
					delay = batchImageSettlementRetryDelay
				}
				return BatchImageProcessResult{RequeueAfter: delay}, nil
			}
			return BatchImageProcessResult{}, err
		}
		return BatchImageProcessResult{Terminal: true}, nil
	}
	return p.ProviderProcessor.Process(ctx, batchID)
}

func (r *BatchImageSettlementResult) String() string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("batch_id=%s success=%d fail=%d actual_cost=%0.10f already_settled=%t",
		r.BatchID, r.SuccessCount, r.FailCount, r.ActualCost, r.AlreadySettled)
}
