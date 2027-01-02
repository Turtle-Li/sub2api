package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestVideoBreakdownEnvAndSecrets(t *testing.T) {
	v := viper.New()
	setBreakdownDefaults(v)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	var cfg Config
	require.NoError(t, v.Unmarshal(&cfg))
	c := cfg.VideoBreakdown
	require.False(t, c.Enabled)
	require.True(t, c.UseMediaToolsASR)
	require.Equal(t, int64(100<<20), c.MaxVideoBytes)
	require.Equal(t, []int{180, 2, 8, 0, 4, 43200}, []int{c.MaxDurationSeconds, c.MaxConcurrent, c.MaxQueue, c.DailyLimit, c.PerMinuteLimit, c.JobTTLMinutes})
	dir := t.TempDir()
	key := filepath.Join(dir, "worker")
	require.NoError(t, os.WriteFile(key, []byte("private-file\n"), 0600))
	file := filepath.Join(dir, "models.json")
	require.NoError(t, os.WriteFile(file, []byte(`[{"id":"edge","driver":"local_mlx","adapter_tier":"native_av","priority":2,"enabled":true},{"id":"cloud","driver":"gemini_native","adapter_tier":"native_av","base_url":"https://generativelanguage.googleapis.com","api_key_env":"BREAKDOWN_TEST_MODEL_KEY","api_key":"private-inline","enabled":true},{"id":"relay","driver":"openai_compat","adapter_tier":"contact_sheet","base_url":"https://relay.example/v1","api_key":"private-inline","enabled":true}]`), 0600))
	t.Setenv("VIDEO_BREAKDOWN_ENABLED", "true")
	t.Setenv("VIDEO_BREAKDOWN_PREPROCESS_URL", "http://worker.invalid")
	t.Setenv("VIDEO_BREAKDOWN_PREPROCESS_API_KEY", "private-plain")
	t.Setenv("VIDEO_BREAKDOWN_PREPROCESS_API_KEY_FILE", key)
	t.Setenv("VIDEO_BREAKDOWN_PROVIDERS_FILE", file)
	t.Setenv("VIDEO_BREAKDOWN_PROVIDERS_JSON", "private-invalid")
	t.Setenv("BREAKDOWN_TEST_MODEL_KEY", "private-env")
	t.Setenv("VIDEO_BREAKDOWN_USE_MEDIA_TOOLS_ASR", "false")
	require.NoError(t, v.Unmarshal(&cfg))
	c = cfg.VideoBreakdown
	require.False(t, c.UseMediaToolsASR)
	ps, e := c.Resolve()
	require.NoError(t, e)
	require.Len(t, ps, 3)
	require.Equal(t, "private-file", c.PreprocessAPIKey)
	require.Equal(t, "private-env", ps[0].APIKey)
	require.Equal(t, "x-goog-api-key", ps[0].AuthMode)
	require.Equal(t, "private-inline", ps[1].APIKey)
	require.Equal(t, "bearer", ps[1].AuthMode)
	require.Equal(t, "private-file", ps[2].APIKey)
	raw, e := json.Marshal([]any{ps, c})
	require.NoError(t, e)
	require.NotContains(t, string(raw), "private-")
	c.PreprocessAPIKeyFile = filepath.Join(dir, "missing")
	_, e = c.Resolve()
	require.Error(t, e)
	require.NotContains(t, e.Error(), dir)

	accCfg := VideoBreakdownConfig{
		Enabled:            true,
		PreprocessURL:      "http://worker.invalid",
		MaxVideoBytes:      1024,
		MaxDurationSeconds: 180,
		MaxConcurrent:      1,
		DailyLimit:         10,
		PerMinuteLimit:     2,
		JobTTLMinutes:      60,
		ProvidersJSON:      `[{"id":"gemini-4-neon","driver":"gemini_native","adapter_tier":"native_av","account_id":259,"model":"gemini-4-neon","media_resolution":"high","estimated_credits_per_min":1.8,"enabled":true}]`,
	}
	accProviders, err := accCfg.Resolve()
	require.NoError(t, err)
	require.Len(t, accProviders, 1)
	require.Equal(t, int64(259), accProviders[0].AccountID)
	require.Empty(t, accProviders[0].BaseURL)
	require.Empty(t, accProviders[0].AuthMode)
	require.True(t, accProviders[0].Enabled)

	badAccCfg := accCfg
	badAccCfg.ProvidersJSON = `[{"id":"bad","driver":"gemini_native","adapter_tier":"native_av","account_id":-1,"enabled":true}]`
	_, err = badAccCfg.Resolve()
	require.Error(t, err)

	unlimitedDailyCfg := accCfg
	unlimitedDailyCfg.DailyLimit = 0
	_, err = unlimitedDailyCfg.Resolve()
	require.NoError(t, err)

	negDailyCfg := accCfg
	negDailyCfg.DailyLimit = -1
	_, err = negDailyCfg.Resolve()
	require.Error(t, err)
}
