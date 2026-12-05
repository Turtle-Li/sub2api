package service

import (
	"context"
	"log/slog"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

const (
	OpsAlertMetricGroupDailyGrossProfit = "group_daily_gross_profit"
	FinanceLedgerDateLayout             = "2006-01-02"
)

// Modern Shanghai business dates use UTC+08:00 and do not follow host TZ.
var financeLedgerLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

type FinanceLedgerFilter struct {
	From, To           string // Inclusive Shanghai calendar dates.
	GroupID            int64
	Platform, Currency string
	Limit, Offset      int
}

type FinanceLedgerRow struct {
	Date                      string            `json:"date"`
	GroupID                   int64             `json:"group_id"`
	Platform                  string            `json:"platform"`
	AccountID                 int64             `json:"account_id"`
	Currency                  string            `json:"currency"`
	UsageCount                int64             `json:"usage_count"`
	PaidUsageCredits          string            `json:"paid_usage_credits"`
	BonusUsageCredits         string            `json:"bonus_usage_credits"`
	EstimatedUpstreamCost     string            `json:"estimated_upstream_cost"`
	BonusUpstreamCost         string            `json:"bonus_upstream_cost"`
	BonusUpstreamCostBySource map[string]string `json:"bonus_upstream_cost_by_source"`
	CashConversionRate        *string           `json:"cash_conversion_rate"`
	ConfirmedCashRevenue      *string           `json:"confirmed_cash_revenue"`
	AffiliateAccruedCredits   string            `json:"affiliate_accrued_credits"`
	AffiliateAccrual          *string           `json:"affiliate_accrual"`
	EstimatedGrossProfit      *string           `json:"estimated_gross_profit"`
	RefreshedAt               time.Time         `json:"refreshed_at"`
}

type FinanceRewardGrant struct {
	Date           string `json:"date"`
	SourceType     string `json:"source_type"`
	GrantedCredits string `json:"granted_credits"`
}

type FinanceBonusCurrencySummary struct {
	Currency                  string            `json:"currency"`
	BonusUsageCredits         string            `json:"bonus_usage_credits"`
	BonusUpstreamCost         string            `json:"bonus_upstream_cost"`
	BonusUpstreamCostBySource map[string]string `json:"bonus_upstream_cost_by_source"`
}

type FinanceLedgerPage struct {
	Rows               []FinanceLedgerRow            `json:"rows"`
	GlobalRewardGrants []FinanceRewardGrant          `json:"global_reward_grants"`
	BonusCostSummary   []FinanceBonusCurrencySummary `json:"bonus_cost_summary"`
	CompletedDates     []string                      `json:"completed_dates"`
	HasMore            bool                          `json:"has_more"`
}

type FinanceLedgerRepository interface {
	AggregateFinanceLedgerDay(ctx context.Context, date string, rebuild bool) error
	ListFinanceLedger(ctx context.Context, filter FinanceLedgerFilter) (FinanceLedgerPage, error)
	GroupDailyGrossProfit(ctx context.Context, date string, groupID int64, platform, currency string) (float64, bool, error)
}

func FinanceLedgerToday(now time.Time) time.Time {
	y, m, d := now.In(financeLedgerLocation).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, financeLedgerLocation)
}

func FinanceLedgerLatestCompletedDay(now time.Time) time.Time {
	// Let the asynchronous usage writer finish before closing the day.
	return FinanceLedgerToday(now.Add(-time.Hour)).AddDate(0, 0, -1)
}

func FinanceLedgerCurrency(currency string) bool {
	return currency == "USD" || currency == "CNY"
}

func (s *OpsService) ListFinanceLedger(ctx context.Context, filter FinanceLedgerFilter) (FinanceLedgerPage, error) {
	if s == nil || s.financeLedger == nil {
		return FinanceLedgerPage{}, infraerrors.ServiceUnavailable("FINANCE_LEDGER_UNAVAILABLE", "Finance ledger unavailable")
	}
	return s.financeLedger.ListFinanceLedger(ctx, filter)
}

func scheduleFinanceLedger(repo FinanceLedgerRepository, wheel *TimingWheelService) {
	if repo == nil || wheel == nil {
		return
	}
	run := func() {
		if !runtimegate.SharedWorkAllowed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		latest := FinanceLedgerLatestCompletedDay(time.Now())
		for i := 0; i < 7; i++ {
			if ctx.Err() != nil {
				break
			}
			date := latest.AddDate(0, 0, -i).Format(FinanceLedgerDateLayout)
			if err := repo.AggregateFinanceLedgerDay(ctx, date, false); err != nil {
				slog.Warn("finance_daily_ledger_aggregation_failed", "date", date, "error", err)
			}
		}
	}
	wheel.Schedule("finance:ledger:startup", time.Minute, run)
	wheel.ScheduleRecurring("finance:ledger", 15*time.Minute, run)
}
