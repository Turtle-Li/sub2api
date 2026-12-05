package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *TeamWorkspaceRepository) Projects(ctx context.Context, teamID, actor, after int64, limit int) ([]json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	return teamJSONRows(ctx, r.db, `SELECT CASE WHEN $4 THEN to_jsonb(p) || `+teamBudgetProjection("project", "p.id")+`
		ELSE jsonb_build_object('id',p.id,'code',p.code,'name',p.name,'cost_center',p.cost_center,'status',p.status) END
		FROM team_projects p JOIN teams t ON t.id=p.team_id WHERE p.team_id=$1 AND p.id>$2 AND ($4 OR p.status='active') ORDER BY p.id LIMIT $3`, teamID, after, limit, a.manager())
}

func (r *TeamWorkspaceRepository) WriteProject(ctx context.Context, teamID, actor, id int64, in service.TeamProjectInput, archive bool) (json.RawMessage, error) {
	if (!archive && id == 0 && (in.Code == nil || in.Name == nil)) || (in.Code != nil && !service.ValidTeamCode(*in.Code)) ||
		(in.Name != nil && !service.ValidTeamLabel(*in.Name, 120)) || (in.CostCenter != nil && len([]rune(*in.CostCenter)) > 64) ||
		(in.Description != nil && len(*in.Description) > 4000) || (in.AlertThresholdPct != nil && (*in.AlertThresholdPct < 0 || *in.AlertThresholdPct > 100)) {
		return nil, service.ErrTeamInvalid
	}
	for _, cap := range []*float64{in.DailyBudgetCap, in.MonthlyBudgetCap} {
		if cap != nil && (!service.ValidTeamAmount(*cap) || *cap < 0) {
			return nil, service.ErrTeamInvalid
		}
	}
	var doc json.RawMessage
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() {
			return service.ErrTeamForbidden
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		action := "project.update"
		switch {
		case archive:
			action = "project.archive"
			err = tx.QueryRowContext(ctx, `UPDATE team_projects p SET status='archived',updated_at=NOW() WHERE p.team_id=$1 AND p.id=$2 RETURNING to_jsonb(p)`, teamID, id).Scan(&doc)
		case id == 0:
			action = "project.create"
			err = tx.QueryRowContext(ctx, `INSERT INTO team_projects AS p(team_id,code,name,cost_center,description,daily_budget_cap,monthly_budget_cap,alert_threshold_pct,created_by_user_id)
				VALUES($1,$2,$3,COALESCE($4,''),COALESCE($5,''),COALESCE($6,0),COALESCE($7,0),COALESCE($8,80),$9) RETURNING id,to_jsonb(p)`,
				teamID, in.Code, in.Name, in.CostCenter, in.Description, in.DailyBudgetCap, in.MonthlyBudgetCap, in.AlertThresholdPct, actor).Scan(&id, &doc)
		default:
			err = tx.QueryRowContext(ctx, `UPDATE team_projects p SET code=COALESCE($3,code),name=COALESCE($4,name),cost_center=COALESCE($5,cost_center),
				description=COALESCE($6,description),daily_budget_cap=COALESCE($7,daily_budget_cap),monthly_budget_cap=COALESCE($8,monthly_budget_cap),
				alert_threshold_pct=COALESCE($9,alert_threshold_pct),updated_at=NOW() WHERE team_id=$1 AND id=$2 AND status='active' RETURNING to_jsonb(p)`,
				teamID, id, in.Code, in.Name, in.CostCenter, in.Description, in.DailyBudgetCap, in.MonthlyBudgetCap, in.AlertThresholdPct).Scan(&doc)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotFound
		}
		if err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT to_jsonb(p) || `+teamBudgetProjection("project", "p.id")+`
			FROM team_projects p JOIN teams t ON t.id=p.team_id WHERE p.team_id=$1 AND p.id=$2`, teamID, id).Scan(&doc); err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, actor, action, "project", id)
	})
	return doc, err
}

func (r *TeamWorkspaceRepository) TeamAudit(ctx context.Context, teamID, actor, after int64, limit int) ([]json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	if !a.manager() {
		return nil, service.ErrTeamForbidden
	}
	return teamJSONRows(ctx, r.db, `SELECT to_jsonb(l) FROM team_audit_logs l WHERE team_id=$1 AND id>$2 ORDER BY id LIMIT $3`, teamID, after, limit)
}

func (r *TeamWorkspaceRepository) SetGroups(ctx context.Context, teamID, actor int64, grants []service.TeamGroupGrant) error {
	if grants == nil || len(grants) > 500 {
		return service.ErrTeamInvalid
	}
	ids := make([]int64, 0, len(grants))
	seen := make(map[int64]bool, len(grants))
	for _, g := range grants {
		if g.GroupID <= 0 || seen[g.GroupID] || (g.RateMultiplier != nil && (!service.ValidTeamAmount(*g.RateMultiplier) || *g.RateMultiplier < 0.0001 || *g.RateMultiplier >= 1000000)) {
			return service.ErrTeamInvalid
		}
		ids = append(ids, g.GroupID)
		seen[g.GroupID] = true
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return r.write(ctx, func(tx *sql.Tx) error {
		// Groups precede the team/workspace wallet in the global lock order.
		rows, err := tx.QueryContext(ctx, `SELECT id FROM groups WHERE id=ANY($1) AND status='active' AND subscription_type='standard'
			AND deleted_at IS NULL ORDER BY id FOR SHARE`, pq.Array(ids))
		if err != nil {
			return err
		}
		found := 0
		for rows.Next() {
			found++
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		if found != len(ids) {
			return service.ErrTeamInvalid
		}
		a, err := readTeamAccess(ctx, tx, teamID, actor, true, true)
		if err != nil {
			return err
		}
		if a.status == "archived" {
			return service.ErrTeamInactive
		}
		var user int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, a.principalID).Scan(&user); err != nil {
			return err
		}
		data, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE teams SET allowed_group_ids=$2::jsonb,updated_at=NOW() WHERE id=$1`, teamID, string(data)); err != nil {
			return err
		}
		for _, table := range []string{"user_allowed_groups", "user_group_rate_multipliers"} {
			if _, err = tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE user_id=$1`, table), user); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO user_allowed_groups(user_id,group_id) SELECT $1,unnest($2::bigint[])`, user, pq.Array(ids)); err != nil {
			return err
		}
		for _, g := range grants {
			if g.RateMultiplier != nil {
				if _, err = tx.ExecContext(ctx, `INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES($1,$2,$3)`, user, g.GroupID, *g.RateMultiplier); err != nil {
					return err
				}
			}
		}
		return teamAudit(ctx, tx, teamID, actor, "team.allowed_groups", "team", teamID)
	})
}
