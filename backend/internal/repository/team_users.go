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
