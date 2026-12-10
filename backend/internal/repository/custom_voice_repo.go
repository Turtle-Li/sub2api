package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type customVoiceSQLExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type customVoiceRepository struct {
	sql customVoiceSQLExecutor
}

// NewCustomVoiceRepository returns a PostgreSQL-backed UserCustomVoiceRepository.
func NewCustomVoiceRepository(db *sql.DB) service.UserCustomVoiceRepository {
	return &customVoiceRepository{sql: db}
}

const userCustomVoiceColumns = `id, public_id, user_id, api_key_id, group_id, account_id, provider, platform,
 target_model, preferred_name, description, language, upstream_voice_id, status, metadata, created_at, updated_at, enrollment_operation_id IS NOT NULL`

func (r *customVoiceRepository) Create(ctx context.Context, voice *service.UserCustomVoice) error {
	metaBytes := []byte("{}")
	if len(voice.Metadata) > 0 {
		b, err := json.Marshal(voice.Metadata)
		if err != nil {
			return err
		}
		metaBytes = b
	}
	row := r.sql.QueryRowContext(ctx, `
INSERT INTO user_custom_voices (
	public_id, user_id, api_key_id, group_id, account_id, provider, platform,
	target_model, preferred_name, description, language, upstream_voice_id, status, metadata
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING id, created_at, updated_at`,
		voice.PublicID,
		voice.UserID,
		voice.APIKeyID,
		voice.GroupID,
		voice.AccountID,
		voice.Provider,
		voice.Platform,
		voice.TargetModel,
		voice.PreferredName,
		voice.Description,
		voice.Language,
		voice.UpstreamVoiceID,
		voice.Status,
		metaBytes,
	)
	if err := row.Scan(&voice.ID, &voice.CreatedAt, &voice.UpdatedAt); err != nil {
		if strings.Contains(err.Error(), "23505") || strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			return service.ErrCustomVoiceExists
		}
		return err
	}
	voice.VoiceID = voice.PublicID
	return nil
}

func (r *customVoiceRepository) GetForUser(ctx context.Context, userID int64, voiceID string) (*service.UserCustomVoice, error) {
	row := r.sql.QueryRowContext(ctx, `SELECT `+userCustomVoiceColumns+`
FROM user_custom_voices
WHERE user_id = $1 AND deleted_at IS NULL AND (public_id = $2 OR upstream_voice_id = $2)
ORDER BY id DESC
LIMIT 1`, userID, voiceID)
	rec, err := scanUserCustomVoice(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrCustomVoiceNotFound
		}
		return nil, err
	}
	return rec, nil
}

func (r *customVoiceRepository) FindActiveOwnerByVoiceID(ctx context.Context, voiceID string) (int64, bool, error) {
	var ownerID int64
	err := r.sql.QueryRowContext(ctx, `
SELECT user_id
FROM user_custom_voices
WHERE (deleted_at IS NULL OR status='disabled_locally') AND (public_id = $1 OR upstream_voice_id = $1)
ORDER BY id DESC
LIMIT 1`, voiceID).Scan(&ownerID)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return ownerID, true, nil
}

func (r *customVoiceRepository) ListForUser(ctx context.Context, userID int64, filter service.CustomVoiceListFilter) ([]*service.UserCustomVoice, error) {
	query := `SELECT ` + userCustomVoiceColumns + ` FROM user_custom_voices WHERE user_id = $1 AND deleted_at IS NULL`
	args := []any{userID}
	argIdx := 2
	if tm := strings.TrimSpace(filter.TargetModel); tm != "" {
		query += fmt.Sprintf(` AND target_model = $%d`, argIdx)
		args = append(args, tm)
		argIdx++
	}
	if prov := strings.TrimSpace(filter.Provider); prov != "" {
		query += fmt.Sprintf(` AND provider = $%d`, argIdx)
		args = append(args, prov)
		argIdx++
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = service.CustomVoiceDefaultLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	query += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]*service.UserCustomVoice, 0)
	for rows.Next() {
		rec, err := scanUserCustomVoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *customVoiceRepository) UpdateMetadataForUser(ctx context.Context, userID int64, voiceID, preferredName, description string) (*service.UserCustomVoice, error) {
	row := r.sql.QueryRowContext(ctx, `
UPDATE user_custom_voices
SET preferred_name = CASE WHEN $3 <> '' THEN $3 ELSE preferred_name END,
    description = CASE WHEN $4 <> '' THEN $4 ELSE description END,
    updated_at = NOW()
WHERE user_id = $1 AND deleted_at IS NULL AND (public_id = $2 OR upstream_voice_id = $2)
RETURNING `+userCustomVoiceColumns,
		userID, voiceID, preferredName, description)
	rec, err := scanUserCustomVoice(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrCustomVoiceNotFound
		}
		return nil, err
	}
	return rec, nil
}

func (r *customVoiceRepository) SoftDeleteForUser(ctx context.Context, userID int64, voiceID string) error {
	res, err := r.sql.ExecContext(ctx, `
UPDATE user_custom_voices
SET deleted_at = NOW(), status = 'deleted', updated_at = NOW()
WHERE user_id = $1 AND deleted_at IS NULL AND (public_id = $2 OR upstream_voice_id = $2)`,
		userID, voiceID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrCustomVoiceNotFound
	}
	return nil
}

type customVoiceRowScanner interface {
	Scan(dest ...any) error
}

func scanUserCustomVoice(scanner customVoiceRowScanner) (*service.UserCustomVoice, error) {
	var (
		rec      service.UserCustomVoice
		apiKeyID sql.NullInt64
		groupID  sql.NullInt64
		metaRaw  []byte
	)
	if err := scanner.Scan(
		&rec.ID,
		&rec.PublicID,
		&rec.UserID,
		&apiKeyID,
		&groupID,
		&rec.AccountID,
		&rec.Provider,
		&rec.Platform,
		&rec.TargetModel,
		&rec.PreferredName,
		&rec.Description,
		&rec.Language,
		&rec.UpstreamVoiceID,
		&rec.Status,
		&metaRaw,
		&rec.CreatedAt,
		&rec.UpdatedAt,
		&rec.WalletEnrollment,
	); err != nil {
		return nil, err
	}
	if apiKeyID.Valid && !rec.WalletEnrollment {
		v := apiKeyID.Int64
		rec.APIKeyID = &v
	}
	if groupID.Valid {
		v := groupID.Int64
		rec.GroupID = &v
	}
	if len(metaRaw) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(metaRaw, &meta); err == nil && len(meta) > 0 {
			rec.Metadata = meta
		}
	}
	rec.VoiceID = rec.PublicID
	return &rec, nil
}
