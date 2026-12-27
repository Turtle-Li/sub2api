package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

const capacityTestBody = `{"error":{"code":503,"status":"UNAVAILABLE","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","metadata":{"model":"test-retry-capacity"},"reason":"MODEL_CAPACITY_EXHAUSTED"}]}}`

type capacityTestUpstream struct {
	HTTPUpstream
	attempts []time.Time
}

func (u *capacityTestUpstream) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.attempts = append(u.attempts, time.Now())
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(capacityTestBody))}, nil
}

func TestAntigravityCapacityJitterAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		defer func() {
			modelCapacityExhaustedMu.Lock()
			delete(modelCapacityExhaustedUntil, "test-retry-capacity")
			modelCapacityExhaustedMu.Unlock()
		}()
		upstream := &capacityTestUpstream{}
		svc := &AntigravityGatewayService{}
		retry := func(ctx context.Context) {
			t.Helper()
			p := antigravityRetryLoopParams{
				ctx: ctx, account: &Account{ID: 3, Type: AccountTypeOAuth, Platform: PlatformAntigravity},
				action: "generateContent", accessToken: "test", body: []byte("{}"), httpUpstream: upstream,
			}
			resp := &http.Response{StatusCode: http.StatusServiceUnavailable}
			result := svc.handleSmartRetry(p, resp, []byte(capacityTestBody), "https://ag.test", 0, nil)
			require.Nil(t, result.switchError)
			require.NoError(t, result.err)
			require.Equal(t, http.StatusServiceUnavailable, result.resp.StatusCode)
			defer func() { _ = result.resp.Body.Close() }()
			body, err := io.ReadAll(result.resp.Body)
			require.NoError(t, err)
			require.Equal(t, capacityTestBody, string(body))
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		retry(ctx)
		require.Empty(t, upstream.attempts)
		require.Equal(t, start, time.Now())
		retry(context.Background())
		require.Len(t, upstream.attempts, 3)
		for i, at := range upstream.attempts {
			base := time.Second << i
			require.GreaterOrEqual(t, at.Sub(start), base*3/4)
			require.LessOrEqual(t, at.Sub(start), base*5/4)
			start = at
		}
		retry(context.Background())
		require.Equal(t, start, time.Now())
		require.Len(t, upstream.attempts, 3)
		require.Equal(t, 750*time.Millisecond, antigravityCapacityDelay(1, 0))
		require.Equal(t, 2*time.Second, antigravityCapacityDelay(2, 0.5))
		require.Equal(t, 5*time.Second, antigravityCapacityDelay(3, 1))
	})
}
