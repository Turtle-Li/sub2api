package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDispatchAuth(t *testing.T) {
	const secret = "unit-test-dispatch-secret"
	const path = "/api/v1/admin/dispatch/plan"
	const body = `{"proposal_id":"unit"}`
	const nonce = "0123456789abcdef"
	t.Setenv("DISPATCH_HMAC_SECRET", secret)
	router := gin.New()
	router.POST(path, DispatchAuth(service.NewWorkerDispatchRuntime(nil, nil)), func(c *gin.Context) {
		raw, e := io.ReadAll(c.Request.Body)
		require.NoError(t, e)
		require.Equal(t, body, string(raw))
		c.Status(204)
	})
	request := func(full bool, seconds int64, query string, want int, reason string) {
		policy := adminaccess.Policy{FullAccess: full, GlobalPermissions: []string{"dispatch.plan"}}
		require.Equal(t, !full, adminaccess.RouteAllowed(policy, "POST", path))
		r := httptest.NewRequestWithContext(adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: policy}), "POST", path+query, strings.NewReader(body))
		sig := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(sig, "POST\n%s?x=a%%20b\n%d\n%s\n%x", path, seconds, nonce, sha256.Sum256([]byte(body)))
		r.Header.Set("X-Dispatch-Timestamp", fmt.Sprint(seconds))
		r.Header.Set("X-Dispatch-Nonce", nonce)
		r.Header.Set("X-Dispatch-Signature", fmt.Sprintf("%x", sig.Sum(nil)))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), reason)
	}
	now := time.Now().Unix()
	request(true, now, "?x=a%20b", 403, "DISPATCH_FULL_ACCESS_FORBIDDEN")
	request(false, now-61, "?x=a%20b", 401, "DISPATCH_SIGNATURE_EXPIRED")
	request(false, now, "?x=a+b", 401, "DISPATCH_SIGNATURE_INVALID")
	request(false, now, "?x=a%20b", 204, "")
	request(false, now, "?x=a%20b", 401, "DISPATCH_NONCE_REPLAY")
}

func TestDispatchPublicationReadRequiresSignedScopedKey(t *testing.T) {
	const route = "/api/v1/admin/dispatch/publications/:idempotency_key"
	const target = "/api/v1/admin/dispatch/publications/apply_example"
	const secret = "unit-read-secret"
	t.Setenv("DISPATCH_HMAC_SECRET", secret)
	router := gin.New()
	router.GET(route, func(c *gin.Context) { c.Set("auth_method", "jwt") }, DispatchAuth(service.NewWorkerDispatchRuntime(nil, nil)), func(c *gin.Context) { c.Status(204) })
	for _, tc := range []struct {
		permission string
		signed     bool
		status     int
	}{{"", false, 403}, {"dispatch.plan", true, 403}, {"dispatch.catalog.read", false, 401}, {"dispatch.catalog.read", true, 204}, {"dispatch:read", true, 204}} {
		ctx := t.Context()
		if tc.permission != "" {
			ctx = adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{tc.permission}}})
		}
		req := httptest.NewRequestWithContext(ctx, "GET", target, nil)
		if tc.signed {
			ts := time.Now().Unix()
			nonce := "unique_publication_" + strings.NewReplacer(".", "_", ":", "_").Replace(tc.permission)
			mac := hmac.New(sha256.New, []byte(secret))
			_, _ = fmt.Fprintf(mac, "GET\n%s\n%d\n%s\n%x", target, ts, nonce, sha256.Sum256(nil))
			req.Header.Set("X-Dispatch-Nonce", nonce)
			req.Header.Set("X-Dispatch-Timestamp", fmt.Sprint(ts))
			req.Header.Set("X-Dispatch-Signature", fmt.Sprintf("%x", mac.Sum(nil)))
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, w.Body.String())
	}
}
