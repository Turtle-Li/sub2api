package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.CLIPaidStore = (*cliOAuthRepository)(nil)
var _ service.CLIResourceStatusReader = (*cliOAuthRepository)(nil)

// Never reclaim an expired row automatically: loss of a receipt cannot prove
// non-acceptance. A separate SELECT gets a fresh READ COMMITTED snapshot even
// when the INSERT waited on a concurrent uncommitted claimant.
func (r *cliOAuthRepository) ClaimCLI(ctx context.Context, k service.CLIPaidKey, resource string) (v service.CLIPaidReceipt, owned bool, err error) {
	if k.Operation == service.WebVoiceEnrollOperation {
		return r.claimWebVoice(ctx, k, resource)
	}
	args := []any{k.UserID, k.GrantID, k.Operation, k.KeyHash}
	res, err := r.db.ExecContext(ctx, `INSERT INTO cli_idempotency_keys(user_id,grant_id,operation,key_hash,request_hash,status,resource_id) VALUES($1,$2,$3,$4,$5,'in_progress',$6) ON CONFLICT DO NOTHING`, append(args, k.RequestHash, resource)...)
	if err != nil {
		return v, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 1 {
		return v, n == 1, err
	}
	err = r.db.QueryRowContext(ctx, `SELECT request_hash,status,resource_id,response_status,response_body FROM cli_idempotency_keys WHERE user_id=$1 AND grant_id=$2 AND operation=$3 AND key_hash=$4`, args...).Scan(&v.RequestHash, &v.State, &v.Resource, &v.Code, (*[]byte)(&v.Body))
	// A crash after downstream admission but before FinishCLI leaves the image
	// receipt discoverable through its own owner-scoped durable key.
	if err == nil && k.Operation == "image:create" && v.RequestHash == k.RequestHash && v.Resource == "" && (v.State == "in_progress" || v.State == "pending_reconcile") {
		err = r.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT batch_id FROM batch_image_jobs WHERE user_id=$1 AND api_key_id=$2 AND entry_group_id IS NULL AND idempotency_key=$3 LIMIT 1),'')`, k.UserID, service.ImageStudioWalletOwnerSlot, k.OperationID()).Scan(&v.Resource)
	}
	if err == nil && k.Operation == "bgm:generate" && v.RequestHash == k.RequestHash && v.Resource == "" && (v.State == "in_progress" || v.State == "pending_reconcile") {
		err = r.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT asset_id::text FROM canvas_bgm_jobs WHERE user_id=$1 AND request_id=$2),'')`, k.UserID, "cli-bgm:"+k.OperationID()).Scan(&v.Resource)
	}
	return v, false, err
}
func (r *cliOAuthRepository) FinishCLI(ctx context.Context, k service.CLIPaidKey, v service.CLIPaidReceipt) error {
	if k.Operation == service.WebVoiceEnrollOperation {
		return r.finishWebVoice(ctx, k, v)
	}
	result, err := r.db.ExecContext(ctx, `UPDATE cli_idempotency_keys SET status=$6,resource_id=$7,response_status=$8,response_body=$9::jsonb,updated_at=NOW() WHERE user_id=$1 AND grant_id=$2 AND operation=$3 AND key_hash=$4 AND request_hash=$5 AND status='in_progress'`, k.UserID, k.GrantID, k.Operation, k.KeyHash, k.RequestHash, v.State, v.Resource, v.Code, string(v.Body))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("CLI claim not owned")
	}
	return err
}

// CLIResourceStatus binds a video to the original request fingerprint, not
// just its client-supplied UUID. Images use the grant-scoped downstream key.
func (r *cliOAuthRepository) CLIResourceStatus(ctx context.Context, k service.CLIPaidKey, resource string) (string, bool, error) {
	var status string
	switch k.Operation {
	case "video:create":
		// Mirror VideoStudioJob.Visible's hold check. A missing wallet charge
		// is unresolved even when the provider reports completion.
		var review bool
		err := r.db.QueryRowContext(ctx, `SELECT state, billing_review OR (state='completed' AND charged_amount IS NULL)
 FROM video_studio_jobs WHERE user_id=$1 AND api_key_id=$2 AND id=$3 AND fingerprint=$4`,
			k.UserID, service.VideoStudioWalletSlot, resource, k.RequestHash).Scan(&status, &review)
		return status, review, err
	case "image:create":
		err := r.db.QueryRowContext(ctx, `SELECT status FROM batch_image_jobs
 WHERE user_id=$1 AND api_key_id=$2 AND entry_group_id IS NULL AND batch_id=$3 AND idempotency_key=$4`,
			k.UserID, service.ImageStudioWalletOwnerSlot, resource, k.OperationID()).Scan(&status)
		return service.PublicBatchImageStatus(status), false, err
	default:
		return "", false, sql.ErrNoRows
	}
}

// ReconcileCLI can fill a missing resource discovered by ClaimCLI but never
// replace a bound one. Only one replay can win; terminal receipts are immutable.
func (r *cliOAuthRepository) ReconcileCLI(ctx context.Context, k service.CLIPaidKey, v service.CLIPaidReceipt) (bool, error) {
	if (v.State != "completed" && v.State != "failed") || v.Resource == "" || v.Code < 200 || v.Code >= 600 || !json.Valid(v.Body) {
		return false, errors.New("invalid CLI reconciliation receipt")
	}
	res, err := r.db.ExecContext(ctx, `UPDATE cli_idempotency_keys
 SET status=$1,resource_id=$2,response_status=$3,response_body=$4,updated_at=CURRENT_TIMESTAMP
 WHERE user_id=$5 AND grant_id=$6 AND operation=$7 AND key_hash=$8 AND request_hash=$9
 AND status='pending_reconcile' AND (resource_id='' OR resource_id=$2)`,
		v.State, v.Resource, v.Code, string(v.Body), k.UserID, k.GrantID, k.Operation, k.KeyHash, k.RequestHash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// CompactExpiredCLIIdempotencyPayloads keeps the permanent claim and a valid
// JSON receipt. A NULL body would look like a pending operation to audio and
// director replays. Never reclaim keys, even when the original payload expires.
func (r *cliOAuthRepository) CompactExpiredCLIIdempotencyPayloads(ctx context.Context, olderThan time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 || olderThan.IsZero() {
		return 0, nil
	}
	res, err := r.db.ExecContext(ctx, `WITH expired AS (
		SELECT user_id, grant_id, operation, key_hash
		FROM cli_idempotency_keys
		WHERE expires_at < $1 AND expires_at < CURRENT_TIMESTAMP
			AND status IN ('completed', 'failed')
			AND response_body IS NOT NULL AND pg_column_size(response_body) >= 4096
		ORDER BY expires_at LIMIT $2 FOR UPDATE SKIP LOCKED
	)
	UPDATE cli_idempotency_keys AS k
	SET response_body = jsonb_build_object('payload_compacted', true, 'status', k.status, 'resource_id', k.resource_id)
	FROM expired e
	WHERE (k.user_id, k.grant_id, k.operation, k.key_hash) = (e.user_id, e.grant_id, e.operation, e.key_hash)`,
		olderThan.UTC(), min(batchSize, 1000))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// balance already excludes active holds. Ignore expired bonus buckets even
// when the expirer has not updated the denormalized user total yet.
func (r *cliOAuthRepository) CanFundCLI(ctx context.Context, user int64, amount float64, bonus bool) (bool, error) {
	var ok bool
	err := r.db.QueryRowContext(ctx, `SELECT balance + CASE WHEN $3 THEN COALESCE((SELECT SUM(remaining_amount) FROM bonus_balance_buckets WHERE user_id=u.id AND status='active' AND expires_at>NOW() AND remaining_amount>0),0) ELSE 0 END >= $2::numeric FROM users u WHERE id=$1`, user, amount, bonus).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ok, err
}
