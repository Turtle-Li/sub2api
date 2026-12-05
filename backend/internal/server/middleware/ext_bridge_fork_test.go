package middleware

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestExtBridgeProxyBoundary(t *testing.T) {
	body := strings.Repeat("x", extBridgeBodyLimit-1)
	var seen atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil || string(raw) != body || r.RequestURI != "/echo/item?foo=%2Fbar%20baz&nil=" || r.Method != http.MethodPost {
			t.Error("remote received modified URI, method or body")
		}
		for _, name := range []string{"X-Forwarded-For", "Authorization", "Cookie", "Forwarded", "x-api-key", "X-Sub2-Sneaky", "X-Hop", "Connection", "Proxy-Connection", "Te", "Trailer"} {
			if r.Header.Get(name) != "" {
				t.Errorf("leaked %s", name)
			}
		}
		fields, ok := readInternalAuthHeaders(r.Header)
		if !ok || fields.service != "core-bridge" || fields.signature != signExtBridgeRequest(r.Method, r.RequestURI, fields, raw, extGoldenKey) {
			t.Error("remote signature not bound to transmitted request")
		}
		w.Header().Set("Content-Type", "application/x-test")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Set-Cookie", "unexpected=1")
		w.Header().Set("X-Sub2-Internal-Leak", "must-not-leak")
		w.Header().Set("Connection", "X-Server-Hop")
		w.Header().Set("X-Server-Hop", "not forwarded")
		w.Header().Set("Proxy-Connection", "keep-alive")
		w.Header().Set("Location", "http://localhost:1/never-follow")
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = io.WriteString(w, "response body")
	}))
	defer remote.Close()
	cfg := extBridgeTestConfig(remote.URL, "ext")
	p := NewExtBridgeProxy(cfg, nil, nil, nil)
	r := gin.New()
	var outerCtxErr error
	r.Use(func(c *gin.Context) {
		c.Next()
		outerCtxErr = c.Request.Context().Err()
	})
	r.POST("/echo/item", p.Middleware("echo", false), func(c *gin.Context) { t.Error("ext fell through to local handler") })
	invoke := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/echo/item?foo=%2Fbar%20baz&nil=", strings.NewReader(body))
		for _, name := range []string{"X-Forwarded-For", "Authorization", "Cookie", "Forwarded", "X-API-Key", "X-Sub2-Sneaky", "X-Hop", "Proxy-Connection", "Te", "Trailer", "X-Sub2-Signature"} {
			req.Header.Set(name, "spoofed")
		}
		req.Header.Set("Connection", "X-Hop, X-Sub2-Signature")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := invoke(body)
	require.Equal(t, 307, w.Code, w.Body.String())
	require.NoError(t, outerCtxErr)
	require.Equal(t, "response body", w.Body.String())
	require.Equal(t, "application/x-test", w.Header().Get("Content-Type"))
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	for _, name := range []string{"Set-Cookie", "X-Sub2-Internal-Leak", "Connection", "X-Server-Hop", "Proxy-Connection"} {
		require.Empty(t, w.Header().Get(name))
	}
	w = invoke(body + "x")
	require.Equal(t, 413, w.Code)
	require.Contains(t, w.Body.String(), "PAYLOAD_TOO_LARGE")
	require.EqualValues(t, 1, seen.Load())
	snap := p.Snapshot("echo")
	require.EqualValues(t, 1, snap.RequestsTotal[413])
	require.EqualValues(t, 1, snap.RequestsTotal[307])
	snap.RequestsTotal[413] = 0
	require.EqualValues(t, 1, p.Snapshot("echo").RequestsTotal[413])
}

func extBridgeTestConfig(origin, state string) config.ExtBridgeConfig {
	return config.ExtBridgeConfig{Enabled: true, TargetBaseURL: origin, BridgeSecret: extGoldenKey, BridgeServiceName: "core-bridge", TimeoutSec: 2, CircuitFailureThreshold: 2, CircuitOpenSec: 1, Modules: map[string]config.ExtBridgeModuleConfig{"echo": {State: state}}}
}

func TestExtBridgeCircuitGenerationsAndStates(t *testing.T) {
	cfg := extBridgeTestConfig("http://localhost:1", "ext")
	p := NewExtBridgeProxy(cfg, nil, nil, nil)
	s := p.circuits["echo"]
	now := time.Now()
	first, ok := s.begin(now)
	require.True(t, ok)
	second, ok := s.begin(now)
	require.True(t, ok)
	stale, ok := s.begin(now)
	require.True(t, ok)
	s.finish(first, 1, now, cfg)
	s.finish(second, 1, now, cfg)
	require.Equal(t, "open", p.Snapshot("echo").CircuitState)
	s.finish(stale, 0, now, cfg)
	_, ok = s.begin(now)
	require.False(t, ok)
	probe, ok := s.begin(now.Add(time.Second))
	require.True(t, ok)
	require.Equal(t, "half_open", p.Snapshot("echo").CircuitState)
	_, ok = s.begin(now.Add(time.Second))
	require.False(t, ok)
	s.finish(probe, 0, now.Add(time.Second), cfg)
	require.Equal(t, "closed", p.Snapshot("echo").CircuitState)
	for _, tc := range []struct {
		state, method, code string
		status              int
	}{{"core", "POST", "", 204}, {"frozen", "GET", "", 204}, {"frozen", "HEAD", "", 204}, {"frozen", "OPTIONS", "", 204}, {"frozen", "POST", "MAINTENANCE_WINDOW", 503}} {
		r := gin.New()
		r.Handle(tc.method, "/echo", NewExtBridgeProxy(extBridgeTestConfig("http://localhost:1", tc.state), nil, nil, nil).Middleware("echo", false), func(c *gin.Context) { c.Status(204) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, "/echo", nil))
		require.Equal(t, tc.status, w.Code)
		require.Contains(t, w.Body.String(), tc.code)
	}
}

type extBridgeFacts struct{}

func (extBridgeFacts) GetByID(_ context.Context, id int64) (*service.User, error) {
	return &service.User{ID: id, Role: service.RoleAdmin, Status: service.StatusActive, AllowedGroups: []int64{1, 5}}, nil
}
func (extBridgeFacts) Get(context.Context, int64) (*service.Membership, error) {
	return &service.Membership{Level: 3, TotalRecharged: 1500, Tiers: []service.MembershipTier{{Level: 3, DisplayName: "黄金会员"}}}, nil
}
func (extBridgeFacts) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	return map[int64]float64{1: 0.85}, nil
}

func TestExtBridgeBuildsAssertionFromTrustedFacts(t *testing.T) {
	seen := make(chan ExtAssertion, 1)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := base64.RawURLEncoding.DecodeString(r.Header.Get(ExtAssertionHeader))
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		var a ExtAssertion
		if err = json.Unmarshal(b, &a); err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		seen <- a
		w.Header().Set("X-Sub2-HMAC-Rejected", "scope")
		w.WriteHeader(403)
	}))
	defer remote.Close()
	fixture := extBridgeFacts{}
	proxy := NewExtBridgeProxy(extBridgeTestConfig(remote.URL, "ext"), fixture, fixture, fixture)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	r.POST("/admin", func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 42})
		c.Set(string(ContextKeyUserRole), service.RoleAdmin)
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
		c.Next()
	}, proxy.Middleware("echo", true))
	req := httptest.NewRequest("POST", "/admin", nil)
	req.RemoteAddr = "203.0.113.10:45678"
	req.Header.Set("User-Agent", "fixture-ua")
	req.Header.Set(ExtAssertionHeader, "forged")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 403, w.Code)
	require.Empty(t, w.Header().Get("X-Sub2-HMAC-Rejected"))
	require.EqualValues(t, 1, proxy.Snapshot("echo").HMACRejectedTotal)
	require.Len(t, seen, 1)
	got := <-seen
	var want ExtAssertion
	require.NoError(t, json.Unmarshal([]byte(extGoldenJSON), &want))
	want.Role = service.RoleAdmin
	want.RestrictedAdmin = true
	require.Equal(t, want, got)
}

func TestExtBridgePreservesRechargePrecision(t *testing.T) {
	require.Equal(t, "1500.00", formatExtRecharge(1500))
	require.Equal(t, "1.20", formatExtRecharge(1.2))
	require.Equal(t, "0.000005", formatExtRecharge(0.000005))
}

func TestExtBridgeShopForwards800KiB(t *testing.T) {
	const path = "/api/v1/shop/orders/17/input/check"
	body := strings.Repeat("x", 800<<10)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		fields, ok := readInternalAuthHeaders(r.Header)
		if err != nil || string(raw) != body || r.URL.Path != path || !ok || fields.signature != signExtBridgeRequest(r.Method, r.RequestURI, fields, raw, extGoldenKey) {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(204)
	}))
	t.Cleanup(remote.Close)
	cfg := extBridgeTestConfig(remote.URL, "ext")
	cfg.Modules["shop"] = config.ExtBridgeModuleConfig{State: "ext"}
	p := NewExtBridgeProxy(cfg, nil, nil, nil)
	r := gin.New()
	r.POST(path, p.Middleware("shop", false), func(c *gin.Context) { c.Status(500) })
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	require.Equal(t, 204, rec.Code, rec.Body.String())
}
