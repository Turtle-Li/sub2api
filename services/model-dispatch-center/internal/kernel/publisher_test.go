package kernel

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

func TestPublish(t *testing.T) {
	for _, scenario := range []string{"verified", "rolled_back", "expired", "denied_l1", "auto", "bad_factor", "delist"} {
		t.Run(scenario, func(t *testing.T) {
			db := database(t)
			ctx := t.Context()
			var applied, rolled, cards atomic.Int32
			const model = "seedance-2.5"
			const sku = "cc-sd2.5-720"
			var revision = `{"registry_revision_id":"r1","pointer_version":1,"group_pricing_revisions":{"50:seedance-2.5":1}}`
			m := videocc.Spec{ID: model, Family: "seedance", Adapter: "cc_seedance_v1", Mode: "per_second", Status: "active", Res: []string{"720p"}, Min: 5, Max: 30}
			x := videocc.SKU{ID: sku, Model: model, Unit: "second", Cost: "0.20", Material: "all", Res: "720p", Min: 5, Max: 30, Status: "active"}
			catalog := func(after bool) plugin.MainCatalog {
				if scenario == "delist" {
					current := m
					next := m
					next.ID = "seedance-2.6"
					g := videocc.Group{ID: 50, Managed: true, Revision: 1, Allow: []string{model}}
					if after {
						at := time.Now().UTC()
						until := at.AddDate(0, 0, 14)
						current.Status, current.DelistedAt, current.PlazaNoticeUntil, current.ReplacementModel = "delisted", &at, &until, next.ID
						g.Allow, g.Revision = nil, 2
					}
					return plugin.MainCatalog{Site: "site", Revision: fmt.Sprintf("r%d", g.Revision), Pointer: g.Revision, Registry: plugin.JSON(videocc.Registry{Models: []videocc.Spec{current, next}, SKUs: []videocc.SKU{x}}), Groups: plugin.JSON([]videocc.Group{g})}
				}
				rev := "r1"
				ptr := int64(1)
				price := json.Number("0.36")
				item := x
				if after {
					rev = "r2"
					ptr = 2
					item.Cost = "0.22"
					if scenario != "rolled_back" {
						price = "0.40"
					}
				}
				return plugin.MainCatalog{Site: "site", Revision: rev, Pointer: ptr, Registry: plugin.JSON(videocc.Registry{Models: []videocc.Spec{m}, SKUs: []videocc.SKU{item}}), Groups: plugin.JSON([]videocc.Group{{ID: 50, Managed: true, Allow: []string{model}, Factor: "1", Cards: []videocc.Card{{Model: model, Owner: "dispatch", Currency: "CNY", Mode: "per_second", Revision: ptr, Tiers: map[string]json.Number{"720p": price}}}}})}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var data any
				switch r.URL.Path {
				case "/api/v1/admin/dispatch/identity":
					data = mainclient.Identity{Site: "site", Writes: true, L1: scenario != "delist", Revision: "r1", Pointer: 1}
				case "/api/v1/admin/dispatch/lease":
					var req map[string]any
					json.NewDecoder(r.Body).Decode(&req)
					data = map[string]any{"acquired": true, "holder_id": req["holder_id"], "lease_key": "dispatch_leader", "fencing_token": 7, "expires_at": time.Now().Add(time.Minute)}
				case "/api/v1/admin/dispatch/catalog":
					data = catalog(applied.Load() > 0)
				case "/api/v1/admin/dispatch/capabilities":
					data = map[string]any{"video_cc": map[string]any{"protocol_adapters": []string{m.Adapter}}}
				case "/api/v1/admin/dispatch/plan":
					var req map[string]any
					json.NewDecoder(r.Body).Decode(&req)
					if req["domain"] != "video.cc" ||
						req["video_payload"] == nil ||
						req["llm_payload"] != nil ||
						(req["requested_mode"] == "l1") != (scenario == "auto" ||
							scenario == "denied_l1") {
						t.Error("plan contract")
					}
					factor := json.Number("0.85")
					if scenario == "delist" {
						if req["action"] != "delist_model" || req["requested_mode"] != "l2" {
							t.Error("invalid delist request")
						}
						data = map[string]any{"plan_id": "plan", "plan_hash": "hash", "site_instance_id": "site", "domain": "video.cc", "expires_at": time.Now().Add(time.Minute), "revisions": json.RawMessage(revision), "effective_risk_level": "L2", "l1_eligible": false, "capability_gate": map[string]bool{"ok": true}, "dry_run_ok": true}
						break
					}
					if scenario == "bad_factor" {
						factor = "0.5"
					}
					data = map[string]any{"plan_id": "plan", "plan_hash": "hash", "site_instance_id": "site", "domain": "video.cc", "expires_at": time.Now().Add(8 * time.Hour), "revisions": json.RawMessage(revision), "effective_risk_level": "L1", "l1_eligible": scenario != "denied_l1", "capability_gate": map[string]bool{"ok": true}, "dry_run_ok": true, "min_effective_factor": factor, "margin_summary": map[string]any{"primary_checks": []any{map[string]bool{"ok": true}}, "fallback_windows": []any{}}}
				case "/api/v1/admin/dispatch/apply":
					var req map[string]any
					json.NewDecoder(r.Body).Decode(&req)
					wantMode := "l2_approved"
					if scenario == "auto" {
						wantMode = "l1"
					} else if scenario == "delist" {
						wantMode = "auto_unavailable"
					}
					if req["execution_mode"] != wantMode ||
						req["expected_revisions"] == nil ||
						req["plan_hash"] != "hash" ||
						req["video_payload"] == nil ||
						scenario != "auto" && req["approval_ref"] == nil {
						t.Error("apply contract")
					}
					applied.Add(1)
					data = mainclient.Result{Applied: true, Publication: "r2", New: "r2", Old: "r1", Pointer: 2, Verified: true, Revisions: map[string]int64{"50:" + model: 2}}
				case "/api/v1/admin/dispatch/rollback":
					var req map[string]any
					json.NewDecoder(r.Body).Decode(&req)
					if req["target_registry_revision_id"] != "r1" || req["source_publication_id"] != "r2" || req["expected_current_revision_id"] != "r2" || req["mode"] != "compensate_publication" || req["expected_current_pointer_version"] != float64(2) || req["fencing_token"] != float64(7) || req["holder_id"] == nil {
						t.Error("wrong rollback")
					}
					rolled.Add(1)
					data = mainclient.Result{Applied: true, Verified: true, New: "r1", Pointer: 3}
				case "/hook":
					var msg map[string]any
					json.NewDecoder(r.Body).Decode(&msg)
					if msg["msg_type"] == "interactive" {
						cards.Add(1)
						fields := []string{`"schema":"2.0"`, `"tag":"table"`, "720p", "¥0.36/秒", "¥0.40/秒", "¥0.20", "¥0.22/秒", "毛利底线", "plan_hash", "revisions", "有效至"}
						if scenario == "delist" {
							fields = []string{`"schema":"2.0"`, "模型下架审批", model, "seedance-2.6", "14 天", "白名单", "历史任务", "plan_hash", "revisions"}
							if strings.Contains(string(plugin.JSON(msg)), "主渠道") {
								t.Error("irrelevant pricing checks")
							}
						}
						for _, field := range fields {
							if !strings.Contains(string(plugin.JSON(msg)), field) {
								t.Error(field)
							}
						}
					}
					data = true
				default:
					t.Error(r.URL.Path)
				}
				json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
			}))
			defer server.Close()
			mc := mainclient.New(server.URL, "adm_sc_test", "test", "site", 30*time.Second, db)
			if e := mc.Sync(ctx); e != nil {
				t.Fatal(e)
			}
			src := &videocc.Plugin{Main: mc}
			c := catalog(false)
			raw := []byte(`{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":0.22},{"enable_groups":["default"],"model_name":"garbage","model_price":1}]}`)
			if scenario == "delist" {
				raw = []byte(`{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.6-720","model_price":0.29}]}`)
			}
			obs, e := src.Normalize(plugin.UpstreamSnapshot{Catalog: c, Raw: raw})
			if scenario == "delist" {
				if e != nil || len(obs) != 2 || !obs[1].Missing {
					t.Fatal(e, obs)
				}
				obs = obs[1:]
			}
			if e != nil || len(obs) != 1 {
				t.Fatal(e, obs)
			}
			ps, e := src.Propose(ctx, obs, c)
			if e != nil || len(ps) != 1 {
				t.Fatal(e, ps)
			}
			fs := &feishu.Service{HTTP: server.Client(), URL: server.URL + "/hook", Secret: "sign", Token: "token", Allowed: map[string]bool{"ou_me": true}}
			k := Kernel{DB: db, Main: mc, Sources: map[string]plugin.Source{"video.cc": src}, Notify: fs, Mode: "l2"}
			fs.Decide = k.Decide
			if scenario == "auto" || scenario == "denied_l1" {
				k.Mode = "l1"
				if _, e := Reconcile(db, Sample{"ok", "video.cc", "m", "1", "1"}); e != nil {
					t.Fatal(e)
				}
				if e = db.ObserveL2(time.Now().Add(-15 * 24 * time.Hour)); e != nil {
					t.Fatal(e)
				}
			}
			e = k.Publish(ctx, ps[0], c)
			if scenario == "bad_factor" {
				if e == nil || cards.Load() != 0 || applied.Load() != 0 {
					t.Fatal("unsafe plan")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if scenario == "auto" || scenario == "delist" {
				if applied.Load() != 1 || cards.Load() != 0 {
					t.Fatal("automatic run")
				}
				return
			}
			if cards.Load() != 1 || applied.Load() != 0 {
				t.Fatal("bypassed L2")
			}
			_, v, e := db.Pending("plan")
			if e != nil || time.Until(v.Expires) > plugin.ApprovalTTL {
				t.Fatal(v, e)
			}
			send := func(who, secret, rev, hash string, edit bool, age time.Duration) int {
				value := map[string]any{"plan_id": "plan", "plan_hash": hash, "revisions": rev, "decision": "approve"}
				if edit {
					value["adjusted_price"] = 0.01
				}
				b := plugin.JSON(map[string]any{"header": map[string]string{"token": "token", "event_type": "card.action.trigger"}, "event": map[string]any{"operator": map[string]string{"open_id": who}, "action": map[string]any{"value": value}}})
				req := httptest.NewRequest("POST", "/webhooks/feishu/card", bytes.NewReader(b))
				ts := fmt.Sprint(time.Now().Add(-age).Unix())
				nonce := "abcdefghijklmnop"
				mac := hmac.New(sha256.New, []byte(secret))
				fmt.Fprintf(mac, "%s\n%s\n%s", ts, nonce, b)
				req.Header.Set("X-Lark-Request-Timestamp", ts)
				req.Header.Set("X-Lark-Request-Nonce", nonce)
				req.Header.Set("X-Lark-Signature", fmt.Sprintf("%x", mac.Sum(nil)))
				w := httptest.NewRecorder()
				fs.ServeHTTP(w, req)
				if w.Code == 200 {
					if strings.Contains(w.Body.String(), `"tag":"button"`) {
						t.Fatal("resolved card still actionable")
					}
					if scenario == "expired" && !strings.Contains(w.Body.String(), "已过期") {
						t.Fatal(w.Body.String())
					}
					if scenario != "expired" && scenario != "rolled_back" && !strings.Contains(w.Body.String(), `"template":"green"`) {
						t.Fatal(w.Body.String())
					}
				}
				return w.Code
			}
			if send("ou_me", "wrong", revision, "hash", false, 0) != 403 ||
				send("ou_other", "sign", revision, "hash", false, 0) != 403 ||
				send("ou_me", "sign", "{}", "hash", false, 0) != 403 ||
				send("ou_me", "sign", revision, "wrong", false, 0) != 403 ||
				send("ou_me", "sign", revision, "hash", true, 0) != 403 ||
				send("ou_me", "sign", revision, "hash", false, 2*time.Minute) != 403 {
				t.Fatal("accepted invalid action")
			}
			if scenario == "expired" {
				if _, e = db.Exec("UPDATE proposals SET expires=unixepoch()-1"); e != nil {
					t.Fatal(e)
				}
				if send("ou_me", "sign", revision, "hash", false, 0) != 200 || applied.Load() > 0 {
					t.Fatal("expired")
				}
				return
			}
			if send("ou_me", "sign", revision, "hash", false, 0) != 200 || send("ou_me", "sign", revision, "hash", false, 0) != 200 {
				t.Fatal("approval or replay")
			}
			if applied.Load() != 1 || (rolled.Load() == 1) != (scenario == "rolled_back") {
				t.Fatal(applied.Load(), rolled.Load())
			}
			list, e := db.List()
			want := scenario
			if scenario == "delist" {
				want = "verified"
			}
			if e != nil || len(list) != 1 || scenario != "denied_l1" && list[0]["status"] != want {
				t.Fatal(e, list)
			}
		})
	}
}
