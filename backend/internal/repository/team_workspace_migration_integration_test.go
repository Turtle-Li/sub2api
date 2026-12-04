//go:build integration

package repository

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceMigrationTriggers(t *testing.T) {
	ctx := t.Context()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	var owner, principal, team, project, key int64
	var memberEmail = uuid.NewString() + "@example.com"
	newUser := func(email, hash string, id *int64) {
		t.Helper()
		require.NoError(t, tx.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES($1,$2) RETURNING id`, email, hash).Scan(id))
	}
	newUser(memberEmail, "fixture", &owner)
	newUser("team-principal-"+uuid.NewString()+service.TeamPrincipalEmailDomain, "!TEAM_PRINCIPAL_NO_LOGIN!", &principal)
	require.NoError(t, tx.QueryRowContext(ctx, `INSERT INTO teams(slug,name,owner_user_id,principal_user_id) VALUES($1,'Example',$2,$3) RETURNING id`, uuid.NewString(), owner, principal).Scan(&team))
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := tx.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO team_principals(user_id,team_id) VALUES($1,$2)`, principal, team)
	exec(`INSERT INTO team_members(team_id,user_id,role) VALUES($1,$2,'owner')`, team, owner)
	require.NoError(t, tx.QueryRowContext(ctx, `INSERT INTO team_projects(team_id,code,name,created_by_user_id) VALUES($1,'billing','Billing',$2) RETURNING id`, team, owner).Scan(&project))
	credential := "sk-fixture-" + uuid.NewString()
	require.NoError(t, tx.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'fixture') RETURNING id`, principal, credential).Scan(&key))
	exec(`INSERT INTO team_api_key_bindings(api_key_id,team_id,member_user_id,default_project_id,created_by_user_id) VALUES($1,$2,$3,$4,$3)`, key, team, owner, project)
	cacheKey := fmt.Sprintf("%x", sha256.Sum256([]byte(credential)))
	count := func() int {
		t.Helper()
		var n int
		require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_cache_invalidation_outbox WHERE cache_key=$1`, cacheKey).Scan(&n))
		return n
	}
	for _, mutation := range []struct {
		query string
		args  []any
	}{
		{`UPDATE teams SET daily_budget_cap=2 WHERE id=$1`, []any{team}},
		{`UPDATE team_members SET rpm_limit=5 WHERE team_id=$1 AND user_id=$2`, []any{team, owner}},
		{`UPDATE team_api_key_bindings SET concurrency_limit=4 WHERE api_key_id=$1`, []any{key}},
		{`UPDATE team_projects SET cost_center='ops' WHERE id=$1`, []any{project}},
		{`UPDATE users SET status='disabled' WHERE id=$1`, []any{owner}},
		{`UPDATE users SET deleted_at=NOW() WHERE id=$1`, []any{owner}},
	} {
		before := count()
		exec(mutation.query, mutation.args...)
		require.Equal(t, before+1, count(), mutation.query)
	}
	before := count()
	exec(`UPDATE team_api_key_bindings SET rpm_limit=rpm_limit WHERE api_key_id=$1`, key)
	exec(`UPDATE team_projects SET name='New label' WHERE id=$1`, project)
	require.Equal(t, before, count())
	exec(`UPDATE team_api_key_bindings SET status='revoked' WHERE api_key_id=$1`, key)
	for _, invalid := range []string{
		`DELETE FROM teams WHERE id=$1`,
		`UPDATE teams SET principal_user_id=0 WHERE id=$1`,
		`UPDATE team_api_key_bindings SET status='active' WHERE team_id=$1`,
		`UPDATE team_api_key_bindings SET api_key_id=0 WHERE team_id=$1`,
		`INSERT INTO team_invitations(team_id,token_hash,invite_type,role,expires_at,created_by_user_id) VALUES($1,'invalid','link','admin',NOW(),0)`,
	} {
		exec(`SAVEPOINT rejected`)
		_, err := tx.ExecContext(ctx, invalid, team)
		require.Error(t, err, invalid)
		exec(`ROLLBACK TO SAVEPOINT rejected`)
		exec(`RELEASE SAVEPOINT rejected`)
	}
	before = count()
	exec(`DELETE FROM team_api_key_bindings WHERE api_key_id=$1`, key)
	require.Equal(t, before+1, count())
	var value sql.NullString
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='team_workspace_enabled'`).Scan(&value))
	require.Equal(t, sql.NullString{String: "false", Valid: true}, value)
}
