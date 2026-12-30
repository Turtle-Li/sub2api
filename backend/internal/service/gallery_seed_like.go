package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	errs "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	defaultGallerySeedLikeDailyCap   = 120
	defaultGallerySeedLikePerItemCap = 45
	maxGallerySeedLikeDelta          = 3
	defaultGalleryBotActor           = "gallery-auto-like"
)

var (
	ErrGallerySeedLikeDisabled   = errs.ServiceUnavailable("GALLERY_SEED_LIKE_DISABLED", "画廊自动点赞开关当前已关闭")
	ErrGallerySeedLikeIneligible = errs.Conflict("GALLERY_SEED_LIKE_INELIGIBLE", "该作品当前不可加赞（非公开或已有举报记录）")
	ErrGallerySeedLikeItemCap    = errs.Conflict("GALLERY_SEED_LIKE_ITEM_CAP", "该作品已达机器人加赞上限")
	ErrGallerySeedLikeDailyCap   = errs.TooManyRequests("GALLERY_SEED_LIKE_DAILY_CAP", "今日画廊机器人加赞已达全局上限")
	ErrGallerySeedLikeConflict   = errs.Conflict("GALLERY_SEED_LIKE_IDEMPOTENCY_CONFLICT", "幂等键已用于其他作品")
)

type GallerySeedLikeLimits struct {
	DailyCap   int
	PerItemCap int
}

type GallerySeedLikeCandidateQuery struct {
	Limit      int
	Offset     int
	MaxAgeDays int
}

type GallerySeedLikeCandidate struct {
	PublicID             string    `json:"public_id"`
	UserID               int64     `json:"-"`
	AuthorKey            string    `json:"author_key"`
	AuthorPublishedCount int       `json:"author_published_count"`
	SourceType           string    `json:"source_type"`
	IsOfficial           bool      `json:"is_official"`
	Featured             bool      `json:"is_featured"`
	Title                string    `json:"title"`
	Subtitle             string    `json:"subtitle"`
	Channel              string    `json:"channel"`
	Tags                 []string  `json:"tags"`
	Model                string    `json:"model"`
	Ratio                string    `json:"ratio"`
	DurationMS           int64     `json:"duration_ms"`
	PromptPublic         bool      `json:"prompt_public"`
	Prompt               string    `json:"prompt,omitempty"`
	MediaType            string    `json:"media_type"`
	MediaURL             string    `json:"media_url"`
	PosterURL            string    `json:"poster_url"`
	LikeCount            int64     `json:"like_count"`
	SeedLikeCount        int64     `json:"seed_like_count"`
	RealLikeCount        int64     `json:"real_like_count"`
	RemixCount           int64     `json:"remix_count"`
	CreatedAt            time.Time `json:"created_at"`
}

type GallerySeedLikeCandidatePage struct {
	Items          []GallerySeedLikeCandidate `json:"items"`
	Total          int                        `json:"total"`
	HasMore        bool                       `json:"has_more"`
	TodaySeedLikes int64                      `json:"today_seed_likes"`
	TodayRealLikes int64                      `json:"today_real_likes"`
	DailyCap       int                        `json:"daily_cap"`
	PerItemCap     int                        `json:"per_item_cap"`
	Enabled        bool                       `json:"enabled"`
}

type GallerySeedLikeInput struct {
	IdempotencyKey string `json:"idempotency_key"`
	Delta          int    `json:"delta"`
	QualityTier    string `json:"quality_tier"`
	QualityScore   int    `json:"quality_score"`
	Reason         string `json:"reason"`
	BotActor       string `json:"bot_actor"`
}

type GallerySeedLikeResult struct {
	Applied        bool   `json:"applied"`
	Duplicate      bool   `json:"duplicate"`
	PublicID       string `json:"public_id"`
	LikeCount      int64  `json:"like_count"`
	SeedLikeCount  int64  `json:"seed_like_count"`
	RealLikeCount  int64  `json:"real_like_count"`
	TodaySeedLikes int64  `json:"today_seed_likes"`
}

type GallerySeedLikeResetResult struct {
	Reset         bool   `json:"reset"`
	PublicID      string `json:"public_id"`
	ClearedDelta  int64  `json:"cleared_delta"`
	LikeCount     int64  `json:"like_count"`
	SeedLikeCount int64  `json:"seed_like_count"`
	RealLikeCount int64  `json:"real_like_count"`
}

type GallerySeedLikeEvent struct {
	ID             int64     `json:"id"`
	PublicID       string    `json:"public_id"`
	Title          string    `json:"title"`
	IdempotencyKey string    `json:"idempotency_key"`
	Delta          int       `json:"delta"`
	QualityTier    string    `json:"quality_tier"`
	QualityScore   int       `json:"quality_score"`
	Reason         string    `json:"reason"`
	BotActor       string    `json:"bot_actor"`
	CreatedAt      time.Time `json:"created_at"`
}

type GallerySeedLikeSummary struct {
	Enabled            bool                   `json:"enabled"`
	DailyCap           int                    `json:"daily_cap"`
	PerItemCap         int                    `json:"per_item_cap"`
	TodaySeedLikes     int64                  `json:"today_seed_likes"`
	Last7DaysSeedLikes int64                  `json:"last_7d_seed_likes"`
	TodayRealLikes     int64                  `json:"today_real_likes"`
	Last7DaysRealLikes int64                  `json:"last_7d_real_likes"`
	TotalSeededItems   int64                  `json:"total_seeded_items"`
	TotalSeedLikes     int64                  `json:"total_seed_likes"`
	RecentEvents       []GallerySeedLikeEvent `json:"recent_events"`
}

func (s *GalleryService) seedLikeLimits() GallerySeedLikeLimits {
	daily := s.cfg.SeedLikeDailyCap
	if daily <= 0 {
		daily = defaultGallerySeedLikeDailyCap
	}
	perItem := s.cfg.SeedLikePerItemCap
	if perItem <= 0 {
		perItem = defaultGallerySeedLikePerItemCap
	}
	return GallerySeedLikeLimits{
		DailyCap:   daily,
		PerItemCap: perItem,
	}
}

func GalleryAuthorKey(userID int64, sourceType string) string {
	if sourceType == "official" || userID <= 0 {
		return "official"
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("gallery-author:%d", userID)))
	return "u_" + hex.EncodeToString(sum[:6])
}

func validSeedLikeIdempotencyKey(key string) bool {
	if len(key) < 8 || len(key) > 128 {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == ':' || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func (in *GallerySeedLikeInput) validate() error {
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if !validSeedLikeIdempotencyKey(in.IdempotencyKey) {
		return ErrGalleryInvalid
	}
	if in.Delta < 1 || in.Delta > maxGallerySeedLikeDelta {
		return ErrGalleryInvalid
	}
	in.QualityTier = strings.ToUpper(strings.TrimSpace(in.QualityTier))
	switch in.QualityTier {
	case "", "S", "A", "B", "C", "D":
	default:
		return ErrGalleryInvalid
	}
	if in.QualityScore < 0 || in.QualityScore > 100 {
		return ErrGalleryInvalid
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if utf8.RuneCountInString(in.Reason) > 500 {
		return ErrGalleryInvalid
	}
	in.BotActor = strings.TrimSpace(in.BotActor)
	if in.BotActor == "" {
		in.BotActor = defaultGalleryBotActor
	}
	if utf8.RuneCountInString(in.BotActor) > 64 {
		return ErrGalleryInvalid
	}
	return nil
}

func (s *GalleryService) ListSeedLikeCandidates(ctx context.Context, q GallerySeedLikeCandidateQuery) (GallerySeedLikeCandidatePage, error) {
	var empty GallerySeedLikeCandidatePage
	if q.Offset < 0 || q.Limit < 0 || q.MaxAgeDays < 0 || q.MaxAgeDays > 3650 {
		return empty, ErrGalleryInvalid
	}
	if q.Limit == 0 {
		q.Limit = 60
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	if err := s.ensureSeeds(ctx); err != nil {
		return empty, err
	}
	page, err := s.repo.ListSeedLikeCandidates(ctx, q)
	if err != nil {
		return empty, err
	}
	if page.Items == nil {
		page.Items = []GallerySeedLikeCandidate{}
	}
	for i := range page.Items {
		item := &page.Items[i]
		item.IsOfficial = item.SourceType == "official" || item.UserID <= 0
		item.AuthorKey = GalleryAuthorKey(item.UserID, item.SourceType)
		item.UserID = 0
		if !item.PromptPublic {
			item.Prompt = ""
		}
		if item.Tags == nil {
			item.Tags = []string{}
		}
		if item.RealLikeCount < 0 {
			item.RealLikeCount = 0
		}
	}
	limits := s.seedLikeLimits()
	page.DailyCap = limits.DailyCap
	page.PerItemCap = limits.PerItemCap
	page.Enabled = s.cfg.SeedLikeEnabled
	page.HasMore = q.Offset+len(page.Items) < page.Total
	return page, nil
}

func (s *GalleryService) ApplySeedLike(ctx context.Context, publicID string, in GallerySeedLikeInput) (GallerySeedLikeResult, error) {
	var empty GallerySeedLikeResult
	publicID = strings.TrimSpace(publicID)
	if publicID == "" || len(publicID) > 96 {
		return empty, ErrGalleryInvalid
	}
	if err := in.validate(); err != nil {
		return empty, err
	}
	if err := s.ensureSeeds(ctx); err != nil {
		return empty, err
	}
	if !s.cfg.SeedLikeEnabled {
		return empty, ErrGallerySeedLikeDisabled
	}
	return s.repo.ApplySeedLike(ctx, publicID, in, s.seedLikeLimits())
}

func (s *GalleryService) ResetSeedLike(ctx context.Context, publicID, reason, botActor string) (GallerySeedLikeResetResult, error) {
	var empty GallerySeedLikeResetResult
	publicID = strings.TrimSpace(publicID)
	if publicID == "" || len(publicID) > 96 {
		return empty, ErrGalleryInvalid
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "manual_reset"
	}
	if utf8.RuneCountInString(reason) > 500 {
		return empty, ErrGalleryInvalid
	}
	botActor = strings.TrimSpace(botActor)
	if botActor == "" {
		botActor = defaultGalleryBotActor
	}
	if utf8.RuneCountInString(botActor) > 64 {
		return empty, ErrGalleryInvalid
	}
	if err := s.ensureSeeds(ctx); err != nil {
		return empty, err
	}
	return s.repo.ResetSeedLike(ctx, publicID, reason, botActor)
}

func (s *GalleryService) SeedLikeSummary(ctx context.Context, recentLimit int) (GallerySeedLikeSummary, error) {
	var empty GallerySeedLikeSummary
	if recentLimit < 0 {
		return empty, ErrGalleryInvalid
	}
	if recentLimit == 0 {
		recentLimit = 20
	}
	if recentLimit > 100 {
		recentLimit = 100
	}
	if err := s.ensureSeeds(ctx); err != nil {
		return empty, err
	}
	summary, err := s.repo.SeedLikeSummary(ctx, recentLimit)
	if err != nil {
		return empty, err
	}
	if summary.RecentEvents == nil {
		summary.RecentEvents = []GallerySeedLikeEvent{}
	}
	limits := s.seedLikeLimits()
	summary.Enabled = s.cfg.SeedLikeEnabled
	summary.DailyCap = limits.DailyCap
	summary.PerItemCap = limits.PerItemCap
	return summary, nil
}
