package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type gallerySeedLikeStoreStub struct {
	GalleryStore
	candidatePage GallerySeedLikeCandidatePage
	lastQuery     GallerySeedLikeCandidateQuery
	lastLimits    GallerySeedLikeLimits
	lastInput     GallerySeedLikeInput
	applyResult   GallerySeedLikeResult
	resetResult   GallerySeedLikeResetResult
	summary       GallerySeedLikeSummary
}

func (s *gallerySeedLikeStoreStub) Seed(context.Context, []GalleryItem) error { return nil }

func (s *gallerySeedLikeStoreStub) ListSeedLikeCandidates(_ context.Context, q GallerySeedLikeCandidateQuery) (GallerySeedLikeCandidatePage, error) {
	s.lastQuery = q
	return s.candidatePage, nil
}

func (s *gallerySeedLikeStoreStub) ApplySeedLike(_ context.Context, _ string, in GallerySeedLikeInput, limits GallerySeedLikeLimits) (GallerySeedLikeResult, error) {
	s.lastInput = in
	s.lastLimits = limits
	return s.applyResult, nil
}

func (s *gallerySeedLikeStoreStub) ResetSeedLike(_ context.Context, publicID, _, _ string) (GallerySeedLikeResetResult, error) {
	out := s.resetResult
	out.PublicID = publicID
	return out, nil
}

func (s *gallerySeedLikeStoreStub) SeedLikeSummary(_ context.Context, _ int) (GallerySeedLikeSummary, error) {
	return s.summary, nil
}

func TestGallerySeedLikeCandidatesAnonymizeAuthorAndPrivatePrompt(t *testing.T) {
	store := &gallerySeedLikeStoreStub{
		candidatePage: GallerySeedLikeCandidatePage{
			Items: []GallerySeedLikeCandidate{
				{
					PublicID:     "gal_user_1",
					UserID:       88,
					SourceType:   "image_job",
					PromptPublic: false,
					Prompt:       "private prompt must stay hidden",
				},
				{
					PublicID:     "t1_kling_beasts_20s",
					UserID:       0,
					SourceType:   "official",
					PromptPublic: true,
					Prompt:       "public official prompt",
				},
			},
			Total:          2,
			TodaySeedLikes: 5,
			TodayRealLikes: 9,
		},
	}
	cfg := &config.Config{Gallery: config.GalleryConfig{
		Enabled:            true,
		SeedLikeEnabled:    true,
		SeedLikeDailyCap:   90,
		SeedLikePerItemCap: 35,
	}}
	svc := NewGalleryService(cfg, store, nil, nil, nil, nil)

	page, err := svc.ListSeedLikeCandidates(t.Context(), GallerySeedLikeCandidateQuery{Limit: 500, MaxAgeDays: 14})
	require.NoError(t, err)
	require.Equal(t, 200, store.lastQuery.Limit)
	require.Equal(t, 90, page.DailyCap)
	require.Equal(t, 35, page.PerItemCap)
	require.True(t, page.Enabled)
	require.Len(t, page.Items, 2)

	require.EqualValues(t, 0, page.Items[0].UserID)
	require.Equal(t, GalleryAuthorKey(88, "image_job"), page.Items[0].AuthorKey)
	require.False(t, page.Items[0].IsOfficial)
	require.Empty(t, page.Items[0].Prompt)

	require.Equal(t, "official", page.Items[1].AuthorKey)
	require.True(t, page.Items[1].IsOfficial)
	require.Equal(t, "public official prompt", page.Items[1].Prompt)
}

func TestGallerySeedLikeValidationAndKillSwitch(t *testing.T) {
	store := &gallerySeedLikeStoreStub{
		applyResult: GallerySeedLikeResult{Applied: true, PublicID: "gal_1", LikeCount: 4, SeedLikeCount: 1, RealLikeCount: 3},
	}
	cfg := &config.Config{Gallery: config.GalleryConfig{
		Enabled:         true,
		SeedLikeEnabled: false,
	}}
	svc := NewGalleryService(cfg, store, nil, nil, nil, nil)

	_, err := svc.ApplySeedLike(t.Context(), "gal_1", GallerySeedLikeInput{
		IdempotencyKey: "galbot:v1:gal_1:s1",
		Delta:          1,
		QualityTier:    "a",
		QualityScore:   82,
	})
	require.ErrorIs(t, err, ErrGallerySeedLikeDisabled)

	cfg.Gallery.SeedLikeEnabled = true
	svc = NewGalleryService(cfg, store, nil, nil, nil, nil)

	for _, bad := range []GallerySeedLikeInput{
		{IdempotencyKey: "short", Delta: 1},
		{IdempotencyKey: "bad key with spaces", Delta: 1},
		{IdempotencyKey: "galbot:v1:gal_1:s1", Delta: 0},
		{IdempotencyKey: "galbot:v1:gal_1:s1", Delta: 4},
		{IdempotencyKey: "galbot:v1:gal_1:s1", Delta: 1, QualityTier: "Z"},
		{IdempotencyKey: "galbot:v1:gal_1:s1", Delta: 1, QualityScore: 101},
	} {
		_, err = svc.ApplySeedLike(t.Context(), "gal_1", bad)
		require.ErrorIs(t, err, ErrGalleryInvalid)
	}

	res, err := svc.ApplySeedLike(t.Context(), "gal_1", GallerySeedLikeInput{
		IdempotencyKey: "galbot:v1:gal_1:s1",
		Delta:          1,
		QualityTier:    "a",
		QualityScore:   82,
		Reason:         "clean lighting",
	})
	require.NoError(t, err)
	require.True(t, res.Applied)
	require.Equal(t, "A", store.lastInput.QualityTier)
	require.Equal(t, defaultGalleryBotActor, store.lastInput.BotActor)
	require.Equal(t, defaultGallerySeedLikeDailyCap, store.lastLimits.DailyCap)
	require.Equal(t, defaultGallerySeedLikePerItemCap, store.lastLimits.PerItemCap)
}
