package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type financeLedgerRepository struct{ db *sql.DB }

func NewFinanceLedgerRepository(db *sql.DB) service.FinanceLedgerRepository {
	return &financeLedgerRepository{db: db}
}

// Rebuild atomically snapshots the source ledgers. The date lock is independent
// of billing and prevents concurrent workers from replacing the same snapshot.
func (r *financeLedgerRepository) AggregateFinanceLedgerDay(ctx context.Context, date string, rebuild bool) error {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(174968370, ($1::date - DATE '2000-01-01'))`, date).Scan(&locked); err != nil || !locked {
		return err
	}
	var alreadyDone bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM finance_daily_ledger_runs WHERE ledger_date=$1::date)`, date).Scan(&alreadyDone); err != nil {
		return err
	}
	if alreadyDone && !rebuild {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout = '60s'`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL work_mem = '16MB'`); err != nil {
		return err
	}
	// transaction_timestamp() is the same across aggregate tables and the run
	// receipt. Prune only disappeared dimensions, e.g. after a source correction.
	if _, err := tx.ExecContext(ctx, aggregateFinanceLedgerDaySQL, date); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, aggregateFinanceRewardGrantsSQL, date); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM finance_daily_ledger WHERE ledger_date=$1::date AND refreshed_at<>transaction_timestamp()`, date); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM finance_daily_reward_grants WHERE ledger_date=$1::date AND refreshed_at<>transaction_timestamp()`, date); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO finance_daily_ledger_runs(ledger_date, refreshed_at)
		VALUES($1::date, transaction_timestamp()) ON CONFLICT (ledger_date) DO UPDATE SET refreshed_at=EXCLUDED.refreshed_at`, date); err != nil {
		return err
	}
	return tx.Commit()
}

const aggregateFinanceLedgerDaySQL = `
WITH boundaries AS (
    SELECT $1::date::timestamp AT TIME ZONE 'Asia/Shanghai' AS starts,
           ($1::date + 1)::timestamp AT TIME ZONE 'Asia/Shanghai' AS ends,
           ($1::date - 29)::timestamp AT TIME ZONE 'Asia/Shanghai' AS funding_starts
), rates AS (
    SELECT f.currency::text AS currency,
           SUM(f.cash_paid_minor - f.refunded_cash_minor)::numeric / 100
             / NULLIF(SUM(f.paid_credit_amount + f.gift_credit_amount), 0) AS rate
    FROM payment_wallet_fundings f CROSS JOIN boundaries d
    WHERE f.created_at >= d.funding_starts AND f.created_at < d.ends AND f.currency IN ('USD','CNY')
    GROUP BY f.currency
), uses AS MATERIALIZED (
    SELECT l.user_id, COALESCE(l.group_id, 0) AS group_id, a.platform, l.account_id, l.currency,
           l.actual_cost - l.bonus_cost AS paid, l.bonus_cost AS bonus,
           l.total_cost * COALESCE(l.account_rate_multiplier, 1) AS cost,
           CASE WHEN l.bonus_cost > 0 AND l.actual_cost > 0 THEN
             l.total_cost * COALESCE(l.account_rate_multiplier, 1) * LEAST(1, l.bonus_cost / l.actual_cost)
           ELSE 0 END AS bonus_cost,
           COALESCE(grant_source.source, 'unattributed') AS bonus_source
    FROM usage_logs l JOIN accounts a ON a.id = l.account_id CROSS JOIN boundaries d
    LEFT JOIN LATERAL (
        -- The usage receipt has no grant lineage. Only a sole possible source
        -- can be classified; a mixed or unavailable grant history stays unknown.
        SELECT CASE WHEN MIN(g.source_type) = MAX(g.source_type) THEN MIN(g.source_type) END AS source
        FROM bonus_credit_ledger g
        WHERE l.bonus_cost > 0 AND g.user_id = l.user_id AND g.event_type = 'grant'
          AND g.created_at <= l.created_at AND g.expires_at > l.created_at
    ) grant_source ON l.bonus_cost > 0
    WHERE l.created_at >= d.starts AND l.created_at < d.ends AND l.currency IN ('USD','CNY')
), usage_by_user AS (
    SELECT user_id, group_id, platform, account_id, currency,
           COUNT(*) AS usage_count, SUM(paid) AS paid, SUM(bonus) AS bonus, SUM(cost) AS cost, SUM(bonus_cost) AS bonus_cost
    FROM uses GROUP BY user_id, group_id, platform, account_id, currency
), usage_with_weights AS (
    SELECT *, SUM(GREATEST(paid,0)) OVER (PARTITION BY user_id,currency) AS user_weight FROM usage_by_user
), rebates AS (
    -- Source order identifies both the referred user and the recharge currency.
    -- Count accrual once, not a later transfer/unfreeze of the same entitlement.
    SELECT f.user_id, f.currency::text AS currency, SUM(GREATEST(a.amount - COALESCE(a.cancelled_amount, 0), 0)) AS amount
    FROM user_affiliate_ledger a JOIN payment_wallet_fundings f ON f.payment_order_id = a.source_order_id
    CROSS JOIN boundaries d
    WHERE a.created_at >= d.starts AND a.created_at < d.ends AND a.action = 'accrue' AND f.currency IN ('USD','CNY')
    GROUP BY f.user_id, f.currency
), dimensional AS (
    SELECT u.group_id, u.platform, u.account_id, u.currency, u.usage_count, u.paid, u.bonus, u.cost, u.bonus_cost,
           COALESCE(r.amount * GREATEST(u.paid,0) / NULLIF(u.user_weight,0), 0) AS rebate
    FROM usage_with_weights u LEFT JOIN rebates r USING (user_id,currency)
    UNION ALL
    SELECT 0, 'unattributed', 0, r.currency, 0, 0, 0, 0, 0, r.amount
    FROM rebates r WHERE NOT EXISTS (
        SELECT 1 FROM usage_with_weights u WHERE u.user_id=r.user_id AND u.currency=r.currency AND u.user_weight>0
    )
), totals AS (
    SELECT group_id, platform, account_id, currency, SUM(usage_count) AS usage_count,
           SUM(paid) AS paid, SUM(bonus) AS bonus, SUM(cost) AS cost, SUM(bonus_cost) AS bonus_cost, SUM(rebate) AS rebate
    FROM dimensional GROUP BY group_id,platform,account_id,currency
), source_sums AS (
    SELECT group_id,platform,account_id,currency,bonus_source,SUM(bonus_cost) AS cost
    FROM uses WHERE bonus>0 GROUP BY group_id,platform,account_id,currency,bonus_source
), sources AS (
    SELECT group_id,platform,account_id,currency,jsonb_object_agg(bonus_source,round(cost,12)::text) AS costs
    FROM source_sums GROUP BY group_id,platform,account_id,currency
), snapshot AS (
    SELECT t.*, COALESCE(s.costs,'{}'::jsonb) AS bonus_sources, r.rate,
           CASE WHEN t.paid=0 THEN 0 ELSE t.paid*r.rate END AS revenue,
           CASE WHEN t.rebate=0 THEN 0 ELSE t.rebate*r.rate END AS rebate_cash
    FROM totals t LEFT JOIN rates r USING(currency) LEFT JOIN sources s USING(group_id,platform,account_id,currency)
)
INSERT INTO finance_daily_ledger(ledger_date,group_id,platform,account_id,currency,usage_count,
    paid_usage_credits,bonus_usage_credits,estimated_upstream_cost,bonus_upstream_cost,bonus_upstream_cost_by_source,cash_conversion_rate,
    confirmed_cash_revenue,affiliate_accrued_credits,affiliate_accrual,estimated_gross_profit,refreshed_at)
SELECT $1::date,group_id,platform,account_id,currency,usage_count,paid,bonus,cost,round(bonus_cost,12),bonus_sources,round(rate,12),
       round(revenue,12),round(rebate,12),round(rebate_cash,12),round(revenue-cost-rebate_cash,12),transaction_timestamp()
FROM snapshot
ON CONFLICT (ledger_date,group_id,platform,account_id,currency) DO UPDATE SET
    usage_count=EXCLUDED.usage_count, paid_usage_credits=EXCLUDED.paid_usage_credits, bonus_usage_credits=EXCLUDED.bonus_usage_credits,
    estimated_upstream_cost=EXCLUDED.estimated_upstream_cost, bonus_upstream_cost=EXCLUDED.bonus_upstream_cost,
    bonus_upstream_cost_by_source=EXCLUDED.bonus_upstream_cost_by_source, cash_conversion_rate=EXCLUDED.cash_conversion_rate,
    confirmed_cash_revenue=EXCLUDED.confirmed_cash_revenue, affiliate_accrued_credits=EXCLUDED.affiliate_accrued_credits,
    affiliate_accrual=EXCLUDED.affiliate_accrual, estimated_gross_profit=EXCLUDED.estimated_gross_profit, refreshed_at=EXCLUDED.refreshed_at`

const aggregateFinanceRewardGrantsSQL = `
INSERT INTO finance_daily_reward_grants(ledger_date,source_type,granted_credits,refreshed_at)
SELECT $1::date,source_type,SUM(amount),transaction_timestamp() FROM bonus_credit_ledger
WHERE event_type='grant' AND created_at >= ($1::date::timestamp AT TIME ZONE 'Asia/Shanghai')
  AND created_at < (($1::date+1)::timestamp AT TIME ZONE 'Asia/Shanghai')
GROUP BY source_type
ON CONFLICT (ledger_date,source_type) DO UPDATE SET granted_credits=EXCLUDED.granted_credits, refreshed_at=EXCLUDED.refreshed_at`

func (r *financeLedgerRepository) ListFinanceLedger(ctx context.Context, filter service.FinanceLedgerFilter) (service.FinanceLedgerPage, error) {
	result := service.FinanceLedgerPage{
		Rows:               []service.FinanceLedgerRow{},
		GlobalRewardGrants: []service.FinanceRewardGrant{},
		BonusCostSummary:   []service.FinanceBonusCurrencySummary{},
		CompletedDates:     []string{},
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT ledger_date::text,group_id,platform,account_id,currency,usage_count,
	    paid_usage_credits,bonus_usage_credits,estimated_upstream_cost,bonus_upstream_cost,bonus_upstream_cost_by_source,cash_conversion_rate,
	    confirmed_cash_revenue,affiliate_accrued_credits,affiliate_accrual,estimated_gross_profit,refreshed_at
	    FROM finance_daily_ledger WHERE ledger_date BETWEEN $1::date AND $2::date
	      AND ($3=0 OR group_id=$3) AND ($4='' OR platform=$4) AND ($5='' OR currency=$5)
	    ORDER BY ledger_date DESC,group_id,platform,account_id,currency LIMIT $6 OFFSET $7`,
		filter.From, filter.To, filter.GroupID, filter.Platform, filter.Currency, filter.Limit+1, filter.Offset)
	if err != nil {
		return result, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row service.FinanceLedgerRow
		var sources []byte
		if err := rows.Scan(&row.Date, &row.GroupID, &row.Platform, &row.AccountID, &row.Currency, &row.UsageCount,
			&row.PaidUsageCredits, &row.BonusUsageCredits, &row.EstimatedUpstreamCost, &row.BonusUpstreamCost, &sources,
			&row.CashConversionRate, &row.ConfirmedCashRevenue, &row.AffiliateAccruedCredits, &row.AffiliateAccrual,
			&row.EstimatedGrossProfit, &row.RefreshedAt); err != nil {
			return result, err
		}
		if err := json.Unmarshal(sources, &row.BonusUpstreamCostBySource); err != nil {
			return result, err
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(result.Rows) > filter.Limit {
		result.HasMore = true
		result.Rows = result.Rows[:filter.Limit]
	}
	grants, err := tx.QueryContext(ctx, `SELECT ledger_date::text,source_type,granted_credits FROM finance_daily_reward_grants
	    WHERE ledger_date BETWEEN $1::date AND $2::date ORDER BY ledger_date DESC,source_type`, filter.From, filter.To)
	if err != nil {
		return result, err
	}
	defer func() { _ = grants.Close() }()
	for grants.Next() {
		var grant service.FinanceRewardGrant
		if err := grants.Scan(&grant.Date, &grant.SourceType, &grant.GrantedCredits); err != nil {
			return result, err
		}
		result.GlobalRewardGrants = append(result.GlobalRewardGrants, grant)
	}
	if err := grants.Err(); err != nil {
		return result, err
	}
	bonusRows, err := tx.QueryContext(ctx, `
		WITH filtered AS (
			SELECT currency, bonus_usage_credits, bonus_upstream_cost, bonus_upstream_cost_by_source
			FROM finance_daily_ledger
			WHERE ledger_date BETWEEN $1::date AND $2::date
			  AND ($3=0 OR group_id=$3) AND ($4='' OR platform=$4) AND ($5='' OR currency=$5)
		), by_source AS (
			SELECT f.currency, kv.key AS source_type, SUM((kv.value)::numeric) AS cost
			FROM filtered f, LATERAL jsonb_each_text(f.bonus_upstream_cost_by_source) kv
			GROUP BY f.currency, kv.key
		), source_json AS (
			SELECT currency, jsonb_object_agg(source_type, to_jsonb(cost::text)) AS by_source
			FROM by_source
			GROUP BY currency
		)
		SELECT f.currency,
		       COALESCE(SUM(f.bonus_usage_credits), 0)::text,
		       COALESCE(SUM(f.bonus_upstream_cost), 0)::text,
		       COALESCE(sj.by_source, '{}'::jsonb)
		FROM filtered f
		LEFT JOIN source_json sj ON sj.currency = f.currency
		GROUP BY f.currency, sj.by_source
		HAVING SUM(f.bonus_usage_credits) > 0 OR SUM(f.bonus_upstream_cost) > 0
		ORDER BY f.currency`,
		filter.From, filter.To, filter.GroupID, filter.Platform, filter.Currency)
	if err != nil {
		return result, err
	}
	defer func() { _ = bonusRows.Close() }()
	for bonusRows.Next() {
		var item service.FinanceBonusCurrencySummary
		var sources []byte
		if err := bonusRows.Scan(&item.Currency, &item.BonusUsageCredits, &item.BonusUpstreamCost, &sources); err != nil {
			return result, err
		}
		if err := json.Unmarshal(sources, &item.BonusUpstreamCostBySource); err != nil {
			return result, err
		}
		result.BonusCostSummary = append(result.BonusCostSummary, item)
	}
	if err := bonusRows.Err(); err != nil {
		return result, err
	}
	dates, err := tx.QueryContext(ctx, `SELECT ledger_date::text FROM finance_daily_ledger_runs
	    WHERE ledger_date BETWEEN $1::date AND $2::date ORDER BY ledger_date DESC`, filter.From, filter.To)
	if err != nil {
		return result, err
	}
	defer func() { _ = dates.Close() }()
	for dates.Next() {
		var date string
		if err := dates.Scan(&date); err != nil {
			return result, err
		}
		result.CompletedDates = append(result.CompletedDates, date)
	}
	if err := dates.Err(); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func (r *financeLedgerRepository) GroupDailyGrossProfit(ctx context.Context, date string, groupID int64, platform, currency string) (float64, bool, error) {
	var value sql.NullFloat64
	// Unknown account-level revenue makes the entire scoped margin unknown.
	err := r.db.QueryRowContext(ctx, `SELECT CASE WHEN COUNT(*)=COUNT(estimated_gross_profit) THEN SUM(estimated_gross_profit) END
	    FROM finance_daily_ledger WHERE ledger_date=$1::date AND group_id=$2 AND ($3='' OR platform=$3) AND currency=$4`,
		date, groupID, platform, currency).Scan(&value)
	return value.Float64, value.Valid, err
}
