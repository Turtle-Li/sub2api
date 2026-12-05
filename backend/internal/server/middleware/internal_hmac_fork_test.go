package middleware

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	internalFixtureTime = "1800000000"
	internalFixtureKey  = "0123456789abcdef0123456789abcdef"
	internalFixtureURI  = "/internal/v1/auth/introspect?next=https%3A%2F%2Fexample.invalid&text=../a//b"
	internalFixtureBody = `{"token":"fixture"}`
	// Cross-implementation vector of the literal canonical string below.
	internalFixtureSig = "v1=7b42d4d3256597b57e26cd8f18dde136157248b7c77c24a73687b46ca8748939"
)

type internalCredentialsFunc func() (map[string]config.InternalServiceCredential, error)

func (f internalCredentialsFunc) ReadInternalCredentials() (map[string]config.InternalServiceCredential, error) {
	return f()
}

type internalNonceFunc func(context.Context, string, string, time.Duration) (bool, error)

func (f internalNonceFunc) Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error) {
	return f(ctx, service, nonce, ttl)
}

func signedInternalFixture() *http.Request {
	req := httptest.NewRequest(http.MethodPost, internalFixtureURI, strings.NewReader(internalFixtureBody))
	req.RemoteAddr = "10.4.5.6:12345"
	req.Header.Set("X-Sub2-Service", "sub2-ext")
	req.Header.Set("X-Sub2-Timestamp", internalFixtureTime)
	req.Header.Set("X-Sub2-Nonce", "nonce_1234567890")
	req.Header.Set("X-Sub2-On-Behalf-Of", "actor-7")
	req.Header.Set("X-Sub2-Signature", internalFixtureSig)
	return req
}

func TestInternalHMACGoldenCanonicalRequest(t *testing.T) {
	req := signedInternalFixture()
	headers, ok := readInternalAuthHeaders(req.Header)
	require.True(t, ok)
	require.Equal(t, "POST\n"+internalFixtureURI+"\n1800000000\nnonce_1234567890\nsub2-ext\nactor-7\n"+
		"3b56c198921384f1926d2e285a582c660ac792b9289552fba715aa5af8c84e4f",
		canonicalInternalRequest(req.Method, req.RequestURI, headers, []byte(internalFixtureBody)))
}

func TestInternalHMACAuthPipeline(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mutate      func(*http.Request)
		secret      string
		previous    string
		scope       string
		disabled    bool
		credErr     error
		nonceErr    error
		replay      bool
		noStore     bool
		status      int
		code        string
		credentials int
		claims      int
	}{
		{name: "golden, untouched query bytes", status: 200, credentials: 1, claims: 1},
		{name: "previous key + wildcard", secret: strings.Repeat("n", 32), previous: internalFixtureKey, scope: "*", status: 200, credentials: 1, claims: 1},
		{name: "forwarded IP not trusted", mutate: func(r *http.Request) { r.RemoteAddr = "203.0.113.1:10"; r.Header.Set("X-Forwarded-For", "10.0.0.2") }, status: 403, code: "INTERNAL_IP_FORBIDDEN"},
		{name: "duplicate signature", mutate: func(r *http.Request) { r.Header.Add("X-Sub2-Signature", internalFixtureSig) }, status: 401, code: "INTERNAL_AUTH_FAILED"},
		{name: "duplicate optional header", mutate: func(r *http.Request) { r.Header.Add("X-Sub2-On-Behalf-Of", "actor-8") }, status: 401, code: "INTERNAL_AUTH_FAILED"},
		{name: "timestamp must be decimal seconds", mutate: func(r *http.Request) { r.Header.Set("X-Sub2-Timestamp", "+800000000") }, status: 401, code: "INTERNAL_AUTH_FAILED"},
		{name: "unknown service rejected", mutate: func(r *http.Request) { r.Header.Set("X-Sub2-Service", "other-svc") }, status: 401, code: "INTERNAL_AUTH_FAILED", credentials: 1},
		{name: "disabled service rejected", disabled: true, status: 401, code: "INTERNAL_AUTH_FAILED", credentials: 1},
		{name: "credential fault precedes time check", credErr: errors.New("file unavailable"), mutate: func(r *http.Request) { r.Header.Set("X-Sub2-Timestamp", "1700000000") }, status: 503, code: "INTERNAL_AUTH_UNAVAILABLE", credentials: 1},
		{name: "time check precedes URI check", mutate: func(r *http.Request) { r.Header.Set("X-Sub2-Timestamp", "1700000000"); r.RequestURI = "/internal//v1" }, status: 401, code: "INTERNAL_AUTH_FAILED", credentials: 1},
		{name: "encoded slash in path", mutate: func(r *http.Request) { r.RequestURI = "/internal%2Fv1/auth/introspect" }, status: 400, code: "INVALID_REQUEST_URI", credentials: 1},
		{name: "encoded backslash in path", mutate: func(r *http.Request) { r.RequestURI = "/internal%5cv1/auth/introspect" }, status: 400, code: "INVALID_REQUEST_URI", credentials: 1},
		{name: "raw backslash in path", mutate: func(r *http.Request) { r.RequestURI = `/internal\v1/auth/introspect` }, status: 400, code: "INVALID_REQUEST_URI", credentials: 1},
		{name: "encoded dot in path", mutate: func(r *http.Request) { r.RequestURI = "/internal/%2e%2e/v1/auth/introspect" }, status: 400, code: "INVALID_REQUEST_URI", credentials: 1},
		{name: "double dot in path", mutate: func(r *http.Request) { r.RequestURI = "/internal/../v1/auth/introspect" }, status: 400, code: "INVALID_REQUEST_URI", credentials: 1},
		{name: "newline anywhere", mutate: func(r *http.Request) { r.RequestURI += "\n" }, status: 400, code: "INVALID_REQUEST_URI", credentials: 1},
		{name: "body cap precedes signature", mutate: func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", (1<<20)+1))) }, status: 413, code: "PAYLOAD_TOO_LARGE", credentials: 1},
		{name: "unsigned body change", mutate: func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("modified")) }, status: 401, code: "INTERNAL_AUTH_FAILED", credentials: 1},
		{name: "query normalization is not allowed", mutate: func(r *http.Request) { r.RequestURI = strings.ReplaceAll(r.RequestURI, "%2F", "%2f") }, status: 401, code: "INTERNAL_AUTH_FAILED", credentials: 1},
		{name: "scope precedes nonce", scope: "other:scope", status: 403, code: "INTERNAL_SCOPE_FORBIDDEN", credentials: 1},
		{name: "nonce store failure", nonceErr: errors.New("redis unavailable"), status: 503, code: "INTERNAL_AUTH_UNAVAILABLE", credentials: 1, claims: 1},
		{name: "nonce store missing", noStore: true, status: 503, code: "INTERNAL_AUTH_UNAVAILABLE", credentials: 1},
		{name: "nonce replay", replay: true, status: 401, code: "INTERNAL_REPLAY_DETECTED", credentials: 1, claims: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, claims := 0, 0
			serviceEnabled := !tc.disabled
			secret, scope := tc.secret, tc.scope
			if secret == "" {
				secret = internalFixtureKey
			}
			if scope == "" {
				scope = "auth:introspect"
			}
			provider := internalCredentialsFunc(func() (map[string]config.InternalServiceCredential, error) {
				calls++
				return map[string]config.InternalServiceCredential{"sub2-ext": {Enabled: &serviceEnabled, Secret: secret, PreviousSecret: tc.previous, Scopes: []string{scope}}}, tc.credErr
			})
			var nonces InternalNonceStore = internalNonceFunc(func(_ context.Context, serviceName, nonce string, ttl time.Duration) (bool, error) {
				claims++
				require.Equal(t, "sub2-ext", serviceName)
				require.Equal(t, "nonce_1234567890", nonce)
				require.Equal(t, 120*time.Second, ttl)
				return !tc.replay, tc.nonceErr
			})
			if tc.noStore {
				nonces = nil
			}
			auth := NewInternalHMAC(config.InternalAPIConfig{MaxTimestampSkewSec: 60, NonceTTLSec: 120, AllowedCIDRs: []string{"10.0.0.0/8"}}, provider, nonces)
			auth.now = func() time.Time { return time.Unix(1800000000, 0) }
			engine := gin.New()
			engine.POST("/internal/v1/auth/introspect", auth.InternalHMACAuth("auth:introspect"), func(c *gin.Context) {
				caller, ok := GetInternalCaller(c)
				require.True(t, ok)
				require.Equal(t, InternalCaller{Service: "sub2-ext", Scopes: []string{scope}, OnBehalfOf: "actor-7"}, caller)
				body, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				require.Equal(t, internalFixtureBody, string(body))
				c.Status(http.StatusOK)
			})
			req := signedInternalFixture()
			if tc.mutate != nil {
				tc.mutate(req)
			}
			out := httptest.NewRecorder()
			engine.ServeHTTP(out, req)
			require.Equal(t, tc.status, out.Code, out.Body.String())
			if tc.code == "" {
				require.Equal(t, "private, no-store", out.Header().Get("Cache-Control"))
			} else {
				require.Contains(t, out.Body.String(), tc.code)
			}
			require.Equal(t, tc.credentials, calls)
			require.Equal(t, tc.claims, claims)
		})
	}
}

func TestInternalHMACCredentialFileIsReloadedAndFailsClosed(t *testing.T) {
	file := filepath.Join(t.TempDir(), "services.json")
	write := func(raw string) {
		t.Helper()
		require.NoError(t, os.WriteFile(file+".new", []byte(raw), 0600))
		require.NoError(t, os.Rename(file+".new", file))
	}
	cfg := config.InternalAPIConfig{Enabled: true, ServicesFile: file, MaxTimestampSkewSec: 60, NonceTTLSec: 120}
	nonceClaims := 0
	auth := NewInternalHMAC(cfg, cfg, internalNonceFunc(func(context.Context, string, string, time.Duration) (bool, error) {
		nonceClaims++
		return true, nil
	}))
	ts, err := strconv.ParseInt(internalFixtureTime, 10, 64)
	require.NoError(t, err)
	auth.now = func() time.Time { return time.Unix(ts, 0) }
	engine := gin.New()
	engine.POST("/internal/v1/auth/introspect", auth.InternalHMACAuth("auth:introspect"), func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, tc := range []struct {
		json string
		want int
	}{
		{`{"sub2-ext":{"enabled":true,"secret":"` + internalFixtureKey + `","scopes":["*"]}}`, 200},
		{`{"sub2-ext":{"enabled":true,"secret":"` + strings.Repeat("b", 32) + `","previous_secret":"` + internalFixtureKey + `","scopes":["*"]}}`, 200},
		{`{"sub2-ext":{"enabled":true,"secret":"` + strings.Repeat("b", 32) + `","scopes":["*"]}}`, 401},
		{`{`, 503},
	} {
		write(tc.json)
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, signedInternalFixture())
		require.Equal(t, tc.want, out.Code, out.Body.String())
	}
	require.Equal(t, 2, nonceClaims)
}

func TestExtBridgeShopHMACAccepts800KiBButRejectsBoundary(t *testing.T) {
	enabled := true
	creds := internalCredentialsFunc(func() (map[string]config.InternalServiceCredential, error) {
		return map[string]config.InternalServiceCredential{"sub2-ext": {Enabled: &enabled, Secret: internalFixtureKey, Scopes: []string{InternalShopScope}}}, nil
	})
	auth := NewInternalHMAC(config.InternalAPIConfig{MaxTimestampSkewSec: 60, NonceTTLSec: 180}, creds, internalNonceFunc(func(context.Context, string, string, time.Duration) (bool, error) { return true, nil }))
	r := gin.New()
	const path = "/internal/v1/shop/notifications/email"
	r.POST(path, auth.InternalHMACAuth(InternalShopScope), func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil || len(body) < 800<<10 {
			c.Status(500)
			return
		}
		c.Status(204)
	})
	for _, n := range []int{800 << 10, (1 << 20) - 1, 1 << 20} {
		payload := strings.Repeat("x", n)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		require.NoError(t, internalrequest.Sign(req, []byte(payload), "sub2-ext", internalFixtureKey, "", time.Now()))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if n == 1<<20 {
			require.Equal(t, 413, rec.Code)
			require.Contains(t, rec.Body.String(), "1 MiB")
		} else {
			require.Equal(t, 204, rec.Code, rec.Body.String())
		}
	}
}
