package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMediaToolsEnvironment(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, MediaToolsConfig{RequestTimeoutSeconds: 120, MaxConcurrent: 1, MaxQueue: 6, ImageDailyLimit: 20, UpscaleDailyLimit: 10, STTDailyLimit: 10, PerMinuteLimit: 6, MaxImageBytes: 16 << 20, MaxAudioBytes: 25 << 20}, cfg.MediaTools)
	for name, value := range map[string]string{"ENABLED": "true", "BASE_URL": "https://example.invalid", "API_KEY": "fixture", "API_KEY_FILE": "file", "REQUEST_TIMEOUT_SECONDS": "20", "MAX_CONCURRENT": "2", "MAX_QUEUE": "0", "IMAGE_DAILY_LIMIT": "30", "UPSCALE_DAILY_LIMIT": "14", "STT_DAILY_LIMIT": "12", "PER_MINUTE_LIMIT": "9", "MAX_IMAGE_BYTES": "100", "MAX_AUDIO_BYTES": "200"} {
		t.Setenv("MEDIA_TOOLS_"+name, value)
	}
	cfg, err = Load()
	require.NoError(t, err)
	require.Equal(t, MediaToolsConfig{Enabled: true, BaseURL: "https://example.invalid", APIKey: "fixture", APIKeyFile: "file", RequestTimeoutSeconds: 20, MaxConcurrent: 2, MaxQueue: 0, ImageDailyLimit: 30, UpscaleDailyLimit: 14, STTDailyLimit: 12, PerMinuteLimit: 9, MaxImageBytes: 100, MaxAudioBytes: 200}, cfg.MediaTools)
}
