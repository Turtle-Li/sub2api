package repository

import (
	"context"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *userRepository) loadTeamCreationPolicies(ctx context.Context, ids []int64, users map[int64]*service.User) error {
	for _, user := range users {
		user.TeamCreationBillingMode = service.TeamBillingBalance
	}
	if len(ids) == 0 || r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	q := txAwareSQLExecutor(ctx, r.sql, r.client)
	if q == nil {
		return fmt.Errorf("user team creation policy: SQL executor is not configured")
	}
	// Probing first in an Ent transaction avoids aborting it on a fixture or
	// rolling-upgrade database where this additive table has not been created.
	if _, baseDriver := r.client.Driver().(*entsql.Driver); dbent.TxFromContext(ctx) != nil || (!baseDriver && r.sql == nil) {
		var available bool
		if err := scanSingleRow(ctx, q, `SELECT to_regclass('user_team_creation_policies') IS NOT NULL`, nil, &available); err != nil || !available {
			return err
		}
	}
	rows, err := q.QueryContext(ctx, `SELECT user_id,billing_mode FROM user_team_creation_policies WHERE user_id=ANY($1::bigint[])`, pq.Array(ids))
	var missing *pq.Error
	if errors.As(err, &missing) && missing.Code == "42P01" {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var mode string
		if err = rows.Scan(&id, &mode); err != nil {
			return err
		}
		if user := users[id]; user != nil {
			user.TeamCreationBillingMode = mode
		}
	}
	return rows.Err()
}

func saveUserTeamCreationPolicy(ctx context.Context, client *dbent.Client, id int64, mode string) error {
	if !service.ValidTeamBillingMode(mode) {
		return service.ErrTeamInvalid
	}
	if client.Driver().Dialect() != dialect.Postgres {
		// Legacy non-PostgreSQL fixtures have no policy table and retain the
		// implicit default. Never silently drop an explicit non-default policy.
		if mode == service.TeamBillingBalance {
			return nil
		}
		return fmt.Errorf("user team creation policies require PostgreSQL")
	}
	q, ok := client.Driver().(sqlQueryExecutor)
	if !ok {
		return fmt.Errorf("user team creation policy: SQL executor is not configured")
	}
	_, err := q.ExecContext(ctx, `INSERT INTO user_team_creation_policies(user_id,billing_mode) VALUES($1,$2)
		ON CONFLICT(user_id) DO UPDATE SET billing_mode=EXCLUDED.billing_mode,updated_at=NOW()`, id, mode)
	return err
}
