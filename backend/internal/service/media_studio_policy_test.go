//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type mediaStudioPolicyMemory struct {
	SettingRepository
	reads         int
	raw           string
	forceConflict bool
	readErr       error
}

func (r *mediaStudioPolicyMemory) GetValue(_ context.Context, key string) (string, error) {
	r.reads++
	if r.readErr != nil {
		return "", r.readErr
	}
	if key != mediaStudioPolicySetting || r.raw == "" {
		return "", ErrSettingNotFound
	}
	return r.raw, nil
}

func (r *mediaStudioPolicyMemory) CompareAndSet(_ context.Context, key, expected, value string) (bool, error) {
	if r.forceConflict || key != mediaStudioPolicySetting || expected != r.raw {
		return false, nil
	}
	r.raw = value
	return true, nil
}

func TestMediaStudioPolicyDefaultsAndConcurrentSaves(t *testing.T) {
	repo := &mediaStudioPolicyMemory{}
	settings := NewSettingService(repo, nil)
	ctx := t.Context()
	initial, err := settings.MediaStudioPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, 0.30, initial.Models.Model(MediaStudioVideo, GoodPutWanVideoModel).OfficialPrices["480p"].Amount)
	require.Equal(t, 0.50, initial.Models.Model(MediaStudioVideo, GoodPutH3Model).OfficialPrices["768p"].Amount)
	require.Equal(t, 0.20, initial.Models.Model(MediaStudioImage, "wan2.7-image").OfficialPrices["2K"].Amount)
	require.Equal(t, 0.50, initial.Models.Model(MediaStudioImage, "wan2.7-image-pro").OfficialPrices["2K"].Amount)
	require.Empty(t, initial.Models.Model(MediaStudioImage, "doubao-seedream-5-0-lite-260128").OfficialPrices, "the exact version is scheduled to be removed from Ark")
	require.Empty(t, initial.Models.Model(MediaStudioImage, "doubao-seedream-5-0-pro-260628").OfficialPrices)
	change := MediaStudioPolicyChange{ExpectedRevision: initial.Revision, Kind: MediaStudioImage, Model: "gpt-image-2", Policy: MediaStudioModelPolicy{
		Disabled: true, OfficialPrices: map[string]MediaStudioOfficialPrice{},
	}}
	current, err := settings.UpdateMediaStudioPolicy(ctx, change)
	require.NoError(t, err)
	require.True(t, current.Models.Model(MediaStudioImage, " GPT-IMAGE-2 ").Disabled)
	require.NotEqual(t, initial.Revision, current.Revision)
	require.NotContains(t, repo.raw, GoodPutWanVideoModel, "default references are not persisted by unrelated edits")

	_, err = settings.UpdateMediaStudioPolicy(ctx, change)
	require.ErrorIs(t, err, ErrMediaStudioPolicyChanged)
	repo.forceConflict = true
	change.ExpectedRevision = current.Revision
	_, err = settings.UpdateMediaStudioPolicy(ctx, change)
	require.ErrorIs(t, err, ErrMediaStudioPolicyChanged)
	repo.forceConflict = false
	change.Kind, change.Model = MediaStudioVideo, GoodPutWanVideoModel
	change.Policy.Disabled = false
	current, err = settings.UpdateMediaStudioPolicy(ctx, change)
	require.NoError(t, err)
	require.Empty(t, current.Models.Model(MediaStudioVideo, GoodPutWanVideoModel).OfficialPrices)
	require.True(t, current.Models.Model(MediaStudioImage, "gpt-image-2").Disabled)
}

func TestMediaStudioPolicyRejectsUnknownModelsAndInvalidReferences(t *testing.T) {
	settings := NewSettingService(&mediaStudioPolicyMemory{}, nil)
	initial, err := settings.MediaStudioPolicy(t.Context())
	require.NoError(t, err)
	baseline := initial.Models.Model(MediaStudioVideo, GoodPutWanVideoModel).OfficialPrices["480p"]
	for _, tc := range []struct {
		name, model, tier string
		mutate            func(*MediaStudioOfficialPrice)
	}{
		{"unsupported model", GoodPutH3FastModel, "720p", nil},
		{"H3 billing alias is not the official output tier", GoodPutH3Model, "720p", nil},
		{"unsupported tier", GoodPutWanVideoModel, "2160p", nil},
		{"wrong billing unit", GoodPutWanVideoModel, "480p", func(ref *MediaStudioOfficialPrice) { ref.Unit = MediaStudioPerImage }},
		{"unsafe URL", GoodPutWanVideoModel, "480p", func(ref *MediaStudioOfficialPrice) { ref.SourceURL = "javascript:alert(1)" }},
		{"missing provenance", GoodPutWanVideoModel, "480p", func(ref *MediaStudioOfficialPrice) { ref.VerifiedOn = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := baseline
			if tc.mutate != nil {
				tc.mutate(&ref)
			}
			_, err := settings.UpdateMediaStudioPolicy(t.Context(), MediaStudioPolicyChange{
				ExpectedRevision: initial.Revision, Kind: MediaStudioVideo, Model: tc.model,
				Policy: MediaStudioModelPolicy{OfficialPrices: map[string]MediaStudioOfficialPrice{tc.tier: ref}},
			})
			require.ErrorIs(t, err, ErrMediaStudioPolicyInvalid)
		})
	}
}

func TestMediaStudioCatalogueDisplayOnlyAndExactTiers(t *testing.T) {
	settings := NewSettingService(&mediaStudioPolicyMemory{}, nil)
	snapshot, err := settings.MediaStudioPolicy(t.Context())
	require.NoError(t, err)
	p := snapshot.Models
	p.Video[GoodPutH3Model] = MediaStudioModelPolicy{Disabled: true}
	wan := VideoStudioModel{ID: GoodPutWanVideoModel, Sizes: []string{"832x480", "1280x720", "1920x1080"}, DefaultSeconds: 5,
		QuoteID: "existing-quote", Quotes: map[int]float64{5: 2.40, 7: 3.36},
		SizeQuotes: map[string]map[int]float64{"832x480": {5: 1.20}, "1280x720": {5: 2.40, 7: 3.36}}}
	videos := p.VideoCatalogue([]VideoStudioModel{{ID: GoodPutH3Model}, wan})
	require.Len(t, videos, 1)
	require.Equal(t, wan.QuoteID, videos[0].QuoteID)
	require.Equal(t, wan.SizeQuotes, videos[0].SizeQuotes)
	require.Equal(t, 0.30, videos[0].OfficialPrices["832x480"].Amount)
	require.Equal(t, 0.60, videos[0].OfficialPrices["1280x720"].Amount)
	require.NotContains(t, videos[0].OfficialPrices, "1920x1080", "no comparison without an actual matching quote")
	_, quoted := videos[0].QuoteFor("832x480", 7)
	require.False(t, quoted, "do not fall back to the 720p quote when only the chosen duration is missing")

	ref := videos[0].OfficialPrices["832x480"].MediaStudioOfficialPrice
	ref.Unit = MediaStudioPerImage
	usd := ref
	usd.Currency = PricingCurrencyUSD
	p.Image["gpt-image-2"] = MediaStudioModelPolicy{OfficialPrices: map[string]MediaStudioOfficialPrice{"1K": ref, "2K": usd, "4K": ref}}
	prices := map[string]BatchImageModelPriceRange{"1K": {Min: 0.20, Max: 0.24}, "2K": {Min: 0.33, Max: 0.35}}
	images := p.ImageCatalogue([]BatchImagePublicModel{{ID: "gpt-image-2", Prices: prices}})
	require.Equal(t, prices, images[0].Prices)
	require.Equal(t, map[string]MediaStudioOfficialPrice{"1K": ref}, images[0].OfficialPrices)
}

func TestMediaStudioH3OfficialReferenceIsOnlyComparableWithoutExtraInputs(t *testing.T) {
	settings := NewSettingService(&mediaStudioPolicyMemory{}, nil)
	snapshot, err := settings.MediaStudioPolicy(t.Context())
	require.NoError(t, err)
	h3 := studioModel(GoodPutH3Model)
	h3.Sizes = append(h3.Sizes, "2688x1536")
	h3.QuoteID = "unchanged"
	h3.Quotes = map[int]float64{5: 1}
	models := snapshot.Models.VideoCatalogue([]VideoStudioModel{h3})
	require.Len(t, models, 1)
	require.Equal(t, h3.QuoteID, models[0].QuoteID)
	require.Equal(t, h3.Quotes, models[0].Quotes)
	require.NotContains(t, models[0].OfficialPrices, "2688x1536")
	ref, ok := models[0].OfficialPrices["1344x768"]
	require.True(t, ok)
	require.Equal(t, 0.50, ref.Amount)
	encoded, err := json.Marshal(ref)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"comparison_material_modes":["text","first_frame","first_last_frame"]`)
}

func TestMediaStudioVideoAdminReportsLocalBindings(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{GoodPutVideoPublicGroupID: 46, VideoStudioH3GroupID: 46, GoodPutVideoWanGroupID: 58}}
	view := MediaStudioVideoAdminConfig(cfg)
	require.False(t, view.Enabled)
	require.Len(t, view.Models, 21)
	byID := map[string]MediaStudioAdminVideoModel{}
	for _, m := range view.Models {
		byID[m.ID] = m
	}
	require.Equal(t, CCVideoModel, byID[CCVideoModel].ID)
	require.False(t, byID[CCVideoModel].DispatchEnabled)
	require.Equal(t, []string{"480p", "720p", "1080p", "4k"}, byID[CCVideoModel].PriceTiers)
	require.Equal(t, []string{"480p", "720p", "1080p", "4k"}, byID[CCVideoModel].OfficialPriceTiers)
	require.Equal(t, []string{"480p"}, byID[DigitalHumanModelLatentSyncLite].PriceTiers)
	require.Equal(t, []string{"480p", "720p", "1080p"}, byID[DigitalHumanModelNova].PriceTiers)
	require.Equal(t, []string{"1080p"}, byID[DigitalHumanModelAria].PriceTiers)
	require.False(t, byID[DigitalHumanModelNova].DispatchEnabled)
	require.False(t, byID[DigitalHumanModelAria].DispatchEnabled)
	require.Equal(t, []string{"480p", "720p", "1080p"}, byID[DigitalHumanModelInfiniteTalkFast].PriceTiers)
	require.Equal(t, []string{"480p", "720p", "1080p"}, byID[DigitalHumanModelInfiniteTalkPro].PriceTiers)
	require.Equal(t, []string{"480p", "720p"}, byID[CCVideoPortraitModel].PriceTiers)
	require.Equal(t, []string{"480p", "720p"}, byID[CCVideoPortraitModel].OfficialPriceTiers)
	require.Equal(t, []string{"480p", "720p"}, byID[CCVideoFlashModel].PriceTiers)
	require.Equal(t, []string{"720p:base", "720p:step"}, byID[CCVideo20Model].PriceTiers)
	require.Equal(t, []string{"720p"}, byID[CCVideo20Model].OfficialPriceTiers)
	require.Equal(t, []string{"720p:base", "720p:step"}, byID[CCVideo20FastModel].PriceTiers)
	require.Equal(t, []string{"720p"}, byID[CCVideo20FastModel].OfficialPriceTiers)
	require.Equal(t, []string{"480p:base", "480p:step", "720p:base", "720p:step"}, byID[CCVideo20MiniModel].PriceTiers)
	require.Equal(t, []string{"480p", "720p"}, byID[CCVideo20MiniModel].OfficialPriceTiers)
	require.Equal(t, []string{"480p", "1080p"}, byID[CCVideoKling45Model].PriceTiers)
	require.Equal(t, []string{"480p", "1080p"}, byID[CCVideoKling45Model].OfficialPriceTiers)
	require.Equal(t, []string{"480p:base", "480p:step", "1080p:base", "1080p:step"}, byID[CCVideoKling45RefModel].PriceTiers)
	require.Equal(t, []string{"480p", "1080p"}, byID[CCVideoKling45RefModel].OfficialPriceTiers)
	require.Equal(t, []string{"default"}, byID[MuseVideoModel].OfficialPriceTiers)
	require.Equal(t, GoodPutH3Model, byID[GoodPutH3Model].ID)
	require.Equal(t, []string{"720p"}, byID[GoodPutH3Model].PriceTiers, "keep the internal legacy tariff key")
	require.Equal(t, []string{"768p"}, byID[GoodPutH3Model].OfficialPriceTiers)
	require.True(t, byID[GoodPutH3Model].DispatchEnabled, "model configuration is reported separately from workspace enablement")
	require.Equal(t, GoodPutWanVideoModel, byID[GoodPutWanVideoModel].ID)
	require.EqualValues(t, 58, byID[GoodPutWanVideoModel].GroupID)
	require.False(t, byID[GoodPutWanVideoModel].DispatchEnabled)
	require.Equal(t, []string{"480p", "720p", "1080p"}, byID[GoodPutWanVideoModel].PriceTiers)
	require.Equal(t, GoodPutWanVideoPrimeModel, byID[GoodPutWanVideoPrimeModel].ID)
	require.Equal(t, []string{"480p", "720p", "1080p"}, byID[GoodPutWanVideoPrimeModel].PriceTiers)
	require.Equal(t, GoodPutWan27T2VModel, byID[GoodPutWan27T2VModel].ID)
	require.Equal(t, []string{"720p", "1080p"}, byID[GoodPutWan27T2VModel].PriceTiers)
	require.Equal(t, GoodPutWan27I2VModel, byID[GoodPutWan27I2VModel].ID)
	require.Equal(t, GoodPutWan27R2VModel, byID[GoodPutWan27R2VModel].ID)
}

type groupCASStub struct {
	AdminGroupRepository
	group      *Group
	comparison time.Time
}

func (r *groupCASStub) GetByID(context.Context, int64) (*Group, error) { return r.group, nil }
func (r *groupCASStub) UpdateIfCurrent(_ context.Context, _ *Group, expected time.Time) error {
	r.comparison = expected
	return ErrGroupChanged
}

func TestGroupMediaPriceCASRejectsAStaleRevisionAndDefersRaceToRepository(t *testing.T) {
	actualTime := time.Date(2026, 11, 22, 1, 0, 0, 0, time.UTC)
	group := &Group{ID: 46, UpdatedAt: actualTime}
	repo := &groupCASStub{group: group}
	svc := &adminServiceImpl{groupRepo: repo}
	stale := actualTime.Add(-time.Second)
	_, err := svc.UpdateGroup(t.Context(), 46, &UpdateGroupInput{ExpectedUpdatedAt: &stale})
	require.ErrorIs(t, err, ErrGroupChanged)
	require.True(t, repo.comparison.IsZero())
	require.ErrorIs(t, svc.saveGroupUpdate(t.Context(), group, &actualTime), ErrGroupChanged)
	require.Equal(t, actualTime, repo.comparison)
}

func TestVideoDisplayDirectoryChecksPeerSaveAndOutageBeforeServing(t *testing.T) {
	r := &mediaStudioPolicyMemory{}
	writer, peer := NewSettingService(r, nil), NewSettingService(r, nil)
	ctx := t.Context()
	first, err := peer.CurrentMediaCatalogueDisplay(ctx)
	require.NoError(t, err)
	model := []VideoStudioModel{{ID: GoodPutH3Model}}
	require.Len(t, first.Models.VideoCatalogue(model), 1)
	saved, err := writer.UpdateMediaStudioPolicy(ctx, MediaStudioPolicyChange{ExpectedRevision: first.Revision, Kind: MediaStudioVideo, Model: GoodPutH3Model, Policy: MediaStudioModelPolicy{Disabled: true, OfficialPrices: map[string]MediaStudioOfficialPrice{}}})
	require.NoError(t, err)
	updated, err := peer.CurrentMediaCatalogueDisplay(ctx)
	require.NoError(t, err)
	require.Equal(t, saved.Revision, updated.Revision)
	require.Empty(t, updated.Models.VideoCatalogue(model))
	r.readErr = errors.New("policy store unavailable")
	got, err := peer.CurrentMediaCatalogueDisplay(ctx)
	require.ErrorIs(t, err, r.readErr)
	require.Empty(t, got.Revision)
}

func TestMediaStudioDisplayCacheDoesNotAuthorizeAndInvalidatesOnSave(t *testing.T) {
	r := &mediaStudioPolicyMemory{}
	s := NewSettingService(r, nil)
	snap, err := s.MediaCatalogueDisplay(t.Context())
	require.NoError(t, err)
	_, err = s.MediaCatalogueDisplay(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, r.reads)
	_, err = s.UpdateMediaStudioPolicy(t.Context(), MediaStudioPolicyChange{ExpectedRevision: snap.Revision, Kind: MediaStudioVideo, Model: GoodPutH3Model, Policy: MediaStudioModelPolicy{Disabled: true, OfficialPrices: map[string]MediaStudioOfficialPrice{}}})
	require.NoError(t, err)
	view, err := s.MediaCatalogueDisplay(t.Context())
	require.NoError(t, err)
	require.True(t, view.Models.Model(MediaStudioVideo, GoodPutH3Model).Disabled)
	r.raw = "" // a different process changed the authoritative setting
	live, err := s.MediaStudioPolicy(t.Context())
	require.NoError(t, err)
	require.False(t, live.Models.Model(MediaStudioVideo, GoodPutH3Model).Disabled)
}
