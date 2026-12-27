package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

const (
	dhReconcileBatchSize            = 20
	dhReconcilePassTimeout          = 15 * time.Minute
	dhReconcileAlertTimeout         = 5 * time.Second
	dhReconcileLongRunWarnThreshold = 65 * time.Minute
	dhReconcileReviewAlertCooldown  = 30 * time.Minute
	dhReconcileCoinCheckInterval    = 30 * time.Minute
	dhReconcileCoinAlertCooldown    = 30 * time.Minute
)

// DigitalHumanReconcileSummary reports the actions taken in a single
// reconciliation sweep for observability and deterministic unit testing.
type DigitalHumanReconcileSummary struct {
	ReviewScanned        int
	Recovered            int
	Refunded             int
	StillRunning         int
	StalePending         int
	AlertsSent           int
	RunningHubCoins      float64
	CoinChecked          bool
	HeyGenBalanceUSD     float64
	HeyGenBalanceChecked bool
	ViduCredits          float64
	ViduCreditsChecked   bool
}

func (s *OpenAIGatewayService) digitalHumanNow() time.Time {
	if s != nil && s.dhNow != nil {
		return s.dhNow()
	}
	return time.Now()
}

func (s *OpenAIGatewayService) digitalHumanAlertSender() FeishuPaymentTextSender {
	if s == nil {
		return nil
	}
	s.dhAlertMu.Lock()
	custom := s.dhAlertSender
	s.dhAlertMu.Unlock()
	if custom != nil {
		return custom
	}
	if s.cfg != nil && s.cfg.FeishuPaymentAlerts.Enabled {
		return NewFeishuPaymentTextSender()
	}
	return nil
}

// SetDigitalHumanAlertSender injects a Feishu sender (primarily for tests).
func (s *OpenAIGatewayService) SetDigitalHumanAlertSender(sender FeishuPaymentTextSender) {
	if s == nil {
		return
	}
	s.dhAlertMu.Lock()
	s.dhAlertSender = sender
	s.dhAlertMu.Unlock()
}

func (s *OpenAIGatewayService) sendDigitalHumanAlert(ctx context.Context, dedupeKey string, cooldown time.Duration, text string) bool {
	sender := s.digitalHumanAlertSender()
	if sender == nil || strings.TrimSpace(text) == "" {
		return false
	}
	now := s.digitalHumanNow()
	if dedupeKey != "" && cooldown > 0 {
		s.dhAlertMu.Lock()
		if s.dhAlertedAt == nil {
			s.dhAlertedAt = make(map[string]time.Time)
		}
		if last := s.dhAlertedAt[dedupeKey]; !last.IsZero() && now.Sub(last) < cooldown {
			s.dhAlertMu.Unlock()
			return false
		}
		s.dhAlertedAt[dedupeKey] = now
		// Bound dedupe cache memory.
		if len(s.dhAlertedAt) > 512 {
			for k, ts := range s.dhAlertedAt {
				if now.Sub(ts) > 24*time.Hour {
					delete(s.dhAlertedAt, k)
				}
			}
		}
		s.dhAlertMu.Unlock()
	}

	sendCtx, cancel := context.WithTimeout(ctx, dhReconcileAlertTimeout)
	defer cancel()
	if err := sender.SendText(sendCtx, text); err != nil {
		slog.Warn("digital human feishu alert delivery failed", "key", dedupeKey, "error", err)
		if dedupeKey != "" {
			s.dhAlertMu.Lock()
			delete(s.dhAlertedAt, dedupeKey)
			s.dhAlertMu.Unlock()
		}
		return false
	}
	return true
}

func (s *OpenAIGatewayService) notifyDigitalHumanReview(ctx context.Context, job DigitalHumanVideoJob, provider, externalJobID, reason, code string) {
	if s == nil {
		return
	}
	taskRef := strings.TrimSpace(externalJobID)
	if taskRef == "" {
		taskRef = "未返回"
	}
	prov := strings.TrimSpace(provider)
	if prov == "" {
		prov = "unknown"
	}
	if job.IsSegmented {
		s.sendDigitalHumanAlert(ctx, "review:"+job.ID+":"+code, dhReconcileReviewAlertCooldown,
			fmt.Sprintf("数字人分段任务 %s 待核实（%s / %s）。保留冻结和分片，仅完整合片可补归档，请核查分段回执，勿重放。", job.PublicID, reason, code))
		return
	}
	msg := fmt.Sprintf(
		"⚠️ [Sub2API 数字人待核实告警]\n任务ID：%s\n模型：%s（%d秒 / %s）\n渠道：%s（上游 taskId：%s）\n原因：%s / %s\n当前状态：review（用户冻结余额未扣死，后台对账任务将自动回查上游状态并完成交付或退费；若上游异常扣费可凭 taskId 核对账单）",
		job.PublicID, job.Model, job.Seconds, job.Size, prov, taskRef, reason, code,
	)
	s.sendDigitalHumanAlert(ctx, "review:"+job.ID+":"+code, dhReconcileReviewAlertCooldown, msg)
}

// StartDigitalHumanReconciler launches the bounded background reconciler loop
// that queries provider receipts for jobs stuck in `review`, recovers late-finishing
// outputs, refunds confirmed upstream terminal failures, and monitors coin balance.
func (s *OpenAIGatewayService) StartDigitalHumanReconciler() {
	if s == nil || s.cfg == nil || !s.cfg.DigitalHuman.Enabled {
		return
	}
	s.dhCloseMu.Lock()
	defer s.dhCloseMu.Unlock()
	if s.dhClosed || s.dhReconcileCancel != nil {
		return
	}
	intervalSec := s.cfg.DigitalHuman.ReconcileIntervalSeconds
	if intervalSec < 10 || intervalSec > 60 {
		intervalSec = 60
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.dhReconcileCancel = cancel
	s.dhReconcileDone = done

	go func() {
		defer close(done)
		// Immediately hydrate Modal's durable monthly budget ledger on startup so
		// the hard cap is enforced from second zero rather than waiting for the first tick.
		if repo := s.digitalHumanVideoJobs(); repo != nil {
			if dispatcher := s.digitalHumanDispatcher(); dispatcher != nil {
				initCtx, initCancel := context.WithTimeout(ctx, 10*time.Second)
				s.syncModalMonthlySpendFromLedger(initCtx, repo, dispatcher, s.digitalHumanNow())
				initCancel()
			}
		}
		ticker := time.NewTicker(time.Duration(intervalSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !runtimegate.SharedWorkAllowed() {
					continue
				}
				passCtx, passCancel := context.WithTimeout(ctx, dhReconcilePassTimeout)
				summary := s.ReconcileDigitalHumanJobsOnce(passCtx)
				passCancel()
				if summary.Recovered > 0 || summary.Refunded > 0 || summary.StalePending > 0 {
					slog.Info("digital human reconcile pass completed",
						"scanned", summary.ReviewScanned,
						"recovered", summary.Recovered,
						"refunded", summary.Refunded,
						"still_running", summary.StillRunning,
						"stale_pending", summary.StalePending,
						"alerts_sent", summary.AlertsSent,
					)
				}
			}
		}
	}()
}

type digitalHumanMonthlyCostQuerier interface {
	SumDigitalHumanMonthlyCostUSD(ctx context.Context, provider string, monthStartUTC time.Time) (float64, error)
}

type digitalHumanMonthlyLedgerQuerier interface {
	QueryDigitalHumanMonthlyLedger(ctx context.Context, provider string, monthStartUTC time.Time) (DigitalHumanMonthlyLedgerSnapshot, error)
}

func (s *OpenAIGatewayService) syncModalMonthlySpendFromLedger(ctx context.Context, repo DigitalHumanVideoJobRepository, dispatcher *DigitalHumanDispatcher, now time.Time) {
	if repo == nil || dispatcher == nil {
		return
	}
	utc := now.UTC()
	monthStart := time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if ledgerQuerier, ok := repo.(digitalHumanMonthlyLedgerQuerier); ok {
		snap, err := ledgerQuerier.QueryDigitalHumanMonthlyLedger(qCtx, "modal", monthStart)
		if err != nil {
			dispatcher.MarkModalLedgerUnavailable()
			slog.Warn("digital human modal monthly ledger sync failed", "error", err)
			return
		}
		dispatcher.ApplyModalLedgerSnapshot(utc.Format("2006-01"), snap)
		return
	}
	querier, ok := repo.(digitalHumanMonthlyCostQuerier)
	if !ok {
		dispatcher.MarkModalLedgerUnavailable()
		return
	}
	spent, err := querier.SumDigitalHumanMonthlyCostUSD(qCtx, "modal", monthStart)
	if err != nil {
		dispatcher.MarkModalLedgerUnavailable()
		slog.Warn("digital human modal monthly spend sync failed", "error", err)
		return
	}
	dispatcher.ApplyModalLedgerSnapshot(utc.Format("2006-01"), DigitalHumanMonthlyLedgerSnapshot{SettledUSD: spent})
}

// ReconcileDigitalHumanJobsOnce runs one bounded reconciliation pass over
// review jobs, stale pending jobs, and RunningHub coin balance.
func (s *OpenAIGatewayService) ReconcileDigitalHumanJobsOnce(ctx context.Context) DigitalHumanReconcileSummary {
	var summary DigitalHumanReconcileSummary
	if s == nil {
		return summary
	}
	repo := s.digitalHumanVideoJobs()
	dispatcher := s.digitalHumanDispatcher()
	if repo == nil || dispatcher == nil {
		return summary
	}
	now := s.digitalHumanNow()
	s.syncModalMonthlySpendFromLedger(ctx, repo, dispatcher, now)

	// Claim just in time. A slow download must not lease the remaining
	// nineteen jobs until the next sweep, nor acquire work after draining.
	for summary.ReviewScanned < dhReconcileBatchSize && ctx.Err() == nil && runtimegate.SharedWorkAllowed() {
		jobs, err := repo.ClaimDueReviewDigitalHumanJobs(ctx, 1)
		if err != nil {
			slog.Warn("digital human reconciler failed to claim review job", "error", err)
			break
		}
		if len(jobs) == 0 || jobs[0] == nil {
			break
		}
		job := jobs[0]
		summary.ReviewScanned++
		if job.ReviewReason == "execution_expired" || job.ReviewReason == "expired_before_submit" {
			summary.StalePending++
		}
		delay := 15 * time.Minute
		if job.ReviewReason == "expired_before_submit" && job.NativeID == "" {
			if applied, err := repo.FailDigitalHumanJob(ctx, job.ID, job.Provider, "", "EXECUTION_EXPIRED", digitalHumanFailureMessage("EXECUTION_EXPIRED")); err == nil && applied {
				summary.Refunded++
				s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			}
		} else if job.IsSegmented || (!digitalHumanNativeLongClipModel(job.Model) && job.Seconds > 60) {
			s.reconcileDHSegments(ctx, repo, dispatcher, job, &summary)
		} else if strings.EqualFold(job.Provider, "heygen") && dhJobID.MatchString(job.NativeID) {
			before := summary.StillRunning
			s.reconcileHeyGenReviewJob(ctx, repo, dispatcher, job, now, &summary)
			delay = 5 * time.Minute
			if summary.StillRunning > before {
				delay = time.Minute
			}
		} else if strings.EqualFold(job.Provider, "vidu") && dhJobID.MatchString(job.NativeID) {
			before := summary.StillRunning
			s.reconcileViduReviewJob(ctx, repo, dispatcher, job, now, &summary)
			delay = 5 * time.Minute
			if summary.StillRunning > before {
				delay = time.Minute
			}
		} else if strings.EqualFold(job.Provider, "runninghub") && dhJobID.MatchString(job.NativeID) {
			before := summary.StillRunning
			s.reconcileRunningHubReviewJob(ctx, repo, dispatcher, job, now, &summary)
			delay = 5 * time.Minute
			if summary.StillRunning > before {
				delay = time.Minute
			}
		} else if strings.EqualFold(job.Provider, "modal") && dhJobID.MatchString(job.NativeID) {
			before := summary.StillRunning
			s.reconcileModalReviewJob(ctx, repo, dispatcher, job, now, &summary)
			delay = 5 * time.Minute
			if summary.StillRunning > before {
				delay = time.Minute
			}
		} else if (job.ReviewReason == "settlement_failed" || job.ReviewReason == "execution_expired") && s.recoverDHArchive(ctx, repo, job, &summary) {
			// Completed or unsafe to proceed; preserve the normal retry lease.
		} else {
			// Unsupported provider or missing native_id review jobs older than 5 minutes trigger an ops alert.
			if now.Sub(job.UpdatedAt) >= 5*time.Minute {
				msg := fmt.Sprintf(
					"⚠️ [Sub2API 数字人人工核查提醒]\n任务ID：%s\n模型：%s（%d秒）\n渠道：%s（上游ID：%s）\n挂起原因：%s / %s\n已停留 review 超过 %d 分钟，请人工确认上游执行状态后解冻或补单。",
					job.PublicID, job.Model, job.Seconds,
					nonEmptyOrDefault(job.Provider, "unknown"),
					nonEmptyOrDefault(job.NativeID, "无"),
					nonEmptyOrDefault(job.ReviewReason, "unknown"),
					nonEmptyOrDefault(job.FailureCode, "unknown"),
					int(now.Sub(job.UpdatedAt).Minutes()),
				)
				if s.sendDigitalHumanAlert(ctx, "manual-review:"+job.ID, time.Hour, msg) {
					summary.AlertsSent++
				}
			}
		}
		if job.ReviewReason == "handoff_poll" {
			delay = time.Minute
		}
		if err := repo.RescheduleDigitalHumanReview(ctx, job.ID, job.NextPollAt, delay); err != nil {
			slog.Warn("digital human reschedule failed", "job_id", job.ID, "error", err)
		}
	}
	// Coin probing owns its deadline even when the review budget expired.
	if runtimegate.SharedWorkAllowed() {
		s.checkRunningHubCoinsIfDue(context.WithoutCancel(ctx), dispatcher, now, &summary)
		s.checkViduCreditsIfDue(context.WithoutCancel(ctx), dispatcher, now, &summary)
		s.checkHeyGenBalanceIfDue(context.WithoutCancel(ctx), dispatcher, now, &summary)
	}

	return summary
}

func (s *OpenAIGatewayService) reconcileModalReviewJob(
	ctx context.Context,
	repo DigitalHumanVideoJobRepository,
	dispatcher *DigitalHumanDispatcher,
	job *DigitalHumanVideoJob,
	now time.Time,
	summary *DigitalHumanReconcileSummary,
) {
	if job.IsSegmented || (!digitalHumanNativeLongClipModel(job.Model) && job.Seconds > 60) {
		return
	}
	if s.recoverDHArchive(ctx, repo, job, summary) {
		return
	}
	queryCtx, stopQuery := context.WithTimeout(ctx, 15*time.Second)
	snap, err := dispatcher.QueryModalTask(queryCtx, job.NativeID)
	stopQuery()
	expired := !job.CreatedAt.IsZero() && !now.Before(job.CreatedAt.Add(s.digitalHumanExecuteTimeout(job.Seconds, job.InputKind, job.Model)+2*time.Hour))
	// An earlier positive PUT receipt remains evidence even if a later GET loses it.
	uploaded := job.FailureCode == dhPostUploadFailure || snap != nil && snap.OutputUploaded
	lost := snap != nil && (snap.State == "lost" || snap.State == "unknown" && expired)
	markPostUploadReview := func() {
		// A handoff is no longer routine polling: surface the discrepancy and
		// retain the receipt across retries, including a subsequent lost status.
		job.ReviewReason = "dispatch_uncertain"
		reviewCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer stop()
		if job.FailureCode != dhPostUploadFailure {
			if _, saveErr := repo.ReviewDigitalHumanJob(reviewCtx, job.ID, "modal", job.NativeID, job.ReviewReason, dhPostUploadFailure, "数字人任务待核实，费用仍在冻结中，请勿重复提交"); saveErr != nil {
				slog.Warn("digital human modal upload evidence write failed", "job_id", job.ID, "error", saveErr)
			}
		}
		s.dhUnknownAlert(reviewCtx, job, summary)
	}
	if (uploaded || lost) && (snap == nil || snap.State != "completed") {
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		var result *DigitalHumanResult
		if snap != nil {
			result = snap.Result
		}
		key, archiveErr := s.recoverLostModal(archiveCtx, job, result)
		if archiveErr == nil && key != "" {
			job.EstimatedCostUSD = dhModalReserveUSD(dispatcher.Config(), dhEngineForTier(job.Tier))
			if result != nil {
				job.BilledSec = result.BilledSec
				job.EstimatedCostUSD = dhEffectiveModalCostUSD(dispatcher.Config(), dhEngineForTier(job.Tier), job.BilledSec, result.EstimatedCostUSD)
			}
			beforeRecovered := summary.Recovered
			s.finishRecoveredDH(archiveCtx, repo, job, key, summary)
			if summary.Recovered > beforeRecovered && job.StagedOutputKey != "" && s.mediaCloud != nil {
				s.mediaCloud.DeleteDigitalHumanStaging(context.WithoutCancel(ctx), []string{job.StagedOutputKey})
			}
			s.syncModalMonthlySpendFromLedger(archiveCtx, repo, dispatcher, now)
			return
		}
		if uploaded {
			markPostUploadReview()
			return
		}
		if archiveErr != nil {
			return // storage/network failure is not evidence of absence
		}
		snap = &ModalTaskSnapshot{State: "failed", Failure: &DigitalHumanError{Provider: "modal", RefundEligible: true, Code: "MODAL_LOST", Stage: "reconcile", UpstreamCode: "MODAL_LOST"}}
		err = nil
	}
	if err != nil || snap == nil || snap.State == "unknown" {
		if job.ReviewReason != "handoff_poll" {
			s.dhUnknownAlert(ctx, job, summary)
		}
		if err != nil {
			slog.Warn("digital human modal reconcile query failed", "public_id", job.PublicID, "job_id", job.NativeID, "error", err)
		}
		return
	}
	switch snap.State {
	case "running":
		summary.StillRunning++
	case "completed":
		if snap.Result == nil {
			s.dhUnknownAlert(ctx, job, summary)
			return
		}
		stageKey, keyErr := s.validateDigitalHumanStagingKeyForJob(*job, job.StagedOutputKey)
		if keyErr != nil {
			slog.Warn("digital human modal reconcile missing or invalid persisted staging key", "public_id", job.PublicID, "job_id", job.NativeID, "error", keyErr)
			s.dhUnknownAlert(ctx, job, summary)
			return
		}
		// Never resubmit and never guess paths from external URLs: verify ownership
		// of the persisted private staging key, validate bytes+SHA256, and archive.
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		mediaKey, archErr := s.archiveDigitalHumanResult(archiveCtx, *job, snap.Result, stageKey)
		cancel()
		if archErr != nil || mediaKey == "" {
			slog.Warn("digital human modal reconcile archive failed", "public_id", job.PublicID, "job_id", job.NativeID, "error", archErr)
			if uploaded && (errors.Is(archErr, ErrStudioThumbnailObjectMissing) || errors.Is(archErr, ErrBatchImageDeliveryObjectMissing) || errors.Is(archErr, errDHInvalidFilm)) {
				markPostUploadReview()
			}
			return
		}
		effectiveCostUSD := dhEffectiveModalCostUSD(dispatcher.Config(), dhEngineForTier(job.Tier), snap.Result.BilledSec, snap.Result.EstimatedCostUSD)
		settleCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if applied, cErr := repo.CompleteDigitalHumanJob(settleCtx, job.ID, "modal", job.NativeID, mediaKey, snap.Result.BilledSec, effectiveCostUSD); cErr != nil {
			slog.Error("digital human modal reconcile completion failed", "public_id", job.PublicID, "error", cErr)
			return
		} else if applied {
			if stageKey != "" && s.mediaCloud != nil {
				s.mediaCloud.DeleteDigitalHumanStaging(context.WithoutCancel(ctx), []string{stageKey})
			}
			s.syncModalMonthlySpendFromLedger(context.WithoutCancel(ctx), repo, dispatcher, now)
			s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			summary.Recovered++
		}
	case "failed":
		settleCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		failure := snap.Failure
		if failure == nil {
			failure = &DigitalHumanError{Code: "JOB_ERROR", Stage: "worker"}
		}
		failure.CostUSD = dhModalReserveUSD(dispatcher.Config(), dhEngineForTier(job.Tier))
		if failure.billedSec > 0 {
			failure.CostUSD = dhEffectiveModalCostUSD(dispatcher.Config(), dhEngineForTier(job.Tier), failure.billedSec, 0)
		}
		if applied, fErr := repo.FailDigitalHumanJob(withDHFailure(settleCtx, failure), job.ID, "modal", job.NativeID, failure.Code, digitalHumanFailureMessage(failure.Code)); fErr != nil {
			slog.Error("digital human modal reconcile refund failed", "public_id", job.PublicID, "error", fErr)
			return
		} else if applied {
			s.syncModalMonthlySpendFromLedger(context.WithoutCancel(ctx), repo, dispatcher, now)
			s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			summary.Refunded++
		}
	}
}

// Only an absent/invalid film permits a lost-task refund. A storage outage,
// ambiguous archive commit or foreign key keeps the hold for the next pass.
func (s *OpenAIGatewayService) recoverLostModal(ctx context.Context, job *DigitalHumanVideoJob, result *DigitalHumanResult) (string, error) {
	if job.StagedOutputKey == "" {
		return "", nil
	}
	key, err := s.validateDigitalHumanStagingKeyForJob(*job, job.StagedOutputKey)
	if err != nil {
		return "", err
	}
	media, err := s.archiveDigitalHumanResult(ctx, *job, result, key)
	if errors.Is(err, ErrStudioThumbnailObjectMissing) || errors.Is(err, ErrBatchImageDeliveryObjectMissing) || errors.Is(err, errDHInvalidFilm) {
		return "", nil
	}
	return media, err
}

func (s *OpenAIGatewayService) validateDigitalHumanStagingKeyForJob(job DigitalHumanVideoJob, rawKey string) (string, error) {
	if s == nil || s.mediaCloud == nil {
		return "", ErrMediaCloudUnavailable
	}
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return "", errors.New("persisted digital human staging key is empty")
	}
	prefix := fmt.Sprintf("%s/u%d/%s/", s.mediaCloud.digitalHumanStagingPrefix(), job.UserID, job.ID)
	if !strings.HasPrefix(key, prefix) {
		return "", errors.New("persisted digital human staging key outside job ownership prefix")
	}
	tail := strings.TrimPrefix(key, prefix)
	if tail == "" || strings.ContainsAny(tail, "/\\") || strings.Contains(tail, "..") {
		return "", errors.New("persisted digital human staging key contains invalid filename")
	}
	return key, nil
}

func (s *OpenAIGatewayService) reconcileRunningHubReviewJob(
	ctx context.Context,
	repo DigitalHumanVideoJobRepository,
	dispatcher *DigitalHumanDispatcher,
	job *DigitalHumanVideoJob,
	now time.Time,
	summary *DigitalHumanReconcileSummary,
) {
	if job.IsSegmented || (!digitalHumanNativeLongClipModel(job.Model) && job.Seconds > 60) {
		return
	}
	if s.recoverDHArchive(ctx, repo, job, summary) {
		return
	}
	queryCtx, stopQuery := context.WithTimeout(ctx, 15*time.Second)
	snap, err := dispatcher.QueryRunningHubTask(queryCtx, job.NativeID)
	stopQuery()
	if err != nil {
		s.dhUnknownAlert(ctx, job, summary)
		slog.Warn("digital human runninghub reconcile query failed", "public_id", job.PublicID, "task_id", job.NativeID, "error", err)
		return
	}
	if snap == nil || snap.State == RunningHubTaskStateUnknown {
		s.dhUnknownAlert(ctx, job, summary)
		return
	}
	switch snap.State {
	case RunningHubTaskStateSuccess:
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		mediaKey, archErr := s.archiveDigitalHumanResult(archiveCtx, *job, &DigitalHumanResult{
			Provider:      "runninghub",
			ExternalJobID: job.NativeID,
			OutputURL:     snap.OutputURL,
		}, "")
		cancel()
		if archErr != nil || mediaKey == "" {
			slog.Warn("digital human reconcile archive failed", "public_id", job.PublicID, "task_id", job.NativeID, "error", archErr)
			msg := fmt.Sprintf(
				"⚠️ [Sub2API 数字人成片补归档失败]\n任务ID：%s（RunningHub taskId：%s）\n上游已生成完成，但拉取归档失败，稍后将继续自动重试。",
				job.PublicID, job.NativeID,
			)
			if s.sendDigitalHumanAlert(ctx, "archive-retry:"+job.ID, dhReconcileReviewAlertCooldown, msg) {
				summary.AlertsSent++
			}
			return
		}
		settleCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if applied, cErr := repo.CompleteDigitalHumanJob(settleCtx, job.ID, "runninghub", job.NativeID, mediaKey, 0, 0); cErr != nil {
			slog.Error("digital human reconcile completion failed", "public_id", job.PublicID, "error", cErr)
			return
		} else if applied {
			s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			summary.Recovered++
			msg := fmt.Sprintf(
				"✅ [Sub2API 数字人自动补单成功]\n任务ID：%s（%s / %d秒）\nRunningHub taskId：%s\n上游延迟生成完成后已自动拉回归档、交付给用户并完成结算。",
				job.PublicID, job.Model, job.Seconds, job.NativeID,
			)
			if s.sendDigitalHumanAlert(ctx, "recovered:"+job.ID, 24*time.Hour, msg) {
				summary.AlertsSent++
			}
		}

	case RunningHubTaskStateFailed:
		failCode := "runninghub_failed"
		if ec := strings.TrimSpace(snap.ErrorCode); ec != "" {
			failCode = "runninghub_" + strings.ToLower(ec)
		}
		settleCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if applied, fErr := repo.FailDigitalHumanJob(
			settleCtx, job.ID, "runninghub", job.NativeID,
			failCode, "上游数字人算力确认失败或超时，冻结金额已全额退还",
		); fErr != nil {
			slog.Error("digital human reconcile refund failed", "public_id", job.PublicID, "error", fErr)
			return
		} else if applied {
			s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			summary.Refunded++
			msg := fmt.Sprintf(
				"💸 [Sub2API 数字人失败已自动退费 · 请核对 RH 币]\n任务ID：%s（%s / %d秒）\nRunningHub taskId：%s\n上游终态错误码：%s\n处理结果：已自动全额解冻并退还用户余额。\n请抽查 RunningHub 账单确认该 taskId 的 RH 币是否已自动退回。",
				job.PublicID, job.Model, job.Seconds, job.NativeID, nonEmptyOrDefault(snap.ErrorCode, "FAILED"),
			)
			if s.sendDigitalHumanAlert(ctx, "refunded:"+job.ID, 24*time.Hour, msg) {
				summary.AlertsSent++
			}
		}

	case RunningHubTaskStateRunning:
		summary.StillRunning++
		if now.Sub(job.CreatedAt) >= dhReconcileLongRunWarnThreshold {
			msg := fmt.Sprintf(
				"⏳ [Sub2API 数字人长时运行监控]\n任务ID：%s（%s / %d秒）\nRunningHub taskId：%s\n上游状态仍为 RUNNING/QUEUED，累计已耗时 %d 分钟；后台对账会持续跟进直到终态，暂未退费。",
				job.PublicID, job.Model, job.Seconds, job.NativeID, int(now.Sub(job.CreatedAt).Minutes()),
			)
			if s.sendDigitalHumanAlert(ctx, "long-running:"+job.ID, dhReconcileReviewAlertCooldown, msg) {
				summary.AlertsSent++
			}
		}
	}
}

func (s *OpenAIGatewayService) reconcileHeyGenReviewJob(ctx context.Context, repo DigitalHumanVideoJobRepository, d *DigitalHumanDispatcher, job *DigitalHumanVideoJob, now time.Time, summary *DigitalHumanReconcileSummary) {
	if s.recoverDHArchive(ctx, repo, job, summary) {
		return
	}
	snap, err := d.QueryHeyGenTask(ctx, job.NativeID)
	if err != nil || snap == nil {
		s.dhUnknownAlert(ctx, job, summary)
		return
	}
	alert := func(key, text string) {
		if s.sendDigitalHumanAlert(ctx, key+":"+job.ID, dhReconcileReviewAlertCooldown, fmt.Sprintf("[Sub2API 数字人] %s\n任务ID：%s（%s / %d秒）\nHeyGen video ID：%s", text, job.PublicID, job.Model, job.Seconds, job.NativeID)) {
			summary.AlertsSent++
		}
	}
	switch snap.State {
	case HeyGenTaskStateSuccess:
		cfg := d.Config()
		result := snap.result(&cfg, job.Seconds)
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		key, err := s.archiveDigitalHumanResult(archiveCtx, *job, result, "")
		cancel()
		if err != nil || key == "" {
			alert("archive-retry", "成片补归档失败，保留冻结，稍后重试")
			return
		}
		job.BilledSec, job.EstimatedCostUSD = result.BilledSec, result.EstimatedCostUSD
		before := summary.Recovered
		s.finishRecoveredDH(ctx, repo, job, key, summary)
		if summary.Recovered > before {
			alert("recovered", "自动补单成功，已归档并完成结算")
		}
	case HeyGenTaskStateFailed:
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		failure := snap.terminalError()
		applied, err := repo.FailDigitalHumanJob(withDHFailure(settleCtx, failure), job.ID, "heygen", job.NativeID, failure.Code, digitalHumanFailureMessage(failure.Code))
		if err != nil {
			slog.Error("digital human heygen refund failed", "public_id", job.PublicID)
			return
		}
		if applied {
			summary.Refunded++
			s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			alert("refunded", "已确认失败，冻结金额已自动退还："+failure.Code)
		}
	case HeyGenTaskStateRunning:
		summary.StillRunning++
		if now.Sub(job.CreatedAt) >= dhReconcileLongRunWarnThreshold {
			alert("long-running", "长时运行，保留冻结，后台持续查询")
		}
	default:
		s.dhUnknownAlert(ctx, job, summary)
	}
}

func (s *OpenAIGatewayService) checkHeyGenBalanceIfDue(ctx context.Context, d *DigitalHumanDispatcher, now time.Time, summary *DigitalHumanReconcileSummary) {
	cfg := d.Config()
	if !cfg.Enabled || !heygenReady(cfg) || cfg.HeyGenLowBalanceUSDThreshold <= 0 {
		return
	}
	s.dhAlertMu.Lock()
	if s.dhHeyGenBalanceCheckActive || (!s.dhHeyGenBalanceCheckedAt.IsZero() && now.Sub(s.dhHeyGenBalanceCheckedAt) < dhReconcileCoinCheckInterval) {
		s.dhAlertMu.Unlock()
		return
	}
	s.dhHeyGenBalanceCheckActive = true
	s.dhAlertMu.Unlock()
	defer func() {
		s.dhAlertMu.Lock()
		defer s.dhAlertMu.Unlock()
		s.dhHeyGenBalanceCheckActive = false
		if summary.HeyGenBalanceChecked {
			s.dhHeyGenBalanceCheckedAt = now
		}
	}()
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, err := d.ProbeHeyGenAccount(probeCtx)
	if err != nil || status == nil {
		return
	}
	summary.HeyGenBalanceChecked = true
	summary.HeyGenBalanceUSD = status.RemainingBalanceUSD
	hasBalance := status.BillingType == "wallet" || (status.BillingType == "usage_based" && status.Currency == "USD")
	if hasBalance && status.RemainingBalanceUSD < cfg.HeyGenLowBalanceUSDThreshold && s.sendDigitalHumanAlert(ctx, "heygen-low-balance", dhReconcileCoinAlertCooldown, fmt.Sprintf("[Sub2API HeyGen 算力余额预警] 剩余 %.2f USD（阈值 %.2f USD），请及时检查余额或用量上限。", status.RemainingBalanceUSD, cfg.HeyGenLowBalanceUSDThreshold)) {
		summary.AlertsSent++
	}
}

func (s *OpenAIGatewayService) reconcileViduReviewJob(ctx context.Context, repo DigitalHumanVideoJobRepository, d *DigitalHumanDispatcher, job *DigitalHumanVideoJob, now time.Time, summary *DigitalHumanReconcileSummary) {
	if s.recoverDHArchive(ctx, repo, job, summary) {
		return
	}
	snap, err := d.QueryViduTask(ctx, job.NativeID)
	if err != nil || snap == nil {
		s.dhUnknownAlert(ctx, job, summary)
		return
	}
	alert := func(key string, cooldown time.Duration, text string) {
		if s.sendDigitalHumanAlert(ctx, key+":"+job.ID, cooldown, fmt.Sprintf("[Sub2API 数字人] %s\n任务ID：%s（%s / %d秒）\nVidu taskId：%s", text, job.PublicID, job.Model, job.Seconds, job.NativeID)) {
			summary.AlertsSent++
		}
	}
	switch snap.State {
	case ViduTaskStateSuccess:
		if snap.OutputURL == "" {
			s.dhUnknownAlert(ctx, job, summary)
			return
		}
		archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		key, archiveErr := s.archiveDigitalHumanResult(archiveCtx, *job, &DigitalHumanResult{Provider: "vidu", ExternalJobID: job.NativeID, OutputURL: snap.OutputURL}, "")
		cancel()
		if archiveErr != nil || key == "" {
			alert("archive-retry", dhReconcileReviewAlertCooldown, "成片补归档失败，保留冻结，稍后重试")
			return
		}
		before := summary.Recovered
		s.finishRecoveredDH(ctx, repo, job, key, summary)
		if summary.Recovered > before {
			alert("recovered", 24*time.Hour, "自动补单成功，已归档并完成结算")
		}
	case ViduTaskStateFailed:
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		failure := &DigitalHumanError{Provider: "vidu", Stage: "poll", Code: snap.ErrorCode, UpstreamCode: snap.ErrorCode, RefundEligible: true}
		applied, err := repo.FailDigitalHumanJob(withDHFailure(settleCtx, failure), job.ID, "vidu", job.NativeID, snap.ErrorCode, digitalHumanFailureMessage(snap.ErrorCode))
		if err != nil {
			slog.Error("digital human vidu refund failed", "public_id", job.PublicID)
			return
		}
		if applied {
			summary.Refunded++
			s.invalidateGoodPutWallet(ctx, job.EffectiveBillingUserID())
			alert("refunded", 24*time.Hour, "已确认失败，冻结金额已自动退还："+snap.ErrorCode)
		}
	case ViduTaskStateRunning:
		summary.StillRunning++
		if now.Sub(job.CreatedAt) >= dhReconcileLongRunWarnThreshold {
			alert("long-running", dhReconcileReviewAlertCooldown, "长时运行，保留冻结，后台持续查询")
		}
	default:
		s.dhUnknownAlert(ctx, job, summary)
	}
}

func (s *OpenAIGatewayService) checkViduCreditsIfDue(ctx context.Context, d *DigitalHumanDispatcher, now time.Time, summary *DigitalHumanReconcileSummary) {
	cfg := d.Config()
	if !cfg.ViduEnabled || cfg.ViduLowCreditsThreshold <= 0 {
		return
	}
	s.dhAlertMu.Lock()
	if s.dhViduCreditCheckActive || (!s.dhLastViduCreditCheckAt.IsZero() && now.Sub(s.dhLastViduCreditCheckAt) < dhReconcileCoinCheckInterval) {
		s.dhAlertMu.Unlock()
		return
	}
	s.dhViduCreditCheckActive = true
	s.dhAlertMu.Unlock()
	defer func() {
		s.dhAlertMu.Lock()
		defer s.dhAlertMu.Unlock()
		s.dhViduCreditCheckActive = false
		if summary.ViduCreditsChecked {
			s.dhLastViduCreditCheckAt = now
		}
	}()
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, err := d.ProbeViduAccount(probeCtx)
	if err != nil {
		return
	}
	summary.ViduCreditsChecked = true
	summary.ViduCredits = status.TotalRemainCredits
	if summary.ViduCredits < cfg.ViduLowCreditsThreshold && s.sendDigitalHumanAlert(ctx, "vidu-low-credits", dhReconcileCoinAlertCooldown, fmt.Sprintf("[Sub2API Vidu 算力余额预警] 剩余 %.2f 积分（阈值 %.2f），最大并发 %d，请及时补充余额。", summary.ViduCredits, cfg.ViduLowCreditsThreshold, status.MaxConcurrency)) {
		summary.AlertsSent++
	}
}

func (s *OpenAIGatewayService) checkRunningHubCoinsIfDue(
	ctx context.Context,
	dispatcher *DigitalHumanDispatcher,
	now time.Time,
	summary *DigitalHumanReconcileSummary,
) {
	cfg := dispatcher.Config()
	if !cfg.RunningHubEnabled || cfg.RunningHubLowCoinsThreshold <= 0 {
		return
	}
	s.dhAlertMu.Lock()
	if !s.dhLastCoinCheckAt.IsZero() && now.Sub(s.dhLastCoinCheckAt) < dhReconcileCoinCheckInterval {
		s.dhAlertMu.Unlock()
		return
	}
	if s.dhCoinCheckActive {
		s.dhAlertMu.Unlock()
		return
	}
	s.dhCoinCheckActive = true
	s.dhAlertMu.Unlock()
	defer func() {
		s.dhAlertMu.Lock()
		s.dhCoinCheckActive = false
		if summary.CoinChecked {
			s.dhLastCoinCheckAt = now
		}
		s.dhAlertMu.Unlock()
	}()

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	status, err := dispatcher.ProbeRunningHubAccount(probeCtx)
	cancel()
	if err != nil || status == nil {
		return
	}
	coins, hasCoins := parseRunningHubAmount(status.RemainCoins)
	points, hasPoints := parseRunningHubAmount(status.RemainPoint)
	money, hasMoney := parseRunningHubAmount(status.RemainMoney)
	if !hasCoins && !hasPoints && !hasMoney {
		return
	}
	// RunningHub international NORMAL accounts hold compute credits in remainPoint
	// (leaving remainCoins at "0"), while legacy/enterprise accounts use remainCoins
	// or remainMoney. Combine coins + points for threshold checks and avoid false
	// alerts when a positive cash wallet (remainMoney) is available.
	effectiveCredits := 0.0
	if hasCoins && coins > 0 {
		effectiveCredits += coins
	}
	if hasPoints && points > 0 {
		effectiveCredits += points
	}
	summary.CoinChecked = true
	summary.RunningHubCoins = effectiveCredits
	if effectiveCredits < cfg.RunningHubLowCoinsThreshold && (!hasMoney || money <= 0) {
		balanceLines := make([]string, 0, 3)
		if hasPoints {
			balanceLines = append(balanceLines, fmt.Sprintf("剩余积分（remainPoint）：%.2f", points))
		}
		if hasCoins {
			balanceLines = append(balanceLines, fmt.Sprintf("剩余 RH 币（remainCoins）：%.2f", coins))
		}
		if hasMoney {
			cur := strings.TrimSpace(status.Currency)
			if cur != "" {
				balanceLines = append(balanceLines, fmt.Sprintf("钱包余额（remainMoney）：%.2f %s", money, cur))
			} else {
				balanceLines = append(balanceLines, fmt.Sprintf("钱包余额（remainMoney）：%.2f", money))
			}
		}
		msg := fmt.Sprintf(
			"💰 [Sub2API RunningHub 算力余额预警]\n有效可用额度：%.2f（阈值：%.0f）\n%s\n当前并发任务数：%s\n请及时补充 RunningHub 余额，避免数字人兜底线路中断。",
			effectiveCredits, cfg.RunningHubLowCoinsThreshold,
			strings.Join(balanceLines, "\n"),
			nonEmptyOrDefault(status.CurrentTaskCounts, "0"),
		)
		if s.sendDigitalHumanAlert(ctx, "rh-low-coins", dhReconcileCoinAlertCooldown, msg) {
			summary.AlertsSent++
		}
	}
}

func parseRunningHubAmount(raw string) (float64, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func nonEmptyOrDefault(v, fallback string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return fallback
}

func (s *OpenAIGatewayService) dhUnknownAlert(ctx context.Context, j *DigitalHumanVideoJob, summary *DigitalHumanReconcileSummary) {
	if j.ReviewReason == "handoff_poll" {
		return
	}
	label := "RunningHub taskId"
	if strings.EqualFold(j.Provider, "modal") {
		label = "Modal jobId"
	} else if strings.EqualFold(j.Provider, "heygen") {
		label = "HeyGen video ID"
	} else if strings.EqualFold(j.Provider, "vidu") {
		label = "Vidu taskId"
	}
	if s.sendDigitalHumanAlert(ctx, "rh-unknown:"+j.ID, dhReconcileReviewAlertCooldown, fmt.Sprintf("数字人回查异常，保留冻结，请核查任务 %s，%s：%s", j.PublicID, label, j.NativeID)) {
		summary.AlertsSent++
	}
}

// An existing archive takes precedence over any later conflicting provider
// status. A failed lookup is not evidence of absence and cannot permit refund.
func (s *OpenAIGatewayService) recoverDHArchive(ctx context.Context, repo DigitalHumanVideoJobRepository, j *DigitalHumanVideoJob, summary *DigitalHumanReconcileSummary) bool {
	if !s.MediaCloudArchiveEnabled() {
		s.dhUnknownAlert(ctx, j, summary)
		return true
	}
	studioID := j.StudioRequestID
	if studioID == "" {
		studioID = j.ID
	}
	archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	m, err := s.mediaCloud.existingDigitalHumanArchive(archiveCtx, VideoStudioJob{ActualDurationMS: int64(j.MasterDurationMS), Size: j.Size, ID: studioID, UserID: j.UserID, Receipt: j.PublicID, GroupID: j.GroupID, Model: j.Model, KeyID: j.APIKeyID})
	if err != nil {
		s.dhUnknownAlert(ctx, j, summary)
		return true
	}
	if m == nil {
		return false
	}
	if j.IsSegmented && j.StitchedStageKey == "" {
		if repo.RecordDigitalHumanStitch(archiveCtx, j.ID, m.MediaObjectKey) != nil {
			return true
		}
	}
	s.finishRecoveredDH(archiveCtx, repo, j, m.MediaObjectKey, summary)
	return true
}
func (s *OpenAIGatewayService) finishRecoveredDH(ctx context.Context, repo DigitalHumanVideoJobRepository, j *DigitalHumanVideoJob, key string, summary *DigitalHumanReconcileSummary) {
	if key == "" {
		return
	}
	settleCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	applied, err := repo.CompleteDigitalHumanJob(settleCtx, j.ID, j.Provider, j.NativeID, key, j.BilledSec, j.EstimatedCostUSD)
	if err != nil {
		slog.Error("digital human archive settlement failed", "job_id", j.ID, "error", err)
		return
	}
	if applied {
		summary.Recovered++
		s.invalidateGoodPutWallet(ctx, j.EffectiveBillingUserID())
	}
}
func (s *OpenAIGatewayService) reconcileDHSegments(ctx context.Context, repo DigitalHumanVideoJobRepository, d *DigitalHumanDispatcher, j *DigitalHumanVideoJob, summary *DigitalHumanReconcileSummary) {
	segments, err := repo.ListDigitalHumanSegments(ctx, j.ID)
	var refs []string
	if err == nil {
		j.BilledSec, j.EstimatedCostUSD = 0, 0
		for i, seg := range segments {
			j.BilledSec += seg.BilledSec
			j.EstimatedCostUSD += seg.EstimatedCostUSD
			if !dhJobID.MatchString(seg.NativeID) {
				continue
			}
			switch seg.Provider {
			case "runninghub":
				refs = append(refs, "runninghub:"+seg.NativeID)
				if j.StitchedStageKey != "" || seg.State == "failed" || seg.State == "staged" || seg.State == "generated" {
					continue
				}
				queryCtx, stopQuery := context.WithTimeout(ctx, 10*time.Second)
				snap, e := d.QueryRunningHubTask(queryCtx, seg.NativeID)
				stopQuery()
				if e != nil || snap == nil {
					continue
				}
				switch snap.State {
				case RunningHubTaskStateSuccess:
					seg.State = "generated"
				case RunningHubTaskStateFailed:
					seg.State = "failed"
					seg.FailureCode = snap.ErrorCode
				default:
					continue
				}
			case "modal":
				refs = append(refs, "modal:"+seg.NativeID)
				if j.StitchedStageKey != "" || seg.State == "failed" || seg.State == "staged" || seg.State == "generated" {
					continue
				}
				queryCtx, stopQuery := context.WithTimeout(ctx, 10*time.Second)
				snap, e := d.QueryModalTask(queryCtx, seg.NativeID)
				stopQuery()
				if e != nil || snap == nil {
					continue
				}
				switch snap.State {
				case "completed":
					seg.State = "generated"
					if snap.Result != nil {
						seg.BilledSec = snap.Result.BilledSec
						seg.EstimatedCostUSD = dhEffectiveModalCostUSD(d.Config(), dhEngineForTier(j.Tier), snap.Result.BilledSec, snap.Result.EstimatedCostUSD)
					}
				case "failed":
					seg.State = "failed"
					seg.FailureCode = "JOB_ERROR"
					if snap.Failure != nil {
						seg.FailureCode = snap.Failure.Code
					}
					seg.EstimatedCostUSD = dhModalReserveUSD(d.Config(), dhEngineForTier(j.Tier))
				default:
					continue
				}
			default:
				continue
			}
			if e := repo.SaveDigitalHumanSegment(ctx, j.ID, seg); e != nil {
				slog.Warn("digital human segment observation failed", "job_id", j.ID, "error", e)
			} else {
				segments[i] = seg
			}
		}
		if j.IsSegmented && len(segments) > 0 && j.MasterDurationMS > 0 && s.recoverDHArchive(ctx, repo, j, summary) {
			return
		}
		// A failed dispatch can stop later segments before their submission
		// fence. A planned segment with any exposure still requires review.
		allFailed := j.IsSegmented && j.StitchedStageKey == "" && j.MasterDurationMS > 0
		hasFailed := false
		code := "JOB_ERROR"
		for _, seg := range segments {
			if seg.State == "planned" && seg.Provider == "" && seg.NativeID == "" && seg.BilledSec == 0 && seg.EstimatedCostUSD == 0 {
				continue
			}
			if seg.State != "failed" {
				allFailed = false
				break
			}
			hasFailed = true
			if c := dhSafeUpstreamCode(seg.FailureCode); c != "" {
				code = c
			}
		}
		if hasFailed && allFailed {
			if applied, e := repo.FailDigitalHumanJob(ctx, j.ID, "segmented", "", code, digitalHumanFailureMessage(code)); e == nil && applied {
				s.invalidateGoodPutWallet(ctx, j.EffectiveBillingUserID())
				summary.Refunded++
			}
			return
		}
		if j.IsSegmented && j.StitchedStageKey != "" && len(segments) > 0 && j.MasterDurationMS > 0 {
			archiveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
			defer cancel()
			key, e := s.archiveDigitalHumanResult(archiveCtx, *j, nil, j.StitchedStageKey)
			if e == nil && key != "" {
				s.finishRecoveredDH(ctx, repo, j, key, summary)
				return
			}
		}
	}
	if s.sendDigitalHumanAlert(ctx, "segmented:"+j.ID, dhReconcileReviewAlertCooldown, fmt.Sprintf("数字人分段任务 %s 待人工核查，保留冻结和分片，不重放、不按单段结算。上游回执：%s", j.PublicID, strings.Join(refs, "、"))) {
		summary.AlertsSent++
	}
}
