package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	DeviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"
)

var (
	ErrDeviceFlowUnsupported = errors.New("server does not support device authorization flow (upgrade server or run `ttapi login --loopback`)")
	ErrPendingMismatch       = errors.New("an active pending device login exists for another server or scope; run `ttapi login --cancel` first")
)

// EnvInfo summarizes detected host environment properties that drive automatic login mode selection.
type EnvInfo struct {
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	IsSSH           bool   `json:"is_ssh"`
	IsContainer     bool   `json:"is_container"`
	IsWSL           bool   `json:"is_wsl"`
	HasDisplay      bool   `json:"has_display"`
	HasOpener       bool   `json:"has_opener"`
	Headless        bool   `json:"headless"`
	RecommendedMode string `json:"recommended_mode"`
	Reason          string `json:"reason"`
}

// DetectLoginEnvironment inspects environment variables and OS probes to choose
// between loopback PKCE and RFC 8628 Device Flow on Linux.
func DetectLoginEnvironment() EnvInfo {
	return detectLoginEnvironmentWith(runtime.GOOS, runtime.GOARCH, os.Getenv, fileExists, commandExists, readFileSmall)
}

func detectLoginEnvironmentWith(
	goos, goarch string,
	getenv func(string) string,
	exists func(string) bool,
	hasCmd func(string) bool,
	readSmall func(string) string,
) EnvInfo {
	info := EnvInfo{
		OS:   goos,
		Arch: goarch,
	}
	info.IsSSH = strings.TrimSpace(getenv("SSH_CONNECTION")) != "" ||
		strings.TrimSpace(getenv("SSH_CLIENT")) != "" ||
		strings.TrimSpace(getenv("SSH_TTY")) != ""

	if strings.TrimSpace(getenv("container")) != "" ||
		exists("/.dockerenv") ||
		exists("/run/.containerenv") {
		info.IsContainer = true
	} else if cgroup := readSmall("/proc/1/cgroup"); strings.Contains(cgroup, "docker") || strings.Contains(cgroup, "kubepods") || strings.Contains(cgroup, "containerd") || strings.Contains(cgroup, "lxc") {
		info.IsContainer = true
	}

	if strings.TrimSpace(getenv("WSL_DISTRO_NAME")) != "" || strings.TrimSpace(getenv("WSL_INTEROP")) != "" {
		info.IsWSL = true
	} else if procVer := strings.ToLower(readSmall("/proc/version")); strings.Contains(procVer, "microsoft") {
		info.IsWSL = true
	}

	if goos != "linux" {
		info.HasDisplay = true
		info.HasOpener = true
		info.Headless = false
		info.RecommendedMode = "loopback"
		info.Reason = "desktop_non_linux"
		return info
	}

	info.HasDisplay = strings.TrimSpace(getenv("DISPLAY")) != "" || strings.TrimSpace(getenv("WAYLAND_DISPLAY")) != ""
	info.HasOpener = hasCmd("xdg-open")

	switch {
	case info.IsSSH:
		info.Headless = true
		info.RecommendedMode = "device"
		info.Reason = "linux_ssh_session"
	case info.IsContainer:
		info.Headless = true
		info.RecommendedMode = "device"
		info.Reason = "linux_container"
	case info.IsWSL:
		info.Headless = true
		info.RecommendedMode = "device"
		info.Reason = "linux_wsl"
	case !info.HasDisplay:
		info.Headless = true
		info.RecommendedMode = "device"
		info.Reason = "linux_no_display"
	case !info.HasOpener:
		info.Headless = true
		info.RecommendedMode = "device"
		info.Reason = "linux_no_browser_opener"
	default:
		info.Headless = false
		info.RecommendedMode = "loopback"
		info.Reason = "linux_local_desktop"
	}
	return info
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func readFileSmall(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	return string(b)
}

// DefaultDeviceDisplayName generates a neutral device hint for Device Flow
// without leaking internal Linux hostnames by default.
func DefaultDeviceDisplayName(env EnvInfo) string {
	osLabel := "Linux"
	switch env.OS {
	case "darwin":
		osLabel = "macOS"
	case "windows":
		osLabel = "Windows"
	}
	role := "Remote CLI"
	if env.IsContainer {
		role = "Container CLI"
	} else if env.IsWSL {
		role = "WSL CLI"
	} else if env.IsSSH {
		role = "SSH CLI"
	}
	if env.Arch != "" {
		return fmt.Sprintf("%s %s · %s", osLabel, env.Arch, role)
	}
	return fmt.Sprintf("%s · %s", osLabel, role)
}

// PresetScopes resolves balanced CLI 2.0 scope presets ("read", "create", "full")
// filtered against server-advertised scopes_supported.
func PresetScopes(preset string, supported []string) ([]string, error) {
	readOnly := []string{
		"account:read",
		"canvas:read",
		"media:image:read",
		"media:video:read",
		"voice:read",
	}
	createWrite := []string{
		"canvas:write",
		"canvas:director",
		"media:image:create",
		"media:video:create",
		"media:audio:tts",
		"media:audio:bgm",
		"voice:enroll",
	}
	var desired []string
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "read":
		desired = readOnly
	case "", "create":
		desired = append(append([]string(nil), readOnly...), createWrite...)
	case "full":
		if len(supported) > 0 {
			return append([]string(nil), supported...), nil
		}
		desired = append(append(append([]string(nil), readOnly...), createWrite...), "canvas:delete", "voice:delete")
	default:
		return nil, fmt.Errorf("unknown --preset %q (expected read, create, or full)", preset)
	}
	if len(supported) == 0 {
		return desired, nil
	}
	out := make([]string, 0, len(desired))
	for _, s := range desired {
		if slices.Contains(supported, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("preset %q has no compatible scopes supported by server", preset)
	}
	return out, nil
}

// DeviceLoginOptions configures RFC 8628 Device Flow initiation.
type DeviceLoginOptions struct {
	BaseURL    string
	Profile    string
	Scopes     []string
	Preset     string
	DeviceName string
	StatusOut  io.Writer
}

// DevicePendingResult is the safe, non-secret status output returned by `ttapi login --device --no-wait`.
// DeviceCode is intentionally absent from this struct.
type DevicePendingResult struct {
	Profile         string    `json:"profile"`
	LoginID         string    `json:"login_id"`
	Status          string    `json:"status"`
	BaseURL         string    `json:"base_url"`
	VerificationURI string    `json:"verification_uri"`
	UserCode        string    `json:"user_code"`
	DeviceName      string    `json:"device_name,omitempty"`
	RequestedScopes []string  `json:"requested_scopes"`
	ExpiresAt       time.Time `json:"expires_at"`
	Interval        int64     `json:"interval"`
	RetryAfter      int64     `json:"retry_after,omitempty"`
}

// DeviceCompleteOptions configures completing a pending RFC 8628 Device Flow login.
type DeviceCompleteOptions struct {
	Profile   string
	LoginID   string
	Wait      bool
	StatusOut io.Writer
}

// DeviceCompleteResult represents either an ongoing pending status or a completed login.
type DeviceCompleteResult struct {
	Profile         string    `json:"profile"`
	LoginID         string    `json:"login_id,omitempty"`
	Status          string    `json:"status"`
	BaseURL         string    `json:"base_url"`
	DeviceName      string    `json:"device_name,omitempty"`
	Scopes          []string  `json:"scopes,omitempty"`
	AccessExpiresAt time.Time `json:"access_expires_at,omitzero"`
	VerificationURI string    `json:"verification_uri,omitempty"`
	UserCode        string    `json:"user_code,omitempty"`
	ExpiresAt       time.Time `json:"expires_at,omitzero"`
	Interval        int64     `json:"interval,omitempty"`
	RetryAfter      int64     `json:"retry_after,omitempty"`
}

type deviceAuthorizationResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int64  `json:"expires_in"`
	Interval        int64  `json:"interval"`
}

// StartDeviceLogin initiates (or reuses a matching active) RFC 8628 device authorization
// and persists the secret device_code in 0600 device-pending.json.
func (a *Authenticator) StartDeviceLogin(ctx context.Context, opts DeviceLoginOptions) (DevicePendingResult, error) {
	base, err := ValidateTrustedBaseURL(opts.BaseURL)
	if err != nil {
		return DevicePendingResult{}, err
	}
	meta, err := a.FetchMetadata(ctx, base)
	if err != nil {
		return DevicePendingResult{}, err
	}
	if strings.TrimSpace(meta.DeviceAuthorizationEndpoint) == "" || !slices.Contains(meta.GrantTypesSupported, DeviceGrantType) {
		return DevicePendingResult{}, ErrDeviceFlowUnsupported
	}
	if err := validateSameOriginEndpoint(base, meta.DeviceAuthorizationEndpoint, "/api/v1/cli/oauth/device"); err != nil {
		return DevicePendingResult{}, err
	}
	if err := validateSameOriginEndpoint(base, meta.TokenEndpoint, "/api/v1/cli/oauth/token"); err != nil {
		return DevicePendingResult{}, err
	}

	scopes := opts.Scopes
	if len(scopes) == 0 {
		scopes, err = PresetScopes(opts.Preset, meta.ScopesSupported)
		if err != nil {
			return DevicePendingResult{}, err
		}
	}
	if len(scopes) == 0 {
		return DevicePendingResult{}, errors.New("no scopes available from server metadata")
	}

	deviceName := strings.TrimSpace(opts.DeviceName)
	if deviceName == "" {
		deviceName = DefaultDeviceDisplayName(DetectLoginEnvironment())
	}

	var (
		existing      *PendingDeviceLogin
		startGen      int64
		prevHadCreds  bool
		prevUpdated   time.Time
		prevSessionID string
	)
	now := a.now()
	if err := a.Store.WithLockContext(ctx, func() error {
		gen, genErr := a.Store.ProfileGeneration(opts.Profile)
		if genErr != nil {
			return genErr
		}
		startGen = gen
		creds, loadErr := a.Store.Load(opts.Profile)
		if loadErr == nil {
			prevHadCreds = true
			prevUpdated = creds.UpdatedAt
			prevSessionID = creds.SessionID
		} else if !errors.Is(loadErr, ErrNotLoggedIn) {
			return loadErr
		}
		pending, pendErr := a.Store.LoadPending(opts.Profile)
		if pendErr == nil {
			if now.Before(pending.ExpiresAt) {
				if pending.BaseURL == base && slices.Equal(pending.RequestedScopes, scopes) {
					cp := pending
					existing = &cp
					return nil
				}
				return ErrPendingMismatch
			}
			if delErr := a.Store.DeletePending(opts.Profile); delErr != nil {
				return delErr
			}
			// Refresh generation after deleting expired pending.
			if nextGen, gErr := a.Store.ProfileGeneration(opts.Profile); gErr == nil {
				startGen = nextGen
			}
		} else if !errors.Is(pendErr, ErrNoPendingLogin) {
			return pendErr
		}
		return nil
	}); err != nil {
		return DevicePendingResult{}, err
	}
	if existing != nil {
		return pendingToStartResult(opts.Profile, *existing, now), nil
	}

	form := url.Values{
		"client_id":   {meta.ClientID},
		"scope":       {strings.Join(scopes, " ")},
		"device_name": {deviceName},
	}
	if meta.Resource != "" {
		form.Set("resource", meta.Resource)
	}
	devResp, err := a.postDeviceAuthorizationForm(ctx, meta.DeviceAuthorizationEndpoint, form)
	if err != nil {
		return DevicePendingResult{}, err
	}
	if err := validateVerificationURI(meta.AuthorizationEndpoint, devResp.VerificationURI); err != nil {
		return DevicePendingResult{}, err
	}
	interval := devResp.Interval
	if interval <= 0 {
		interval = 5
	}
	expiresIn := devResp.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 600
	}
	loginID, err := randomHexID(16)
	if err != nil {
		return DevicePendingResult{}, err
	}
	now = a.now()
	pending := PendingDeviceLogin{
		LoginID:                loginID,
		BaseURL:                base,
		TokenEndpoint:          meta.TokenEndpoint,
		ClientID:               meta.ClientID,
		Resource:               meta.Resource,
		DeviceName:             deviceName,
		RequestedScopes:        slices.Clone(scopes),
		DeviceCode:             devResp.DeviceCode,
		UserCode:               devResp.UserCode,
		VerificationURI:        devResp.VerificationURI,
		CreatedAt:              now,
		ExpiresAt:              now.Add(time.Duration(expiresIn) * time.Second),
		IntervalSeconds:        interval,
		NextPollAt:             now.Add(time.Duration(interval) * time.Second),
		PreviousHadCredentials: prevHadCreds,
		PreviousUpdatedAt:      prevUpdated,
		PreviousSessionID:      prevSessionID,
	}
	var winner PendingDeviceLogin
	if err := a.Store.WithLockContext(ctx, func() error {
		// Compare-and-swap on profile generation & state to prevent concurrent start/cancel/logout races.
		curGen, genErr := a.Store.ProfileGeneration(opts.Profile)
		if genErr != nil {
			return genErr
		}
		if curGen != startGen {
			if curPending, pErr := a.Store.LoadPending(opts.Profile); pErr == nil && now.Before(curPending.ExpiresAt) {
				if curPending.BaseURL == base && slices.Equal(curPending.RequestedScopes, scopes) {
					winner = curPending
					return nil
				}
				return ErrPendingMismatch
			}
			return ErrLoginConflict
		}
		if curCreds, cErr := a.Store.Load(opts.Profile); cErr == nil {
			if !prevHadCreds || curCreds.SessionID != prevSessionID || curCreds.UpdatedAt.After(prevUpdated) {
				return ErrLoginConflict
			}
		} else if !errors.Is(cErr, ErrNotLoggedIn) {
			return cErr
		}
		if err := a.Store.SavePending(opts.Profile, pending); err != nil {
			return err
		}
		winner = pending
		return nil
	}); err != nil {
		return DevicePendingResult{}, err
	}

	return pendingToStartResult(opts.Profile, winner, now), nil
}

func pendingToStartResult(profile string, pending PendingDeviceLogin, now time.Time) DevicePendingResult {
	return DevicePendingResult{
		Profile:         normalizeProfile(profile),
		LoginID:         pending.LoginID,
		Status:          "authorization_pending",
		BaseURL:         pending.BaseURL,
		VerificationURI: pending.VerificationURI,
		UserCode:        pending.UserCode,
		DeviceName:      pending.DeviceName,
		RequestedScopes: pending.RequestedScopes,
		ExpiresAt:       pending.ExpiresAt,
		Interval:        pending.IntervalSeconds,
		RetryAfter:      secondsUntil(now, pending.NextPollAt),
	}
}

// CompleteDeviceLogin performs either a single poll check (Wait=false) or blocks
// until authorization succeeds, fails, expires, or the context is cancelled (Wait=true).
// File locks are never held across sleep intervals.
func (a *Authenticator) CompleteDeviceLogin(ctx context.Context, opts DeviceCompleteOptions) (DeviceCompleteResult, error) {
	profile := normalizeProfile(opts.Profile)
	for {
		var (
			result       DeviceCompleteResult
			waitDuration time.Duration
			done         bool
		)
		err := a.Store.WithLockContext(ctx, func() error {
			pending, loadErr := a.Store.LoadPending(profile)
			if errors.Is(loadErr, ErrNoPendingLogin) {
				// Crash-recovery check: credentials may have been saved just before pending cleanup.
				if opts.LoginID != "" {
					if creds, cErr := a.Store.Load(profile); cErr == nil && creds.CompletedLoginID == opts.LoginID {
						result = DeviceCompleteResult{
							Profile:         profile,
							LoginID:         opts.LoginID,
							Status:          "authenticated",
							BaseURL:         creds.BaseURL,
							DeviceName:      creds.DeviceName,
							Scopes:          creds.Scopes,
							AccessExpiresAt: creds.AccessExpiresAt,
						}
						done = true
						return nil
					}
				}
				return ErrNoPendingLogin
			}
			if loadErr != nil {
				return loadErr
			}
			if opts.LoginID != "" && pending.LoginID != opts.LoginID {
				return fmt.Errorf("pending login ID mismatch (expected %s, found %s)", opts.LoginID, pending.LoginID)
			}
			now := a.now()
			if !now.Before(pending.ExpiresAt) {
				_ = a.Store.DeletePending(profile)
				return &OAuthError{StatusCode: http.StatusBadRequest, Code: "expired_token", Description: "Device login expired; run `ttapi login --device` again"}
			}
			// Guard against silently overwriting credentials created or replaced by another process.
			creds, cErr := a.Store.Load(profile)
			if cErr == nil {
				if creds.CompletedLoginID == pending.LoginID {
					_ = a.Store.DeletePending(profile)
					result = DeviceCompleteResult{
						Profile:         profile,
						LoginID:         pending.LoginID,
						Status:          "authenticated",
						BaseURL:         creds.BaseURL,
						DeviceName:      creds.DeviceName,
						Scopes:          creds.Scopes,
						AccessExpiresAt: creds.AccessExpiresAt,
					}
					done = true
					return nil
				}
				if !pending.PreviousHadCredentials {
					return errors.New("credentials were created by another login since this device login started; run `ttapi login --cancel` and inspect `ttapi auth status`")
				}
				if (pending.PreviousSessionID != "" && creds.SessionID != pending.PreviousSessionID) ||
					(!pending.PreviousUpdatedAt.IsZero() && creds.UpdatedAt.After(pending.PreviousUpdatedAt)) {
					return errors.New("profile credentials were updated by another process since login started; run `ttapi login --cancel` and verify `ttapi auth status`")
				}
			} else if !errors.Is(cErr, ErrNotLoggedIn) {
				return cErr
			}

			// Enforce local poll pacing without contacting server early.
			if now.Before(pending.NextPollAt) {
				if !opts.Wait {
					result = pendingToCompleteResult(profile, pending, now)
					done = true
					return nil
				}
				waitDuration = pending.NextPollAt.Sub(now)
				return nil
			}

			if err := validateSameOriginEndpoint(pending.BaseURL, pending.TokenEndpoint, "/api/v1/cli/oauth/token"); err != nil {
				return err
			}
			tokResp, retryAfterHeader, tokErr := a.pollDeviceToken(ctx, pending)
			now = a.now()
			if tokErr == nil {
				expiresAt := now.Add(time.Duration(tokResp.ExpiresIn) * time.Second)
				grantedScopes := strings.Fields(tokResp.Scope)
				sessionID, sidErr := randomHexID(16)
				if sidErr != nil {
					return sidErr
				}
				creds := ProfileCredentials{
					BaseURL:          pending.BaseURL,
					ClientID:         pending.ClientID,
					Resource:         pending.Resource,
					DeviceName:       pending.DeviceName,
					AccessToken:      tokResp.AccessToken,
					RefreshToken:     tokResp.RefreshToken,
					AccessExpiresAt:  expiresAt,
					Scopes:           grantedScopes,
					SessionID:        sessionID,
					CompletedLoginID: pending.LoginID,
				}
				if saveErr := a.Store.Save(profile, creds); saveErr != nil {
					// Best-effort revoke the newly minted token so it does not dangle unstored.
					revokeTarget := pending.BaseURL + "/api/v1/cli/oauth/revoke"
					tok := tokResp.RefreshToken
					if tok == "" {
						tok = tokResp.AccessToken
					}
					_ = a.revokeToken(ctx, revokeTarget, pending.ClientID, tok)
					return fmt.Errorf("save credentials after device exchange (please verify/revoke in Device Management): %w", saveErr)
				}
				a.Store.CleanupLegacyProfile(profile)
				_ = a.Store.DeletePending(profile)
				result = DeviceCompleteResult{
					Profile:         profile,
					LoginID:         pending.LoginID,
					Status:          "authenticated",
					BaseURL:         creds.BaseURL,
					DeviceName:      creds.DeviceName,
					Scopes:          grantedScopes,
					AccessExpiresAt: expiresAt,
				}
				done = true
				return nil
			}

			var oe *OAuthError
			if errors.As(tokErr, &oe) {
				switch oe.Code {
				case "authorization_pending":
					pending.NextPollAt = now.Add(time.Duration(pending.IntervalSeconds) * time.Second)
					_ = a.Store.SavePending(profile, pending)
					if !opts.Wait {
						result = pendingToCompleteResult(profile, pending, now)
						done = true
						return nil
					}
					waitDuration = time.Duration(pending.IntervalSeconds) * time.Second
					return nil
				case "slow_down":
					pending.IntervalSeconds += 5
					if pending.IntervalSeconds > 300 {
						pending.IntervalSeconds = 300
					}
					pending.NextPollAt = now.Add(time.Duration(pending.IntervalSeconds) * time.Second)
					_ = a.Store.SavePending(profile, pending)
					if !opts.Wait {
						result = pendingToCompleteResult(profile, pending, now)
						done = true
						return nil
					}
					waitDuration = time.Duration(pending.IntervalSeconds) * time.Second
					return nil
				case "access_denied", "expired_token", "invalid_grant":
					_ = a.Store.DeletePending(profile)
					return oe
				default:
					if oe.StatusCode == http.StatusTooManyRequests || oe.StatusCode == http.StatusServiceUnavailable {
						waitSec := retryAfterHeader
						if waitSec <= 0 {
							waitSec = pending.IntervalSeconds
						}
						pending.NextPollAt = now.Add(time.Duration(waitSec) * time.Second)
						_ = a.Store.SavePending(profile, pending)
						if !opts.Wait {
							return oe
						}
						waitDuration = time.Duration(waitSec) * time.Second
						return nil
					}
					return oe
				}
			}

			// Transient network failure: back off and preserve pending state.
			backoffSec := pending.IntervalSeconds * 2
			if backoffSec > 30 {
				backoffSec = 30
			}
			pending.NextPollAt = now.Add(time.Duration(backoffSec) * time.Second)
			_ = a.Store.SavePending(profile, pending)
			if !opts.Wait {
				return tokErr
			}
			waitDuration = time.Duration(backoffSec) * time.Second
			return nil
		})
		if err != nil {
			return DeviceCompleteResult{}, err
		}
		if done {
			return result, nil
		}
		if waitDuration <= 0 {
			waitDuration = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return DeviceCompleteResult{}, fmt.Errorf("waiting for device authorization: %w", ctx.Err())
		case <-time.After(waitDuration):
		}
	}
}

// CancelDeviceLogin deletes any local pending device login for profile.
func (a *Authenticator) CancelDeviceLogin(ctx context.Context, profile string) (bool, error) {
	profile = normalizeProfile(profile)
	var existed bool
	err := a.Store.WithLockContext(ctx, func() error {
		if _, err := a.Store.LoadPending(profile); err == nil {
			existed = true
		} else if !errors.Is(err, ErrNoPendingLogin) {
			return err
		}
		return a.Store.DeletePending(profile)
	})
	return existed, err
}

func pendingToCompleteResult(profile string, pending PendingDeviceLogin, now time.Time) DeviceCompleteResult {
	return DeviceCompleteResult{
		Profile:         profile,
		LoginID:         pending.LoginID,
		Status:          "authorization_pending",
		BaseURL:         pending.BaseURL,
		DeviceName:      pending.DeviceName,
		VerificationURI: pending.VerificationURI,
		UserCode:        pending.UserCode,
		ExpiresAt:       pending.ExpiresAt,
		Interval:        pending.IntervalSeconds,
		RetryAfter:      secondsUntil(now, pending.NextPollAt),
	}
}

func secondsUntil(now, target time.Time) int64 {
	if !target.After(now) {
		return 0
	}
	d := target.Sub(now)
	sec := int64(d / time.Second)
	if d%time.Second > 0 {
		sec++
	}
	return sec
}

func (a *Authenticator) postDeviceAuthorizationForm(ctx context.Context, endpoint string, form url.Values) (deviceAuthorizationResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return deviceAuthorizationResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.oauthHTTPClient().Do(req)
	if err != nil {
		return deviceAuthorizationResponse{}, fmt.Errorf("start device authorization: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return deviceAuthorizationResponse{}, fmt.Errorf("read device authorization response: %w", err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return deviceAuthorizationResponse{}, fmt.Errorf("unexpected redirect HTTP %d from device authorization endpoint", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return deviceAuthorizationResponse{}, parseOAuthError(resp.StatusCode, body)
	}
	var out deviceAuthorizationResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return deviceAuthorizationResponse{}, fmt.Errorf("decode device authorization response: %w", err)
	}
	if strings.TrimSpace(out.DeviceCode) == "" || strings.TrimSpace(out.UserCode) == "" || strings.TrimSpace(out.VerificationURI) == "" {
		return deviceAuthorizationResponse{}, errors.New("incomplete device authorization response from server")
	}
	return out, nil
}

func (a *Authenticator) pollDeviceToken(ctx context.Context, pending PendingDeviceLogin) (TokenResponse, int64, error) {
	form := url.Values{
		"grant_type":  {DeviceGrantType},
		"client_id":   {pending.ClientID},
		"device_code": {pending.DeviceCode},
	}
	if pending.Resource != "" {
		form.Set("resource", pending.Resource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pending.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.oauthHTTPClient().Do(req)
	if err != nil {
		return TokenResponse{}, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return TokenResponse{}, 0, err
	}
	var retryAfter int64
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if sec, parseErr := strconv.ParseInt(ra, 10, 64); parseErr == nil && sec > 0 {
			retryAfter = sec
		}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return TokenResponse{}, retryAfter, fmt.Errorf("unexpected redirect HTTP %d from token endpoint", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return TokenResponse{}, retryAfter, parseOAuthError(resp.StatusCode, body, pending.DeviceCode)
	}
	var out TokenResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return TokenResponse{}, retryAfter, fmt.Errorf("decode token response: %w", err)
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return TokenResponse{}, retryAfter, errors.New("token response missing access_token")
	}
	return out, retryAfter, nil
}

func randomHexID(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
