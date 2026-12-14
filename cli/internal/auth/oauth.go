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
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	defaultRefreshLeeway = 45 * time.Second
	defaultLoginTimeout  = 5 * time.Minute
)

// Metadata mirrors GET /api/v1/cli/oauth/metadata.
type Metadata struct {
	Resource                   string   `json:"resource"`
	ClientID                   string   `json:"client_id"`
	AuthorizationEndpoint      string   `json:"authorization_endpoint"`
	TokenEndpoint              string   `json:"token_endpoint"`
	RevocationEndpoint         string   `json:"revocation_endpoint"`
	ResponseTypesSupported     []string `json:"response_types_supported"`
	GrantTypesSupported        []string `json:"grant_types_supported"`
	CodeChallengeMethods       []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethods   []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported            []string `json:"scopes_supported"`
	SiteName                   string   `json:"site_name,omitempty"`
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

func (a *Authenticator) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now().UTC()
}

// FetchMetadata queries GET <baseURL>/api/v1/cli/oauth/metadata.
func (a *Authenticator) FetchMetadata(ctx context.Context, baseURL string) (Metadata, error) {
	base := NormalizeBaseURL(baseURL)
	if base == "" {
		return Metadata{}, errors.New("base URL is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/cli/oauth/metadata", nil)
	if err != nil {
		return Metadata{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return Metadata{}, fmt.Errorf("fetch cli oauth metadata: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Metadata{}, fmt.Errorf("read metadata response: %w", err)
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
	return meta, nil
}

// Login executes RFC 8252 loopback OAuth 2.1 Authorization Code + PKCE S256 login.
func (a *Authenticator) Login(ctx context.Context, opts LoginOptions) (LoginResult, error) {
	base := NormalizeBaseURL(opts.BaseURL)
	if base == "" {
		return LoginResult{}, errors.New("base URL is required (use --base-url or SUB2_BASE_URL)")
	}
	meta, err := a.FetchMetadata(ctx, base)
	if err != nil {
		return LoginResult{}, err
	}
	scopes := opts.Scopes
	if len(scopes) == 0 {
		scopes = meta.ScopesSupported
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
		_, _ = fmt.Fprintf(opts.StatusOut, "Open this URL in your browser to authorize Sub2 CLI:\n%s\n", authURL)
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
	creds := ProfileCredentials{
		BaseURL:         base,
		ClientID:        meta.ClientID,
		Resource:        meta.Resource,
		DeviceName:      deviceName,
		AccessToken:     tokenResp.AccessToken,
		RefreshToken:    tokenResp.RefreshToken,
		AccessExpiresAt: expiresAt,
		Scopes:          grantedScopes,
	}
	if err := a.Store.WithLock(func() error {
		return a.Store.Save(opts.Profile, creds)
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

// EnsureAccessToken returns a valid access token for profile, serializing any
// required refresh rotation under an OS advisory file lock so concurrent CLI
// invocations never replay a consumed refresh token.
func (a *Authenticator) EnsureAccessToken(ctx context.Context, profile string, forceRefresh bool) (ProfileCredentials, error) {
	creds, err := a.Store.Load(profile)
	if err != nil {
		return ProfileCredentials{}, err
	}
	if !forceRefresh && creds.IsAccessValid(a.now(), defaultRefreshLeeway) {
		return creds, nil
	}
	previousAccess := creds.AccessToken
	var updated ProfileCredentials
	err = a.Store.WithLock(func() error {
		// Re-read inside the cross-process lock: another process may have already rotated.
		latest, loadErr := a.Store.Load(profile)
		if loadErr != nil {
			return loadErr
		}
		if latest.IsAccessValid(a.now(), defaultRefreshLeeway) && (!forceRefresh || latest.AccessToken != previousAccess) {
			updated = latest
			return nil
		}
		if strings.TrimSpace(latest.RefreshToken) == "" {
			return errors.New("refresh token missing; run `sub2 login` again")
		}
		tokenURL := NormalizeBaseURL(latest.BaseURL) + "/api/v1/cli/oauth/token"
		clientID := latest.ClientID
		if clientID == "" {
			clientID = DefaultClient
		}
		resp, refreshErr := a.refreshToken(ctx, tokenURL, clientID, latest.Resource, latest.RefreshToken)
		if refreshErr != nil {
			// Never blindly retry a refresh token: server revokes the grant family on replay.
			return fmt.Errorf("refresh cli token (re-run `sub2 login` if revoked): %w", refreshErr)
		}
		latest.AccessToken = resp.AccessToken
		if strings.TrimSpace(resp.RefreshToken) != "" {
			latest.RefreshToken = resp.RefreshToken
		}
		latest.AccessExpiresAt = a.now().Add(time.Duration(resp.ExpiresIn) * time.Second)
		if fields := strings.Fields(resp.Scope); len(fields) > 0 {
			latest.Scopes = fields
		}
		if saveErr := a.Store.Save(profile, latest); saveErr != nil {
			return saveErr
		}
		updated = latest
		return nil
	})
	if err != nil {
		return ProfileCredentials{}, err
	}
	return updated, nil
}

// Logout revokes the remote grant best-effort and removes local credentials.
func (a *Authenticator) Logout(ctx context.Context, profile string) error {
	return a.Store.WithLock(func() error {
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
			_ = a.revokeToken(ctx, NormalizeBaseURL(creds.BaseURL)+"/api/v1/cli/oauth/revoke", clientID, token)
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
	return a.postTokenForm(ctx, tokenEndpoint, form)
}

func (a *Authenticator) refreshToken(ctx context.Context, tokenEndpoint, clientID, resource, refreshToken string) (TokenResponse, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refreshToken},
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	return a.postTokenForm(ctx, tokenEndpoint, form)
}

func (a *Authenticator) postTokenForm(ctx context.Context, endpoint string, form url.Values) (TokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return TokenResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return TokenResponse{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return TokenResponse{}, parseOAuthError(resp.StatusCode, body)
	}
	var out TokenResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return TokenResponse{}, fmt.Errorf("decode token response: %w", err)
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
	resp, err := a.httpClient().Do(req)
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

func parseOAuthError(status int, body []byte) error {
	var oe OAuthError
	if err := json.Unmarshal(body, &oe); err == nil && (oe.Code != "" || oe.Description != "") {
		oe.StatusCode = status
		return &oe
	}
	return &OAuthError{StatusCode: status, Description: strings.TrimSpace(string(body))}
}

// NormalizeBaseURL trims trailing slashes and whitespace from a server base URL.
func NormalizeBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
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
