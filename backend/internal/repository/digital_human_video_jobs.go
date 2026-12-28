package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

const digitalHumanVideoTable = "digital_human_video_jobs"

func (r *usageBillingRepository) DigitalHumanVideoJobs() service.DigitalHumanVideoJobRepository {
	return digitalHumanVideoLedger{r}
}

type digitalHumanVideoLedger struct {
	*usageBillingRepository
}

// Keep telemetry out of settlement and recovery transactions. Derive the stage
// from the current row so a late review write cannot regress a settled job.
func (r digitalHumanVideoLedger) alignDispatchStage(ids []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, err := r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs SET dispatch_stage=state
		WHERE id=ANY($1::uuid[]) AND state IN ('completed','review','failed') AND dispatch_stage<>state`, pq.Array(ids))
	if err != nil {
		slog.Warn("digital human terminal telemetry write failed")
	}
}

// No updated_at: the recovery lease and the monthly ledger must be unaffected.
func (r digitalHumanVideoLedger) UpdateDigitalHumanDispatchTrace(ctx context.Context, id string, idx int, p service.DigitalHumanDispatchPatch) error {
	trace, err := json.Marshal(p.Trace)
	if err != nil {
		return err
	}
	if p.Trace == nil {
		trace = []byte("[]")
	}
	a := p.Current
	_, err = r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs SET active_provider=$2,
 dispatch_stage=CASE WHEN state IN ('completed','review','failed') THEN state ELSE $3 END,
 provider_started_at=$4,gpu_name=$5,worker_name=$6,cold_start=$7,fallback_trace=$8::jsonb WHERE id=$1`,
		id, a.Provider, p.Stage, a.StartedAt, a.GPUName, a.WorkerName, a.ColdStart, string(trace))
	if err == nil && idx >= 0 {
		_, err = r.db.ExecContext(ctx, `UPDATE digital_human_video_segments SET active_provider=$3,gpu_name=$4 WHERE parent_job_id=$1 AND seg_index=$2`, id, idx, p.Segment.Provider, p.Segment.GPUName)
	}
	return err
}

const dhJobColumns = `id,public_id,COALESCE(native_id,''),user_id,COALESCE(billing_user_id,user_id),team_id,
	api_key_id,group_id,account_id,model,tier,seconds,resolution,size,crop_mode,input_kind,
	hold_amount,reference_amount,rate_multiplier,currency,account_rate,account_quota_cost,
	account_quota_daily,account_quota_weekly,account_request_count,state,provider,billed_sec,
	estimated_cost_usd,failure_code,failure_message,review_reason,media_object_key,
	entry_group_id,COALESCE(studio_request_id::text,''),created_at,updated_at,is_segmented,stitched_stage_key,master_duration_ms,next_poll_at,COALESCE(staged_output_key,''),failure_category,failure_stage,upstream_error_code`

func scanDigitalHumanJob(row *sql.Row) (*service.DigitalHumanVideoJob, error) {
	var j service.DigitalHumanVideoJob
	var tier string
	err := row.Scan(
		&j.ID, &j.PublicID, &j.NativeID, &j.UserID, &j.BillingUserID, &j.TeamID,
		&j.APIKeyID, &j.GroupID, &j.AccountID, &j.Model, &tier, &j.Seconds, &j.Resolution, &j.Size, &j.CropMode, &j.InputKind,
		&j.HoldAmount, &j.ReferenceAmount, &j.Multiplier, &j.Currency, &j.AccountRate, &j.AccountQuotaCost,
		&j.AccountQuotaDaily, &j.AccountQuotaWeekly, &j.AccountRequestCount, &j.State, &j.Provider, &j.BilledSec,
		&j.EstimatedCostUSD, &j.FailureCode, &j.FailureMessage, &j.ReviewReason, &j.MediaObjectKey,
		&j.EntryGroupID, &j.StudioRequestID, &j.CreatedAt, &j.UpdatedAt, &j.IsSegmented, &j.StitchedStageKey, &j.MasterDurationMS, &j.NextPollAt, &j.StagedOutputKey, &j.FailureCategory, &j.FailureStage, &j.UpstreamErrorCode,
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
	aliases := service.DigitalHumanModelAliases(job.Model)
	if len(aliases) == 0 {
		return service.ErrGoodPutVideoGroup
	}
	job.Model = aliases[0]
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if decision, ok := service.BundleDecisionFromContext(ctx); ok {
		// Keep the route's original spelling for the SQL authorization check.
		if job.GroupID != decision.LeafGroupID || job.Model != service.CanonicalDigitalHumanModel(decision.Model) || job.APIKeyID <= 0 {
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
		AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(models_list_config->'models') AS m(id)
		            WHERE lower(btrim(m.id)) = ANY($2::text[])) FOR SHARE`, job.GroupID, pq.Array(aliases)).Scan(&exclusive)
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
	// Claim the business row before the wallet. The quota and concurrency
	// queries below include this transaction's new job exactly once.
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
		state,entry_group_id,studio_request_id,next_poll_at,owner_instance,heartbeat_at
	) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,
		$9,$10,$11,$12,$13,$14,$15,
		$16,$17,$18,$19,
		'pending',$20,$21,$22,$23,NOW()
	)`,
		job.ID, job.PublicID, job.UserID, billingUIDArg, teamIDArg, job.APIKeyID, job.GroupID, job.AccountID,
		job.Model, string(job.Tier), job.Seconds, job.Resolution, job.Size, job.CropMode, job.InputKind,
		job.HoldAmount, job.ReferenceAmount, job.Multiplier, job.Currency,
		job.EntryGroupID, studioIDArg, job.NextPollAt, service.DigitalHumanOwnerInstance,
	)
	if err != nil {
		return err
	}

	if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
		holdRef := fmt.Sprintf("video:%s:%s", digitalHumanVideoTable, job.ID)
		if _, _, err := cliTeamReserveHoldTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount, job.Model); err != nil {
			return err
		}
	} else if _, _, err := holdPersonalWalletWithComponentsTx(ctx, tx, billingUID, digitalHumanWalletHold(job.ID), usageBillingAmount(job.HoldAmount), decimal.Zero); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrGoodPutVideoFunds
		}
		return err
	}
	if job.APIKeyID == service.VideoStudioWalletSlot {
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM groups g JOIN users u ON u.id=$1
			WHERE g.id=$2 AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard'
			AND g.platform='openai' AND g.allow_image_generation
			AND COALESCE((g.models_list_config->>'enabled')::boolean,false)
			AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(g.models_list_config->'models') AS m(id)
			            WHERE lower(btrim(m.id)) = ANY($3::text[]))
			AND ((NOT g.is_exclusive OR $4) AND NOT u.restrict_public_groups
				OR EXISTS(SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id)))`,
			job.UserID, job.GroupID, pq.Array(aliases), job.StudioGroupShared).Scan(&allowed)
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
		if inFlight > service.DigitalHumanUserMaxConcurrency {
			return service.ErrGoodPutVideoLimit
		}
	} else {
		var allowance bool
		err := tx.QueryRowContext(ctx, `SELECT (quota = 0 OR quota_used + budget.amount <= quota)
			AND (rate_limit_5h = 0 OR (CASE WHEN window_5h_start + INTERVAL '5 hours' > NOW() THEN usage_5h ELSE 0 END) + budget.amount <= rate_limit_5h)
			AND (rate_limit_1d = 0 OR (CASE WHEN window_1d_start + INTERVAL '24 hours' > NOW() THEN usage_1d ELSE 0 END) + budget.amount <= rate_limit_1d)
			AND (rate_limit_7d = 0 OR (CASE WHEN window_7d_start + INTERVAL '7 days' > NOW() THEN usage_7d ELSE 0 END) + budget.amount <= rate_limit_7d)
			FROM api_keys CROSS JOIN (SELECT COALESCE(SUM(hold_amount),0) AS amount FROM (
				SELECT hold_amount FROM goodput_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM workbuddy_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM cc_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM hiapi_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')
				UNION ALL SELECT hold_amount FROM digital_human_video_jobs WHERE api_key_id=$1 AND state IN ('submitting','pending','review')) frozen) budget
			WHERE id=$1 AND user_id=$2 AND group_id=$3 AND deleted_at IS NULL AND status='active'
			AND (expires_at IS NULL OR expires_at > NOW()) FOR UPDATE OF api_keys`,
			job.APIKeyID, job.UserID, videoReservationBindingGroup(job.DurableVideoJob)).Scan(&allowance)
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
		if inFlight > service.DigitalHumanUserMaxConcurrency {
			return service.ErrGoodPutVideoLimit
		}
	}

	// A direct /v1/videos request has no Studio claim. Create its private
	// archive owner in the hold transaction, before any paid dispatch.
	if job.StudioRequestID == "" {
		if err := requireDHWrite(tx.ExecContext(ctx, `INSERT INTO video_studio_jobs
			(user_id,id,api_key_id,group_id,model,seconds,size,fingerprint,lane,receipt,state,team_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$8,'running',$10)`,
			job.UserID, job.ID, job.APIKeyID, job.GroupID, job.Model, job.Seconds, job.Size, job.PublicID, service.VideoLaneDigitalHuman, teamIDArg)); err != nil {
			return err
		}
	} else {
		var linked string
		if err := tx.QueryRowContext(ctx, `UPDATE video_studio_jobs
			SET receipt=$4, state=CASE WHEN state IN ('submitting','uncertain') THEN 'running' ELSE state END,
			    team_id=COALESCE($5, team_id)
			WHERE user_id=$1 AND id=$2 AND group_id=$3 AND api_key_id=$8 AND model=$6 AND seconds=$7
			  AND (receipt IS NULL OR receipt=$4)
			RETURNING id::text`,
			job.UserID, job.StudioRequestID, job.GroupID, job.PublicID, teamIDArg, job.Model, job.Seconds, job.APIKeyID).Scan(&linked); err != nil {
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
			&j.EntryGroupID, &j.StudioRequestID, &j.CreatedAt, &j.UpdatedAt, &j.IsSegmented, &j.StitchedStageKey, &j.MasterDurationMS, &j.NextPollAt, &j.StagedOutputKey, &j.FailureCategory, &j.FailureStage, &j.UpstreamErrorCode,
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

// The pre-submit fence and lease claim serialize on the same parent row. A crash
// after the fence with no receipt is ambiguous; absence of an ID alone is not proof.
func (r digitalHumanVideoLedger) HeartbeatDigitalHumanJob(ctx context.Context, id string) error {
	return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs SET heartbeat_at=NOW() WHERE id=$1 AND owner_instance=$2 AND state IN ('pending','submitting')`, id, service.DigitalHumanOwnerInstance))
}
func (r digitalHumanVideoLedger) FenceDigitalHumanAttempt(ctx context.Context, id string, index int, provider, key string) error {
	if index < 0 {
		return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs
 SET review_reason='attempt_started',heartbeat_at=NOW(),provider=$3,staged_output_key=$4
 WHERE id=$1 AND owner_instance=$2 AND state='pending' AND NOT is_segmented AND native_id IS NULL`, id, service.DigitalHumanOwnerInstance, provider, key))
	}
	// A worker can disappear after POST but before persisting a receipt. Include
	// that segment in the monthly reserve even while its state is still planned.
	return requireDHWrite(r.db.ExecContext(ctx, `WITH active AS (
 UPDATE digital_human_video_jobs SET review_reason='attempt_started',heartbeat_at=NOW()
 WHERE id=$1 AND owner_instance=$2 AND state='pending' AND is_segmented RETURNING id)
 UPDATE digital_human_video_segments SET provider=$3,staged_output_key=$4,updated_at=NOW()
 WHERE parent_job_id IN (SELECT id FROM active) AND seg_index=$5 AND state='planned' AND native_id=''`, id, service.DigitalHumanOwnerInstance, provider, key, index))
}
func (r digitalHumanVideoLedger) ClaimDueReviewDigitalHumanJobs(ctx context.Context, limit int) ([]*service.DigitalHumanVideoJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx, `WITH due AS (
 SELECT id FROM digital_human_video_jobs WHERE (state='review' AND next_poll_at<=NOW())
 OR (state IN ('pending','submitting') AND ((heartbeat_at IS NOT NULL AND heartbeat_at < NOW()-INTERVAL '5 minutes')
 OR (heartbeat_at IS NULL AND next_poll_at<=NOW() AND updated_at < NOW()-INTERVAL '2 hours')))
 ORDER BY next_poll_at, updated_at, id LIMIT $1 FOR UPDATE SKIP LOCKED)
 UPDATE digital_human_video_jobs SET next_poll_at=NOW()+INTERVAL '15 minutes',
 review_reason=CASE WHEN state='review' THEN review_reason
 WHEN heartbeat_at IS NOT NULL AND review_reason='' AND COALESCE(native_id,'')='' THEN 'expired_before_submit'
 ELSE 'execution_expired' END,state='review'
 WHERE id IN (SELECT id FROM due) RETURNING `+dhJobColumns, limit)
	if err != nil {
		return nil, err
	}
	jobs, err := scanDigitalHumanJobRows(rows)
	if len(jobs) > 0 {
		ids := make([]string, len(jobs))
		for i, j := range jobs {
			ids[i] = j.ID
		}
		go r.alignDispatchStage(ids)
	}
	return jobs, err
}

// Running jobs are fenced by their process owner. A recovery claim changes
// state to review and uses the exact next_poll_at as its expiring lease.
func (r digitalHumanVideoLedger) PersistDigitalHumanArchiveAttempt(ctx context.Context, id string, lease time.Time, previous, candidate string) (string, error) {
	var key string
	err := r.db.QueryRowContext(ctx, `UPDATE digital_human_video_jobs
 SET archive_attempt_key=CASE WHEN $4<>'' THEN $3 ELSE COALESCE(NULLIF(archive_attempt_key,''),$3) END
 WHERE id=$1 AND ((state='pending' AND owner_instance=$2)
    OR (state='review' AND next_poll_at=$5 AND next_poll_at>clock_timestamp()))
   AND ($4='' OR archive_attempt_key=$4)
 RETURNING archive_attempt_key`, id, service.DigitalHumanOwnerInstance, candidate, previous, lease).Scan(&key)
	return key, err
}

func (r digitalHumanVideoLedger) RescheduleDigitalHumanReview(ctx context.Context, id string, lease time.Time, delay time.Duration) error {
	_, err := r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs SET next_poll_at=NOW()+$3*INTERVAL '1 second' WHERE id=$1 AND state='review' AND next_poll_at=$2`, id, lease, delay.Seconds())
	return err
}

func (r digitalHumanVideoLedger) CompleteDigitalHumanJob(ctx context.Context, id, provider, externalJobID, mediaObjectKey string, billedSec, estimatedCostUSD float64) (bool, error) {
	if mediaObjectKey == "" {
		return false, errors.New("missing digital human archive")
	}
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

	info := service.DigitalHumanFailureInfo(ctx, failureCode)
	if state == "failed" && info.CostUSD > 0 {
		estimatedCostUSD = info.CostUSD
	}
	job, err := scanDigitalHumanJob(tx.QueryRowContext(ctx, `UPDATE digital_human_video_jobs
		SET state=$2,
		    provider=COALESCE(NULLIF($3,''), provider),
		    native_id=COALESCE(NULLIF($4,''), native_id),
		    media_object_key=COALESCE(NULLIF($5,''), media_object_key),
		    review_reason=$6, next_poll_at=CASE WHEN state='review' AND $2='review' THEN next_poll_at ELSE NOW() END,
		    failure_code=$7,
		    failure_message=$8, failure_category=$11,failure_stage=$12,upstream_error_code=$13,
		    billed_sec=CASE WHEN is_segmented THEN COALESCE((SELECT SUM(seg.billed_sec) FROM digital_human_video_segments seg WHERE seg.parent_job_id=$1),billed_sec) WHEN $9::double precision > 0 THEN $9 ELSE billed_sec END,
		    estimated_cost_usd=CASE WHEN is_segmented THEN COALESCE((SELECT SUM(seg.estimated_cost_usd) FROM digital_human_video_segments seg WHERE seg.parent_job_id=$1),estimated_cost_usd) WHEN $10::double precision > 0 THEN $10 ELSE estimated_cost_usd END,
		    updated_at=NOW()
		WHERE id=$1 AND state IN ('submitting','pending','review')
		  AND ($2 <> 'completed' OR (NOT is_segmented AND (seconds<=60 OR model IN ('nova','aria','dh-nova','dh-aria'))) OR (is_segmented AND stitched_stage_key<>'' AND master_duration_ms>0))
		  AND ($2 <> 'failed' OR NOT is_segmented OR NOT EXISTS (
		    SELECT 1 FROM digital_human_video_segments WHERE parent_job_id=$1 AND
		    (state NOT IN ('planned','failed') OR (state='planned' AND (provider<>'' OR native_id<>'' OR billed_sec>0 OR estimated_cost_usd>0)))))
		RETURNING `+dhJobColumns,
		id, state, provider, externalJobID, mediaObjectKey, reviewReason, failureCode, failureMessage, billedSec, estimatedCostUSD, info.Category, info.Stage, info.UpstreamCode))
	if err != nil || job == nil {
		return false, err
	}

	studioID := job.StudioRequestID
	if studioID == "" {
		studioID = job.ID
	}
	if state == "review" {
		if err := requireDHWrite(tx.ExecContext(ctx, `UPDATE video_studio_jobs
				SET state='uncertain', billing_review=true, receipt=COALESCE(receipt, $3)
				WHERE user_id=$1 AND id=$2 AND api_key_id=$4 AND group_id=$5 AND model=$6 AND receipt=$3
				AND state IN ('submitting','queued','running','uncertain')`,
			job.UserID, studioID, job.PublicID, job.APIKeyID, job.GroupID, job.Model)); err != nil {
			return false, err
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
				meta := &cliTeamAttributionMeta{GroupID: &job.GroupID, Model: job.Model, BillingMode: "video", TotalCost: decimal.NewFromFloat(job.ReferenceAmount)}
				if _, _, err := cliTeamCaptureHoldWithMetaTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount, debit, "cli_video", job.ID, meta); err != nil {
					return false, err
				}
			}
		} else if _, _, err := settlePersonalWalletWithComponentsTx(ctx, tx, billingUID, digitalHumanWalletHold(job.ID),
			usageBillingAmount(job.HoldAmount), usageBillingAmount(debit), decimal.Zero); err != nil {
			return false, err
		}

		if err := requireDHWrite(tx.ExecContext(ctx, `UPDATE video_studio_jobs
				SET state=$3, billing_review=false, receipt=COALESCE(receipt, NULLIF($8,'')),
				    charged_amount=CASE WHEN $3='completed' THEN $4::numeric ELSE NULL END,
				    charged_currency=CASE WHEN $3='completed' THEN $5::text ELSE NULL END
				WHERE user_id=$1 AND id=$2 AND group_id=$6 AND api_key_id=$9 AND model=$7 AND receipt=$8
				AND state IN ('submitting','queued','running','uncertain')
				AND (($3='failed' AND media_object_key IS NULL) OR
				     ($3='completed' AND media_object_key=$10 AND media_deleted_at IS NULL AND media_expires_at>NOW()))`,
			job.UserID, studioID, state, debit, job.Currency, job.GroupID, job.Model, job.PublicID, job.APIKeyID, mediaObjectKey)); err != nil {
			return false, err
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
	go r.alignDispatchStage([]string{id})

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
			detail := ""
			if state != "completed" {
				raw, _ := json.Marshal(map[string]string{"provider": job.Provider, "stage": info.Stage, "upstream_code": info.UpstreamCode, "category": info.Category})
				detail = string(raw)
			}
			rec.RecordTerminal(service.MediaActivityTerminalUpdate{
				ErrorDetail:   detail,
				ResourceID:    resID,
				Operation:     service.MediaActivityOpDigitalHuman,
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

func requireDHWrite(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("digital human job no longer writable")
	}
	return nil
}

func (r digitalHumanVideoLedger) PlanDigitalHumanSegments(ctx context.Context, id string, masterMS int, segments []service.DigitalHumanSegment) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = requireDHWrite(tx.ExecContext(ctx, `UPDATE digital_human_video_jobs SET is_segmented=true,master_duration_ms=$2,updated_at=NOW() WHERE id=$1 AND state='pending' AND NOT is_segmented`, id, masterMS)); err != nil {
		return err
	}
	for _, seg := range segments {
		if _, err = tx.ExecContext(ctx, `INSERT INTO digital_human_video_segments(parent_job_id,seg_index,start_ms,end_ms) VALUES($1,$2,$3,$4)`, id, seg.Index, seg.StartMS, seg.EndMS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r digitalHumanVideoLedger) RecordDigitalHumanSubmission(ctx context.Context, id string, index int, provider, nativeID, stagedOutputKey string) error {
	if index < 0 {
		return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs SET provider=$2,native_id=$3,staged_output_key=COALESCE(NULLIF($4,''),staged_output_key),updated_at=NOW() WHERE id=$1 AND state='pending' AND NOT is_segmented AND (native_id IS NULL OR native_id=$3)`, id, provider, nativeID, stagedOutputKey))
	}
	return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_video_segments SET provider=$3,native_id=$4,staged_output_key=COALESCE(NULLIF($5,''),staged_output_key),state='submitted',updated_at=NOW() WHERE parent_job_id=$1 AND seg_index=$2 AND state='planned'`, id, index, provider, nativeID, stagedOutputKey))
}

func (r digitalHumanVideoLedger) SaveDigitalHumanSegment(ctx context.Context, id string, seg service.DigitalHumanSegment) error {
	return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_video_segments SET state=$3,provider=COALESCE(NULLIF($4,''),provider),native_id=COALESCE(NULLIF($5,''),native_id),
 staged_output_key=COALESCE(NULLIF($6,''),staged_output_key),billed_sec=GREATEST(billed_sec,$7),estimated_cost_usd=GREATEST(estimated_cost_usd,$8),failure_code=$9,updated_at=NOW()
 WHERE parent_job_id=$1 AND seg_index=$2 AND (native_id='' OR $5='' OR native_id=$5) AND state NOT IN ('staged','failed')`, id, seg.Index, seg.State, seg.Provider, seg.NativeID, seg.StagedOutputKey, seg.BilledSec, seg.EstimatedCostUSD, seg.FailureCode))
}

func (r digitalHumanVideoLedger) ListDigitalHumanSegments(ctx context.Context, id string) ([]service.DigitalHumanSegment, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT seg_index,start_ms,end_ms,state,provider,native_id,staged_output_key,billed_sec,estimated_cost_usd,failure_code FROM digital_human_video_segments WHERE parent_job_id=$1 ORDER BY seg_index`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var segments []service.DigitalHumanSegment
	for rows.Next() {
		var seg service.DigitalHumanSegment
		if err = rows.Scan(&seg.Index, &seg.StartMS, &seg.EndMS, &seg.State, &seg.Provider, &seg.NativeID, &seg.StagedOutputKey, &seg.BilledSec, &seg.EstimatedCostUSD, &seg.FailureCode); err != nil {
			return nil, err
		}
		segments = append(segments, seg)
	}
	return segments, rows.Err()
}

func (r digitalHumanVideoLedger) RecordDigitalHumanStitch(ctx context.Context, id, key string) error {
	return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_video_jobs SET stitched_stage_key=$2,updated_at=NOW() WHERE id=$1 AND is_segmented AND state IN ('pending','review') AND (stitched_stage_key='' OR stitched_stage_key=$2) AND NOT EXISTS (SELECT 1 FROM digital_human_video_segments WHERE parent_job_id=$1 AND state<>'staged')`, id, key))
}

func (r digitalHumanVideoLedger) SumDigitalHumanMonthlyCostUSD(ctx context.Context, provider string, monthStartUTC time.Time) (float64, error) {
	snap, err := r.QueryDigitalHumanMonthlyLedger(ctx, provider, monthStartUTC)
	if err != nil {
		return 0, err
	}
	return snap.SettledUSD, nil
}

func (r digitalHumanVideoLedger) QueryDigitalHumanMonthlyLedger(ctx context.Context, provider string, monthStartUTC time.Time) (service.DigitalHumanMonthlyLedgerSnapshot, error) {
	var snap service.DigitalHumanMonthlyLedgerSnapshot
	err := r.db.QueryRowContext(ctx, `SELECT jobs.cost + segments.cost, jobs.a1 + segments.a1, jobs.b1 + segments.b1
	FROM (
		SELECT COALESCE(SUM(estimated_cost_usd) FILTER (WHERE estimated_cost_usd > 0), 0) AS cost,
			COUNT(*) FILTER (WHERE state IN ('pending','submitting','review') AND estimated_cost_usd <= 0 AND tier='a1_latentsync') AS a1,
			COUNT(*) FILTER (WHERE state IN ('pending','submitting','review') AND estimated_cost_usd <= 0 AND tier <> 'a1_latentsync') AS b1
		FROM digital_human_video_jobs WHERE NOT is_segmented AND provider=$1 AND created_at >= $2
	) jobs CROSS JOIN (
		SELECT COALESCE(SUM(s.estimated_cost_usd) FILTER (WHERE s.estimated_cost_usd > 0), 0) AS cost,
			COUNT(*) FILTER (WHERE s.state IN ('planned','submitted','review','generated') AND s.estimated_cost_usd <= 0 AND j.tier='a1_latentsync') AS a1,
			COUNT(*) FILTER (WHERE s.state IN ('planned','submitted','review','generated') AND s.estimated_cost_usd <= 0 AND j.tier <> 'a1_latentsync') AS b1
		FROM digital_human_video_segments s JOIN digital_human_video_jobs j ON j.id = s.parent_job_id
		WHERE s.provider=$1 AND j.created_at >= $2
	) segments`,
		provider, monthStartUTC.UTC(),
	).Scan(&snap.SettledUSD, &snap.InFlightA1, &snap.InFlightB1)
	if err != nil {
		return service.DigitalHumanMonthlyLedgerSnapshot{}, err
	}
	return snap, nil
}
