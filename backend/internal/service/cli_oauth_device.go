package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
)

const (
	CLIOAuthDeviceGrantType            = "urn:ietf:params:oauth:grant-type:device_code"
	CLIOAuthDeviceCodePrefix           = "ttapi_dc_"
	LegacyTTAICLIOAuthDeviceCodePrefix = "ttai_dc_"
	LegacyCLIOAuthDeviceCodePrefix     = "s2cli_dc_"
	CLIOAuthDeviceLifetime             = 10 * time.Minute
	CLIOAuthDevicePollInterval         = 5 * time.Second
	CLIOAuthDeviceSlowDownStep         = 5 * time.Second
	CLIOAuthDeviceMaxPollInterval      = 300 * time.Second
	CLIOAuthDeviceRetentionGrace       = time.Hour
	CLIOAuthDevicePreviewLifetime      = 5 * time.Minute
	CLIOAuthDeviceUserCodeLength       = 10
	cliDeviceUserCodeAlphabet          = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 unambiguous chars (50-bit entropy)
	cliDeviceUserCodeMaxRetries        = 5
)

func IsValidCLIDeviceCode(raw string) bool {
	return validMCPOAuthSecret(raw, CLIOAuthDeviceCodePrefix) ||
		validMCPOAuthSecret(raw, LegacyTTAICLIOAuthDeviceCodePrefix) ||
		validMCPOAuthSecret(raw, LegacyCLIOAuthDeviceCodePrefix)
}

var (
	ErrCLIOAuthDeviceCollision      = errors.New("CLI OAuth device user code collision")
	ErrCLIOAuthDeviceAlreadyDecided = errors.New("CLI OAuth device authorization already decided")
	ErrCLIOAuthDeviceExpired        = errors.New("CLI OAuth device authorization expired")
	ErrCLIOAuthDeviceNotEligible    = errors.New("CLI OAuth device owner no longer eligible")
	ErrCLIOAuthDeviceSlowDown       = errors.New("CLI OAuth device polling too fast")
	ErrCLIOAuthDevicePending        = errors.New("CLI OAuth device authorization pending")
	ErrCLIOAuthDeviceDenied         = errors.New("CLI OAuth device authorization denied")
	ErrCLIOAuthDeviceApproved       = errors.New("CLI OAuth device authorization approved")
	ErrCLIOAuthDeviceUnsupported    = errors.New("CLI OAuth device flow repository unavailable")
)

const (
	CLIDeviceStatusPending  = "pending"
	CLIDeviceStatusApproved = "approved"
	CLIDeviceStatusDenied   = "denied"
	CLIDeviceStatusConsumed = "consumed"
)

type CLIOAuthDeviceAuthorization struct {
	DeviceCodeHash  string
	UserCodeHash    string
	ClientID        string
	Resource        string
	DeviceName      string
	RequestedScopes []string
	GrantID         *string
	Status          string
	CreatedAt       time.Time
	ExpiresAt       time.Time
	DecidedAt       *time.Time
	ConsumedAt      *time.Time
	PollInterval    int
	NextPollAt      time.Time
}

type CLIOAuthDeviceStartInput struct {
	ClientID   string `json:"client_id"`
	Resource   string `json:"resource"`
	Scope      string `json:"scope"`
	DeviceName string `json:"device_name"`
}

type CLIOAuthDeviceStartResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int64  `json:"expires_in"`
	Interval        int64  `json:"interval"`
}

type CLIOAuthDevicePreview struct {
	ClientID        string             `json:"client_id"`
	ClientName      string             `json:"client_name"`
	Resource        string             `json:"resource"`
	UserCode        string             `json:"user_code"`
	DeviceName      string             `json:"device_name"`
	RequestedScopes []useraccess.Scope `json:"requested_scopes"`
	CreatedAt       time.Time          `json:"created_at"`
	ExpiresAt       time.Time          `json:"expires_at"`
	PreviewToken    string             `json:"preview_token"`
}

type CLIOAuthDeviceDecisionInput struct {
	UserCode     string   `json:"user_code"`
	PreviewToken string   `json:"preview_token"`
	Approved     bool     `json:"approved"`
	Scopes       []string `json:"scopes"`
}

type CLIOAuthDeviceDecisionResult struct {
	Approved bool     `json:"approved"`
	GrantID  string   `json:"grant_id,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
}

// CLIOAuthDeviceRepository is an optional extension implemented by the PostgreSQL
// CLIOAuthRepository so existing callers and test stubs remain source-compatible.
type CLIOAuthDeviceRepository interface {
	DeviceCodeHMACKey(ctx context.Context) ([]byte, error)
	CreateDeviceAuthorization(ctx context.Context, record *CLIOAuthDeviceAuthorization, pruneBefore time.Time) error
	GetDeviceAuthorizationByUserCodeHash(ctx context.Context, userCodeHash string) (*CLIOAuthDeviceAuthorization, error)
	GetDeviceAuthorizationByCodeHash(ctx context.Context, deviceCodeHash string) (*CLIOAuthDeviceAuthorization, error)
	ApproveDeviceAuthorization(ctx context.Context, deviceCodeHash string, grant *CLIOAuthGrant, limit int, now time.Time) error
	DenyDeviceAuthorization(ctx context.Context, deviceCodeHash string, now time.Time) error
	RecordDevicePoll(ctx context.Context, deviceCodeHash string, now time.Time, slowDownStep time.Duration) (string, error)
	ExchangeDeviceAuthorization(
		ctx context.Context,
		deviceCodeHash string,
		grantID string,
		userID int64,
		now time.Time,
		fullGrantExpiry time.Time,
		access *CLIOAuthCredential,
		refresh *CLIOAuthCredential,
		checkLockedUser func(*User, *CLIOAuthGrant) bool,
	) error
	ListPendingExchangeGrantIDs(ctx context.Context, userID int64, now time.Time) (map[string]bool, error)
}

func (s *CLIOAuthService) deviceRepo() CLIOAuthDeviceRepository {
	if s == nil || s.repo == nil {
		return nil
	}
	repo, _ := s.repo.(CLIOAuthDeviceRepository)
	return repo
}

// DeviceFlowSupported reports whether the backing repository supports RFC 8628 Device Flow.
func (s *CLIOAuthService) DeviceFlowSupported() bool {
	return s.deviceRepo() != nil
}

// NormalizeCLIDeviceUserCode validates and normalizes a user-entered device code.
// Only strict ASCII letters/digits/hyphen/spaces are accepted; Unicode lookalikes are rejected.
func NormalizeCLIDeviceUserCode(raw string) (compact string, formatted string, ok bool) {
	var b strings.Builder
	b.Grow(CLIOAuthDeviceUserCodeLength)
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch >= 0x80 {
			return "", "", false
		}
		if ch == ' ' || ch == '-' {
			continue
		}
		if ch >= 'a' && ch <= 'z' {
			ch = ch - 'a' + 'A'
		}
		if !strings.ContainsRune(cliDeviceUserCodeAlphabet, rune(ch)) {
			return "", "", false
		}
		_ = b.WriteByte(ch)
	}
	compact = b.String()
	if len(compact) != CLIOAuthDeviceUserCodeLength {
		return "", "", false
	}
	return compact, compact[:5] + "-" + compact[5:], true
}

func validCLIDeviceName(name string) bool {
	if utf8.RuneCountInString(name) > 120 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || isBidiControlRune(r) {
			return false
		}
	}
	return true
}

func isBidiControlRune(r rune) bool {
	switch {
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	default:
		return false
	}
}

func generateCLIDeviceUserCode() (compact string, formatted string, err error) {
	max := big.NewInt(int64(len(cliDeviceUserCodeAlphabet)))
	var b strings.Builder
	b.Grow(CLIOAuthDeviceUserCodeLength)
	for i := 0; i < CLIOAuthDeviceUserCodeLength; i++ {
		n, randErr := rand.Int(rand.Reader, max)
		if randErr != nil {
			return "", "", randErr
		}
		_ = b.WriteByte(cliDeviceUserCodeAlphabet[n.Int64()])
	}
	compact = b.String()
	return compact, compact[:5] + "-" + compact[5:], nil
}

func deriveCLIDeviceSubKey(masterKey []byte, domain string) []byte {
	mac := hmac.New(sha256.New, masterKey)
	_, _ = mac.Write([]byte(domain))
	return mac.Sum(nil)
}

func hashCLIDeviceUserCode(masterKey []byte, compactCode string) string {
	subKey := deriveCLIDeviceSubKey(masterKey, "sub2api:cli-device-user-code:v1")
	mac := hmac.New(sha256.New, subKey)
	_, _ = mac.Write([]byte(compactCode))
	return hex.EncodeToString(mac.Sum(nil))
}

func digestCLIDeviceScopes(scopes []string) string {
	sum := sha256.Sum256([]byte(strings.Join(scopes, " ")))
	return hex.EncodeToString(sum[:16])
}

type cliDevicePreviewClaims struct {
	DeviceCodeHash string `json:"d"`
	UserCodeHash   string `json:"u"`
	UserID         int64  `json:"uid"`
	TokenVersion   int64  `json:"tv"`
	ScopesDigest   string `json:"sd"`
	ExpiresAtUnix  int64  `json:"exp"`
}

func signCLIDevicePreviewToken(masterKey []byte, claims cliDevicePreviewClaims) (string, error) {
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	subKey := deriveCLIDeviceSubKey(masterKey, "sub2api:cli-device-preview:v1")
	mac := hmac.New(sha256.New, subKey)
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payload + "." + sig, nil
}

func verifyCLIDevicePreviewToken(masterKey []byte, token string, expected cliDevicePreviewClaims, now time.Time) bool {
	payload, sigEncoded, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || payload == "" || sigEncoded == "" || strings.Contains(sigEncoded, ".") {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigEncoded)
	if err != nil || len(sig) != sha256.Size {
		return false
	}
	subKey := deriveCLIDeviceSubKey(masterKey, "sub2api:cli-device-preview:v1")
	mac := hmac.New(sha256.New, subKey)
	_, _ = mac.Write([]byte(payload))
	expectedSig := mac.Sum(nil)
	if subtle.ConstantTimeCompare(sig, expectedSig) != 1 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return false
	}
	var claims cliDevicePreviewClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return false
	}
	if now.Unix() > claims.ExpiresAtUnix {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(claims.DeviceCodeHash), []byte(expected.DeviceCodeHash)) == 1 &&
		subtle.ConstantTimeCompare([]byte(claims.UserCodeHash), []byte(expected.UserCodeHash)) == 1 &&
		claims.UserID == expected.UserID &&
		claims.TokenVersion == expected.TokenVersion &&
		subtle.ConstantTimeCompare([]byte(claims.ScopesDigest), []byte(expected.ScopesDigest)) == 1
}

// StartDeviceAuthorization creates a short-lived RFC 8628 device authorization session.
func (s *CLIOAuthService) StartDeviceAuthorization(ctx context.Context, input CLIOAuthDeviceStartInput) (*CLIOAuthDeviceStartResponse, error) {
	deviceRepo := s.deviceRepo()
	if deviceRepo == nil {
		return nil, cliOAuthError("unsupported_grant_type", "Device authorization is not enabled")
	}
	if !IsSupportedCLIClientID(input.ClientID) {
		return nil, cliOAuthError("invalid_client", "Unknown client")
	}
	if input.Resource != "" && !IsSupportedCLIResource(input.Resource) {
		return nil, cliOAuthError("invalid_target", "Invalid CLI resource")
	}
	resolvedResource := resolveCLIResource(input.ClientID, input.Resource)
	deviceName := strings.TrimSpace(input.DeviceName)
	if !validCLIDeviceName(deviceName) {
		return nil, cliOAuthError("invalid_request", "Invalid device name")
	}
	var scopes []string
	if strings.TrimSpace(input.Scope) == "" {
		scopes = useraccess.DefaultCreateScopes()
	} else {
		parsed, err := useraccess.Parse(strings.TrimSpace(input.Scope))
		if err != nil {
			return nil, cliOAuthError("invalid_scope", "Unsupported or empty scope")
		}
		scopes = parsed
	}
	masterKey, err := deviceRepo.DeviceCodeHMACKey(ctx)
	if err != nil {
		return nil, err
	}
	rawDeviceCode, err := mcpOAuthSecret(CLIOAuthDeviceCodePrefix)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(CLIOAuthDeviceLifetime)
	intervalSec := int(CLIOAuthDevicePollInterval / time.Second)
	record := &CLIOAuthDeviceAuthorization{
		DeviceCodeHash:  hashMCPOAuthSecret(rawDeviceCode),
		ClientID:        input.ClientID,
		Resource:        resolvedResource,
		DeviceName:      deviceName,
		RequestedScopes: scopes,
		Status:          CLIDeviceStatusPending,
		CreatedAt:       now,
		ExpiresAt:       expiresAt,
		PollInterval:    intervalSec,
		NextPollAt:      now.Add(CLIOAuthDevicePollInterval),
	}
	for attempt := 0; attempt < cliDeviceUserCodeMaxRetries; attempt++ {
		compact, formatted, genErr := generateCLIDeviceUserCode()
		if genErr != nil {
			return nil, genErr
		}
		record.UserCodeHash = hashCLIDeviceUserCode(masterKey, compact)
		createErr := deviceRepo.CreateDeviceAuthorization(ctx, record, now.Add(-CLIOAuthDeviceRetentionGrace))
		if createErr == nil {
			return &CLIOAuthDeviceStartResponse{
				DeviceCode: rawDeviceCode,
				UserCode:   formatted,
				ExpiresIn:  int64(CLIOAuthDeviceLifetime / time.Second),
				Interval:   int64(intervalSec),
			}, nil
		}
		if errors.Is(createErr, ErrCLIOAuthDeviceCollision) {
			continue
		}
		return nil, createErr
	}
	return nil, errors.New("unable to allocate unique device user code")
}

// PreviewDeviceAuthorization looks up a pending device authorization by user code
// and issues a short-lived user-bound confirmation token required by DecideDeviceAuthorization.
func (s *CLIOAuthService) PreviewDeviceAuthorization(ctx context.Context, userID int64, rawUserCode string) (*CLIOAuthDevicePreview, error) {
	deviceRepo := s.deviceRepo()
	if deviceRepo == nil {
		return nil, cliOAuthError("unsupported_grant_type", "Device authorization is not enabled")
	}
	user, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, ErrUserNotFound) || (err == nil && !cliUserEligible(user)) {
		return nil, cliOAuthError("access_denied", "User cannot authorize CLI access")
	}
	if err != nil {
		return nil, err
	}
	compact, formatted, ok := NormalizeCLIDeviceUserCode(rawUserCode)
	if !ok {
		return nil, cliOAuthError("invalid_user_code", "Invalid device verification code format")
	}
	masterKey, err := deviceRepo.DeviceCodeHMACKey(ctx)
	if err != nil {
		return nil, err
	}
	userCodeHash := hashCLIDeviceUserCode(masterKey, compact)
	record, err := deviceRepo.GetDeviceAuthorizationByUserCodeHash(ctx, userCodeHash)
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && record == nil) {
		return nil, cliOAuthError("invalid_user_code", "Device verification code is invalid or expired")
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if !now.Before(record.ExpiresAt) {
		return nil, cliOAuthError("expired_token", "Device verification code has expired")
	}
	if record.Status != CLIDeviceStatusPending {
		return nil, cliOAuthError("already_decided", "Device verification code has already been processed")
	}
	if !IsSupportedCLIClientID(record.ClientID) || !IsSupportedCLIResource(record.Resource) || !useraccess.Validate(record.RequestedScopes) {
		return nil, cliOAuthError("invalid_request", "Device authorization binding is invalid")
	}
	previewExp := now.Add(CLIOAuthDevicePreviewLifetime)
	if record.ExpiresAt.Before(previewExp) {
		previewExp = record.ExpiresAt
	}
	token, err := signCLIDevicePreviewToken(masterKey, cliDevicePreviewClaims{
		DeviceCodeHash: record.DeviceCodeHash,
		UserCodeHash:   record.UserCodeHash,
		UserID:         user.ID,
		TokenVersion:   resolvedTokenVersion(user),
		ScopesDigest:   digestCLIDeviceScopes(record.RequestedScopes),
		ExpiresAtUnix:  previewExp.Unix(),
	})
	if err != nil {
		return nil, err
	}
	requestedScopes := make([]useraccess.Scope, 0, len(record.RequestedScopes))
	for _, id := range record.RequestedScopes {
		if meta, exists := useraccess.Metadata(id); exists {
			requestedScopes = append(requestedScopes, meta)
		}
	}
	return &CLIOAuthDevicePreview{
		ClientID:        record.ClientID,
		ClientName:      CLIClientName,
		Resource:        record.Resource,
		UserCode:        formatted,
		DeviceName:      record.DeviceName,
		RequestedScopes: requestedScopes,
		CreatedAt:       record.CreatedAt,
		ExpiresAt:       record.ExpiresAt,
		PreviewToken:    token,
	}, nil
}

// DecideDeviceAuthorization approves (with a short-lived reserved grant) or denies a pending device session.
func (s *CLIOAuthService) DecideDeviceAuthorization(ctx context.Context, userID int64, input CLIOAuthDeviceDecisionInput) (*CLIOAuthDeviceDecisionResult, error) {
	deviceRepo := s.deviceRepo()
	if deviceRepo == nil {
		return nil, cliOAuthError("unsupported_grant_type", "Device authorization is not enabled")
	}
	user, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, ErrUserNotFound) || (err == nil && !cliUserEligible(user)) {
		return nil, cliOAuthError("access_denied", "User cannot authorize CLI access")
	}
	if err != nil {
		return nil, err
	}
	compact, _, ok := NormalizeCLIDeviceUserCode(input.UserCode)
	if !ok {
		return nil, cliOAuthError("invalid_user_code", "Invalid device verification code format")
	}
	masterKey, err := deviceRepo.DeviceCodeHMACKey(ctx)
	if err != nil {
		return nil, err
	}
	userCodeHash := hashCLIDeviceUserCode(masterKey, compact)
	record, err := deviceRepo.GetDeviceAuthorizationByUserCodeHash(ctx, userCodeHash)
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && record == nil) {
		return nil, cliOAuthError("invalid_user_code", "Device verification code is invalid or expired")
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if !verifyCLIDevicePreviewToken(masterKey, input.PreviewToken, cliDevicePreviewClaims{
		DeviceCodeHash: record.DeviceCodeHash,
		UserCodeHash:   record.UserCodeHash,
		UserID:         user.ID,
		TokenVersion:   resolvedTokenVersion(user),
		ScopesDigest:   digestCLIDeviceScopes(record.RequestedScopes),
	}, now) {
		return nil, cliOAuthError("invalid_preview_token", "Preview confirmation expired or does not match this account; please verify the code again")
	}
	if !now.Before(record.ExpiresAt) {
		return nil, cliOAuthError("expired_token", "Device verification code has expired")
	}
	if record.Status != CLIDeviceStatusPending {
		return nil, cliOAuthError("already_decided", "Device verification code has already been processed")
	}
	if !input.Approved {
		err := deviceRepo.DenyDeviceAuthorization(ctx, record.DeviceCodeHash, now)
		if errors.Is(err, ErrCLIOAuthDeviceExpired) {
			return nil, cliOAuthError("expired_token", "Device verification code has expired")
		}
		if errors.Is(err, ErrCLIOAuthDeviceAlreadyDecided) || errors.Is(err, ErrCLIOAuthNotFound) {
			return nil, cliOAuthError("already_decided", "Device verification code has already been processed")
		}
		if err != nil {
			return nil, err
		}
		return &CLIOAuthDeviceDecisionResult{Approved: false}, nil
	}
	if !useraccess.Validate(input.Scopes) {
		return nil, cliOAuthError("invalid_scope", "Invalid approved scopes")
	}
	for _, id := range input.Scopes {
		if !slices.Contains(record.RequestedScopes, id) {
			return nil, cliOAuthError("invalid_scope", "Approved scopes exceed requested scopes")
		}
	}
	grantID, err := mcpOAuthSecret("")
	if err != nil {
		return nil, err
	}
	// Reserve the grant only until the device code expires; full 30-day lifetime
	// is activated atomically on the terminal's first successful token exchange.
	grant := &CLIOAuthGrant{
		ID:           grantID,
		ClientID:     record.ClientID,
		ClientName:   CLIClientName,
		UserID:       user.ID,
		TokenVersion: resolvedTokenVersion(user),
		Resource:     record.Resource,
		Scopes:       slices.Clone(input.Scopes),
		DeviceName:   record.DeviceName,
		CreatedAt:    now,
		ExpiresAt:    record.ExpiresAt,
	}
	err = deviceRepo.ApproveDeviceAuthorization(ctx, record.DeviceCodeHash, grant, CLIOAuthGrantLimit, now)
	if errors.Is(err, ErrCLIOAuthDeviceExpired) {
		return nil, cliOAuthError("expired_token", "Device verification code has expired")
	}
	if errors.Is(err, ErrCLIOAuthDeviceAlreadyDecided) || errors.Is(err, ErrCLIOAuthNotFound) {
		return nil, cliOAuthError("already_decided", "Device verification code has already been processed")
	}
	if err != nil {
		return nil, err
	}
	return &CLIOAuthDeviceDecisionResult{
		Approved: true,
		GrantID:  grant.ID,
		Scopes:   slices.Clone(grant.Scopes),
	}, nil
}

func (s *CLIOAuthService) exchangeDeviceToken(ctx context.Context, input CLIOAuthTokenInput) (*CLIOAuthTokenResponse, error) {
	deviceRepo := s.deviceRepo()
	if deviceRepo == nil {
		return nil, cliOAuthError("unsupported_grant_type", "Device authorization is not enabled")
	}
	if input.Code != "" || input.RedirectURI != "" || input.CodeVerifier != "" || input.RefreshToken != "" || input.RefreshAttemptID != "" {
		return nil, cliOAuthError("invalid_request", "Unexpected parameters for device_code grant type")
	}
	if !IsValidCLIDeviceCode(input.DeviceCode) {
		return nil, cliOAuthError("invalid_grant", "Invalid device code")
	}
	codeHash := hashMCPOAuthSecret(input.DeviceCode)
	record, err := deviceRepo.GetDeviceAuthorizationByCodeHash(ctx, codeHash)
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && record == nil) {
		return nil, cliOAuthError("invalid_grant", "Invalid device code")
	}
	if err != nil {
		return nil, err
	}
	if record.ClientID != input.ClientID || !IsSupportedCLIResource(record.Resource) || (input.Resource != "" && input.Resource != record.Resource) {
		return nil, cliOAuthError("invalid_grant", "Device code is not bound to this client and resource")
	}
	now := time.Now().UTC()
	switch record.Status {
	case CLIDeviceStatusDenied:
		return nil, cliOAuthError("access_denied", "Authorization request was denied by user")
	case CLIDeviceStatusConsumed:
		return nil, cliOAuthError("invalid_grant", "Device code has already been used")
	}
	if !now.Before(record.ExpiresAt) {
		return nil, cliOAuthError("expired_token", "Device code has expired")
	}
	if record.Status == CLIDeviceStatusPending {
		_, pollErr := deviceRepo.RecordDevicePoll(ctx, codeHash, now, CLIOAuthDeviceSlowDownStep)
		switch {
		case errors.Is(pollErr, ErrCLIOAuthDevicePending):
			return nil, cliOAuthError("authorization_pending", "The authorization request is still pending")
		case errors.Is(pollErr, ErrCLIOAuthDeviceSlowDown):
			return nil, cliOAuthError("slow_down", "Polling too frequently; increase interval by 5 seconds")
		case errors.Is(pollErr, ErrCLIOAuthDeviceDenied):
			return nil, cliOAuthError("access_denied", "Authorization request was denied by user")
		case errors.Is(pollErr, ErrCLIOAuthDeviceExpired):
			return nil, cliOAuthError("expired_token", "Device code has expired")
		case errors.Is(pollErr, ErrCLIOAuthNotFound):
			return nil, cliOAuthError("invalid_grant", "Device code is no longer valid")
		case errors.Is(pollErr, ErrCLIOAuthDeviceApproved):
			// Reload record to obtain the newly bound GrantID before entering ordered exchange tx.
			record, err = deviceRepo.GetDeviceAuthorizationByCodeHash(ctx, codeHash)
			if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && record == nil) {
				return nil, cliOAuthError("invalid_grant", "Device code is no longer valid")
			}
			if err != nil {
				return nil, err
			}
		case pollErr != nil:
			return nil, pollErr
		}
	}
	if record.Status != CLIDeviceStatusApproved || record.GrantID == nil || *record.GrantID == "" {
		return nil, cliOAuthError("invalid_grant", "Device code is no longer valid")
	}
	grant, err := s.repo.GetGrant(ctx, *record.GrantID)
	if errors.Is(err, ErrCLIOAuthNotFound) || (err == nil && grant == nil) {
		return nil, cliOAuthError("invalid_grant", "Authorization is no longer valid")
	}
	if err != nil {
		return nil, err
	}
	if grant.ClientID != input.ClientID || !IsSupportedCLIResource(grant.Resource) {
		return nil, cliOAuthError("invalid_grant", "Authorization is not bound to this client and resource")
	}
	if grant.RevokedAt != nil {
		return nil, cliOAuthError("invalid_grant", "Authorization was revoked")
	}
	if _, err := s.validateGrant(ctx, grant); err != nil {
		if errors.Is(err, ErrCLIOAuthInvalidToken) {
			if !now.Before(record.ExpiresAt) {
				return nil, cliOAuthError("expired_token", "Device code has expired")
			}
			return nil, cliOAuthError("invalid_grant", "Authorization is no longer valid")
		}
		return nil, err
	}
	fullGrantExpiry := grant.CreatedAt.Add(CLIOAuthGrantLifetime)
	extendedGrant := *grant
	extendedGrant.ExpiresAt = fullGrantExpiry
	result, access, refresh, err := newCLIOAuthTokens(&extendedGrant, now)
	if err != nil {
		return nil, err
	}
	checkLockedUser := func(lockedUser *User, lockedGrant *CLIOAuthGrant) bool {
		if lockedUser == nil || lockedGrant == nil {
			return false
		}
		if lockedGrant.ClientID != input.ClientID || !IsSupportedCLIResource(lockedGrant.Resource) || !useraccess.Validate(lockedGrant.Scopes) {
			return false
		}
		return !cliGrantInvalidated(lockedGrant, lockedUser)
	}
	err = deviceRepo.ExchangeDeviceAuthorization(ctx, codeHash, grant.ID, grant.UserID, now, fullGrantExpiry, access, refresh, checkLockedUser)
	switch {
	case err == nil:
		return result, nil
	case errors.Is(err, ErrCLIOAuthDeviceExpired):
		return nil, cliOAuthError("expired_token", "Device code has expired")
	case errors.Is(err, ErrCLIOAuthDeviceDenied):
		return nil, cliOAuthError("access_denied", "Authorization request was denied by user")
	case errors.Is(err, ErrCLIOAuthDevicePending):
		return nil, cliOAuthError("authorization_pending", "The authorization request is still pending")
	case errors.Is(err, ErrCLIOAuthDeviceNotEligible), errors.Is(err, ErrCLIOAuthNotFound):
		return nil, cliOAuthError("invalid_grant", "Authorization is no longer valid")
	default:
		return nil, err
	}
}
