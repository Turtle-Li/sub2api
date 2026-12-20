package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

type stubVoiceCleanupStore struct {
	items   []PendingUpstreamVoiceDelete
	marked  []int64
	touched []int64
}

func (s *stubVoiceCleanupStore) ListPendingUpstreamVoiceDeletes(context.Context, int) ([]PendingUpstreamVoiceDelete, error) {
	return s.items, nil
}
func (s *stubVoiceCleanupStore) MarkVoiceUpstreamDeleted(_ context.Context, id int64) error {
	s.marked = append(s.marked, id)
	return nil
}
func (s *stubVoiceCleanupStore) TouchPendingUpstreamVoiceDelete(_ context.Context, id int64) error {
	s.touched = append(s.touched, id)
	return nil
}

type stubVoiceEraser struct {
	accounts map[int64]*Account
	failIDs  map[string]error
	deleted  []string
}

func (e *stubVoiceEraser) GetAccountByID(_ context.Context, accountID int64) (*Account, error) {
	acc, ok := e.accounts[accountID]
	if !ok {
		return nil, ErrAccountNotFound
	}
	return acc, nil
}
func (e *stubVoiceEraser) DeleteDashScopeVoice(_ context.Context, _ *Account, upstreamVoiceID string) error {
	if err, bad := e.failIDs[upstreamVoiceID]; bad {
		return err
	}
	e.deleted = append(e.deleted, "dashscope:"+upstreamVoiceID)
	return nil
}
func (e *stubVoiceEraser) DeleteGrokCustomVoice(_ context.Context, _ *Account, upstreamVoiceID string) error {
	if err, bad := e.failIDs[upstreamVoiceID]; bad {
		return err
	}
	e.deleted = append(e.deleted, "grok:"+upstreamVoiceID)
	return nil
}

func TestVoiceUpstreamReaper_SweepOnceDeletesAndRetries(t *testing.T) {
	store := &stubVoiceCleanupStore{
		items: []PendingUpstreamVoiceDelete{
			{ID: 1, PublicID: "cv_ok_dash", AccountID: 10, Provider: CustomVoiceProviderDashScope, UpstreamVoiceID: "v_dash_1"},
			{ID: 2, PublicID: "cv_fail_dash", AccountID: 10, Provider: CustomVoiceProviderDashScope, UpstreamVoiceID: "v_dash_fail"},
			{ID: 3, PublicID: "cv_ok_grok", AccountID: 11, Provider: CustomVoiceProviderGrok, UpstreamVoiceID: "v_grok_1"},
			{ID: 4, PublicID: "cv_gone_acc", AccountID: 99, Provider: CustomVoiceProviderDashScope, UpstreamVoiceID: "v_orphan"},
		},
	}
	eraser := &stubVoiceEraser{
		accounts: map[int64]*Account{
			10: {ID: 10, Schedulable: false}, // Even paused accounts must be cleaned upstream!
			11: {ID: 11, Schedulable: true},
		},
		failIDs: map[string]error{
			"v_dash_fail": errors.New("upstream 503"),
		},
	}

	reaper := &VoiceUpstreamReaper{store: store, eraser: eraser}
	erased, failed := reaper.SweepOnce(context.Background())
	// Missing account (#4) MUST NOT be marked deleted; it stays pending retry until reconciled.
	require.Equal(t, 2, erased)
	require.Equal(t, 2, failed)
	require.Equal(t, []string{"dashscope:v_dash_1", "grok:v_grok_1"}, eraser.deleted)
	require.Equal(t, []int64{1, 3}, store.marked)
	require.Equal(t, []int64{2, 4}, store.touched)
}

func TestMemberTeamVoiceStatus_CanEnrollForTeam(t *testing.T) {
	// Regular member without approved grant cannot enroll for team.
	require.False(t, (&MemberTeamVoiceStatus{
		InActiveTeam:      true,
		TeamID:            7,
		TeamRole:          "member",
		TeamMaxVoices:     5,
		TeamUsedVoices:    1,
		ApprovedRemaining: 0,
	}).CanEnrollForTeam())

	// Regular member WITH approved grant can enroll for team.
	require.True(t, (&MemberTeamVoiceStatus{
		InActiveTeam:      true,
		TeamID:            7,
		TeamRole:          "member",
		TeamMaxVoices:     5,
		TeamUsedVoices:    5,
		ApprovedRemaining: 1,
	}).CanEnrollForTeam())

	// Owner/admin can enroll directly while unreserved team slots remain.
	require.True(t, (&MemberTeamVoiceStatus{
		InActiveTeam:      true,
		TeamID:            7,
		TeamRole:          "admin",
		TeamMaxVoices:     5,
		TeamUsedVoices:    2,
		TeamReservedCount: 2,
		ApprovedRemaining: 0,
	}).CanEnrollForTeam())

	// Owner/admin blocked when all slots are used or reserved for pending grants.
	require.False(t, (&MemberTeamVoiceStatus{
		InActiveTeam:      true,
		TeamID:            7,
		TeamRole:          "owner",
		TeamMaxVoices:     5,
		TeamUsedVoices:    3,
		TeamReservedCount: 2,
		ApprovedRemaining: 0,
	}).CanEnrollForTeam())
}

func TestTeamVoiceCapacityRequestAndAdminQuotasValidation(t *testing.T) {
	neg := -1
	over := 201
	zero := 0
	valid := 12

	require.Error(t, (&TeamAdminQuotasUpdate{MaxCustomVoices: &neg}).Validate())
	require.Error(t, (&TeamAdminQuotasUpdate{MaxCustomVoices: &over}).Validate())
	require.NoError(t, (&TeamAdminQuotasUpdate{MaxCustomVoices: &zero}).Validate())
	require.NoError(t, (&TeamAdminQuotasUpdate{MaxCustomVoices: &valid}).Validate())

	require.Error(t, (&TeamVoiceCapacityRequestCreate{RequestedLimit: 0}).Validate())
	require.Error(t, (&TeamVoiceCapacityRequestCreate{RequestedLimit: 201}).Validate())
	require.NoError(t, (&TeamVoiceCapacityRequestCreate{RequestedLimit: 10, Reason: "项目扩容"}).Validate())

	require.Error(t, (&TeamVoiceCapacityRequestReview{Action: "invalid"}).Validate())
	require.Error(t, (&TeamVoiceCapacityRequestReview{Action: "approve", ApprovedLimit: &zero}).Validate())
	require.NoError(t, (&TeamVoiceCapacityRequestReview{Action: "approve", ApprovedLimit: &valid}).Validate())
	require.NoError(t, (&TeamVoiceCapacityRequestReview{Action: "reject", ReviewNote: "暂不扩容"}).Validate())
}

type stubTeamConcurrencyCache struct {
	ConcurrencyCache
	userAcquired   bool
	userReleased   int
	memberAllowed  bool
	memberReleased int
}

func (c *stubTeamConcurrencyCache) AcquireUserSlot(_ context.Context, _ int64, _ int, _ string) (bool, error) {
	return c.userAcquired, nil
}
func (c *stubTeamConcurrencyCache) ReleaseUserSlot(_ context.Context, _ int64, _ string) error {
	c.userReleased++
	return nil
}
func (c *stubTeamConcurrencyCache) AcquireTeamSlots(_ context.Context, _ int64, _ []TeamRequestScope, _ string) (bool, error) {
	return c.memberAllowed, nil
}
func (c *stubTeamConcurrencyCache) RenewTeamSlots(_ context.Context, _ int64, _ []TeamRequestScope, _ string) (bool, error) {
	return true, nil
}
func (c *stubTeamConcurrencyCache) ReleaseTeamSlots(_ context.Context, _ int64, _ []TeamRequestScope, _ string) error {
	c.memberReleased++
	return nil
}

func TestAcquireCLITeamRequestGuard_ReleasesPrincipalSlotWhenMemberSlotDenied(t *testing.T) {
	teamID := int64(7)
	cache := &stubTeamConcurrencyCache{
		userAcquired:  true,
		memberAllowed: false,
	}
	conc := NewConcurrencyService(cache)
	d := CLITeamBillingDecision{
		ActorUserID:              42,
		BillingUserID:            900,
		TeamID:                   &teamID,
		TeamEffectiveConcurrency: 10,
		MemberConcurrencyLimit:   2,
	}

	release, err := AcquireCLITeamRequestGuard(context.Background(), d, conc, nil)
	require.ErrorIs(t, err, ErrTeamConcurrencyExceeded)
	require.Nil(t, release)
	require.Equal(t, 1, cache.userReleased, "principal concurrency slot must be released if member slot acquisition fails")
}

func TestAcquireCLITeamRequestGuard_AcquiresAndReleasesBothSlots(t *testing.T) {
	teamID := int64(7)
	cache := &stubTeamConcurrencyCache{
		userAcquired:  true,
		memberAllowed: true,
	}
	conc := NewConcurrencyService(cache)
	d := CLITeamBillingDecision{
		ActorUserID:              42,
		BillingUserID:            900,
		TeamID:                   &teamID,
		TeamEffectiveConcurrency: 10,
		MemberConcurrencyLimit:   2,
	}

	release, err := AcquireCLITeamRequestGuard(context.Background(), d, conc, nil)
	require.NoError(t, err)
	require.NotNil(t, release)
	release()
	require.Equal(t, 1, cache.userReleased)
	require.Equal(t, 1, cache.memberReleased)
}

type stubUserRPMCacheForCLI struct {
	UserRPMCache
	count int
	err   error
	calls []int64
}

func (s *stubUserRPMCacheForCLI) IncrementUserRPM(_ context.Context, userID int64) (int, error) {
	s.calls = append(s.calls, userID)
	if s.err != nil {
		return 0, s.err
	}
	s.count++
	return s.count, nil
}

func TestAcquireCLITeamRequestGuard_TeamRPMUsesPrincipalRPMCacheAndFailsClosed(t *testing.T) {
	teamID := int64(7)
	cache := &stubTeamConcurrencyCache{userAcquired: true, memberAllowed: true}
	conc := NewConcurrencyService(cache)

	// 1. Missing billingCache when TeamRPMLimit > 0 MUST fail closed before acquiring concurrency slots.
	d := CLITeamBillingDecision{
		ActorUserID:              42,
		BillingUserID:            900,
		TeamID:                   &teamID,
		TeamEffectiveConcurrency: 10,
		MemberConcurrencyLimit:   2,
		TeamRPMLimit:             5,
	}
	rel, err := AcquireCLITeamRequestGuard(context.Background(), d, conc, nil)
	require.ErrorIs(t, err, ErrTeamBillingUnavailable)
	require.Nil(t, rel)
	require.Equal(t, 0, cache.userReleased)
	require.Equal(t, 0, cache.memberReleased)

	// 2. Team RPM delegates to principal userRPMCache and blocks when exceeded.
	rpmStub := &stubUserRPMCacheForCLI{count: 5} // next call returns 6 > limit 5
	billCache := &BillingCacheService{userRPMCache: rpmStub}
	rel, err = AcquireCLITeamRequestGuard(context.Background(), d, conc, billCache)
	require.ErrorIs(t, err, ErrTeamRPMExceeded)
	require.Nil(t, rel)
	require.Equal(t, []int64{900}, rpmStub.calls)
	require.Equal(t, 0, cache.userReleased)
	require.Equal(t, 0, cache.memberReleased)

	// 3. Within limit acquires and releases both concurrency slots cleanly.
	rpmStub.count = 0
	rel, err = AcquireCLITeamRequestGuard(context.Background(), d, conc, billCache)
	require.NoError(t, err)
	require.NotNil(t, rel)
	rel()
	require.Equal(t, []int64{900, 900}, rpmStub.calls)
	require.Equal(t, 1, cache.userReleased)
	require.Equal(t, 1, cache.memberReleased)
}

func TestDeleteDashScopeVoice_Rejects2xxBusinessErrorCode(t *testing.T) {
	var respStatus int
	var respBody string
	var redirectTo string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fake-success" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"output":{},"request_id":"req-fake-redirect-target"}`))
			return
		}
		if redirectTo != "" {
			w.Header().Set("Location", redirectTo)
			w.WriteHeader(respStatus)
			_, _ = w.Write([]byte(respBody))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(respStatus)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	// Honor the production HTTPUpstreamRedirectsDisabled context flag instead of pre-disabling
	// redirects on the test client, so this test proves DeleteDashScopeVoice itself sets the flag.
	svc := &OpenAIGatewayService{httpUpstream: &simpleHTTPUpstream{client: srv.Client()}}
	acc := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": srv.URL,
		},
	}

	// Non-not-found business error inside HTTP 200 MUST fail.
	respStatus, respBody = http.StatusOK, `{"code":"InternalError","message":"upstream busy"}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// Generic HTTP 404 (e.g. bad route / gateway 404) MUST NOT be treated as deleted (P1-R05).
	respStatus, respBody = http.StatusNotFound, `not found`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// ModelNotFound / non-voice ResourceNotFound / "voice model not found" MUST NOT be treated as deleted (P1-05).
	respStatus, respBody = http.StatusBadRequest, `{"code":"ModelNotFound","message":"model does not exist"}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusNotFound, `{"code":"ResourceNotFound","message":"deployment endpoint not found"}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusBadRequest, `{"code":"InvalidParameter","message":"voice model not found"}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// Nested error objects, top-level failure status, output.error_code, or explicit FAILED output inside HTTP 200 MUST fail (P1-05 / P1-E).
	respStatus, respBody = http.StatusOK, `{"request_id":"req-1","error":{"code":"InternalError","message":"failed"}}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusOK, `{"request_id":"req-2","output":{"status":"FAILED","message":"delete failed"}}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusOK, `{"request_id":"req-3","status":"FAILED","message":"top-level failed"}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusOK, `{"request_id":"req-4","output":{"error_code":"InternalError","message":"nested error_code"}}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// Empty 200 body or JSON object without output/request_id MUST fail.
	respStatus, respBody = http.StatusOK, ``
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusOK, `{}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// Real 302 redirect with Location -> fake 200 {"output":{},"request_id":...} MUST NOT be followed (P1-E).
	respStatus, respBody, redirectTo = http.StatusFound, ``, srv.URL+"/fake-success"
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	redirectTo = ""
	// 5xx server error MUST fail even with Voice.NotFound payload.
	respStatus, respBody = http.StatusInternalServerError, `{"code":"Voice.NotFound","message":"voice not found"}`
	require.Error(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// Explicit voice-specific NotFound is accepted as confirmed gone.
	respStatus, respBody = http.StatusOK, `{"code":"Voice.NotFound","message":"voice not found"}`
	require.NoError(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
	respStatus, respBody = http.StatusNotFound, `{"code":"ResourceNotFound","message":"voice does not exist"}`
	require.NoError(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))

	// Canonical DashScope success response with output/request_id succeeds.
	respStatus, respBody = http.StatusOK, `{"output":{},"request_id":"req-1"}`
	require.NoError(t, svc.DeleteDashScopeVoice(context.Background(), acc, "v_123"))
}

type simpleHTTPUpstream struct {
	HTTPUpstream
	client *http.Client
}

func (u *simpleHTTPUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	c := u.client
	if HTTPUpstreamRedirectsDisabled(req.Context()) {
		clone := *c
		clone.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		c = &clone
	}
	return c.Do(req)
}
