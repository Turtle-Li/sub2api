package repository

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

// EnsureDirectorLedgerID provisions or returns the hidden single-ledger APIKey
// identity used by internal AI Director wallet calls (Web + CLI).
func (r *apiKeyRepository) EnsureDirectorLedgerID(ctx context.Context, user, group int64) (int64, error) {
	if user <= 0 || group <= 0 {
		return 0, errors.New("invalid director ledger owner")
	}
	var id int64
	err := scanSingleRow(ctx, r.sql, `INSERT INTO api_keys(user_id,group_id,key,name,status) VALUES($1,$2,$3,'AI Director wallet','active')
 ON CONFLICT(user_id,group_id) WHERE deleted_at IS NULL AND key LIKE 'director-ledger:%'
 DO UPDATE SET name=api_keys.name RETURNING id`, []any{user, group, service.DirectorLedgerPrefix + uuid.NewString()}, &id)
	return id, err
}
