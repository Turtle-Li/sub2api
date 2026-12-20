package videocc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func legacy(id, mode string, videos int, prices map[string]N, res ...string) baseline {
	b, _ := approved()
	m := &b.Model
	m.ID = id
	m.Label = id
	m.Family, _, _ = strings.Cut(id, "-")
	m.Adapter = adapter(m.Family)
	m.Mode = mode
	m.Res = res
	m.Videos = videos
	_ = enforceFamily(m)
	metadata(m)
	b.SKUs = nil
	g := &b.Groups[0]
	g.Allow = []string{id}
	g.Cards[0].Model = id
	g.Cards[0].Mode = mode
	g.Cards[0].Tiers = prices
	return b
}

func channel(b *baseline, id, r, mat, unit string, cost N) offer {
	x := SKU{ID: id, Model: b.Model.ID, Res: r, Material: mat, Unit: unit, Cost: cost, Min: b.Model.Min, Max: b.Model.Max, Status: "active", Granularity: "per_" + unit}
	b.SKUs = append(b.SKUs, x)
	o := offer{Name: id, Unit: unit, Price: float64Value(cost), Groups: []string{"default"}}
	if mat == "nv" {
		o.Description = "0 视频"
	}
	return o
}

func replay(t *testing.T, b baseline, rows ...offer) []plugin.Proposal {
	t.Helper()
	_, caps := approved()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/admin/dispatch/capabilities" {
			t.Error(r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": caps})
	}))
	defer srv.Close()
	v := Plugin{Main: mainclient.New(srv.URL, "test", "secret", "site", 30*time.Second, nil)}
	snap := plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs}), Groups: plugin.JSON(b.Groups)}, Raw: plugin.JSON(map[string]any{"success": true, "data": rows})}
	obs, e := v.Normalize(snap)
	if e != nil {
		t.Fatal(e)
	}
	ps, e := v.Propose(t.Context(), obs, snap.Catalog)
	if e != nil {
		t.Fatal(e)
	}
	return ps
}

func TestNoVideoMaterialNoise(t *testing.T) {
	for _, id := range []string{"seedance-2.6", "kling-4.5", "kling-4.5-ref", "seedance-2.0-mini", "seedance-2.6-flash"} {
		for _, m := range []string{"all", "nv"} {
			b := legacy(id, "per_second", 0, map[string]N{"720p": "0.36"}, "720p")
			o := channel(&b, "known", "720p", m, "second", "0.2")
			o.Description = ""
			if m == "all" {
				o.Description = "0 视频"
			}
			if ps := replay(t, b, o); len(ps) != 0 {
				t.Fatalf("%s %s noise: %s", id, m, ps[0].Summary)
			}
		}
	}
}

func TestFlash25GrandfatheredTier(t *testing.T) {
	b := legacy("seedance-2.5-flash", "per_second", 5, map[string]N{"720p": "0.360000", "480p": "0.30"}, "480p", "720p")
	b.Groups[0].Cards[0].Owner = ""
	rows := []offer{channel(&b, "cc-sd2.5-flash-480", "480p", "all", "second", "0.15"), channel(&b, "cc-sd2.5-flash-720", "720p", "nv", "second", "0.20")}
	rows[1].Price = 0.16
	for i := range 4 {
		r, mat := "720p", "nv"
		if i%2 == 0 {
			r, mat = "480p", "all"
		}
		o := channel(&b, fmt.Sprintf("cc-sd2.5-flash-t-%d-%s", i, r), r, mat, "request", "4.4")
		o.Price = 3.3
		rows = append(rows, o)
	}
	p := replay(t, b, rows...)[0]
	p.Mode = "l2"
	var z Payload
	if p.Kind != "成本更新" || p.Action != "upsert_model" || len(p.RetailTiers) != 0 || p.Risk != plugin.L2 || json.Unmarshal(p.Video, &z) != nil || (&Plugin{}).CheckPlan(p, "1") != nil || z.Model.Videos != 5 || z.Updates[0].Tiers == nil || len(z.Updates[0].Tiers) != 0 || !strings.HasPrefix(p.Summary, heading) || !strings.Contains(p.Summary, "售价保持不变（¥0.36/秒") || !strings.Contains(p.Diff, "44.4% → 55.6%") || !strings.Contains(p.Summary, "¥0.20/秒 → ¥0.16/秒（↓20.0%）") || strings.Count(p.Summary, "¥4.40/次 → ¥3.30/次（↓25.0%）") != 4 {
		t.Fatal(p.Summary)
	}
	for i := range rows {
		if strings.Contains(rows[i].Name, "480") {
			rows[i].Description = "0 视频"
		}
	}
	if p = replay(t, b, rows...)[0]; p.Risk != plugin.L3 || !strings.Contains(p.Summary, "480p 档位缺少支持参考视频") {
		t.Fatal(p.Summary)
	}
}

func TestKlingMissing1080(t *testing.T) {
	b := legacy("kling-4.5-ref", "base_plus_second", 0, map[string]N{"480p:base": "4.40", "480p:step": "0.18", "1080p:base": "4", "1080p:step": "0.65"}, "480p", "1080p")
	b.Groups[0].Cards[0].Owner = ""
	o := channel(&b, "cc-kling-4.5-t-480", "480p", "all", "request", "2")
	channel(&b, "cc-kling-4.5-t-1080", "1080p", "all", "request", "2")
	o.Price = 1.5
	p := replay(t, b, o)[0]
	var z Payload
	if p.Risk != plugin.L2 || p.Kind != "缩档" || json.Unmarshal(p.Video, &z) != nil || (&Plugin{}).CheckPlan(p, "1") != nil || len(z.SKUs) != 1 || !slices.Equal(z.Model.Res, []string{"480p"}) || !slices.Contains(z.Model.Tags, "最高480P") || len(z.Updates[0].Tiers) != 2 || z.Updates[0].Tiers["480p:base"] != "4.40" || z.Updates[0].Tiers["480p:step"] != "0.18" || !strings.Contains(p.Summary, "➖ 去掉了什么") || !strings.Contains(p.Summary, "移除档位价卡") || !strings.Contains(p.Summary, "cc-kling-4.5-t-1080") {
		t.Fatal(p.Summary)
	}
}

func TestSeedance20LostAllAndExpansion(t *testing.T) {
	b := legacy("seedance-2.0", "base_plus_second", 3, map[string]N{"720p:base": "4.200000", "720p:step": "0.15"}, "720p")
	b.Groups[0].Cards[0].Owner = ""
	nv := channel(&b, "cc-sd2-720", "720p", "nv", "request", "2")
	all := channel(&b, "sd-2-c8", "720p", "all", "request", "2")
	add := offer{Name: "cc-sd2-480", Price: 1.5, Groups: []string{"default"}}
	p := replay(t, b, nv, add)[0]
	for _, term := range []string{"720p", "sd-2-c8", "cc-sd2-480", "支持参考视频(all)", "3 段"} {
		if p.Risk != plugin.L3 || !strings.Contains(p.Summary, term) {
			t.Fatal(p.Summary)
		}
	}
	p = replay(t, b, nv, all, add)[0]
	var z Payload
	if p.Kind != "扩档" || json.Unmarshal(p.Video, &z) != nil || len(z.Updates) != 1 || (&Plugin{}).CheckPlan(p, "1") != nil {
		t.Fatal(p.Summary)
	}
	tiers := z.Updates[0].Tiers
	if tiers["480p:base"] != "2.30" || tiers["480p:step"] != "0.38" || tiers["720p:base"] != "4.200000" || tiers["720p:step"] != "0.15" || !strings.Contains(p.Summary, "新增分辨率：480p") || !strings.Contains(p.Summary, "人工价卡保留原价") {
		t.Fatal(tiers, p.Summary)
	}
	add.Unit = "minute"
	if p = replay(t, b, nv, all, add)[0]; p.Risk != plugin.L3 || !strings.Contains(p.Summary, "minute") {
		t.Fatal(p.Summary)
	}
	add.Unit = "request"
	add.Description = "0 视频"
	if p = replay(t, b, nv, all, add)[0]; p.Risk != plugin.L3 || !strings.Contains(p.Summary, "480p 档位缺少支持参考视频") {
		t.Fatal(p.Summary)
	}
}

func TestRepairAndManualReasons(t *testing.T) {
	b := legacy("seedance-2.6-flash", "per_second", 0, map[string]N{"720p": "0.36"}, "720p")
	o := channel(&b, "cc-sd2.6-flash-720", "720p", "all", "second", "0.20")
	b.Groups[0].Cards[0].Owner = "manual"
	o.Price = 0.24
	p := replay(t, b, o)[0]
	if p.Risk != plugin.L3 || !strings.Contains(p.Summary, "人工价卡") || !strings.Contains(p.Summary, "#50") {
		t.Fatal(p.Summary)
	}
	o.Price = 0.2
	b.Model.Label = b.Model.ID
	b.Model.Frames = false
	p = replay(t, b, o)[0]
	if p.Kind != "规格修复" || !strings.Contains(p.Summary, "名称：seedance-2.6-flash → Seedance 2.6 Flash") || !strings.Contains(p.Summary, "首尾帧：不支持 → 支持") || !strings.Contains(p.Summary, "售价保持不变") {
		t.Fatal(p.Summary)
	}
}

func TestMissingDurationSliceCannotUseStaleRegistrySKU(t *testing.T) {
	b := legacy("seedance-2.5-flash", "per_second", 5, map[string]N{"720p": "0.36"}, "720p")
	a := channel(&b, "short", "720p", "all", "second", "0.2")
	channel(&b, "long", "720p", "all", "second", "0.2")
	b.SKUs[0].Max = b.Model.Min
	b.SKUs[1].Min = b.Model.Min + 1
	a.Price = 0.16
	p := replay(t, b, a)[0]
	if p.Risk != plugin.L3 || !strings.Contains(p.Summary, "long") || !strings.Contains(p.Summary, "未覆盖") {
		t.Fatal(p.Summary)
	}
}
