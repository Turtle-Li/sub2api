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
	require.Equal(t, CanvasCharacterVersion, canvasMod["graph_version"])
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
	dirMod, ok := mods["director"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, false, dirMod["enabled"])
	require.Equal(t, "permanent_balance_only", dirMod["funding_source"])
	require.Equal(t, false, dirMod["bonus_balance_allowed"])
	require.Contains(t, dirMod["operations"], "storyboard")
	require.NotEmpty(t, dirMod["when_to_use"])
	normMods, err := NormalizeCapabilityModules("director,ai_director")
	require.NoError(t, err)
	require.Equal(t, []string{"director"}, normMods)
	raw, e := json.Marshal(caps)
	require.NoError(t, e)
	for _, secret := range []string{
		"account_id", "group_id", "key_id", "api_key", "quote_id",
		"render.secret.internal", "never-leak-secret",
		"upstream_cost", "account_cost", "provider_cost", "cost_price", "base_cost", "wholesale", "margin",
	} {
		require.NotContains(t, string(raw), secret)
	}
	require.Contains(t, string(raw), `"permanent_balance_only":["video","audio_tts","audio_bgm","voice_enroll","director"]`)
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

type stubVoiceCounter struct {
	VoiceEnrollmentStore
	used int
}

func (s stubVoiceCounter) VoiceCounts(context.Context, int64, []int64) (int, map[int64]int, error) {
	return s.used, map[int64]int{}, nil
}

func TestCreativeCapabilitiesModuleFilterCompactAndMetadata(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	svc := NewCreativeCapabilityService(NewSettingService(capabilitySettings{}, cfg), nil, nil, nil, cfg, nil)
	svc.SetVoiceStore(stubVoiceCounter{used: 1})

	// Module normalization & validation
	mods, err := NormalizeCapabilityModules("tts, voice")
	require.NoError(t, err)
	require.Equal(t, []string{"audio_tts", "voice_clone"}, mods)
	_, err = NormalizeCapabilityModules("nonexistent")
	require.Error(t, err)

	// Filtered capabilities only include requested modules and expose system_voices + voice_clone quota fields
	caps, err := svc.ForUserWithOptions(t.Context(), &User{ID: 7}, CapabilityQueryOptions{
		Modules: mods,
		Compact: true,
	})
	require.NoError(t, err)
	require.Equal(t, "compact", caps["detail"])
	modMap, ok := caps["modules"].(map[string]any)
	require.True(t, ok)
	require.Len(t, modMap, 2)
	require.Contains(t, modMap, "audio_tts")
	require.Contains(t, modMap, "voice_clone")

	audioMod, ok := modMap["audio_tts"].(map[string]any)
	require.True(t, ok)
	sysVoices, ok := audioMod["system_voices"].([]AudioStudioVoiceOption)
	require.True(t, ok)
	require.NotEmpty(t, sysVoices)
	require.Contains(t, audioMod, "char_counting_rules")

	voiceMod, ok := modMap["voice_clone"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, voiceMod["max_voices_per_user"], voiceMod["max_voices"])
	require.Equal(t, 1, voiceMod["used_voices"])
	require.Equal(t, 0, voiceMod["remaining_voices"])

	// Video compact helper compresses dense 2..30s grids to key anchor durations
	dense := make(map[int]float64, 26)
	for sec := 5; sec <= 30; sec++ {
		dense[sec] = float64(sec) * 0.5
	}
	vm := creativeMediaModule{
		Models: []CreativeCapabilityModel{{
			ID:             CCVideoModel,
			MinSeconds:     5,
			MaxSeconds:     30,
			DefaultSeconds: 5,
			VideoQuotes:    dense,
			VideoSizeQuotes: map[string]map[int]float64{
				"1280x720": dense,
			},
			ReferenceVideoSizeQuotes: map[string]map[int]float64{
				"1280x720": dense,
			},
		}},
	}
	compactVideoCapabilityModule(&vm)
	require.Len(t, vm.Models[0].VideoQuotes, 4) // 5, 10, 15, 30
	require.Equal(t, 2.5, vm.Models[0].VideoQuotes[5])
	require.Equal(t, 15.0, vm.Models[0].VideoQuotes[30])
	require.Len(t, vm.Models[0].VideoSizeQuotes["1280x720"], 4)
	require.Len(t, vm.Models[0].ReferenceVideoSizeQuotes["1280x720"], 4)

	// Non-video models must omit empty video-only fields
	ttsRaw, err := json.Marshal(CreativeCapabilityModel{ID: "qwen-audio-3.1-tts-plus", Delegable: true})
	require.NoError(t, err)
	for _, noise := range []string{"supports_frames", "supports_seed", "sizes", "max_references", "official_prices"} {
		require.NotContains(t, string(ttsRaw), noise)
	}
}
