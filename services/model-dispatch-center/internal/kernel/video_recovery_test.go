package kernel

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

// Feed real catalog observations through compilation, SQLite cooldown, HTTP
// preflight and the approval queue. Only the external site and webhook are mocked.
func TestVideoRecoveryApproval(t *testing.T) {
	for _, id := range []string{"kling-4.5", "seedance-2.5", "seedance-2.6"} {
		t.Run(id, func(t *testing.T) {
			site := newSite(t, "")
			m := site.reg.Models[0]
			m.ID, m.Label, m.Min, m.Tags = id, id, 5, []string{"最高720P"}
			var skus []videocc.SKU
			var offers []map[string]any
			add := func(sku, res, unit string, cost videocc.N, present bool) {
				x := videocc.SKU{Model: id, ID: sku, Res: res, Unit: unit, Granularity: "per_" + unit, Status: "active", Material: "all", Min: m.Min, Max: m.Max, Cost: cost}
				if at, archived := m.ArchivedResolutions[res]; archived {
					x.Status, x.ArchivedAt = "archived", &at
				}
				skus = append(skus, x)
				if present {
					offers = append(offers, map[string]any{"model_name": sku, "model_price": cost, "upstream_unit": unit, "enable_groups": []string{"default"}})
				}
			}
			var prices map[string]videocc.N
			var reasons map[string]string
			switch id {
			case "kling-4.5":
				m.Family, m.Adapter, m.Min, m.Default, m.Max, m.Images = "kling", "cc_kling_v1", 10, 10, 45, 2
				m.Res, m.Tags = []string{"480p", "1080p"}, []string{"最高1080P"}
				prices = map[string]videocc.N{"480p": "0.22", "1080p": "0.36"}
				add("cc-kling-4.5-480", "480p", "second", "0.12", false)
				add("cc-kling-4.5-t-480", "480p", "request", "2.90", true)
				add("cc-kling-4.5-1080", "1080p", "second", "0.20", false)
				add("cc-kling-4.5-t-1080", "1080p", "request", "4.60", true)
				reasons = map[string]string{"480p": "degraded_to_request", "1080p": "degraded_to_request"}
			case "seedance-2.5":
				at := time.Now().UTC().Add(-48 * time.Hour)
				m.ArchivedResolutions = map[string]time.Time{"480p": at, "1080p": at, "4k": at}
				prices = map[string]videocc.N{"480p": "0.33", "720p:base": "7.60", "720p:step": "0.12", "1080p": "0.51", "4k": "0.72"}
				add("cc-sd2.5-480", "480p", "second", "0.18", true)
				add("cc-sd2.5-720", "720p", "second", "0.22", true)
				add("cc-sd2.5-1080", "1080p", "second", "0.28", true)
				add("cc-sd2.5-4k", "4k", "second", "0.40", true)
				reasons = map[string]string{"720p": "per_sec_recovered"}
			case "seedance-2.6":
				m.Res, m.Tags = []string{"720p", "1080p", "4k"}, []string{"最高4K"}
				prices = map[string]videocc.N{"720p": "0.29", "1080p": "0.51", "4k": "0.72"}
				add("cc-sd2.6-720", "720p", "second", "0.16", false)
				add("cc-sd2.6-t-720", "720p", "request", "4.50", true)
				add("cc-sd2.6-1080", "1080p", "second", "0.28", false)
				add("cc-sd2.6-4k", "4k", "second", "0.40", true)
				reasons = map[string]string{"720p": "degraded_to_request", "4k": "ladder_lift"}
			}
			site.reg = videocc.Registry{Models: []videocc.Spec{m}, SKUs: skus}
			site.group.Allow = []string{id}
			site.group.Cards = []videocc.Card{{Model: id, Owner: "dispatch", Mode: m.Mode, Revision: 1, CardRevision: 1, Hash: "old", Currency: "CNY", Tiers: prices}}
			k := site.kernel(filepath.Join(t.TempDir(), "db"))
			src := localSource{k.Sources["video.cc"].(*videocc.Plugin), string(plugin.JSON(map[string]any{"success": true, "data": offers}))}
			k.Sources["video.cc"] = src
			cat, err := k.Main.GetCatalog(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			snap, _ := src.Fetch(t.Context(), cat)
			obs, err := src.Normalize(snap)
			if err != nil || len(obs) == 0 {
				t.Fatalf("normalize %v %v", err, obs)
			}
			syncVideo(t, k.DB, obs, time.Now())
			for res, reason := range reasons {
				if reason == "ladder_lift" {
					continue
				}
				if _, err := k.DB.Exec(`INSERT INTO sku_stability_state(source,sku,tier,last_change,last_drop) VALUES('video.cc',?,?,unixepoch()-3600,unixepoch()-3600)`, id+"|"+res, id+":"+res); err != nil {
					t.Fatal(err)
				}
			}
			if err := k.drain(t.Context(), src); err != nil {
				t.Fatal(err)
			}
			p, _, err := k.DB.Pending("plan1")
			var z videocc.Payload
			if err != nil || len(site.plans) != 1 || site.applies != 0 || p.Mode != "l2" || p.Risk != plugin.L2 || p.Remediated || json.Unmarshal(p.Video, &z) != nil || len(z.Updates) != 1 || src.CheckPlan(p, "1") != nil {
				t.Fatalf("expected one L2 plan, err=%v plans=%v alerts=%v reasons=%v body=%s", err, site.plans, site.alerts, p.RepriceReasons, p.Video)
			}
			for res, reason := range reasons {
				if p.RepriceReasons[id+":"+res+"#50"] != reason {
					t.Fatalf("reasons %v", p.RepriceReasons)
				}
			}
			tiers := z.Updates[0].Tiers
			price := func(r string) videocc.Price {
				return videocc.Price{PerSec: tiers[r], Base: tiers[r+":base"], Step: tiers[r+":step"], Min: m.Min}
			}
			for sec := m.Min; sec <= m.Max; sec++ {
				var last videocc.N
				for _, res := range z.Model.Res {
					total := price(res).At(sec)
					if last != "" && plugin.Rat(last).Cmp(plugin.Rat(total)) >= 0 {
						t.Fatalf("inverted %ds: %v", sec, tiers)
					}
					last = total
				}
			}
			switch id {
			case "seedance-2.5":
				if len(z.Model.Res) != 4 || tiers["720p"] != "0.40" || len(p.RequiredLadderCuts) != 1 {
					t.Fatal(z.Model.Res, tiers, p.RequiredLadderCuts)
				}
			case "seedance-2.6":
				if len(z.Model.Res) != 2 || tiers["720p:base"] != "8.10" || tiers["720p:step"] != "0.13" || !price("4k").HasRamp() {
					t.Fatal(z.Model.Res, tiers)
				}
			case "kling-4.5":
				for _, res := range m.Res {
					if !price(res).HasRamp() || plugin.Rat(price(res).At(45)).Cmp(plugin.Rat((videocc.Price{PerSec: prices[res]}).At(45))) >= 0 {
						t.Fatal(tiers)
					}
				}
			}
		})
	}
}
