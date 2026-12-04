package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type response struct {
	status int
	header http.Header
	body   []byte
}

func TestCrossProcessEchoRoundTrip(t *testing.T) {
	coreBin, extBin := os.Getenv("SUB2_EXT_E2E_CORE_BINARY"), os.Getenv("SUB2_EXT_E2E_EXT_BINARY")
	if coreBin == "" || extBin == "" {
		t.Skip("cross-process binaries not configured; run integration_test/run-local.sh")
	}
	testExtDSN := os.Getenv("SUB2_EXT_TEST_PG_DSN")
	coreDSN, redisAddr := os.Getenv("SUB2_EXT_E2E_CORE_PG_DSN"), os.Getenv("SUB2_EXT_E2E_REDIS_ADDR")
	require.NotEmpty(t, testExtDSN)
	require.NotEmpty(t, coreDSN)
	require.NotEmpty(t, redisAddr)
	logs := os.Getenv("SUB2_EXT_E2E_LOG_DIR")
	if logs == "" {
		logs = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, testExtDSN)
	require.NoError(t, err)
	defer db.Close()
	coreAddr, extAddr := unusedAddress(t), unusedAddress(t)
	require.NotEqual(t, coreAddr, extAddr)
	const prefix = "/api/v1/ext-echo/"
	coreURL, extURL := "http://"+coreAddr, "http://"+extAddr
	bridgeKey, outboundKey, webhookKey := strings.Repeat("core-bridge-", 3), strings.Repeat("ext-outbound-", 3), strings.Repeat("core-webhook-", 3)
	keyDir, err := os.MkdirTemp(filepath.Dir(extBin), "phase1a-keys-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(keyDir)) })
	for name, value := range map[string]string{
		"outbound.json":     `{"secret":"` + outboundKey + `"}`,
		"core-bridge.json":  `{"secret":"` + bridgeKey + `","scopes":["echo:proxy"]}`,
		"core-webhook.json": `{"secret":"` + webhookKey + `","scopes":["events:deliver"]}`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(keyDir, name), []byte(value), 0600))
	}
	client := &http.Client{Timeout: 4 * time.Second}
	var mode atomic.Int32
	var hits atomic.Int64
	var mu sync.Mutex
	var capturedHeader http.Header
	var capturedBody []byte
	capture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "read", 500)
			return
		}
		for _, name := range []string{"X-Sub2-Forgery", "Authorization", "Cookie", "X-Forwarded-For", "Forwarded", "X-Hop-Fixture", "X-Api-Key"} {
			if r.Header.Get(name) != "" {
				t.Errorf("Core leaked client header %s", name)
			}
		}
		raw := r.Header.Get(assertion.Header)
		if _, err := assertion.Parse(raw); err != nil || r.Header.Get(hmacauth.ServiceHeader) != config.BridgeService {
			t.Error("Core did not replace spoofed identity or sign the proxy request")
		}
		mu.Lock()
		capturedHeader = r.Header.Clone()
		capturedBody = append([]byte(nil), body...)
		mu.Unlock()
		switch mode.Load() {
		case 429:
			w.WriteHeader(429)
			return
		case 503:
			w.WriteHeader(503)
			_, _ = io.WriteString(w, "injected extension outage")
			return
		}
		fwd, err := http.NewRequestWithContext(r.Context(), r.Method, extURL+r.RequestURI, bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			return
		}
		fwd.Header = r.Header.Clone()
		remote, err := client.Do(fwd)
		if err != nil {
			t.Error(err)
			http.Error(w, "hop failure", 502)
			return
		}
		defer func() { _ = remote.Body.Close() }()
		for name, value := range remote.Header {
			w.Header()[name] = value
		}
		w.Header().Set("Set-Cookie", "must-not-cross=1")
		w.Header().Set("Connection", "X-Hop-Response")
		w.Header().Set("X-Hop-Response", "must-not-cross")
		w.WriteHeader(remote.StatusCode)
		_, _ = io.Copy(w, remote.Body)
	}))
	defer capture.Close()
	startCore := func(addr, tag, routeState string) func() {
		return runProcess(t, ctx, filepath.Join(logs, tag+".log"), coreBin, []string{"-test.run=^TestExtBridgeCoreFixtureProcess$", "-test.v"}, map[string]string{
			"GIN_MODE": "release", "PHASE1A_CORE_FIXTURE_DSN": coreDSN, "PHASE1A_CORE_FIXTURE_REDIS": redisAddr, "PHASE1A_CORE_FIXTURE_LISTEN": addr, "PHASE1A_CORE_FIXTURE_EXT": capture.URL, "PHASE1A_CORE_FIXTURE_MODE": routeState,
		})
	}
	startExt := func(tag string) func() {
		return runProcess(t, ctx, filepath.Join(logs, tag+".log"), extBin, nil, map[string]string{
			"GIN_MODE": "release", "SUB2_EXT_PG_DSN": testExtDSN, "SUB2_EXT_LISTEN_ADDRESS": extAddr, "SUB2_EXT_CORE_BASE_URL": coreURL, "SUB2_EXT_OUTBOUND_FILE": filepath.Join(keyDir, "outbound.json"),
			"SUB2_EXT_INBOUND_BRIDGE_FILE": filepath.Join(keyDir, "core-bridge.json"), "SUB2_EXT_INBOUND_WEBHOOK_FILE": filepath.Join(keyDir, "core-webhook.json"),
		})
	}
	stopCore := startCore(coreAddr, "core-process", "ext")
	defer stopCore()
	stopExt := startExt("ext-process")
	defer func() { stopExt() }()
	waitHTTP(t, client, coreURL+"/fixture-tokens")
	waitHTTP(t, client, extURL+"/readyz")
	call := func(method, endpoint string, header http.Header, body []byte) response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
		require.NoError(t, err)
		if header != nil {
			req.Header = header.Clone()
		}
		r, err := client.Do(req)
		require.NoError(t, err)
		defer func() { _ = r.Body.Close() }()
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		return response{r.StatusCode, r.Header, data}
	}
	check := func(w response, want int) { t.Helper(); require.Equal(t, want, w.status, string(w.body)) }
	var tokens struct {
		User    string `json:"user"`
		Admin   string `json:"admin"`
		UserID  int64  `json:"user_id"`
		AdminID int64  `json:"admin_id"`
	}
	require.NoError(t, json.Unmarshal(call("GET", coreURL+"/fixture-tokens", nil, nil).body, &tokens))
	require.NotEmpty(t, tokens.User)
	require.NotEmpty(t, tokens.Admin)
	auth := func(token string) http.Header {
		h := make(http.Header)
		h.Set("Authorization", "Bearer "+token)
		h.Set("User-Agent", "phase1a-echo-fixture")
		h.Set("Content-Type", "application/json")
		return h
	}

	t.Run("anonymous_fake_headers_and_response_hop", func(t *testing.T) {
		spoof := auth("never-use-this")
		for _, name := range []string{"X-Sub2-Forgery", "X-Sub2-Ext-Assertion", "X-Sub2-Service", "X-Sub2-Signature", "X-Sub2-On-Behalf-Of", "Cookie", "X-Forwarded-For", "Forwarded", "X-Hop-Fixture", "X-Api-Key"} {
			spoof.Set(name, "forged")
		}
		spoof.Set("Connection", "X-Hop-Fixture, X-Sub2-Service")
		w := call("GET", coreURL+prefix+"public?raw=%2Ffoo%20bar&empty=", spoof, nil)
		check(w, 200)
		require.JSONEq(t, `{"authed":false,"user_id":0,"role":"","restricted_admin":false}`, string(w.body))
		require.Empty(t, w.header.Get("Set-Cookie"))
		require.Empty(t, w.header.Get("X-Hop-Response"))
		require.Equal(t, "private, no-store", w.header.Get("Cache-Control"))
		require.Contains(t, w.header.Get("Content-Type"), "application/json")
	})
	t.Run("user_real_jwt_and_core_introspection", func(t *testing.T) {
		body, err := json.Marshal(map[string]string{"token": tokens.User})
		require.NoError(t, err)
		w := call("POST", coreURL+prefix+"user?call_core_introspect=true", auth(tokens.User), body)
		check(w, 200)
		var data struct {
			Authed bool
			Core   struct {
				Active bool
				UserID int64 `json:"user_id"`
				Role   string
			} `json:"core_introspection"`
		}
		require.NoError(t, json.Unmarshal(w.body, &data))
		require.True(t, data.Authed)
		require.True(t, data.Core.Active)
		require.Equal(t, tokens.UserID, data.Core.UserID)
		require.Equal(t, "user", data.Core.Role)
		check(call("POST", coreURL+prefix+"user", nil, nil), 401)
		for range 3 {
			check(call("POST", coreURL+prefix+"user?call_core_introspect=true", auth(tokens.User), []byte(`{"token":"invalid-fixture-token"}`)), 401)
		}
		require.Contains(t, string(call("GET", coreURL+"/fixture-circuit", nil, nil).body), `"circuit_state":"closed"`)
	})
	t.Run("full_admin_and_restricted_admin_rejected", func(t *testing.T) {
		check(call("POST", coreURL+prefix+"admin", auth(tokens.Admin), nil), 200)
		check(call("POST", coreURL+prefix+"admin", auth(tokens.User), nil), 403)
		restrictedKey := auth(tokens.Admin)
		restrictedKey.Set("X-Api-Key", "adm_sc_test_fixture")
		check(call("POST", coreURL+prefix+"admin", restrictedKey, nil), 403)
		a := assertion.ExtAssertion{V: 1, Authed: true, UserID: tokens.AdminID, Role: "admin", RestrictedAdmin: true, TotalRecharged: "0.00", ClientIP: "127.0.0.1"}
		sum := sha256.Sum256(nil)
		a.UASHA256 = hex.EncodeToString(sum[:])
		val, actor, err := assertion.EncodeExtAssertion(a)
		require.NoError(t, err)
		req, err := http.NewRequest("POST", extURL+prefix+"admin", nil)
		require.NoError(t, err)
		require.NoError(t, hmacauth.Sign(req, nil, config.BridgeService, actor, val, bridgeKey, time.Now()))
		w := call("POST", req.URL.String(), req.Header, nil)
		check(w, 403)
		require.Contains(t, string(w.body), "FULL_ADMIN_REQUIRED")
	})
	t.Run("tamper_does_not_claim_nonce_then_replay_fails_across_restart", func(t *testing.T) {
		// Capture a real Core-signed request without delivering it yet.
		mode.Store(429)
		w := call("POST", coreURL+prefix+"user", auth(tokens.User), nil)
		check(w, 429)
		mode.Store(0)
		mu.Lock()
		h, body := capturedHeader.Clone(), append([]byte(nil), capturedBody...)
		mu.Unlock()
		nonce := h.Get(hmacauth.NonceHeader)
		require.NotEmpty(t, nonce)
		bad := h.Clone()
		raw := bad.Get(assertion.Header)
		bad.Set(assertion.Header, "A"+raw[1:])
		require.NotEqual(t, raw, bad.Get(assertion.Header))
		query := func(want bool) {
			t.Helper()
			var present bool
			require.NoError(t, db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ext_internal_nonces WHERE service='core-bridge' AND nonce=$1)`, nonce).Scan(&present))
			require.Equal(t, want, present)
		}
		w = call("POST", extURL+prefix+"user", bad, body)
		check(w, 401)
		require.Equal(t, "assertion_binding", w.header.Get(hmacauth.RejectedHeader))
		query(false)
		w = call("POST", extURL+prefix+"user", h, body)
		check(w, 200)
		query(true)
		w = call("POST", extURL+prefix+"user", h, body)
		check(w, 401)
		require.Contains(t, string(w.body), "INTERNAL_REPLAY_DETECTED")
		stopExt()
		stopExt = startExt("ext-restarted")
		waitHTTP(t, client, extURL+"/readyz")
		w = call("POST", extURL+prefix+"user", h, body)
		check(w, 401)
		require.Contains(t, string(w.body), "INTERNAL_REPLAY_DETECTED")
		w = call("GET", extURL+"/metrics", nil, nil)
		check(w, 200)
		require.Contains(t, string(w.body), `ext_hmac_rejected_total{reason="replay"} 1`)
	})
	t.Run("4xx_stays_closed_503_opens_with_fast_fail", func(t *testing.T) {
		mode.Store(429)
		for range 6 {
			check(call("GET", coreURL+prefix+"public", nil, nil), 429)
		}
		mode.Store(0)
		check(call("GET", coreURL+prefix+"public", nil, nil), 200)
		require.Contains(t, string(call("GET", coreURL+"/fixture-circuit", nil, nil).body), `"circuit_state":"closed"`)
		mode.Store(503)
		for range 2 {
			w := call("GET", coreURL+prefix+"public", nil, nil)
			check(w, 503)
			require.Equal(t, "injected extension outage", string(w.body))
		}
		count := hits.Load()
		w := call("GET", coreURL+prefix+"public", nil, nil)
		check(w, 503)
		require.Contains(t, string(w.body), "EXT_BRIDGE_UNAVAILABLE")
		require.Equal(t, count, hits.Load())
		require.Contains(t, string(call("GET", coreURL+"/fixture-circuit", nil, nil).body), `"circuit_state":"open"`)
		mode.Store(0)
	})
	t.Run("frozen_write_never_crosses_bridge", func(t *testing.T) {
		addr := unusedAddress(t)
		stop := startCore(addr, "core-frozen-process", "frozen")
		defer stop()
		remote := "http://" + addr
		waitHTTP(t, client, remote+"/fixture-tokens")
		count := hits.Load()
		w := call("POST", remote+prefix+"user", auth(tokens.User), nil)
		check(w, 503)
		require.Contains(t, string(w.body), "MAINTENANCE_WINDOW")
		require.Equal(t, count, hits.Load())
	})
}

func unusedAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

func runProcess(t *testing.T, ctx context.Context, logPath, binary string, args []string, env map[string]string, signals ...os.Signal) func() {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = os.Environ()
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	f, err := os.Create(logPath)
	require.NoError(t, err)
	cmd.Stdout = f
	cmd.Stderr = f
	require.NoError(t, cmd.Start())
	require.NoError(t, f.Close())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	signal := os.Interrupt
	if len(signals) != 0 {
		signal = signals[0]
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			if err := cmd.Process.Signal(signal); err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Logf("interrupt %s: %v", logPath, err)
			}
			select {
			case <-time.After(6 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			case <-done:
			}
			if t.Failed() {
				data, _ := os.ReadFile(logPath)
				t.Logf("%s:\n%s", logPath, data)
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func waitHTTP(t *testing.T, c *http.Client, url string) {
	t.Helper()
	require.Eventually(t, func() bool {
		r, err := c.Get(url)
		if err != nil {
			return false
		}
		defer func() { _ = r.Body.Close() }()
		_, _ = io.Copy(io.Discard, r.Body)
		return r.StatusCode == 200
	}, 60*time.Second, 100*time.Millisecond, "waiting for %s", url)
}
