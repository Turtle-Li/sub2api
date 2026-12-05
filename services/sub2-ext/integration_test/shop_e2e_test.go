package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

const (
	shopUser     = "/api/v1/shop"
	shopAdmin    = "/api/v1/admin/shop"
	shopCore     = "/internal/v1/shop"
	shopExt      = "/ext-internal/v1/shop"
	shopBind     = shopExt + "/checkout/bind"
	shopDaypass  = "newapi.daypass.v1"
	shopReceiver = "/api/daypass/automation/"
)

type shopHopResult struct {
	path, code string
	status     int
}

type shopHop struct {
	failBind              atomic.Int32
	dropNotify, pauseSync atomic.Bool
	mu                    sync.Mutex
	results               []shopHopResult
}

func (h *shopHop) observe(res shopHopResult) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.results = append(h.results, res)
}

func (h *shopHop) count(path string, status int, code string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	count := 0
	for _, r := range h.results {
		if r.path == path && (status == 0 || r.status == status) && (code == "" || r.code == code) {
			count++
		}
	}
	return count
}

func (h *shopHop) proxy(t *testing.T, address string) string {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, inbound *http.Request) {
		r := shopHopResult{path: inbound.URL.Path}
		defer func() { h.observe(r) }()
		if r.path == shopBind && inbound.Method == http.MethodPost && h.failBind.Load() > 0 && h.failBind.Add(-1) >= 0 {
			r.status = http.StatusServiceUnavailable
			w.WriteHeader(r.status)
			return
		}
		if h.dropNotify.Load() && r.path == shopExt+"/orders/notify" || h.pauseSync.Load() && r.path == shopCore+"/orders/sync" {
			r.status = http.StatusServiceUnavailable
			w.WriteHeader(r.status)
			return
		}
		// Preserve the exact URI, body and signed headers; never re-sign a hop.
		req, err := http.NewRequestWithContext(inbound.Context(), inbound.Method, "http://"+address+inbound.RequestURI, inbound.Body)
		if err != nil {
			r.status = http.StatusBadGateway
			w.WriteHeader(r.status)
			return
		}
		req.Header = inbound.Header.Clone()
		res, err := client.Do(req)
		if err != nil {
			r.status = http.StatusBadGateway
			w.WriteHeader(r.status)
			return
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			r.status = http.StatusBadGateway
			w.WriteHeader(r.status)
			return
		}
		if res.StatusCode == http.StatusConflict {
			var payload struct {
				Code, Reason string
				Error        struct{ Code string }
			}
			_ = json.Unmarshal(raw, &payload)
			r.code = payload.Code
			if r.code == "" {
				r.code = payload.Reason
			}
			if r.code == "" {
				r.code = payload.Error.Code
			}
		}
		r.status = res.StatusCode
		for key, values := range res.Header {
			w.Header()[key] = values
		}
		w.WriteHeader(r.status)
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

type shopCaptures struct {
	mu     sync.Mutex
	values map[string][]map[string]string
}

func (n *shopCaptures) match(channel, key, value string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, sample := range n.values[channel] {
		if strings.Contains(sample[key], value) {
			return true
		}
	}
	return false
}

type shopE2E struct {
	*rewardsE2E
	pub, internal               shopHop
	captured                    shopCaptures
	payListen, receiver, notify string
	fence                       atomic.Int64
	granted, revoked            sync.Map
}

func newShopE2E(t *testing.T) *shopE2E {
	t.Helper()
	h := &shopE2E{rewardsE2E: newRewardsE2E(t), payListen: unusedAddress(t)}
	h.coreToExt = h.pub.proxy(t, h.extAddr)
	h.extToCore = h.internal.proxy(t, h.coreAddr)
	notify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg map[string]string
		if r.Method != http.MethodPost || (r.URL.Path != "/email" && r.URL.Path != "/feishu") ||
			json.NewDecoder(r.Body).Decode(&msg) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h.captured.mu.Lock()
		defer h.captured.mu.Unlock()
		if h.captured.values == nil {
			h.captured.values = make(map[string][]map[string]string)
		}
		h.captured.values[r.URL.Path] = append(h.captured.values[r.URL.Path], msg)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(notify.Close)
	h.notify = notify.URL
	for name, content := range map[string]string{
		"bridge.json":  `{"secret":"` + strings.Repeat("core-bridge-", 3) + `","scopes":["shop:proxy"]}`,
		"webhook.json": `{"secret":"` + strings.Repeat("core-webhook-", 3) + `","scopes":["shop:operate"]}`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(h.keys, name), []byte(content), 0600))
	}
	secret := func(name string) string {
		raw := make([]byte, 32)
		_, err := rand.Read(raw)
		require.NoError(t, err)
		value := hex.EncodeToString(raw)
		require.NoError(t, os.WriteFile(filepath.Join(h.keys, name), []byte(value+"\n"), 0600))
		return value
	}
	secret("shop.key")
	h.receiver = h.newReceiver(t, secret("daypass.key"))
	cfg := rewardMap{
		"enabled": true, "encryption_key_file": filepath.Join(h.keys, "shop.key"),
		"sync_interval_sec": 1, "notification_interval_sec": 1, "action_interval_sec": 1,
		"daypass": rewardMap{"enabled": true, "product_id": 1, "max_concurrency": 2, "bearer_file": filepath.Join(h.keys, "daypass.key")},
		"actions": rewardMap{"enabled": true, "integrations": []rewardMap{{
			"id": "fixture-daypass", "version": 1, "adapter": shopDaypass, "endpoint": h.receiver, "enabled": true,
		}}},
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(h.keys, "shop.json"), raw, 0600))
	return h
}

// The production native Daypass adapter validates its approved address class.
// Bind only to an address already on this test host; never modify networking.
// Reject non-local peers and require a fresh fixture-only bearer on every call.
func (h *shopE2E) newReceiver(t *testing.T, bearer string) string {
	t.Helper()
	prefix := netip.MustParsePrefix("100.64.0.0/10")
	configured := os.Getenv("SUB2_EXT_E2E_DAYPASS_LISTEN_IP")
	addresses, err := net.InterfaceAddrs()
	require.NoError(t, err)
	var local netip.Addr
	for _, address := range addresses {
		candidate, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Contains(candidate.Addr()) && (configured == "" || candidate.Addr().String() == configured) {
			local = candidate.Addr()
			break
		}
	}
	require.True(t, local.IsValid(), "Daypass E2E needs a host-local address in 100.64.0.0/10 (SUB2_EXT_E2E_DAYPASS_LISTEN_IP)")
	listener, err := net.Listen("tcp4", net.JoinHostPort(local.String(), "0"))
	require.NoError(t, err)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		peer, _, _ := net.SplitHostPort(req.RemoteAddr)
		if peer != local.String() || req.Header.Get("Authorization") != "Bearer "+bearer {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		respond := func(data any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rewardMap{"success": true, "data": data})
		}
		switch req.URL.Path {
		case shopReceiver + "ready":
			if req.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			respond(rewardMap{"instance": "sub2api-production", "product_id": 1, "status": "ready",
				"concurrencies": []int{2, 3}, "duration_days": []int{1, 7}, "sku_versions": []int{2, 3, 4}})
		case shopReceiver + "cards":
			var in struct {
				UserID int64 `json:"sub2_user_id"`
			}
			if req.Method != http.MethodPost || json.NewDecoder(req.Body).Decode(&in) != nil || in.UserID < 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			respond(rewardMap{"instance": "sub2api-production", "product_id": 1,
				"sub2_user_id": in.UserID, "server_time": time.Now().Unix(), "cards": []any{}})
		case shopReceiver + "provision", shopReceiver + "revoke":
			var in struct {
				OrderID    int64  `json:"order_id"`
				ProductID  int64  `json:"product_id"`
				UserID     int64  `json:"sub2_user_id"`
				PaidAt     int64  `json:"paid_at"`
				Duration   int64  `json:"duration_seconds"`
				SKUVersion int    `json:"sku_version"`
				CardAction string `json:"card_action"`
			}
			if req.Method != http.MethodPost || json.NewDecoder(req.Body).Decode(&in) != nil ||
				in.ProductID != 1 || in.OrderID < 1 || in.UserID < 1 || in.PaidAt < 1 || in.Duration != 86400 || in.SKUVersion != 4 || in.CardAction != "new" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			result := rewardMap{"instance": "sub2api-production", "order_id": in.OrderID, "product_id": in.ProductID,
				"sub2_user_id": in.UserID, "paid_at": in.PaidAt, "starts_at": in.PaidAt,
				"expires_at": in.PaidAt + in.Duration, "sku_version": in.SKUVersion, "card_id": in.OrderID, "token_id": in.OrderID + 100}
			if strings.HasSuffix(req.URL.Path, "/provision") {
				h.granted.Store(in.OrderID, true) // The receiver issued the Key, but has not ACKed it yet.
				if h.fence.Load() == in.OrderID {
					if err := setShopFinancialFence(req.Context(), h.core, in.OrderID); err != nil {
						t.Errorf("set receiver-time Core refund fence: %v", err)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
				}
				result["status"], result["key"] = "active", fixtureDaypassKey(in.OrderID)
			} else {
				if _, ok := h.granted.Load(in.OrderID); !ok {
					w.WriteHeader(http.StatusConflict)
					return
				}
				var phase string
				if err := h.ext.QueryRow(req.Context(), `SELECT status FROM shop_order_actions WHERE order_id=$1`, in.OrderID).Scan(&phase); err != nil || phase != "COMPENSATING" {
					t.Errorf("revoke called outside committed COMPENSATING phase: phase=%q error=%v", phase, err)
					w.WriteHeader(http.StatusConflict)
					return
				}
				h.revoked.Store(in.OrderID, true)
				result["status"] = "revoked"
			}
			respond(result)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	require.NoError(t, server.Listener.Close())
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return server.URL
}

func fixtureDaypassKey(order int64) string { return fmt.Sprintf("sk-%040d", order) }

func setShopFinancialFence(ctx context.Context, db *pgxpool.Pool, id int64) error {
	_, err := db.Exec(ctx, `INSERT INTO unified_payment_refund_attempts
		(product_refund_no,order_id,payment_order_id,idempotency_key,environment,organization_id,product_id,app_id,
		payment_method,amount_fen,balance_amount_minor,deduct_balance,force_refund,reason_summary,status,needs_manual_review)
		SELECT 'fixture-refund-'||id,id,(provider_snapshot->>'payment_order_id')::uuid,'fixture-refund-idem-'||id,'sandbox',
		'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa','bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb','app.shop.fixture',
		'alipay',1,1,false,false,'fixture refund fence','FAILED',true FROM payment_orders WHERE id=$1
		ON CONFLICT (product_refund_no) DO NOTHING`, id)
	return err
}

func (h *shopE2E) startCore(t *testing.T, state string) func() {
	t.Helper()
	stop := runProcess(t, h.ctx, filepath.Join(h.logs, "shop-core-"+state+".log"), h.coreBin,
		[]string{"-test.run=^TestExtBridgeCoreFixtureProcess$", "-test.v"}, map[string]string{
			"PHASE1A_CORE_FIXTURE_DSN": os.Getenv("SUB2_EXT_E2E_CORE_PG_DSN"), "PHASE1A_CORE_FIXTURE_REDIS": os.Getenv("SUB2_EXT_E2E_REDIS_ADDR"),
			"PHASE1A_CORE_FIXTURE_LISTEN": h.coreAddr, "PHASE1A_CORE_FIXTURE_EXT": h.coreToExt, "PHASE1A_CORE_FIXTURE_MODE": "core",
			"PHASE2B_SHOP_STATE": strings.TrimPrefix(strings.TrimPrefix(state, "rollback-"), "restored-"), "PHASE2B_SHOP_KEY_FILE": filepath.Join(h.keys, "shop.key"),
			"PHASE2B_SHOP_PAY_LISTEN": h.payListen, "PHASE2B_SHOP_DAYPASS_URL": h.receiver, "PHASE2B_SHOP_NOTIFY_URL": h.notify,
		})
	waitHTTP(t, h.client, "http://"+h.coreAddr+"/fixture-tokens")
	res := h.call(t, http.MethodGet, "/fixture-tokens", "", nil)
	require.NoError(t, json.Unmarshal(res.body, &h.tokens))
	return stop
}

func (h *shopE2E) startExt(t *testing.T, tag string, paused bool) func() {
	t.Helper()
	stop := runProcess(t, h.ctx, filepath.Join(h.logs, "shop-ext-"+tag+".log"), h.extBin, nil, map[string]string{
		"SUB2_EXT_PG_DSN": os.Getenv("SUB2_EXT_TEST_PG_DSN"), "SUB2_EXT_LISTEN_ADDRESS": h.extAddr,
		"SUB2_EXT_CORE_BASE_URL": h.extToCore, "SUB2_EXT_MAINTENANCE_PAUSED": fmt.Sprint(paused),
		"SUB2_EXT_OUTBOUND_FILE": filepath.Join(h.keys, "outbound.json"), "SUB2_EXT_INBOUND_BRIDGE_FILE": filepath.Join(h.keys, "bridge.json"),
		"SUB2_EXT_INBOUND_WEBHOOK_FILE": filepath.Join(h.keys, "webhook.json"), "SUB2_EXT_SHOP_CONFIG_FILE": filepath.Join(h.keys, "shop.json"),
	}, syscall.SIGTERM)
	waitHTTP(t, h.client, "http://"+h.extAddr+"/readyz")
	return stop
}

func (h *shopE2E) migrate(t *testing.T, direction, wantError string, flags ...string) {
	t.Helper()
	report := filepath.Join(t.TempDir(), "shop-migration.json")
	cli, err := filepath.Abs("../../../scripts/fork/migrate_sub2ext_shop.py")
	require.NoError(t, err)
	cmd := exec.CommandContext(h.ctx, "python3", append([]string{cli, "--direction", direction, "--json-report", report}, flags...)...)
	cmd.Env = append(os.Environ(), "SUB2_MIGRATE_CORE_DSN="+os.Getenv("SUB2_EXT_E2E_MIGRATE_CORE_DSN"),
		"SUB2_MIGRATE_EXT_DSN="+os.Getenv("SUB2_EXT_E2E_MIGRATE_EXT_DSN"), "SUB2_MIGRATE_SOURCE_DSN=", "SUB2_MIGRATE_TARGET_DSN=")
	out, err := cmd.CombinedOutput()
	if wantError != "" {
		require.Error(t, err, string(out))
		require.Contains(t, string(out), wantError)
		require.Contains(t, string(out), "target commit: not_attempted")
		t.Logf("%s refused before mutation: %s", direction, strings.TrimSpace(string(out)))
		return
	}
	require.NoError(t, err, string(out))
	raw, err := os.ReadFile(report)
	require.NoError(t, err)
	var parsed struct {
		Verified bool   `json:"verified"`
		Commit   string `json:"target_commit"`
		Tables   map[string]struct {
			Source, Target json.RawMessage
			Before         json.RawMessage `json:"target_before_commit"`
		} `json:"tables"`
	}
	require.NoError(t, json.Unmarshal(raw, &parsed))
	require.True(t, parsed.Verified)
	require.Equal(t, "confirmed", parsed.Commit)
	require.Len(t, parsed.Tables, 4)
	for _, name := range []string{"shop_products", "shop_fulfillments", "shop_notifications", "shop_order_actions"} {
		require.JSONEq(t, string(parsed.Tables[name].Source), string(parsed.Tables[name].Before), name)
		require.JSONEq(t, string(parsed.Tables[name].Source), string(parsed.Tables[name].Target), name)
	}
	t.Logf("%s verified before and after commit:\n%s", direction, strings.TrimSpace(string(out)))
}

func assertShopSequences(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	for _, table := range []string{"shop_products", "shop_fulfillments", "shop_notifications", "shop_order_actions"} {
		maximum := scalar[int64](t, db, `SELECT COALESCE(max(id),0) FROM `+table)
		require.Equal(t, max(1, maximum), scalar[int64](t, db, `SELECT last_value FROM `+table+`_id_seq`), table)
		require.Equal(t, maximum != 0, scalar[bool](t, db, `SELECT is_called FROM `+table+`_id_seq`), table)
	}
}

func (h *shopE2E) checkout(t *testing.T, item rewardMap, key string, selection rewardMap) response {
	t.Helper()
	p := rewardMap{"product_id": item["id"], "product_revision": item["revision"], "payment_type": "alipay"}
	for k, v := range selection {
		p[k] = v
	}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(h.ctx, http.MethodPost, "http://"+h.coreAddr+shopUser+"/orders", bytes.NewReader(raw))
	require.NoError(t, err)
	var token string
	require.NoError(t, json.Unmarshal(h.tokens["user"], &token))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	res, err := h.client.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	result, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return response{res.StatusCode, res.Header, result}
}

func (h *shopE2E) buy(t *testing.T, item rewardMap, key string, selection rewardMap) rewardMap {
	t.Helper()
	data := rewardObject(t, rewardData(t, h.checkout(t, item, key, selection)))
	require.Contains(t, data["pay_url"], "/checkout/")
	return data
}

func (h *shopE2E) data(t *testing.T, method, path, who string, payload any) rewardMap {
	t.Helper()
	return rewardObject(t, rewardData(t, h.call(t, method, path, who, payload)))
}

func (h *shopE2E) pay(t *testing.T, id int64) {
	t.Helper()
	paid := h.call(t, http.MethodPost, fmt.Sprintf("/fixture-shop/orders/%d/paid", id), "admin", nil)
	require.Equal(t, http.StatusOK, paid.status, string(paid.body))
	eventID := rewardObject(t, paid.body)["event_id"]
	require.Equal(t, "PROCESSED", scalar[string](t, h.core, `SELECT status FROM unified_payment_webhook_inbox WHERE event_id=$1`, eventID))
}

func (h *shopE2E) stepUp(t *testing.T) {
	t.Helper()
	res := h.call(t, http.MethodGet, "/fixture-shop/totp", "admin", nil)
	require.Equal(t, http.StatusOK, res.status)
	code := rewardObject(t, res.body)["code"]
	require.Equal(t, true, h.data(t, http.MethodPost, "/api/v1/user/totp/step-up", "admin", rewardMap{"code": code})["verified"])
}

func (h *shopE2E) order(t *testing.T, id int64, who string) rewardMap {
	t.Helper()
	prefix := shopUser
	if who == "admin" {
		prefix = shopAdmin
	}
	return h.data(t, http.MethodGet, shopPath(prefix, id, ""), who, nil)
}

func (h *shopE2E) submit(t *testing.T, id int64, content string) rewardMap {
	t.Helper()
	order := h.order(t, id, "user")
	return h.data(t, http.MethodPost, shopPath(shopUser, id, "/input"), "user", rewardMap{"content": content, "revision": order["revision"]})
}

func shopPath(prefix string, id int64, suffix string) string {
	return fmt.Sprintf("%s/orders/%d%s", prefix, id, suffix)
}

func shopFixtureSession(marker string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return fmt.Sprintf(`{"accessToken":"%s.%s.c2ln","user":{"email":"%s@example.test"},"fixture":"%s"}`,
		enc([]byte(`{"alg":"RS256"}`)), enc(fmt.Appendf(nil, `{"exp":%d}`, time.Now().Add(time.Hour).Unix())), marker, marker)
}

func shopID(o rewardMap) int64 { return int64(o["order_id"].(float64)) }

func TestCrossProcessShopCutoverAndRollback(t *testing.T) {
	h := newShopE2E(t)
	stopCore := h.startCore(t, "core")
	stopExt := h.startExt(t, "init-paused", true)
	stopExt()
	historySession := shopFixtureSession("historical-input")
	retainedSession := shopFixtureSession("ext-input-retained")
	completedSession := shopFixtureSession("ext-input-completed")
	daySelection := rewardMap{"daypass": rewardMap{"action": "new"}}
	accountSelection := rewardMap{"sku_id": "fixture-account-sku"}
	postProduct := func(body rewardMap) rewardMap {
		return h.data(t, http.MethodPost, shopAdmin+"/products", "admin", body)
	}
	sku := rewardMap{"id": "fixture-account-sku", "price": 12.5, "duration_value": 1, "duration_unit": "month", "enabled": true,
		"attributes": rewardMap{"tier": "standard"}}
	accountBody := rewardMap{"name": "Fixture account", "fulfillment_mode": "account_delivery", "price": 12.5, "enabled": true,
		"skus": []rewardMap{sku}, "default_sku_id": "fixture-account-sku"}
	day := postProduct(rewardMap{"name": "Fixture Daypass", "fulfillment_mode": "account_delivery", "duration_value": 1,
		"duration_unit": "day", "price": 6, "enabled": true, "guide_key": "deepseek-daypass", "payment_actions": []rewardMap{{
			"adapter": shopDaypass, "integration_ref": "fixture-daypass", "integration_version": 1, "params": rewardMap{},
		}}})
	require.Equal(t, float64(1), day["id"])
	account := postProduct(accountBody)
	require.Equal(t, "fixture-account-sku", account["default_sku_id"])
	topup := postProduct(rewardMap{"name": "Fixture session topup", "fulfillment_mode": "session_topup", "input_format": "session_json", "price": 18, "enabled": true})
	historyPaid := h.buy(t, topup, "shop-history-input", nil)
	historyID := shopID(historyPaid)
	h.pay(t, historyID)
	require.Equal(t, "WAITING_INPUT", h.order(t, historyID, "user")["fulfillment_status"])
	h.submit(t, historyID, historySession)
	historyCheckout := h.buy(t, account, "shop-history-pending", accountSelection)
	historicalPending := shopID(historyCheckout)
	require.True(t, scalar[bool](t, h.core, `SELECT input_ciphertext IS NOT NULL FROM shop_fulfillments WHERE order_id=$1`, historyID))
	t.Log("native Core: configured SKU, Daypass, historical pending and Core-encrypted charged order")

	stopCore()
	stopCore = h.startCore(t, "frozen")
	frozen := func(r response) {
		rewardError(t, r, 503, "MAINTENANCE_WINDOW")
		require.Equal(t, "30", r.header.Get("Retry-After"))
	}
	frozen(h.checkout(t, account, "shop-frozen-new", accountSelection))
	frozen(h.call(t, http.MethodPost, shopPath(shopUser, historyID, "/input"), "user", rewardMap{}))
	frozen(h.call(t, http.MethodPut, fmt.Sprintf("%s/products/%v", shopAdmin, account["id"]), "admin", accountBody))
	for _, suffix := range []string{"/input/reveal", "/action", "/automation", "/notifications/retry"} {
		frozen(h.call(t, http.MethodPost, shopPath(shopAdmin, historyID, suffix), "admin", rewardMap{}))
	}
	require.Equal(t, "QUEUED", h.order(t, historyID, "admin")["fulfillment_status"])
	h.migrate(t, "core-to-ext", "")
	assertShopSequences(t, h.ext)
	stopCore()
	stopCore = h.startCore(t, "ext")
	stopExt = h.startExt(t, "running", false)
	for _, product := range []rewardMap{day, account, topup} {
		got := h.data(t, http.MethodGet, fmt.Sprintf("%s/products/%v", shopUser, product["id"]), "user", nil)
		require.Equal(t, product["name"], got["name"])
	}
	waitScalar(t, h.ext, int64(2), `SELECT count(*) FROM ext_shop_payment_mirror WHERE order_id IN($1,$2)`, historyID, historicalPending)
	replay := h.buy(t, account, "shop-history-pending", accountSelection)
	require.Equal(t, historicalPending, shopID(replay))
	require.Equal(t, historyCheckout["pay_url"], replay["pay_url"])
	h.pay(t, historicalPending)
	waitScalar(t, h.ext, "QUEUED", `SELECT status FROM shop_fulfillments WHERE order_id=$1`, historicalPending)

	bindSuccessBefore := h.pub.count(shopBind, 200, "")
	// Core retries a single 503 internally. Keep the fault in place for
	// both attempts so this request also proves the client-replay path.
	h.internal.pauseSync.Store(true)
	h.pub.failBind.Store(2)
	rewardError(t, h.checkout(t, topup, "shop-drop-bind", nil), 503, "SHOP_EXT_UNAVAILABLE")
	require.Eventually(t, func() bool { return h.pub.count(shopBind, 503, "") == 2 }, 2*time.Second, 25*time.Millisecond)
	droppedID := scalar[int64](t, h.core, `SELECT max(id) FROM payment_orders WHERE order_type='manual_shop'`)
	require.Greater(t, droppedID, historyID)
	require.Equal(t, "PENDING", scalar[string](t, h.core, `SELECT status FROM payment_orders WHERE id=$1`, droppedID))
	trade := scalar[string](t, h.core, `SELECT out_trade_no FROM payment_orders WHERE id=$1`, droppedID)
	require.True(t, scalar[bool](t, h.ext, `SELECT bound_order_id IS NULL FROM ext_shop_checkout_intents WHERE out_trade_no=$1`, trade))
	require.Equal(t, droppedID, shopID(h.buy(t, topup, "shop-drop-bind", nil)))
	require.Eventually(t, func() bool { return h.pub.count(shopBind, 200, "") > bindSuccessBefore }, 2*time.Second, 25*time.Millisecond)
	require.Equal(t, int64(1), scalar[int64](t, h.core, `SELECT count(*) FROM payment_orders WHERE out_trade_no=$1`, trade))
	// Drop the payment wake independently: the real sync worker must still
	// project the paid fact without the fast-path signal from Core.
	h.pub.dropNotify.Store(true)
	h.internal.pauseSync.Store(false)
	h.pay(t, droppedID)
	waitScalar(t, h.ext, "WAITING_INPUT", `SELECT status FROM shop_fulfillments WHERE order_id=$1`, droppedID)
	require.Eventually(t, func() bool { return h.pub.count(shopExt+"/orders/notify", 503, "") == 1 }, 5*time.Second, 25*time.Millisecond)
	h.pub.dropNotify.Store(false)
	retainedID := shopID(h.buy(t, topup, "shop-rollback-input", nil))
	h.pay(t, retainedID)
	waitScalar(t, h.ext, "WAITING_INPUT", `SELECT status FROM shop_fulfillments WHERE order_id=$1`, retainedID)
	h.submit(t, retainedID, retainedSession)
	h.submit(t, droppedID, completedSession)
	for _, id := range []int64{historyID, droppedID, retainedID} {
		require.True(t, scalar[bool](t, h.ext, `SELECT input_ciphertext IS NOT NULL AND input_ciphertext NOT LIKE '%accessToken%' FROM shop_fulfillments WHERE order_id=$1`, id))
	}
	for _, suffix := range []string{"/input/reveal", "/action", "/automation"} {
		path := shopPath(shopAdmin, historyID, suffix)
		rewardError(t, h.call(t, http.MethodPost, path, "admin", rewardMap{}), 403, "STEP_UP_REQUIRED")
		require.Zero(t, h.pub.count(path, 0, ""), "step-up must reject before the proxy")
	}
	h.stepUp(t)
	reveal := func(id int64, session string) {
		order := h.order(t, id, "admin")
		result := h.data(t, http.MethodPost, shopPath(shopAdmin, id, "/input/reveal"), "admin", rewardMap{"revision": order["revision"]})
		require.Equal(t, session, result["content"])
		require.True(t, scalar[bool](t, h.core, `SELECT EXISTS (SELECT 1 FROM payment_audit_logs WHERE order_id=$1::text AND action LIKE 'SHOP_INPUT_REVEALED_%')`, fmt.Sprint(id)))
	}
	reveal(historyID, historySession)
	reveal(droppedID, completedSession)
	fixtureOrder := func(id int64, operation string) rewardMap {
		return h.data(t, http.MethodGet, shopPath("/fixture-shop", id, "/"+operation), "admin", nil)
	}
	require.Equal(t, true, fixtureOrder(droppedID, "presentation")["can_open_shop_fulfillment"])
	require.NotEqual(t, true, fixtureOrder(retainedID, "refund-review")["can_refund"])
	complete := func(id int64, delivery string) string {
		order := h.order(t, id, "admin")
		result := h.data(t, http.MethodPost, shopPath(shopAdmin, id, "/action"), "admin", rewardMap{
			"action": "complete", "revision": order["revision"], "input_revision": order["input_revision"], "delivery_content": delivery,
		})
		require.Equal(t, "COMPLETED", result["fulfillment_status"])
		require.Equal(t, "COMPLETED", scalar[string](t, h.core, `SELECT status FROM payment_orders WHERE id=$1`, id))
		return scalar[string](t, h.core, `SELECT user_email FROM payment_orders WHERE id=$1`, id)
	}
	mail := complete(droppedID, "")
	require.True(t, scalar[bool](t, h.ext, `SELECT input_ciphertext IS NULL FROM shop_fulfillments WHERE order_id=$1`, droppedID))
	require.NotEqual(t, true, fixtureOrder(droppedID, "presentation")["can_open_shop_fulfillment"])
	accountDelivery := "fixture-account@example.invalid | fixture delivery password"
	complete(historicalPending, accountDelivery)
	require.Contains(t, h.order(t, historicalPending, "user")["delivery_content"], accountDelivery)
	waitScalar(t, h.ext, "SENT", `SELECT status FROM shop_notifications WHERE order_id=$1 AND event='complete' AND channel='email'`, droppedID)
	waitScalar(t, h.ext, "SENT", `SELECT status FROM shop_notifications WHERE order_id=$1 AND event='input_received' AND channel='feishu'`, droppedID)
	require.True(t, h.captured.match("/email", "to", mail))
	require.True(t, h.captured.match("/feishu", "text", trade))
	t.Log("extension: historical checkout replay, failed bind recovery, sync fallback, Step-Up, encrypted input, and manual completion")

	autoID := shopID(h.buy(t, day, "shop-daypass-delivery", daySelection))
	h.pay(t, autoID)
	waitScalar(t, h.ext, "SUCCEEDED", `SELECT status FROM shop_order_actions WHERE order_id=$1`, autoID)
	require.Equal(t, "COMPLETED", scalar[string](t, h.core, `SELECT status FROM payment_orders WHERE id=$1`, autoID))
	require.True(t, scalar[bool](t, h.ext, `SELECT delivery_ciphertext IS NOT NULL AND delivery_ciphertext NOT LIKE '%%sk-%%' FROM shop_fulfillments WHERE order_id=$1`, autoID))
	require.Contains(t, h.order(t, autoID, "user")["delivery_content"], fixtureDaypassKey(autoID))
	waitScalar(t, h.ext, "SENT", `SELECT status FROM shop_notifications WHERE order_id=$1 AND event='complete' AND channel='email'`, autoID)
	require.True(t, h.captured.match("/email", "html", fmt.Sprintf("/shop/orders/%d", autoID)))
	require.Equal(t, "SHOP_REFUND_REVOKE_REQUIRED", fixtureOrder(autoID, "refund-review")["reason_code"])

	fencedID := shopID(h.buy(t, day, "shop-daypass-fenced", daySelection))
	h.fence.Store(fencedID)
	h.pay(t, fencedID)
	waitScalar(t, h.ext, "REVOKED", `SELECT status FROM shop_order_actions WHERE order_id=$1`, fencedID)
	require.Equal(t, "CLOSED", scalar[string](t, h.ext, `SELECT status FROM shop_fulfillments WHERE order_id=$1`, fencedID))
	require.Equal(t, "PAID", scalar[string](t, h.core, `SELECT status FROM payment_orders WHERE id=$1`, fencedID))
	require.Equal(t, "FINANCIAL_FENCE", scalar[string](t, h.ext, `SELECT compensation_reason FROM shop_order_actions WHERE order_id=$1`, fencedID))
	require.Equal(t, 1, h.internal.count(shopPath(shopCore, fencedID, "/complete"), 409, "SHOP_FINANCIAL_REVIEW"))
	_, revoked := h.revoked.Load(fencedID)
	require.True(t, revoked)
	require.True(t, scalar[bool](t, h.core, `SELECT EXISTS (SELECT 1 FROM payment_audit_logs WHERE order_id=$1::text AND action='SHOP_ACTION_REVOKED')`, fmt.Sprint(fencedID)))
	require.Equal(t, "SHOP_REFUND_MANUAL_ONLY", fixtureOrder(fencedID, "refund-review")["reason_code"])
	// Observe the design's Feishu alert separately from unrelated payment/input notifications.
	// The current successful revocation path only writes the Core audit.
	t.Logf("Daypass successful revocation: action_review Feishu rows=%d", scalar[int64](t, h.ext,
		`SELECT count(*) FROM shop_notifications WHERE order_id=$1 AND event='action_review' AND channel='feishu'`, fencedID))
	t.Log("Daypass: success and real receiver revoke after Core 409 financial fence")

	stopExt()
	require.Equal(t, "SHOP_REFUND_REVOKE_REQUIRED", fixtureOrder(autoID, "refund-review")["reason_code"])
	require.NotEqual(t, true, fixtureOrder(retainedID, "presentation")["can_open_shop_fulfillment"])
	stopCore()
	stopCore = h.startCore(t, "rollback-frozen")
	frozen(h.checkout(t, account, "shop-frozen-rollback", accountSelection))
	writeSQL(t, h.ext, `UPDATE ext_shop_payment_mirror SET pending_completion='{}' WHERE order_id=$1`, retainedID)
	h.migrate(t, "ext-to-core", "pending_completion", "--truncate-target")
	writeSQL(t, h.ext, `UPDATE ext_shop_payment_mirror SET pending_completion=NULL WHERE order_id=$1`, retainedID)
	beforePayment := scalar[string](t, h.core, `SELECT md5(jsonb_agg(to_jsonb(p) ORDER BY id)::text) FROM payment_orders p`)
	h.migrate(t, "ext-to-core", "", "--truncate-target")
	require.Equal(t, beforePayment, scalar[string](t, h.core, `SELECT md5(jsonb_agg(to_jsonb(p) ORDER BY id)::text) FROM payment_orders p`))
	assertShopSequences(t, h.core)
	maxProduct := scalar[int64](t, h.core, `SELECT max(id) FROM shop_products`)
	maxFulfillment := scalar[int64](t, h.core, `SELECT max(id) FROM shop_fulfillments`)
	maxPayment := scalar[int64](t, h.core, `SELECT max(id) FROM payment_orders`)
	stopCore()
	h.startCore(t, "restored-core")
	require.Contains(t, h.order(t, autoID, "user")["delivery_content"], fixtureDaypassKey(autoID))
	require.Contains(t, h.order(t, historicalPending, "user")["delivery_content"], accountDelivery)
	h.stepUp(t)
	reveal(retainedID, retainedSession)
	accountBody["name"] = "Fixture after rollback"
	newProduct := postProduct(accountBody)
	require.Greater(t, int64(newProduct["id"].(float64)), maxProduct)
	newID := shopID(h.buy(t, newProduct, "shop-after-rollback", accountSelection))
	require.Greater(t, newID, maxPayment)
	require.Greater(t, scalar[int64](t, h.core, `SELECT id FROM shop_fulfillments WHERE order_id=$1`, newID), maxFulfillment)
	t.Log("rollback: unsafe checkpoint rejected; four tables and ciphertext restored; native IDs advance")
}
