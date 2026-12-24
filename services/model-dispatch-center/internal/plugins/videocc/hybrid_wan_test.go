package videocc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestWanHybridDiscoveryAndPlan(t *testing.T) {
	v := &Plugin{}
	rows := []offer{
		{Name: "w3-c1", Price: 3.5, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "wan3  / 10图 / 5视频 / 5音频 / 720p / 5-30s"},
		{Name: "w3-p-c1", Price: 4, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "wan3  / 10图 / 5视频 / 5音频 / 1080p / 5-30s"},
	}
	g := Group{ID: 8, Managed: true, Canary: true, Factor: "1", Revision: 11, Allow: []string{wanTarget}, HybridVideoPrices: map[string]map[string]N{wanTarget: {"480p": "0.30", "720p": "0.60", "1080p": "1.20"}}}
	cat := plugin.MainCatalog{Registry: plugin.JSON(Registry{}), Groups: plugin.JSON([]Group{g})}
	run := func(rows []offer) []plugin.Observation {
		obs, err := v.Normalize(plugin.UpstreamSnapshot{Catalog: cat, Raw: plugin.JSON(map[string]any{"success": true, "data": rows})})
		if err != nil {
			t.Fatal(err)
		}
		return obs
	}
	obs := run(rows)
	if len(obs) != 2 || obs[0].Risk == plugin.L3 || obs[1].Risk == plugin.L3 {
		t.Fatalf("unexpected observations %+v", obs)
	}
	b := modelBase(Registry{}, []Group{g}, wanID)
	var c mainclient.Capabilities
	c.Video.Adapters = []string{"cc_wan_v1"}
	c.Video.Resolutions = []string{"480p", "720p", "1080p"}
	c.Video.Materials = []string{"all", "nv"}
	p, err := v.compile(t.Context(), obs, nil, b, c)
	if err != nil {
		t.Fatal(err)
	}
	p.Before = plugin.JSON(b)
	var z Payload
	if json.Unmarshal(p.Video, &z) != nil || p.Required != 6 || len(z.Updates) != 0 || z.Model.HybridTargetModel != wanTarget || !strings.Contains(p.Summary, "自动兜底 GoodPut") || len(z.SKUs) != 2 {
		t.Fatalf("invalid proposal %s %s", p.Video, p.Summary)
	}
	if err := v.CheckPlan(p, "1"); err != nil {
		t.Fatal(err)
	}
	if err := upstreamCoverage(z, b, obs); err != nil {
		t.Fatal(err)
	}
	if !v.ValidateRevisions(p, plugin.Plan{Risk: "L2", Revisions: plugin.JSON(map[string]any{"group_pricing_revisions": map[string]int64{"8:wan-3.0": 11}}), Margin: plugin.JSON(map[string]any{"primary_checks": []any{map[string]any{"ok": true, "group_id": 8, "primary_sku": "w3-c1"}, map[string]any{"ok": true, "group_id": 8, "primary_sku": "w3-p-c1"}}})}) {
		t.Fatal("hybrid revision rejected")
	}
	if !v.Verify(p, plugin.MainCatalog{Groups: cat.Groups, Registry: plugin.JSON(Registry{Models: []Spec{z.Model}, SKUs: z.SKUs})}, nil) {
		t.Fatal("verification rejected unchanged retail")
	}
	z.Updates = []Update{{ID: 8}}
	if checkHybrid(z, b.Groups, "0.3") == nil {
		t.Fatal("allowed group edits")
	}
	z.Updates = nil
	g.Canary = false
	if checkHybrid(z, []Group{g}, "0.3") == nil {
		t.Fatal("ungranted canary")
	}
	g.Canary = true
	g.Factor = "0.1"
	if checkHybrid(z, []Group{g}, "0.3") == nil {
		t.Fatal("unprofitable SKU admitted")
	}
	for _, desc := range []string{"5-30s", "720p 1080p 5-30s", "720p 720p 5-30s", "720p", "720p 31-40s"} {
		x := rows[0]
		x.Description = desc
		if got := run([]offer{x}); len(got) != 1 || got[0].Risk != plugin.L3 {
			t.Fatalf("did not block %s", desc)
		}
	}
	for _, id := range []string{"wan3-480", "cc-wan3.0-t-720p", "w3-p-c12", "w3-c2"} {
		x := rows[0]
		x.Name = id
		x.PerSecondBilling = nil
		if !Names.MatchString(id) || run([]offer{x})[0].Risk != plugin.L3 {
			t.Fatal(id)
		}
		x.Billing = "per_request"
		if discover(id, x).Unit != "request" {
			t.Fatal(id)
		}
		x.Unit = "second"
		if discover(id, x).Unit != "" {
			t.Fatal("conflict")
		}
	}
	// Registered wan SKU missing structured billing unit must block with Wan wording, never HappyWan.
	regModel := z.Model
	regModel.Res = []string{"720p"}
	regWan := Registry{
		Models: []Spec{regModel},
		SKUs:   []SKU{{ID: "wan-legacy-720", Model: wanID, Res: "720p", Material: "all", Unit: "request", Cost: "3.5", Min: 5, Max: 30, Granularity: "per_request", Status: "active"}},
	}
	missingUnitObs, err := v.Normalize(plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{Registry: plugin.JSON(regWan), Groups: cat.Groups},
		Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{{Name: "wan-legacy-720", Price: 3.5, Groups: []string{"default"}, Description: "wan3 / 720p / 5-30s"}}}),
	})
	if err != nil || len(missingUnitObs) != 1 || missingUnitObs[0].Risk != plugin.L3 || !strings.Contains(missingUnitObs[0].Issue, "万相 SKU") || strings.Contains(missingUnitObs[0].Issue, "HappyWan") {
		t.Fatalf("unexpected missing-unit wan issue: err=%v obs=%+v", err, missingUnitObs)
	}
}
