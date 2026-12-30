package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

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
	order := "g.created_at DESC,g.id DESC"
	switch q.Sort {
	case "latest":
	case "popular":
		order = "(g.like_count+g.remix_count) DESC," + order
	default:
		order = "g.is_featured DESC,(g.source_type='official') DESC,(g.like_count+g.remix_count) DESC," + order
	}
	// Keep the total even when the requested offset is past the last row.
	query := `WITH filtered AS NOT MATERIALIZED (SELECT * FROM gallery_items g WHERE ` + strings.Join(where, " AND ") + `),
 page AS (SELECT g.*,EXISTS(SELECT 1 FROM gallery_likes WHERE item_id=g.id AND user_id=$1) AS liked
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
	var out service.GallerySource
	var err error
	switch kind {
	case "video_job":
		out.Kind = "video"
		// The studio receipt has no guaranteed prompt field. Never read audit logs.
		err = r.db.QueryRowContext(ctx, `SELECT model,size,COALESCE(NULLIF(actual_duration_ms,0),seconds*1000),COALESCE(parameters->>'prompt',''),media_object_key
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
 COALESCE(b.prompt_preview,''),COALESCE(b.custom_id,''),COALESCE(j.api_key_id,0)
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
	// Serialize against ban/unban, including a ban during a long transcode.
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
	tags, err := json.Marshal(item.Tags)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO gallery_items
 (public_id,user_id,source_type,source_id,title,subtitle,channel,tags,author_name,model,ratio,duration_ms,prompt_public,prompt,media_type,media_url,poster_url,watermark_mode)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) ON CONFLICT DO NOTHING RETURNING created_at`,
		item.PublicID, id, item.SourceType, item.SourceID, item.Title, item.Subtitle, item.Channel, string(tags), item.Author, item.Model, item.Ratio, item.DurationMS, item.PromptPublic, item.Prompt, item.MediaType, item.MediaURL, item.PosterURL, item.Watermark).Scan(&item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrGalleryDuplicate
	}
	if err != nil {
		return err
	}
	return tx.Commit()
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
		_, err = tx.ExecContext(ctx, "UPDATE gallery_items SET status='withdrawn',updated_at=now() WHERE id=$1", id)
	case "moderate":
		if item.Status == "withdrawn" || item.Status == "removed" && item.SourceType != "official" && m.Status == "published" {
			return item, service.ErrGalleryInvalid
		}
		err = tx.QueryRowContext(ctx, `UPDATE gallery_items SET status=COALESCE(NULLIF($2,''),status),is_featured=COALESCE($3,is_featured),updated_at=now() WHERE id=$1 RETURNING status,is_featured`, id, m.Status, m.Featured).Scan(&item.Status, &item.Featured)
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
