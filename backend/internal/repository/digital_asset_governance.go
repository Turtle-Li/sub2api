package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// ListEphemeralCloudMedia aggregates a user's active temporary generated works across
// Image Studio, Video Studio, and Audio Studio (TTS / BGM / uploads) that are governed
// by membership-tier retention days (e.g. 7 / 14 days).
func (r *TeamWorkspaceRepository) ListEphemeralCloudMedia(ctx context.Context, userID int64, kind string, limit int) (*service.EphemeralCloudMediaView, error) {
	if userID <= 0 {
		return nil, service.ErrTeamForbidden
	}
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "all" {
		kind = ""
	}

	quota, err := personalStorageQuotaTx(ctx, r.db, userID)
	if err != nil {
		return nil, err
	}
	view := &service.EphemeralCloudMediaView{
		MembershipLevel: quota.MembershipLevel,
		RetentionDays:   quota.RetentionDays,
		Counts: map[string]int{
			"image": 0,
			"video": 0,
			"tts":   0,
			"bgm":   0,
		},
		Items: make([]service.EphemeralCloudMediaItem, 0),
	}

	// 1. Ephemeral Image Studio batches (batch_image_jobs).
	if kind == "" || kind == "image" {
		rows, qErr := r.db.QueryContext(ctx, `
			SELECT
				j.batch_id,
				COALESCE(NULLIF(j.display_name, ''), j.model, j.batch_id),
				COALESCE(j.model, ''),
				COUNT(i.id),
				COALESCE(SUM(COALESCE(i.source_byte_length, 0)), 0),
				COALESCE(MIN(CASE WHEN i.status IN ('success', 'result_available') THEN i.custom_id END), ''),
				j.created_at,
				j.output_expires_at
			FROM batch_image_jobs j
			LEFT JOIN batch_image_items i ON i.job_id = j.batch_id
			WHERE j.user_id = $1
			  AND COALESCE(j.api_key_id, 0) = 0
			  AND j.status = 'completed'
			  AND j.output_deleted_at IS NULL
			  AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())
			GROUP BY j.batch_id, j.display_name, j.model, j.created_at, j.output_expires_at
			ORDER BY j.created_at DESC
			LIMIT $2
		`, userID, limit)
		if qErr == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var (
					id, title, model, firstItemID string
					cnt                           int
					bytesTotal                    int64
					createdAt                     time.Time
					expiresAt                     sql.NullTime
				)
				if rows.Scan(&id, &title, &model, &cnt, &bytesTotal, &firstItemID, &createdAt, &expiresAt) == nil {
					previewPath := ""
					if firstItemID != "" {
						previewPath = "/api/v1/image-studio/wallet/batches/" + url.PathEscape(id) + "/items/" + url.PathEscape(firstItemID) + "/thumbnail"
					}
					item := service.EphemeralCloudMediaItem{
						Kind:         "image",
						SourceKind:   "batch_image",
						SourceID:     id,
						SourceItemID: firstItemID,
						Title:        title,
						Model:        model,
						MimeType:     "image/*",
						ItemCount:    cnt,
						ByteSize:     bytesTotal,
						Status:       "completed",
						CanPromote:   firstItemID != "",
						PreviewPath:  previewPath,
						StudioPath:   "/image-studio",
						CreatedAt:    createdAt,
					}
					if expiresAt.Valid {
						t := expiresAt.Time
						item.ExpiresAt = &t
					}
					view.Items = append(view.Items, item)
					view.Counts["image"]++
					view.TotalBytes += bytesTotal
				}
			}
		}
	}

	// 2. Ephemeral Video Studio archived videos (video_studio_jobs).
	if kind == "" || kind == "video" {
		rows, qErr := r.db.QueryContext(ctx, `
			SELECT
				v.id::text,
				COALESCE(NULLIF(LEFT(v.prompt, 80), ''), v.model, v.id::text),
				COALESCE(v.model, ''),
				COALESCE(v.media_content_type, 'video/mp4'),
				COALESCE(v.media_size_bytes, 0),
				COALESCE(v.poster_object_key, ''),
				v.created_at,
				v.media_expires_at
			FROM video_studio_jobs v
			WHERE v.user_id = $1
			  AND COALESCE(v.api_key_id, 0) = 0
			  AND v.state = 'completed'
			  AND v.media_object_key IS NOT NULL
			  AND v.media_deleted_at IS NULL
			  AND (v.media_expires_at IS NULL OR v.media_expires_at > NOW())
			ORDER BY v.created_at DESC
			LIMIT $2
		`, userID, limit)
		if qErr == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var (
					id, title, model, mimeType, posterKey string
					byteSize                              int64
					createdAt                             time.Time
					expiresAt                             sql.NullTime
				)
				if rows.Scan(&id, &title, &model, &mimeType, &byteSize, &posterKey, &createdAt, &expiresAt) == nil {
					previewPath := ""
					if strings.TrimSpace(posterKey) != "" {
						previewPath = "/api/v1/video-studio/jobs/" + url.PathEscape(id) + "/poster"
					}
					item := service.EphemeralCloudMediaItem{
						Kind:        "video",
						SourceKind:  "video_studio",
						SourceID:    id,
						Title:       title,
						Model:       model,
						MimeType:    mimeType,
						ItemCount:   1,
						ByteSize:    byteSize,
						Status:      "completed",
						CanPromote:  true,
						PreviewPath: previewPath,
						StudioPath:  "/video-studio",
						CreatedAt:   createdAt,
					}
					if expiresAt.Valid {
						t := expiresAt.Time
						item.ExpiresAt = &t
					}
					view.Items = append(view.Items, item)
					view.Counts["video"]++
					view.TotalBytes += byteSize
				}
			}
		}
	}

	// 3. Ephemeral Audio Studio TTS & BGM assets (canvas_audio_assets).
	if kind == "" || kind == "tts" || kind == "bgm" || kind == "audio" {
		rows, qErr := r.db.QueryContext(ctx, `
			SELECT
				ca.id::text,
				ca.kind,
				COALESCE(NULLIF(ca.title, ''), ca.kind),
				COALESCE(ca.model, ''),
				COALESCE(ca.mime_type, 'audio/mpeg'),
				COALESCE(ca.byte_size, 0),
				COALESCE(ca.duration_ms, 0),
				ca.created_at,
				ca.expires_at
			FROM canvas_audio_assets ca
			WHERE ca.user_id = $1
			  AND ca.status = 'completed'
			  AND ca.storage_key <> ''
			  AND (ca.expires_at IS NULL OR ca.expires_at > NOW())
			ORDER BY ca.created_at DESC
			LIMIT $2
		`, userID, limit)
		if qErr == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var (
					id, aKind, title, model, mimeType string
					byteSize                          int64
					durationMS                        int
					createdAt                         time.Time
					expiresAt                         sql.NullTime
				)
				if rows.Scan(&id, &aKind, &title, &model, &mimeType, &byteSize, &durationMS, &createdAt, &expiresAt) == nil {
					mappedKind := "tts"
					if aKind == "bgm" || aKind == "sfx" {
						mappedKind = "bgm"
					}
					if kind != "" && kind != "audio" && mappedKind != kind {
						continue
					}
					item := service.EphemeralCloudMediaItem{
						Kind:       mappedKind,
						SourceKind: "canvas_audio",
						SourceID:   id,
						Title:      title,
						Model:      model,
						MimeType:   mimeType,
						ItemCount:  1,
						ByteSize:   byteSize,
						DurationMS: durationMS,
						Status:     "completed",
						CanPromote: true,
						StudioPath: "/creative-canvas",
						CreatedAt:  createdAt,
					}
					if expiresAt.Valid {
						t := expiresAt.Time
						item.ExpiresAt = &t
					}
					view.Items = append(view.Items, item)
					view.Counts[mappedKind]++
					view.TotalBytes += byteSize
				}
			}
		}
	}

	sort.Slice(view.Items, func(i, j int) bool {
		return view.Items[i].CreatedAt.After(view.Items[j].CreatedAt)
	})
	if len(view.Items) > limit {
		view.Items = view.Items[:limit]
	}
	return view, nil
}

// LookupEphemeralSourceForPromote strictly verifies ownership (user_id = $1) of an
// ephemeral work before the server copies it into a persistent digital asset.
func (r *TeamWorkspaceRepository) LookupEphemeralSourceForPromote(ctx context.Context, userID int64, sourceKind, sourceID, itemID string, imageIndex int) (*service.EphemeralSourceObject, error) {
	sourceKind = strings.ToLower(strings.TrimSpace(sourceKind))
	sourceID = strings.TrimSpace(sourceID)
	itemID = strings.TrimSpace(itemID)
	if imageIndex < 0 {
		imageIndex = 0
	}
	if userID <= 0 || sourceID == "" {
		return nil, service.ErrDigitalAssetNotFound
	}
	switch sourceKind {
	case "batch_image":
		var (
			title       string
			resolvedCID string
			mimeType    string
			byteSize    int64
		)
		var err error
		if itemID != "" {
			err = r.db.QueryRowContext(ctx, `
				SELECT
					COALESCE(NULLIF(j.display_name, ''), j.model, j.batch_id),
					i.custom_id,
					COALESCE(i.mime_type, 'image/png'),
					COALESCE(i.source_byte_length, 0)
				FROM batch_image_jobs j
				JOIN batch_image_items i ON i.job_id = j.batch_id
				WHERE j.user_id = $1
				  AND COALESCE(j.api_key_id, 0) = 0
				  AND j.batch_id = $2
				  AND i.custom_id = $3
				  AND j.status = 'completed'
				  AND j.output_deleted_at IS NULL
				  AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())
				  AND i.status IN ('success', 'result_available')
				LIMIT 1
			`, userID, sourceID, itemID).Scan(&title, &resolvedCID, &mimeType, &byteSize)
		} else {
			err = r.db.QueryRowContext(ctx, `
				SELECT
					COALESCE(NULLIF(j.display_name, ''), j.model, j.batch_id),
					i.custom_id,
					COALESCE(i.mime_type, 'image/png'),
					COALESCE(i.source_byte_length, 0)
				FROM batch_image_jobs j
				JOIN batch_image_items i ON i.job_id = j.batch_id
				WHERE j.user_id = $1
				  AND COALESCE(j.api_key_id, 0) = 0
				  AND j.batch_id = $2
				  AND j.status = 'completed'
				  AND j.output_deleted_at IS NULL
				  AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())
				  AND i.status IN ('success', 'result_available')
				ORDER BY i.id ASC
				LIMIT 1
			`, userID, sourceID).Scan(&title, &resolvedCID, &mimeType, &byteSize)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return nil, err
		}
		return &service.EphemeralSourceObject{
			SourceKind:   "batch_image",
			SourceID:     sourceID,
			ItemID:       resolvedCID,
			ImageIndex:   imageIndex,
			MimeType:     mimeType,
			ByteSize:     byteSize,
			Title:        title,
			IsBatchImage: true,
		}, nil

	case "video_studio":
		var out service.EphemeralSourceObject
		err := r.db.QueryRowContext(ctx, `
			SELECT
				v.media_object_key,
				COALESCE(v.media_content_type, 'video/mp4'),
				COALESCE(v.media_size_bytes, 0),
				COALESCE(NULLIF(LEFT(v.prompt, 80), ''), v.model, v.id::text)
			FROM video_studio_jobs v
			WHERE v.user_id = $1
			  AND v.id::text = $2
			  AND v.state = 'completed'
			  AND v.media_object_key IS NOT NULL
			  AND v.media_deleted_at IS NULL
			  AND (v.media_expires_at IS NULL OR v.media_expires_at > NOW())
		`, userID, sourceID).Scan(&out.StorageKey, &out.MimeType, &out.ByteSize, &out.Title)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return nil, err
		}
		out.SourceKind = "video_studio"
		out.SourceID = sourceID
		return &out, nil

	case "canvas_audio":
		var out service.EphemeralSourceObject
		err := r.db.QueryRowContext(ctx, `
			SELECT
				ca.storage_key,
				COALESCE(ca.mime_type, 'audio/mpeg'),
				COALESCE(ca.byte_size, 0),
				COALESCE(ca.duration_ms, 0),
				COALESCE(NULLIF(ca.title, ''), ca.kind)
			FROM canvas_audio_assets ca
			WHERE ca.user_id = $1
			  AND ca.id::text = $2
			  AND ca.status = 'completed'
			  AND ca.storage_key <> ''
			  AND (ca.expires_at IS NULL OR ca.expires_at > NOW())
		`, userID, sourceID).Scan(&out.StorageKey, &out.MimeType, &out.ByteSize, &out.DurationMS, &out.Title)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrDigitalAssetNotFound
		}
		if err != nil {
			return nil, err
		}
		out.SourceKind = "canvas_audio"
		out.SourceID = sourceID
		out.IsAudioFS = true
		return &out, nil
	default:
		return nil, service.ErrDigitalAssetInvalid
	}
}

// GetAdminDigitalAssetsOverview returns privacy-preserving aggregate counts and storage usage
// across all personal and team spaces without exposing any asset content.
func (r *TeamWorkspaceRepository) GetAdminDigitalAssetsOverview(ctx context.Context) (*service.AdminDigitalAssetsOverview, error) {
	out := &service.AdminDigitalAssetsOverview{
		ByType: map[string]int64{
			string(service.DigitalAssetTypeVoice):               0,
			string(service.DigitalAssetTypeCharacterCard):       0,
			string(service.DigitalAssetTypeCharacterTurnaround): 0,
			string(service.DigitalAssetTypeDigitalHumanPlate):   0,
			string(service.DigitalAssetTypeAudioAsset):          0,
			string(service.DigitalAssetTypeReferenceMedia):      0,
		},
	}
	if err := r.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM digital_assets WHERE deleted_at IS NULL),
			(SELECT COUNT(*) FROM digital_assets WHERE owner_space = 'personal' AND deleted_at IS NULL),
			(SELECT COUNT(*) FROM digital_assets WHERE owner_space = 'team' AND deleted_at IS NULL),
			(SELECT COUNT(*) FROM digital_asset_shares WHERE revoked_at IS NULL),
			COALESCE((SELECT SUM(dai.byte_size) FROM digital_asset_items dai JOIN digital_assets da ON da.id = dai.asset_id WHERE da.deleted_at IS NULL), 0),
			(
				COALESCE((SELECT SUM(v.media_size_bytes) FROM video_studio_jobs v WHERE v.state = 'completed' AND v.media_object_key IS NOT NULL AND v.media_deleted_at IS NULL AND (v.media_expires_at IS NULL OR v.media_expires_at > NOW())), 0)
				+
				COALESCE((SELECT SUM(COALESCE(i.source_byte_length, 0)) FROM batch_image_jobs j JOIN batch_image_items i ON i.job_id = j.batch_id WHERE j.status = 'completed' AND j.output_deleted_at IS NULL AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())), 0)
				+
				COALESCE((SELECT SUM(ca.byte_size) FROM canvas_audio_assets ca WHERE ca.status = 'completed' AND (ca.expires_at IS NULL OR ca.expires_at > NOW())), 0)
			),
			(SELECT COUNT(*) FROM user_digital_asset_policies WHERE disabled = TRUE OR max_persistent_assets IS NOT NULL OR storage_quota_mb IS NOT NULL),
			(SELECT COUNT(*) FROM teams WHERE deleted_at IS NULL AND assets_disabled = TRUE)
	`).Scan(
		&out.TotalPersistentAssets, &out.PersonalAssets, &out.TeamAssets, &out.ActiveShares,
		&out.PersistentBytes, &out.EphemeralBytes, &out.RestrictedUsers, &out.RestrictedTeams,
	); err != nil {
		return nil, err
	}
	if rows, err := r.db.QueryContext(ctx, `SELECT asset_type, COUNT(*) FROM digital_assets WHERE deleted_at IS NULL GROUP BY asset_type`); err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t string
			var n int64
			if rows.Scan(&t, &n) == nil {
				out.ByType[t] = n
			}
		}
	}
	return out, nil
}

// ListAdminUserDigitalAssetUsage lists aggregate per-user usage and governance overrides (metadata only, zero private media).
func (r *TeamWorkspaceRepository) ListAdminUserDigitalAssetUsage(ctx context.Context, query string, onlyRestricted bool, limit, offset int) ([]service.AdminUserDigitalAssetUsage, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := `u.deleted_at IS NULL AND u.email NOT LIKE '%@team.sub2api.invalid'`
	args := []any{}
	argIdx := 1
	if q := strings.TrimSpace(query); q != "" {
		where += fmt.Sprintf(` AND (u.email ILIKE $%d OR u.username ILIKE $%d OR u.id::text = $%d)`, argIdx, argIdx, argIdx+1)
		args = append(args, "%"+q+"%", q)
		argIdx += 2
	}
	if onlyRestricted {
		where += ` AND (COALESCE(p.disabled, FALSE) = TRUE OR p.max_persistent_assets IS NOT NULL OR p.storage_quota_mb IS NOT NULL)`
	}
	args = append(args, limit, offset)
	sqlText := fmt.Sprintf(`
		WITH asset_agg AS (
			SELECT
				da.owner_user_id AS user_id,
				COUNT(*) FILTER (WHERE da.asset_type <> 'voice') AS persistent_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'voice') AS voice_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'character_card') AS character_card_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'character_turnaround') AS turnaround_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'digital_human_plate') AS digital_human_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'audio_asset') AS audio_asset_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'reference_media') AS reference_media_count
			FROM digital_assets da
			WHERE da.owner_space = 'personal' AND da.deleted_at IS NULL
			GROUP BY da.owner_user_id
		),
		bytes_agg AS (
			SELECT da.owner_user_id AS user_id, COALESCE(SUM(dai.byte_size), 0) AS persistent_bytes
			FROM digital_asset_items dai
			JOIN digital_assets da ON da.id = dai.asset_id
			WHERE da.owner_space = 'personal' AND da.deleted_at IS NULL
			GROUP BY da.owner_user_id
		)
		SELECT
			u.id,
			COALESCE(u.username, ''),
			COALESCE(u.email, ''),
			COALESCE(ums.level, 0),
			mt.media_storage_quota_mb,
			COALESCE(aa.persistent_count, 0),
			COALESCE(aa.voice_count, 0),
			COALESCE(aa.character_card_count, 0),
			COALESCE(aa.turnaround_count, 0),
			COALESCE(aa.digital_human_count, 0),
			COALESCE(aa.audio_asset_count, 0),
			COALESCE(aa.reference_media_count, 0),
			COALESCE(ba.persistent_bytes, 0),
			(
				COALESCE((SELECT SUM(v.media_size_bytes) FROM video_studio_jobs v WHERE v.user_id = u.id AND COALESCE(v.api_key_id, 0) = 0 AND v.state = 'completed' AND v.media_object_key IS NOT NULL AND v.media_deleted_at IS NULL AND (v.media_expires_at IS NULL OR v.media_expires_at > NOW())), 0)
				+
				COALESCE((SELECT SUM(COALESCE(i.source_byte_length, 0)) FROM batch_image_jobs j JOIN batch_image_items i ON i.job_id = j.batch_id WHERE j.user_id = u.id AND COALESCE(j.api_key_id, 0) = 0 AND j.status = 'completed' AND j.output_deleted_at IS NULL AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())), 0)
				+
				COALESCE((SELECT SUM(ca.byte_size) FROM canvas_audio_assets ca WHERE ca.user_id = u.id AND ca.status = 'completed' AND (ca.expires_at IS NULL OR ca.expires_at > NOW())), 0)
			) AS ephemeral_bytes,
			COALESCE(p.disabled, FALSE),
			COALESCE(p.disabled_reason, ''),
			p.max_persistent_assets,
			p.storage_quota_mb,
			COALESCE(p.updated_at, u.updated_at)
		FROM users u
		LEFT JOIN user_membership_status ums ON ums.user_id = u.id
		LEFT JOIN membership_tiers mt ON mt.level = ums.level
		LEFT JOIN asset_agg aa ON aa.user_id = u.id
		LEFT JOIN bytes_agg ba ON ba.user_id = u.id
		LEFT JOIN user_digital_asset_policies p ON p.user_id = u.id
		WHERE %s
		ORDER BY (COALESCE(ba.persistent_bytes, 0) > 0 OR COALESCE(aa.persistent_count, 0) > 0 OR COALESCE(aa.voice_count, 0) > 0 OR COALESCE(p.disabled, FALSE)) DESC,
		         COALESCE(ba.persistent_bytes, 0) DESC,
		         COALESCE(aa.persistent_count, 0) DESC,
		         u.id DESC
		LIMIT $%d OFFSET $%d
	`, where, argIdx, argIdx+1)

	rows, err := r.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.AdminUserDigitalAssetUsage, 0)
	for rows.Next() {
		var (
			rec         service.AdminUserDigitalAssetUsage
			tierQuotaMB sql.NullInt64
			overrideMax sql.NullInt64
			overrideQMB sql.NullInt64
		)
		if err := rows.Scan(
			&rec.UserID, &rec.Username, &rec.Email, &rec.MembershipLevel, &tierQuotaMB,
			&rec.PersistentCount, &rec.VoiceCount, &rec.CharacterCardCount, &rec.TurnaroundCount, &rec.DigitalHumanCount,
			&rec.AudioAssetCount, &rec.ReferenceMediaCount,
			&rec.PersistentBytes, &rec.EphemeralBytes,
			&rec.Disabled, &rec.DisabledReason, &overrideMax, &overrideQMB, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		effQuota := service.DefaultMediaStorageQuotaMB(rec.MembershipLevel)
		if tierQuotaMB.Valid && tierQuotaMB.Int64 >= service.MinMediaStorageQuotaMB {
			effQuota = int(tierQuotaMB.Int64)
		}
		if overrideQMB.Valid {
			v := int(overrideQMB.Int64)
			rec.OverrideStorageQuotaMB = &v
			effQuota = v
		}
		rec.EffectiveStorageQuotaMB = effQuota

		effMax := service.DefaultMaxPersistentAssets(rec.MembershipLevel)
		if overrideMax.Valid {
			v := int(overrideMax.Int64)
			rec.OverrideMaxPersistentAssets = &v
			effMax = v
		}
		rec.EffectiveMaxPersistent = effMax
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *TeamWorkspaceRepository) UpdateAdminUserDigitalAssetPolicy(ctx context.Context, adminActor, userID int64, input service.AdminUserDigitalAssetPolicyUpdate) (*service.AdminUserDigitalAssetUsage, error) {
	if userID <= 0 {
		return nil, service.ErrDigitalAssetInvalid
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if err := r.write(ctx, func(tx *sql.Tx) error {
		var exists int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL FOR NO KEY UPDATE`, userID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrDigitalAssetNotFound
			}
			return err
		}
		// Ensure policy row exists.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_digital_asset_policies (user_id, updated_by)
			VALUES ($1, $2)
			ON CONFLICT (user_id) DO NOTHING
		`, userID, adminActor); err != nil {
			return err
		}
		var (
			disabledArg any
			reasonArg   any
			maxArg      any
			quotaArg    any
		)
		if input.Disabled != nil {
			disabledArg = *input.Disabled
		}
		if input.DisabledReason != nil {
			reasonArg = *input.DisabledReason
		}
		if input.MaxPersistentAssets != nil {
			maxArg = *input.MaxPersistentAssets
		}
		if input.StorageQuotaMB != nil {
			quotaArg = *input.StorageQuotaMB
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE user_digital_asset_policies
			SET disabled = COALESCE($2, disabled),
			    disabled_reason = COALESCE($3, disabled_reason),
			    max_persistent_assets = CASE WHEN $4::boolean THEN NULL ELSE COALESCE($5, max_persistent_assets) END,
			    storage_quota_mb = CASE WHEN $6::boolean THEN NULL ELSE COALESCE($7, storage_quota_mb) END,
			    updated_by = $8,
			    updated_at = NOW()
			WHERE user_id = $1
		`, userID, disabledArg, reasonArg, input.ClearMaxPersistent, maxArg, input.ClearStorageQuotaMB, quotaArg, adminActor)
		return err
	}); err != nil {
		return nil, err
	}
	list, err := r.ListAdminUserDigitalAssetUsage(ctx, fmt.Sprintf("%d", userID), false, 10, 0)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].UserID == userID {
			return &list[i], nil
		}
	}
	return nil, service.ErrDigitalAssetNotFound
}

func (r *TeamWorkspaceRepository) ListAdminTeamDigitalAssetUsage(ctx context.Context, query string, onlyRestricted bool, limit, offset int) ([]service.AdminTeamDigitalAssetUsage, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := `t.deleted_at IS NULL`
	args := []any{service.DefaultTeamStorageQuotaMB, service.DefaultTeamMaxPersistentAssets}
	argIdx := 3
	if q := strings.TrimSpace(query); q != "" {
		where += fmt.Sprintf(` AND (t.name ILIKE $%d OR t.slug ILIKE $%d OR t.id::text = $%d)`, argIdx, argIdx, argIdx+1)
		args = append(args, "%"+q+"%", q)
		argIdx += 2
	}
	if onlyRestricted {
		where += ` AND (COALESCE(t.assets_disabled, FALSE) = TRUE OR COALESCE(t.storage_quota_mb, 1024) = 0 OR COALESCE(t.max_persistent_assets, 15) = 0)`
	}
	args = append(args, limit, offset)
	sqlText := fmt.Sprintf(`
		WITH asset_agg AS (
			SELECT
				da.owner_team_id AS team_id,
				COUNT(*) FILTER (WHERE da.asset_type <> 'voice') AS persistent_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'voice') AS voice_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'character_card') AS character_card_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'character_turnaround') AS turnaround_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'digital_human_plate') AS digital_human_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'audio_asset') AS audio_asset_count,
				COUNT(*) FILTER (WHERE da.asset_type = 'reference_media') AS reference_media_count
			FROM digital_assets da
			WHERE da.owner_space = 'team' AND da.deleted_at IS NULL
			GROUP BY da.owner_team_id
		),
		bytes_agg AS (
			SELECT da.owner_team_id AS team_id, COALESCE(SUM(dai.byte_size), 0) AS persistent_bytes
			FROM digital_asset_items dai
			JOIN digital_assets da ON da.id = dai.asset_id
			WHERE da.owner_space = 'team' AND da.deleted_at IS NULL
			GROUP BY da.owner_team_id
		),
		share_agg AS (
			SELECT das.team_id, COUNT(*) AS shared_in_count
			FROM digital_asset_shares das
			JOIN digital_assets da ON da.id = das.asset_id AND da.deleted_at IS NULL
			WHERE das.revoked_at IS NULL
			GROUP BY das.team_id
		)
		SELECT
			t.id,
			t.name,
			t.status,
			COALESCE(ums.level, 0),
			mt.media_storage_quota_mb,
			COALESCE(aa.persistent_count, 0),
			COALESCE(aa.voice_count, 0),
			COALESCE(aa.character_card_count, 0),
			COALESCE(aa.turnaround_count, 0),
			COALESCE(aa.digital_human_count, 0),
			COALESCE(aa.audio_asset_count, 0),
			COALESCE(aa.reference_media_count, 0),
			COALESCE(sa.shared_in_count, 0),
			COALESCE(ba.persistent_bytes, 0),
			COALESCE(t.storage_quota_mb, $1),
			COALESCE(t.max_persistent_assets, $2),
			COALESCE(t.assets_disabled, FALSE),
			COALESCE(t.assets_disabled_reason, '')
		FROM teams t
		LEFT JOIN user_membership_status ums ON ums.user_id = t.principal_user_id
		LEFT JOIN membership_tiers mt ON mt.level = ums.level
		LEFT JOIN asset_agg aa ON aa.team_id = t.id
		LEFT JOIN bytes_agg ba ON ba.team_id = t.id
		LEFT JOIN share_agg sa ON sa.team_id = t.id
		WHERE %s
		ORDER BY COALESCE(ba.persistent_bytes, 0) DESC, COALESCE(aa.persistent_count, 0) DESC, t.id DESC
		LIMIT $%d OFFSET $%d
	`, where, argIdx, argIdx+1)

	rows, err := r.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.AdminTeamDigitalAssetUsage, 0)
	for rows.Next() {
		var (
			rec         service.AdminTeamDigitalAssetUsage
			tierQuotaMB sql.NullInt64
		)
		if err := rows.Scan(
			&rec.TeamID, &rec.TeamName, &rec.TeamStatus, &rec.MembershipLevel, &tierQuotaMB,
			&rec.PersistentCount, &rec.VoiceCount, &rec.CharacterCardCount, &rec.TurnaroundCount, &rec.DigitalHumanCount,
			&rec.AudioAssetCount, &rec.ReferenceMediaCount, &rec.SharedInCount,
			&rec.PersistentBytes, &rec.BaseStorageQuotaMB, &rec.BaseMaxPersistent,
			&rec.AssetsDisabled, &rec.AssetsDisabledReason,
		); err != nil {
			return nil, err
		}
		membershipMB := service.DefaultMediaStorageQuotaMB(rec.MembershipLevel)
		if tierQuotaMB.Valid && tierQuotaMB.Int64 >= service.MinMediaStorageQuotaMB {
			membershipMB = int(tierQuotaMB.Int64)
		}
		if rec.BaseStorageQuotaMB > 0 {
			rec.EffectiveStorageQuotaMB = rec.BaseStorageQuotaMB
			if membershipMB > rec.EffectiveStorageQuotaMB {
				rec.EffectiveStorageQuotaMB = membershipMB
			}
		}
		if rec.BaseMaxPersistent > 0 {
			rec.EffectiveMaxPersistent = rec.BaseMaxPersistent
			if tierCap := service.DefaultMaxPersistentAssets(rec.MembershipLevel); tierCap > rec.EffectiveMaxPersistent {
				rec.EffectiveMaxPersistent = tierCap
			}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *TeamWorkspaceRepository) UpdateAdminTeamDigitalAssetPolicy(ctx context.Context, adminActor, teamID int64, input service.AdminTeamDigitalAssetPolicyUpdate) (*service.AdminTeamDigitalAssetUsage, error) {
	if teamID <= 0 {
		return nil, service.ErrDigitalAssetInvalid
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, adminActor, true, true)
		if err != nil {
			return err
		}
		if a.role != "site_admin" {
			return service.ErrTeamForbidden
		}
		var disabledArg, reasonArg, maxArg, quotaArg any
		if input.AssetsDisabled != nil {
			disabledArg = *input.AssetsDisabled
		}
		if input.AssetsDisabledReason != nil {
			reasonArg = *input.AssetsDisabledReason
		}
		if input.MaxPersistentAssets != nil {
			maxArg = *input.MaxPersistentAssets
		}
		if input.StorageQuotaMB != nil {
			quotaArg = *input.StorageQuotaMB
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE teams
			SET assets_disabled = COALESCE($2, assets_disabled),
			    assets_disabled_reason = COALESCE($3, assets_disabled_reason),
			    max_persistent_assets = COALESCE($4, max_persistent_assets),
			    storage_quota_mb = COALESCE($5, storage_quota_mb),
			    updated_at = NOW()
			WHERE id = $1
		`, teamID, disabledArg, reasonArg, maxArg, quotaArg); err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, adminActor, "admin.team.digital_asset_policy.update", "team", teamID)
	}); err != nil {
		return nil, err
	}
	list, err := r.ListAdminTeamDigitalAssetUsage(ctx, fmt.Sprintf("%d", teamID), false, 10, 0)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].TeamID == teamID {
			return &list[i], nil
		}
	}
	return nil, service.ErrTeamNotFound
}
