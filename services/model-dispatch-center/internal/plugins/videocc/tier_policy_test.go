package videocc

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestTierPricingBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, owner string
		price       N
		next        float64
		locked      bool
		kind        string
		retail      N
	}{
		{"below-target", "dispatch", "0.36", .24, false, "调价", "0.44"},
		{"below-floor", "dispatch", "0.25", .24, false, "调价", "0.44"},
		{"above-target", "dispatch", "0.55", .24, false, "成本更新", ""},
		{"equal-target", "manual", "0.44", .24, false, "成本更新", ""},
		{"locked-cost", "", "0.36", .16, true, "成本更新", ""},
		{"manual-raise", "manual", "0.25", .24, false, "", ""},
		{"locked-raise", "dispatch", "0.25", .24, true, "", ""},
		{"drop-invalid-old-price", "dispatch", "0.18", .16, false, "调价", "0.29"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": tc.price}, "720p")
			card := &b.Groups[0].Cards[0]
			card.Owner = tc.owner
			if tc.locked {
				end := time.Now().Add(time.Hour)
				card.Lock = &end
			}
			o := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.20")
			o.Price = tc.next
			p := replay(t, b, o)[0]
			if tc.kind == "" {
				if p.Risk != plugin.L3 || len(p.Video) != 0 {
					t.Fatal(p.Summary)
				}
				return
			}
			var z Payload
			if json.Unmarshal(p.Video, &z) != nil || p.Kind != tc.kind || (&Plugin{}).CheckPlan(p, "1") != nil || float64Value(z.SKUs[0].Cost) != tc.next || z.Updates[0].Tiers["720p"] != tc.retail || p.Observations[0].Lower {
				t.Fatal(p.Summary)
			}
			if tc.retail == "" && (len(p.RetailTiers) != 0 || p.Action != "upsert_model" || p.Risk != plugin.L2 || len(z.Updates[0].Tiers) != 0) {
				t.Fatal(p)
			}
		})
	}
}

func TestExpansionWithExistingCostChange(t *testing.T) {
	for _, tc := range []struct {
		name      string
		init720   N
		cost      float64
		wantCost  float64
		want720   N
		ladderCut bool
	}{
		{"drop_ties_1080p_triggers_ladder_cut", "0.54", .25, .25, "0.45", true},
		{"drop_already_below_1080p_keeps_price", "0.48", .25, .25, "0.48", false},
		{"rise_deferred_during_expansion", "0.54", .33, .30, "0.54", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": tc.init720}, "720p")
			o := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.30")
			o.Price = tc.cost
			ps := replay(t, b, o, offer{Name: "cc-sd2.6-1080", Price: .30, Groups: []string{"default"}}, offer{Name: "cc-sd2.6-4k", Price: .40, Groups: []string{"default"}})
			if len(ps) != 1 {
				t.Fatal(ps)
			}
			p := ps[0]
			var z Payload
			if json.Unmarshal(p.Video, &z) != nil || p.Kind != "扩档" || p.Action != "upsert_model" || p.Risk != plugin.L2 || (&Plugin{}).CheckPlan(p, "1") != nil || len(z.SKUs) != 3 || !slices.Contains(z.Model.Tags, "最高4K") || !strings.Contains(z.Model.Best, fourK) {
				t.Fatal(p.Summary)
			}
			prices := z.Updates[0].Tiers
			if prices["720p"] != tc.want720 || prices["1080p"] != "0.54" || prices["4k"] != "0.72" || slices.Contains(p.RetailTiers, b.Model.ID+":720p") != tc.ladderCut || !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.Res == "720p" && float64Value(x.Cost) == tc.wantCost }) {
				t.Fatal(string(p.Video))
			}
			for _, s := range []string{"➕ 增加了什么", "➖ 去掉了什么", "💰 价格变化", "4K 提示", "最高720P"} {
				if !strings.Contains(p.Diff, s) {
					t.Fatal(s, p.Diff)
				}
			}
			if tc.ladderCut {
				if !strings.Contains(p.Diff, "¥0.54/秒 → ¥0.45/秒（↓16.7%）") || p.View == nil || !strings.Contains(strings.Join(p.View.Notes, "\n"), "阶梯降价") {
					t.Fatal(p.Diff, p.View)
				}
			} else if !strings.Contains(p.Diff, "720p 售价保持不变") {
				t.Fatal(p.Diff)
			}
		})
	}
}

func TestExpansionKeepsCoveredCostRise(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.70"}, "720p")
	b.Groups[0].Cards[0].Owner = ""
	o := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.30")
	o.Price = .33
	p := replay(t, b, o, offer{Name: "cc-sd2.6-1080", Price: .30, Groups: []string{"default"}})[0]
	var z Payload
	if json.Unmarshal(p.Video, &z) != nil || p.Kind != "扩档" || z.Updates[0].Tiers["720p"] != "0.70" || !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.Res == "720p" && float64Value(x.Cost) == .33 }) {
		t.Fatal(p.Summary, string(p.Video))
	}
}

func TestMixedTierPatchAndOwnerReadback(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.54", "4k": "0.72"}, "720p", "4k")
	b.Groups[0].Cards[0].Owner = "manual"
	o := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.3")
	channel(&b, "cc-sd2.6-4k", "4k", "all", "second", "0.4")
	add := offer{Name: "cc-sd2.6-1080", Price: .3, Groups: []string{"default"}}
	p := replay(t, b, o, add)[0]
	p.Mode = "l2"
	var z Payload
	v := &Plugin{}
	if json.Unmarshal(p.Video, &z) != nil || p.Kind != "档位调整" || v.CheckPlan(p, "1") != nil || strings.Contains(z.Model.Best, fourK) || z.Model.Best != "人工说明" || !slices.Contains(z.Model.Tags, "最高1080P") || len(z.SKUs) != 3 || len(z.Updates[0].Tiers) != 3 || z.Updates[0].Tiers["4k"] != "0.72" || z.Model.ArchivedResolutions["4k"].IsZero() || !strings.Contains(p.Diff, "4K 失败全额退费提示") {
		t.Fatal(p.Summary)
	}
	g := b.Groups[0]
	raw := plugin.JSON(map[string]any{"registry_revision_id": "old", "declared_capabilities": map[string][]string{b.Model.ID: b.Model.Res}, "available_capabilities": map[string][]string{b.Model.ID: z.Model.Res}})
	if reason := v.RouteReason(p, string(raw), "old"); reason != "" {
		t.Fatal("不应将已移除的档位诊断为路由故障", reason)
	}
	g.Revision++
	g.Cards[0].Revision = g.Revision
	g.Cards[0].CardRevision = g.Revision
	g.Cards[0].Tiers = z.Updates[0].Tiers
	verify := func() bool {
		return v.Verify(p, plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{z.Model}, z.SKUs}), Groups: plugin.JSON([]Group{g})}, map[string]int64{"50:" + z.Model.ID: g.Revision})
	}
	if !verify() {
		t.Fatal("合法人工卡回读被拒")
	}
	g.Cards[0].Owner = "dispatch"
	if verify() {
		t.Fatal("非法接管未检出")
	}
	z.Updates[0].Tiers["720p"] = "0.55"
	p.Video = plugin.JSON(z)
	if v.CheckPlan(p, "1") == nil {
		t.Fatal("放行保留档位改价")
	}
}

func TestConflictIsNotTierLoss(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.54", "4k": "0.72"}, "720p", "4k")
	o := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.30")
	x := channel(&b, "cc-sd2.6-4k", "4k", "all", "second", "0.40")
	y := x
	y.Price = .5
	for _, rows := range [][]offer{{o, x, y}, {{Name: "cc-sd2.7-720", Price: .3, Groups: []string{"default"}}}} {
		obs, e := (&Plugin{}).Normalize(plugin.UpstreamSnapshot{Raw: plugin.JSON(map[string]any{"success": true, "data": rows}), Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs})}})
		if e != nil || slices.ContainsFunc(obs, func(o plugin.Observation) bool { return o.ShrinkRes != "" }) || slices.ContainsFunc(obs, func(o plugin.Observation) bool { return o.Missing }) != (len(rows) == 1) {
			t.Fatal(e, obs)
		}
	}
}

func TestPortraitNVPrimaryDiagnostic(t *testing.T) {
	// Dispatch-managed card: 720p has nv per-second + all per-request; upgrading to per-tier base+step
	// safely covers reference-video requests at >=30% floor under L2 approval.
	b := legacy("seedance-2.5-portrait", "per_second", 10, map[string]N{"480p": "0.34", "720p": "0.56"}, "480p", "720p")
	o480 := channel(&b, "sd-2.5-d2", "480p", "nv", "second", "0.25")
	o480Req := channel(&b, "cc-sd2.5-t-480", "480p", "nv", "request", "4.40")
	o720 := channel(&b, "sd-2.5-d3", "720p", "nv", "second", "0.31")
	o720Req := channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")
	o480Req.Description = "原生真人，5-30s，480p，30图10音频10视频"
	p := replay(t, b, o480, o480Req, o720, o720Req)[0]
	var z Payload
	if p.Risk != plugin.L2 || json.Unmarshal(p.Video, &z) != nil || !plugin.Positive(z.Updates[0].Tiers["720p:base"]) || !plugin.Positive(z.Updates[0].Tiers["720p:step"]) || (&Plugin{}).CheckPlan(p, "1") != nil {
		t.Fatalf("expected L2 per-tier ramp rescue for dispatch-managed 720p, got risk=%v reason=%q summary=%s", p.Risk, p.Reason, p.Summary)
	}
	// Manual card cannot be reshaped automatically: must stay blocked at L3 with clear diagnostic.
	b.Groups[0].Cards[0].Owner = "manual"
	pManual := replay(t, b, o480, o480Req, o720, o720Req)[0]
	if pManual.Risk != plugin.L3 || !strings.Contains(pManual.Reason, "人工价卡") {
		t.Fatalf("expected L3 manual guard, got risk=%v reason=%q", pManual.Risk, pManual.Reason)
	}
}
