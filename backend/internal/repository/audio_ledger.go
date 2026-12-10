package repository

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

// The partial unique index makes creation safe across concurrent gateway replicas.
// A no-op conflict update returns the winning row even under READ COMMITTED.
func (r *apiKeyRepository) EnsureAudioLedgerID(ctx context.Context, user, group int64) (int64, error) {
	if user <= 0 || group <= 0 {
		return 0, errors.New("invalid audio ledger owner")
	}
	var id int64
	err := scanSingleRow(ctx, r.sql, `INSERT INTO api_keys(user_id,group_id,key,name,status) VALUES($1,$2,$3,'Audio wallet','active')
 ON CONFLICT(user_id,group_id) WHERE deleted_at IS NULL AND key LIKE 'audio-ledger:%'
 DO UPDATE SET name=api_keys.name RETURNING id`, []any{user, group, service.AudioLedgerPrefix + uuid.NewString()}, &id)
	return id, err
}
