package service

import (
	"context"

	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func bundleTestGroup(id int64) *Group {
	return &Group{ID: id, Name: "group", Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true}
}

func bundleTestRoute(id, target int64, scope, match, pattern string, priority int) BundleRoute {
	return BundleRoute{ID: id, TargetID: target, Capability: "chat", Endpoint: scope, MatchType: match, Pattern: pattern, Priority: priority, Enabled: true}
}

func TestVirtualBundleGraphValidatesAncestorPaths(t *testing.T) {
	r := func(a, b int64) BundleRoute { return bundleTestRoute(a, b, "responses", "any", "", 0) }
	g := BundleGraph{Enabled: true, MaxDepth: 2, Groups: map[int64]*Group{1: bundleTestGroup(1), 2: bundleTestGroup(2), 3: bundleTestGroup(3)}, Bundles: map[int64]*VirtualBundle{
		1: {GroupID: 1, State: "published", Published: []BundleRoute{r(11, 2)}}, 2: {GroupID: 2, State: "published", Draft: []BundleRoute{r(12, 3)}}}}
	require.ErrorIs(t, g.Validate(2, true), ErrBundleDepth)
	g.MaxDepth = 3
	require.NoError(t, g.Validate(2, true))
	g.Bundles[2].Draft[0].TargetID = 1
	require.ErrorIs(t, g.Validate(2, true), ErrBundleCycle)
	g.Bundles[2].Draft[0].TargetID = 3
	g.Groups[3].SubscriptionType = SubscriptionTypeSubscription
	require.ErrorIs(t, g.Validate(2, true), ErrBundleSubscription)
	g.Groups[3].SubscriptionType = SubscriptionTypeStandard
	g.Bundles[2].Published = g.Bundles[2].Draft
	require.Equal(t, []int64{1, 2}, g.Ancestors(3))
}

func TestVirtualBundleResolvePreservesEntryAndTreatsTeamAsyncSeparately(t *testing.T) {
	g := BundleGraph{Enabled: true, MaxDepth: 3, Groups: map[int64]*Group{}, Bundles: map[int64]*VirtualBundle{}}
	for id := int64(1); id <= 6; id++ {
		g.Groups[id] = bundleTestGroup(id)
	}
	g.Bundles[1] = &VirtualBundle{GroupID: 1, State: "published", AllowTeam: true, Revision: 7, Published: []BundleRoute{
		bundleTestRoute(11, 3, "any", "any", "", 0), bundleTestRoute(12, 4, "responses", "prefix", "gpt-", 0),
		bundleTestRoute(13, 5, "responses", "prefix", "gpt-5", 100), bundleTestRoute(14, 2, "any", "exact", "gpt-5", 500),
	}}
	g.Bundles[2] = &VirtualBundle{GroupID: 2, State: "published", AllowTeam: true, Revision: 3, Published: []BundleRoute{bundleTestRoute(15, 6, "responses", "any", "", 0)}}
	ep := bundleEndpoints["responses"]
	d, err := g.Resolve(1, ep, "gpt-5", false, true, true, 0, nil)
	require.NoError(t, err)
	require.Equal(t, int64(1), d.EntryGroupID)
	require.Equal(t, int64(6), d.LeafGroupID)
	require.Equal(t, PlatformOpenAI, d.ResolvedPlatform)
	require.Len(t, d.Chain, 3)
	require.Equal(t, int64(14), d.Chain[0].RouteID)
	require.Equal(t, int64(7), d.Chain[0].Revision)
	require.NotEmpty(t, d.Eliminated)
	g.Bundles[2].AllowTeam = false
	d, err = g.Resolve(1, ep, "gpt-5", false, false, true, 0, nil)
	require.NoError(t, err)
	require.Equal(t, int64(5), d.LeafGroupID)
	_, err = g.Resolve(1, bundleEndpoints["images_batch"], "", false, false, true, 0, nil)
	require.ErrorIs(t, err, ErrBundleTeamAsync)
	require.Equal(t, int64(1), g.Groups[1].ID)
}

func TestVirtualBundleTemplatesOnlyRecommendActiveStandardLeaves(t *testing.T) {
	g1, g2, g3, g4 := bundleTestGroup(1), bundleTestGroup(2), bundleTestGroup(3), bundleTestGroup(4)
	g2.SubscriptionType = SubscriptionTypeSubscription
	g3.Status = "disabled"
	models := map[int64]map[string][]string{}
	for _, g := range []*Group{g1, g2, g3, g4} {
		models[g.ID] = map[string][]string{"responses": {"gpt-5"}, "audio_speech": {"tts-1"}, "audio_music": {"unshipped"}}
	}
	templates, candidates := RecommendBundleTemplates([]Group{*g1, *g2, *g3, *g4}, map[int64]*VirtualBundle{4: {GroupID: 4}}, models)
	require.Len(t, candidates, 1)
	require.Equal(t, int64(1), candidates[0].ID)
	codes := []string{}
	for _, tmpl := range templates {
		codes = append(codes, tmpl.Code)
		for _, slot := range tmpl.Slots {
			if slot.Endpoint == "responses" || slot.Endpoint == "audio_speech" {
				require.Equal(t, []int64{1}, slot.Suggested)
			}
			if slot.Capability == "bgm" {
				require.True(t, slot.Upcoming)
				require.Empty(t, slot.Suggested)
			}
		}
	}
	require.ElementsMatch(t, []string{"video_editing_suite", "media_creation_suite", "coding_all_in_one", "audio_studio_suite"}, codes)
}

func TestVirtualBundleCatalogAuthorizesBeforePresentation(t *testing.T) {
	g := BundleGraph{Enabled: true, MaxDepth: 2, Groups: map[int64]*Group{1: bundleTestGroup(1), 2: bundleTestGroup(2)}, Bundles: map[int64]*VirtualBundle{1: {GroupID: 1, State: "published", AllowTeam: true, Published: []BundleRoute{
		bundleTestRoute(11, 2, "responses", "any", "", 10), {ID: 12, TargetID: 2, Capability: "image", Endpoint: "images_realtime", MatchType: "any", Enabled: true},
	}}}}
	source := func(_ context.Context, _ *Group, ep BundleEndpoint) ([]string, error) {
		switch ep.Scope {
		case "responses":
			return []string{"gpt-5"}, nil
		case "images_realtime":
			return []string{"gpt-image-1"}, nil
		}
		return nil, nil
	}
	codex, _ := DefaultBundleClientProfile("codex")
	all, err := g.Catalog(t.Context(), 1, nil, nil, MediaStudioPolicy{}, false, false, source)
	require.NoError(t, err)
	require.Len(t, all, 2)
	filtered := SelectBundleClient([]BundleClientProfile{codex}, BundleClientInput{Path: "/backend-api/codex/models"})
	require.Len(t, FilterBundleCatalog(all, filtered), 1)
	auth, err := g.Catalog(t.Context(), 1, nil, []string{"image"}, MediaStudioPolicy{}, false, false, source)
	require.NoError(t, err)
	require.Len(t, auth, 1)
	require.Equal(t, "gpt-image-1", auth[0].ID)
	force := SelectBundleClient([]BundleClientProfile{codex}, BundleClientInput{Path: "/v1/models", Query: url.Values{"scope": {"all"}, "format": {"codex"}}})
	require.Equal(t, BundleCodexManifest, force.Format)
	require.Equal(t, auth, FilterBundleCatalog(auth, force))
	require.Empty(t, FilterBundleCatalog(auth, filtered))
}

func TestVirtualBundleProfilesDoNotMatchOrdinarySDKAndETagsAreIsolated(t *testing.T) {
	profiles := []BundleClientProfile{}
	for _, name := range []string{"codex", "claude_code", "cursor_ide"} {
		p, ok := DefaultBundleClientProfile(name)
		require.True(t, ok)
		require.NoError(t, p.Validate())
		profiles = append(profiles, p)
	}
	in := BundleClientInput{Path: "/v1/models", UserAgent: "Anthropic/Python 9.0", Headers: http.Header{"Anthropic-Version": {"2023-06-01"}}}
	ordinary := SelectBundleClient(profiles, in)
	require.Empty(t, ordinary.Code)
	require.Equal(t, BundleOpenAIList, ordinary.Format)
	in.Query = url.Values{"format": {"codex"}}
	format := SelectBundleClient(profiles, in)
	require.Empty(t, format.Code)
	require.Equal(t, BundleCodexManifest, format.Format)
	invalid := profiles[1]
	invalid.Match = BundleMatchRules{Headers: []BundleProfileMatch{{Key: "Anthropic-Version", Value: "2023-06-01"}}}
	require.ErrorIs(t, invalid.Validate(), ErrBundleProfile)
	invalid.Match = BundleMatchRules{}
	require.ErrorIs(t, invalid.Validate(), ErrBundleProfile)
	in.Query = url.Values{"client_profile": {"codex"}, "format": {"openai"}}
	forced := SelectBundleClient(profiles, in)
	require.Equal(t, "codex", forced.Code)
	require.Equal(t, BundleOpenAIList, forced.Format)
	tag := func(key int64, gr, pr, policy string, scope []string, s BundleClientSelection) string {
		return BundleETag(10, 1, key, gr, pr, policy, scope, nil, s, nil, []byte("{}"))
	}
	baseline := tag(1, "a", "b", "c", nil, ordinary)
	require.NotEqual(t, baseline, tag(2, "a", "b", "c", nil, ordinary))
	require.NotEqual(t, baseline, tag(1, "d", "b", "c", nil, ordinary))
	require.NotEqual(t, baseline, tag(1, "a", "d", "c", nil, ordinary))
	require.NotEqual(t, baseline, tag(1, "a", "b", "d", nil, ordinary))
	require.NotEqual(t, baseline, tag(1, "a", "b", "c", []string{"image"}, ordinary))
	require.NotEqual(t, baseline, tag(1, "a", "b", "c", nil, forced))
}

func TestVirtualBundleBlocksDisabledTTSModels(t *testing.T) {
	policy := MediaStudioPolicy{
		Audio: map[string]MediaStudioModelPolicy{
			"speech-2.8-hd":    {Disabled: true},
			"speech-2.8-turbo": {Disabled: false},
		},
	}
	ep := bundleEndpoints["audio_speech"]
	require.False(t, BundleAllowsModel(nil, policy, ep, "speech-2.8-hd"))
	require.False(t, BundleAllowsModel(nil, policy, ep, "Speech-2.8-HD"))
	require.True(t, BundleAllowsModel(nil, policy, ep, "speech-2.8-turbo"))
	require.True(t, BundleAllowsModel(nil, policy, ep, "tts-1"))

	g := BundleGraph{
		Enabled:  true,
		MaxDepth: 2,
		Groups: map[int64]*Group{
			1: bundleTestGroup(1),
			2: bundleTestGroup(2),
		},
		Bundles: map[int64]*VirtualBundle{
			1: {
				GroupID: 1,
				State:   "published",
				Published: []BundleRoute{
					{ID: 11, TargetID: 2, Capability: "tts", Endpoint: "audio_speech", MatchType: "any", Enabled: true},
				},
			},
		},
	}
	source := func(_ context.Context, _ *Group, ep BundleEndpoint) ([]string, error) {
		if ep.Scope == "audio_speech" {
			return []string{"speech-2.8-hd", "speech-2.8-turbo"}, nil
		}
		return nil, nil
	}
	models, err := g.Catalog(t.Context(), 1, nil, nil, policy, false, false, source)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, "speech-2.8-turbo", models[0].ID)
}
