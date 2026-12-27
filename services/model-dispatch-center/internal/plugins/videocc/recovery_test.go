package videocc

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func arbitration(decision string, keep, allow []string) remediationResponse {
	return remediationResponse{Decision: decision, ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "对照同族主力成本及覆盖区间后处理", KeepQuarantinedSKUs: keep, AllowSpikeSKUs: allow}
}

func recoveryObservations(t *testing.T, v *Plugin, b baseline, rows []offer) (plugin.MainCatalog, []plugin.Observation) {
	t.Helper()
	cat := plugin.MainCatalog{Registry: plugin.JSON(Registry{[]Spec{b.Model}, b.SKUs}), Groups: plugin.JSON(b.Groups)}
	obs, err := v.Normalize(plugin.UpstreamSnapshot{Catalog: cat, Raw: plugin.JSON(map[string]any{"success": true, "data": rows})})
	if err != nil {
		t.Fatal(err)
	}
	return cat, obs
}

func recoveryProposal(t *testing.T, v *Plugin, cat plugin.MainCatalog, obs []plugin.Observation) (plugin.Proposal, Payload) {
	t.Helper()
	ps, err := v.Propose(t.Context(), obs, cat)
	if err != nil || len(ps) != 1 {
		t.Fatalf("proposals=%d err=%v", len(ps), err)
	}
	p := ps[0]
	var z Payload
	if p.Action != "" {
		if p.Risk != plugin.L2 || json.Unmarshal(p.Video, &z) != nil {
			t.Fatalf("unexpected %s risk=%v", p.Action, p.Risk)
		}
		p.Mode = "l2"
		if err := v.CheckPlan(p, "1"); err != nil {
			t.Fatalf("%s: %v, %s", p.Action, err, p.Video)
		}
	}
	return p, z
}

func TestSeedanceRecoveryAndManualHandoff(t *testing.T) {
	for _, owner := range []string{"dispatch", "manual"} {
		t.Run(owner, func(t *testing.T) {
			b := legacy("seedance-2.6", "per_second", 10, map[string]N{"720p:base": "7.6", "720p:step": "0.12", "1080p": "0.54", "4k": "0.72"}, "720p")
			b.Groups[0].Cards[0].Owner = owner
			at := time.Now().UTC().Add(-2 * time.Hour)
			b.Model.ArchivedResolutions = map[string]time.Time{"1080p": at, "4k": at}
			rows := []offer{channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.16"), channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.20"), channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.30"), channel(&b, "cc-sd2.6-4k", "4k", "all", "second", "0.40")}
			b.SKUs[0].Status = "disabled"
			for _, i := range []int{0, 2, 3} {
				rows[i].Description = "5-30s，10视频，按秒计费"
				b.SKUs[i].Material = "nv"
				if i != 0 {
					b.SKUs[i].Status, b.SKUs[i].ArchivedAt = "archived", &at
				}
			}
			resp := arbitration("remediate_spec", nil, nil)
			resp.SetMinSeconds = intPtr(5)
			v, calls := mockAIPlugin(t, resp)
			cat, obs := recoveryObservations(t, v, b, rows)
			obs = slices.DeleteFunc(obs, func(o plugin.Observation) bool { return o.SKU == rows[1].Name })
			if len(obs) != 3 || !observationsRequireMinSecondsShift(obs, b) {
				t.Fatalf("missing narrowing evidence: %+v", obs)
			}
			for _, o := range obs {
				if o.Risk != plugin.L2 || !o.Structural || o.ModelHasRawL3 || (o.SKU == rows[0].Name) != o.ReenableSKU || (!o.ReenableSKU && o.RestoreRes == "") {
					t.Fatalf("bad restoration: %+v", o)
				}
			}
			if owner == "manual" {
				first, firstCalls := mockAIPlugin(t, arbitration("adopt_manual_card", nil, nil))
				p, z := recoveryProposal(t, first, cat, obs)
				if *firstCalls != 1 || p.Action != "adopt_manual_card" || len(z.SKUs) != 0 || len(z.Updates) != 1 || len(z.Updates[0].Tiers) != 0 {
					t.Fatalf("adoption failed: %s %s", p.Action, p.Reason)
				}
				b.Groups[0].Cards[0].Owner = "dispatch"
				cat.Groups = plugin.JSON(b.Groups)
			}
			p, z := recoveryProposal(t, v, cat, obs)
			if !slices.Contains(z.Model.Tags, "最高4K") || slices.Contains(z.Model.Tags, "最高720P") || !strings.Contains(z.Model.Best, fourK) {
				t.Fatalf("restored metadata: %v %q", z.Model.Tags, z.Model.Best)
			}
			if *calls != 1 || p.Action != "upsert_model" || z.Model.Min != 5 || len(z.Model.ArchivedResolutions) != 0 || !slices.Equal(z.Model.Res, []string{"720p", "1080p", "4k"}) || !strings.Contains(p.Diff, "4–30 秒 → 5–30 秒") || !strings.Contains(p.Diff, "恢复启用") {
				t.Fatalf("calls=%d action=%s reason=%s diff=%s", *calls, p.Action, p.Reason, p.Diff)
			}
			for _, s := range z.SKUs {
				if s.Min != 5 || s.Max != 30 || s.Status != "active" || s.Material != "all" || s.ArchivedAt != nil {
					t.Fatalf("bad return: %+v", s)
				}
			}
			if !priceAt(z.Updates[0].Tiers, z.Model, "720p").HasPerSec() {
				t.Fatalf("ramp not restored: %v", z.Updates)
			}
			if _, ok := v.StripOptionalDecreases(p, cat); ok || *calls != 1 {
				t.Fatal("preserved 720p ramp must not exceed the restored 1080p tariff at 5s")
			}
		})
	}
}

func TestDisabledRecoveryTariffAndHardConflicts(t *testing.T) {
	for _, owner := range []string{"dispatch", "manual", "locked"} {
		t.Run(owner, func(t *testing.T) {
			b := legacy("seedance-2.5", "per_second", 10, map[string]N{"720p:base": "7.60", "720p:step": "0.12"}, "720p")
			b.Model.Status = "canary"
			b.Groups[0].Canary = true
			c := &b.Groups[0].Cards[0]
			if owner == "locked" {
				until := time.Now().Add(time.Hour)
				c.Lock = &until
			} else {
				c.Owner = owner
			}
			rows := []offer{channel(&b, "cc-sd2.5-720", "720p", "all", "second", "0.16"), channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")}
			b.SKUs[0].Status = "disabled"
			b.SKUs[0].Cost, b.SKUs[0].Low, b.SKUs[0].High = "0.40", "0.20", "0.80"
			v, calls := mockAIPlugin(t, arbitration("escalate", nil, nil))
			cat, obs := recoveryObservations(t, v, b, rows)
			p, z := recoveryProposal(t, v, cat, obs)
			if *calls != 0 || p.Action != "upsert_model" || p.Kind != "通道恢复" || !strings.Contains(string(plugin.JSON(p.View)), "恢复启用") || !slices.ContainsFunc(z.SKUs, func(s SKU) bool {
				return s.ID == rows[0].Name && s.Status == "canary" && rat(s.Low).Cmp(rat("0.08")) == 0 && rat(s.High).Cmp(rat("0.32")) == 0
			}) {
				t.Fatalf("recovery: %s %s %s", p.Kind, p.Reason, p.Video)
			}
			if (owner == "dispatch") != priceAt(z.Updates[0].Tiers, z.Model, "720p").HasPerSec() || owner != "dispatch" && len(z.Updates[0].Tiers) != 0 {
				t.Fatalf("wrong ownership: %v", z.Updates)
			}
			for _, bad := range []string{"40-60s", "按次计费", "duplicate"} {
				altered := slices.Clone(rows)
				altered[0].Description = bad
				if bad == "duplicate" {
					altered = append(altered, rows[0])
					altered[2].Price = 0.37
				}
				cat, obs = recoveryObservations(t, v, b, altered)
				p, _ = recoveryProposal(t, v, cat, obs)
				if p.Risk != plugin.L3 || *calls != 0 || p.Action != "" {
					t.Fatalf("%s bypassed L3: %s", bad, p.Reason)
				}
			}
		})
	}
}

func TestRecoveryTariffRiseProtection(t *testing.T) {
	t.Run("request_cost_rise_on_second_return", func(t *testing.T) {
		// The existing ramp covers the floor, but is below the new request target.
		b := legacy("seedance-2.5", "base_plus_second", 10, map[string]N{"720p:base": "7.6", "720p:step": "0.12"}, "720p")
		channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.2")
		channel(&b, "cc-sd2.5-720", "720p", "all", "second", "1.2")
		b.SKUs[1].Status = "disabled"
		z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs)}
		z.SKUs[0].Cost, z.SKUs[1].Status = "4.6", "active"
		v := &Plugin{}
		p := plugin.Proposal{}
		if _, err := v.tariffs(t.Context(), &p, &z, b); err != nil {
			t.Fatal(err)
		}
		if got := priceAt(z.Updates[0].Tiers, z.Model, "720p"); !got.HasRamp() || rat(got.Base).Cmp(rat("8.3")) != 0 {
			t.Fatalf("cost rise skipped: %+v", got)
		}
		until := time.Now().Add(time.Hour)
		b.Groups[0].Cards[0].Lock = &until
		locked := Payload{Model: z.Model, SKUs: slices.Clone(z.SKUs)}
		if _, err := v.tariffs(t.Context(), &plugin.Proposal{}, &locked, b); err == nil || !strings.Contains(err.Error(), "价卡锁定") {
			t.Fatalf("required rise bypassed price lock: %v", err)
		}
	})
	for _, tc := range []struct {
		name, owner string
		step        N
	}{
		{"archive_manual_rise", "manual", "0.6"},
		{"archive_safe_price", "dispatch", "1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := legacy("seedance-2.6", "per_second", 10, map[string]N{"720p": "0.3", "1080p:base": "4", "1080p:step": tc.step}, "720p")
			b.Groups[0].Cards[0].Owner = tc.owner
			at := time.Now().Add(-time.Hour)
			b.Model.ArchivedResolutions = map[string]time.Time{"1080p": at}
			channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.16")
			channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.4")
			b.SKUs[1].Status, b.SKUs[1].ArchivedAt = "archived", &at
			z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs)}
			z.Model.Res, z.Model.ArchivedResolutions = []string{"720p", "1080p"}, nil
			z.SKUs[1].Cost, z.SKUs[1].Status, z.SKUs[1].ArchivedAt = "0.5", "active", nil
			_, err := (&Plugin{}).tariffs(t.Context(), &plugin.Proposal{}, &z, b)
			if tc.owner == "manual" {
				if err == nil || !strings.Contains(err.Error(), "需上调售价") {
					t.Fatalf("archive rise bypassed manual protection: %v", err)
				}
			} else if err != nil || len(z.Updates[0].Tiers) != 0 {
				t.Fatalf("archive mistaken for second return: %+v, %v", z.Updates, err)
			}
		})
	}
}

func TestSpikeArbitrationControls(t *testing.T) {
	const id = "cc-sd2.5-1080"
	b := legacy("seedance-2.5", "per_second", 10, map[string]N{"720p:base": "7.6", "720p:step": "0.12", "1080p": "0.54"}, "720p", "1080p")
	rows := []offer{channel(&b, "cc-sd2.5-720", "720p", "all", "second", "0.16"), channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.2"), channel(&b, id, "1080p", "all", "second", "0.28")}
	b.SKUs[0].Status = "disabled"
	rows[2].Price = 0.56
	cat, obs := recoveryObservations(t, &Plugin{}, b, rows)
	var spike, back plugin.Observation
	for _, o := range obs {
		if o.SKU == id {
			spike = o
			spike.PriceSpike = true
			spike.Risk = plugin.L2
		}
		if o.ReenableSKU {
			back = o
		}
	}
	if spike.SKU == "" || back.SKU == "" {
		t.Fatal("missing observations")
	}
	peer, _ := approved()
	peer.Model.Status = "canary"
	req := buildRemediationRequest([]plugin.Observation{spike, back}, b, "test", Registry{[]Spec{b.Model, peer.Model, {ID: "old", Family: "seedance", Status: "delisted"}}, peer.SKUs})
	if len(req.FamilyPeers) != 1 || len(req.FamilyPeers[0].TierCosts) != 1 || req.Observations[0].SpikePct != "100.0%" || !req.Observations[1].ReenableSKU || len(req.Hints) < 2 {
		t.Fatalf("AI context: %+v", req)
	}
	t.Run("all_filtered_with_spec_edit", func(t *testing.T) {
		resp := arbitration("remediate_spec", []string{id}, nil)
		resp.SetMinSeconds = intPtr(5)
		v, _ := mockAIPlugin(t, resp)
		p, _ := recoveryProposal(t, v, cat, []plugin.Observation{spike})
		if p.Risk != plugin.L3 || p.HoldUntilChange || p.Deferred || p.Action != "" || !strings.Contains(p.Reason, "全量隔离") {
			t.Fatalf("unexpected mixed decision: risk=%v held=%v reason=%s", p.Risk, p.HoldUntilChange, p.Reason)
		}
	})
	for _, tc := range []struct {
		name, decision string
		keep, allow    []string
		mixed          bool
	}{
		{"hold", "keep_quarantined", []string{id}, nil, false}, {"all_filtered", "remediate_spec", []string{id}, nil, false}, {"partial", "remediate_spec", []string{id}, nil, true},
		{"unmarked", "remediate_spec", nil, nil, false}, {"double", "remediate_spec", []string{id}, []string{id}, false}, {"hide_healthy", "keep_quarantined", []string{id}, nil, true}, {"wrong_keep", "remediate_spec", []string{id, back.SKU}, nil, true}, {"wrong_allow", "remediate_spec", []string{id}, []string{back.SKU}, true}, {"no_ai", "", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, calls := mockAIPlugin(t, arbitration(tc.decision, tc.keep, tc.allow))
			if tc.decision == "" {
				v.AI = Analyzer{}
			}
			list := []plugin.Observation{spike}
			if tc.mixed {
				list = append(list, back)
			}
			p, z := recoveryProposal(t, v, cat, list)
			if tc.decision != "" && *calls != 1 {
				t.Fatalf("AI calls=%d", *calls)
			}
			switch tc.name {
			case "hold", "all_filtered":
				if !p.Deferred || !p.HoldUntilChange || !slices.Equal(p.QuarantinedSKUs, tc.keep) || len(p.Video) > 0 {
					t.Fatalf("not held: %s", p.Reason)
				}
			case "partial":
				if p.Action != "upsert_model" || !slices.Equal(p.QuarantinedSKUs, tc.keep) || len(p.Observations) != 2 || !strings.Contains(p.Summary, "继续隔离") || !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.ID == id && x.Cost == "0.28" }) || !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.ID == back.SKU && live(x) }) {
					t.Fatalf("partial: %s %s", p.Reason, p.Video)
				}
			default:
				if p.Risk != plugin.L3 || p.Deferred || p.Action != "" || !strings.Contains(p.Reason, "P0 暴涨隔离 "+id) {
					t.Fatalf("unsafe: %s %s", p.Action, p.Reason)
				}
			}
		})
	}
}

func TestFlagshipSpikeRepricesAboveFloor(t *testing.T) {
	b, _ := approved()
	b.Model.Tags = []string{"人工保留标签"}
	x := &b.SKUs[0]
	x.Cost, x.Low, x.High = "0.28", "0.14", "0.90"
	v, calls := mockAIPlugin(t, arbitration("remediate_spec", nil, []string{x.ID}))
	cat, obs := recoveryObservations(t, v, b, []offer{{Name: x.ID, Unit: "second", Price: 0.56, Description: "0 视频", Groups: []string{"default"}}})
	obs[0].PriceSpike = true
	p, z := recoveryProposal(t, v, cat, obs)
	if !slices.Equal(z.Model.Tags, b.Model.Tags) || z.Model.Best != b.Model.Best {
		t.Fatal("arbitration-only edit changed metadata")
	}
	if *calls != 1 || !slices.Equal(p.ApprovedSpikeSKUs, []string{x.ID}) || p.Mode != "l2" || !strings.Contains(p.Summary, "暴涨复核放行") || !strings.Contains(string(plugin.JSON(p.View)), "暴涨复核放行") || len(z.SKUs) != 1 {
		t.Fatalf("bad approval %s %s", p.Action, p.Reason)
	}
	s := z.SKUs[0]
	if rat(s.Cost).Cmp(rat("0.56")) != 0 || rat(s.Low).Cmp(rat("0.28")) != 0 || rat(s.High).Cmp(rat("1.12")) != 0 || rat(z.Updates[0].Tiers[s.Res]).Cmp(rat("0.728")) < 0 {
		t.Fatalf("cost/floor: %s", p.Video)
	}
}

func TestNonAIRestoreRefreshesFinalMetadata(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.36", "1080p": "0.54", "4k": "0.72"}, "720p")
	at := time.Now().UTC().Add(-time.Hour)
	b.Model.ArchivedResolutions = map[string]time.Time{"1080p": at, "4k": at}
	rows := []offer{channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.20"), channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.30"), channel(&b, "cc-sd2.6-4k", "4k", "all", "second", "0.40")}
	archiveSKUs(b.SKUs, b.Model.ArchivedResolutions)
	v, calls := mockAIPlugin(t, arbitration("escalate", nil, nil))
	cat, obs := recoveryObservations(t, v, b, rows)
	p, z := recoveryProposal(t, v, cat, obs)
	if *calls != 0 || p.Kind != "档位恢复" || !slices.Contains(z.Model.Tags, "最高4K") || slices.Contains(z.Model.Tags, "最高720P") || !strings.Contains(z.Model.Best, fourK) {
		t.Fatalf("%d calls: %s %+v", *calls, p.Reason, z.Model)
	}
}

func TestDecisionEditMatrix(t *testing.T) {
	for _, decision := range []string{"keep_quarantined", "remediate_spec", "adopt_manual_card", "escalate", "defer_additions"} {
		r := arbitration(decision, []string{}, []string{})
		switch decision {
		case "keep_quarantined":
			r.KeepQuarantinedSKUs = []string{"private-id"}
		case "remediate_spec":
			r.AllowSpikeSKUs = []string{"private-id"}
		case "defer_additions":
			r.DropIncompatibleAdditions = []string{"new"}
		}
		if _, err := parseRemediationJSON(string(plugin.JSON(r))); err != nil {
			t.Fatalf("%s: %v", decision, err)
		}
		blank := r
		blank.DisableSKUs = []string{" "}
		if _, err := parseRemediationJSON(string(plugin.JSON(blank))); err == nil {
			t.Fatalf("%s silently dropped a blank edit", decision)
		}
		r.KeepQuarantinedSKUs = []string{"private-id"}
		if decision == "keep_quarantined" {
			r.AllowSpikeSKUs = []string{"other-id"}
		}
		_, err := parseRemediationJSON(string(plugin.JSON(r)))
		if err == nil || strings.Contains(err.Error(), "private-id") {
			t.Fatalf("unsafe %s: %v", decision, err)
		}
		if decision != "remediate_spec" && !strings.Contains(err.Error(), `unexpected arbitration edits decision="`+decision+`" keep=1 allow=`) {
			t.Fatal(err)
		}
	}
}
