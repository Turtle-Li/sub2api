package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

type auditFeed struct {
	localSource
	fails, calls int
}

func (f *auditFeed) Fetch(ctx context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	f.calls++
	if f.fails > 0 {
		f.fails--
		return plugin.UpstreamSnapshot{}, errors.New("temporary catalog failure")
	}
	return f.localSource.Fetch(ctx, c)
}

func auditFixture(t *testing.T, id string) (*Kernel, *siteFixture, *auditFeed) {
	t.Helper()
	site := newSite(t, "")
	m := site.reg.Models[0]
	m.ID, m.Label = id, id
	var skus []videocc.SKU
	var rows []map[string]any
	add := func(sku, res, unit string, cost videocc.N) {
		skus = append(skus, videocc.SKU{ID: sku, Model: id, Res: res, Unit: unit, Granularity: "per_" + unit, Material: "all", Min: m.Min, Max: m.Max, Status: "active", Cost: cost})
		rows = append(rows, map[string]any{"model_name": sku, "model_price": cost, "enable_groups": []string{"default"}, "upstream_unit": unit})
	}
	var prices map[string]videocc.N
	switch id {
	case "happywan-1.0-prime":
		m.Family, m.Adapter, m.Max, m.Res = "happywan", "cc_happywan_v1", 45, []string{"1080p"}
		add("happywan-prime-1080", "1080p", "second", "0.54")
		add("cc-happywan-prime-t-1080", "1080p", "request", "4.00")
		prices = map[string]videocc.N{"1080p": "0.98"}
	case "seedance-2.0":
		m.Max, m.Mode, m.Res = 15, "base_plus_second", []string{"480p", "720p"}
		add("cc-sd2-480", "480p", "request", "1.50")
		add("cc-sd2-720", "720p", "request", "2.80")
		prices = map[string]videocc.N{"480p:base": "4.30", "480p:step": "0.08", "720p:base": "4.20", "720p:step": "0.15"}
	case "kling-4.5":
		m.Family, m.Adapter, m.Mode, m.Min, m.Default, m.Max, m.Res = "kling", "cc_kling_v1", "base_plus_second", 10, 10, 45, []string{"480p"}
		add("cc-kling-4.5-t-480", "480p", "request", "2.90")
		prices = map[string]videocc.N{"480p:base": "5.30", "480p:step": "0.06"}
	default:
		add("cc-sd2.6-720", "720p", "second", "0.30")
		prices = map[string]videocc.N{"720p": "0.54"}
	}
	site.reg = videocc.Registry{Models: []videocc.Spec{m}, SKUs: skus}
	site.group.Allow = []string{id}
	site.group.Cards = []videocc.Card{{Model: id, Owner: "dispatch", Mode: m.Mode, Currency: "CNY", Revision: 1, CardRevision: 1, Hash: "old", Tiers: prices}}
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	k.DailyAuditEnabled, k.DailyAuditHour, k.Mode = true, 9, "l1"
	k.PollRetryDelays = []time.Duration{0, 0}
	src := &auditFeed{localSource: localSource{Plugin: k.Sources["video.cc"].(*videocc.Plugin), feed: string(plugin.JSON(map[string]any{"success": true, "data": rows}))}}
	k.Sources["video.cc"] = src
	return k, site, src
}

func TestDailyAuditApprovalAndRecovery(t *testing.T) {
	for id, reason := range map[string]string{"happywan-1.0-prime": "severe_overprice", "seedance-2.0": "ladder_inversion", "kling-4.5": "ramp_imbalance"} {
		t.Run(id, func(t *testing.T) {
			k, site, src := auditFixture(t, id)
			if reason != "ramp_imbalance" {
				for _, res := range site.reg.Models[0].Res {
					if _, err := k.DB.Exec("INSERT INTO sku_stability_state(source,sku,tier,last_change,last_drop) VALUES('video.cc',?,?,unixepoch()-3600,unixepoch()-3600)", id+"|"+res, id+":"+res); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx := t.Context()
			if err := k.runDailyAudit(ctx, time.Date(2026, 12, 31, 9, 0, 0, 0, shanghai)); err != nil {
				t.Fatal(err)
			}
			p, _, err := k.DB.Pending("plan1")
			if err != nil || p.Mode != "l2" || p.Risk != plugin.L2 || site.applies != 0 || site.cards != 1 || len(site.alerts) != 1 || !strings.Contains(site.alerts[0], id) {
				t.Fatalf("approval=%v reason=%s plans=%v alerts=%v cards=%d", err, p.Reason, site.plans, site.alerts, site.cards)
			}
			var z videocc.Payload
			if json.Unmarshal(p.Video, &z) != nil || len(z.Updates) != 1 {
				t.Fatal("invalid audit plan")
			}
			for _, res := range z.Model.Res {
				if p.RepriceReasons[id+":"+res+"#50"] != reason {
					t.Fatal(p.RepriceReasons)
				}
			}
			tiers := z.Updates[0].Tiers
			switch id {
			case "happywan-1.0-prime":
				if tiers["1080p"] != "0.98" || tiers["1080p:base"] != "7.20" || tiers["1080p:step"] != "0.10" {
					t.Fatal(tiers)
				}
			case "seedance-2.0":
				if tiers["480p:base"] != "2.30" || tiers["480p:step"] != "0.18" || tiers["720p:step"] != "0.34" {
					t.Fatal(tiers)
				}
			case "kling-4.5":
				if tiers["480p:base"] != "4.40" || tiers["480p:step"] != "0.11" {
					t.Fatal(tiers)
				}
			}
			if err := k.poll(ctx, src); err != nil {
				t.Fatal(err)
			}
			if err := k.Decide(ctx, click(t, k, "plan1"), ref("daily")); err != nil {
				t.Fatal(err)
			}
			receipt, err := k.DB.Lookup(ctx, "plan1")
			if err != nil || receipt.State != "verified" || site.applies != 1 {
				t.Fatal(err, receipt.State, site.applies)
			}
			if err := k.DB.Set("daily_price_audit:force", "1"); err != nil {
				t.Fatal(err)
			}
			if err := k.runDailyAudit(ctx, time.Now()); err != nil || site.cards != 1 || !strings.Contains(site.alerts[len(site.alerts)-1], "审核通过") {
				t.Fatal(err, site.alerts)
			}
		})
	}
}

func TestDailyAuditScheduleAndRetry(t *testing.T) {
	k, site, src := auditFixture(t, "seedance-2.6")
	ctx := t.Context()
	at := time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC)
	if err := k.runDailyAudit(ctx, at.Add(-time.Second)); err != nil || src.calls != 0 {
		t.Fatal(err, src.calls)
	}
	src.fails = 3
	if err := k.runDailyAudit(ctx, at); err == nil || src.calls != 3 {
		t.Fatal(err, src.calls)
	}
	if date, err := k.DB.Meta("daily_price_audit:last_date"); err != nil || date != "" {
		t.Fatal(err, date)
	}
	for _, now := range []time.Time{at, at.Add(time.Hour), at.Add(24 * time.Hour)} {
		if err := k.runDailyAudit(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if len(site.alerts) != 2 || !strings.Contains(site.alerts[0], "审核通过（2026-12-31）") || !strings.Contains(site.alerts[1], "2027-01-01") || src.calls != 5 || site.cards != 0 {
		t.Fatal(site.alerts, src.calls)
	}
	if err := k.DB.Set("daily_price_audit:force", "1"); err != nil {
		t.Fatal(err)
	}
	if err := k.runDailyAudit(ctx, at.Add(24*time.Hour)); err != nil || src.calls != 6 {
		t.Fatal(err, src.calls)
	}
	if flag, err := k.DB.Meta("daily_price_audit:force"); err != nil || flag != "" {
		t.Fatal(flag, err)
	}
	if summary, err := k.DB.Meta("daily_price_audit:last_summary"); err != nil || summary != site.alerts[2] {
		t.Fatal(err, summary)
	}
	k.DailyAuditEnabled = false
	if err := k.runDailyAudit(ctx, at.Add(48*time.Hour)); err != nil || src.calls != 6 {
		t.Fatal(err)
	}
}

func TestDailyAuditReadOnlyCards(t *testing.T) {
	for _, manual := range []bool{true, false} {
		k, site, _ := auditFixture(t, "kling-4.5")
		k.DailyAuditHour = 0
		until := time.Now().Add(time.Hour)
		want := "锁定卡"
		if manual {
			site.group.Cards[0].Owner = "manual"
			want = "人工卡"
		} else {
			site.group.Cards[0].Lock = &until
		}
		if err := k.runDailyAudit(t.Context(), time.Now()); err != nil || len(site.alerts) != 1 || !strings.Contains(site.alerts[0], want) || len(site.plans) != 0 || site.cards != 0 || site.applies != 0 {
			t.Fatal(err, site.alerts, site.plans)
		}
	}
}
