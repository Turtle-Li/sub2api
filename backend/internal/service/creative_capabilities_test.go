package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type capabilitySettings struct{ SettingRepository }

func (capabilitySettings) GetValue(context.Context, string) (string, error) {
	return "", ErrSettingNotFound
}
func TestCreativeCapabilitiesReadOnlyProjection(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	cfg.Gateway.CanvasExport.Enabled = true
	cfg.Gateway.CanvasExport.RemoteURL = "https://render.secret.internal"
	cfg.Gateway.CanvasExport.RemoteSecret = "never-leak-secret"
	svc := NewCreativeCapabilityService(NewSettingService(capabilitySettings{}, cfg), nil, nil, nil, cfg, nil)
	caps, e := svc.ForUser(t.Context(), &User{ID: 7})
	require.NoError(t, e)
	require.Equal(t, "v1", caps["version"])
	mods, ok := caps["modules"].(map[string]any)
	require.True(t, ok)
	for _, k := range []string{"video", "image"} {
		m, ok := mods[k].(creativeMediaModule)
		require.True(t, ok)
		require.False(t, m.ReadOnly)
		require.False(t, m.Enabled)
		require.Empty(t, m.Models)
		require.Contains(t, m.Operations, "quote")
		require.Contains(t, m.Operations, "create")
	}
	canvasMod, ok := mods["canvas"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, canvasMod["director_enabled"])
	require.Equal(t, CanvasAudioVersion, canvasMod["graph_version"])
	require.Equal(t, true, canvasMod["export_enabled"])
	require.Equal(t, "remote", canvasMod["export_renderer_mode"])
	require.Contains(t, canvasMod["operations"], "exports_create")
	require.Contains(t, canvasMod["operations"], "overlays_upload")
	require.Contains(t, canvasMod["operations"], "audio_assets_upload")
	require.Contains(t, canvasMod["preset_bgm_ids"], "neon-cyber")
	bgmMod, ok := mods["bgm"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, bgmMod["enabled"])
	require.Empty(t, bgmMod["models"])
	require.Contains(t, bgmMod["operations"], "quote")
	raw, e := json.Marshal(caps)
	require.NoError(t, e)
	for _, secret := range []string{"account_id", "group_id", "key_id", "api_key", "quote_id", "render.secret.internal", "never-leak-secret"} {
		require.NotContains(t, string(raw), secret)
	}
	require.Contains(t, string(raw), `"permanent_balance_only":["video","audio_tts","audio_bgm","voice_enroll"]`)
}

type cliDirectoryStore struct {
	VideoStudioStore
	group  *Group
	shared []int64
}

func (s *cliDirectoryStore) VideoStudioCatalogueGroups(_ context.Context, _, _ int64, shared []int64) ([]VideoStudioCatalogueGroup, error) {
	s.shared = shared
	return []VideoStudioCatalogueGroup{{Group: s.group, Allowed: true}}, nil
}

type cliDirectoryAccounts struct {
	AccountRepository
	read []int64
}

func (s *cliDirectoryAccounts) VideoStudioCatalogueAccounts(_ context.Context, ids []int64) (map[int64][]VideoStudioCatalogueAccount, error) {
	s.read = ids
	return nil, nil
}
func TestCreativeCapabilitiesWebShareIsNotDelegable(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.VideoStudioShareConfiguredGroups = true
	cfg.Gateway.VideoStudioUnifiedGroupID = 77
	cfg.Gateway.VideoStudioEnabled = true
	store := &cliDirectoryStore{group: &Group{ID: 77, IsExclusive: true, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, Platform: PlatformOpenAI, AllowImageGeneration: true, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{GoodPutH3Model}}}}
	a := &cliDirectoryAccounts{}
	g := &OpenAIGatewayService{cfg: cfg, accountRepo: a}
	u := &User{ID: 7, Role: RoleAdmin}
	_, e := g.VideoStudioDirectory(t.Context(), store, u.ID, nil)
	require.NoError(t, e)
	require.Contains(t, store.shared, int64(77))
	require.Equal(t, []int64{77}, a.read)
	a.read = nil
	_, e = g.videoStudioDirectory(t.Context(), store, u.ID, nil, u)
	require.NoError(t, e)
	require.Empty(t, store.shared)
	require.Empty(t, a.read)
	u.AllowedGroups = []int64{77}
	_, e = g.videoStudioDirectory(t.Context(), store, u.ID, nil, u)
	require.NoError(t, e)
	require.Equal(t, []int64{77}, a.read)
}
