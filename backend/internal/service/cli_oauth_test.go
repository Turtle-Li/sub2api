package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type cliOAuthMemoryRepo struct {
	mu sync.Mutex

	grants      map[string]*CLIOAuthGrant
	codes       map[string]*CLIOAuthCode
	credentials map[string]*CLIOAuthCredential
	rotations   map[string]*cliTestRotation
	touches     int
}

type cliTestRotation struct {
	attemptHash, access, refresh string
	recoveries                   int
}

func (r *cliOAuthMemoryRepo) CreateAuthorization(_ context.Context, grant *CLIOAuthGrant, code *CLIOAuthCode, limit int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, existing := range r.grants {
		if existing.UserID == grant.UserID && existing.RevokedAt == nil && existing.ExpiresAt.After(grant.CreatedAt) {
			count++
		}
	}
	if count >= limit {
		return ErrCLIOAuthGrantLimit
	}
	r.grants[grant.ID], r.codes[code.Hash] = grant, code
	return nil
}

func (r *cliOAuthMemoryRepo) GetCode(_ context.Context, hash string) (*CLIOAuthCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if code := r.codes[hash]; code != nil {
		copy := *code
		return &copy, nil
	}
	return nil, ErrCLIOAuthNotFound
}

func (r *cliOAuthMemoryRepo) GetCredential(_ context.Context, hash string) (*CLIOAuthCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if credential := r.credentials[hash]; credential != nil {
		copy := *credential
		return &copy, nil
	}
	return nil, ErrCLIOAuthNotFound
}

func (r *cliOAuthMemoryRepo) GetGrant(_ context.Context, id string) (*CLIOAuthGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if grant := r.grants[id]; grant != nil {
		copy := *grant
		return &copy, nil
	}
	return nil, ErrCLIOAuthNotFound
}

func (r *cliOAuthMemoryRepo) consume(hash, grantID, attemptHash string, now time.Time, access, refresh *CLIOAuthCredential, rotating bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	grant := r.grants[grantID]
	if grant == nil || grant.RevokedAt != nil || !now.Before(grant.ExpiresAt) {
		return ErrCLIOAuthNotFound
	}
	if rotating {
		old := r.credentials[hash]
		if old == nil || old.GrantID != grantID || old.Kind != "refresh" {
			return ErrCLIOAuthNotFound
		}
		if r.rotations == nil {
			r.rotations = make(map[string]*cliTestRotation)
		}
		rotation := r.rotations[hash]
		if old.UsedAt != nil {
			if rotation == nil || attemptHash == "" || rotation.attemptHash != attemptHash ||
				now.Before(*old.UsedAt) || now.Sub(*old.UsedAt) > CLIOAuthRefreshRecoveryWindow ||
				rotation.recoveries >= CLIOAuthRefreshRecoveryMaxAttempts || !now.Before(old.ExpiresAt) ||
				r.credentials[rotation.refresh].UsedAt != nil {
				grant.RevokedAt = &now
				return ErrCLIOAuthNotFound
			}
			for key, c := range r.credentials {
				if c.GrantID == grantID && c.Kind == "refresh" && c.UsedAt == nil && key != rotation.refresh {
					grant.RevokedAt = &now
					return ErrCLIOAuthNotFound
				}
			}
			delete(r.credentials, rotation.access)
			delete(r.credentials, rotation.refresh)
			rotation.recoveries++
		} else {
			if !now.Before(old.ExpiresAt) {
				return ErrCLIOAuthNotFound
			}
			old.UsedAt = &now
			rotation = &cliTestRotation{attemptHash: attemptHash}
			r.rotations[hash] = rotation
		}
		rotation.access, rotation.refresh = access.Hash, refresh.Hash
		grant.ExpiresAt, grant.LastUsedAt = refresh.ExpiresAt, &now
	} else {
		code := r.codes[hash]
		if code == nil || code.GrantID != grantID || code.ConsumedAt != nil || !now.Before(code.ExpiresAt) {
			return ErrCLIOAuthNotFound
		}
		code.ConsumedAt = &now
	}
	r.credentials[access.Hash] = access
	if refresh != nil {
		r.credentials[refresh.Hash] = refresh
	}
	return nil
}

func (r *cliOAuthMemoryRepo) ExchangeCode(_ context.Context, hash, grantID string, now time.Time, access, refresh *CLIOAuthCredential) error {
	return r.consume(hash, grantID, "", now, access, refresh, false)
}

func (r *cliOAuthMemoryRepo) RotateRefresh(_ context.Context, hash, grantID, attemptHash string, now time.Time, access, refresh *CLIOAuthCredential) error {
	return r.consume(hash, grantID, attemptHash, now, access, refresh, true)
}

func (r *cliOAuthMemoryRepo) TouchGrant(_ context.Context, id string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	grant := r.grants[id]
	if grant == nil || grant.RevokedAt != nil || !now.Before(grant.ExpiresAt) {
		return ErrCLIOAuthNotFound
	}
	grant.LastUsedAt = &now
	r.touches++
	return nil
}

func (r *cliOAuthMemoryRepo) ListGrants(_ context.Context, userID int64) ([]*CLIOAuthGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	grants := []*CLIOAuthGrant{}
	for _, grant := range r.grants {
		if grant.UserID == userID {
			copy := *grant
			grants = append(grants, &copy)
		}
	}
	return grants, nil
}

func (r *cliOAuthMemoryRepo) RevokeGrant(_ context.Context, userID int64, id string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	grant := r.grants[id]
	if grant == nil || grant.UserID != userID {
		return ErrCLIOAuthNotFound
	}
	if grant.RevokedAt == nil {
		grant.RevokedAt = &now
	}
	return nil
}

type cliOAuthUserRepo struct {
	UserRepository
	user *User
}

func (r *cliOAuthUserRepo) GetByID(_ context.Context, id int64) (*User, error) {
	if r.user == nil || r.user.ID != id {
		return nil, ErrUserNotFound
	}
	copy := *r.user
	return &copy, nil
}

type cliFixture struct {
	s         *CLIOAuthService
	r         *cliOAuthMemoryRepo
	u         *cliOAuthUserRepo
	authorize CLIOAuthAuthorizeInput
	verifier  string
}

func newCLIOAuthFixture(t *testing.T) *cliFixture {
	t.Helper()
	r := &cliOAuthMemoryRepo{grants: map[string]*CLIOAuthGrant{}, codes: map[string]*CLIOAuthCode{}, credentials: map[string]*CLIOAuthCredential{}}
	u := &cliOAuthUserRepo{user: &User{ID: 7, Email: "test@example.org", Status: StatusActive}}
	v := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(v))
	return &cliFixture{NewCLIOAuthService(r, u), r, u, CLIOAuthAuthorizeInput{ResponseType: "code", ClientID: CLIClientID, Scope: "canvas:read account:read", State: "a&b", DeviceName: "Laptop", CodeChallengeMethod: "S256", CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), RedirectURI: "http://[::1]:4321/callback"}, v}
}
func (f *cliFixture) code(t *testing.T) CLIOAuthTokenInput {
	t.Helper()
	raw, err := f.s.Decide(context.Background(), 7, CLIOAuthConsentInput{Authorization: f.authorize, Approved: true, Scopes: []string{"account:read"}})
	require.NoError(t, err)
	u, e := url.Parse(raw)
	require.NoError(t, e)
	require.Equal(t, "a&b", u.Query().Get("state"))
	return CLIOAuthTokenInput{GrantType: "authorization_code", ClientID: CLIClientID, Code: u.Query().Get("code"), CodeVerifier: f.verifier, RedirectURI: f.authorize.RedirectURI}
}
func (f *cliFixture) tokens(t *testing.T) *CLIOAuthTokenResponse {
	t.Helper()
	v, err := f.s.Token(context.Background(), f.code(t))
	require.NoError(t, err)
	require.EqualValues(t, 43200, v.ExpiresIn)
	require.Equal(t, "account:read", v.Scope)
	return v
}
func requireCLIOAuthError(t *testing.T, err error, code string) {
	t.Helper()
	var e *CLIOAuthError
	require.ErrorAs(t, err, &e)
	require.Equal(t, code, e.Code)
}
func TestCLIOAuthRefreshRotationInheritsResourceAndDetectsReplay(t *testing.T) {
	f := newCLIOAuthFixture(t)
	first := f.tokens(t)
	input := CLIOAuthTokenInput{GrantType: "refresh_token", ClientID: CLIClientID, RefreshToken: first.RefreshToken}
	second, err := f.s.Token(context.Background(), input)
	require.NoError(t, err)
	require.NotEqual(t, first.AccessToken, second.AccessToken)
	require.NotEqual(t, first.RefreshToken, second.RefreshToken)
	_, err = f.s.Authenticate(context.Background(), first.AccessToken)
	require.NoError(t, err, "ordinary refresh must preserve in-flight access credentials")
	_, err = f.s.Authenticate(context.Background(), second.AccessToken)
	require.NoError(t, err)
	old := f.r.credentials[hashMCPOAuthSecret(first.RefreshToken)]
	require.Equal(t, old.UsedAt.Add(30*24*time.Hour), f.r.credentials[hashMCPOAuthSecret(second.RefreshToken)].ExpiresAt)
	_, err = f.s.Token(context.Background(), input)
	requireCLIOAuthError(t, err, "invalid_grant")
	_, err = f.s.Authenticate(context.Background(), second.AccessToken)
	require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
	input.RefreshToken = second.RefreshToken
	_, err = f.s.Token(context.Background(), input)
	requireCLIOAuthError(t, err, "invalid_grant")
}

func TestCLIOAuthGrantSlidingExpiry(t *testing.T) {
	now := time.Now().UTC()
	grant := CLIOAuthGrant{CreatedAt: now.Add(-29 * 24 * time.Hour), ExpiresAt: now.Add(24 * time.Hour)}
	require.Equal(t, now.Add(30*24*time.Hour), nextCLIOAuthGrantExpiry(&grant, now))
	grant.ExpiresAt = now.Add(31 * 24 * time.Hour)
	require.Equal(t, grant.ExpiresAt, nextCLIOAuthGrantExpiry(&grant, now))

	f := newCLIOAuthFixture(t)
	first := f.tokens(t)
	parent := f.r.credentials[hashMCPOAuthSecret(first.RefreshToken)]
	g := f.r.grants[parent.GrantID]
	limit := now.Add(time.Hour)
	g.CreatedAt = limit.Add(-180 * 24 * time.Hour)
	g.ExpiresAt = now.Add(time.Minute)
	parent.ExpiresAt = g.ExpiresAt
	pair, err := f.s.Token(context.Background(), CLIOAuthTokenInput{GrantType: "refresh_token", ClientID: CLIClientID, RefreshToken: first.RefreshToken})
	require.NoError(t, err)
	require.Equal(t, limit, g.ExpiresAt)
	require.Equal(t, int64(limit.Sub(*parent.UsedAt)/time.Second), pair.ExpiresIn)
	require.Equal(t, limit, f.r.credentials[hashMCPOAuthSecret(pair.AccessToken)].ExpiresAt)
	require.Equal(t, limit, f.r.credentials[hashMCPOAuthSecret(pair.RefreshToken)].ExpiresAt)
}

func TestCLIOAuthRefreshAttemptValidation(t *testing.T) {
	f := newCLIOAuthFixture(t)
	require.True(t, isValidCLIRefreshAttemptID("abc_ABC-123.0123"))
	require.True(t, isValidCLIRefreshAttemptID(strings.Repeat("X", 128)))
	for _, id := range []string{strings.Repeat("a", 15), strings.Repeat("b", 129), "012345678901234/", "012345678901234 ", "012345678901234中"} {
		_, err := f.s.Token(context.Background(), CLIOAuthTokenInput{GrantType: "refresh_token", ClientID: CLIClientID, RefreshAttemptID: id})
		requireCLIOAuthError(t, err, "invalid_request")
	}
	for _, grant := range []string{"authorization_code", CLIOAuthDeviceGrantType} {
		_, err := f.s.Token(context.Background(), CLIOAuthTokenInput{GrantType: grant, ClientID: CLIClientID, RefreshAttemptID: "0123456789abcdef"})
		requireCLIOAuthError(t, err, "invalid_request")
	}
}

func TestCLIOAuthRefreshRecovery(t *testing.T) {
	ctx := context.Background()
	for _, reason := range []string{"exhausted", "wrong", "missing", "expired window", "consumed child", "other branch"} {
		t.Run(reason, func(t *testing.T) {
			f := newCLIOAuthFixture(t)
			first := f.tokens(t)
			input := CLIOAuthTokenInput{GrantType: "refresh_token", ClientID: CLIClientID, RefreshToken: first.RefreshToken, RefreshAttemptID: "0123456789abcdef"}
			pair, err := f.s.Token(ctx, input)
			require.NoError(t, err)
			key := hashMCPOAuthSecret(first.RefreshToken)
			parent := f.r.credentials[key]
			require.Equal(t, hashMCPOAuthSecret(input.RefreshAttemptID), f.r.rotations[key].attemptHash)
			switch reason {
			case "exhausted":
				used := *parent.UsedAt
				for i := 0; i < 3; i++ {
					orphan := pair
					pair, err = f.s.Token(ctx, input)
					require.NoError(t, err)
					require.Equal(t, used, *parent.UsedAt)
					require.NotContains(t, f.r.credentials, hashMCPOAuthSecret(orphan.AccessToken))
					require.NotContains(t, f.r.credentials, hashMCPOAuthSecret(orphan.RefreshToken))
					_, err = f.s.Authenticate(ctx, pair.AccessToken)
					require.NoError(t, err)
				}
			case "wrong":
				input.RefreshAttemptID = "fedcba9876543210"
			case "missing":
				input.RefreshAttemptID = ""
			case "expired window":
				used := time.Now().Add(-11 * time.Minute)
				parent.UsedAt = &used
			case "consumed child":
				child := input
				child.RefreshToken = pair.RefreshToken
				pair, err = f.s.Token(ctx, child)
				require.NoError(t, err)
			case "other branch":
				f.r.credentials["extra"] = &CLIOAuthCredential{GrantID: parent.GrantID, Kind: "refresh", ExpiresAt: parent.ExpiresAt}
			}
			_, err = f.s.Token(ctx, input)
			requireCLIOAuthError(t, err, "invalid_grant")
			require.NotNil(t, f.r.grants[parent.GrantID].RevokedAt)
			_, err = f.s.Authenticate(ctx, pair.AccessToken)
			require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
		})
	}
}

func TestCLIOAuthExpiryAndCredentialTypeBoundaries(t *testing.T) {
	t.Run("code", func(t *testing.T) {
		f := newCLIOAuthFixture(t)
		input := f.code(t)
		f.r.codes[hashMCPOAuthSecret(input.Code)].ExpiresAt = time.Now().Add(-time.Second)
		_, err := f.s.Token(context.Background(), input)
		requireCLIOAuthError(t, err, "invalid_grant")
	})
	for _, kind := range []string{"access", "refresh", "grant"} {
		t.Run(kind, func(t *testing.T) {
			f := newCLIOAuthFixture(t)
			tokens := f.tokens(t)
			principal, err := f.s.Authenticate(context.Background(), tokens.AccessToken)
			require.NoError(t, err)
			past := time.Now().Add(-time.Second)
			switch kind {
			case "access":
				f.r.credentials[hashMCPOAuthSecret(tokens.AccessToken)].ExpiresAt = past
			case "refresh":
				f.r.credentials[hashMCPOAuthSecret(tokens.RefreshToken)].ExpiresAt = past
			case "grant":
				f.r.grants[principal.Grant.ID].ExpiresAt = past
			}
			if kind != "refresh" {
				_, err = f.s.Authenticate(context.Background(), tokens.AccessToken)
				require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
			}
			if kind != "access" {
				_, err = f.s.Token(context.Background(), CLIOAuthTokenInput{GrantType: "refresh_token", ClientID: CLIClientID, RefreshToken: tokens.RefreshToken})
				requireCLIOAuthError(t, err, "invalid_grant")
			}
		})
	}
	f := newCLIOAuthFixture(t)
	tokens := f.tokens(t)
	_, err := f.s.Authenticate(context.Background(), tokens.RefreshToken)
	require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
	_, err = f.s.Authenticate(context.Background(), "mcp_legacy_personal_token")
	require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
}

func TestCLIOAuthAuthenticateThrottlesLastUsedWrites(t *testing.T) {
	f := newCLIOAuthFixture(t)
	tokens := f.tokens(t)
	for i := 0; i < 3; i++ {
		_, err := f.s.Authenticate(context.Background(), tokens.AccessToken)
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.r.touches)
	for _, grant := range f.r.grants {
		stale := time.Now().Add(-CLIOAuthTouchInterval - time.Second)
		grant.LastUsedAt = &stale
	}
	_, err := f.s.Authenticate(context.Background(), tokens.AccessToken)
	require.NoError(t, err)
	require.Equal(t, 2, f.r.touches)
}

func TestCLIOAuthLoopbackAndConsent(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:1/callback", "http://[::1]:65535/callback"} {
		require.True(t, validCLIRedirectURI(raw))
	}
	for _, raw := range []string{"http://localhost:34/callback", "http://[::1]/callback", "http://127.0.0.1:0/callback", "http://127.0.0.1:65536/callback", "http://127.0.0.2:12/callback", "https://127.0.0.1:3/callback", "http://a@127.0.0.1:3/callback", "http://127.0.0.1:3/%63allback", "http://[::1]:3/callback?", "http://[::1]:3/callback#", "http://[::1]:3/callback/"} {
		require.False(t, validCLIRedirectURI(raw), raw)
	}
	f := newCLIOAuthFixture(t)
	ctx := context.Background()
	preview, err := f.s.Preview(ctx, 7, f.authorize)
	require.NoError(t, err)
	require.Len(t, preview.RequestedScopes, 2)
	require.Equal(t, "Laptop", preview.DeviceName)
	raw, err := f.s.Decide(ctx, 7, CLIOAuthConsentInput{Authorization: f.authorize})
	require.NoError(t, err)
	u, err := url.Parse(raw)
	require.NoError(t, err)
	require.Equal(t, "access_denied", u.Query().Get("error"))
	require.Equal(t, "a&b", u.Query().Get("state"))
	for _, ids := range [][]string{nil, {"voice:read"}, {"canvas:write"}, {"keys:*"}} {
		_, err = f.s.Decide(ctx, 7, CLIOAuthConsentInput{Authorization: f.authorize, Approved: true, Scopes: ids})
		requireCLIOAuthError(t, err, "invalid_scope")
	}
	require.Empty(t, f.r.grants)
	for _, mutate := range []func(*CLIOAuthAuthorizeInput){func(a *CLIOAuthAuthorizeInput) { a.DeviceName = strings.Repeat("中", 121) }, func(a *CLIOAuthAuthorizeInput) { a.CodeChallengeMethod = "plain" }, func(a *CLIOAuthAuthorizeInput) { a.CodeChallenge = "x" }, func(a *CLIOAuthAuthorizeInput) { a.State = "" }, func(a *CLIOAuthAuthorizeInput) { a.ClientID = "other" }, func(a *CLIOAuthAuthorizeInput) { a.Scope = "voice:admin" }, func(a *CLIOAuthAuthorizeInput) { a.Resource = "mcp" }} {
		a := f.authorize
		mutate(&a)
		_, err = f.s.Preview(ctx, 7, a)
		require.Error(t, err)
	}
}
func TestCLIOAuthBindingsAndRevocation(t *testing.T) {
	f := newCLIOAuthFixture(t)
	ctx := context.Background()
	code := f.code(t)
	for _, mutate := range []func(*CLIOAuthTokenInput){func(i *CLIOAuthTokenInput) { i.ClientID = "other" }, func(i *CLIOAuthTokenInput) { i.RedirectURI = "http://127.0.0.1:4321/callback" }, func(i *CLIOAuthTokenInput) { i.Resource = "mcp" }, func(i *CLIOAuthTokenInput) { i.CodeVerifier = strings.Repeat("b", 43) }} {
		bad := code
		mutate(&bad)
		_, err := f.s.Token(ctx, bad)
		require.Error(t, err)
	}
	pair, err := f.s.Token(ctx, code)
	require.NoError(t, err)
	_, err = f.s.Token(ctx, code)
	requireCLIOAuthError(t, err, "invalid_grant")
	p, err := f.s.Authenticate(ctx, pair.AccessToken)
	require.NoError(t, err)
	require.Equal(t, []string{"account:read"}, p.Grant.Scopes)
	require.NotContains(t, f.r.codes, code.Code)
	require.NotContains(t, f.r.credentials, pair.AccessToken)
	require.NotContains(t, f.r.credentials, pair.RefreshToken)
	require.ErrorIs(t, f.s.RevokeGrant(ctx, 8, p.Grant.ID), ErrCLIOAuthGrantNotFound)
	for range 2 {
		require.NoError(t, f.s.RevokeToken(ctx, CLIClientID, pair.RefreshToken))
	}
	_, err = f.s.Authenticate(ctx, pair.AccessToken)
	require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
}
func TestCLIOAuthLiveOwner(t *testing.T) {
	for _, mutate := range []func(*cliFixture){func(f *cliFixture) { f.u.user.TokenVersion++ }, func(f *cliFixture) { f.u.user.Status = "disabled" }, func(f *cliFixture) { f.u.user.Email = "team-principal-1" + TeamPrincipalEmailDomain }, func(f *cliFixture) { f.u.user = nil }} {
		f := newCLIOAuthFixture(t)
		pair := f.tokens(t)
		code := f.code(t)
		mutate(f)
		ctx := context.Background()
		_, err := f.s.Authenticate(ctx, pair.AccessToken)
		require.ErrorIs(t, err, ErrCLIOAuthInvalidToken)
		_, err = f.s.Token(ctx, code)
		requireCLIOAuthError(t, err, "invalid_grant")
		_, err = f.s.Token(ctx, CLIOAuthTokenInput{ClientID: CLIClientID, GrantType: "refresh_token", RefreshToken: pair.RefreshToken})
		requireCLIOAuthError(t, err, "invalid_grant")
	}
}
