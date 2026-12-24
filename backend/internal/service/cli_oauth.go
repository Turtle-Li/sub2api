package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
)

const (
	CLIClientID                  = "ttapi_cli"
	LegacyTTAIClientID           = "ttai_cli"
	LegacyCLIClientID            = "sub2_cli"
	CLIClientName                = "TTAPI CLI"
	CLIResource                  = "urn:ttapi:cli:v1"
	LegacyTTAIResource           = "urn:ttai:cli:v1"
	LegacyCLIResource            = "urn:sub2api:cli:v1"
	CLIAccessTokenPrefix         = "ttapi_at_"
	LegacyTTAIAccessTokenPrefix  = "ttai_at_"
	LegacyCLIAccessTokenPrefix   = "s2cli_at_"
	CLIRefreshTokenPrefix        = "ttapi_rt_"
	LegacyTTAIRefreshTokenPrefix = "ttai_rt_"
	LegacyCLIRefreshTokenPrefix  = "s2cli_rt_"
	CLIAuthCodePrefix            = "ttapi_code_"
	LegacyTTAIAuthCodePrefix     = "ttai_code_"
	LegacyCLIAuthCodePrefix      = "s2cli_code_"
	AuditAuthMethodCLIOAuth      = "cli_oauth"
	CLIOAuthGrantLimit           = 20
	CLIOAuthAccessLifetime       = 12 * time.Hour
	CLIOAuthCodeLifetime         = 5 * time.Minute
	CLIOAuthGrantLifetime        = 30 * 24 * time.Hour
	CLIOAuthGrantMaxLifetime     = 180 * 24 * time.Hour

	CLIOAuthRefreshRecoveryWindow      = 10 * time.Minute
	CLIOAuthRefreshRecoveryMaxAttempts = 3
	CLIOAuthRefreshAttemptIDMinLen     = 16
	CLIOAuthRefreshAttemptIDMaxLen     = 128
	// last_used_at is advisory; writing it once per interval keeps requests read-only.
	CLIOAuthTouchInterval = time.Minute
)

func IsSupportedCLIClientID(id string) bool {
	return id == CLIClientID || id == LegacyTTAIClientID || id == LegacyCLIClientID
}

func IsSupportedCLIResource(res string) bool {
	return res == CLIResource || res == LegacyTTAIResource || res == LegacyCLIResource
}

func HasCLIAccessTokenPrefix(raw string) bool {
	return strings.HasPrefix(raw, CLIAccessTokenPrefix) || strings.HasPrefix(raw, LegacyTTAIAccessTokenPrefix) || strings.HasPrefix(raw, LegacyCLIAccessTokenPrefix)
}

func IsValidCLIAccessToken(raw string) bool {
	return validMCPOAuthSecret(raw, CLIAccessTokenPrefix) || validMCPOAuthSecret(raw, LegacyTTAIAccessTokenPrefix) || validMCPOAuthSecret(raw, LegacyCLIAccessTokenPrefix)
}

func IsValidCLIRefreshToken(raw string) bool {
	return validMCPOAuthSecret(raw, CLIRefreshTokenPrefix) || validMCPOAuthSecret(raw, LegacyTTAIRefreshTokenPrefix) || validMCPOAuthSecret(raw, LegacyCLIRefreshTokenPrefix)
}

func IsValidCLIAuthCode(raw string) bool {
	return validMCPOAuthSecret(raw, CLIAuthCodePrefix) || validMCPOAuthSecret(raw, LegacyTTAIAuthCodePrefix) || validMCPOAuthSecret(raw, LegacyCLIAuthCodePrefix)
}

func resolveCLIResource(clientID, requested string) string {
	if requested != "" {
		return requested
	}
	if clientID == LegacyTTAIClientID {
		return LegacyTTAIResource
	}
	if clientID == LegacyCLIClientID {
		return LegacyCLIResource
	}
	return CLIResource
}

var (
	ErrCLIOAuthInvalidToken  = infraerrors.Unauthorized("INVALID_CLI_TOKEN", "CLI access token is invalid or expired")
	ErrCLIOAuthNotFound      = errors.New("CLI OAuth record not found")
	ErrCLIOAuthGrantLimit    = infraerrors.Conflict("CLI_GRANT_LIMIT", "Revoke an existing CLI authorization before authorizing another client (maximum 20 active authorizations)")
	ErrCLIOAuthGrantNotFound = infraerrors.NotFound("CLI_GRANT_NOT_FOUND", "CLI authorization not found")
)

type CLIOAuthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *CLIOAuthError) Error() string { return e.Code + ": " + e.Description }

func cliOAuthError(code, description string) error {
	return &CLIOAuthError{Code: code, Description: description}
}

type CLIOAuthAuthorizeInput struct {
	ResponseType        string `json:"response_type"`
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Resource            string `json:"resource"`
	DeviceName          string `json:"device_name"`
}

type CLIOAuthConsentInput struct {
	Authorization CLIOAuthAuthorizeInput `json:"authorization"`
	Approved      bool                   `json:"approved"`
	Scopes        []string               `json:"scopes"`
}

type CLIOAuthConsent struct {
	ClientID        string             `json:"client_id"`
	ClientName      string             `json:"client_name"`
	RedirectURI     string             `json:"redirect_uri"`
	Resource        string             `json:"resource"`
	DeviceName      string             `json:"device_name"`
	RequestedScopes []useraccess.Scope `json:"requested_scopes"`
}

type CLIOAuthGrant struct {
	ID              string     `json:"id"`
	ClientID        string     `json:"client_id"`
	ClientName      string     `json:"client_name"`
	Scopes          []string   `json:"scopes"`
	DeviceName      string     `json:"device_name"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       time.Time  `json:"expires_at"`
	LastUsedAt      *time.Time `json:"last_used_at"`
	RevokedAt       *time.Time `json:"revoked_at"`
	Invalidated     bool       `json:"invalidated"`
	PendingExchange bool       `json:"pending_exchange,omitempty"`
	UserID          int64      `json:"-"`
	TokenVersion    int64      `json:"-"`
	Resource        string     `json:"-"`
}

type CLIPrincipal struct {
	Grant           *CLIOAuthGrant
	User            *User
	AccessExpiresAt time.Time
}
type CLIOAuthTokenInput struct {
	GrantType        string `json:"grant_type"`
	ClientID         string `json:"client_id"`
	Code             string `json:"code"`
	RedirectURI      string `json:"redirect_uri"`
	CodeVerifier     string `json:"code_verifier"`
	RefreshToken     string `json:"refresh_token"`
	RefreshAttemptID string `json:"refresh_attempt_id,omitempty"`
	DeviceCode       string `json:"device_code"`
	Resource         string `json:"resource"`
	Scope            string `json:"scope"`
}

type CLIOAuthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// Authorization codes and credentials contain digests only; bearer secrets are
// returned directly to the client and never reach persistence.
type CLIOAuthCode struct {
	Hash, GrantID, ClientID, RedirectURI, Resource, CodeChallenge string
	ExpiresAt                                                     time.Time
	ConsumedAt                                                    *time.Time
}

type CLIOAuthCredential struct {
	Hash, GrantID, Kind string
	ExpiresAt           time.Time
	UsedAt              *time.Time
}

type CLIOAuthRepository interface {
	CreateAuthorization(context.Context, *CLIOAuthGrant, *CLIOAuthCode, int) error
	GetCode(context.Context, string) (*CLIOAuthCode, error)
	GetCredential(context.Context, string) (*CLIOAuthCredential, error)
	GetGrant(context.Context, string) (*CLIOAuthGrant, error)
	// ExchangeCode and RotateRefresh atomically consume and issue credentials.
	// Replays outside bounded same-attempt recovery commit family revocation.
	ExchangeCode(context.Context, string, string, time.Time, *CLIOAuthCredential, *CLIOAuthCredential) error
	RotateRefresh(ctx context.Context, hash, grantID, attemptHash string, at time.Time, access, refresh *CLIOAuthCredential) error
	TouchGrant(context.Context, string, time.Time) error
	ListGrants(context.Context, int64) ([]*CLIOAuthGrant, error)
	RevokeGrant(context.Context, int64, string, time.Time) error
}

type CLIOAuthService struct {
	repo  CLIOAuthRepository
	users UserRepository
}

func NewCLIOAuthService(repo CLIOAuthRepository, users UserRepository) *CLIOAuthService {
	return &CLIOAuthService{repo: repo, users: users}
}

func validCLIRedirectURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") || u.User != nil || u.Path != "/callback" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return false
	}
	host := u.Hostname()
	if host == "::1" {
		host = "[::1]"
	}
	return raw == "http://"+host+":"+u.Port()+"/callback"
}
func (s *CLIOAuthService) validateAuthorization(ctx context.Context, userID int64, input CLIOAuthAuthorizeInput) (*CLIOAuthConsent, *User, error) {
	if !IsSupportedCLIClientID(input.ClientID) {
		return nil, nil, cliOAuthError("invalid_client", "Unknown client")
	}
	if !validCLIRedirectURI(input.RedirectURI) {
		return nil, nil, cliOAuthError("invalid_request", "Expected a loopback callback URI with an explicit port")
	}
	if input.ResponseType != "code" {
		return nil, nil, cliOAuthError("unsupported_response_type", "Expected response_type=code")
	}
	if input.Resource != "" && !IsSupportedCLIResource(input.Resource) {
		return nil, nil, cliOAuthError("invalid_target", "Invalid CLI resource")
	}
	if input.State == "" || len(input.State) > 2048 || utf8.RuneCountInString(input.DeviceName) > 120 || strings.IndexFunc(input.DeviceName, unicode.IsControl) >= 0 {
		return nil, nil, cliOAuthError("invalid_request", "Invalid state or device name")
	}
	if input.CodeChallengeMethod != "S256" || !validMCPOAuthSecret(input.CodeChallenge, "") {
		return nil, nil, cliOAuthError("invalid_request", "A valid S256 challenge is required")
	}
	ids, err := useraccess.Parse(input.Scope)
	if err != nil {
		return nil, nil, cliOAuthError("invalid_scope", "Unsupported or empty scope")
	}
	user, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, ErrUserNotFound) || (err == nil && !cliUserEligible(user)) {
		return nil, nil, cliOAuthError("access_denied", "User cannot authorize CLI access")
	}
	if err != nil {
		return nil, nil, err
	}
	resolvedResource := resolveCLIResource(input.ClientID, input.Resource)
	consent := &CLIOAuthConsent{ClientID: input.ClientID, ClientName: CLIClientName, Resource: resolvedResource, RedirectURI: input.RedirectURI, DeviceName: input.DeviceName}
	for _, id := range ids {
		v, _ := useraccess.Metadata(id)
		consent.RequestedScopes = append(consent.RequestedScopes, v)
	}
	return consent, user, nil
}
func cliUserEligible(u *User) bool {
	return u != nil && u.IsActive() && u.DeletedAt == nil && !IsTeamPrincipalEmail(u.Email)
}
func (s *CLIOAuthService) Preview(ctx context.Context, uid int64, input CLIOAuthAuthorizeInput) (*CLIOAuthConsent, error) {
	p, _, e := s.validateAuthorization(ctx, uid, input)
	return p, e
}
func (s *CLIOAuthService) Decide(ctx context.Context, uid int64, input CLIOAuthConsentInput) (string, error) {
	consent, user, err := s.validateAuthorization(ctx, uid, input.Authorization)
	if err != nil {
		return "", err
	}
	redirect, _ := url.Parse(consent.RedirectURI)
	query := url.Values{"state": {input.Authorization.State}}
	if !input.Approved {
		query.Set("error", "access_denied")
		redirect.RawQuery = query.Encode()
		return redirect.String(), nil
	}
	if !useraccess.Validate(input.Scopes) {
		return "", cliOAuthError("invalid_scope", "Invalid approved scopes")
	}
	for _, id := range input.Scopes {
		if !slices.ContainsFunc(consent.RequestedScopes, func(v useraccess.Scope) bool { return v.ID == id }) {
			return "", cliOAuthError("invalid_scope", "Approved scopes exceed requested scopes")
		}
	}
	id, err := mcpOAuthSecret("")
	if err != nil {
		return "", err
	}
	rawCode, err := mcpOAuthSecret(CLIAuthCodePrefix)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	grant := &CLIOAuthGrant{ID: id, ClientID: input.Authorization.ClientID, ClientName: CLIClientName,
		UserID: user.ID, TokenVersion: resolvedTokenVersion(user), Resource: consent.Resource,
		Scopes: slices.Clone(input.Scopes), DeviceName: consent.DeviceName, CreatedAt: now, ExpiresAt: now.Add(CLIOAuthGrantLifetime)}
	code := &CLIOAuthCode{Hash: hashMCPOAuthSecret(rawCode), GrantID: grant.ID, ClientID: grant.ClientID,
		RedirectURI: input.Authorization.RedirectURI, Resource: consent.Resource, CodeChallenge: input.Authorization.CodeChallenge,
		ExpiresAt: now.Add(CLIOAuthCodeLifetime)}
	if err := s.repo.CreateAuthorization(ctx, grant, code, CLIOAuthGrantLimit); err != nil {
		return "", err
	}
	query.Set("code", rawCode)
	redirect.RawQuery = query.Encode()
	return redirect.String(), nil
}

func nextCLIOAuthGrantExpiry(grant *CLIOAuthGrant, now time.Time) time.Time {
	expiry := now.Add(CLIOAuthGrantLifetime)
	if limit := grant.CreatedAt.Add(CLIOAuthGrantMaxLifetime); expiry.After(limit) {
		expiry = limit
	}
	if expiry.Before(grant.ExpiresAt) {
		return grant.ExpiresAt
	}
	return expiry
}

// ExtendedForRefresh applies the same policy to the issuance snapshot and the locked row.
func (g CLIOAuthGrant) ExtendedForRefresh(now time.Time) CLIOAuthGrant {
	g.ExpiresAt = nextCLIOAuthGrantExpiry(&g, now)
	return g
}

func isValidCLIRefreshAttemptID(raw string) bool {
	if len(raw) < CLIOAuthRefreshAttemptIDMinLen || len(raw) > CLIOAuthRefreshAttemptIDMaxLen {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func (s *CLIOAuthService) Token(ctx context.Context, input CLIOAuthTokenInput) (*CLIOAuthTokenResponse, error) {
	if input.RefreshAttemptID != "" && (input.GrantType != "refresh_token" || !isValidCLIRefreshAttemptID(input.RefreshAttemptID)) {
		return nil, cliOAuthError("invalid_request", "Invalid refresh_attempt_id")
	}
	if !IsSupportedCLIClientID(input.ClientID) {
		return nil, cliOAuthError("invalid_client", "Unknown client")
	}
	if input.Resource != "" && !IsSupportedCLIResource(input.Resource) {
		return nil, cliOAuthError("invalid_target", "Invalid CLI resource")
	}
	if input.Scope != "" {
		return nil, cliOAuthError("invalid_scope", "Scopes are fixed at consent")
	}
	if input.GrantType == CLIOAuthDeviceGrantType {
		return s.exchangeDeviceToken(ctx, input)
	}
	if input.DeviceCode != "" {
		return nil, cliOAuthError("invalid_request", "Unexpected device_code parameter for this grant type")
	}
	if input.GrantType != "authorization_code" && input.GrantType != "refresh_token" {
		return nil, cliOAuthError("unsupported_grant_type", "Unsupported grant type")
	}
	var grantID, credentialHash string
	if input.GrantType == "authorization_code" {
		if !IsValidCLIAuthCode(input.Code) || !validMCPCodeVerifier(input.CodeVerifier) {
			return nil, cliOAuthError("invalid_grant", "Invalid authorization code or verifier")
		}
		credentialHash = hashMCPOAuthSecret(input.Code)
		code, err := s.repo.GetCode(ctx, credentialHash)
		if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && code == nil) {
			return nil, cliOAuthError("invalid_grant", "Invalid authorization code")
		}
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(input.CodeVerifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if code.ClientID != input.ClientID || code.RedirectURI != input.RedirectURI || !IsSupportedCLIResource(code.Resource) || (input.Resource != "" && code.Resource != input.Resource) || subtle.ConstantTimeCompare([]byte(challenge), []byte(code.CodeChallenge)) != 1 {
			return nil, cliOAuthError("invalid_grant", "Authorization code binding or PKCE verification failed")
		}
		grantID = code.GrantID
	} else {
		if !IsValidCLIRefreshToken(input.RefreshToken) {
			return nil, cliOAuthError("invalid_grant", "Invalid refresh token")
		}
		credentialHash = hashMCPOAuthSecret(input.RefreshToken)
		credential, err := s.repo.GetCredential(ctx, credentialHash)
		if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && (credential == nil || credential.Kind != "refresh")) {
			return nil, cliOAuthError("invalid_grant", "Invalid refresh token")
		}
		if err != nil {
			return nil, err
		}
		grantID = credential.GrantID
	}
	grant, err := s.repo.GetGrant(ctx, grantID)
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && grant == nil) {
		return nil, cliOAuthError("invalid_grant", "Authorization is no longer valid")
	}
	if err != nil {
		return nil, err
	}
	if grant.ClientID != input.ClientID || !IsSupportedCLIResource(grant.Resource) || (input.Resource != "" && input.Resource != grant.Resource) {
		return nil, cliOAuthError("invalid_grant", "Token is not bound to this client and resource")
	}
	if _, err := s.validateGrant(ctx, grant); err != nil {
		if errors.Is(err, ErrCLIOAuthInvalidToken) {
			return nil, cliOAuthError("invalid_grant", "Authorization is no longer valid")
		}
		return nil, err
	}
	now := time.Now().UTC()
	extendedGrant := *grant
	if input.GrantType == "refresh_token" {
		extendedGrant = grant.ExtendedForRefresh(now)
	}
	result, access, refresh, err := newCLIOAuthTokens(&extendedGrant, now)
	if err != nil {
		return nil, err
	}
	if input.GrantType == "authorization_code" {
		err = s.repo.ExchangeCode(ctx, credentialHash, grant.ID, now, access, refresh)
	} else {
		var attemptHash string
		if input.RefreshAttemptID != "" {
			attemptHash = hashMCPOAuthSecret(input.RefreshAttemptID)
		}
		err = s.repo.RotateRefresh(ctx, credentialHash, grant.ID, attemptHash, now, access, refresh)
		if err == nil {
			result.ExpiresIn = int64(access.ExpiresAt.Sub(now) / time.Second)
		}
	}
	if errors.Is(err, ErrCLIOAuthNotFound) {
		return nil, cliOAuthError("invalid_grant", "Code or refresh token was expired, revoked, or already used")
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

func newCLIOAuthTokens(grant *CLIOAuthGrant, now time.Time) (*CLIOAuthTokenResponse, *CLIOAuthCredential, *CLIOAuthCredential, error) {
	access, err := mcpOAuthSecret(CLIAccessTokenPrefix)
	if err != nil {
		return nil, nil, nil, err
	}
	expiresAt := now.Add(CLIOAuthAccessLifetime)
	if grant.ExpiresAt.Before(expiresAt) {
		expiresAt = grant.ExpiresAt
	}
	result := &CLIOAuthTokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int64(expiresAt.Sub(now) / time.Second), Scope: strings.Join(grant.Scopes, " ")}
	accessRecord := &CLIOAuthCredential{Hash: hashMCPOAuthSecret(access), GrantID: grant.ID, Kind: "access", ExpiresAt: expiresAt}
	refresh, err := mcpOAuthSecret(CLIRefreshTokenPrefix)
	if err != nil {
		return nil, nil, nil, err
	}
	result.RefreshToken = refresh
	refreshRecord := &CLIOAuthCredential{Hash: hashMCPOAuthSecret(refresh), GrantID: grant.ID, Kind: "refresh", ExpiresAt: grant.ExpiresAt}
	return result, accessRecord, refreshRecord, nil
}

func (s *CLIOAuthService) validateGrant(ctx context.Context, grant *CLIOAuthGrant) (*User, error) {
	if grant == nil || grant.RevokedAt != nil || !time.Now().Before(grant.ExpiresAt) || (!IsSupportedCLIResource(grant.Resource) || !IsSupportedCLIClientID(grant.ClientID) || !useraccess.Validate(grant.Scopes)) {
		return nil, ErrCLIOAuthInvalidToken
	}
	user, err := s.users.GetByID(ctx, grant.UserID)
	if errors.Is(err, ErrUserNotFound) {
		return nil, ErrCLIOAuthInvalidToken
	}
	if err != nil {
		return nil, err
	}
	if cliGrantInvalidated(grant, user) {
		return nil, ErrCLIOAuthInvalidToken
	}
	return user, nil
}

func cliGrantInvalidated(grant *CLIOAuthGrant, user *User) bool {
	return !cliUserEligible(user) || grant.TokenVersion != resolvedTokenVersion(user)
}

func (s *CLIOAuthService) Authenticate(ctx context.Context, raw string) (*CLIPrincipal, error) {
	if !IsValidCLIAccessToken(raw) {
		return nil, ErrCLIOAuthInvalidToken
	}
	credential, err := s.repo.GetCredential(ctx, hashMCPOAuthSecret(raw))
	if errors.Is(err, ErrCLIOAuthNotFound) {
		return nil, ErrCLIOAuthInvalidToken
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if credential == nil || credential.Kind != "access" || !now.Before(credential.ExpiresAt) {
		return nil, ErrCLIOAuthInvalidToken
	}
	grant, err := s.repo.GetGrant(ctx, credential.GrantID)
	if errors.Is(err, ErrCLIOAuthNotFound) {
		return nil, ErrCLIOAuthInvalidToken
	}
	if err != nil {
		return nil, err
	}
	user, err := s.validateGrant(ctx, grant)
	if err != nil {
		return nil, err
	}
	if grant.LastUsedAt == nil || !now.Before(grant.LastUsedAt.Add(CLIOAuthTouchInterval)) {
		if err := s.repo.TouchGrant(ctx, grant.ID, now); err != nil {
			if errors.Is(err, ErrCLIOAuthNotFound) {
				return nil, ErrCLIOAuthInvalidToken
			}
			return nil, err
		}
	}
	return &CLIPrincipal{grant, user, credential.ExpiresAt}, nil
}

func (s *CLIOAuthService) ListGrants(ctx context.Context, userID int64) ([]*CLIOAuthGrant, error) {
	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	grants, err := s.repo.ListGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	var pendingExchange map[string]bool
	if deviceRepo := s.deviceRepo(); deviceRepo != nil {
		if m, pendingErr := deviceRepo.ListPendingExchangeGrantIDs(ctx, userID, time.Now().UTC()); pendingErr == nil {
			pendingExchange = m
		}
	}
	for _, grant := range grants {
		grant.Invalidated = cliGrantInvalidated(grant, user)
		if pendingExchange != nil && pendingExchange[grant.ID] && !grant.Invalidated && grant.RevokedAt == nil {
			grant.PendingExchange = true
		}
	}
	return grants, nil
}

func (s *CLIOAuthService) RevokeGrant(ctx context.Context, userID int64, id string) error {
	err := s.repo.RevokeGrant(ctx, userID, id, time.Now().UTC())
	if errors.Is(err, ErrCLIOAuthNotFound) {
		return ErrCLIOAuthGrantNotFound
	}
	return err
}

func (s *CLIOAuthService) RevokeToken(ctx context.Context, clientID, raw string) error {
	if !IsSupportedCLIClientID(clientID) {
		return cliOAuthError("invalid_client", "Unknown client")
	}
	if raw == "" {
		return cliOAuthError("invalid_request", "Missing token")
	}
	if !IsValidCLIAccessToken(raw) && !IsValidCLIRefreshToken(raw) {
		return nil
	}
	credential, err := s.repo.GetCredential(ctx, hashMCPOAuthSecret(raw))
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && credential == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	grant, err := s.repo.GetGrant(ctx, credential.GrantID)
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && (grant == nil || grant.ClientID != clientID)) {
		return nil
	}
	if err != nil {
		return err
	}
	err = s.repo.RevokeGrant(ctx, grant.UserID, grant.ID, time.Now().UTC())
	if errors.Is(err, ErrCLIOAuthNotFound) {
		return nil
	}
	return err
}
