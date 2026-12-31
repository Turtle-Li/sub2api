package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type galleryRepository struct{ db *sql.DB }

func NewGalleryRepository(db *sql.DB) service.GalleryStore { return &galleryRepository{db} }

// Materialize official rows once so likes, moderation and pagination have a
// single source of truth. Never resurrect a case removed by an administrator.
func (r *galleryRepository) Seed(ctx context.Context, items []service.GalleryItem) error {
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO gallery_items
 (public_id,source_type,source_id,title,subtitle,channel,tags,author_name,model,ratio,duration_ms,prompt_public,prompt,media_type,media_url,poster_url,watermark_mode,is_featured,created_at)
 SELECT public_id,'official',public_id,title,subtitle,channel,tags,'TTAPI',model,ratio,duration_ms,true,prompt,'video',media_url,poster_url,'dynamic_dual',true,now() - (row_number() OVER ())*interval '1 second'
 FROM jsonb_to_recordset($1::jsonb) AS s(public_id text,title text,subtitle text,channel text,tags jsonb,model text,ratio text,duration_ms bigint,prompt text,media_url text,poster_url text)
 ON CONFLICT (public_id) DO NOTHING`, string(data))
	return err
}

// Multi-dimensional engagement ranking weights (integer scale):
// view (1) < like (6) < download (10) < remix (16).
// Reflects creator productivity funnel cost so deep reuse/download actions outrank passive clicks.
const (
	galleryWeightView     = 1
	galleryWeightLike     = 6
	galleryWeightDownload = 10
	galleryWeightRemix    = 16
)

func galleryHeatScoreSQL() string {
	return fmt.Sprintf(
		"(g.view_count*%d + g.like_count*%d + g.download_count*%d + g.remix_count*%d)",
		galleryWeightView, galleryWeightLike, galleryWeightDownload, galleryWeightRemix,
	)
}

func galleryOrderSQL(sort string) string {
	tie := "g.created_at DESC,g.id DESC"
	heat := galleryHeatScoreSQL()
	switch sort {
	case "latest":
		return tie
	case "popular":
		return heat + " DESC,g.is_featured DESC,(g.source_type='official') DESC," + tie
	default: // "recommended", "featured", ""
		// Time-decayed recommendation score balances fresh quality uploads with sustained engagement
		// and editorial/official quality signals:
		// (12 + heat + featured*36 + official*18) / (age_days + 2)^1.15
		recommend := "((12.0 + " + heat +
			" + CASE WHEN g.is_featured THEN 36.0 ELSE 0.0 END" +
			" + CASE WHEN g.source_type='official' THEN 18.0 ELSE 0.0 END)" +
			" / POWER(GREATEST(0.0, EXTRACT(EPOCH FROM (now() - g.created_at)) / 86400.0) + 2.0, 1.15))"
		return recommend + " DESC," + tie
	}
}

func (r *galleryRepository) List(ctx context.Context, q service.GalleryQuery) ([]service.GalleryItem, int, error) {
	args := []any{q.Viewer}
	where := []string{"true"}
	filter := func(column string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(column, len(args)))
	}
	if q.Status != "" {
		filter("g.status=$%d", q.Status)
	}
	if q.Owner > 0 {
		filter("g.user_id=$%d", q.Owner)
	}
	if q.PublicID != "" {
		filter("g.public_id=$%d", q.PublicID)
	}
	if q.Channel != "" && q.Channel != "featured" && q.Channel != "all" {
		filter("g.channel=$%d", q.Channel)
	}
	if q.Tag != "" {
		filter("g.tags ? $%d", q.Tag)
	}
	if q.Ratio != "" {
		filter("g.ratio=$%d", q.Ratio)
	}
	if q.Search != "" {
		filter("strpos(lower(concat_ws(' ',g.title,g.subtitle,g.model,g.tags::text,g.author_name)),lower($%d))>0", q.Search)
	}
	order := galleryOrderSQL(q.Sort)
	// Keep the total even when the requested offset is past the last row.
	query := `WITH filtered AS NOT MATERIALIZED (SELECT * FROM gallery_items g WHERE ` + strings.Join(where, " AND ") + `),
 page AS (SELECT g.*,g.publish_last_error AS publish_error,EXISTS(SELECT 1 FROM gallery_likes WHERE item_id=g.id AND user_id=$1) AS liked
 FROM filtered g ORDER BY ` + order + fmt.Sprintf(" LIMIT $%d OFFSET $%d)", len(args)+1, len(args)+2) + `
 SELECT COALESCE(json_agg(page),'[]'::json),(SELECT count(*) FROM filtered) FROM page`
	var data []byte
	var total int
	if err := r.db.QueryRowContext(ctx, query, append(args, q.Limit, q.Offset)...).Scan(&data, &total); err != nil {
		return nil, 0, err
	}
	var items []service.GalleryItem
	err := json.Unmarshal(data, &items)
	return items, total, err
}

func (r *galleryRepository) Status(ctx context.Context, user int64) (service.GalleryStatus, error) {
	var st service.GalleryStatus
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT version FROM gallery_guideline_acceptances WHERE user_id=$1),''),
 EXISTS(SELECT 1 FROM gallery_user_bans WHERE user_id=$1),
 (SELECT count(*) FROM gallery_items WHERE user_id=$1 AND status='published')`, user).Scan(&st.Version, &st.Banned, &st.Published)
	return st, err
}

func (r *galleryRepository) Source(ctx context.Context, user int64, kind, id string) (service.GallerySource, error) {
	return r.loadSource(ctx, user, kind, id, "")
}

func (r *galleryRepository) SourceForProcessing(ctx context.Context, user int64, kind, id, publicID string) (service.GallerySource, error) {
	return r.loadSource(ctx, user, kind, id, publicID)
}

func (r *galleryRepository) loadSource(ctx context.Context, user int64, kind, id, allowPublicID string) (service.GallerySource, error) {
	var out service.GallerySource
	var err error
	switch kind {
	case "video_job":
		out.Kind = "video"
		// Read only the private prompt_summary (or legacy parameters) on the studio job, never audit logs.
		err = r.db.QueryRowContext(ctx, `SELECT model,size,COALESCE(NULLIF(actual_duration_ms,0),seconds*1000),COALESCE(NULLIF(prompt_summary,''),parameters->>'prompt',parameters->>'title',''),media_object_key
 FROM video_studio_jobs WHERE user_id=$1 AND id::text=$2 AND state='completed' AND media_object_key<>'' AND media_deleted_at IS NULL
 AND (media_expires_at IS NULL OR media_expires_at>now())`, user, id).Scan(&out.Model, &out.Ratio, &out.DurationMS, &out.Prompt, &out.Key)
	case "image_job":
		out.Kind = "image"
		batchID, customID, imgIdx, parseErr := parseGalleryImageSource(id)
		if parseErr != nil {
			return out, parseErr
		}
		out.OriginalID = batchID
		out.ImageIndex = imgIdx
		if customID == "" {
			err = r.db.QueryRowContext(ctx, `SELECT j.model,COALESCE(i.prompt_preview,''),i.custom_id,COALESCE(j.api_key_id,0)
 FROM batch_image_jobs j JOIN batch_image_items i ON i.job_id=j.batch_id
 WHERE j.user_id=$1 AND j.batch_id=$2 AND j.status='completed' AND j.user_deleted_at IS NULL AND j.output_deleted_at IS NULL
 AND (j.output_expires_at IS NULL OR j.output_expires_at>now()) AND ((i.status='success' AND i.image_count>0) OR i.status='result_available')
 ORDER BY i.id LIMIT 1`, user, batchID).Scan(&out.Model, &out.Prompt, &out.CustomID, &out.APIKeyID)
		} else {
			err = r.db.QueryRowContext(ctx, `SELECT j.model,COALESCE(i.prompt_preview,''),i.custom_id,COALESCE(j.api_key_id,0)
 FROM batch_image_jobs j JOIN batch_image_items i ON i.job_id=j.batch_id
 WHERE j.user_id=$1 AND j.batch_id=$2 AND i.custom_id=$3 AND j.status='completed' AND j.user_deleted_at IS NULL AND j.output_deleted_at IS NULL
 AND (j.output_expires_at IS NULL OR j.output_expires_at>now()) AND ((i.status='success' AND i.image_count>$4) OR i.status='result_available')
 ORDER BY i.id LIMIT 1`, user, batchID, customID, imgIdx).Scan(&out.Model, &out.Prompt, &out.CustomID, &out.APIKeyID)
		}
	case "canvas_export":
		out.Kind = "video"
		err = r.db.QueryRowContext(ctx, `SELECT aspect_ratio,duration_ms,output_storage_key FROM canvas_export_jobs
 WHERE user_id=$1 AND id::text=$2 AND status='completed' AND output_storage_key<>'' AND (expires_at IS NULL OR expires_at>now())`, user, id).Scan(&out.Ratio, &out.DurationMS, &out.Key)
	case "digital_asset":
		// Personal promoted assets only. A shared grant or an editable spec is
		// insufficient. Compare the actual bytes with the generation in the service.
		err = r.db.QueryRowContext(ctx, `SELECT split_part(i.mime_type,'/',1),i.storage_key,a.spec->>'promoted_item_id',
 COALESCE(v.media_sha256,''),COALESCE(v.model,j.model),COALESCE(v.actual_duration_ms,i.duration_ms,0),
 COALESCE(NULLIF(v.prompt_summary,''),b.prompt_preview,''),COALESCE(b.custom_id,''),COALESCE(j.api_key_id,0)
 FROM digital_assets a JOIN digital_asset_items i ON i.asset_id=a.id
 LEFT JOIN video_studio_jobs v ON a.spec->>'promoted_from'='video_studio' AND v.user_id=a.owner_user_id AND v.id::text=a.spec->>'promoted_item_id' AND v.state='completed'
 LEFT JOIN batch_image_jobs j ON a.spec->>'promoted_from'='batch_image' AND j.user_id=a.owner_user_id AND j.batch_id=a.spec->>'promoted_item_id' AND j.status='completed' AND j.user_deleted_at IS NULL
 LEFT JOIN batch_image_items b ON b.job_id=j.batch_id AND b.custom_id=a.spec->>'promoted_custom_id' AND b.status IN ('success','result_available')
 WHERE a.owner_user_id=$1 AND a.public_id=$2 AND a.owner_space='personal' AND a.status='ready' AND a.deleted_at IS NULL AND i.storage_key<>''
 AND ((i.mime_type LIKE 'video/%' AND v.media_sha256<>'' AND v.media_sha256=i.sha256) OR (i.mime_type LIKE 'image/%' AND b.id IS NOT NULL))
 ORDER BY i.sort_order,i.id LIMIT 1`, user, id).Scan(&out.Kind, &out.Key, &out.OriginalID, &out.OriginalDigest, &out.Model, &out.DurationMS, &out.Prompt, &out.CustomID, &out.APIKeyID)
	default:
		return out, service.ErrGallerySource
	}
	if errors.Is(err, sql.ErrNoRows) {
		return out, service.ErrGallerySource
	}
	if err != nil {
		return out, err
	}
	if allowPublicID != "" {
		var banned bool
		err = r.db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(u.username,''),u.email,''),EXISTS(SELECT 1 FROM gallery_user_bans b WHERE b.user_id=u.id)
 FROM users u WHERE u.id=$1 AND u.deleted_at IS NULL`, user).Scan(&out.Author, &banned)
		if err != nil {
			return out, err
		}
		if banned {
			return out, service.ErrGalleryBanned
		}
		return out, nil
	}
	// Reject repeat requests before opening private media or consuming a render slot.
	var duplicate bool
	err = r.db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(username,''),email,''),
 EXISTS(SELECT 1 FROM gallery_items WHERE user_id=$1 AND source_type=$2 AND source_id=$3 AND status IN ('processing','published','hidden_reported'))
 FROM users WHERE id=$1 AND deleted_at IS NULL`, user, kind, id).Scan(&out.Author, &duplicate)
	if err == nil && duplicate {
		return out, service.ErrGalleryDuplicate
	}
	return out, err
}

func (r *galleryRepository) Insert(ctx context.Context, item *service.GalleryItem, version string, accept bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize against ban/unban, including a ban during queueing or transcode.
	var id int64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", item.UserID).Scan(&id); err != nil {
		return err
	}
	var banned, accepted bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM gallery_user_bans WHERE user_id=$1),EXISTS(SELECT 1 FROM gallery_guideline_acceptances WHERE user_id=$1 AND version=$2)`, id, version).Scan(&banned, &accepted); err != nil {
		return err
	}
	if banned {
		return service.ErrGalleryBanned
	}
	if !accepted {
		if !accept {
			return service.ErrGalleryGuidelines
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO gallery_guideline_acceptances(user_id,version) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET version=excluded.version,accepted_at=now()`, id, version); err != nil {
			return err
		}
	}
	tagsSlice := item.Tags
	if tagsSlice == nil {
		tagsSlice = []string{}
	}
	tags, err := json.Marshal(tagsSlice)
	if err != nil {
		return err
	}
	status := strings.TrimSpace(item.Status)
	if status == "" {
		status = "published"
	}
	var nextAttempt any
	if status == "processing" {
		nextAttempt = time.Now().UTC()
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO gallery_items
 (public_id,user_id,source_type,source_id,status,title,subtitle,channel,tags,author_name,model,ratio,duration_ms,prompt_public,prompt,media_type,media_url,poster_url,watermark_mode,publish_next_attempt_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20) ON CONFLICT DO NOTHING RETURNING created_at`,
		item.PublicID, id, item.SourceType, item.SourceID, status, item.Title, item.Subtitle, item.Channel, string(tags), item.Author, item.Model, item.Ratio, item.DurationMS, item.PromptPublic, item.Prompt, item.MediaType, item.MediaURL, item.PosterURL, item.Watermark, nextAttempt).Scan(&item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrGalleryDuplicate
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *galleryRepository) ClaimNextProcessing(ctx context.Context, lease time.Duration) (*service.GalleryPublishJob, error) {
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	leaseUntil := time.Now().UTC().Add(lease)
	var job service.GalleryPublishJob
	var tagsRaw []byte
	err := r.db.QueryRowContext(ctx, `WITH next_job AS (
 SELECT id FROM gallery_items
 WHERE status='processing'
   AND (publish_next_attempt_at IS NULL OR publish_next_attempt_at <= now())
   AND (publish_lease_until IS NULL OR publish_lease_until <= now())
 ORDER BY COALESCE(publish_next_attempt_at, created_at) ASC, id ASC
 FOR UPDATE SKIP LOCKED
 LIMIT 1
)
UPDATE gallery_items g
SET publish_attempts = g.publish_attempts + 1,
    publish_lease_until = $1,
    updated_at = now()
FROM next_job
WHERE g.id = next_job.id
RETURNING g.public_id, COALESCE(g.user_id,0), g.source_type, g.source_id, g.status, g.title, g.subtitle,
 g.channel, g.tags, g.author_name, g.model, g.ratio, g.duration_ms, g.prompt_public, g.prompt,
 g.media_type, g.media_url, g.poster_url, g.watermark_mode, g.created_at, g.publish_attempts, g.publish_max_attempts`,
		leaseUntil).Scan(
		&job.Item.PublicID, &job.Item.UserID, &job.Item.SourceType, &job.Item.SourceID, &job.Item.Status,
		&job.Item.Title, &job.Item.Subtitle, &job.Item.Channel, &tagsRaw, &job.Item.Author, &job.Item.Model,
		&job.Item.Ratio, &job.Item.DurationMS, &job.Item.PromptPublic, &job.Item.Prompt, &job.Item.MediaType,
		&job.Item.MediaURL, &job.Item.PosterURL, &job.Item.Watermark, &job.Item.CreatedAt,
		&job.Attempts, &job.MaxAttempts,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(tagsRaw) > 0 {
		_ = json.Unmarshal(tagsRaw, &job.Item.Tags)
	}
	if job.Item.Tags == nil {
		job.Item.Tags = []string{}
	}
	return &job, nil
}

func (r *galleryRepository) CompletePublish(ctx context.Context, item *service.GalleryItem) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Lock the author row so a concurrent ban cannot race with publication.
	var uid int64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", item.UserID).Scan(&uid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	var banned bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM gallery_user_bans WHERE user_id=$1)", uid).Scan(&banned); err != nil {
		return false, err
	}
	if banned {
		_, _ = tx.ExecContext(ctx, `UPDATE gallery_items SET status='failed',publish_lease_until=NULL,publish_last_error='当前账号已被限制发布作品',updated_at=now() WHERE public_id=$1 AND status='processing'`, item.PublicID)
		_ = tx.Commit()
		return false, nil
	}
	tagsSlice := item.Tags
	if tagsSlice == nil {
		tagsSlice = []string{}
	}
	tags, err := json.Marshal(tagsSlice)
	if err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE gallery_items
 SET status='published',
     channel=$2,
     tags=$3::jsonb,
     model=$4,
     ratio=$5,
     duration_ms=$6,
     prompt=$7,
     media_type=$8,
     media_url=$9,
     poster_url=$10,
     watermark_mode=$11,
     publish_lease_until=NULL,
     publish_next_attempt_at=NULL,
     publish_last_error='',
     publish_completed_at=now(),
     updated_at=now()
 WHERE public_id=$1 AND status='processing'`,
		item.PublicID, item.Channel, string(tags), item.Model, item.Ratio, item.DurationMS,
		item.Prompt, item.MediaType, item.MediaURL, item.PosterURL, item.Watermark)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return n == 1, nil
}

func (r *galleryRepository) ReschedulePublish(ctx context.Context, publicID string, nextAt time.Time, lastErr string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE gallery_items
 SET publish_next_attempt_at=$2,
     publish_lease_until=NULL,
     publish_last_error=$3,
     updated_at=now()
 WHERE public_id=$1 AND status='processing'`, publicID, nextAt.UTC(), lastErr)
	return err
}

func (r *galleryRepository) MarkPublishFailed(ctx context.Context, publicID string, lastErr string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE gallery_items
 SET status='failed',
     publish_lease_until=NULL,
     publish_next_attempt_at=NULL,
     publish_last_error=$2,
     updated_at=now()
 WHERE public_id=$1 AND status='processing'`, publicID, lastErr)
	return err
}

func (r *galleryRepository) Ban(ctx context.Context, user, admin int64, reason string, ban bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=$1 FOR UPDATE", user).Scan(&user); err != nil {
		return service.ErrGalleryNotFound
	}
	if ban {
		_, err = tx.ExecContext(ctx, `INSERT INTO gallery_user_bans(user_id,banned_by,reason) VALUES($1,$2,$3)
 ON CONFLICT(user_id) DO UPDATE SET reason=excluded.reason,banned_by=excluded.banned_by,created_at=now()`, user, admin, reason)
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM gallery_user_bans WHERE user_id=$1", user)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *galleryRepository) Mutate(ctx context.Context, publicID string, m service.GalleryMutation) (service.GalleryItem, error) {
	var item service.GalleryItem
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return item, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	// Lock before inserting a report or toggling a like. Each succeeding query
	// observes the previous committed count even under simultaneous requests.
	err = tx.QueryRowContext(ctx, `SELECT id,COALESCE(user_id,0),status,source_type,media_type,media_url FROM gallery_items WHERE public_id=$1 FOR UPDATE`, publicID).Scan(&id, &item.UserID, &item.Status, &item.SourceType, &item.MediaType, &item.MediaURL)
	if errors.Is(err, sql.ErrNoRows) {
		return item, service.ErrGalleryNotFound
	}
	if err != nil {
		return item, err
	}
	item.PublicID = publicID
	if m.Action != "moderate" && m.Action != "withdraw" && item.Status != "published" {
		return item, service.ErrGalleryNotFound
	}
	switch m.Action {
	case "view":
		err = tx.QueryRowContext(ctx, `UPDATE gallery_items SET view_count=view_count+1 WHERE id=$1 RETURNING view_count`, id).Scan(&item.Views)
	case "download":
		err = tx.QueryRowContext(ctx, `UPDATE gallery_items SET download_count=download_count+1 WHERE id=$1 RETURNING download_count`, id).Scan(&item.Downloads)
	case "remix":
		err = tx.QueryRowContext(ctx, `UPDATE gallery_items SET remix_count=remix_count+1 WHERE id=$1 RETURNING remix_count`, id).Scan(&item.Remixes)
	case "like":
		var res sql.Result
		res, err = tx.ExecContext(ctx, "DELETE FROM gallery_likes WHERE item_id=$1 AND user_id=$2", id, m.Actor)
		if err != nil {
			return item, err
		}
		n, e := res.RowsAffected()
		if e != nil {
			return item, e
		}
		if n == 0 {
			if _, err = tx.ExecContext(ctx, "INSERT INTO gallery_likes(item_id,user_id) VALUES($1,$2)", id, m.Actor); err != nil {
				return item, err
			}
			item.Liked = true
		}
		err = tx.QueryRowContext(ctx, `UPDATE gallery_items SET like_count=seed_like_count+(SELECT count(*) FROM gallery_likes WHERE item_id=$1) WHERE id=$1 RETURNING like_count`, id).Scan(&item.Likes)
	case "report":
		res, e := tx.ExecContext(ctx, `INSERT INTO gallery_reports(item_id,reporter_user_id,reason,detail) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, m.Actor, m.Reason, m.Detail)
		if e != nil {
			return item, e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return item, e
		}
		if n > 0 {
			err = tx.QueryRowContext(ctx, `UPDATE gallery_items SET report_count=report_count+1,status=CASE WHEN report_count+1 >= $2 THEN 'hidden_reported' ELSE status END,updated_at=now() WHERE id=$1 RETURNING status`, id, m.Threshold).Scan(&item.Status)
		}
	case "withdraw":
		if item.UserID != m.Actor || item.SourceType == "official" || item.Status == "removed" {
			return item, service.ErrGalleryNotFound
		}
		item.Status = "withdrawn"
		_, err = tx.ExecContext(ctx, "UPDATE gallery_items SET status='withdrawn',publish_lease_until=NULL,publish_next_attempt_at=NULL,updated_at=now() WHERE id=$1", id)
	case "moderate":
		if item.Status == "withdrawn" || item.Status == "removed" && item.SourceType != "official" && m.Status == "published" {
			return item, service.ErrGalleryInvalid
		}
		if item.Status == "processing" && m.Status == "published" {
			return item, service.ErrGalleryInvalid
		}
		var tagsParam any
		if m.Tags != nil {
			b, marshalErr := json.Marshal(*m.Tags)
			if marshalErr != nil {
				return item, marshalErr
			}
			tagsParam = string(b)
		}
		var tagsRaw []byte
		err = tx.QueryRowContext(ctx, `UPDATE gallery_items
 SET status=COALESCE(NULLIF($2,''),status),
     is_featured=COALESCE($3,is_featured),
     channel=COALESCE(NULLIF($4,''),channel),
     tags=COALESCE($5::jsonb,tags),
     publish_lease_until=CASE WHEN $2='removed' THEN NULL ELSE publish_lease_until END,
     updated_at=now()
 WHERE id=$1 RETURNING status,is_featured,channel,tags`, id, m.Status, m.Featured, m.Channel, tagsParam).Scan(&item.Status, &item.Featured, &item.Channel, &tagsRaw)
		if err == nil && len(tagsRaw) > 0 {
			_ = json.Unmarshal(tagsRaw, &item.Tags)
		}
	default:
		return item, service.ErrGalleryInvalid
	}
	if err != nil {
		return item, err
	}
	return item, tx.Commit()
}

func parseGalleryImageSource(id string) (batchID, customID string, index int, err error) {
	if !strings.Contains(id, ":") {
		return id, "", 0, nil
	}
	parts := strings.Split(id, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return "", "", 0, service.ErrGallerySource
	}
	batchID = strings.TrimSpace(parts[0])
	customID = strings.TrimSpace(parts[1])
	if batchID == "" || customID == "" {
		return "", "", 0, service.ErrGallerySource
	}
	if len(parts) == 3 {
		idx, convErr := strconv.Atoi(strings.TrimSpace(parts[2]))
		if convErr != nil || idx < 0 || idx >= 64 {
			return "", "", 0, service.ErrGallerySource
		}
		index = idx
	}
	return batchID, customID, index, nil
}
