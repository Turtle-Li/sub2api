package service

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAIOAuth429ProbeJitterAndDeadline(t *testing.T) {
	d := time.Now().Add(time.Minute)
	base := openAIOAuth429SameAccountRetryDelay(http.Header{"Retry-After": {"2"}}, d)
	require.Equal(t, 2*time.Second, base)
	seen := map[time.Duration]bool{}
	for range 64 {
		delay := OpenAIOAuth429ProbeDelay(base, d)
		require.GreaterOrEqual(t, delay, 1600*time.Millisecond)
		require.LessOrEqual(t, delay, 2400*time.Millisecond)
		seen[delay] = true
		require.LessOrEqual(t, OpenAIOAuth429ProbeDelay(time.Hour, d), openAIOAuth429MaxRetryDelay)
	}
	require.Greater(t, len(seen), 1)
	require.LessOrEqual(t, OpenAIOAuth429ProbeDelay(base, time.Now().Add(time.Millisecond)), time.Millisecond)
	require.Zero(t, OpenAIOAuth429ProbeDelay(base, time.Now().Add(-time.Second)))
}

func TestOpenAIOAuth429ProbeGateIsAccountScoped(t *testing.T) {
	s := &OpenAIGatewayService{}
	a := &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 32 {
		wg.Go(func() {
			if s.shouldRetryOpenAIOAuth429OnSameAccount(a, http.StatusTooManyRequests, false) {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), accepted.Load())
	require.True(t, s.ShouldRetryOpenAIOAuth429(a, nil, nil), "probe contention cannot persist a quota block")
	require.True(t, s.shouldRetryOpenAIOAuth429OnSameAccount(&Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, http.StatusTooManyRequests, false))
	d := s.openAIOAuth429RetryDeadline(a)
	require.Eventually(t, func() bool { return s.shouldRetryOpenAIOAuth429OnSameAccount(a, http.StatusTooManyRequests, false) }, time.Second, 10*time.Millisecond)
	require.Equal(t, d, s.openAIOAuth429RetryDeadline(a))
}
