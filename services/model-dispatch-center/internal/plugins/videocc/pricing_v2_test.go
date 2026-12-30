package videocc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestPriceTierHybridRampAndNoFlatCap(t *testing.T) {
	rules := Rules{}

	// Case 1: Kling 4.5 1080p hybrid (0.45/s + 4.60/req, 5-45s)
	// Expected: 0.81/s up to crossover, then gentle monotonic ramp 8.30 + 0.12/s (never flat-capped).
	p, err := rules.PriceTier("0.45", "4.60", "4.60", "1", "1080p", 5, 45)
	if err != nil {
		t.Fatalf("PriceTier hybrid: %v", err)
	}
	if p.Shape() != "hybrid_ramp" || p.PerSec != "0.81" || p.Base != "8.30" || p.Step != "0.12" {
		t.Fatalf("unexpected hybrid price: %+v", p)
	}
	// Verify key durations: 5s=4.05, 10s=8.10, 11s=8.91 (linear), 20s=10.10 (vs old 16.20!), 45s=13.10 (monotonic!)
	wantAt := map[int]string{5: "4.05", 10: "8.10", 11: "8.91", 20: "10.10", 45: "13.10"}
	for sec, want := range wantAt {
		got := rat(p.At(sec)).FloatString(2)
		if got != want {
			t.Fatalf("at %ds want %s got %s", sec, want, got)
		}
	}
	// Strictly monotonically increasing across all seconds (no flat cap).
	prev := rat(p.At(5))
	for s := 6; s <= 45; s++ {
		cur := rat(p.At(s))
		if cur.Cmp(prev) <= 0 {
			t.Fatalf("non-monotonic at %ds: %s <= %s", s, cur.FloatString(2), prev.FloatString(2))
		}
		prev = cur
	}

	// Case 2: Seedance 2.5 720p per-request only (4.20/req, 4-15s)
	pSD, err := rules.PriceTier("", "4.20", "4.20", "1", "720p", 4, 15)
	if err != nil {
		t.Fatalf("PriceTier per-request: %v", err)
	}
	if pSD.Shape() != "base_plus_second" || pSD.Base != "6.30" || pSD.Step != "0.50" {
		t.Fatalf("unexpected sd2.5 ramp: %+v", pSD)
	}
	// 15s = 6.30 + 11 * 0.50 = 11.80 (vs old ¥6.00!)
	if got := rat(pSD.At(15)).FloatString(2); got != "11.80" {
		t.Fatalf("sd2.5 15s want 11.80 got %s", got)
	}

	// Case 3: Kling 4.5 480p per-request only (2.90/req, 5-45s) — span normalized step prevents ¥53 explosion.
	pK480, err := rules.PriceTier("", "2.90", "2.90", "1", "480p", 5, 45)
	if err != nil {
		t.Fatalf("PriceTier kling 480p: %v", err)
	}
	if pK480.Shape() != "base_plus_second" || pK480.Base != "4.40" || pK480.Step != "0.10" {
		t.Fatalf("unexpected kling 480p ramp: %+v", pK480)
	}
	if got := rat(pK480.At(45)).FloatString(2); got != "8.40" {
		t.Fatalf("kling 480p 45s want 8.40 got %s", got)
	}
}

func TestPerSecondDegradationToPerRequest(t *testing.T) {
	// Seedance 2.5 720p originally has cc-sd2.5-720 (0.22/s) + cc-sd2.5-t-720 (4.20/req), retail card 720p=0.40/s.
	// Upstream delists cc-sd2.5-720 leaving only cc-sd2.5-t-720.
	b := legacy("seedance-2.5", "per_second", 0, map[string]N{"720p": "0.40"}, "720p")
	b.Model.Min, b.Model.Max, b.Model.Default = 4, 15, 5
	channel(&b, "cc-sd2.5-720", "720p", "all", "second", "0.22")
	oReq := channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")
	// Fix SKU min/max to match model 4-15s.
	for i := range b.SKUs {
		b.SKUs[i].Min, b.SKUs[i].Max = 4, 15
	}
	props := replay(t, b, oReq)
	if len(props) != 1 {
		t.Fatalf("expected 1 proposal, got %d", len(props))
	}
	p := props[0]
	var z Payload
	if err := json.Unmarshal(p.Video, &z); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p.Risk != plugin.L2 || p.Action != "upsert_model" {
		t.Fatalf("expected L2 upsert_model, got risk=%v action=%s reason=%s", p.Risk, p.Action, p.Reason)
	}
	// Missing per-second SKU must be marked disabled; tier tariff switched cleanly to base+step (6.30 + 0.50/s).
	var disabledFound bool
	for _, s := range z.SKUs {
		if s.ID == "cc-sd2.5-720" && s.Status == "disabled" {
			disabledFound = true
		}
	}
	if !disabledFound {
		t.Fatalf("expected cc-sd2.5-720 to be disabled, got SKUs=%+v", z.SKUs)
	}
	gotTiers := z.Updates[0].Tiers
	if gotTiers["720p"] != "" || gotTiers["720p:base"] != "6.30" || gotTiers["720p:step"] != "0.50" {
		t.Fatalf("expected 720p degraded to base=6.30 step=0.50, got %v", gotTiers)
	}
	if err := (&Plugin{}).CheckPlan(p, "1"); err != nil {
		t.Fatalf("CheckPlan failed: %v", err)
	}
}

func TestLargePriceDropRefreshesBaselineAndBreaksRaiseOnly(t *testing.T) {
	// Kling 4.5 1080p drops from 0.45/s to 0.20/s (full 5-45s), retail card still 0.81/s (+305% overpriced > 120%).
	b := legacy("kling-4.5", "per_second", 0, map[string]N{"1080p": "0.81"}, "1080p")
	b.Model.Family = "kling"
	b.Model.Adapter = "cc_kling_v1"
	b.Model.Min, b.Model.Max, b.Model.Default = 5, 45, 5
	oSec := channel(&b, "cc-kling-4.5-1080", "1080p", "all", "second", "0.45")
	oReq := channel(&b, "cc-kling-4.5-t-1080", "1080p", "all", "request", "4.60")
	for i := range b.SKUs {
		b.SKUs[i].Min, b.SKUs[i].Max = 5, 45
		if b.SKUs[i].ID == "cc-kling-4.5-1080" {
			b.SKUs[i].Low, b.SKUs[i].High = "0.23", "0.90"
		} else {
			b.SKUs[i].Low, b.SKUs[i].High = "2.30", "9.20"
		}
	}
	oSec.Price = 0.20

	props := replay(t, b, oSec, oReq)
	if len(props) != 1 {
		t.Fatalf("expected 1 proposal, got %d", len(props))
	}
	p := props[0]
	var z Payload
	if err := json.Unmarshal(p.Video, &z); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p.Risk != plugin.L2 {
		t.Fatalf("price drop must require L2, got %v", p.Risk)
	}
	// Baseline cost window refreshed from [0.23, 0.90] to [0.10, 0.40] so Core lifts price_anomaly quarantine.
	var secSKU SKU
	for _, s := range z.SKUs {
		if s.ID == "cc-kling-4.5-1080" {
			secSKU = s
		}
	}
	if secSKU.Low != "0.10" || secSKU.High != "0.40" {
		t.Fatalf("expected refreshed baseline [0.10, 0.40], got [%s, %s]", secSKU.Low, secSKU.High)
	}
	// Retail price drops to hybrid ramp: 0.36/s + 8.30 + 0.12/s.
	gotTiers := z.Updates[0].Tiers
	if gotTiers["1080p"] != "0.36" || gotTiers["1080p:base"] != "8.30" || gotTiers["1080p:step"] != "0.12" {
		t.Fatalf("expected hybrid ramp 0.36 / 8.30+0.12, got %v", gotTiers)
	}
	if !slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool { return o.Lower }) {
		t.Fatalf("expected Lower=true on price drop for 7-day drop cooldown")
	}
	if err := (&Plugin{}).CheckPlan(p, "1"); err != nil {
		t.Fatalf("CheckPlan failed: %v", err)
	}
}

func TestSKUMinSecondsDescriptionParsingPreventsShortClipLoss(t *testing.T) {
	lo, hi, ok := parseSKUDurationBounds("可灵 4.5 1080P 按秒计费，时长 10-45s，最低10秒", 5, 45)
	if !ok || lo != 10 || hi != 45 {
		t.Fatalf("want 10-45 ok=true, got %d-%d ok=%v", lo, hi, ok)
	}
	// When cc-kling-4.5-1080 is min 10s (0.20/s) and cc-kling-4.5-t-1080 covers 5-45s (4.60/req),
	// 5-9s can only route via 4.60/req; pricing must NOT sell 5s at 5*0.36=1.80 (huge loss!).
	b := legacy("kling-4.5", "per_second", 0, map[string]N{"1080p": "0.81"}, "1080p")
	b.Model.Family = "kling"
	b.Model.Adapter = "cc_kling_v1"
	b.Model.Min, b.Model.Max, b.Model.Default = 5, 45, 5
	oSec := channel(&b, "cc-kling-4.5-1080", "1080p", "all", "second", "0.45")
	oReq := channel(&b, "cc-kling-4.5-t-1080", "1080p", "all", "request", "4.60")
	for i := range b.SKUs {
		b.SKUs[i].Min, b.SKUs[i].Max = 5, 45
		if b.SKUs[i].ID == "cc-kling-4.5-1080" {
			b.SKUs[i].Low, b.SKUs[i].High = "0.23", "0.90"
		} else {
			b.SKUs[i].Low, b.SKUs[i].High = "2.30", "9.20"
		}
	}
	oSec.Price = 0.20
	oSec.Description = "可灵 4.5 1080P，最低10秒，按秒计费"

	p := replay(t, b, oSec, oReq)[0]
	var z Payload
	if err := json.Unmarshal(p.Video, &z); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var foundMin int
	for _, s := range z.SKUs {
		if s.ID == "cc-kling-4.5-1080" {
			foundMin = s.Min
		}
	}
	if foundMin != 10 {
		t.Fatalf("expected parsed SKU.Min=10, got %d", foundMin)
	}
	// Because 5-9s has cost 4.60, 5s retail price must clear 4.60 * 1.30 = 5.98!
	gotPrice := priceAt(z.Updates[0].Tiers, z.Model, "1080p")
	if !Floor(gotPrice.At(5), "4.60", "1") {
		t.Fatalf("5s price %s violates 30%% floor against 4.60 cost", gotPrice.At(5))
	}
	if err := (&Plugin{}).CheckPlan(p, "1"); err != nil {
		t.Fatalf("CheckPlan failed: %v", err)
	}
}

func TestGPT63AstraPricingAdvisorAcceptAndGuardrailFallback(t *testing.T) {
	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"video_cc": map[string]any{
					"protocol_adapters": []string{"cc_seedance_v1", "cc_kling_v1"},
					"origins":           []string{origin},
					"resolutions":       []string{"480p", "720p", "1080p", "4k"},
					"ratios":            []string{"16:9", "9:16", "1:1"},
					"materials":         []string{"all", "nv"},
					"min_seconds_bound": 1,
					"max_seconds_bound": 120,
				},
			},
		})
	}))
	defer mainSrv.Close()

	runCase := func(t *testing.T, aiReply pricingAdvisorResponse) (plugin.Proposal, Payload, string, string) {
		t.Helper()
		var gotModel, gotEffort string
		aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model           string `json:"model"`
				ReasoningEffort string `json:"reasoning_effort"`
				ResponseFormat  struct {
					Type string `json:"type"`
				} `json:"response_format"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode ai req: %v", err)
			}
			gotModel = req.Model
			gotEffort = req.ReasoningEffort
			if req.ResponseFormat.Type != "json_schema" {
				t.Errorf("expected json_schema strict format for gpt-6.3-astra, got %q", req.ResponseFormat.Type)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"message": map[string]string{"content": string(plugin.JSON(aiReply))},
				}},
			})
		}))
		defer aiSrv.Close()

		b := legacy("kling-4.5", "per_second", 0, map[string]N{"1080p": "0.81"}, "1080p")
		b.Model.Family = "kling"
		b.Model.Adapter = "cc_kling_v1"
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 45, 5
		oSec := channel(&b, "cc-kling-4.5-1080", "1080p", "all", "second", "0.45")
		oReq := channel(&b, "cc-kling-4.5-t-1080", "1080p", "all", "request", "4.60")
		for i := range b.SKUs {
			b.SKUs[i].Min, b.SKUs[i].Max = 5, 45
		}
		oSec.Price = 0.25 // drop triggers repricing

		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		plg := &Plugin{
			Main: mainclient.New(mainSrv.URL, "adm_sc_1234567890", strings.Repeat("s", 32), "site", 60, nil),
			AI: Analyzer{
				Base:                  aiSrv.URL + "/v1",
				Key:                   "sk-test-astra",
				Model:                 "gpt-6.3-astra",
				ReasoningEffort:       "medium",
				PricingAdvisorEnabled: true,
				HTTP:                  aiSrv.Client(),
			},
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{oSec, oReq}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose: err=%v len=%d", err, len(props))
		}
		var z Payload
		if err := json.Unmarshal(props[0].Video, &z); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		return props[0], z, gotModel, gotEffort
	}

	t.Run("accepts compliant gpt-6.3-astra medium strategy", func(t *testing.T) {
		p, z, model, effort := runCase(t, pricingAdvisorResponse{
			Summary: "短片按秒+76%，长片过拐点走缓坡递增避免虚高",
			Tiers: []pricingTierOutput{{
				Resolution: "1080p",
				Mode:       "hybrid_ramp",
				PerSec:     "0.44",
				Base:       "8.50",
				Step:       "0.10",
				Rationale:  "5-23s 按秒 0.44/s (+76%)，24-45s 缓坡增至 12.50 元 (+172%)",
			}},
		})
		if model != "gpt-6.3-astra" || effort != "medium" {
			t.Fatalf("expected gpt-6.3-astra/medium, got %s/%s", model, effort)
		}
		got := z.Updates[0].Tiers
		if got["1080p"] != "0.44" || got["1080p:base"] != "8.50" || got["1080p:step"] != "0.10" {
			t.Fatalf("expected AI advised prices adopted, got %v", got)
		}
		if p.View == nil || !slices.ContainsFunc(p.View.Notes, func(s string) bool {
			return strings.Contains(s, "gpt-6.3-astra/medium") && strings.Contains(s, "短片按秒+76%")
		}) {
			t.Fatalf("expected AI rationale note in card view, got %+v", p.View)
		}
		if err := (&Plugin{}).CheckPlan(p, "1"); err != nil {
			t.Fatalf("CheckPlan failed: %v", err)
		}
	})

	t.Run("rejects former 0.48 hybrid above 0.45 per-second ceiling", func(t *testing.T) {
		_, z, _, _ := runCase(t, pricingAdvisorResponse{Tiers: []pricingTierOutput{{Resolution: "1080p", Mode: "hybrid_ramp", PerSec: "0.48", Base: "8.50", Step: "0.10"}}})
		if got := z.Updates[0].Tiers; got["1080p"] != "0.45" || got["1080p:base"] != "8.30" || got["1080p:step"] != "0.12" {
			t.Fatalf("above-ceiling hybrid accepted: %v", got)
		}
	})

	t.Run("rejects sub-30pct floor AI suggestion and safely falls back to baseline", func(t *testing.T) {
		p, z, _, _ := runCase(t, pricingAdvisorResponse{
			Summary: "低价促销",
			Tiers: []pricingTierOutput{{
				Resolution: "1080p",
				Mode:       "per_second",
				PerSec:     "0.30", // 0.30 / 0.25 = +20% < 30% hard floor!
				Base:       "",
				Step:       "",
				Rationale:  "20% markup",
			}},
		})
		// Must fall back to deterministic baseline: 0.25*1.8=0.45/s + 8.30 + 0.12/s.
		got := z.Updates[0].Tiers
		if got["1080p"] != "0.45" || got["1080p:base"] != "8.30" || got["1080p:step"] != "0.12" {
			t.Fatalf("expected deterministic fallback 0.45 / 8.30+0.12, got %v", got)
		}
		if p.View == nil || !slices.ContainsFunc(p.View.Notes, func(s string) bool {
			return strings.Contains(s, "定价回退提示")
		}) {
			t.Fatalf("expected fallback note in card view, got %+v", p.View)
		}
		if err := (&Plugin{}).CheckPlan(p, "1"); err != nil {
			t.Fatalf("CheckPlan failed: %v", err)
		}
	})
}

func TestPricingV2CodexSecondReviewRegressions(t *testing.T) {
	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"video_cc": map[string]any{
					"protocol_adapters": []string{"cc_seedance_v1", "cc_kling_v1"},
					"origins":           []string{origin},
					"resolutions":       []string{"480p", "720p", "1080p", "4k"},
					"ratios":            []string{"16:9", "9:16", "1:1"},
					"materials":         []string{"all", "nv"},
					"min_seconds_bound": 1,
					"max_seconds_bound": 120,
				},
			},
		})
	}))
	defer mainSrv.Close()
	plg := &Plugin{Main: mainclient.New(mainSrv.URL, "adm_sc_1234567890", strings.Repeat("s", 32), "site", 60, nil)}

	t.Run("P1-03_degraded_archived_tier_restores_per_request_only_and_passes_CheckPlan", func(t *testing.T) {
		at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
		b := legacy("seedance-2.5", "per_second", 0, map[string]N{"480p": "0.33", "720p:base": "7.60", "720p:step": "0.12"}, "480p")
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 30, 5
		b.Model.ArchivedResolutions = map[string]time.Time{"720p": at}
		o480 := channel(&b, "cc-sd2.5-480", "480p", "all", "second", "0.18")
		_ = channel(&b, "cc-sd2.5-720", "720p", "all", "second", "0.22")
		o720Req := channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")
		for i := range b.SKUs {
			b.SKUs[i].Min, b.SKUs[i].Max = 5, 30
			if b.SKUs[i].Res == "720p" {
				b.SKUs[i].Status = "archived"
				b.SKUs[i].ArchivedAt = &at
			}
		}
		o720Req.Price = 4.00 // only per-request SKU returns, at updated price
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{o480, o720Req}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose: err=%v len=%d", err, len(props))
		}
		var z Payload
		if err := json.Unmarshal(props[0].Video, &z); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		var secStatus, reqStatus string
		for _, s := range z.SKUs {
			if s.ID == "cc-sd2.5-720" {
				secStatus = s.Status
			}
			if s.ID == "cc-sd2.5-t-720" {
				reqStatus = s.Status
			}
		}
		if secStatus != "disabled" || reqStatus != "active" {
			t.Fatalf("expected disabled per-sec & active per-req on restore, got sec=%q req=%q", secStatus, reqStatus)
		}
		if err := plg.CheckPlan(props[0], "1"); err != nil {
			t.Fatalf("CheckPlan must accept degraded archive restore: %v", err)
		}
	})

	t.Run("P1-05_deterministic_fallback_ladder_inversion_quarantines_to_L3", func(t *testing.T) {
		b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.54", "1080p": "0.72"}, "720p", "1080p")
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 15, 5
		o720 := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.30")
		o1080 := channel(&b, "cc-sd2.6-1080", "1080p", "all", "second", "0.40")
		for i := range b.SKUs {
			b.SKUs[i].Min, b.SKUs[i].Max = 5, 15
		}
		// 1080p drops below 720p cost (0.25 vs 0.30); deterministic baseline yields 720p=0.54 > 1080p=0.45.
		// 720p stays at floor/cost 0.30 (0.54), cannot drop below 0.45 without failing 30% floor (0.39) -> wait, 0.30*1.3=0.39,
		// so use 0.35 (floor 0.455) vs 1080p 0.25 (baseline 0.45) to make deterministic lower-tier fix impossible.
		b.SKUs[0].Cost = "0.35"
		o720.Price = 0.35
		b.Groups[0].Cards[0].Tiers["720p"] = "0.63"
		o1080.Price = 0.25

		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{o720, o1080}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose: err=%v len=%d", err, len(props))
		}
		if props[0].Risk != plugin.L3 || props[0].Kind != "阶梯倒挂隔离" {
			t.Fatalf("expected L3 ladder inversion quarantine, got risk=%v kind=%q reason=%q", props[0].Risk, props[0].Kind, props[0].Reason)
		}
	})

	t.Run("P2-01_partial_duration_per_sec_disappearance_degrades_to_request_ramp", func(t *testing.T) {
		b := legacy("kling-4.5", "per_second", 0, map[string]N{"1080p": "0.81"}, "1080p")
		b.Model.Family = "kling"
		b.Model.Adapter = "cc_kling_v1"
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 45, 5
		_ = channel(&b, "cc-kling-4.5-1080", "1080p", "all", "second", "0.20")
		oReq := channel(&b, "cc-kling-4.5-t-1080", "1080p", "all", "request", "4.60")
		b.SKUs[0].Min, b.SKUs[0].Max = 10, 45 // partial-duration per-second SKU (oldSup.SecFull == false)
		b.SKUs[1].Min, b.SKUs[1].Max = 5, 45
		// Even if old price satisfies floor (e.g. 1.20/s * 5s = 6.00 >= 4.60*1.3=5.98), losing the per-sec SKU must degrade to base+step.
		b.Groups[0].Cards[0].Tiers["1080p"] = "1.20"
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{oReq}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose: err=%v len=%d", err, len(props))
		}
		var z Payload
		if err := json.Unmarshal(props[0].Video, &z); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		got := z.Updates[0].Tiers
		if got["1080p"] != "" || got["1080p:base"] == "" || got["1080p:step"] == "" {
			t.Fatalf("expected degraded base+step tariff after partial per-sec loss, got %v", got)
		}
	})

	t.Run("P2-02_preexisting_overpriced_tariff_triggers_L2_reprice_without_cost_change", func(t *testing.T) {
		b := legacy("seedance-2.0", "base_plus_second", 0, map[string]N{"720p:base": "15.00", "720p:step": "0.10"}, "720p")
		b.Model.Min, b.Model.Max, b.Model.Default = 4, 15, 5
		oReq := channel(&b, "cc-sd2-t-720", "720p", "all", "request", "4.00")
		b.SKUs[0].Min, b.SKUs[0].Max = 4, 15
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{oReq}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose: err=%v len=%d", err, len(props))
		}
		var z Payload
		if err := json.Unmarshal(props[0].Video, &z); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(z.Updates) != 1 || z.Updates[0].Tiers["720p:base"] == "" || rat(z.Updates[0].Tiers["720p:base"]).Cmp(rat("15.00")) >= 0 {
			t.Fatalf("expected L2 repricing downward for overpriced static tariff, got %+v", z.Updates)
		}
	})

	t.Run("archive_restore_duration_drift_reaches_policy_but_cannot_publish_without_coverage", func(t *testing.T) {
		at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
		b := legacy("seedance-2.5", "per_second", 0, map[string]N{"480p": "0.33", "720p:base": "7.60", "720p:step": "0.12"}, "480p")
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 30, 5
		b.Model.ArchivedResolutions = map[string]time.Time{"720p": at}
		o480 := channel(&b, "cc-sd2.5-480", "480p", "all", "second", "0.18")
		o720Req := channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")
		for i := range b.SKUs {
			b.SKUs[i].Min, b.SKUs[i].Max = 5, 30
			if b.SKUs[i].Res == "720p" {
				b.SKUs[i].Status = "archived"
				b.SKUs[i].ArchivedAt = &at
			}
		}
		// Returning per-request SKU now enforces "最低10秒" (10-30s instead of 5-30s).
		o720Req.Description = "最低10秒，按次计费"
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{o480, o720Req}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		var drifted plugin.Observation
		for _, o := range obs {
			if o.SKU == "cc-sd2.5-t-720" {
				drifted = o
			}
		}
		if drifted.Risk != plugin.L2 || drifted.RestoreRes != "720p" || drifted.ModelHasRawL3 || !drifted.Structural {
			t.Fatalf("expected L2 restoration on duration drift, got %+v", drifted)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("expected single L3 quarantine proposal, err=%v len=%d", err, len(props))
		}
		if props[0].Risk != plugin.L3 || props[0].Action != "" || !strings.Contains(props[0].Reason, "覆盖") {
			t.Fatalf("expected L3 duration-drift quarantine proposal, got %+v", props[0])
		}
	})

	t.Run("third_review_P2-01_per_group_overprice_does_not_reprice_healthy_or_locked_sibling_group", func(t *testing.T) {
		b := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.60"}, "720p")
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 15, 5
		o720 := channel(&b, "cc-sd2.6-720", "720p", "all", "second", "0.20")
		b.SKUs[0].Min, b.SKUs[0].Max = 5, 15
		// Group 50 is overpriced (0.60 vs 0.20 => +200% > +150%); Group 51 is healthy (0.30 => +50%) AND locked.
		lockUntil := time.Now().UTC().Add(24 * time.Hour)
		b.Groups = append(b.Groups, Group{
			ID: 51, Revision: 1, Managed: true, Allow: []string{b.Model.ID}, Factor: "1",
			Cards: []Card{{Owner: "dispatch", Model: b.Model.ID, Revision: 1, CardRevision: 1, Currency: "CNY", Mode: b.Model.Mode, Lock: &lockUntil, Tiers: map[string]N{"720p": "0.30"}}},
		})
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{o720}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose: err=%v len=%d", err, len(props))
		}
		var z Payload
		if err := json.Unmarshal(props[0].Video, &z); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(z.Updates) != 2 {
			t.Fatalf("expected 2 group updates, got %d", len(z.Updates))
		}
		if z.Updates[0].Tiers["720p"] != "0.36" {
			t.Fatalf("expected overpriced group 50 repriced to 0.36, got %v", z.Updates[0].Tiers)
		}
		if len(z.Updates[1].Tiers) != 0 {
			t.Fatalf("expected healthy locked group 51 left untouched, got %v", z.Updates[1].Tiers)
		}
	})

	t.Run("fourth_review_P1-04_disjoint_sku_duration_bounds_quarantined_to_L3", func(t *testing.T) {
		for _, desc := range []string{"最低45秒", "最多3秒", "支持 40-60 秒"} {
			if lo, hi, ok := parseSKUDurationBounds(desc, 5, 30); ok {
				t.Fatalf("expected disjoint duration %q to return ok=false, got %d-%d", desc, lo, hi)
			}
		}
		at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
		b := legacy("seedance-2.5", "per_second", 0, map[string]N{"480p": "0.33", "720p:base": "7.60", "720p:step": "0.12"}, "480p")
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 30, 5
		b.Model.ArchivedResolutions = map[string]time.Time{"720p": at}
		o480 := channel(&b, "cc-sd2.5-480", "480p", "all", "second", "0.18")
		o720Req := channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")
		for i := range b.SKUs {
			b.SKUs[i].Min, b.SKUs[i].Max = 5, 30
			if b.SKUs[i].Res == "720p" {
				b.SKUs[i].Status = "archived"
				b.SKUs[i].ArchivedAt = &at
			}
		}
		// Returning SKU requires "最低45秒" (disjoint from 5-30s model window).
		o720Req.Description = "最低45秒，按次计费"
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		obs, err := plg.Normalize(plugin.UpstreamSnapshot{
			Raw:     plugin.JSON(map[string]any{"success": true, "data": []offer{o480, o720Req}}),
			Catalog: cat,
		})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		var disjoint plugin.Observation
		for _, o := range obs {
			if o.SKU == "cc-sd2.5-t-720" {
				disjoint = o
			}
		}
		if disjoint.Risk != plugin.L3 || !strings.Contains(disjoint.Issue, "无交集") {
			t.Fatalf("expected L3 disjoint duration issue, got %+v", disjoint)
		}
		props, err := plg.Propose(context.Background(), obs, cat)
		if err != nil || len(props) != 1 || props[0].Risk != plugin.L3 || props[0].Action != "" {
			t.Fatalf("expected L3 quarantine proposal on disjoint restore, err=%v props=%+v", err, props)
		}
	})

	t.Run("fifth_review_P1-02_duplicate_sku_offers_merge_duration_constraints_order_independently", func(t *testing.T) {
		// 1) Archive restore path with duplicate offers in both orders: [empty, disjoint] and [disjoint, empty].
		at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
		b := legacy("seedance-2.5", "per_second", 0, map[string]N{"480p": "0.33", "720p:base": "7.60", "720p:step": "0.12"}, "480p")
		b.Model.Min, b.Model.Max, b.Model.Default = 5, 30, 5
		b.Model.ArchivedResolutions = map[string]time.Time{"720p": at}
		o480 := channel(&b, "cc-sd2.5-480", "480p", "all", "second", "0.18")
		o720Empty := channel(&b, "cc-sd2.5-t-720", "720p", "all", "request", "4.20")
		for i := range b.SKUs {
			b.SKUs[i].Min, b.SKUs[i].Max = 5, 30
			if b.SKUs[i].Res == "720p" {
				b.SKUs[i].Status = "archived"
				b.SKUs[i].ArchivedAt = &at
			}
		}
		o720Empty.Description = ""
		o720Disjoint := o720Empty
		o720Disjoint.Description = "最低45秒，按次计费"
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b.Model}, SKUs: b.SKUs}),
			Groups:   plugin.JSON(b.Groups),
		}
		for name, rows := range map[string][]offer{
			"restore_empty_first":    {o480, o720Empty, o720Disjoint},
			"restore_disjoint_first": {o480, o720Disjoint, o720Empty},
		} {
			obs, err := plg.Normalize(plugin.UpstreamSnapshot{
				Raw:     plugin.JSON(map[string]any{"success": true, "data": rows}),
				Catalog: cat,
			})
			if err != nil {
				t.Fatalf("%s normalize: %v", name, err)
			}
			var got plugin.Observation
			for _, o := range obs {
				if o.SKU == "cc-sd2.5-t-720" {
					got = o
				}
			}
			if got.Risk != plugin.L3 || !strings.Contains(got.Issue, "无交集") {
				t.Fatalf("%s: expected L3 disjoint observation, got %+v", name, got)
			}
			props, err := plg.Propose(context.Background(), obs, cat)
			if err != nil || len(props) != 1 || props[0].Risk != plugin.L3 || props[0].Action != "" {
				t.Fatalf("%s: expected L3 quarantine proposal, err=%v props=%+v", name, err, props)
			}
		}

		// 2) Newly discovered SKU path with duplicate offers in both orders.
		b2 := legacy("seedance-2.6", "per_second", 0, map[string]N{"720p": "0.54"}, "720p")
		b2.Model.Min, b2.Model.Max, b2.Model.Default = 5, 30, 5
		o720 := channel(&b2, "cc-sd2.6-720", "720p", "all", "second", "0.30")
		b2.SKUs[0].Min, b2.SKUs[0].Max = 5, 30
		addEmpty := offer{Name: "cc-sd2.6-1080", Price: 0.40, Groups: []string{"default"}, Description: ""}
		addDisjoint := offer{Name: "cc-sd2.6-1080", Price: 0.40, Groups: []string{"default"}, Description: "支持 40-60 秒"}
		cat2 := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{b2.Model}, SKUs: b2.SKUs}),
			Groups:   plugin.JSON(b2.Groups),
		}
		for name, rows := range map[string][]offer{
			"new_sku_empty_first":    {o720, addEmpty, addDisjoint},
			"new_sku_disjoint_first": {o720, addDisjoint, addEmpty},
		} {
			obs, err := plg.Normalize(plugin.UpstreamSnapshot{
				Raw:     plugin.JSON(map[string]any{"success": true, "data": rows}),
				Catalog: cat2,
			})
			if err != nil {
				t.Fatalf("%s normalize: %v", name, err)
			}
			var got plugin.Observation
			for _, o := range obs {
				if o.SKU == "cc-sd2.6-1080" {
					got = o
				}
			}
			if got.Risk != plugin.L3 || !strings.Contains(got.Issue, "交集") {
				t.Fatalf("%s: expected L3 disjoint new-SKU observation, got %+v", name, got)
			}
			props, err := plg.Propose(context.Background(), obs, cat2)
			if err != nil || len(props) != 1 || props[0].Risk != plugin.L3 || props[0].Action != "" {
				t.Fatalf("%s: expected L3 quarantine proposal on disjoint new SKU, err=%v props=%+v", name, err, props)
			}
		}

		// 3) Single-offer and duplicate-offer descriptions containing literal internal newlines (e.g. "最低\n45秒")
		// must preserve regex matching across newlines instead of breaking on "\n" splitting.
		multilineDisjoint := o720Empty
		multilineDisjoint.Description = "最低\n45秒，按次计费"
		for name, rows := range map[string][]offer{
			"single_multiline_restore":  {o480, multilineDisjoint},
			"dup_multiline_empty_first": {o480, o720Empty, multilineDisjoint},
			"dup_multiline_first":       {o480, multilineDisjoint, o720Empty},
		} {
			obs, err := plg.Normalize(plugin.UpstreamSnapshot{
				Raw:     plugin.JSON(map[string]any{"success": true, "data": rows}),
				Catalog: cat,
			})
			if err != nil {
				t.Fatalf("%s normalize: %v", name, err)
			}
			var got plugin.Observation
			for _, o := range obs {
				if o.SKU == "cc-sd2.5-t-720" {
					got = o
				}
			}
			if got.Risk != plugin.L3 || !strings.Contains(got.Issue, "交集") {
				t.Fatalf("%s: expected L3 disjoint multiline observation, got %+v", name, got)
			}
			props, err := plg.Propose(context.Background(), obs, cat)
			if err != nil || len(props) != 1 || props[0].Risk != plugin.L3 || props[0].Action != "" {
				t.Fatalf("%s: expected L3 quarantine proposal on multiline description, err=%v props=%+v", name, err, props)
			}
		}
	})
}
