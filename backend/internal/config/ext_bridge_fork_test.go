package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const extFixtureKey = "fixture_key_0123456789_0123456789"

func TestExtBridgeConfigDefaultsAndEnv(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	setEnvReachableDefaults()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
	var cfg Config
	require.NoError(t, viper.Unmarshal(&cfg))
	require.False(t, cfg.ExtBridge.Enabled)
	require.Equal(t, "core-bridge", cfg.ExtBridge.BridgeServiceName)
	require.Equal(t, "core-webhook", cfg.ExtBridge.WebhookServiceName)
	require.Equal(t, 12, cfg.ExtBridge.TimeoutSec)
	require.Equal(t, 5, cfg.ExtBridge.CircuitFailureThreshold)
	require.Equal(t, 15, cfg.ExtBridge.CircuitOpenSec)
	t.Setenv("EXT_BRIDGE_ENABLED", "true")
	t.Setenv("EXT_BRIDGE_TARGET_BASE_URL", "http://127.0.0.1:8090")
	t.Setenv("EXT_BRIDGE_BRIDGE_SECRET", extFixtureKey)
	t.Setenv("EXT_BRIDGE_MODULES_ECHO_STATE", "ext")
	require.NoError(t, viper.Unmarshal(&cfg))
	require.NoError(t, cfg.ExtBridge.Validate())
	require.Equal(t, "ext", cfg.ExtBridge.ModuleState("echo"))
	require.Equal(t, "core", cfg.ExtBridge.ModuleState("missing"))
}

func TestExtRewardsWebhookValidation(t *testing.T) {
	bridge, webhook := strings.Repeat("b", 32), strings.Repeat("w", 32)
	c := ExtBridgeConfig{Enabled: true, TargetBaseURL: "http://127.0.0.1:8090", BridgeServiceName: "core-bridge", BridgeSecret: bridge,
		WebhookServiceName: "core-webhook", TimeoutSec: 12, CircuitFailureThreshold: 5, CircuitOpenSec: 15,
		Modules: map[string]ExtBridgeModuleConfig{"rewards": {State: "ext"}}}
	require.Error(t, c.Validate())
	c.WebhookSecret = bridge
	require.ErrorContains(t, c.Validate(), "independent")
	c.WebhookSecret = webhook
	require.NoError(t, c.Validate())
	c.WebhookSecretFile = filepath.Join(t.TempDir(), "webhook.json")
	require.ErrorContains(t, c.Validate(), "mutually exclusive")
	c.WebhookSecret = ""
	for _, raw := range []string{
		`{"secret":"` + webhook + `","previous_secret":"` + bridge + `"}`,
		`{"secret":"` + webhook + `","unknown":true}`,
		`{"secret":"` + webhook + `"} null`,
		`{"secret":"` + webhook + `"}` + strings.Repeat(" ", 64<<10),
		`{"secret":"` + strings.Repeat(" ", 32) + `"}`,
	} {
		require.NoError(t, os.WriteFile(c.WebhookSecretFile, []byte(raw), 0600))
		require.Error(t, c.Validate())
	}
	require.NoError(t, os.WriteFile(c.WebhookSecretFile, []byte(`{"secret":"`+webhook+`"}`), 0600))
	require.NoError(t, c.Validate())
	c.WebhookServiceName = "BAD"
	require.ErrorContains(t, c.Validate(), "service_name")
}

func TestExtBridgeConfigValidationAndRotation(t *testing.T) {
	valid := ExtBridgeConfig{Enabled: true, TargetBaseURL: "http://127.0.0.1:8090", BridgeServiceName: "core-bridge", BridgeSecret: extFixtureKey, TimeoutSec: 12, CircuitFailureThreshold: 5, CircuitOpenSec: 15, Modules: map[string]ExtBridgeModuleConfig{"echo": {State: ""}}}
	require.NoError(t, valid.Validate())
	require.Equal(t, "", valid.Modules["echo"].State)
	for name, change := range map[string]func(*ExtBridgeConfig){
		"origin": func(c *ExtBridgeConfig) { c.TargetBaseURL = "http://name:secret@host/path" }, "service": func(c *ExtBridgeConfig) { c.BridgeServiceName = "BAD" }, "timeout": func(c *ExtBridgeConfig) { c.TimeoutSec = 61 }, "threshold": func(c *ExtBridgeConfig) { c.CircuitFailureThreshold = 0 }, "open": func(c *ExtBridgeConfig) { c.CircuitOpenSec = 301 }, "name": func(c *ExtBridgeConfig) { c.Modules = map[string]ExtBridgeModuleConfig{"other": {}} }, "state": func(c *ExtBridgeConfig) { c.Modules = map[string]ExtBridgeModuleConfig{"echo": {State: "EXT"}} }, "exclusive": func(c *ExtBridgeConfig) { c.BridgeSecretFile = "relative" },
	} {
		t.Run(name, func(t *testing.T) { c := valid; change(&c); require.Error(t, c.Validate()) })
	}
	path := filepath.Join(t.TempDir(), "bridge.json")
	c := valid
	c.BridgeSecret = ""
	c.BridgeSecretFile = path
	put := func(value string) { require.NoError(t, os.WriteFile(path, []byte(value), 0600)) }
	put(`{"secret":"` + extFixtureKey + `"}`)
	require.NoError(t, c.Validate())
	next := strings.Repeat("b", 32)
	put(`{"secret":"` + next + `","previous_secret":"` + extFixtureKey + `"}`)
	keys, err := c.ReadBridgeKeys()
	require.NoError(t, err)
	require.Equal(t, next, keys.Secret)
	require.Equal(t, extFixtureKey, keys.PreviousSecret)
	for _, value := range []string{`{"secret":"short"}`, `{"secret":"` + next + `","extra":true}`, `{"secret":"` + next + `"} null`, `{"secret":"` + next + `"}` + strings.Repeat(" ", 64<<10)} {
		put(value)
		require.Error(t, c.Validate())
	}
	require.NoError(t, os.Remove(path))
	require.Error(t, c.Validate())
}

func TestExtBridgeShopRequiresIndependentWebhookIdentity(t *testing.T) {
	c := ExtBridgeConfig{Enabled: true, TargetBaseURL: "http://127.0.0.1:8090", BridgeServiceName: "core-bridge", BridgeSecret: extFixtureKey,
		WebhookServiceName: "core-webhook", TimeoutSec: 2, CircuitFailureThreshold: 2, CircuitOpenSec: 1,
		Modules: map[string]ExtBridgeModuleConfig{"shop": {State: "frozen"}}}
	require.NoError(t, c.Validate())
	c.Modules["shop"] = ExtBridgeModuleConfig{State: "ext"}
	require.Error(t, c.Validate())
	c.WebhookSecret = extFixtureKey
	require.ErrorContains(t, c.Validate(), "independent")
	c.WebhookSecret = strings.Repeat("w", 32)
	c.WebhookServiceName = c.BridgeServiceName
	require.ErrorContains(t, c.Validate(), "shared webhook_service_name")
	c.WebhookServiceName = "core-webhook"
	require.NoError(t, c.Validate())
	c.Enabled = false
	require.Equal(t, "core", c.ModuleState("shop"))
}

func TestConfigSafelyIgnoresRetiredShopYAMLKeys(t *testing.T) {
	resetViperWithJWTSecret(t)
	legacyYAML := `
shop_daypass:
  enabled: true
  product_id: 1
  max_concurrency: 2
  weekly_enabled: true
shop_actions:
  enabled: true
  integrations:
    - id: newapi-domestic
      version: 1
      adapter: newapi.daypass.v1
      endpoint: http://100.64.0.1:17867
      enabled: true
`
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(configFile, []byte(legacyYAML), 0o600))
	t.Setenv("CONFIG_FILE", configFile)
	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)
}
