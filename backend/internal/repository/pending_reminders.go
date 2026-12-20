package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type pendingReminderCollectInput struct {
	actor       int64
	isSiteAdmin bool
	includeTeam bool
}

type pendingReminderCollector func(ctx context.Context, q teamQueryer, in pendingReminderCollectInput) ([]service.PendingReminderItem, error)

// pendingReminderCollectors is the ordered registry of pending-approval reminder providers.
// Future actionable items (e.g. refund manual reviews, team join approvals, enterprise reviews)
// can be added here and automatically surface in the unified /api/v1/reminders/summary feed.
var pendingReminderCollectors = []pendingReminderCollector{
	collectTeamVoiceQuotaReminders,
	collectAdminInvoiceReminders,
	collectAdminSupportGapReminders,
	collectAdminTeamVoiceCapacityReminders,
}

func (r *TeamWorkspaceRepository) PendingReminders(ctx context.Context, actor int64, isSiteAdmin bool, includeTeam bool) (*service.PendingRemindersSummary, error) {
	if r == nil || r.db == nil || actor <= 0 {
		return service.NewEmptyPendingRemindersSummary(), nil
	}
	in := pendingReminderCollectInput{
		actor:       actor,
		isSiteAdmin: isSiteAdmin,
		includeTeam: includeTeam,
	}
	items := make([]service.PendingReminderItem, 0, 4)
	for _, collect := range pendingReminderCollectors {
		collected, err := collect(ctx, r.db, in)
		if err != nil {
			return nil, err
		}
		items = append(items, collected...)
	}
	return service.BuildPendingRemindersSummary(items), nil
}

func collectTeamVoiceQuotaReminders(ctx context.Context, q teamQueryer, in pendingReminderCollectInput) ([]service.PendingReminderItem, error) {
	if !in.includeTeam || in.actor <= 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT r.team_id, COALESCE(t.name, ''), COUNT(*)
		FROM team_voice_quota_requests r
		JOIN team_members m
		  ON m.team_id = r.team_id
		 AND m.user_id = $1
		 AND m.status = 'active'
		 AND m.role IN ('owner', 'admin')
		JOIN teams t
		  ON t.id = r.team_id
		 AND t.status = 'active'
		 AND t.deleted_at IS NULL
		WHERE r.status = 'pending'
		GROUP BY r.team_id, t.name
		ORDER BY r.team_id ASC`, in.actor)
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []service.PendingReminderItem
	for rows.Next() {
		var teamID, count int64
		var teamName string
		if scanErr := rows.Scan(&teamID, &teamName, &count); scanErr != nil {
			return nil, scanErr
		}
		if count <= 0 {
			continue
		}
		tid := teamID
		items = append(items, service.PendingReminderItem{
			Key:        service.ReminderKeyTeamVoiceQuotaRequests,
			Scope:      service.ReminderScopeTeam,
			TargetPath: "/teams",
			TargetTab:  "voices",
			TeamID:     &tid,
			TeamName:   teamName,
			Count:      count,
		})
	}
	return items, rows.Err()
}

func collectAdminInvoiceReminders(ctx context.Context, q teamQueryer, in pendingReminderCollectInput) ([]service.PendingReminderItem, error) {
	if !in.isSiteAdmin {
		return nil, nil
	}
	var count int64
	err := q.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM payment_invoice_requests
		WHERE status IN ('PENDING', 'PROCESSING')`).Scan(&count)
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil, nil
		}
		return nil, err
	}
	if count <= 0 {
		return nil, nil
	}
	return []service.PendingReminderItem{
		{
			Key:        service.ReminderKeyAdminInvoiceRequests,
			Scope:      service.ReminderScopeAdmin,
			TargetPath: "/admin/orders/invoices",
			Count:      count,
		},
	}, nil
}

func collectAdminTeamVoiceCapacityReminders(ctx context.Context, q teamQueryer, in pendingReminderCollectInput) ([]service.PendingReminderItem, error) {
	if !in.isSiteAdmin {
		return nil, nil
	}
	var count int64
	err := q.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM team_voice_capacity_requests r
		JOIN teams t
		  ON t.id = r.team_id
		 AND t.status = 'active'
		 AND t.deleted_at IS NULL
		WHERE r.status = 'pending'`).Scan(&count)
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil, nil
		}
		return nil, err
	}
	if count <= 0 {
		return nil, nil
	}
	return []service.PendingReminderItem{
		{
			Key:        service.ReminderKeyAdminTeamVoiceCapacityRequest,
			Scope:      service.ReminderScopeAdmin,
			TargetPath: "/admin/teams",
			TargetTab:  "voice-capacity",
			Count:      count,
		},
	}, nil
}
