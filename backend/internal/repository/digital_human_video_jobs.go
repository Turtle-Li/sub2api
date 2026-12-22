package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const digitalHumanVideoTable = "digital_human_video_jobs"

func (r *usageBillingRepository) DigitalHumanVideoJobs() service.DigitalHumanVideoJobRepository {
	return digitalHumanVideoLedger{r}
}

type digitalHumanVideoLedger struct {
	*usageBillingRepository
}

const dhJobColumns = `id,public_id,COALESCE(native_id,''),user_id,COALESCE(billing_user_id,user_id),team_id,
	api_key_id,group_id,account_id,model,tier,seconds,resolution,size,crop_mode,input_kind,
	hold_amount,reference_amount,rate_multiplier,currency,account_rate,account_quota_cost,
	account_quota_daily,account_quota_weekly,account_request_count,state,provider,billed_sec,
	estimated_cost_usd,failure_code,failure_message,review_reason,media_object_key,
	entry_group_id,COALESCE(studio_request_id::text,''),created_at,updated_at`

func scanDigitalHumanJob(row *sql.Row) (*service.DigitalHumanVideoJob, error) {
	var j service.DigitalHumanVideoJob
	var tier string
	err := row.Scan(
		&j.ID, &j.PublicID, &j.NativeID, &j.UserID, &j.BillingUserID, &j.TeamID,
		&j.APIKeyID, &j.GroupID, &j.AccountID, &j.Model, &tier, &j.Seconds, &j.Resolution, &j.Size, &j.CropMode, &j.InputKind,
		&j.HoldAmount, &j.ReferenceAmount, &j.Multiplier, &j.Currency, &j.AccountRate, &j.AccountQuotaCost,
		&j.AccountQuotaDaily, &j.AccountQuotaWeekly, &j.AccountRequestCount, &j.State, &j.Provider, &j.BilledSec,
		&j.EstimatedCostUSD, &j.FailureCode, &j.FailureMessage, &j.ReviewReason, &j.MediaObjectKey,
		&j.EntryGroupID, &j.StudioRequestID, &j.CreatedAt, &j.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.Tier = service.DigitalHumanTier(tier)
	j.Lane = service.VideoLaneDigitalHuman
	return &j, nil
}

func (r digitalHumanVideoLedger) ReserveDigitalHumanJob(ctx context.Context, job service.DigitalHumanVideoJob, publicEnabled bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if decision, ok := service.BundleDecisionFromContext(ctx); ok {
		if job.GroupID != decision.LeafGroupID || job.Model != decision.Model || job.APIKeyID <= 0 {
			return service.ErrBundleNoRoute
		}
		if err := lockBundleFunding(ctx, tx, job.APIKeyID, decision, false); err != nil {
			return err
		}
		job.EntryGroupID = &decision.EntryGroupID
	}

	var exclusive bool
	err = tx.QueryRowContext(ctx, `SELECT is_exclusive FROM groups WHERE id=$1 AND deleted_at IS NULL AND status='active'
		AND platform='openai' AND subscription_type='standard' AND allow_image_generation
		AND models_list_config @> '{"enabled":true}'::jsonb
		AND models_list_config->'models' ? $2::text FOR SHARE`, job.GroupID, job.Model).Scan(&exclusive)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrGoodPutVideoGroup
	}
	if err != nil {
		return err
	}
	if !exclusive && !publicEnabled {
		return service.ErrGoodPutVideoGroup
	}

	if err := rejectTeamPrincipalTx(ctx, tx, job.UserID); err != nil {
		return err
	}

	billingUID := job.EffectiveBillingUserID()
	if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
		holdRef := fmt.Sprintf("video:%s:%s", digitalHumanVideoTable, job.ID)
		if _, _, err := cliTeamReserveHoldTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount, job.Model); err != nil {
			return err
		}
	} else {
		result, err := tx.ExecContext(ctx, `UPDATE users SET balance=balance-$2, frozen_balance=frozen_balance+$2, updated_at=NOW()
			WHERE id=$1 AND status='active' AND deleted_at IS NULL AND balance >= $2`, billingUID, job.HoldAmount)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil {
			return err
		} else if rows != 1 {
			return service.ErrGoodPutVideoFunds
		}
	}

	if job.APIKeyID == service.VideoStudioWalletSlot {
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM groups g JOIN users u ON u.id=$1
			WHERE g.id=$2 AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard'
			AND g.platform='openai' AND g.allow_image_generation
			AND COALESCE((g.models_list_config->>'enabled')::boolean,false)
			AND (g.models_list_config->'models') ? $3
			AND ((NOT g.is_exclusive OR $4) AND NOT u.restrict_public_groups
				OR EXISTS(SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id)))`,
			job.UserID, job.GroupID, job.Model, job.StudioGroupShared).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return service.ErrGoodPutVideoGroup
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprintf("dh-video:%d:%d", job.UserID, job.GroupID)); err != nil {
			return err
		}
		var inFlight int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM digital_human_video_jobs
			WHERE user_id=$1 AND group_id=$2 AND api_key_id=0
			AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes'))`,
			job.UserID, job.GroupID).Scan(&inFlight); err != nil {
			return err
		}
		if inFlight >= service.DigitalHumanUserMaxConcurrency {
			return service.ErrGoodPutVideoLimit
		}
	} else {
		var allowance bool
		err := tx.QueryRowContext(ctx, `SELECT (quota = 0 OR quota_used + budget.amount <= quota)
			AND (rate_limit_5h = 0 OR (CASE WHEN window_5h_start + INTERVAL '5 hours' > NOW() THEN usage_5h ELSE 0 END) + budget.amount <= rate_limit_5h)
			AND (rate_limit_1d = 0 OR (CASE WHEN window_1d_start + INTERVAL '24 hours' > NOW() THEN usage_1d ELSE 0 END) + budget.amount <= rate_limit_1d)
			AND (rate_limit_7d = 0 OR (CASE WHEN window_7d_start + INTERVAL '7 days' > NOW() THEN usage_7d ELSE 0 END) + budget.amount <= rate_limit_7d)
			FROM api_keys CROSS JOIN (SELECT $4::numeric + COALESCE(SUM(hold_amount),0) AS amount FROM (
				SELECT hold_amount FROM goodput_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM workbuddy_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM cc_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM hiapi_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM digital_human_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')) frozen) budget
			WHERE id=$1 AND user_id=$2 AND group_id=$3 AND deleted_at IS NULL AND status='active'
			AND (expires_at IS NULL OR expires_at > NOW()) FOR UPDATE OF api_keys`,
			job.APIKeyID, job.UserID, videoReservationBindingGroup(job.DurableVideoJob), job.HoldAmount).Scan(&allowance)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !allowance) {
			return service.ErrGoodPutVideoFunds
		}
		if err != nil {
			return err
		}
		var inFlight int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM digital_human_video_jobs
			WHERE api_key_id=$1 AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes'))`,
			job.APIKeyID).Scan(&inFlight); err != nil {
			return err
		}
		if inFlight >= service.DigitalHumanUserMaxConcurrency {
			return service.ErrGoodPutVideoLimit
		}
	}

	var billingUIDArg any
	var teamIDArg any
	if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
		billingUIDArg = billingUID
		teamIDArg = *job.TeamID
	}
	var studioIDArg any
	if job.StudioRequestID != "" {
		studioIDArg = job.StudioRequestID
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO digital_human_video_jobs (
		id,public_id,user_id,billing_user_id,team_id,api_key_id,group_id,account_id,
		model,tier,seconds,resolution,size,crop_mode,input_kind,
		hold_amount,reference_amount,rate_multiplier,currency,
		state,entry_group_id,studio_request_id
	) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,
		$9,$10,$11,$12,$13,$14,$15,
		$16,$17,$18,$19,
		'pending',$20,$21
	)`,
		job.ID, job.PublicID, job.UserID, billingUIDArg, teamIDArg, job.APIKeyID, job.GroupID, job.AccountID,
		job.Model, string(job.Tier), job.Seconds, job.Resolution, job.Size, job.CropMode, job.InputKind,
		job.HoldAmount, job.ReferenceAmount, job.Multiplier, job.Currency,
		job.EntryGroupID, studioIDArg,
	)
	if err != nil {
		return err
	}

	if job.APIKeyID == service.VideoStudioWalletSlot && job.StudioRequestID != "" {
		var linked string
		if err := tx.QueryRowContext(ctx, `UPDATE video_studio_jobs
			SET receipt=$4, state=CASE WHEN state IN ('submitting','uncertain') THEN 'running' ELSE state END,
			    team_id=COALESCE($5, team_id)
			WHERE user_id=$1 AND id=$2 AND group_id=$3 AND api_key_id=0 AND model=$6 AND seconds=$7
			  AND (receipt IS NULL OR receipt=$4)
			RETURNING id::text`,
			job.UserID, job.StudioRequestID, job.GroupID, job.PublicID, teamIDArg, job.Model, job.Seconds).Scan(&linked); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r digitalHumanVideoLedger) FindDigitalHumanJob(ctx context.Context, publicID string, userID, keyID, groupID int64) (*service.DigitalHumanVideoJob, error) {
	return scanDigitalHumanJob(r.db.QueryRowContext(ctx, `SELECT `+dhJobColumns+` FROM digital_human_video_jobs
		WHERE public_id=$1 AND user_id=$2 AND api_key_id=$3 AND group_id=$4
		  AND entry_group_id IS NOT DISTINCT FROM $5::bigint`,
		publicID, userID, keyID, groupID, service.BundleEntryGroupID(ctx)))
}

func scanDigitalHumanJobRows(rows *sql.Rows) ([]*service.DigitalHumanVideoJob, error) {
	defer func() { _ = rows.Close() }()
	var out []*service.DigitalHumanVideoJob
	for rows.Next() {
		var j service.DigitalHumanVideoJob
		var tier string
		if err := rows.Scan(
			&j.ID, &j.PublicID, &j.NativeID, &j.UserID, &j.BillingUserID, &j.TeamID,
			&j.APIKeyID, &j.GroupID, &j.AccountID, &j.Model, &tier, &j.Seconds, &j.Resolution, &j.Size, &j.CropMode, &j.InputKind,
			&j.HoldAmount, &j.ReferenceAmount, &j.Multiplier, &j.Currency, &j.AccountRate, &j.AccountQuotaCost,
			&j.AccountQuotaDaily, &j.AccountQuotaWeekly, &j.AccountRequestCount, &j.State, &j.Provider, &j.BilledSec,
			&j.EstimatedCostUSD, &j.FailureCode, &j.FailureMessage, &j.ReviewReason, &j.MediaObjectKey,
			&j.EntryGroupID, &j.StudioRequestID, &j.CreatedAt, &j.UpdatedAt,
		); err != nil {
			return nil, err
		}
		j.Tier = service.DigitalHumanTier(tier)
		j.Lane = service.VideoLaneDigitalHuman
		out = append(out, &j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r digitalHumanVideoLedger) ListReviewDigitalHumanJobs(ctx context.Context, limit int) ([]*service.DigitalHumanVideoJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+dhJobColumns+` FROM digital_human_video_jobs
		WHERE state='review' ORDER BY updated_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return scanDigitalHumanJobRows(rows)
}

func (r digitalHumanVideoLedger) ListStalePendingDigitalHumanJobs(ctx context.Context, olderThan time.Time, limit int) ([]*service.DigitalHumanVideoJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+dhJobColumns+` FROM digital_human_video_jobs
		WHERE state IN ('submitting','pending') AND updated_at < $1 ORDER BY updated_at ASC LIMIT $2`, olderThan, limit)
	if err != nil {
		return nil, err
	}
	return scanDigitalHumanJobRows(rows)
}

func (r digitalHumanVideoLedger) CompleteDigitalHumanJob(ctx context.Context, id, provider, externalJobID, mediaObjectKey string, billedSec, estimatedCostUSD float64) (bool, error) {
	return r.transitionDigitalHumanJob(ctx, id, "completed", provider, externalJobID, mediaObjectKey, "", "", "", billedSec, estimatedCostUSD)
}

func (r digitalHumanVideoLedger) FailDigitalHumanJob(ctx context.Context, id, provider, externalJobID, code, message string) (bool, error) {
	return r.transitionDigitalHumanJob(ctx, id, "failed", provider, externalJobID, "", "", code, message, 0, 0)
}

func (r digitalHumanVideoLedger) ReviewDigitalHumanJob(ctx context.Context, id, provider, externalJobID, reason, code, message string) (bool, error) {
	return r.transitionDigitalHumanJob(ctx, id, "review", provider, externalJobID, "", reason, code, message, 0, 0)
}

func (r digitalHumanVideoLedger) transitionDigitalHumanJob(
	ctx context.Context,
	id, state, provider, externalJobID, mediaObjectKey, reviewReason, failureCode, failureMessage string,
	billedSec, estimatedCostUSD float64,
) (bool, error) {
	if state != "completed" && state != "failed" && state != "review" {
		return false, errors.New("invalid digital human job state")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	job, err := scanDigitalHumanJob(tx.QueryRowContext(ctx, `UPDATE digital_human_video_jobs
		SET state=$2,
		    provider=COALESCE(NULLIF($3,''), provider),
		    native_id=COALESCE(NULLIF($4,''), native_id),
		    media_object_key=COALESCE(NULLIF($5,''), media_object_key),
		    review_reason=$6,
		    failure_code=$7,
		    failure_message=$8,
		    billed_sec=CASE WHEN $9 > 0 THEN $9 ELSE billed_sec END,
		    estimated_cost_usd=CASE WHEN $10 > 0 THEN $10 ELSE estimated_cost_usd END,
		    updated_at=NOW()
		WHERE id=$1 AND state IN ('submitting','pending','review')
		RETURNING `+dhJobColumns,
		id, state, provider, externalJobID, mediaObjectKey, reviewReason, failureCode, failureMessage, billedSec, estimatedCostUSD))
	if err != nil || job == nil {
		return false, err
	}

	if state == "review" {
		if job.APIKeyID == service.VideoStudioWalletSlot && job.StudioRequestID != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE video_studio_jobs
				SET state='uncertain', billing_review=true, receipt=COALESCE(receipt, $3)
				WHERE user_id=$1 AND id=$2 AND api_key_id=0 AND state IN ('submitting','queued','running','uncertain')`,
				job.UserID, job.StudioRequestID, job.PublicID); err != nil {
				return false, err
			}
		}
	} else {
		debit := job.HoldAmount
		if state == "failed" {
			debit = 0
		}
		billingUID := job.EffectiveBillingUserID()
		if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
			holdRef := fmt.Sprintf("video:%s:%s", digitalHumanVideoTable, job.ID)
			if state == "failed" {
				if _, _, err := cliTeamReleaseHoldTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount); err != nil {
					return false, err
				}
			} else {
				if _, _, err := cliTeamCaptureHoldTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount, debit, "cli_video", job.ID); err != nil {
					return false, err
				}
			}
		} else {
			var ownerID int64
			if err := tx.QueryRowContext(ctx, `UPDATE users SET frozen_balance=frozen_balance-$2, balance=balance+($2-$3), updated_at=NOW()
				WHERE id=$1 AND frozen_balance >= $2 RETURNING id`, billingUID, job.HoldAmount, debit).Scan(&ownerID); err != nil {
				return false, err
			}
		}

		if job.APIKeyID == service.VideoStudioWalletSlot && job.StudioRequestID != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE video_studio_jobs
				SET state=$3, billing_review=false, receipt=COALESCE(receipt, NULLIF($8,'')),
				    charged_amount=CASE WHEN $3='completed' THEN $4::numeric ELSE NULL END,
				    charged_currency=CASE WHEN $3='completed' THEN $5::text ELSE NULL END
				WHERE user_id=$1 AND id=$2 AND group_id=$6 AND api_key_id=0 AND model=$7 AND (receipt IS NULL OR receipt=$8)`,
				job.UserID, job.StudioRequestID, state, debit, job.Currency, job.GroupID, job.Model, job.PublicID); err != nil {
				return false, err
			}
		}

		if state == "completed" && job.APIKeyID > 0 {
			var hasQuota, hasRateLimit bool
			err := tx.QueryRowContext(ctx, `SELECT quota > 0, rate_limit_5h > 0 OR rate_limit_1d > 0 OR rate_limit_7d > 0
				FROM api_keys WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, job.APIKeyID).Scan(&hasQuota, &hasRateLimit)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
			cmd := &service.UsageBillingCommand{UserID: job.UserID, APIKeyID: job.APIKeyID}
			if hasQuota {
				cmd.APIKeyQuotaCost = job.HoldAmount
			}
			if hasRateLimit {
				cmd.APIKeyRateLimitCost = job.HoldAmount
			}
			if hasQuota || hasRateLimit {
				if err := r.applyUsageBillingEffects(ctx, tx, cmd, &service.UsageBillingApplyResult{}); err != nil {
					return false, err
				}
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}

	if rec := service.GlobalMediaActivityRecorder(); rec != nil {
		resID := job.StudioRequestID
		if resID == "" {
			resID = job.PublicID
		}
		if resID != "" {
			st := service.MediaActivityStatusSucceeded
			refund := service.MediaActivityRefundNone
			errCode := ""
			var charged *float64
			switch state {
			case "completed":
				v := job.HoldAmount
				charged = &v
			case "failed":
				st = service.MediaActivityStatusFailed
				refund = service.MediaActivityRefundFull
				errCode = failureCode
				if errCode == "" {
					errCode = "JOB_FAILED"
				}
			case "review":
				st = service.MediaActivityStatusReview
				errCode = "BILLING_REVIEW"
			}
			rec.RecordTerminal(service.MediaActivityTerminalUpdate{
				ResourceID:    resID,
				Operation:     service.MediaActivityOpVideo,
				Source:        service.MediaActivitySourceCLI,
				UserID:        job.UserID,
				CreatedHint:   job.CreatedAt,
				Status:        st,
				ErrorCode:     errCode,
				ChargedAmount: charged,
				Currency:      job.Currency,
				RefundState:   refund,
				FinishedAt:    time.Now().UTC(),
			})
		}
	}

	return true, nil
}
