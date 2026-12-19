package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSupportGapRedactionAndNormalization(t *testing.T) {
	t.Parallel()

	clean := RedactSupportSensitiveText("我的 key sk-abcdef1234567890XYZ 邮箱 a@b.com 手机 13912345678", 500)
	require.NotContains(t, clean, "sk-abcdef1234567890XYZ")
	require.NotContains(t, clean, "a@b.com")
	require.NotContains(t, clean, "13912345678")
	require.Contains(t, clean, "sk-***REDACTED***")

	h1 := NormalizeSupportGapHash("团队钱包余额怎么转？")
	h2 := NormalizeSupportGapHash("  团队钱包余额怎么转 ")
	h3 := NormalizeSupportGapHash("发票抬头开错了怎么作废")
	require.Equal(t, h1, h2)
	require.NotEqual(t, h1, h3)
}

func TestPendingRemindersIncludesAdminSupportKBGaps(t *testing.T) {
	t.Parallel()

	summary := BuildPendingRemindersSummary([]PendingReminderItem{
		{
			Key:        ReminderKeyAdminInvoiceRequests,
			Scope:      ReminderScopeAdmin,
			TargetPath: "/admin/orders/invoices",
			Count:      2,
		},
		{
			Key:        ReminderKeyAdminSupportKBGaps,
			Scope:      ReminderScopeAdmin,
			TargetPath: "/admin/support-kb",
			Count:      5,
		},
	})

	require.Equal(t, int64(7), summary.Total)
	require.Equal(t, int64(7), summary.Admin.Total)
	require.Equal(t, int64(2), summary.Admin.PendingInvoiceRequests)
	require.Equal(t, int64(5), summary.Admin.PendingSupportKBGaps)
	require.Equal(t, int64(5), summary.ByPath["/admin/support-kb"])
}
