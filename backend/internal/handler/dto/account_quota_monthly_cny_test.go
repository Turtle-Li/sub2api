package dto

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountFromServiceShallow_MonthlyQuotaAndCurrency(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	activeStart := now.Format(time.RFC3339)
	nextResetAt := now.AddDate(0, 1, 0).Format(time.RFC3339)
	expiredStart := now.Add(-35 * 24 * time.Hour).Format(time.RFC3339)

	acc := &service.Account{
		ID:       259,
		Name:     "Gemini 官方",
		Platform: service.PlatformGemini,
		Type:     service.AccountTypeAPIKey,
		Extra: map[string]any{
			"quota_currency":                 "CNY",
			"quota_monthly_limit":            700.0,
			"quota_monthly_used":             12.34,
			"quota_monthly_start":            activeStart,
			"quota_monthly_reset_mode":       "fixed",
			"quota_monthly_reset_day":        1,
			"quota_monthly_reset_hour":       0,
			"quota_monthly_reset_at":         nextResetAt,
			"quota_reset_timezone":           "Asia/Shanghai",
			"quota_notify_monthly_enabled":   true,
			"quota_notify_monthly_threshold": 100.0,
		},
	}

	out := AccountFromServiceShallow(acc)
	require.NotNil(t, out.QuotaCurrency)
	require.Equal(t, "CNY", *out.QuotaCurrency)
	require.NotNil(t, out.QuotaMonthlyLimit)
	require.InDelta(t, 700.0, *out.QuotaMonthlyLimit, 1e-9)
	require.NotNil(t, out.QuotaMonthlyUsed)
	require.InDelta(t, 12.34, *out.QuotaMonthlyUsed, 1e-9)
	require.NotNil(t, out.QuotaMonthlyResetMode)
	require.Equal(t, "fixed", *out.QuotaMonthlyResetMode)
	require.NotNil(t, out.QuotaMonthlyResetDay)
	require.Equal(t, 1, *out.QuotaMonthlyResetDay)
	require.NotNil(t, out.QuotaMonthlyResetHour)
	require.Equal(t, 0, *out.QuotaMonthlyResetHour)
	require.NotNil(t, out.QuotaResetTimezone)
	require.Equal(t, "Asia/Shanghai", *out.QuotaResetTimezone)
	require.NotNil(t, out.QuotaMonthlyResetAt)
	require.Equal(t, nextResetAt, *out.QuotaMonthlyResetAt)
	require.NotNil(t, out.QuotaNotifyMonthlyEnabled)
	require.True(t, *out.QuotaNotifyMonthlyEnabled)
	require.NotNil(t, out.QuotaNotifyMonthlyThreshold)
	require.InDelta(t, 100.0, *out.QuotaNotifyMonthlyThreshold, 1e-9)

	// Lite list item preserves all monthly + currency fields
	item := AccountListItemFromAccount(out)
	require.Equal(t, out.QuotaCurrency, item.QuotaCurrency)
	require.Equal(t, out.QuotaMonthlyLimit, item.QuotaMonthlyLimit)
	require.Equal(t, out.QuotaMonthlyUsed, item.QuotaMonthlyUsed)
	require.Equal(t, out.QuotaMonthlyResetMode, item.QuotaMonthlyResetMode)
	require.Equal(t, out.QuotaMonthlyResetDay, item.QuotaMonthlyResetDay)
	require.Equal(t, out.QuotaMonthlyResetAt, item.QuotaMonthlyResetAt)

	// Expired rolling monthly window displays 0 used
	expiredAcc := &service.Account{
		ID:       260,
		Platform: service.PlatformGemini,
		Type:     service.AccountTypeAPIKey,
		Extra: map[string]any{
			"quota_monthly_limit": 100.0,
			"quota_monthly_used":  88.0,
			"quota_monthly_start": expiredStart,
		},
	}
	expiredOut := AccountFromServiceShallow(expiredAcc)
	require.NotNil(t, expiredOut.QuotaCurrency)
	require.Equal(t, "USD", *expiredOut.QuotaCurrency)
	require.NotNil(t, expiredOut.QuotaMonthlyUsed)
	require.Zero(t, *expiredOut.QuotaMonthlyUsed)
}
