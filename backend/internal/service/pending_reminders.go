package service

import (
	"context"
	"strings"
)

const (
	ReminderScopeTeam  = "team"
	ReminderScopeAdmin = "admin"
	ReminderScopeUser  = "user"

	ReminderKeyTeamVoiceQuotaRequests        = "team_voice_quota_requests"
	ReminderKeyAdminInvoiceRequests          = "admin_invoice_requests"
	ReminderKeyAdminSupportKBGaps            = "admin_support_kb_gaps"
	ReminderKeyAdminTeamVoiceCapacityRequest = "admin_team_voice_capacity_requests"
)

// PendingReminderItem represents a single actionable reminder bucket.
// New reminder domains (e.g. refund reviews, support tickets, approval workflows)
// can register a collector emitting items with target_path and count, and the
// frontend navigation badges automatically light up without wiring new endpoints.
type PendingReminderItem struct {
	Key        string `json:"key"`
	Scope      string `json:"scope"`
	TargetPath string `json:"target_path"`
	TargetTab  string `json:"target_tab,omitempty"`
	TeamID     *int64 `json:"team_id,omitempty"`
	TeamName   string `json:"team_name,omitempty"`
	Count      int64  `json:"count"`
}

type TeamPendingReminderSummary struct {
	Total                int64 `json:"total"`
	PendingVoiceRequests int64 `json:"pending_voice_requests"`
}

type PendingRemindersTeamSection struct {
	Total    int64                                `json:"total"`
	ByTeamID map[int64]TeamPendingReminderSummary `json:"by_team_id"`
}

type PendingRemindersAdminSection struct {
	Total                           int64 `json:"total"`
	PendingInvoiceRequests          int64 `json:"pending_invoice_requests"`
	PendingSupportKBGaps            int64 `json:"pending_support_kb_gaps"`
	PendingTeamVoiceCapacityRequest int64 `json:"pending_team_voice_capacity_requests"`
}

type PendingRemindersSummary struct {
	Total  int64                        `json:"total"`
	Items  []PendingReminderItem        `json:"items"`
	ByPath map[string]int64             `json:"by_path"`
	Team   PendingRemindersTeamSection  `json:"team"`
	Admin  PendingRemindersAdminSection `json:"admin"`
}

// PendingReminderStore is an optional extension implemented by TeamWorkspaceRepository
// for aggregating actionable pending reminders across team and admin domains.
type PendingReminderStore interface {
	PendingReminders(ctx context.Context, actor int64, isSiteAdmin bool, includeTeam bool) (*PendingRemindersSummary, error)
}

func NewEmptyPendingRemindersSummary() *PendingRemindersSummary {
	return &PendingRemindersSummary{
		Items:  []PendingReminderItem{},
		ByPath: map[string]int64{},
		Team: PendingRemindersTeamSection{
			ByTeamID: map[int64]TeamPendingReminderSummary{},
		},
	}
}

// BuildPendingRemindersSummary aggregates collected reminder items into path,
// team, and admin buckets for fast frontend rendering.
func BuildPendingRemindersSummary(items []PendingReminderItem) *PendingRemindersSummary {
	summary := NewEmptyPendingRemindersSummary()
	for _, item := range items {
		if item.Count <= 0 {
			continue
		}
		summary.Items = append(summary.Items, item)
		summary.Total += item.Count

		path := strings.TrimSpace(item.TargetPath)
		if path != "" {
			summary.ByPath[path] += item.Count
			// Roll up nested admin section items onto their collapsible parent nav path
			// (e.g. /admin/orders/invoices -> /admin/orders) so collapsed groups also show a badge.
			if parent := reminderParentNavPath(path); parent != "" && parent != path {
				summary.ByPath[parent] += item.Count
			}
		}

		switch item.Scope {
		case ReminderScopeTeam:
			summary.Team.Total += item.Count
			if item.TeamID != nil && *item.TeamID > 0 {
				entry := summary.Team.ByTeamID[*item.TeamID]
				entry.Total += item.Count
				if item.Key == ReminderKeyTeamVoiceQuotaRequests {
					entry.PendingVoiceRequests += item.Count
				}
				summary.Team.ByTeamID[*item.TeamID] = entry
			}
		case ReminderScopeAdmin:
			summary.Admin.Total += item.Count
			switch item.Key {
			case ReminderKeyAdminInvoiceRequests:
				summary.Admin.PendingInvoiceRequests += item.Count
			case ReminderKeyAdminSupportKBGaps:
				summary.Admin.PendingSupportKBGaps += item.Count
			case ReminderKeyAdminTeamVoiceCapacityRequest:
				summary.Admin.PendingTeamVoiceCapacityRequest += item.Count
			}
		}
	}
	return summary
}

func reminderParentNavPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/admin/orders/"):
		return "/admin/orders"
	case strings.HasPrefix(path, "/admin/channels/"):
		return "/admin/channels"
	case strings.HasPrefix(path, "/admin/affiliates/"):
		return "/admin/affiliates"
	case path == "/admin/risk-control" || path == "/admin/prompt-audit":
		return "/admin/security-audit"
	default:
		return ""
	}
}
