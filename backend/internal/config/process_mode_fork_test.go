package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseProcessMode(t *testing.T) {
	mode, err := ParseProcessMode("")
	require.NoError(t, err)
	require.Equal(t, ProcessModeAll, mode)

	for _, tc := range []struct {
		in   string
		want ProcessMode
	}{
		{"all", ProcessModeAll},
		{" ALL ", ProcessModeAll},
		{"gateway", ProcessModeGateway},
		{"GateWay", ProcessModeGateway},
		{"worker", ProcessModeWorker},
	} {
		got, err := ParseProcessMode(tc.in)
		require.NoError(t, err, "input=%q", tc.in)
		require.Equal(t, tc.want, got, "input=%q", tc.in)
	}

	for _, bad := range []string{"admin", "standby", "all,worker", "unknown"} {
		_, err := ParseProcessMode(bad)
		require.Error(t, err, "input=%q must fail fast", bad)
	}
}

func TestResolveProcessModePrecedence(t *testing.T) {
	// CLI flag beats env and config.
	got, err := ResolveProcessMode(true, "worker", true, "gateway", "all")
	require.NoError(t, err)
	require.Equal(t, ProcessModeWorker, got)

	// Env beats config.
	got, err = ResolveProcessMode(false, "", true, "gateway", "worker")
	require.NoError(t, err)
	require.Equal(t, ProcessModeGateway, got)

	// Config beats default.
	got, err = ResolveProcessMode(false, "", false, "", "worker")
	require.NoError(t, err)
	require.Equal(t, ProcessModeWorker, got)

	// Default is all.
	got, err = ResolveProcessMode(false, "", false, "", "")
	require.NoError(t, err)
	require.Equal(t, ProcessModeAll, got)

	// Explicit empty CLI flag or env must fail fast instead of silently falling back.
	_, err = ResolveProcessMode(true, "  ", false, "", "all")
	require.Error(t, err)
	_, err = ResolveProcessMode(false, "", true, " ", "all")
	require.Error(t, err)
	_, err = ResolveProcessMode(false, "", true, "bogus", "all")
	require.Error(t, err)
}

func TestResolveProcessModeEarlyAndLoadWithForcedMode(t *testing.T) {
	tmp := t.TempDir()

	// Case 1: YAML declares worker via CONFIG_FILE; early resolver sees worker with zero side effects.
	workerYAML := filepath.Join(tmp, "worker.yaml")
	require.NoError(t, os.WriteFile(workerYAML, []byte("process_mode: worker\n"), 0o600))
	t.Setenv("CONFIG_FILE", workerYAML)
	t.Setenv(ProcessModeEnv, "")
	t.Setenv("PROCESS_MODE", "gateway") // Undocumented alias must NOT hijack precedence.

	mode, foundCfg, err := ResolveProcessModeEarly(ProcessModeOverride{})
	require.NoError(t, err)
	require.True(t, foundCfg)
	require.Equal(t, ProcessModeWorker, mode)

	// Worker load must skip TOTP secret auto-generation (H-1).
	cfg, err := LoadForBootstrapWithMode(ProcessModeWorker)
	require.NoError(t, err)
	require.Equal(t, ProcessModeWorker, cfg.EffectiveProcessMode())
	require.Empty(t, cfg.Totp.EncryptionKey, "worker mode must not auto-generate unused TOTP key")
	require.False(t, cfg.Totp.EncryptionKeyConfigured)

	// Case 2: Invalid YAML process_mode is overridden by valid CLI --mode=all (H-1).
	badYAML := filepath.Join(tmp, "bad-mode.yaml")
	require.NoError(t, os.WriteFile(badYAML, []byte("process_mode: bogus\n"), 0o600))
	t.Setenv("CONFIG_FILE", badYAML)

	mode, _, err = ResolveProcessModeEarly(ProcessModeOverride{FlagSet: true, FlagVal: "all"})
	require.NoError(t, err)
	require.Equal(t, ProcessModeAll, mode)

	cfg, err = LoadForBootstrapWithMode(mode)
	require.NoError(t, err)
	require.Equal(t, ProcessModeAll, cfg.EffectiveProcessMode())
}

func TestValidateProcessModeOptionsAndLoopbackOnlyHealthAddr(t *testing.T) {
	baseCfg := &Config{
		Server: ServerConfig{WorkerHealthAddr: DefaultWorkerHealthAddr},
	}

	require.NoError(t, ValidateProcessModeOptions(ProcessModeAll, baseCfg, false, false, false))
	require.NoError(t, ValidateProcessModeOptions(ProcessModeGateway, baseCfg, false, true, false))
	require.NoError(t, ValidateProcessModeOptions(ProcessModeWorker, baseCfg, false, false, false))

	// Allowed loopback addresses.
	for _, goodAddr := range []string{"127.0.0.1:18089", "[::1]:18089", "localhost:18089", "127.0.0.2:19000"} {
		c := &Config{Server: ServerConfig{WorkerHealthAddr: goodAddr}}
		require.NoError(t, ValidateProcessModeOptions(ProcessModeWorker, c, false, false, false), "addr=%q", goodAddr)
	}

	// Non-loopback / wildcard addresses must be rejected fail-fast (H-2).
	for _, badAddr := range []string{"", "not-an-addr", ":18089", "0.0.0.0:18089", "[::]:18089", "10.0.0.1:18089", "192.168.1.5:18089", "example.com:18089"} {
		c := &Config{Server: ServerConfig{WorkerHealthAddr: badAddr}}
		require.Error(t, ValidateProcessModeOptions(ProcessModeWorker, c, false, false, false), "addr=%q must be rejected", badAddr)
	}

	// Worker incompatible with setup and standby flags/config.
	require.Error(t, ValidateProcessModeOptions(ProcessModeWorker, baseCfg, true, false, false))
	require.Error(t, ValidateProcessModeOptions(ProcessModeWorker, baseCfg, false, true, false))
	require.Error(t, ValidateProcessModeOptions(ProcessModeWorker, baseCfg, false, false, true))

	standbyCfg := &Config{
		Server: ServerConfig{WorkerHealthAddr: DefaultWorkerHealthAddr},
		Gateway: GatewayConfig{
			OpenAIStandby: OpenAIStandbyConfig{Enabled: true, AccountIDs: []int64{1}},
		},
	}
	require.Error(t, ValidateProcessModeOptions(ProcessModeWorker, standbyCfg, false, false, false))
	require.NoError(t, ValidateProcessModeOptions(ProcessModeGateway, standbyCfg, false, true, false))
}

func TestConfigProcessModeHelpers(t *testing.T) {
	var nilCfg *Config
	require.Equal(t, ProcessModeAll, nilCfg.EffectiveProcessMode())
	require.True(t, nilCfg.RunsGateway())
	require.True(t, nilCfg.RunsMigratedSharedWorkers())
	require.False(t, nilCfg.IsWorkerOnly())

	gw := &Config{ProcessMode: string(ProcessModeGateway)}
	require.True(t, gw.RunsGateway())
	require.False(t, gw.RunsMigratedSharedWorkers())
	require.False(t, gw.IsWorkerOnly())

	wk := &Config{ProcessMode: string(ProcessModeWorker)}
	require.False(t, wk.RunsGateway())
	require.True(t, wk.RunsMigratedSharedWorkers())
	require.True(t, wk.IsWorkerOnly())
}

func TestResolveProcessModeEarly_ExplicitRolePreservesFoundConfigAndIgnoresUndocumentedEnv(t *testing.T) {
	// Create ./config/config.yaml in a clean temp working directory without CONFIG_FILE or .installed.
	tmpDir := t.TempDir()
	cfgDir := filepath.Join(tmpDir, "config")
	require.NoError(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "config.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(`run_mode: standard
jwt:
  secret: "unit-test-jwt-secret-must-be-at-least-32-chars"
database:
  host: 127.0.0.1
  port: 5432
  user: postgres
  password: secret
  dbname: sub2api
  sslmode: disable
`), 0o600))

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tmpDir))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	t.Setenv("CONFIG_FILE", "")
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv(ProcessModeEnv, "")
	require.NoError(t, os.Unsetenv(ProcessModeEnv))
	t.Setenv("PROCESS_MODE", "worker")

	// Explicit CLI --mode=gateway must still report foundConfig=true for ./config/config.yaml (H-1).
	mode, found, err := ResolveProcessModeEarly(ProcessModeOverride{FlagSet: true, FlagVal: "gateway"})
	require.NoError(t, err)
	require.Equal(t, ProcessModeGateway, mode)
	require.True(t, found, "explicit CLI mode must preserve foundConfig=true when ./config/config.yaml exists")

	// Explicit SUB2API_PROCESS_MODE env must also preserve foundConfig=true.
	mode, found, err = ResolveProcessModeEarly(ProcessModeOverride{EnvSet: true, EnvVal: "all"})
	require.NoError(t, err)
	require.Equal(t, ProcessModeAll, mode)
	require.True(t, found, "explicit env mode must preserve foundConfig=true when ./config/config.yaml exists")

	// Non-forced LoadForBootstrap must ignore undocumented PROCESS_MODE=worker despite viper.AutomaticEnv().
	cfg, err := LoadForBootstrap()
	require.NoError(t, err)
	require.Equal(t, ProcessModeAll, cfg.EffectiveProcessMode(), "AutomaticEnv must not read undocumented PROCESS_MODE")
}
