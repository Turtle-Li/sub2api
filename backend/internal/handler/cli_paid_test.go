package handler

import (
	"context"
	"encoding/json"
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

type cliReconcileStore struct {
	cliReceiptFault
	status            string
	review            bool
	readErr, writeErr error
	reads, writes     int
	lostRace          bool
}

func (s *cliReconcileStore) CLIResourceStatus(_ context.Context, k service.CLIPaidKey, resource string) (string, bool, error) {
	s.reads++
	if resource != s.last.Resource || k.RequestHash != s.last.RequestHash {
		return "", false, errors.New("unbound resource")
	}
	return s.status, s.review, s.readErr
}

func (s *cliReconcileStore) ReconcileCLI(ctx context.Context, k service.CLIPaidKey, r service.CLIPaidReceipt) (bool, error) {
	s.writes++
	if s.last.State != "pending_reconcile" || s.lostRace || s.writeErr != nil {
		return false, s.writeErr
	}
	return true, s.FinishCLI(ctx, k, r)
}

func TestCLIPaidPendingReconcile(t *testing.T) {
	for _, tc := range []struct {
		name, operation, status                 string
		review, readError, writeError, lostRace bool
		wantWrites, wantCode                    int
	}{
		{name: "image admitted", operation: "image:create", status: "queued", wantWrites: 1, wantCode: 200},
		{name: "video completed", operation: "video:create", status: "completed", wantWrites: 1, wantCode: 200},
		{name: "failed job is still a known resource", operation: "video:create", status: "failed", wantWrites: 1, wantCode: 200},
		{name: "uncertain", operation: "video:create", status: "uncertain", wantCode: 409},
		{name: "billing review", operation: "video:create", status: "completed", review: true, wantCode: 409},
		{name: "unknown state", operation: "image:create", status: "new_state", wantCode: 409},
		{name: "read error", operation: "image:create", status: "running", readError: true, wantCode: 409},
		{name: "write error", operation: "image:create", status: "running", writeError: true, wantWrites: 1, wantCode: 409},
		{name: "lost CAS", operation: "image:create", status: "running", lostRace: true, wantWrites: 1, wantCode: 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &cliReconcileStore{status: tc.status, review: tc.review, lostRace: tc.lostRace}
			if tc.readError {
				s.readErr = errors.New("offline")
			}
			if tc.writeError {
				s.writeErr = errors.New("lost ACK")
			}
			key := service.CLIPaidKey{UserID: 42, GrantID: "grant", Operation: tc.operation, KeyHash: "key", RequestHash: "hash"}
			r := gin.New()
			dispatches := 0
			r.POST("/job", func(c *gin.Context) { runClaimedCLI(c, s, key, "job-1") }, CLIDispatch(func(c *gin.Context) {
				dispatches++
				c.JSON(503, gin.H{"message": "lost response"})
			}))
			call := func() *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest("POST", "/job", nil))
				return w
			}
			require.Equal(t, 409, call().Code)
			require.Zero(t, s.reads)
			w := call()
			require.Equal(t, tc.wantCode, w.Code)
			require.Equal(t, tc.wantWrites, s.writes)
			if tc.wantCode == 200 {
				require.Equal(t, "completed", s.last.State)
				require.Equal(t, "true", w.Header().Get("X-Idempotency-Replayed"))
				var body map[string]any
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				require.Equal(t, key.OperationID(), body["operation_id"])
				require.Equal(t, "poll_resource", body["retry_policy"])
				if tc.operation == "video:create" {
					require.IsType(t, map[string]any{}, body["data"])
					body = body["data"].(map[string]any)
				}
				require.Equal(t, "job-1", body["id"])
				require.Equal(t, tc.status, body["status"])
				require.JSONEq(t, w.Body.String(), call().Body.String())
			} else {
				require.Equal(t, "pending_reconcile", s.last.State)
				require.Empty(t, w.Header().Get("X-Idempotency-Replayed"))
				require.Contains(t, w.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
				require.Contains(t, w.Body.String(), "poll_only")
			}
			require.Equal(t, 1, s.reads)
			require.Equal(t, 1, dispatches)
		})
	}
}

func TestCLIPaidSkipsUnboundReconciliation(t *testing.T) {
	for _, tc := range []struct {
		name, state, resource, hash, code string
		noReader                          bool
	}{
		{"no reader", "pending_reconcile", "job-1", "hash", "IDEMPOTENCY_IN_PROGRESS", true},
		{"no resource", "pending_reconcile", "", "hash", "IDEMPOTENCY_IN_PROGRESS", false},
		{"owned by original dispatch", "in_progress", "job-1", "hash", "IDEMPOTENCY_IN_PROGRESS", false},
		{"different request", "pending_reconcile", "job-1", "other", "IDEMPOTENCY_CONFLICT", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &cliReconcileStore{status: "completed"}
			s.calls = 1
			s.last = service.CLIPaidReceipt{State: tc.state, Resource: tc.resource, RequestHash: tc.hash}
			var store service.CLIPaidStore = s
			if tc.noReader {
				store = &s.cliReceiptFault
			}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/job", nil)
			runClaimedCLI(c, store, service.CLIPaidKey{Operation: "video:create", RequestHash: "hash"}, "job-1")
			require.True(t, c.IsAborted())
			require.Equal(t, 409, w.Code)
			require.Contains(t, w.Body.String(), tc.code)
			require.Zero(t, s.reads)
			require.Zero(t, s.writes)
		})
	}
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
