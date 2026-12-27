package kernel

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type countedVideo struct {
	*videocc.Plugin
	proposed int
}

func (v *countedVideo) Propose(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	v.proposed++
	return v.Plugin.Propose(ctx, obs, c)
}

func syncVideo(t *testing.T, db *store.Store, obs []plugin.Observation, at time.Time) {
	t.Helper()
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs, at) }); err != nil {
		t.Fatal(err)
	}
}

func TestCooldownStructuralRetryAndDeferral(t *testing.T) {
	for _, mode := range []string{"first-price-cooldown", "local", "price_change_cooldown", "price_decrease_cooldown", "implicit"} {
		t.Run(mode, func(t *testing.T) {
			site := newSite(t, mode)
			if mode == "implicit" {
				site.mode = "price_decrease_cooldown"
			}
			m := site.reg.Models[0]
			m.Label, m.Tags = "Seedance 2.6", []string{"最高720P"}
			sec := videocc.SKU{Model: m.ID, ID: "cc-sd2.6-720", Res: "720p", Unit: "second", Granularity: "per_second", Status: "disabled", Material: "all", Min: 4, Max: 30, Cost: "0.16", Low: "0.08", High: "0.32"}
			req := sec
			req.ID, req.Unit, req.Granularity, req.Status, req.Cost, req.Low, req.High = "cc-sd2.6-t-720", "request", "per_request", "active", "4.5", "2.25", "9"
			site.reg = videocc.Registry{Models: []videocc.Spec{m}, SKUs: []videocc.SKU{sec, req}}
			site.group.Allow = []string{m.ID}
			site.group.Cards = []videocc.Card{{Model: m.ID, Owner: "dispatch", Mode: m.Mode, Revision: 1, CardRevision: 1, Currency: "CNY", Tiers: map[string]json.Number{"720p:base": "8.1", "720p:step": "0.13"}}}
			k := site.kernel(filepath.Join(t.TempDir(), "db"))
			v := &countedVideo{Plugin: k.Sources["video.cc"].(*videocc.Plugin)}
			v.AI.Model = "test"
			k.Sources["video.cc"] = v
			c, err := k.Main.GetCatalog(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			obs, err := v.Normalize(plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(`{"success":true,"data":[{"model_name":"cc-sd2.6-720","model_price":0.16,"enable_groups":["default"],"upstream_unit":"second"},{"model_name":"cc-sd2.6-t-720","model_price":4.5,"enable_groups":["default"],"upstream_unit":"request"}]}`)})
			if err != nil {
				t.Fatal(err)
			}
			obs = slices.DeleteFunc(obs, func(o plugin.Observation) bool { return !o.ReenableSKU })
			if len(obs) != 1 {
				t.Fatal(obs)
			}
			syncVideo(t, k.DB, obs, time.Now())
			if mode == "local" {
				if _, e := k.DB.Exec(`INSERT INTO sku_stability_state(source,sku,tier,fingerprint,streak,first_stable,last_seen,last_drop) VALUES('video.cc',?,?,'',0,0,0,unixepoch()-3600)`, m.ID+"|"+sec.ID, obs[0].Tier); e != nil {
					t.Fatal(e)
				}
			}
			drain := func() {
				t.Helper()
				if e := k.drain(t.Context(), v); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "implicit" {
				// Start with the exact recovery proposal and model a prior AI narrowing.
				in, e := k.DB.Next(t.Context(), v.Domain())
				if e != nil {
					t.Fatal(e)
				}
				ps, e := v.Propose(t.Context(), in.Obs, c)
				if e != nil || len(ps) != 1 {
					t.Fatal(e, len(ps))
				}
				p := ps[0]
				var z videocc.Payload
				if e := json.Unmarshal(p.Video, &z); e != nil {
					t.Fatal(e)
				}
				z.Model.Min = 5
				for i := range z.SKUs {
					z.SKUs[i].Min = 5
				}
				p.Video, p.IntentID, p.Remediated = plugin.JSON(z), in.ID, true
				if e := k.Publish(t.Context(), p, c); e == nil {
					t.Fatal("implicit decrease reached approval")
				}
			} else {
				drain()
			}
			if site.ai != 0 || v.proposed != 1 {
				t.Fatalf("AI=%d proposed=%d", site.ai, v.proposed)
			}
			if mode == "local" || mode == "first-price-cooldown" {
				planID := "plan2"
				if mode == "local" {
					planID = "plan1"
				}
				p, _, e := k.DB.Pending(planID)
				var z videocc.Payload
				if e != nil || !p.Remediated || p.Mode != "l2" || len(p.RetailTiers)+len(p.RepriceReasons) != 0 || p.Observations[0].Lower || json.Unmarshal(p.Video, &z) != nil || len(z.Updates[0].Tiers) != 0 || !slices.ContainsFunc(z.SKUs, func(x videocc.SKU) bool { return x.ID == sec.ID && x.Status == "active" }) || !strings.Contains(p.Diff, "恢复启用") || strings.Contains(p.Diff, "0.29") {
					t.Fatalf("missing stripped plan: %v %s %s alerts=%v", e, p.Video, p.Diff, site.alerts)
				}
				return
			}
			// If Core refuses even the stripped payload, only two plans and zero AI.
			var due, delay int64
			want := int64(2 * 3600)
			if site.mode == "price_decrease_cooldown" {
				want = 6 * 3600
			}
			wantPlans := 2
			if mode == "implicit" {
				wantPlans = 1
			}
			if e := k.DB.QueryRow(`SELECT due,due-unixepoch() FROM change_intents WHERE state='deferred'`).Scan(&due, &delay); e != nil || delay > want || delay < want-5 || len(site.plans) != wantPlans {
				t.Fatalf("%v delay=%d plans=%v alerts=%v", e, delay, site.plans, site.alerts)
			}
			syncVideo(t, k.DB, nil, time.Unix(due-2, 0))
			obs[0].Detail = append(obs[0].Detail, ' ')
			syncVideo(t, k.DB, obs, time.Unix(due-1, 0))
			drain()
			if v.proposed != 1 || site.ai != 0 {
				t.Fatal("early retry")
			}
			syncVideo(t, k.DB, obs, time.Unix(due, 0))
			drain()
			if v.proposed != 2 || site.ai != 0 {
				t.Fatal("missed due retry")
			}
		})
	}
}

func TestSemanticIntentWake(t *testing.T) {
	site := newSite(t, "")
	m := site.reg.Models[0]
	m.ID, m.Res, m.Videos = "seedance-2.5", []string{"1080p"}, 10
	x := videocc.SKU{Model: m.ID, ID: "cc-sd2.5-1080", Res: "1080p", Unit: "second", Granularity: "per_second", Status: "active", Material: "all", Min: 4, Max: 30, Cost: "0.28"}
	c := plugin.MainCatalog{Registry: plugin.JSON(videocc.Registry{Models: []videocc.Spec{m}, SKUs: []videocc.SKU{x}}), Groups: plugin.JSON([]videocc.Group{})}
	normalize := func(desc, unit string) []plugin.Observation {
		raw := plugin.JSON(map[string]any{"success": true, "data": []any{map[string]any{"model_name": x.ID, "model_price": 0.56, "enable_groups": []string{"default"}, "upstream_unit": unit, "description": desc}}})
		obs, err := (&videocc.Plugin{}).Normalize(plugin.UpstreamSnapshot{Raw: raw, Catalog: c})
		if err != nil || len(obs) != 1 {
			t.Fatalf("%v %v", err, obs)
		}
		return obs
	}
	base := normalize("5-30s", "second")
	copyEdit := normalize("5-30s，提示词上限10000字符", "second")
	for _, change := range [][]plugin.Observation{normalize("6-30s", "second"), normalize("5-30s，0视频", "second"), normalize("5-30s", "request")} {
		db := database(t)
		at := time.Now()
		syncVideo(t, db, base, at)
		in, err := db.Next(t.Context(), "video.cc")
		if err != nil {
			t.Fatal(err)
		}
		if err = db.HoldDeferred(in.ID, "hold"); err != nil {
			t.Fatal(err)
		}
		syncVideo(t, db, copyEdit, at)
		var raw string
		if err = db.QueryRow(`SELECT observations FROM change_intents WHERE state='deferred'`).Scan(&raw); err != nil || !strings.Contains(raw, "10000字符") || base[0].Capability != copyEdit[0].Capability {
			t.Fatalf("noise woke intent or lost detail: %v %s", err, raw)
		}
		syncVideo(t, db, change, at)
		if _, err = db.Next(t.Context(), "video.cc"); err != nil || change[0].Capability == base[0].Capability {
			t.Fatalf("real change missed %v %+v", err, change[0])
		}
	}
}
