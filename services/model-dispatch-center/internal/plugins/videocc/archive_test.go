package videocc

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestTierArchiveRestoreAndReadback(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.36", "1080p": "0.47"}, "720p", "1080p")
	b.Groups[0].Cards[0].Owner = "dispatch"
	low := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.20")
	high := channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.30")
	p := replay(t, b, low)[0]
	var z Payload
	v := &Plugin{}
	if !p.PureArchive || p.Required != 3 || p.Kind != "档位归档" || json.Unmarshal(p.Video, &z) != nil || v.CheckPlan(p, "1") != nil || len(z.Updates[0].Tiers) != 0 || len(z.SKUs) != 2 || len(z.Model.ArchivedResolutions) != 1 {
		t.Fatal(p.Summary, string(p.Video))
	}
	if !slices.Equal(z.Model.Tags, b.Model.Tags) || z.Model.Best != b.Model.Best {
		t.Fatal("pure archive changed metadata")
	}
	at := time.Now().UTC().Add(2 * time.Second)
	z.Model.ArchivedResolutions["1080p"] = at
	archiveSKUs(z.SKUs, z.Model.ArchivedResolutions)
	i := slices.IndexFunc(z.SKUs, func(x SKU) bool { return x.Res == "1080p" })
	if i < 0 || z.SKUs[i].Status != "archived" || !at.Equal(*z.SKUs[i].ArchivedAt) {
		t.Fatal(z.SKUs)
	}
	g := b.Groups[0]
	g.Revision = g.revisionFor(b.Model.ID) + 1
	g.Cards = slices.Clone(g.Cards)
	g.Cards[0].Revision = g.Revision
	verify := func() bool {
		return v.Verify(p, plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{z.Model}, z.SKUs}), Groups: plugin.JSON([]Group{g})}, map[string]int64{"50:" + b.Model.ID: g.Revision})
	}
	if !verify() {
		t.Fatal("server-stamped time not accepted", string(p.Video))
	}
	mismatch := at.Add(time.Hour)
	z.SKUs[i].ArchivedAt = &mismatch
	if verify() {
		t.Fatal("mismatched SKU timestamp accepted")
	}
	z.SKUs[i].ArchivedAt = &at
	archived := baseline{Model: z.Model, SKUs: z.SKUs, Groups: []Group{g}}
	for _, price := range []float64{.3, .302, .41} {
		high.Price = price
		z = Payload{}
		p = replay(t, archived, low, high)[0]
		if p.PureArchive || p.Kind != "档位恢复" || p.Risk != plugin.L2 || json.Unmarshal(p.Video, &z) != nil || v.CheckPlan(p, "1") != nil || !slices.Equal(z.Model.Res, b.Model.Res) || len(z.Model.ArchivedResolutions) > 0 || len(z.SKUs) != 2 || z.SKUs[i].Status != "active" || z.SKUs[i].ArchivedAt != nil {
			t.Fatal(p.Summary, string(p.Video))
		}
		if price < .31 && len(z.Updates[0].Tiers) != 0 {
			t.Fatal("unnecessary repricing", z.Updates)
		}
		if price > .4 && (!plugin.Positive(z.Updates[0].Tiers["1080p"]) || !Floor(z.Updates[0].Tiers["1080p"], "0.41", "1")) {
			t.Fatal("unsafe restore", z.Updates)
		}
	}
	archived.Groups[0].Cards[0].Owner = "manual"
	p = replay(t, archived, low, high)[0]
	if p.Risk != plugin.L3 || p.PureArchive {
		t.Fatal("manual price overwritten", p.Summary)
	}
}

func TestCleanupOnlyAtExpiryAndStillMissing(t *testing.T) {
	v := &Plugin{}
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.36", "1080p": "0.47"}, "720p")
	low := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.20")
	high := channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.30")
	at := time.Now().UTC().Add(-7*24*time.Hour + time.Minute)
	b.Model.ArchivedResolutions = map[string]time.Time{"1080p": at}
	archiveSKUs(b.SKUs, b.Model.ArchivedResolutions)
	find := func(rows ...offer) []plugin.Observation {
		t.Helper()
		s := plugin.UpstreamSnapshot{Raw: plugin.JSON(map[string]any{"success": true, "data": rows}), Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs}), Groups: plugin.JSON(b.Groups)}}
		oo, e := v.Normalize(s)
		if e != nil {
			t.Fatal(e)
		}
		return slices.DeleteFunc(oo, func(o plugin.Observation) bool { return o.CleanupKey == "" })
	}
	if len(find(low)) != 0 {
		t.Fatal("early cleanup")
	}
	at = at.Add(-time.Minute)
	b.Model.ArchivedResolutions["1080p"] = at
	archiveSKUs(b.SKUs, b.Model.ArchivedResolutions)
	conflict := high
	conflict.Price = .31
	if len(find(low, high)) != 0 || len(find(low, high, conflict)) != 0 {
		t.Fatal("returned or conflicting SKU treated as absent")
	}
	v.ArchiveRetentionDays = 8
	if len(find(low)) != 0 {
		t.Fatal("ignored retention")
	}
	v.ArchiveRetentionDays = 1
	oo := find(low)
	if len(oo) != 1 {
		t.Fatal(oo)
	}
	p, e := v.cleanup(oo[0], b)
	p.Before = plugin.JSON(b)
	var z Payload
	if e != nil || v.CheckPlan(p, "1") != nil || json.Unmarshal(p.Video, &z) != nil || p.PureArchive || !p.Cleanup() || len(z.SKUs) != 1 || !maps.Equal(z.Updates[0].Tiers, map[string]N{"720p": "0.36"}) || len(z.Model.ArchivedResolutions) != 0 || !strings.Contains(p.Summary, "归档满 7 天") {
		t.Fatal(e, p.Summary, string(p.Video))
	}
	z.Updates[0].Tiers["720p"] = "0.37"
	p.Video = plugin.JSON(z)
	if v.CheckPlan(p, "1") == nil {
		t.Fatal("cleanup changed unrelated prices")
	}
	b.Model.Status = "delisted"
	b.Model.DelistedAt = &at
	b.Model.ReplacementModel = "seedance-2.7"
	b.Model.PlazaNoticeUntil = &at
	other := offer{Name: "cc-sd2.7-720", Price: .23, Groups: []string{"default"}}
	oo = find(other)
	if len(oo) != 1 || len(find(low, other)) != 0 {
		t.Fatal(oo)
	}
	p, e = v.cleanup(oo[0], b)
	p.Before = plugin.JSON(b)
	z = Payload{}
	if e != nil || v.CheckPlan(p, "1") != nil || json.Unmarshal(p.Video, &z) != nil || p.Action != "archive_model" || z.Model.Status != "archived" || len(z.Updates)+len(z.SKUs) != 0 || z.Model.PlazaNoticeUntil != nil || z.Model.ReplacementModel != "" {
		t.Fatal(e, p.Summary)
	}
	if !v.Verify(p, plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{z.Model}, b.SKUs}), Groups: plugin.JSON(b.Groups)}, map[string]int64{}) {
		t.Fatal("whole model archive must preserve tariffs and SKU history")
	}
}
