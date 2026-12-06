package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var (
	compiledServerBinaryOnce sync.Once
	compiledServerBinaryPath string
	compiledServerBinaryErr  error
)

func buildTestServerBinary(t *testing.T) string {
	t.Helper()
	compiledServerBinaryOnce.Do(func() {
		dir, err := os.MkdirTemp("", "sub2api-phase4-bin-*")
		if err != nil {
			compiledServerBinaryErr = err
			return
		}
		out := filepath.Join(dir, "sub2api")
		cmd := exec.Command("go", "build", "-race", "-tags", "nodynamic", "-o", out, ".")
		output, err := cmd.CombinedOutput()
		if err != nil {
			compiledServerBinaryErr = &exec.Error{Name: "go build", Err: err}
			_ = os.WriteFile(filepath.Join(dir, "build.log"), output, 0o600)
			return
		}
		compiledServerBinaryPath = out
	})
	require.NoError(t, compiledServerBinaryErr)
	require.NotEmpty(t, compiledServerBinaryPath)
	return compiledServerBinaryPath
}

func runSub2APISubprocess(t *testing.T, bin, workDir string, envOverrides map[string]string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = workDir
	baseEnv := make([]string, 0, len(os.Environ())+len(envOverrides))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "CONFIG_FILE", "DATA_DIR", "SUB2API_PROCESS_MODE", "PROCESS_MODE",
			"SUB2API_WORKER_HEALTH_ADDR", "AUTO_SETUP", "SKIP_SETUP":
			continue
		default:
			baseEnv = append(baseEnv, kv)
		}
	}
	for k, v := range envOverrides {
		baseEnv = append(baseEnv, k+"="+v)
	}
	cmd.Env = baseEnv
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestProcessModeSubprocessMatrix(t *testing.T) {
	bin := buildTestServerBinary(t)

	t.Run("CLIWorkerWithSetupFailsFastNoSideEffects", func(t *testing.T) {
		dir := t.TempDir()
		out, err := runSub2APISubprocess(t, bin, dir, map[string]string{"DATA_DIR": dir}, "--mode=worker", "--setup")
		require.Error(t, err)
		require.Contains(t, out, "cannot run with --setup")
		_, statErr := os.Stat(filepath.Join(dir, "config.yaml"))
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("YAMLWorkerViaConfigFileWithSetupFailsFast", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(t.TempDir(), "custom-worker.yaml")
		require.NoError(t, os.WriteFile(cfgPath, []byte("process_mode: worker\n"), 0o600))

		out, err := runSub2APISubprocess(t, bin, dir, map[string]string{
			"DATA_DIR":    dir,
			"CONFIG_FILE": cfgPath,
		}, "--setup")
		require.Error(t, err)
		require.Contains(t, out, "cannot run with --setup")
	})

	t.Run("YAMLWorkerViaConfigFileNeverEntersSetupWizardOrAutoSetup", func(t *testing.T) {
		// Empty workDir + DATA_DIR (no ./config.yaml, no .installed) + AUTO_SETUP=true.
		// H-1: YAML process_mode: worker MUST bypass setup.NeedsSetup() and AutoSetupFromEnv() completely.
		dir := t.TempDir()
		cfgPath := filepath.Join(t.TempDir(), "worker-only.yaml")
		// Point DB at an unroutable closed port so worker proceeds past config load into init and exits quickly.
		closedLn, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		closedPort := closedLn.Addr().(*net.TCPAddr).Port
		_ = closedLn.Close()

		yamlBody := strings.Join([]string{
			"process_mode: worker",
			"run_mode: standard",
			"server:",
			"  worker_health_addr: 127.0.0.1:18089",
			"jwt:",
			"  secret: test-jwt-secret-must-be-at-least-32-bytes-long",
			"database:",
			"  host: 127.0.0.1",
			"  port: " + strings.TrimSpace(strings.Split(closedLn.Addr().String(), ":")[1]),
			"  user: postgres",
			"  password: secret",
			"  dbname: sub2api",
			"  sslmode: disable",
			"redis:",
			"  host: 127.0.0.1",
			"  port: " + strings.TrimSpace(strings.Split(closedLn.Addr().String(), ":")[1]),
			"",
		}, "\n")
		_ = closedPort
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		out, runErr := runSub2APISubprocess(t, bin, dir, map[string]string{
			"DATA_DIR":    dir,
			"CONFIG_FILE": cfgPath,
			"AUTO_SETUP":  "true",
		})
		require.Error(t, runErr)
		require.NotContains(t, out, "Auto setup mode enabled")
		require.NotContains(t, out, "First run detected, starting setup wizard")
		require.Contains(t, out, "Failed to initialize worker application")
		_, cfgErr := os.Stat(filepath.Join(dir, "config.yaml"))
		require.True(t, os.IsNotExist(cfgErr), "worker mode must never write config.yaml")
		_, lockErr := os.Stat(filepath.Join(dir, ".installed"))
		require.True(t, os.IsNotExist(lockErr), "worker mode must never write .installed")
	})

	t.Run("CLIOverridesInvalidYAMLProcessMode", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(t.TempDir(), "standby-invalid-yaml-mode.yaml")
		yamlBody := strings.Join([]string{
			"process_mode: bogus-invalid-mode",
			"run_mode: standard",
			"jwt:",
			"  secret: test-jwt-secret-must-be-at-least-32-bytes-long",
			"database:",
			"  host: 127.0.0.1",
			"  port: 5432",
			"  user: postgres",
			"  password: secret",
			"  dbname: sub2api",
			"  sslmode: disable",
			"gateway:",
			"  openai_standby:",
			"    enabled: true",
			"    account_ids: [101, 202]",
			"",
		}, "\n")
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		// CLI --mode=gateway overrides invalid YAML process_mode and succeeds on --check-openai-standby.
		out, err := runSub2APISubprocess(t, bin, dir, map[string]string{
			"DATA_DIR":    dir,
			"CONFIG_FILE": cfgPath,
		}, "--mode=gateway", "--check-openai-standby")
		require.NoError(t, err, "output: %s", out)
		require.Contains(t, out, "openai-standby-v1")

		// Without CLI override, invalid YAML process_mode fails closed immediately.
		out, err = runSub2APISubprocess(t, bin, dir, map[string]string{
			"DATA_DIR":    dir,
			"CONFIG_FILE": cfgPath,
		}, "--check-openai-standby")
		require.Error(t, err)
		require.Contains(t, out, "Invalid process mode")
	})

	t.Run("YAMLWorkerIncompatibleWithStandbyFlags", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(t.TempDir(), "worker-standby.yaml")
		require.NoError(t, os.WriteFile(cfgPath, []byte("process_mode: worker\n"), 0o600))

		out, err := runSub2APISubprocess(t, bin, dir, map[string]string{
			"DATA_DIR":    dir,
			"CONFIG_FILE": cfgPath,
		}, "--check-openai-standby")
		require.Error(t, err)
		require.Contains(t, out, "cannot run with --require-openai-standby or --check-openai-standby")
	})

	t.Run("NonLoopbackWorkerHealthAddrFailsFast", func(t *testing.T) {
		for _, addr := range []string{"0.0.0.0:18089", ":18089", "10.0.0.5:18089"} {
			dir := t.TempDir()
			cfgPath := filepath.Join(t.TempDir(), "bad-health-addr.yaml")
			yamlBody := strings.Join([]string{
				"process_mode: worker",
				"run_mode: standard",
				"server:",
				"  worker_health_addr: \"" + addr + "\"",
				"jwt:",
				"  secret: test-jwt-secret-must-be-at-least-32-bytes-long",
				"database:",
				"  host: 127.0.0.1",
				"  port: 5432",
				"  user: postgres",
				"  password: secret",
				"  dbname: sub2api",
				"  sslmode: disable",
				"",
			}, "\n")
			require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

			out, err := runSub2APISubprocess(t, bin, dir, map[string]string{
				"DATA_DIR":    dir,
				"CONFIG_FILE": cfgPath,
			})
			require.Error(t, err, "addr=%s should fail fast", addr)
			require.Contains(t, out, "loopback", "addr=%s output=%s", addr, out)
		}
	})

	t.Run("ExplicitRoleWithConfigSubdirNeverEntersSetupWizard", func(t *testing.T) {
		// H-1 regression: config exists ONLY at ./config/config.yaml (no CONFIG_FILE, no .installed, AUTO_SETUP=true).
		// Explicit --mode=gateway or SUB2API_PROCESS_MODE=gateway must preserve foundConfig=true and bypass setup.
		closedLn, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		closedPort := strings.Split(closedLn.Addr().String(), ":")[1]
		_ = closedLn.Close()

		yamlBody := strings.Join([]string{
			"run_mode: standard",
			"jwt:",
			"  secret: test-jwt-secret-must-be-at-least-32-bytes-long",
			"database:",
			"  host: 127.0.0.1",
			"  port: " + closedPort,
			"  user: postgres",
			"  password: secret",
			"  dbname: sub2api",
			"  sslmode: disable",
			"redis:",
			"  host: 127.0.0.1",
			"  port: " + closedPort,
			"",
		}, "\n")

		for _, tc := range []struct {
			name string
			env  map[string]string
			args []string
		}{
			{
				name: "cli_flag",
				env:  map[string]string{"AUTO_SETUP": "true"},
				args: []string{"--mode=gateway"},
			},
			{
				name: "env_var",
				env:  map[string]string{"AUTO_SETUP": "true", "SUB2API_PROCESS_MODE": "gateway"},
				args: nil,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				cfgDir := filepath.Join(dir, "config")
				require.NoError(t, os.MkdirAll(cfgDir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "config.yaml"), []byte(yamlBody), 0o600))

				env := map[string]string{"DATA_DIR": dir}
				for k, v := range tc.env {
					env[k] = v
				}
				out, runErr := runSub2APISubprocess(t, bin, dir, env, tc.args...)
				require.Error(t, runErr)
				require.NotContains(t, out, "Auto setup mode enabled")
				require.NotContains(t, out, "First run detected, starting setup wizard")
				require.Contains(t, out, "Failed to initialize application")
				_, rootCfgErr := os.Stat(filepath.Join(dir, "config.yaml"))
				require.True(t, os.IsNotExist(rootCfgErr))
				_, lockErr := os.Stat(filepath.Join(dir, ".installed"))
				require.True(t, os.IsNotExist(lockErr))
			})
		}
	})

	t.Run("InvalidEnvAndEmptyModeFlagFailFast", func(t *testing.T) {
		dir := t.TempDir()
		out, err := runSub2APISubprocess(t, bin, dir, map[string]string{
			"SUB2API_PROCESS_MODE": "bogus",
		})
		require.Error(t, err)
		require.Contains(t, out, "Invalid process mode")

		out, err = runSub2APISubprocess(t, bin, dir, nil, "--mode=")
		require.Error(t, err)
		require.Contains(t, out, "Invalid process mode")
	})
}
