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

const userCustomVoiceColumns = `id, public_id, user_id, team_id, created_by_user_id, team_voice_grant_id, api_key_id, group_id, account_id, provider, platform,
 target_model, preferred_name, description, language, upstream_voice_id, status, metadata, created_at, updated_at, enrollment_operation_id IS NOT NULL`

// userVisibleVoicePredicate grants access to:
//  1. the caller's own personal voices (user_id = $1),
//  2. team-owned voices of active teams the caller belongs to,
//  3. personal voices explicitly shared to an active team via digital_asset_shares
//     while BOTH the caller and the voice owner remain active members of that team.
//
// Any user outside those boundaries is strictly denied.
const userVisibleVoicePredicate = `(user_id = $1 OR (team_id IS NOT NULL AND EXISTS (
	SELECT 1 FROM team_members tm
	JOIN teams t ON t.id = tm.team_id
	WHERE tm.team_id = user_custom_voices.team_id
	  AND tm.user_id = $1
	  AND tm.status = 'active'
	  AND t.status = 'active'
	  AND t.deleted_at IS NULL
)) OR (team_id IS NULL AND EXISTS (
	SELECT 1
	FROM digital_assets da
	JOIN digital_asset_shares das ON das.asset_id = da.id
	JOIN teams t ON t.id = das.team_id
	JOIN team_members tm_viewer ON tm_viewer.team_id = das.team_id
	JOIN team_members tm_owner ON tm_owner.team_id = das.team_id
	WHERE da.source_kind = 'custom_voice'
	  AND da.source_ref_id = user_custom_voices.public_id
	  AND da.owner_space = 'personal'
	  AND da.deleted_at IS NULL
	  AND das.revoked_at IS NULL
	  AND t.status = 'active'
	  AND t.deleted_at IS NULL
	  AND tm_viewer.user_id = $1
	  AND tm_viewer.status = 'active'
	  AND tm_owner.user_id = da.owner_user_id
	  AND tm_owner.status = 'active'
)))`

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
	public_id, user_id, team_id, created_by_user_id, team_voice_grant_id, api_key_id, group_id, account_id, provider, platform,
	target_model, preferred_name, description, language, upstream_voice_id, status, metadata, deleted_at,
	enrollment_cost, enrollment_currency
) VALUES (
	$1, $2,
	COALESCE($3::bigint, (SELECT tp.team_id FROM team_principals tp WHERE tp.user_id = $2)),
	$4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17,
	CASE WHEN $16 = 'disabled_locally' THEN NOW() ELSE NULL END,
	$18, NULLIF($19, '')
)
RETURNING id, team_id, created_at, updated_at`,
		voice.PublicID,
		voice.UserID,
		voice.TeamID,
		voice.CreatedByUserID,
		voice.TeamVoiceGrantID,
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
		voice.EnrollmentCost,
		strings.TrimSpace(voice.EnrollmentCurrency),
	)
	var teamID sql.NullInt64
	if err := row.Scan(&voice.ID, &teamID, &voice.CreatedAt, &voice.UpdatedAt); err != nil {
		if strings.Contains(err.Error(), "23505") || strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			return service.ErrCustomVoiceExists
		}
		return err
	}
	if teamID.Valid {
		v := teamID.Int64
		voice.TeamID = &v
		voice.OwnerScope = "team"
	} else {
		voice.OwnerScope = "personal"
	}
	voice.VoiceID = voice.PublicID
	r.syncDigitalAssetMirrorCreate(ctx, voice)
	return nil
}

func (r *customVoiceRepository) syncDigitalAssetMirrorCreate(ctx context.Context, voice *service.UserCustomVoice) {
	if voice == nil || strings.TrimSpace(voice.PublicID) == "" {
		return
	}
	space := "personal"
	var ownerUID, ownerTID any
	if voice.TeamID != nil && *voice.TeamID > 0 {
		space = "team"
		ownerTID = *voice.TeamID
	} else {
		ownerUID = voice.UserID
	}
	var createdBy any
	if voice.CreatedByUserID != nil && *voice.CreatedByUserID > 0 {
		createdBy = *voice.CreatedByUserID
	} else if space == "personal" {
		createdBy = voice.UserID
	}
	name := strings.TrimSpace(voice.PreferredName)
	if name == "" {
		name = voice.PublicID
	}
	status := strings.TrimSpace(voice.Status)
	switch status {
	case "draft", "processing", "ready", "disabled_locally", "failed", "deleted":
	case "pending", "pending_reconcile":
		status = "processing"
	default:
		status = "ready"
	}
	specBytes, _ := json.Marshal(map[string]any{
		"voice_id":     voice.PublicID,
		"provider":     voice.Provider,
		"platform":     voice.Platform,
		"target_model": voice.TargetModel,
		"language":     voice.Language,
	})
	publicID := "da_v_" + strings.TrimPrefix(voice.PublicID, "cv_")
	_, _ = r.sql.ExecContext(ctx, `
		INSERT INTO digital_assets (
			public_id, asset_type, owner_space, owner_user_id, owner_team_id, created_by_user_id,
			name, description, tags, status, source_kind, source_ref_id, spec
		) VALUES ($1, 'voice', $2, $3, $4, $5, $6, $7, '[]'::jsonb, $8, 'custom_voice', $9, $10)
		ON CONFLICT (public_id) DO NOTHING
	`, publicID, space, ownerUID, ownerTID, createdBy, name, voice.Description, status, voice.PublicID, specBytes)
}

func (r *customVoiceRepository) GetForUser(ctx context.Context, userID int64, voiceID string) (*service.UserCustomVoice, error) {
	row := r.sql.QueryRowContext(ctx, `SELECT `+userCustomVoiceColumns+`
FROM user_custom_voices
WHERE `+userVisibleVoicePredicate+` AND deleted_at IS NULL AND (public_id = $2 OR upstream_voice_id = $2)
ORDER BY CASE WHEN user_id = $1 THEN 0 ELSE 1 END ASC, id DESC
LIMIT 1`, userID, voiceID)
	rec, err := scanUserCustomVoice(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrCustomVoiceNotFound
		}
		return nil, err
	}
	if rec.TeamID == nil && rec.UserID != userID {
		rec.OwnerScope = "team_shared"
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
	query := `SELECT ` + userCustomVoiceColumns + ` FROM user_custom_voices WHERE ` + userVisibleVoicePredicate + ` AND deleted_at IS NULL`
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
		if rec.TeamID == nil && rec.UserID != userID {
			rec.OwnerScope = "team_shared"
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
	if rec.TeamID == nil && rec.UserID != userID {
		rec.OwnerScope = "team_shared"
	}
	_, _ = r.sql.ExecContext(ctx, `
		UPDATE digital_assets
		SET name = CASE WHEN $2 <> '' THEN $2 ELSE name END,
		    description = CASE WHEN $3 <> '' THEN $3 ELSE description END,
		    updated_at = NOW()
		WHERE source_kind = 'custom_voice' AND source_ref_id = $1 AND deleted_at IS NULL
	`, rec.PublicID, preferredName, description)
	return rec, nil
}

func (r *customVoiceRepository) SoftDeleteForUser(ctx context.Context, userID int64, voiceID string) error {
	var deletedPublicID string
	err := r.sql.QueryRowContext(ctx, `
UPDATE user_custom_voices
SET deleted_at = NOW(), status = 'deleted', updated_at = NOW()
WHERE user_id = $1 AND deleted_at IS NULL AND (public_id = $2 OR upstream_voice_id = $2)
RETURNING public_id`,
		userID, voiceID).Scan(&deletedPublicID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrCustomVoiceNotFound
		}
		return err
	}
	_, _ = r.sql.ExecContext(ctx, `
		UPDATE digital_assets
		SET status = 'deleted', deleted_at = NOW(), updated_at = NOW()
		WHERE source_kind = 'custom_voice' AND source_ref_id = $1 AND deleted_at IS NULL
	`, deletedPublicID)
	_, _ = r.sql.ExecContext(ctx, `
		UPDATE digital_asset_shares das
		SET revoked_at = NOW()
		FROM digital_assets da
		WHERE das.asset_id = da.id
		  AND da.source_kind = 'custom_voice'
		  AND da.source_ref_id = $1
		  AND das.revoked_at IS NULL
	`, deletedPublicID)
	return nil
}

// VoiceUpstreamCleanupStore implementation for background provider slot reaping.
func (r *customVoiceRepository) ListPendingUpstreamVoiceDeletes(ctx context.Context, limit int) ([]service.PendingUpstreamVoiceDelete, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT id, public_id, account_id, provider, upstream_voice_id
		FROM user_custom_voices
		WHERE status = 'disabled_locally' AND upstream_voice_id <> ''
		ORDER BY updated_at ASC, id ASC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.PendingUpstreamVoiceDelete, 0)
	for rows.Next() {
		var item service.PendingUpstreamVoiceDelete
		if err := rows.Scan(&item.ID, &item.PublicID, &item.AccountID, &item.Provider, &item.UpstreamVoiceID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *customVoiceRepository) MarkVoiceUpstreamDeleted(ctx context.Context, id int64) error {
	_, err := r.sql.ExecContext(ctx, `UPDATE user_custom_voices
		SET status = 'deleted', deleted_at = COALESCE(deleted_at, NOW()), updated_at = NOW()
		WHERE id = $1 AND status = 'disabled_locally'`, id)
	return err
}

func (r *customVoiceRepository) TouchPendingUpstreamVoiceDelete(ctx context.Context, id int64) error {
	_, err := r.sql.ExecContext(ctx, `UPDATE user_custom_voices
		SET updated_at = NOW()
		WHERE id = $1 AND status = 'disabled_locally'`, id)
	return err
}

type customVoiceRowScanner interface {
	Scan(dest ...any) error
}

func scanUserCustomVoice(scanner customVoiceRowScanner) (*service.UserCustomVoice, error) {
	var (
		rec         service.UserCustomVoice
		teamID      sql.NullInt64
		createdByID sql.NullInt64
		grantID     sql.NullInt64
		apiKeyID    sql.NullInt64
		groupID     sql.NullInt64
		metaRaw     []byte
	)
	if err := scanner.Scan(
		&rec.ID,
		&rec.PublicID,
		&rec.UserID,
		&teamID,
		&createdByID,
		&grantID,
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
	if teamID.Valid {
		v := teamID.Int64
		rec.TeamID = &v
		rec.OwnerScope = "team"
	} else {
		rec.OwnerScope = "personal"
	}
	if createdByID.Valid {
		v := createdByID.Int64
		rec.CreatedByUserID = &v
	}
	if grantID.Valid {
		v := grantID.Int64
		rec.TeamVoiceGrantID = &v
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
