//go:build integration

package repository

import (
	"context"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func cleanupFinanceLedgerFixture(t *testing.T, date string, groupID, accountID int64, userIDs ...int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM finance_daily_ledger WHERE ledger_date=$1`,
			`DELETE FROM finance_daily_reward_grants WHERE ledger_date=$1`,
			`DELETE FROM finance_daily_ledger_runs WHERE ledger_date=$1`,
		} {
			_, err := integrationDB.ExecContext(ctx, q, date)
			require.NoError(t, err, q)
		}
		for _, uid := range userIDs {
			for _, q := range []string{
				`DELETE FROM usage_logs WHERE user_id=$1`,
				`DELETE FROM bonus_credit_ledger WHERE user_id=$1`,
				`DELETE FROM bonus_balance_buckets WHERE user_id=$1`,
				`DELETE FROM user_affiliate_ledger WHERE user_id=$1 OR source_user_id=$1`,
				`DELETE FROM payment_wallet_fundings WHERE user_id=$1`,
				`DELETE FROM payment_orders WHERE user_id=$1`,
				`DELETE FROM api_keys WHERE user_id=$1`,
			} {
				_, err := integrationDB.ExecContext(ctx, q, uid)
				require.NoError(t, err, q)
			}
		}
		for _, uid := range userIDs {
			_, err := integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, uid)
			require.NoError(t, err)
		}
		if accountID > 0 {
			_, err := integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, accountID)
			require.NoError(t, err)
		}
		if groupID > 0 {
			_, err := integrationDB.ExecContext(ctx, `DELETE FROM groups WHERE id=$1`, groupID)
			require.NoError(t, err)
		}
	})
}

func TestFinanceLedgerPostgres(t *testing.T) {
	ctx := t.Context()
	const date = "2026-11-20"
	const day = "2026-11-19T16:00:00Z" // 2026-11-20 00:00 Shanghai.
	const at = "2026-11-20T00:00:00Z"
	const expires = "2026-12-01T00:00:00Z"
	user := mustCreateUser(t, integrationEntClient, &service.User{Email: "finance-usage@example.test"})
	referrer := mustCreateUser(t, integrationEntClient, &service.User{Email: "finance-referrer@example.test"})
	unused := mustCreateUser(t, integrationEntClient, &service.User{Email: "finance-unused@example.test"})
	group := mustCreateGroup(t, integrationEntClient, &service.Group{Name: "Finance test group", Platform: service.PlatformOpenAI})
	account := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "Finance test account", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	cleanupFinanceLedgerFixture(t, date, group.ID, account.ID, user.ID, referrer.ID, unused.ID)
	key := mustCreateApiKey(t, integrationEntClient, &service.APIKey{UserID: user.ID, GroupID: &group.ID})

	funding := func(uid int64, currency string, paid, gift, cash, refundedPaid, reclaimedGift, refundedCash int, created string) int64 {
		t.Helper()
		var orderID int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO payment_orders(user_id,amount,pay_amount,status,expires_at)
		    VALUES($1,$2,$3,'COMPLETED',now()) RETURNING id`, uid, paid+gift, float64(cash)/100).Scan(&orderID))
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO payment_wallet_fundings(payment_order_id,user_id,paid_credit_amount,
		    gift_credit_amount,cash_paid_minor,currency,refunded_paid_amount,reclaimed_gift_amount,refunded_cash_minor,created_at)
		    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, orderID, uid, paid, gift, cash, currency, refundedPaid, reclaimedGift, refundedCash, created)
		require.NoError(t, err)
		return orderID
	}
	// Coupon-discounted real cash, gifted credits and a non-proportional refund.
	order := funding(user.ID, "CNY", 80, 20, 6000, 20, 5, 1000, "2026-10-21T16:00:00Z")
	// Exact 30-day boundary and exclusive end; these must not affect the ratio.
	_ = funding(user.ID, "CNY", 100, 0, 10000, 0, 0, 0, "2026-10-21T15:59:59Z")
	_ = funding(user.ID, "CNY", 100, 0, 10000, 0, 0, 0, "2026-11-20T16:00:00Z")
	_ = funding(user.ID, "USD", 10, 0, 500, 0, 0, 0, day)
	unusedOrder := funding(unused.ID, "CNY", 10, 0, 100, 10, 0, 100, day)

	_, err := integrationDB.ExecContext(ctx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,source_user_id,source_order_id,created_at)
	    VALUES($1,'accrue',1.5,$2,$3,$5),($1,'transfer',1.5,$2,NULL,$5),($1,'accrue',0.75,$4,$6,$5)`, referrer.ID, user.ID, order, unused.ID, at, unusedOrder)
	require.NoError(t, err)
	var bucketID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at)
	    VALUES($1,'2026-11',5,5,$2) RETURNING id`, user.ID, expires).Scan(&bucketID))
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO bonus_credit_ledger(user_id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,created_at)
	    VALUES($1,$2,'2026-11','grant','checkin','one',3,$3,$4),($1,$2,'2026-11','grant','farm','two',2,$3,'2026-11-20T01:00:00Z')`, user.ID, bucketID, expires, day)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,model,request_id,currency,total_cost,
	    actual_cost,bonus_cost,account_rate_multiplier,created_at) VALUES
	    ($1,$2,$3,$4,'model','finance-cny','CNY',4,12,3,1.5,$5),
	    ($1,$2,$3,$4,'model','finance-usd','USD',2,10,0,NULL,$5),
	    ($1,$2,$3,$4,'model','finance-next-day','CNY',20,20,0,NULL,'2026-11-20T16:00:00Z')`, user.ID, key.ID, account.ID, group.ID, at)
	require.NoError(t, err)

	repo := NewFinanceLedgerRepository(integrationDB)
	require.NoError(t, repo.AggregateFinanceLedgerDay(ctx, date, false))
	filter := service.FinanceLedgerFilter{From: date, To: date, GroupID: group.ID, Platform: service.PlatformOpenAI, Limit: 10}
	page, err := repo.ListFinanceLedger(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, []string{date}, page.CompletedDates)
	require.Len(t, page.Rows, 2)
	require.Len(t, page.GlobalRewardGrants, 2)
	require.Equal(t, "checkin", page.GlobalRewardGrants[0].SourceType)
	require.Equal(t, "farm", page.GlobalRewardGrants[1].SourceType)
	cny, usd := page.Rows[0], page.Rows[1]
	require.Equal(t, "CNY", cny.Currency)
	require.Equal(t, "USD", usd.Currency)
	require.EqualValues(t, 1, cny.UsageCount)
	assertNumber := func(s string, expected float64) {
		t.Helper()
		value, err := strconv.ParseFloat(s, 64)
		require.NoError(t, err)
		require.InDelta(t, expected, value, 1e-9)
	}
	assertNumber(cny.EstimatedUpstreamCost, 6)
	assertNumber(cny.BonusUpstreamCostBySource["checkin"], 1.5)
	assertNumber(cny.BonusUpstreamCost, 1.5)
	assertNumber(cny.PaidUsageCredits, 9)
	require.NotNil(t, cny.CashConversionRate)
	assertNumber(*cny.CashConversionRate, 50.0/110)
	require.NotNil(t, cny.ConfirmedCashRevenue)
	assertNumber(*cny.ConfirmedCashRevenue, 9*50.0/110)
	require.NotNil(t, cny.AffiliateAccrual)
	assertNumber(*cny.AffiliateAccrual, 1.5*50/110)
	require.NotNil(t, cny.EstimatedGrossProfit)
	assertNumber(*cny.EstimatedGrossProfit, 7.5*50/110-6)
	require.NotNil(t, usd.EstimatedGrossProfit)
	assertNumber(*usd.EstimatedGrossProfit, 3)
	value, available, err := repo.GroupDailyGrossProfit(ctx, date, group.ID, "", "CNY")
	require.NoError(t, err)
	require.True(t, available)
	require.InDelta(t, 7.5*50/110-6, value, 1e-9)

	// Scheduled retry skips a completed date; an explicit rebuild upserts the
	// same dimensions rather than double counting. The unallocated rebate remains.
	require.NoError(t, repo.AggregateFinanceLedgerDay(ctx, date, false))
	same, err := repo.ListFinanceLedger(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, page, same)
	require.NoError(t, repo.AggregateFinanceLedgerDay(ctx, date, true))
	filter.Limit = 1
	filter.Currency = "CNY"
	page, err = repo.ListFinanceLedger(ctx, filter)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	require.False(t, page.HasMore)
	require.Equal(t, cny.EstimatedGrossProfit, page.Rows[0].EstimatedGrossProfit)
	filter.Platform, filter.GroupID, filter.Limit = "unattributed", 0, 10
	page, err = repo.ListFinanceLedger(ctx, filter)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	assertNumber(page.Rows[0].AffiliateAccruedCredits, .75)
}

func TestFinanceLedgerUnknownRateAndMixedBonusSources(t *testing.T) {
	ctx := t.Context()
	const date = "2026-09-10"
	const expires = "2026-09-30T00:00:00Z"
	user := mustCreateUser(t, integrationEntClient, &service.User{Email: "finance-mixed@example.test"})
	group := mustCreateGroup(t, integrationEntClient, &service.Group{Name: "Finance mixed grants", Platform: service.PlatformOpenAI})
	account := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "Finance no-rate account", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	cleanupFinanceLedgerFixture(t, date, group.ID, account.ID, user.ID)
	key := mustCreateApiKey(t, integrationEntClient, &service.APIKey{UserID: user.ID, GroupID: &group.ID})
	var bucketID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at)
	    VALUES($1,'2026-09',5,5,$2) RETURNING id`, user.ID, expires).Scan(&bucketID))
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO bonus_credit_ledger(user_id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,created_at)
	    VALUES($1,$2,'2026-09','grant','checkin','mixed-a',3,$3,'2026-09-10T00:00:00Z'),
	          ($1,$2,'2026-09','grant','farm','mixed-b',2,$3,'2026-09-10T00:01:00Z')`, user.ID, bucketID, expires)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,model,request_id,currency,total_cost,
	    actual_cost,bonus_cost,created_at) VALUES
	    ($1,$2,$3,$4,'model','finance-mixed','CNY',4,12,3,'2026-09-10T00:02:00Z')`, user.ID, key.ID, account.ID, group.ID)
	require.NoError(t, err)
	repo := NewFinanceLedgerRepository(integrationDB)
	require.NoError(t, repo.AggregateFinanceLedgerDay(ctx, date, false))
	page, err := repo.ListFinanceLedger(ctx, service.FinanceLedgerFilter{From: date, To: date, GroupID: group.ID, Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	row := page.Rows[0]
	require.Nil(t, row.CashConversionRate)
	require.Nil(t, row.ConfirmedCashRevenue)
	require.Nil(t, row.EstimatedGrossProfit)
	require.Len(t, row.BonusUpstreamCostBySource, 1)
	bonus, err := strconv.ParseFloat(row.BonusUpstreamCostBySource["unattributed"], 64)
	require.NoError(t, err)
	require.EqualValues(t, 1, bonus)
	require.Len(t, page.BonusCostSummary, 1)
	require.Equal(t, "CNY", page.BonusCostSummary[0].Currency)
	assertNumber := func(raw string, want float64) {
		v, parseErr := strconv.ParseFloat(raw, 64)
		require.NoError(t, parseErr)
		require.InDelta(t, want, v, 1e-6)
	}
	assertNumber(page.BonusCostSummary[0].BonusUsageCredits, 3)
	assertNumber(page.BonusCostSummary[0].BonusUpstreamCost, 1)
	assertNumber(page.BonusCostSummary[0].BonusUpstreamCostBySource["unattributed"], 1)
	_, available, err := repo.GroupDailyGrossProfit(ctx, date, group.ID, "", "CNY")
	require.NoError(t, err)
	require.False(t, available)
}
