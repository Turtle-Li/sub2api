package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *usageBillingRepository) CCVideoJobs() service.CCVideoJobRepository {
	return videoJobLedger{r, ccVideoTable}
}

// Recheck the live group, user override, and eligible accounts in the same
// transaction as the permanent hold. No account secrets leave the projection.
func verifyCCReservation(ctx context.Context, tx *sql.Tx, j service.DurableVideoJob) error {
	var raw []byte
	var row dbent.Group
	if err := tx.QueryRowContext(ctx, `SELECT video_studio_directory_card(g) FROM groups g WHERE id=$1 FOR SHARE`, j.GroupID).Scan(&raw); err != nil {
		return err
	}
	if len(raw) == 0 || json.Unmarshal(raw, &row) != nil {
		return service.ErrCCQuoteChanged
	}
	g := groupEntityToService(&row)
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
	if !service.ValidCCReservation(j, g, factor, accounts[j.GroupID]) {
		return service.ErrCCQuoteChanged
	}
	return nil
}

func (r videoJobLedger) claimCC(ctx context.Context) (*service.DurableVideoJob, error) {
	// A lease is longer than the bounded GET. Overdue submitting rows have no
	// receipt: the worker quarantines them and can never issue a generation POST.
	// Review rows with a confirmed upstream native_id are re-checked periodically
	// within 24h so transient status/archive failures can settle automatically.
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs
 SET next_poll_at=clock_timestamp()+CASE WHEN state='review' THEN INTERVAL '5 minutes' ELSE INTERVAL '25 seconds' END
 WHERE id=(SELECT id FROM cc_video_jobs WHERE next_poll_at<=clock_timestamp() AND
 (state IN ('pending','submitting')
  OR (state='review' AND native_id IS NOT NULL AND review_reason IN ('','receipt_unconfirmed') AND created_at>NOW()-INTERVAL '24 hours')
  OR (state='completed' AND archived_at IS NULL AND created_at>NOW()-INTERVAL '10 hours'))
 ORDER BY next_poll_at,id FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+r.jobColumns()))
}
func (r videoJobLedger) SaveCCDelivery(ctx context.Context, id, kind string, data []byte) error {
	_, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs SET archived_at=NOW(),delivery_type=$2,delivery_bytes=$3,
	cleanup_at=CASE WHEN $2!='studio' THEN created_at+INTERVAL '24 hours'
	                WHEN input_count>0 THEN cleanup_at END
 WHERE id=$1 AND state='completed' AND archived_at IS NULL`, id, kind, data)
	return err
}
func (r videoJobLedger) ReadCCDelivery(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := r.db.QueryRowContext(ctx, `SELECT delivery_bytes FROM cc_video_jobs WHERE id=$1 AND state='completed' AND created_at>NOW()-INTERVAL '24 hours'`, id).Scan(&data)
	return data, err
}
func (r videoJobLedger) ClaimCCCleanup(ctx context.Context) (*service.DurableVideoJob, error) {
	return r.scanJob(r.db.QueryRowContext(ctx, `UPDATE cc_video_jobs SET cleanup_at=NOW()+INTERVAL '5 minutes' WHERE id=(SELECT id FROM cc_video_jobs WHERE cleanup_at<=NOW() ORDER BY cleanup_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+r.jobColumns()))
}
func (r videoJobLedger) FinishCCCleanup(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE cc_video_jobs SET cleanup_at=NULL,delivery_bytes=NULL,input_count=0 WHERE id=$1 AND (archived_at IS NULL OR delivery_type='studio' OR created_at<=NOW()-INTERVAL '24 hours')`, id)
	return err
}

func (r videoJobLedger) CCStudioJob(ctx context.Context, user int64, id string) (service.VideoStudioJob, error) {
	return readStudioRow(r.db.QueryContext(ctx, studioJobSelect+` AND j.id=$2 AND j.api_key_id=0`, user, id))
}
