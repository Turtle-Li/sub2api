package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

type doctorCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // pass, warn, fail, skipped
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Details any    `json:"details,omitempty"`
}

type doctorReport struct {
	OK          bool          `json:"ok"`
	Version     string        `json:"version"`
	Platform    string        `json:"platform"`
	Profile     string        `json:"profile"`
	Environment auth.EnvInfo  `json:"environment"`
	Checks      []doctorCheck `json:"checks"`
}

func (a *App) cmdDoctor(ctx context.Context, profile string, args []string) (any, error) {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	baseFlag := fs.String("base-url", "", "TTAPI server base URL to probe (defaults to logged-in profile or TTAPI_BASE_URL)")
	offline := fs.Bool("offline", false, "Skip remote server metadata and manifest network probes")
	checkStorage := fs.Bool("check-storage", false, "Create and remove an isolated probe file in the config directory to verify flock and atomic rename")
	if h, shown, err := parseFlagSet(fs, args,
		"ttapi doctor [--base-url URL] [--offline] [--check-storage] [--json]",
		"Notes:\n  Read-only by default: never refreshes tokens, creates grants, or modifies credentials.\n  Pass --check-storage to explicitly test advisory file locking and atomic write permissions."); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected doctor argument %q", fs.Arg(0))
	}

	env := a.detectEnv()
	checks := make([]doctorCheck, 0, 8)
	hasFail := false
	addCheck := func(c doctorCheck) {
		if c.Status == "fail" {
			hasFail = true
		}
		checks = append(checks, c)
	}

	// 1. Environment check
	addCheck(doctorCheck{
		Name:    "environment",
		Status:  "pass",
		Code:    "ENV_" + strings.ToUpper(env.RecommendedMode),
		Message: fmt.Sprintf("Detected %s/%s (%s); recommended login mode: %s", env.OS, env.Arch, env.Reason, env.RecommendedMode),
		Details: env,
	})

	// 2. Binary & PATH check
	addCheck(a.doctorInstallCheck())

	// 3. Storage & lock check
	storageCheck := a.doctorStorageCheck(ctx, *checkStorage)
	addCheck(storageCheck)

	// 4. Local auth status check (read-only, never refreshes)
	authCheck, storedBaseURL := a.doctorAuthCheck(profile)
	addCheck(authCheck)

	// 5. Proxy check (never prints proxy URLs or credentials)
	addCheck(doctorProxyCheck())

	// 6. Helper CLI tools check
	addCheck(doctorToolsCheck())

	var latestSkill int
	// 7. Server discovery & release manifest check
	if *offline {
		addCheck(doctorCheck{
			Name:    "server",
			Status:  "skipped",
			Code:    "OFFLINE_MODE",
			Message: "Skipped remote server probes (--offline)",
		})
	} else {
		baseURL := strings.TrimSpace(*baseFlag)
		if baseURL == "" {
			baseURL = auth.DefaultBaseURLFromEnv()
		}
		if baseURL == "" {
			baseURL = storedBaseURL
		}
		if baseURL == "" {
			addCheck(doctorCheck{
				Name:    "server",
				Status:  "skipped",
				Code:    "NO_BASE_URL",
				Message: "No server URL configured yet; pass --base-url <URL> or set TTAPI_BASE_URL to test connectivity",
			})
		} else {
			server := a.doctorServerCheck(ctx, baseURL)
			addCheck(server)
			if details, ok := server.Details.(map[string]any); ok {
				latestSkill, _ = details["skill_revision"].(int)
			}
		}
	}

	// Reuse the manifest probe; never create a skill state, lock or probe file.
	report, skillErr := a.skills(profile).Status(ctx, storedBaseURL, true, latestSkill)
	sc := doctorCheck{Name: "skill", Status: "pass", Code: "SKILL_OK", Message: fmt.Sprintf("%d managed creative skill copies", len(report.Installs)), Details: report}
	if skillErr != nil {
		sc.Status, sc.Code, sc.Message = "warn", "SKILL_UNAVAILABLE", "Cannot inspect local skill state"
		sc.Details = nil
	} else {
		needsReview := report.Outdated || report.Duplicate || len(report.Unmanaged) > 0
		for _, i := range report.Installs {
			if i.Status != "managed" {
				needsReview = true
			}
		}
		if needsReview {
			sc.Status, sc.Code, sc.Hint = "warn", "SKILL_REVIEW", "ttapi skill status --offline"
		}
	}
	addCheck(sc)
	return doctorReport{
		OK:          !hasFail,
		Version:     Version,
		Platform:    a.targetPlatform(),
		Profile:     profile,
		Environment: env,
		Checks:      checks,
	}, nil
}

func (a *App) doctorInstallCheck() doctorCheck {
	execPath, err := a.resolveExecutablePath()
	inPathPath, pathErr := exec.LookPath("ttapi")
	details := map[string]any{
		"executable": execPath,
		"in_path":    pathErr == nil,
	}
	if pathErr == nil {
		details["path_resolved"] = inPathPath
	}
	if err != nil {
		return doctorCheck{
			Name:    "install",
			Status:  "warn",
			Code:    "EXEC_PATH_UNKNOWN",
			Message: fmt.Sprintf("Could not resolve current executable path: %v", err),
			Details: details,
		}
	}
	if pathErr != nil {
		return doctorCheck{
			Name:    "install",
			Status:  "warn",
			Code:    "NOT_ON_PATH",
			Message: fmt.Sprintf("Running from %s, but `ttapi` is not currently in PATH", execPath),
			Hint:    fmt.Sprintf("Add %s to PATH or invoke %s directly.", filepath.Dir(execPath), execPath),
			Details: details,
		}
	}
	resolvedExec, _ := filepath.EvalSymlinks(execPath)
	resolvedPath, _ := filepath.EvalSymlinks(inPathPath)
	if resolvedExec != "" && resolvedPath != "" && resolvedExec != resolvedPath {
		return doctorCheck{
			Name:    "install",
			Status:  "warn",
			Code:    "PATH_SHADOWED",
			Message: fmt.Sprintf("PATH resolves `ttapi` to %s while current binary is %s", inPathPath, execPath),
			Hint:    "Remove the stale binary or adjust PATH order so both point to the same ttapi binary.",
			Details: details,
		}
	}
	return doctorCheck{
		Name:    "install",
		Status:  "pass",
		Code:    "INSTALL_OK",
		Message: fmt.Sprintf("Executable resolved at %s and available on PATH", execPath),
		Details: details,
	}
}

func (a *App) doctorStorageCheck(ctx context.Context, probeWrite bool) doctorCheck {
	if a.StoreErr != nil || a.Auth == nil || a.Auth.Store == nil {
		msg := "Credential storage path could not be resolved"
		if a.StoreErr != nil {
			msg = a.StoreErr.Error()
		}
		return doctorCheck{
			Name:    "storage",
			Status:  "fail",
			Code:    "STORAGE_UNRESOLVED",
			Message: msg,
			Hint:    "Set TTAPI_CONFIG_DIR to an absolute writable private directory (e.g. export TTAPI_CONFIG_DIR=/var/lib/ttapi).",
		}
	}
	storePath := a.Auth.Store.Path()
	dir := filepath.Dir(storePath)
	details := map[string]any{
		"config_dir":       dir,
		"credentials_path": storePath,
		"probe_checked":    probeWrite,
	}
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return doctorCheck{
				Name:    "storage",
				Status:  "fail",
				Code:    "STORAGE_UNSAFE_DIR",
				Message: fmt.Sprintf("Config directory %s must be a real directory (not a symlink)", dir),
				Details: details,
			}
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o022 != 0 {
			return doctorCheck{
				Name:    "storage",
				Status:  "fail",
				Code:    "STORAGE_UNSAFE_PERMS",
				Message: fmt.Sprintf("Config directory %s is group/world-writable (%04o; expected 0700)", dir, info.Mode().Perm()),
				Hint:    fmt.Sprintf("Run `chmod 700 %q`.", dir),
				Details: details,
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return doctorCheck{
			Name:    "storage",
			Status:  "fail",
			Code:    "STORAGE_STAT_FAILED",
			Message: fmt.Sprintf("Cannot inspect config directory %s: %v", dir, err),
			Details: details,
		}
	}

	if !probeWrite {
		return doctorCheck{
			Name:    "storage",
			Status:  "pass",
			Code:    "STORAGE_READY",
			Message: fmt.Sprintf("Config directory %s is configured (pass --check-storage to probe lock & atomic write)", dir),
			Details: details,
		}
	}

	// Explicit --check-storage probe: test lock acquisition + atomic write + cleanup.
	err := a.Auth.Store.WithLockContext(ctx, func() error {
		tmp, tmpErr := os.CreateTemp(dir, ".ttapi-doctor-probe-*.tmp")
		if tmpErr != nil {
			return tmpErr
		}
		tmpName := tmp.Name()
		defer func() { _ = os.Remove(tmpName) }()
		if err := tmp.Chmod(0o600); err != nil {
			_ = tmp.Close()
			return err
		}
		if _, err := tmp.WriteString("ok\n"); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		target := filepath.Join(dir, ".ttapi-doctor-probe.target")
		if err := os.Rename(tmpName, target); err != nil {
			return err
		}
		return os.Remove(target)
	})
	if err != nil {
		return doctorCheck{
			Name:    "storage",
			Status:  "fail",
			Code:    "STORAGE_PROBE_FAILED",
			Message: fmt.Sprintf("Storage lock/write probe failed in %s: %v", dir, err),
			Hint:    "Mount a writable local filesystem volume and set TTAPI_CONFIG_DIR to it.",
			Details: details,
		}
	}
	return doctorCheck{
		Name:    "storage",
		Status:  "pass",
		Code:    "STORAGE_PROBE_OK",
		Message: fmt.Sprintf("Verified advisory lock, 0600 permissions, and atomic rename in %s", dir),
		Details: details,
	}
}

func (a *App) doctorAuthCheck(profile string) (doctorCheck, string) {
	if a.Auth == nil || a.Auth.Store == nil {
		return doctorCheck{
			Name:    "auth",
			Status:  "skipped",
			Code:    "AUTH_STORAGE_UNAVAILABLE",
			Message: "Skipped auth check because credential storage is unavailable",
		}, ""
	}
	now := time.Now().UTC()
	if a.Auth.Now != nil {
		now = a.Auth.Now()
	}
	pending, pendErr := a.Auth.Store.LoadPending(profile)
	hasPending := pendErr == nil && now.Before(pending.ExpiresAt)
	creds, err := a.Auth.Store.Load(profile)
	if errors.Is(err, auth.ErrNotLoggedIn) {
		if hasPending {
			return doctorCheck{
				Name:    "auth",
				Status:  "warn",
				Code:    "AUTH_PENDING_DEVICE",
				Message: fmt.Sprintf("Pending device login %s waiting for browser approval before %s", pending.UserCode, pending.ExpiresAt.Format(time.RFC3339)),
				Hint:    "Approve the code in your browser and run `ttapi login --complete --json`.",
				Details: map[string]any{
					"logged_in":       false,
					"server_verified": false,
					"pending_login": map[string]any{
						"login_id":         pending.LoginID,
						"verification_uri": pending.VerificationURI,
						"user_code":        pending.UserCode,
						"expires_at":       pending.ExpiresAt,
					},
				},
			}, pending.BaseURL
		}
		return doctorCheck{
			Name:    "auth",
			Status:  "warn",
			Code:    "AUTH_NOT_LOGGED_IN",
			Message: "Not logged in yet",
			Hint:    "Run `ttapi login --base-url <URL>` (or `ttapi login --device --no-wait --json` for remote AI agents).",
			Details: map[string]any{"logged_in": false, "server_verified": false},
		}, ""
	}
	if err != nil {
		return doctorCheck{
			Name:    "auth",
			Status:  "fail",
			Code:    "AUTH_STORE_ERROR",
			Message: fmt.Sprintf("Failed to read local credentials: %v", err),
		}, ""
	}
	recovering := creds.RefreshRecoveryPending(now)
	refreshUncertain := creds.RefreshUncertain || (creds.RefreshInFlight && !recovering)
	details := map[string]any{
		"logged_in":         true,
		"server_verified":   false,
		"base_url":          creds.BaseURL,
		"access_valid":      creds.IsAccessValid(now, 0),
		"can_refresh":       strings.TrimSpace(creds.RefreshToken) != "" && !refreshUncertain,
		"refresh_uncertain": refreshUncertain,
		"scope_count":       len(creds.Scopes),
	}
	if recovering {
		details["refresh_recovery_pending"] = true
	}
	if refreshUncertain {
		return doctorCheck{
			Name:    "auth",
			Status:  "fail",
			Code:    "REFRESH_UNCERTAIN",
			Message: "Previous token refresh ended in an uncertain state; automatic refresh is paused to prevent family revocation",
			Hint:    "Run `ttapi login` to establish a fresh authorization safely.",
			Details: details,
		}, creds.BaseURL
	}
	return doctorCheck{
		Name:    "auth",
		Status:  "pass",
		Code:    "AUTH_PRESENT",
		Message: fmt.Sprintf("Local credentials present for %s (server_verified=false; run `ttapi me --json` to verify remotely)", creds.BaseURL),
		Details: details,
	}, creds.BaseURL
}

func doctorProxyCheck() doctorCheck {
	hasProxy := false
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			hasProxy = true
			break
		}
	}
	hasNoProxy := strings.TrimSpace(os.Getenv("NO_PROXY")) != "" || strings.TrimSpace(os.Getenv("no_proxy")) != ""
	// Deliberately never expose proxy URLs, hosts, or embedded proxy credentials.
	details := map[string]any{
		"proxy_configured":    hasProxy,
		"no_proxy_configured": hasNoProxy,
	}
	msg := "No HTTP(S) proxy environment variables configured (direct outbound)"
	if hasProxy {
		msg = "Outbound proxy environment variables detected (values redacted)"
	}
	return doctorCheck{
		Name:    "proxy",
		Status:  "pass",
		Code:    "PROXY_DETECTED",
		Message: msg,
		Details: details,
	}
}

func doctorToolsCheck() doctorCheck {
	_, hasCurl := exec.LookPath("curl")
	_, hasWget := exec.LookPath("wget")
	_, hasSha256sum := exec.LookPath("sha256sum")
	_, hasShasum := exec.LookPath("shasum")
	_, hasOpenSSL := exec.LookPath("openssl")
	details := map[string]any{
		"curl":      hasCurl == nil,
		"wget":      hasWget == nil,
		"sha256sum": hasSha256sum == nil,
		"shasum":    hasShasum == nil,
		"openssl":   hasOpenSSL == nil,
	}
	if hasCurl != nil && hasWget != nil {
		return doctorCheck{
			Name:    "tools",
			Status:  "warn",
			Code:    "NO_SHELL_DOWNLOADER",
			Message: "Neither curl nor wget found on PATH (built-in `ttapi update` still works directly via Go HTTP client)",
			Details: details,
		}
	}
	if hasSha256sum != nil && hasShasum != nil && hasOpenSSL != nil {
		return doctorCheck{
			Name:    "tools",
			Status:  "warn",
			Code:    "NO_SHELL_SHA256",
			Message: "None of sha256sum/shasum/openssl found (built-in `ttapi update` still verifies SHA-256 natively)",
			Details: details,
		}
	}
	return doctorCheck{
		Name:    "tools",
		Status:  "pass",
		Code:    "TOOLS_OK",
		Message: "Shell download and SHA-256 verification helpers are available",
		Details: details,
	}
}

func (a *App) doctorServerCheck(ctx context.Context, rawBaseURL string) doctorCheck {
	base, err := auth.ValidateTrustedBaseURL(rawBaseURL)
	if err != nil {
		return doctorCheck{
			Name:    "server",
			Status:  "fail",
			Code:    "INVALID_BASE_URL",
			Message: err.Error(),
		}
	}
	probeClient := a.strictPublicHTTPClient()
	metaReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/cli/oauth/metadata", nil)
	if err != nil {
		return doctorCheck{Name: "server", Status: "fail", Code: "REQUEST_BUILD_FAILED", Message: err.Error()}
	}
	metaReq.Header.Set("Accept", "application/json")
	metaResp, err := probeClient.Do(metaReq)
	if err != nil {
		return doctorCheck{
			Name:    "server",
			Status:  "fail",
			Code:    "SERVER_UNREACHABLE",
			Message: fmt.Sprintf("Failed to reach %s: %v", base, err),
			Hint:    "Check DNS, outbound HTTPS firewall, CA certificates (ca-certificates), or proxy environment variables.",
		}
	}
	defer func() { _ = metaResp.Body.Close() }()
	metaBody, _ := io.ReadAll(io.LimitReader(metaResp.Body, 1<<20))
	if metaResp.StatusCode != http.StatusOK {
		return doctorCheck{
			Name:    "server",
			Status:  "fail",
			Code:    "METADATA_HTTP_ERROR",
			Message: fmt.Sprintf("OAuth metadata endpoint returned HTTP %d", metaResp.StatusCode),
		}
	}
	var meta auth.Metadata
	if err := json.Unmarshal(metaBody, &meta); err != nil {
		return doctorCheck{
			Name:    "server",
			Status:  "fail",
			Code:    "METADATA_INVALID_JSON",
			Message: fmt.Sprintf("Invalid OAuth metadata JSON: %v", err),
		}
	}
	deviceSupported := strings.TrimSpace(meta.DeviceAuthorizationEndpoint) != "" &&
		slices.Contains(meta.GrantTypesSupported, auth.DeviceGrantType)

	details := map[string]any{
		"base_url":              base,
		"device_flow_supported": deviceSupported,
		"scopes_count":          len(meta.ScopesSupported),
	}

	// Best-effort manifest probe for version & update status.
	if mReq, mErr := http.NewRequestWithContext(ctx, http.MethodGet, base+"/cli/manifest.json", nil); mErr == nil {
		mReq.Header.Set("Accept", "application/json")
		mReq.Header.Set("X-TTAPI-CLI-Version", Version)
		if mResp, doErr := probeClient.Do(mReq); doErr == nil {
			defer func() { _ = mResp.Body.Close() }()
			if mResp.StatusCode == http.StatusOK {
				mBody, _ := io.ReadAll(io.LimitReader(mResp.Body, 2<<20))
				var manifest cliReleaseManifest
				if json.Unmarshal(mBody, &manifest) == nil {
					details["skill_revision"] = manifest.SkillRevision
					details["latest_version"] = manifest.LatestVersion
					details["min_version"] = manifest.MinVersion
					if cmp, ok := client.CompareSemver(Version, manifest.LatestVersion); ok {
						details["update_available"] = cmp < 0
					}
					if cmp, ok := client.CompareSemver(Version, manifest.MinVersion); ok {
						details["update_required"] = cmp < 0
					}
				}
			}
		}
	}

	if !deviceSupported {
		return doctorCheck{
			Name:    "server",
			Status:  "warn",
			Code:    "DEVICE_FLOW_UNSUPPORTED",
			Message: fmt.Sprintf("Connected to %s, but server does not advertise RFC 8628 Device Flow yet", base),
			Hint:    "Upgrade the server for headless Linux device login, or use `ttapi login --loopback` on a desktop.",
			Details: details,
		}
	}
	return doctorCheck{
		Name:    "server",
		Status:  "pass",
		Code:    "SERVER_OK",
		Message: fmt.Sprintf("Connected to %s with RFC 8628 Device Flow support", base),
		Details: details,
	}
}

func (a *App) strictPublicHTTPClient() *http.Client {
	base := a.publicHTTPClient()
	cp := *base
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) == 0 {
			return nil
		}
		// Never allow cross-origin or scheme-downgrade redirects on public manifest/metadata/downloads.
		orig := via[0].URL
		if !strings.EqualFold(orig.Scheme, req.URL.Scheme) || !strings.EqualFold(orig.Host, req.URL.Host) {
			return fmt.Errorf("refusing cross-origin redirect from %s to %s", orig.Host, req.URL.Host)
		}
		if len(via) >= 3 {
			return errors.New("stopped after 3 redirects")
		}
		return nil
	}
	return &cp
}

func validSameOriginDownloadURL(baseURL, raw string) (string, error) {
	base, err := auth.ValidateTrustedBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	bu, _ := url.Parse(base)
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid artifact URL %q: %w", raw, err)
	}
	if !u.IsAbs() {
		if strings.HasPrefix(strings.TrimSpace(raw), "//") {
			return "", fmt.Errorf("refusing protocol-relative artifact URL %q", raw)
		}
		u = bu.ResolveReference(u)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("refusing unsafe artifact URL %q", u.String())
	}
	if !strings.EqualFold(bu.Scheme, u.Scheme) || !strings.EqualFold(bu.Host, u.Host) {
		return "", fmt.Errorf("refusing artifact URL %q outside server origin %s", u.String(), base)
	}
	if !strings.HasPrefix(u.Path, "/cli/downloads/") && !strings.HasPrefix(u.Path, "/api/v1/cli/downloads/") {
		return "", fmt.Errorf("unexpected artifact path %q", u.Path)
	}
	return u.String(), nil
}
