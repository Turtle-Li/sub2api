package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *TeamWorkspaceRepository) SetBillingMode(ctx context.Context, teamID, actor int64, in service.TeamBillingModeUpdate) (json.RawMessage, error) {
	if !service.ValidTeamBillingMode(in.BillingMode) || len(in.Reason) > 4000 {
		return nil, service.ErrTeamInvalid
	}
	var doc json.RawMessage
	err := r.write(ctx, func(tx *sql.Tx) error {
		access, err := readTeamAccess(ctx, tx, teamID, actor, true, true)
		if err != nil {
			return err
		}
		var mode string
		if err = tx.QueryRowContext(ctx, `SELECT billing_mode FROM teams WHERE id=$1`, teamID).Scan(&mode); err != nil {
			return err
		}
		if mode == in.BillingMode {
			doc, err = teamDocument(ctx, tx, teamID, access.role)
			return err
		}
		if in.BillingMode == service.TeamBillingSeat {
			if err = requireTeamSubscriptionWrites(ctx, tx, false); err != nil {
				return err
			}
		} else {
			now, err := teamSubscriptionNow(ctx, tx)
			if err != nil {
				return err
			}
			if _, err = AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now); err != nil {
				return err
			}
			var cycles, held bool
			if err = tx.QueryRowContext(ctx, `SELECT
				EXISTS(SELECT 1 FROM team_subscription_cycles WHERE team_id=$1 AND status IN ('active','scheduled')),
				EXISTS(SELECT 1 FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held')`, teamID).Scan(&cycles, &held); err != nil {
				return err
			}
			if cycles {
				return service.ErrTeamSubscriptionActiveCycleExists
			}
			if held {
				return service.ErrTeamSubscriptionInflightHolds
			}
		}
		// The teams trigger enqueues each principal key's auth-cache invalidation
		// in this transaction when billing_mode or the policy version changes.
		if _, err = tx.ExecContext(ctx, `UPDATE teams SET billing_mode=$2::text,
			overage_policy=CASE WHEN $2='seat_subscription' THEN 'block' ELSE overage_policy END,
			subscription_policy_version=subscription_policy_version+1,updated_at=clock_timestamp() WHERE id=$1`, teamID, in.BillingMode); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO team_audit_logs(team_id,actor_user_id,action,target_type,target_id,detail)
			VALUES($1,$2,'team.billing_mode','team',$1::bigint::text,jsonb_build_object('from',$3::text,'to',$4::text,'reason',$5::text))`,
			teamID, actor, mode, in.BillingMode, in.Reason); err != nil {
			return err
		}
		doc, err = teamDocument(ctx, tx, teamID, access.role)
		return err
	})
	if err == nil {
		service.InvalidateAllCLITeamBillingCache()
	}
	return doc, err
}
