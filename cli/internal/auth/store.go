package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultProfile = "default"
	DefaultClient  = "sub2_cli"
	CLIResourceURN = "urn:sub2api:cli:v1"
)

var (
	ErrNotLoggedIn = errors.New("not logged in; run `sub2 login` first")
)

// ProfileCredentials stores rotating OAuth tokens for a single named CLI profile.
// Secrets are kept strictly in local 0600 storage and must never be printed by CLI output.
type ProfileCredentials struct {
	BaseURL         string    `json:"base_url"`
	ClientID        string    `json:"client_id"`
	Resource        string    `json:"resource"`
	DeviceName      string    `json:"device_name,omitempty"`
	AccessToken     string    `json:"access_token"`
	RefreshToken    string    `json:"refresh_token"`
	AccessExpiresAt time.Time `json:"access_expires_at"`
	Scopes          []string  `json:"scopes"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// IsAccessValid reports whether the access token has more than leeway remaining.
func (c ProfileCredentials) IsAccessValid(now time.Time, leeway time.Duration) bool {
	return strings.TrimSpace(c.AccessToken) != "" && c.AccessExpiresAt.After(now.Add(leeway))
}

type credentialsFile struct {
	Version  int                           `json:"version"`
	Profiles map[string]ProfileCredentials `json:"profiles"`
}

// Store persists CLI credentials with 0600 permissions and cross-process locking.
type Store struct {
	path string
	mu   sync.Mutex
}

// DefaultStorePath resolves $SUB2_CONFIG_DIR/credentials.json or ~/.config/sub2/credentials.json.
func DefaultStorePath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("SUB2_CONFIG_DIR")); custom != "" {
		return filepath.Join(custom, "credentials.json"), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", fmt.Errorf("resolve config directory: %w", homeErr)
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, "sub2", "credentials.json"), nil
}

// NewStore creates a credential store backed by path.
func NewStore(path string) *Store {
	return &Store{path: path}
}

// Path returns the credentials file path.
func (s *Store) Path() string {
	return s.path
}

// WithLock acquires both an in-process mutex and an OS advisory file lock to
// serialize token refreshes across concurrent CLI invocations.
func (s *Store) WithLock(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	lockPath := s.path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open lock file: %w", err)
	}
	defer func() { _ = f.Close() }()

	if err := lockFile(f); err != nil {
		return err
	}
	defer func() { _ = unlockFile(f) }()

	return fn()
}

// Load reads the named profile without acquiring the cross-process lock.
func (s *Store) Load(profile string) (ProfileCredentials, error) {
	profile = normalizeProfile(profile)
	cf, err := s.readFile()
	if err != nil {
		return ProfileCredentials{}, err
	}
	creds, ok := cf.Profiles[profile]
	if !ok || strings.TrimSpace(creds.BaseURL) == "" {
		return ProfileCredentials{}, ErrNotLoggedIn
	}
	return creds, nil
}

// Save atomically persists the named profile with 0600 file permissions.
// Callers performing read-modify-write sequences should run inside WithLock.
func (s *Store) Save(profile string, creds ProfileCredentials) error {
	profile = normalizeProfile(profile)
	cf, err := s.readFile()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if cf.Profiles == nil {
		cf.Version = 1
		cf.Profiles = make(map[string]ProfileCredentials)
	}
	creds.UpdatedAt = time.Now().UTC()
	cf.Profiles[profile] = creds
	return s.writeFileAtomic(cf)
}

// Delete removes the named profile from local storage.
func (s *Store) Delete(profile string) error {
	profile = normalizeProfile(profile)
	cf, err := s.readFile()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	delete(cf.Profiles, profile)
	return s.writeFileAtomic(cf)
}

func (s *Store) readFile() (credentialsFile, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return credentialsFile{Version: 1, Profiles: map[string]ProfileCredentials{}}, os.ErrNotExist
		}
		return credentialsFile{}, fmt.Errorf("read credentials file: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return credentialsFile{Version: 1, Profiles: map[string]ProfileCredentials{}}, nil
	}
	var cf credentialsFile
	if err := json.Unmarshal(raw, &cf); err != nil {
		return credentialsFile{}, fmt.Errorf("parse credentials file: %w", err)
	}
	if cf.Profiles == nil {
		cf.Profiles = map[string]ProfileCredentials{}
	}
	return cf, nil
}

func (s *Store) writeFileAtomic(cf credentialsFile) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	encoded, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal credentials: %w", err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp credentials file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp credentials file: %w", err)
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp credentials file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp credentials file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp credentials file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace credentials file: %w", err)
	}
	cleanup = false
	return nil
}

func normalizeProfile(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return DefaultProfile
	}
	return trimmed
}
