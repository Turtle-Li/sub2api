package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.DigitalAssetStore = (*TeamWorkspaceRepository)(nil)

func teamManagerRole(role string) bool {
	return role == "owner" || role == "admin" || role == "site_admin"
}

const digitalAssetSelectColumns = `
	da.id,
	da.public_id,
	da.asset_type,
	da.owner_space,
	da.owner_user_id,
	COALESCE(NULLIF(ou.username, ''), ou.email, ''),
	da.owner_team_id,
	COALESCE(ot.name, ''),
	da.created_by_user_id,
	COALESCE(NULLIF(cu.username, ''), cu.email, ''),
	da.name,
	da.description,
	da.tags,
	da.cover_storage_key,
	da.cover_mime_type,
	da.status,
	da.source_kind,
	COALESCE(da.source_ref_id, ''),
	da.spec,
	da.created_at,
	da.updated_at`

const digitalAssetBaseFrom = `
	FROM digital_assets da
	LEFT JOIN users ou ON ou.id = da.owner_user_id
	LEFT JOIN teams ot ON ot.id = da.owner_team_id
	LEFT JOIN users cu ON cu.id = da.created_by_user_id`

func scanDigitalAsset(scanner interface{ Scan(dest ...any) error }) (service.DigitalAsset, error) {
	var (
		rec         service.DigitalAsset
		assetType   string
		ownerSpace  string
		ownerUserID sql.NullInt64
		ownerTeamID sql.NullInt64
		createdByID sql.NullInt64
		tagsRaw     []byte
		specRaw     []byte
	)
	if err := scanner.Scan(
		&rec.ID,
		&rec.PublicID,
		&assetType,
		&ownerSpace,
		&ownerUserID,
		&rec.OwnerUserName,
		&ownerTeamID,
		&rec.OwnerTeamName,
		&createdByID,
		&rec.CreatedByName,
		&rec.Name,
		&rec.Description,
		&tagsRaw,
		&rec.CoverStorageKey,
		&rec.CoverMimeType,
		&rec.Status,
		&rec.SourceKind,
		&rec.SourceRefID,
		&specRaw,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	rec.AssetType = service.DigitalAssetType(assetType)
	rec.OwnerSpace = service.DigitalAssetSpace(ownerSpace)
	if ownerUserID.Valid {
		v := ownerUserID.Int64
		rec.OwnerUserID = &v
	}
	if ownerTeamID.Valid {
		v := ownerTeamID.Int64
		rec.OwnerTeamID = &v
	}
	if createdByID.Valid {
		v := createdByID.Int64
		rec.CreatedByUserID = &v
	}
	rec.Tags = []string{}
	if len(tagsRaw) > 0 {
		_ = json.Unmarshal(tagsRaw, &rec.Tags)
		if rec.Tags == nil {
			rec.Tags = []string{}
		}
	}
	if len(specRaw) > 0 {
		var m map[string]any
		if json.Unmarshal(specRaw, &m) == nil && len(m) > 0 {
			rec.Spec = m
		}
	}
	return rec, nil
}

// Share the exact DML predicates with the list preflight. A tombstoned
// public_id cannot be reinserted (ON CONFLICT DO NOTHING).
const missingPersonalVoice = `FROM user_custom_voices ucv
		WHERE ucv.user_id = $1
		  AND ucv.team_id IS NULL
		  AND ucv.deleted_at IS NULL
		  AND NOT EXISTS (
			  SELECT 1 FROM digital_assets da
			  WHERE da.source_kind = 'custom_voice'
			    AND da.source_ref_id = ucv.public_id
			    AND da.deleted_at IS NULL
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM digital_assets existing
		      WHERE existing.public_id = 'da_v_' || regexp_replace(ucv.public_id, '^cv_', '')
		  )`

const changedPersonalVoice = `WHERE da.source_kind = 'custom_voice'
		  AND da.source_ref_id = ucv.public_id
		  AND da.owner_space = 'personal'
		  AND da.owner_user_id = $1
		  AND da.deleted_at IS NULL
		  AND (
			  ucv.deleted_at IS NOT NULL
			  OR da.name IS DISTINCT FROM COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id)
			  OR da.description IS DISTINCT FROM COALESCE(ucv.description, '')
			  OR da.status IS DISTINCT FROM CASE
					WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
					WHEN ucv.status IN ('pending', 'pending_reconcile') THEN 'processing'
					ELSE 'ready'
				END
		  )`

const deletedPersonalAssetShare = `WHERE das.asset_id = da.id
		  AND da.owner_space = 'personal'
		  AND da.owner_user_id = $1
		  AND da.deleted_at IS NOT NULL
		  AND das.revoked_at IS NULL`

func reconcilePersonalVoicesOnRead(ctx context.Context, db *sql.DB, userID int64) error {
	var needed bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 `+missingPersonalVoice+`)
		    OR EXISTS (SELECT 1 FROM digital_assets da, user_custom_voices ucv `+changedPersonalVoice+`)
		    OR EXISTS (SELECT 1 FROM digital_asset_shares das, digital_assets da `+deletedPersonalAssetShare+`)
	`, userID).Scan(&needed)
	if err != nil || !needed {
		return err
	}
	return syncUserPersonalVoicesToDigitalAssets(ctx, db, userID)
}

// syncUserPersonalVoicesToDigitalAssets ensures personal voices created via CLI/API
// are always mirrored into digital_assets and stay in sync on rename/delete.
func syncUserPersonalVoicesToDigitalAssets(ctx context.Context, q teamExecQueryer, userID int64) error {
	if userID <= 0 {
		return nil
	}
	// Insert any missing personal voices.
	if _, err := q.ExecContext(ctx, `
		INSERT INTO digital_assets (
			public_id, asset_type, owner_space, owner_user_id, owner_team_id, created_by_user_id,
			name, description, tags, status, source_kind, source_ref_id, spec, created_at, updated_at
		)
		SELECT
			'da_v_' || regexp_replace(ucv.public_id, '^cv_', ''),
			'voice',
			'personal',
			ucv.user_id,
			NULL,
			COALESCE(ucv.created_by_user_id, ucv.user_id),
			COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id),
			COALESCE(ucv.description, ''),
			'[]'::jsonb,
			CASE
				WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
				WHEN ucv.status IN ('pending', 'pending_reconcile') THEN 'processing'
				ELSE 'ready'
			END,
			'custom_voice',
			ucv.public_id,
			jsonb_build_object(
				'voice_id', ucv.public_id,
				'provider', ucv.provider,
				'platform', ucv.platform,
				'target_model', ucv.target_model,
				'language', ucv.language
			),
			ucv.created_at,
			ucv.updated_at
		`+missingPersonalVoice+`
		ON CONFLICT (public_id) DO NOTHING
	`, userID); err != nil {
		return err
	}
	// Sync status/name/deletion changes from user_custom_voices.
	if _, err := q.ExecContext(ctx, `
		UPDATE digital_assets da
		SET name = COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id),
		    description = COALESCE(ucv.description, ''),
		    status = CASE
				WHEN ucv.deleted_at IS NOT NULL THEN 'deleted'
				WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
				WHEN ucv.status IN ('pending', 'pending_reconcile') THEN 'processing'
				ELSE 'ready'
			END,
		    deleted_at = ucv.deleted_at,
		    updated_at = GREATEST(da.updated_at, ucv.updated_at)
		FROM user_custom_voices ucv
		`+changedPersonalVoice+`
	`, userID); err != nil {
		return err
	}
	// Revoke shares for any voice asset that was deleted.
	_, err := q.ExecContext(ctx, `
		UPDATE digital_asset_shares das
		SET revoked_at = NOW()
		FROM digital_assets da
		`+deletedPersonalAssetShare+`
	`, userID)
	return err
}

// syncTeamVoicesToDigitalAssets mirrors a team's voices from user_custom_voices into digital_assets.
func syncTeamVoicesToDigitalAssets(ctx context.Context, q teamExecQueryer, teamID int64) error {
	if teamID <= 0 {
		return nil
	}
	if _, err := q.ExecContext(ctx, `
		INSERT INTO digital_assets (
			public_id, asset_type, owner_space, owner_user_id, owner_team_id, created_by_user_id,
			name, description, tags, status, source_kind, source_ref_id, spec, created_at, updated_at
		)
		SELECT
			'da_v_' || regexp_replace(ucv.public_id, '^cv_', ''),
			'voice',
			'team',
			NULL,
			ucv.team_id,
			ucv.created_by_user_id,
			COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id),
			COALESCE(ucv.description, ''),
			'[]'::jsonb,
			CASE
				WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
				WHEN ucv.status IN ('pending', 'pending_reconcile') THEN 'processing'
				ELSE 'ready'
			END,
			'custom_voice',
			ucv.public_id,
			jsonb_build_object(
				'voice_id', ucv.public_id,
				'provider', ucv.provider,
				'platform', ucv.platform,
				'target_model', ucv.target_model,
				'language', ucv.language
			),
			ucv.created_at,
			ucv.updated_at
		FROM user_custom_voices ucv
		WHERE ucv.team_id = $1
		  AND ucv.deleted_at IS NULL
		  AND NOT EXISTS (
			  SELECT 1 FROM digital_assets da
			  WHERE da.source_kind = 'custom_voice'
			    AND da.source_ref_id = ucv.public_id
			    AND da.deleted_at IS NULL
		  )
		ON CONFLICT (public_id) DO NOTHING
	`, teamID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `
		UPDATE digital_assets da
		SET name = COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id),
		    description = COALESCE(ucv.description, ''),
		    status = CASE
				WHEN ucv.deleted_at IS NOT NULL THEN 'deleted'
				WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
				WHEN ucv.status IN ('pending', 'pending_reconcile') THEN 'processing'
				ELSE 'ready'
			END,
		    deleted_at = ucv.deleted_at,
		    updated_at = GREATEST(da.updated_at, ucv.updated_at)
		FROM user_custom_voices ucv
		WHERE da.source_kind = 'custom_voice'
		  AND da.source_ref_id = ucv.public_id
		  AND da.owner_space = 'team'
		  AND da.owner_team_id = $1
		  AND da.deleted_at IS NULL
		  AND (
			  ucv.deleted_at IS NOT NULL
			  OR da.name IS DISTINCT FROM COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id)
			  OR da.description IS DISTINCT FROM COALESCE(ucv.description, '')
			  OR da.status IS DISTINCT FROM CASE
					WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
					WHEN ucv.status IN ('pending', 'pending_reconcile') THEN 'processing'
					ELSE 'ready'
				END
		  )
	`, teamID)
	return err
}

type teamExecQueryer interface {
	teamQueryer
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func loadDigitalAssetItemsMap(ctx context.Context, q teamQueryer, assetIDs []int64) (map[int64][]service.DigitalAssetItem, error) {
	out := make(map[int64][]service.DigitalAssetItem)
	if len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT id, asset_id, slot, sort_order, title, mime_type, byte_size, width, height, duration_ms, storage_key, sha256, metadata, created_at, updated_at
		FROM digital_asset_items
		WHERE asset_id = ANY($1)
		ORDER BY asset_id ASC, sort_order ASC, id ASC
	`, int64ArrayParam(assetIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			item    service.DigitalAssetItem
			metaRaw []byte
		)
		if err := rows.Scan(
			&item.ID, &item.AssetID, &item.Slot, &item.SortOrder, &item.Title,
			&item.MimeType, &item.ByteSize, &item.Width, &item.Height, &item.DurationMS,
			&item.StorageKey, &item.SHA256, &metaRaw, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if len(metaRaw) > 0 {
			var m map[string]any
			if json.Unmarshal(metaRaw, &m) == nil && len(m) > 0 {
				item.Metadata = m
			}
		}
		out[item.AssetID] = append(out[item.AssetID], item)
	}
	return out, rows.Err()
}

func loadActiveSharesMap(ctx context.Context, q teamQueryer, assetIDs []int64) (map[int64][]service.DigitalAssetShare, error) {
	out := make(map[int64][]service.DigitalAssetShare)
	if len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT
			das.id, das.asset_id, das.team_id, COALESCE(t.name, ''),
			das.shared_by_user_id, COALESCE(NULLIF(u.username, ''), u.email, ''),
			das.permission, das.created_at
		FROM digital_asset_shares das
		JOIN teams t ON t.id = das.team_id AND t.status = 'active' AND t.deleted_at IS NULL
		JOIN digital_assets da ON da.id = das.asset_id
		JOIN team_members tm_owner ON tm_owner.team_id = das.team_id
			AND tm_owner.user_id = da.owner_user_id
			AND tm_owner.status = 'active'
		LEFT JOIN users u ON u.id = das.shared_by_user_id
		WHERE das.asset_id = ANY($1)
		  AND das.revoked_at IS NULL
		ORDER BY das.created_at ASC, das.id ASC
	`, int64ArrayParam(assetIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sh service.DigitalAssetShare
		if err := rows.Scan(
			&sh.ID, &sh.AssetID, &sh.TeamID, &sh.TeamName,
			&sh.SharedByUserID, &sh.SharedByName,
			&sh.Permission, &sh.CreatedAt,
		); err != nil {
			return nil, err
		}
		out[sh.AssetID] = append(out[sh.AssetID], sh)
	}
	return out, rows.Err()
}

func int64ArrayParam(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("%d", id)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func digitalAssetSearchSQL(arg int) string {
	return fmt.Sprintf(` AND (da.name ILIKE $%[1]d OR da.description ILIKE $%[1]d OR da.public_id ILIKE $%[1]d
		OR COALESCE(da.spec->>'handle', '') ILIKE $%[1]d OR COALESCE(da.spec->>'role_title', '') ILIKE $%[1]d)`, arg)
}

func (r *TeamWorkspaceRepository) ListPersonalDigitalAssets(ctx context.Context, userID int64, filter service.DigitalAssetListFilter) (*service.PersonalDigitalAssetsView, error) {
	if userID <= 0 {
		return nil, service.ErrTeamForbidden
	}
	// Best-effort sync of user's personal custom voices into digital_assets.
	_ = reconcilePersonalVoicesOnRead(ctx, r.db, userID)

	query := `SELECT ` + digitalAssetSelectColumns + digitalAssetBaseFrom + `
		WHERE da.owner_space = 'personal'
		  AND da.owner_user_id = $1
		  AND da.deleted_at IS NULL`
	args := []any{userID}
	argIdx := 2
	if filter.AssetType != "" && service.IsValidDigitalAssetType(filter.AssetType) {
		query += fmt.Sprintf(` AND da.asset_type = $%d`, argIdx)
		args = append(args, string(filter.AssetType))
		argIdx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		query += digitalAssetSearchSQL(argIdx)
		args = append(args, "%"+q+"%")
		argIdx++
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	query += fmt.Sprintf(` ORDER BY da.created_at DESC, da.id DESC LIMIT $%d OFFSET $%d`, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.DigitalAsset, 0)
	ids := make([]int64, 0)
	for rows.Next() {
		rec, scanErr := scanDigitalAsset(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		rec.AccessScope = service.DigitalAssetAccessScopePersonal
		rec.CanManage = true
		rec.CanShare = true
		items = append(items, rec)
		ids = append(ids, rec.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	itemsMap, err := loadDigitalAssetItemsMap(ctx, r.db, ids)
	if err != nil {
		return nil, err
	}
	sharesMap, err := loadActiveSharesMap(ctx, r.db, ids)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Items = itemsMap[items[i].ID]
		items[i].Shares = sharesMap[items[i].ID]
		if items[i].Shares == nil {
			items[i].Shares = []service.DigitalAssetShare{}
		}
	}

	if err := r.hydrateCharacterCards(ctx, userID, items); err != nil {
		return nil, err
	}

	// Count totals across all personal asset types (unfiltered by asset_type).
	typeCounts := map[service.DigitalAssetType]int{
		service.DigitalAssetTypeVoice:               0,
		service.DigitalAssetTypeCharacterCard:       0,
		service.DigitalAssetTypeCharacterTurnaround: 0,
		service.DigitalAssetTypeDigitalHumanPlate:   0,
		service.DigitalAssetTypeAudioAsset:          0,
		service.DigitalAssetTypeReferenceMedia:      0,
	}
	countRows, err := r.db.QueryContext(ctx, `
		SELECT asset_type, COUNT(*)
		FROM digital_assets
		WHERE owner_space = 'personal' AND owner_user_id = $1 AND deleted_at IS NULL
		GROUP BY asset_type
	`, userID)
	if err == nil {
		defer func() { _ = countRows.Close() }()
		for countRows.Next() {
			var t string
			var n int
			if countRows.Scan(&t, &n) == nil {
				typeCounts[service.DigitalAssetType(t)] = n
			}
		}
	}

	// Load active teams the user belongs to so personal assets can be shared to them.
	shareableTeams := make([]service.ShareableTeamOption, 0)
	teamRows, err := r.db.QueryContext(ctx, `
		SELECT t.id, t.name, tm.role
		FROM team_members tm
		JOIN teams t ON t.id = tm.team_id
		WHERE tm.user_id = $1
		  AND tm.status = 'active'
		  AND t.status = 'active'
		  AND t.deleted_at IS NULL
		ORDER BY t.id ASC
	`, userID)
	if err == nil {
		defer func() { _ = teamRows.Close() }()
		for teamRows.Next() {
			var opt service.ShareableTeamOption
			if teamRows.Scan(&opt.TeamID, &opt.TeamName, &opt.Role) == nil {
				shareableTeams = append(shareableTeams, opt)
			}
		}
	}

	storageQuota, _ := r.GetPersonalStorageQuota(ctx, userID)

	return &service.PersonalDigitalAssetsView{
		Space:          service.DigitalAssetSpacePersonal,
		Items:          items,
		ShareableTeams: shareableTeams,
		TypeCounts:     typeCounts,
		Types:          service.DigitalAssetTypeRegistry(),
		StorageQuota:   storageQuota,
	}, nil
}

func (r *TeamWorkspaceRepository) ListTeamDigitalAssets(ctx context.Context, teamID, actorUserID int64, filter service.DigitalAssetListFilter) (*service.TeamDigitalAssetsView, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actorUserID, false, false)
	if err != nil {
		return nil, err
	}
	if a.status != "active" && !teamManagerRole(a.role) {
		return nil, service.ErrTeamInactive
	}
	var teamName string
	_ = r.db.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = $1`, teamID).Scan(&teamName)

	// Best-effort sync of team voices into digital_assets.
	_ = syncTeamVoicesToDigitalAssets(ctx, r.db, teamID)

	canManage := teamManagerRole(a.role) && a.status == "active"

	// 1. Team-owned assets (strictly owner_space='team' AND owner_team_id=teamID).
	ownedQuery := `SELECT ` + digitalAssetSelectColumns + digitalAssetBaseFrom + `
		WHERE da.owner_space = 'team'
		  AND da.owner_team_id = $1
		  AND da.deleted_at IS NULL`
	ownedArgs := []any{teamID}
	argIdx := 2
	if filter.AssetType != "" && service.IsValidDigitalAssetType(filter.AssetType) {
		ownedQuery += fmt.Sprintf(` AND da.asset_type = $%d`, argIdx)
		ownedArgs = append(ownedArgs, string(filter.AssetType))
		argIdx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		ownedQuery += digitalAssetSearchSQL(argIdx)
		ownedArgs = append(ownedArgs, "%"+q+"%")
	}
	ownedQuery += ` ORDER BY da.created_at DESC, da.id DESC LIMIT 200`

	ownedRows, err := r.db.QueryContext(ctx, ownedQuery, ownedArgs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ownedRows.Close() }()

	teamOwned := make([]service.DigitalAsset, 0)
	allIDs := make([]int64, 0)
	for ownedRows.Next() {
		rec, scanErr := scanDigitalAsset(ownedRows)
		if scanErr != nil {
			return nil, scanErr
		}
		rec.AccessScope = service.DigitalAssetAccessScopeTeam
		rec.CanManage = canManage
		rec.CanShare = false
		teamOwned = append(teamOwned, rec)
		allIDs = append(allIDs, rec.ID)
	}
	if err := ownedRows.Err(); err != nil {
		return nil, err
	}

	// 2. Member-shared personal assets (strictly personal assets shared to this team while owner remains active in team).
	sharedQuery := `SELECT ` + digitalAssetSelectColumns + digitalAssetBaseFrom + `
		JOIN digital_asset_shares das ON das.asset_id = da.id
		JOIN team_members tm_owner ON tm_owner.team_id = das.team_id
			AND tm_owner.user_id = da.owner_user_id
			AND tm_owner.status = 'active'
		WHERE das.team_id = $1
		  AND das.revoked_at IS NULL
		  AND da.owner_space = 'personal'
		  AND da.deleted_at IS NULL`
	sharedArgs := []any{teamID}
	sArgIdx := 2
	if filter.AssetType != "" && service.IsValidDigitalAssetType(filter.AssetType) {
		sharedQuery += fmt.Sprintf(` AND da.asset_type = $%d`, sArgIdx)
		sharedArgs = append(sharedArgs, string(filter.AssetType))
		sArgIdx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		sharedQuery += digitalAssetSearchSQL(sArgIdx)
		sharedArgs = append(sharedArgs, "%"+q+"%")
	}
	sharedQuery += ` ORDER BY das.created_at DESC, da.id DESC LIMIT 200`

	sharedRows, err := r.db.QueryContext(ctx, sharedQuery, sharedArgs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sharedRows.Close() }()

	sharedFromMembers := make([]service.DigitalAsset, 0)
	for sharedRows.Next() {
		rec, scanErr := scanDigitalAsset(sharedRows)
		if scanErr != nil {
			return nil, scanErr
		}
		isOwner := rec.OwnerUserID != nil && *rec.OwnerUserID == actorUserID
		rec.AccessScope = service.DigitalAssetAccessScopeTeamShared
		rec.CanManage = isOwner
		rec.CanShare = isOwner
		tid := teamID
		rec.SharedTeamID = &tid
		rec.SharedTeamName = teamName
		sharedFromMembers = append(sharedFromMembers, rec)
		allIDs = append(allIDs, rec.ID)
	}
	if err := sharedRows.Err(); err != nil {
		return nil, err
	}

	itemsMap, err := loadDigitalAssetItemsMap(ctx, r.db, allIDs)
	if err != nil {
		return nil, err
	}
	for i := range teamOwned {
		teamOwned[i].Items = itemsMap[teamOwned[i].ID]
	}
	for i := range sharedFromMembers {
		sharedFromMembers[i].Items = itemsMap[sharedFromMembers[i].ID]
	}
	if err := r.hydrateCharacterCards(ctx, actorUserID, teamOwned); err != nil {
		return nil, err
	}
	if err := r.hydrateCharacterCards(ctx, actorUserID, sharedFromMembers); err != nil {
		return nil, err
	}

	typeCounts := map[service.DigitalAssetType]int{
		service.DigitalAssetTypeVoice:               0,
		service.DigitalAssetTypeCharacterCard:       0,
		service.DigitalAssetTypeCharacterTurnaround: 0,
		service.DigitalAssetTypeDigitalHumanPlate:   0,
		service.DigitalAssetTypeAudioAsset:          0,
		service.DigitalAssetTypeReferenceMedia:      0,
	}
	if rows, err := r.db.QueryContext(ctx, `
		SELECT asset_type, COUNT(*)
		FROM digital_assets
		WHERE owner_space = 'team' AND owner_team_id = $1 AND deleted_at IS NULL
		GROUP BY asset_type
	`, teamID); err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t string
			var n int
			if rows.Scan(&t, &n) == nil {
				typeCounts[service.DigitalAssetType(t)] = n
			}
		}
	}

	sharedTypeCounts := map[service.DigitalAssetType]int{
		service.DigitalAssetTypeVoice:               0,
		service.DigitalAssetTypeCharacterCard:       0,
		service.DigitalAssetTypeCharacterTurnaround: 0,
		service.DigitalAssetTypeDigitalHumanPlate:   0,
		service.DigitalAssetTypeAudioAsset:          0,
		service.DigitalAssetTypeReferenceMedia:      0,
	}
	if rows, err := r.db.QueryContext(ctx, `
		SELECT da.asset_type, COUNT(*)
		FROM digital_assets da
		JOIN digital_asset_shares das ON das.asset_id = da.id
		JOIN team_members tm_owner ON tm_owner.team_id = das.team_id
			AND tm_owner.user_id = da.owner_user_id
			AND tm_owner.status = 'active'
		WHERE das.team_id = $1
		  AND das.revoked_at IS NULL
		  AND da.owner_space = 'personal'
		  AND da.deleted_at IS NULL
		GROUP BY da.asset_type
	`, teamID); err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t string
			var n int
			if rows.Scan(&t, &n) == nil {
				sharedTypeCounts[service.DigitalAssetType(t)] = n
			}
		}
	}

	storageQuota, _ := r.GetTeamStorageQuota(ctx, teamID)

	return &service.TeamDigitalAssetsView{
		TeamID:            teamID,
		TeamName:          teamName,
		CanManage:         canManage,
		TeamOwned:         teamOwned,
		SharedFromMembers: sharedFromMembers,
		TypeCounts:        typeCounts,
		SharedTypeCounts:  sharedTypeCounts,
		Types:             service.DigitalAssetTypeRegistry(),
		StorageQuota:      storageQuota,
	}, nil
}

// ListUsableDigitalAssets returns all assets callable by userID across:
// (1) active team-owned assets, (2) personal assets explicitly shared to caller's active teams
// while the owner remains active in that team, and (3) caller's own personal assets.
// Assets belonging to other users without a valid active team share are strictly excluded.
func (r *TeamWorkspaceRepository) ListUsableDigitalAssets(ctx context.Context, userID int64, filter service.DigitalAssetListFilter) ([]service.DigitalAsset, error) {
	if userID <= 0 {
		return nil, service.ErrTeamForbidden
	}
	_ = reconcilePersonalVoicesOnRead(ctx, r.db, userID)
	items, err := r.listUsableDigitalAssets(ctx, userID, filter, nil)
	if err != nil {
		return nil, err
	}
	// The editor can open a cached bundle directly. Only the personal owner
	// may see the complete set of teams with an active grant.
	var owned []int64
	for i := range items {
		if items[i].AssetType == service.DigitalAssetTypeCharacterCard && items[i].CanShare {
			owned = append(owned, items[i].ID)
		}
	}
	if len(owned) > 0 {
		shares, err := loadActiveSharesMap(ctx, r.db, owned)
		if err != nil {
			return nil, err
		}
		for i := range items {
			items[i].Shares = shares[items[i].ID]
		}
	}
	if err := r.hydrateCharacterCards(ctx, userID, items); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *TeamWorkspaceRepository) FindCharacterCardsByHandle(ctx context.Context, actor int64, handle string) ([]service.DigitalAsset, error) {
	if actor <= 0 || handle == "" {
		return nil, service.ErrCharacterNotFound
	}
	return r.listUsableDigitalAssets(ctx, actor, service.DigitalAssetListFilter{ExactHandle: handle}, nil)
}

func (r *TeamWorkspaceRepository) CharacterVoiceAccessible(ctx context.Context, actor int64, id string) (bool, error) {
	v, err := NewCustomVoiceRepository(r.db).GetForUser(ctx, actor, id)
	if errors.Is(err, service.ErrCustomVoiceNotFound) {
		return false, nil
	}
	return v != nil && v.PublicID == id && v.Status == "ready", err
}

func (r *TeamWorkspaceRepository) hydrateCharacterCards(ctx context.Context, userID int64, cards []service.DigitalAsset) error {
	return service.HydrateCharacterCards(cards, func(ids []string) (service.CharacterCardBindings, error) {
		// Reuse the exact visibility predicate, without paging away a referenced asset
		// or recursively expanding a card supplied as a malicious binding.
		rows, err := r.listUsableDigitalAssets(ctx, userID, service.DigitalAssetListFilter{}, ids)
		if err != nil {
			return nil, err
		}
		visible := make(service.CharacterCardBindings)
		for i := range rows {
			a := &rows[i]
			visible[a.PublicID] = a
			if a.AssetType == service.DigitalAssetTypeVoice && a.SourceRefID != "" {
				visible[a.SourceRefID] = a
			}
		}
		return visible, nil
	})
}

func (r *TeamWorkspaceRepository) listUsableDigitalAssets(ctx context.Context, userID int64, filter service.DigitalAssetListFilter, bindingIDs []string) ([]service.DigitalAsset, error) {
	query := `SELECT ` + digitalAssetSelectColumns + `,
		CASE
			WHEN da.owner_space = 'personal' AND da.owner_user_id = $1 THEN 'personal'
			WHEN da.owner_space = 'team' THEN 'team'
			ELSE 'team_shared'
		END AS access_scope,
		COALESCE((
			SELECT t.id FROM digital_asset_shares das
			JOIN teams t ON t.id = das.team_id
			JOIN team_members tm_v ON tm_v.team_id = das.team_id AND tm_v.user_id = $1 AND tm_v.status = 'active'
			JOIN team_members tm_o ON tm_o.team_id = das.team_id AND tm_o.user_id = da.owner_user_id AND tm_o.status = 'active'
			WHERE das.asset_id = da.id AND das.revoked_at IS NULL AND t.status = 'active' AND t.deleted_at IS NULL
			ORDER BY das.created_at ASC LIMIT 1
		), 0) AS shared_team_id,
		COALESCE((
			SELECT t.name FROM digital_asset_shares das
			JOIN teams t ON t.id = das.team_id
			JOIN team_members tm_v ON tm_v.team_id = das.team_id AND tm_v.user_id = $1 AND tm_v.status = 'active'
			JOIN team_members tm_o ON tm_o.team_id = das.team_id AND tm_o.user_id = da.owner_user_id AND tm_o.status = 'active'
			WHERE das.asset_id = da.id AND das.revoked_at IS NULL AND t.status = 'active' AND t.deleted_at IS NULL
			ORDER BY das.created_at ASC LIMIT 1
		), '') AS shared_team_name,
		CASE WHEN da.asset_type = 'character_card' AND da.owner_space = 'team' THEN COALESCE((
			SELECT tm.role FROM team_members tm
			WHERE tm.team_id = da.owner_team_id AND tm.user_id = $1 AND tm.status = 'active'
			LIMIT 1
		), '') ELSE '' END AS card_team_role` + digitalAssetBaseFrom + `
		WHERE da.deleted_at IS NULL
		  AND (
			  (da.owner_space = 'personal' AND da.owner_user_id = $1)
			  OR (
				  da.owner_space = 'team'
				  AND (
					  EXISTS (
						  SELECT 1 FROM team_members tm
						  JOIN teams t ON t.id = tm.team_id
						  WHERE tm.team_id = da.owner_team_id
						    AND tm.user_id = $1
						    AND tm.status = 'active'
						    AND t.status = 'active'
						    AND t.deleted_at IS NULL
					  )
					  OR EXISTS (
						  SELECT 1 FROM team_principals tp
						  JOIN teams t ON t.id = tp.team_id
						  WHERE tp.team_id = da.owner_team_id
						    AND tp.user_id = $1
						    AND t.status = 'active'
						    AND t.deleted_at IS NULL
					  )
				  )
			  )
			  OR (
				  da.owner_space = 'personal'
				  AND da.owner_user_id <> $1
				  AND EXISTS (
					  SELECT 1 FROM digital_asset_shares das
					  JOIN teams t ON t.id = das.team_id
					  JOIN team_members tm_o ON tm_o.team_id = das.team_id AND tm_o.user_id = da.owner_user_id AND tm_o.status = 'active'
					  WHERE das.asset_id = da.id
					    AND das.revoked_at IS NULL
					    AND t.status = 'active'
					    AND t.deleted_at IS NULL
					    AND (
							EXISTS (SELECT 1 FROM team_members tm_v WHERE tm_v.team_id = das.team_id AND tm_v.user_id = $1 AND tm_v.status = 'active')
							OR EXISTS (SELECT 1 FROM team_principals tp WHERE tp.team_id = das.team_id AND tp.user_id = $1)
						)
				  )
			  )
		  )`

	args := []any{userID}
	argIdx := 2
	if filter.AssetType != "" && service.IsValidDigitalAssetType(filter.AssetType) {
		query += fmt.Sprintf(` AND da.asset_type = $%d`, argIdx)
		args = append(args, string(filter.AssetType))
		argIdx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		query += digitalAssetSearchSQL(argIdx)
		args = append(args, "%"+q+"%")
		argIdx++
	}
	if filter.ExactHandle != "" {
		query += fmt.Sprintf(" AND da.asset_type = 'character_card' AND LOWER(COALESCE(da.spec->>'handle', '')) = LOWER($%d)", argIdx)
		args = append(args, filter.ExactHandle)
		argIdx++
	}
	switch filter.AccessScope {
	case service.DigitalAssetAccessScopePersonal:
		query += " AND da.owner_space = 'personal' AND da.owner_user_id = $1"
	case service.DigitalAssetAccessScopeTeam:
		query += " AND da.owner_space = 'team'"
	case service.DigitalAssetAccessScopeTeamShared:
		query += " AND da.owner_space = 'personal' AND da.owner_user_id <> $1"
	case "":
	default:
		return nil, service.ErrDigitalAssetInvalid
	}
	if len(bindingIDs) > 0 {
		query += fmt.Sprintf(` AND da.asset_type IN ('character_turnaround','digital_human_plate','voice')
			AND (da.public_id = ANY($%[1]d::text[]) OR (da.source_kind = 'custom_voice' AND da.source_ref_id = ANY($%[1]d::text[])))`, argIdx)
		args = append(args, pq.Array(bindingIDs))
		argIdx++
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if len(bindingIDs) > 0 {
		limit = len(bindingIDs)
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	query += ` ORDER BY CASE WHEN da.owner_space = 'team' THEN 0 WHEN da.owner_user_id = $1 THEN 2 ELSE 1 END ASC, da.created_at DESC, da.id DESC`
	if filter.ExactHandle == "" {
		query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", argIdx, argIdx+1)
		args = append(args, limit, offset)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.DigitalAsset, 0)
	ids := make([]int64, 0)
	for rows.Next() {
		var (
			rec            service.DigitalAsset
			assetType      string
			ownerSpace     string
			ownerUserID    sql.NullInt64
			ownerTeamID    sql.NullInt64
			createdByID    sql.NullInt64
			tagsRaw        []byte
			specRaw        []byte
			accessScope    string
			sharedTeamID   int64
			sharedTeamName string
			cardTeamRole   string
		)
		if err := rows.Scan(
			&rec.ID, &rec.PublicID, &assetType, &ownerSpace,
			&ownerUserID, &rec.OwnerUserName, &ownerTeamID, &rec.OwnerTeamName,
			&createdByID, &rec.CreatedByName,
			&rec.Name, &rec.Description, &tagsRaw,
			&rec.CoverStorageKey, &rec.CoverMimeType,
			&rec.Status, &rec.SourceKind, &rec.SourceRefID, &specRaw,
			&rec.CreatedAt, &rec.UpdatedAt,
			&accessScope, &sharedTeamID, &sharedTeamName, &cardTeamRole,
		); err != nil {
			return nil, err
		}
		rec.AssetType = service.DigitalAssetType(assetType)
		rec.OwnerSpace = service.DigitalAssetSpace(ownerSpace)
		if ownerUserID.Valid {
			v := ownerUserID.Int64
			rec.OwnerUserID = &v
		}
		if ownerTeamID.Valid {
			v := ownerTeamID.Int64
			rec.OwnerTeamID = &v
		}
		if createdByID.Valid {
			v := createdByID.Int64
			rec.CreatedByUserID = &v
		}
		rec.Tags = []string{}
		if len(tagsRaw) > 0 {
			_ = json.Unmarshal(tagsRaw, &rec.Tags)
			if rec.Tags == nil {
				rec.Tags = []string{}
			}
		}
		if len(specRaw) > 0 {
			var m map[string]any
			if json.Unmarshal(specRaw, &m) == nil && len(m) > 0 {
				rec.Spec = m
			}
		}
		rec.AccessScope = service.DigitalAssetAccessScope(accessScope)
		rec.CanManage = rec.AccessScope == service.DigitalAssetAccessScopePersonal ||
			(rec.AccessScope == service.DigitalAssetAccessScopeTeam && teamManagerRole(cardTeamRole))
		rec.CanShare = rec.AccessScope == service.DigitalAssetAccessScopePersonal
		if rec.AccessScope == service.DigitalAssetAccessScopeTeamShared && sharedTeamID > 0 {
			tid := sharedTeamID
			rec.SharedTeamID = &tid
			rec.SharedTeamName = sharedTeamName
		}
		out = append(out, rec)
		ids = append(ids, rec.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	itemsMap, err := loadDigitalAssetItemsMap(ctx, r.db, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Items = itemsMap[out[i].ID]
	}
	return out, nil
}

// GetDigitalAssetForUser enforces fail-closed single-point access resolution.
// Returns ErrDigitalAssetNotFound for any unauthorized user (never leaks existence).
func (r *TeamWorkspaceRepository) GetDigitalAssetForUser(ctx context.Context, userID int64, publicID string) (*service.DigitalAsset, error) {
	publicID = strings.TrimSpace(publicID)
	if userID <= 0 || publicID == "" {
		return nil, service.ErrDigitalAssetNotFound
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+digitalAssetSelectColumns+digitalAssetBaseFrom+`
		WHERE (da.public_id = $1 OR (da.source_kind = 'custom_voice' AND da.source_ref_id = $1))
		  AND da.deleted_at IS NULL
		LIMIT 1`, publicID)
	rec, err := scanDigitalAsset(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrDigitalAssetNotFound
		}
		return nil, err
	}

	switch rec.OwnerSpace {
	case service.DigitalAssetSpacePersonal:
		if rec.OwnerUserID != nil && *rec.OwnerUserID == userID {
			rec.AccessScope = service.DigitalAssetAccessScopePersonal
			rec.CanManage = true
			rec.CanShare = true
			sharesMap, err := loadActiveSharesMap(ctx, r.db, []int64{rec.ID})
			if err == nil {
				rec.Shares = sharesMap[rec.ID]
			}
			if rec.Shares == nil {
				rec.Shares = []service.DigitalAssetShare{}
			}
		} else {
			// Check whether caller shares an active team with the owner AND the owner explicitly shared this asset.
			var sharedTeamID int64
			var sharedTeamName string
			err := r.db.QueryRowContext(ctx, `
				SELECT t.id, t.name
				FROM digital_asset_shares das
				JOIN teams t ON t.id = das.team_id
				JOIN team_members tm_owner ON tm_owner.team_id = das.team_id AND tm_owner.user_id = $3 AND tm_owner.status = 'active'
				WHERE das.asset_id = $1
				  AND das.revoked_at IS NULL
				  AND t.status = 'active'
				  AND t.deleted_at IS NULL
				  AND (
					  EXISTS (SELECT 1 FROM team_members tm_viewer WHERE tm_viewer.team_id = das.team_id AND tm_viewer.user_id = $2 AND tm_viewer.status = 'active')
					  OR EXISTS (SELECT 1 FROM team_principals tp WHERE tp.team_id = das.team_id AND tp.user_id = $2)
				  )
				ORDER BY das.created_at ASC
				LIMIT 1
			`, rec.ID, userID, *rec.OwnerUserID).Scan(&sharedTeamID, &sharedTeamName)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, service.ErrDigitalAssetNotFound
			}
			if err != nil {
				return nil, err
			}
			rec.AccessScope = service.DigitalAssetAccessScopeTeamShared
			rec.CanManage = false
			rec.CanShare = false
			rec.SharedTeamID = &sharedTeamID
			rec.SharedTeamName = sharedTeamName
		}
	case service.DigitalAssetSpaceTeam:
		if rec.OwnerTeamID == nil {
			return nil, service.ErrDigitalAssetNotFound
		}
		var role, teamStatus string
		err := r.db.QueryRowContext(ctx, `
			SELECT tm.role, t.status
			FROM team_members tm
			JOIN teams t ON t.id = tm.team_id
			WHERE tm.team_id = $1
			  AND tm.user_id = $2
			  AND tm.status = 'active'
			  AND t.deleted_at IS NULL
			UNION ALL
			SELECT 'member', t.status
			FROM team_principals tp
			JOIN teams t ON t.id = tp.team_id
			WHERE tp.team_id = $1
			  AND tp.user_id = $2
			  AND t.status = 'active'
			  AND t.deleted_at IS NULL
			LIMIT 1
		`, *rec.OwnerTeamID, userID).Scan(&role, &teamStatus)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return nil, err
		}
		if teamStatus != "active" && !teamManagerRole(role) {
			return nil, service.ErrDigitalAssetNotFound
		}
		rec.AccessScope = service.DigitalAssetAccessScopeTeam
		rec.CanManage = teamManagerRole(role) && teamStatus == "active"
		rec.CanShare = false
	default:
		return nil, service.ErrDigitalAssetNotFound
	}

	itemsMap, err := loadDigitalAssetItemsMap(ctx, r.db, []int64{rec.ID})
	if err == nil {
		rec.Items = itemsMap[rec.ID]
	}
	if rec.AssetType == service.DigitalAssetTypeCharacterCard {
		assets := []service.DigitalAsset{rec}
		if err := r.hydrateCharacterCards(ctx, userID, assets); err != nil {
			return nil, err
		}
		rec = assets[0]
	}
	return &rec, nil
}

func insertDigitalAssetTx(ctx context.Context, tx *sql.Tx, space service.DigitalAssetSpace, ownerUserID, ownerTeamID, actorUserID int64, input service.DigitalAssetCreate) (string, error) {
	publicID := service.GenerateDigitalAssetPublicID(input.AssetType)
	tagsJSON, _ := json.Marshal(input.Tags)
	specJSON := []byte("{}")
	if len(input.Spec) > 0 {
		if b, err := json.Marshal(input.Spec); err == nil {
			specJSON = b
		}
	}
	status := "draft"
	if len(input.Items) > 0 {
		status = "ready"
	}
	var ownerUIDArg, ownerTIDArg any
	if space == service.DigitalAssetSpacePersonal {
		ownerUIDArg = ownerUserID
	} else {
		ownerTIDArg = ownerTeamID
	}
	var assetID int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO digital_assets (
			public_id, asset_type, owner_space, owner_user_id, owner_team_id, created_by_user_id,
			name, description, tags, status, source_kind, spec
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'native', $11)
		RETURNING id
	`, publicID, string(input.AssetType), string(space), ownerUIDArg, ownerTIDArg, actorUserID,
		input.Name, input.Description, tagsJSON, status, specJSON).Scan(&assetID); err != nil {
		return "", err
	}

	for idx, it := range input.Items {
		metaBytes := []byte("{}")
		if len(it.Metadata) > 0 {
			if b, err := json.Marshal(it.Metadata); err == nil {
				metaBytes = b
			}
		}
		sortOrder := it.SortOrder
		if sortOrder == 0 {
			sortOrder = idx
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO digital_asset_items (
				asset_id, slot, sort_order, title, mime_type, byte_size, width, height, duration_ms, storage_key, sha256, metadata
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		`, assetID, it.Slot, sortOrder, it.Title, it.MimeType, it.ByteSize, it.Width, it.Height, it.DurationMS, it.StorageKey, it.SHA256, metaBytes); err != nil {
			return "", err
		}
	}
	return publicID, nil
}

func (r *TeamWorkspaceRepository) CreatePersonalDigitalAsset(ctx context.Context, userID int64, input service.DigitalAssetCreate) (*service.DigitalAsset, error) {
	if userID <= 0 {
		return nil, service.ErrTeamForbidden
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var publicID string
	if err := r.write(ctx, func(tx *sql.Tx) error {
		var locked int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID).Scan(&locked); err != nil {
			return err
		}
		quota, err := personalStorageQuotaTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		if quota.Disabled {
			return service.ErrDigitalAssetSpaceDisabled
		}
		if quota.MaxPersistentAssets <= 0 || quota.PersistentCount >= quota.MaxPersistentAssets {
			return service.ErrDigitalAssetPersistentLimitExceeded
		}
		publicID, err = insertDigitalAssetTx(ctx, tx, service.DigitalAssetSpacePersonal, userID, 0, userID, input)
		return err
	}); err != nil {
		return nil, err
	}
	return r.GetDigitalAssetForUser(ctx, userID, publicID)
}

func (r *TeamWorkspaceRepository) CreateTeamDigitalAsset(ctx context.Context, teamID, actorUserID int64, input service.DigitalAssetCreate) (*service.DigitalAsset, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var publicID string
	if err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actorUserID, false, true)
		if err != nil {
			return err
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		if !teamManagerRole(a.role) {
			return service.ErrTeamForbidden
		}
		quota, err := teamStorageQuotaTx(ctx, tx, teamID)
		if err != nil {
			return err
		}
		if quota.Disabled {
			return service.ErrDigitalAssetSpaceDisabled
		}
		if quota.MaxPersistentAssets <= 0 || quota.PersistentCount >= quota.MaxPersistentAssets {
			return service.ErrDigitalAssetPersistentLimitExceeded
		}
		publicID, err = insertDigitalAssetTx(ctx, tx, service.DigitalAssetSpaceTeam, 0, teamID, actorUserID, input)
		if err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, actorUserID, "team.digital_asset.create", string(input.AssetType), 0)
	}); err != nil {
		return nil, err
	}
	return r.GetDigitalAssetForUser(ctx, actorUserID, publicID)
}

func (r *TeamWorkspaceRepository) UpdateDigitalAsset(ctx context.Context, userID int64, publicID string, input service.DigitalAssetUpdate) (*service.DigitalAsset, error) {
	publicID = strings.TrimSpace(publicID)
	if userID <= 0 || publicID == "" {
		return nil, service.ErrDigitalAssetNotFound
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if err := r.write(ctx, func(tx *sql.Tx) error {
		var (
			id          int64
			ownerSpace  string
			ownerUserID sql.NullInt64
			ownerTeamID sql.NullInt64
			sourceKind  string
			sourceRefID sql.NullString
			assetType   service.DigitalAssetType
			currentName string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, owner_space, owner_user_id, owner_team_id, source_kind, source_ref_id, asset_type, name
			FROM digital_assets
			WHERE (public_id = $1 OR (source_kind = 'custom_voice' AND source_ref_id = $1))
			  AND deleted_at IS NULL
			FOR UPDATE
		`, publicID).Scan(&id, &ownerSpace, &ownerUserID, &ownerTeamID, &sourceKind, &sourceRefID, &assetType, &currentName)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return err
		}
		if ownerSpace == string(service.DigitalAssetSpacePersonal) {
			if !ownerUserID.Valid || ownerUserID.Int64 != userID {
				return service.ErrDigitalAssetForbidden
			}
		} else {
			if !ownerTeamID.Valid {
				return service.ErrDigitalAssetForbidden
			}
			a, err := readTeamAccess(ctx, tx, ownerTeamID.Int64, userID, false, false)
			if err != nil {
				return service.ErrDigitalAssetForbidden
			}
			if a.status != "active" || !teamManagerRole(a.role) {
				return service.ErrDigitalAssetForbidden
			}
		}

		var nameArg, descArg, tagsArg, specArg any
		if input.Name != nil {
			nameArg = *input.Name
		}
		if input.Description != nil {
			descArg = *input.Description
		}
		if input.TagsSet {
			b, _ := json.Marshal(input.Tags)
			tagsArg = b
		}
		if input.Spec != nil {
			if assetType == service.DigitalAssetTypeCharacterCard {
				if input.Name != nil {
					currentName = *input.Name
				}
				spec, err := service.NormalizeCharacterCardSpec(currentName, input.Spec)
				if err != nil {
					return err
				}
				input.Spec = spec.Map()
			}
			b, _ := json.Marshal(input.Spec)
			specArg = b
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE digital_assets
			SET name = COALESCE($2, name),
			    description = COALESCE($3, description),
			    tags = COALESCE($4::jsonb, tags),
			    spec = CASE WHEN $5::jsonb IS NULL THEN spec
			                WHEN asset_type = 'character_card' THEN $5::jsonb ELSE spec || $5::jsonb END,
			    updated_at = NOW()
			WHERE id = $1
		`, id, nameArg, descArg, tagsArg, specArg); err != nil {
			return err
		}
		// Keep mirrored custom voice name/description in sync.
		if sourceKind == service.DigitalAssetSourceCustomVoice && sourceRefID.Valid && (input.Name != nil || input.Description != nil) {
			_, _ = tx.ExecContext(ctx, `
				UPDATE user_custom_voices
				SET preferred_name = COALESCE($2, preferred_name),
				    description = COALESCE($3, description),
				    updated_at = NOW()
				WHERE public_id = $1 AND deleted_at IS NULL
			`, sourceRefID.String, nameArg, descArg)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return r.GetDigitalAssetForUser(ctx, userID, publicID)
}

func (r *TeamWorkspaceRepository) DeleteDigitalAsset(ctx context.Context, userID int64, publicID string) error {
	_, err := r.DeleteDigitalAssetWithKeys(ctx, userID, publicID)
	return err
}

func (r *TeamWorkspaceRepository) DeleteDigitalAssetWithKeys(ctx context.Context, userID int64, publicID string) ([]string, error) {
	publicID = strings.TrimSpace(publicID)
	if userID <= 0 || publicID == "" {
		return nil, service.ErrDigitalAssetNotFound
	}
	keys := make([]string, 0)
	err := r.write(ctx, func(tx *sql.Tx) error {
		var (
			id          int64
			ownerSpace  string
			ownerUserID sql.NullInt64
			ownerTeamID sql.NullInt64
			sourceKind  string
			coverKey    string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, owner_space, owner_user_id, owner_team_id, source_kind, cover_storage_key
			FROM digital_assets
			WHERE public_id = $1 AND deleted_at IS NULL
			FOR UPDATE
		`, publicID).Scan(&id, &ownerSpace, &ownerUserID, &ownerTeamID, &sourceKind, &coverKey)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return err
		}
		if ownerSpace == string(service.DigitalAssetSpacePersonal) {
			if !ownerUserID.Valid || ownerUserID.Int64 != userID {
				return service.ErrDigitalAssetForbidden
			}
		} else {
			if !ownerTeamID.Valid {
				return service.ErrDigitalAssetForbidden
			}
			a, err := readTeamAccess(ctx, tx, ownerTeamID.Int64, userID, false, false)
			if err != nil {
				return service.ErrDigitalAssetForbidden
			}
			if a.status != "active" || !teamManagerRole(a.role) {
				return service.ErrDigitalAssetForbidden
			}
		}
		if sourceKind == service.DigitalAssetSourceCustomVoice {
			return service.ErrDigitalAssetVoiceNativeOnly
		}

		// Collect all stored object keys for post-commit cleanup.
		if rows, qErr := tx.QueryContext(ctx, `SELECT storage_key FROM digital_asset_items WHERE asset_id = $1 AND storage_key <> ''`, id); qErr == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var k string
				if rows.Scan(&k) == nil && strings.TrimSpace(k) != "" {
					keys = append(keys, strings.TrimSpace(k))
				}
			}
		}
		if strings.TrimSpace(coverKey) != "" {
			keys = append(keys, strings.TrimSpace(coverKey))
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE digital_assets
			SET status = 'deleted', deleted_at = NOW(), updated_at = NOW()
			WHERE id = $1
		`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE digital_asset_shares
			SET revoked_at = NOW()
			WHERE asset_id = $1 AND revoked_at IS NULL
		`, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return keys, nil
}

func personalStorageQuotaTx(ctx context.Context, q teamQueryer, userID int64) (*service.DigitalAssetStorageQuota, error) {
	var (
		level           int
		quotaMB         sql.NullInt64
		retentionDays   sql.NullInt64
		disabled        bool
		disabledReason  string
		overrideMaxCnt  sql.NullInt64
		overrideQuotaMB sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `
		SELECT
			COALESCE(m.level, 0),
			t.media_storage_quota_mb,
			t.media_retention_days,
			COALESCE(p.disabled, FALSE),
			COALESCE(p.disabled_reason, ''),
			p.max_persistent_assets,
			p.storage_quota_mb
		FROM users u
		LEFT JOIN user_membership_status m ON m.user_id = u.id
		LEFT JOIN membership_tiers t ON t.level = m.level
		LEFT JOIN user_digital_asset_policies p ON p.user_id = u.id
		WHERE u.id = $1
	`, userID).Scan(&level, &quotaMB, &retentionDays, &disabled, &disabledReason, &overrideMaxCnt, &overrideQuotaMB)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	tierMB := service.DefaultMediaStorageQuotaMB(level)
	if quotaMB.Valid && quotaMB.Int64 >= service.MinMediaStorageQuotaMB {
		tierMB = int(quotaMB.Int64)
	}
	effectiveMB := tierMB
	if overrideQuotaMB.Valid {
		effectiveMB = int(overrideQuotaMB.Int64)
	}
	effRetention := service.DefaultMediaRetentionDays(level)
	if retentionDays.Valid && retentionDays.Int64 >= service.MinMediaRetentionDays {
		effRetention = int(retentionDays.Int64)
	}
	maxPersistent := service.DefaultMaxPersistentAssets(level)
	if overrideMaxCnt.Valid {
		maxPersistent = int(overrideMaxCnt.Int64)
	}

	var (
		mediaUsedBytes  int64
		assetBytes      int64
		persistentCount int
	)
	_ = q.QueryRowContext(ctx, `
		SELECT
			COALESCE((SELECT SUM(v.media_size_bytes) FROM video_studio_jobs v
				WHERE v.user_id = $1 AND COALESCE(v.api_key_id, 0) = 0
				  AND v.state = 'completed' AND v.media_object_key IS NOT NULL
				  AND v.media_deleted_at IS NULL AND (v.media_expires_at IS NULL OR v.media_expires_at > NOW())), 0)
			+
			COALESCE((SELECT SUM(COALESCE(i.source_byte_length, 0)) FROM batch_image_jobs j
				JOIN batch_image_items i ON i.job_id = j.batch_id
				WHERE j.user_id = $1 AND COALESCE(j.api_key_id, 0) = 0
				  AND j.status = 'completed' AND j.output_deleted_at IS NULL
				  AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())), 0)
			+
			COALESCE((SELECT SUM(ca.byte_size) FROM canvas_audio_assets ca
				WHERE ca.user_id = $1 AND ca.status = 'completed'
				  AND (ca.expires_at IS NULL OR ca.expires_at > NOW())), 0)
	`, userID).Scan(&mediaUsedBytes)

	if err := q.QueryRowContext(ctx, `
		SELECT
			COALESCE((
				SELECT SUM(dai.byte_size)
				FROM digital_asset_items dai
				JOIN digital_assets da ON da.id = dai.asset_id
				WHERE da.owner_space = 'personal'
				  AND da.owner_user_id = $1
				  AND da.deleted_at IS NULL
			), 0),
			(
				SELECT COUNT(*)
				FROM digital_assets da
				WHERE da.owner_space = 'personal'
				  AND da.owner_user_id = $1
				  AND da.asset_type <> 'voice'
				  AND da.deleted_at IS NULL
			)
	`, userID).Scan(&assetBytes, &persistentCount); err != nil {
		return nil, err
	}

	quotaBytes := int64(effectiveMB) * 1024 * 1024
	usedBytes := mediaUsedBytes + assetBytes
	remaining := quotaBytes - usedBytes
	if remaining < 0 {
		remaining = 0
	}
	return &service.DigitalAssetStorageQuota{
		Space:               service.DigitalAssetSpacePersonal,
		MembershipLevel:     level,
		BaseQuotaMB:         effectiveMB,
		MembershipQuotaMB:   tierMB,
		EffectiveQuotaMB:    effectiveMB,
		QuotaBytes:          quotaBytes,
		UsedBytes:           usedBytes,
		DigitalAssetBytes:   assetBytes,
		EphemeralBytes:      mediaUsedBytes,
		RemainingBytes:      remaining,
		RetentionDays:       effRetention,
		PersistentCount:     persistentCount,
		MaxPersistentAssets: maxPersistent,
		Disabled:            disabled,
		DisabledReason:      disabledReason,
		StorageEnabled:      !disabled && effectiveMB > 0,
	}, nil
}

func teamStorageQuotaTx(ctx context.Context, q teamQueryer, teamID int64) (*service.DigitalAssetStorageQuota, error) {
	var (
		level          int
		baseMB         int
		tierMBNull     sql.NullInt64
		basePersistent int
		disabled       bool
		disabledReason string
	)
	err := q.QueryRowContext(ctx, `
		SELECT
			COALESCE(ums.level, 0),
			COALESCE(t.storage_quota_mb, $2),
			mt.media_storage_quota_mb,
			COALESCE(t.max_persistent_assets, $3),
			COALESCE(t.assets_disabled, FALSE),
			COALESCE(t.assets_disabled_reason, '')
		FROM teams t
		LEFT JOIN user_membership_status ums ON ums.user_id = t.principal_user_id
		LEFT JOIN membership_tiers mt ON mt.level = ums.level
		WHERE t.id = $1 AND t.deleted_at IS NULL
	`, teamID, service.DefaultTeamStorageQuotaMB, service.DefaultTeamMaxPersistentAssets).Scan(
		&level, &baseMB, &tierMBNull, &basePersistent, &disabled, &disabledReason,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamNotFound
	}
	if err != nil {
		return nil, err
	}
	membershipMB := service.DefaultMediaStorageQuotaMB(level)
	if tierMBNull.Valid && tierMBNull.Int64 >= service.MinMediaStorageQuotaMB {
		membershipMB = int(tierMBNull.Int64)
	}
	effectiveMB := 0
	if baseMB > 0 {
		effectiveMB = baseMB
		if membershipMB > effectiveMB {
			effectiveMB = membershipMB
		}
	}
	effectiveMaxPersistent := 0
	if basePersistent > 0 {
		effectiveMaxPersistent = basePersistent
		if tierCap := service.DefaultMaxPersistentAssets(level); tierCap > effectiveMaxPersistent {
			effectiveMaxPersistent = tierCap
		}
	}

	var (
		assetBytes      int64
		persistentCount int
	)
	if err := q.QueryRowContext(ctx, `
		SELECT
			COALESCE((
				SELECT SUM(dai.byte_size)
				FROM digital_asset_items dai
				JOIN digital_assets da ON da.id = dai.asset_id
				WHERE da.owner_space = 'team'
				  AND da.owner_team_id = $1
				  AND da.deleted_at IS NULL
			), 0),
			(
				SELECT COUNT(*)
				FROM digital_assets da
				WHERE da.owner_space = 'team'
				  AND da.owner_team_id = $1
				  AND da.asset_type <> 'voice'
				  AND da.deleted_at IS NULL
			)
	`, teamID).Scan(&assetBytes, &persistentCount); err != nil {
		return nil, err
	}

	quotaBytes := int64(effectiveMB) * 1024 * 1024
	remaining := quotaBytes - assetBytes
	if remaining < 0 {
		remaining = 0
	}
	return &service.DigitalAssetStorageQuota{
		Space:               service.DigitalAssetSpaceTeam,
		MembershipLevel:     level,
		BaseQuotaMB:         baseMB,
		MembershipQuotaMB:   membershipMB,
		EffectiveQuotaMB:    effectiveMB,
		QuotaBytes:          quotaBytes,
		UsedBytes:           assetBytes,
		DigitalAssetBytes:   assetBytes,
		RemainingBytes:      remaining,
		PersistentCount:     persistentCount,
		MaxPersistentAssets: effectiveMaxPersistent,
		Disabled:            disabled,
		DisabledReason:      disabledReason,
		StorageEnabled:      !disabled && effectiveMB > 0,
	}, nil
}

func (r *TeamWorkspaceRepository) GetPersonalStorageQuota(ctx context.Context, userID int64) (*service.DigitalAssetStorageQuota, error) {
	if userID <= 0 {
		return nil, service.ErrTeamForbidden
	}
	return personalStorageQuotaTx(ctx, r.db, userID)
}

func (r *TeamWorkspaceRepository) GetTeamStorageQuota(ctx context.Context, teamID int64) (*service.DigitalAssetStorageQuota, error) {
	if teamID <= 0 {
		return nil, service.ErrTeamNotFound
	}
	return teamStorageQuotaTx(ctx, r.db, teamID)
}

// PrepareDigitalAssetUpload verifies management permission on the asset and pre-checks
// remaining cloud storage quota BEFORE streaming the file into private object storage.
func (r *TeamWorkspaceRepository) PrepareDigitalAssetUpload(ctx context.Context, actorUserID int64, publicID, slot string, byteSize int64) (*service.DigitalAssetUploadTarget, error) {
	publicID = strings.TrimSpace(publicID)
	slot = strings.ToLower(strings.TrimSpace(slot))
	if actorUserID <= 0 || publicID == "" || slot == "" || byteSize <= 0 {
		return nil, service.ErrDigitalAssetInvalid
	}
	var (
		assetID     int64
		assetType   string
		ownerSpace  string
		ownerUserID sql.NullInt64
		ownerTeamID sql.NullInt64
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, asset_type, owner_space, owner_user_id, owner_team_id
		FROM digital_assets
		WHERE public_id = $1 AND deleted_at IS NULL
	`, publicID).Scan(&assetID, &assetType, &ownerSpace, &ownerUserID, &ownerTeamID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrDigitalAssetNotFound
	}
	if err != nil {
		return nil, err
	}

	target := &service.DigitalAssetUploadTarget{
		AssetID:    assetID,
		PublicID:   publicID,
		AssetType:  service.DigitalAssetType(assetType),
		OwnerSpace: service.DigitalAssetSpace(ownerSpace),
	}
	if target.OwnerSpace == service.DigitalAssetSpacePersonal {
		if !ownerUserID.Valid || ownerUserID.Int64 != actorUserID {
			return nil, service.ErrDigitalAssetForbidden
		}
		target.OwnerID = ownerUserID.Int64
		quota, err := personalStorageQuotaTx(ctx, r.db, target.OwnerID)
		if err != nil {
			return nil, err
		}
		if quota.Disabled {
			return nil, service.ErrDigitalAssetSpaceDisabled
		}
		if !quota.StorageEnabled || byteSize > quota.RemainingBytes {
			return nil, service.ErrDigitalAssetStorageQuotaExceeded
		}
	} else {
		if !ownerTeamID.Valid {
			return nil, service.ErrDigitalAssetForbidden
		}
		a, err := readTeamAccess(ctx, r.db, ownerTeamID.Int64, actorUserID, false, false)
		if err != nil || a.status != "active" || !teamManagerRole(a.role) {
			return nil, service.ErrDigitalAssetForbidden
		}
		target.OwnerID = ownerTeamID.Int64
		quota, err := teamStorageQuotaTx(ctx, r.db, target.OwnerID)
		if err != nil {
			return nil, err
		}
		if quota.Disabled {
			return nil, service.ErrDigitalAssetSpaceDisabled
		}
		if !quota.StorageEnabled || byteSize > quota.RemainingBytes {
			return nil, service.ErrDigitalAssetStorageQuotaExceeded
		}
	}
	return target, nil
}

// CommitDigitalAssetItem locks the owning space (user or team row) inside a transaction,
// re-verifies storage quota atomically to prevent concurrent over-quota races, and records
// the uploaded object item on digital_asset_items.
func (r *TeamWorkspaceRepository) CommitDigitalAssetItem(ctx context.Context, actorUserID int64, publicID string, input service.DigitalAssetItemInput) (*service.DigitalAssetItem, error) {
	publicID = strings.TrimSpace(publicID)
	input.Slot = strings.ToLower(strings.TrimSpace(input.Slot))
	if actorUserID <= 0 || publicID == "" || input.Slot == "" || input.ByteSize <= 0 || strings.TrimSpace(input.StorageKey) == "" {
		return nil, service.ErrDigitalAssetInvalid
	}
	var out service.DigitalAssetItem
	err := r.write(ctx, func(tx *sql.Tx) error {
		var (
			assetID     int64
			ownerSpace  string
			ownerUserID sql.NullInt64
			ownerTeamID sql.NullInt64
			coverKey    string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, owner_space, owner_user_id, owner_team_id, cover_storage_key
			FROM digital_assets
			WHERE public_id = $1 AND deleted_at IS NULL
		`, publicID).Scan(&assetID, &ownerSpace, &ownerUserID, &ownerTeamID, &coverKey)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return err
		}

		// Canonical lock order: lock owning space row (users or teams) before mutating asset rows.
		if ownerSpace == string(service.DigitalAssetSpacePersonal) {
			if !ownerUserID.Valid || ownerUserID.Int64 != actorUserID {
				return service.ErrDigitalAssetForbidden
			}
			var locked int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, ownerUserID.Int64).Scan(&locked); err != nil {
				return err
			}
			quota, err := personalStorageQuotaTx(ctx, tx, ownerUserID.Int64)
			if err != nil {
				return err
			}
			if quota.Disabled {
				return service.ErrDigitalAssetSpaceDisabled
			}
			if !quota.StorageEnabled || input.ByteSize > quota.RemainingBytes {
				return service.ErrDigitalAssetStorageQuotaExceeded
			}
		} else {
			if !ownerTeamID.Valid {
				return service.ErrDigitalAssetForbidden
			}
			a, err := readTeamAccess(ctx, tx, ownerTeamID.Int64, actorUserID, false, true)
			if err != nil || a.status != "active" || !teamManagerRole(a.role) {
				return service.ErrDigitalAssetForbidden
			}
			quota, err := teamStorageQuotaTx(ctx, tx, ownerTeamID.Int64)
			if err != nil {
				return err
			}
			if quota.Disabled {
				return service.ErrDigitalAssetSpaceDisabled
			}
			if !quota.StorageEnabled || input.ByteSize > quota.RemainingBytes {
				return service.ErrDigitalAssetStorageQuotaExceeded
			}
		}

		metaBytes := []byte("{}")
		if len(input.Metadata) > 0 {
			if b, mErr := json.Marshal(input.Metadata); mErr == nil {
				metaBytes = b
			}
		}
		var itemCount int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM digital_asset_items WHERE asset_id = $1`, assetID).Scan(&itemCount)
		sortOrder := input.SortOrder
		if sortOrder == 0 {
			sortOrder = itemCount
		}

		var metaRaw []byte
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO digital_asset_items (
				asset_id, slot, sort_order, title, mime_type, byte_size, width, height, duration_ms, storage_key, sha256, metadata
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
			RETURNING id, asset_id, slot, sort_order, title, mime_type, byte_size, width, height, duration_ms, storage_key, sha256, metadata, created_at, updated_at
		`, assetID, input.Slot, sortOrder, strings.TrimSpace(input.Title), input.MimeType, input.ByteSize,
			input.Width, input.Height, input.DurationMS, input.StorageKey, input.SHA256, metaBytes).Scan(
			&out.ID, &out.AssetID, &out.Slot, &out.SortOrder, &out.Title, &out.MimeType,
			&out.ByteSize, &out.Width, &out.Height, &out.DurationMS, &out.StorageKey, &out.SHA256,
			&metaRaw, &out.CreatedAt, &out.UpdatedAt,
		); err != nil {
			return err
		}
		if len(metaRaw) > 0 {
			var m map[string]any
			if json.Unmarshal(metaRaw, &m) == nil && len(m) > 0 {
				out.Metadata = m
			}
		}

		// Promote draft assets to ready once at least one file is uploaded; populate cover image automatically.
		nextCoverKey := coverKey
		nextCoverMIME := ""
		if strings.HasPrefix(input.MimeType, "image/") && (coverKey == "" || input.Slot == "cover_frame" || input.Slot == "front" || input.Slot == "portrait_image") {
			nextCoverKey = input.StorageKey
			nextCoverMIME = input.MimeType
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE digital_assets
			SET status = CASE WHEN status = 'draft' THEN 'ready' ELSE status END,
			    cover_storage_key = CASE WHEN $2 <> '' THEN $2 ELSE cover_storage_key END,
			    cover_mime_type = CASE WHEN $3 <> '' THEN $3 ELSE cover_mime_type END,
			    updated_at = NOW()
			WHERE id = $1
		`, assetID, nextCoverKey, nextCoverMIME)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteDigitalAssetItem removes an uploaded slot file from an asset (reclaiming storage quota)
// and returns the object storage key to delete post-commit.
func (r *TeamWorkspaceRepository) DeleteDigitalAssetItem(ctx context.Context, actorUserID int64, publicID string, itemID int64) (string, error) {
	publicID = strings.TrimSpace(publicID)
	if actorUserID <= 0 || publicID == "" || itemID <= 0 {
		return "", service.ErrDigitalAssetItemNotFound
	}
	var storageKey string
	err := r.write(ctx, func(tx *sql.Tx) error {
		var (
			assetID     int64
			ownerSpace  string
			ownerUserID sql.NullInt64
			ownerTeamID sql.NullInt64
			coverKey    string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, owner_space, owner_user_id, owner_team_id, cover_storage_key
			FROM digital_assets
			WHERE public_id = $1 AND deleted_at IS NULL
			FOR UPDATE
		`, publicID).Scan(&assetID, &ownerSpace, &ownerUserID, &ownerTeamID, &coverKey)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return err
		}
		if ownerSpace == string(service.DigitalAssetSpacePersonal) {
			if !ownerUserID.Valid || ownerUserID.Int64 != actorUserID {
				return service.ErrDigitalAssetForbidden
			}
		} else {
			if !ownerTeamID.Valid {
				return service.ErrDigitalAssetForbidden
			}
			a, err := readTeamAccess(ctx, tx, ownerTeamID.Int64, actorUserID, false, false)
			if err != nil || a.status != "active" || !teamManagerRole(a.role) {
				return service.ErrDigitalAssetForbidden
			}
		}

		err = tx.QueryRowContext(ctx, `
			DELETE FROM digital_asset_items
			WHERE id = $1 AND asset_id = $2
			RETURNING storage_key
		`, itemID, assetID).Scan(&storageKey)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetItemNotFound
		}
		if err != nil {
			return err
		}
		if storageKey != "" && storageKey == coverKey {
			_, _ = tx.ExecContext(ctx, `UPDATE digital_assets SET cover_storage_key = '', cover_mime_type = '', updated_at = NOW() WHERE id = $1`, assetID)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(storageKey), nil
}

// SharePersonalAssetToTeam grants active members of teamID read/use access to a personal asset
// WITHOUT moving it into team ownership or consuming team quota.
func (r *TeamWorkspaceRepository) SharePersonalAssetToTeam(ctx context.Context, userID int64, publicID string, teamID int64) (*service.DigitalAssetShare, error) {
	publicID = strings.TrimSpace(publicID)
	if userID <= 0 || publicID == "" || teamID <= 0 {
		return nil, service.ErrDigitalAssetInvalid
	}
	var out service.DigitalAssetShare
	err := r.write(ctx, func(tx *sql.Tx) error {
		// Ensure voice records are mirrored before sharing by public_id or cv_ id.
		_ = syncUserPersonalVoicesToDigitalAssets(ctx, tx, userID)

		// Lock team first to follow canonical lock ordering.
		a, err := readTeamAccess(ctx, tx, teamID, userID, false, true)
		if err != nil {
			return err
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}

		var (
			assetID     int64
			ownerSpace  string
			ownerUserID sql.NullInt64
		)
		err = tx.QueryRowContext(ctx, `
			SELECT id, owner_space, owner_user_id
			FROM digital_assets
			WHERE (public_id = $1 OR (source_kind = 'custom_voice' AND source_ref_id = $1))
			  AND deleted_at IS NULL
			FOR UPDATE
		`, publicID).Scan(&assetID, &ownerSpace, &ownerUserID)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return err
		}
		if ownerSpace != string(service.DigitalAssetSpacePersonal) || !ownerUserID.Valid || ownerUserID.Int64 != userID {
			return service.ErrDigitalAssetShareNotAllowed
		}

		// Idempotent upsert for active share.
		var shareID int64
		err = tx.QueryRowContext(ctx, `
			SELECT id FROM digital_asset_shares
			WHERE asset_id = $1 AND team_id = $2 AND revoked_at IS NULL
		`, assetID, teamID).Scan(&shareID)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, `
				INSERT INTO digital_asset_shares (asset_id, team_id, shared_by_user_id, permission)
				VALUES ($1, $2, $3, 'use')
				RETURNING id
			`, assetID, teamID, userID).Scan(&shareID)
		}
		if err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, userID, "team.digital_asset.share", "digital_asset", assetID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
			SELECT das.id, das.asset_id, das.team_id, COALESCE(t.name, ''),
			       das.shared_by_user_id, COALESCE(NULLIF(u.username, ''), u.email, ''),
			       das.permission, das.created_at
			FROM digital_asset_shares das
			JOIN teams t ON t.id = das.team_id
			LEFT JOIN users u ON u.id = das.shared_by_user_id
			WHERE das.id = $1
		`, shareID).Scan(
			&out.ID, &out.AssetID, &out.TeamID, &out.TeamName,
			&out.SharedByUserID, &out.SharedByName,
			&out.Permission, &out.CreatedAt,
		)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UnsharePersonalAssetFromTeam revokes a personal->team share.
// Both the personal asset owner and an active manager (owner/admin) of target team may revoke it.
func (r *TeamWorkspaceRepository) UnsharePersonalAssetFromTeam(ctx context.Context, actorUserID int64, publicID string, teamID int64) error {
	publicID = strings.TrimSpace(publicID)
	if actorUserID <= 0 || publicID == "" || teamID <= 0 {
		return service.ErrDigitalAssetInvalid
	}
	return r.write(ctx, func(tx *sql.Tx) error {
		var (
			assetID     int64
			ownerUserID sql.NullInt64
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, owner_user_id
			FROM digital_assets
			WHERE (public_id = $1 OR (source_kind = 'custom_voice' AND source_ref_id = $1))
			  AND owner_space = 'personal'
			  AND deleted_at IS NULL
			FOR UPDATE
		`, publicID).Scan(&assetID, &ownerUserID)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return err
		}

		allowed := ownerUserID.Valid && ownerUserID.Int64 == actorUserID
		if !allowed {
			if a, err := readTeamAccess(ctx, tx, teamID, actorUserID, false, false); err == nil && teamManagerRole(a.role) {
				allowed = true
			}
		}
		if !allowed {
			return service.ErrDigitalAssetForbidden
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE digital_asset_shares
			SET revoked_at = NOW()
			WHERE asset_id = $1 AND team_id = $2 AND revoked_at IS NULL
		`, assetID, teamID); err != nil {
			return err
		}
		_ = teamAudit(ctx, tx, teamID, actorUserID, "team.digital_asset.unshare", "digital_asset", assetID)
		return nil
	})
}
