package repository

import (
	"context"
	"errors"
	"strings"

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
	prefix := ""
	if alias != "" {
		prefix = alias + "."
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

	for i := range logs {
		rid := strings.TrimSpace(logs[i].RequestID)
		if rid == "" {
			continue
		}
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
		}
	}
	return nil
}

// attachTeamWalletBindings enriches user API keys with team-wallet ownership metadata
// from team_api_key_bindings in a single batch query.
func (r *apiKeyRepository) attachTeamWalletBindings(ctx context.Context, keys []service.APIKey) error {
	if len(keys) == 0 {
		return nil
	}
	apiKeyIDs := make([]int64, 0, len(keys))
	for i := range keys {
		keys[i].WalletScope = walletScopePersonal
		apiKeyIDs = append(apiKeyIDs, keys[i].ID)
	}
	if r.sql == nil {
		return nil
	}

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
		}
	}
	return nil
}
