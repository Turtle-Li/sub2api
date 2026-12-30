package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type gallerySeedLikeRouteStore struct {
	service.GalleryStore
}

func (gallerySeedLikeRouteStore) Seed(context.Context, []service.GalleryItem) error { return nil }

func (gallerySeedLikeRouteStore) ListSeedLikeCandidates(context.Context, service.GallerySeedLikeCandidateQuery) (service.GallerySeedLikeCandidatePage, error) {
	return service.GallerySeedLikeCandidatePage{
		Items: []service.GallerySeedLikeCandidate{
			{
				PublicID:      "gal_demo",
				UserID:        99,
				SourceType:    "image_job",
				Title:         "赛博雨夜街头",
				Channel:       "image",
				MediaType:     "image",
				PosterURL:     "https://example.test/poster.webp",
				PromptPublic:  false,
				Prompt:        "do-not-expose",
				LikeCount:     3,
				SeedLikeCount: 1,
				RealLikeCount: 2,
			},
		},
		Total:          1,
		TodaySeedLikes: 1,
		TodayRealLikes: 2,
	}, nil
}

func (gallerySeedLikeRouteStore) ApplySeedLike(_ context.Context, publicID string, in service.GallerySeedLikeInput, _ service.GallerySeedLikeLimits) (service.GallerySeedLikeResult, error) {
	return service.GallerySeedLikeResult{
		Applied:        true,
		PublicID:       publicID,
		LikeCount:      4,
		SeedLikeCount:  2,
		RealLikeCount:  2,
		TodaySeedLikes: 2,
	}, nil
}

func (gallerySeedLikeRouteStore) ResetSeedLike(_ context.Context, publicID, _, _ string) (service.GallerySeedLikeResetResult, error) {
	return service.GallerySeedLikeResetResult{
		Reset:         true,
		PublicID:      publicID,
		ClearedDelta:  2,
		LikeCount:     2,
		SeedLikeCount: 0,
		RealLikeCount: 2,
	}, nil
}

func (gallerySeedLikeRouteStore) SeedLikeSummary(context.Context, int) (service.GallerySeedLikeSummary, error) {
	return service.GallerySeedLikeSummary{
		TodaySeedLikes:   2,
		TodayRealLikes:   5,
		TotalSeededItems: 1,
		TotalSeedLikes:   2,
	}, nil
}

func TestGallerySeedLikeAdminRoutes(t *testing.T) {
	cfg := &config.Config{Gallery: config.GalleryConfig{
		Enabled:            true,
		SeedLikeEnabled:    true,
		SeedLikeDailyCap:   100,
		SeedLikePerItemCap: 40,
	}}
	h := handler.NewGalleryHandler(service.NewGalleryService(cfg, gallerySeedLikeRouteStore{}, nil, nil, nil, nil))
	engine := gin.New()
	g := engine.Group("/api/v1/admin/gallery")
	g.GET("/auto-like/candidates", h.SeedLikeCandidates)
	g.GET("/auto-like/summary", h.SeedLikeSummary)
	g.POST("/items/:public_id/seed-like", h.ApplySeedLike)
	g.DELETE("/items/:public_id/seed-like", h.ResetSeedLike)

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/gallery/auto-like/candidates?limit=20", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"public_id":"gal_demo"`)
	require.Contains(t, rec.Body.String(), `"author_key":"u_`)
	require.NotContains(t, rec.Body.String(), "do-not-expose")
	require.NotContains(t, rec.Body.String(), `"user_id"`)

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/gallery/items/gal_demo/seed-like", strings.NewReader(`{"idempotency_key":"galbot:v1:gal_demo:s2","delta":1,"quality_tier":"A","quality_score":87,"reason":"crisp lighting"}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"applied":true`)
	require.Contains(t, rec.Body.String(), `"seed_like_count":2`)

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/gallery/items/gal_demo/seed-like?reason=test_reset", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"reset":true`)
	require.Contains(t, rec.Body.String(), `"real_like_count":2`)

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/gallery/auto-like/summary", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"daily_cap":100`)
}
