package repository

import (
	"context"
	"time"

	"entgo.io/ent/dialect"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *userRepository) rejectTeamPrincipalIDs(ctx context.Context, ids []int64) error {
	if r.client == nil || r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	var exists bool
	exec := txAwareSQLExecutor(ctx, r.sql, r.client)
	if err := scanSingleRow(ctx, exec, `SELECT EXISTS (SELECT 1 FROM team_principals WHERE user_id=ANY($1::bigint[]))`, []any{pq.Array(ids)}, &exists); err != nil {
		return err
	}
	if exists {
		return service.ErrTeamPrincipalProtected
	}
	return nil
}

func (r *userRepository) DashboardTeamPrincipalCounts(ctx context.Context, now time.Time, liveActivity bool) (out service.DashboardTeamPrincipalCounts, err error) {
	if r.client == nil || r.client.Driver().Dialect() != dialect.Postgres {
		return out, nil
	}
	day := timezone.StartOfDay(now)
	hour := now.UTC().Truncate(time.Hour)
	err = scanSingleRow(ctx, r.sql, `SELECT COUNT(*), COUNT(*) FILTER (WHERE u.created_at >= $1),
	 COUNT(*) FILTER (WHERE $5::boolean AND EXISTS(SELECT 1 FROM usage_logs l WHERE l.user_id=p.user_id AND l.created_at >= $1 AND l.created_at < $2)),
	 COUNT(*) FILTER (WHERE $5::boolean AND EXISTS(SELECT 1 FROM usage_logs l WHERE l.user_id=p.user_id AND l.created_at >= $3 AND l.created_at < $4))
	 FROM team_principals p JOIN users u ON u.id=p.user_id WHERE u.deleted_at IS NULL`,
		[]any{day, day.AddDate(0, 0, 1), hour, hour.Add(time.Hour), liveActivity}, &out.Total, &out.Today, &out.ActiveToday, &out.ActiveHour)
	return out, err
}

func (r *userRepository) loadUsersTeamConcurrencySummaries(ctx context.Context, ids []int64, users map[int64]*service.User) error {
	if len(ids) == 0 || r.client == nil || r.client.Driver().Dialect() != dialect.Postgres || r.sql == nil {
		return nil
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT
		m.user_id,
		t.id,
		t.name,
		m.role,
		COALESCE(m.concurrency_limit, 0),
		CASE WHEN pu.concurrency <= 0 THEN 0 ELSE GREATEST(pu.concurrency, COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level = ums.level WHERE ums.user_id = pu.id), pu.concurrency)) END
		FROM team_members m
		JOIN teams t ON t.id = m.team_id
		JOIN users pu ON pu.id = t.principal_user_id AND pu.deleted_at IS NULL
		WHERE m.user_id = ANY($1::bigint[])
		  AND m.status = 'active'
		  AND t.status = 'active'
		  AND t.deleted_at IS NULL`, pq.Array(ids))
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil
		}
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var uid, teamID int64
		var teamName, teamRole string
		var memberLimit, teamTotal int
		if err := rows.Scan(&uid, &teamID, &teamName, &teamRole, &memberLimit, &teamTotal); err != nil {
			return err
		}
		u := users[uid]
		if u == nil {
			continue
		}
		effectiveMember := service.ResolveEffectiveTeamMemberConcurrency(memberLimit, u.EffectiveConcurrency())
		if effectiveMember <= 0 {
			effectiveMember = teamTotal
		} else if teamTotal > 0 && effectiveMember > teamTotal {
			effectiveMember = teamTotal
		}
		u.TeamConcurrency = &service.UserTeamConcurrencySummary{
			TeamID:                     teamID,
			TeamName:                   teamName,
			TeamRole:                   teamRole,
			MemberConcurrencyLimit:     memberLimit,
			EffectiveMemberConcurrency: effectiveMember,
			TeamTotalConcurrency:       teamTotal,
		}
	}
	return rows.Err()
}
