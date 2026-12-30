package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

const gallerySeedLikeShanghaiDayStartSQL = `(date_trunc('day', now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai')`

func (r *galleryRepository) ListSeedLikeCandidates(ctx context.Context, q service.GallerySeedLikeCandidateQuery) (service.GallerySeedLikeCandidatePage, error) {
	var page service.GallerySeedLikeCandidatePage
	args := []any{}
	where := []string{"g.status = 'published'", "g.report_count = 0"}
	if q.MaxAgeDays > 0 {
		args = append(args, q.MaxAgeDays)
		where = append(where, fmt.Sprintf("(g.source_type = 'official' OR g.created_at >= now() - ($%d * interval '1 day'))", len(args)))
	}
	limitIdx := len(args) + 1
	offsetIdx := len(args) + 2

	query := `WITH filtered AS NOT MATERIALIZED (
	SELECT g.id, g.public_id, COALESCE(g.user_id, 0) AS user_id, g.source_type, g.is_featured,
	       g.title, g.subtitle, g.channel, g.tags, g.model, g.ratio, g.duration_ms,
	       g.prompt_public, CASE WHEN g.prompt_public THEN g.prompt ELSE '' END AS prompt,
	       g.media_type, g.media_url, g.poster_url, g.like_count, g.seed_like_count,
	       GREATEST(0, g.like_count - g.seed_like_count) AS real_like_count,
	       g.remix_count, g.created_at,
	       CASE WHEN g.user_id IS NULL THEN 0 ELSE (
	           SELECT count(*) FROM gallery_items g2 WHERE g2.user_id = g.user_id AND g2.status = 'published'
	       ) END AS author_published_count
	FROM gallery_items g
	WHERE ` + strings.Join(where, " AND ") + `
),
page AS (
	SELECT * FROM filtered
	ORDER BY created_at DESC, id DESC
	LIMIT $` + fmt.Sprintf("%d", limitIdx) + ` OFFSET $` + fmt.Sprintf("%d", offsetIdx) + `
)
SELECT
	COALESCE(json_agg(page), '[]'::json),
	(SELECT count(*) FROM filtered),
	(SELECT COALESCE(SUM(delta), 0) FROM gallery_bot_like_events WHERE delta > 0 AND created_at >= ` + gallerySeedLikeShanghaiDayStartSQL + `),
	(SELECT count(*) FROM gallery_likes WHERE created_at >= ` + gallerySeedLikeShanghaiDayStartSQL + `)
FROM page`

	var raw []byte
	if err := r.db.QueryRowContext(ctx, query, append(args, q.Limit, q.Offset)...).Scan(
		&raw,
		&page.Total,
		&page.TodaySeedLikes,
		&page.TodayRealLikes,
	); err != nil {
		return page, err
	}

	// Unmarshal into service.GallerySeedLikeCandidate plus user_id via a wrapper
	// because GallerySeedLikeCandidate keeps UserID tagged json:"-" for external safety.
	var rows []struct {
		service.GallerySeedLikeCandidate
		RawUserID int64 `json:"user_id"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return page, err
	}
	page.Items = make([]service.GallerySeedLikeCandidate, len(rows))
	for i := range rows {
		item := rows[i].GallerySeedLikeCandidate
		item.UserID = rows[i].RawUserID
		page.Items[i] = item
	}
	return page, nil
}

func (r *galleryRepository) ApplySeedLike(ctx context.Context, publicID string, in service.GallerySeedLikeInput, limits service.GallerySeedLikeLimits) (service.GallerySeedLikeResult, error) {
	var out service.GallerySeedLikeResult
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()

	// Fixed lock order: global daily-cap advisory lock first, then item row lock.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext('gallery_bot_like_daily_cap'))"); err != nil {
		return out, err
	}

	var (
		itemID        int64
		status        string
		reportCount   int64
		likeCount     int64
		seedLikeCount int64
	)
	err = tx.QueryRowContext(ctx, `SELECT id, status, report_count, like_count, seed_like_count
FROM gallery_items WHERE public_id = $1 FOR UPDATE`, publicID).Scan(&itemID, &status, &reportCount, &likeCount, &seedLikeCount)
	if errors.Is(err, sql.ErrNoRows) {
		return out, service.ErrGalleryNotFound
	}
	if err != nil {
		return out, err
	}

	var todaySeedLikes int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(delta), 0) FROM gallery_bot_like_events
WHERE delta > 0 AND created_at >= `+gallerySeedLikeShanghaiDayStartSQL).Scan(&todaySeedLikes); err != nil {
		return out, err
	}

	var existingItemID int64
	err = tx.QueryRowContext(ctx, `SELECT item_id FROM gallery_bot_like_events WHERE idempotency_key = $1`, in.IdempotencyKey).Scan(&existingItemID)
	if err == nil {
		if existingItemID != itemID {
			return out, service.ErrGallerySeedLikeConflict
		}
		if err = tx.Commit(); err != nil {
			return out, err
		}
		return service.GallerySeedLikeResult{
			Applied:        false,
			Duplicate:      true,
			PublicID:       publicID,
			LikeCount:      likeCount,
			SeedLikeCount:  seedLikeCount,
			RealLikeCount:  max(int64(0), likeCount-seedLikeCount),
			TodaySeedLikes: todaySeedLikes,
		}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}

	if status != "published" || reportCount > 0 {
		return out, service.ErrGallerySeedLikeIneligible
	}
	if seedLikeCount+int64(in.Delta) > int64(limits.PerItemCap) {
		return out, service.ErrGallerySeedLikeItemCap
	}
	if todaySeedLikes+int64(in.Delta) > int64(limits.DailyCap) {
		return out, service.ErrGallerySeedLikeDailyCap
	}

	if _, err = tx.ExecContext(ctx, `INSERT INTO gallery_bot_like_events
(item_id, idempotency_key, delta, quality_tier, quality_score, reason, bot_actor)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		itemID, in.IdempotencyKey, in.Delta, in.QualityTier, in.QualityScore, in.Reason, in.BotActor); err != nil {
		return out, err
	}

	var newLikeCount, newSeedCount int64
	if err = tx.QueryRowContext(ctx, `UPDATE gallery_items
SET seed_like_count = seed_like_count + $2,
    like_count = (seed_like_count + $2) + (SELECT count(*) FROM gallery_likes WHERE item_id = $1)
WHERE id = $1
RETURNING like_count, seed_like_count`, itemID, in.Delta).Scan(&newLikeCount, &newSeedCount); err != nil {
		return out, err
	}

	if err = tx.Commit(); err != nil {
		return out, err
	}

	return service.GallerySeedLikeResult{
		Applied:        true,
		Duplicate:      false,
		PublicID:       publicID,
		LikeCount:      newLikeCount,
		SeedLikeCount:  newSeedCount,
		RealLikeCount:  max(int64(0), newLikeCount-newSeedCount),
		TodaySeedLikes: todaySeedLikes + int64(in.Delta),
	}, nil
}

func (r *galleryRepository) ResetSeedLike(ctx context.Context, publicID, reason, botActor string) (service.GallerySeedLikeResetResult, error) {
	var out service.GallerySeedLikeResetResult
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		itemID        int64
		likeCount     int64
		seedLikeCount int64
	)
	err = tx.QueryRowContext(ctx, `SELECT id, like_count, seed_like_count
FROM gallery_items WHERE public_id = $1 FOR UPDATE`, publicID).Scan(&itemID, &likeCount, &seedLikeCount)
	if errors.Is(err, sql.ErrNoRows) {
		return out, service.ErrGalleryNotFound
	}
	if err != nil {
		return out, err
	}

	if seedLikeCount == 0 {
		if err = tx.Commit(); err != nil {
			return out, err
		}
		return service.GallerySeedLikeResetResult{
			Reset:         false,
			PublicID:      publicID,
			ClearedDelta:  0,
			LikeCount:     likeCount,
			SeedLikeCount: 0,
			RealLikeCount: likeCount,
		}, nil
	}

	resetKey := "reset:" + uuid.NewString()
	if _, err = tx.ExecContext(ctx, `INSERT INTO gallery_bot_like_events
(item_id, idempotency_key, delta, quality_tier, quality_score, reason, bot_actor)
VALUES ($1, $2, $3, 'RESET', 0, $4, $5)`,
		itemID, resetKey, -seedLikeCount, reason, botActor); err != nil {
		return out, err
	}

	var newLikeCount int64
	if err = tx.QueryRowContext(ctx, `UPDATE gallery_items
SET seed_like_count = 0,
    like_count = (SELECT count(*) FROM gallery_likes WHERE item_id = $1)
WHERE id = $1
RETURNING like_count`, itemID).Scan(&newLikeCount); err != nil {
		return out, err
	}

	if err = tx.Commit(); err != nil {
		return out, err
	}

	return service.GallerySeedLikeResetResult{
		Reset:         true,
		PublicID:      publicID,
		ClearedDelta:  seedLikeCount,
		LikeCount:     newLikeCount,
		SeedLikeCount: 0,
		RealLikeCount: newLikeCount,
	}, nil
}

func (r *galleryRepository) SeedLikeSummary(ctx context.Context, recentLimit int) (service.GallerySeedLikeSummary, error) {
	var summary service.GallerySeedLikeSummary
	var rawEvents []byte
	query := `WITH recent AS (
	SELECT e.id, g.public_id, g.title, e.idempotency_key, e.delta, e.quality_tier,
	       e.quality_score, e.reason, e.bot_actor, e.created_at
	FROM gallery_bot_like_events e
	JOIN gallery_items g ON g.id = e.item_id
	ORDER BY e.created_at DESC, e.id DESC
	LIMIT $1
)
SELECT
	(SELECT COALESCE(SUM(delta), 0) FROM gallery_bot_like_events WHERE delta > 0 AND created_at >= ` + gallerySeedLikeShanghaiDayStartSQL + `),
	(SELECT COALESCE(SUM(delta), 0) FROM gallery_bot_like_events WHERE delta > 0 AND created_at >= now() - interval '7 days'),
	(SELECT count(*) FROM gallery_likes WHERE created_at >= ` + gallerySeedLikeShanghaiDayStartSQL + `),
	(SELECT count(*) FROM gallery_likes WHERE created_at >= now() - interval '7 days'),
	(SELECT count(*) FROM gallery_items WHERE seed_like_count > 0),
	(SELECT COALESCE(SUM(seed_like_count), 0) FROM gallery_items),
	COALESCE((SELECT json_agg(recent) FROM recent), '[]'::json)`

	if err := r.db.QueryRowContext(ctx, query, recentLimit).Scan(
		&summary.TodaySeedLikes,
		&summary.Last7DaysSeedLikes,
		&summary.TodayRealLikes,
		&summary.Last7DaysRealLikes,
		&summary.TotalSeededItems,
		&summary.TotalSeedLikes,
		&rawEvents,
	); err != nil {
		return summary, err
	}
	if err := json.Unmarshal(rawEvents, &summary.RecentEvents); err != nil {
		return summary, err
	}
	return summary, nil
}
