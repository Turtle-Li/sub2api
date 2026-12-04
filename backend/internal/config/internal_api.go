package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const internalServicesFileLimit = 64 << 10

var (
	internalServiceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,63}$`)
	internalScopeName   = regexp.MustCompile(`^(\*|[a-z0-9_]+:[a-z0-9_]+)$`)
)

type InternalAPIConfig struct {
	Enabled                           bool                                 `mapstructure:"enabled"`
	ServicesFile                      string                               `mapstructure:"services_file"`
	MaxTimestampSkewSec               int                                  `mapstructure:"max_timestamp_skew_sec"`
	NonceTTLSec                       int                                  `mapstructure:"nonce_ttl_sec"`
	AllowedCIDRs                      []string                             `mapstructure:"allowed_cidrs"`
	IntrospectRevokeOnBindingMismatch bool                                 `mapstructure:"introspect_revoke_on_binding_mismatch"`
	Services                          map[string]InternalServiceCredential `mapstructure:"services"`
}

type InternalServiceCredential struct {
	Secret         string   `mapstructure:"secret" json:"secret"`
	PreviousSecret string   `mapstructure:"previous_secret" json:"previous_secret"`
	Scopes         []string `mapstructure:"scopes" json:"scopes"`
	Enabled        *bool    `mapstructure:"enabled" json:"enabled"`
}

func ValidInternalServiceName(name string) bool { return internalServiceName.MatchString(name) }

func (c InternalAPIConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.MaxTimestampSkewSec < 5 || c.MaxTimestampSkewSec > 300 {
		return errors.New("internal_api.max_timestamp_skew_sec must be in [5, 300]")
	}
	if c.NonceTTLSec < 2*c.MaxTimestampSkewSec {
		return errors.New("internal_api.nonce_ttl_sec must be at least twice max_timestamp_skew_sec")
	}
	if _, err := c.ParseAllowedCIDRs(); err != nil {
		return err
	}
	_, err := c.ReadInternalCredentials()
	return err
}

func (c InternalAPIConfig) ParseAllowedCIDRs() ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(c.AllowedCIDRs))
	for _, value := range c.AllowedCIDRs {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, fmt.Errorf("internal_api.allowed_cidrs: %w", err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

// ReadInternalCredentials validates a complete snapshot, re-reading an on-disk source on every call.
// Operators should atomically replace a regular, privately readable file to rotate keys.
func (c InternalAPIConfig) ReadInternalCredentials() (map[string]InternalServiceCredential, error) {
	services := c.Services
	if c.ServicesFile != "" {
		if services != nil || !filepath.IsAbs(c.ServicesFile) {
			return nil, errors.New("internal_api.services_file must be absolute and cannot be combined with internal_api.services")
		}
		var err error
		services, err = readInternalCredentialFile(c.ServicesFile)
		if err != nil {
			return nil, err
		}
	}
	if err := validateInternalCredentials(services); err != nil {
		return nil, err
	}
	return services, nil
}

func readInternalCredentialFile(path string) (map[string]InternalServiceCredential, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("internal_api.services_file must be a readable regular file")
	}
	// The path is set by the operator, never by the request.
	file, err := os.Open(path) // #nosec G304 -- operator-configured credential source
	if err != nil {
		return nil, fmt.Errorf("open internal_api.services_file: %w", err)
	}
	defer func() { _ = file.Close() }()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("internal_api.services_file must be a readable regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, internalServicesFileLimit+1))
	if err != nil || len(raw) > internalServicesFileLimit {
		return nil, errors.New("internal_api.services_file is unreadable or exceeds 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var services map[string]InternalServiceCredential
	if err := decoder.Decode(&services); err != nil {
		return nil, errors.New("internal_api.services_file is not a valid credential JSON object")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("internal_api.services_file has trailing data")
	}
	return services, nil
}

func validateInternalCredentials(services map[string]InternalServiceCredential) error {
	anyEnabled := false
	for name, credential := range services {
		if !ValidInternalServiceName(name) {
			return errors.New("internal_api.services contains an invalid service name")
		}
		if credential.Enabled == nil {
			return fmt.Errorf("internal_api.services[%s].enabled is required", name)
		}
		if !*credential.Enabled {
			continue
		}
		anyEnabled = true
		if len(credential.Secret) < 32 || strings.TrimSpace(credential.Secret) == "" ||
			(credential.PreviousSecret != "" && (len(credential.PreviousSecret) < 32 || strings.TrimSpace(credential.PreviousSecret) == "")) {
			return fmt.Errorf("internal_api.services[%s] requires nonblank keys of at least 32 bytes", name)
		}
		if len(credential.Scopes) == 0 {
			return fmt.Errorf("internal_api.services[%s].scopes is required", name)
		}
		for _, scope := range credential.Scopes {
			if !internalScopeName.MatchString(scope) {
				return fmt.Errorf("internal_api.services[%s] has an invalid scope", name)
			}
		}
	}
	if !anyEnabled {
		return errors.New("internal_api requires at least one enabled service")
	}
	return nil
}
