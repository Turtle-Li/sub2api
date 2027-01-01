package service

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	defaultBatchImageBillingRecoveryStaleAfter = 10 * time.Minute
	defaultBatchImageBillingRecoveryLimit      = 100
)

type BatchImageBillingRecoveryService struct {
	ProviderRegistry *BatchImageProviderRegistry
	AccountResolver  BatchImageAccountResolver
	Repo             BatchImageRepository
	Billing          UsageBillingRepository
	AuthCache        APIKeyAuthCacheInvalidator
	Queue            BatchImageQueue
	StaleAfter       time.Duration
	Limit            int
}

func (s *BatchImageBillingRecoveryService) ReleaseStaleUnsubmittedOnce(ctx context.Context) (int, error) {
	if s == nil || s.Repo == nil || s.Billing == nil {
		return 0, nil
	}
	staleAfter := s.StaleAfter
	if staleAfter <= 0 {
		staleAfter = defaultBatchImageBillingRecoveryStaleAfter
	}
	limit := s.Limit
	if limit <= 0 {
		limit = defaultBatchImageBillingRecoveryLimit
	}
	cutoff := time.Now().Add(-staleAfter)
	jobs, err := s.Repo.ListStaleUnsubmittedBatchImageJobs(ctx, cutoff, limit)
	if err != nil {
		return 0, err
	}
	released := 0
	var lastErr error
	for _, job := range jobs {
		if job == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return released, err
		}
		provider, _ := s.ProviderRegistry.Get(job.Provider)
		reconciler, canReconcile := provider.(BatchImageProviderSubmitReconciler)
		var account *Account
		if canReconcile || job.Provider == BatchImageProviderOpenAIBatch {
			if !canReconcile || s.AccountResolver == nil || job.AccountID == nil || *job.AccountID <= 0 {
				logger.L().Warn("batch_image.reconciliation_unavailable", zap.String("batch_id", job.BatchID))
				continue
			}
			var resolveErr error
			account, resolveErr = s.AccountResolver.ResolveBatchImageAccount(ctx, *job.AccountID)
			if resolveErr != nil || account == nil || account.ID != *job.AccountID {
				logger.L().Warn("batch_image.reconciliation_account_unavailable", zap.String("batch_id", job.BatchID))
				continue
			}
			remote, found, lookupErr := reconciler.FindSubmitted(ctx, job, account)
			if lookupErr != nil || found && (remote == nil || remote.ProviderJobName == "") {
				logger.L().Warn("batch_image.reconciliation_inconclusive", zap.String("batch_id", job.BatchID))
				continue
			}
			if found {
				err := s.Repo.UpdateBatchImageJobProviderSubmit(ctx, UpdateBatchImageJobProviderSubmitParams{
					BatchID: job.BatchID, ProviderJobName: remote.ProviderJobName, ProviderInputRef: remote.ProviderInputRef, ProviderOutputRef: remote.ProviderOutputRef,
					EventPayload: map[string]any{"provider": job.Provider, "reconciled": true},
				})
				if err != nil {
					lastErr = err
					continue
				}
				s.enqueueRecovery(ctx, job.BatchID)
				continue
			}
		}
		msg := "batch image submission did not reach provider before recovery cutoff"
		// 原子转 failed 并复核 stale 条件：List 与转态之间 job 可能已被慢提交
		// 心跳续期或提交成功（provider_job_name 已写入），此时绝不能退款，
		// 否则上游任务照常产生成本而用户已拿回冻结余额。
		applied, err := s.Repo.FailStaleUnsubmittedBatchImageJob(ctx, job.BatchID, cutoff, "SUBMIT_STALE_BEFORE_PROVIDER", msg)
		if err != nil {
			// 任务、明细和事件同事务提交。事件写入失败会回滚并返回 false，
			// 此时保留冻结，等待下次扫描。只有已提交状态的实现才可返回 true。
			if !applied {
				lastErr = err
				continue
			}
			logger.L().Warn("batch_image.recovery_fail_event_append_failed",
				zap.String("batch_id", job.BatchID),
				zap.Error(err),
			)
		}
		if !applied {
			continue
		}
		job.Status = BatchImageJobStatusFailed
		// Delete only after the stale CAS wins. A concurrent heartbeat or submit
		// can still rescue this job between the list request and the transition.
		if canReconcile && batchImageDerefString(job.ProviderInputRef) != "" {
			if err := provider.Cleanup(ctx, job, account, CleanupTargetInput); err != nil {
				logger.L().Warn("batch_image.recovery_input_cleanup_failed", zap.String("batch_id", job.BatchID))
			}
		}
		if err := releaseBatchImageBalanceHold(ctx, s.Billing, job, batchImageDerefString(job.RequestHash)); err != nil {
			// job 已转 failed、不会再进入 stale 列表：必须给释放失败留下
			// 自动重试路径（入队后由 worker 的 releaseTerminalHold 兜底），
			// 否则冻结余额永久泄漏。
			logger.L().Warn("batch_image.recovery_release_failed",
				zap.String("batch_id", job.BatchID),
				zap.Error(err),
			)
			s.enqueueRecovery(ctx, job.BatchID)
			lastErr = err
			continue
		}
		if s.AuthCache != nil && job.UserID > 0 {
			s.AuthCache.InvalidateAuthCacheByUserID(ctx, job.UserID)
		}
		released++
	}
	return released, lastErr
}

func (s *BatchImageBillingRecoveryService) enqueueRecovery(ctx context.Context, batchID string) {
	if s == nil || s.Queue == nil {
		return
	}
	if err := s.Queue.Enqueue(ctx, batchID); err != nil && !errors.Is(err, ErrBatchImageAlreadyQueued) {
		logger.L().Warn("batch_image.recovery_enqueue_failed",
			zap.String("batch_id", batchID),
			zap.Error(err),
		)
	}
}
