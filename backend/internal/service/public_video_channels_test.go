package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGoodPutSharedAccountUsesOnlyExactVideoIdentities(t *testing.T) {
	models := func(ids ...string) map[string]any {
		m := map[string]any{}
		for _, id := range ids {
			m[id] = id
		}
		return m
	}
	for _, tc := range []struct {
		name    string
		mapping map[string]any
		ok      bool
	}{
		{"shared", models(GoodPutH3Model, GoodPutH3FastModel, GoodPutWanVideoModel), true},
		{"wan only", models(GoodPutWanVideoModel), true}, {"h3 only", models(GoodPutH3Model), true},
		{"unrelated", models(GoodPutWanVideoModel, KlingVideoModel), false}, {"wildcard", models(GoodPutWanVideoModel, "*"), false},
		{"alias", map[string]any{GoodPutWanVideoModel: GoodPutH3Model}, false}, {"empty", models(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": goodPutVideoOrigin + "/v1", "model_mapping": tc.mapping}}
			require.Equal(t, tc.ok, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo))
			a.Credentials["base_url"] = "https://unrelated.example/v1"
			require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo))
		})
	}
}

func TestPublicVideoChannelsUseNormalGroupBindingAndPinnedModel(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.GoodPutVideoWanGroupID = 48
	cfg.Gateway.GoodPutVideoWanEnabled = true
	cfg.Gateway.VideoStudioKlingGroupID = 49
	cfg.Gateway.WorkBuddyVideoKlingEnabled = true
	cfg.Gateway.WorkBuddyVideoBaseURL = fixtureWorkBuddyOrigin
	s := &OpenAIGatewayService{cfg: cfg}
	for _, tc := range []struct {
		model string
		id    int64
		live  func(*Group) bool
	}{{GoodPutWanVideoModel, 48, s.CanSubmitGoodPutVideo}, {KlingVideoModel, 49, s.CanSubmitKlingVideo}} {
		t.Run(tc.model, func(t *testing.T) {
			g := &Group{ID: tc.id, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{tc.model}}}
			require.True(t, tc.live(g))
			require.True(t, s.StudioModelGroup(g, tc.model))
			require.True(t, eligibleStudioAgentChannel(cfg, "video", g))
			require.True(t, studioWalletAccess(cfg, &User{}, g))
			require.False(t, studioWalletAccess(cfg, &User{RestrictPublicGroups: true}, g))
			g.IsExclusive = true
			require.True(t, tc.live(g))
			require.False(t, studioWalletAccess(cfg, &User{}, g))
			require.True(t, studioWalletAccess(cfg, &User{AllowedGroups: []int64{g.ID}}, g))
			g.IsExclusive = false
			g.ID = 77
			require.False(t, tc.live(g))
			require.False(t, s.StudioModelGroup(g, tc.model))
			require.False(t, eligibleStudioAgentChannel(cfg, "video", g))
			g.ID = tc.id
			g.ModelAllowlist.Models = append(g.ModelAllowlist.Models, GoodPutH3Model)
			require.False(t, tc.live(g))
			require.False(t, eligibleStudioAgentChannel(cfg, "video", g))
		})
	}
}
