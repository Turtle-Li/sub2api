package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r videoJobLedger) ResolveWorkBuddyVideoReview(ctx context.Context, cmd service.WorkBuddyVideoReviewCommand) (*service.DurableVideoJob, bool, error) {
	if err := cmd.Validate(); err != nil {
		return nil, false, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	job, err := scanDurableVideoJob(tx.QueryRowContext(ctx, `SELECT `+r.jobColumns()+` FROM workbuddy_video_jobs WHERE id=$1 FOR UPDATE`, cmd.JobID))
	if err != nil {
		return nil, false, err
	}
	if job == nil {
		return nil, false, service.ErrWorkBuddyVideoReviewMissing
	}
	if job.AccountID != cmd.AccountID || job.RelayOrigin != cmd.RelayOrigin {
		return nil, false, service.ErrWorkBuddyVideoReviewState
	}
	var sameEvidence bool
	err = tx.QueryRowContext(ctx, `SELECT evidence_ref=$3 AND native_id=$4 AND reported_seconds=$5 AND rejection_code=$6
		FROM workbuddy_video_review_actions WHERE job_id=$1 AND outcome=$2`,
		cmd.JobID, cmd.Outcome, cmd.Reference, cmd.NativeID, cmd.BilledSeconds, cmd.RejectionCode).Scan(&sameEvidence)
	switch {
	case err == nil && sameEvidence:
		return job, false, tx.Commit()
	case err == nil:
		return nil, false, service.ErrWorkBuddyVideoReviewState
	case !errors.Is(err, sql.ErrNoRows):
		return nil, false, err
	}
	if err := applyWorkBuddyReviewEvidence(job, cmd.WorkBuddyVideoReviewEvidence); err != nil {
		return nil, false, err
	}
	if err := r.writeWorkBuddyReview(ctx, tx, *job); err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO workbuddy_video_review_actions
		(job_id,outcome,admin_user_id,evidence_ref,native_id,reported_seconds,rejection_code) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		cmd.JobID, cmd.Outcome, cmd.AdminID, cmd.Reference, cmd.NativeID, cmd.BilledSeconds, cmd.RejectionCode); err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ops_alert_events SET status='resolved',resolved_at=NOW()
		WHERE workbuddy_video_job_id=$1 AND status='firing'`, job.ID); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return job, true, nil
}

func applyWorkBuddyReviewEvidence(job *service.DurableVideoJob, evidence service.WorkBuddyVideoReviewEvidence) error {
	if job.State != "review" || (job.NativeID != "" && job.NativeID != evidence.NativeID) {
		return service.ErrWorkBuddyVideoReviewState
	}
	switch evidence.Outcome {
	case service.WorkBuddyVideoAccepted:
		if job.NativeID != "" || job.ReviewReason != "" {
			return service.ErrWorkBuddyVideoReviewState
		}
		job.State = "pending"
	case service.WorkBuddyVideoCompleted:
		switch job.Model {
		case service.GoodPutH3Model:
			if evidence.BilledSeconds < 4 || evidence.BilledSeconds > job.Seconds {
				return service.ErrWorkBuddyVideoReviewInvalid
			}
			job.BilledSeconds = evidence.BilledSeconds
		case service.KlingVideoModel:
			if evidence.BilledSeconds != 0 {
				return service.ErrWorkBuddyVideoReviewInvalid
			}
			job.BilledSeconds = job.Seconds
		default:
			return service.ErrWorkBuddyVideoReviewState
		}
		job.State = "completed"
	case service.WorkBuddyVideoFailed, service.WorkBuddyVideoNotDispatched:
		// Expiry itself is not a failure. A known completion must never be
		// released even if a later lookup or purported failure contradicts it.
		if job.ReviewReason != "" && (job.ReviewReason != service.GoodPutReviewReceiptExpired || evidence.Outcome != service.WorkBuddyVideoFailed) {
			return service.ErrWorkBuddyVideoReviewState
		}
		job.State = "failed"
	default:
		return service.ErrWorkBuddyVideoReviewInvalid
	}
	if job.NativeID == "" && evidence.NativeID != "" {
		job.NativeID = evidence.NativeID
		job.PublicID = "vjob_" + strings.ReplaceAll(job.ID, "-", "")
	}
	return nil
}

func (r videoJobLedger) writeWorkBuddyReview(ctx context.Context, tx *sql.Tx, job service.DurableVideoJob) error {
	var id string
	err := tx.QueryRowContext(ctx, `UPDATE workbuddy_video_jobs SET state=$2,public_id=NULLIF($3,''),native_id=NULLIF($4,''),
		billed_seconds=NULLIF($5,0),next_poll_at=CASE WHEN $2='pending' THEN NOW() ELSE next_poll_at END
		WHERE id=$1 AND ($2<>'pending' OR created_at>NOW()-INTERVAL '12 hours') RETURNING id`,
		job.ID, job.State, job.PublicID, job.NativeID, job.BilledSeconds).Scan(&id)
	if err != nil {
		var constraint *pq.Error
		if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &constraint) && constraint.Constraint == "workbuddy_video_jobs_relay_receipt_idx") {
			return service.ErrWorkBuddyVideoReviewState
		}
		return err
	}
	if job.State != "pending" {
		return r.applyVideoJobSettlement(ctx, tx, job, true)
	}
	if job.APIKeyID == service.VideoStudioWalletSlot {
		err := tx.QueryRowContext(ctx, `UPDATE video_studio_jobs SET receipt=$5,state='queued'
			WHERE id=$1 AND user_id=$2 AND group_id=$3 AND api_key_id=0 AND model=$4
			AND state IN ('submitting','uncertain') AND receipt IS NULL RETURNING id`,
			job.StudioRequestID, job.UserID, job.GroupID, job.Model, job.PublicID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrWorkBuddyVideoReviewState
		}
		return err
	}
	return nil
}
