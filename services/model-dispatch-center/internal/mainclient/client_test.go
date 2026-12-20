package mainclient_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func TestSignedLeaseMigrationAndWriteFence(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var mu sync.Mutex
	site := "prod"
	enabled, acquire := true, true
	nonces := map[string]bool{}
	writes, leases := 0, 0
	since := ""
	const secret = "fake secret"
	const key = "adm_sc_fake"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		nonce := r.Header.Get("X-Dispatch-Nonce")
		ts := r.Header.Get("X-Dispatch-Timestamp")
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%x", r.Method, r.RequestURI, ts, nonce, sha256.Sum256(b))
		if r.Header.Get("x-api-key") != key ||
			len(nonce) != 32 ||
			nonces[nonce] ||
			len(ts) != 10 ||
			fmt.Sprintf("%x", mac.Sum(nil)) != r.Header.Get("X-Dispatch-Signature") {
			t.Error("wire signature or nonce mismatch")
		}
		nonces[nonce] = true
		var data any
		switch r.URL.Path {
		case "/api/v1/admin/dispatch/identity":
			data = mainclient.Identity{Site: site, Writes: enabled, Revision: "v/1+A", Pointer: 1}
		case "/api/v1/admin/dispatch/catalog":
			since = r.URL.Query().Get("since")
			data = plugin.MainCatalog{Site: site, Revision: "v/1+A", Pointer: 1}
		case "/api/v1/admin/dispatch/lease":
			leases++
			var req map[string]any
			json.Unmarshal(b, &req)
			if req["lease_key"] != "dispatch_leader" || req["ttl_seconds"] != float64(30) {
				t.Error("lease")
			}
			data = map[string]any{"acquired": acquire, "holder_id": req["holder_id"], "expires_at": time.Now().Add(time.Minute), "lease_key": "dispatch_leader", "fencing_token": 3}
		case "/api/v1/admin/dispatch/upstream-models":
			data = map[string]string{"domain": "llm", "account_ref": r.URL.Query().Get("account_ref")}
		case "/api/v1/admin/dispatch/plan":
			data = plugin.Plan{ID: "plan_ro", Site: site, Domain: "video.cc", Dry: true}
		case "/api/v1/admin/dispatch/probes":
			writes++
			data = map[string]string{"probe_id": "q"}
		default:
			writes++
			data = map[string]bool{"applied": true}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "code": 0})
	}))
	defer server.Close()
	c := mainclient.New(server.URL, key, secret, "", 30*time.Second, db)
	ctx := t.Context()
	probe := mainclient.Probe{Kind: "zero_cost_quote", Budget: "0", Key: "probe_1"}
	if _, e = c.RunProbe(ctx, probe); e == nil {
		t.Fatal("probe without lease")
	}
	if e = c.Sync(ctx); e != nil || !c.Ready() {
		t.Fatal(e)
	}
	if e = c.Sync(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = c.GetUpstreamModels(ctx, "llm", "a /+b"); e != nil {
		t.Fatal(e)
	}
	if _, e = c.RunProbe(ctx, probe); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	acquire = false
	mu.Unlock()
	if c.Sync(ctx) == nil || c.Ready() {
		t.Fatal("lost election")
	}
	if _, e = c.RunProbe(ctx, probe); e == nil {
		t.Fatal("lost lease")
	}
	mu.Lock()
	enabled = false
	acquire = true
	mu.Unlock()
	if c.Sync(ctx) == nil || c.Ready() || !c.LeaseReady() {
		t.Fatal("read only should hold lease for Plan while pausing writes")
	}
	if _, e = c.Plan(ctx, plugin.PlanPath, []byte(`{"proposal_id":"p1"}`)); e != nil {
		t.Fatalf("read-only Plan should stay allowed when writes_enabled=false: %v", e)
	}
	if _, e = c.RunProbe(ctx, mainclient.Probe{Kind: "zero_cost_quote", Key: "probe_ro"}); e == nil {
		t.Fatal("probes must stay blocked when writes_enabled=false")
	}
	mu.Lock()
	enabled = true
	mu.Unlock()
	if e = c.Sync(ctx); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	if since != "v/1+A" || leases != 5 {
		t.Error(since, leases)
	}
	site = "staging"
	mu.Unlock()
	p := plugin.Proposal{Domain: "video.cc", ID: "p"}
	v := plugin.Plan{Site: "prod", Domain: p.Domain, Revisions: json.RawMessage(`{"registry_revision_id":"v/1+A","pointer_version":1,"group_pricing_revisions":{}}`), Expires: time.Now().Add(time.Hour)}
	if _, e = c.Apply(ctx, p, v, &plugin.Approval{}); e == nil {
		t.Fatal("identity drift")
	}
	mu.Lock()
	site = "prod"
	mu.Unlock()
	if e = c.Sync(ctx); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	site = "old"
	mu.Unlock()
	if c.Rollback(ctx, "p", mainclient.Result{Old: "v", New: "r", Publication: "r", Pointer: 2}, "test") == nil {
		t.Fatal("rollback drift")
	}
	mu.Lock()
	defer mu.Unlock()
	if writes != 1 {
		t.Fatal(writes)
	}
}
