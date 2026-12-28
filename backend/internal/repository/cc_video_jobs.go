package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *usageBillingRepository) CCVideoJobs() service.CCVideoJobRepository {
	return videoJobLedger{r, ccVideoTable}
}

// Both automated settlement and administrative capture must prove the exact
// delivery a read would use. A staged object key alone is not a receipt.
const ccDeliveryProofSQL = `COALESCE((delivery_phase='archived' AND archived_at IS NOT NULL
 AND (
   (api_key_id>0 AND delivery_type='cos' AND delivery_object_key<>'')
   OR (api_key_id>0 AND delivery_type LIKE 'video/%' AND octet_length(delivery_bytes)>0)
   OR (api_key_id=0 AND EXISTS (
     SELECT 1 FROM video_studio_jobs v WHERE v.id=cc_video_jobs.studio_request_id
       AND v.user_id=cc_video_jobs.user_id AND v.api_key_id=0 AND v.group_id=cc_video_jobs.group_id
       AND v.model=cc_video_jobs.model AND v.receipt=cc_video_jobs.public_id
       AND v.state NOT IN ('failed','expired') AND v.media_deleted_at IS NULL
       AND ((delivery_type='studio' AND delivery_object_key<>'' AND v.media_object_key=cc_video_jobs.delivery_object_key
            AND v.media_size_bytes>0 AND v.media_archived_at IS NOT NULL AND (v.media_expires_at IS NULL OR v.media_expires_at>NOW()))
         OR (delivery_type LIKE 'video/%' AND octet_length(delivery_bytes)>0))
   ))
 )),false)`

// Recheck the live group, user override, and eligible accounts in the same
// transaction as the permanent hold. No account secrets leave the projection.
func verifyCCReservation(ctx context.Context, tx *sql.Tx, j *service.DurableVideoJob) error {
	var id string
	if err := tx.QueryRowContext(ctx, `SELECT active_revision_id FROM video_model_registry_pointer WHERE singleton FOR SHARE`).Scan(&id); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var raw []byte
	var row dbent.Group
	var canary bool
	if err := tx.QueryRowContext(ctx, `SELECT video_studio_directory_card(g),g.dispatch_canary FROM groups g WHERE id=$1 FOR SHARE`, j.GroupID).Scan(&raw, &canary); err != nil {
		return err
	}
	if len(raw) == 0 || json.Unmarshal(raw, &row) != nil {
		return service.ErrCCQuoteChanged
	}
	g := groupEntityToService(&row)
	g.DispatchCanary = canary
	factor := g.RateMultiplier
	if g.VideoRateIndependent {
		factor = g.VideoRateMultiplier
	} else if err := tx.QueryRowContext(ctx, `SELECT rate_multiplier FROM user_group_rate_multipliers WHERE user_id=$1 AND group_id=$2 FOR SHARE`, j.UserID, j.GroupID).Scan(&factor); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	accounts, err := videoCatalogueAccounts(ctx, tx, []int64{j.GroupID}, true)
	if err != nil {
		return err
	}
	return service.VerifyRegistryReservation(ctx, tx, id, j, g, factor, accounts[j.GroupID])
}

func (r videoJobLedger) claimCC(ctx context.Context) (*service.DurableVideoJob, error) {
	// Poll only jobs still awaiting upstream generation outcome (delivery_phase='')
	// including previously quarantined receipts. Jobs in
	// delivery_phase IN ('archiving','archived') are owned by the dedicated
	// archive and settlement recovery loops to avoid head-of-line blocking.
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET next_poll_at=clock_timestamp()+CASE
  WHEN state='review' THEN INTERVAL '5 minutes'
  ELSE INTERVAL '25 seconds'
 END
 WHERE id=(SELECT id FROM cc_video_jobs WHERE next_poll_at<=clock_timestamp() AND review_reason<>'overload_retry' AND
 ((state IN ('pending','submitting') AND delivery_phase='')
  OR (state='review' AND delivery_phase='' AND native_id IS NOT NULL AND review_reason IN ('','receipt_unconfirmed') AND created_at>NOW()-INTERVAL '24 hours'))
 ORDER BY next_poll_at,id FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+ccJobColumns+`,retry_payload`))
}

// The initial submitter still owns the account slot. Persist its retry budget
// before sending, but never make the row claimable as a queued retry.
func (r videoJobLedger) ConsumeCCOverloadRetry(ctx context.Context, id string, count int) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs SET overload_retry_count=overload_retry_count+1
 WHERE id=$1 AND state='submitting' AND native_id IS NULL AND review_reason=''
   AND delivery_phase='' AND upstream_succeeded_at IS NULL AND overload_retry_count=$2 AND overload_retry_count<2`, id, count)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r videoJobLedger) ScheduleCCOverloadRetry(ctx context.Context, j service.DurableVideoJob, delay time.Duration) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs
 SET state='submitting', native_id=NULL, review_reason='overload_retry', overload_retry_count=overload_retry_count+1,
     next_poll_at=clock_timestamp()+$5*INTERVAL '1 millisecond'
 WHERE id=$1 AND state=$2 AND COALESCE(native_id,'')=$3 AND overload_retry_count=$4
   AND ((state='pending' AND native_id IS NOT NULL) OR (state='submitting' AND native_id IS NULL AND overload_retry_count>0))
   AND review_reason='' AND delivery_phase='' AND upstream_succeeded_at IS NULL
   AND overload_retry_count<2 AND octet_length(retry_payload)>0 AND created_at>clock_timestamp()-INTERVAL '30 minutes'`,
		j.ID, j.State, j.NativeID, j.OverloadRetryCount, delay.Milliseconds())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Consume the one-shot POST authorization before any network call. A crash
// after claim leaves only ordinary quarantine recovery, not another POST.
func (r videoJobLedger) ClaimCCOverloadRetry(ctx context.Context) (*service.DurableVideoJob, error) {
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET review_reason='', next_poll_at=clock_timestamp()+INTERVAL '3 minutes'
 WHERE id=(SELECT id FROM cc_video_jobs WHERE state='submitting' AND native_id IS NULL
   AND review_reason='overload_retry' AND delivery_phase='' AND upstream_succeeded_at IS NULL
   AND next_poll_at<=clock_timestamp() ORDER BY next_poll_at,id FOR UPDATE SKIP LOCKED LIMIT 1)
 RETURNING `+ccJobColumns+`,retry_payload`))
}

func (r videoJobLedger) MarkCCUpstreamSucceeded(ctx context.Context, id string, deadline time.Time) (bool, error) {
	return r.markCCGenerated(ctx, id, deadline, "", "")
}

// Synchronous success must not leave a bound, refundable receipt visible to a poller.
func (r videoJobLedger) AttachCCGeneratedReceipt(ctx context.Context, id, publicID, nativeID string, deadline time.Time) (bool, error) {
	if publicID == "" || nativeID == "" {
		return false, nil
	}
	return r.markCCGenerated(ctx, id, deadline, publicID, nativeID)
}

func (r videoJobLedger) markCCGenerated(ctx context.Context, id string, deadline time.Time, receipt, native string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var userID, groupID, apiKeyID int64
	var studioID, model, publicID string
	err = tx.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET state='pending', review_reason='', retry_payload=NULL, delivery_phase='archiving', native_id=COALESCE(native_id,NULLIF($4,'')),
     upstream_succeeded_at=COALESCE(upstream_succeeded_at, clock_timestamp()),
     archive_deadline_at=COALESCE(archive_deadline_at, LEAST($2,clock_timestamp()+INTERVAL '20 minutes')),
     archive_next_attempt_at=clock_timestamp(),
     next_poll_at=clock_timestamp()
 WHERE id=$1 AND delivery_phase='' AND review_reason<>'overload_retry' AND (
   ($3='' AND state IN ('pending','review') AND native_id IS NOT NULL)
   OR (public_id=$3 AND $4<>'' AND native_id IS NULL AND (state='submitting' OR (state='review' AND review_reason='submission_unconfirmed'))))
 RETURNING user_id, group_id, api_key_id, COALESCE(studio_request_id::text,''), model, public_id`, id, deadline, receipt, native).
		Scan(&userID, &groupID, &apiKeyID, &studioID, &model, &publicID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if apiKeyID == service.VideoStudioWalletSlot && studioID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE video_studio_jobs
 SET state=CASE WHEN state IN ('submitting','queued','uncertain') THEN 'running' ELSE state END,
     billing_review=false, receipt=COALESCE(receipt, NULLIF($5,''))
 WHERE user_id=$1 AND id=$2 AND group_id=$3 AND api_key_id=0 AND model=$4
   AND state NOT IN ('failed','expired','completed') AND (receipt IS NULL OR receipt=$5)`,
			userID, studioID, groupID, model, publicID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (r videoJobLedger) ClaimCCArchiveJob(ctx context.Context, leaseToken string, leaseTTL time.Duration) (*service.DurableVideoJob, error) {
	if leaseToken == "" || leaseTTL <= 0 {
		return nil, errors.New("invalid CC archive lease parameters")
	}
	leaseSecs := int64(leaseTTL.Seconds())
	if leaseSecs < 30 {
		leaseSecs = 30
	}
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET archive_lease_token=$1,
     archive_lease_until=clock_timestamp()+($2 * INTERVAL '1 second'),
     archive_attempts=archive_attempts+1
 WHERE id=(SELECT id FROM cc_video_jobs
   WHERE native_id IS NOT NULL
     AND (archive_lease_until IS NULL OR archive_lease_until<=clock_timestamp())
     AND ((state IN ('pending','review') AND delivery_phase='archiving' AND COALESCE(archive_next_attempt_at, created_at)<=clock_timestamp())
       OR (state='review' AND review_reason='archive_stalled' AND delivery_phase='delivery_failed'
           AND archive_next_attempt_at<=clock_timestamp() AND upstream_succeeded_at>NOW()-INTERVAL '72 hours')
       OR (state='completed' AND archived_at IS NULL AND created_at>NOW()-INTERVAL '24 hours' AND next_poll_at<=clock_timestamp()))
   ORDER BY state='completed', delivery_phase='delivery_failed', COALESCE(archive_next_attempt_at, created_at), id
   FOR UPDATE SKIP LOCKED LIMIT 1)
 RETURNING `+r.jobColumns(), leaseToken, leaseSecs))
}

// An empty previous key initializes or reuses the durable attempt. Only
// the current lease holder may rotate an observed, untrustworthy object.
func (r videoJobLedger) PersistCCArchiveAttempt(ctx context.Context, id, token, previous, candidate string) (string, error) {
	var key string
	err := r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET archive_attempt_key=CASE WHEN $4<>'' THEN $3 ELSE COALESCE(NULLIF(archive_attempt_key,''),$3) END
 WHERE id=$1 AND archive_lease_token=$2 AND $2<>'' AND archive_lease_until>clock_timestamp()
   AND ($4='' OR archive_attempt_key=$4)
 RETURNING archive_attempt_key`, id, token, candidate, previous).Scan(&key)
	return key, err
}

func (r videoJobLedger) ClaimCCSettleJob(ctx context.Context) (*service.DurableVideoJob, error) {
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET next_poll_at=clock_timestamp()+INTERVAL '15 seconds'
 WHERE id=(SELECT id FROM cc_video_jobs
   WHERE state IN ('pending','review')
     AND next_poll_at<=clock_timestamp()
     AND ((delivery_phase='archived' AND archived_at IS NOT NULL)
       OR (delivery_phase='archiving' AND archive_deadline_at<=clock_timestamp()
           AND (archive_lease_until IS NULL OR archive_lease_until<=clock_timestamp())))
   ORDER BY archive_deadline_at, next_poll_at, id
   FOR UPDATE SKIP LOCKED LIMIT 1)
 RETURNING `+r.jobColumns()))
}

func (r videoJobLedger) MarkCCArchiveRetry(ctx context.Context, id, leaseToken string, nextAttempt time.Time, code, message string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs
 SET archive_lease_token='',
     archive_lease_until=NULL,
     archive_next_attempt_at=$3, failure_code=$4, failure_message=$5
 WHERE id=$1 AND state IN ('pending','review') AND delivery_phase='archiving' AND archive_lease_token=$2`,
		id, leaseToken, nextAttempt, code, message)
	return err
}

func (r videoJobLedger) SaveCCPreSettlementDelivery(ctx context.Context, id, leaseToken, kind, objectKey string, data []byte) (bool, error) {
	var res sql.Result
	err := r.writeCCBytes(ctx, data, func(q batchImageSQLExecutor) error {
		var err error
		res, err = q.ExecContext(ctx, `UPDATE cc_video_jobs
 SET state='pending', review_reason='', delivery_phase='archived', failure_code='', failure_message='',
     archived_at=NOW(),
     delivery_type=$3,
     delivery_object_key=$4,
     delivery_bytes=$5,
     archive_lease_token='',
     archive_lease_until=NULL,
     next_poll_at=clock_timestamp(),
     cleanup_at=CASE WHEN $3!='studio' THEN NOW()+INTERVAL '24 hours'
                     WHEN input_count>0 THEN cleanup_at END
 WHERE id=$1
   AND state IN ('pending','review')
   AND upstream_succeeded_at IS NOT NULL
   AND (delivery_phase='archiving' OR (state='review' AND review_reason='archive_stalled' AND delivery_phase='delivery_failed'))
   AND archive_lease_token=$2 AND $2<>'' AND archive_lease_until>clock_timestamp()
   AND (($3 LIKE 'video/%' AND octet_length($5::bytea)>0)
     OR ($3='cos' AND api_key_id>0 AND $4<>'')
     OR ($3='studio' AND api_key_id=0 AND $4<>''))`, id, leaseToken, kind, objectKey, data)
		return err
	})
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// An empty token is reserved for the deadline scanner. It can never steal a live lease.
func (r videoJobLedger) ParkCCDelivery(ctx context.Context, id, leaseToken, code, message string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs SET state='review', review_reason='archive_stalled',
 delivery_phase='delivery_failed', archive_next_attempt_at=NOW()+INTERVAL '15 minutes',
 failure_code=COALESCE(NULLIF($3,''),NULLIF(failure_code,''),'archive_timeout'),
 failure_message=COALESCE(NULLIF($4,''),failure_message), archive_lease_token='',archive_lease_until=NULL
 WHERE id=$1 AND upstream_succeeded_at IS NOT NULL AND archived_at IS NULL AND state IN ('pending','review')
 AND ((delivery_phase='archiving' AND $2='' AND archive_deadline_at<=clock_timestamp()
       AND (archive_lease_until IS NULL OR archive_lease_until<=clock_timestamp()))
   OR ($2<>'' AND archive_lease_token=$2 AND archive_lease_until>clock_timestamp()
       AND (delivery_phase='archiving' OR (state='review' AND review_reason='archive_stalled' AND delivery_phase='delivery_failed'))))`, id, leaseToken, code, message)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r videoJobLedger) RecordCCFailureDetail(ctx context.Context, id, code, message string) error {
	if code == "" && message == "" {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs
 SET failure_code=COALESCE(NULLIF($2,''), failure_code),
     failure_message=COALESCE(NULLIF($3,''), failure_message)
 WHERE id=$1 AND upstream_succeeded_at IS NULL AND delivery_phase=''`, id, code, message)
	return err
}

// Paid legacy jobs may recover media under the same archive lease, but never
// transition through the pre-settlement state or run settlement again.
func (r videoJobLedger) SaveCCLegacyArchive(ctx context.Context, id, token, kind, key string, data []byte) (bool, error) {
	var result sql.Result
	err := r.writeCCBytes(ctx, data, func(q batchImageSQLExecutor) error {
		var err error
		result, err = q.ExecContext(ctx, `UPDATE cc_video_jobs SET archived_at=NOW(),delivery_phase='archived',
 delivery_type=$3,delivery_object_key=$4,delivery_bytes=$5,archive_lease_token='',archive_lease_until=NULL,
 cleanup_at=CASE WHEN $3!='studio' THEN NOW()+INTERVAL '24 hours' WHEN input_count>0 THEN cleanup_at END
 WHERE id=$1 AND state='completed' AND archived_at IS NULL AND archive_lease_token=$2
 AND $2<>'' AND archive_lease_until>clock_timestamp()`, id, token, kind, key, data)
		return err
	})
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (r videoJobLedger) SaveCCDelivery(ctx context.Context, id, kind string, data []byte) error {
	return r.writeCCBytes(ctx, data, func(q batchImageSQLExecutor) error {
		_, err := q.ExecContext(ctx, `UPDATE cc_video_jobs SET archived_at=NOW(),delivery_phase='archived',delivery_type=$2,delivery_bytes=$3,
	archive_lease_token='',archive_lease_until=NULL,
	cleanup_at=CASE WHEN $2!='studio' THEN NOW()+INTERVAL '24 hours'
	                WHEN input_count>0 THEN cleanup_at END
 WHERE id=$1 AND state='completed' AND archived_at IS NULL`, id, kind, data)
		return err
	})
}
func (r videoJobLedger) ReadCCDelivery(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := r.db.QueryRowContext(ctx, `SELECT delivery_bytes FROM cc_video_jobs WHERE id=$1 AND state='completed' AND COALESCE(archived_at,created_at)>NOW()-INTERVAL '24 hours'`, id).Scan(&data)
	return data, err
}

const ccCleanupEligible = `state IN ('completed','failed') AND (delivery_type='studio' OR COALESCE(archived_at,created_at)<=NOW()-INTERVAL '24 hours')`

func (r videoJobLedger) ClaimCCCleanup(ctx context.Context) (*service.DurableVideoJob, error) {
	// Expire prompts even when a provider never returns a terminal status.
	if _, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs SET retry_payload=NULL WHERE id IN (
 SELECT id FROM cc_video_jobs WHERE retry_payload IS NOT NULL AND created_at<=NOW()-INTERVAL '30 minutes'
 ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 100)`); err != nil {
		return nil, err
	}
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs SET cleanup_at=NOW()+INTERVAL '5 minutes' WHERE id=(SELECT id FROM cc_video_jobs WHERE cleanup_at<=NOW() AND `+ccCleanupEligible+` ORDER BY cleanup_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+r.jobColumns()))
}
func (r videoJobLedger) FinishCCCleanup(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs SET cleanup_at=NULL,delivery_bytes=NULL,input_count=0,retry_payload=NULL WHERE id=$1 AND `+ccCleanupEligible, id)
	return err
}

func (r videoJobLedger) CCStudioJob(ctx context.Context, user int64, id string) (service.VideoStudioJob, error) {
	return readStudioRow(r.db.QueryContext(ctx, studioJobSelect+` AND j.id=$2 AND j.api_key_id=0`, user, id))
}

func (r *accountRepository) CCDispatchCanary(ctx context.Context, id int64) (bool, error) {
	var canary bool
	err := scanSingleRow(ctx, r.sql, "SELECT dispatch_canary FROM groups WHERE id=$1 AND deleted_at IS NULL", []any{id}, &canary)
	return canary, err
}
