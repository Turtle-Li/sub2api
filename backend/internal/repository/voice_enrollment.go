package repository

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const occupiedVoice = `deleted_at IS NULL AND status IN ('pending','ready','pending_reconcile')`

func requireOneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("enrollment state changed")
	}
	return err
}
func (r *cliOAuthRepository) VoiceCounts(ctx context.Context, uid int64, ids []int64) (int, map[int64]int, error) {
	counts := map[int64]int{}
	for _, id := range ids {
		counts[id] = 0
	}
	used := 0
	if uid > 0 {
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM user_custom_voices WHERE user_id=$1 AND `+occupiedVoice, uid).Scan(&used); err != nil {
			return 0, nil, err
		}
	}
	if len(ids) == 0 {
		return used, counts, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT account_id,count(*) FROM user_custom_voices WHERE account_id=ANY($1) AND `+occupiedVoice+` GROUP BY account_id`, pq.Array(ids))
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return 0, nil, err
		}
		counts[id] = n
	}
	return used, counts, rows.Err()
}

// User first, then account IDs in ascending order. Separate count statements
// after locking take fresh snapshots of the preceding transaction's inserts.
func (r *cliOAuthRepository) ReserveVoice(ctx context.Context, v service.VoiceSlot) (int64, error) {
	if v.UserID <= 0 || v.LedgerID <= 0 || v.Operation == "" || v.PublicID == "" {
		return 0, errors.New("invalid voice reservation")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var sufficient bool
	err = tx.QueryRowContext(ctx, `SELECT balance>0 AND balance>=$2 FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR UPDATE`, v.UserID, v.SettlementCost).Scan(&sufficient)
	if err != nil {
		return 0, err
	}
	if !sufficient {
		return 0, service.ErrInsufficientBalance
	}
	var minute, day, used int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE created_at>now()-interval '1 minute'), count(*) FROM cli_idempotency_keys WHERE operation='voice:enroll' AND user_id=$1 AND created_at>now()-interval '1 day'`, v.UserID).Scan(&minute, &day)
	if err != nil {
		return 0, err
	}
	if minute > 2 || day > 10 {
		return 0, service.ErrVoiceRate
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM user_custom_voices WHERE user_id=$1 AND `+occupiedVoice, v.UserID).Scan(&used); err != nil {
		return 0, err
	}
	if used >= v.MaxCustomVoices {
		return 0, service.ErrVoiceQuota
	}
	ids := slices.Clone(v.EligibleIDs)
	slices.Sort(ids)
	rows, err := tx.QueryContext(ctx, `SELECT id FROM accounts WHERE id=ANY($1) AND status='active' AND schedulable AND deleted_at IS NULL AND (NOT auto_pause_on_expired OR expires_at IS NULL OR expires_at>now()) AND (overload_until IS NULL OR overload_until<=now()) AND (rate_limit_reset_at IS NULL OR rate_limit_reset_at<=now()) AND (temp_unschedulable_until IS NULL OR temp_unschedulable_until<=now()) ORDER BY id FOR UPDATE`, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	var locked []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		locked = append(locked, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return 0, err
	}
	var account int64
	var platform string
	err = tx.QueryRowContext(ctx, `SELECT a.id,a.platform FROM accounts a LEFT JOIN user_custom_voices v ON v.account_id=a.id AND v.deleted_at IS NULL AND v.status IN ('pending','ready','pending_reconcile') WHERE a.id=ANY($1) GROUP BY a.id HAVING count(v.id)<$2 ORDER BY count(v.id),a.id LIMIT 1`, pq.Array(locked), min(service.VoiceAccountHardLimit, v.Wallet.AccountVoiceSoftLimit)).Scan(&account, &platform)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrVoiceCapacity
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_custom_voices(public_id,user_id,api_key_id,group_id,account_id,provider,platform,target_model,preferred_name,language,upstream_voice_id,status,enrollment_operation_id,enrollment_cost,enrollment_currency) VALUES($1,$2,$3,$4,$5,'dashscope',$6,$7,$8,$9,'','pending',$10,$11,$12)`, v.PublicID, v.UserID, v.LedgerID, v.Wallet.GroupID, account, platform, v.Model, v.Name, v.Language, v.Operation, v.Wallet.VoiceEnrollmentPrice, v.Wallet.VoiceEnrollmentCurrency)
	if err != nil {
		return 0, err
	}
	return account, tx.Commit()
}
func (r *cliOAuthRepository) TransitionVoice(ctx context.Context, user int64, op, from, to, upstream string) error {
	allowed := from == "pending" && (to == "failed" || to == "pending_reconcile") || from == "pending_reconcile" && to == "ready" && upstream != ""
	if !allowed {
		return errors.New("invalid enrollment transition")
	}
	res, err := r.db.ExecContext(ctx, `UPDATE user_custom_voices SET status=$4,upstream_voice_id=$5,updated_at=now(),deleted_at=CASE WHEN $4::varchar='failed' THEN now() ELSE NULL END WHERE user_id=$1 AND enrollment_operation_id=$2 AND status=$3 AND deleted_at IS NULL`, user, op, from, to, upstream)
	return requireOneRow(res, err)
}
func (r *cliOAuthRepository) DisableVoice(ctx context.Context, user int64, public string, erased bool) error {
	return disableBoundVoice(ctx, r.db, user, public, erased)
}
func (r *customVoiceRepository) DisableVoice(ctx context.Context, user int64, public string, erased bool) error {
	return disableBoundVoice(ctx, r.sql, user, public, erased)
}
func disableBoundVoice(ctx context.Context, db customVoiceSQLExecutor, user int64, public string, erased bool) error {
	state := "disabled_locally"
	if erased {
		state = "deleted"
	}
	res, err := db.ExecContext(ctx, `UPDATE user_custom_voices SET status=$3,deleted_at=now(),updated_at=now() WHERE user_id=$1 AND public_id=$2 AND status='ready' AND deleted_at IS NULL`, user, public, state)
	return requireOneRow(res, err)
}
