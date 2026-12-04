package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInternalAPIConfigValidation(t *testing.T) {
	enabled := true
	credential := InternalServiceCredential{Enabled: &enabled, Secret: strings.Repeat("s", 32), Scopes: []string{"auth:introspect"}}
	for _, tt := range []struct {
		name   string
		change func(*InternalAPIConfig)
		want   string
	}{
		{"valid", func(*InternalAPIConfig) {}, ""},
		{"disabled", func(c *InternalAPIConfig) { c.Enabled = false; c.Services = nil }, ""},
		{"invalid cidr", func(c *InternalAPIConfig) { c.AllowedCIDRs = []string{"not-a-cidr"} }, "allowed_cidrs"},
		{"short ttl", func(c *InternalAPIConfig) { c.NonceTTLSec = 119 }, "nonce_ttl_sec"},
		{"bad skew", func(c *InternalAPIConfig) { c.MaxTimestampSkewSec = 301 }, "max_timestamp_skew_sec"},
		{"missing enabled", func(c *InternalAPIConfig) { x := credential; x.Enabled = nil; c.Services["sub2-ext"] = x }, "enabled is required"},
		{"bad scope", func(c *InternalAPIConfig) { x := credential; x.Scopes = []string{"auth:*"}; c.Services["sub2-ext"] = x }, "invalid scope"},
		{"weak previous", func(c *InternalAPIConfig) { x := credential; x.PreviousSecret = "short"; c.Services["sub2-ext"] = x }, "at least 32 bytes"},
		{"blank secret", func(c *InternalAPIConfig) {
			x := credential
			x.Secret = strings.Repeat(" ", 32)
			c.Services["sub2-ext"] = x
		}, "nonblank"},
		{"conflicting sources", func(c *InternalAPIConfig) { c.ServicesFile = filepath.Join(t.TempDir(), "services.json") }, "cannot be combined"},
		{"relative file", func(c *InternalAPIConfig) { c.Services = nil; c.ServicesFile = "services.json" }, "must be absolute"},
		{"bad name", func(c *InternalAPIConfig) { c.Services["A"] = credential }, "invalid service name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := InternalAPIConfig{Enabled: true, MaxTimestampSkewSec: 60, NonceTTLSec: 120, Services: map[string]InternalServiceCredential{"sub2-ext": credential}}
			tt.change(&cfg)
			before, err := json.Marshal(cfg)
			require.NoError(t, err)
			err = cfg.Validate()
			if tt.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.want)
			}
			after, err := json.Marshal(cfg)
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}

func TestInternalAPIEnvAndAtomicRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds.json")
	write := func(payload string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path+".tmp", []byte(payload), 0600))
		require.NoError(t, os.Rename(path+".tmp", path))
	}
	before := strings.Repeat("a", 32)
	after := strings.Repeat("b", 32)
	write(`{"sub2-ext":{"enabled":true,"secret":"` + before + `","scopes":["auth:introspect"]}}`)
	t.Setenv("JWT_SECRET", strings.Repeat("aA09", 12))
	t.Setenv("INTERNAL_API_ENABLED", "true")
	t.Setenv("INTERNAL_API_SERVICES_FILE", path)
	t.Setenv("INTERNAL_API_ALLOWED_CIDRS", "10.0.0.0/8,fd00::/8")
	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.InternalAPI.Enabled)
	require.False(t, cfg.InternalAPI.IntrospectRevokeOnBindingMismatch)
	require.Equal(t, path, cfg.InternalAPI.ServicesFile)
	require.Equal(t, []string{"10.0.0.0/8", "fd00::/8"}, cfg.InternalAPI.AllowedCIDRs)
	require.Equal(t, 60, cfg.InternalAPI.MaxTimestampSkewSec)
	require.Equal(t, 120, cfg.InternalAPI.NonceTTLSec)
	write(`{"sub2-ext":{"enabled":true,"secret":"` + after + `","previous_secret":"` + before + `","scopes":["*"]}}`)
	got, err := cfg.InternalAPI.ReadInternalCredentials()
	require.NoError(t, err)
	require.Equal(t, after, got["sub2-ext"].Secret)
	require.Equal(t, before, got["sub2-ext"].PreviousSecret)
	for _, payload := range []string{`{`, `{}` + strings.Repeat(" ", internalServicesFileLimit), `{}` + `{}`,
		`{"sub2-ext":{"enabled":true,"secret":"` + after + `","scopes":["*"],"typo":true}}`,
		`{"sub2-ext":{"secret":"` + after + `","scopes":["*"]}}`} {
		write(payload)
		got, err = cfg.InternalAPI.ReadInternalCredentials()
		require.Error(t, err)
		require.Nil(t, got)
	}
	require.NoError(t, os.Remove(path))
	require.Error(t, cfg.InternalAPI.Validate())
}
