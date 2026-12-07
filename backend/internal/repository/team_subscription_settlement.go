package repository

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

type teamBillingSplitReceipt struct {
	cycle, seat                                      *int64
	billable, seatDebit, poolDebit, wallet, unfunded decimal.Decimal
}

func (r teamBillingSplitReceipt) response() *service.TeamUsageSettlement {
	return &service.TeamUsageSettlement{CycleID: r.cycle, SeatID: r.seat, BillableAmount: r.billable.InexactFloat64(), SeatDebited: r.seatDebit.InexactFloat64(),
		PoolDebited: r.poolDebit.InexactFloat64(), WalletDebited: r.wallet.InexactFloat64(), UnfundedAmount: r.unfunded.InexactFloat64()}
}

func readTeamFundingReceipt(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, result *service.UsageBillingApplyResult) error {
	if cmd.TeamBilling == nil {
		return nil
	}
	var receipt teamBillingSplitReceipt
	err := tx.QueryRowContext(ctx, `SELECT cycle_id,seat_id,billable_amount,seat_debited,pool_debited,wallet_debited,unfunded_amount
 FROM team_subscription_funding_holds WHERE status='settled' AND team_id=$1 AND request_id=$2 AND api_key_id=$3`,
		cmd.TeamBilling.Policy.TeamID, cmd.RequestID, cmd.APIKeyID).Scan(&receipt.cycle, &receipt.seat, &receipt.billable, &receipt.seatDebit, &receipt.poolDebit, &receipt.wallet, &receipt.unfunded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	result.TeamSettlement = receipt.response()
	return nil
}

// Called after obtaining usage dedup locks. A batch is already constrained to
// one principal, and all involved rows are locked before computing any split.
func settleTeamUsageBatch(ctx context.Context, tx *sql.Tx, cmds []*service.UsageBillingCommand, applied []bool, results []*service.UsageBillingApplyResult) error {
	var teamID, userID int64
	var tokens []string
	var groups []int64
	for i, cmd := range cmds {
		if !applied[i] || cmd.TeamBilling == nil {
			continue
		}
		b := cmd.TeamBilling
		if teamID == 0 {
			teamID, userID = b.Policy.TeamID, cmd.UserID
		}
		if b.Policy.TeamID != teamID || cmd.UserID != userID || cmd.SubscriptionID != nil || cmd.SubscriptionCost != 0 || cmd.VideoCount != 0 {
			return service.ErrTeamSettlementUnavailable
		}
		if b.HoldToken != "" {
			tokens = append(tokens, b.HoldToken)
		}
		if b.GroupID != nil {
			groups = append(groups, *b.GroupID)
		}
	}
	if teamID == 0 {
		return nil
	}
	for i, cmd := range cmds {
		if applied[i] && cmd.TeamBilling == nil {
			return service.ErrTeamSettlementUnavailable
		}
	}
	if len(groups) > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM groups WHERE id=ANY($1::bigint[]) ORDER BY id FOR SHARE`, pq.Array(groups)); err != nil {
			return err
		}
	}
	mode, err := teamSubscriptionLock(ctx, tx, teamID)
	if err != nil {
		return err
	}
	if len(tokens) > 0 {
		for _, q := range []string{
			`SELECT id FROM team_subscription_cycles WHERE id IN (SELECT cycle_id FROM team_subscription_funding_holds WHERE team_id=$1 AND hold_token=ANY($2::text[])) ORDER BY id FOR UPDATE`,
			`SELECT id FROM team_subscription_seats WHERE id IN (SELECT seat_id FROM team_subscription_funding_holds WHERE team_id=$1 AND hold_token=ANY($2::text[])) ORDER BY id FOR UPDATE`,
			`SELECT id FROM team_subscription_funding_holds WHERE team_id=$1 AND hold_token=ANY($2::text[]) ORDER BY id FOR UPDATE`,
		} {
			if _, err = tx.ExecContext(ctx, q, teamID, pq.Array(tokens)); err != nil {
				return err
			}
		}
	}
	var after, frozen, bonus decimal.Decimal
	if err = tx.QueryRowContext(ctx, `SELECT u.balance,u.frozen_balance,u.bonus_balance FROM users u JOIN teams t ON t.principal_user_id=u.id
  WHERE u.id=$1 AND t.id=$2 FOR NO KEY UPDATE OF u`, userID, teamID).Scan(&after, &frozen, &bonus); err != nil {
		return err
	}
	if !bonus.IsZero() {
		return service.ErrTeamSettlementUnavailable
	}
	starting := after
	now, err := teamSubscriptionNow(ctx, tx)
	if err != nil {
		return err
	}
	splits := make(map[*service.UsageBillingCommand]teamBillingSplitReceipt)
	for i, cmd := range cmds {
		if !applied[i] {
			continue
		}
		b := cmd.TeamBilling
		receipt := teamBillingSplitReceipt{billable: usageBillingAmount(cmd.BalanceCost)}
		if receipt.billable.IsNegative() {
			return service.ErrTeamSettlementUnavailable
		}
		if b.HoldToken != "" {
			if err = settleTeamFundingHold(ctx, tx, cmd, &receipt, after.Sub(frozen), now, mode); err != nil {
				return err
			}
			results[i].TeamSettlement = receipt.response()
		} else if b.Policy.BillingMode == service.TeamBillingSeat {
			return service.ErrTeamSettlementUnavailable
		} else if mode == service.TeamBillingSeat {
			// The stamp is issued under the locked team's balance-mode check,
			// not from auth cache. The first cycle is no longer the cutover:
			// teams can switch before activation and can switch more than once.
			if b.Policy.BillingMode != service.TeamBillingBalance || b.BalanceAdmittedAt.IsZero() || b.BalanceAdmittedAt.After(now) {
				return service.ErrTeamSettlementUnavailable
			}
			var pending decimal.Decimal
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(reserved_wallet),0) FROM team_subscription_funding_holds
				WHERE team_id=$1 AND status='held' AND lease_expires_at>$2`, teamID, now).Scan(&pending); err != nil {
				return err
			}
			// This is a genuine wallet-only legacy request, not permission to
			// consume the new cycle or money held for another request/refund.
			receipt.wallet = decimal.Min(receipt.billable, decimal.Max(decimal.Zero, after.Sub(frozen).Sub(pending)))
			receipt.unfunded = receipt.billable.Sub(receipt.wallet)
			results[i].TeamSettlement = receipt.response()
		} else {
			receipt.wallet = receipt.billable
		}
		if receipt.wallet.IsPositive() {
			after = after.Sub(receipt.wallet)
			value := after.InexactFloat64()
			results[i].NewBalance = &value
			results[i].BalanceOverdrafted = after.IsNegative()
		}
		splits[cmd] = receipt
	}
	if debit := starting.Sub(after); debit.IsPositive() {
		if _, err = tx.ExecContext(ctx, `UPDATE users SET balance=balance-$2,updated_at=clock_timestamp() WHERE id=$1`, userID, debit); err != nil {
			return err
		}
	}
	return applyTeamBillingPostDeductTx(ctx, tx, cmds, applied, splits)
}

func settleTeamFundingHold(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, r *teamBillingSplitReceipt, walletAvailable decimal.Decimal, now time.Time, mode string) error {
	b := cmd.TeamBilling
	var id, assignment int64
	var policy, status string
	var reserved teamFundingSplit
	var lease time.Time
	err := tx.QueryRowContext(ctx, `SELECT id,cycle_id,seat_id,assignment_version,overage_policy,status,reserved_seat,reserved_pool,reserved_wallet,lease_expires_at
  FROM team_subscription_funding_holds WHERE team_id=$1 AND hold_token=$2 AND api_key_id=$3 AND member_user_id IS NOT DISTINCT FROM $4::bigint`,
		b.Policy.TeamID, b.HoldToken, cmd.APIKeyID, b.Policy.MemberUserID).Scan(&id, &r.cycle, &r.seat, &assignment, &policy, &status, &reserved.Seat, &reserved.Pool, &reserved.Wallet, &lease)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrTeamSettlementUnavailable
	}
	if err != nil {
		return err
	}
	// Switching out of seat mode forbids held receipts, but an expired one
	// can still report real usage later. It settles unfunded, never to wallet.
	if status != "expired" && (status != "held" || mode != service.TeamBillingSeat) {
		return service.ErrTeamSettlementUnavailable
	}
	if status == "held" {
		if err = releaseTeamFundingAmounts(ctx, tx, r.cycle, r.seat, reserved.Seat, reserved.Pool); err != nil {
			return err
		}
		if now.Before(lease) {
			if err = spendTeamFundingHold(ctx, tx, cmd, r, id, assignment, policy, reserved, walletAvailable, now); err != nil {
				return err
			}
		}
		leftover := decimal.Max(decimal.Zero, reserved.Seat.Sub(r.seatDebit)).Add(decimal.Max(decimal.Zero, reserved.Pool.Sub(r.poolDebit)))
		if err = recordTeamFundingTail(ctx, tx, b.Policy.TeamID, id, r.cycle, r.seat, leftover); err != nil {
			return err
		}
	}
	r.unfunded = r.billable.Sub(r.seatDebit).Sub(r.poolDebit).Sub(r.wallet)
	if r.unfunded.IsPositive() {
		slog.Warn("team subscription usage partially unfunded", "team_id", b.Policy.TeamID, "api_key_id", cmd.APIKeyID, "amount", r.unfunded.StringFixed(8))
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_subscription_funding_holds SET status='settled',request_id=$2,billable_amount=$3,seat_debited=$4,pool_debited=$5,
  wallet_debited=$6,unfunded_amount=$7,reserved_seat=0,reserved_pool=0,reserved_wallet=0,settled_at=$8,updated_at=$8 WHERE id=$1`,
		id, cmd.RequestID, r.billable, r.seatDebit, r.poolDebit, r.wallet, r.unfunded, now)
	return err
}

func spendTeamFundingHold(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, r *teamBillingSplitReceipt, holdID, assignment int64, policy string, reserved teamFundingSplit, wallet decimal.Decimal, now time.Time) error {
	active := false
	poolRemaining := decimal.Zero
	if r.cycle != nil {
		if err := tx.QueryRowContext(ctx, `SELECT status='active' AND starts_at<=$2 AND expires_at>$2,overage_pool_quota-overage_pool_used-overage_pool_reserved
   FROM team_subscription_cycles WHERE id=$1`, *r.cycle, now).Scan(&active, &poolRemaining); err != nil {
			return err
		}
	}
	if r.seat != nil {
		var current int64
		var room decimal.Decimal
		if err := tx.QueryRowContext(ctx, `SELECT assignment_version,quota_limit-used_amount-reserved_amount FROM team_subscription_seats WHERE id=$1`, *r.seat).Scan(&current, &room); err != nil {
			return err
		}
		// A reassigned or expired slot grants access to the frozen reservation only.
		if !active || current != assignment {
			room = decimal.Min(room, reserved.Seat)
		}
		r.seatDebit = decimal.Min(r.billable, room)
		if r.seatDebit.IsPositive() {
			if _, err := tx.ExecContext(ctx, `UPDATE team_subscription_seats SET used_amount=used_amount+$2 WHERE id=$1`, *r.seat, r.seatDebit); err != nil {
				return err
			}
		}
	}
	if r.cycle != nil && policy != service.TeamOverageBlock {
		if !active {
			poolRemaining = decimal.Min(poolRemaining, reserved.Pool)
		}
		r.poolDebit = decimal.Min(r.billable.Sub(r.seatDebit), poolRemaining)
		if r.poolDebit.IsPositive() {
			if _, err := tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET overage_pool_used=overage_pool_used+$2 WHERE id=$1`, *r.cycle, r.poolDebit); err != nil {
				return err
			}
		}
	}
	if policy == service.TeamOverageWallet {
		var other decimal.Decimal
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(reserved_wallet),0) FROM team_subscription_funding_holds WHERE team_id=$1 AND id<>$2 AND status='held' AND lease_expires_at>$3`,
			cmd.TeamBilling.Policy.TeamID, holdID, now).Scan(&other); err != nil {
			return err
		}
		r.wallet = decimal.Min(r.billable.Sub(r.seatDebit).Sub(r.poolDebit), decimal.Max(decimal.Zero, wallet.Sub(other)))
	}
	return nil
}
