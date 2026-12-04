package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

const ExtBonusGrantPath = "/internal/v1/wallet/bonus-credits/grant"
const extGrantReceiptPrefix = "sub2-ext-grant-v1:"

var extGrantKey = regexp.MustCompile(`^[A-Za-z0-9:._-]{1,128}$`)
var extGrantSource = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
var errExtClosedBucket = infraerrors.Conflict("BUCKET_CLOSED", "The bonus credit bucket is closed")
var errExtBalanceCap = infraerrors.Conflict("BONUS_BALANCE_CAP_REACHED", "The active bonus balance cap has been reached")

type ExtBonusGrantRequest struct {
	UserID     int64               `json:"user_id"`
	CapPolicy  string              `json:"cap_policy"`
	MaxBalance float64             `json:"max_balance"`
	Items      []ExtBonusGrantItem `json:"items"`
}

type ExtBonusGrantItem struct {
	ItemKey     string    `json:"item_key"`
	SourceType  string    `json:"source_type"`
	SourceRef   string    `json:"source_ref"`
	Amount      float64   `json:"amount"`
	BucketKey   string    `json:"bucket_key"`
	ExpiresAt   time.Time `json:"expires_at"`
	Description string    `json:"description"`
}

type ExtBonusGrantOutcome struct {
	ItemKey   string    `json:"item_key"`
	Requested float64   `json:"requested"`
	Granted   float64   `json:"granted"`
	Clipped   bool      `json:"clipped"`
	BucketKey string    `json:"bucket_key"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ExtBonusGrantResponse struct {
	Items                  []ExtBonusGrantOutcome `json:"items"`
	ActiveTotal            float64                `json:"active_total"`
	ReservedTotal          float64                `json:"reserved_total"`
	CurrentBucketKey       string                 `json:"current_bucket_key"`
	CurrentBucketExpiresAt time.Time              `json:"current_bucket_expires_at"`
}

func (r *ExtBonusGrantRequest) normalize() error {
	// Zero (including omitted) is a zero cap, not unlimited. Core rewards
	// count both spendable and reserved bonus credits against this cap.
	if r.UserID <= 0 || (r.CapPolicy != "clip" && r.CapPolicy != "reject") || !rewardMoney(r.MaxBalance) || len(r.Items) == 0 || len(r.Items) > 16 {
		return rewardInvalid("Invalid bonus grant")
	}
	keys, refs := map[string]bool{}, map[[2]string]bool{}
	for i := range r.Items {
		item := &r.Items[i]
		ref := [2]string{item.SourceType, item.SourceRef}
		if !extGrantKey.MatchString(item.ItemKey) || keys[item.ItemKey] || !extGrantSource.MatchString(item.SourceType) || !extGrantKey.MatchString(item.SourceRef) || refs[ref] || item.Amount <= 0 || !rewardMoney(item.Amount) || !rewardBucketKey.MatchString(item.BucketKey) || item.ExpiresAt.IsZero() || utf8.RuneCountInString(item.Description) > 90 || strings.ContainsRune(item.Description, 0) {
			return rewardInvalid("Invalid or duplicate bonus grant item")
		}
		item.ExpiresAt = item.ExpiresAt.UTC().Truncate(time.Microsecond)
		keys[item.ItemKey], refs[ref] = true, true
	}
	return nil
}

func (s *RewardsService) GrantExtBonus(ctx context.Context, caller, key string, req ExtBonusGrantRequest) (any, error) {
	if !extGrantKey.MatchString(key) {
		return nil, infraerrors.BadRequest("IDEMPOTENCY_KEY_INVALID", "A valid Idempotency-Key is required")
	}
	if err := req.normalize(); err != nil {
		return nil, err
	}
	coordinator := s.idempotency
	if coordinator == nil {
		return nil, ErrIdempotencyStoreUnavail
	}
	scope := "internal:bonus_grant:" + caller
	fingerprint, err := BuildIdempotencyFingerprint("POST", ExtBonusGrantPath, caller, req)
	if err != nil {
		return nil, err
	}
	var pending *extBonusGrantCommit
	defer func() {
		if pending != nil {
			_ = pending.tx.Rollback()
		}
	}()
	result, err := coordinator.Execute(ctx, IdempotencyExecuteOptions{
		Scope: scope, ActorScope: caller, Method: "POST", Route: ExtBonusGrantPath, IdempotencyKey: key,
		Payload: req, TTL: 168 * time.Hour, RequireKey: true, RequireFencedFinalizer: true,
	}, func(ctx context.Context) (any, error) {
		mut, err := s.prepareExtBonus(ctx, req, fingerprint)
		if err != nil {
			return nil, err
		}
		pending = mut
		return mut, nil
	})
	if err != nil {
		if errors.Is(err, ErrIdempotencyKeyConflict) {
			s.extMetrics.conflict(scope)
		}
		return nil, err
	}
	// A replay also repairs the cache fence if the original caller lost the
	// commit acknowledgement or the process stopped before invalidation.
	if result.Replayed || (pending != nil && pending.changed) {
		s.invalidate(req.UserID)
	}
	return result.Data, nil
}

type extBonusGrantCommit struct {
	tx       *sql.Tx
	response ExtBonusGrantResponse
	changed  bool
}

func (m *extBonusGrantCommit) IdempotencyResponseData() any { return m.response }

func (m *extBonusGrantCommit) FinalizeIdempotencySuccess(ctx context.Context, claim IdempotencyExecutionClaim, status int, _ string, expires time.Time) error {
	// This bounded, nonsensitive response must be stored exactly; a process's
	// generic idempotency log redaction/size limit must not corrupt the replay.
	body, err := json.Marshal(m.response)
	if err != nil {
		return ErrIdempotencyStoreUnavail.WithCause(err)
	}
	res, err := m.tx.ExecContext(ctx, `UPDATE idempotency_records SET status=$2,response_status=$3,response_body=$4,
 error_reason=NULL,locked_until=NULL,expires_at=$5,updated_at=NOW()
 WHERE id=$1 AND status=$6 AND request_fingerprint=$7 AND locked_until=$8 AND expires_at=$9`,
		claim.ID, IdempotencyStatusSucceeded, status, string(body), expires, IdempotencyStatusProcessing,
		claim.RequestFingerprint, claim.LockedUntil, claim.ExpiresAt)
	if err != nil {
		return ErrIdempotencyStoreUnavail.WithCause(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return ErrIdempotencyStoreUnavail.WithCause(err)
	} else if n != 1 {
		return ErrIdempotencyInProgress
	}
	if err := m.tx.Commit(); err != nil {
		return ErrIdempotencyStoreUnavail.WithCause(err)
	}
	return nil
}

func (s *RewardsService) prepareExtBonus(ctx context.Context, req ExtBonusGrantRequest, fingerprint string) (*extBonusGrantCommit, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	transfer := false
	defer func() {
		if !transfer {
			_ = tx.Rollback()
		}
	}()
	if _, err := bonusbalance.LockUser(ctx, tx, req.UserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, infraerrors.NotFound("USER_NOT_FOUND", "User not found")
		}
		return nil, err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	buckets, expired, err := bonusbalance.ExpireLocked(ctx, tx, req.UserID, now)
	if err != nil {
		return nil, err
	}
	active, reserved := bonusbalance.Sum(buckets), sumExtReserved(buckets)
	out, found, err := lookupExtGrant(ctx, tx, req, fingerprint)
	if err != nil {
		return nil, err
	}
	if !found {
		// Roll back every item, not only the failed insert, on a late ledger
		// collision. This also clears PostgreSQL's aborted transaction state.
		if _, err := tx.ExecContext(ctx, "SAVEPOINT ext_bonus_grants"); err != nil {
			return nil, err
		}
		out, active, err = applyExtGrant(ctx, tx, req, fingerprint, active, reserved, now)
		if isExtGrantCollision(err) {
			if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT ext_bonus_grants"); err != nil {
				return nil, err
			}
			active = bonusbalance.Sum(buckets)
			out, found, err = lookupExtGrant(ctx, tx, req, fingerprint)
			if err == nil && !found {
				err = ErrIdempotencyKeyConflict
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if err := bonusbalance.SyncLocked(ctx, tx, req.UserID, active); err != nil {
		return nil, err
	}
	last := out[len(out)-1]
	transfer = true
	return &extBonusGrantCommit{tx: tx, changed: expired || !found, response: ExtBonusGrantResponse{
		Items: out, ActiveTotal: rewardAmount(active), ReservedTotal: rewardAmount(reserved),
		CurrentBucketKey: last.BucketKey, CurrentBucketExpiresAt: last.ExpiresAt,
	}}, nil
}

func sumExtReserved(buckets []bonusbalance.Bucket) decimal.Decimal {
	reserved := decimal.Zero
	for _, bucket := range buckets {
		reserved = reserved.Add(bucket.Reserved)
	}
	return reserved
}

func extBucket(ctx context.Context, tx *sql.Tx, uid int64, item ExtBonusGrantItem) (time.Time, string, error) {
	expires := item.ExpiresAt
	var status string
	err := tx.QueryRowContext(ctx, `SELECT expires_at,status FROM bonus_balance_buckets WHERE user_id=$1 AND bucket_key=$2`, uid, item.BucketKey).Scan(&expires, &status)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return expires.UTC(), status, err
}

func applyExtGrant(ctx context.Context, tx *sql.Tx, req ExtBonusGrantRequest, fingerprint string, active, reserved decimal.Decimal, now time.Time) ([]ExtBonusGrantOutcome, decimal.Decimal, error) {
	out := make([]ExtBonusGrantOutcome, len(req.Items))
	cap := rewardDecimal(req.MaxBalance)
	var mask uint16
	for i, item := range req.Items {
		expiry, status, err := extBucket(ctx, tx, req.UserID, item)
		if err != nil {
			return nil, active, err
		}
		// Consumed/revoked are reopenable in the native GrantLocked protocol.
		if !item.ExpiresAt.After(now) || !expiry.After(now) || (status != "" && status != "active" && status != "consumed" && status != "revoked") {
			return nil, active, errExtClosedBucket
		}
		want := rewardDecimal(item.Amount)
		room := decimal.Max(decimal.Zero, cap.Sub(active).Sub(reserved))
		if req.CapPolicy == "reject" && (want.GreaterThan(room) || room.IsZero()) {
			return nil, active, errExtBalanceCap
		}
		grant := decimal.Min(want, room)
		if grant.IsPositive() {
			bucket, err := bonusbalance.GrantLocked(ctx, tx, req.UserID, item.BucketKey, expiry, now, grant, item.SourceType, item.SourceRef, item.Description, nil)
			if errors.Is(err, sql.ErrNoRows) {
				err = errExtClosedBucket
			}
			if err != nil {
				return nil, active, err
			}
			expiry = bucket.Expires.UTC()
			active = active.Add(grant)
			mask |= 1 << i
		}
		out[i] = ExtBonusGrantOutcome{item.ItemKey, rewardAmount(want), rewardAmount(grant), grant.LessThan(want), item.BucketKey, expiry}
	}
	for i, item := range req.Items {
		if mask&(1<<i) == 0 {
			continue
		}
		amount := rewardDecimal(out[i].Granted).String()
		notes := fmt.Sprintf("%s%s:%04x:%s\n%s", extGrantReceiptPrefix, fingerprint, mask, amount, item.Description)
		if _, err := tx.ExecContext(ctx, `UPDATE bonus_credit_ledger SET notes=$4 WHERE user_id=$1 AND event_type='grant' AND source_type=$2 AND source_ref=$3`, req.UserID, item.SourceType, item.SourceRef, notes); err != nil {
			return nil, active, err
		}
	}
	return out, active, nil
}

func isExtGrantCollision(err error) bool {
	var pg *pq.Error
	return errors.As(err, &pg) && pg.Code == "23505" && pg.Constraint == "bonus_credit_ledger_unique_grant_idx"
}

func lookupExtGrant(ctx context.Context, tx *sql.Tx, req ExtBonusGrantRequest, fingerprint string) ([]ExtBonusGrantOutcome, bool, error) {
	out := make([]ExtBonusGrantOutcome, len(req.Items))
	var recorded, present uint16
	for i, item := range req.Items {
		want := rewardDecimal(item.Amount)
		row := ExtBonusGrantOutcome{ItemKey: item.ItemKey, Requested: rewardAmount(want), BucketKey: item.BucketKey, ExpiresAt: item.ExpiresAt}
		var amount decimal.Decimal
		var notes, key string
		err := tx.QueryRowContext(ctx, `SELECT amount,notes,bucket_key,expires_at FROM bonus_credit_ledger
 WHERE user_id=$1 AND event_type='grant' AND source_type=$2 AND source_ref=$3`, req.UserID, item.SourceType, item.SourceRef).Scan(&amount, &notes, &key, &row.ExpiresAt)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			row.ExpiresAt, _, err = extBucket(ctx, tx, req.UserID, item)
			if err != nil {
				return nil, false, err
			}
		case err != nil:
			return nil, false, err
		default:
			header, _, _ := strings.Cut(notes, "\n")
			receipt, ok := strings.CutPrefix(header, extGrantReceiptPrefix+fingerprint+":")
			maskText, value, split := strings.Cut(receipt, ":")
			mask, parseErr := strconv.ParseUint(maskText, 16, 16)
			if !ok || !split || parseErr != nil || (present != 0 && recorded != uint16(mask)) || key != item.BucketKey || !amount.IsPositive() || amount.GreaterThan(want) || value != amount.String() {
				return nil, false, ErrIdempotencyKeyConflict
			}
			recorded, present = uint16(mask), present|1<<i
		}
		row.ExpiresAt = row.ExpiresAt.UTC()
		row.Granted = rewardAmount(amount)
		row.Clipped = amount.LessThan(want)
		out[i] = row
	}
	if present != recorded {
		return nil, false, ErrIdempotencyKeyConflict
	}
	return out, present != 0, nil
}

func extGrantPublicNotes(notes string) string {
	if strings.HasPrefix(notes, extGrantReceiptPrefix) {
		if _, description, ok := strings.Cut(notes, "\n"); ok {
			return description
		}
	}
	return notes
}
