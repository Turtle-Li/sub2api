package rewards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

const grantKind = "reward_grant"
const (
	checkingIn       = "checkin"
	drawingLottery   = "lottery"
	exchangingFarm   = "farm_exchange"
	claimingMinigame = "minigame_claim"
)

type rewardDeltas struct {
	Tickets     int64      `json:"tickets"`
	Coins       int64      `json:"coins"`
	Water       int64      `json:"water"`
	Shards      int64      `json:"shards"`
	Streak      int        `json:"streak"`
	MakeupMonth string     `json:"makeup_month,omitempty"`
	MakeupDelta int        `json:"makeup_delta"`
	CardSource  CardSource `json:"card_source,omitempty"`
	CardRolls   []CardRoll `json:"card_rolls,omitempty"`
}
type rewardCost struct {
	Tickets int64 `json:"tickets"`
	Coins   int64 `json:"coins"`
}
type rewardGrant struct {
	Request        coreclient.BonusGrantRequest `json:"grant"`
	Action         string                       `json:"action"`
	ActivityID     int64                        `json:"activity_id"`
	BudgetDate     string                       `json:"budget_date"`
	ReservedBudget decimal.Decimal              `json:"reserved_budget"`
	CheckinDate    string                       `json:"checkin_date,omitempty"`
	Network        string                       `json:"net_hash,omitempty"` // Core's exact CIDR network key (not a hash).
	Cost           rewardCost                   `json:"cost"`
	Rewards        rewardDeltas                 `json:"pending_rewards"`
	Activity       RewardData                   `json:"activity"`
	Response       RewardData                   `json:"response"`
}

func (t *rewardTx) creditItem(source, ref string, amount decimal.Decimal) coreclient.BonusGrantItem {
	return coreclient.BonusGrantItem{ItemKey: source, SourceType: source, SourceRef: ref, Amount: rewardAmount(amount), BucketKey: t.date.week, ExpiresAt: t.date.expires.UTC()}
}

func (t *rewardTx) stageGrant(ctx context.Context, action, kind, ref string, p rewardGrant) (RewardData, error) {
	p.Action, p.BudgetDate = action, t.date.date
	p.Request.UserID = t.uid
	p.Request.MaxBalance = t.config.AntiAbuse.MaxActiveBonusBalance
	p.Request.CapPolicy = "reject"
	if action == checkingIn || action == claimingMinigame {
		p.Request.CapPolicy = "clip"
	}
	status := "committed"
	p.Request.Items = append([]coreclient.BonusGrantItem(nil), p.Request.Items...)
	items := p.Request.Items[:0]
	for _, item := range p.Request.Items {
		if item.Amount > 0 {
			items = append(items, item)
			p.ReservedBudget = p.ReservedBudget.Add(rewardDecimal(item.Amount))
		}
	}
	p.Request.Items = items
	if len(items) > 0 {
		status = "pending"
	}
	if p.Cost.Tickets != 0 || p.Cost.Coins != 0 {
		if err := sqlWriter(t.Tx).one(ctx, `UPDATE user_reward_wallets SET lottery_tickets=lottery_tickets-$2,farm_coins=farm_coins-$3,updated_at=now() WHERE user_id=$1 AND lottery_tickets >= $2 AND farm_coins >= $3`, t.uid, p.Cost.Tickets, p.Cost.Coins); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(p.Activity)
	if err != nil {
		return nil, err
	}
	if err = t.QueryRowContext(ctx, `INSERT INTO reward_activity_logs(user_id,activity_type,activity_date,ref_key,payload,status) VALUES($1,$2,$3::date,$4,$5,$6) RETURNING id`, t.uid, kind, t.date.date, ref, raw, status).Scan(&p.ActivityID); err != nil {
		return nil, err
	}
	activity := strconv.FormatInt(p.ActivityID, 10)
	key := fmt.Sprintf("%s:%d:%s", action, t.uid, activity)
	switch action {
	case drawingLottery, exchangingFarm:
		for i := range items {
			items[i].SourceRef = activity
		}
	case checkingIn, claimingMinigame:
		prefix := action
		if action == claimingMinigame {
			prefix = "minigame"
		}
		key = fmt.Sprintf("%s:%d:%s", prefix, t.uid, t.date.date)
		// A definitive rejection or a ledger-checked compensation can release a daily slot.
		// Do not overwrite the original Outbox or ask Core to replay a rejected body.
		if len(items) > 0 {
			var previous bool
			if err = t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ext_outbox_jobs WHERE kind=$1 AND operation_key=$2 AND status IN ('business_rejected','compensated'))`, grantKind, key).Scan(&previous); err != nil {
				return nil, err
			}
			if previous {
				key += ":" + activity
			}
		}
	}
	if action == drawingLottery && len(p.Rewards.CardRolls) > 0 {
		p.Rewards.CardRolls[0].IdemKey = "lottery:" + activity
	}
	if len(items) == 0 {
		if err := applyDeltas(ctx, sqlWriter(t.Tx), t.uid, p); err != nil {
			return nil, err
		}
		if err := fillWallet(ctx, t.QueryRowContext, t.uid, p.Response, action); err != nil {
			return nil, err
		}
		t.localDrops = p.Rewards
		return p.Response, nil
	}
	if err = t.consumeDailyBudget(ctx, p.ReservedBudget); err != nil {
		return nil, err
	}
	raw, err = json.Marshal(p)
	if err != nil {
		return nil, err
	}
	t.jobID, err = t.service.jobs.EnqueueSQLTx(ctx, t.Tx, grantKind, key, t.uid, raw)
	return nil, err
}

// walletWriter keeps Tx1's database/sql and Tx2's fenced pgx transaction on the
// same additive statements; a missing placeholder is an invariant failure, not success.
type walletWriter struct {
	exec func(context.Context, string, ...any) (int64, error)
}

func sqlWriter(tx *sql.Tx) walletWriter {
	return walletWriter{func(ctx context.Context, statement string, args ...any) (int64, error) {
		r, err := tx.ExecContext(ctx, statement, args...)
		if err != nil {
			return 0, err
		}
		return r.RowsAffected()
	}}
}
func pgWriter(tx pgx.Tx) walletWriter {
	return walletWriter{func(ctx context.Context, statement string, args ...any) (int64, error) {
		r, err := tx.Exec(ctx, statement, args...)
		return r.RowsAffected(), err
	}}
}
func (w walletWriter) one(ctx context.Context, statement string, args ...any) error {
	n, err := w.exec(ctx, statement, args...)
	if err == nil && n != 1 {
		return errors.New("reward mutation did not affect its expected row")
	}
	return err
}

type rowScanner interface{ Scan(...any) error }

func fillWallet[R rowScanner](ctx context.Context, query func(context.Context, string, ...any) R, uid int64, out RewardData, action string) error {
	if action == checkingIn {
		return nil
	}
	w := rewardWallet{}
	var raw []byte
	if err := query(ctx, `SELECT lottery_tickets,farm_coins,water_drops,seed_inventory FROM user_reward_wallets WHERE user_id=$1`, uid).Scan(&w.Tickets, &w.Coins, &w.Water, &raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &w.Seeds); err != nil {
		return err
	}
	if action == drawingLottery {
		out["remaining_tickets"] = w.Tickets
	}
	out["wallet"] = w.view()
	return nil
}

func applyDeltas(ctx context.Context, w walletWriter, uid int64, p rewardGrant) error {
	d := p.Rewards
	if p.Action == checkingIn {
		if err := w.one(ctx, `UPDATE user_reward_wallets SET lottery_tickets=lottery_tickets+$2,farm_coins=farm_coins+$3,water_drops=water_drops+$4,
   current_streak=$5,longest_streak=GREATEST(longest_streak,$5),total_checkins=total_checkins+1,last_checkin_date=$6::date,
   makeup_used_count=(CASE WHEN makeup_used_month=$7 THEN makeup_used_count ELSE 0 END)+$8,makeup_used_month=$7,updated_at=now() WHERE user_id=$1`, uid, d.Tickets, d.Coins, d.Water, d.Streak, p.CheckinDate, d.MakeupMonth, d.MakeupDelta); err != nil {
			return err
		}
	} else if d.Tickets != 0 || d.Coins != 0 || d.Water != 0 {
		if err := w.one(ctx, `UPDATE user_reward_wallets SET lottery_tickets=lottery_tickets+$2,farm_coins=farm_coins+$3,water_drops=water_drops+$4,updated_at=now() WHERE user_id=$1`, uid, d.Tickets, d.Coins, d.Water); err != nil {
			return err
		}
	}
	if d.Shards != 0 {
		return w.one(ctx, `INSERT INTO user_card_wallets(user_id,shards) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET shards=user_card_wallets.shards+EXCLUDED.shards,version=user_card_wallets.version+1,updated_at=now()`, uid, d.Shards)
	}
	return nil
}

func refundBudget(ctx context.Context, w walletWriter, date string, amount decimal.Decimal) error {
	if amount.IsZero() {
		return nil
	}
	if amount.IsNegative() {
		return errors.New("actual reward exceeds reserved budget")
	}
	return w.one(ctx, `UPDATE reward_daily_budgets SET issued_credit=issued_credit-$1,updated_at=now() WHERE budget_date=$2::date AND issued_credit >= $1`, amount.String(), date)
}

func lockPendingWallet(ctx context.Context, tx pgx.Tx, uid int64) error {
	var locked int64
	return tx.QueryRow(ctx, `SELECT user_id FROM user_reward_wallets WHERE user_id=$1 FOR UPDATE`, uid).Scan(&locked)
}

func decodeGrant(j outbox.Job) (rewardGrant, error) {
	var p rewardGrant
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return p, err
	}
	if p.Request.UserID != j.UserID || p.ActivityID <= 0 || !p.ReservedBudget.IsPositive() || len(p.Request.Items) == 0 {
		return p, errors.New("invalid reward outbox payload")
	}
	switch p.Action {
	case checkingIn, drawingLottery, exchangingFarm, claimingMinigame:
	default:
		return p, errors.New("invalid reward outbox action")
	}
	return p, nil
}

func parseGrantReceipt(p rewardGrant, raw []byte) (coreclient.BonusGrantResponse, error) {
	var r coreclient.BonusGrantResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, err
	}
	if len(r.Items) != len(p.Request.Items) || r.ActiveTotal < 0 || math.IsInf(r.ActiveTotal, 0) || math.IsNaN(r.ActiveTotal) || r.CurrentBucketExpiresAt.IsZero() || r.CurrentBucketKey != p.Request.Items[len(p.Request.Items)-1].BucketKey {
		return r, errors.New("invalid Core grant receipt")
	}
	for i, want := range p.Request.Items {
		got := r.Items[i]
		if got.ItemKey != want.ItemKey || got.Requested != want.Amount || got.BucketKey != want.BucketKey || !rewardMoney(got.Granted) || got.Granted > want.Amount || got.ExpiresAt.IsZero() || got.Clipped != (got.Granted < want.Amount) || (p.Request.CapPolicy == "reject" && got.Clipped) {
			return r, errors.New("invalid Core grant outcome")
		}
	}
	return r, nil
}

type committedReward struct {
	response RewardData
	drops    rewardDeltas
}

const bonusGrantTimeout = 6 * time.Second

func (s *RewardsService) grantHandler() outbox.Handler {
	return outbox.Handler{
		Send: func(ctx context.Context, j outbox.Job) outbox.Result {
			p, err := decodeGrant(j)
			if err != nil {
				return outbox.HTTPResult(422, nil)
			}
			grantCtx, cancel := context.WithTimeout(ctx, bonusGrantTimeout)
			r, err := s.core.GrantBonusCredits(grantCtx, j.OperationKey, p.Request)
			cancel()
			if err == nil && r.HTTPStatus == 200 {
				_, err = parseGrantReceipt(p, r.Body)
			}
			if err != nil {
				r.TransportError = err
			}
			return r
		},
		Resolve: func(j outbox.Job, d outbox.Decision, _ outbox.Result, isAsync bool) outbox.Decision {
			if isAsync && d.Status == outbox.BusinessRejected && d.Reason == "BUCKET_CLOSED" {
				p, err := decodeGrant(j)
				if err == nil && (p.Action == checkingIn || p.Action == claimingMinigame) {
					return outbox.Decision{Status: outbox.Committed, Reason: "late_bucket_closed"}
				}
			}
			return d
		},
		Finalize:   finalizeReward,
		Compensate: compensateReward,
		AfterCommit: func(ctx context.Context, j outbox.Job, _ outbox.Decision, r *outbox.Result, _ bool) {
			if result, ok := r.Value.(committedReward); ok && result.drops.CardSource != "" {
				result.response, _ = s.withCardDrops(ctx, j.UserID, result.drops.CardSource, result.response, nil, result.drops.CardRolls)
				r.Value = result
			}
		},
	}
}

func finalizeReward(ctx context.Context, tx pgx.Tx, j outbox.Job, d outbox.Decision, result *outbox.Result, _ bool) error {
	if d.Status == outbox.BusinessRejected {
		return compensateReward(ctx, tx, j)
	}
	p, err := decodeGrant(j)
	if err != nil {
		return err
	}
	if err = lockPendingWallet(ctx, tx, j.UserID); err != nil {
		return err
	}
	var receipt coreclient.BonusGrantResponse
	if d.Reason == "late_bucket_closed" {
		item := p.Request.Items[len(p.Request.Items)-1]
		receipt.CurrentBucketKey, receipt.CurrentBucketExpiresAt = item.BucketKey, item.ExpiresAt
	} else if receipt, err = parseGrantReceipt(p, result.Body); err != nil {
		return err
	}
	amounts := map[string]float64{}
	granted := decimal.Zero
	var clipped bool
	for _, i := range receipt.Items {
		amounts[i.ItemKey] = i.Granted
		granted = granted.Add(rewardDecimal(i.Granted))
		clipped = clipped || i.Clipped
	}
	w := pgWriter(tx)
	if err = applyDeltas(ctx, w, j.UserID, p); err != nil {
		return err
	}
	if err = refundBudget(ctx, w, p.BudgetDate, p.ReservedBudget.Sub(granted)); err != nil {
		return err
	}
	key, expires := receipt.CurrentBucketKey, receipt.CurrentBucketExpiresAt
	p.Response["bucket_key"], p.Response["expires_at"] = key, expires
	p.Response["granted"], p.Response["bucket_expires_at"] = rewardAmount(granted), expires
	switch p.Action {
	case checkingIn:
		day, streak := amounts["checkin_daily"], amounts["checkin_streak"]
		if err = w.one(ctx, `UPDATE user_checkin_records SET status='committed',final_credit=$3,streak_bonus_credit=$4,bucket_key=$5 WHERE user_id=$1 AND checkin_date=$2::date AND status='pending'`, j.UserID, p.CheckinDate, day, streak, key); err != nil {
			return err
		}
		p.Response["final_credit"], p.Response["streak_bonus_credit"], p.Response["balance_capped"], p.Response["total_bonus_balance"] = day, streak, clipped, receipt.ActiveTotal
		p.Activity["final_credit"], p.Activity["streak_bonus_credit"] = day, streak
	case drawingLottery:
		prize, ok := p.Response["prize"].(map[string]any)
		if !ok {
			return errors.New("missing lottery prize")
		}
		prize["amount"] = rewardAmount(granted)
		p.Response["balance_capped"] = clipped
		p.Activity["amount"] = rewardAmount(granted)
	case exchangingFarm:
		p.Response["reward_amount"], p.Response["balance_capped"] = rewardAmount(granted), clipped
		p.Activity["reward_amount"] = rewardAmount(granted)
		p.Activity["balance_capped"] = clipped
	case claimingMinigame:
		p.Response["bonus_credit_gained"] = rewardAmount(granted)
		p.Activity["bonus_credit_gained"] = rewardAmount(granted)
	}
	p.Activity["bucket_key"], p.Activity["expires_at"] = key, expires
	raw, err := json.Marshal(p.Activity)
	if err != nil {
		return err
	}
	if err = w.one(ctx, `UPDATE reward_activity_logs SET status='committed',payload=$3 WHERE id=$1 AND user_id=$2 AND status='pending'`, p.ActivityID, j.UserID, raw); err != nil {
		return err
	}
	if err = fillWallet(ctx, tx.QueryRow, j.UserID, p.Response, p.Action); err != nil {
		return err
	}
	result.Value = committedReward{p.Response, p.Rewards}
	return nil
}

func compensateReward(ctx context.Context, tx pgx.Tx, j outbox.Job) error {
	p, err := decodeGrant(j)
	if err != nil {
		return err
	}
	if err = lockPendingWallet(ctx, tx, j.UserID); err != nil {
		return err
	}
	w := pgWriter(tx)
	if p.Cost.Tickets != 0 || p.Cost.Coins != 0 {
		if err = w.one(ctx, `UPDATE user_reward_wallets SET lottery_tickets=lottery_tickets+$2,farm_coins=farm_coins+$3,updated_at=now() WHERE user_id=$1`, j.UserID, p.Cost.Tickets, p.Cost.Coins); err != nil {
			return err
		}
	}
	if p.Action == checkingIn {
		if err = w.one(ctx, `DELETE FROM user_checkin_records WHERE user_id=$1 AND checkin_date=$2::date AND status='pending'`, j.UserID, p.CheckinDate); err != nil {
			return err
		}
		if p.Network != "" {
			var checkins int
			if err = tx.QueryRow(ctx, `SELECT checkins FROM reward_checkin_networks WHERE checkin_date=$1::date AND network=$2::cidr FOR UPDATE`, p.CheckinDate, p.Network).Scan(&checkins); err != nil {
				return err
			}
			statement := `UPDATE reward_checkin_networks SET checkins=checkins-1 WHERE checkin_date=$1::date AND network=$2::cidr`
			if checkins == 1 {
				statement = `DELETE FROM reward_checkin_networks WHERE checkin_date=$1::date AND network=$2::cidr`
			}
			if err = w.one(ctx, statement, p.CheckinDate, p.Network); err != nil {
				return err
			}
		}
	}
	if err = refundBudget(ctx, w, p.BudgetDate, p.ReservedBudget); err != nil {
		return err
	}
	return w.one(ctx, `UPDATE reward_activity_logs SET status='compensated' WHERE id=$1 AND user_id=$2 AND status='pending'`, p.ActivityID, j.UserID)
}

var errRewardPending = newError(503, "REWARD_PENDING", "Reward is pending confirmation; check the rewards page before retrying")

func (s *RewardsService) finishSync(ctx context.Context, id int64) (RewardData, error) {
	decision, r, claimed, err := s.jobs.ProcessSync(ctx, id)
	if err != nil || !claimed {
		return nil, errRewardPending
	}
	switch decision.Status {
	case outbox.Committed:
		if result, ok := r.Value.(committedReward); ok {
			return result.response, nil
		}
	case outbox.BusinessRejected:
		if decision.Reason == "BUCKET_CLOSED" {
			return nil, rewardConflict(decision.Reason, "The current weekly bucket is closed")
		}
		// Match Core gameplay's feature-specific balance cap guidance.
		var action string
		rctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_ = s.pool.QueryRow(rctx, `SELECT payload->>'action' FROM ext_outbox_jobs WHERE id=$1`, id).Scan(&action)
		msg := "The active bonus balance cap has been reached"
		if action == drawingLottery {
			msg = "活跃免费余额空间不足，请先消耗部分免费额度后再抽奖"
		}
		if action == exchangingFarm {
			msg = "活跃免费余额空间不足，请先消耗部分免费额度后再兑换"
		}
		return nil, rewardConflict(decision.Reason, msg)
	}
	return nil, errRewardPending
}
