package service

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var rewardBucketKey = regexp.MustCompile(`^[0-9]{4}-W(0[1-9]|[1-4][0-9]|5[0-3])$`)
var errRewardBucketNotFound = infraerrors.New(404, "BONUS_BUCKET_NOT_FOUND", "Bonus credit bucket not found")

type RewardPage struct{ Page, Size int }

func (p RewardPage) valid() bool {
	return p.Page >= 1 && p.Page <= 1000000 && p.Size >= 1 && p.Size <= 100
}
func (p RewardPage) offset() int { return (p.Page - 1) * p.Size }
func (p RewardPage) result(items any, total int64) RewardData {
	return RewardData{"items": items, "total": total, "page": p.Page, "page_size": p.Size}
}

func (s *RewardsService) Credits(ctx context.Context, uid int64, page RewardPage, event string) (RewardData, error) {
	return s.rewardCredits(ctx, uid, page, event, false)
}

func (s *RewardsService) ExtCredits(ctx context.Context, uid int64, page RewardPage, event string) (RewardData, error) {
	return s.rewardCredits(ctx, uid, page, event, true)
}

func (s *RewardsService) rewardCredits(ctx context.Context, uid int64, page RewardPage, event string, internal bool) (RewardData, error) {
	if !page.valid() || (event != "" && event != "grant" && event != "expired" && event != "revoked") {
		return nil, rewardInvalid("Invalid credit ledger filters")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	const where = ` FROM bonus_credit_ledger WHERE user_id=$1 AND ($2='' OR event_type=$2)`
	var total int64
	if err = tx.QueryRowContext(ctx, `SELECT count(*)`+where, uid, event).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,notes,created_at`+where+` ORDER BY created_at DESC,id DESC LIMIT $3 OFFSET $4`, uid, event, page.Size, page.offset())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]RewardData, 0)
	for rows.Next() {
		var id, bucket int64
		var key, event, source, ref, notes string
		var amount float64
		var expiry, at time.Time
		if err = rows.Scan(&id, &bucket, &key, &event, &source, &ref, &amount, &expiry, &notes, &at); err != nil {
			return nil, err
		}
		items = append(items, RewardData{"id": id, "bucket_id": bucket, "bucket_key": key, "event_type": event, "source_type": source, "source_ref": ref, "amount": amount, "expires_at": expiry, "notes": extGrantPublicNotes(notes), "created_at": at})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	retentionDays := 30
	if snap := s.extPolicy.Load(); internal && snap != nil && s.RewardsModuleState() == "ext" {
		retentionDays = snap.policy.LedgerRetentionDays
	} else if cfgView, cfgErr := loadRewardConfig(ctx, tx, false); cfgErr == nil {
		retentionDays = cfgView.Config.effectiveLedgerRetentionDays()
	}
	res := page.result(items, total)
	if internal {
		buckets, err := bonusbalance.Active(ctx, tx, uid)
		if err != nil {
			return nil, err
		}
		var reserved float64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(reserved_amount),0) FROM bonus_balance_buckets WHERE user_id=$1 AND status='active' AND expires_at>NOW()`, uid).Scan(&reserved); err != nil {
			return nil, err
		}
		active := make([]RewardData, 0, len(buckets))
		for _, b := range buckets {
			active = append(active, RewardData{"id": b.ID, "bucket_key": b.Key, "granted_amount": rewardAmount(b.Granted), "consumed_amount": rewardAmount(b.Consumed), "remaining_amount": rewardAmount(b.Remaining), "expires_at": b.Expires, "status": "active"})
		}
		res = RewardData{"active_buckets": active, "total_remaining": rewardAmount(bonusbalance.Sum(buckets)), "reserved_total": reserved, "ledger_items": items, "ledger_total": total, "page": page.Page, "page_size": page.Size}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	res["retention_days"] = retentionDays
	return res, nil
}

func (s *RewardsService) Stats(ctx context.Context) (RewardData, error) {
	v, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	date := rewardDates(s.now(), v.Config)
	var issued, pool, expired float64
	var users, checkins, draws, exchanges, claims int64
	err = s.db.QueryRowContext(ctx, `SELECT
 (SELECT COALESCE(SUM(amount),0) FROM bonus_credit_ledger WHERE event_type='grant' AND created_at >=$1 AND created_at <$2),
 b.total,b.users,
 (SELECT COALESCE(SUM(-amount),0) FROM bonus_credit_ledger WHERE event_type='expired' AND created_at>=NOW()-INTERVAL '7 days'),
 (SELECT count(*) FROM user_checkin_records WHERE checkin_date=$3::date),a.draws,a.exchanges,a.claims
 FROM (SELECT COALESCE(SUM(remaining_amount),0) total,COUNT(DISTINCT user_id) users FROM bonus_balance_buckets b JOIN users u ON u.id=b.user_id WHERE b.status='active' AND b.remaining_amount>0 AND b.expires_at>NOW() AND u.deleted_at IS NULL) b,
 (SELECT COUNT(*) FILTER(WHERE activity_type='lottery_draw') draws,COUNT(*) FILTER(WHERE activity_type='farm_exchange') exchanges,COUNT(*) FILTER(WHERE activity_type='minigame_claim') claims FROM reward_activity_logs WHERE activity_date=$3::date) a`, date.day, date.day.AddDate(0, 0, 1), date.date).Scan(&issued, &pool, &users, &expired, &checkins, &draws, &exchanges, &claims)
	if err != nil {
		return nil, err
	}
	return RewardData{"today_date": date.date, "today_issued_credit": issued, "daily_global_credit_budget": v.Config.AntiAbuse.DailyGlobalCreditBudget, "active_bonus_pool_total": pool, "active_bonus_user_count": users, "expired_last_7d_credit": expired, "today_checkin_count": checkins, "today_lottery_draws": draws, "today_farm_exchanges": exchanges, "today_minigame_claims": claims}, nil
}

func (s *RewardsService) ExtCoreStats(ctx context.Context) (RewardData, error) {
	// The old config is only a display fallback for the retained stats page.
	// Never let a retired legacy rewards table stop Core wallet stats.
	v, _ := loadRewardConfig(ctx, s.db, false)
	if p := s.extPolicy.Load(); p != nil {
		v.Config.Timezone = p.policy.Timezone
	}
	date := rewardDates(s.now(), v.Config)
	var issued, pool, expired float64
	var users int64
	err := s.db.QueryRowContext(ctx, `SELECT
 (SELECT COALESCE(SUM(amount),0) FROM bonus_credit_ledger WHERE event_type='grant' AND created_at >=$1 AND created_at <$2),
 COALESCE(SUM(remaining_amount),0),COUNT(DISTINCT user_id),
 (SELECT COALESCE(SUM(-amount),0) FROM bonus_credit_ledger WHERE event_type='expired' AND created_at>=NOW()-INTERVAL '7 days')
 FROM bonus_balance_buckets b JOIN users u ON u.id=b.user_id WHERE b.status='active' AND b.remaining_amount>0 AND b.expires_at>NOW() AND u.deleted_at IS NULL`, date.day, date.day.AddDate(0, 0, 1)).Scan(&issued, &pool, &users, &expired)
	if err != nil {
		return nil, err
	}
	return RewardData{"today_date": date.date, "today_issued_credit": issued, "daily_global_credit_budget": v.Config.AntiAbuse.DailyGlobalCreditBudget,
		"active_bonus_pool_total": pool, "active_bonus_user_count": users, "expired_last_7d_credit": expired,
		"today_checkin_count": 0, "today_lottery_draws": 0, "today_farm_exchanges": 0, "today_minigame_claims": 0}, nil
}

const selectRewardBucket = `SELECT b.id,b.user_id,u.email,u.username,b.bucket_key,b.granted_amount,b.consumed_amount,b.expired_amount,b.revoked_amount,b.remaining_amount,b.expires_at,b.status,b.created_at,b.updated_at`
const rewardBucketTables = ` FROM bonus_balance_buckets b JOIN users u ON u.id=b.user_id`

type rewardScanner interface{ Scan(...any) error }

func scanRewardBucket(r rewardScanner) (RewardData, error) {
	var id, uid int64
	var email, user, key, status string
	var granted, consumed, expired, revoked, remaining float64
	var expiry, created, updated time.Time
	if err := r.Scan(&id, &uid, &email, &user, &key, &granted, &consumed, &expired, &revoked, &remaining, &expiry, &status, &created, &updated); err != nil {
		return nil, err
	}
	return RewardData{"id": id, "user_id": uid, "user_email": email, "username": user, "bucket_key": key, "granted_amount": granted, "consumed_amount": consumed, "expired_amount": expired, "revoked_amount": revoked, "remaining_amount": remaining, "expires_at": expiry, "status": status, "created_at": created, "updated_at": updated}, nil
}

type RewardBucketFilter struct {
	UserID                   int64
	Email, Status, BucketKey string
}

func (s *RewardsService) Buckets(ctx context.Context, page RewardPage, filter RewardBucketFilter) (RewardData, error) {
	if !page.valid() || filter.UserID < 0 || len(filter.Email) > 255 || (filter.BucketKey != "" && !rewardBucketKey.MatchString(filter.BucketKey)) {
		return nil, rewardInvalid("Invalid bonus bucket filters")
	}
	switch filter.Status {
	case "", "active", "consumed", "expired", "revoked":
	default:
		return nil, rewardInvalid("Invalid bonus bucket status")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	const where = rewardBucketTables + ` WHERE ($1::bigint=0 OR b.user_id=$1) AND ($2='' OR strpos(lower(u.email),lower($2))>0) AND ($3='' OR b.status=$3) AND ($4='' OR b.bucket_key=$4)`
	params := []any{filter.UserID, strings.TrimSpace(filter.Email), filter.Status, filter.BucketKey}
	var total int64
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*)`+where, params...).Scan(&total); err != nil {
		return nil, err
	}
	params = append(params, page.Size, page.offset())
	rows, err := tx.QueryContext(ctx, selectRewardBucket+where+` ORDER BY b.id DESC LIMIT $5 OFFSET $6`, params...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]RewardData, 0)
	for rows.Next() {
		b, err := scanRewardBucket(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, b)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return page.result(items, total), nil
}

func (s *RewardsService) AdminGrant(ctx context.Context, actor, uid int64, amount float64, notes, ref string) (RewardData, error) {
	notes = strings.TrimSpace(notes)
	ref = strings.TrimSpace(ref)
	if uid < 1 || !rewardMoney(amount) || amount <= 0 || utf8.RuneCountInString(notes) > 200 {
		return nil, rewardInvalid("A valid user, positive credit amount, and at most 200 characters of notes are required")
	}
	if utf8.RuneCountInString(ref) > 128 || strings.ContainsRune(ref, 0) {
		return nil, rewardInvalid("Idempotency key must be at most 128 characters and must not contain NUL")
	}
	if ref == "" {
		ref = uuid.NewString()
	}
	return s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		var bucketID int64
		var same bool
		err := t.QueryRowContext(ctx, `SELECT bucket_id, amount=$3::numeric AND notes=$4 FROM bonus_credit_ledger
WHERE user_id=$1 AND source_ref=$2 AND source_type='admin_grant' AND event_type='grant'`, uid, ref, rewardDecimal(amount), notes).Scan(&bucketID, &same)
		if err == nil {
			if !same {
				return nil, rewardConflict("IDEMPOTENCY_KEY_CONFLICT", "Idempotency key was already used for a different grant")
			}
			return scanRewardBucket(t.QueryRowContext(ctx, selectRewardBucket+rewardBucketTables+` WHERE b.id=$1`, bucketID))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		_, b, _, err := t.grant(ctx, rewardDecimal(amount), "admin_grant", ref, notes, actor, true)
		if err != nil {
			return nil, err
		}
		return scanRewardBucket(t.QueryRowContext(ctx, selectRewardBucket+rewardBucketTables+` WHERE b.id=$1`, b.ID))
	})
}

func (s *RewardsService) RevokeBucket(ctx context.Context, actor, id int64, reason string) (RewardData, error) {
	reason = strings.TrimSpace(reason)
	if id < 1 || reason == "" || utf8.RuneCountInString(reason) > 200 {
		return nil, rewardInvalid("A reason of 1–200 characters is required")
	}
	var uid int64
	// This lookup is deliberately unlocked; every mutation takes the user lock
	// first, then re-checks the bucket among the already lock-ordered live rows.
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM bonus_balance_buckets WHERE id=$1`, id).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRewardBucketNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		live, _, err := bonusbalance.ExpireLocked(ctx, t.Tx, t.uid, t.date.now)
		if err != nil {
			return nil, err
		}
		for _, b := range live {
			if b.ID == id {
				if err = bonusbalance.RevokeLocked(ctx, t.Tx, uid, b, t.date.now, reason, actor); err != nil {
					return nil, err
				}
				if err = bonusbalance.SyncLocked(ctx, t.Tx, uid, bonusbalance.Sum(live).Sub(b.Remaining)); err != nil {
					return nil, err
				}
				t.bonusChanged = true
				return scanRewardBucket(t.QueryRowContext(ctx, selectRewardBucket+rewardBucketTables+` WHERE b.id=$1`, id))
			}
		}
		return nil, rewardConflict("BUCKET_NOT_ACTIVE", "Only active bonus credit can be revoked")
	})
}
