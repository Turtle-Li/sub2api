package videocc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func auditSnapshot(b baseline, rows ...offer) plugin.UpstreamSnapshot {
	return plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{Models: []Spec{b.Model, {ID: "retired", Status: "delisted"}}, SKUs: b.SKUs}), Groups: plugin.JSON(b.Groups)},
		Raw:     plugin.JSON(map[string]any{"success": true, "data": rows}),
	}
}

func TestAuditCatalogLiveEvidence(t *testing.T) {
	v := &Plugin{}
	for _, tc := range []struct {
		code       string
		prices     map[string]N
		unit, cost string
		severe     bool
	}{
		{"invalid_curve", map[string]N{"720p:base": "4.20"}, "request", "2.80", true},
		{"floor_breach", map[string]N{"720p": "0.38"}, "second", "0.30", true},
		{"stale_fallback_ramp", map[string]N{"720p:base": "3.50", "720p:step": "0.25"}, "second", "0.16", false},
		{"severe_overprice", map[string]N{"720p": "1.10"}, "second", "0.30", true},
		{"ramp_imbalance", map[string]N{"720p:base": "4.20", "720p:step": "0.06"}, "request", "2.80", false},
		{"ramp_imbalance", map[string]N{"720p:base": "5.00", "720p:step": "0.30"}, "request", "2.80", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			b := legacy("seedance-2.0", "base_plus_second", 0, tc.prices, "720p")
			b.Model.Max, b.Model.Status = 15, "canary"
			b.Groups[0].Canary = true
			row := channel(&b, "cc-sd2-720", "720p", "all", tc.unit, N(tc.cost))
			if tc.code == "floor_breach" {
				b.SKUs[0].Cost = "0.26"
			} // stale registry would pass
			manual := b.Groups[0]
			manual.ID = 51
			manual.Cards = slices.Clone(manual.Cards)
			manual.Cards[0].Owner = "manual"
			locked := b.Groups[0]
			locked.ID = 52
			locked.Cards = slices.Clone(locked.Cards)
			until := time.Now().Add(time.Hour)
			locked.Cards[0].Lock = &until
			ignored := manual
			ignored.ID, ignored.Canary = 53, false
			b.Groups = append(b.Groups, manual, locked, ignored)
			report, err := v.AuditCatalog(auditSnapshot(b, row))
			if err != nil || report.CheckedModels != 1 || len(report.AuditObs) != 1 {
				t.Fatalf("report %+v err=%v", report, err)
			}
			o := report.AuditObs[0]
			if !o.Structural || o.Internal || o.Risk != plugin.L2 || !strings.HasPrefix(o.Policy, "daily_price_audit:") || rat(o.Costs[0]).Cmp(rat(N(tc.cost))) != 0 {
				t.Fatal(o)
			}
			var matches int
			for _, f := range report.Findings {
				if f.Code != tc.code {
					continue
				}
				matches++
				if f.Severe != tc.severe || f.Actionable != (f.GroupID == 50) || f.Locked != (f.GroupID == 52) || f.Summary == "" || f.GroupID == 53 {
					t.Fatal(f)
				}
			}
			if matches != 3 {
				t.Fatal(report.Findings)
			}
			p := plugin.Proposal{Observations: report.AuditObs, Action: "update_price", Risk: plugin.L2}
			z := Payload{Model: b.Model, SKUs: b.SKUs}
			z.SKUs[0].Cost = o.Costs[0]
			if _, err := v.tariffs(t.Context(), &p, &z, b); err != nil || len(z.Updates) != 1 || z.Updates[0].ID != 50 || p.Risk != plugin.L2 {
				t.Fatal(err, z.Updates, p.Reason)
			}
		})
	}
}

func TestAuditCatalogLadderAndConflict(t *testing.T) {
	v := &Plugin{}
	b := legacy("seedance-2.0", "base_plus_second", 0, map[string]N{"480p:base": "4.20", "480p:step": "0.08", "720p:base": "4.20", "720p:step": "0.15"}, "480p", "720p")
	b.Model.Max = 15
	lo := channel(&b, "cc-sd2-480", "480p", "all", "request", "1.50")
	hi := channel(&b, "cc-sd2-720", "720p", "all", "request", "2.80")
	report, err := v.AuditCatalog(auditSnapshot(b, lo, hi))
	if err != nil || len(report.AuditObs) != 2 || !slices.ContainsFunc(report.Findings, func(f AuditFinding) bool { return f.Code == "resolution_inversion" && f.Severe && f.Actionable }) {
		t.Fatal(err, report.Findings)
	}
	dup := hi
	dup.Price = 3
	report, err = v.AuditCatalog(auditSnapshot(b, lo, hi, dup))
	if err != nil || len(report.AuditObs) > 0 || len(report.Warnings) == 0 {
		t.Fatal(err, report)
	}
}

func TestAuditCatalogRetainsNecessaryLadderLift(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p:base": "6.80", "720p:step": "0.24", "1080p:base": "6.81", "1080p:step": "0.48"}, "720p", "1080p")
	b.Model.Min = 5
	lo := channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	hi := channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.25")
	report, err := (&Plugin{}).AuditCatalog(auditSnapshot(b, lo, hi))
	if err != nil || len(report.Findings) != 0 || len(report.AuditObs) != 0 {
		t.Fatal(report.Findings, err)
	}
}
