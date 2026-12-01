package service

import (
	"context"
	"regexp"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

type WorkBuddyVideoReviewOutcome string

const (
	WorkBuddyVideoAccepted      WorkBuddyVideoReviewOutcome = "accepted"
	WorkBuddyVideoCompleted     WorkBuddyVideoReviewOutcome = "completed"
	WorkBuddyVideoFailed        WorkBuddyVideoReviewOutcome = "failed"
	WorkBuddyVideoNotDispatched WorkBuddyVideoReviewOutcome = "not_dispatched"
)

var (
	workBuddyEvidenceRef           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	ErrWorkBuddyVideoReviewInvalid = infraerrors.BadRequest("INVALID_VIDEO_REVIEW_EVIDENCE", "A verified original dispatch or terminal outcome record is required")
	ErrWorkBuddyVideoReviewState   = infraerrors.Conflict("VIDEO_REVIEW_CONFLICT", "Evidence conflicts with the original video binding, state, or previously recorded review")
	ErrWorkBuddyVideoReviewMissing = infraerrors.NotFound("VIDEO_REVIEW_NOT_FOUND", "WorkBuddy video reservation not found")
)

// This is an operator attestation of independently checked relay evidence, not
// evidence from the requester. A receipt lookup alone does not prove that an
// orphan receipt belongs to this reservation; absence and expiry prove nothing.
type WorkBuddyVideoReviewEvidence struct {
	Outcome       WorkBuddyVideoReviewOutcome `json:"outcome"`
	Reference     string                      `json:"evidence_ref"`
	AccountID     int64                       `json:"account_id"`
	RelayOrigin   string                      `json:"relay_origin"`
	NativeID      string                      `json:"native_id,omitempty"`
	BilledSeconds int                         `json:"billed_seconds,omitempty"`
	RejectionCode string                      `json:"rejection_code,omitempty"`
}

type WorkBuddyVideoReviewCommand struct {
	JobID   string
	AdminID int64
	WorkBuddyVideoReviewEvidence
}

type WorkBuddyVideoReviewResult struct {
	Applied bool   `json:"applied"`
	State   string `json:"state"`
	TaskID  string `json:"task_id,omitempty"`
}

func (cmd WorkBuddyVideoReviewCommand) Validate() error {
	id, err := uuid.Parse(cmd.JobID)
	if err != nil || id == uuid.Nil || id.String() != cmd.JobID || cmd.AdminID <= 0 || cmd.AccountID <= 0 ||
		!workBuddyEvidenceRef.MatchString(cmd.Reference) || cmd.RelayOrigin == "" || config.WorkBuddyVideoOrigin(cmd.RelayOrigin) != cmd.RelayOrigin {
		return ErrWorkBuddyVideoReviewInvalid
	}
	if cmd.Outcome == WorkBuddyVideoNotDispatched {
		if cmd.NativeID == "" && cmd.BilledSeconds == 0 && (cmd.RejectionCode == "no_account" || cmd.RejectionCode == "model_unavailable") {
			return nil
		}
		return ErrWorkBuddyVideoReviewInvalid
	}
	if !workBuddyNativeVideoID.MatchString(cmd.NativeID) || cmd.RejectionCode != "" {
		return ErrWorkBuddyVideoReviewInvalid
	}
	switch cmd.Outcome {
	case WorkBuddyVideoAccepted, WorkBuddyVideoFailed:
		if cmd.BilledSeconds == 0 {
			return nil
		}
	case WorkBuddyVideoCompleted:
		if cmd.BilledSeconds >= 0 && cmd.BilledSeconds <= 15 {
			return nil
		}
	}
	return ErrWorkBuddyVideoReviewInvalid
}

// ResolveWorkBuddyVideoReview writes no upstream requests. Successful acceptance
// rejoins normal GET-only reconciliation and never restarts the delivery window.
func (s *OpsService) ResolveWorkBuddyVideoReview(ctx context.Context, cmd WorkBuddyVideoReviewCommand) (WorkBuddyVideoReviewResult, error) {
	if err := s.RequireMonitoringEnabled(ctx); err != nil {
		return WorkBuddyVideoReviewResult{}, err
	}
	if err := cmd.Validate(); err != nil {
		return WorkBuddyVideoReviewResult{}, err
	}
	gateway := s.openAIGatewayService
	if gateway == nil || !runtimegate.SharedWorkAllowed() {
		return WorkBuddyVideoReviewResult{}, infraerrors.ServiceUnavailable("VIDEO_REVIEW_UNAVAILABLE", "WorkBuddy video review is unavailable")
	}
	repo := gateway.workBuddyVideoJobs()
	if repo == nil {
		return WorkBuddyVideoReviewResult{}, infraerrors.ServiceUnavailable("VIDEO_REVIEW_UNAVAILABLE", "WorkBuddy video review is unavailable")
	}
	job, applied, err := repo.ResolveWorkBuddyVideoReview(ctx, cmd)
	if err != nil {
		return WorkBuddyVideoReviewResult{}, err
	}
	if cmd.Outcome != WorkBuddyVideoAccepted {
		// Retry cache invalidation even on an idempotent retry of a committed outcome.
		invalidate, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		gateway.afterDurableVideoFinish(invalidate, *job, job.State, true, nil)
	}
	return WorkBuddyVideoReviewResult{Applied: applied, State: job.State, TaskID: job.PublicID}, nil
}
