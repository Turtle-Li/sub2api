package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	// Escalate to manual review; never expire a generated hold or its proof.
	ccArchiveDeliveryDeadline = 20 * time.Minute
	ccArchiveLeaseTTL         = 10 * time.Minute
	ccArchiveMaxAttempts      = 6
)

func ccArchiveBackoff(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return 10 * time.Second
	case attempt == 2:
		return 30 * time.Second
	case attempt == 3:
		return time.Minute
	case attempt == 4:
		return 2 * time.Minute
	default:
		return 5 * time.Minute
	}
}

var ErrMediaDBCapacityExceeded = errors.New("shared media database capacity exceeded")

type mediaDBCapacityChecker interface {
	CheckMediaDBCapacity(context.Context, int64) error
}

// The preflight avoids allocating a large byte slice when full. The repository
// repeats the check under the shared transaction lock before committing bytes.
func saveCCDatabaseArchive(ctx context.Context, repo CCVideoJobRepository, id string, file *ccVideoFile, limit int64, save func([]byte) error) error {
	var err error
	if checker, ok := repo.(mediaDBCapacityChecker); ok {
		err = checker.CheckMediaDBCapacity(ctx, file.size)
	}
	if err == nil {
		var data []byte
		data, err = file.dbBytes(limit)
		if err == nil {
			err = save(data)
		}
	}
	if errors.Is(err, ErrMediaDBCapacityExceeded) {
		logger.L().Warn("cc_video.archive_db_capacity_exceeded", zap.String("job_id", id), zap.Int64("bytes", file.size))
		return ccArchiveError{"db_capacity_exceeded", "video database archive capacity exceeded", false}
	}
	return err
}

type CCVideoJobRepository interface {
	DurableVideoJobRepository
	ConsumeCCOverloadRetry(context.Context, string, int) (bool, error)
	ScheduleCCOverloadRetry(context.Context, DurableVideoJob, time.Duration) (bool, error)
	ClaimCCOverloadRetry(context.Context) (*DurableVideoJob, error)
	AttachCCPendingReceipt(context.Context, DurableVideoJob, string, []byte) error
	FinishCCFailure(context.Context, DurableVideoJob) (bool, error)
	CCStudioJob(context.Context, int64, string) (VideoStudioJob, error)
	SaveCCDelivery(context.Context, string, string, []byte) error
	ReadCCDelivery(context.Context, string) ([]byte, error)
	ClaimCCCleanup(context.Context) (*DurableVideoJob, error)
	FinishCCCleanup(context.Context, string) error
	AttachCCGeneratedReceipt(ctx context.Context, id, publicID, nativeID string, deadline time.Time) (bool, error)
	MarkCCUpstreamSucceeded(ctx context.Context, id string, deadline time.Time) (bool, error)
	ClaimCCArchiveJob(ctx context.Context, leaseToken string, leaseTTL time.Duration) (*DurableVideoJob, error)
	ClaimCCSettleJob(ctx context.Context) (*DurableVideoJob, error)
	MarkCCArchiveRetry(ctx context.Context, id, leaseToken string, nextAttempt time.Time, code, message string) error
	SaveCCPreSettlementDelivery(ctx context.Context, id, leaseToken, kind, objectKey string, data []byte) (bool, error)
	ParkCCDelivery(ctx context.Context, id, leaseToken, code, message string) (bool, error)
	RecordCCFailureDetail(ctx context.Context, id, code, message string) error
}
type ccVideoLedgerProvider interface{ CCVideoJobs() CCVideoJobRepository }

func (s *OpenAIGatewayService) ccVideoJobs() CCVideoJobRepository {
	if p, ok := s.usageBillingRepo.(ccVideoLedgerProvider); ok {
		return p.CCVideoJobs()
	}
	return nil
}
func (s *OpenAIGatewayService) FindCCVideoJob(ctx context.Context, key *APIKey, id string) (*DurableVideoJob, error) {
	repo := s.ccVideoJobs()
	if repo == nil || key == nil || key.GroupID == nil || key.Group == nil || key.Group.ID != *key.GroupID || !IsCCVideoTaskID(id) {
		return nil, nil
	}
	job, err := repo.FindVideoJob(ctx, id, key.UserID, key.ID, *key.GroupID)
	if err != nil || job == nil || job.PublicID != id || job.UserID != key.UserID || job.APIKeyID != key.ID || job.GroupID != *key.GroupID {
		return nil, err
	}
	return job, nil
}

const CCVideoDelayedMessage = "视频已生成，但暂时无法获取成片（费用仍在冻结中，尚未扣款）。系统已通知处理并正在恢复，请稍后查询原任务或重试下载，切勿重新生成新视频。"

func (j *DurableVideoJob) CCDeliveryDelayed() bool {
	return j != nil && j.State == "review" && j.ReviewReason == "archive_stalled"
}

func CCVideoPublic(j *DurableVideoJob) gin.H {
	status := j.State
	if status == "pending" || status == "submitting" || (status == "review" && (j.DeliveryPhase == "archiving" || j.DeliveryPhase == "archived")) {
		status = "in_progress"
	}
	out := gin.H{"id": j.PublicID, "object": "video", "model": j.Model, "status": status, "created_at": j.CreatedAt.Unix(), "seconds": j.Seconds, "resolution": j.Resolution}
	if j.CCDeliveryDelayed() {
		out["status"] = "in_progress"
		out["phase"] = "delivery_delayed"
		out["generation_status"] = "succeeded"
		out["billing_status"] = "held"
		out["charged"] = false
		out["retry_policy"] = "poll_only"
		out["resubmit_allowed"] = false
		out["message"] = CCVideoDelayedMessage
		return out
	}
	if status == "in_progress" && (j.DeliveryPhase == "archiving" || j.DeliveryPhase == "archived") {
		out["phase"] = j.DeliveryPhase
	}
	switch status {
	case "completed":
		out["usage"] = gin.H{"duration_seconds": j.Seconds}
		out["video_url"] = "/v1/videos/" + j.PublicID + "/content"
	case "failed":
		code := j.FailureCode
		if code == "" {
			code = "generation_failed"
		}
		msg := j.FailureMessage
		if code == "upstream_overloaded" {
			msg = VideoOverloadedMessage
		} else if msg == "" {
			msg = VideoFailedMessage
		}
		out["error"] = gin.H{"code": code, "message": msg}
		if code == "upstream_overloaded" || code == "upstream_rate_limited" || code == "submission_not_sent" {
			out["retry_policy"] = "retry_after_delay"
			out["charged"] = false
		}
	case "review":
		videoReview(out)
	}
	return out
}
func (s *OpenAIGatewayService) SubmitCCVideoJob(ctx context.Context, key *APIKey, r *CCVideoRequest) (*DurableVideoJob, error) {
	if r != nil && r.Media.FramesAndReferencesConflict(r.Model, false, false) {
		return nil, ErrCCFramesAndReferencesConflict
	}
	repo := s.ccVideoJobs()
	if repo == nil || key == nil || key.GroupID == nil || r == nil || s.concurrencyService == nil || !runtimegate.SharedWorkAllowed() || !s.StudioModelGroup(key.Group, r.Model) {
		return nil, errCCNotSent
	}
	if CCVideoCatalogUnavailable(r.Model, r.Size, r.hasVideo()) {
		return nil, ErrCCCatalogUnavailable
	}
	k := *key
	if s.channelService != nil && s.channelService.groupRepo != nil {
		g, err := s.channelService.groupRepo.GetByIDLite(ctx, *key.GroupID)
		if err != nil {
			return nil, errCCNotSent
		}
		if !s.StudioModelGroup(g, r.Model) {
			return nil, ErrCCQuoteChanged
		}
		k.Group = g
	}
	if IsGoodPutWanVideoModel(r.Model) {
		if _, ok := ctx.Value(videoStudioQuoteKey{}).(videoStudioQuote); !ok {
			return nil, errCCNotSent
		}
		k.Group = s.hybridGroup(ctx, k.Group, r.Model)
		if k.Group == nil || r.Media.ValidateForModel(r.Model) != nil {
			return nil, ErrCCQuoteChanged
		}
	}
	factor, err := s.freshStudioVideoRate(ctx, &k)
	if err != nil {
		return nil, errCCNotSent
	}
	byGroup, err := s.videoCatalogueAccounts(ctx, []videoCatalogueWallet{{&k, factor}})
	if err != nil {
		return nil, errCCNotSent
	}
	table := ccPriceTable(k.Group, r.Model, factor, byGroup[k.Group.ID])
	d, quote := table.quote(&k, r.Size, r.Seconds, r.hasVideo())
	if d.BlockedByMarginFloor {
		s.noteCCMargin(r.Model, r.Seconds, d)
		return nil, ErrCCMarginFloorBlocked
	}
	p := d.Plan
	studio, isStudio := ctx.Value(videoStudioQuoteKey{}).(videoStudioQuote)
	if !d.OK || ((isStudio || r.QuoteID != "") && r.QuoteID != quote && !table.catalogue(&k).ForReferenceVideo(r.hasVideo()).AcceptsQuote(r.QuoteID, r.hasVideo())) || !acceptsStudioQuote(ctx, p.FinalAmount, p.Currency) {
		return nil, ErrCCQuoteChanged
	}
	inputCount := 0
	for _, m := range r.Media {
		if strings.HasPrefix(m.URL, "data:") {
			inputCount++
		}
	}
	if inputCount > 0 && s.ccStore() == nil {
		return nil, ErrCCInputUnavailable
	}
	a, err := s.accountRepo.GetByID(ctx, p.AccountID)
	if err != nil || !table.registry.allowsSKU(a, r.Model, p.UpstreamModel) || a.ID != p.AccountID || !a.IsSchedulable() || !a.matchesSchedulingGroup(key.GroupID) {
		return nil, ErrCCQuoteChanged
	}
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil || !slot.Acquired {
		return nil, ErrGoodPutVideoLimit
	}
	defer slot.ReleaseFunc()
	_, reference := ccAmount(p.UnitPrice, p.BillingQuantity, 1)
	billingUID, teamID := EffectiveCLIBillingUserID(ctx, k.UserID)
	j := DurableVideoJob{ID: uuid.NewString(), PublicID: "ccv_" + strings.ReplaceAll(uuid.NewString(), "-", ""), Model: r.Model, UserID: k.UserID, BillingUserID: billingUID, TeamID: teamID, APIKeyID: k.ID, GroupID: *k.GroupID, AccountID: a.ID, CCPlan: p, RegistryRevision: p.RegistryRevision, SpecSnapshot: []byte(p.SpecSnapshot), CCQuoteID: quote, RelayOrigin: CCVideoOrigin, State: "submitting", CreatedAt: time.Now(), Seconds: p.Seconds, Resolution: p.Resolution, Multiplier: factor, Currency: p.Currency, HoldAmount: p.FinalAmount, ReferenceAmount: reference, AccountRate: a.BillingRateMultiplier(), StudioGroupShared: k.ID == 0 && studioSharedGroup(s.cfg, k.Group), StudioRequestID: studio.requestID}
	j.Lane = VideoLaneCC
	j.CCInputCount = inputCount
	if a.SupportsAccountQuota() && a.HasAnyQuotaLimit() {
		quotaCost := reference * j.AccountRate
		if strings.EqualFold(strings.TrimSpace(p.Currency), AccountQuotaCurrencyUSD) && a.GetQuotaCurrency() == AccountQuotaCurrencyCNY {
			rate := 6.75
			if s.billingService != nil {
				rate = s.billingService.USDToCNYRate()
			}
			quotaCost = accountQuotaCostForAccount(quotaCost, a, rate)
		}
		j.AccountQuotaCost = QuantizeUsageBillingAmount(quotaCost)
		j.AccountQuotaDaily = a.GetQuotaDailyLimit() > 0
		j.AccountQuotaWeekly = a.GetQuotaWeeklyLimit() > 0
	}
	if a.SupportsAccountQuota() && a.GetQuotaDailyRequestLimit() > 0 {
		j.AccountRequestCount = 1
	}
	if err := repo.ReserveVideoJob(ctx, j, true); err != nil {
		return nil, err
	}
	s.invalidateGoodPutWallet(ctx, j.EffectiveBillingUserID())
	dispatched, err := s.dispatchCC(ctx, repo, a, r, j)
	if err == nil && dispatched != nil && dispatched.State != "failed" && d.FallbackLowMargin {
		s.noteCCMargin(r.Model, r.Seconds, d)
	}
	return dispatched, err
}

// Input preparation can span a catalogue refresh. A reservation does not
// authorize a removed SKU, newly restricted material, or a loss-making POST.
func (r *registrySnapshot) canSendCC(a *Account, model string, p CCVideoPlan) bool {
	model = r.backingID(model)
	if !r.allowsSKU(a, model, p.UpstreamModel) || r.models[model].SpecSHA256 != p.SpecSHA256 {
		return false
	}
	for _, sku := range r.available(model, true) {
		if sku.ID == p.UpstreamModel && sku.matchesCanvas(p.Resolution, p.Ratio, p.HasReferenceVideo) {
			units, _ := ccAmount(p.FinalAmount, 1, 1)
			return meetsCCMarginFloor(sku.costUnits(p.Seconds), units, CCVideoMinMarkupFloor)
		}
	}
	return false
}

// Only the original submitter may enter dispatch. Every additional POST needs
// a conflict-free terminal rejection and a durable, single-use retry budget.
func (s *OpenAIGatewayService) dispatchCC(ctx context.Context, repo CCVideoJobRepository, a *Account, r *CCVideoRequest, j DurableVideoJob) (*DurableVideoJob, error) {
	submit, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	prefix := s.ccObjectPrefix()
	stage := "prepare_body"
	body, err := r.body(submit, j, s.ccStore(), prefix)
	var bodyErr error
	var receipt ccReceipt
	if err == nil && !currentRegistry().canSendCC(a, j.Model, j.CCPlan) {
		err = ErrCCCatalogUnavailable
	}
	if err == nil {
		stage = "send_upstream"
		receipt, err = s.sendCC(submit, a, "", body)
		for err == nil && isCCOverloadFailure(receipt) && j.OverloadRetryCount < ccOverloadMaxRetries {
			select {
			case <-submit.Done():
			case <-time.After(ccOverloadRetryDelay):
			}
			if submit.Err() != nil || !runtimegate.SharedWorkAllowed() || !currentRegistry().canSendCC(a, j.Model, j.CCPlan) {
				break
			}
			ok, consumeErr := repo.ConsumeCCOverloadRetry(submit, j.ID, j.OverloadRetryCount)
			if consumeErr != nil || !ok {
				break
			}
			j.OverloadRetryCount++
			next, sendErr := s.sendCC(submit, a, "", body)
			if errors.Is(sendErr, errCCNotSent) {
				break // still have the preceding definitive overload refusal
			}
			receipt, err = next, sendErr
		}
	} else {
		bodyErr = err
		err = errCCNotSent
	}
	if err == nil && receipt.Status != "FAILED" && receipt.Status != "SUCCEEDED" && j.OverloadRetryCount < ccOverloadMaxRetries {
		j.RetryPayload = r.ccRetryPayload()
	}
	return s.finishCCDispatch(ctx, repo, j, receipt, err, stage, bodyErr)
}

func (s *OpenAIGatewayService) finishCCDispatch(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob, receipt ccReceipt, err error, stage string, bodyErr error) (*DurableVideoJob, error) {
	payload := j.RetryPayload
	j.RetryPayload = nil
	save, stop := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer stop()
	if err == nil && receipt.Status != "FAILED" {
		if receipt.Status == "SUCCEEDED" {
			if ok, attachErr := repo.AttachCCGeneratedReceipt(save, j.ID, j.PublicID, receipt.ID, time.Now().Add(ccArchiveDeliveryDeadline)); ok && attachErr == nil {
				j.NativeID, j.State, j.DeliveryPhase = receipt.ID, "pending", "archiving"
				signalCCArchiveWork()
				return &j, nil
			}
		} else if repo.AttachCCPendingReceipt(save, j, receipt.ID, payload) == nil {
			j.NativeID = receipt.ID
			j.State = "pending"
			return &j, nil
		}
		stage = "attach_receipt"
		err = errCCUnconfirmed
	}
	state := "review"
	if errors.Is(err, errCCNotSent) || receipt.Status == "FAILED" {
		state = "failed"
	}
	if receipt.Status == "FAILED" && receipt.ChannelUnavailable {
		markCCUpstreamModelCooldown(j.CCPlan.UpstreamModel, 5*time.Minute)
		s.noteCCCooldown(save, j.CCPlan.UpstreamModel)
		triggerCCVideoCatalogRefresh()
	}
	if isCCOverloadFailure(receipt) {
		j.FailureCode, j.FailureMessage = "upstream_overloaded", VideoOverloadedMessage
	} else if receipt.RateLimited {
		j.FailureCode, j.FailureMessage = "upstream_rate_limited", VideoBusyMessage
	} else if errors.Is(err, errCCNotSent) && j.FailureCode == "" {
		j.FailureCode, j.FailureMessage = "submission_not_sent", VideoPreparationMessage
	} else if receipt.Status == "FAILED" && receipt.ChannelUnavailable {
		j.FailureCode = "model_unavailable_upstream"
		j.FailureMessage = fmt.Sprintf("模型 %s 当前上游渠道暂不可用或已下架，本次已自动退回未扣费，请刷新模型列表后换用其他可用模型", j.Model)
	}
	reason := receipt.Reason
	if reason == "" && bodyErr != nil {
		reason = sanitizeCCDiagnostic(bodyErr.Error())
	} else if reason == "" && err != nil {
		reason = sanitizeCCDiagnostic(err.Error())
	}
	logger.L().Warn("cc_video.dispatch_failed",
		zap.String("job_id", j.ID),
		zap.String("public_id", j.PublicID),
		zap.Int64("account_id", j.AccountID),
		zap.String("upstream_model", j.CCPlan.UpstreamModel),
		zap.String("stage", stage),
		zap.String("state", state),
		zap.String("upstream_status", receipt.Status),
		zap.String("reason", reason),
	)
	var applied bool
	var finishErr error
	if state == "failed" {
		applied, finishErr = repo.FinishCCFailure(save, j)
	} else {
		applied, finishErr = repo.FinishVideoJob(save, j.ID, state)
	}
	s.afterDurableVideoFinish(save, j, state, applied, finishErr)
	if !applied || finishErr != nil {
		state = "review"
		j.FailureCode = ""
		j.FailureMessage = ""
	}
	if state == "review" && applied && finishErr == nil {
		j.FailureCode, j.FailureMessage = "outcome_unconfirmed", VideoReviewMessage
	}
	if state == "review" && j.FailureCode != "" {
		_ = repo.RecordCCFailureDetail(save, j.ID, j.FailureCode, j.FailureMessage)
	}
	j.State = state
	if state == "failed" {
		_ = cleanupCCInputs(ctx, s.ccStore(), s.ccObjectPrefix(), j)
		// Only a confirmed release may advertise a retry. Keep the receipt
		// already bound to the Studio row by the settlement transaction.
		if errors.Is(bodyErr, ErrCCInputUpload) || errors.Is(bodyErr, ErrCCCatalogUnavailable) || errors.Is(bodyErr, ErrCCInputUnavailable) {
			return &j, bodyErr
		}
	}
	return &j, nil
}

var ccArchiveWake = make(chan struct{}, 1)

func signalCCArchiveWork() {
	select {
	case ccArchiveWake <- struct{}{}:
	default:
	}
}

// settleCCArchivedJob completes settlement for a job whose deliverable archive
// has already been durably persisted in PostgreSQL/COS. Because this path never
// contacts upstream, it safely recovers crashes between archive commit and wallet capture.
func (s *OpenAIGatewayService) settleCCArchivedJob(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob) bool {
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	applied, err := repo.FinishVideoJob(settleCtx, j.ID, "completed")
	s.afterDurableVideoFinish(settleCtx, j, "completed", applied, err)
	if err != nil {
		logger.L().Warn("cc_video.settle_after_archive_failed",
			zap.String("job_id", j.ID),
			zap.String("public_id", j.PublicID),
			zap.Error(err),
		)
		return false
	}
	if applied {
		if j.APIKeyID == 0 && j.StudioRequestID != "" && s.MediaCloudArchiveEnabled() {
			s.mediaCloud.ScheduleUserQuotaSweep(j.UserID, j.StudioRequestID)
		}
		_ = cleanupCCInputs(settleCtx, s.ccStore(), s.ccObjectPrefix(), j)
	}
	return applied
}

// reconcileCCSettle drains already-archived jobs waiting for wallet settlement
// without contacting upstream or re-downloading media.
func (s *OpenAIGatewayService) reconcileCCSettle(ctx context.Context) bool {
	repo := s.ccVideoJobs()
	if repo == nil || !runtimegate.SharedWorkAllowed() {
		return false
	}
	j, err := repo.ClaimCCSettleJob(ctx)
	if err != nil || j == nil {
		return false
	}
	if j.DeliveryPhase == "archiving" {
		s.parkCCArchive(ctx, repo, *j, "", "", "")
		return true
	}
	s.settleCCArchivedJob(ctx, repo, *j)
	return true
}

func (s *OpenAIGatewayService) reconcileCCCleanup(ctx context.Context) {
	repo := s.ccVideoJobs()
	if repo == nil || !runtimegate.SharedWorkAllowed() {
		return
	}
	if j, err := repo.ClaimCCCleanup(ctx); err == nil && j != nil {
		s.cleanupCC(ctx, repo, *j)
	}
}

func (s *OpenAIGatewayService) reconcileCCStatusOnly(ctx context.Context) {
	repo := s.ccVideoJobs()
	if repo == nil || !runtimegate.SharedWorkAllowed() {
		return
	}
	j, err := repo.ClaimVideoJob(ctx)
	if err != nil || j == nil {
		return
	}
	if j.UpstreamSucceededAt != nil || j.DeliveryPhase != "" {
		return
	}
	if j.NativeID == "" || j.RelayOrigin != CCVideoOrigin {
		if j.State != "review" {
			s.finishDurableVideo(ctx, repo, *j, "review")
		}
		return
	}
	// Only quarantine unsettled generation-phase jobs after 10h.
	if j.State != "review" && time.Since(j.CreatedAt) >= 10*time.Hour {
		s.finishDurableVideo(ctx, repo, *j, "review")
		return
	}
	if j.State == "review" && time.Since(j.CreatedAt) >= 24*time.Hour {
		return
	}
	a, err := s.accountRepo.GetByID(ctx, j.AccountID)
	if err != nil || !a.supportsCCVideo() || a.ID != j.AccountID {
		return
	}
	task, err := s.pollCCUpstreamStatus(ctx, a, j.NativeID)
	if err != nil || !runtimegate.SharedWorkAllowed() {
		return
	}
	if task.Status == "FAILED" && (j.State == "pending" || (j.State == "review" && j.NativeID != "")) {
		if isCCOverloadFailure(task) {
			if j.State == "pending" && s.scheduleCCOverloadRetry(ctx, repo, a, *j) {
				return
			}
			j.FailureCode, j.FailureMessage = "upstream_overloaded", VideoOverloadedMessage
		} else if task.Reason != "" {
			j.FailureCode, j.FailureMessage = "generation_failed", task.Reason
		}
		logger.L().Warn("cc_video.upstream_failed",
			zap.String("job_id", j.ID),
			zap.String("public_id", j.PublicID),
			zap.Int64("account_id", j.AccountID),
			zap.String("upstream_model", j.CCPlan.UpstreamModel),
			zap.String("reason", task.Reason),
		)
		applied, finishErr := repo.FinishCCFailure(ctx, *j)
		s.afterDurableVideoFinish(ctx, *j, "failed", applied, finishErr)
		if applied && finishErr == nil {
			_ = cleanupCCInputs(ctx, s.ccStore(), s.ccObjectPrefix(), *j)
		}
		return
	}
	if task.Status != "SUCCEEDED" {
		return
	}
	// Upstream generation succeeded: transition into pre-settlement 'archiving'
	// phase WITHOUT capturing funds yet. Wallet stays frozen until the deliverable
	// video is durably stored and verified.
	s.markCCGenerated(ctx, repo, j)
}

func (s *OpenAIGatewayService) markCCGenerated(ctx context.Context, repo CCVideoJobRepository, j *DurableVideoJob) {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	marked, markErr := repo.MarkCCUpstreamSucceeded(save, j.ID, time.Now().Add(ccArchiveDeliveryDeadline))
	if markErr != nil {
		logger.L().Warn("cc_video.mark_archiving_failed",
			zap.String("job_id", j.ID),
			zap.String("public_id", j.PublicID),
			zap.Error(markErr),
		)
		return
	}
	if marked {
		j.DeliveryPhase = "archiving"
		signalCCArchiveWork()
	}
}

const (
	ccStatusPollWorkers  = 4
	ccArchivePoolWorkers = 4
)

// startCCVideoReconciliation separates fast upstream status polling and crash-recovery
// settlement from slow multi-minute media downloads/COS uploads so an archiving stall
// can never head-of-line block other users' generation polling.
func (s *OpenAIGatewayService) startCCVideoReconciliation() func() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	// A retry POST must not borrow a status poller's 12-second deadline.
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pass, stop := context.WithTimeout(ctx, time.Minute)
				s.reconcileCCOverloadRetry(pass)
				stop()
			}
		}
	}()

	// 1. Status polling + crash-recovery settlement loop.
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for i := 0; i < 8; i++ {
					settleCtx, stop := context.WithTimeout(ctx, 15*time.Second)
					did := s.reconcileCCSettle(settleCtx)
					stop()
					if !did || ctx.Err() != nil {
						break
					}
				}
				var pollWG sync.WaitGroup
				for i := 0; i < ccStatusPollWorkers; i++ {
					pollWG.Add(1)
					go func() {
						defer pollWG.Done()
						pass, stop := context.WithTimeout(ctx, 12*time.Second)
						s.reconcileCCStatusOnly(pass)
						stop()
					}()
				}
				pollWG.Wait()
			}
		}
	}()

	// 2. Decoupled bounded asynchronous archive worker pool.
	for i := 0; i < ccArchivePoolWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			drain := func() {
				for ctx.Err() == nil {
					if !s.reconcileCCArchive(ctx) {
						return
					}
				}
			}
			for {
				select {
				case <-ctx.Done():
					return
				case <-ccArchiveWake:
					drain()
				case <-ticker.C:
					drain()
				}
			}
		}()
	}

	// 3. Expired COS/input cleanup loop.
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanCtx, stop := context.WithTimeout(ctx, 15*time.Second)
				s.reconcileCCCleanup(cleanCtx)
				stop()
			}
		}
	}()

	return func() {
		cancel()
		wg.Wait()
	}
}

func (s *OpenAIGatewayService) pollCCUpstreamStatus(ctx context.Context, a *Account, nativeID string) (ccReceipt, error) {
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil || !slot.Acquired {
		return ccReceipt{}, errCCNotSent
	}
	defer slot.ReleaseFunc()
	return s.sendCC(ctx, a, nativeID, nil)
}

func (s *OpenAIGatewayService) reconcileLegacyCompletedCCArchive(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob) {
	a, err := s.accountRepo.GetByID(ctx, j.AccountID)
	if err != nil || !a.supportsCCVideo() || a.ID != j.AccountID {
		return
	}
	task, err := s.pollCCUpstreamStatus(ctx, a, j.NativeID)
	if err != nil || task.Status != "SUCCEEDED" || !runtimegate.SharedWorkAllowed() {
		return
	}
	s.archiveCC(ctx, repo, j, a, task.URL)
}

// reconcileCCArchive runs inside the bounded asynchronous archive worker pool
// (completely decoupled from upstream status polling) so a slow download never
// causes head-of-line blocking. Funds stay frozen until durable storage succeeds;
// exhausted hot retries become low-frequency, read-only recovery probes.
func (s *OpenAIGatewayService) reconcileCCArchive(ctx context.Context) bool {
	repo := s.ccVideoJobs()
	if repo == nil || !runtimegate.SharedWorkAllowed() {
		return false
	}
	leaseToken := uuid.NewString()
	j, err := repo.ClaimCCArchiveJob(ctx, leaseToken, ccArchiveLeaseTTL)
	if err != nil || j == nil {
		return false
	}
	// Legacy captures are already paid: recover media only, never settle again.
	if j.State == "completed" {
		if j.RelayOrigin == CCVideoOrigin && time.Since(j.CreatedAt) < 24*time.Hour {
			s.reconcileLegacyCompletedCCArchive(ctx, repo, *j)
		}
		return true
	}
	deadline := j.CreatedAt.Add(ccArchiveDeliveryDeadline)
	if j.UpstreamSucceededAt != nil {
		deadline = j.UpstreamSucceededAt.Add(ccArchiveDeliveryDeadline)
	}
	if j.ArchiveDeadlineAt != nil {
		deadline = *j.ArchiveDeadlineAt
	}
	if j.DeliveryPhase == "archiving" && !time.Now().Before(deadline) {
		s.parkCCArchive(ctx, repo, *j, leaseToken, "", "")
		return true
	}
	if j.RelayOrigin != CCVideoOrigin {
		s.parkCCArchive(ctx, repo, *j, leaseToken, "origin_invalid", "invalid archive origin")
		return true
	}
	a, err := s.accountRepo.GetByID(ctx, j.AccountID)
	if err != nil || !a.supportsCCVideo() || a.ID != j.AccountID {
		s.retryOrParkCCArchive(ctx, repo, *j, leaseToken, deadline, ccArchiveError{"upstream_temporary", "account unavailable for archive", false})
		return true
	}
	pollCtx, pollCancel := context.WithTimeout(ctx, 20*time.Second)
	task, pollErr := s.pollCCUpstreamStatus(pollCtx, a, j.NativeID)
	pollCancel()
	if pollErr != nil || !runtimegate.SharedWorkAllowed() {
		s.retryOrParkCCArchive(ctx, repo, *j, leaseToken, deadline, ccArchiveError{"upstream_temporary", "upstream status refresh failed during archive", false})
		return true
	}
	if task.Status != "SUCCEEDED" {
		// Upstream previously confirmed SUCCEEDED; do not blindly refund on a
		// single transient/contradictory poll, retry until deadline.
		s.retryOrParkCCArchive(ctx, repo, *j, leaseToken, deadline, ccArchiveError{"upstream_temporary", "upstream status not SUCCEEDED during archive", false})
		return true
	}
	if err := s.archiveCCPreSettlement(ctx, repo, *j, a, task.URL, leaseToken); err != nil {
		s.retryOrParkCCArchive(ctx, repo, *j, leaseToken, deadline, err)
	}
	return true
}

func (s *OpenAIGatewayService) retryOrParkCCArchive(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob, token string, deadline time.Time, err error) {
	failure := ccArchiveError{"archive_temporary", "archive temporarily unavailable", false}
	errors.As(err, &failure)
	now := time.Now()
	if failure.hard || j.CCDeliveryDelayed() || j.ArchiveAttempts >= ccArchiveMaxAttempts || !now.Before(deadline) {
		s.parkCCArchive(ctx, repo, j, token, failure.code, failure.message)
		return
	}
	next := now.Add(ccArchiveBackoff(j.ArchiveAttempts))
	if next.After(deadline) {
		next = deadline
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := repo.MarkCCArchiveRetry(save, j.ID, token, next, failure.code, failure.message); err != nil {
		logger.L().Warn("cc_video.archive_retry_failed", zap.String("job_id", j.ID))
	}
}

func (s *OpenAIGatewayService) parkCCArchive(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob, token, code, message string) {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	applied, err := repo.ParkCCDelivery(save, j.ID, token, code, message)
	if err != nil {
		logger.L().Error("cc_video.park_failed", zap.String("job_id", j.ID))
		return
	}
	if applied {
		logger.L().Warn("cc_video.archive_stalled", zap.String("job_id", j.ID), zap.String("code", code), zap.Int("attempts", j.ArchiveAttempts))
	}
}

func ccDeliveryKey(prefix, id string) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		prefix = "cc-private"
	}
	return prefix + "/results/" + id
}

func ccDeliveryObjectKey(prefix string, j DurableVideoJob) string {
	if strings.TrimSpace(j.CCDeliveryObjectKey) != "" {
		return strings.TrimSpace(j.CCDeliveryObjectKey)
	}
	return ccDeliveryKey(prefix, j.ID)
}

func (s *OpenAIGatewayService) cleanupCC(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob) {
	prefix := s.ccObjectPrefix()
	if cleanupCCInputs(ctx, s.ccStore(), prefix, j) != nil {
		return
	}
	if j.CCDeliveryType == "cos" {
		if s.ccStore() == nil || s.ccStore().Delete(ctx, []string{ccDeliveryObjectKey(prefix, j)}) != nil {
			return
		}
	}
	_ = repo.FinishCCCleanup(ctx, j.ID)
}

const ccArchiveMaxRedirects = 3

func isCCRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func (s *OpenAIGatewayService) openCCArchiveMedia(reqCtx context.Context, j DurableVideoJob, a *Account, proxy, target string) (*http.Response, error) {
	cur := target
	for hop := 0; hop <= ccArchiveMaxRedirects; hop++ {
		hopCtx := WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(reqCtx))
		req, err := http.NewRequestWithContext(hopCtx, http.MethodGet, cur, nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.httpUpstream.Do(req, proxy, a.ID, a.Concurrency)
		if err != nil {
			return nil, err
		}
		if !isCCRedirectStatus(resp.StatusCode) {

			return resp, nil
		}
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc == "" {
			return resp, nil
		}
		_ = resp.Body.Close()
		if hop == ccArchiveMaxRedirects {
			logger.L().Warn("cc_video.archive_too_many_redirects",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
			)
			return nil, ccArchiveError{"invalid_url", "cc archive exceeded max redirects", true}
		}
		next, err := req.URL.Parse(loc)
		if err != nil {
			logger.L().Warn("cc_video.archive_blocked_redirect",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("reason", "invalid redirect location"),
			)
			return nil, ccArchiveError{"invalid_url", "invalid cc archive redirect location", true}
		}
		nextURL := next.String()
		if !strings.HasPrefix(nextURL, "https://") || !goodPutVideoMediaURL(nextURL, "video") {
			logger.L().Warn("cc_video.archive_blocked_redirect",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("reason", "non-https or blocked redirect target"),
			)
			return nil, ccArchiveError{"invalid_url", "blocked cc archive redirect target", true}
		}
		if _, err := s.validateOutboundURL(nextURL); err != nil {
			logger.L().Warn("cc_video.archive_blocked_redirect",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("reason", sanitizeCCDiagnostic(err.Error())),
			)
			return nil, ccArchiveError{"invalid_url", "blocked archive redirect", true}
		}
		cur = nextURL
	}
	return nil, ccArchiveError{"invalid_url", "cc archive exceeded max redirects", true}
}

// Verify the same private read path used for downloads, including after recovery
// of a previous attempt whose Studio metadata commit outcome was unknown.
func (s *OpenAIGatewayService) verifyCCObject(ctx context.Context, key string, expected int64) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, size, _, err := s.mediaCloud.OpenArchivedVideo(ctx, key)
	if errors.Is(err, ErrStudioThumbnailObjectMissing) {
		return ccArchiveError{"object_missing", "archived video object missing", true}
	}
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	if expected <= 0 || size != expected {
		return errors.New("CC archive size mismatch")
	}
	_, err = io.CopyN(io.Discard, body, min(expected, 512))
	return err
}

// The lease fences the receipt, not the hot retry deadline. An ambiguous
// metadata commit is never replaced by a DB fallback or a destructive delete.
func (s *OpenAIGatewayService) archiveCCPreSettlement(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob, a *Account, target, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Minute)
	defer cancel()
	var row VideoStudioJob
	var file *ccVideoFile
	var relay ccShanghaiFetcher
	save := func(kind, key string, b []byte) error {
		saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		saved, err := repo.SaveCCPreSettlementDelivery(saveCtx, j.ID, token, kind, key, b)
		if err != nil {
			return err
		}
		if !saved {
			if kind == "cos" {
				_ = s.mediaCloud.objectStore.Delete(saveCtx, []string{key})
			}
			return errors.New("archive lease lost")
		}
		if s.settleCCArchivedJob(ctx, repo, j) && j.APIKeyID == 0 {
			row.Status = "completed"
			if row.MediaArchivedAt == nil {
				now := time.Now()
				row.MediaArchivedAt = &now
			}
			if file != nil {
				s.previewCCStudioFile(ctx, row, file)
			} else if kind == "studio" {
				s.previewCCStudioObject(row)
			}
		}
		if relay != nil {
			ackCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer done()
			_ = relay.AckShanghaiFetchObject(ackCtx, key)
		}
		return nil
	}
	if j.APIKeyID == 0 {
		var err error
		row, err = repo.CCStudioJob(ctx, j.UserID, j.StudioRequestID)
		if err != nil {
			return err
		}
		if row.Receipt != j.PublicID || row.MediaDeletedAt != nil {
			return ccArchiveError{"studio_unavailable", "studio receipt mismatch or deleted media", true}
		}
		if row.MediaObjectKey != "" {
			if !s.MediaCloudArchiveEnabled() {
				return ErrMediaCloudUnavailable
			}
			if err := s.verifyCCObject(ctx, row.MediaObjectKey, row.MediaSizeBytes); err != nil {
				return err
			}
			return save("studio", row.MediaObjectKey, nil)
		}
	}
	var err error
	if candidate := s.ccShanghaiFetcher(j.UserID); candidate != nil && target != "" {
		if err = s.validateCCArchiveTarget(target); err != nil {
			return err
		}
		key, fetchErr := s.fetchCCArchive(ctx, candidate, j, &row, target)
		if fetchErr != nil {
			return fetchErr
		}
		if key != "" {
			relay = candidate
			if j.APIKeyID == 0 {
				return save("studio", key, nil)
			}
			return save("cos", key, nil)
		}
	}
	file, err = s.downloadCCArchive(ctx, j, a, target)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	saveDB := func(data []byte) error { return save(file.contentType, "", data) }
	if !s.MediaCloudArchiveEnabled() {
		return saveCCDatabaseArchive(ctx, repo, j.ID, file, VideoArchiveMaxBytes, saveDB)
	}
	putCtx, stop := context.WithTimeout(ctx, 240*time.Second)
	defer stop()
	if j.APIKeyID == 0 {
		err = s.archiveCCStudioFile(putCtx, &row, file)
		if err == nil {
			if err = s.verifyCCObject(ctx, row.MediaObjectKey, file.size); err != nil {
				return err
			}
			return save("studio", row.MediaObjectKey, nil)
		}
		var failure ccArchiveError
		if !errors.As(err, &failure) || failure.code != "cos_put_failed" {
			return err
		}
	} else {
		key := ccDeliveryKey(s.ccObjectPrefix(), j.ID) + "-" + uuid.NewString()
		if err = s.mediaCloud.objectStore.Put(putCtx, key, file.contentType, file.File, file.size); err == nil {
			if err = s.verifyCCObject(ctx, key, file.size); err != nil {
				_ = s.mediaCloud.objectStore.Delete(ctx, []string{key})
				return err
			}
			return save("cos", key, nil)
		}
	}
	if file.size > ccVideoDBFallbackMaxBytes {
		return ccArchiveError{"cos_put_failed", "video object upload failed", false}
	}
	if err = saveCCDatabaseArchive(ctx, repo, j.ID, file, ccVideoDBFallbackMaxBytes, saveDB); err != nil {
		return err
	}
	logger.L().Warn("cc_video.archive_cos_fallback_db", zap.String("job_id", j.ID), zap.Int64("bytes", file.size))
	return nil
}

func (s *OpenAIGatewayService) validateCCArchiveTarget(target string) error {
	if target == "" {
		return ccArchiveError{"upstream_temporary", "missing signed media URL", false}
	}
	if !strings.HasPrefix(target, "https://") || !goodPutVideoMediaURL(target, "video") {
		return ccArchiveError{"invalid_url", "invalid upstream media URL", true}
	}
	if _, err := s.validateOutboundURL(target); err != nil {
		return ccArchiveError{"invalid_url", "blocked upstream media URL", true}
	}
	return nil
}

func (s *OpenAIGatewayService) downloadCCArchive(ctx context.Context, j DurableVideoJob, a *Account, target string) (*ccVideoFile, error) {
	if err := s.validateCCArchiveTarget(target); err != nil {
		return nil, err
	}
	proxy, err := ResolveAccountProxyURL(a)
	if err != nil {
		return nil, err
	}
	return downloadCCVideo(ctx, func(reqCtx context.Context) (*http.Response, error) {
		return s.openCCArchiveMedia(reqCtx, j, a, proxy, target)
	}, 45*time.Second)
}

// Legacy jobs were already charged. Restore media without settling again.
func (s *OpenAIGatewayService) archiveCC(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob, a *Account, target string) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Minute)
	defer cancel()
	prefix := s.ccObjectPrefix()
	_ = cleanupCCInputs(ctx, s.ccStore(), prefix, j)
	var row VideoStudioJob
	if j.APIKeyID == 0 && s.MediaCloudArchiveEnabled() {
		var err error
		row, err = repo.CCStudioJob(ctx, j.UserID, j.StudioRequestID)
		if err != nil || row.Receipt != j.PublicID {
			return
		}
		if row.MediaObjectKey != "" || row.MediaDeletedAt != nil {
			_ = repo.SaveCCDelivery(ctx, j.ID, "studio", nil)
			return
		}
	}
	f, err := s.downloadCCArchive(ctx, j, a, target)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if !s.MediaCloudArchiveEnabled() {
		_ = saveCCDatabaseArchive(ctx, repo, j.ID, f, VideoArchiveMaxBytes, func(data []byte) error {
			return repo.SaveCCDelivery(ctx, j.ID, f.contentType, data)
		})
		return
	}
	if j.APIKeyID == 0 {
		if s.archiveCCStudioFile(ctx, &row, f) == nil {
			_ = repo.SaveCCDelivery(ctx, j.ID, "studio", nil)
			s.previewCCStudioFile(ctx, row, f)
		}
		return
	}
	if s.mediaCloud.objectStore.Put(ctx, ccDeliveryKey(prefix, j.ID), f.contentType, f.File, f.size) == nil {
		_ = repo.SaveCCDelivery(ctx, j.ID, "cos", nil)
	}
}

func (j *DurableVideoJob) ccDeliveryExpiry() time.Time {
	if j.ArchivedAt != nil {
		return j.ArchivedAt.Add(24 * time.Hour)
	}
	return j.CreatedAt.Add(24 * time.Hour)
}

var ErrVideoContentPending = errors.New("video archive pending")

func (s *OpenAIGatewayService) OpenCCVideo(ctx context.Context, j *DurableVideoJob) (io.ReadCloser, int64, string, error) {
	if j == nil || !IsCCVideoTaskID(j.PublicID) || j.State == "failed" || j.State == "expired" {
		return nil, 0, "", ErrStudioThumbnailObjectMissing
	}
	if j.State != "completed" {
		return nil, 0, "", ErrVideoContentPending
	}
	if !time.Now().Before(j.ccDeliveryExpiry()) {
		return nil, 0, "", ErrStudioThumbnailObjectMissing
	}
	if j.CCDeliveryType == "" && j.ArchivedAt == nil {
		return nil, 0, "", ErrVideoContentPending
	}
	if j.CCDeliveryType == "cos" && s.MediaCloudArchiveEnabled() {
		return s.mediaCloud.OpenArchivedVideo(ctx, ccDeliveryObjectKey(s.ccObjectPrefix(), *j))
	}
	if strings.HasPrefix(j.CCDeliveryType, "video/") {
		repo := s.ccVideoJobs()
		if repo == nil {
			return nil, 0, "", ErrMediaCloudUnavailable
		}
		b, err := repo.ReadCCDelivery(ctx, j.ID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && len(b) == 0) {
			return nil, 0, "", ErrStudioThumbnailObjectMissing
		}
		if err != nil {
			return nil, 0, "", err
		}
		return io.NopCloser(bytes.NewReader(b)), int64(len(b)), j.CCDeliveryType, nil
	}
	return nil, 0, "", ErrMediaCloudUnavailable
}

func (s *OpenAIGatewayService) PresignCCVideoURL(
	ctx context.Context,
	j *DurableVideoJob,
	credentialExpiresAt *time.Time,
) (*VideoStudioContentURLResult, error) {
	if j == nil || j.State != "completed" || !IsCCVideoTaskID(j.PublicID) || j.CCDeliveryType != "cos" || !s.MediaCloudArchiveEnabled() {
		return &VideoStudioContentURLResult{Direct: false}, nil
	}
	now := time.Now()
	expiresAt := now.Add(videoStudioDirectMaxTTL)
	hardExpiry := j.ccDeliveryExpiry()
	if hardExpiry.Before(expiresAt) {
		expiresAt = hardExpiry
	}
	if credentialExpiresAt != nil && credentialExpiresAt.Before(expiresAt) {
		expiresAt = *credentialExpiresAt
	}
	ttl := expiresAt.Sub(now)
	if ttl < time.Second {
		return &VideoStudioContentURLResult{Direct: false}, nil
	}
	filename := "video-" + j.PublicID + ".mp4"
	signed, err := s.mediaCloud.PresignArchivedVideo(ctx, ccDeliveryObjectKey(s.ccObjectPrefix(), *j), filename, ttl)
	if err != nil {
		return &VideoStudioContentURLResult{Direct: false}, nil
	}
	return &VideoStudioContentURLResult{
		Direct:      true,
		URL:         signed,
		ExpiresAt:   expiresAt.Unix(),
		ContentType: "video/mp4",
		Filename:    filename,
	}, nil
}

// The public model and funding grant stay GoodPut's. The private quote is used
// only to revalidate the selected SKU before the reservation and POST.
func (s *OpenAIGatewayService) hybridGroup(ctx context.Context, g *Group, model string) *Group {
	spec, ok := HybridCCBackingSpec(model)
	if !ok || g == nil || s.cfg == nil || !s.cfg.Gateway.CCVideoEnabled || !s.cfg.Gateway.GoodPutVideoWanEnabled {
		return nil
	}
	copy := *g
	if reader, ok := s.accountRepo.(interface {
		CCDispatchCanary(context.Context, int64) (bool, error)
	}); ok {
		var err error
		copy.DispatchCanary, err = reader.CCDispatchCanary(ctx, g.ID)
		if err != nil {
			return nil
		}
	}
	if spec.Status == "canary" && !copy.DispatchCanary {
		return nil
	}
	return &copy
}
func (s *OpenAIGatewayService) PrepareHybridCC(ctx context.Context, key *APIKey, r *CCVideoRequest, price float64, currency string) bool {
	if s == nil || s.accountRepo == nil || key == nil || r == nil || !s.StudioModelGroup(key.Group, r.Model) {
		return false
	}
	k := *key
	k.Group = s.hybridGroup(ctx, k.Group, r.Model)
	if k.Group == nil || r.Media.ValidateForModel(r.Model) != nil {
		return false
	}
	spec, ok := HybridCCBackingSpec(r.Model)
	if !ok || len([]rune(r.Prompt)) > spec.MaxPromptChars {
		return false
	}
	for _, m := range r.Media {
		if strings.HasPrefix(m.URL, "data:") && s.ccStore() == nil {
			return false
		}
	}
	factor, err := s.freshStudioVideoRate(ctx, &k)
	if err != nil {
		return false
	}
	byGroup, err := s.videoCatalogueAccounts(ctx, []videoCatalogueWallet{{&k, factor}})
	if err != nil {
		return false
	}
	d, quote := ccPriceTable(k.Group, r.Model, factor, byGroup[k.Group.ID]).quote(&k, r.Size, r.Seconds, r.hasVideo())
	if !d.OK || d.BlockedByMarginFloor || d.Plan.FinalAmount != price || d.Plan.Currency != currency || quote == "" {
		return false
	}
	r.QuoteID = quote
	return true
}

// A nil job and a typed pre-dispatch error are both required. Never infer
// safety from an HTTP status or the generic public video_unavailable code.
func CCRejectedBeforeSend(j *DurableVideoJob, err error) bool {
	if j != nil || err == nil || errors.Is(err, errCCUnconfirmed) {
		return false
	}
	for _, e := range []error{errCCNotSent, ErrCCInputUnavailable, ErrCCInputUpload, ErrCCCatalogUnavailable, ErrCCQuoteChanged, ErrCCMarginFloorBlocked} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}
