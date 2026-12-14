package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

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
		require.Equal(t, GoodPutH3Model, selectDefaultCapabilityModel(models, videoDefaultPriority))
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
			{ID: "suno-v6"},
		}
		require.Equal(t, "suno-v6", selectDefaultBGMModel(models))
		require.Equal(t, "suno-v5", selectDefaultBGMModel(models[:1]))
		require.Equal(t, "", selectDefaultBGMModel(nil))
	})
}
