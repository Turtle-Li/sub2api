package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// Checking only the payload is not enough: an older or incomplete gateway
// caller must not settle a team-owned key as a normal personal debit.
func validateTeamBillingOwnershipTx(ctx context.Context, tx *sql.Tx, cmds []*service.UsageBillingCommand, applied []bool) error {
	var unclassifiedKeys []int64
	var userID int64
	for i, c := range cmds {
		if applied[i] && c.TeamBilling == nil {
			userID = c.UserID
			unclassifiedKeys = append(unclassifiedKeys, c.APIKeyID)
		}
	}
	if len(unclassifiedKeys) == 0 {
		return nil
	}
	var team bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_principals WHERE user_id=$1)
	 OR EXISTS(
		SELECT 1
		FROM api_keys k
		JOIN team_principals p ON p.user_id = k.user_id
		WHERE k.id = ANY($2::bigint[])
	 )`, userID, pq.Array(unclassifiedKeys)).Scan(&team)
	if err != nil {
		return err
	}
	if team {
		return service.ErrTeamSettlementUnavailable
	}
	return nil
}

type teamCounterKey struct {
	scope       string
	id          int64
	period, key string
}

type teamCounterIncrement struct {
	amount    decimal.Decimal
	count     int64
	cap       decimal.Decimal
	threshold int
}

func applyTeamBillingPostDeductTx(ctx context.Context, tx *sql.Tx, cmds []*service.UsageBillingCommand, applied []bool, splits map[*service.UsageBillingCommand]teamBillingSplitReceipt) (err error) {
	var teamID, userID int64
	var entries []*service.UsageBillingCommand
	for i, c := range cmds {
		if !applied[i] || c.TeamBilling == nil {
			continue
		}
		if teamID == 0 {
			teamID, userID = c.TeamBilling.Policy.TeamID, c.UserID
		}
		if teamID <= 0 || teamID != c.TeamBilling.Policy.TeamID || userID != c.UserID || !c.DisallowBonusBalance || c.SubscriptionCost != 0 || c.SubscriptionID != nil || c.VideoCount != 0 {
			return service.ErrTeamSettlementUnavailable
		}
		entries = append(entries, c)
	}
	if len(entries) == 0 {
		return nil
	}
	for i, c := range cmds {
		if applied[i] && c.TeamBilling == nil {
			return service.ErrTeamSettlementUnavailable
		}
	}
	var after, bonus decimal.Decimal
	// Recover the durable numeric, not the rounded float on ApplyResult. For a
	// zero-cost command this is also the user lock before writing counters.
	if err = tx.QueryRowContext(ctx, `SELECT u.balance,u.bonus_balance FROM users u JOIN team_principals p ON p.user_id=u.id
		JOIN teams t ON t.id=p.team_id AND t.principal_user_id=u.id WHERE u.id=$1 AND t.id=$2 FOR NO KEY UPDATE OF u`, userID, teamID).Scan(&after, &bonus); err != nil {
		return err
	}
	if !bonus.IsZero() {
		return service.ErrTeamSettlementUnavailable
	}
	counters := make(map[teamCounterKey]teamCounterIncrement)
	total := decimal.Zero
	ids := make([][2]any, 0, len(entries))
	var newest time.Time
	var newestPolicy service.APIKeyTeamSnapshot
	var lowThreshold decimal.Decimal
	for _, c := range entries {
		b := c.TeamBilling
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_api_key_bindings b JOIN api_keys k ON k.id=b.api_key_id
			WHERE b.api_key_id=$1 AND b.team_id=$2
			  AND (k.user_id=$3 OR (b.key_scope='member' AND k.user_id=b.member_user_id))
			  AND b.member_user_id IS NOT DISTINCT FROM $4::bigint)`, c.APIKeyID, teamID, userID, b.Policy.MemberUserID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return service.ErrTeamSettlementUnavailable
		}
		receipt := splits[c]
		cost := receipt.billable
		total = total.Add(receipt.wallet)
		ids = append(ids, [2]any{c.RequestID, c.APIKeyID})
		if b.At.After(newest) {
			newest = b.At
			newestPolicy = b.Policy
			lowThreshold = decimal.NewFromFloat(b.Policy.LowBalanceAlertThreshold)
		}
		dimensions, err := b.BudgetDimensionsForKey(c.APIKeyID)
		if err != nil {
			return err
		}
		for _, d := range dimensions {
			key := teamCounterKey{d.Scope, d.ID, d.Period, d.Key}
			entry := counters[key]
			entry.amount = entry.amount.Add(cost)
			entry.count++
			entry.cap = decimal.NewFromFloat(d.Cap)
			entry.threshold = d.AlertThresholdPct
			counters[key] = entry
		}
	}
	keys := make([]teamCounterKey, 0, len(counters))
	for key := range counters {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.scope != b.scope {
			return a.scope < b.scope
		}
		if a.id != b.id {
			return a.id < b.id
		}
		if a.period != b.period {
			return a.period < b.period
		}
		return a.key < b.key
	})
	for _, k := range keys {
		v := counters[k]
		var spent decimal.Decimal
		if err = tx.QueryRowContext(ctx, `INSERT INTO team_budget_counters(team_id,scope_type,scope_id,period_type,period_key,spent_amount,request_count)
			VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(team_id,scope_type,scope_id,period_type,period_key) DO UPDATE
			SET spent_amount=team_budget_counters.spent_amount+EXCLUDED.spent_amount,request_count=team_budget_counters.request_count+EXCLUDED.request_count,updated_at=NOW()
			RETURNING spent_amount`, teamID, k.scope, k.id, k.period, k.key, v.amount, v.count).Scan(&spent); err != nil {
			return err
		}
		if v.cap.IsPositive() {
			before := spent.Sub(v.amount)
			if before.LessThan(v.cap) && spent.GreaterThanOrEqual(v.cap) {
				if err = teamUsageAlert(ctx, tx, teamID, "budget_exceeded", k, 100, v.cap, spent); err != nil {
					return err
				}
			}
			threshold := v.cap.Mul(decimal.NewFromInt(int64(v.threshold))).Shift(-2)
			if v.threshold > 0 && v.threshold < 100 && before.LessThan(threshold) && spent.GreaterThanOrEqual(threshold) {
				if err = teamUsageAlert(ctx, tx, teamID, "budget_threshold", k, v.threshold, v.cap, spent); err != nil {
					return err
				}
			}
		}
	}
	for _, c := range entries {
		b := c.TeamBilling
		split := splits[c]
		var projectID *int64
		var projectCode, center string
		if b.Project != nil {
			projectID = &b.Project.ID
			projectCode, center = b.Project.Code, b.Project.CostCenter
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO team_usage_attributions(team_id,request_id,api_key_id,member_user_id,project_id,
			project_code,cost_center,group_id,platform,model,billing_mode,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,
			image_count,total_cost,actual_cost,debited_amount,created_at,subscription_cycle_id,subscription_seat_id,billable_amount,seat_debited,pool_debited,wallet_debited,unfunded_amount)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27)
			ON CONFLICT(request_id,api_key_id) DO NOTHING`, teamID, c.RequestID, c.APIKeyID, b.Policy.MemberUserID, projectID, projectCode, center,
			b.GroupID, b.Platform, c.Model, b.BillingMode, c.InputTokens, c.OutputTokens, c.CacheCreationTokens, c.CacheReadTokens, c.ImageCount,
			b.TotalCost, b.ActualCost, split.seatDebit.Add(split.poolDebit).Add(split.wallet), b.At, split.cycle, split.seat,
			split.billable, split.seatDebit, split.poolDebit, split.wallet, split.unfunded); err != nil {
			return err
		}
	}
	if !total.IsPositive() {
		return nil
	}
	before := after.Add(total)
	if lowThreshold.IsPositive() && before.GreaterThanOrEqual(lowThreshold) && after.LessThan(lowThreshold) {
		at, err := newestPolicy.BudgetTime(newest)
		if err != nil {
			return err
		}
		if err = teamUsageAlert(ctx, tx, teamID, "low_balance", teamCounterKey{"team", teamID, "daily", at.Format("2006-01-02")}, 0, lowThreshold, after); err != nil {
			return err
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if a[0] != b[0] {
			as, _ := a[0].(string)
			bs, _ := b[0].(string)
			return as < bs
		}
		ai, _ := a[1].(int64)
		bi, _ := b[1].(int64)
		return ai < bi
	})
	bytes, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(bytes)
	kind := "usage_debit"
	if len(entries) > 1 {
		kind = "usage_batch_debit"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO team_wallet_ledger(team_id,entry_type,amount,balance_before,balance_after,ref_type,ref_id,idempotency_key,metadata)
		VALUES($1,$2,$3,$4,$5,'usage',$6::text,'usage:'||$6::text,jsonb_build_object('request_count',$7::bigint))`, teamID, kind, total.Neg(), before, after, hex.EncodeToString(hash[:]), len(entries))
	return err
}

func teamUsageAlert(ctx context.Context, tx *sql.Tx, teamID int64, kind string, key teamCounterKey, threshold int, cap, spent decimal.Decimal) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO team_budget_alert_outbox(team_id,alert_kind,scope_type,scope_id,period_type,period_key,threshold_pct,budget_cap,spent_amount)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, teamID, kind, key.scope, key.id, key.period, key.key, threshold, cap, spent)
	return err
}
