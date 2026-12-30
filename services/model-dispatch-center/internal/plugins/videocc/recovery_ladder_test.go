package videocc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestAdvisorLadderLiftAndReadOnlySibling(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"480p": "0.20", "720p": "0.29", "4k": "0.72"}, "480p", "720p", "4k")
	b.Model.Min = 5
	channel(&b, "cc-sd2.6-480", "480p", "all", "second", "0.11")
	channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.16")
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	channel(&b, "cc-sd2.6-4k", "4k", "all", "second", "0.40")
	z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs)}
	z.SKUs[1].Status = "disabled"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		var req pricingAdvisorRequest
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 2 || !strings.Contains(body.Messages[0].Content, "sibling_tiers") || json.Unmarshal([]byte(body.Messages[1].Content), &req) != nil || len(req.Tiers) != 2 || len(req.SiblingTiers) != 1 {
			t.Errorf("wrong advisor request: %+v", req)
			return
		}
		hi, sibling := req.Tiers[1], req.SiblingTiers[0]
		if hi.Resolution != "4k" || hi.RepriceReason != "ladder_lift" || !slices.Contains(hi.AllowedModes, "base_plus_second") || hi.BaselineTariff.Mode != "base_plus_second" || sibling.Resolution != "480p" || sibling.CurrentTariff.PerSec != "0.20" || sibling.SamplePrices["5s"] != "1.00" || sibling.SamplePrices["15s"] != "3.00" || sibling.SamplePrices["30s"] != "6.00" {
			t.Errorf("missing sibling or projected high tier: %+v", req)
		}
		// An attempted edit to the read-only sibling invalidates the whole answer.
		reply := pricingAdvisorResponse{Tiers: []pricingTierOutput{{Resolution: "480p", Mode: "per_second", PerSec: "0.50"}}}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(plugin.JSON(reply))}}}})
	}))
	defer server.Close()
	v := Plugin{AI: Analyzer{Base: server.URL, Model: "test", HTTP: server.Client(), PricingAdvisorEnabled: true}}
	p := plugin.Proposal{}
	note, err := v.tariffs(t.Context(), &p, &z, b)
	if err != nil || !strings.Contains(note, "回退") || p.Risk != plugin.L2 || len(z.Updates) != 1 {
		t.Fatalf("fallback %s %v %v", note, err, p.Risk)
	}
	tiers := z.Updates[0].Tiers
	lo, hi := priceAt(tiers, z.Model, "720p"), priceAt(tiers, z.Model, "4k")
	if tiers["480p"] != "0.20" || priceNotBelow(lo, hi, z.Model) || !validateRetailCurve(hi, 5, 30) || !coverageAt(z, "4k", hi, "1", "0.30") || priceStrictlyAbove(priceAt(b.Groups[0].Cards[0].Tiers, b.Model, "4k"), hi, z.Model) {
		t.Fatalf("unsafe lift %v", tiers)
	}
	// A later refresh with the same supply must not undo the lift and
	// immediately quarantine the same model again.
	retained := b
	retained.SKUs = z.SKUs
	retained.Groups = slices.Clone(b.Groups)
	retained.Groups[0].Cards = slices.Clone(b.Groups[0].Cards)
	retained.Groups[0].Cards[0].Tiers = tiers
	refresh := Payload{Model: z.Model, SKUs: z.SKUs}
	followup := plugin.Proposal{}
	if _, err := (&Plugin{}).tariffs(t.Context(), &followup, &refresh, retained); err != nil || followup.Risk == plugin.L3 || len(refresh.Updates[0].Tiers) > 0 {
		t.Fatalf("unnecessary reversal: %v %v %v", err, followup.Reason, refresh.Updates)
	}
	for _, owner := range []string{"manual", "dispatch"} {
		card := &b.Groups[0].Cards[0]
		card.Owner = owner
		if owner == "dispatch" {
			until := time.Now().Add(time.Hour)
			card.Lock = &until
		}
		protected := Payload{Model: z.Model, SKUs: z.SKUs}
		if _, err := v.tariffs(t.Context(), &plugin.Proposal{}, &protected, b); err == nil || !strings.Contains(err.Error(), map[string]string{"manual": "人工", "dispatch": "锁定"}[owner]) || len(protected.Updates[0].Tiers) != 0 {
			t.Fatalf("protected %s: %v", owner, err)
		}
	}
}

func TestRestoringTierCorrectsExistingPerSecondLadder(t *testing.T) {
	b := legacy("seedance-2.5", "per_second", 0, map[string]N{"720p": "0.55", "1080p": "0.51"}, "720p")
	b.Model.Min = 5
	at := time.Now().Add(-time.Hour)
	b.Model.ArchivedResolutions = map[string]time.Time{"1080p": at}
	channel(&b, "cc-sd2.5-720", "720p", "all", "second", "0.22")
	channel(&b, "cc-sd2.5-1080", "1080p", "all", "second", "0.28")
	b.SKUs[1].Status, b.SKUs[1].ArchivedAt = "archived", &at
	z := Payload{Model: b.Model, SKUs: slices.Clone(b.SKUs)}
	z.Model.Res, z.Model.ArchivedResolutions = []string{"720p", "1080p"}, nil
	z.SKUs[1].Status, z.SKUs[1].ArchivedAt = "active", nil
	p := plugin.Proposal{Action: "upsert_model"}
	_, err := (&Plugin{}).tariffs(t.Context(), &p, &z, b)
	if err != nil || p.Risk != plugin.L2 || p.RepriceReasons["seedance-2.5:720p#50"] != "ladder" || !slices.Equal(p.RequiredLadderCuts, []string{"seedance-2.5:720p#50"}) || z.Updates[0].Tiers["720p"] != "0.40" {
		t.Fatalf("ladder correction: %v %v %v", err, p.RepriceReasons, z.Updates)
	}
}

func TestNormalizeSkipsOverpriceWhileTierHeldByLadderLift(t *testing.T) {
	b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.29", "4k": "0.72"}, "720p", "4k")
	b.Model.Min = 5
	channel(&b, "cc-sd2.6-t-720", "720p", "all", "request", "4.50")
	channel(&b, "cc-sd2.6-4k", "4k", "all", "second", "0.40")
	lowP := Price{Min: 5, Base: "8.10", Step: "0.13"}
	highBase, err := (Rules{}).PriceTier("0.40", "", "", b.Groups[0].Factor, "4k", 5, 30)
	if err != nil {
		t.Fatalf("highBase: %v", err)
	}
	highLift := liftedTierTarget(b.Model, lowP, priceAt(b.Groups[0].Cards[0].Tiers, b.Model, "4k"), highBase)
	b.Groups[0].Cards[0].Tiers = map[string]N{
		"720p:base": lowP.Base, "720p:step": lowP.Step,
		"4k:base": highLift.Base, "4k:step": highLift.Step,
	}
	feed := map[string]any{
		"success": true,
		"data": []map[string]any{
			{"model_name": "cc-sd2.6-t-720", "model_price": 4.5, "enable_groups": []string{"default"}, "description": "Seedance 2.6 720p 按次"},
			{"model_name": "cc-sd2.6-4k", "model_price": 0.4, "enable_groups": []string{"default"}, "description": "Seedance 2.6 4k 按秒"},
		},
	}
	snap := plugin.UpstreamSnapshot{
		Raw: plugin.JSON(feed),
		Catalog: plugin.MainCatalog{
			CatalogState: "fresh",
			Registry:     plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:       plugin.JSON(b.Groups),
		},
	}
	obs, err := (&Plugin{}).Normalize(snap)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	for _, o := range obs {
		if o.SKU == "cc-sd2.6-4k" && (o.Structural || o.Risk >= plugin.L2) {
			t.Fatalf("ladder-lifted 4k tier should not re-trigger overprice loop: %+v", o)
		}
	}
}
