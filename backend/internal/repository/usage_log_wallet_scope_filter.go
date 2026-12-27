package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"entgo.io/ent/dialect"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const (
	walletScopePersonal = "personal"
	walletScopeTeam     = "team"
)

func normalizeUsageWalletScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case walletScopeTeam:
		return walletScopeTeam
	case walletScopePersonal:
		return walletScopePersonal
	default:
		return ""
	}
}

func walletScopeTeamExistsExpr(alias string) string {
	// Unqualified names inside EXISTS would bind to the attribution row itself.
	prefix := "usage_logs."
	if trimmed := strings.TrimSpace(alias); trimmed != "" {
		prefix = trimmed + "."
	}
	return "(EXISTS (SELECT 1 FROM team_usage_attributions tua WHERE tua.request_id = " + prefix + "request_id AND tua.api_key_id = " + prefix + "api_key_id) " +
		"OR EXISTS (SELECT 1 FROM team_wallet_ledger twl WHERE twl.ref_type = 'cli_gateway' AND twl.ref_id = " + prefix + "request_id))"
}

func appendWalletScopeWhereCondition(conditions []string, args []any, walletScope string, alias string) ([]string, []any) {
	switch normalizeUsageWalletScope(walletScope) {
	case walletScopeTeam:
		return append(conditions, walletScopeTeamExistsExpr(alias)), args
	case walletScopePersonal:
		return append(conditions, "NOT "+walletScopeTeamExistsExpr(alias)), args
	default:
		return conditions, args
	}
}

func appendWalletScopeQueryFilter(query string, args []any, walletScope string, alias string) (string, []any) {
	conditions, nextArgs := appendWalletScopeWhereCondition(nil, args, walletScope, alias)
	if len(conditions) == 0 {
		return query, nextArgs
	}
	return query + " AND " + conditions[0], nextArgs
}

func isUndefinedTableDBError(err error) bool {
	if err == nil {
		return false
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && string(pqErr.Code) == "42P01" {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "does not exist") || strings.Contains(msg, "no such table")
}

type teamWalletSummary struct {
	TeamID   int64
	TeamName string
}

// hydrateUsageLogTeamWallets populates TeamID / TeamName / WalletScope on usage logs
// in at most 2 lightweight batch queries (zero N+1), gracefully degrading if team tables
// are absent in stripped-down test schemas.
func (r *usageLogRepository) hydrateUsageLogTeamWallets(ctx context.Context, logs []service.UsageLog) error {
	if len(logs) == 0 || r.sql == nil {
		return nil
	}
	requestIDSet := make(map[string]struct{}, len(logs))
	requestIDs := make([]string, 0, len(logs))
	for i := range logs {
		logs[i].WalletScope = walletScopePersonal
		if rid := strings.TrimSpace(logs[i].RequestID); rid != "" {
			if _, seen := requestIDSet[rid]; !seen {
				requestIDSet[rid] = struct{}{}
				requestIDs = append(requestIDs, rid)
			}
		}
	}
	if len(requestIDs) == 0 {
		return nil
	}

	type reqKeyPair struct {
		RequestID string
		APIKeyID  int64
	}
	byReqKey := make(map[reqKeyPair]teamWalletSummary, len(requestIDs))
	rows, err := r.sql.QueryContext(ctx, `
		SELECT tua.request_id, tua.api_key_id, tua.team_id, COALESCE(t.name, '')
		FROM team_usage_attributions tua
		LEFT JOIN teams t ON t.id = tua.team_id
		WHERE tua.request_id = ANY($1)`, pq.Array(requestIDs))
	if err != nil {
		if !isUndefinedTableDBError(err) {
			return err
		}
	} else {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var rid, tname string
			var keyID, tid int64
			if scanErr := rows.Scan(&rid, &keyID, &tid, &tname); scanErr != nil {
				return scanErr
			}
			byReqKey[reqKeyPair{RequestID: rid, APIKeyID: keyID}] = teamWalletSummary{TeamID: tid, TeamName: tname}
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			return rowsErr
		}
	}

	// Also match CLI gateway team-wallet debits written to team_wallet_ledger (ref_type='cli_gateway').
	byCLIRef := make(map[string]teamWalletSummary)
	ledgerRows, err := r.sql.QueryContext(ctx, `
		SELECT twl.ref_id, twl.team_id, COALESCE(t.name, '')
		FROM team_wallet_ledger twl
		LEFT JOIN teams t ON t.id = twl.team_id
		WHERE twl.ref_type = 'cli_gateway' AND twl.ref_id = ANY($1)`, pq.Array(requestIDs))
	if err != nil {
		if !isUndefinedTableDBError(err) {
			return err
		}
	} else {
		defer func() { _ = ledgerRows.Close() }()
		for ledgerRows.Next() {
			var rid, tname string
			var tid int64
			if scanErr := ledgerRows.Scan(&rid, &tid, &tname); scanErr != nil {
				return scanErr
			}
			byCLIRef[rid] = teamWalletSummary{TeamID: tid, TeamName: tname}
		}
		if rowsErr := ledgerRows.Err(); rowsErr != nil {
			return rowsErr
		}
	}

	principalUserIDSet := make(map[int64]struct{})
	principalUserIDs := make([]int64, 0)
	for i := range logs {
		rid := strings.TrimSpace(logs[i].RequestID)
		if rid != "" {
			if info, ok := byReqKey[reqKeyPair{RequestID: rid, APIKeyID: logs[i].APIKeyID}]; ok {
				tid := info.TeamID
				logs[i].TeamID = &tid
				logs[i].TeamName = info.TeamName
				logs[i].WalletScope = walletScopeTeam
				continue
			}
			if info, ok := byCLIRef[rid]; ok {
				tid := info.TeamID
				logs[i].TeamID = &tid
				logs[i].TeamName = info.TeamName
				logs[i].WalletScope = walletScopeTeam
				continue
			}
		}
		if logs[i].UserID > 0 && logs[i].User != nil && service.IsTeamPrincipalEmail(logs[i].User.Email) {
			if _, seen := principalUserIDSet[logs[i].UserID]; !seen {
				principalUserIDSet[logs[i].UserID] = struct{}{}
				principalUserIDs = append(principalUserIDs, logs[i].UserID)
			}
		}
	}
	if len(principalUserIDs) == 0 {
		return nil
	}

	byPrincipal := make(map[int64]teamWalletSummary, len(principalUserIDs))
	teamRows, err := r.sql.QueryContext(ctx, `
		SELECT principal_user_id, id, COALESCE(name, '')
		FROM teams
		WHERE principal_user_id = ANY($1)`, pq.Array(principalUserIDs))
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil
		}
		return err
	}
	defer func() { _ = teamRows.Close() }()
	for teamRows.Next() {
		var principalID, tid int64
		var tname string
		if scanErr := teamRows.Scan(&principalID, &tid, &tname); scanErr != nil {
			return scanErr
		}
		byPrincipal[principalID] = teamWalletSummary{TeamID: tid, TeamName: tname}
	}
	if rowsErr := teamRows.Err(); rowsErr != nil {
		return rowsErr
	}
	for i := range logs {
		if logs[i].TeamID != nil {
			continue
		}
		if info, ok := byPrincipal[logs[i].UserID]; ok {
			tid := info.TeamID
			logs[i].TeamID = &tid
			logs[i].TeamName = info.TeamName
			logs[i].WalletScope = walletScopeTeam
		}
	}
	return nil
}

type teamKeyWalletSummary struct {
	TeamID           *int64
	TeamName         string
	BillingMode      string
	DefaultProjectID *int64
	BindingStatus    string
	HasActiveBinding bool
}

// attachTeamWalletBindings enriches user API keys with wallet routing mode and team-wallet metadata
// from api_key_wallet_policies + team_api_key_bindings in a single batch query.
func (r *apiKeyRepository) attachTeamWalletBindings(ctx context.Context, keys []service.APIKey) error {
	if len(keys) == 0 {
		return nil
	}
	apiKeyIDs := make([]int64, 0, len(keys))
	for i := range keys {
		keys[i].WalletScope = walletScopePersonal
		if keys[i].WalletBillingMode == "" {
			keys[i].WalletBillingMode = service.WalletBillingModePersonal
		}
		apiKeyIDs = append(apiKeyIDs, keys[i].ID)
	}
	if r.sql == nil || r.client == nil || r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}

	rows, err := r.sql.QueryContext(ctx, `
		SELECT
			k.id,
			COALESCE(wp.billing_mode, CASE WHEN b.api_key_id IS NOT NULL AND tp.user_id IS NOT NULL THEN 'team' ELSE 'personal' END),
			b.team_id,
			COALESCE(t.name, ''),
			b.default_project_id,
			COALESCE(b.status, '')
		FROM unnest($1::bigint[]) AS ids(id)
		JOIN api_keys k ON k.id = ids.id
		LEFT JOIN team_principals tp ON tp.user_id = k.user_id
		LEFT JOIN api_key_wallet_policies wp ON wp.api_key_id = k.id
		LEFT JOIN team_api_key_bindings b ON b.api_key_id = k.id AND b.status <> 'revoked'
		LEFT JOIN teams t ON t.id = b.team_id AND t.status <> 'archived' AND t.deleted_at IS NULL`, pq.Array(apiKeyIDs))
	if err != nil {
		if isUndefinedTableDBError(err) {
			// Fallback for stripped-down schemas before api_key_wallet_policies exists.
			return r.attachLegacyTeamWalletBindings(ctx, keys, apiKeyIDs)
		}
		return err
	}
	defer func() { _ = rows.Close() }()

	summaries := make(map[int64]teamKeyWalletSummary, len(keys))
	for rows.Next() {
		var keyID int64
		var mode, tname, bstatus string
		var tid, projID sql.NullInt64
		if scanErr := rows.Scan(&keyID, &mode, &tid, &tname, &projID, &bstatus); scanErr != nil {
			return scanErr
		}
		s := teamKeyWalletSummary{
			BillingMode:      service.NormalizeWalletBillingMode(mode),
			TeamName:         tname,
			BindingStatus:    bstatus,
			HasActiveBinding: tid.Valid && bstatus != "",
		}
		if tid.Valid {
			v := tid.Int64
			s.TeamID = &v
		}
		if projID.Valid {
			v := projID.Int64
			s.DefaultProjectID = &v
		}
		summaries[keyID] = s
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range keys {
		info, ok := summaries[keys[i].ID]
		if !ok {
			continue
		}
		keys[i].WalletBillingMode = info.BillingMode
		keys[i].TeamDefaultProjectID = info.DefaultProjectID
		keys[i].TeamBindingStatus = info.BindingStatus
		if info.BillingMode != service.WalletBillingModePersonal && info.TeamID != nil {
			tid := *info.TeamID
			keys[i].TeamID = &tid
			keys[i].TeamName = info.TeamName
			keys[i].WalletScope = walletScopeTeam
		} else {
			keys[i].TeamID = nil
			keys[i].TeamName = ""
			keys[i].WalletScope = walletScopePersonal
		}
	}
	return nil
}

func (r *apiKeyRepository) attachLegacyTeamWalletBindings(ctx context.Context, keys []service.APIKey, apiKeyIDs []int64) error {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT b.api_key_id, b.team_id, COALESCE(t.name, '')
		FROM team_api_key_bindings b
		LEFT JOIN teams t ON t.id = b.team_id
		WHERE b.api_key_id = ANY($1) AND b.status <> 'revoked'`, pq.Array(apiKeyIDs))
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil
		}
		return err
	}
	defer func() { _ = rows.Close() }()

	bindings := make(map[int64]teamWalletSummary, len(keys))
	for rows.Next() {
		var keyID, tid int64
		var tname string
		if scanErr := rows.Scan(&keyID, &tid, &tname); scanErr != nil {
			return scanErr
		}
		bindings[keyID] = teamWalletSummary{TeamID: tid, TeamName: tname}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for i := range keys {
		if info, ok := bindings[keys[i].ID]; ok {
			tid := info.TeamID
			keys[i].TeamID = &tid
			keys[i].TeamName = info.TeamName
			keys[i].WalletScope = walletScopeTeam
			keys[i].WalletBillingMode = service.WalletBillingModeTeam
		}
	}
	return nil
}
