package config

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/spf13/viper"
)

// ProcessMode controls which runtime responsibilities a sub2api process owns.
// It is deliberately orthogonal to runtimegate's deployment slot state
// (active/standby) and HealthService's HTTP traffic admission gate.
type ProcessMode string

const (
	ProcessModeAll     ProcessMode = "all"
	ProcessModeGateway ProcessMode = "gateway"
	ProcessModeWorker  ProcessMode = "worker"

	ProcessModeEnv          = "SUB2API_PROCESS_MODE"
	WorkerHealthAddrEnv     = "SUB2API_WORKER_HEALTH_ADDR"
	DefaultWorkerHealthAddr = "127.0.0.1:18089"
)

// ProcessModeOverride captures explicit CLI flag and environment overrides
// before config loading or any setup/bootstrap side effects run.
type ProcessModeOverride struct {
	FlagSet bool
	FlagVal string
	EnvSet  bool
	EnvVal  string
}

// ParseProcessMode parses raw mode text. Empty text defaults to "all".
// Any unrecognized non-empty value fails closed with an error.
func ParseProcessMode(raw string) (ProcessMode, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "" {
		return ProcessModeAll, nil
	}
	switch ProcessMode(normalized) {
	case ProcessModeAll, ProcessModeGateway, ProcessModeWorker:
		return ProcessMode(normalized), nil
	default:
		return "", fmt.Errorf("invalid process mode %q: expected one of all, gateway, worker", raw)
	}
}

// ResolveProcessMode resolves the effective mode with strict precedence:
// CLI flag > SUB2API_PROCESS_MODE env > config file process_mode > "all".
// When an explicit layer is set (including empty flag value when flagSet is true),
// invalid values fail fast rather than silently falling back.
func ResolveProcessMode(flagSet bool, flagVal string, envSet bool, envVal string, cfgVal string) (ProcessMode, error) {
	if flagSet {
		if strings.TrimSpace(flagVal) == "" {
			return "", errors.New("invalid --mode flag: value cannot be empty; expected one of all, gateway, worker")
		}
		return ParseProcessMode(flagVal)
	}
	if envSet {
		if strings.TrimSpace(envVal) == "" {
			return "", fmt.Errorf("invalid %s: value cannot be empty; expected one of all, gateway, worker", ProcessModeEnv)
		}
		return ParseProcessMode(envVal)
	}
	return ParseProcessMode(cfgVal)
}

// PeekConfiguredProcessMode reads only the raw process_mode field from the same
// config file source used by LoadForBootstrap (honoring CONFIG_FILE and search
// paths), with zero side effects (no global viper mutation, no secret generation,
// no DB/file writes, and no full config validation).
func PeekConfiguredProcessMode() (string, bool, error) {
	v := viper.New()
	v.SetConfigName("config")
	v.SetConfigType("yaml")
	configureConfigSource(v.SetConfigFile, v.AddConfigPath)
	if err := v.ReadInConfig(); err != nil {
		if _, notFound := err.(viper.ConfigFileNotFoundError); notFound {
			return "", false, nil
		}
		return "", false, fmt.Errorf("peek config file: %w", err)
	}
	if !v.IsSet("process_mode") {
		return "", true, nil
	}
	return strings.TrimSpace(v.GetString("process_mode")), true, nil
}

// ResolveProcessModeEarly resolves the single authoritative ProcessMode BEFORE
// setup wizard, auto-setup, standby guards, or bootstrap secret generation run.
// Strict precedence: CLI --mode > SUB2API_PROCESS_MODE > config YAML process_mode > all.
// Config file presence (foundConfig) is always probed independently of CLI/env
// overrides so explicit role flags never misclassify an existing ./config/config.yaml
// deployment as first-run setup (H-1).
func ResolveProcessModeEarly(override ProcessModeOverride) (ProcessMode, bool, error) {
	cfgVal, foundConfig, peekErr := PeekConfiguredProcessMode()
	if override.FlagSet {
		mode, err := ResolveProcessMode(true, override.FlagVal, false, "", "")
		return mode, foundConfig || peekErr != nil, err
	}
	if override.EnvSet {
		mode, err := ResolveProcessMode(false, "", true, override.EnvVal, "")
		return mode, foundConfig || peekErr != nil, err
	}
	if peekErr != nil {
		return "", false, peekErr
	}
	mode, err := ParseProcessMode(cfgVal)
	return mode, foundConfig, err
}

// ValidateProcessModeOptions validates mode combinations with CLI flags and config.
func ValidateProcessModeOptions(mode ProcessMode, cfg *Config, setupFlag, requireStandby, checkStandby bool) error {
	parsed, err := ParseProcessMode(string(mode))
	if err != nil {
		return err
	}
	if parsed == ProcessModeWorker {
		if setupFlag {
			return errors.New("process mode worker cannot run with --setup")
		}
		if requireStandby || checkStandby {
			return errors.New("process mode worker cannot run with --require-openai-standby or --check-openai-standby")
		}
		if cfg != nil && cfg.Gateway.OpenAIStandby.Enabled {
			return errors.New("process mode worker is incompatible with gateway.openai_standby.enabled")
		}
	}
	if cfg != nil {
		if err := validateWorkerHealthAddr(parsed, cfg.Server.WorkerHealthAddr); err != nil {
			return err
		}
	}
	return nil
}

// validateWorkerHealthAddr enforces that the worker probe listener stays strictly
// loopback-only in WP4-1 so unauthenticated /internal/livez and /internal/readyz
// cannot be exposed on wildcard or public interfaces (H-2).
func validateWorkerHealthAddr(mode ProcessMode, rawAddr string) error {
	addr := strings.TrimSpace(rawAddr)
	if addr == "" {
		if mode == ProcessModeWorker {
			return errors.New("server.worker_health_addr is required in worker mode")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || strings.TrimSpace(port) == "" {
		return fmt.Errorf("invalid server.worker_health_addr %q: expected loopback host:port", rawAddr)
	}
	if !isLoopbackListenHost(host) {
		return fmt.Errorf("invalid server.worker_health_addr %q: host must be a loopback address (127.0.0.1, ::1, or localhost)", rawAddr)
	}
	return nil
}

func isLoopbackListenHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" {
		// Reject wildcard ":18089" which binds all interfaces.
		return false
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && ip.IsLoopback()
}

// ValidateProcessModeConfig validates Config.ProcessMode and related worker fields.
func (c *Config) ValidateProcessModeConfig() error {
	if c == nil {
		return nil
	}
	mode, err := ParseProcessMode(c.ProcessMode)
	if err != nil {
		return err
	}
	return ValidateProcessModeOptions(mode, c, false, false, false)
}

// EffectiveProcessMode returns the normalized ProcessMode (defaulting to all).
func (c *Config) EffectiveProcessMode() ProcessMode {
	if c == nil {
		return ProcessModeAll
	}
	mode, err := ParseProcessMode(c.ProcessMode)
	if err != nil {
		return ProcessModeAll
	}
	return mode
}

// RunsGateway reports whether this process serves HTTP/WS gateway traffic.
func (c *Config) RunsGateway() bool {
	return c.EffectiveProcessMode() != ProcessModeWorker
}

// RunsMigratedSharedWorkers reports whether this process owns WP4-1 migrated
// shared background maintenance workers ("all" and "worker").
// This controls job ownership only; it never mutates runtimegate.processActive.
func (c *Config) RunsMigratedSharedWorkers() bool {
	mode := c.EffectiveProcessMode()
	return mode == ProcessModeAll || mode == ProcessModeWorker
}

// IsWorkerOnly reports whether this process runs strictly in worker mode.
func (c *Config) IsWorkerOnly() bool {
	return c.EffectiveProcessMode() == ProcessModeWorker
}

// EffectiveWorkerHealthAddr returns the configured internal health listen address
// for worker mode, falling back to DefaultWorkerHealthAddr.
func (c *Config) EffectiveWorkerHealthAddr() string {
	if c == nil {
		return DefaultWorkerHealthAddr
	}
	if addr := strings.TrimSpace(c.Server.WorkerHealthAddr); addr != "" {
		return addr
	}
	return DefaultWorkerHealthAddr
}
