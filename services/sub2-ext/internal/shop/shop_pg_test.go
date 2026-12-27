package shop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/Turtle-Li/sub2-ext/internal/metrics"
	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

const coreSecret = "fixture-Ext-to-Core-secret-with-32-bytes"
const bridgeSecret = "fixture-Core-bridge-secret-with-32-bytes"
const webhookSecret = "fixture-Core-webhook-secret-with-32-bytes"

var fixtureKey = strings.Repeat("a1", 32)
var baseTime = time.Now().UTC().Truncate(time.Microsecond).Add(-time.Minute)

type coreFixture struct {
	mu          sync.Mutex
	orders      map[int64]coreclient.ShopOrder
	completions map[string]coreclient.ShopCompletionReceipt
	reqs        map[int64][][]byte
	failedAudit bool
	mode        map[int64]string
	noticed     map[string][]byte
	failNotice  bool
	noticeCalls map[string]int
	syncQueries []string
	frontend    string
}

func fixtureJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fixtureError(w http.ResponseWriter, status int, code string) {
	fixtureJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": code}})
}
func (f *coreFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	h := r.Header.Get
	if h("X-Sub2-Service") != "sub2-ext" || h("X-Sub2-Signature") != hmacauth.Signature(hmacauth.Canonical(r.Method, r.RequestURI, h("X-Sub2-Timestamp"), h("X-Sub2-Nonce"), "sub2-ext", "", body), coreSecret) {
		fixtureError(w, 401, "INTERNAL_AUTH_FAILED")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/internal/v1/shop/")
	if path == "orders/sync" && r.Method == "GET" {
		q := r.URL.Query()
		if q.Get("limit") != "200" {
			fixtureError(w, 400, "INVALID_REQUEST")
			return
		}
		f.syncQueries = append(f.syncQueries, r.URL.RawQuery)
		ts, _ := time.Parse(time.RFC3339Nano, q.Get("updated_after"))
		id, _ := strconv.ParseInt(q.Get("after_id"), 10, 64)
		page := coreclient.ShopPage{Orders: []coreclient.ShopOrder{}, FrontendURL: f.frontend, NextAfterID: id}
		if !ts.IsZero() {
			page.NextUpdatedAfter = &ts
		}
		for _, o := range f.orders {
			if o.UpdatedAt.After(ts) || o.UpdatedAt.Equal(ts) && o.ID > id {
				page.Orders = append(page.Orders, o)
			}
		}
		slices.SortFunc(page.Orders, func(a, b coreclient.ShopOrder) int {
			if x := a.UpdatedAt.Compare(b.UpdatedAt); x != 0 {
				return x
			}
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})
		if len(page.Orders) > 200 {
			page.Orders = page.Orders[:200]
			page.HasMore = true
		}
		if n := len(page.Orders); n > 0 {
			o := page.Orders[n-1]
			page.NextUpdatedAfter = &o.UpdatedAt
			page.NextAfterID = o.ID
		}
		fixtureJSON(w, 200, page)
		return
	}
	if strings.HasPrefix(path, "notifications/") {
		var v map[string]json.RawMessage
		if json.Unmarshal(body, &v) != nil {
			fixtureError(w, 400, "INVALID_REQUEST")
			return
		}
		var key string
		var id int64
		_ = json.Unmarshal(v["idempotency_key"], &key)
		_ = json.Unmarshal(v["order_id"], &id)
		if f.orders[id].ID == 0 || !strings.HasPrefix(key, "shop:notify:"+strings.TrimPrefix(path, "notifications/")+":") || v["recipient"] != nil || v["user_email"] != nil {
			fixtureError(w, 400, "INVALID_REQUEST")
			return
		}
		f.noticeCalls[key]++
		if previous := f.noticed[key]; previous != nil && !bytes.Equal(previous, body) {
			fixtureError(w, 409, "IDEMPOTENCY_KEY_CONFLICT")
			return
		}
		f.noticed[key] = body
		if f.failNotice {
			fixtureError(w, 503, "SHOP_NOTIFICATION_UNAVAILABLE")
			return
		}
		fixtureJSON(w, 200, map[string]bool{"sent": true})
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) != 3 {
		fixtureError(w, 404, "NOT_FOUND")
		return
	}
	id, _ := strconv.ParseInt(parts[1], 10, 64)
	o := f.orders[id]
	if o.ID == 0 {
		fixtureError(w, 404, "NOT_FOUND")
		return
	}
	switch parts[2] {
	case "state":
		fixtureJSON(w, 200, coreclient.ShopState{ShopOrder: o, FrontendURL: f.frontend})
	case "audit":
		var a coreclient.ShopAudit
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if d.Decode(&a) != nil || a.Actor == "" || a.Event == "" || a.Key == "" || strings.Contains(string(body), "fake-sensitive-value") {
			fixtureError(w, 400, "INVALID_REQUEST")
			return
		}
		if f.failedAudit {
			fixtureError(w, 503, "IDEMPOTENCY_STORE_UNAVAILABLE")
			return
		}
		fixtureJSON(w, 200, map[string]bool{"recorded": true})
	case "complete":
		f.reqs[id] = append(f.reqs[id], body)
		var a coreclient.ShopCompletion
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if d.Decode(&a) != nil || a.Actor == "" || a.Event == "" || a.Key == "" || a.CompletedAt.Before(a.ExpectedPaidAt) || strings.Contains(string(body), "sk-fixture") {
			fixtureError(w, 400, "INVALID_REQUEST")
			return
		}
		if receipt, ok := f.completions[a.Key]; ok {
			fixtureJSON(w, 200, receipt)
			return
		}
		if f.mode[id] == "already-completed" {
			fixtureError(w, 409, "SHOP_ALREADY_COMPLETED_REVIEW")
			return
		}
		if f.mode[id] == "fence" {
			fixtureError(w, 409, "SHOP_FINANCIAL_REVIEW")
			return
		}
		if f.mode[id] == "not-actionable" {
			fixtureError(w, 409, "SHOP_PAYMENT_NOT_ACTIONABLE")
			return
		}
		if o.Status != "PAID" || o.PaidAt == nil || !o.PaidAt.Equal(a.ExpectedPaidAt) {
			fixtureError(w, 409, "SHOP_PAYMENT_NOT_ACTIONABLE")
			return
		}
		receipt := coreclient.ShopCompletionReceipt{ID: id, Status: "COMPLETED", CompletedAt: a.CompletedAt}
		o.Status, o.CompletedAt, o.UpdatedAt = "COMPLETED", &a.CompletedAt, a.CompletedAt
		f.orders[id] = o
		f.completions[a.Key] = receipt
		if f.mode[id] == "closed-socket" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		if f.mode[id] == "lost-ack" {
			fixtureError(w, 503, "IDEMPOTENCY_STORE_UNAVAILABLE")
			return
		}
		fixtureJSON(w, 200, receipt)
	default:
		fixtureError(w, 404, "NOT_FOUND")
	}
}
func (f *coreFixture) put(o coreclient.ShopOrder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.orders[o.ID] = o
}
func newPGFixture(t *testing.T) (*ShopService, *coreFixture, *gin.Engine) {
	ctx := context.Background()
	db := testpg.Open(t)
	require.NoError(t, migrations.Apply(ctx, db))
	require.NoError(t, migrations.Apply(ctx, db))
	f := &coreFixture{orders: map[int64]coreclient.ShopOrder{}, completions: map[string]coreclient.ShopCompletionReceipt{}, reqs: map[int64][][]byte{}, mode: map[int64]string{}, noticed: map[string][]byte{}, noticeCalls: map[string]int{}, frontend: "https://store.fixture.test"}
	remote := httptest.NewServer(f)
	t.Cleanup(remote.Close)
	keyPath := filepath.Join(t.TempDir(), "shop.key")
	require.NoError(t, os.WriteFile(keyPath, []byte(fixtureKey+"\n"), 0600))
	c := config.Defaults()
	c.CoreBaseURL = remote.URL
	c.Outbound.Secret = coreSecret
	c.Shop.Enabled = true
	c.Shop.EncryptionKeyFile = keyPath
	client, err := coreclient.New(c)
	require.NoError(t, err)
	s, err := New(db, db, client, c.Shop, false, metrics.New(), nil)
	require.NoError(t, err)
	r := gin.New()
	s.Register(r, hmacauth.Verifier{Credentials: func() (map[string]config.Credential, error) {
		return map[string]config.Credential{config.BridgeService: {Keys: config.Keys{Secret: bridgeSecret}, Scopes: []string{ProxyScope}}, config.WebhookService: {Keys: config.Keys{Secret: webhookSecret}, Scopes: []string{WebhookScope}}}, nil
	}, Nonces: hmacauth.PGNonceStore{Pool: db}, Window: time.Minute, TTL: 2 * time.Minute})
	return s, f, r
}
func signCall(t *testing.T, r *gin.Engine, method, path, role string, uid int64, body []byte) (int, []byte) {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	service, key, actor, asserted := config.WebhookService, webhookSecret, "", ""
	if role != "" {
		service, key = config.BridgeService, bridgeSecret
		var err error
		asserted, actor, err = hmacauth.EncodeExtAssertion(assertion.ExtAssertion{V: 1, Authed: true, UserID: uid, Role: role, TotalRecharged: "0.00", UASHA256: strings.Repeat("0", 64)})
		require.NoError(t, err)
	}
	require.NoError(t, hmacauth.Sign(req, body, service, actor, asserted, key, time.Now()))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}
func request(t *testing.T, r *gin.Engine, expected int, method, path, role string, id int64, in any) []byte {
	t.Helper()
	var raw []byte
	if in != nil {
		var err error
		raw, err = json.Marshal(in)
		require.NoError(t, err)
	}
	code, body := signCall(t, r, method, path, role, id, raw)
	require.Equal(t, expected, code, string(body))
	return body
}
func unmarshal[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var out T
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}
func readData[T any](t *testing.T, raw []byte) T {
	t.Helper()
	return unmarshal[struct {
		Data T `json:"data"`
	}](t, raw).Data
}
func makeOrder(id int64, sel CheckoutSelection, price int64, at time.Time) coreclient.ShopOrder {
	return coreclient.ShopOrder{ID: id, OutTradeNo: sel.OutTradeNo, UserID: sel.UserID, UserEmail: "buyer@fixture.test", UserName: "Buyer", PaymentType: "alipay", Status: "PAID", PayAmount: float64(price) / 100, PaidAt: &at, CreatedAt: at.Add(-time.Minute), UpdatedAt: at, ExpiresAt: at.Add(time.Hour)}
}

const api = "/api/v1/shop"
const admin = "/api/v1/admin/shop"
const hook = "/ext-internal/v1/shop"

func TestMirrorQuarantineAndActionRotationPG(t *testing.T) {
	ctx := t.Context()
	s, f, _ := newPGFixture(t)
	_, err := s.db.Exec(ctx, `INSERT INTO ext_shop_checkout_intents(out_trade_no,user_id,payment_type,product_id,product_revision,price_fen,product_snapshot) VALUES('bad',7,'alipay',1,1,700,'{}')`)
	require.NoError(t, err)
	f.put(makeOrder(1, CheckoutSelection{OutTradeNo: "bad", UserID: 8}, 700, baseTime))
	f.put(makeOrder(2, CheckoutSelection{OutTradeNo: "good", UserID: 7}, 700, baseTime.Add(time.Second)))
	_, err = s.db.Exec(ctx, `CREATE FUNCTION block_quarantine() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''no storage''; END';
 CREATE TRIGGER block_quarantine BEFORE INSERT ON ext_outbox_jobs FOR EACH ROW EXECUTE FUNCTION block_quarantine()`)
	require.NoError(t, err)
	require.Error(t, s.SyncPayments(ctx))
	var cursor, quarantined, mirrored int
	require.NoError(t, s.db.QueryRow(ctx, "SELECT last_order_id FROM ext_shop_sync_state").Scan(&cursor))
	require.Zero(t, cursor)
	_, err = s.db.Exec(ctx, "DROP TRIGGER block_quarantine ON ext_outbox_jobs")
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, s.SyncPayments(ctx))
	}
	require.NoError(t, s.db.QueryRow(ctx, `SELECT last_order_id,
 (SELECT count(*) FROM ext_outbox_jobs WHERE kind='shop_mirror_review' AND status='dead_letter' AND payload->>'order_id'='1'),
 (SELECT count(*) FROM ext_shop_payment_mirror WHERE order_id=2) FROM ext_shop_sync_state`).Scan(&cursor, &quarantined, &mirrored))
	require.Equal(t, 2, cursor)
	require.Equal(t, 1, quarantined)
	require.Equal(t, 1, mirrored)
	// Missing live orders fail before any delivery attempt. Even a fourth
	// unavailable order must be reached on the next worker tick.
	s.actionsCfg.Enabled = true
	_, err = s.db.Exec(ctx, `INSERT INTO shop_order_actions(order_id,action_key,snapshot,snapshot_hash,deadline_at)
 SELECT id,'action'||id,'{}','hash',now()+interval '1 hour' FROM generate_series(10,13) id`)
	require.NoError(t, err)
	for _, want := range []int{3, 4} {
		require.Error(t, s.RecoverShopActions(ctx))
		var count int
		require.NoError(t, s.db.QueryRow(ctx, `SELECT count(*) FROM shop_order_actions WHERE error_kind='LIVE_STATE_UNAVAILABLE' AND attempts=0 AND next_attempt_at>now()`).Scan(&count))
		require.Equal(t, want, count)
	}
	_, err = s.db.Exec(ctx, "UPDATE shop_order_actions SET next_attempt_at=now()-interval '1 second',updated_at=now()-interval '31 seconds' WHERE order_id=10")
	require.NoError(t, err)
	require.Error(t, s.RecoverShopActions(ctx))
	var delay float64
	require.NoError(t, s.db.QueryRow(ctx, "SELECT extract(epoch FROM (next_attempt_at-updated_at))::float8 FROM shop_order_actions WHERE order_id=10").Scan(&delay))
	require.Equal(t, 60.0, delay)
}

func TestCheckoutMaterializationAndHistoricalReplayPG(t *testing.T) {
	s, f, r := newPGFixture(t)
	ctx := context.Background()
	p := ShopProduct{Name: "fixture account", Summary: "public description", FulfillmentMode: ShopAccountDelivery, Enabled: true, DefaultSKUID: "basic", SKUs: []ShopSKU{{ID: "basic", Price: 7, DurationValue: 1, DurationUnit: "day", Enabled: true}}}
	request(t, r, 403, "POST", admin+"/products", "user", 7, p)
	p = readData[ShopProduct](t, request(t, r, 200, "POST", admin+"/products", "admin", 9, p))
	require.Greater(t, p.ID, int64(0))
	sel := CheckoutSelection{OutTradeNo: "test-checkout-1", UserID: 7, ProductID: p.ID, ProductRevision: p.Revision, SKU: &ShopSKUSelection{ID: "basic"}}
	raw := request(t, r, 200, "POST", hook+"/checkout/prepare", "", 0, PrepareRequest{sel, "alipay"})
	require.NotContains(t, string(raw), "payment_actions")
	out := unmarshal[Checkout](t, raw)
	require.EqualValues(t, 700, out.PriceFen)
	bind := BindRequest{sel, 101}
	require.JSONEq(t, string(raw), string(request(t, r, 200, "POST", hook+"/checkout/bind", "", 0, bind)))
	require.JSONEq(t, string(raw), string(request(t, r, 200, "POST", hook+"/checkout/bind", "", 0, bind)))
	altered := sel
	altered.UserID++
	conflict := request(t, r, 409, "POST", hook+"/checkout/prepare", "", 0, PrepareRequest{altered, "alipay"})
	require.Contains(t, string(conflict), "IDEMPOTENCY_KEY_CONFLICT")
	request(t, r, 409, "POST", hook+"/checkout/bind", "", 0, BindRequest{altered, 101})
	request(t, r, 400, "POST", hook+"/checkout/prepare", "", 0, map[string]any{"out_trade_no": "missing SKU", "user_id": 7, "product_id": p.ID, "product_revision": p.Revision, "payment_type": "alipay"})
	// Materialize an order paid after a lost Bind, and recover a transaction that committed out of cursor order.
	f.put(makeOrder(101, sel, 700, baseTime))
	sel2 := sel
	sel2.OutTradeNo = "test-checkout-lost-bind"
	request(t, r, 200, "POST", hook+"/checkout/prepare", "", 0, PrepareRequest{sel2, "alipay"})
	changed := p
	changed.SKUs[0].Price = 12
	changed.Enabled = false
	changed = readData[ShopProduct](t, request(t, r, 200, "PUT", admin+"/products/"+strconv.FormatInt(p.ID, 10), "admin", 9, changed))
	require.Equal(t, p.Revision+1, changed.Revision)
	request(t, r, 404, "GET", api+"/products/"+strconv.FormatInt(p.ID, 10), "user", 7, nil)
	require.JSONEq(t, string(raw), string(request(t, r, 200, "POST", hook+"/checkout/prepare", "", 0, PrepareRequest{sel, "alipay"})))
	require.NoError(t, s.SyncPayments(ctx))
	f.put(makeOrder(102, sel2, 700, baseTime.Add(-2*time.Second)))
	require.NoError(t, s.SyncPayments(ctx))
	task, err := getFulfillment(ctx, s.db, 102, false)
	require.NoError(t, err)
	require.Equal(t, ShopQueued, task.Status)
	require.Equal(t, 2, task.Revision)
	f.mu.Lock()
	query := f.syncQueries[1]
	f.mu.Unlock()
	require.Contains(t, query, "updated_after=")
	avail := request(t, r, 200, "POST", hook+"/orders/fulfillment-availability", "", 0, map[string]any{"order_ids": []int64{101, 102, 999}})
	require.JSONEq(t, `{"available":{"101":true,"102":true,"999":false}}`, string(avail))
	// The migrated PENDING order has no intent/mirror: validate stored snapshot + authoritative Core identity.
	legacy := sel
	legacy.OutTradeNo = "legacy-pending-with-no-intent"
	o := makeOrder(103, legacy, 700, baseTime)
	o.Status, o.PaidAt = "PENDING", nil
	f.put(o)
	_, err = s.db.Exec(ctx, `INSERT INTO shop_fulfillments(order_id,user_id,product_id,product_snapshot) SELECT 103,user_id,product_id,product_snapshot FROM shop_fulfillments WHERE order_id=101`)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(request(t, r, 200, "POST", hook+"/checkout/bind", "", 0, BindRequest{legacy, 103})))
	wrong := legacy
	wrong.OutTradeNo = "wrong-trade"
	request(t, r, 409, "POST", hook+"/checkout/bind", "", 0, BindRequest{wrong, 103})
	status := readData[ShopOrderList](t, request(t, r, 200, "GET", admin+"/orders?status=QUEUED", "admin", 9, nil))
	require.Equal(t, 2, status.Total)
	o.Status = "EXPIRED"
	o.UpdatedAt = baseTime.Add(time.Second)
	f.put(o)
	require.NoError(t, s.SyncPayments(ctx))
	status = readData[ShopOrderList](t, request(t, r, 200, "GET", admin+"/orders?status=CLOSED", "admin", 9, nil))
	require.Equal(t, 1, status.Total)
}

func TestManualShopTransitionsAndNotificationPG(t *testing.T) {
	s, f, r := newPGFixture(t)
	ctx := context.Background()
	p, err := s.SaveProduct(ctx, 0, ShopProduct{Name: "session", Price: 8, Enabled: true, FulfillmentMode: ShopSessionTopup})
	require.NoError(t, err)
	sel := CheckoutSelection{OutTradeNo: "session-order", UserID: 7, ProductID: p.ID, ProductRevision: p.Revision, SKU: &ShopSKUSelection{}}
	_, err = s.Prepare(ctx, PrepareRequest{sel, "alipay"})
	require.NoError(t, err)
	_, err = s.Bind(ctx, BindRequest{sel, 201})
	require.NoError(t, err)
	f.put(makeOrder(201, sel, 800, baseTime))
	detail := readData[ShopOrderDetail](t, request(t, r, 200, "GET", api+"/orders/201", "user", 7, nil))
	require.True(t, detail.CanSubmit)
	request(t, r, 404, "GET", api+"/orders/201", "user", 8, nil)
	session := fmt.Sprintf(`{"accessToken":"%s.%s.c2ln","user":{"email":"fixture@example.test"},"test":"fake-sensitive-value"}`, base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)), base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d}`, time.Now().Add(time.Hour).Unix())))
	in := map[string]any{"content": session, "revision": detail.Revision}
	raw, err := json.Marshal(in)
	require.NoError(t, err)
	body := append(bytes.Repeat([]byte(" "), maxInputBody-len(raw)), raw...)
	code, reply := signCall(t, r, "POST", api+"/orders/201/input/check", "user", 7, body)
	require.Equal(t, 200, code, string(reply))
	code, reply = signCall(t, r, "POST", api+"/orders/201/input/check", "user", 7, append([]byte(" "), body...))
	require.Equal(t, 400, code, string(reply))
	code, reply = signCall(t, r, "POST", api+"/orders/201/input", "user", 7, body)
	require.Equal(t, 200, code, string(reply))
	detail = readData[ShopOrderDetail](t, reply)
	require.NotContains(t, string(reply), "fake-sensitive-value")
	require.Equal(t, ShopQueued, detail.FulfillmentStatus)
	f.mu.Lock()
	f.failedAudit = true
	f.mu.Unlock()
	raw = request(t, r, 503, "POST", admin+"/orders/201/input/reveal", "admin", 9, map[string]int{"revision": detail.Revision})
	require.NotContains(t, string(raw), "fake-sensitive-value")
	f.mu.Lock()
	f.failedAudit = false
	f.mu.Unlock()
	raw = request(t, r, 200, "POST", admin+"/orders/201/input/reveal", "admin", 9, map[string]int{"revision": detail.Revision})
	require.Contains(t, string(raw), "fake-sensitive-value")
	do := func(action, note string) ShopOrderDetail {
		return readData[ShopOrderDetail](t, request(t, r, 200, "POST", admin+"/orders/201/action", "admin", 9, ShopActionInput{Action: action, Revision: detail.Revision, InputRevision: detail.InputRevision, Note: note}))
	}
	detail = do("start", "")
	require.Equal(t, ShopProcessing, detail.FulfillmentStatus)
	detail = do("request_input", "try again <here>")
	require.Equal(t, ShopNeedsInput, detail.FulfillmentStatus)
	f.mu.Lock()
	f.failNotice = true
	f.mu.Unlock()
	require.Error(t, s.RecoverNotifications(ctx))
	f.mu.Lock()
	f.failNotice = false
	f.frontend = "https://changed.fixture.test"
	f.mu.Unlock()
	request(t, r, 200, "POST", admin+"/orders/201/notifications/retry", "admin", 9, map[string]string{"channel": "email"})
	require.NoError(t, s.RecoverNotifications(ctx))
	f.mu.Lock()
	foundEmailReplay := false
	for key, n := range f.noticeCalls {
		if strings.Contains(key, ":email:") && n == 2 {
			foundEmailReplay = true
			require.Contains(t, string(f.noticed[key]), "store.fixture.test")
		}
	}
	f.mu.Unlock()
	require.True(t, foundEmailReplay)
	in["revision"] = detail.Revision
	detail = readData[ShopOrderDetail](t, request(t, r, 200, "POST", api+"/orders/201/input", "user", 7, in))
	require.Equal(t, ShopQueued, detail.FulfillmentStatus)
	f.mu.Lock()
	f.mode[201] = "lost-ack"
	f.mu.Unlock()
	request(t, r, 503, "POST", admin+"/orders/201/action", "admin", 9, ShopActionInput{Action: "complete", Revision: detail.Revision, InputRevision: detail.InputRevision})
	stored, err := getFulfillment(ctx, s.db, 201, false)
	require.NoError(t, err)
	require.Equal(t, ShopQueued, stored.Status)
	require.NoError(t, s.recoverManualCompletions(ctx))
	detail = readData[ShopOrderDetail](t, request(t, r, 200, "GET", api+"/orders/201", "user", 7, nil))
	require.Equal(t, ShopCompleted, detail.FulfillmentStatus)
	require.Equal(t, "COMPLETED", detail.PaymentStatus)
	require.NoError(t, s.RecoverNotifications(ctx))
	f.mu.Lock()
	require.Len(t, f.reqs[201], 2)
	require.Equal(t, f.reqs[201][0], f.reqs[201][1])
	require.GreaterOrEqual(t, len(f.noticed), 3)
	f.mu.Unlock()
}

func TestNativeDaypassActionsAndRefundFencePG(t *testing.T) {
	s, f, r := newPGFixture(t)
	ctx := context.Background()
	bearer := strings.Repeat("a1", 32)
	path := filepath.Join(t.TempDir(), "daypass.bearer")
	require.NoError(t, os.WriteFile(path, []byte(bearer), 0600))
	var receiverMu sync.Mutex
	provision, revokes := map[int64]int{}, map[int64]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receiverMu.Lock()
		defer receiverMu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+bearer {
			fixtureError(w, 403, "bad_bearer")
			return
		}
		ok := func(data any) { fixtureJSON(w, 200, map[string]any{"success": true, "data": data}) }
		switch r.URL.Path {
		case "/api/daypass/automation/ready":
			ok(map[string]any{"concurrencies": []int{2, 3}, "duration_days": []int{1, 7}, "sku_versions": []int{2, 3, 4}, "instance": shopDaypassInstance, "product_id": 1, "status": "ready"})
		case "/api/daypass/automation/cards":
			var q shopDaypassCardQuery
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.UserID != 7 {
				fixtureError(w, 400, "bad_card")
				return
			}
			now := time.Now().Unix()
			cards := []shopDaypassCardEntry{}
			if q.IncludeBound || q.CardID == 1 {
				cards = append(cards, shopDaypassCardEntry{ShopDaypassCard: ShopDaypassCard{CardID: 1, KeySuffix: "Ab13", LastDays: 1, ExpiresAt: now + 7200, Status: "active"}, LastOrderID: 1})
			}
			ok(shopDaypassCardList{Instance: shopDaypassInstance, ProductID: 1, UserID: 7, ServerTime: now, Cards: cards})
		case "/api/daypass/automation/provision", "/api/daypass/automation/revoke":
			var b shopDaypassBinding
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.SKUVersion != 4 || b.Sub2UserID != 7 || b.ProductID != 1 || b.DurationSeconds != 86400 || b.Concurrency != 2 || b.Instance != shopDaypassInstance {
				fixtureError(w, 400, "bad_binding")
				return
			}
			card := b.CardID
			if b.CardAction == "new" {
				card = b.OrderID
			}
			g := shopDaypassGrant{Instance: b.Instance, OrderID: b.OrderID, ProductID: b.ProductID, PaidAt: b.PaidAt, StartsAt: b.PaidAt, ExpiresAt: b.PaidAt + int64(b.DurationSeconds), Status: "active", Key: "sk-fixture-" + strings.Repeat("a", 32), TokenID: int(b.OrderID) + 5000, SKUVersion: 4, Sub2UserID: b.Sub2UserID, CardID: card}
			if strings.HasSuffix(r.URL.Path, "/provision") {
				provision[b.OrderID]++
			} else {
				revokes[b.OrderID]++
				g.Status, g.Key = "revoked", ""
				var actionStatus, reason, receipt string
				err := s.db.QueryRow(r.Context(), `SELECT status,compensation_reason,receipt_ref FROM shop_order_actions WHERE order_id=$1`, b.OrderID).Scan(&actionStatus, &reason, &receipt)
				if err != nil || actionStatus != "COMPENSATING" || (reason == "FINANCIAL_FENCE" && receipt != strconv.Itoa(g.TokenID)) {
					fixtureError(w, 409, "bad_compensation")
					return
				}
			}
			ok(g)
		default:
			fixtureError(w, 404, "not_found")
		}
	}))
	defer receiver.Close()
	integration := shopaction.Integration{ID: "fixture-daypass", Version: 1, Adapter: shopaction.Native, Endpoint: "http://100.64.0.10:9000", Enabled: true}
	s.actionsCfg = config.ShopActionsConfig{Enabled: true, Integrations: []shopaction.Integration{integration}}
	s.daypassCfg = config.ShopDaypassConfig{Enabled: true, ProductID: 1, BearerFile: path, WeeklyEnabled: true}
	client := s.newShopDaypassGateway(integration.Endpoint).(*shopDaypassClient)
	client.client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", receiver.Listener.Addr().String())
	}}
	defer client.client.CloseIdleConnections()
	s.daypass = client
	p, err := s.SaveProduct(ctx, 0, ShopProduct{Name: "Daypass", Enabled: true, FulfillmentMode: ShopAccountDelivery, DefaultSKUID: "d1", SKUs: []ShopSKU{{ID: "d1", Price: 7, DurationValue: 1, DurationUnit: "day", Enabled: true, Concurrency: 2}}, PaymentActions: []shopaction.Binding{{Adapter: shopaction.Native, IntegrationRef: integration.ID, IntegrationVersion: 1}}})
	require.NoError(t, err)
	require.EqualValues(t, 1, p.ID)
	cards := readData[ShopDaypassCards](t, request(t, r, 200, "GET", api+"/products/1/daypass-cards", "user", 7, nil))
	require.Len(t, cards.Cards, 1)
	require.Equal(t, "Ab13", cards.Cards[0].KeySuffix)
	for _, tc := range []struct {
		id      int64
		failure string
		final   string
	}{{301, "", shopaction.Succeeded}, {302, "fence", shopaction.Revoked}, {303, "closed-socket", shopaction.Succeeded}, {304, "not-actionable", shopaction.Revoked}, {305, "lost-ack", shopaction.Succeeded}, {306, "expired-receipt", shopaction.Review}, {307, "already-completed", shopaction.Review}} {
		t.Run(strconv.FormatInt(tc.id, 10), func(t *testing.T) {
			daypass := &shopaction.DaypassCardSelection{Action: "new"}
			if tc.id == 301 {
				daypass = &shopaction.DaypassCardSelection{Action: "renew", CardID: 1}
			}
			sel := CheckoutSelection{OutTradeNo: fmt.Sprintf("native-%d", tc.id), UserID: 7, ProductID: p.ID, ProductRevision: p.Revision, SKU: &ShopSKUSelection{ID: "d1"}, Daypass: daypass}
			out := request(t, r, 200, "POST", hook+"/checkout/prepare", "", 0, PrepareRequest{sel, "alipay"})
			require.NotContains(t, string(out), "payment_actions")
			if tc.id == 301 {
				request(t, r, 409, "POST", hook+"/checkout/bind", "", 0, BindRequest{sel, 1})
			}
			request(t, r, 200, "POST", hook+"/checkout/bind", "", 0, BindRequest{sel, tc.id})
			f.put(makeOrder(tc.id, sel, 700, time.Now().UTC().Truncate(time.Microsecond)))
			f.mu.Lock()
			f.mode[tc.id] = tc.failure
			if tc.failure == "expired-receipt" {
				f.mode[tc.id] = "lost-ack"
			}
			f.mu.Unlock()
			require.NoError(t, s.SyncPayments(ctx))
			endpoint := fmt.Sprintf("%s/orders/%d/refund-review", hook, tc.id)
			require.JSONEq(t, `{"revoke_required":true}`, string(request(t, r, 200, "GET", endpoint, "", 0, nil)))
			aval, err := s.FulfillmentAvailability(ctx, []int64{tc.id})
			require.NoError(t, err)
			require.False(t, aval[tc.id])
			err = s.RecoverShopActions(ctx)
			if tc.failure == "closed-socket" || tc.failure == "lost-ack" || tc.failure == "expired-receipt" {
				require.Error(t, err)
				stage, e := getPending(ctx, s.db, tc.id)
				require.NoError(t, e)
				require.NotNil(t, stage)
				if tc.failure == "expired-receipt" {
					f.mu.Lock()
					delete(f.completions, stage.Request.Key)
					f.mode[tc.id] = ""
					f.mu.Unlock()
				}
				receiverMu.Lock()
				count := revokes[tc.id]
				receiverMu.Unlock()
				require.Zero(t, count)
				_, err = s.db.Exec(ctx, `UPDATE shop_order_actions SET lease_until=now()-interval '1 second' WHERE order_id=$1`, tc.id)
				require.NoError(t, err)
				require.NoError(t, s.RecoverShopActions(ctx))
				f.mu.Lock()
				require.Len(t, f.reqs[tc.id], 2)
				require.Equal(t, f.reqs[tc.id][0], f.reqs[tc.id][1])
				f.mu.Unlock()
			} else {
				require.NoError(t, err)
			}
			a, err := getAction(ctx, s.db, tc.id, false)
			require.NoError(t, err)
			require.Equal(t, tc.final, a.Status)
			receiverMu.Lock()
			made, revoked := provision[tc.id], revokes[tc.id]
			receiverMu.Unlock()
			require.Equal(t, 1, made)
			if tc.final == shopaction.Review {
				require.Zero(t, revoked)
				stage, e := getPending(ctx, s.db, tc.id)
				require.NoError(t, e)
				require.NotNil(t, stage)
				require.True(t, stage.Review)
				require.NotEmpty(t, stage.Ciphertext)
				require.NoError(t, s.RecoverShopActions(ctx))
			} else if tc.final == shopaction.Succeeded {
				require.Zero(t, revoked)
				d := request(t, r, 200, "GET", fmt.Sprintf("%s/orders/%d", api, tc.id), "user", 7, nil)
				require.Contains(t, string(d), "sk-fixture-")
				require.NotContains(t, string(d), "100.64.0.10")
			} else {
				require.Equal(t, 1, revoked)
				require.Equal(t, "FINANCIAL_FENCE", a.CompensationReason)
				require.JSONEq(t, `{"revoke_required":false}`, string(request(t, r, 200, "GET", endpoint, "", 0, nil)))
			}
		})
	}
	// Admin can explicitly revoke a successful grant; buyer/admin views diverge.
	d := readData[ShopOrderDetail](t, request(t, r, 200, "GET", admin+"/orders/301", "admin", 9, nil))
	require.True(t, d.Automation.CanRevoke)
	request(t, r, 200, "POST", admin+"/orders/301/automation", "admin", 9, ShopAutomationInput{Action: "revoke", ClaimRevision: d.Automation.ClaimRevision})
	require.NoError(t, s.RecoverShopActions(ctx))
	require.JSONEq(t, `{"revoke_required":false}`, string(request(t, r, 200, "GET", hook+"/orders/301/refund-review", "", 0, nil)))
}

func TestShopMigrationConstraintsAndCoreCipher(t *testing.T) {
	s, _, _ := newPGFixture(t)
	ctx := context.Background()
	var version int
	require.NoError(t, s.db.QueryRow(ctx, `SELECT current_setting('server_version_num')::int`).Scan(&version))
	require.Equal(t, 18, version/10000)
	var checksumCount int
	require.NoError(t, s.db.QueryRow(ctx, `SELECT count(*) FROM ext_schema_migrations WHERE name='004_shop.sql' AND length(sha256)=64`).Scan(&checksumCount))
	require.Equal(t, 1, checksumCount)
	var keys int
	require.NoError(t, s.db.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE connamespace=current_schema()::regnamespace AND contype='f' AND conrelid IN ('shop_fulfillments'::regclass,'shop_notifications'::regclass,'shop_order_actions'::regclass) AND confrelid='shop_products'::regclass`).Scan(&keys))
	require.Equal(t, 1, keys)
	_, err := s.db.Exec(ctx, `INSERT INTO shop_products(name,fulfillment_mode) VALUES('fixture','account_delivery'); INSERT INTO shop_fulfillments(order_id,user_id,product_id,product_snapshot) VALUES(1,111,1,'{}'); INSERT INTO shop_notifications(order_id,event,revision,channel) VALUES(1,'action_review',1,'email'); INSERT INTO shop_order_actions(order_id,action_key,snapshot,snapshot_hash,deadline_at) VALUES(1,'key','{}','hash',now())`)
	require.NoError(t, err)
	cases := []struct{ code, statement string }{
		{"23514", `UPDATE shop_products SET enabled=true`}, {"23514", `UPDATE shop_products SET duration_value=3651`}, {"23514", `UPDATE shop_products SET duration_unit='week'`}, {"23514", `UPDATE shop_products SET fulfillment_mode='auto'`}, {"23514", `UPDATE shop_products SET input_format='any'`}, {"23514", `UPDATE shop_products SET price_fen=100000001`}, {"23514", `UPDATE shop_products SET revision=0`},
		{"23514", `UPDATE shop_fulfillments SET status='unknown'`}, {"23514", `UPDATE shop_fulfillments SET status='COMPLETED'`}, {"23514", `UPDATE shop_fulfillments SET status='COMPLETED',completed_at=now(),input_ciphertext='x'`}, {"23514", `UPDATE shop_fulfillments SET revision=0`}, {"23514", `UPDATE shop_fulfillments SET input_revision=-1`}, {"23503", `UPDATE shop_fulfillments SET product_id=999`}, {"23505", `INSERT INTO shop_fulfillments(order_id,user_id,product_id,product_snapshot) VALUES(1,111,1,'{}')`},
		{"23514", `UPDATE shop_notifications SET event='unknown'`}, {"23514", `UPDATE shop_notifications SET channel='unknown'`}, {"23514", `UPDATE shop_notifications SET status='unknown'`}, {"23514", `UPDATE shop_notifications SET attempts=-1`}, {"23505", `INSERT INTO shop_notifications(order_id,event,revision,channel) VALUES(1,'action_review',1,'email')`},
		{"23514", `UPDATE shop_order_actions SET status='unknown'`}, {"23514", `UPDATE shop_order_actions SET result_kind='unknown'`}, {"23514", `UPDATE shop_order_actions SET attempts=-1`}, {"23514", `UPDATE shop_order_actions SET claim_revision=-1`}, {"23505", `INSERT INTO shop_order_actions(order_id,action_key,snapshot,snapshot_hash,deadline_at) VALUES(1,'other','{}','hash',now())`}, {"23505", `INSERT INTO shop_order_actions(order_id,action_key,snapshot,snapshot_hash,deadline_at) VALUES(2,'key','{}','hash',now())`},
	}
	for _, tc := range cases {
		_, err := s.db.Exec(ctx, tc.statement)
		var pg *pgconn.PgError
		require.ErrorAs(t, err, &pg, tc.statement)
		require.Equal(t, tc.code, pg.Code, tc.statement)
	}
	// Reconstruct the Core AESEncryptor byte layout independently from the Ext type.
	key := bytes.Repeat([]byte{0xa1}, 32)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	coreGCM, err := cipher.NewGCM(block)
	require.NoError(t, err)
	plain := []byte(`{"order_id":77,"purpose":"input","version":3,"content":"跨端内容"}`)
	nonce := bytes.Repeat([]byte{0x5c}, coreGCM.NonceSize())
	legacy := base64.StdEncoding.EncodeToString(coreGCM.Seal(nonce, nonce, plain, nil))
	content, err := s.decrypt(77, "input", 3, legacy)
	require.NoError(t, err)
	require.Equal(t, "跨端内容", content)
	ext, err := s.encrypt(77, "input", 3, content)
	require.NoError(t, err)
	raw, err := base64.StdEncoding.DecodeString(ext)
	require.NoError(t, err)
	decoded, err := coreGCM.Open(nil, raw[:coreGCM.NonceSize()], raw[coreGCM.NonceSize():], nil)
	require.NoError(t, err)
	require.Equal(t, plain, decoded)
	_, err = s.decrypt(78, "input", 3, ext)
	require.Error(t, err)
	_, err = s.decrypt(77, "delivery", 3, ext)
	require.Error(t, err)
	_, err = s.decrypt(77, "input", 2, ext)
	require.Error(t, err)
}

func TestShopNotifyWakesSingletonPaymentSyncPG(t *testing.T) {
	s, f, r := newPGFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.cfg.SyncIntervalSec = 3600
	s.cfg.NotificationIntervalSec = 3600
	s.cfg.ActionIntervalSec = 3600
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	require.Eventually(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.syncQueries) == 1 }, 3*time.Second, 10*time.Millisecond)
	p, err := s.SaveProduct(ctx, 0, ShopProduct{Name: "notify", Price: 2, Enabled: true, FulfillmentMode: ShopAccountDelivery})
	require.NoError(t, err)
	sel := CheckoutSelection{OutTradeNo: "notify-only-order", UserID: 7, ProductID: p.ID, ProductRevision: p.Revision, SKU: &ShopSKUSelection{}}
	_, err = s.Prepare(ctx, PrepareRequest{sel, "alipay"})
	require.NoError(t, err)
	f.put(makeOrder(444, sel, 200, time.Now().UTC().Truncate(time.Microsecond)))
	require.Contains(t, string(request(t, r, 401, "POST", hook+"/orders/notify", "user", 7, map[string]int{"order_id": 444})), "INTERNAL_AUTH_INVALID")
	request(t, r, 202, "POST", hook+"/orders/notify", "", 0, map[string]int{"order_id": 444})
	require.Eventually(t, func() bool {
		task, err := getFulfillment(ctx, s.db, 444, false)
		return err == nil && task.Status == ShopQueued
	}, 3*time.Second, 10*time.Millisecond)
	f.mu.Lock()
	require.Len(t, f.syncQueries, 1)
	f.mu.Unlock()
	metric := httptest.NewRecorder()
	s.meters.ServeHTTP(metric, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, metric.Body.String(), `ext_shop_worker_cycles_total{worker="sync",result="ok"}`)
}
