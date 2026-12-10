package handler

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type cliPaidTestAuth struct{}

func (cliPaidTestAuth) Authenticate(context.Context, string) (*service.CLIPrincipal, error) {
	return &service.CLIPrincipal{User: &service.User{ID: 42}, Grant: &service.CLIOAuthGrant{ID: "g", Resource: service.CLIResource}}, nil
}

type cliReceiptFault struct {
	service.CLIPaidStore
	calls      int
	failFinish bool
	last       service.CLIPaidReceipt
}

func (s *cliReceiptFault) ClaimCLI(_ context.Context, k service.CLIPaidKey, _ string) (service.CLIPaidReceipt, bool, error) {
	s.calls++
	if s.calls == 1 {
		s.last = service.CLIPaidReceipt{State: "in_progress", RequestHash: k.RequestHash}
		return s.last, true, nil
	}
	return s.last, false, nil
}
func (s *cliReceiptFault) FinishCLI(_ context.Context, k service.CLIPaidKey, r service.CLIPaidReceipt) error {
	if s.failFinish {
		return errors.New("lost DB connection")
	}
	r.RequestHash = k.RequestHash
	s.last = r
	return nil
}

func TestCLIPaidInputAndDryRunGuard(t *testing.T) {
	s := &cliReceiptFault{}
	r := gin.New()
	var dispatch int
	r.POST("/job", middleware.CLIOAuthAuth(cliPaidTestAuth{}), CLIPaidGate(s, "image:create", false), CLIDispatch(func(c *gin.Context) { dispatch++ }))
	for _, tt := range []struct {
		q, key, reason string
		code           int
	}{{"", "", "IDEMPOTENCY_KEY_REQUIRED", 400}, {"", "bad key x", "IDEMPOTENCY_KEY_REQUIRED", 400}, {"", "short", "IDEMPOTENCY_KEY_REQUIRED", 400}, {"", strings.Repeat("x", 129), "IDEMPOTENCY_KEY_REQUIRED", 400}, {"?dry_run=0", "key12345", "INVALID_QUERY", 400}, {"?dry_run=true&dry_run=false", "key12345", "INVALID_QUERY", 400}, {"?dry_run=true", "", "CLI_QUOTE_UNAVAILABLE", 503}} {
		q := httptest.NewRequest("POST", "/job"+tt.q, strings.NewReader(`{}`))
		q.Header.Set("Authorization", "Bearer s2cli_at_ok")
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("Idempotency-Key", tt.key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		require.Equal(t, tt.code, w.Code)
		require.Contains(t, w.Body.String(), tt.reason)
	}
	require.Zero(t, dispatch)
	require.Zero(t, s.calls)
}

func TestCLIPaidReceiptFinalization(t *testing.T) {
	for _, fail := range []bool{true, false} {
		s := &cliReceiptFault{failFinish: fail}
		r := gin.New()
		dispatch := 0
		r.POST("/job", middleware.CLIOAuthAuth(cliPaidTestAuth{}), CLIPaidGate(s, "image:create", false), func(c *gin.Context) {
			if !fail {
				middleware.AbortWithError(c, 402, "INSUFFICIENT_BALANCE", "pre-admission failure")
			}
		}, CLIDispatch(func(c *gin.Context) { dispatch++; c.JSON(201, gin.H{"id": "b1", "status": "queued"}) }))
		call := func() *httptest.ResponseRecorder {
			q := httptest.NewRequest("POST", "/job", strings.NewReader(`{}`))
			q.Header.Set("Authorization", "Bearer s2cli_at_ok")
			q.Header.Set("Content-Type", "application/json")
			q.Header.Set("Idempotency-Key", "fixture-key")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, q)
			return w
		}
		first := call()
		second := call()
		if fail {
			require.Equal(t, 503, first.Code)
			require.Contains(t, first.Body.String(), "CLI_IDEMPOTENCY_UNAVAILABLE")
			require.Contains(t, first.Body.String(), "b1")
			require.Equal(t, 409, second.Code)
			require.Equal(t, 1, dispatch)
		} else {
			require.Equal(t, 402, first.Code)
			require.Equal(t, "failed", s.last.State)
			require.JSONEq(t, first.Body.String(), second.Body.String())
			require.Equal(t, "true", second.Header().Get("X-Idempotency-Replayed"))
			require.Zero(t, dispatch)
		}
	}
}
