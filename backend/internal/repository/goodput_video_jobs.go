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
	"github.com/shopspring/decimal"
)

var _ service.GoodPutVideoJobRepository = (*usageBillingRepository)(nil)

var errInvalidBillableVideoDuration = errors.New("invalid billable video duration")

type videoJobTable string

const (
	ccVideoTable         videoJobTable = "cc_video_jobs"
	goodPutVideoTable    videoJobTable = "goodput_video_jobs"
	hiAPIVideoTable      videoJobTable = "hiapi_video_jobs"
	museStudioVideoTable videoJobTable = "muse_studio_video_jobs"
	workBuddyVideoTable  videoJobTable = "workbuddy_video_jobs"
)

type videoJobLedger struct {
	*usageBillingRepository
	table videoJobTable
}

func (r *usageBillingRepository) MuseStudioVideoJobs() service.DurableVideoJobRepository {
	return videoJobLedger{r, museStudioVideoTable}
}

func (r *usageBillingRepository) HiAPIVideoJobs() service.DurableVideoJobRepository {
	return videoJobLedger{r, hiAPIVideoTable}
}

func (r *usageBillingRepository) WorkBuddyVideoJobs() service.WorkBuddyVideoJobRepository {
	return videoJobLedger{r, workBuddyVideoTable}
}

func (r *usageBillingRepository) ReserveVideoJob(ctx context.Context, job service.DurableVideoJob, publicEnabled bool) error {
	if !service.IsGoodPutWanVideoModel(job.Model) {
		job.Resolution = service.VideoBillingResolution720P
	}
	return videoJobLedger{r, goodPutVideoTable}.ReserveVideoJob(ctx, job, publicEnabled)
}

func (r *usageBillingRepository) AttachVideoReceipt(ctx context.Context, id, publicID, nativeID string) error {
	return videoJobLedger{r, goodPutVideoTable}.AttachVideoReceipt(ctx, id, publicID, nativeID)
}

func (r *usageBillingRepository) FindVideoJob(ctx context.Context, publicID string, userID, keyID, groupID int64) (*service.DurableVideoJob, error) {
	return videoJobLedger{r, goodPutVideoTable}.FindVideoJob(ctx, publicID, userID, keyID, groupID)
}

func (r *usageBillingRepository) ClaimVideoJob(ctx context.Context) (*service.DurableVideoJob, error) {
	return videoJobLedger{r, goodPutVideoTable}.ClaimVideoJob(ctx)
}

func (r *usageBillingRepository) FinishVideoJob(ctx context.Context, id, state string) (bool, error) {
	return videoJobLedger{r, goodPutVideoTable}.FinishVideoJob(ctx, id, state)
}

func (r *usageBillingRepository) CompleteGoodPutVideoJob(ctx context.Context, id string, billedSeconds int) (bool, error) {
	applied, err := (videoJobLedger{r, goodPutVideoTable}).finishVideoJob(ctx, id, "completed", billedSeconds)
	if err != nil || applied || (billedSeconds >= 4 && billedSeconds <= 15) {
		return applied, err
	}
	// Wan extends the ledger's range, but an out-of-range legacy H3 meter
	// is still invalid, not a routine no-op such as a duplicated settlement.
	var legacy bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goodput_video_jobs WHERE id=$1 AND model NOT IN ('wan/wan3.0-video','wan/wan3.0-video-prime','wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v'))`, id).Scan(&legacy); err != nil {
		return false, err
	}
	if legacy {
		return false, errInvalidBillableVideoDuration
	}
	return false, nil
}

func (r *usageBillingRepository) ReviewGoodPutVideoJob(ctx context.Context, id, reason string) (bool, error) {
	return videoJobLedger{r, goodPutVideoTable}.reviewMeteredVideoJob(ctx, id, reason)
}

func (r videoJobLedger) reviewMeteredVideoJob(ctx context.Context, id, reason string) (bool, error) {
	if reason != service.GoodPutReviewUsageUnverified && reason != service.GoodPutReviewReceiptExpired {
		return false, errors.New("invalid GoodPut video review reason")
	}
	var applied bool
	err := r.db.QueryRowContext(ctx, `WITH revised AS (UPDATE `+string(r.table)+` SET state='review',review_reason=$2,next_poll_at=NOW()+INTERVAL '5 minutes'
 WHERE id=$1 AND native_id IS NOT NULL AND (state='pending' OR (state='review' AND review_reason='')) RETURNING *),
 studio AS (UPDATE video_studio_jobs j SET state='completed',billing_review=true FROM revised r
 WHERE $2='completed_usage_unverified' AND r.api_key_id=0 AND j.id=r.studio_request_id AND j.user_id=r.user_id AND j.group_id=r.group_id AND j.api_key_id=0 AND j.model=r.model AND j.charged_amount IS NULL) SELECT EXISTS(SELECT 1 FROM revised)`, id, reason).Scan(&applied)
	return applied, err
}

func (r *usageBillingRepository) RecordGoodPutContentOutcome(ctx context.Context, id string, failed bool) error {
	_, err := r.db.ExecContext(ctx, `UPDATE goodput_video_jobs
		SET content_failure_at=CASE WHEN $2 THEN COALESCE(content_failure_at,NOW()) ELSE NULL END
		WHERE id=$1 AND (content_failure_at IS NOT NULL) <> $2`, id, failed)
	return err
}

func (r videoJobLedger) ReserveVideoJob(ctx context.Context, job service.DurableVideoJob, publicEnabled bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Lock the registry pointer before any group or bundle locks, as Apply does.
	if r.table == ccVideoTable {
		if err := verifyCCReservation(ctx, tx, &job); err != nil {
			return err
		}
	}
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
	// For a newly public Wan/Kling channel, verify the exact live catalogue under
	// the same transaction as the hold; a stale service snapshot cannot broaden it.
	if err := tx.QueryRowContext(ctx, `SELECT is_exclusive FROM groups WHERE id=$1 AND deleted_at IS NULL AND status='active'
		AND (is_exclusive OR $2::text NOT IN ('wan/wan3.0-video','wan/wan3.0-video-prime','wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v','kling-video-v3') OR
		 (platform='openai' AND subscription_type='standard' AND allow_image_generation AND models_list_config @> '{"enabled":true}'::jsonb
		  AND models_list_config->'models' ? $2::text
		  AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(models_list_config->'models') AS m(val)
		                  WHERE NOT (lower(btrim(m.val)) IN (`+videoStudioKnownModelsSQL+`)
		                             OR (lower(btrim(m.val)) ~ $3 AND lower(btrim(m.val)) !~ $4))))) FOR SHARE`, job.GroupID, job.Model, service.VideoStudioUnknownVideoPattern, service.VideoStudioNonVideoMarkerPattern).Scan(&exclusive); errors.Is(err, sql.ErrNoRows) {
		return service.ErrGoodPutVideoGroup
	} else if err != nil {
		return err
	}
	if !exclusive && (!publicEnabled || r.table == hiAPIVideoTable ||
		(job.Model == service.KlingVideoModel && r.table != workBuddyVideoTable) || (service.IsGoodPutWanVideoModel(job.Model) && r.table != goodPutVideoTable && r.table != ccVideoTable)) {
		return service.ErrGoodPutVideoGroup
	}
	if err := rejectTeamPrincipalTx(ctx, tx, job.UserID); err != nil {
		return err
	}
	billingUID := job.EffectiveBillingUserID()
	if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
		holdRef := fmt.Sprintf("video:%s:%s", r.table, job.ID)
		if _, _, err := cliTeamReserveHoldTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount, job.Model); err != nil {
			return err
		}
	} else {
		// Wallet first, then API key, matching normal usage billing lock order.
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
		if err := r.checkStudioReservation(ctx, tx, job); err != nil {
			return err
		}
	} else if err := r.checkBearerReservation(ctx, tx, job); err != nil {
		return err
	}
	pollGrace := `NOW()+INTERVAL '2 minutes'`
	if r.table == ccVideoTable {
		// CC submissions allow up to 120s HTTP dispatch plus pre-upload; give a 3-minute
		// lease so the background worker does not quarantine an in-flight POST prematurely.
		pollGrace = `NOW()+INTERVAL '3 minutes'`
	}
	insert := `INSERT INTO ` + string(r.table) + `
		(id,user_id,api_key_id,group_id,account_id,model,seconds,hold_amount,reference_amount,rate_multiplier,currency,
		account_rate,account_quota_cost,account_quota_daily,account_quota_weekly,account_request_count,resolution,next_poll_at`
	values := `) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,` + pollGrace
	args := []any{job.ID, job.UserID, job.APIKeyID, job.GroupID,
		job.AccountID, job.Model, job.Seconds, job.HoldAmount, job.ReferenceAmount, job.Multiplier, job.Currency, job.AccountRate, job.AccountQuotaCost,
		job.AccountQuotaDaily, job.AccountQuotaWeekly, job.AccountRequestCount, job.Resolution}
	if r.table == workBuddyVideoTable {
		insert += ",relay_origin"
		values += ",$18"
		args = append(args, job.RelayOrigin)
	}
	if r.table == ccVideoTable {
		p := job.CCPlan
		material := "nv"
		if p.HasReferenceVideo {
			material = "av"
		}
		insert += ",public_id,upstream_model,billing_unit,billing_quantity,unit_price,quote_id,route_revision,price_revision,aspect_ratio,material_class,origin,input_count,cleanup_at,registry_revision,spec_snapshot"
		values += ",$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,NOW()+INTERVAL '2 hours',$30,$31::jsonb"
		args = append(args, job.PublicID, p.UpstreamModel, p.BillingUnit, p.BillingQuantity, p.UnitPrice, job.CCQuoteID, p.RouteRevision, p.PriceRevision, p.Ratio, material, job.RelayOrigin, job.CCInputCount, job.RegistryRevision, string(job.SpecSnapshot))
	}
	if job.EntryGroupID != nil {
		insert += ",entry_group_id"
		values += fmt.Sprintf(",$%d", len(args)+1)
		args = append(args, job.EntryGroupID)
	}
	if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
		insert += ",billing_user_id,team_id"
		values += fmt.Sprintf(",$%d,$%d", len(args)+1, len(args)+2)
		args = append(args, billingUID, *job.TeamID)
	}
	if _, err := tx.ExecContext(ctx, insert+values+")", args...); err != nil {
		return err
	}
	if job.APIKeyID == service.VideoStudioWalletSlot {
		// Bind the hold to an already claimed session job under the same owner; a client UUID alone grants nothing.
		var linked string
		if err := tx.QueryRowContext(ctx, `UPDATE `+string(r.table)+` d SET studio_request_id=j.id FROM video_studio_jobs j WHERE d.id=$1 AND j.user_id=d.user_id AND j.group_id=d.group_id AND j.api_key_id=0 AND j.model=d.model AND j.seconds=d.seconds AND j.state='submitting' AND j.id=$2 RETURNING j.id`, job.ID, job.StudioRequestID).Scan(&linked); err != nil {
			return err
		}
		if job.TeamID != nil && *job.TeamID > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE video_studio_jobs SET team_id=$3 WHERE user_id=$1 AND id=$2 AND api_key_id=0`, job.UserID, job.StudioRequestID, *job.TeamID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Ordinary bearer-key quota, rate and outstanding-task limits remain unchanged.
func (r videoJobLedger) checkBearerReservation(ctx context.Context, tx *sql.Tx, job service.DurableVideoJob) error {
	var allowance bool
	// Separate budget accounting from concurrency slot locking: EVERY unsettled hold
	// (submitting, pending, or review across all video ledgers) must continue to count
	// against the key's quota and 5h/1d/7d rate limits even after the 5-minute replay
	// guard stops blocking new submissions.
	meteredVideo := (r.table == goodPutVideoTable || r.table == workBuddyVideoTable) && service.IsGoodPutVideoModel(job.Model)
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
		AND (expires_at IS NULL OR expires_at > NOW()) FOR UPDATE OF api_keys`, job.APIKeyID, job.UserID, videoReservationBindingGroup(job), job.HoldAmount).Scan(&allowance)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !allowance) {
		return service.ErrGoodPutVideoFunds
	}
	if err != nil {
		return err
	}
	if r.table == ccVideoTable {
		var inFlight int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_video_jobs WHERE api_key_id=$1
			AND delivery_phase=''
			AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes'))`, job.APIKeyID).Scan(&inFlight); err != nil {
			return err
		}
		if inFlight >= service.CCVideoUserMaxConcurrency {
			return service.ErrGoodPutVideoLimit
		}
		return nil
	}
	var pending bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM goodput_video_jobs WHERE api_key_id=$1
			AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes'))
			AND NOT ($2 AND state='review' AND review_reason='completed_usage_unverified')
		UNION ALL SELECT 1 FROM workbuddy_video_jobs WHERE api_key_id=$1
			AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes'))
			AND NOT ($2 AND state='review' AND review_reason='completed_usage_unverified')
		UNION ALL SELECT 1 FROM hiapi_video_jobs WHERE api_key_id=$1
			AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes')))`, job.APIKeyID, meteredVideo).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return service.ErrGoodPutVideoLimit
	}
	return nil
}

func videoReservationBindingGroup(job service.DurableVideoJob) int64 {
	if job.EntryGroupID != nil {
		return *job.EntryGroupID
	}
	return job.GroupID
}

func (r videoJobLedger) AttachVideoReceipt(ctx context.Context, id, publicID, nativeID string) error {
	return r.attachVideoReceipt(ctx, id, publicID, nativeID, nil, 0)
}

func (r videoJobLedger) AttachCCPendingReceipt(ctx context.Context, j service.DurableVideoJob, nativeID string, payload []byte) error {
	return r.attachVideoReceipt(ctx, j.ID, j.PublicID, nativeID, payload, j.OverloadRetryCount)
}

func (r videoJobLedger) attachVideoReceipt(ctx context.Context, id, publicID, nativeID string, payload []byte, attempt int) error {
	var attached string
	args := []any{id, publicID, nativeID}
	query := `UPDATE ` + string(r.table) + ` SET public_id=$2,native_id=$3,
 state=CASE WHEN native_id IS NULL THEN 'pending' ELSE state END, next_poll_at=CASE WHEN native_id IS NULL THEN NOW() ELSE next_poll_at END
 WHERE id=$1 AND ((native_id IS NULL AND state IN ('submitting','review')) OR (public_id=$2 AND native_id=$3))`
	if r.table == ccVideoTable {
		// Allow late receipt binding if the background worker prematurely quarantined the
		// in-flight submission as submission_unconfirmed, and confirm idempotently when the
		// exact same (public_id, native_id) was already persisted.
		query = `UPDATE cc_video_jobs
 SET native_id=$3,
	 retry_payload=CASE WHEN native_id IS NOT NULL THEN retry_payload
	                    WHEN state='submitting' AND overload_retry_count<2 AND created_at>clock_timestamp()-INTERVAL '30 minutes' THEN $4::bytea END,
     state=CASE WHEN native_id IS NULL THEN 'pending' ELSE state END,
     review_reason=CASE WHEN native_id IS NULL THEN '' ELSE review_reason END,
     next_poll_at=CASE WHEN native_id IS NULL THEN clock_timestamp()+INTERVAL '20 seconds' ELSE next_poll_at END
 WHERE id=$1 AND public_id=$2 AND overload_retry_count=$5 AND review_reason<>'overload_retry'
   AND ((native_id IS NULL AND (state='submitting' OR (state='review' AND review_reason='submission_unconfirmed')))
        OR native_id=$3)`
		args = append(args, payload, attempt)
	}
	if r.table == hiAPIVideoTable {
		query += " RETURNING id"
	} else {
		query = `WITH bound AS (` + query + ` RETURNING *), studio AS (
 UPDATE video_studio_jobs j SET receipt=b.public_id,state=CASE WHEN j.state IN ('submitting','uncertain') THEN 'queued' ELSE j.state END FROM bound b
 WHERE j.id=b.studio_request_id AND j.user_id=b.user_id AND j.group_id=b.group_id AND j.api_key_id=0 AND j.model=b.model AND (j.receipt IS NULL OR j.receipt=b.public_id)) SELECT id FROM bound`
	}
	if r.table == ccVideoTable && len(payload) > 0 {
		err := r.writeCCBytes(ctx, payload, func(q batchImageSQLExecutor) error {
			return q.QueryRowContext(ctx, query, args...).Scan(&attached)
		})
		if !errors.Is(err, service.ErrMediaDBCapacityExceeded) {
			return err
		}
		// A receipt is mandatory even when its optional overload retry input
		// cannot be retained. No retry may run without that input.
		slog.WarnContext(ctx, "cc_video.retry_db_capacity_exceeded", "job_id", id, "bytes", len(payload))
		args[3] = nil
	}
	return r.db.QueryRowContext(ctx, query, args...).Scan(&attached)
}

const durableVideoJobColumns = `id,COALESCE(public_id,''),COALESCE(native_id,''),user_id,COALESCE(billing_user_id,user_id),team_id,api_key_id,group_id,account_id,
	model,seconds,hold_amount,reference_amount,rate_multiplier,currency,account_rate,account_quota_cost,account_quota_daily,
	account_quota_weekly,account_request_count,created_at,resolution,state,entry_group_id`

const ccJobColumns = durableVideoJobColumns + `,0,false,COALESCE(studio_request_id::text,''),origin,review_reason,upstream_model,billing_unit,billing_quantity,unit_price,quote_id,route_revision,price_revision,aspect_ratio,material_class='av',input_count,COALESCE(delivery_type,''),COALESCE(delivery_object_key,''),COALESCE(delivery_phase,''),upstream_succeeded_at,archive_deadline_at,archive_attempts,COALESCE(archive_lease_token,''),COALESCE(failure_code,''),COALESCE(failure_message,''),archived_at,registry_revision,spec_snapshot,overload_retry_count`

func (r videoJobLedger) jobColumns() string {
	if r.table == ccVideoTable {
		// The short-lived prompt is only read by generation workers.
		return ccJobColumns + `,NULL::bytea`
	}
	if r.table == goodPutVideoTable {
		return durableVideoJobColumns + `,COALESCE(billed_seconds,0),content_failure_at IS NOT NULL,COALESCE(studio_request_id::text,''),'',review_reason`
	}
	if r.table == workBuddyVideoTable {
		return durableVideoJobColumns + `,COALESCE(billed_seconds,0),false,COALESCE(studio_request_id::text,''),relay_origin,review_reason`
	}
	if r.table == museStudioVideoTable {
		return durableVideoJobColumns + `,0,false,COALESCE(studio_request_id::text,''),'',''`
	}
	return durableVideoJobColumns + `,0,false,'','',''`
}

func (r videoJobLedger) scanJob(row *sql.Row) (*service.DurableVideoJob, error) {
	var job service.DurableVideoJob
	cols := []any{&job.ID, &job.PublicID, &job.NativeID, &job.UserID, &job.BillingUserID, &job.TeamID, &job.APIKeyID, &job.GroupID, &job.AccountID,
		&job.Model, &job.Seconds, &job.HoldAmount, &job.ReferenceAmount, &job.Multiplier, &job.Currency, &job.AccountRate, &job.AccountQuotaCost,
		&job.AccountQuotaDaily, &job.AccountQuotaWeekly, &job.AccountRequestCount, &job.CreatedAt, &job.Resolution, &job.State, &job.EntryGroupID, &job.BilledSeconds, &job.ContentFailed, &job.StudioRequestID, &job.RelayOrigin, &job.ReviewReason}
	p := &job.CCPlan
	if r.table == ccVideoTable {
		cols = append(cols, &p.UpstreamModel, &p.BillingUnit, &p.BillingQuantity, &p.UnitPrice, &job.CCQuoteID, &p.RouteRevision, &p.PriceRevision, &p.Ratio, &p.HasReferenceVideo, &job.CCInputCount, &job.CCDeliveryType, &job.CCDeliveryObjectKey, &job.DeliveryPhase, &job.UpstreamSucceededAt, &job.ArchiveDeadlineAt, &job.ArchiveAttempts, &job.ArchiveLeaseToken, &job.FailureCode, &job.FailureMessage, &job.ArchivedAt, &job.RegistryRevision, &job.SpecSnapshot)
		cols = append(cols, &job.OverloadRetryCount, &job.RetryPayload)
	}
	err := row.Scan(cols...)
	if r.table == ccVideoTable {
		job.Lane = service.VideoLaneCC
		p.AccountID = job.AccountID
		p.LogicalModel = job.Model
		p.FinalAmount = job.HoldAmount
		p.Currency = job.Currency
		p.Seconds = job.Seconds
		p.Resolution = job.Resolution
		p.RegistryRevision = job.RegistryRevision
		if len(job.SpecSnapshot) > 0 {
			p.SpecSnapshot = string(job.SpecSnapshot)
			var snap struct {
				ModelSpec struct {
					ID              string `json:"id"`
					SpecSHA256      string `json:"spec_sha256"`
					ProtocolAdapter string `json:"protocol_adapter"`
				} `json:"model_spec"`
			}
			if json.Unmarshal(job.SpecSnapshot, &snap) == nil {
				if snap.ModelSpec.ID != "" {
					p.LogicalModel = snap.ModelSpec.ID
				}
				p.SpecSHA256 = snap.ModelSpec.SpecSHA256
				p.ProtocolAdapter = snap.ModelSpec.ProtocolAdapter
			}
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (r videoJobLedger) FindVideoJob(ctx context.Context, publicID string, userID, keyID, groupID int64) (*service.DurableVideoJob, error) {
	window := `created_at > NOW() - INTERVAL '24 hours'`
	if r.table == ccVideoTable {
		window = `((state IN ('pending','review') AND upstream_succeeded_at IS NOT NULL) OR (api_key_id=0 AND delivery_type='studio') OR COALESCE(archived_at,created_at)>NOW()-INTERVAL '24 hours')`
	}
	return r.scanJob(r.db.QueryRowContext(ctx, `SELECT `+r.jobColumns()+` FROM `+string(r.table)+`
		WHERE public_id=$1 AND user_id=$2 AND api_key_id=$3 AND group_id=$4 AND entry_group_id IS NOT DISTINCT FROM $5::bigint AND `+window, publicID, userID, keyID, groupID, service.BundleEntryGroupID(ctx)))
}

func (r videoJobLedger) ClaimVideoJob(ctx context.Context) (*service.DurableVideoJob, error) {
	if r.table == ccVideoTable {
		return r.claimCC(ctx)
	}
	if r.table == goodPutVideoTable || r.table == workBuddyVideoTable {
		// Legacy review rows with a receipt can be checked again, but not
		// submissions with no receipt nor receipts outside the read window.
		window := `INTERVAL '24 hours'`
		if r.table == workBuddyVideoTable {
			window = `INTERVAL '12 hours'`
		}
		return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE `+string(r.table)+`
			SET next_poll_at=NOW()+CASE WHEN state='review' THEN INTERVAL '5 minutes' ELSE INTERVAL '20 seconds' END,
				state=CASE WHEN state='submitting' THEN 'review' ELSE state END
			WHERE id=(SELECT id FROM `+string(r.table)+` WHERE next_poll_at <= NOW()
				AND (state IN ('submitting','pending') OR (state='review' AND native_id IS NOT NULL
					AND review_reason IN ('','completed_usage_unverified') AND created_at > NOW()-`+window+`))
				ORDER BY next_poll_at,id FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+r.jobColumns()))
	}
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE `+string(r.table)+` SET next_poll_at=NOW()+INTERVAL '20 seconds',
		state=CASE WHEN state='submitting' THEN 'review' ELSE state END
		WHERE id=(SELECT id FROM `+string(r.table)+` WHERE state IN ('submitting','pending') AND next_poll_at <= NOW()
		ORDER BY next_poll_at,id FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+r.jobColumns()))
}

func (r videoJobLedger) FinishVideoJob(ctx context.Context, id, state string) (bool, error) {
	return r.finishVideoJob(ctx, id, state, 0)
}

func (r videoJobLedger) finishVideoJob(ctx context.Context, id, state string, billedSeconds int) (bool, error) {
	return r.transitionVideoJob(ctx, id, state, billedSeconds, false, nil)
}

// Fence failure/refund by the observed generation. A stale poll losing the
// scheduling CAS must never release a hold now backing a different POST.
func (r videoJobLedger) FinishCCFailure(ctx context.Context, j service.DurableVideoJob) (bool, error) {
	return r.transitionVideoJob(ctx, j.ID, "failed", 0, false, &j)
}

func (r videoJobLedger) ReleaseWorkBuddyVideoForFallback(ctx context.Context, id string) (bool, error) {
	return r.transitionVideoJob(ctx, id, "failed", 0, true, nil)
}

func (r videoJobLedger) CompleteWorkBuddyVideoJob(ctx context.Context, id string, billedSeconds int) (bool, error) {
	return r.finishVideoJob(ctx, id, "completed", billedSeconds)
}

func (r videoJobLedger) ReviewWorkBuddyVideoJob(ctx context.Context, id, reason string) (bool, error) {
	return r.reviewMeteredVideoJob(ctx, id, reason)
}

func (r videoJobLedger) transitionVideoJob(ctx context.Context, id, state string, billedSeconds int, forFallback bool, ccFailure *service.DurableVideoJob) (bool, error) {
	if state != "completed" && state != "failed" && state != "review" {
		return false, errors.New("invalid video settlement state")
	}
	if state == "completed" && ((r.table == goodPutVideoTable && (billedSeconds < 2 || billedSeconds > 30)) ||
		(r.table == workBuddyVideoTable && (billedSeconds < 4 || billedSeconds > 15))) {
		return false, errInvalidBillableVideoDuration
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	query := `UPDATE ` + string(r.table) + ` SET state=$2 WHERE id=$1 AND (state='pending' OR (state='submitting' AND $2='failed'))`
	args := []any{id, state}
	if r.table == ccVideoTable {
		switch state {
		case "review":
			query = `UPDATE cc_video_jobs SET state=$2,retry_payload=NULL,review_reason=CASE WHEN native_id IS NULL THEN 'submission_unconfirmed' ELSE 'receipt_unconfirmed' END,next_poll_at=CASE WHEN native_id IS NOT NULL THEN clock_timestamp()+INTERVAL '5 minutes' ELSE next_poll_at END WHERE id=$1 AND state IN ('submitting','pending') AND delivery_phase='' AND review_reason<>'overload_retry'`
		case "completed":
			// Financial invariant: a CC video reservation may only settle into
			// 'completed' (capturing frozen funds) once a durable deliverable
			// archive has been persisted and verified in PostgreSQL.
			query = `UPDATE cc_video_jobs
 SET state=$2, retry_payload=NULL, archive_lease_token='', archive_lease_until=NULL
 WHERE id=$1
   AND (state='pending' OR (state='review' AND native_id IS NOT NULL AND review_reason IN ('','receipt_unconfirmed') ))
   AND ` + ccDeliveryProofSQL
		default: // failed
			query = `UPDATE cc_video_jobs SET state=$2, retry_payload=NULL`
			if ccFailure != nil {
				query += `, failure_code=$3, failure_message=$4`
				args = append(args, ccFailure.FailureCode, ccFailure.FailureMessage, ccFailure.State, ccFailure.NativeID, ccFailure.OverloadRetryCount)
			}
			query += ` WHERE id=$1 AND upstream_succeeded_at IS NULL AND delivery_phase='' AND review_reason<>'overload_retry' AND (state='pending' OR (state='submitting' AND $2='failed') OR (state='review' AND native_id IS NOT NULL AND review_reason IN ('','receipt_unconfirmed') AND created_at > NOW()-INTERVAL '24 hours'))`
			if ccFailure != nil {
				query += ` AND state=$5 AND COALESCE(native_id,'')=$6 AND overload_retry_count=$7`
			}
		}
	}
	if r.table == goodPutVideoTable {
		// Preserve a review incident for Ops even if reconciliation wins the race
		// with the next notification cycle (including rows from the old binary).
		const retainReview = `review_reason=CASE WHEN state='review' AND review_reason='' THEN 'legacy_review' ELSE review_reason END`
		switch state {
		case "completed":
			query = `UPDATE goodput_video_jobs SET state=$2,billed_seconds=$3,` + retainReview + `
				WHERE id=$1 AND native_id IS NOT NULL AND created_at > NOW()-INTERVAL '24 hours'
				AND (state='pending' OR (state='review' AND review_reason IN ('','completed_usage_unverified')))
				AND ((model='minimax/h3' AND $3 BETWEEN 4 AND seconds)
				 OR (model='minimax/h3-fast' AND $3 BETWEEN 5 AND LEAST(14,seconds))
				 OR (model IN ('wan/wan3.0-video','wan/wan3.0-video-prime','wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v') AND $3 BETWEEN 2 AND seconds))`
			args = append(args, billedSeconds)
		case "failed":
			// A review with a bound receipt can represent an earlier completion
			// (including legacy rows). A later failed status must not refund it.
			query = `UPDATE goodput_video_jobs SET state=$2 WHERE id=$1 AND state IN ('pending','submitting')`
		}
	}
	if r.table == workBuddyVideoTable {
		switch {
		case forFallback:
			query = `UPDATE workbuddy_video_jobs SET state=$2 WHERE id=$1 AND model='minimax/h3' AND state='submitting' AND native_id IS NULL`
		case state == "completed":
			query = `UPDATE workbuddy_video_jobs SET state=$2,billed_seconds=$3 WHERE id=$1 AND native_id IS NOT NULL
				AND created_at > NOW()-INTERVAL '12 hours' AND (state='pending' OR (state='review' AND review_reason='completed_usage_unverified'))
				AND ((model='minimax/h3' AND $3 BETWEEN 4 AND seconds) OR (model='kling-video-v3' AND $3=seconds))`
			args = append(args, billedSeconds)
		}
	}
	job, err := r.scanJob(tx.QueryRowContext(ctx, query+` RETURNING `+r.jobColumns(), args...))
	if err != nil || job == nil {
		return false, err
	}
	if state == "review" && r.table == ccVideoTable && job.APIKeyID == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE video_studio_jobs SET state='uncertain',billing_review=true,receipt=$3 WHERE user_id=$1 AND id=$2 AND api_key_id=0 AND state IN ('submitting','queued','running','uncertain')`, job.UserID, job.StudioRequestID, job.PublicID); err != nil {
			return false, err
		}
	}
	if state != "review" {
		if err := r.applyVideoJobSettlement(ctx, tx, *job, !forFallback); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if rec := service.GlobalMediaActivityRecorder(); rec != nil && job != nil {
		resID := job.StudioRequestID
		if resID == "" {
			resID = job.PublicID
		}
		if resID != "" {
			st := service.MediaActivityStatusSucceeded
			refund := service.MediaActivityRefundNone
			errCode := ""
			errDetail := ""
			var charged *float64
			switch state {
			case "completed":
				v := job.HoldAmount
				if r.table != ccVideoTable && job.BilledSeconds > 0 && job.Seconds > 0 {
					v = service.QuantizeUsageBillingAmount(job.HoldAmount * float64(job.BilledSeconds) / float64(job.Seconds))
				}
				charged = &v
			case "failed":
				st = service.MediaActivityStatusFailed
				refund = service.MediaActivityRefundFull
				errCode = "JOB_FAILED"
				if r.table == goodPutVideoTable {
					errDetail = service.GoodPutFailureDetail(ctx)
				}
				if r.table == ccVideoTable && job.FailureCode == "upstream_overloaded" {
					errCode, errDetail, charged = job.FailureCode, service.VideoOverloadedMessage, new(float64)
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
				ErrorDetail:   errDetail,
				ChargedAmount: charged,
				Currency:      job.Currency,
				RefundState:   refund,
				FinishedAt:    time.Now().UTC(),
			})
		}
	}
	return true, nil
}

// The caller has already claimed the job's terminal transition in this transaction.
func (r videoJobLedger) applyVideoJobSettlement(ctx context.Context, tx *sql.Tx, job service.DurableVideoJob, updateStudio bool) error {
	settlement := job
	if r.table != ccVideoTable && job.BilledSeconds > 0 {
		// Scale only the submitted snapshot, with the ledger's numeric precision.
		if err := tx.QueryRowContext(ctx, `SELECT round(hold_amount*billed_seconds/seconds,8),
			round(reference_amount*billed_seconds/seconds,8),round(account_quota_cost*billed_seconds/seconds,8)
			FROM `+string(r.table)+` WHERE id=$1`, job.ID).Scan(&settlement.HoldAmount, &settlement.ReferenceAmount, &settlement.AccountQuotaCost); err != nil {
			return err
		}
		settlement.Seconds = job.BilledSeconds
	}
	debit := settlement.HoldAmount
	if job.State == "failed" {
		debit = 0
	}
	billingUID := job.EffectiveBillingUserID()
	if job.TeamID != nil && *job.TeamID > 0 && billingUID != job.UserID {
		holdRef := fmt.Sprintf("video:%s:%s", r.table, job.ID)
		if job.State == "failed" {
			if _, _, err := cliTeamReleaseHoldTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount); err != nil {
				return err
			}
		} else {
			meta := &cliTeamAttributionMeta{GroupID: &job.GroupID, Model: job.Model, BillingMode: "video", TotalCost: decimal.NewFromFloat(settlement.ReferenceAmount)}
			if _, _, err := cliTeamCaptureHoldWithMetaTx(ctx, tx, *job.TeamID, billingUID, job.UserID, holdRef, job.HoldAmount, debit, "cli_video", job.ID, meta); err != nil {
				return err
			}
		}
	} else {
		var ownerID int64
		if err := tx.QueryRowContext(ctx, `UPDATE users SET frozen_balance=frozen_balance-$2, balance=balance+($2-$3), updated_at=NOW()
			WHERE id=$1 AND frozen_balance >= $2 RETURNING id`, billingUID, job.HoldAmount, debit).Scan(&ownerID); err != nil {
			return err
		}
	}
	if job.APIKeyID == service.VideoStudioWalletSlot && updateStudio {
		// The studio index is a private display snapshot, not a separate ledger.
		res, err := tx.ExecContext(ctx, `UPDATE video_studio_jobs SET state=$3,billing_review=false,receipt=COALESCE(receipt,NULLIF($8,'')),
    charged_amount=CASE WHEN $3='completed' THEN $4::numeric ELSE NULL END, charged_currency=CASE WHEN $3='completed' THEN $5::text ELSE NULL END
    WHERE user_id=$1 AND id=$2 AND group_id=$6 AND api_key_id=0 AND model=$7 AND (receipt IS NULL OR receipt=$8)`, job.UserID, job.StudioRequestID, job.State, debit, job.Currency, job.GroupID, job.Model, job.PublicID)
		if err != nil {
			return err
		}
		if r.table == ccVideoTable && job.State == "completed" {
			if n, rerr := res.RowsAffected(); rerr != nil || n != 1 {
				return errors.New("cc video studio snapshot missing during settlement")
			}
		}
	}
	if job.State == "completed" {
		return r.recordVideoSettlement(ctx, tx, settlement)
	}
	return nil
}

// The user row is already locked. A wallet slot is unique only within (user,group),
// never a shared per-key quota. Recheck the live entitlement in the hold transaction.
func (r videoJobLedger) checkStudioReservation(ctx context.Context, tx *sql.Tx, job service.DurableVideoJob) error {
	// verifyCCReservation already validated the live offer and model for a new hold.
	allowedLane := (r.table == ccVideoTable && job.IsCCLane()) || (r.table == museStudioVideoTable && job.Model == service.MuseVideoModel) ||
		(r.table == goodPutVideoTable && service.IsGoodPutVideoModel(job.Model)) ||
		(r.table == workBuddyVideoTable && (job.Model == service.GoodPutH3Model || job.Model == service.KlingVideoModel))
	if !allowedLane {
		return service.ErrGoodPutVideoGroup
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM groups g JOIN users u ON u.id=$1 WHERE g.id=$2 AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard' AND g.platform='openai' AND g.allow_image_generation AND COALESCE((g.models_list_config->>'enabled')::boolean,false) AND (g.models_list_config->'models') ? $3
		 AND NOT ((g.models_list_config->'models') ? 'seedance-2.0-mini' AND NOT ((g.models_list_config->'models') ?| ARRAY(`+videoStudioNonHiAPISQL+`)))
		 AND (($3='muse-video' AND NOT EXISTS(SELECT 1 FROM jsonb_array_elements_text(g.models_list_config->'models') AS m(val)
		                                      WHERE NOT (lower(btrim(m.val)) IN ('muse-video','muse-image','muse-spark')
		                                                 OR (lower(btrim(m.val)) NOT IN (`+videoStudioKnownModelsSQL+`) AND lower(btrim(m.val)) ~ $5 AND lower(btrim(m.val)) !~ $6))))
		      OR NOT EXISTS(SELECT 1 FROM jsonb_array_elements_text(g.models_list_config->'models') AS m(val)
		                    WHERE NOT (lower(btrim(m.val)) IN (`+videoStudioKnownModelsSQL+`)
		                               OR (lower(btrim(m.val)) ~ $5 AND lower(btrim(m.val)) !~ $6))))
		 AND ((NOT g.is_exclusive OR $4) AND NOT u.restrict_public_groups OR EXISTS(SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id)))`, job.UserID, job.GroupID, job.Model, job.StudioGroupShared, service.VideoStudioUnknownVideoPattern, service.VideoStudioNonVideoMarkerPattern).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return service.ErrGoodPutVideoGroup
	}
	where := ` WHERE user_id=$1 AND group_id=$2 AND api_key_id=0 AND (state IN ('submitting','pending') OR (state='review' AND created_at > NOW() - INTERVAL '5 minutes'))`
	if r.table == ccVideoTable {
		// CC video models (Seedance / Kling 4.5) allow bounded parallel generation
		// per (user, group) while still capping in-flight & recent review holds.
		// Jobs already in post-generation archiving/archived delivery no longer
		// consume generation concurrency slots (while still counted in wallet holds).
		// Personal and team wallets lock different billing rows, but share the actor's lane.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprintf("cc-video:%d:%d", job.UserID, job.GroupID)); err != nil {
			return err
		}
		var inFlight int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_video_jobs`+where+` AND delivery_phase=''`, job.UserID, job.GroupID).Scan(&inFlight); err != nil {
			return err
		}
		if inFlight >= service.CCVideoUserMaxConcurrency {
			return service.ErrGoodPutVideoLimit
		}
		return nil
	}
	var pending bool
	// Active submitting/pending jobs always hold the single Studio lane slot for
	// non-CC lanes (preserving WorkBuddy <-> GoodPut fallback serialization).
	// Quarantined review rows hold the slot only during a short 5-minute anti-replay
	// grace window; their funds remain isolated in frozen_balance without permanently
	// locking the user out of the channel.
	query := `SELECT 1 FROM ` + string(r.table) + where
	if r.table == goodPutVideoTable {
		query += ` UNION ALL SELECT 1 FROM workbuddy_video_jobs` + where
	} else if r.table == workBuddyVideoTable && job.Model == service.GoodPutH3Model {
		query += ` UNION ALL SELECT 1 FROM goodput_video_jobs` + where
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(`+query+`)`, job.UserID, job.GroupID).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return service.ErrGoodPutVideoLimit
	}
	return nil
}

func (r videoJobLedger) recordVideoSettlement(ctx context.Context, tx *sql.Tx, job service.DurableVideoJob) error {
	cmd := &service.UsageBillingCommand{UserID: job.UserID, APIKeyID: job.APIKeyID, AccountID: job.AccountID,
		AccountType: service.AccountTypeAPIKey, AccountQuotaCost: job.AccountQuotaCost,
		AccountQuotaHasDailyLimit: job.AccountQuotaDaily, AccountQuotaHasWeeklyLimit: job.AccountQuotaWeekly,
		AccountRequestCount: job.AccountRequestCount}
	// Like Image Studio, the durable row is the wallet usage record. usage_logs
	// requires a real api_keys FK. Account counters still settle in this transaction.
	if job.APIKeyID == service.VideoStudioWalletSlot {
		return r.applyUsageBillingEffects(ctx, tx, cmd, &service.UsageBillingApplyResult{})
	}
	var hasQuota, hasRateLimit bool
	err := tx.QueryRowContext(ctx, `SELECT quota > 0, rate_limit_5h > 0 OR rate_limit_1d > 0 OR rate_limit_7d > 0
		FROM api_keys WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, job.APIKeyID).Scan(&hasQuota, &hasRateLimit)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if hasQuota {
		cmd.APIKeyQuotaCost = job.HoldAmount
	}
	if hasRateLimit {
		cmd.APIKeyRateLimitCost = job.HoldAmount
	}
	if err := r.applyUsageBillingEffects(ctx, tx, cmd, &service.UsageBillingApplyResult{}); err != nil {
		return err
	}
	mode, inbound, upstream, media := string(service.BillingModeVideo), "/v1/videos", "/v1/videos", "video"
	switch r.table {
	case hiAPIVideoTable:
		upstream = "/v1/tasks"
	case workBuddyVideoTable:
		upstream = "/v1/videos/generations"
	}
	log := &service.UsageLog{UserID: job.UserID, APIKeyID: job.APIKeyID, AccountID: job.AccountID, GroupID: &job.GroupID, EntryGroupID: job.EntryGroupID,
		RequestID: service.StableGrokVideoBillingRequestID(job.PublicID), Model: job.Model, RequestedModel: job.Model,
		UpstreamModel: &job.Model, Currency: job.Currency, TotalCost: job.ReferenceAmount, ActualCost: job.HoldAmount,
		RateMultiplier: job.Multiplier, AccountRateMultiplier: &job.AccountRate, BillingType: service.BillingTypeBalance, BillingMode: &mode,
		RequestType: service.RequestTypeSync, VideoCount: 1, VideoResolution: &job.Resolution, VideoDurationSeconds: &job.Seconds,
		InboundEndpoint: &inbound, UpstreamEndpoint: &upstream, MediaType: &media}
	if r.table == ccVideoTable {
		log.UpstreamModel = &job.CCPlan.UpstreamModel
	}
	inserted, err := (&usageLogRepository{}).createSingle(ctx, tx, log)
	if err == nil && !inserted {
		return errors.New("video usage row already exists before settlement")
	}
	return err
}
