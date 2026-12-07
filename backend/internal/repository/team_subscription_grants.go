package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

type teamSubscriptionReceipt struct {
	Action string  `json:"code_action"`
	Cycles []int64 `json:"affected_cycle_ids"`
}

func subscriptionFingerprint(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validSubscriptionReason(s, key string) bool {
	return len(strings.TrimSpace(s)) > 0 && len(s) <= 4000 && len(strings.TrimSpace(key)) > 0 && len(key) <= 120
}

func grantTeamSubscriptionTx(ctx context.Context, tx *sql.Tx, teamID, actor, active int64, now time.Time, input service.TeamSubscriptionInput, action, source, ref string, expected *int64) (teamSubscriptionReceipt, error) {
	receipt := teamSubscriptionReceipt{Action: action, Cycles: []int64{}}
	if err := input.Validate(action); err != nil {
		return receipt, err
	}
	if action == service.TeamBillingSeat {
		if expected != nil {
			return receipt, service.ErrTeamInvalid
		}
		var last int
		var end time.Time
		var scheduled int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(cycle_no),0),GREATEST($2::timestamptz,COALESCE(MAX(expires_at),$2)),
   COUNT(*) FILTER(WHERE status='scheduled') FROM team_subscription_cycles WHERE team_id=$1`, teamID, now).Scan(&last, &end, &scheduled); err != nil {
			return receipt, err
		}
		added := *input.CycleCount
		if !end.After(now) {
			added--
		}
		if scheduled+added > 24 {
			return receipt, service.ErrTeamConflict
		}
		for range *input.CycleCount {
			start := end
			end = start.Add(time.Duration(*input.CycleDays) * 24 * time.Hour)
			last++
			var id int64
			if err := tx.QueryRowContext(ctx, `INSERT INTO team_subscription_cycles(team_id,cycle_no,status,cycle_days,starts_at,expires_at,seat_count,default_seat_quota,
    overage_pool_quota,source_type,source_ref,created_by_user_id) VALUES($1,$2,'scheduled',$3,$4,$5,$6,$7,COALESCE($8::numeric,0),$9,$10,$11) RETURNING id`,
				teamID, last, *input.CycleDays, start, end, *input.SeatCount, *input.PerSeatQuota, input.PoolQuota, source, ref, actor).Scan(&id); err != nil {
				return receipt, err
			}
			receipt.Cycles = append(receipt.Cycles, id)
			if err := teamSubscriptionEvent(ctx, tx, teamID, &id, nil, &actor, "cycle_scheduled", fmt.Sprintf("cycle:%d:scheduled", id), decimal.Zero, source, ref, nil); err != nil {
				return receipt, err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE teams SET billing_mode='seat_subscription',overage_policy='block',updated_at=$2 WHERE id=$1 AND billing_mode='balance'`, teamID, now); err != nil {
			return receipt, err
		}
		_, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
		return receipt, err
	}
	if expected == nil || *expected <= 0 {
		return receipt, service.ErrTeamInvalid
	}
	if active != *expected {
		return receipt, service.ErrTeamSubscriptionChanged
	}
	receipt.Cycles = append(receipt.Cycles, active)
	var kind string
	var amount decimal.Decimal
	switch action {
	case service.TeamGrantSeats:
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT seat_count FROM team_subscription_cycles WHERE id=$1`, active).Scan(&count); err != nil {
			return receipt, err
		}
		total := count + *input.SeatCount
		if total > 1000 {
			return receipt, service.ErrTeamSeatLimit
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_subscription_seats(team_id,cycle_id,seat_no,quota_limit)
   SELECT $1,$2,seat_no,$5 FROM generate_series($3::int,$4::int) seat_no`, teamID, active, count+1, total, *input.PerSeatQuota); err != nil {
			return receipt, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET seat_count=$2,updated_at=$3 WHERE id=$1`, active, total, now); err != nil {
			return receipt, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE teams SET max_members=GREATEST(max_members,$2) WHERE id=$1 AND max_members<$2`, teamID, total); err != nil {
			return receipt, err
		}
		kind = "seats_added"
		quota, _ := service.ParseTeamSubscriptionAmount(*input.PerSeatQuota)
		amount = quota.Mul(decimal.NewFromInt(int64(*input.SeatCount)))
	case service.TeamGrantPool:
		result, err := tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET overage_pool_quota=overage_pool_quota+$2::numeric,
   overage_pool_version=overage_pool_version+1,updated_at=$3 WHERE id=$1 AND overage_pool_quota+$2::numeric<1000000000000`, active, *input.PoolQuota, now)
		if err != nil {
			return receipt, err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return receipt, err
		}
		if changed != 1 {
			return receipt, service.ErrTeamInvalid
		}
		kind = "pool_topup"
		amount, _ = service.ParseTeamSubscriptionAmount(*input.PoolQuota)
	}
	if err := teamSubscriptionEvent(ctx, tx, teamID, &active, nil, &actor, kind, source+":"+ref+":"+kind, amount, source, ref, nil); err != nil {
		return receipt, err
	}
	return receipt, teamSubscriptionInvalidate(ctx, tx, teamID)
}

func teamAdminSubscriptionAudit(ctx context.Context, tx *sql.Tx, actor, teamID int64, action, path, reason string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(actor_user_id,actor_role,auth_method,action,method,path,status_code,extra)
  VALUES($1,'admin','jwt',$2,'POST',$3,200,jsonb_build_object('team_id',$4::bigint,'reason',$5::text))`, actor, action, path, teamID, reason)
	return err
}

func teamSubscriptionMutationDocument(ctx context.Context, tx *sql.Tx, teamID, actor int64, receipt teamSubscriptionReceipt) (json.RawMessage, error) {
	sub, err := teamSubscriptionDocument(ctx, tx, teamID, actor, true)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"subscription": sub, "receipt": receipt})
}

func (r *TeamWorkspaceRepository) GrantTeamSubscription(ctx context.Context, teamID, actor int64, in service.TeamSubscriptionGrant) (doc json.RawMessage, err error) {
	if !validSubscriptionReason(in.Reason, in.IdempotencyKey) {
		return nil, service.ErrTeamInvalid
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, true, true)
		if err != nil {
			return err
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		key := "admin-grant:" + in.IdempotencyKey
		fingerprint := subscriptionFingerprint(struct {
			Actor int64
			Input service.TeamSubscriptionGrant
		}{actor, in})
		if replay, err := readTeamSubscriptionOperation(ctx, tx, teamID, key, fingerprint, &doc); err != nil || replay {
			return err
		}
		if err = requireTeamSubscriptionWrites(ctx, tx, false); err != nil {
			return err
		}
		now, active, err := lockAndAdvanceTeamSubscription(ctx, tx, teamID)
		if err != nil {
			return err
		}
		receipt, err := grantTeamSubscriptionTx(ctx, tx, teamID, actor, active, now, in.TeamSubscriptionInput, in.Action, "admin_grant", fingerprint, in.ExpectedCycleID)
		if err != nil {
			return err
		}
		doc, err = teamSubscriptionMutationDocument(ctx, tx, teamID, actor, receipt)
		if err != nil {
			return err
		}
		if err = storeTeamSubscriptionOperation(ctx, tx, teamID, key, fingerprint, doc); err != nil {
			return err
		}
		return teamAdminSubscriptionAudit(ctx, tx, actor, teamID, "team.subscription.grant", "/api/v1/admin/teams/:team_id/subscription/grant", in.Reason)
	})
	return
}

func (r *TeamWorkspaceRepository) RevokeTeamSubscriptionCycle(ctx context.Context, teamID, actor, cycleID int64, reason, idempotencyKey string) (doc json.RawMessage, err error) {
	if !validSubscriptionReason(reason, idempotencyKey) {
		return nil, service.ErrTeamInvalid
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		if _, err := readTeamAccess(ctx, tx, teamID, actor, true, true); err != nil {
			return err
		}
		key := "admin-revoke:" + idempotencyKey
		fingerprint := subscriptionFingerprint([]any{actor, cycleID, reason})
		if replay, err := readTeamSubscriptionOperation(ctx, tx, teamID, key, fingerprint, &doc); err != nil || replay {
			return err
		}
		now, _, err := lockAndAdvanceTeamSubscription(ctx, tx, teamID)
		if err != nil {
			return err
		}
		var amount decimal.Decimal
		err = tx.QueryRowContext(ctx, `UPDATE team_subscription_cycles c SET status='revoked',revoked_by_user_id=$3,revoked_at=$4,settled_at=$4,revoke_reason=$5,updated_at=$4
   WHERE c.id=$1 AND c.team_id=$2 AND c.status IN ('active','scheduled')
   RETURNING c.overage_pool_quota-c.overage_pool_used-c.overage_pool_reserved+COALESCE((SELECT SUM(quota_limit-used_amount-reserved_amount)
    FROM team_subscription_seats s WHERE s.cycle_id=c.id),c.seat_count*c.default_seat_quota)`, cycleID, teamID, actor, now, reason).Scan(&amount)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamConflict
		}
		if err != nil {
			return err
		}
		if err = teamSubscriptionEvent(ctx, tx, teamID, &cycleID, nil, &actor, "cycle_revoked", fmt.Sprintf("cycle:%d:revoked", cycleID), amount, "admin_grant", fingerprint, map[string]any{"reason": reason}); err != nil {
			return err
		}
		if err = teamSubscriptionInvalidate(ctx, tx, teamID); err != nil {
			return err
		}
		var cycle json.RawMessage
		if err = tx.QueryRowContext(ctx, `SELECT `+teamSubscriptionCycleView+` FROM team_subscription_cycles c WHERE c.id=$1 AND c.team_id=$2`, cycleID, teamID, true).Scan(&cycle); err != nil {
			return err
		}
		sub, err := teamSubscriptionDocument(ctx, tx, teamID, actor, true)
		if err != nil {
			return err
		}
		doc, err = json.Marshal(map[string]any{"cycle": cycle, "subscription": sub})
		if err != nil {
			return err
		}
		if err = storeTeamSubscriptionOperation(ctx, tx, teamID, key, fingerprint, doc); err != nil {
			return err
		}
		return teamAdminSubscriptionAudit(ctx, tx, actor, teamID, "team.subscription.revoke", "/api/v1/admin/teams/:team_id/subscription/cycles/:cycle_id/revoke", reason)
	})
	return
}

func readTeamSubscriptionOperation(ctx context.Context, tx *sql.Tx, teamID int64, key, fingerprint string, doc *json.RawMessage) (bool, error) {
	var stored string
	err := tx.QueryRowContext(ctx, `SELECT fingerprint,receipt FROM team_subscription_operations WHERE team_id=$1 AND idempotency_key=$2`, teamID, key).Scan(&stored, doc)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if stored != fingerprint {
		return false, service.ErrTeamIdempotencyConflict
	}
	return true, nil
}

func storeTeamSubscriptionOperation(ctx context.Context, tx *sql.Tx, teamID int64, key, fingerprint string, doc json.RawMessage) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO team_subscription_operations(team_id,idempotency_key,fingerprint,receipt) VALUES($1,$2,$3,$4::jsonb)`, teamID, key, fingerprint, string(doc))
	return err
}
