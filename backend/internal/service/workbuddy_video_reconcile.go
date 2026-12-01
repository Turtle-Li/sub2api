package service

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

func (s *OpenAIGatewayService) reconcileWorkBuddyVideo(ctx context.Context) {
	if !runtimegate.SharedWorkAllowed() {
		return
	}
	repo := s.workBuddyVideoJobs()
	job, err := repo.ClaimVideoJob(ctx)
	if err != nil {
		slog.Warn("workbuddy video reconciliation scan failed")
		return
	}
	if job == nil {
		return
	}
	if !workBuddyNativeVideoID.MatchString(job.NativeID) {
		slog.Warn("workbuddy video receipt missing; review required", "reservation_id", job.ID)
		return
	}
	if time.Since(job.CreatedAt) >= workBuddyVideoReceiptWindow {
		applied, err := repo.ReviewWorkBuddyVideoJob(ctx, job.ID, GoodPutReviewReceiptExpired)
		s.afterDurableVideoFinish(ctx, *job, "review", applied, err)
		return
	}
	account, err := s.accountRepo.GetByID(ctx, job.AccountID)
	if err != nil || !s.WorkBuddyVideoAccountMatches(account, job.Model) {
		return
	}
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil || !slot.Acquired {
		return
	}
	defer slot.ReleaseFunc()
	if !runtimegate.SharedWorkAllowed() {
		return
	}
	req, proxy, err := s.newWorkBuddyVideoRequest(ctx, account, job, http.MethodGet, job.NativeID, nil)
	if err != nil {
		return
	}
	receipt, err := s.requestWorkBuddyVideoReceipt(req, proxy, account, job)
	if err != nil || !runtimegate.SharedWorkAllowed() {
		return
	}
	switch receipt.Status {
	case "failed":
		s.finishDurableVideo(ctx, repo, *job, "failed")
	case "completed":
		if len(receipt.Data) == 0 || strings.TrimSpace(receipt.Data[0].URL) == "" {
			return // Not enough evidence to charge or to declare a failure.
		}
		s.settleWorkBuddyVideo(ctx, repo, job, account, receipt)
	}
}

func (s *OpenAIGatewayService) settleWorkBuddyVideo(ctx context.Context, repo WorkBuddyVideoJobRepository, job *DurableVideoJob, account *Account, receipt workBuddyVideoReceipt) {
	seconds := job.Seconds // Kling settles the confirmed quote, not upstream rounding (e.g. 5 -> 6).
	if job.Model == GoodPutH3Model {
		seconds = receipt.Usage.Duration
		if seconds < 4 || seconds > job.Seconds {
			applied, err := repo.ReviewWorkBuddyVideoJob(ctx, job.ID, GoodPutReviewUsageUnverified)
			s.afterDurableVideoFinish(ctx, *job, "review", applied, err)
			if applied {
				job.State, job.ReviewReason = "review", GoodPutReviewUsageUnverified
				s.captureWorkBuddyVideoPoster(ctx, job, account)
			}
			return
		}
	}
	applied, err := repo.CompleteWorkBuddyVideoJob(ctx, job.ID, seconds)
	s.afterDurableVideoFinish(ctx, *job, "completed", applied, err)
	if applied {
		job.State = "completed"
		slog.Info("workbuddy video settled", "task_id", job.PublicID, "model", job.Model,
			"requested_seconds", job.Seconds, "billed_seconds", seconds, "provider_seconds", receipt.Usage.Duration, "provider_credits", receipt.Usage.Credit)
		s.captureWorkBuddyVideoPoster(ctx, job, account)
	}
}

func (s *OpenAIGatewayService) captureWorkBuddyVideoPoster(ctx context.Context, job *DurableVideoJob, account *Account) {
	if job.APIKeyID != VideoStudioWalletSlot || job.StudioRequestID == "" {
		return
	}
	src := &StudioPosterSource{receipt: job.PublicID, open: func(ctx context.Context) (*http.Response, error) {
		return s.openWorkBuddyVideoContent(ctx, account, job)
	}}
	s.CaptureVideoStudioPoster(ctx, VideoStudioJob{ID: job.StudioRequestID, UserID: job.UserID, GroupID: job.GroupID,
		KeyID: job.APIKeyID, Model: job.Model, Receipt: job.PublicID, Status: "completed", CreatedAt: job.CreatedAt}, src, s.studioMediaWriter())
}
