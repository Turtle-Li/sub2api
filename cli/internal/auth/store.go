package auth

import (
	"context"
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
	DefaultProfile        = "default"
	DefaultClient         = "ttapi_cli"
	LegacyTTAIClient      = "ttai_cli"
	LegacyClient          = "sub2_cli"
	CLIResourceURN        = "urn:ttapi:cli:v1"
	LegacyTTAIResourceURN = "urn:ttai:cli:v1"
	LegacyCLIResourceURN  = "urn:sub2api:cli:v1"
)

func IsSupportedClientID(id string) bool {
	return id == DefaultClient || id == LegacyTTAIClient || id == LegacyClient
}

func IsSupportedResourceURN(res string) bool {
	return res == CLIResourceURN || res == LegacyTTAIResourceURN || res == LegacyCLIResourceURN
}

// DisplayClientID hides legacy upstream identifiers from user/agent-facing JSON status output.
func DisplayClientID(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" || trimmed == LegacyTTAIClient || trimmed == LegacyClient {
		return DefaultClient
	}
	return trimmed
}

// DefaultBaseURLFromEnv reads TTAPI_BASE_URL first, silently falling back to legacy TTAI_BASE_URL and SUB2_BASE_URL.
func DefaultBaseURLFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("TTAPI_BASE_URL")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("TTAI_BASE_URL")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("SUB2_BASE_URL"))
}

var (
	ErrNotLoggedIn      = errors.New("not logged in; run `ttapi login` first")
	ErrNoPendingLogin   = errors.New("no pending device login found; run `ttapi login --device --no-wait` first")
	ErrUnsafeStorage    = errors.New("unsafe credential storage permissions or symlink detected")
	ErrRefreshUncertain = errors.New("previous token refresh outcome was uncertain; run `ttapi login` again to re-authenticate safely")
	ErrProfileChanged   = errors.New("profile credentials changed by another login; refusing to retry request on a different session or server")
	ErrLoginConflict    = errors.New("profile state changed concurrently while starting device login; inspect `ttapi auth status` and retry if needed")
)

// ProfileCredentials stores rotating OAuth tokens for a single named CLI profile.
// Secrets are kept strictly in local 0600 storage and must never be printed by CLI output.
type ProfileCredentials struct {
	BaseURL             string    `json:"base_url"`
	ClientID            string    `json:"client_id"`
	Resource            string    `json:"resource"`
	DeviceName          string    `json:"device_name,omitempty"`
	AccessToken         string    `json:"access_token"`
	RefreshToken        string    `json:"refresh_token"`
	AccessExpiresAt     time.Time `json:"access_expires_at"`
	Scopes              []string  `json:"scopes"`
	UpdatedAt           time.Time `json:"updated_at"`
	SessionID           string    `json:"session_id,omitempty"`
	CompletedLoginID    string    `json:"completed_login_id,omitempty"`
	RefreshInFlight     bool      `json:"refresh_in_flight,omitempty"`
	RefreshUncertain    bool      `json:"refresh_uncertain,omitempty"`
	RefreshStartedAt    time.Time `json:"refresh_started_at,omitempty"`
	RefreshAttemptID    string    `json:"refresh_attempt_id,omitempty"`
	RefreshAttemptCount int       `json:"refresh_attempt_count,omitempty"`
}

// IsAccessValid reports whether the access token has more than leeway remaining.
func (c ProfileCredentials) IsAccessValid(now time.Time, leeway time.Duration) bool {
	return strings.TrimSpace(c.AccessToken) != "" && c.AccessExpiresAt.After(now.Add(leeway))
}

// PendingDeviceLogin persists an in-flight RFC 8628 device login in device-pending.json (0600).
// DeviceCode is a secret and must never be emitted to stdout, stderr, or JSON envelopes.
type PendingDeviceLogin struct {
	LoginID                string    `json:"login_id"`
	BaseURL                string    `json:"base_url"`
	TokenEndpoint          string    `json:"token_endpoint"`
	ClientID               string    `json:"client_id"`
	Resource               string    `json:"resource"`
	DeviceName             string    `json:"device_name,omitempty"`
	RequestedScopes        []string  `json:"requested_scopes"`
	DeviceCode             string    `json:"device_code"`
	UserCode               string    `json:"user_code"`
	VerificationURI        string    `json:"verification_uri"`
	CreatedAt              time.Time `json:"created_at"`
	ExpiresAt              time.Time `json:"expires_at"`
	IntervalSeconds        int64     `json:"interval_seconds"`
	NextPollAt             time.Time `json:"next_poll_at"`
	PreviousHadCredentials bool      `json:"previous_had_credentials"`
	PreviousUpdatedAt      time.Time `json:"previous_updated_at,omitempty"`
	PreviousSessionID      string    `json:"previous_session_id,omitempty"`
}

type credentialsFile struct {
	Version  int                           `json:"version"`
	Profiles map[string]ProfileCredentials `json:"profiles"`
}

type pendingDeviceFile struct {
	Version     int                           `json:"version"`
	Profiles    map[string]PendingDeviceLogin `json:"profiles"`
	Generations map[string]int64              `json:"generations,omitempty"`
}

// Store persists CLI credentials with 0600 permissions and cross-process locking.
type Store struct {
	path string
	mu   sync.Mutex
}

// DefaultStorePath resolves $TTAPI_CONFIG_DIR/credentials.json or ~/.config/ttapi/credentials.json
// (silently honoring legacy TTAI_CONFIG_DIR and SUB2_CONFIG_DIR when TTAPI_CONFIG_DIR is unset).
func DefaultStorePath() (string, error) {
	for _, envKey := range []string{"TTAPI_CONFIG_DIR", "TTAI_CONFIG_DIR", "SUB2_CONFIG_DIR"} {
		if custom := strings.TrimSpace(os.Getenv(envKey)); custom != "" {
			if !filepath.IsAbs(custom) {
				return "", fmt.Errorf("TTAPI_CONFIG_DIR must be an absolute path (got %q)", custom)
			}
			return filepath.Join(filepath.Clean(custom), "credentials.json"), nil
		}
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil || strings.TrimSpace(home) == "" {
			return "", fmt.Errorf("resolve config directory (HOME/XDG_CONFIG_HOME unset; set TTAPI_CONFIG_DIR to an absolute writable path): %w", err)
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, "ttapi", "credentials.json"), nil
}

// NewStore creates a credential store backed by path.
func NewStore(path string) *Store {
	return &Store{path: path}
}

// Path returns the credentials file path.
func (s *Store) Path() string {
	return s.path
}

// PendingPath returns the sibling device-pending.json path.
func (s *Store) PendingPath() string {
	return filepath.Join(filepath.Dir(s.path), "device-pending.json")
}

// WithLock acquires both an in-process mutex and an OS advisory file lock to
// serialize token refreshes across concurrent CLI invocations.
func (s *Store) WithLock(fn func() error) error {
	return s.WithLockContext(context.Background(), fn)
}

// WithLockContext acquires the credential store lock with context cancellation and timeout.
func (s *Store) WithLockContext(ctx context.Context, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(s.path)
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	lockPath := s.path + ".lock"
	if err := rejectSymlink(lockPath); err != nil {
		return err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open lock file: %w", err)
	}
	defer func() { _ = f.Close() }()
	if info, statErr := f.Stat(); statErr == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: lock path %s is not a regular file", ErrUnsafeStorage, lockPath)
		}
		if ownerErr := checkUnixOwnerAndMode(lockPath, info, false); ownerErr != nil {
			return fmt.Errorf("%w: %v", ErrUnsafeStorage, ownerErr)
		}
	}

	if err := lockFileContext(ctx, f); err != nil {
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
		if errors.Is(err, os.ErrNotExist) {
			return ProfileCredentials{}, ErrNotLoggedIn
		}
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
	return writeJSONAtomic(s.path, cf)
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
	return writeJSONAtomic(s.path, cf)
}

// LoadPending reads an active pending device login for profile.
func (s *Store) LoadPending(profile string) (PendingDeviceLogin, error) {
	profile = normalizeProfile(profile)
	pf, err := s.readPendingFile()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PendingDeviceLogin{}, ErrNoPendingLogin
		}
		return PendingDeviceLogin{}, err
	}
	rec, ok := pf.Profiles[profile]
	if !ok || strings.TrimSpace(rec.DeviceCode) == "" {
		return PendingDeviceLogin{}, ErrNoPendingLogin
	}
	return rec, nil
}

// ProfileGeneration returns the monotonic state generation counter for profile.
func (s *Store) ProfileGeneration(profile string) (int64, error) {
	profile = normalizeProfile(profile)
	pf, err := s.readPendingFile()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	return pf.Generations[profile], nil
}

// BumpProfileGeneration increments the state generation for profile so any
// in-flight concurrent login started earlier detects the change via CAS.
func (s *Store) BumpProfileGeneration(profile string) error {
	profile = normalizeProfile(profile)
	pf, err := s.readPendingFile()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if pf.Profiles == nil {
		pf.Version = 1
		pf.Profiles = make(map[string]PendingDeviceLogin)
	}
	if pf.Generations == nil {
		pf.Generations = make(map[string]int64)
	}
	pf.Generations[profile]++
	return writeJSONAtomic(s.PendingPath(), pf)
}

// SavePending atomically persists a pending device login in device-pending.json (0600)
// and advances the profile generation counter.
func (s *Store) SavePending(profile string, pending PendingDeviceLogin) error {
	profile = normalizeProfile(profile)
	pf, err := s.readPendingFile()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if pf.Profiles == nil {
		pf.Version = 1
		pf.Profiles = make(map[string]PendingDeviceLogin)
	}
	if pf.Generations == nil {
		pf.Generations = make(map[string]int64)
	}
	pf.Profiles[profile] = pending
	pf.Generations[profile]++
	return writeJSONAtomic(s.PendingPath(), pf)
}

// DeletePending removes a pending device login for profile and advances its generation.
func (s *Store) DeletePending(profile string) error {
	profile = normalizeProfile(profile)
	pf, err := s.readPendingFile()
	if errors.Is(err, os.ErrNotExist) {
		// Still advance generation so an in-flight concurrent start sees cancellation/logout.
		return s.BumpProfileGeneration(profile)
	}
	if err != nil {
		return err
	}
	if pf.Generations == nil {
		pf.Generations = make(map[string]int64)
	}
	delete(pf.Profiles, profile)
	pf.Generations[profile]++
	return writeJSONAtomic(s.PendingPath(), pf)
}

func (s *Store) legacySiblingPaths(filename string) []string {
	dir := filepath.Dir(s.path)
	parent := filepath.Dir(dir)
	switch filepath.Base(dir) {
	case "ttapi":
		return []string{
			filepath.Join(parent, "ttai", filename),
			filepath.Join(parent, "sub2", filename),
		}
	case "ttai":
		return []string{filepath.Join(parent, "sub2", filename)}
	default:
		return nil
	}
}

// CleanupLegacyProfile is best-effort after committing fresh credentials. Never
// use Load/Delete here: fallback could read a different sibling during cleanup.
func (s *Store) CleanupLegacyProfile(profile string) {
	if filepath.Base(s.path) != "credentials.json" {
		return
	}
	profile = normalizeProfile(profile)
	for _, path := range s.legacySiblingPaths("credentials.json") {
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_ = NewStore(path).WithLockContext(ctx, func() error {
			raw, err := readPrivateFile(path)
			if err != nil {
				return err
			}
			// Preserve fields belonging to other profiles, even from newer clients.
			var file, profiles map[string]json.RawMessage
			if err := json.Unmarshal(raw, &file); err != nil {
				return err
			}
			if err := json.Unmarshal(file["profiles"], &profiles); err != nil {
				return err
			}
			if _, ok := profiles[profile]; !ok {
				return nil
			}
			delete(profiles, profile)
			file["profiles"], err = json.Marshal(profiles)
			if err != nil {
				return err
			}
			return writeJSONAtomic(path, file)
		})
		cancel()
	}
}

func (s *Store) readFile() (credentialsFile, error) {
	raw, err := readPrivateFile(s.path)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		for _, legacy := range s.legacySiblingPaths(filepath.Base(s.path)) {
			if legacyRaw, legacyErr := readPrivateFile(legacy); legacyErr == nil {
				raw, err = legacyRaw, nil
				break
			}
		}
	}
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

func (s *Store) readPendingFile() (pendingDeviceFile, error) {
	raw, err := readPrivateFile(s.PendingPath())
	if err != nil && errors.Is(err, os.ErrNotExist) {
		for _, legacy := range s.legacySiblingPaths("device-pending.json") {
			if legacyRaw, legacyErr := readPrivateFile(legacy); legacyErr == nil {
				raw, err = legacyRaw, nil
				break
			}
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return pendingDeviceFile{Version: 1, Profiles: map[string]PendingDeviceLogin{}}, os.ErrNotExist
		}
		return pendingDeviceFile{}, fmt.Errorf("read pending device login file: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return pendingDeviceFile{Version: 1, Profiles: map[string]PendingDeviceLogin{}}, nil
	}
	var pf pendingDeviceFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return pendingDeviceFile{}, fmt.Errorf("parse pending device login file: %w", err)
	}
	if pf.Profiles == nil {
		pf.Profiles = map[string]PendingDeviceLogin{}
	}
	return pf, nil
}

func rejectSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink", ErrUnsafeStorage, path)
	}
	return nil
}

func ensurePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
			return fmt.Errorf("create config directory: %w", mkErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect config directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: config directory %s must be a real directory", ErrUnsafeStorage, dir)
	}
	if err := checkUnixOwnerAndMode(dir, info, true); err != nil {
		return fmt.Errorf("%w: %v", ErrUnsafeStorage, err)
	}
	return nil
}

func readPrivateFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s must be a regular file", ErrUnsafeStorage, path)
	}
	if err := checkUnixOwnerAndMode(path, info, false); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsafeStorage, err)
	}
	return os.ReadFile(path)
}

func writeJSONAtomic(path string, value any) error {
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	if err := rejectSymlink(path); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal storage file: %w", err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".ttapi-store-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp storage file: %w", err)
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
		return fmt.Errorf("chmod temp storage file: %w", err)
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp storage file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp storage file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp storage file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace storage file: %w", err)
	}
	_ = syncDir(dir)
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
