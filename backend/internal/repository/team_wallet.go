package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

func recordTeamRechargeFunding(ctx context.Context, client *dbent.Client, funding service.PaymentWalletFundingInput, amount, balanceBefore float64) error {
	const query = `WITH principal AS (SELECT team_id FROM team_principals WHERE user_id=$2),
	 credited AS (
	  INSERT INTO team_wallet_ledger(team_id,entry_type,amount,balance_before,balance_after,actor_user_id,ref_type,ref_id,idempotency_key,metadata)
	  SELECT p.team_id,'recharge_order',$3,$4,u.balance,p.initiated_by_user_id,'payment_order',$1::bigint::text,
	         'payment_order:'||$1::bigint::text,jsonb_build_object('paid_credit',$5::numeric,'gift_credit',$6::numeric)
	  FROM principal tp JOIN team_payment_orders p ON p.team_id=tp.team_id AND p.order_id=$1
	  JOIN users u ON u.id=$2 RETURNING id
	 ) SELECT NOT EXISTS(SELECT 1 FROM principal) OR EXISTS(SELECT 1 FROM credited)`
	rows, err := client.QueryContext(ctx, query, funding.OrderID, funding.UserID, amount, balanceBefore, funding.PaidCredit, funding.GiftCredit)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var ok bool
	if !rows.Next() {
		return errors.Join(errors.New("team recharge ledger returned no result"), rows.Err())
	}
	if err = rows.Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("team recharge funding has no order association")
	}
	return nil
}

func (r *TeamWorkspaceRepository) Wallet(ctx context.Context, teamID, actor int64, siteAdmin bool) (json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, siteAdmin, false)
	if err != nil {
		return nil, err
	}
	if !a.manager() {
		return nil, service.ErrTeamForbidden
	}
	var doc json.RawMessage
	err = r.db.QueryRowContext(ctx, `SELECT jsonb_build_object('balance',balance,'frozen_balance',frozen_balance,
		'wallet_available_paid',wallet_available_paid,'wallet_frozen_paid',wallet_frozen_paid,'wallet_component_version',wallet_component_version)
		FROM users WHERE id=$1`, a.principalID).Scan(&doc)
	return doc, err
}

func (r *TeamWorkspaceRepository) WalletLedger(ctx context.Context, teamID, actor int64, siteAdmin bool, offset, limit int) ([]json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, siteAdmin, false)
	if err != nil {
		return nil, err
	}
	if !a.manager() {
		return nil, service.ErrTeamForbidden
	}
	return teamJSONRows(ctx, r.db, `SELECT doc FROM (
		SELECT l.id,l.created_at,0 AS source,to_jsonb(l)-'idempotency_key'||jsonb_build_object(
		'source','team_wallet_ledger','actor_username',COALESCE(au.username,''),'actor_email',COALESCE(au.email,'')) AS doc
		FROM team_wallet_ledger l LEFT JOIN users au ON au.id = l.actor_user_id WHERE l.team_id=$1
		UNION ALL
		SELECT id,created_at,1 AS source,jsonb_build_object('id',id,'team_id',$1::bigint,'entry_type',event_kind,
		'balance_before',balance_before,'balance_after',balance_after,'created_at',created_at,'source','wallet_principal_events',
		'amount',CASE WHEN event_kind='refund_capture' THEN frozen_after-frozen_before ELSE balance_after-balance_before END,
		'actor_user_id',NULL,'actor_username','','actor_email','','ref_type','wallet_component_version','ref_id',component_version::text,
		'metadata',jsonb_build_object('frozen_before',frozen_before,'frozen_after',frozen_after,
		'available_paid_before',available_paid_before,'available_paid_after',available_paid_after,
		'frozen_paid_before',frozen_paid_before,'frozen_paid_after',frozen_paid_after)) AS doc
		FROM wallet_principal_events WHERE user_id=$2 AND event_kind IN ('refund_reserve','refund_capture','refund_release')
		) combined ORDER BY created_at DESC,source,id DESC LIMIT $3 OFFSET $4`, teamID, a.principalID, limit, offset)
}

func teamWalletAmount(v float64) (decimal.Decimal, error) {
	if !service.ValidTeamAmount(v) {
		return decimal.Zero, service.ErrTeamInvalid
	}
	value := decimal.NewFromFloat(v)
	if !value.Equal(value.Round(8)) {
		return decimal.Zero, service.ErrTeamInvalid
	}
	return value, nil
}

func lockTeamWallets(ctx context.Context, tx *sql.Tx, principal, owner int64) (decimal.Decimal, decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,balance,status FROM users WHERE id IN ($1,$2) AND deleted_at IS NULL ORDER BY id FOR NO KEY UPDATE`, principal, owner)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()
	var p, o decimal.Decimal
	var foundP, foundO bool
	for rows.Next() {
		var id int64
		var balance decimal.Decimal
		var status string
		if err = rows.Scan(&id, &balance, &status); err != nil {
			return p, o, err
		}
		switch id {
		case principal:
			p, foundP = balance, true
		case owner:
			o, foundO = balance, status == "active"
		}
	}
	if err = rows.Err(); err != nil {
		return p, o, err
	}
	if !foundP || (owner > 0 && !foundO) {
		return p, o, service.ErrTeamForbidden
	}
	return p, o, nil
}

func (r *TeamWorkspaceRepository) MutateWallet(ctx context.Context, teamID, actor int64, siteAdmin bool, input service.TeamWalletMutation) (json.RawMessage, error) {
	amount, err := teamWalletAmount(input.Amount)
	idem := strings.TrimSpace(input.IdempotencyKey)
	input.Reason = strings.TrimSpace(input.Reason)
	if err != nil || amount.IsZero() || len(idem) < 1 || len(idem) > 128 || strings.ContainsAny(idem, "\x00\r\n") || len(input.Reason) > 1000 {
		return nil, service.ErrTeamInvalid
	}
	var paid, gift *string
	if !siteAdmin {
		if !input.AcknowledgeNonRefundable || amount.IsNegative() || input.PaidAmount != nil || input.BonusAmount != nil {
			return nil, service.ErrTeamInvalid
		}
	} else {
		if input.Reason == "" {
			return nil, service.ErrTeamInvalid
		}
		if input.PaidAmount != nil || input.BonusAmount != nil {
			p, g := decimal.Zero, decimal.Zero
			if input.PaidAmount != nil {
				p, err = teamWalletAmount(*input.PaidAmount)
				if err != nil {
					return nil, err
				}
			}
			if input.BonusAmount != nil {
				g, err = teamWalletAmount(*input.BonusAmount)
				if err != nil {
					return nil, err
				}
			}
			if p.IsNegative() || g.IsNegative() || p.Add(g).GreaterThan(amount) {
				return nil, service.ErrTeamInvalid
			}
			if input.PaidAmount != nil {
				v := p.StringFixed(8)
				paid = &v
			}
			if input.BonusAmount != nil {
				v := g.StringFixed(8)
				gift = &v
			}
		}
	}
	kind := "personal_transfer_in"
	if siteAdmin {
		kind = "admin_adjust"
	}
	var credited int64
	var principal int64
	var doc json.RawMessage
	err = r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, siteAdmin, true)
		if err != nil {
			return err
		}
		if !siteAdmin && (a.role != "owner" || a.ownerID != actor) {
			return service.ErrTeamForbidden
		}
		principal = a.principalID
		var same bool
		err = tx.QueryRowContext(ctx, `SELECT (to_jsonb(l)-'idempotency_key')||'{"source":"team_wallet_ledger"}'::jsonb,
			amount=$3::numeric AND actor_user_id=$4 AND metadata=jsonb_build_object('reason',$5::text,'paid_amount',$6::numeric,'bonus_amount',$7::numeric)
			FROM team_wallet_ledger l WHERE team_id=$1 AND idempotency_key=$2`, teamID, kind+":"+idem, amount.StringFixed(8), actor, input.Reason, paid, gift).Scan(&doc, &same)
		if err == nil {
			if same {
				return nil
			}
			return service.ErrTeamIdempotencyConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		var owner int64
		if !siteAdmin {
			owner = actor
		}
		before, personal, err := lockTeamWallets(ctx, tx, principal, owner)
		if err != nil {
			return err
		}
		if (!siteAdmin && personal.LessThan(amount)) || (amount.IsNegative() && before.Add(amount).IsNegative()) {
			return service.ErrTeamWalletInsufficient
		}
		if !siteAdmin {
			if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.wallet_event_kind','team_transfer_out',true)`); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE users SET balance=balance-$2::numeric,updated_at=NOW() WHERE id=$1`, actor, amount.StringFixed(8)); err != nil {
				return err
			}
			code, err := service.GenerateRedeemCode()
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO redeem_codes(code,type,value,status,used_by,used_at,notes)
				VALUES($1,$2,-$3::numeric,'used',$4,NOW(),$5)`, code, service.AdjustmentTypeAdminBalance, amount.StringFixed(8), actor, "Team workspace transfer out"); err != nil {
				return err
			}
		}
		eventKind := "team_transfer_in"
		if siteAdmin {
			eventKind = "team_admin_adjust"
		}
		if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.wallet_event_kind',$1,true)`, eventKind); err != nil {
			return err
		}
		var after decimal.Decimal
		if err = tx.QueryRowContext(ctx, `UPDATE users SET balance=balance+$2::numeric,updated_at=NOW() WHERE id=$1 RETURNING balance`, principal, amount.StringFixed(8)).Scan(&after); err != nil {
			return err
		}
		var entryID int64
		if err = tx.QueryRowContext(ctx, `INSERT INTO team_wallet_ledger AS l(team_id,entry_type,amount,balance_before,balance_after,actor_user_id,ref_type,ref_id,idempotency_key,metadata)
			VALUES($1,$2,$3,$4,$5,$6,'user',$6::bigint::text,$7,jsonb_build_object('reason',$8::text,'paid_amount',$9::numeric,'bonus_amount',$10::numeric))
			RETURNING id,(to_jsonb(l)-'idempotency_key')||'{"source":"team_wallet_ledger"}'::jsonb`, teamID, kind, amount, before, after, actor, kind+":"+idem, input.Reason, paid, gift).Scan(&entryID, &doc); err != nil {
			return err
		}
		if err = teamAudit(ctx, tx, teamID, actor, "wallet."+kind, "wallet_ledger", entryID); err != nil {
			return err
		}
		if siteAdmin {
			// The canonical management audit table on this branch is audit_logs
			// (migration 180). This financial receipt commits with the ledger.
			_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(actor_user_id,actor_role,action,method,path,status_code,extra)
				VALUES($1,'admin','team.wallet.adjust','POST','/api/v1/admin/teams/:team_id/wallet/adjust',200,
				jsonb_build_object('team_id',$2::bigint,'ledger_id',$3::bigint))`, actor, teamID, entryID)
			// This branch runs only after a new wallet ledger insert, never on replay or personal transfer.
			if err == nil && amount.IsPositive() && r.affiliate.AdminRebateEnabled(ctx) {
				credited, err = r.accrueTeamAdjustment(ctx, tx, a.ownerID, teamID, actor, entryID, amount.InexactFloat64())
			}
		}
		return err
	})
	if err == nil {
		if siteAdmin {
			if credited > 0 {
				r.affiliate.AffiliateBalanceCredited(ctx, credited)
			}
			r.invalidateWallet(ctx, principal)
		} else {
			r.invalidateWallet(ctx, actor, principal)
		}
	}
	return doc, err
}

func (r *TeamWorkspaceRepository) accrueTeamAdjustment(ctx context.Context, tx *sql.Tx, owner, team, actor, entry int64, base float64) (int64, error) {
	invitee, err := queryAffiliateByUserID(ctx, tx, owner)
	if errors.Is(err, service.ErrAffiliateProfileNotFound) {
		return 0, nil
	}
	if err != nil || invitee.InviterID == nil {
		return 0, err
	}
	inviter, err := queryAffiliateByUserID(ctx, tx, *invitee.InviterID)
	if err != nil {
		return 0, err
	}
	a, reason := r.affiliate.PlanAffiliateAccrual(ctx, invitee, inviter, base, service.AffiliateAccrual{SourceType: "team_admin_adjust", SourceTeamID: &team, InitiatorID: actor})
	if reason == "" {
		var applied float64
		applied, reason, err = accrueAffiliateTx(ctx, tx, a)
		if err != nil {
			return 0, err
		}
		if applied > 0 && a.FreezeHours == 0 {
			return a.InviterID, nil
		}
	}
	if reason != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(actor_user_id,actor_role,action,method,path,status_code,extra)
 VALUES($1,'admin','AFFILIATE_REBATE_SKIPPED','POST','/api/v1/admin/teams/:team_id/wallet/adjust',200,
 jsonb_build_object('team_id',$2::bigint,'ledger_id',$3::bigint,'reason',$4::text))`, actor, team, entry, reason)
	}
	return 0, err
}
