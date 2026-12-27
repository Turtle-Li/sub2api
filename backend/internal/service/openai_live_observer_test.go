package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type liveObserverPollStore struct {
	*liveTestStore
	polls chan time.Time
}

func (s *liveObserverPollStore) GetLiveController(ctx context.Context, hash string) (string, error) {
	select {
	case s.polls <- time.Now():
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return s.liveTestStore.GetLiveController(ctx, hash)
}

func TestOpenAILiveObserverShutdownAndPollBackoff(t *testing.T) {
	store := &liveObserverPollStore{liveTestStore: &liveTestStore{}, polls: make(chan time.Time, 8)}
	upstream := newLiveTestFrameConn()
	cache := &liveTestConcurrencyCache{}
	usage := &liveTestUsageRepo{}
	cipher := newLiveAttestationCipher(&config.Config{JWT: config.JWTConfig{Secret: "observer-test-secret"}})
	attestation, err := cipher.Encrypt(`{"v":1,"s":0,"t":"v1.sideband"}`)
	require.NoError(t, err)
	record := &LiveCallRecord{CallID: "observer-test", CallHash: "observer-hash", AccountID: 5, APIKeyID: 6, UserID: 7,
		LeaseID: "lease-test", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), Controller: LiveControllerPending, AttestationCiphertext: attestation}
	require.NoError(t, store.SaveLiveCall(t.Context(), record, time.Hour))
	svc := &OpenAIGatewayService{cache: store, usageLogRepo: usage, concurrencyService: NewConcurrencyService(cache),
		accountRepo:               &liveTestAccountRepo{account: &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "test-token", "chatgpt_account_id": "test-account"}}},
		openaiWSPassthroughDialer: &liveTestDialer{conn: upstream}, liveAttestationCipher: cipher}
	request, cancelRequest := context.WithCancel(t.Context())
	require.True(t, svc.startLiveObserver(request, record))
	cancelRequest() // The creating HTTP handler finished normally.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = svc.StopLiveObservers(ctx)
	})
	first := wave1Receive(t, store.polls, 3*time.Second)
	second := wave1Receive(t, store.polls, 3*time.Second)
	third := wave1Receive(t, store.polls, 3*time.Second)
	require.GreaterOrEqual(t, second.Sub(first), 450*time.Millisecond)
	require.GreaterOrEqual(t, third.Sub(second), 950*time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, svc.StopLiveObservers(ctx))
	require.NoError(t, svc.StopLiveObservers(ctx))
	require.False(t, svc.startLiveObserver(t.Context(), record))
	select {
	case <-upstream.closed:
	default:
		t.Fatal("reader outlived shutdown")
	}
	require.Equal(t, 1, cache.releases)
	require.Len(t, usage.logs, 1)
	require.True(t, store.record.Settled)
}

type liveObserverClaimFailure struct {
	*liveTestStore
	started chan struct{}
}

func (s *liveObserverClaimFailure) ClaimLiveController(ctx context.Context, hash, controller, owner string) (bool, error) {
	_, err := s.liveTestStore.ClaimLiveController(ctx, hash, controller, owner)
	close(s.started)
	return false, errors.Join(err, errors.New("lost claim reply"))
}

func TestOpenAILiveObserverShutdownInterruptsExpiryFallback(t *testing.T) {
	record := &LiveCallRecord{CallHash: "lost-claim", Controller: LiveControllerPending, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	store := &liveObserverClaimFailure{liveTestStore: &liveTestStore{}, started: make(chan struct{})}
	require.NoError(t, store.SaveLiveCall(t.Context(), record, time.Hour))
	s := &OpenAIGatewayService{cache: store}
	shutdown := make(chan struct{})
	require.True(t, s.startLiveObserver(WithLiveShutdownSignal(t.Context(), shutdown), record))
	wave1Receive(t, store.started, time.Second)
	close(shutdown)
	wave1Receive(t, s.liveObservers().done, time.Second)
	require.NoError(t, s.StopLiveObservers(t.Context()))
	require.Equal(t, LiveControllerClosed, store.record.Controller)
	require.True(t, store.record.Settled)
}

func TestOpenAILiveObserverConcurrentStopAndAdmission(t *testing.T) {
	s := &OpenAIGatewayService{}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() { s.startLiveObserver(ctx, &LiveCallRecord{}) })
		wg.Go(func() {
			if err := s.StopLiveObservers(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	require.False(t, s.startLiveObserver(ctx, &LiveCallRecord{}))
}
