package handler

import (
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSameAccountRetryOAuth429SafetyCeiling(t *testing.T) {
	e := &service.UpstreamFailoverError{StatusCode: http.StatusTooManyRequests, RetryableOnSameAccount: true, SameAccountRetryDeadline: time.Now().Add(time.Hour)}
	require.True(t, sameAccountRetryDeadlineBound(e))
	require.True(t, sameAccountRetryAllowed(e, openAIOAuth429MaxSameAccountAttempts-2, 0))
	require.False(t, sameAccountRetryAllowed(e, openAIOAuth429MaxSameAccountAttempts-1, 10))
	require.False(t, wsSameAccountRetryAllowed(&service.Account{}, e, openAIOAuth429MaxSameAccountAttempts-1))
	e.SameAccountRetryDeadline = time.Now().Add(100 * time.Millisecond)
	require.LessOrEqual(t, sameAccountRetryDelayFor(e, 1), 100*time.Millisecond)
	e.SameAccountRetryDeadline = time.Now().Add(-time.Second)
	require.False(t, sameAccountRetryAllowed(e, 0, 3))
}
