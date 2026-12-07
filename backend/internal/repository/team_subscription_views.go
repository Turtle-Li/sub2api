package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

const teamSubscriptionCurrency = `COALESCE((SELECT CASE WHEN value::jsonb->>'settlement_currency'='CNY' THEN 'CNY' ELSE 'USD' END FROM settings WHERE key='pricing_currency_settings' AND value<>''),'USD')`

func teamUTC(expr string) string { return `to_jsonb(` + expr + ` AT TIME ZONE 'UTC') #>> '{}' || 'Z'` }

var teamSubscriptionSeatView = `jsonb_build_object('id',s.id,'cycle_id',s.cycle_id,'seat_no',s.seat_no,'assigned_user_id',s.assigned_user_id,
 'assigned_email',u.email,'assigned_username',u.username,'assignment_version',s.assignment_version,'quota_limit',s.quota_limit::text,
 'used_amount',s.used_amount::text,'reserved_amount',s.reserved_amount::text,
 'remaining_amount',GREATEST(0,s.quota_limit-s.used_amount-s.reserved_amount)::numeric(20,8)::text,'expires_at',` + teamUTC("c.expires_at") + `)`

var teamSubscriptionCycleView = `jsonb_build_object('id',c.id,'cycle_no',c.cycle_no,'status',c.status,'cycle_days',c.cycle_days,
 'starts_at',` + teamUTC("c.starts_at") + `,'expires_at',` + teamUTC("c.expires_at") + `,'settled_at',` + teamUTC("c.settled_at") + `,
 'seat_count',CASE WHEN $3 THEN c.seat_count END,'assigned_seat_count',CASE WHEN $3 THEN
 (SELECT count(*) FROM team_subscription_seats s WHERE s.cycle_id=c.id AND s.assigned_user_id IS NOT NULL) END,
 'default_seat_quota',CASE WHEN $3 THEN c.default_seat_quota::text END,
 'pool',CASE WHEN $3 AND c.status='active' THEN jsonb_build_object('quota',c.overage_pool_quota::text,'used',c.overage_pool_used::text,
 'reserved',c.overage_pool_reserved::text,'remaining',GREATEST(0,c.overage_pool_quota-c.overage_pool_used-c.overage_pool_reserved)::numeric(20,8)::text) END)`

const teamSubscriptionCurrent = `c.status='active' AND c.starts_at<=statement_timestamp() AND c.expires_at>statement_timestamp()`

func teamSubscriptionSummary(role string) string {
	manager := role + ` IN ('owner','admin','site_admin')`
	return `jsonb_build_object('billing_mode',t.billing_mode,'overage_policy',CASE WHEN t.billing_mode='seat_subscription' OR ` + manager + ` THEN t.overage_policy END,
  'subscription_summary', CASE WHEN t.billing_mode='seat_subscription' THEN (
   SELECT jsonb_build_object('currency',` + teamSubscriptionCurrency + `,'active_cycle_id',c.id,'expires_at',` + teamUTC("c.expires_at") + `,
   'seat_count',CASE WHEN ` + manager + ` THEN COALESCE(c.seat_count,0) ELSE 0 END,
   'assigned_seat_count',CASE WHEN ` + manager + ` THEN (SELECT count(*) FROM team_subscription_seats s WHERE s.cycle_id=c.id AND s.assigned_user_id IS NOT NULL) ELSE 0 END,
   'default_seat_quota',CASE WHEN ` + manager + ` THEN c.default_seat_quota::text END,
   'overage_pool_quota',CASE WHEN ` + manager + ` THEN c.overage_pool_quota::text END,
   'overage_pool_used',CASE WHEN ` + manager + ` THEN c.overage_pool_used::text END,
   'overage_pool_remaining',CASE WHEN ` + manager + ` AND c.id IS NOT NULL THEN GREATEST(0,c.overage_pool_quota-c.overage_pool_used-c.overage_pool_reserved)::numeric(20,8)::text END,
   'scheduled_cycle_count',CASE WHEN ` + manager + ` THEN (SELECT COUNT(*) FROM team_subscription_cycles future WHERE future.team_id=t.id AND future.status='scheduled' AND future.expires_at>statement_timestamp()) ELSE 0 END)
   FROM (VALUES(1)) dummy(x) LEFT JOIN team_subscription_cycles c ON c.team_id=t.id AND ` + teamSubscriptionCurrent + `
  ) END)`
}

func teamSubscriptionDocument(ctx context.Context, q teamQueryer, teamID, actor int64, manager bool) (json.RawMessage, error) {
	var doc json.RawMessage
	err := q.QueryRowContext(ctx, `SELECT jsonb_build_object('team_id',t.id,'currency',`+teamSubscriptionCurrency+`,'billing_mode',t.billing_mode,
 'overage_policy',CASE WHEN t.billing_mode='seat_subscription' THEN t.overage_policy END,
 'policy_version',CASE WHEN t.billing_mode='seat_subscription' THEN t.subscription_policy_version END,
 'active_cycle',(SELECT `+teamSubscriptionCycleView+` FROM team_subscription_cycles c WHERE c.id=active.id),
 'scheduled_cycles',COALESCE((SELECT jsonb_agg(j.doc ORDER BY j.starts_at,j.id) FROM (SELECT `+teamSubscriptionCycleView+` AS doc,c.starts_at,c.id
   FROM team_subscription_cycles c WHERE $3 AND c.team_id=t.id AND c.status='scheduled' ORDER BY c.starts_at,c.id LIMIT 24) j),'[]'::jsonb),
 'recent_cycles',COALESCE((SELECT jsonb_agg(j.doc ORDER BY j.cycle_no DESC) FROM (SELECT `+teamSubscriptionCycleView+` AS doc,c.cycle_no
   FROM team_subscription_cycles c WHERE $3 AND c.team_id=t.id AND c.status IN ('expired','revoked') ORDER BY c.cycle_no DESC LIMIT 10) j),'[]'::jsonb),
 'seats',COALESCE((SELECT jsonb_agg(`+teamSubscriptionSeatView+` ORDER BY s.seat_no) FROM team_subscription_seats s JOIN team_subscription_cycles c ON c.id=s.cycle_id
   LEFT JOIN users u ON u.id=s.assigned_user_id WHERE $3 AND s.cycle_id=active.id),'[]'::jsonb),
 'my_seat',(SELECT `+teamSubscriptionSeatView+` FROM team_subscription_seats s JOIN team_subscription_cycles c ON c.id=s.cycle_id
  LEFT JOIN users u ON u.id=s.assigned_user_id WHERE s.cycle_id=active.id AND s.assigned_user_id=$2))
 FROM teams t LEFT JOIN team_subscription_cycles active ON active.team_id=t.id AND active.status='active' WHERE t.id=$1`, teamID, actor, manager).Scan(&doc)
	return doc, err
}

func (r *TeamWorkspaceRepository) TeamSubscription(ctx context.Context, teamID, actor int64, siteAdmin bool) (doc json.RawMessage, err error) {
	err = r.write(ctx, func(tx *sql.Tx) error {
		access, err := readTeamAccess(ctx, tx, teamID, actor, siteAdmin, true)
		if err != nil {
			return err
		}
		now, err := teamSubscriptionNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now); err != nil {
			return err
		}
		doc, err = teamSubscriptionDocument(ctx, tx, teamID, actor, access.manager())
		return err
	})
	return
}

func (r *TeamWorkspaceRepository) TeamSubscriptionLedger(ctx context.Context, teamID, actor, after int64, limit int) (doc json.RawMessage, err error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	if !a.manager() {
		return nil, service.ErrTeamForbidden
	}
	err = r.db.QueryRowContext(ctx, `WITH page AS (SELECT id,cycle_id,seat_id,entry_type,amount::text AS amount,actor_user_id,ref_type,ref_id,
 `+teamUTC("created_at")+` AS created_at,metadata FROM team_subscription_ledger WHERE team_id=$1 AND id>$2 ORDER BY id LIMIT ($3+1)),
 items AS (SELECT * FROM page ORDER BY id LIMIT $3)
 SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(to_jsonb(items) ORDER BY id) FROM items),'[]'::jsonb),
 'next_after',CASE WHEN (SELECT COUNT(*) FROM page)>$3 THEN (SELECT MAX(id) FROM items) END)`, teamID, after, limit).Scan(&doc)
	return
}

func requireTeamSubscriptionWrites(ctx context.Context, tx *sql.Tx, user bool) error {
	var enabled, workspace bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM settings WHERE key='team_seat_subscription_enabled' AND value='true'),
 EXISTS(SELECT 1 FROM settings WHERE key='team_workspace_enabled' AND value='true')`).Scan(&enabled, &workspace)
	if err != nil {
		return err
	}
	if user && !workspace {
		return service.ErrTeamDisabled
	}
	if !enabled {
		return service.ErrTeamSubscriptionDisabled
	}
	return nil
}

func (r *TeamWorkspaceRepository) TeamSubscriptionWalletRequiresStepUp(ctx context.Context, teamID, actor, expect int64) (bool, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return false, err
	}
	if a.role != "owner" || a.status != "active" {
		return false, service.ErrTeamForbidden
	}
	var mode, previous string
	var version int64
	err = r.db.QueryRowContext(ctx, `SELECT billing_mode,overage_policy,subscription_policy_version FROM teams WHERE id=$1`, teamID).Scan(&mode, &previous, &version)
	if err != nil {
		return false, err
	}
	if mode != service.TeamBillingSeat || expect != version {
		return false, service.ErrTeamConflict
	}
	// The mutation checks exactly this expected version again under its row
	// lock. A concurrent policy change cannot reuse this decision.
	return previous != service.TeamOverageWallet, nil
}

func (r *TeamWorkspaceRepository) SetTeamSubscriptionPolicy(ctx context.Context, teamID, actor int64, policy string, expect int64) (doc json.RawMessage, err error) {
	if !service.ValidTeamOveragePolicy(policy) || expect <= 0 {
		return nil, service.ErrTeamInvalid
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if a.role != "owner" || a.status != "active" {
			return service.ErrTeamForbidden
		}
		if err = requireTeamSubscriptionWrites(ctx, tx, true); err != nil {
			return err
		}
		var mode, previous string
		var version int64
		if err = tx.QueryRowContext(ctx, `SELECT billing_mode,overage_policy,subscription_policy_version FROM teams WHERE id=$1`, teamID).Scan(&mode, &previous, &version); err != nil {
			return err
		}
		if mode != service.TeamBillingSeat || expect != version {
			return service.ErrTeamConflict
		}
		if previous != policy {
			version++
			if _, err = tx.ExecContext(ctx, `UPDATE teams SET overage_policy=$2,subscription_policy_version=$3,updated_at=clock_timestamp() WHERE id=$1`, teamID, policy, version); err != nil {
				return err
			}
			if err = teamSubscriptionEvent(ctx, tx, teamID, nil, nil, &actor, "policy_updated", fmt.Sprintf("policy:%d", version), decimal.Zero, "", "", map[string]any{"before": previous, "after": policy}); err != nil {
				return err
			}
		}
		doc, err = json.Marshal(map[string]any{"billing_mode": mode, "overage_policy": policy, "policy_version": version})
		return err
	})
	return
}

func (r *TeamWorkspaceRepository) AssignTeamSubscriptionSeat(ctx context.Context, teamID, actor, seatID int64, userID *int64, expect int64) (doc json.RawMessage, err error) {
	if expect <= 0 || userID != nil && *userID <= 0 {
		return nil, service.ErrTeamInvalid
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() || a.status != "active" {
			return service.ErrTeamForbidden
		}
		if err = requireTeamSubscriptionWrites(ctx, tx, true); err != nil {
			return err
		}
		now, err := teamSubscriptionNow(ctx, tx)
		if err != nil {
			return err
		}
		cycleID, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
		if err != nil {
			return err
		}
		if cycleID == 0 {
			return service.ErrTeamSubscriptionNoActive
		}
		var current *int64
		var version int64
		err = tx.QueryRowContext(ctx, `SELECT assigned_user_id,assignment_version FROM team_subscription_seats WHERE id=$1 AND cycle_id=$2`, seatID, cycleID).Scan(&current, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamSubscriptionChanged
		}
		if err != nil {
			return err
		}
		if version != expect {
			return service.ErrTeamConflict
		}
		for _, id := range []int64{valueInt64(current), valueInt64(userID)} {
			if id == 0 {
				continue
			}
			var role, status string
			if err = tx.QueryRowContext(ctx, `SELECT role,status FROM team_members WHERE team_id=$1 AND user_id=$2`, teamID, id).Scan(&role, &status); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return service.ErrTeamInvalid
				}
				return err
			}
			if a.role == "admin" && (id == actor || role != "member") {
				return service.ErrTeamForbidden
			}
			if userID != nil && id == *userID && status == "removed" {
				return service.ErrTeamInvalid
			}
		}
		if valueInt64(current) != valueInt64(userID) {
			if userID != nil {
				var assigned bool
				if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_subscription_seats WHERE cycle_id=$1 AND assigned_user_id=$2)`, cycleID, *userID).Scan(&assigned); err != nil {
					return err
				}
				if assigned {
					return service.ErrTeamSeatAssigned
				}
			}
			if _, err = tx.ExecContext(ctx, `UPDATE team_subscription_seats SET assigned_user_id=$2,assigned_at=CASE WHEN $2::bigint IS NOT NULL THEN $3::timestamptz END,
   assignment_version=assignment_version+1,updated_at=$3 WHERE id=$1`, seatID, userID, now); err != nil {
				return err
			}
			if err = teamSubscriptionInvalidate(ctx, tx, teamID, valueInt64(current), valueInt64(userID)); err != nil {
				return err
			}
			kind := "seat_assigned"
			if userID == nil {
				kind = "seat_unassigned"
			}
			if err = teamSubscriptionEvent(ctx, tx, teamID, &cycleID, &seatID, &actor, kind, fmt.Sprintf("seat:%d:assignment:%d", seatID, version+1), decimal.Zero, "", "", map[string]any{"before": current, "after": userID}); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT jsonb_build_object('seat',`+teamSubscriptionSeatView+`) FROM team_subscription_seats s JOIN team_subscription_cycles c ON c.id=s.cycle_id
   LEFT JOIN users u ON u.id=s.assigned_user_id WHERE s.id=$1`, seatID).Scan(&doc)
	})
	return
}

func valueInt64(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func lockAndAdvanceTeamSubscription(ctx context.Context, tx *sql.Tx, teamID int64) (time.Time, int64, error) {
	now, err := teamSubscriptionNow(ctx, tx)
	if err != nil {
		return now, 0, err
	}
	active, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
	return now, active, err
}
