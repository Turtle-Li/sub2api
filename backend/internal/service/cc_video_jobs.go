package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type CCVideoJobRepository interface {
	DurableVideoJobRepository
	CCStudioJob(context.Context, int64, string) (VideoStudioJob, error)
	SaveCCDelivery(context.Context, string, string, []byte) error
	ReadCCDelivery(context.Context, string) ([]byte, error)
	ClaimCCCleanup(context.Context) (*DurableVideoJob, error)
	FinishCCCleanup(context.Context, string) error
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
	if repo == nil || key == nil || key.GroupID == nil || !IsCCVideoTaskID(id) || !isVideoStudioModelOnly(key.Group) {
		return nil, nil
	}
	job, err := repo.FindVideoJob(ctx, id, key.UserID, key.ID, *key.GroupID)
	if err != nil || job == nil || !IsCCVideoModel(job.Model) || !key.Group.ModelAllowlist.Allows(job.Model) {
		return nil, err
	}
	return job, nil
}
func CCVideoPublic(j *DurableVideoJob) gin.H {
	status := j.State
	if status == "pending" || status == "submitting" {
		status = "in_progress"
	}
	out := gin.H{"id": j.PublicID, "object": "video", "model": j.Model, "status": status, "created_at": j.CreatedAt.Unix(), "seconds": j.Seconds, "resolution": j.Resolution}
	switch status {
	case "completed":
		out["usage"] = gin.H{"duration_seconds": j.Seconds}
		out["video_url"] = "/v1/videos/" + j.PublicID + "/content"
	case "failed":
		out["error"] = gin.H{"code": "generation_failed", "message": "Video generation failed"}
	case "review":
		out["error"] = gin.H{"code": "outcome_unconfirmed", "message": "Video outcome is being reviewed; do not resubmit"}
	}
	return out
}
func (s *OpenAIGatewayService) SubmitCCVideoJob(ctx context.Context, key *APIKey, r *CCVideoRequest) (*DurableVideoJob, error) {
	repo := s.ccVideoJobs()
	if repo == nil || key == nil || key.GroupID == nil || r == nil || s.concurrencyService == nil || !runtimegate.SharedWorkAllowed() || !s.StudioModelGroup(key.Group, r.Model) {
		return nil, errCCNotSent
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
	factor, err := s.freshStudioVideoRate(ctx, &k)
	if err != nil {
		return nil, errCCNotSent
	}
	byGroup, err := s.videoCatalogueAccounts(ctx, []videoCatalogueWallet{{&k, factor}})
	if err != nil {
		return nil, errCCNotSent
	}
	p, quote, ok := ResolveCCVideoQuote(&k, r.Model, r.Size, r.Seconds, r.hasVideo(), factor, byGroup[k.Group.ID])
	studio, isStudio := ctx.Value(videoStudioQuoteKey{}).(videoStudioQuote)
	if !ok || ((isStudio || r.QuoteID != "") && r.QuoteID != quote) || !acceptsStudioQuote(ctx, p.FinalAmount, p.Currency) {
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
	if err != nil || !a.supportsCCVideo() || a.ID != p.AccountID || !a.IsSchedulable() || a.IsShadow() || !a.ccAllows(p.UpstreamModel) || !a.matchesSchedulingGroup(key.GroupID) {
		return nil, ErrCCQuoteChanged
	}
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil || !slot.Acquired {
		return nil, ErrGoodPutVideoLimit
	}
	defer slot.ReleaseFunc()
	_, reference := ccAmount(p.UnitPrice, p.BillingQuantity, 1)
	billingUID, teamID := EffectiveCLIBillingUserID(ctx, k.UserID)
	j := DurableVideoJob{ID: uuid.NewString(), PublicID: "ccv_" + strings.ReplaceAll(uuid.NewString(), "-", ""), Model: r.Model, UserID: k.UserID, BillingUserID: billingUID, TeamID: teamID, APIKeyID: k.ID, GroupID: *k.GroupID, AccountID: a.ID, CCPlan: p, CCQuoteID: quote, RelayOrigin: CCVideoOrigin, State: "submitting", CreatedAt: time.Now(), Seconds: p.Seconds, Resolution: p.Resolution, Multiplier: factor, Currency: p.Currency, HoldAmount: p.FinalAmount, ReferenceAmount: reference, AccountRate: a.BillingRateMultiplier(), StudioGroupShared: k.ID == 0 && studioSharedGroup(s.cfg, k.Group), StudioRequestID: studio.requestID}
	j.CCInputCount = inputCount
	if a.SupportsAccountQuota() && a.HasAnyQuotaLimit() {
		j.AccountQuotaCost = QuantizeUsageBillingAmount(reference * j.AccountRate)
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
	return s.dispatchCC(ctx, repo, a, r, j)
}

// Only the caller that committed this reservation may enter dispatch. Neither
// polling nor recovery contains a path back to the non-idempotent POST.
func (s *OpenAIGatewayService) dispatchCC(ctx context.Context, repo CCVideoJobRepository, a *Account, r *CCVideoRequest, j DurableVideoJob) (*DurableVideoJob, error) {
	submit, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	prefix := s.ccObjectPrefix()
	stage := "prepare_body"
	body, err := r.body(submit, j, s.ccStore(), prefix)
	var bodyErr error
	var receipt ccReceipt
	if err == nil {
		stage = "send_upstream"
		receipt, err = s.sendCC(submit, a, "", body)
	} else {
		bodyErr = err
		err = errCCNotSent
	}
	save, stop := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer stop()
	if err == nil && receipt.Status != "FAILED" {
		if repo.AttachVideoReceipt(save, j.ID, j.PublicID, receipt.ID) == nil {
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
		triggerCCVideoCatalogRefresh()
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
	applied, finishErr := repo.FinishVideoJob(save, j.ID, state)
	s.afterDurableVideoFinish(save, j, state, applied, finishErr)
	if !applied || finishErr != nil {
		state = "review"
	}
	j.State = state
	if state == "failed" {
		_ = cleanupCCInputs(ctx, s.ccStore(), prefix, j)
	}
	return &j, nil
}
func (s *OpenAIGatewayService) reconcileCCVideo(ctx context.Context) {
	repo := s.ccVideoJobs()
	if repo == nil || !runtimegate.SharedWorkAllowed() {
		return
	}
	if j, err := repo.ClaimCCCleanup(ctx); err == nil && j != nil {
		s.cleanupCC(ctx, repo, *j)
	}
	j, err := repo.ClaimVideoJob(ctx)
	if err != nil || j == nil {
		return
	}
	if j.NativeID == "" || j.RelayOrigin != CCVideoOrigin {
		if j.State != "review" {
			s.finishDurableVideo(ctx, repo, *j, "review")
		}
		return
	}
	// Only quarantine unsettled (submitting/pending) jobs after 10h; already-completed
	// unarchived jobs remain eligible for archive retry throughout the 24h window.
	if j.State != "review" && j.State != "completed" && time.Since(j.CreatedAt) >= 10*time.Hour {
		s.finishDurableVideo(ctx, repo, *j, "review")
		return
	}
	if (j.State == "review" || j.State == "completed") && time.Since(j.CreatedAt) >= 24*time.Hour {
		return
	}
	a, err := s.accountRepo.GetByID(ctx, j.AccountID)
	if err != nil || !a.supportsCCVideo() || a.ID != j.AccountID {
		return
	}
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil || !slot.Acquired {
		return
	}
	defer slot.ReleaseFunc()
	task, err := s.sendCC(ctx, a, j.NativeID, nil)
	if err != nil || !runtimegate.SharedWorkAllowed() {
		return
	}
	if task.Status == "FAILED" && (j.State == "pending" || (j.State == "review" && j.NativeID != "")) {
		logger.L().Warn("cc_video.upstream_failed",
			zap.String("job_id", j.ID),
			zap.String("public_id", j.PublicID),
			zap.Int64("account_id", j.AccountID),
			zap.String("upstream_model", j.CCPlan.UpstreamModel),
			zap.String("reason", task.Reason),
		)
		s.finishDurableVideo(ctx, repo, *j, "failed")
		_ = cleanupCCInputs(ctx, s.ccStore(), s.ccObjectPrefix(), *j)
		return
	}
	if task.Status != "SUCCEEDED" {
		return
	}
	if j.State != "completed" {
		applied, err := repo.FinishVideoJob(ctx, j.ID, "completed")
		s.afterDurableVideoFinish(ctx, *j, "completed", applied, err)
		if !applied || err != nil {
			return
		}
		j.State = "completed"
	}
	s.archiveCC(ctx, repo, *j, a, task.URL)
}
func ccDeliveryKey(prefix, id string) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		prefix = "cc-private"
	}
	return prefix + "/results/" + id
}
func (s *OpenAIGatewayService) cleanupCC(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob) {
	prefix := s.ccObjectPrefix()
	if cleanupCCInputs(ctx, s.ccStore(), prefix, j) != nil {
		return
	}
	if j.CCDeliveryType == "cos" {
		if s.ccStore() == nil || s.ccStore().Delete(ctx, []string{ccDeliveryKey(prefix, j.ID)}) != nil {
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
			return nil, errors.New("cc archive exceeded max redirects")
		}
		next, err := req.URL.Parse(loc)
		if err != nil {
			logger.L().Warn("cc_video.archive_blocked_redirect",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("reason", "invalid redirect location"),
			)
			return nil, errors.New("invalid cc archive redirect location")
		}
		nextURL := next.String()
		if !strings.HasPrefix(nextURL, "https://") || !goodPutVideoMediaURL(nextURL, "video") {
			logger.L().Warn("cc_video.archive_blocked_redirect",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("reason", "non-https or blocked redirect target"),
			)
			return nil, errors.New("blocked cc archive redirect target")
		}
		if _, err := s.validateOutboundURL(nextURL); err != nil {
			logger.L().Warn("cc_video.archive_blocked_redirect",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("reason", sanitizeCCDiagnostic(err.Error())),
			)
			return nil, err
		}
		cur = nextURL
	}
	return nil, errors.New("cc archive exceeded max redirects")
}

func (s *OpenAIGatewayService) archiveCC(ctx context.Context, repo CCVideoJobRepository, j DurableVideoJob, a *Account, target string) {
	if !strings.HasPrefix(target, "https://") || !goodPutVideoMediaURL(target, "video") {
		logger.L().Warn("cc_video.archive_invalid_target",
			zap.String("job_id", j.ID),
			zap.String("public_id", j.PublicID),
		)
		return
	}
	if _, err := s.validateOutboundURL(target); err != nil {
		logger.L().Warn("cc_video.archive_blocked_target",
			zap.String("job_id", j.ID),
			zap.String("public_id", j.PublicID),
			zap.String("reason", sanitizeCCDiagnostic(err.Error())),
		)
		return
	}
	proxy, err := ResolveAccountProxyURL(a)
	if err != nil {
		return
	}
	// Detach from the short reconciliation poll tick so 20-30s videos (25-60 MB)
	// have sufficient budget to download, extract a poster, and archive to COS.
	archiveCtx, archiveStop := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Minute)
	defer archiveStop()
	open := func(reqCtx context.Context) (*http.Response, error) {
		return s.openCCArchiveMedia(reqCtx, j, a, proxy, target)
	}
	prefix := s.ccObjectPrefix()
	// Input cleanup is retried independently; a COS deletion failure must not lose the movie.
	_ = cleanupCCInputs(archiveCtx, s.ccStore(), prefix, j)
	if j.APIKeyID == 0 && s.MediaCloudArchiveEnabled() {
		row, err := repo.CCStudioJob(archiveCtx, j.UserID, j.StudioRequestID)
		if err != nil || row.Receipt != j.PublicID {
			return
		}
		if row.MediaObjectKey == "" && row.MediaDeletedAt == nil {
			s.CaptureVideoStudioMedia(archiveCtx, &row, &StudioPosterSource{receipt: j.PublicID, open: open}, s.studioMediaWriter())
		}
		if row.MediaObjectKey != "" || row.MediaDeletedAt != nil {
			_ = repo.SaveCCDelivery(archiveCtx, j.ID, "studio", nil)
		} else {
			logger.L().Warn("cc_video.archive_studio_incomplete",
				zap.String("job_id", j.ID),
				zap.String("public_id", j.PublicID),
				zap.String("studio_request_id", j.StudioRequestID),
			)
		}
		return
	}
	// Bearer deliveries are private, expire after 24h and never consume Studio quota.
	dlCtx, dlStop := context.WithTimeout(archiveCtx, 90*time.Second)
	defer dlStop()
	_, _ = decodeStudioVideoMedia(dlCtx, open, func(f *os.File, n int64, ct string, _ []byte) {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return
		}
		if s.MediaCloudArchiveEnabled() {
			putCtx, putStop := context.WithTimeout(archiveCtx, 240*time.Second)
			defer putStop()
			if s.mediaCloud.objectStore.Put(putCtx, ccDeliveryKey(prefix, j.ID), ct, f, n) == nil {
				_ = repo.SaveCCDelivery(archiveCtx, j.ID, "cos", nil)
			}
			return
		}
		// No signed result URL is ever persisted, even on text-only installations.
		if b, err := io.ReadAll(io.LimitReader(f, VideoArchiveMaxBytes+1)); err == nil && int64(len(b)) == n {
			_ = repo.SaveCCDelivery(archiveCtx, j.ID, ct, b)
		}
	})
}
func (s *OpenAIGatewayService) OpenCCVideo(ctx context.Context, j *DurableVideoJob) (io.ReadCloser, int64, string, error) {
	if j == nil || j.State != "completed" || !IsCCVideoTaskID(j.PublicID) || time.Since(j.CreatedAt) >= 24*time.Hour {
		return nil, 0, "", ErrMediaCloudUnavailable
	}
	if j.CCDeliveryType == "cos" && s.MediaCloudArchiveEnabled() {
		return s.mediaCloud.OpenArchivedVideo(ctx, ccDeliveryKey(s.ccObjectPrefix(), j.ID))
	}
	if strings.HasPrefix(j.CCDeliveryType, "video/") {
		b, err := s.ccVideoJobs().ReadCCDelivery(ctx, j.ID)
		if err == nil && len(b) > 0 {
			return io.NopCloser(bytes.NewReader(b)), int64(len(b)), j.CCDeliveryType, nil
		}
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
	hardExpiry := j.CreatedAt.Add(24 * time.Hour)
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
	signed, err := s.mediaCloud.PresignArchivedVideo(ctx, ccDeliveryKey(s.ccObjectPrefix(), j.ID), filename, ttl)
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
