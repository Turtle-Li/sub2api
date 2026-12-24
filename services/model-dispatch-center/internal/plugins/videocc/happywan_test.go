package videocc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func boolPtr(v bool) *bool { return &v }

func realMeaiCCHappyWanOffers() []offer {
	return []offer{
		// Standard per-second (official relay, 0 video)
		{Name: "happywan-480", Price: 0.13, PerSecondBilling: boolPtr(true), Groups: []string{"default", "c8"}, Description: "50图 / 0视频 / 10音频 / 480p / 4-45s / 稳定官转渠道"},
		{Name: "happywan-720", Price: 0.20, PerSecondBilling: boolPtr(true), Groups: []string{"default", "c8"}, Description: "50图 / 0视频 / 10音频 / 720p / 4-45s / 稳定官转渠道"},
		{Name: "happywan-1080", Price: 0.43, PerSecondBilling: boolPtr(true), Groups: []string{"default", "c8"}, Description: "50图 / 0视频 / 10音频 / 1080p / 4-45s / 稳定官转渠道"},
		// Standard per-request (0 video)
		{Name: "cc-happywan-t-480", Price: 2.7, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 0视频 / 10音频 / 480p / 4-45s "},
		{Name: "cc-happywan-t-720", Price: 4.2, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 0视频 / 10音频 / 720p / 4-45s "},
		{Name: "cc-happywan-t-1080", Price: 7.8, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 0视频 / 10音频 / 1080p / 4-45s "},
		// Dual-resolution anomaly SKU that must be ignored rather than misparsed
		{Name: "cc-happywan-t-480-720", Price: 2.5, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 10视频 / 10音频 / 分辨率 480p 时长 4-40s  / 分辨率 720p 时长 4-20s  "},
		// Prime per-second (official relay, 0 video)
		{Name: "happywan-prime-480", Price: 0.16, PerSecondBilling: boolPtr(true), Groups: []string{"default", "c8"}, Description: "快速版 / 50图 / 0视频 / 10音频 / 480p / 4-45s / 稳定官转渠道"},
		{Name: "happywan-prime-720", Price: 0.29, PerSecondBilling: boolPtr(true), Groups: []string{"default", "c8"}, Description: "快速版 / 50图 / 0视频 / 10音频 / 720p / 4-45s / 稳定官转渠道"},
		{Name: "happywan-prime-1080", Price: 0.54, PerSecondBilling: boolPtr(true), Groups: []string{"default", "c8"}, Description: "快速版 / 50图 / 0视频 / 10音频 / 1080p / 4-45s / 稳定官转渠道"},
		// Prime per-request (10 videos)
		{Name: "cc-happywan-prime-t-480", Price: 2.8, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "快速版 / 50图 / 10视频 / 10音频 / 480p / 4-45s "},
		{Name: "cc-happywan-prime-t-720", Price: 3.4, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "快速版 / 50图 / 10视频 / 10音频 / 720p / 4-45s "},
		{Name: "cc-happywan-prime-t-1080", Price: 4.0, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "快速版 / 50图 / 10视频 / 10音频 / 1080p / 4-45s "},
		// Independent hybrid Wan 3.0 SKU
		{Name: "w3-c1", Price: 3.5, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "wan3  / 10图 / 5视频 / 5音频 / 720p / 5-30s"},
	}
}

func TestHappyWanDiscoveryAndPerSecondBilling(t *testing.T) {
	v := &Plugin{}
	snap := plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{})},
		Raw:     plugin.JSON(map[string]any{"success": true, "group_ratio": map[string]float64{"default": 1}, "data": realMeaiCCHappyWanOffers()}),
	}
	obs, err := v.Normalize(snap)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if len(obs) != 13 {
		t.Fatalf("expected 12 HappyWan and one independent Wan 3.0 observation, got %d", len(obs))
	}
	bySKU := map[string]detail{}
	for _, o := range obs {
		if o.SKU == "cc-happywan-t-480-720" {
			t.Fatalf("unexpected SKU admitted: %s", o.SKU)
		}
		if o.Risk >= plugin.L3 {
			t.Fatalf("unexpected L3 observation for %s: %s", o.SKU, o.Issue)
		}
		var d detail
		if err := json.Unmarshal(o.Detail, &d); err != nil {
			t.Fatalf("unmarshal detail %s: %v", o.SKU, err)
		}
		bySKU[o.SKU] = d
	}
	if d := bySKU["w3-c1"]; d.Family != "wan" || d.SKU.Model != wanID || d.SKU.Res != "720p" || d.SKU.Unit != "request" {
		t.Fatalf("unexpected Wan discovery: %+v", d)
	}
	for _, want := range []struct {
		sku, model, res, unit, mat string
	}{
		{"happywan-480", "happywan-1.0", "480p", "second", "nv"},
		{"happywan-720", "happywan-1.0", "720p", "second", "nv"},
		{"happywan-1080", "happywan-1.0", "1080p", "second", "nv"},
		{"cc-happywan-t-480", "happywan-1.0", "480p", "request", "nv"},
		{"cc-happywan-t-720", "happywan-1.0", "720p", "request", "nv"},
		{"cc-happywan-t-1080", "happywan-1.0", "1080p", "request", "nv"},
		{"happywan-prime-480", "happywan-1.0-prime", "480p", "second", "nv"},
		{"happywan-prime-720", "happywan-1.0-prime", "720p", "second", "nv"},
		{"happywan-prime-1080", "happywan-1.0-prime", "1080p", "second", "nv"},
		{"cc-happywan-prime-t-480", "happywan-1.0-prime", "480p", "request", "all"},
		{"cc-happywan-prime-t-720", "happywan-1.0-prime", "720p", "request", "all"},
		{"cc-happywan-prime-t-1080", "happywan-1.0-prime", "1080p", "request", "all"},
	} {
		d, ok := bySKU[want.sku]
		if !ok {
			t.Fatalf("missing sku %s", want.sku)
		}
		if d.SKU.Model != want.model || d.SKU.Res != want.res || d.SKU.Unit != want.unit || d.SKU.Material != want.mat || d.Family != "happywan" {
			t.Fatalf("sku %s mismatch: got %+v family=%s", want.sku, d.SKU, d.Family)
		}
	}
	// Future versioned SKU should keep explicit version.
	rowV2, ok := normalizeOffer(offer{Name: "happywan-2.0-prime-1080", Price: 0.60, PerSecondBilling: boolPtr(true), Groups: []string{"default"}}, 1)
	if !ok {
		t.Fatal("normalize happywan-2.0-prime-1080")
	}
	if !Names.MatchString("happywan-2.0-prime-1080") {
		t.Fatal("Names should match future versioned happywan SKU")
	}
	if s := discover("happywan-2.0-prime-1080", rowV2); s.Model != "happywan-2.0-prime" || s.Res != "1080p" || s.Unit != "second" {
		t.Fatalf("unexpected v2 discovery: %+v", s)
	}
	// P0-01b: HappyWan SKU without explicit structured billing unit evidence must fail closed to L3
	// even if it has -t suffix or Chinese description hints, both when undiscovered and when already registered.
	ambiguousSnap := plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{Registry: plugin.JSON(Registry{})},
		Raw: plugin.JSON(map[string]any{
			"success":     true,
			"group_ratio": map[string]float64{"default": 1},
			"data": []offer{
				{Name: "happywan-480", Price: 0.13, Groups: []string{"default"}, Description: "50图 / 0视频 / 10音频 / 480p / 4-45s"},
				{Name: "cc-happywan-prime-t-480", Price: 2.80, Groups: []string{"default"}, Description: "按次 / 50图 / 10视频 / 10音频 / 480p / 4-45s"},
				{Name: "cc-sd2.5-t-480", Price: 2.80, Groups: []string{"default"}, Description: "按秒 / 480p / 5-30s"},
			},
		}),
	}
	ambObs, err := v.Normalize(ambiguousSnap)
	if err != nil || len(ambObs) != 3 {
		t.Fatalf("expected 3 ambiguous observations, got err=%v obs=%+v", err, ambObs)
	}
	for _, o := range ambObs {
		if o.Risk != plugin.L3 {
			t.Fatalf("expected %s without valid structured unit (or conflicting -t/desc) to fail closed to L3, got %+v", o.SKU, o)
		}
	}
	// Already-registered HappyWan SKU that drops all structured unit fields must also fail closed to L3.
	regHW := Registry{
		Models: []Spec{{ID: "happywan-1.0-prime", Family: "happywan", Adapter: "cc_happywan_v1", Origin: origin, Status: "active", Mode: "base_plus_second", Min: 4, Max: 45, Default: 5, Res: []string{"480p"}, Ratios: []string{"16:9"}, Videos: 10}},
		SKUs:   []SKU{{ID: "cc-happywan-prime-t-480", Model: "happywan-1.0-prime", Res: "480p", Material: "all", Unit: "request", Cost: "2.8", Min: 4, Max: 45, Status: "active"}},
	}
	regAmbigSnap := plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{Registry: plugin.JSON(regHW)},
		Raw: plugin.JSON(map[string]any{
			"success":     true,
			"group_ratio": map[string]float64{"default": 1},
			"data": []offer{
				{Name: "cc-happywan-prime-t-480", Price: 2.80, Groups: []string{"default"}, Description: "50图 / 10视频 / 480p / 4-45s"},
			},
		}),
	}
	regAmbObs, err := v.Normalize(regAmbigSnap)
	if err != nil || len(regAmbObs) != 1 || regAmbObs[0].Risk != plugin.L3 {
		t.Fatalf("expected registered HappyWan SKU missing structured unit fields to trigger L3, got err=%v obs=%+v", err, regAmbObs)
	}
}

func TestHappyWanColdStartProposalAndPricing(t *testing.T) {
	// Mock AI analyzer returning 50 images, 10 audios, 10 videos (even for Standard to test the 0-video guardrail).
	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		extractionJSON := `{
			"min_seconds": 4,
			"max_seconds": 45,
			"default_seconds": 5,
			"max_reference_images": 50,
			"max_reference_audios": 10,
			"max_reference_videos": 10,
			"max_prompt_chars": 15000,
			"supports_frames": true,
			"supports_combined_frames_and_references": false,
			"supports_media": true,
			"frame_ref_exclusive": true,
			"resolutions": ["480p", "720p", "1080p"],
			"ratios": ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"],
			"protocol_adapter": "cc_happywan_v1",
			"billing_granularity": "per_second"
		}`
		resp := map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": extractionJSON}},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer aiSrv.Close()

	var caps mainclient.Capabilities
	caps.Video.Adapters = []string{"cc_seedance_v1", "cc_kling_v1", "cc_happywan_v1"}
	caps.Video.Resolutions = []string{"480p", "720p", "1080p", "4k"}
	caps.Video.Ratios = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}
	caps.Video.Materials = []string{"nv", "all"}
	caps.Video.Origins = []string{origin}
	caps.Video.Min = 1
	caps.Video.Max = 120

	canaryGroup := Group{ID: 50, Revision: 1, Managed: true, Canary: true, Factor: "0.85"}
	canaryFullRateGroup := Group{ID: 51, Revision: 1, Managed: true, Canary: true, Factor: "1"}
	bothGroups := []Group{canaryGroup, canaryFullRateGroup}
	v := &Plugin{
		AI: Analyzer{Base: aiSrv.URL, Key: "sk-test", Model: "gpt-6.3-astra", HTTP: aiSrv.Client()},
	}

	snap := plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{
			Registry: plugin.JSON(Registry{}),
			Groups:   plugin.JSON(bothGroups),
		},
		Raw: plugin.JSON(map[string]any{"success": true, "group_ratio": map[string]float64{"default": 1}, "data": realMeaiCCHappyWanOffers()}),
	}
	obs, err := v.Normalize(snap)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}

	byModel := map[string][]plugin.Observation{}
	for _, o := range obs {
		byModel[o.Model] = append(byModel[o.Model], o)
	}

	// 1. Standard happywan-1.0 across dual groups (0.85 + 1.0): all upstream SKUs are 0-video -> guardrail clamps Videos=0, mode=per_second (hybrid ramp), Required=5.
	stdBase := baseline{Groups: bothGroups}
	pStd, err := v.compile(t.Context(), byModel["happywan-1.0"], nil, stdBase, caps)
	if err != nil {
		t.Fatalf("compile happywan-1.0 failed: %v", err)
	}
	if pStd.Action != "upsert_model" || pStd.Risk != plugin.L2 || pStd.Required < 5 {
		t.Fatalf("unexpected happywan-1.0 proposal meta: action=%s risk=%v req=%d", pStd.Action, pStd.Risk, pStd.Required)
	}
	var payStd Payload
	if err := json.Unmarshal(pStd.Video, &payStd); err != nil {
		t.Fatalf("unmarshal happywan-1.0 payload: %v", err)
	}
	if payStd.Model.Label != "HappyWan" || payStd.Model.Videos != 0 || payStd.Model.Images != 50 || payStd.Model.Mode != "per_second" || !slices.Equal(payStd.Model.Res, []string{"480p", "720p", "1080p"}) {
		t.Fatalf("unexpected happywan-1.0 spec: %+v", payStd.Model)
	}
	if len(payStd.Updates) != 2 || !check(payStd, payStd.Updates[0], "0.85") || !check(payStd, payStd.Updates[1], "1") {
		t.Fatalf("happywan-1.0 dual-group tariff failed floor check: %+v", payStd.Updates)
	}
	pStd.Before = plugin.JSON(stdBase)
	if err := v.CheckPlan(pStd, "0.85"); err != nil {
		t.Fatalf("happywan-1.0 dual-group CheckPlan failed: %v", err)
	}
	if !strings.Contains(pStd.Summary, "视频参考上限校正为 0") {
		t.Fatalf("expected zero-video guardrail note in summary, got: %s", pStd.Summary)
	}

	// 2. Prime happywan-1.0-prime across dual groups (0.85 + 1.0): per-request SKUs carry 10 videos -> keeps Videos=10, mode=base_plus_second, Required=5.
	primeBase := baseline{Groups: bothGroups}
	pPrime, err := v.compile(t.Context(), byModel["happywan-1.0-prime"], nil, primeBase, caps)
	if err != nil {
		t.Fatalf("compile happywan-1.0-prime failed: %v", err)
	}
	if pPrime.Action != "upsert_model" || pPrime.Risk != plugin.L2 || pPrime.Required < 5 {
		t.Fatalf("unexpected happywan-1.0-prime proposal meta: action=%s risk=%v req=%d", pPrime.Action, pPrime.Risk, pPrime.Required)
	}
	var payPrime Payload
	if err := json.Unmarshal(pPrime.Video, &payPrime); err != nil {
		t.Fatalf("unmarshal happywan-1.0-prime payload: %v", err)
	}
	if payPrime.Model.Label != "HappyWan Prime" || payPrime.Model.Videos != 10 || payPrime.Model.Images != 50 || payPrime.Model.Mode != "base_plus_second" || !slices.Equal(payPrime.Model.Res, []string{"480p", "720p", "1080p"}) {
		t.Fatalf("unexpected happywan-1.0-prime spec: %+v", payPrime.Model)
	}
	if len(payPrime.Updates) != 2 || !check(payPrime, payPrime.Updates[0], "0.85") || !check(payPrime, payPrime.Updates[1], "1") {
		t.Fatalf("happywan-1.0-prime dual-group tariff failed floor check: %+v", payPrime.Updates)
	}
	pPrime.Before = plugin.JSON(primeBase)
	if err := v.CheckPlan(pPrime, "0.85"); err != nil {
		t.Fatalf("happywan-1.0-prime dual-group CheckPlan failed: %v", err)
	}

	// 3. Ongoing price hike on happywan-720 triggers L2/L1 price update proposal cleanly after activation.
	payStd.Model.Status = "active"
	for i := range payStd.SKUs {
		payStd.SKUs[i].Status = "active"
	}
	activeGroup := Group{
		ID: 50, Revision: 2, Managed: true, Canary: true, Factor: "0.85",
		Allow: []string{"happywan-1.0"},
		Cards: []Card{{
			Owner: "dispatch", Model: "happywan-1.0", Revision: 2, CardRevision: 1, Hash: "h1",
			Currency: "CNY", Mode: payStd.Model.Mode, Tiers: payStd.Updates[0].Tiers,
		}},
	}
	hikedOffers := realMeaiCCHappyWanOffers()
	for i := range hikedOffers {
		if hikedOffers[i].Name == "happywan-720" {
			hikedOffers[i].Price = 0.35 // +75% hike
		}
	}
	snap2 := plugin.UpstreamSnapshot{
		Catalog: plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{payStd.Model}, SKUs: payStd.SKUs}),
			Groups:   plugin.JSON([]Group{activeGroup}),
		},
		Raw: plugin.JSON(map[string]any{"success": true, "group_ratio": map[string]float64{"default": 1}, "data": hikedOffers}),
	}
	obs2, err := v.Normalize(snap2)
	if err != nil {
		t.Fatalf("Normalize after hike: %v", err)
	}
	var std720 []plugin.Observation
	for _, o := range obs2 {
		if o.Model == "happywan-1.0" && o.SKU == "happywan-720" {
			std720 = append(std720, o)
		}
	}
	if len(std720) != 1 {
		t.Fatalf("expected 1 observation for happywan-720, got %d", len(std720))
	}
	pHike, err := v.compile(t.Context(), std720, []Spec{payStd.Model}, baseline{Model: payStd.Model, SKUs: payStd.SKUs, Groups: []Group{activeGroup}}, caps)
	if err != nil {
		t.Fatalf("compile price hike failed: %v", err)
	}
	if pHike.Action != "update_price" || pHike.Required < 5 {
		t.Fatalf("expected update_price with cap>=5, got action=%s req=%d", pHike.Action, pHike.Required)
	}
}

func TestNormalizeRejectsNullGroupRatio(t *testing.T) {
	v := &Plugin{}
	cat := plugin.MainCatalog{Registry: plugin.JSON(Registry{})}
	dataJSON := string(plugin.JSON(realMeaiCCHappyWanOffers()))

	// Omitted group_ratio defaults to 1.0 cleanly.
	if _, err := v.Normalize(plugin.UpstreamSnapshot{
		Catalog: cat,
		Raw:     []byte(`{"success":true,"data":` + dataJSON + `}`),
	}); err != nil {
		t.Fatalf("expected omitted group_ratio to default to 1.0, got err=%v", err)
	}

	// Explicit outer group_ratio:null MUST be rejected.
	if _, err := v.Normalize(plugin.UpstreamSnapshot{
		Catalog: cat,
		Raw:     []byte(`{"success":true,"group_ratio":null,"data":` + dataJSON + `}`),
	}); err == nil {
		t.Fatalf("expected explicit outer group_ratio:null to fail")
	}

	// Explicit inner default:null MUST be rejected.
	if _, err := v.Normalize(plugin.UpstreamSnapshot{
		Catalog: cat,
		Raw:     []byte(`{"success":true,"group_ratio":{"default":null},"data":` + dataJSON + `}`),
	}); err == nil {
		t.Fatalf("expected explicit default:null to fail")
	}
}
