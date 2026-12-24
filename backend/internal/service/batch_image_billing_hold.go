package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	batchImageHoldRequestPrefix      = "batch_image_hold:"
	batchImageCaptureRequestPrefix   = "batch_image_capture:"
	batchImageReleaseRequestPrefix   = "batch_image_release:"
	batchImageHoldFinalRequestPrefix = "batch_image_hold_final:"
)

var ErrBatchImageHoldAlreadyFinalized = errors.New("batch image balance hold already finalized")

func BatchImageHoldRequestID(batchID string) string {
	return batchImageHoldRequestPrefix + strings.TrimSpace(batchID)
}

func BatchImageCaptureRequestID(batchID string) string {
	return batchImageCaptureRequestPrefix + strings.TrimSpace(batchID)
}

func BatchImageReleaseRequestID(batchID string) string {
	return batchImageReleaseRequestPrefix + strings.TrimSpace(batchID)
}

func BatchImageHoldFinalRequestID(batchID string) string {
	return batchImageHoldFinalRequestPrefix + strings.TrimSpace(batchID)
}

func validBatchImageBillingIdentity(job *BatchImageJob) bool {
	if job.APIKeyID == nil {
		return false
	}
	if job.StudioGroupID != nil {
		return *job.StudioGroupID > 0 && *job.APIKeyID == ImageStudioWalletOwnerSlot
	}
	return *job.APIKeyID > 0
}

func buildBatchImageHoldCommand(job *BatchImageJob, requestID string, actualAmount float64, payloadHash string) (*BatchImageBalanceHoldCommand, error) {
	if job == nil {
		return nil, ErrBatchImageBillingHoldFailed
	}
	if !validBatchImageBillingIdentity(job) {
		return nil, ErrBatchImageSettlementMissingAPIKeyID
	}
	holdAmount := job.EstimatedCost
	if job.HoldAmount != nil {
		holdAmount = *job.HoldAmount
	}
	if holdAmount < 0 {
		holdAmount = 0
	}
	if actualAmount < 0 {
		actualAmount = 0
	}
	groupID := job.StudioGroupID
	if groupID == nil || *groupID <= 0 {
		groupID = job.EntryGroupID
	}
	return &BatchImageBalanceHoldCommand{
		RequestID:          requestID,
		APIKeyID:           *job.APIKeyID,
		UserID:             job.UserID,
		BillingUserID:      job.EffectiveBillingUserID(),
		TeamID:             job.TeamID,
		BatchID:            job.BatchID,
		Model:              job.Model,
		GroupID:            groupID,
		Platform:           job.Provider,
		HoldAmount:         holdAmount,
		ActualAmount:       actualAmount,
		RequestPayloadHash: strings.TrimSpace(payloadHash),
	}, nil
}

func reserveBatchImageBalanceHold(ctx context.Context, repo UsageBillingRepository, job *BatchImageJob, payloadHash string) error {
	if repo == nil {
		return ErrBatchImageBillingHoldFailed.WithCause(errors.New("batch image billing repository is not configured"))
	}
	cmd, err := buildBatchImageHoldCommand(job, BatchImageHoldRequestID(job.BatchID), 0, payloadHash)
	if err != nil {
		return err
	}
	if cmd.HoldAmount <= 0 && job.EntryGroupID == nil {
		return nil
	}
	if _, err := repo.ReserveBatchImageBalance(ctx, cmd); err != nil {
		if errors.Is(err, ErrBatchImageInsufficientBalance) ||
			errors.Is(err, ErrCLITeamBalanceInsufficient) ||
			errors.Is(err, ErrCLITeamBudgetExceeded) ||
			errors.Is(err, ErrCLITeamModelForbidden) ||
			errors.Is(err, ErrTeamForbidden) {
			return err
		}
		return ErrBatchImageBillingHoldFailed.WithCause(err)
	}
	return nil
}

type batchImageAccountQuotaCapture struct {
	AccountType     string
	Cost            float64
	HasDailyLimit   bool
	HasWeeklyLimit  bool
	HasMonthlyLimit bool
}

func captureBatchImageBalanceHold(
	ctx context.Context,
	repo UsageBillingRepository,
	job *BatchImageJob,
	actualAmount float64,
	payloadHash string,
	cards CardDropSink,
	quota *batchImageAccountQuotaCapture,
) (*BatchImageBalanceHoldResult, error) {
	if repo == nil {
		return nil, ErrBatchImageSettlementBillingFailed.WithCause(errors.New("batch image billing repository is not configured"))
	}
	cmd, err := buildBatchImageHoldCommand(job, BatchImageCaptureRequestID(job.BatchID), actualAmount, payloadHash)
	if err != nil {
		return nil, err
	}
	if job.SuccessCount > 0 {
		cmd.ImageCount = job.SuccessCount
	}
	if job.AccountID != nil {
		cmd.AccountID = *job.AccountID
		cmd.AccountRequestCount = job.SuccessCount
	}
	if quota != nil && quota.Cost > 0 {
		cmd.AccountType = quota.AccountType
		cmd.AccountQuotaCost = quota.Cost
		cmd.AccountQuotaHasDailyLimit = quota.HasDailyLimit
		cmd.AccountQuotaHasWeeklyLimit = quota.HasWeeklyLimit
		cmd.AccountQuotaHasMonthlyLimit = quota.HasMonthlyLimit
	}
	result, err := repo.CaptureBatchImageBalance(ctx, cmd)
	if err != nil {
		return nil, ErrBatchImageSettlementBillingFailed.WithCause(err)
	}
	if result == nil {
		return &BatchImageBalanceHoldResult{}, nil
	}
	if cards != nil && result.Applied && cmd.ActualAmount > 0 && (cmd.TeamID == nil || *cmd.TeamID <= 0) {
		cards.OfferUsage(CardUsageEvent{UserID: cmd.UserID, Amount: cmd.ActualAmount, Image: true, IdemKey: "img:" + job.BatchID, Detail: job.Model, At: time.Now()})
	}
	return result, nil
}

type batchImageFundingCache struct {
	APIKeyAuthCacheInvalidator
	billing *BillingCacheService
}

func (c batchImageFundingCache) InvalidateAuthCacheByUserID(ctx context.Context, uid int64) {
	if c.billing != nil {
		cacheCtx, cancel := detachedBillingContext(ctx)
		if err := c.billing.InvalidateUserBalanceWithFence(cacheCtx, uid); err != nil {
			logger.L().Warn("batch_image.funding_cache_invalidation_failed", zap.Int64("user_id", uid), zap.Error(err))
		}
		cancel()
	}
	if c.APIKeyAuthCacheInvalidator != nil {
		c.APIKeyAuthCacheInvalidator.InvalidateAuthCacheByUserID(ctx, uid)
	}
}

func withBatchImageFundingCache(auth APIKeyAuthCacheInvalidator, gateway *OpenAIGatewayService) APIKeyAuthCacheInvalidator {
	if gateway == nil || gateway.billingCacheService == nil {
		return auth
	}
	return batchImageFundingCache{APIKeyAuthCacheInvalidator: auth, billing: gateway.billingCacheService}
}

func releaseBatchImageBalanceHold(ctx context.Context, repo UsageBillingRepository, job *BatchImageJob, payloadHash string) error {
	if repo == nil || job == nil {
		return nil
	}
	cmd, err := buildBatchImageHoldCommand(job, BatchImageReleaseRequestID(job.BatchID), 0, payloadHash)
	if err != nil {
		return err
	}
	if cmd.HoldAmount <= 0 {
		return nil
	}
	if _, err := repo.ReleaseBatchImageBalance(ctx, cmd); err != nil {
		// 同一 release request id 出现指纹冲突，说明此前已有一次携带不同
		// payloadHash 的释放成功提交（资金已归还）。视为幂等成功，
		// 避免历史指纹不一致的 job 永远卡在释放失败的毒消息循环里。
		if errors.Is(err, ErrUsageBillingRequestConflict) {
			logger.L().Warn("batch_image.release_fingerprint_conflict_treated_as_released",
				zap.String("batch_id", job.BatchID),
			)
			return nil
		}
		return ErrBatchImageBillingHoldFailed.WithCause(err)
	}
	return nil
}
