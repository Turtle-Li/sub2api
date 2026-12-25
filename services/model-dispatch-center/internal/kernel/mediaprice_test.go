package kernel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/mediaprice"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func TestMediaPriceGate(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "gate.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var obs []plugin.Observation
	for _, id := range []string{"suno-v6", "wan2.7-image", "minimax/h3", "wan/wan3.0-video"} {
		obs = append(obs, plugin.Observation{Model: id, SKU: "media:" + id, Tier: id, Risk: plugin.L2, Costs: []json.Number{"0.5"}, Previous: []json.Number{"0.1"}})
	}
	for i, expected := range []int{0, 0, 0, 4} {
		sample := obs
		if i == 1 {
			sample = nil
		}
		ready, alerts, err := Observe(db, "media.price", plugin.UpstreamSnapshot{}, sample, time.Now())
		if err != nil || len(alerts) > 0 || len(ready) != expected {
			t.Fatal(i, ready, alerts, err)
		}
	}
}

func TestMediaPriceApproval(t *testing.T) {
	for _, n := range []int{1, 5} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			site := newSite(t, "")
			var increased atomic.Bool
			cards := []map[string]any{{"model_id": "minimax/h3", "billing_mode": "video", "currency": "CNY", "per_request_price": 0.2, "card_hash": "h3"}}
			prices := map[string]any{}
			if n > 1 {
				cards = append(cards, map[string]any{"model_id": "suno-v6", "billing_mode": "per_request", "currency": "USD", "per_request_price": 0.05, "card_hash": "suno"}, map[string]any{"model_id": "wan2.7-image", "billing_mode": "image", "currency": "CNY", "per_request_price": 0.2, "card_hash": "wan"}, map[string]any{"model_id": "doubao-seedream-5-5", "billing_mode": "image", "currency": "CNY", "tiers": map[string]any{"1K": 0.14, "2K": 0.2}, "card_hash": "seed"})
				prices["wan/wan3.0-video"] = map[string]any{"720p": 0.05}
			}
			rev := 12
			plans := map[string]string{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				price, credit, usd := "0.1", "2", "0.01"
				if increased.Load() {
					price, credit, usd = "0.5", "12", "0.06"
				}
				op := strings.TrimPrefix(r.URL.Path, "/api/v1/admin/dispatch/")
				switch op {
				case "/goodput":
					fmt.Fprintf(w, `{"models":[{"public_model":"minimax/h3","price":{"currency":"CNY","meter_prices":[{"meter":"video_seconds","price_per_unit":"%[1]s"}]}},{"public_model":"wan/wan3.0-video","price":{"currency":"CNY","meter_prices":[{"meter":"video_seconds_480p","price_per_unit":"0.08"},{"meter":"video_seconds_720p","price_per_unit":"%[1]s"},{"meter":"video_seconds_1080p","price_per_unit":"0.8"}]}}]}`, price)
					return
				case "/pricing", "/music-api", "/seedream-5-5", "/wan-2-7-image":
					fmt.Fprintf(w, `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"pricingIndex":{"rows":[{"name":"Suno","href":"/music-api"},{"name":"seedream 5.5","href":"/seedream-5-5"},{"name":"wan 2.7 image","href":"/wan-2-7-image"}]},"pageData":{"groupData":[{"userPath":"ai-music-api","path":"generate","pricingDesc":"%[1]s credits ($%[2]s)"},{"userPath":"seedream","path":"5-5-text-to-image","pricingDesc":"1K images: 2 credits ($0.01); 2K images: %[1]s credits ($%[2]s)"},{"userPath":"wan","path":"2-7-image","pricingDesc":"WAN-2.7 Image costs %[1]s credits ($%[2]s)"}]}}}}</script>`, credit, usd)
					return
				case "catalog", "plan", "apply":
				default:
					site.ServeHTTP(w, r)
					return
				}
				site.mu.Lock()
				defer site.mu.Unlock()
				var data any
				if op == "catalog" {
					data = plugin.MainCatalog{Site: "site", Revision: "r1", Pointer: 1, USDToCNYRate: "6.75", MediaGroups: plugin.JSON([]any{map[string]any{"group_id": 50, "name": "创意组", "pricing_revision": rev, "min_rate_factor": 1, "min_image_factor": 1, "min_video_factor": 1, "media_price_cards": cards, "video_model_prices": prices, "video_model_price_hashes": map[string]string{"wan/wan3.0-video": "v"}}})}
				} else {
					var req map[string]any
					dec := json.NewDecoder(r.Body)
					dec.UseNumber()
					if e := dec.Decode(&req); e != nil {
						t.Error(e)
						return
					}
					m, ok := req["media_price_payload"].(map[string]any)
					if !ok || req["domain"] != "media.price" || req["llm_payload"] != nil || req["video_payload"] != nil {
						t.Error("invalid wire domain")
						return
					}
					id := m["model_id"].(string)
					key := "50:" + id
					u := m["group_updates"].([]any)[0].(map[string]any)
					if fmt.Sprint(u["expected_pricing_revision"]) != fmt.Sprint(rev) || u["expected_card_hash"] == "" || fmt.Sprint(u["group_id"]) != "50" {
						t.Error("missing CAS", u)
					}
					groups := map[string]int{"50:" + id: rev}
					body := string(plugin.JSON(m))
					if op == "plan" {
						if req["action"] != "update_media_price" || req["requested_mode"] != "l2" {
							t.Error("not L2")
						}
						planID := fmt.Sprint("mp", len(plans)+1)
						plans[planID] = body
						// Independently mirror Core's field order, numeric types and CAS-bound hash.
						var wire struct {
							Provider string             `json:"provider"`
							Model    string             `json:"model_id"`
							Currency string             `json:"upstream_currency"`
							Costs    map[string]float64 `json:"upstream_costs"`
							Updates  []struct {
								Group    int64              `json:"group_id"`
								Expected int64              `json:"expected_pricing_revision"`
								Hash     string             `json:"expected_card_hash"`
								Storage  string             `json:"target_storage"`
								Mode     string             `json:"billing_mode,omitempty"`
								Currency string             `json:"currency"`
								Price    *float64           `json:"per_request_price,omitempty"`
								Tiers    map[string]float64 `json:"tiers,omitempty"`
							} `json:"group_updates"`
						}
						if err := plugin.Strict([]byte(body), &wire); err != nil {
							t.Error(err)
							return
						}
						spec := plugin.Hash(plugin.JSON(wire))
						v := plugin.Plan{ID: planID, Hash: "digest", SpecHash: spec, Domain: "media.price", Risk: "L2", Dry: true, Site: "site", Factor: "1", Expires: time.Now().Add(time.Hour), Revisions: plugin.JSON(map[string]any{"registry_revision_id": "r1", "pointer_version": 1, "group_pricing_revisions": groups}), Margin: []byte(`{"primary_checks":[{"ok":true}]}`)}
						v.Gate.OK = true
						data = v
					} else {
						a := req["approval_ref"].(map[string]any)
						if req["execution_mode"] != "l2_approved" || a["channel"] != "feishu" || a["approver_id"] != "owner" || a["card_action_id"] == "" || req["holder_id"] != site.holder || fmt.Sprint(req["fencing_token"]) != "17" || plans[fmt.Sprint(req["plan_id"])] != body || string(plugin.JSON(req["expected_revisions"].(map[string]any)["group_pricing_revisions"])) != string(plugin.JSON(groups)) {
							t.Error("unapproved or changed payload", body)
						}
						if id == "minimax/h3" && (u["per_request_price"] != json.Number("0.90") || m["upstream_costs"].(map[string]any)["default"] != json.Number("0.5")) {
							t.Error("wrong H3 cost or sale", body)
						}
						if u["target_storage"] == "video_model_prices" {
							prices[id] = u["tiers"]
						} else {
							for _, c := range cards {
								if c["model_id"] == id {
									c["per_request_price"] = u["per_request_price"]
									c["tiers"] = u["tiers"]
								}
							}
						}
						rev++
						site.applies++
						data = mainclient.Result{Status: "VERIFIED", Applied: true, Verified: true, Revisions: map[string]int64{key: int64(rev)}}
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
			}))
			defer srv.Close()
			db, e := store.Open(filepath.Join(t.TempDir(), "dispatch.db"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			mc := mainclient.New(srv.URL, "test", "secret", "site", 30*time.Second, db)
			if e = mc.Sync(t.Context()); e != nil {
				t.Fatal(e)
			}
			fs := &feishu.Service{HTTP: srv.Client(), URL: srv.URL + "/hook", LongConn: true, Allowed: map[string]bool{"owner": true}, LoadSnapshot: db.Snapshot, LoadBatch: db.Batch}
			src := &mediaprice.Plugin{Watcher: pricewatch.New(srv.Client(), db, fs, pricewatch.Config{GoodPutCatalogURL: srv.URL + "/goodput", KieDetailBaseURL: srv.URL, KiePricingURL: srv.URL + "/pricing", KieDisabled: n == 1})}
			k := &Kernel{DB: db, Main: mc, Sources: map[string]plugin.Source{src.Domain(): src}, Notify: fs, Mode: "l1"}
			fs.Decide = k.Decide
			for i := 0; i < 3; i++ {
				increased.Store(i > 0)
				if e = k.poll(t.Context(), src); e != nil {
					t.Fatal(e)
				}
				if e = k.drain(t.Context(), src); e != nil {
					t.Fatal(e)
				}
				if i < 2 && site.cards != 0 || site.applies != 0 || len(site.alerts) != 0 {
					t.Fatal(i, site.cards, site.applies, site.alerts)
				}
			}
			for _, want := range []string{"媒体渠道调价审批", "毛利底线(≥30%)通过", "创意组", "采购成本", `"tag":"table"`, "CNY 0.90", "主站汇率", "最低有效倍率"} {
				if site.cards != 1 || !strings.Contains(site.cardJSON, want) {
					t.Fatal(want, site.cards, site.cardJSON)
				}
			}
			var act feishu.Action
			if n == 1 {
				a, err := db.Lookup(t.Context(), "mp1")
				if err != nil {
					t.Fatal(err)
				}
				for _, ref := range []*plugin.Approval{nil, {Channel: "auto_unavailable", Who: "system", ID: "x"}, {Channel: "other", Who: "owner", ID: "y", At: time.Now()}} {
					if _, err := mc.Apply(t.Context(), a.P, a.V, ref); err == nil {
						t.Fatal("bypassed approval")
					}
				}
				act = feishu.Action{Plan: a.V.ID, Revisions: string(a.V.Revisions), Hash: a.V.Hash, Decision: "approve"}
			} else {
				b := loadBatch(t, k)
				if len(b.Items) != n {
					t.Fatal(len(b.Items))
				}
				for _, x := range b.Items {
					if x.P.View == nil || len(x.P.View.Rows) == 0 || x.P.Risk != plugin.L2 {
						t.Fatal(x.P)
					}
				}
				act = batchAction(b, "approve_all", -1)
			}
			callbackBody(t, k, act, "media-approval-001")
			var verified int
			if e = db.QueryRow(`SELECT count(*) FROM proposals WHERE status='verified'`).Scan(&verified); e != nil || verified != n || site.applies != n || len(site.alerts) != 1 {
				t.Fatal(e, verified, site.applies, site.alerts)
			}
			if n == 1 && !strings.Contains(site.alerts[0], "媒体渠道调价，主站回读核验通过") {
				t.Fatal(site.alerts)
			}
		})
	}
}
