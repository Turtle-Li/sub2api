package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildPendingRemindersSummary_AggregatesTeamAdminAndFutureDomains(t *testing.T) {
	t.Parallel()

	team2 := int64(2)
	team5 := int64(5)
	summary := BuildPendingRemindersSummary([]PendingReminderItem{
		{
			Key:        ReminderKeyTeamVoiceQuotaRequests,
			Scope:      ReminderScopeTeam,
			TargetPath: "/teams",
			TargetTab:  "voices",
			TeamID:     &team2,
			TeamName:   "Core Team",
			Count:      3,
		},
		{
			Key:        ReminderKeyAdminInvoiceRequests,
			Scope:      ReminderScopeAdmin,
			TargetPath: "/admin/orders/invoices",
			Count:      2,
		},
		{
			// Future extensible reminder domain rolls up cleanly without code changes on the client.
			Key:        "admin_refund_manual_review",
			Scope:      ReminderScopeAdmin,
			TargetPath: "/admin/orders/refunds",
			Count:      1,
		},
		{
			// Zero-count items are ignored.
			Key:        ReminderKeyTeamVoiceQuotaRequests,
			Scope:      ReminderScopeTeam,
			TargetPath: "/teams",
			TeamID:     &team5,
			Count:      0,
		},
	})

	require.Equal(t, int64(6), summary.Total)
	require.Len(t, summary.Items, 3)
	require.Equal(t, int64(3), summary.ByPath["/teams"])
	require.Equal(t, int64(2), summary.ByPath["/admin/orders/invoices"])
	require.Equal(t, int64(1), summary.ByPath["/admin/orders/refunds"])
	require.Equal(t, int64(3), summary.ByPath["/admin/orders"], "nested admin order reminders roll up to collapsible parent path")

	require.Equal(t, int64(3), summary.Team.Total)
	require.Equal(t, int64(3), summary.Team.ByTeamID[2].PendingVoiceRequests)
	require.Equal(t, int64(3), summary.Team.ByTeamID[2].Total)
	require.NotContains(t, summary.Team.ByTeamID, int64(5))

	require.Equal(t, int64(3), summary.Admin.Total)
	require.Equal(t, int64(2), summary.Admin.PendingInvoiceRequests)
}
