package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultRefreshLeeway       = 5 * time.Minute
	refreshRecoveryWindow      = 10 * time.Minute
	maxRefreshRecoveryAttempts = 3
	defaultLoginTimeout        = 5 * time.Minute
)

// Metadata mirrors GET /api/v1/cli/oauth/metadata.
type Metadata struct {
	Resource                    string   `json:"resource"`
	ClientID                    string   `json:"client_id"`
	AuthorizationEndpoint       string   `json:"authorization_endpoint"`
	DeviceAuthorizationEndpoint string   `json:"device_authorization_endpoint,omitempty"`
	TokenEndpoint               string   `json:"token_endpoint"`
	RevocationEndpoint          string   `json:"revocation_endpoint"`
	ResponseTypesSupported      []string `json:"response_types_supported"`
	GrantTypesSupported         []string `json:"grant_types_supported"`
	RefreshRecoverySupported    bool     `json:"refresh_recovery_supported,omitempty"`
	CodeChallengeMethods        []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethods    []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported             []string `json:"scopes_supported"`
	SiteName                    string   `json:"site_name,omitempty"`
}

// TokenResponse mirrors POST /api/v1/cli/oauth/token.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// OAuthError represents an RFC 6749 error payload from OAuth endpoints.
type OAuthError struct {
	StatusCode  int
	Code        string `json:"error"`
	Description string `json:"error_description"`
	FromJSON    bool   `json:"-"`
}

func (e *OAuthError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("oauth error (%s): %s", e.Code, e.Description)
	}
	if e.Code != "" {
		return fmt.Sprintf("oauth error (%s)", e.Code)
	}
	return fmt.Sprintf("oauth request failed with HTTP %d", e.StatusCode)
}

// LoginOptions configures interactive loopback OAuth login.
type LoginOptions struct {
	BaseURL     string
	Profile     string
	Scopes      []string
	Preset      string
	DeviceName  string
	NoBrowser   bool
	Timeout     time.Duration
	OpenBrowser func(string) error
	StatusOut   io.Writer
}

// LoginResult summarizes a completed login without exposing raw token secrets.
type LoginResult struct {
	Profile         string    `json:"profile"`
	BaseURL         string    `json:"base_url"`
	DeviceName      string    `json:"device_name,omitempty"`
	Scopes          []string  `json:"scopes"`
	AccessExpiresAt time.Time `json:"access_expires_at"`
}

// Authenticator coordinates OAuth login, serialized refresh rotation, and revocation.
type Authenticator struct {
	Store      *Store
	HTTPClient *http.Client
	Now        func() time.Time
}

// NewAuthenticator creates an Authenticator with safe defaults.
func NewAuthenticator(store *Store) *Authenticator {
	return &Authenticator{
		Store:      store,
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
		Now:        func() time.Time { return time.Now().UTC() },
	}
}

func (a *Authenticator) httpClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// oauthHTTPClient returns an HTTP client that refuses automatic redirects so
// OAuth tokens and device codes are never silently redirected across origins.
func (a *Authenticator) oauthHTTPClient() *http.Client {
	base := a.httpClient()
	cp := *base
	cp.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cp
}

func (a *Authenticator) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now().UTC()
}

// FetchMetadata queries GET <baseURL>/api/v1/cli/oauth/metadata.
func (a *Authenticator) FetchMetadata(ctx context.Context, baseURL string) (Metadata, error) {
	base, err := ValidateTrustedBaseURL(baseURL)
	if err != nil {
		return Metadata{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/cli/oauth/metadata", nil)
	if err != nil {
		return Metadata{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.oauthHTTPClient().Do(req)
	if err != nil {
		return Metadata{}, fmt.Errorf("fetch cli oauth metadata: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Metadata{}, fmt.Errorf("read metadata response: %w", err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return Metadata{}, fmt.Errorf("unexpected redirect HTTP %d from oauth metadata endpoint", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return Metadata{}, parseOAuthError(resp.StatusCode, body)
	}
	var meta Metadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return Metadata{}, fmt.Errorf("decode metadata response: %w", err)
	}
	if meta.ClientID == "" || meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
		return Metadata{}, errors.New("incomplete cli oauth metadata returned by server")
	}
	if !IsSupportedClientID(meta.ClientID) {
		return Metadata{}, fmt.Errorf("unexpected oauth client_id %q in server metadata", meta.ClientID)
	}
	if meta.Resource != "" && !IsSupportedResourceURN(meta.Resource) {
		return Metadata{}, fmt.Errorf("unexpected oauth resource %q in server metadata", meta.Resource)
	}
	return meta, nil
}

// Login executes RFC 8252 loopback OAuth 2.1 Authorization Code + PKCE S256 login.
func (a *Authenticator) Login(ctx context.Context, opts LoginOptions) (LoginResult, error) {
	base := NormalizeBaseURL(opts.BaseURL)
	if base == "" {
		return LoginResult{}, errors.New("base URL is required (use --base-url or TTAPI_BASE_URL)")
	}
	meta, err := a.FetchMetadata(ctx, base)
	if err != nil {
		return LoginResult{}, err
	}
	scopes := opts.Scopes
	if len(scopes) == 0 {
		if strings.TrimSpace(opts.Preset) != "" {
			scopes, err = PresetScopes(opts.Preset, meta.ScopesSupported)
			if err != nil {
				return LoginResult{}, err
			}
		} else {
			scopes = meta.ScopesSupported
		}
	}
	if len(scopes) == 0 {
		return LoginResult{}, errors.New("no scopes available from server metadata")
	}
	deviceName := strings.TrimSpace(opts.DeviceName)
	if deviceName == "" {
		if host, hostErr := os.Hostname(); hostErr == nil {
			deviceName = strings.TrimSpace(host)
		}
	}

	pkce, err := GeneratePKCE()
	if err != nil {
		return LoginResult{}, err
	}
	state, err := GenerateState()
	if err != nil {
		return LoginResult{}, err
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return LoginResult{}, fmt.Errorf("listen on loopback port: %w", err)
	}
	defer func() { _ = ln.Close() }()

	redirectURI := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	authURL, err := buildAuthorizeURL(meta, redirectURI, scopes, state, pkce.Challenge, deviceName)
	if err != nil {
		return LoginResult{}, err
	}

	serverHost := extractServerHost(base)
	manageURL := buildManageDevicesURL(meta.AuthorizationEndpoint)
	siteName := sanitizeSiteName(meta.SiteName)

	type callbackOutcome struct {
		code string
		err  error
	}
	resultCh := make(chan callbackOutcome, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		isZh := preferChinese(r.Header.Get("Accept-Language"))
		q := r.URL.Query()
		gotState := q.Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			writeCallbackPage(w, http.StatusBadRequest, callbackPageData{
				Kind:       callbackKindError,
				Chinese:    isZh,
				SiteName:   siteName,
				DeviceName: deviceName,
				Profile:    opts.Profile,
				ServerHost: serverHost,
				ManageURL:  manageURL,
				ErrorCode:  "state_mismatch",
			})
			select {
			case resultCh <- callbackOutcome{err: errors.New("oauth callback state mismatch")}:
			default:
			}
			return
		}
		if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
			desc := strings.TrimSpace(q.Get("error_description"))
			writeCallbackPage(w, http.StatusOK, callbackPageData{
				Kind:       callbackKindCancelled,
				Chinese:    isZh,
				SiteName:   siteName,
				DeviceName: deviceName,
				Profile:    opts.Profile,
				ServerHost: serverHost,
				ManageURL:  manageURL,
				ErrorCode:  oauthErr,
				ErrorDesc:  desc,
			})
			select {
			case resultCh <- callbackOutcome{err: &OAuthError{StatusCode: http.StatusBadRequest, Code: oauthErr, Description: desc}}:
			default:
			}
			return
		}
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			writeCallbackPage(w, http.StatusBadRequest, callbackPageData{
				Kind:       callbackKindError,
				Chinese:    isZh,
				SiteName:   siteName,
				DeviceName: deviceName,
				Profile:    opts.Profile,
				ServerHost: serverHost,
				ManageURL:  manageURL,
				ErrorCode:  "missing_code",
			})
			select {
			case resultCh <- callbackOutcome{err: errors.New("oauth callback missing authorization code")}:
			default:
			}
			return
		}
		writeCallbackPage(w, http.StatusOK, callbackPageData{
			Kind:       callbackKindSuccess,
			Chinese:    isZh,
			SiteName:   siteName,
			DeviceName: deviceName,
			Profile:    opts.Profile,
			ServerHost: serverHost,
			ManageURL:  manageURL,
		})
		select {
		case resultCh <- callbackOutcome{code: code}:
		default:
		}
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	if opts.StatusOut != nil {
		_, _ = fmt.Fprintf(opts.StatusOut, "Open this URL in your browser to authorize TTAPI CLI:\n%s\n", authURL)
	}
	if !opts.NoBrowser {
		opener := opts.OpenBrowser
		if opener == nil {
			opener = openSystemBrowser
		}
		if openErr := opener(authURL); openErr != nil && opts.StatusOut != nil {
			_, _ = fmt.Fprintf(opts.StatusOut, "Could not launch browser automatically (%v); open the URL above manually.\n", openErr)
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultLoginTimeout
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var code string
	select {
	case out := <-resultCh:
		if out.err != nil {
			return LoginResult{}, out.err
		}
		code = out.code
	case <-waitCtx.Done():
		return LoginResult{}, fmt.Errorf("waiting for browser authorization: %w", waitCtx.Err())
	}

	tokenResp, err := a.exchangeCode(ctx, meta.TokenEndpoint, meta.ClientID, meta.Resource, code, redirectURI, pkce.Verifier)
	if err != nil {
		return LoginResult{}, err
	}
	expiresAt := a.now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	grantedScopes := strings.Fields(tokenResp.Scope)
	sessionID, err := randomHexID(16)
	if err != nil {
		return LoginResult{}, err
	}
	creds := ProfileCredentials{
		BaseURL:         base,
		ClientID:        meta.ClientID,
		Resource:        meta.Resource,
		DeviceName:      deviceName,
		AccessToken:     tokenResp.AccessToken,
		RefreshToken:    tokenResp.RefreshToken,
		AccessExpiresAt: expiresAt,
		Scopes:          grantedScopes,
		SessionID:       sessionID,
	}
	if err := a.Store.WithLockContext(ctx, func() error {
		if err := a.Store.Save(opts.Profile, creds); err != nil {
			return err
		}
		a.Store.CleanupLegacyProfile(opts.Profile)
		_ = a.Store.BumpProfileGeneration(opts.Profile)
		return nil
	}); err != nil {
		return LoginResult{}, err
	}

	return LoginResult{
		Profile:         normalizeProfile(opts.Profile),
		BaseURL:         base,
		DeviceName:      deviceName,
		Scopes:          grantedScopes,
		AccessExpiresAt: expiresAt,
	}, nil
}

var refreshAttemptPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{16,128}$`)

// RefreshRecoveryPending reports whether the same logical refresh can be retried.
func (c ProfileCredentials) RefreshRecoveryPending(now time.Time) bool {
	return !c.RefreshUncertain && refreshAttemptPattern.MatchString(c.RefreshAttemptID) && !c.RefreshStartedAt.IsZero() &&
		!now.Before(c.RefreshStartedAt) && now.Sub(c.RefreshStartedAt) <= refreshRecoveryWindow &&
		c.RefreshAttemptCount >= 0 && c.RefreshAttemptCount < maxRefreshRecoveryAttempts
}

// IsRefreshUncertain reports whether credentials cannot safely auto-refresh.
func (c ProfileCredentials) IsRefreshUncertain(now time.Time) bool {
	return c.RefreshUncertain || ((c.RefreshInFlight || strings.TrimSpace(c.RefreshAttemptID) != "") && !c.RefreshRecoveryPending(now))
}

func (c *ProfileCredentials) finishRefresh(uncertain bool) {
	c.RefreshInFlight = false
	c.RefreshUncertain = uncertain
	c.RefreshAttemptID = ""
	c.RefreshAttemptCount = 0
	c.RefreshStartedAt = time.Time{}
}

func (c *ProfileCredentials) failRefresh(err error, wroteRequest bool) {
	c.RefreshInFlight = false
	var oe *OAuthError
	isOAuthErr := errors.As(err, &oe)
	if !wroteRequest || (isOAuthErr && oe.StatusCode == http.StatusTooManyRequests) {
		if c.RefreshAttemptCount <= 1 {
			c.finishRefresh(false)
		} else {
			c.RefreshAttemptCount--
		}
		return
	}
	if isOAuthErr {
		switch oe.Code {
		case "invalid_grant", "access_denied", "invalid_client", "unauthorized_client", "invalid_scope":
			c.finishRefresh(true)
			return
		}
	}
	if c.RefreshAttemptCount >= maxRefreshRecoveryAttempts {
		c.finishRefresh(true)
	}
}

// EnsureAccessToken returns a valid access token for profile, serializing any
// required refresh rotation under an OS advisory file lock so concurrent CLI
// invocations only retry an interrupted rotation with its original attempt ID.
func (a *Authenticator) EnsureAccessToken(ctx context.Context, profile string, forceRefresh bool) (ProfileCredentials, error) {
	return a.ensureAccessToken(ctx, profile, forceRefresh, "", "", "")
}

// EnsureAccessTokenForFailed performs a serialized force-refresh on 401 only if
// the stored profile still belongs to the same server and login session.
func (a *Authenticator) EnsureAccessTokenForFailed(ctx context.Context, profile, failedBaseURL, failedSessionID, failedAccessToken string) (ProfileCredentials, error) {
	return a.ensureAccessToken(ctx, profile, true, failedBaseURL, failedSessionID, failedAccessToken)
}

func (a *Authenticator) ensureAccessToken(ctx context.Context, profile string, forceRefresh bool, failedBaseURL, failedSessionID, failedAccessToken string) (ProfileCredentials, error) {
	creds, err := a.Store.Load(profile)
	if err != nil {
		return ProfileCredentials{}, err
	}
	// Only reject already-confirmed uncertain state outside the lock; if another
	// process currently holds the lock with RefreshInFlight=true, fall through
	// to acquire the lock and re-read once the active refresh completes.
	if creds.RefreshUncertain {
		return ProfileCredentials{}, ErrRefreshUncertain
	}
	if !forceRefresh && !creds.RefreshInFlight && creds.RefreshAttemptID == "" && creds.IsAccessValid(a.now(), defaultRefreshLeeway) {
		return creds, nil
	}
	previousAccess := failedAccessToken
	if previousAccess == "" {
		previousAccess = creds.AccessToken
	}
	var updated ProfileCredentials
	err = a.Store.WithLockContext(ctx, func() error {
		// Re-read inside the cross-process lock: another process may have already rotated.
		latest, loadErr := a.Store.Load(profile)
		if loadErr != nil {
			return loadErr
		}
		if latest.RefreshUncertain {
			return ErrRefreshUncertain
		}
		// Still in-flight or holding an expired/exhausted attempt ID after acquiring
		// the exclusive lock cannot be safely replayed with a fresh attempt ID.
		now := a.now()
		recovering := latest.RefreshRecoveryPending(now)
		if latest.IsRefreshUncertain(now) {
			latest.finishRefresh(true)
			if err := a.Store.Save(profile, latest); err != nil {
				return errors.Join(ErrRefreshUncertain, err)
			}
			return ErrRefreshUncertain
		}
		// On 401 retry, verify server and login session continuity before reusing or rotating.
		if failedBaseURL != "" || failedSessionID != "" {
			if failedBaseURL != "" && NormalizeBaseURL(latest.BaseURL) != NormalizeBaseURL(failedBaseURL) {
				return ErrProfileChanged
			}
			if (failedSessionID != "" || latest.SessionID != "") && latest.SessionID != failedSessionID {
				return ErrProfileChanged
			}
		}
		if !recovering && latest.IsAccessValid(now, defaultRefreshLeeway) && (!forceRefresh || latest.AccessToken != previousAccess) {
			updated = latest
			return nil
		}
		if strings.TrimSpace(latest.RefreshToken) == "" {
			return errors.New("refresh token missing; run `ttapi login` again")
		}
		base, baseErr := ValidateTrustedBaseURL(latest.BaseURL)
		if baseErr != nil {
			return baseErr
		}
		tokenURL := base + "/api/v1/cli/oauth/token"
		clientID := latest.ClientID
		if clientID == "" {
			clientID = DefaultClient
		}
		oldRT := latest.RefreshToken
		// Mark refresh_in_flight before sending the refresh token so a crash or lost
		// response never causes a subsequent process to blindly replay a consumed RT.
		if recovering {
			latest.RefreshAttemptCount++
		} else {
			id, err := randomHexID(16)
			if err != nil {
				return err
			}
			latest.RefreshAttemptID = id
			latest.RefreshAttemptCount = 1
			latest.RefreshStartedAt = now
		}
		latest.RefreshInFlight = true
		if markErr := a.Store.Save(profile, latest); markErr != nil {
			return markErr
		}

		resp, wroteRequest, refreshErr := a.refreshToken(ctx, tokenURL, clientID, latest.Resource, oldRT, latest.RefreshAttemptID)
		if refreshErr != nil {
			latest.failRefresh(refreshErr, wroteRequest)
			if saveErr := a.Store.Save(profile, latest); saveErr != nil {
				return errors.Join(refreshErr, saveErr)
			}
			return fmt.Errorf("refresh cli token (re-run `ttapi login` if revoked): %w", refreshErr)
		}
		// Rotating-RT contract: refresh response MUST carry a fresh, distinct refresh_token.
		newRT := strings.TrimSpace(resp.RefreshToken)
		if newRT == "" || newRT == oldRT {
			latest.finishRefresh(true)
			saveErr := a.Store.Save(profile, latest)
			target := resp.AccessToken
			if strings.TrimSpace(target) == "" {
				target = oldRT
			}
			_ = a.revokeToken(ctx, base+"/api/v1/cli/oauth/revoke", clientID, target)
			if saveErr != nil {
				return errors.Join(ErrRefreshUncertain, saveErr)
			}
			return ErrRefreshUncertain
		}
		latest.AccessToken = resp.AccessToken
		latest.RefreshToken = newRT
		latest.AccessExpiresAt = a.now().Add(time.Duration(resp.ExpiresIn) * time.Second)
		if fields := strings.Fields(resp.Scope); len(fields) > 0 {
			latest.Scopes = fields
		}
		latest.finishRefresh(false)
		if saveErr := a.Store.Save(profile, latest); saveErr != nil {
			// Best-effort revoke the newly issued token so it is not left orphaned.
			_ = a.revokeToken(ctx, base+"/api/v1/cli/oauth/revoke", clientID, newRT)
			return saveErr
		}
		a.Store.CleanupLegacyProfile(profile)
		updated = latest
		return nil
	})
	if err != nil {
		return ProfileCredentials{}, err
	}
	return updated, nil
}

// Logout revokes the remote grant best-effort and removes local credentials and any pending login.
func (a *Authenticator) Logout(ctx context.Context, profile string) error {
	return a.Store.WithLockContext(ctx, func() error {
		_ = a.Store.DeletePending(profile)
		creds, err := a.Store.Load(profile)
		if errors.Is(err, ErrNotLoggedIn) {
			return nil
		}
		if err != nil {
			return err
		}
		token := creds.RefreshToken
		if token == "" {
			token = creds.AccessToken
		}
		if token != "" && creds.BaseURL != "" {
			clientID := creds.ClientID
			if clientID == "" {
				clientID = DefaultClient
			}
			if base, bErr := ValidateTrustedBaseURL(creds.BaseURL); bErr == nil {
				_ = a.revokeToken(ctx, base+"/api/v1/cli/oauth/revoke", clientID, token)
			}
		}
		return a.Store.Delete(profile)
	})
}

func (a *Authenticator) exchangeCode(ctx context.Context, tokenEndpoint, clientID, resource, code, redirectURI, verifier string) (TokenResponse, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	return a.postTokenForm(ctx, tokenEndpoint, form, nil)
}

func (a *Authenticator) refreshToken(ctx context.Context, tokenEndpoint, clientID, resource, refreshToken, attemptID string) (TokenResponse, bool, error) {
	form := url.Values{
		"grant_type":         {"refresh_token"},
		"client_id":          {clientID},
		"refresh_token":      {refreshToken},
		"refresh_attempt_id": {attemptID},
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaderField: func(string, []string) { wrote.Store(true) },
		WroteHeaders:     func() { wrote.Store(true) },
		WroteRequest:     func(httptrace.WroteRequestInfo) { wrote.Store(true) },
	})
	resp, err := a.postTokenForm(ctx, tokenEndpoint, form, &wrote)
	return resp, wrote.Load(), err
}

func (a *Authenticator) postTokenForm(ctx context.Context, endpoint string, form url.Values, wrote *atomic.Bool) (TokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.oauthHTTPClient().Do(req)
	if err != nil {
		return TokenResponse{}, err
	}
	if wrote != nil {
		// A response is conclusive even when a custom transport omits trace hooks.
		wrote.Store(true)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if resp.StatusCode == http.StatusTooManyRequests {
			return TokenResponse{}, parseOAuthError(resp.StatusCode, nil)
		}
		return TokenResponse{}, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return TokenResponse{}, fmt.Errorf("unexpected redirect HTTP %d from token endpoint", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return TokenResponse{}, parseOAuthError(resp.StatusCode, body, form.Get("refresh_token"), form.Get("refresh_attempt_id"), form.Get("code"), form.Get("code_verifier"), form.Get("device_code"))
	}
	var out TokenResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return TokenResponse{}, fmt.Errorf("decode token response: %w", err)
	}
	if oldRT := form.Get("refresh_token"); oldRT != "" {
		if newRT := strings.TrimSpace(out.RefreshToken); newRT == "" || newRT == oldRT {
			// The caller revokes a broken rotation even if the AT is missing too.
			return out, nil
		}
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return TokenResponse{}, errors.New("token response missing access_token")
	}
	return out, nil
}

func (a *Authenticator) revokeToken(ctx context.Context, endpoint, clientID, token string) error {
	form := url.Values{
		"client_id": {clientID},
		"token":     {token},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.oauthHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return nil
}

func buildAuthorizeURL(meta Metadata, redirectURI string, scopes []string, state, challenge, deviceName string) (string, error) {
	u, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("invalid authorization_endpoint in server metadata")
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", meta.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if meta.Resource != "" {
		q.Set("resource", meta.Resource)
	}
	if deviceName != "" {
		q.Set("device_name", deviceName)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

var knownOAuthErrorMessages = map[string]string{
	"authorization_pending":   "The authorization request is still pending",
	"slow_down":               "Polling too frequently; waiting longer before retrying",
	"access_denied":           "Authorization request was denied",
	"expired_token":           "Authorization code or device code has expired",
	"invalid_grant":           "Authorization code, device code, or refresh token is invalid, expired, or already used",
	"invalid_client":          "Unknown or invalid OAuth client",
	"invalid_scope":           "Requested scope is unsupported or invalid",
	"invalid_request":         "Malformed or unsupported OAuth request",
	"unsupported_grant_type":  "Server does not support this OAuth grant type",
	"temporarily_unavailable": "OAuth service is temporarily unavailable",
	"server_error":            "Server encountered an OAuth error",
}

func sanitizeOAuthCode(raw string) string {
	code := strings.ToLower(strings.TrimSpace(raw))
	if len(code) > 64 {
		code = code[:64]
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return ""
		}
	}
	return code
}

func scrubCLISecrets(text string, secrets ...string) string {
	out := text
	for _, s := range secrets {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = strings.ReplaceAll(out, trimmed, "[REDACTED]")
		}
	}
	for _, prefix := range []string{
		"ttapi_dc_", "ttapi_at_", "ttapi_rt_", "ttapi_code_",
		"ttai_dc_", "ttai_at_", "ttai_rt_", "ttai_code_",
		"s2cli_dc_", "s2cli_at_", "s2cli_rt_", "s2cli_code_",
	} {
		for {
			idx := strings.Index(out, prefix)
			if idx < 0 {
				break
			}
			end := idx + len(prefix)
			for end < len(out) {
				ch := out[end]
				if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
					end++
					continue
				}
				break
			}
			out = out[:idx] + "[REDACTED]" + out[end:]
		}
	}
	if len(out) > 240 {
		out = out[:240]
	}
	return out
}

func parseOAuthError(status int, body []byte, redactions ...string) error {
	var oe OAuthError
	if err := json.Unmarshal(body, &oe); err == nil && (oe.Code != "" || oe.Description != "") {
		oe.StatusCode = status
		oe.FromJSON = true
		oe.Code = sanitizeOAuthCode(oe.Code)
		if msg, ok := knownOAuthErrorMessages[oe.Code]; ok {
			oe.Description = msg
		} else {
			oe.Description = scrubCLISecrets(strings.TrimSpace(oe.Description), redactions...)
			if oe.Description == "" {
				oe.Description = fmt.Sprintf("server returned HTTP %d", status)
			}
		}
		return &oe
	}
	// Never echo arbitrary raw response bodies (e.g. proxy HTML or unexpected payloads).
	return &OAuthError{StatusCode: status, Description: fmt.Sprintf("server returned HTTP %d", status)}
}

// NormalizeBaseURL trims trailing slashes and whitespace from a server base URL.
func NormalizeBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// ValidateTrustedBaseURL enforces HTTPS for non-loopback servers and rejects
// userinfo, queries, fragments, or unexpected path segments.
func ValidateTrustedBaseURL(raw string) (string, error) {
	trimmed := NormalizeBaseURL(raw)
	if trimmed == "" {
		return "", errors.New("base URL is required (use --base-url or TTAPI_BASE_URL)")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(trimmed, "#") {
		return "", fmt.Errorf("invalid server base URL %q", trimmed)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(scheme == "http" && isLoopbackHost(u.Hostname())) {
		return "", fmt.Errorf("server base URL must use https:// (got %q)", trimmed)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("server base URL must be an origin without path segments (got %q)", trimmed)
	}
	return scheme + "://" + u.Host, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validateSameOriginEndpoint(baseOrigin, endpoint, expectedPath string) error {
	b, err := url.Parse(baseOrigin)
	if err != nil || b.Host == "" {
		return errors.New("invalid trusted base origin")
	}
	e, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || e.Host == "" || e.User != nil || e.RawQuery != "" || e.Fragment != "" {
		return fmt.Errorf("invalid oauth endpoint %q returned by server", endpoint)
	}
	if !strings.EqualFold(b.Scheme, e.Scheme) || !strings.EqualFold(b.Host, e.Host) {
		return fmt.Errorf("refusing cross-origin oauth endpoint %q (configured base is %s; point --base-url at the canonical API origin)", endpoint, baseOrigin)
	}
	if expectedPath != "" && e.Path != expectedPath {
		return fmt.Errorf("unexpected oauth endpoint path %q (expected %s)", e.Path, expectedPath)
	}
	return nil
}

func validateVerificationURI(authEndpoint, verificationURI string) error {
	ae, err := url.Parse(strings.TrimSpace(authEndpoint))
	if err != nil || ae.Host == "" {
		return errors.New("invalid authorization_endpoint in metadata")
	}
	vu, err := url.Parse(strings.TrimSpace(verificationURI))
	if err != nil || vu.Host == "" || vu.User != nil || vu.RawQuery != "" || vu.Fragment != "" {
		return errors.New("invalid verification_uri returned by server")
	}
	if !strings.EqualFold(ae.Scheme, vu.Scheme) || !strings.EqualFold(ae.Host, vu.Host) {
		return fmt.Errorf("verification_uri origin mismatch (%q vs %q)", verificationURI, authEndpoint)
	}
	if !strings.HasSuffix(vu.Path, "/oauth/cli/device") {
		return fmt.Errorf("unexpected verification_uri path %q", vu.Path)
	}
	return nil
}

func openSystemBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}
