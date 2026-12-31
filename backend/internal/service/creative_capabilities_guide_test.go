package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCapabilityLatestSeedanceRecommendation(t *testing.T) {
	defer activeRegistry.Store(currentRegistry())
	for _, latest := range []string{"seedance-2.6", "seedance-2.7"} {
		r := seedanceTestRegistry(t, "seedance-2.6", "seedance-2.7", "seedance-2.6-flash")
		if latest == "seedance-2.6" {
			r.models["seedance-2.7"] = ccModelSpec{Status: "draft"}
		}
		r.models[latest] = ccModelSpec{Status: "canary"}
		activeRegistry.Store(r)
		for _, id := range []string{CCVideoModel, "seedance-2.6", "seedance-2.6-flash", "seedance-2.7"} {
			m := CreativeCapabilityModel{ID: id, Recommended: true}
			enrichCapabilityModelGuide(MediaStudioVideo, &m)
			require.Equal(t, id == latest, m.Recommended, id)
			if id == latest {
				require.NotEmpty(t, m.Label)
				require.NotEmpty(t, m.Tags)
				require.NotEmpty(t, m.BestFor)
			}
		}
	}
	// The canary is not visible in this wallet. A variant never replaces a flagship.
	models := []CreativeCapabilityModel{{ID: CCVideoModel, Recommended: true}, {ID: "seedance-2.6-flash", Recommended: true}, {ID: "seedance-2.6"}, {ID: GoodPutH3Model, Recommended: true}}
	apply := func(ms []CreativeCapabilityModel) {
		applyLatestSeedanceRecommendation(ms, func(m *CreativeCapabilityModel) (string, *bool, bool) { return m.ID, &m.Recommended, true })
	}
	apply(models)
	require.False(t, models[0].Recommended)
	require.False(t, models[1].Recommended)
	require.True(t, models[2].Recommended)
	require.True(t, models[3].Recommended)
	apply(models[:2])
	require.True(t, models[0].Recommended)
}

func TestEnrichCapabilityModelGuideAndDefaultSelection(t *testing.T) {
	t.Run("image guide and default priority", func(t *testing.T) {
		models := []CreativeCapabilityModel{
			{ID: "wan2.6-image", Provider: "wan", Delegable: true},
			{ID: "gpt-image-2.6-flare", Provider: "openai", Delegable: true},
			{ID: "gemini-3.1-flash-image-preview", Provider: "gemini", Delegable: true},
		}
		for i := range models {
			enrichCapabilityModelGuide(MediaStudioImage, &models[i])
		}
		require.True(t, models[1].Recommended)
		require.NotEmpty(t, models[1].Label)
		require.NotEmpty(t, models[1].BestFor)
		require.NotEmpty(t, models[1].Tags)
		require.Equal(t, "gemini-3.1-flash-image-preview", selectDefaultCapabilityModel(models, imageDefaultPriority))
	})

	t.Run("video guide and default priority skips non-delegable", func(t *testing.T) {
		models := []CreativeCapabilityModel{
			{ID: CCVideoModel, Provider: "seedance", Delegable: false},
			{ID: GoodPutH3Model, Provider: "minimax", Delegable: true},
			{ID: MuseVideoModel, Provider: "muse", Delegable: true},
		}
		for i := range models {
			enrichCapabilityModelGuide(MediaStudioVideo, &models[i])
		}
		require.True(t, models[0].Recommended)
		require.Equal(t, GoodPutH3Model, selectDefaultCapabilityModel(models, videoPriority()))
	})

	t.Run("audio guide preserves existing label and picks qwen default", func(t *testing.T) {
		models := []CreativeCapabilityModel{
			{ID: "gemini-3.1-flash-tts", Provider: "gemini", Delegable: true},
			{ID: "qwen-audio-3.1-tts-plus", Label: "Custom Label", Provider: "qwen", Delegable: true},
		}
		for i := range models {
			enrichCapabilityModelGuide(MediaStudioAudio, &models[i])
		}
		require.Equal(t, "Custom Label", models[1].Label)
		require.True(t, models[1].Recommended)
		require.Equal(t, "qwen-audio-3.1-tts-plus", selectDefaultCapabilityModel(models, ttsDefaultPriority))
	})

	t.Run("bgm default prefers priority available model", func(t *testing.T) {
		models := []AudioStudioModel{
			{ID: "suno-v5"},
			{ID: "suno-v6", PricePerRequest: 0.42},
			{ID: "suno-v6-mini", PricePerRequest: 0.21},
		}
		require.Equal(t, "suno-v6", selectDefaultBGMModel(models))
		require.Equal(t, "suno-v5", selectDefaultBGMModel(models[:1]))
		require.Equal(t, "", selectDefaultBGMModel(nil))

		enrichBGMModelGuide(&models[1])
		enrichBGMModelGuide(&models[2])
		require.Equal(t, "Suno V6", models[1].Label)
		require.True(t, models[1].Recommended)
		require.NotEmpty(t, models[1].Tags)
		require.NotEmpty(t, models[1].BestFor)
		require.NotNil(t, models[1].UnitPrice)
		require.Equal(t, 0.42, *models[1].UnitPrice)
		require.Equal(t, "per_track", models[1].PriceUnit)
		require.Equal(t, "Suno V6 Mini", models[2].Label)
		require.False(t, models[2].Recommended)

		withV61 := []AudioStudioModel{
			{ID: "suno-v6", PricePerRequest: 0.73},
			{ID: "suno-v6.1", PricePerRequest: 0.73},
			{ID: "suno-v6-mini", PricePerRequest: 0.36},
		}
		require.Equal(t, "suno-v6.1", selectDefaultBGMModel(withV61))
		enrichBGMModelGuide(&withV61[1])
		require.Equal(t, "Suno V6.1", withV61[1].Label)
		require.True(t, withV61[1].Recommended)
		require.Contains(t, withV61[1].Tags, "最新旗舰")
		require.NotEmpty(t, withV61[1].BestFor)
	})

	t.Run("seedance naming and differentiated model family guides", func(t *testing.T) {
		cc := CreativeCapabilityModel{ID: CCVideoModel}
		ccPortrait := CreativeCapabilityModel{ID: CCVideoPortraitModel}
		ccFlash := CreativeCapabilityModel{ID: CCVideoFlashModel}
		cc20 := CreativeCapabilityModel{ID: CCVideo20Model}
		cc20Fast := CreativeCapabilityModel{ID: CCVideo20FastModel}
		cc20Mini := CreativeCapabilityModel{ID: CCVideo20MiniModel}
		kling45 := CreativeCapabilityModel{ID: CCVideoKling45Model}
		kling45Ref := CreativeCapabilityModel{ID: CCVideoKling45RefModel}
		for _, m := range []*CreativeCapabilityModel{&cc, &ccPortrait, &ccFlash, &cc20, &cc20Fast, &cc20Mini, &kling45, &kling45Ref} {
			enrichCapabilityModelGuide(MediaStudioVideo, m)
			require.NotEmpty(t, m.Label, m.ID)
			require.NotEmpty(t, m.Tags, m.ID)
			require.NotEmpty(t, m.BestFor, m.ID)
		}
		require.Equal(t, "Seedance 2.5", cc.Label)
		require.NotContains(t, cc.Label, "满血")
		require.NotContains(t, cc.Tags, "旗舰多参考")
		require.Equal(t, []string{"音画同步", "5-30秒", "旗舰画质", "最高1080P"}, cc.Tags)
		require.Equal(t, "Seedance 2.5 Portrait（人像免审）", ccPortrait.Label)
		require.Equal(t, "Seedance 2.6 Pro", normalizeCCVideoDisplayLabel("seedance-2.6", "Seedance 2.6"))
		require.Equal(t, "Seedance 2.6", normalizeCCVideoDisplayLabel("seedance-2.6-jm", "Seedance 2.6 即梦版"))
		require.Equal(t, "Seedance 2.6", normalizeCCVideoDisplayLabel("seedance-2.6-jm", "Seedance 2.6（即梦版）"))
		require.Equal(t, "Seedance 2.5 Flash Lite", normalizeCCVideoDisplayLabel("seedance-2.5-flash-nv", "Seedance 2.5 flash-nv"))
		require.Equal(t, "Seedance 2.5 Portrait（人像免审）", normalizeCCVideoDisplayLabel("seedance-2.5-portrait", "Seedance 2.5（真人人脸免审）"))
		require.Equal(t, "自定义模型名", normalizeCCVideoDisplayLabel("seedance-2.6", "自定义模型名"))
		require.Equal(t, "Seedance 2.5 Flash", ccFlash.Label)
		require.Equal(t, "Seedance 2.0", cc20.Label)
		require.Equal(t, "Seedance 2.0 Fast", cc20Fast.Label)
		require.Equal(t, "Seedance 2.0 Mini", cc20Mini.Label)
		require.Equal(t, "可灵 4.5", kling45.Label)
		require.True(t, kling45.Recommended)
		require.Equal(t, "可灵 4.5 多图参考", kling45Ref.Label)

		g25 := CreativeCapabilityModel{ID: "gemini-2.5-flash-image"}
		g31 := CreativeCapabilityModel{ID: "gemini-3.1-flash-image"}
		g31Lite := CreativeCapabilityModel{ID: "gemini-3.1-flash-lite-image"}
		gptFlare := CreativeCapabilityModel{ID: "gpt-image-2.6-flare"}
		gptSunburst := CreativeCapabilityModel{ID: "gpt-image-2.6-sunburst"}
		hunyuan := CreativeCapabilityModel{ID: "cn:hunyuan-image-alpha"}
		for _, m := range []*CreativeCapabilityModel{&g25, &g31, &g31Lite, &gptFlare, &gptSunburst, &hunyuan} {
			enrichCapabilityModelGuide(MediaStudioImage, m)
			require.NotEmpty(t, m.Label, m.ID)
			require.NotEmpty(t, m.Tags, m.ID)
			require.NotEmpty(t, m.BestFor, m.ID)
		}
		require.False(t, g25.Recommended)
		require.True(t, g31.Recommended)
		require.False(t, g31Lite.Recommended)
		require.True(t, gptFlare.Recommended)
		require.False(t, gptSunburst.Recommended)
		require.Equal(t, "混元图像", hunyuan.Label)
	})
}

func TestImageDefaultPriorityPrefersLatestModels(t *testing.T) {
	t.Run("prefers gemini-3.1 over gemini-2.5 and gpt-image-2.6 over 2.5", func(t *testing.T) {
		models := []CreativeCapabilityModel{
			{ID: "gemini-2.5-flash-image", Provider: "gemini", Delegable: true},
			{ID: "gemini-3.1-flash-image", Provider: "gemini", Delegable: true},
			{ID: "gpt-image-2.5-flare", Provider: "openai", Delegable: true},
			{ID: "gpt-image-2.6-flare", Provider: "openai", Delegable: true},
		}
		for i := range models {
			enrichCapabilityModelGuide(MediaStudioImage, &models[i])
		}
		require.False(t, models[0].Recommended)
		require.True(t, models[1].Recommended)
		require.False(t, models[2].Recommended)
		require.True(t, models[3].Recommended)
		require.Equal(t, "gemini-3.1-flash-image", selectDefaultCapabilityModel(models, imageDefaultPriority))
		require.Equal(t, "gpt-image-2.6-flare", selectDefaultCapabilityModel(models[2:], imageDefaultPriority))
	})
}
