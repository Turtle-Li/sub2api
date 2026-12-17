//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type nonStreamDisconnectRoundTripFunc func(*http.Request) (*http.Response, error)

func (f nonStreamDisconnectRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// realDoUpstreamAdapter wires service.HTTPUpstream directly into production
// repository.doUpstreamRequest with a caller-supplied http.Client (RoundTripper).
type realDoUpstreamAdapter struct {
	client       *http.Client
	drainTimeout time.Duration
	onBeforeDo   func(*http.Request)
}

func (a *realDoUpstreamAdapter) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	if a.onBeforeDo != nil {
		a.onBeforeDo(req)
	}
	return doUpstreamRequest(a.client, req, a.drainTimeout, accountID)
}

func (a *realDoUpstreamAdapter) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return a.Do(req, proxyURL, accountID, accountConcurrency)
}

type blockingPaidFallbackOpsStore struct {
	service.PaidFallbackOpsStore
	startEntered chan struct{}
	startRelease chan struct{}

	mu          sync.Mutex
	starts      int
	finishCalls []struct {
		id      string
		outcome string
		status  int
	}
	finishCh chan struct{}
}

func (s *blockingPaidFallbackOpsStore) StartAttempt(_ context.Context, _ service.PaidFallbackAttempt) error {
	s.mu.Lock()
	s.starts++
	s.mu.Unlock()
	if s.startEntered != nil {
		close(s.startEntered)
	}
	if s.startRelease != nil {
		select {
		case <-s.startRelease:
		case <-time.After(5 * time.Second):
			return context.DeadlineExceeded
		}
	}
	return nil
}

func (s *blockingPaidFallbackOpsStore) FinishAttempt(_ context.Context, id, outcome string, status int) error {
	s.mu.Lock()
	s.finishCalls = append(s.finishCalls, struct {
		id      string
		outcome string
		status  int
	}{id: id, outcome: outcome, status: status})
	ch := s.finishCh
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}

type repoPaidFallbackSettingRepo struct {
	service.SettingRepository
	values map[string]string
}

func (r *repoPaidFallbackSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", service.ErrSettingNotFound
}

func (r *repoPaidFallbackSettingRepo) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return map[string]string{}, nil
}

type repoPaidFallbackAccountRepo struct {
	service.AccountRepository
	accounts []*service.Account
}

func (r *repoPaidFallbackAccountRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	for _, a := range r.accounts {
		if a.ID == id {
			cp := *a
			return &cp, nil
		}
	}
	return nil, service.ErrAccountNotFound
}

func (r *repoPaidFallbackAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, groupID int64, platform string) ([]service.Account, error) {
	return r.ListSchedulableByGroupIDAndPlatforms(context.Background(), groupID, []string{platform})
}

func (r *repoPaidFallbackAccountRepo) ListSchedulableByGroupIDAndPlatforms(_ context.Context, groupID int64, platforms []string) ([]service.Account, error) {
	allow := make(map[string]bool, len(platforms))
	for _, p := range platforms {
		allow[p] = true
	}
	var out []service.Account
	for _, a := range r.accounts {
		if !allow[a.Platform] || !a.IsSchedulable() {
			continue
		}
		for _, ag := range a.AccountGroups {
			if ag.GroupID == groupID {
				out = append(out, *a)
				break
			}
		}
	}
	return out, nil
}

func (r *repoPaidFallbackAccountRepo) ListAllWithFilters(_ context.Context, _, _, _, _ string, groupID int64, _ string) ([]service.Account, error) {
	var out []service.Account
	for _, a := range r.accounts {
		for _, ag := range a.AccountGroups {
			if ag.GroupID == groupID {
				out = append(out, *a)
				break
			}
		}
	}
	return out, nil
}

type repoPaidFallbackGroupRepo struct {
	service.GroupRepository
	groups map[int64]*service.Group
}

func (r *repoPaidFallbackGroupRepo) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	if g, ok := r.groups[id]; ok {
		cp := *g
		return &cp, nil
	}
	return nil, service.ErrGroupNotFound
}

type repoPaidFallbackGatewayCache struct {
	service.GatewayCache
}

func (repoPaidFallbackGatewayCache) GetSessionAccountID(context.Context, int64, string) (int64, error) {
	return 0, errors.New("cache miss")
}

func (repoPaidFallbackGatewayCache) SetSessionAccountID(context.Context, int64, string, int64, time.Duration) error {
	return nil
}

func (repoPaidFallbackGatewayCache) RefreshSessionTTL(context.Context, int64, string, time.Duration) error {
	return nil
}

func (repoPaidFallbackGatewayCache) DeleteSessionAccountID(context.Context, int64, string) error {
	return nil
}

func newRepoPaidFallbackForwardFixture(t *testing.T, opsStore *blockingPaidFallbackOpsStore, rt http.RoundTripper) (*service.GatewayService, *service.Group, *service.Account) {
	t.Helper()
	const groupID int64 = 71
	future := time.Now().Add(5 * time.Minute)
	ordinary := &service.Account{
		ID:               1,
		Name:             "claude-ordinary",
		Platform:         service.PlatformAnthropic,
		Type:             service.AccountTypeOAuth,
		Status:           service.StatusActive,
		Schedulable:      true,
		Concurrency:      5,
		Priority:         1,
		RateLimitResetAt: &future,
		AccountGroups:    []service.AccountGroup{{AccountID: 1, GroupID: groupID}},
	}
	reserve := &service.Account{
		ID:            2,
		Name:          "claude-reserve",
		Platform:      service.PlatformAnthropic,
		Type:          service.AccountTypeAPIKey,
		Status:        service.StatusActive,
		Schedulable:   true,
		Concurrency:   5,
		Priority:      50,
		Credentials:   map[string]any{"api_key": "sk-ant-reserve", "base_url": "https://api.anthropic.com"},
		Extra:         map[string]any{service.PaidFallbackExtraKey: true},
		AccountGroups: []service.AccountGroup{{AccountID: 2, GroupID: groupID}},
	}
	group := &service.Group{
		ID:               groupID,
		Name:             "claude-std",
		Platform:         service.PlatformAnthropic,
		Status:           service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard,
		RateMultiplier:   1.0,
	}
	rawPaid, err := json.Marshal(service.PaidFallbackSettings{
		Enabled:  true,
		GroupIDs: []int64{groupID},
	})
	require.NoError(t, err)

	cfg := &config.Config{}
	settingSvc := service.NewSettingService(&repoPaidFallbackSettingRepo{
		values: map[string]string{
			"paid_fallback_settings": string(rawPaid),
		},
	}, cfg)
	settingSvc.SetPaidFallbackOpsStore(opsStore)

	upstream := &realDoUpstreamAdapter{
		client:       &http.Client{Transport: rt},
		drainTimeout: 5 * time.Second,
	}
	svc := service.NewGatewayService(
		&repoPaidFallbackAccountRepo{accounts: []*service.Account{ordinary, reserve}},
		&repoPaidFallbackGroupRepo{groups: map[int64]*service.Group{groupID: group}},
		nil, nil, nil, nil, nil,
		repoPaidFallbackGatewayCache{},
		cfg,
		nil, nil, nil,
		&service.RateLimitService{},
		nil, nil,
		upstream,
		nil, nil, nil, nil, nil,
		settingSvc,
		nil, nil, nil, nil, nil, nil,
	)
	return svc, group, reserve
}

func TestDoUpstreamRequest_PaidFallbackStartAttemptDisconnectAbortsSendAsNotSent(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var rtCalls atomic.Int32
	opsStore := &blockingPaidFallbackOpsStore{
		startEntered: make(chan struct{}),
		startRelease: make(chan struct{}),
		finishCh:     make(chan struct{}, 2),
	}
	rt := nonStreamDisconnectRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		rtCalls.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"msg_pf","type":"message","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}`)),
		}, nil
	})
	svc, group, _ := newRepoPaidFallbackForwardFixture(t, opsStore, rt)

	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()
	baseCtx := service.WithPaidFallbackClaudeEligible(service.WithPaidFallbackAPIKey(context.WithValue(clientCtx, ctxkey.Group, group), 901))
	drainCtx, drain := service.WithNonStreamDisconnectDrain(baseCtx, 5*time.Second)
	defer drain.Stop()

	gid := group.ID
	sel, err := svc.SelectAccountWithLoadAwareness(drainCtx, &gid, "sess-pf-disconnect", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, sel.Account.ID)

	forwardCtx := service.WithPaidFallbackPublicModel(service.ContextWithSelectionProfitGate(drainCtx, sel), "claude-sonnet-4-5")
	body := []byte(`{"model":"claude-sonnet-4-5","stream":false,"max_tokens":128,"messages":[{"role":"user","content":"hi"}]}`)
	parsed, err := service.ParseGatewayRequest(service.NewRequestBodyRef(body), service.PlatformAnthropic)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(forwardCtx)

	done := make(chan error, 1)
	go func() {
		_, fwdErr := svc.Forward(forwardCtx, c, sel.Account, parsed)
		done <- fwdErr
	}()

	// Wait until StartAttempt audit persistence is actively blocking, then disconnect the client.
	select {
	case <-opsStore.startEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for paid fallback StartAttempt")
	}
	cancelClient()
	close(opsStore.startRelease)

	select {
	case fwdErr := <-done:
		require.Error(t, fwdErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Forward to abort after disconnect during StartAttempt")
	}

	require.Equal(t, int32(0), rtCalls.Load(), "RoundTripper must never be invoked when client disconnects during paid-fallback audit write")
	opsStore.mu.Lock()
	defer opsStore.mu.Unlock()
	require.Equal(t, 1, opsStore.starts)
	require.Len(t, opsStore.finishCalls, 1)
	require.Equal(t, "not_sent", opsStore.finishCalls[0].outcome, "aborted pre-send attempt must finalize as not_sent")
	require.Equal(t, 0, opsStore.finishCalls[0].status)
}

func TestDoUpstreamRequest_PaidFallbackInFlightDisconnectStillDrainsUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var rtCalls atomic.Int32
	rtEntered := make(chan struct{})
	rtRelease := make(chan struct{})
	opsStore := &blockingPaidFallbackOpsStore{
		finishCh: make(chan struct{}, 2),
	}
	rt := nonStreamDisconnectRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		rtCalls.Add(1)
		close(rtEntered)
		select {
		case <-rtRelease:
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}, "request-id": []string{"req-pf-ok"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"msg_pf_ok","type":"message","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":64,"output_tokens":18}}`)),
			}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(5 * time.Second):
			return nil, context.DeadlineExceeded
		}
	})
	svc, group, _ := newRepoPaidFallbackForwardFixture(t, opsStore, rt)

	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()
	baseCtx := service.WithPaidFallbackClaudeEligible(service.WithPaidFallbackAPIKey(context.WithValue(clientCtx, ctxkey.Group, group), 902))
	drainCtx, drain := service.WithNonStreamDisconnectDrain(baseCtx, 5*time.Second)
	defer drain.Stop()

	gid := group.ID
	sel, err := svc.SelectAccountWithLoadAwareness(drainCtx, &gid, "sess-pf-inflight", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, sel.Account.ID)

	forwardCtx := service.WithPaidFallbackPublicModel(service.ContextWithSelectionProfitGate(drainCtx, sel), "claude-sonnet-4-5")
	body := []byte(`{"model":"claude-sonnet-4-5","stream":false,"max_tokens":128,"messages":[{"role":"user","content":"hi"}]}`)
	parsed, err := service.ParseGatewayRequest(service.NewRequestBodyRef(body), service.PlatformAnthropic)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(forwardCtx)

	type out struct {
		res *service.ForwardResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, fwdErr := svc.Forward(forwardCtx, c, sel.Account, parsed)
		done <- out{res: res, err: fwdErr}
	}()

	select {
	case <-rtEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RoundTripper")
	}
	// Disconnect AFTER upstream send is already in flight: must keep draining and capture usage.
	cancelClient()
	close(rtRelease)

	select {
	case got := <-done:
		require.NoError(t, got.err)
		require.NotNil(t, got.res)
		require.Equal(t, 64, got.res.Usage.InputTokens)
		require.Equal(t, 18, got.res.Usage.OutputTokens)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight paid fallback drain")
	}
	require.Equal(t, int32(1), rtCalls.Load())
	select {
	case <-opsStore.finishCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for paid fallback FinishAttempt")
	}
	opsStore.mu.Lock()
	defer opsStore.mu.Unlock()
	require.Len(t, opsStore.finishCalls, 1)
	require.Equal(t, "http_headers", opsStore.finishCalls[0].outcome)
	require.Equal(t, http.StatusOK, opsStore.finishCalls[0].status)
}

func TestDoUpstreamRequest_NonPaidAccountBlocksSendWhenCancelledAfterServiceDetach(t *testing.T) {
	gin.SetMode(gin.TestMode)

	origBegin := beginPaidFallbackHTTPAttempt
	var beginCalls atomic.Int32
	beginPaidFallbackHTTPAttempt = func(ctx context.Context, accountID int64) (func(int, error), error) {
		beginCalls.Add(1)
		return origBegin(ctx, accountID)
	}
	t.Cleanup(func() { beginPaidFallbackHTTPAttempt = origBegin })

	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()
	drainCtx, drain := service.WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
	defer drain.Stop()

	var rtCalls atomic.Int32
	rt := nonStreamDisconnectRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		rtCalls.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"msg_ok","type":"message","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}`)),
		}, nil
	})
	var hookRan atomic.Bool
	upstream := &realDoUpstreamAdapter{
		client:       &http.Client{Transport: rt},
		drainTimeout: 5 * time.Second,
		// Cancel AFTER service.Forward has already passed service-layer checks and built
		// the detached non-stream request, right before entering repository.doUpstreamRequest.
		onBeforeDo: func(_ *http.Request) {
			hookRan.Store(true)
			cancelClient()
		},
	}

	cfg := &config.Config{}
	settingSvc := service.NewSettingService(&repoPaidFallbackSettingRepo{values: map[string]string{}}, cfg)
	svc := service.NewGatewayService(
		nil, nil, nil, nil, nil, nil, nil,
		repoPaidFallbackGatewayCache{},
		cfg,
		nil, nil, nil,
		&service.RateLimitService{},
		nil, nil,
		upstream,
		nil, nil, nil, nil, nil,
		settingSvc,
		nil, nil, nil, nil, nil, nil,
	)

	acc := &service.Account{
		ID:          501,
		Name:        "claude-ordinary-apikey",
		Platform:    service.PlatformAnthropic,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Credentials: map[string]any{"api_key": "sk-ant-normal", "base_url": "https://api.anthropic.com"},
	}
	body := []byte(`{"model":"claude-sonnet-4-5","stream":false,"max_tokens":128,"messages":[{"role":"user","content":"hi"}]}`)
	parsed, err := service.ParseGatewayRequest(service.NewRequestBodyRef(body), service.PlatformAnthropic)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(drainCtx)

	res, err := svc.Forward(drainCtx, c, acc, parsed)
	require.Error(t, err)
	require.Nil(t, res)
	require.True(t, hookRan.Load(), "request must reach repository.doUpstreamRequest after service detach")
	require.Equal(t, int32(0), beginCalls.Load(), "repository first pre-send guard must abort before calling beginPaidFallbackHTTPAttempt")
	require.Equal(t, int32(0), rtCalls.Load(), "repository pre-send guard must block RoundTripper on non-paid account")
}

func TestDoUpstreamRequest_PaidFallbackFinalGuardAbortsAsNotSentAfterAdmissionSucceeds(t *testing.T) {
	gin.SetMode(gin.TestMode)

	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()

	var rtCalls atomic.Int32
	opsStore := &blockingPaidFallbackOpsStore{
		finishCh: make(chan struct{}, 2),
	}
	rt := nonStreamDisconnectRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		rtCalls.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"msg_pf_late","type":"message","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}`)),
		}, nil
	})
	svc, group, _ := newRepoPaidFallbackForwardFixture(t, opsStore, rt)

	// Wrap beginPaidFallbackHTTPAttempt so service-layer admission completes successfully
	// and returns a real finisher, then cancel the client strictly BEFORE repository's
	// post-admission guard executes. Removing http_upstream.go's final guard or the
	// ErrPaidFallbackAbortedBeforeSend finisher branch must fail this test.
	origBegin := beginPaidFallbackHTTPAttempt
	var admissionSucceeded atomic.Bool
	beginPaidFallbackHTTPAttempt = func(ctx context.Context, accountID int64) (func(int, error), error) {
		finish, err := origBegin(ctx, accountID)
		if err == nil {
			admissionSucceeded.Store(true)
			cancelClient()
		}
		return finish, err
	}
	t.Cleanup(func() { beginPaidFallbackHTTPAttempt = origBegin })

	baseCtx := service.WithPaidFallbackClaudeEligible(service.WithPaidFallbackAPIKey(context.WithValue(clientCtx, ctxkey.Group, group), 903))
	drainCtx, drain := service.WithNonStreamDisconnectDrain(baseCtx, 5*time.Second)
	defer drain.Stop()

	gid := group.ID
	sel, err := svc.SelectAccountWithLoadAwareness(drainCtx, &gid, "sess-pf-final-guard", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, sel.Account.ID)

	forwardCtx := service.WithPaidFallbackPublicModel(service.ContextWithSelectionProfitGate(drainCtx, sel), "claude-sonnet-4-5")
	body := []byte(`{"model":"claude-sonnet-4-5","stream":false,"max_tokens":128,"messages":[{"role":"user","content":"hi"}]}`)
	parsed, err := service.ParseGatewayRequest(service.NewRequestBodyRef(body), service.PlatformAnthropic)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(forwardCtx)

	res, err := svc.Forward(forwardCtx, c, sel.Account, parsed)
	require.Error(t, err)
	require.Nil(t, res)
	require.True(t, admissionSucceeded.Load(), "service-layer BeginPaidFallbackHTTPAttempt must succeed before post-admission cancellation")
	require.Equal(t, int32(0), rtCalls.Load(), "repository post-admission final guard must block RoundTripper")

	opsStore.mu.Lock()
	defer opsStore.mu.Unlock()
	require.Equal(t, 1, opsStore.starts)
	require.Len(t, opsStore.finishCalls, 1, "aborted attempt must finalize exactly once")
	require.Equal(t, "not_sent", opsStore.finishCalls[0].outcome, "repository post-admission abort must finalize as not_sent via ErrPaidFallbackAbortedBeforeSend")
	require.Equal(t, 0, opsStore.finishCalls[0].status)
}
