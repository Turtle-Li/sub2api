package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Never reclaim an expired row automatically: loss of a receipt cannot prove
// non-acceptance. A separate SELECT gets a fresh READ COMMITTED snapshot even
// when the INSERT waited on a concurrent uncommitted claimant.
func (r *cliOAuthRepository) ClaimCLI(ctx context.Context, k service.CLIPaidKey, resource string) (v service.CLIPaidReceipt, owned bool, err error) {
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
