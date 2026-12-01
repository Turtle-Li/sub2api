package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIStandbyConfig(t *testing.T) {
	require.NoError(t, (OpenAIStandbyConfig{}).validate(RunModeStandard))
	valid := OpenAIStandbyConfig{Enabled: true, AccountIDs: []int64{101, 202}}
	require.Error(t, valid.validate(RunModeSimple))
	for _, p := range []OpenAIStandbyConfig{{Enabled: true}, {AccountIDs: []int64{101}}, {true, []int64{0}}, {true, []int64{101, 101}}} {
		require.Error(t, p.validate(RunModeStandard))
	}
	resetViperWithJWTSecret(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("run_mode: standard\ngateway:\n  openai_standby:\n    enabled: true\n    account_ids: [101, 202]\n"), 0600))
	t.Setenv("CONFIG_FILE", path)
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, valid, cfg.Gateway.OpenAIStandby)
	cfg.Gateway.Scheduling.DbFallbackEnabled = false
	require.ErrorContains(t, cfg.Validate(), "db_fallback_enabled")
	cfg.Gateway.OpenAIStandby = OpenAIStandbyConfig{}
	require.NoError(t, cfg.Validate(), "normal nodes may rely on the shared scheduler cache")
}
