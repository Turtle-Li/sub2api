package videocc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestRetailCurveAndSupplyModes(t *testing.T) {
	for _, tc := range []struct {
		sec, req bool
		baseline Price
		want     []string
	}{
		{false, false, Price{}, nil},
		{true, false, Price{}, []string{"per_second"}},
		{false, true, Price{}, []string{"base_plus_second"}},
		{true, true, Price{Base: "1", Step: "0.05"}, []string{"base_plus_second"}},
		{true, true, Price{PerSec: "0.29"}, []string{"per_second", "hybrid_ramp"}},
	} {
		if got := allowedPricingModes(tierSupply{SecFull: tc.sec, ReqFull: tc.req}, tc.baseline); !slices.Equal(got, tc.want) {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
	for _, bad := range []Price{
		{Base: "1.44", Step: "0.39", Min: 5},
		{PerSec: "0.29", Base: "1.45", Step: "0.10", Min: 5},
		{PerSec: "0.29", Base: "6.20", Step: "0.10", Min: 5},
		{PerSec: "0.29", Base: "7", Step: "0.10", Min: 5},
		{PerSec: "0.29", Base: "3", Step: "0.29", Min: 5},
	} {
		if validateRetailCurve(bad, 5, 30) {
			t.Fatalf("invalid curve accepted: %+v", bad)
		}
	}
	if !validateRetailCurve(Price{PerSec: "0.29", Base: "6.19", Step: "0.10", Min: 5}, 5, 30) {
		t.Fatal("true crossover rejected")
	}
}

func TestLegacyHybridDoesNotBlockSibling(t *testing.T) {
	b := legacy("seedance-2.5-flash", "per_second", 0, map[string]N{
		"480p": "0.26", "480p:base": "6", "480p:step": "0.10",
		"720p": "0.29", "720p:base": "6.4", "720p:step": "0.11",
	}, "480p", "720p")
	b.Model.Min = 5
	low := channel(&b, "cc-sd2.5-flash-480", "480p", "all", "second", "0.14")
	high := channel(&b, "cc-sd2.5-flash-720", "720p", "all", "second", "0.16")
	high.Price = 0.20
	ps := replay(t, b, low, high)
	var z Payload
	if len(ps) != 1 || json.Unmarshal(ps[0].Video, &z) != nil || len(z.Updates) != 1 || !validTierPatch(ps[0], z, b) {
		t.Fatalf("legacy card blocked sibling repricing: %+v", ps)
	}
	old, next := b.Groups[0].Cards[0].Tiers, z.Updates[0].Tiers
	if !pricesEqual(priceAt(old, b.Model, "480p"), priceAt(next, z.Model, "480p")) || !validateRetailCurve(priceAt(next, z.Model, "720p"), 5, 30) {
		t.Fatalf("wrong tiers %v", next)
	}
	next["480p:base"] = "6.01"
	if validTierPatch(ps[0], z, b) {
		t.Fatal("edited dead ramp grandfathered")
	}
}

func TestRampOriginAndNoOpCooldown(t *testing.T) {
	v := &Plugin{}
	b := legacy("seedance-2.6", "base_plus_second", 0, map[string]N{"720p:base": "8.1", "720p:step": "0.13"}, "720p")
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	z := Payload{Model: b.Model, SKUs: b.SKUs, Dry: true}
	z.Model.Min = 5
	key := b.Model.ID + ":720p"
	p := plugin.Proposal{Domain: v.Domain(), Action: "upsert_model", Before: plugin.JSON(b), Risk: plugin.L2, Mode: "l2", Observations: []plugin.Observation{{Model: b.Model.ID, Tier: key}}}
	if _, err := v.tariffs(t.Context(), &p, &z, b); err != nil {
		t.Fatal(err)
	}
	if len(z.Updates[0].Tiers) != 0 || !p.Observations[0].Lower || p.RepriceReasons[key+"#50"] != "min_seconds_shift" || !slices.Equal(p.RetailTiers, []string{key}) {
		t.Fatalf("missed implicit change %+v %v", p, z.Updates)
	}
	p.Video = plugin.JSON(z)
	c := plugin.MainCatalog{Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}), Groups: plugin.JSON(b.Groups)}
	if _, ok := v.StripOptionalDecreases(p, c); ok {
		t.Fatal("implicit ramp decrease survived fallback")
	}
	z.Model = b.Model
	z.Updates[0].Tiers = map[string]N{"720p:base": "8.0", "720p:step": "0.13"}
	p.Video = plugin.JSON(z)
	p.RepriceReasons[key+"#50"] = "overprice_or_drop"
	if _, ok := v.StripOptionalDecreases(p, c); ok {
		t.Fatal("empty repricing survived fallback")
	}
	// Reinstating keys must not hide an unrelated structural edit or a required increase.
	z.Model.Max = 29
	z.SKUs = slices.Clone(z.SKUs)
	z.SKUs[0].Max = 29
	p.Video = plugin.JSON(z)
	alt, ok := v.StripOptionalDecreases(p, c)
	if !ok || len(alt.RetailTiers) > 0 || alt.Observations[0].Lower || !p.Observations[0].Lower || !strings.Contains(alt.Diff, "29") {
		t.Fatalf("lost structural edit %t %s", ok, alt.Diff)
	}
	z.Updates[0].Tiers = map[string]N{"720p:base": "8.1", "720p:step": "2.1"}
	p.Video = plugin.JSON(z)
	if v.CheckPlan(p, "1") == nil {
		t.Fatal("invalid final managed ramp accepted")
	}
}

func testPricingAdvisor(t *testing.T, reply pricingTierOutput, inspect func(pricingAdvisorRequest)) Analyzer {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var envelope struct{ Messages []struct{ Content string } }
		var req pricingAdvisorRequest
		if json.NewDecoder(r.Body).Decode(&envelope) != nil || len(envelope.Messages) != 2 || json.Unmarshal([]byte(envelope.Messages[1].Content), &req) != nil || len(req.Tiers) != 1 {
			t.Error("bad pricing request")
			return
		}
		inspect(req)
		content := plugin.JSON(pricingAdvisorResponse{Tiers: []pricingTierOutput{reply}})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
	}))
	t.Cleanup(s.Close)
	return Analyzer{Base: s.URL, Model: "test", HTTP: s.Client(), PricingAdvisorEnabled: true}
}

func TestSeedanceAdvisorRecovery(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p:base": "7.6", "720p:step": "0.12"}, "720p")
	b.Model.Min = 5
	channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.16")
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	b.SKUs[0].Status = "disabled"
	for _, reply := range []pricingTierOutput{
		{Resolution: "720p", Mode: "base_plus_second", Base: "1.44", Step: "0.39"},
		{Resolution: "720p", Mode: "per_second", PerSec: "0.27", Step: "0.01"},
		{Resolution: "720p", Mode: "hybrid_ramp", PerSec: "0.27", Base: "8.20", Step: "0.01"},
	} {
		v := &Plugin{AI: testPricingAdvisor(t, reply, func(req pricingAdvisorRequest) {
			x := req.Tiers[0]
			if !slices.Equal(x.AllowedModes, []string{"per_second", "hybrid_ramp"}) || x.RepriceReason != "per_sec_recovered" || x.TargetRequestBaseMarkup != "" || x.TargetMaxMarkup != "" || x.PerSecondCeiling != "0.29" {
				t.Errorf("bad input %+v", x)
			}
		})}
		z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs)}
		z.SKUs[0].Status = "active"
		p := plugin.Proposal{Observations: []plugin.Observation{{Tier: "seedance-2.6:720p"}}}
		note, err := v.tariffs(t.Context(), &p, &z, b)
		if err != nil || !strings.Contains(note, "回退") || len(z.Updates) != 1 {
			t.Fatalf("expected fallback, %s %v", note, err)
		}
		price := priceAt(z.Updates[0].Tiers, z.Model, "720p")
		if price.Shape() != "per_second" || price.PerSec != "0.29" || price.atRat(30).Cmp(rat("8.70")) != 0 || !p.Observations[0].Lower || p.RepriceReasons["seedance-2.6:720p#50"] != "per_sec_recovered" {
			t.Fatalf("bad recovery %+v %+v", price, p)
		}
	}
}

func TestCooldownPreservesMandatoryGroupPrice(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p:base": "8.1", "720p:step": "0.13"}, "720p")
	sec := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.16")
	req := channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	b.SKUs[0].Status = "disabled"
	g := b.Groups[0]
	g.ID = 51
	g.Cards = slices.Clone(g.Cards)
	g.Cards[0].Tiers = map[string]N{"720p": "0.10"}
	b.Groups = append(b.Groups, g)
	v, calls := mockAIPlugin(t, arbitration("escalate", nil, nil))
	cat, obs := recoveryObservations(t, v, b, []offer{sec, req})
	p, _ := recoveryProposal(t, v, cat, obs)
	alt, ok := v.StripOptionalDecreases(p, cat)
	var z Payload
	if !ok || *calls != 0 || json.Unmarshal(alt.Video, &z) != nil || len(z.Updates) != 2 || len(z.Updates[0].Tiers) != 0 || z.Updates[1].Tiers["720p"] != "0.29" || len(alt.RepriceReasons) != 1 || alt.RepriceReasons["seedance-2.6:720p#51"] != "floor_guard" || !slices.Equal(alt.RetailTiers, []string{"seedance-2.6:720p"}) || alt.Observations[0].Lower {
		t.Fatalf("mandatory update lost: %v %v %v %s", ok, p.RepriceReasons, alt.RepriceReasons, alt.Video)
	}
}

func TestStripOptionalDecreasesHybridPastCrossover(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.29", "720p:base": "1.50", "720p:step": "0.11"}, "720p")
	b.Model.Min = 5
	sec := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.10")
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "1.00")
	b.SKUs[0].Status = "disabled"
	b.SKUs[0].Min, b.SKUs[1].Min = 5, 5
	v := &Plugin{}
	z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs), Dry: true}
	z.Model.Min = 6
	z.SKUs[0].Status = "active"
	z.SKUs[0].Min, z.SKUs[1].Min = 6, 6
	key := b.Model.ID + ":720p"
	p := plugin.Proposal{
		Domain:       v.Domain(),
		Action:       "upsert_model",
		Before:       plugin.JSON(b),
		Risk:         plugin.L2,
		Mode:         "l2",
		Observations: []plugin.Observation{{Model: b.Model.ID, SKU: sec.Name, Tier: key, ReenableSKU: true}},
	}
	if _, err := v.tariffs(t.Context(), &p, &z, b); err != nil {
		t.Fatal(err)
	}
	p.Video = plugin.JSON(z)
	c := plugin.MainCatalog{Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}), Groups: plugin.JSON(b.Groups)}
	alt, ok := v.StripOptionalDecreases(p, c)
	var out Payload
	if !ok || json.Unmarshal(alt.Video, &out) != nil || len(out.Updates) != 1 || alt.Observations[0].Lower || v.CheckPlan(alt, "1") != nil {
		t.Fatalf("hybrid shift failed: ok=%t video=%s", ok, alt.Video)
	}
	got := priceAt(out.Updates[0].Tiers, out.Model, "720p")
	if got.Shape() != "base_plus_second" || got.PerSec != "" || got.Base != "1.61" || got.Step != "0.11" || !validateRetailCurve(got, 6, 30) {
		t.Fatalf("unexpected shifted price: %+v", got)
	}
	prev := Price{PerSec: "0.29", Base: "1.50", Step: "0.11", Min: 5}
	for s := 6; s <= 30; s++ {
		if got.At(s) != prev.At(s) {
			t.Fatalf("price drifted at %ds: prev=%s got=%s", s, prev.At(s), got.At(s))
		}
	}
}

func TestAdvisorRejectsTokenStepAndFallsBack(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.54"}, "720p")
	b.Model.Min = 5
	channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.30")
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs)}
	z.SKUs[0].Status = "disabled"
	v := &Plugin{AI: testPricingAdvisor(t, pricingTierOutput{Resolution: "720p", Mode: "base_plus_second", Base: "8.10", Step: "0.06"}, func(req pricingAdvisorRequest) {
		x := req.Tiers[0]
		if x.TargetRequestBaseMarkup != "0.50" || x.TargetMaxMarkup != "1.80" {
			t.Errorf("wrong markup targets %+v", x)
		}
	})}
	p := plugin.Proposal{Observations: []plugin.Observation{{Tier: "seedance-2.6:720p"}}}
	note, err := v.tariffs(t.Context(), &p, &z, b)
	if err != nil || !strings.Contains(note, "step below minimum") || len(z.Updates) != 1 {
		t.Fatalf("expected step guard fallback, %s %v", note, err)
	}
	if got := priceAt(z.Updates[0].Tiers, z.Model, "720p"); got != (Price{Base: "6.80", Step: "0.24", Min: 5}) {
		t.Fatalf("wrong fallback %+v", got)
	}
}

func TestAdvisorRequestGuards(t *testing.T) {
	b := legacy("seedance-2.6", "base_plus_second", 0, map[string]N{"720p:base": "9", "720p:step": "0.05"}, "720p")
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	z := Payload{Model: b.Model, SKUs: b.SKUs}
	z.Model.Min = 5
	base, err := deterministicTierTarget(Rules{}, z, "720p", "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ reason, perSec, step, want string }{
		{"new_tier", "0.20", "0.10", "invalid tariff shape"},
		{"new_tier", "", "0.33", "overpriced"},
		{"new_tier", "", "0.26", ""}, // above the old 3.20x cap
		{"new_tier", "", "0.15", "step below minimum"},
		{"new_tier", "", "0.16", ""},
		{"ladder_lift", "", "0.09", "ladder lift decreased"},
		{"per_sec_recovered", "", "0.10", "optimization increased"},
		{"overprice_or_drop", "", "0.10", "optimization increased"},
		{"overprice_or_drop", "", "0.09", ""}, // 10.30 = old 9 + (30-4)*0.05
	} {
		a := testPricingAdvisor(t, pricingTierOutput{Resolution: "720p", Mode: "base_plus_second", PerSec: tc.perSec, Base: "8.05", Step: tc.step}, func(req pricingAdvisorRequest) {
			x := req.Tiers[0]
			if x.TargetRequestBaseMarkup != "0.50" || x.TargetMaxMarkup != "1.80" || x.PerSecondCeiling != "" || x.CurrentMin != 4 {
				t.Errorf("bad request-only input %+v", x)
			}
		})
		groups := []pricingGroup{{current: map[string]Price{"720p": priceAt(b.Groups[0].Cards[0].Tiers, b.Model, "720p")}, reasons: map[string]string{"720p": tc.reason}}}
		advise := func(modes map[string][]string) error {
			_, err := a.advisePricing(t.Context(), z, b, "1", Rules{}, z.Model.Res, modes, groups, map[string]Price{"720p": base})
			return err
		}
		if err := advise(nil); err == nil || !strings.Contains(err.Error(), "no allowed modes") {
			t.Fatalf("empty modes: %v", err)
		}
		err := advise(map[string][]string{"720p": {"base_plus_second"}})
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}
