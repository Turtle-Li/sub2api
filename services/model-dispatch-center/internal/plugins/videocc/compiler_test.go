package videocc

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func approved() (baseline, mainclient.Capabilities) {
	m := Spec{ID: "seedance-2.6", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin, Status: "active", Mode: "per_second", Min: 4, Max: 30, Default: 5, Frames: true, Media: true, Exclusive: true, Images: 10, Audios: 5, Prompt: 4000, Res: []string{"720p"}, Ratios: []string{"16:9", "9:16"}, Tags: []string{"人工标签"}, Best: "人工说明"}
	metadata(&m)
	x := SKU{ID: "cc-sd2.6-720", Model: m.ID, Res: "720p", Material: "nv", Cost: "0.3", Unit: "second", Min: 4, Max: 30, Granularity: "per_second", Status: "active", Low: "0.15", High: "0.60"}
	g := Group{ID: 50, Revision: 2, Managed: true, Allow: []string{m.ID}, Factor: "1", Cards: []Card{{Owner: "dispatch", Model: m.ID, Revision: 2, CardRevision: 1, Hash: "h", Currency: "CNY", Mode: m.Mode, Tiers: map[string]N{"720p": "0.678900"}}}}
	var c mainclient.Capabilities
	c.Video.Adapters = []string{m.Adapter, "cc_kling_v1"}
	c.Video.Resolutions = []string{"480p", "720p", "1080p", "4k"}
	c.Video.Materials = []string{"all", "nv"}
	return baseline{m, []SKU{x}, []Group{g}}, c
}
func candidate(t *testing.T, b baseline, c mainclient.Capabilities, id string, cost N) (plugin.Proposal, Payload) {
	t.Helper()
	v := &Plugin{}
	rows := []offer{{Name: id, Price: float64Value(cost), Groups: []string{"default"}, Description: "0 视频"}}
	for _, x := range b.SKUs {
		if x.ID != id {
			rows = append(rows, offer{Name: x.ID, Price: float64Value(x.Cost), Unit: x.Unit, Groups: []string{"default"}})
		}
	}
	s := plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs})}, Raw: plugin.JSON(map[string]any{"success": true, "data": rows})}
	obs, e := v.Normalize(s)
	if e != nil || len(obs) != len(rows) || slices.ContainsFunc(obs, func(o plugin.Observation) bool { return o.ShrinkRes != "" }) {
		t.Fatal(e, obs)
	}
	obs = slices.DeleteFunc(obs, func(o plugin.Observation) bool { return o.SKU != id })
	if len(obs) != 1 {
		t.Fatal(id, obs)
	}
	p, e := v.compile(t.Context(), obs, nil, b, c)
	if e != nil {
		t.Fatal(e)
	}
	p.Before = plugin.JSON(b)
	p.Mode = "l2"
	var z Payload
	if json.Unmarshal(p.Video, &z) != nil {
		t.Fatal(string(p.Video))
	}
	return p, z
}
func float64Value(n N) float64 { x, _ := n.Float64(); return x }

func TestComputeDisplayPriority(t *testing.T) {
	// Independent proposals against a snapshot containing only the old generation.
	old := []Spec{{ID: "seedance-2.5", Family: "seedance", Priority: 10}}
	if computeDisplayPriority("seedance-2.7", "seedance", old) >= computeDisplayPriority("seedance-2.6", "seedance", old) {
		t.Fatal("concurrent new releases must not share a priority")
	}
	models := []Spec{
		{ID: "seedance-2.5", Family: "seedance", Priority: 10},
		{ID: "seedance-2.5-flash", Family: "seedance", Priority: 50},
		{ID: "seedance-2.6-jm", Family: "seedance", Priority: 8},
		{ID: "seedance-2.6", Family: "seedance", Priority: 9},
		{ID: "seedance-2.6-flash", Family: "seedance", Priority: 49},
		{ID: "seedance-2.7", Family: "seedance"},
		{ID: "seedance-2.10", Family: "seedance"},
		{ID: "kling-4.5", Family: "kling"},
	}
	last := 0
	for _, suffix := range []string{"3.0", "2.10", "2.7", "2.6", "2.6-pro", "2.6-flash", "2.6-portrait", "2.6-jm", "2.6-ref", "2.6-fast", "2.6-mini", "2.6-other", "2.5"} {
		id := "seedance-" + suffix
		got := computeDisplayPriority(id, "seedance", models)
		slices.Reverse(models)
		if got <= last || got >= 1<<31-1 || got != computeDisplayPriority(id, "seedance", models) {
			t.Fatalf("%s: priority %d after %d", id, got, last)
		}
		last = got
	}
	for _, next := range [][2]string{{"kling-4.5", "kling"}, {"happywan-1.0", "happywan"}, {"wan-3.0", "wan"}} {
		got := computeDisplayPriority(next[0], next[1], models)
		if got <= last || got >= 1<<31-1 {
			t.Fatalf("%s: priority %d not strictly after %d within int32", next[0], got, last)
		}
		last = got
	}
}

func TestT01T02T03FamilyPolicy(t *testing.T) {
	for _, tt := range []struct {
		id, label string
		frames    bool
	}{{"seedance-2.7", "Seedance 2.7", true}, {"seedance-2.7-flash", "Seedance 2.7 Flash", true}, {"seedance-2.7-portrait", "Seedance 2.7 Portrait（人像免审）", true}, {"kling-5.0", "可灵 5.0", true}, {"kling-5.0-ref", "可灵 5.0 多图参考版", false}} {
		t.Run(tt.id, func(t *testing.T) {
			family, _, _ := strings.Cut(tt.id, "-")
			m := Spec{ID: tt.id, Family: family, Adapter: adapter(family), Status: "active", Min: 4, Max: 15, Images: 6, Audios: 3, Videos: 2, Combined: true, Res: []string{"720p"}}
			old := m
			old.ID = family + "-2.6"
			if variant(tt.id) != "" {
				old.ID += "-" + variant(tt.id)
			}
			other := old
			other.ID = family + "-2.5"
			other.Max = 120
			bad := old
			bad.Adapter = "wrong"
			bad.ID = strings.Replace(old.ID, "2.6", "2.65", 1)
			got, ok := templateFor(tt.id, family, []Spec{bad, other, old})
			if !ok || got.ID != old.ID {
				t.Fatalf("wrong template: %s", got.ID)
			}
			if enforceFamily(&m) != nil || m.Frames != tt.frames || m.Exclusive != tt.frames || !m.Media || m.Combined || family == "kling" && (m.Videos != 0 || m.Audios != 0) {
				t.Fatal(m)
			}
			metadata(&m)
			if m.Label != tt.label || m.Best == "" || !slices.Contains(m.Tags, "最高720P") {
				t.Fatal(m)
			}
		})
	}
	// New variant (e.g. seedance-2.6-jm) infers per-second when under ¥1 and falls back to same-family base template.
	base26 := Spec{ID: "seedance-2.6", Family: "seedance", Adapter: "cc_seedance_v1", Status: "active", Min: 4, Max: 30, Res: []string{"720p"}}
	if got, ok := templateFor("seedance-2.6-jm", "seedance", []Spec{base26}); !ok || got.ID != "seedance-2.6" {
		t.Fatalf("expected base fallback template for new variant, got %+v %v", got, ok)
	}
	rowJM, ok := normalizeOffer(offer{Name: "cc-sd2.6-jm-720", Price: 0.30, Groups: []string{"default"}, Description: "即梦稳定渠道，4-30s，720p，30图10音频0视频"}, 1)
	if !ok {
		t.Fatal("normalize jm offer")
	}
	if sku := discover("cc-sd2.6-jm-720", rowJM); sku.Model != "seedance-2.6-jm" || sku.Unit != "second" || sku.Res != "720p" {
		t.Fatalf("expected ¥0.30 non-fixed jm offer to resolve as per-second: %+v", sku)
	}
	rowAmbiguous, _ := normalizeOffer(offer{Name: "cc-sd2.6-jm-720", Price: 3.50, Groups: []string{"default"}, Description: "即梦稳定渠道，4-30s，720p"}, 1)
	if sku := discover("cc-sd2.6-jm-720", rowAmbiguous); sku.Unit != "" {
		t.Fatalf("expected >= ¥1 ambiguous new variant without unit to stay unresolved: %+v", sku)
	}
	jm := Spec{ID: "seedance-2.6-jm", Family: "seedance", Adapter: "cc_seedance_v1", Min: 4, Max: 30, Res: []string{"720p"}}
	metadata(&jm)
	if jm.Label != "Seedance 2.6" {
		t.Fatalf("unexpected jm label: %s", jm.Label)
	}
	pro26 := Spec{ID: "seedance-2.6", Family: "seedance", Adapter: "cc_seedance_v1", Min: 5, Max: 30, Res: []string{"720p"}}
	metadata(&pro26)
	if pro26.Label != "Seedance 2.6 Pro" {
		t.Fatalf("unexpected 2.6 label: %s", pro26.Label)
	}
	flashNV := Spec{ID: "seedance-2.5-flash-nv", Family: "seedance", Adapter: "cc_seedance_v1", Min: 5, Max: 30, Res: []string{"480p"}}
	metadata(&flashNV)
	if flashNV.Label != "Seedance 2.5 Flash Lite" {
		t.Fatalf("unexpected flash-nv label: %s", flashNV.Label)
	}
	// Legacy auto-generated labels are upgraded cleanly without overwriting custom labels.
	legacyJM := Spec{ID: "seedance-2.6-jm", Family: "seedance", Adapter: "cc_seedance_v1", Label: "Seedance 2.6 即梦版", Min: 4, Max: 30, Res: []string{"720p"}}
	metadata(&legacyJM)
	if legacyJM.Label != "Seedance 2.6" {
		t.Fatalf("expected legacy jm label upgrade, got: %s", legacyJM.Label)
	}
	legacyNV := Spec{ID: "seedance-2.5-flash-nv", Family: "seedance", Adapter: "cc_seedance_v1", Label: "Seedance 2.5 flash-nv", Min: 5, Max: 30, Res: []string{"480p"}}
	metadata(&legacyNV)
	if legacyNV.Label != "Seedance 2.5 Flash Lite" {
		t.Fatalf("expected legacy flash-nv label upgrade, got: %s", legacyNV.Label)
	}
	custom26 := Spec{ID: "seedance-2.6", Family: "seedance", Adapter: "cc_seedance_v1", Label: "自定义旗舰名", Min: 5, Max: 30, Res: []string{"720p"}}
	metadata(&custom26)
	if custom26.Label != "自定义旗舰名" {
		t.Fatalf("custom label must be preserved, got: %s", custom26.Label)
	}
}

func TestT04T05ExpansionAndReadback(t *testing.T) {
	for _, res := range []string{"1080p", "4k"} {
		t.Run(res, func(t *testing.T) {
			b, c := approved()
			p, z := candidate(t, b, c, "cc-sd2.6-"+strings.TrimSuffix(res, "p"), "0.6")
			if p.Action != "upsert_model" || p.Kind != "扩档" || p.Risk != plugin.L2 || len(z.SKUs) != 2 || !slices.Equal(z.Model.Res, []string{"720p", res}) || z.Updates[0].Tiers["720p"] != "0.678900" || z.Updates[0].Tiers[res] != "1.08" || !slices.Contains(z.Model.Tags, "人工标签") || !strings.HasPrefix(z.Model.Best, "人工说明") || !z.Model.Frames || !z.Model.Exclusive {
				t.Fatal(string(p.Video))
			}
			if res == "4k" && (!strings.Contains(z.Model.Best, fourK) || !slices.Contains(z.Model.Tags, "最高4K") || slices.Contains(z.Model.Tags, "最高720P")) {
				t.Fatal(z.Model)
			}
			g := b.Groups[0]
			g.Revision = 3
			g.Cards[0].Revision = 3
			g.Cards[0].CardRevision = 3
			g.Cards[0].Tiers = z.Updates[0].Tiers
			verify := func(m Spec, x []SKU) bool {
				return (&Plugin{}).Verify(p, plugin.MainCatalog{Groups: plugin.JSON([]Group{g}), Registry: plugin.JSON(Registry{[]Spec{m}, x})}, map[string]int64{"50:" + m.ID: 3})
			}
			if !verify(z.Model, z.SKUs) {
				t.Fatal("valid projection rejected")
			}
			g.Cards[0].CardRevision = 1
			if verify(z.Model, z.SKUs) {
				t.Fatal("stale card revision")
			}
			g.Cards[0].CardRevision = 3
			for _, edit := range []func(*Spec){func(m *Spec) { m.Status = "canary" }, func(m *Spec) { m.Exclusive = false }, func(m *Spec) { m.Frames = false }, func(m *Spec) { m.Label = "wrong" }, func(m *Spec) { m.Best = "" }, func(m *Spec) { m.Tags = nil }, func(m *Spec) { m.Res = m.Res[:1] }} {
				m := z.Model
				edit(&m)
				if verify(m, z.SKUs) {
					t.Fatal("spec drift")
				}
			}
			if verify(z.Model, z.SKUs[:1]) || verify(z.Model, append(slices.Clone(z.SKUs), z.SKUs[0])) {
				t.Fatal("sku set drift")
			}
			z.SKUs[0].Material = "all"
			if verify(z.Model, z.SKUs) {
				t.Fatal("material drift")
			}
		})
	}
}

func TestT06T10InternalAndManual(t *testing.T) {
	for _, owner := range []string{"manual", "dispatch"} {
		b, c := approved()
		b.Groups[0].Cards[0].Owner = owner
		p, z := candidate(t, b, c, "cc-sd2.6-t-720", "4")
		if p.Kind != "路由更新" || z.Model.Mode != "per_second" || len(z.Updates) != 1 || z.Updates[0].Allow != "keep" || strings.Contains(string(p.Video), "expected_card") || (&Plugin{}).CheckPlan(p, "1") != nil {
			t.Fatal(string(p.Video))
		}
		if owner == "manual" {
			if len(z.Updates[0].Tiers) > 0 || !strings.Contains(p.Summary, "8–30s") || !strings.Contains(p.Summary, "14–30s") {
				t.Fatal(p.Summary)
			}
		} else {
			// Dispatch-managed card was 0.6789/s (¥20.37 at 30s vs ¥4.00 backup -> +409% overpriced):
			// upgrades under L2 to a compliant hybrid ramp without flat cap.
			if p.Risk != plugin.L2 || z.Updates[0].Tiers["720p"] != "0.54" || z.Updates[0].Tiers["720p:base"] != "7.20" || z.Updates[0].Tiers["720p:step"] != "0.16" {
				t.Fatalf("expected L2 hybrid ramp repricing on overpriced dispatch card, got risk=%v tiers=%v", p.Risk, z.Updates[0].Tiers)
			}
		}
		if !coverage(z, "720p", Price{PerSec: "0.68", Min: 4}, "1") {
			t.Fatal("nv not usable")
		}
		z.Model.Videos = 1
		if coverage(z, "720p", Price{PerSec: "0.68", Min: 4}, "1") {
			t.Fatal("missing video coverage")
		}
	}
}

func TestT07T08T20Offers(t *testing.T) {
	for _, id := range []string{"cc-sd2-fast-720", "cc-sd2-mini-480", "cc-sd2-mini-720"} {
		if discover(id, offer{}).Unit != "request" {
			t.Fatal(id)
		}
	}
	if discover("cc-sd2.7-mini-720", offer{}).Unit != "" || discover("cc-sd2.7-720", offer{Unit: "request"}).Unit != "request" {
		t.Fatal("unit guessing")
	}
	reg := Registry{}
	for _, id := range []string{"kling-4.5", "kling-4.5-ref"} {
		reg.Models = append(reg.Models, Spec{ID: id, Family: "kling", Status: "active"})
		reg.SKUs = append(reg.SKUs, SKU{ID: "cc-kling-4.5-t-480", Model: id, Unit: "request", Status: "active", Cost: "1", Res: "480p"})
	}
	for _, id := range []string{"sd-2.5-d2", "sd-2.5-d3", "sd-2-c4"} {
		reg.SKUs = append(reg.SKUs, SKU{ID: id, Model: "kling-4.5", Unit: "second", Status: "active", Cost: "1", Res: "720p"})
	}
	rows := []offer{}
	for _, x := range reg.SKUs {
		rows = append(rows, offer{Name: x.ID, Price: 1.2345675, Groups: []string{"default"}, Description: "10视频"})
	}
	rows = append(rows, offer{Name: "sd-2-c4", Groups: []string{"default"}, Price: 2}, offer{Name: "cc-sd2.7-720", Groups: []string{"other"}, Price: 1})
	snap := plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(reg)}}
	v := &Plugin{}
	for _, ratio := range []float64{0, -1, 1, 3} {
		snap.Raw = plugin.JSON(map[string]any{"success": true, "group_ratio": map[string]float64{"default": ratio}, "data": rows})
		obs, e := v.Normalize(snap)
		if ratio <= 0 {
			if e == nil {
				t.Fatal("invalid ratio")
			}
			continue
		}
		if e != nil || len(obs) != 4 || obs[0].Model == obs[1].Model {
			t.Fatal(e, obs)
		}
		for _, o := range obs {
			if o.SKU == "sd-2-c4" || o.Costs[0] != map[float64]N{1: "1.234568", 3: "3.703703"}[ratio] {
				t.Fatal(o)
			}
		}
	}
	for _, s := range []string{"0视频", "（0 视频）", "10视频", "20 视频"} {
		o, ok := normalizeOffer(offer{Description: s, Price: 1, Groups: []string{"default"}}, 1)
		if !ok || (o.material == "nv") != (s == "0视频" || s == "（0 视频）") {
			t.Fatal(s)
		}
	}
	snap.Catalog.CatalogState = "stale"
	if _, e := v.Normalize(snap); e == nil {
		t.Fatal("expired feed")
	}
}

func TestT25T26RestoreAndNotice(t *testing.T) {
	b, _ := approved()
	m := b.Model
	m.Status = "canary"
	b.Groups[0].Canary = true
	b.Groups[0].Cards[0].Owner = "manual"
	v := &Plugin{}
	p, e := v.delistProposal(plugin.Observation{Model: m.ID, Missing: true, Risk: plugin.L2}, []Spec{m}, b.Groups)
	if e != nil {
		t.Fatal(e)
	}
	var d Payload
	_ = json.Unmarshal(p.Video, &d)
	if d.PlazaNoticeDays == nil || *d.PlazaNoticeDays != 14 {
		t.Fatal("notice")
	}
	at := time.Now().UTC()
	end := at.AddDate(0, 0, 14)
	m.DelistedAt = &at
	m.PlazaNoticeUntil = &end
	m.Status = "delisted"
	m.PreDelist = "canary"
	b.Model = m
	b.Groups[0].Allow = nil
	b.Groups[0].Revision = 3
	b.Groups[0].Cards[0].Revision = 3
	if !verifyDelist(d, []Spec{m}, b.Groups, map[string]int64{"50:" + m.ID: 3}) {
		t.Fatal("14-day proof")
	}
	early := end.Add(-time.Second)
	m.PlazaNoticeUntil = &early
	if verifyDelist(d, []Spec{m}, b.Groups, map[string]int64{"50:" + m.ID: 3}) {
		t.Fatal("wrong deadline")
	}
	snap := plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs}), Groups: plugin.JSON(b.Groups), PriorDelist: p.Video}, Raw: []byte(`{"success":true,"data":[{"model_name":"cc-sd2.6-720","model_price":0.30,"description":"0视频","enable_groups":["default"]}]}`)}
	obs, e := v.Normalize(snap)
	if e != nil || len(obs) != 1 || !obs[0].Restore {
		t.Fatal(e, obs)
	}
	ps, e := v.Propose(t.Context(), obs, snap.Catalog)
	if e != nil || len(ps) != 1 || ps[0].Action != "restore_model" || ps[0].Risk != plugin.L2 || v.CheckPlan(ps[0], "1") != nil {
		t.Fatal(e, ps)
	}
	var z Payload
	_ = json.Unmarshal(ps[0].Video, &z)
	if z.Model.Status != "canary" || z.Model.DelistedAt != nil || z.Model.PlazaNoticeUntil != nil || z.Model.ReplacementModel != "" || len(z.Updates) != 1 || z.Updates[0].ID != 50 || len(z.Updates[0].Tiers) != 0 || z.Updates[0].Allow != "add" {
		t.Fatal(z)
	}
	if _, e = restore(obs, b, nil); e == nil {
		t.Fatal("guessed grant")
	}
	g := b.Groups[0]
	g.Revision++
	g.Allow = []string{m.ID}
	g.Cards = slices.Clone(g.Cards)
	g.Cards[0].Revision++
	c := plugin.MainCatalog{Groups: plugin.JSON([]Group{g}), Registry: plugin.JSON(Registry{[]Spec{z.Model}, b.SKUs})}
	revs := map[string]int64{"50:" + m.ID: 4}
	if !v.Verify(ps[0], c, revs) {
		t.Fatal("lost original manual grant")
	}
	c.Groups = plugin.JSON([]Group{g, {ID: 99, Managed: true, Allow: []string{m.ID}}})
	if v.Verify(ps[0], c, revs) {
		t.Fatal("added an unrelated grant")
	}
}

func TestSegmentedCoverageAndPolicyProjection(t *testing.T) {
	b, _ := approved()
	a := b.SKUs[0]
	z := a
	a.Max = 12
	z.ID = "second"
	z.Min = 13
	z.Cost = "0.4"
	p := Payload{Model: b.Model, SKUs: []SKU{a, z}}
	if x, ok := primarySKU(p, a.Res); !ok || x.ID != z.ID {
		t.Fatal(x)
	}
	p.SKUs[1].Min++
	if _, ok := primarySKU(p, a.Res); ok {
		t.Fatal("duration gap")
	}
	p.SKUs[1].Min--
	p.SKUs[1].Ratios = []string{"16:9"}
	if _, ok := primarySKU(p, a.Res); ok {
		t.Fatal("ratio gap")
	}
	s := plugin.UpstreamSnapshot{Raw: []byte(`{"success":true,"data":[{"model_name":"cc-sd2.6-720","description":"0视频","model_price":0.3,"enable_groups":["default"]}]}`), Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs})}}
	v := &Plugin{}
	policy := func() string {
		s.Catalog.Groups = plugin.JSON(b.Groups)
		obs, err := v.Normalize(s)
		if err != nil || len(obs) != 1 {
			t.Fatal(err)
		}
		var report map[string]any
		if json.Unmarshal(v.Availability(s, obs), &report) != nil || report["catalog_state"] != "unknown" || report["routable_offers"] != nil {
			t.Fatal(report)
		}
		return obs[0].Policy
	}
	x := policy()
	b.Groups[0].Revision++
	b.Groups[0].Cards[0].Revision++
	b.Groups[0].Allow = append(b.Groups[0].Allow, "other")
	if policy() != x {
		t.Fatal("sibling CAS reset stability")
	}
	b.Groups[0].Cards[0].Owner = "manual"
	if policy() == x {
		t.Fatal("manual takeover not detected")
	}
}

func TestT30StableDigestsAndRepair(t *testing.T) {
	b, c := approved()
	p, _ := candidate(t, b, c, "cc-sd2.6-720", "0.40")
	old, price := digests(b.SKUs)
	if p.Risk != plugin.L1 || p.Action != "update_price" || old != p.StructureHash || price == p.CostHash {
		t.Fatal(p.Kind)
	}
	var xs []SKU
	for n := range 10 {
		x := b.SKUs[0]
		x.ID = fmt.Sprint(n)
		xs = append(xs, x)
	}
	s, h := digests(xs)
	for range 30 {
		rand.Shuffle(len(xs), func(i, j int) { xs[i], xs[j] = xs[j], xs[i] })
		a, d := digests(xs)
		if s != a || h != d {
			t.Fatal("unstable digests")
		}
	}
	b.Model.Frames = false
	b.Model.Label = b.Model.ID
	b.Model.Best = ""
	b.Model.Tags = nil
	p, z := candidate(t, b, c, "cc-sd2.6-720", "0.30")
	if p.Kind != "规格修复" || p.Risk != plugin.L2 || !z.Model.Frames || needsRepair(z.Model) || len(z.Updates[0].Tiers) > 0 {
		t.Fatal(string(p.Video))
	}
}

func TestT30SameInputSamePayloadAndSummary(t *testing.T) {
	b, c := approved()
	rows := []offer{
		{Name: "cc-sd2.6-720", Price: 0.3, Groups: []string{"default"}},
		{Name: "cc-sd2.6-1080", Price: 0.4, Groups: []string{"default"}},
		{Name: "cc-sd2.6-4k", Price: 0.5, Groups: []string{"default"}},
		{Name: "cc-sd2.6-t-720", Price: 4, Groups: []string{"default"}},
	}
	rows = append(rows, rows[1])
	s := plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs}), Groups: plugin.JSON(b.Groups)}}
	v := &Plugin{}
	var canonical string
	for n := range 32 {
		rand.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		s.Raw = plugin.JSON(map[string]any{"data": rows, "success": true})
		obs, err := v.Normalize(s)
		if err != nil || len(obs) != 4 {
			t.Fatal(err, obs)
		}
		p, err := v.compile(t.Context(), obs, nil, b, c)
		if err != nil || p.Kind != "扩档" || p.Required != 2 {
			t.Fatal(err, p.Kind)
		}
		got := string(p.Video) + p.Summary + p.StructureHash + p.CostHash
		if n > 0 && got != canonical {
			t.Fatal("non-deterministic proposal")
		}
		canonical = got
	}
}
