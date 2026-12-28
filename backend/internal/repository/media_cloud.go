package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type mediaCloudRepository struct {
	db *sql.DB
}

func NewMediaCloudRepository(db *sql.DB) service.MediaCloudStore {
	return &mediaCloudRepository{db: db}
}

func (r *mediaCloudRepository) UserMediaCloudPolicy(ctx context.Context, userID int64) (service.MediaCloudPolicy, error) {
	var level int
	var quotaMB sql.NullInt64
	var retentionDays sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
		SELECT m.level, t.media_storage_quota_mb, t.media_retention_days
		FROM user_membership_status m
		JOIN membership_tiers t ON t.level = m.level
		WHERE m.user_id = $1
	`, userID).Scan(&level, &quotaMB, &retentionDays)
	if errors.Is(err, sql.ErrNoRows) {
		return service.MediaCloudPolicy{
			MembershipLevel: 0,
			QuotaMB:         service.DefaultMediaStorageQuotaMB(0),
			QuotaBytes:      int64(service.DefaultMediaStorageQuotaMB(0)) * 1024 * 1024,
			RetentionDays:   service.DefaultMediaRetentionDays(0),
		}, nil
	}
	if err != nil {
		return service.MediaCloudPolicy{}, err
	}
	q := service.DefaultMediaStorageQuotaMB(level)
	if quotaMB.Valid && quotaMB.Int64 >= service.MinMediaStorageQuotaMB {
		q = int(quotaMB.Int64)
	}
	d := service.DefaultMediaRetentionDays(level)
	if retentionDays.Valid && retentionDays.Int64 >= service.MinMediaRetentionDays {
		d = int(retentionDays.Int64)
	}
	return service.MediaCloudPolicy{
		MembershipLevel: level,
		QuotaMB:         q,
		QuotaBytes:      int64(q) * 1024 * 1024,
		RetentionDays:   d,
	}, nil
}

func (r *mediaCloudRepository) UserMediaCloudUsage(ctx context.Context, userID int64, now time.Time) (*service.UserMediaCloudUsage, error) {
	policy, err := r.UserMediaCloudPolicy(ctx, userID)
	if err != nil {
		return nil, err
	}
	usage := &service.UserMediaCloudUsage{
		MembershipLevel: policy.MembershipLevel,
		QuotaMB:         policy.QuotaMB,
		QuotaBytes:      policy.QuotaBytes,
		RetentionDays:   policy.RetentionDays,
	}
	err = r.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM video_studio_jobs v
			 WHERE v.user_id = $1 AND COALESCE(v.api_key_id, 0) = 0
			   AND v.state = 'completed'
			   AND v.media_object_key IS NOT NULL AND v.media_deleted_at IS NULL
			   AND (v.media_expires_at IS NULL OR v.media_expires_at > $2)),
			(SELECT COALESCE(SUM(v.media_size_bytes), 0) FROM video_studio_jobs v
			 WHERE v.user_id = $1 AND COALESCE(v.api_key_id, 0) = 0
			   AND v.state = 'completed'
			   AND v.media_object_key IS NOT NULL AND v.media_deleted_at IS NULL
			   AND (v.media_expires_at IS NULL OR v.media_expires_at > $2)),
			(SELECT COUNT(DISTINCT j.batch_id) FROM batch_image_jobs j
			 WHERE j.user_id = $1 AND COALESCE(j.api_key_id, 0) = 0
			   AND j.status = 'completed' AND j.output_deleted_at IS NULL
			   AND (j.output_expires_at IS NULL OR j.output_expires_at > $2)),
			(SELECT COALESCE(SUM(COALESCE(i.source_byte_length, 0)), 0)
			 FROM batch_image_jobs j
			 JOIN batch_image_items i ON i.job_id = j.batch_id
			 WHERE j.user_id = $1 AND COALESCE(j.api_key_id, 0) = 0
			   AND j.status = 'completed' AND j.output_deleted_at IS NULL
			   AND (j.output_expires_at IS NULL OR j.output_expires_at > $2))
	`, userID, now).Scan(&usage.VideoCount, &usage.VideoBytes, &usage.ImageCount, &usage.ImageBytes)
	if err != nil {
		return nil, err
	}
	var personalDigitalAssetBytes int64
	_ = r.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(dai.byte_size), 0)
		FROM digital_asset_items dai
		JOIN digital_assets da ON da.id = dai.asset_id
		WHERE da.owner_space = 'personal'
		  AND da.owner_user_id = $1
		  AND da.deleted_at IS NULL
	`, userID).Scan(&personalDigitalAssetBytes)
	usage.UsedBytes = usage.VideoBytes + usage.ImageBytes + personalDigitalAssetBytes
	return usage, nil
}

func (r *mediaCloudRepository) SaveVideoStudioArchive(ctx context.Context, meta service.VideoStudioArchiveMetadata) (bool, error) {
	var probeArg any
	var durationArg any
	if meta.MediaProbe != nil && meta.MediaProbe.Measured {
		raw, err := json.Marshal(meta.MediaProbe)
		if err == nil && len(raw) > 0 && string(raw) != "null" {
			probeArg = string(raw)
		}
		if ms := meta.MediaProbe.EffectiveDurationMS(); ms > 0 && ms <= 1<<53-1 {
			durationArg = ms
		}
	}
	sha := service.NormalizeSHA256Hex(meta.MediaSHA256)
	res, err := r.db.ExecContext(ctx, `
		UPDATE video_studio_jobs
		SET media_object_key = $3,
		    media_content_type = $4,
		    media_size_bytes = $5,
		    poster_object_key = NULLIF($6, ''),
		    media_archived_at = $7,
		    media_expires_at = $8,
		    media_sha256 = NULLIF($9, ''),
		    media_probe = $10::jsonb,
		    actual_duration_ms = $11
		WHERE user_id = $1 AND id = $2
		  AND ($12='' OR receipt=$12) AND media_object_key IS NULL
		  AND media_deleted_at IS NULL
		  AND state NOT IN ('failed', 'expired')
	`, meta.UserID, meta.JobID, meta.MediaObjectKey, meta.MediaContentType, meta.MediaSizeBytes, meta.PosterObjectKey, meta.ArchivedAt, meta.ExpiresAt, sha, probeArg, durationArg, meta.DigitalHumanReceipt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 1 {
		return n == 1, err
	}
	// The first commit can succeed even if its response is lost. A retry of the
	// same key must not change the original retention clock or discard the object.
	return r.VideoStudioArchiveMatches(ctx, meta)
}

func (r *mediaCloudRepository) VideoStudioArchiveMatches(ctx context.Context, meta service.VideoStudioArchiveMetadata) (bool, error) {
	var saved bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM video_studio_jobs
 WHERE user_id=$1 AND id=$2 AND media_object_key=$3 AND $3<>''
   AND ($4='' OR receipt=$4) AND media_deleted_at IS NULL AND state NOT IN ('failed','expired'))`,
		meta.UserID, meta.JobID, meta.MediaObjectKey, meta.DigitalHumanReceipt).Scan(&saved)
	return saved, err
}

func (r *mediaCloudRepository) VideoArchiveKeyProtected(ctx context.Context, meta service.VideoStudioArchiveMetadata) (bool, error) {
	var protected bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM cc_video_jobs WHERE user_id=$1 AND (studio_request_id=$2 OR id=$2)
  AND (archive_attempt_key=$3 OR delivery_object_key=$3)
 UNION ALL
 SELECT 1 FROM digital_human_video_jobs WHERE user_id=$1 AND (studio_request_id=$2 OR id=$2)
  AND (archive_attempt_key=$3 OR media_object_key=$3)
 UNION ALL
 SELECT 1 FROM video_studio_jobs WHERE user_id=$1 AND id=$2
  AND (media_object_key=$3 OR (poster_object_key=$4 AND $4<>'')))`,
		meta.UserID, meta.JobID, meta.MediaObjectKey, meta.PosterObjectKey).Scan(&protected)
	return protected, err
}

func (r *mediaCloudRepository) ListExpiredVideoArchives(ctx context.Context, now time.Time, limit int) ([]service.MediaCloudAsset, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT user_id, CAST(id AS TEXT), media_size_bytes, created_at,
		       COALESCE(media_object_key, ''), COALESCE(poster_object_key, '')
		FROM video_studio_jobs v
		WHERE media_object_key IS NOT NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM cc_video_jobs cc
		      WHERE cc.user_id = v.user_id AND cc.studio_request_id = v.id
		        AND cc.state IN ('pending','review')
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM digital_human_video_jobs dh
		      WHERE dh.user_id = v.user_id
		        -- Direct API jobs own their archive under the job ID.
		        AND COALESCE(dh.studio_request_id, dh.id) = v.id
		        AND dh.state IN ('submitting','pending','review')
		  )
		  AND media_deleted_at IS NULL
		  AND media_expires_at IS NOT NULL
		  AND media_expires_at <= $1
		ORDER BY media_expires_at ASC
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.MediaCloudAsset, 0)
	for rows.Next() {
		a := service.MediaCloudAsset{Kind: "video"}
		if err := rows.Scan(&a.UserID, &a.ID, &a.SizeBytes, &a.CreatedAt, &a.MediaObjectKey, &a.PosterObjectKey); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *mediaCloudRepository) MarkVideoArchiveDeleted(ctx context.Context, userID int64, jobID, reason string, deletedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE video_studio_jobs
		SET media_deleted_at = $4,
		    media_delete_reason = $3,
		    state = CASE WHEN state = 'failed' THEN state ELSE 'expired' END
		WHERE user_id = $1 AND id = $2 AND media_deleted_at IS NULL
	`, userID, jobID, reason, deletedAt)
	return err
}

func (r *mediaCloudRepository) ListOverQuotaUserIDs(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
		WITH video_usage AS (
			SELECT user_id, COALESCE(SUM(media_size_bytes), 0) AS bytes
			FROM video_studio_jobs
			WHERE COALESCE(api_key_id, 0) = 0
			  AND state = 'completed'
			  AND media_object_key IS NOT NULL
			  AND media_deleted_at IS NULL
			  AND (media_expires_at IS NULL OR media_expires_at > $1)
			GROUP BY user_id
		),
		image_usage AS (
			SELECT j.user_id, COALESCE(SUM(COALESCE(i.source_byte_length, 0)), 0) AS bytes
			FROM batch_image_jobs j
			JOIN batch_image_items i ON i.job_id = j.batch_id
			WHERE COALESCE(j.api_key_id, 0) = 0
			  AND j.status = 'completed'
			  AND j.output_deleted_at IS NULL
			  AND (j.output_expires_at IS NULL OR j.output_expires_at > $1)
			GROUP BY j.user_id
		),
		combined AS (
			SELECT COALESCE(v.user_id, i.user_id) AS user_id,
			       COALESCE(v.bytes, 0) + COALESCE(i.bytes, 0) AS used_bytes
			FROM video_usage v
			FULL OUTER JOIN image_usage i ON i.user_id = v.user_id
		)
		SELECT c.user_id
		FROM combined c
		LEFT JOIN user_membership_status m ON m.user_id = c.user_id
		LEFT JOIN membership_tiers t ON t.level = COALESCE(m.level, 0)
		WHERE c.used_bytes > COALESCE(t.media_storage_quota_mb, CASE COALESCE(m.level, 0)
				WHEN 1 THEN 1024
				WHEN 2 THEN 2048
				WHEN 3 THEN 5120
				WHEN 4 THEN 10240
				WHEN 5 THEN 20480
				WHEN 6 THEN 51200
				ELSE 512
			END)::bigint * 1024 * 1024
		ORDER BY (c.used_bytes - COALESCE(t.media_storage_quota_mb, CASE COALESCE(m.level, 0)
				WHEN 1 THEN 1024
				WHEN 2 THEN 2048
				WHEN 3 THEN 5120
				WHEN 4 THEN 10240
				WHEN 5 THEN 20480
				WHEN 6 THEN 51200
				ELSE 512
			END)::bigint * 1024 * 1024) DESC
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *mediaCloudRepository) ListUserEvictableMediaAssets(ctx context.Context, userID int64, now time.Time, imageGrace time.Duration, limit int) ([]service.MediaCloudAsset, error) {
	if limit <= 0 {
		limit = 100
	}
	imageCutoff := now.Add(-imageGrace)
	rows, err := r.db.QueryContext(ctx, `
		SELECT kind, id, user_id, size_bytes, created_at, media_object_key, poster_object_key
		FROM (
			SELECT 'video'::text AS kind,
			       v.id::text AS id,
			       v.user_id,
			       v.media_size_bytes AS size_bytes,
			       v.created_at,
			       COALESCE(v.media_object_key, '') AS media_object_key,
			       COALESCE(v.poster_object_key, '') AS poster_object_key
			FROM video_studio_jobs v
			WHERE v.user_id = $1
			  AND COALESCE(v.api_key_id, 0) = 0
			  AND v.state = 'completed'
			  AND v.media_object_key IS NOT NULL
			  AND v.media_deleted_at IS NULL
			  AND v.media_size_bytes > 0
			  AND (v.media_expires_at IS NULL OR v.media_expires_at > $2)

			UNION ALL

			SELECT 'image'::text AS kind,
			       j.batch_id AS id,
			       j.user_id,
			       COALESCE(SUM(COALESCE(i.source_byte_length, 0)), 0) AS size_bytes,
			       j.created_at,
			       ''::text AS media_object_key,
			       ''::text AS poster_object_key
			FROM batch_image_jobs j
			LEFT JOIN batch_image_items i ON i.job_id = j.batch_id
			WHERE j.user_id = $1
			  AND COALESCE(j.api_key_id, 0) = 0
			  AND j.status = 'completed'
			  AND j.output_deleted_at IS NULL
			  AND (j.output_expires_at IS NULL OR j.output_expires_at > $2)
			  AND (j.finished_at IS NULL OR j.finished_at <= $3)
			GROUP BY j.batch_id, j.user_id, j.created_at
			HAVING COALESCE(SUM(COALESCE(i.source_byte_length, 0)), 0) > 0
		) assets
		ORDER BY created_at ASC, id ASC
		LIMIT $4
	`, userID, now, imageCutoff, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.MediaCloudAsset, 0)
	for rows.Next() {
		var a service.MediaCloudAsset
		if err := rows.Scan(&a.Kind, &a.ID, &a.UserID, &a.SizeBytes, &a.CreatedAt, &a.MediaObjectKey, &a.PosterObjectKey); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *mediaCloudRepository) ExistingDigitalHumanArchive(ctx context.Context, j service.VideoStudioJob) (*service.VideoStudioArchiveMetadata, error) {
	var m service.VideoStudioArchiveMetadata
	err := r.db.QueryRowContext(ctx, `SELECT user_id,id::text,receipt,media_object_key,media_size_bytes,media_content_type,media_sha256,media_archived_at,media_expires_at FROM video_studio_jobs
 WHERE user_id=$1 AND id=$2 AND receipt=$3 AND model=$4 AND group_id=$5 AND api_key_id=$6 AND media_object_key IS NOT NULL AND media_deleted_at IS NULL AND media_expires_at>NOW() AND state NOT IN ('failed','expired')`, j.UserID, j.ID, j.Receipt, j.Model, j.GroupID, j.KeyID).Scan(&m.UserID, &m.JobID, &m.DigitalHumanReceipt, &m.MediaObjectKey, &m.MediaSizeBytes, &m.MediaContentType, &m.MediaSHA256, &m.ArchivedAt, &m.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}
