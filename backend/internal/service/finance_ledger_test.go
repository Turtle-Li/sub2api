package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type financeLedgerAlertRepo struct {
	FinanceLedgerRepository
	date, platform, currency string
	group                    int64
	found                    bool
}

func (r *financeLedgerAlertRepo) GroupDailyGrossProfit(_ context.Context, date string, group int64, platform, currency string) (float64, bool, error) {
	r.date, r.group, r.platform, r.currency = date, group, platform, currency
	return -2.5, r.found, nil
}

func TestFinanceLedgerAlertUsesLastClosedDayAndOneCurrency(t *testing.T) {
	group := int64(8)
	now := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC) // 01:00 Shanghai, grace just elapsed.
	repo := &financeLedgerAlertRepo{found: true}
	evaluator := &OpsAlertEvaluatorService{opsService: &OpsService{financeLedger: repo}}
	rule := &OpsAlertRule{MetricType: OpsAlertMetricGroupDailyGrossProfit, Filters: map[string]any{"currency": "CNY"}}
	value, found, err := evaluator.computeOtherRuleMetric(t.Context(), rule, nil, now.Add(-time.Minute), now, "grok", &group)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, compareMetric(value, "<", -2.0))
	require.Equal(t, "2026-12-04", repo.date)
	require.Equal(t, group, repo.group)
	require.Equal(t, "CNY", repo.currency)
	require.Equal(t, "grok", repo.platform)
	repo.found = false
	_, found, err = evaluator.computeOtherRuleMetric(t.Context(), rule, nil, now.Add(-time.Minute), now, "grok", &group)
	require.NoError(t, err)
	require.False(t, found, "an unavailable estimate must not fire as a zero")
}
