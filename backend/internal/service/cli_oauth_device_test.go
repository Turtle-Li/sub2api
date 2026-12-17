package service

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/stretchr/testify/require"
)

type cliOAuthDeviceMemoryRepo struct {
	*cliOAuthMemoryRepo
	hmacKey []byte
	devices map[string]*CLIOAuthDeviceAuthorization // keyed by DeviceCodeHash
	users   map[int64]*User
}

func newCLIOAuthDeviceMemoryRepo(users map[int64]*User) *cliOAuthDeviceMemoryRepo {
	return &cliOAuthDeviceMemoryRepo{
		cliOAuthMemoryRepo: &cliOAuthMemoryRepo{
			grants:      map[string]*CLIOAuthGrant{},
			codes:       map[string]*CLIOAuthCode{},
			credentials: map[string]*CLIOAuthCredential{},
		},
		hmacKey: []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"),
		devices: map[string]*CLIOAuthDeviceAuthorization{},
		users:   users,
	}
}

func (r *cliOAuthDeviceMemoryRepo) DeviceCodeHMACKey(context.Context) ([]byte, error) {
	return r.hmacKey, nil
}

func (r *cliOAuthDeviceMemoryRepo) CreateDeviceAuthorization(_ context.Context, record *CLIOAuthDeviceAuthorization, pruneBefore time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, existing := range r.devices {
		if existing.ExpiresAt.Before(pruneBefore) {
			delete(r.devices, k)
		}
	}
	for _, existing := range r.devices {
		if existing.UserCodeHash == record.UserCodeHash {
			return ErrCLIOAuthDeviceCollision
		}
	}
	cp := *record
	cp.RequestedScopes = append([]string(nil), record.RequestedScopes...)
	r.devices[record.DeviceCodeHash] = &cp
	return nil
}

func (r *cliOAuthDeviceMemoryRepo) GetDeviceAuthorizationByUserCodeHash(_ context.Context, userCodeHash string) (*CLIOAuthDeviceAuthorization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.devices {
		if rec.UserCodeHash == userCodeHash {
			cp := *rec
			cp.RequestedScopes = append([]string(nil), rec.RequestedScopes...)
			if rec.GrantID != nil {
				gid := *rec.GrantID
				cp.GrantID = &gid
			}
			return &cp, nil
		}
	}
	return nil, ErrCLIOAuthNotFound
}

func (r *cliOAuthDeviceMemoryRepo) GetDeviceAuthorizationByCodeHash(_ context.Context, deviceCodeHash string) (*CLIOAuthDeviceAuthorization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.devices[deviceCodeHash]
	if rec == nil {
		return nil, ErrCLIOAuthNotFound
	}
	cp := *rec
	cp.RequestedScopes = append([]string(nil), rec.RequestedScopes...)
	if rec.GrantID != nil {
		gid := *rec.GrantID
		cp.GrantID = &gid
	}
	return &cp, nil
}

func (r *cliOAuthDeviceMemoryRepo) ApproveDeviceAuthorization(_ context.Context, deviceCodeHash string, grant *CLIOAuthGrant, limit int, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, existing := range r.grants {
		if existing.UserID == grant.UserID && existing.RevokedAt == nil && existing.ExpiresAt.After(now) {
			count++
		}
	}
	if count >= limit {
		return ErrCLIOAuthGrantLimit
	}
	rec := r.devices[deviceCodeHash]
	if rec == nil {
		return ErrCLIOAuthNotFound
	}
	if !now.Before(rec.ExpiresAt) {
		return ErrCLIOAuthDeviceExpired
	}
	if rec.Status != CLIDeviceStatusPending {
		return ErrCLIOAuthDeviceAlreadyDecided
	}
	gCopy := *grant
	gCopy.Scopes = append([]string(nil), grant.Scopes...)
	r.grants[grant.ID] = &gCopy
	gid := grant.ID
	rec.GrantID = &gid
	rec.Status = CLIDeviceStatusApproved
	tCopy := now
	rec.DecidedAt = &tCopy
	return nil
}

func (r *cliOAuthDeviceMemoryRepo) DenyDeviceAuthorization(_ context.Context, deviceCodeHash string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.devices[deviceCodeHash]
	if rec == nil {
		return ErrCLIOAuthNotFound
	}
	if !now.Before(rec.ExpiresAt) {
		return ErrCLIOAuthDeviceExpired
	}
	if rec.Status != CLIDeviceStatusPending {
		return ErrCLIOAuthDeviceAlreadyDecided
	}
	rec.Status = CLIDeviceStatusDenied
	tCopy := now
	rec.DecidedAt = &tCopy
	return nil
}

func (r *cliOAuthDeviceMemoryRepo) RecordDevicePoll(_ context.Context, deviceCodeHash string, now time.Time, slowDownStep time.Duration) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.devices[deviceCodeHash]
	if rec == nil {
		return "", ErrCLIOAuthNotFound
	}
	if rec.Status == CLIDeviceStatusDenied {
		return rec.Status, ErrCLIOAuthDeviceDenied
	}
	if rec.Status == CLIDeviceStatusConsumed {
		return rec.Status, ErrCLIOAuthNotFound
	}
	if !now.Before(rec.ExpiresAt) {
		return rec.Status, ErrCLIOAuthDeviceExpired
	}
	if rec.Status == CLIDeviceStatusApproved {
		return rec.Status, ErrCLIOAuthDeviceApproved
	}
	if now.Before(rec.NextPollAt) {
		rec.PollInterval += int(slowDownStep / time.Second)
		rec.NextPollAt = now.Add(time.Duration(rec.PollInterval) * time.Second)
		return rec.Status, ErrCLIOAuthDeviceSlowDown
	}
	rec.NextPollAt = now.Add(time.Duration(rec.PollInterval) * time.Second)
	return rec.Status, ErrCLIOAuthDevicePending
}

func (r *cliOAuthDeviceMemoryRepo) ExchangeDeviceAuthorization(
	_ context.Context,
	deviceCodeHash string,
	grantID string,
	userID int64,
	now time.Time,
	fullGrantExpiry time.Time,
	access *CLIOAuthCredential,
	refresh *CLIOAuthCredential,
	checkLockedUser func(*User, *CLIOAuthGrant) bool,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	user := r.users[userID]
	if user == nil {
		return ErrCLIOAuthDeviceNotEligible
	}
	grant := r.grants[grantID]
	if grant == nil {
		return ErrCLIOAuthNotFound
	}
	rec := r.devices[deviceCodeHash]
	if rec == nil {
		return ErrCLIOAuthNotFound
	}
	if rec.GrantID == nil || *rec.GrantID != grant.ID || grant.UserID != user.ID {
		return ErrCLIOAuthNotFound
	}
	if rec.Status == CLIDeviceStatusConsumed {
		return ErrCLIOAuthNotFound
	}
	if rec.Status == CLIDeviceStatusDenied {
		return ErrCLIOAuthDeviceDenied
	}
	if !now.Before(rec.ExpiresAt) {
		return ErrCLIOAuthDeviceExpired
	}
	if grant.RevokedAt != nil || (checkLockedUser != nil && !checkLockedUser(user, grant)) {
		return ErrCLIOAuthDeviceNotEligible
	}
	if rec.Status != CLIDeviceStatusApproved {
		return ErrCLIOAuthDevicePending
	}
	if !now.Before(grant.ExpiresAt) {
		return ErrCLIOAuthDeviceExpired
	}
	grant.ExpiresAt = fullGrantExpiry
	rec.Status = CLIDeviceStatusConsumed
	tCopy := now
	rec.ConsumedAt = &tCopy
	r.credentials[access.Hash] = access
	if refresh != nil {
		r.credentials[refresh.Hash] = refresh
	}
	return nil
}

func (r *cliOAuthDeviceMemoryRepo) ListPendingExchangeGrantIDs(_ context.Context, userID int64, now time.Time) (map[string]bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]bool)
	for _, rec := range r.devices {
		if rec.Status != CLIDeviceStatusApproved || !now.Before(rec.ExpiresAt) || rec.GrantID == nil {
			continue
		}
		if g := r.grants[*rec.GrantID]; g != nil && g.UserID == userID && g.RevokedAt == nil {
			out[g.ID] = true
		}
	}
	return out, nil
}

type cliDeviceMultiUserRepo struct {
	UserRepository
	users map[int64]*User
}

func (r *cliDeviceMultiUserRepo) GetByID(_ context.Context, id int64) (*User, error) {
	if u := r.users[id]; u != nil {
		cp := *u
		return &cp, nil
	}
	return nil, ErrUserNotFound
}

func newDeviceTestService() (*CLIOAuthService, *cliOAuthDeviceMemoryRepo, map[int64]*User) {
	users := map[int64]*User{
		42: {ID: 42, Email: "creator@example.org", PasswordHash: "hash-v1", Status: StatusActive},
		99: {ID: 99, Email: "other@example.org", PasswordHash: "hash-other", Status: StatusActive},
		77: {ID: 77, Email: "team-principal-5" + TeamPrincipalEmailDomain, PasswordHash: "hash-team", Status: StatusActive},
	}
	repo := newCLIOAuthDeviceMemoryRepo(users)
	userRepo := &cliDeviceMultiUserRepo{users: users}
	return NewCLIOAuthService(repo, userRepo), repo, users
}

func TestNormalizeCLIDeviceUserCode(t *testing.T) {
	compact, formatted, ok := NormalizeCLIDeviceUserCode("ab345-fghjk")
	require.True(t, ok)
	require.Equal(t, "AB345FGHJK", compact)
	require.Equal(t, "AB345-FGHJK", formatted)

	_, _, ok = NormalizeCLIDeviceUserCode("AB345 FGHJK")
	require.True(t, ok)

	// Ambiguous chars 0, O, 1, I and Unicode lookalikes must be rejected.
	for _, bad := range []string{"00000-22222", "OOOOO-22222", "11111-22222", "IIIII-22222", "AB345-FGHJ", "АВ345-FGHJK", "AB345_FGHJK"} {
		_, _, ok := NormalizeCLIDeviceUserCode(bad)
		require.False(t, ok, "expected %q to be rejected", bad)
	}
}

func TestCLIOAuthDeviceFlowLifecycleAndConcurrentExchange(t *testing.T) {
	svc, repo, _ := newDeviceTestService()
	ctx := context.Background()

	// Empty scope defaults to balanced "create" preset (excludes destructive delete scopes).
	start, err := svc.StartDeviceAuthorization(ctx, CLIOAuthDeviceStartInput{
		ClientID:   CLIClientID,
		Resource:   CLIResource,
		DeviceName: "Linux amd64 · Remote CLI",
	})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(start.DeviceCode, CLIOAuthDeviceCodePrefix))
	require.Len(t, start.UserCode, 11)
	require.Equal(t, int64(600), start.ExpiresIn)
	require.Equal(t, int64(5), start.Interval)

	// Immediate poll before interval must trigger slow_down.
	_, err = svc.Token(ctx, CLIOAuthTokenInput{
		GrantType:  CLIOAuthDeviceGrantType,
		ClientID:   CLIClientID,
		DeviceCode: start.DeviceCode,
		Resource:   CLIResource,
	})
	var oauthErr *CLIOAuthError
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "slow_down", oauthErr.Code)

	// Advance next_poll_at to the past -> authorization_pending.
	codeHash := hashMCPOAuthSecret(start.DeviceCode)
	repo.mu.Lock()
	repo.devices[codeHash].NextPollAt = time.Now().UTC().Add(-time.Second)
	repo.mu.Unlock()
	_, err = svc.Token(ctx, CLIOAuthTokenInput{
		GrantType:  CLIOAuthDeviceGrantType,
		ClientID:   CLIClientID,
		DeviceCode: start.DeviceCode,
	})
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "authorization_pending", oauthErr.Code)

	// Preview verifies user_code and returns balanced create scopes without deletes.
	preview, err := svc.PreviewDeviceAuthorization(ctx, 42, strings.ToLower(start.UserCode))
	require.NoError(t, err)
	require.Equal(t, start.UserCode, preview.UserCode)
	require.NotEmpty(t, preview.PreviewToken)
	for _, sc := range preview.RequestedScopes {
		require.False(t, sc.Destructive, "default create preset must not include destructive scope %s", sc.ID)
	}

	// Wrong user trying to use user 42's preview token must fail.
	_, err = svc.DecideDeviceAuthorization(ctx, 99, CLIOAuthDeviceDecisionInput{
		UserCode:     start.UserCode,
		PreviewToken: preview.PreviewToken,
		Approved:     true,
		Scopes:       []string{useraccess.AccountRead},
	})
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "invalid_preview_token", oauthErr.Code)

	// User 42 approves a narrowed subset of scopes.
	approvedScopes := []string{useraccess.AccountRead, useraccess.ImageRead, useraccess.ImageCreate}
	decision, err := svc.DecideDeviceAuthorization(ctx, 42, CLIOAuthDeviceDecisionInput{
		UserCode:     start.UserCode,
		PreviewToken: preview.PreviewToken,
		Approved:     true,
		Scopes:       approvedScopes,
	})
	require.NoError(t, err)
	require.True(t, decision.Approved)
	require.NotEmpty(t, decision.GrantID)

	// Before exchange, reserved grant expires with device code and ListGrants flags PendingExchange=true.
	grants, err := svc.ListGrants(ctx, 42)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.True(t, grants[0].PendingExchange)
	require.True(t, grants[0].ExpiresAt.Before(time.Now().UTC().Add(15*time.Minute)))

	// 50 concurrent exchanges: strictly 1 succeeds, others get invalid_grant, and the issued token stays valid.
	var successCount atomic.Int32
	var winningToken *CLIOAuthTokenResponse
	var winMu sync.Mutex
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, exErr := svc.Token(ctx, CLIOAuthTokenInput{
				GrantType:  CLIOAuthDeviceGrantType,
				ClientID:   CLIClientID,
				DeviceCode: start.DeviceCode,
				Resource:   CLIResource,
			})
			if exErr == nil {
				successCount.Add(1)
				winMu.Lock()
				winningToken = tok
				winMu.Unlock()
			} else {
				var oe *CLIOAuthError
				require.ErrorAs(t, exErr, &oe)
				require.Equal(t, "invalid_grant", oe.Code)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), successCount.Load())
	require.NotNil(t, winningToken)
	require.True(t, strings.HasPrefix(winningToken.AccessToken, CLIAccessTokenPrefix))
	require.True(t, strings.HasPrefix(winningToken.RefreshToken, CLIRefreshTokenPrefix))

	// After exchange, grant is extended to 30 days, PendingExchange is false, and AT authenticates.
	grants, err = svc.ListGrants(ctx, 42)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.False(t, grants[0].PendingExchange)
	require.True(t, grants[0].ExpiresAt.After(time.Now().UTC().Add(29*24*time.Hour)))

	principal, err := svc.Authenticate(ctx, winningToken.AccessToken)
	require.NoError(t, err)
	require.Equal(t, int64(42), principal.User.ID)
	require.Equal(t, approvedScopes, principal.Grant.Scopes)

	// Legacy sub2_cli + urn:sub2api:cli:v1 clients remain silently compatible for smooth upgrades.
	legacyStart, err := svc.StartDeviceAuthorization(ctx, CLIOAuthDeviceStartInput{
		ClientID:   LegacyCLIClientID,
		Resource:   LegacyCLIResource,
		Scope:      "account:read",
		DeviceName: "legacy-linux",
	})
	require.NoError(t, err)
	legacyPreview, err := svc.PreviewDeviceAuthorization(ctx, 42, legacyStart.UserCode)
	require.NoError(t, err)
	require.Equal(t, LegacyCLIClientID, legacyPreview.ClientID)
	require.Equal(t, LegacyCLIResource, legacyPreview.Resource)
	_, err = svc.DecideDeviceAuthorization(ctx, 42, CLIOAuthDeviceDecisionInput{
		UserCode:     legacyStart.UserCode,
		PreviewToken: legacyPreview.PreviewToken,
		Approved:     true,
		Scopes:       []string{"account:read"},
	})
	require.NoError(t, err)
	legacyTok, err := svc.Token(ctx, CLIOAuthTokenInput{
		GrantType:  CLIOAuthDeviceGrantType,
		ClientID:   LegacyCLIClientID,
		DeviceCode: legacyStart.DeviceCode,
		Resource:   LegacyCLIResource,
	})
	require.NoError(t, err)
	legacyPrincipal, err := svc.Authenticate(ctx, legacyTok.AccessToken)
	require.NoError(t, err)
	require.Equal(t, int64(42), legacyPrincipal.User.ID)
}

func TestCLIOAuthDeviceFlowSecurityGuards(t *testing.T) {
	svc, repo, users := newDeviceTestService()
	ctx := context.Background()

	// Reject BiDi control characters in device_name.
	_, err := svc.StartDeviceAuthorization(ctx, CLIOAuthDeviceStartInput{
		ClientID:   CLIClientID,
		DeviceName: "safe\u202Eevil",
	})
	var oauthErr *CLIOAuthError
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "invalid_request", oauthErr.Code)

	// Reject TeamPrincipal user from previewing.
	start, err := svc.StartDeviceAuthorization(ctx, CLIOAuthDeviceStartInput{
		ClientID: CLIClientID,
		Scope:    useraccess.AccountRead,
	})
	require.NoError(t, err)
	_, err = svc.PreviewDeviceAuthorization(ctx, 77, start.UserCode)
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "access_denied", oauthErr.Code)

	// Reject scope escalation beyond requested scopes.
	preview, err := svc.PreviewDeviceAuthorization(ctx, 42, start.UserCode)
	require.NoError(t, err)
	_, err = svc.DecideDeviceAuthorization(ctx, 42, CLIOAuthDeviceDecisionInput{
		UserCode:     start.UserCode,
		PreviewToken: preview.PreviewToken,
		Approved:     true,
		Scopes:       []string{useraccess.AccountRead, useraccess.ImageCreate},
	})
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "invalid_scope", oauthErr.Code)

	// Password change after approval invalidates exchange.
	_, err = svc.DecideDeviceAuthorization(ctx, 42, CLIOAuthDeviceDecisionInput{
		UserCode:     start.UserCode,
		PreviewToken: preview.PreviewToken,
		Approved:     true,
		Scopes:       []string{useraccess.AccountRead},
	})
	require.NoError(t, err)
	repo.mu.Lock()
	users[42].PasswordHash = "hash-v2-changed"
	repo.mu.Unlock()
	_, err = svc.Token(ctx, CLIOAuthTokenInput{
		GrantType:  CLIOAuthDeviceGrantType,
		ClientID:   CLIClientID,
		DeviceCode: start.DeviceCode,
	})
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "invalid_grant", oauthErr.Code)

	// Denial flow returns access_denied and creates no grant.
	start2, err := svc.StartDeviceAuthorization(ctx, CLIOAuthDeviceStartInput{ClientID: CLIClientID})
	require.NoError(t, err)
	preview2, err := svc.PreviewDeviceAuthorization(ctx, 99, start2.UserCode)
	require.NoError(t, err)
	denyRes, err := svc.DecideDeviceAuthorization(ctx, 99, CLIOAuthDeviceDecisionInput{
		UserCode:     start2.UserCode,
		PreviewToken: preview2.PreviewToken,
		Approved:     false,
	})
	require.NoError(t, err)
	require.False(t, denyRes.Approved)
	_, err = svc.Token(ctx, CLIOAuthTokenInput{
		GrantType:  CLIOAuthDeviceGrantType,
		ClientID:   CLIClientID,
		DeviceCode: start2.DeviceCode,
	})
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "access_denied", oauthErr.Code)
	grants99, err := svc.ListGrants(ctx, 99)
	require.NoError(t, err)
	require.Empty(t, grants99)
}
