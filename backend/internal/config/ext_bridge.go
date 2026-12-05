package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type ExtBridgeConfig struct {
	Enabled                 bool                             `mapstructure:"enabled"`
	TargetBaseURL           string                           `mapstructure:"target_base_url"`
	BridgeServiceName       string                           `mapstructure:"bridge_service_name"`
	BridgeSecretFile        string                           `mapstructure:"bridge_secret_file"`
	BridgeSecret            string                           `mapstructure:"bridge_secret"`
	WebhookServiceName      string                           `mapstructure:"webhook_service_name"`
	WebhookSecretFile       string                           `mapstructure:"webhook_secret_file"`
	WebhookSecret           string                           `mapstructure:"webhook_secret"`
	TimeoutSec              int                              `mapstructure:"timeout_sec"`
	CircuitFailureThreshold int                              `mapstructure:"circuit_failure_threshold"`
	CircuitOpenSec          int                              `mapstructure:"circuit_open_sec"`
	Modules                 map[string]ExtBridgeModuleConfig `mapstructure:"modules"`
}

type ExtBridgeModuleConfig struct {
	State string `mapstructure:"state"`
}

type ExtBridgeKeys struct {
	Secret         string `json:"secret"`
	PreviousSecret string `json:"previous_secret"`
}

func (c ExtBridgeConfig) ModuleState(name string) string {
	if c.Enabled && c.Modules[name].State != "" {
		return c.Modules[name].State
	}
	return "core"
}

func (c ExtBridgeConfig) Validate() error {
	for name, module := range c.Modules {
		switch name {
		case "echo", "rewards", "channel_monitor_v3", "shop":
		default:
			return fmt.Errorf("ext_bridge.modules: unknown module %q", name)
		}
		switch module.State {
		case "", "core", "frozen", "ext":
		default:
			return fmt.Errorf("ext_bridge.modules.%s: invalid state", name)
		}
	}
	if c.BridgeSecret != "" && c.BridgeSecretFile != "" {
		return errors.New("ext_bridge: bridge_secret and bridge_secret_file are mutually exclusive")
	}
	if c.WebhookSecret != "" && c.WebhookSecretFile != "" {
		return errors.New("ext_bridge: webhook_secret and webhook_secret_file are mutually exclusive")
	}
	if !c.Enabled {
		return nil
	}
	if _, err := c.TargetOrigin(); err != nil {
		return err
	}
	if !ValidInternalServiceName(c.BridgeServiceName) {
		return errors.New("ext_bridge: invalid bridge_service_name")
	}
	if c.TimeoutSec < 2 || c.TimeoutSec > 60 {
		return errors.New("ext_bridge.timeout_sec must be in [2, 60]")
	}
	if c.CircuitFailureThreshold < 1 || c.CircuitFailureThreshold > 100 {
		return errors.New("ext_bridge.circuit_failure_threshold must be in [1, 100]")
	}
	if c.CircuitOpenSec < 1 || c.CircuitOpenSec > 300 {
		return errors.New("ext_bridge.circuit_open_sec must be in [1, 300]")
	}
	if _, err := c.ReadBridgeKeys(); err != nil {
		return err
	}
	if c.ModuleState("rewards") == "ext" || c.ModuleState("shop") == "ext" || c.WebhookSecret != "" || c.WebhookSecretFile != "" {
		if !ValidInternalServiceName(c.WebhookServiceName) || c.WebhookServiceName == c.BridgeServiceName {
			return errors.New("ext_bridge: invalid or shared webhook_service_name")
		}
		_, err := c.ReadWebhookSigningKeys()
		return err
	}
	return nil
}

func (c ExtBridgeConfig) TargetOrigin() (*url.URL, error) {
	u, err := url.Parse(c.TargetBaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.TargetBaseURL, "#") {
		return nil, errors.New("ext_bridge.target_base_url must be an HTTP(S) origin without credentials, path, query or fragment")
	}
	return u, nil
}

func (c ExtBridgeConfig) ReadBridgeKeys() (ExtBridgeKeys, error) {
	return readExtBridgeKeys(c.BridgeSecret, c.BridgeSecretFile, "bridge")
}

func (c ExtBridgeConfig) ReadWebhookKeys() (ExtBridgeKeys, error) {
	return readExtBridgeKeys(c.WebhookSecret, c.WebhookSecretFile, "webhook")
}

// ReadWebhookSigningKeys also checks files reloaded after startup, so changing
// a credential file cannot silently collapse two signing directions.
func (c ExtBridgeConfig) ReadWebhookSigningKeys() (ExtBridgeKeys, error) {
	keys, err := c.ReadWebhookKeys()
	if err != nil {
		return ExtBridgeKeys{}, err
	}
	bridge, err := c.ReadBridgeKeys()
	if err != nil {
		return ExtBridgeKeys{}, err
	}
	for _, key := range []string{keys.Secret, keys.PreviousSecret} {
		if key != "" && (key == bridge.Secret || key == bridge.PreviousSecret) {
			return ExtBridgeKeys{}, errors.New("ext_bridge: webhook and bridge keys must be independent")
		}
	}
	return keys, nil
}

func readExtBridgeKeys(secret, file, purpose string) (ExtBridgeKeys, error) {
	keys := ExtBridgeKeys{Secret: secret}
	if file != "" {
		if secret != "" || !filepath.IsAbs(file) {
			return ExtBridgeKeys{}, fmt.Errorf("ext_bridge: %s_secret_file must be absolute and used alone", purpose)
		}
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			return ExtBridgeKeys{}, errors.New("ext_bridge: unreadable credentials file")
		}
		f, err := os.Open(file)
		if err != nil {
			return ExtBridgeKeys{}, errors.New("ext_bridge: unreadable credentials file")
		}
		defer func() { _ = f.Close() }()
		info, err = f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > internalServicesFileLimit {
			return ExtBridgeKeys{}, errors.New("ext_bridge: invalid credentials file size or type")
		}
		r := &io.LimitedReader{R: f, N: internalServicesFileLimit + 1}
		d := json.NewDecoder(r)
		d.DisallowUnknownFields()
		if d.Decode(&keys) != nil || !errors.Is(d.Decode(new(any)), io.EOF) || r.N == 0 {
			return ExtBridgeKeys{}, errors.New("ext_bridge: invalid credentials JSON or exceeds 64 KiB")
		}
	}
	valid := func(s string) bool { return len(s) >= 32 && strings.TrimSpace(s) != "" }
	if !valid(keys.Secret) || (keys.PreviousSecret != "" && !valid(keys.PreviousSecret)) {
		return ExtBridgeKeys{}, errors.New("ext_bridge: credentials require nonblank keys of at least 32 bytes")
	}
	return keys, nil
}
