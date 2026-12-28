package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// UpdatedAt fences a delayed response from a previous lease or a previous
// indexing attempt. A new stage always supersedes any older pending cancel.
func (r *batchImageRepository) PutShanghaiSlotCleanup(ctx context.Context, t *service.ShanghaiSlotCleanup) error {
	return r.sql.QueryRowContext(ctx, `
INSERT INTO shanghai_slot_cleanup_tasks AS task
 (slot_id,batch_id,custom_id,object_key,state,expected_sha256,expected_bytes,reason)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (slot_id) DO UPDATE SET
 batch_id=EXCLUDED.batch_id, custom_id=EXCLUDED.custom_id, object_key=EXCLUDED.object_key,
 state=EXCLUDED.state, expected_sha256=EXCLUDED.expected_sha256, expected_bytes=EXCLUDED.expected_bytes,
 reason=EXCLUDED.reason, attempts=0, next_retry_at=clock_timestamp(), lease_until=NULL, last_error='',
 updated_at=GREATEST(clock_timestamp(),task.updated_at+INTERVAL '1 microsecond')
RETURNING updated_at`, t.SlotID, t.BatchID, t.CustomID, t.ObjectKey, t.State, t.ExpectedSHA256, t.ExpectedBytes, t.Reason).Scan(&t.UpdatedAt)
}

// Only interrupted stages need the grace period. Explicit ACKs and cancels
// are already decided, but still take the worker's per-batch Redis lock.
const shanghaiCleanupEligible = `
 (t.state <> 'staged' OR (t.updated_at <= CURRENT_TIMESTAMP - INTERVAL '10 minutes'
   AND NOT EXISTS (SELECT 1 FROM batch_image_jobs j WHERE j.batch_id=t.batch_id
                   AND j.status IN ('submitted','running','indexing'))))`

func (r *batchImageRepository) ClaimShanghaiSlotCleanup(ctx context.Context) (*service.ShanghaiSlotCleanup, error) {
	var t service.ShanghaiSlotCleanup
	err := r.sql.QueryRowContext(ctx, `
WITH due AS (
 SELECT t.slot_id FROM shanghai_slot_cleanup_tasks t
 WHERE t.next_retry_at<=CURRENT_TIMESTAMP
   AND (t.lease_until IS NULL OR t.lease_until<=CURRENT_TIMESTAMP)
   AND `+shanghaiCleanupEligible+`
 ORDER BY t.next_retry_at,t.slot_id LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE shanghai_slot_cleanup_tasks AS t
 SET lease_until=clock_timestamp()+INTERVAL '45 seconds'
 FROM due WHERE t.slot_id=due.slot_id
 RETURNING t.slot_id,t.batch_id,t.custom_id,t.object_key,t.state,t.expected_sha256,
           t.expected_bytes,t.reason,t.attempts,t.updated_at,t.lease_until`).Scan(
		&t.SlotID, &t.BatchID, &t.CustomID, &t.ObjectKey, &t.State, &t.ExpectedSHA256, &t.ExpectedBytes, &t.Reason, &t.Attempts, &t.UpdatedAt, &t.LeaseUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// Revalidate after acquiring the Redis lock: a foreground retry can replace
// the intent while this generation is waiting to acquire the lock.
func (r *batchImageRepository) ShanghaiSlotCleanupCurrent(ctx context.Context, t service.ShanghaiSlotCleanup) (bool, error) {
	var current bool
	err := r.sql.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM shanghai_slot_cleanup_tasks t
 WHERE t.slot_id=$1 AND t.updated_at=$2 AND t.lease_until=$3
 AND t.lease_until>clock_timestamp() AND `+shanghaiCleanupEligible+`)`, t.SlotID, t.UpdatedAt, t.LeaseUntil).Scan(&current)
	return current, err
}

func (r *batchImageRepository) FinishShanghaiSlotCleanup(ctx context.Context, t service.ShanghaiSlotCleanup, failure string, delay time.Duration) error {
	var lease any
	if !t.LeaseUntil.IsZero() {
		lease = t.LeaseUntil
	}
	if failure == "" {
		_, err := r.sql.ExecContext(ctx, `DELETE FROM shanghai_slot_cleanup_tasks
 WHERE slot_id=$1 AND updated_at=$2 AND lease_until IS NOT DISTINCT FROM $3`, t.SlotID, t.UpdatedAt, lease)
		return err
	}
	_, err := r.sql.ExecContext(ctx, `UPDATE shanghai_slot_cleanup_tasks
 SET state=$4, expected_sha256=$5, expected_bytes=$6, reason=$7, attempts=attempts+1,
     next_retry_at=clock_timestamp()+$8*INTERVAL '1 second', lease_until=NULL, last_error=$9,
     updated_at=GREATEST(clock_timestamp(),updated_at+INTERVAL '1 microsecond')
 WHERE slot_id=$1 AND updated_at=$2 AND lease_until IS NOT DISTINCT FROM $3`,
		t.SlotID, t.UpdatedAt, lease, t.State, t.ExpectedSHA256, t.ExpectedBytes, t.Reason, delay.Seconds(), failure)
	return err
}
