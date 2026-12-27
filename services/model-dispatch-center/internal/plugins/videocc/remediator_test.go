package videocc

import (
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

func mockAIPlugin(t *testing.T, resp remediationResponse) (*Plugin, *int) {
	t.Helper()
	if resp.KeepQuarantinedSKUs == nil {
		resp.KeepQuarantinedSKUs = []string{}
	}
	if resp.AllowSpikeSKUs == nil {
		resp.AllowSpikeSKUs = []string{}
	}
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/admin/dispatch/capabilities":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"video_cc":{"protocol_adapters":["cc_seedance_v1","cc_kling_v1","cc_happywan_v1"],"resolutions":["480p","720p","1080p","4k"],"ratios":["16:9","9:16","1:1","4:3","3:4","21:9"],"materials":["nv","all"],"origins":["https://api.meaicc.com"],"min_seconds_bound":1,"max_seconds_bound":120}}}`))
		case "/v1/chat/completions":
			calls++
			var body struct {
				Model           string `json:"model"`
				ReasoningEffort string `json:"reasoning_effort"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Model != "gpt-6.3-astra" || body.ReasoningEffort != "medium" {
				http.Error(w, "unexpected model/effort", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			content := string(plugin.JSON(resp))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"content": content}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	mc := mainclient.New(srv.URL, "adm_sc_test", "test-secret", "site-1", 0, nil)
	p := &Plugin{
		HTTP: srv.Client(),
		Main: mc,
		AI: Analyzer{
			Base:                  srv.URL + "/v1",
			Key:                   "test-key",
			Model:                 "gpt-6.3-astra",
			ReasoningEffort:       "medium",
			PricingAdvisorEnabled: false,
			HTTP:                  srv.Client(),
		},
		Rules: Rules{
			FloorMarkup:            "0.30",
			DefaultMarkup:          "0.80",
			MaxDurationMarkup:      "1.50",
			OverpricePerSecMarkup:  "1.50",
			OverpriceRequestMarkup: "2.20",
		},
	}
	return p, &calls
}

func intPtr(v int) *int { return &v }

func TestRemediatorLiveProductionCases(t *testing.T) {
	t.Run("seedance-2.5-portrait_triggers_from_normalize_and_drops_videos_to_0", func(t *testing.T) {
		p, calls := mockAIPlugin(t, remediationResponse{
			Decision:                  "remediate_spec",
			ArchiveResolutions:        []string{},
			DropIncompatibleAdditions: []string{},
			DisableSKUs:               []string{},
			SetMaxReferenceVideos:     intPtr(0),
			Reasoning:                 "真人免审主通道 sd-2.5-d2/d3/c2 全为 0 视频，仅历史挂入按次通道导致短时长亏损；将参考视频上限调为 0 后可保留全档位与原人工售价。",
		})
		model := Spec{
			ID: "seedance-2.5-portrait", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "Seedance 2.5（真人人脸免审）",
			Min: 5, Max: 30, Default: 5, Res: []string{"480p", "720p"},
			Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			Frames: true, Media: true, Exclusive: true, Images: 30, Audios: 10, Videos: 10, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "sd-2.5-d2", Model: model.ID, Res: "480p", Material: "nv", Unit: "second", Cost: "0.25", Min: 5, Max: 30, Granularity: "per_second", Low: "0.125", High: "0.375", Status: "active"},
			{ID: "cc-sd2.5-t-480", Model: model.ID, Res: "480p", Material: "nv", Unit: "request", Cost: "4.4", Min: 5, Max: 30, Granularity: "per_request", Low: "2.2", High: "6.6", Status: "active"},
			{ID: "sd-2.5-d3", Model: model.ID, Res: "720p", Material: "nv", Unit: "second", Cost: "0.31", Min: 5, Max: 30, Granularity: "per_second", Low: "0.155", High: "0.465", Status: "active"},
			{ID: "cc-sd2.5-t-720", Model: model.ID, Res: "720p", Material: "all", Unit: "request", Cost: "4.2", Min: 5, Max: 30, Granularity: "per_request", Low: "2.1", High: "6.3", Status: "active"},
			{ID: "sd-2.5-c2", Model: model.ID, Res: "720p", Material: "nv", Unit: "request", Cost: "5.9", Min: 5, Max: 30, Granularity: "per_request", Low: "2.95", High: "8.85", Status: "active"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 16, Factor: "1",
				Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 16, CardRevision: 0, Hash: "h-portrait", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"480p": "0.45", "720p": "0.56"}}},
			}}),
		}
		// Real production trigger: upstream prices are completely UNCHANGED, yet unlocked manual
		// card 720p=0.56/s violates the 30% floor for 5s reference-video requests (5*0.56=2.80 < 4.20*1.3).
		unchangedOffers := []offer{
			{Name: "sd-2.5-d2", Price: 0.25, Groups: []string{"default"}, Description: "5-30s，480p，30图10音频0视频"},
			{Name: "cc-sd2.5-t-480", Price: 4.4, Groups: []string{"default"}, Description: "5-30s，480p，30图10音频0视频"},
			{Name: "sd-2.5-d3", Price: 0.31, Groups: []string{"default"}, Description: "5-30s，720p，30图10音频0视频"},
			{Name: "cc-sd2.5-t-720", Price: 4.2, Groups: []string{"default"}, Description: "5-30s，720p，30图10音频10视频"},
			{Name: "sd-2.5-c2", Price: 5.9, Groups: []string{"default"}, Description: "5-30s，720p，30图10音频0视频"},
		}
		rawSnap := plugin.JSON(map[string]any{"success": true, "group_ratio": map[string]float64{"default": 1}, "data": unchangedOffers})
		obs, err := p.Normalize(plugin.UpstreamSnapshot{Raw: rawSnap, Catalog: cat})
		if err != nil || len(obs) == 0 {
			t.Fatalf("Normalize failed: err=%v len=%d", err, len(obs))
		}
		// Keep only structural observations (simulating stability gate selecting changed/floor-breached tier).
		var ready []plugin.Observation
		for _, o := range obs {
			if o.Structural {
				ready = append(ready, o)
			}
		}
		if len(ready) == 0 {
			t.Fatalf("expected Normalize to flag floor-violating manual 720p tier as Structural, got obs=%+v", obs)
		}
		props, err := p.Propose(t.Context(), ready, cat)
		if err != nil || len(props) != 1 {
			t.Fatalf("propose failed: err=%v len=%d", err, len(props))
		}
		if *calls != 1 {
			t.Fatalf("expected 1 AI remediation call, got %d", *calls)
		}
		got := props[0]
		if got.Action != "upsert_model" || got.Risk != plugin.L2 || !got.Remediated || got.Kind != "策略自愈" {
			t.Fatalf("unexpected proposal meta: action=%s risk=%d rem=%v kind=%s reason=%s", got.Action, got.Risk, got.Remediated, got.Kind, got.Reason)
		}
		var pl Payload
		if json.Unmarshal(got.Video, &pl) != nil || pl.Model.Videos != 0 {
			t.Fatalf("expected Videos=0, got %+v", pl.Model)
		}
		if len(pl.Updates) != 1 || len(pl.Updates[0].Tiers) != 0 {
			t.Fatalf("manual card tiers must stay untouched: %+v", pl.Updates)
		}
		if err := p.CheckPlan(got, "1"); err != nil {
			t.Fatalf("CheckPlan(1.0) failed: %v", err)
		}
		// Verify Round 2 Normalize after applying Videos=0 produces zero structural re-triggers.
		afterCat := cat
		afterCat.Registry = plugin.JSON(Registry{Models: []Spec{pl.Model}, SKUs: pl.SKUs})
		obs2, err := p.Normalize(plugin.UpstreamSnapshot{Raw: rawSnap, Catalog: afterCat})
		if err != nil {
			t.Fatalf("Round 2 Normalize failed: %v", err)
		}
		for _, o := range obs2 {
			if o.Structural || o.Risk >= plugin.L2 {
				t.Fatalf("Round 2 after remediation should be quiescent, got %+v", o)
			}
		}
		if got.View == nil || !strings.Contains(strings.Join(got.View.Notes, "\n"), "gpt-6.3-astra/medium") {
			t.Fatalf("expected AI reasoning in card notes: %+v", got.View)
		}
	})

	t.Run("kling-4.5_narrows_min_seconds_to_10", func(t *testing.T) {
		p, calls := mockAIPlugin(t, remediationResponse{
			Decision:                  "remediate_spec",
			ArchiveResolutions:        []string{},
			DropIncompatibleAdditions: []string{},
			DisableSKUs:               []string{},
			SetMinSeconds:             intPtr(10),
			Reasoning:                 "上游按秒通道降价并改为最低 10 秒，4-9 秒按次兜底将倒挂亏损；将模型最短时长收窄为 10-45 秒即可全区间盈利且无需改动原手动售价。",
		})
		model := Spec{
			ID: "kling-4.5", Family: "kling", Adapter: "cc_kling_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "可灵 4.5",
			Min: 4, Max: 45, Default: 5, Res: []string{"480p", "1080p"},
			Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			Frames: true, Media: true, Exclusive: true, Images: 2, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-kling-4.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.16", Min: 4, Max: 45, Granularity: "per_second", Low: "0.08", High: "0.24", Status: "active"},
			{ID: "cc-kling-4.5-1080", Model: model.ID, Res: "1080p", Material: "all", Unit: "second", Cost: "0.45", Min: 4, Max: 45, Granularity: "per_second", Low: "0.225", High: "0.675", Status: "active"},
			{ID: "cc-kling-4.5-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "2.9", Min: 4, Max: 45, Granularity: "per_request", Low: "1.45", High: "4.35", Status: "active"},
			{ID: "cc-kling-4.5-t-1080", Model: model.ID, Res: "1080p", Material: "nv", Unit: "request", Cost: "4.6", Min: 4, Max: 45, Granularity: "per_request", Low: "2.3", High: "6.9", Status: "active"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 18, Factor: "1",
				Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 18, CardRevision: 0, Hash: "h-kling", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"480p": "0.29", "1080p": "0.81"}}},
			}}),
		}
		obs := []plugin.Observation{
			{
				Model: model.ID, SKU: "cc-kling-4.5-1080", Tier: model.ID + ":1080p", Structural: true,
				Costs: []N{"0.2"}, Previous: []N{"0.45"}, Risk: plugin.L2,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-kling-4.5-1080", Model: model.ID, Res: "1080p", Material: "all", Unit: "second", Cost: "0.2", Min: 10, Max: 45, Status: "active"}, Description: "1080p，时长 10-45s ，最低10秒", Family: "kling"}),
			},
			{
				Model: model.ID, SKU: "cc-kling-4.5-480", Tier: model.ID + ":480p", Structural: true,
				Costs: []N{"0.12"}, Previous: []N{"0.16"}, Risk: plugin.L2,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-kling-4.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.12", Min: 10, Max: 45, Status: "active"}, Description: "480p，10-45s ，最低10秒", Family: "kling"}),
			},
		}
		props, err := p.Propose(t.Context(), obs, cat)
		if err != nil || len(props) != 1 || *calls != 1 {
			t.Fatalf("propose failed: err=%v len=%d calls=%d", err, len(props), *calls)
		}
		got := props[0]
		if got.Action != "upsert_model" || got.Risk != plugin.L2 || !got.Remediated {
			t.Fatalf("unexpected proposal: %+v", got)
		}
		var pl Payload
		if json.Unmarshal(got.Video, &pl) != nil {
			t.Fatal("bad payload")
		}
		if pl.Model.Min != 10 || pl.Model.Default != 10 || pl.Model.Max != 45 {
			t.Fatalf("expected 10-45s default 10, got %d-%d default %d", pl.Model.Min, pl.Model.Max, pl.Model.Default)
		}
		for _, s := range pl.SKUs {
			if s.Min < 10 || s.Max > 45 {
				t.Fatalf("SKU %s outside narrowed model bounds: %d-%d", s.ID, s.Min, s.Max)
			}
			if s.ID == "cc-kling-4.5-1080" && (s.Cost != "0.2" || rat(s.Low).Cmp(rat("0.2")) > 0) {
				t.Fatalf("expected refreshed cost & baseline window for cc-kling-4.5-1080, got %+v", s)
			}
		}
		if err := p.CheckPlan(got, "1"); err != nil {
			t.Fatalf("CheckPlan(1.0) failed: %v", err)
		}
		if err := p.CheckPlan(got, "0.85"); err != nil {
			t.Fatalf("CheckPlan(0.85) failed: %v", err)
		}
	})

	t.Run("seedance-2.5_both_archive_480p_and_drop_videos_paths", func(t *testing.T) {
		model := Spec{
			ID: "seedance-2.5", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "Seedance 2.5",
			Min: 5, Max: 30, Default: 5, Res: []string{"480p", "720p", "1080p", "4k"},
			Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			Frames: true, Media: true, Exclusive: true, Images: 30, Audios: 10, Videos: 10, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-sd2.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.18", Min: 5, Max: 30, Granularity: "per_second", Low: "0.09", High: "0.27", Status: "active"},
			{ID: "cc-sd2.5-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "4.4", Min: 5, Max: 30, Granularity: "per_request", Low: "2.2", High: "6.6", Status: "active"},
			{ID: "cc-sd2.5-720", Model: model.ID, Res: "720p", Material: "all", Unit: "second", Cost: "0.22", Min: 5, Max: 30, Granularity: "per_second", Low: "0.11", High: "0.33", Status: "disabled"},
			{ID: "cc-sd2.5-t-720", Model: model.ID, Res: "720p", Material: "all", Unit: "request", Cost: "4.2", Min: 5, Max: 30, Granularity: "per_request", Low: "2.1", High: "6.3", Status: "active"},
			{ID: "cc-sd2.5-1080", Model: model.ID, Res: "1080p", Material: "all", Unit: "second", Cost: "0.28", Min: 5, Max: 30, Granularity: "per_second", Low: "0.14", High: "0.42", Status: "active"},
			{ID: "cc-sd2.5-t-1080", Model: model.ID, Res: "1080p", Material: "all", Unit: "request", Cost: "7.4", Min: 5, Max: 30, Granularity: "per_request", Low: "3.7", High: "11.1", Status: "active"},
			{ID: "cc-sd2.5-4k", Model: model.ID, Res: "4k", Material: "all", Unit: "second", Cost: "0.35", Min: 5, Max: 30, Granularity: "per_second", Low: "0.175", High: "0.525", Status: "active"},
			{ID: "cc-sd2.5-t-4k", Model: model.ID, Res: "4k", Material: "all", Unit: "request", Cost: "9.9", Min: 5, Max: 30, Granularity: "per_request", Low: "4.95", High: "14.85", Status: "active"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 23, Factor: "1",
				Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 23, CardRevision: 19, Hash: "h-sd25", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{
					"480p": "0.33", "480p:base": "8", "480p:step": "0.13",
					"720p:base": "7.6", "720p:step": "0.12",
					"1080p": "0.51", "4k": "0.63",
				}}},
			}}),
		}
		unavail := []string{"cc-sd2.5-1080", "cc-sd2.5-4k", "cc-sd2.5-720", "cc-sd2.5-t-1080", "cc-sd2.5-t-4k"}
		noVid := []string{"cc-sd2.5-480", "cc-sd2.5-t-480"}
		// Stability-gated observations: both missing_tier ShrinkRes (1080p/4k) and nv-downgraded 480p SKUs.
		obs := []plugin.Observation{
			{
				Model: model.ID, SKU: "cc-sd2.5-480", Tier: model.ID + ":480p", Structural: true,
				Unavailable: unavail, NoVideo: noVid, Costs: []N{"0.18"}, Previous: []N{"0.18"}, Risk: plugin.L1,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.5-480", Model: model.ID, Res: "480p", Material: "nv", Unit: "second", Cost: "0.18", Min: 5, Max: 30, Status: "active"}, Description: "5-30s，480p，30图10音频0视频", Family: "seedance"}),
			},
			{
				Model: model.ID, SKU: "cc-sd2.5-t-480", Tier: model.ID + ":480p", Structural: true,
				Unavailable: unavail, NoVideo: noVid, Costs: []N{"4.4"}, Previous: []N{"4.4"}, Risk: plugin.L2,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.5-t-480", Model: model.ID, Res: "480p", Material: "nv", Unit: "request", Cost: "4.4", Min: 5, Max: 30, Status: "active"}, Description: "5-30s，480p，30图10音频0视频", Family: "seedance"}),
			},
			{
				Model: model.ID, SKU: "missing_tier:" + model.ID + ":1080p", Tier: model.ID + ":1080p",
				ShrinkRes: "1080p", Unavailable: unavail, NoVideo: noVid, Risk: plugin.L2,
			},
			{
				Model: model.ID, SKU: "missing_tier:" + model.ID + ":4k", Tier: model.ID + ":4k",
				ShrinkRes: "4k", Unavailable: unavail, NoVideo: noVid, Risk: plugin.L2,
			},
		}

		// Path A: preserve 10-video flagship identity by archiving 480p + 1080p + 4k, keeping 720p.
		pA, _ := mockAIPlugin(t, remediationResponse{
			Decision:                  "remediate_spec",
			ArchiveResolutions:        []string{"480p", "1080p", "4k"},
			DropIncompatibleAdditions: []string{},
			DisableSKUs:               []string{},
			Reasoning:                 "1080p/4k 已从上游消失，480p 失去参考视频支持；归档 480p/1080p/4k 以保全 Seedance 2.5 的 720p 10 视频满血能力。",
		})
		propsA, err := pA.Propose(t.Context(), obs, cat)
		if err != nil || len(propsA) != 1 || propsA[0].Risk != plugin.L2 || propsA[0].PureArchive {
			t.Fatalf("path A failed: err=%v props=%+v", err, propsA)
		}
		var plA Payload
		_ = json.Unmarshal(propsA[0].Video, &plA)
		if !slices.Contains(plA.Model.Tags, "最高720P") || slices.Contains(plA.Model.Tags, "最高4K") || strings.Contains(plA.Model.Best, fourK) {
			t.Fatalf("stale archived metadata: %+v", plA.Model)
		}
		if !slices.Equal(plA.Model.Res, []string{"720p"}) || plA.Model.Videos != 10 {
			t.Fatalf("path A unexpected model: %+v", plA.Model)
		}
		if err := pA.CheckPlan(propsA[0], "1"); err != nil {
			t.Fatalf("path A CheckPlan(1.0) failed: %v", err)
		}
		if err := pA.CheckPlan(propsA[0], "0.85"); err != nil {
			t.Fatalf("path A CheckPlan(0.85) failed: %v", err)
		}

		// P1-03 Round 2 check: after Path A archives 480p (keeping archived SKU Material="all"),
		// next Normalize poll with 480p still sold as nv must NOT emit any L3 restore loop!
		afterA := cat
		afterA.Registry = plugin.JSON(Registry{Models: []Spec{plA.Model}, SKUs: plA.SKUs})
		stillNVSnap := plugin.JSON(map[string]any{
			"success": true, "group_ratio": map[string]float64{"default": 1},
			"data": []offer{
				{Name: "cc-sd2.5-480", Price: 0.18, Groups: []string{"default"}, Description: "5-30s，480p，30图10音频0视频"},
				{Name: "cc-sd2.5-t-480", Price: 4.4, Groups: []string{"default"}, Description: "5-30s，480p，30图10音频0视频"},
				{Name: "cc-sd2.5-t-720", Price: 4.2, Groups: []string{"default"}, Description: "5-30s，720p，30图10音频10视频"},
			},
		})
		r2Obs, err := pA.Normalize(plugin.UpstreamSnapshot{Raw: stillNVSnap, Catalog: afterA})
		if err != nil {
			t.Fatalf("Path A Round 2 Normalize failed: %v", err)
		}
		for _, o := range r2Obs {
			if o.RestoreRes == "480p" || o.Risk >= plugin.L3 || o.SKU == "cc-sd2.5-480" || o.SKU == "cc-sd2.5-t-480" {
				t.Fatalf("P1-03 regression: archived all SKU still nv upstream emitted restore/L3 loop: %+v", o)
			}
		}
		// Once upstream restores reference-video support (`all`) on 480p, RestoreRes="480p" L2 triggers cleanly.
		restoredAllSnap := plugin.JSON(map[string]any{
			"success": true, "group_ratio": map[string]float64{"default": 1},
			"data": []offer{
				{Name: "cc-sd2.5-480", Price: 0.18, Groups: []string{"default"}, Description: "5-30s，480p，30图10音频10视频"},
				{Name: "cc-sd2.5-t-720", Price: 4.2, Groups: []string{"default"}, Description: "5-30s，720p，30图10音频10视频"},
			},
		})
		r3Obs, err := pA.Normalize(plugin.UpstreamSnapshot{Raw: restoredAllSnap, Catalog: afterA})
		if err != nil {
			t.Fatalf("Path A Round 3 Normalize failed: %v", err)
		}
		if !slices.ContainsFunc(r3Obs, func(o plugin.Observation) bool {
			return o.SKU == "cc-sd2.5-480" && o.RestoreRes == "480p" && o.Risk == plugin.L2
		}) {
			t.Fatalf("expected L2 RestoreRes=480p once `all` returns upstream, got %+v", r3Obs)
		}

		// Path B: archive disappeared 1080p/4k and shrink Videos 10 -> 0 to keep cheap 480p + 720p online.
		pB, _ := mockAIPlugin(t, remediationResponse{
			Decision:                  "remediate_spec",
			ArchiveResolutions:        []string{"1080p", "4k"},
			DropIncompatibleAdditions: []string{},
			DisableSKUs:               []string{},
			SetMaxReferenceVideos:     intPtr(0),
			Reasoning:                 "归档已消失的 1080p/4k，同时将视频参考上限降为 0，保住低价 480p 按秒与 720p 双档位。",
		})
		propsB, err := pB.Propose(t.Context(), obs, cat)
		if err != nil || len(propsB) != 1 || propsB[0].Risk != plugin.L2 {
			t.Fatalf("path B failed: err=%v props=%+v", err, propsB)
		}
		var plB Payload
		_ = json.Unmarshal(propsB[0].Video, &plB)
		if !slices.Equal(plB.Model.Res, []string{"480p", "720p"}) || plB.Model.Videos != 0 {
			t.Fatalf("path B unexpected model: %+v", plB.Model)
		}
		if err := pB.CheckPlan(propsB[0], "1"); err != nil {
			t.Fatalf("path B CheckPlan(1.0) failed: %v", err)
		}
		if err := pB.CheckPlan(propsB[0], "0.85"); err != nil {
			t.Fatalf("path B CheckPlan(0.85) failed: %v", err)
		}
	})

	t.Run("seedance-2.6-flash_auto_adopts_manual_card_or_defers_narrow_480p", func(t *testing.T) {
		model := Spec{
			ID: "seedance-2.6-flash", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "canary", Mode: "per_second", Label: "Seedance 2.6 Flash",
			Min: 4, Max: 30, Default: 4, Res: []string{"720p"},
			Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			Frames: true, Media: true, Exclusive: true, Images: 10, Audios: 5, Videos: 0, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-sd2.6-flash-720", Model: model.ID, Res: "720p", Material: "nv", Unit: "second", Cost: "0.16", Min: 4, Max: 30, Granularity: "per_second", Low: "0.08", High: "0.32", Status: "canary"},
			{ID: "cc-sd2.6-flash-t-720", Model: model.ID, Res: "720p", Material: "all", Unit: "request", Cost: "2.9", Min: 4, Max: 30, Granularity: "per_request", Low: "1.45", High: "5.8", Status: "canary"},
		}
		group := Group{
			ID: 50, Managed: true, Canary: true, Revision: 23, Factor: "1",
			Allow: []string{model.ID},
			Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 23, CardRevision: 19, Hash: "h-sd26f", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{
				"720p": "0.29", "720p:base": "5.3", "720p:step": "0.08",
			}}},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups:   plugin.JSON([]Group{group}),
		}
		obs := []plugin.Observation{
			{
				Model: model.ID, SKU: "cc-sd2.6-flash-480", Tier: model.ID + ":480p",
				Costs: []N{"0.1"}, Risk: plugin.L2,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.6-flash-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.1", Min: 5, Max: 30, Status: "canary"}, Description: "5-30s，480p，10图5音频", Family: "seedance"}),
			},
			{
				Model: model.ID, SKU: "cc-sd2.6-flash-t-480", Tier: model.ID + ":480p",
				Costs: []N{"1.8"}, Risk: plugin.L2,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.6-flash-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "1.8", Min: 5, Max: 30, Status: "canary"}, Description: "5-30s，480p，10图5音频", Family: "seedance"}),
			},
		}

		// Path A: AI attempts set_min_seconds=5 while manual card has base+step -> auto-routes to adopt_manual_card.
		pA, _ := mockAIPlugin(t, remediationResponse{
			Decision:                  "remediate_spec",
			ArchiveResolutions:        []string{},
			DropIncompatibleAdditions: []string{},
			DisableSKUs:               []string{},
			SetMinSeconds:             intPtr(5),
			Reasoning:                 "上游新增 480p 仅支持 5-30s，需将最小时长收窄至 5s 后扩档。",
		})
		propsA, err := pA.Propose(t.Context(), obs, cat)
		if err != nil || len(propsA) != 1 || propsA[0].Action != "adopt_manual_card" || propsA[0].Risk != plugin.L2 {
			t.Fatalf("expected auto-routed adopt_manual_card, got err=%v props=%+v", err, propsA)
		}
		if err := pA.CheckPlan(propsA[0], "1"); err != nil {
			t.Fatalf("adopt_manual_card CheckPlan failed: %v", err)
		}
		// P0-02 regression check: ValidateRevisions must accept Core's L2 adopt_manual_card plan with empty primary_checks!
		adoptPlan := plugin.Plan{
			Risk:      "L2",
			Eligible:  false,
			Revisions: plugin.JSON(map[string]any{"group_pricing_revisions": map[string]int64{"50:" + model.ID: 23}}),
			Margin:    plugin.JSON(map[string]any{"primary_checks": []any{}}),
		}
		if !pA.ValidateRevisions(propsA[0], adoptPlan) {
			t.Fatal("P0-02 regression: ValidateRevisions rejected valid L2 adopt_manual_card with empty primary_checks")
		}
		// Reject adopt_manual_card if plan is mistakenly L1/Eligible or revision mismatches.
		badPlan := adoptPlan
		badPlan.Eligible = true
		if pA.ValidateRevisions(propsA[0], badPlan) {
			t.Fatal("ValidateRevisions must reject eligible adopt_manual_card")
		}

		afterGroup := group
		afterGroup.Revision = 24
		afterGroup.Cards = []Card{group.Cards[0]}
		afterGroup.Cards[0].Owner = "dispatch"
		afterGroup.Cards[0].Revision = 24
		afterGroup.Cards[0].CardRevision = 24
		afterGroup.Cards[0].Hash = "h-sd26f-adopted"
		afterCat := plugin.MainCatalog{Registry: cat.Registry, Groups: plugin.JSON([]Group{afterGroup})}
		if !pA.Verify(propsA[0], afterCat, map[string]int64{"50:" + model.ID: 24}) {
			t.Fatal("adopt_manual_card Verify should succeed")
		}
		// P2-01 regression check: unchanged CardRevision or unchanged/empty Hash must fail Verify!
		staleRevGroup := afterGroup
		staleRevGroup.Cards = []Card{afterGroup.Cards[0]}
		staleRevGroup.Cards[0].CardRevision = 19
		if pA.Verify(propsA[0], plugin.MainCatalog{Registry: cat.Registry, Groups: plugin.JSON([]Group{staleRevGroup})}, map[string]int64{"50:" + model.ID: 24}) {
			t.Fatal("P2-01 regression: Verify accepted unchanged CardRevision")
		}
		sameHashGroup := afterGroup
		sameHashGroup.Cards = []Card{afterGroup.Cards[0]}
		sameHashGroup.Cards[0].Hash = "h-sd26f"
		if pA.Verify(propsA[0], plugin.MainCatalog{Registry: cat.Registry, Groups: plugin.JSON([]Group{sameHashGroup})}, map[string]int64{"50:" + model.ID: 24}) {
			t.Fatal("P2-01 regression: Verify accepted unchanged Hash")
		}

		// Path B: AI decides to defer narrow 480p additions -> returns persisted Deferred=true proposal (P1-06).
		pB, _ := mockAIPlugin(t, remediationResponse{
			Decision:                  "defer_additions",
			ArchiveResolutions:        []string{},
			DropIncompatibleAdditions: []string{"cc-sd2.6-flash-480", "cc-sd2.6-flash-t-480"},
			DisableSKUs:               []string{},
			Reasoning:                 "为保留现有 720p 4s 能力，暂缓并入仅支持 5-30s 的 480p 新增通道。",
		})
		propsB, err := pB.Propose(t.Context(), obs, cat)
		if err != nil || len(propsB) != 1 || !propsB[0].Deferred || propsB[0].Reason == "" {
			t.Fatalf("P1-06 expected single Deferred=true proposal, got err=%v props=%+v", err, propsB)
		}
	})

	t.Run("guardrails_reject_unsafe_ai_outputs", func(t *testing.T) {
		model := Spec{
			ID: "seedance-2.5", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "Seedance 2.5",
			Min: 5, Max: 30, Default: 5, Res: []string{"480p", "720p"},
			Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			Frames: true, Media: true, Exclusive: true, Images: 30, Audios: 10, Videos: 10, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-sd2.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.18", Min: 5, Max: 30, Granularity: "per_second", Low: "0.09", High: "0.27", Status: "active"},
			{ID: "cc-sd2.5-t-720", Model: model.ID, Res: "720p", Material: "all", Unit: "request", Cost: "4.2", Min: 5, Max: 30, Granularity: "per_request", Low: "2.1", High: "6.3", Status: "active"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 23, Factor: "1",
				Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 23, CardRevision: 19, Hash: "h-sd25", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"480p": "0.33", "720p:base": "7.6", "720p:step": "0.12"}}},
			}}),
		}
		obs := []plugin.Observation{{
			Model: model.ID, SKU: "cc-sd2.5-480", Tier: model.ID + ":480p", Structural: true,
			NoVideo: []string{"cc-sd2.5-480"}, Costs: []N{"0.18"}, Previous: []N{"0.18"}, Risk: plugin.L1,
			Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.5-480", Model: model.ID, Res: "480p", Material: "nv", Unit: "second", Cost: "0.18", Min: 5, Max: 30, Status: "active"}, Description: "5-30s，480p，30图10音频0视频", Family: "seedance"}),
		}}

		badCases := []struct {
			name string
			resp remediationResponse
		}{
			{"expand_videos", remediationResponse{Decision: "remediate_spec", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, SetMaxReferenceVideos: intPtr(15), Reasoning: "try expand"}},
			{"expand_max_seconds", remediationResponse{Decision: "remediate_spec", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, SetMaxSeconds: intPtr(60), Reasoning: "try expand"}},
			{"archive_healthy_720p", remediationResponse{Decision: "remediate_spec", ArchiveResolutions: []string{"720p"}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "bad archive"}},
			{"archive_all_tiers", remediationResponse{Decision: "remediate_spec", ArchiveResolutions: []string{"480p", "720p"}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "empty model"}},
			{"defer_existing_sku_change", remediationResponse{Decision: "defer_additions", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "cannot hide existing change"}},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				p, _ := mockAIPlugin(t, tc.resp)
				props, err := p.Propose(t.Context(), obs, cat)
				if err != nil || len(props) != 1 || props[0].Risk != plugin.L3 {
					t.Fatalf("expected unsafe AI output %q to remain L3 blocked, got err=%v props=%+v", tc.name, err, props)
				}
			})
		}
	})
}

func TestRemediationSecurityAndContractHardening(t *testing.T) {
	t.Run("P2-02_strict_json_schema_validator", func(t *testing.T) {
		valid := `{"decision":"remediate_spec","archive_resolutions":["480p","480p"],"drop_incompatible_additions":[],"set_max_reference_videos":0,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"keep_quarantined_skus":[],"allow_spike_skus":[],"reasoning":"原因说明"}`
		got, err := parseRemediationJSON(valid)
		if err != nil || len(got.ArchiveResolutions) != 1 || got.ArchiveResolutions[0] != "480p" {
			t.Fatalf("valid JSON rejected or not deduped: err=%v got=%+v", err, got)
		}
		invalidPayloads := map[string]string{
			"missing_fields":       `{"decision":"adopt_manual_card","reasoning":"ok"}`,
			"duplicate_key":        `{"decision":"escalate","decision":"adopt_manual_card","archive_resolutions":[],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"reasoning":"dup"}`,
			"null_array":           `{"decision":"escalate","archive_resolutions":null,"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"reasoning":"null"}`,
			"null_array_element":   `{"decision":"remediate_spec","archive_resolutions":[],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[null],"reasoning":"null element"}`,
			"number_array_element": `{"decision":"remediate_spec","archive_resolutions":[123],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"reasoning":"number element"}`,
			"float_int_field":      `{"decision":"remediate_spec","archive_resolutions":[],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":5.5,"set_max_seconds":null,"disable_skus":[],"reasoning":"float"}`,
			"empty_reasoning":      `{"decision":"escalate","archive_resolutions":[],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"reasoning":"   "}`,
			"adopt_with_spec_edit": `{"decision":"adopt_manual_card","archive_resolutions":["480p"],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"reasoning":"conflict"}`,
			"defer_with_min_sec":   `{"decision":"defer_additions","archive_resolutions":[],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":5,"set_max_seconds":null,"disable_skus":[],"reasoning":"conflict"}`,
			"extra_unknown_field":  `{"decision":"escalate","archive_resolutions":[],"drop_incompatible_additions":[],"set_max_reference_videos":null,"set_min_seconds":null,"set_max_seconds":null,"disable_skus":[],"reasoning":"ok","extra":1}`,
		}
		for name, raw := range invalidPayloads {
			raw = strings.Replace(raw, `{"decision":`, `{"keep_quarantined_skus":[],"allow_spike_skus":[],"decision":`, 1)
			if _, err := parseRemediationJSON(raw); err == nil {
				t.Fatalf("P2-02 expected %s to fail strict JSON validation", name)
			}
		}
		for _, field := range []string{"keep_quarantined_skus", "allow_spike_skus"} {
			key := `"` + field + `":`
			for _, bad := range []string{"null", `[null]`, `[42]`, `["x","x"]`, `[],` + key + `[]`} {
				if _, err := parseRemediationJSON(strings.Replace(valid, key+`[]`, key+bad, 1)); err == nil {
					t.Fatalf("accepted %s%s", key, bad)
				}
			}
			if _, err := parseRemediationJSON(strings.Replace(valid, key+`[],`, "", 1)); err == nil {
				t.Fatalf("accepted missing %s", field)
			}
		}
		hold := arbitration("keep_quarantined", []string{"x"}, []string{})
		if _, err := parseRemediationJSON(string(plugin.JSON(hold))); err != nil {
			t.Fatal(err)
		}
		min := 5
		for _, edit := range []func(*remediationResponse){
			func(r *remediationResponse) { r.SetMinSeconds = &min },
			func(r *remediationResponse) { r.ArchiveResolutions = []string{"720p"} },
			func(r *remediationResponse) { r.DisableSKUs = []string{"x"} },
			func(r *remediationResponse) { r.AllowSpikeSKUs = []string{"y"} },
		} {
			bad := hold
			edit(&bad)
			if _, err := parseRemediationJSON(string(plugin.JSON(bad))); err == nil {
				t.Fatalf("accepted keep_quarantined with edits: %+v", bad)
			}
		}
	})

	t.Run("P1-02_tier_archive_evidence_rejects_legacy_nv_and_unconfirmed_polls", func(t *testing.T) {
		m := Spec{ID: "seedance-2.5", Videos: 10, Res: []string{"480p", "720p", "1080p"}}
		// Legacy nv-only 480p tier must NOT be archivable as "nv loss".
		bLegacyNV := baseline{
			Model: m,
			SKUs: []SKU{
				{ID: "sd-480", Model: m.ID, Res: "480p", Material: "nv", Unit: "second", Cost: "0.2", Status: "active"},
				{ID: "sd-720", Model: m.ID, Res: "720p", Material: "all", Unit: "second", Cost: "0.3", Status: "active"},
			},
		}
		obsNV := []plugin.Observation{{
			Model: m.ID, SKU: "sd-480", Tier: m.ID + ":480p", NoVideo: []string{"sd-480"},
			Detail: plugin.JSON(detail{SKU: SKU{ID: "sd-480", Model: m.ID, Res: "480p", Material: "nv"}}),
		}}
		if tierHasArchiveEvidence(bLegacyNV, m, obsNV, "480p") {
			t.Fatal("P1-02: legacy nv-only tier must not pass tierHasArchiveEvidence")
		}
		// Missing 1080p tier without stability-gated ShrinkRes observation must NOT pass on 1-poll Unavailable alone.
		bAll := baseline{
			Model: m,
			SKUs: []SKU{
				{ID: "cc-sd2.5-480", Model: m.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.18", Status: "active"},
				{ID: "cc-sd2.5-720", Model: m.ID, Res: "720p", Material: "all", Unit: "second", Cost: "0.28", Status: "active"},
				{ID: "cc-sd2.5-1080", Model: m.ID, Res: "1080p", Material: "all", Unit: "second", Cost: "0.38", Status: "active"},
			},
		}
		obsNoStability := []plugin.Observation{{
			Model: m.ID, SKU: "cc-sd2.5-720", Tier: m.ID + ":720p",
			Unavailable: []string{"cc-sd2.5-1080"}, NoVideo: []string{"cc-sd2.5-480"},
			Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.5-720", Model: m.ID, Res: "720p", Material: "all"}}),
		}}
		if tierHasArchiveEvidence(bAll, m, obsNoStability, "1080p") {
			t.Fatal("P1-02: 1-poll Unavailable without ShrinkRes must not pass tierHasArchiveEvidence")
		}
		if tierHasArchiveEvidence(bAll, m, obsNoStability, "480p") {
			t.Fatal("P1-02: 1-poll NoVideo without stability-gated nv observation must not pass tierHasArchiveEvidence")
		}
	})

	t.Run("P1-04_disable_skus_requires_anomaly_evidence_and_renders_diff", func(t *testing.T) {
		model := Spec{
			ID: "kling-4.5", Family: "kling", Adapter: "cc_kling_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "可灵 4.5",
			Min: 4, Max: 45, Default: 5, Res: []string{"480p"},
			Ratios: []string{"16:9"}, Frames: true, Media: true, Exclusive: true, Images: 2, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-kling-4.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.16", Min: 4, Max: 45, Granularity: "per_second", Low: "0.08", High: "0.24", Status: "active"},
			{ID: "cc-kling-4.5-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "2.9", Min: 4, Max: 45, Granularity: "per_request", Low: "1.45", High: "4.35", Status: "active"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 18, Factor: "1",
				Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 18, CardRevision: 18, Hash: "h-k", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"480p": "0.95"}}},
			}}),
		}
		// Disabling healthy SKU without anomaly evidence must be rejected.
		obsHealthy := []plugin.Observation{{
			Model: model.ID, SKU: "cc-kling-4.5-480", Tier: model.ID + ":480p", Structural: true,
			Costs: []N{"0.16"}, Previous: []N{"0.16"}, Risk: plugin.L2,
			Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-kling-4.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.16", Min: 10, Max: 45, Status: "active"}, Description: "10-45s", Family: "kling"}),
		}}
		pBad, _ := mockAIPlugin(t, remediationResponse{
			Decision: "remediate_spec", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{},
			DisableSKUs: []string{"cc-kling-4.5-t-480"}, Reasoning: "disable healthy fallback",
		})
		b := modelBase(Registry{Models: []Spec{model}, SKUs: skus}, []Group{{
			ID: 50, Managed: true, Canary: true, Revision: 18, Factor: "1",
			Allow: []string{model.ID},
			Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 18, CardRevision: 18, Hash: "h-k", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"480p": "0.95"}}},
		}}, model.ID)
		caps, _ := pBad.Main.GetCapabilities(t.Context())
		if _, _, err := pBad.compileRemediated(t.Context(), obsHealthy, []Spec{model}, b, caps, &remediationAdjustments{
			DisableSKUs: []string{"cc-kling-4.5-t-480"}, Reasoning: "disable healthy",
		}); err == nil || !strings.Contains(err.Error(), "无退化异常证据") {
			t.Fatalf("P1-04: expected healthy SKU disable rejection, got %v", err)
		}
		// Disabling duration-incompatible SKU (10-45s on 4-45s model) while healthy per-request fallback covers 4-45s succeeds and renders diff.
		prop, _, err := pBad.compileRemediated(t.Context(), obsHealthy, []Spec{model}, b, caps, &remediationAdjustments{
			DisableSKUs: []string{"cc-kling-4.5-480"}, Reasoning: "停用时长缩小为 10-45s 的异常按秒通道，保留 4-45s 按次通道。",
		})
		if err != nil {
			t.Fatalf("P1-04: expected valid anomalous SKU disable to succeed, got %v", err)
		}
		if !strings.Contains(prop.Diff, "停用 480p 通道：cc-kling-4.5-480") || !strings.Contains(prop.Diff, "active → disabled") {
			t.Fatalf("P1-04: diff missing disabled SKU disclosure: %s", prop.Diff)
		}
		if prop.View == nil || !strings.Contains(strings.Join(prop.View.Notes, "\n"), "cc-kling-4.5-480") || !strings.Contains(strings.Join(prop.View.Notes, "\n"), "active → disabled") {
			t.Fatalf("P1-04: card view missing disabled SKU disclosure: %+v", prop.View)
		}
		_ = cat
	})

	t.Run("P1-05_adopt_manual_card_scoping_and_P2-03_archived_ramp", func(t *testing.T) {
		at := time.Now().UTC().Add(-time.Hour)
		locked := time.Now().UTC().Add(time.Hour)
		model := Spec{
			ID: "seedance-2.6-flash", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "canary", Mode: "per_second", Label: "Seedance 2.6 Flash",
			Min: 4, Max: 30, Default: 4, Res: []string{"720p"},
			ArchivedResolutions: map[string]time.Time{"480p": at},
			Ratios:              []string{"16:9"}, Frames: true, Media: true, Exclusive: true, Images: 10, Audios: 5, Videos: 0, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-sd2.6-flash-720", Model: model.ID, Res: "720p", Material: "nv", Unit: "second", Cost: "0.16", Min: 4, Max: 30, Granularity: "per_second", Low: "0.08", High: "0.32", Status: "canary"},
			{ID: "cc-sd2.6-flash-480-arch", Model: model.ID, Res: "480p", Material: "nv", Unit: "second", Cost: "0.10", Min: 4, Max: 30, Granularity: "per_second", Low: "0.05", High: "0.20", Status: "archived", ArchivedAt: &at},
		}
		// Group 50 is LOCKED manual & breaching floor; Group 51 is UNLOCKED healthy manual.
		gLockedBreach := Group{
			ID: 50, Managed: true, Canary: true, Revision: 10, Factor: "1", Allow: []string{model.ID},
			Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 10, CardRevision: 9, Hash: "h50", Lock: &locked, Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"720p": "0.10", "480p:base": "3.0", "480p:step": "0.05"}}},
		}
		gHealthy := Group{
			ID: 51, Managed: true, Canary: true, Revision: 10, Factor: "1", Allow: []string{model.ID},
			Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 10, CardRevision: 9, Hash: "h51", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"720p": "0.40", "480p": "0.25"}}},
		}
		bLocked := baseline{Model: model, SKUs: skus, Groups: []Group{gLockedBreach, gHealthy}}
		v := &Plugin{}
		if _, built := v.adoptManualCardProposal(nil, bLocked, "分组 #50 破地板 MANUAL_OWNED_CARD", "reason", "gpt-6.3-astra", "medium", false); built {
			t.Fatal("P1-05: must NOT adopt unrelated healthy group 51 when blocking group 50 is locked")
		}
		// Now unlock group 50: only implicated group 50 should be adopted, NOT healthy group 51.
		gUnlockedBreach := gLockedBreach
		gUnlockedBreach.Cards = []Card{gLockedBreach.Cards[0]}
		gUnlockedBreach.Cards[0].Lock = nil
		bUnlocked := baseline{Model: model, SKUs: skus, Groups: []Group{gUnlockedBreach, gHealthy}}
		adoptProp, built := v.adoptManualCardProposal(nil, bUnlocked, "破地板 MANUAL_OWNED_CARD", "reason", "gpt-6.3-astra", "medium", false)
		if !built {
			t.Fatal("P1-05: expected implicated unlocked group 50 to be adopted")
		}
		var pl Payload
		_ = json.Unmarshal(adoptProp.Video, &pl)
		if len(pl.Updates) != 1 || pl.Updates[0].ID != 50 {
			t.Fatalf("P1-05: expected only group 50 to be adopted, got %+v", pl.Updates)
		}
		// P1-05 CheckPlan must reject non-CNY or unmanaged group.
		badBase := bUnlocked
		badBase.Groups = slices.Clone(bUnlocked.Groups)
		badBase.Groups[0].Managed = false
		adoptProp.Before = plugin.JSON(badBase)
		if v.CheckPlan(adoptProp, "1") == nil {
			t.Fatal("P1-05: CheckPlan must reject unmanaged group for adopt_manual_card")
		}

		// P2-03: archived tier 480p holds base+step keys on manual card -> narrowing MinSeconds must be detected early!
		req := buildRemediationRequest(nil, bUnlocked, "test", Registry{})
		if len(req.Groups) == 0 || !req.Groups[0].CardHasBaseStep {
			t.Fatalf("P2-03: buildRemediationRequest missed archived-tier base+step key: %+v", req.Groups)
		}
		pMock, _ := mockAIPlugin(t, remediationResponse{Decision: "escalate", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "x"})
		caps, _ := pMock.Main.GetCapabilities(t.Context())
		// Note: remove archived SKU so step 3.5 doesn't trigger before step 5's base+step check.
		bNoArchSKU := bUnlocked
		bNoArchSKU.SKUs = []SKU{skus[0]}
		obsDummy := []plugin.Observation{{Model: model.ID, SKU: "cc-sd2.6-flash-720", Tier: model.ID + ":720p", Costs: []N{"0.16"}, Previous: []N{"0.16"}, Risk: plugin.L2, Detail: plugin.JSON(detail{SKU: skus[0]})}}
		_, _, err := pMock.compileRemediated(t.Context(), obsDummy, []Spec{model}, bNoArchSKU, caps, &remediationAdjustments{SetMinSeconds: intPtr(5), Reasoning: "narrow"})
		if err == nil || !strings.Contains(err.Error(), "base/step") {
			t.Fatalf("P2-03: expected archived-tier base/step precheck error, got %v", err)
		}
	})

	t.Run("P1-01_never_downgrades_L3_tariff_to_L2", func(t *testing.T) {
		// Locked manual card with floor violation -> v.tariffs raises L3; compileWith must reject rather than downgrade to L2!
		locked := time.Now().UTC().Add(time.Hour)
		model := Spec{
			ID: "kling-4.5", Family: "kling", Adapter: "cc_kling_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "可灵 4.5",
			Min: 4, Max: 45, Default: 5, Res: []string{"480p"},
			Ratios: []string{"16:9"}, Frames: true, Media: true, Exclusive: true, Images: 2, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-kling-4.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.50", Min: 4, Max: 45, Granularity: "per_second", Low: "0.25", High: "0.75", Status: "active"},
		}
		g := Group{
			ID: 50, Managed: true, Canary: true, Revision: 1, Factor: "1", Allow: []string{model.ID},
			Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 1, CardRevision: 1, Hash: "h1", Lock: &locked, Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"480p": "0.20"}}},
		}
		b := baseline{Model: model, SKUs: skus, Groups: []Group{g}}
		obs := []plugin.Observation{{
			Model: model.ID, SKU: "cc-kling-4.5-480", Tier: model.ID + ":480p", Structural: true,
			Costs: []N{"0.50"}, Previous: []N{"0.50"}, Risk: plugin.L2,
			Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-kling-4.5-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.50", Min: 5, Max: 45, Status: "active"}, Description: "5-45s", Family: "kling"}),
		}}
		pMock, _ := mockAIPlugin(t, remediationResponse{Decision: "escalate", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "x"})
		caps, _ := pMock.Main.GetCapabilities(t.Context())
		_, _, err := pMock.compileRemediated(t.Context(), obs, []Spec{model}, b, caps, &remediationAdjustments{SetMinSeconds: intPtr(5), Reasoning: "narrow"})
		if err == nil {
			t.Fatal("P1-01: locked card tariff failure must not be downgraded from L3 to L2")
		}
	})

	t.Run("R2_P1-03_raw_L3_observation_never_enters_AI", func(t *testing.T) {
		model := Spec{
			ID: "happywan-1.0-prime", Family: "happywan", Adapter: "cc_happywan_v1", Origin: origin,
			Status: "active", Mode: "base_plus_second", Label: "HappyWan Prime",
			Min: 4, Max: 45, Default: 5, Res: []string{"480p"}, Ratios: []string{"16:9"},
			Frames: true, Media: true, Exclusive: true, Images: 50, Audios: 10, Videos: 10, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-happywan-prime-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "2.8", Min: 4, Max: 45, Granularity: "per_request", Low: "1.4", High: "5.6", Status: "active"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 1, Factor: "0.85", Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 1, CardRevision: 1, Hash: "h1", Mode: "base_plus_second", Currency: "CNY", Tiers: map[string]N{"480p:base": "5.1", "480p:step": "0.1"}}},
			}}),
		}
		// Batch mixes 1 L3 unit-conflict new SKU + 1 normal L2 new SKU.
		mixedObs := []plugin.Observation{
			{
				Model: model.ID, SKU: "happywan-prime-720", Tier: model.ID + ":720p", Costs: []N{"0.29"}, Risk: plugin.L3,
				Issue:  "720p 档位 SKU happywan-prime-720 未标明按秒还是按次或字段冲突",
				Detail: plugin.JSON(detail{SKU: SKU{ID: "happywan-prime-720", Model: model.ID, Res: "720p", Material: "nv", Unit: "", Cost: "0.29", Min: 4, Max: 45, Status: "canary"}}),
			},
			{
				Model: model.ID, SKU: "cc-happywan-prime-t-720", Tier: model.ID + ":720p", Costs: []N{"3.4"}, Risk: plugin.L2,
				Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-happywan-prime-t-720", Model: model.ID, Res: "720p", Material: "all", Unit: "request", Cost: "3.4", Min: 4, Max: 45, Status: "canary"}}),
			},
		}
		pAI, calls := mockAIPlugin(t, remediationResponse{
			Decision: "remediate_spec", ArchiveResolutions: []string{},
			DropIncompatibleAdditions: []string{"happywan-prime-720"}, DisableSKUs: []string{}, Reasoning: "drop L3",
		})
		props, err := pAI.Propose(t.Context(), mixedObs, cat)
		if err != nil || len(props) != 1 || props[0].Risk != plugin.L3 || props[0].Deferred {
			t.Fatalf("R2 P1-03: batch containing raw L3 must remain L3 isolated, got err=%v props=%+v", err, props)
		}
		if *calls != 0 {
			t.Fatalf("R2 P1-03: AI must NOT be called when raw L3 observation is present, got %d calls", *calls)
		}
		if _, fixed, err := pAI.Remediate(t.Context(), mixedObs, cat, props[0], "L3 conflict"); err != nil || fixed || *calls != 0 {
			t.Fatalf("R2 P1-03: post-Plan Remediate must also reject raw L3 batches without calling AI")
		}
		// R3 P1-02: Normalize propagates ModelHasRawL3 across sibling SKUs (including duplicate-row and malformed-type conflicts),
		// so even when stability filtering selects only the healthy L2 sibling, Propose still blocks AI with 0 calls.
		rawMalformedAndDup := plugin.JSON(map[string]any{
			"success": true, "group_ratio": map[string]float64{"default": 1},
			"data": []json.RawMessage{
				json.RawMessage(`{"model_name":"cc-happywan-prime-t-480","model_price":2.8,"enable_groups":["default"],"per_second_billing":false,"description":"480p 10视频 4-45s"}`),
				json.RawMessage(`{"model_name":"happywan-prime-480","model_price":0.16,"enable_groups":["default"],"per_second_billing":"true","description":"480p 0视频 4-45s"}`),
			},
		})
		normObs, err := pAI.Normalize(plugin.UpstreamSnapshot{Raw: rawMalformedAndDup, Catalog: cat})
		if err != nil {
			t.Fatalf("Normalize with malformed sibling row failed: %v", err)
		}
		var healthySibling []plugin.Observation
		for _, o := range normObs {
			if o.SKU == "cc-happywan-prime-t-480" {
				if !o.ModelHasRawL3 || !strings.Contains(o.ModelRawL3Issue, "happywan-prime-480") {
					t.Fatalf("R3 P1-02: expected ModelHasRawL3 propagated to sibling SKU, got %+v", o)
				}
				if slices.Contains(o.Unavailable, "happywan-prime-480") {
					t.Fatalf("R3 P1-02: conflicting sibling must not masquerade as Unavailable: %+v", o.Unavailable)
				}
				o.Structural = true
				healthySibling = append(healthySibling, o)
			}
		}
		if len(healthySibling) != 1 {
			t.Fatalf("R3 P1-02: expected healthy sibling with ModelHasRawL3, got obs=%+v", normObs)
		}
		propsBlocked, err := pAI.Propose(t.Context(), healthySibling, cat)
		if err != nil || len(propsBlocked) != 1 || propsBlocked[0].Risk != plugin.L3 || *calls != 0 {
			t.Fatalf("R3 P1-02: ModelHasRawL3 must block AI even when only healthy sibling enters Propose, got err=%v calls=%d props=%+v", err, *calls, propsBlocked)
		}
		// R4 P1-02a: Brand-new cold-start model carrying ModelHasRawL3 must short-circuit to L3 BEFORE AI spec extraction (*calls == 0).
		newModelObs := []plugin.Observation{{
			Model: "happywan-2.0", SKU: "happywan-2.0-480", Tier: "happywan-2.0:480p",
			NewModel: true, Costs: []N{"0.15"}, Risk: plugin.L2,
			ModelHasRawL3: true, ModelRawL3Issue: "同模型通道 happywan-2.0-720 缺少结构化计费单位",
			Detail: plugin.JSON(detail{SKU: SKU{ID: "happywan-2.0-480", Model: "happywan-2.0", Res: "480p", Material: "nv", Unit: "second", Cost: "0.15", Status: "canary"}, Description: "480p 4-45s", Family: "happywan"}),
		}}
		propsCold, err := pAI.Propose(t.Context(), newModelObs, cat)
		if err != nil || len(propsCold) != 1 || propsCold[0].Risk != plugin.L3 || *calls != 0 {
			t.Fatalf("R4 P1-02a: cold-start model with ModelHasRawL3 must short-circuit to L3 with 0 AI calls, got err=%v calls=%d props=%+v", err, *calls, propsCold)
		}
		// R4 P1-02b: Existing model with PricingAdvisorEnabled=true and ModelHasRawL3 must short-circuit BEFORE AI pricing advisor (*calls == 0).
		pAI.AI.PricingAdvisorEnabled = true
		hikeObs := []plugin.Observation{{
			Model: model.ID, SKU: "cc-happywan-prime-t-480", Tier: model.ID + ":480p",
			Costs: []N{"3.2"}, Previous: []N{"2.8"}, Risk: plugin.L2,
			ModelHasRawL3: true, ModelRawL3Issue: "同模型通道 happywan-prime-480 存在字段类型异常",
			Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-happywan-prime-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "3.2", Min: 4, Max: 45, Status: "active"}, Description: "480p 10视频 4-45s", Family: "happywan"}),
		}}
		propsAdvisor, err := pAI.Propose(t.Context(), hikeObs, cat)
		if err != nil || len(propsAdvisor) != 1 || propsAdvisor[0].Risk != plugin.L3 || *calls != 0 {
			t.Fatalf("R4 P1-02b: PricingAdvisorEnabled=true with ModelHasRawL3 must short-circuit to L3 with 0 AI calls, got err=%v calls=%d props=%+v", err, *calls, propsAdvisor)
		}
	})

	t.Run("R2_P1-04_mixed_all_nv_archived_tier_stays_quiet_until_all_returns", func(t *testing.T) {
		at := time.Now().UTC().Add(-2 * time.Hour)
		model := Spec{
			ID: "happywan-1.0-prime", Family: "happywan", Adapter: "cc_happywan_v1", Origin: origin,
			Status: "active", Mode: "base_plus_second", Label: "HappyWan Prime",
			Min: 4, Max: 45, Default: 5, Res: []string{"480p"},
			ArchivedResolutions: map[string]time.Time{"1080p": at},
			Ratios:              []string{"16:9"}, Frames: true, Media: true, Exclusive: true, Images: 50, Audios: 10, Videos: 10, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-happywan-prime-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "2.8", Min: 4, Max: 45, Status: "active"},
			// Archived 1080p tier has BOTH a baseline `nv` per-second SKU and a baseline `all` per-request SKU.
			{ID: "happywan-prime-1080", Model: model.ID, Res: "1080p", Material: "nv", Unit: "second", Cost: "0.54", Min: 4, Max: 45, Status: "archived", ArchivedAt: &at},
			{ID: "cc-happywan-prime-t-1080", Model: model.ID, Res: "1080p", Material: "all", Unit: "request", Cost: "4.0", Min: 4, Max: 45, Status: "archived", ArchivedAt: &at},
		}
		cat := plugin.MainCatalog{Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus})}
		v := &Plugin{}
		// Upstream still sells both 1080p SKUs, but cc-happywan-prime-t-1080 is still `0视频` (nv).
		stillDegraded := plugin.JSON(map[string]any{
			"success": true, "group_ratio": map[string]float64{"default": 1},
			"data": []offer{
				{Name: "cc-happywan-prime-t-480", Price: 2.8, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 10视频 / 480p / 4-45s"},
				{Name: "happywan-prime-1080", Price: 0.54, PerSecondBilling: boolPtr(true), Groups: []string{"default"}, Description: "50图 / 0视频 / 1080p / 4-45s"},
				{Name: "cc-happywan-prime-t-1080", Price: 4.0, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 0视频 / 1080p / 4-45s"},
			},
		})
		obs1, err := v.Normalize(plugin.UpstreamSnapshot{Raw: stillDegraded, Catalog: cat})
		if err != nil {
			t.Fatalf("Normalize failed: %v", err)
		}
		for _, o := range obs1 {
			if o.RestoreRes == "1080p" || o.SKU == "happywan-prime-1080" || o.SKU == "cc-happywan-prime-t-1080" {
				t.Fatalf("R2 P1-04: sibling nv SKU on archived all/nv tier must NOT emit RestoreRes while tier lacks all: %+v", o)
			}
		}
		// Once cc-happywan-prime-t-1080 regains 10视频 (`all`), the tier restores cleanly.
		regainedAll := plugin.JSON(map[string]any{
			"success": true, "group_ratio": map[string]float64{"default": 1},
			"data": []offer{
				{Name: "cc-happywan-prime-t-480", Price: 2.8, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 10视频 / 480p / 4-45s"},
				{Name: "happywan-prime-1080", Price: 0.54, PerSecondBilling: boolPtr(true), Groups: []string{"default"}, Description: "50图 / 0视频 / 1080p / 4-45s"},
				{Name: "cc-happywan-prime-t-1080", Price: 4.0, PerSecondBilling: boolPtr(false), Groups: []string{"default"}, Description: "50图 / 10视频 / 1080p / 4-45s"},
			},
		})
		obs2, err := v.Normalize(plugin.UpstreamSnapshot{Raw: regainedAll, Catalog: cat})
		if err != nil {
			t.Fatalf("Normalize regained failed: %v", err)
		}
		if !slices.ContainsFunc(obs2, func(o plugin.Observation) bool {
			return o.SKU == "cc-happywan-prime-t-1080" && o.RestoreRes == "1080p" && o.Risk == plugin.L2
		}) {
			t.Fatalf("R2 P1-04: expected L2 RestoreRes=1080p once `all` returns, got %+v", obs2)
		}
	})

	t.Run("R2_P1-05_disable_skus_protects_baseline_nv_and_partial_duration", func(t *testing.T) {
		model := Spec{
			ID: "happywan-1.0-prime", Family: "happywan", Adapter: "cc_happywan_v1", Origin: origin,
			Status: "active", Mode: "base_plus_second", Label: "HappyWan Prime",
			Min: 4, Max: 45, Default: 5, Res: []string{"1080p"}, Ratios: []string{"16:9"},
			Frames: true, Media: true, Exclusive: true, Images: 50, Audios: 10, Videos: 10, Prompt: 15000,
		}
		skus := []SKU{
			// Healthy cheap baseline nv channel (¥0.54/s) + healthy baseline partial-duration channel (6-30s) + full all channel.
			{ID: "happywan-prime-1080", Model: model.ID, Res: "1080p", Material: "nv", Unit: "second", Cost: "0.54", Min: 4, Max: 45, Granularity: "per_second", Low: "0.27", High: "1.08", Status: "active"},
			{ID: "happywan-prime-1080-mid", Model: model.ID, Res: "1080p", Material: "all", Unit: "request", Cost: "3.5", Min: 6, Max: 30, Granularity: "per_request", Low: "1.75", High: "7.0", Status: "active"},
			{ID: "cc-happywan-prime-t-1080", Model: model.ID, Res: "1080p", Material: "all", Unit: "request", Cost: "4.0", Min: 4, Max: 45, Granularity: "per_request", Low: "2.0", High: "8.0", Status: "active"},
		}
		g := Group{
			ID: 50, Managed: true, Canary: true, Revision: 1, Factor: "0.85", Allow: []string{model.ID},
			Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 1, CardRevision: 1, Hash: "h1", Mode: "base_plus_second", Currency: "CNY", Tiers: map[string]N{"1080p:base": "7.2", "1080p:step": "0.1"}}},
		}
		b := baseline{Model: model, SKUs: skus, Groups: []Group{g}}
		obs := []plugin.Observation{{
			Model: model.ID, SKU: "cc-happywan-prime-t-1080", Tier: model.ID + ":1080p",
			Costs: []N{"4.0"}, Previous: []N{"4.0"}, Risk: plugin.L2,
			Detail: plugin.JSON(detail{SKU: skus[2]}),
		}}
		pMock, _ := mockAIPlugin(t, remediationResponse{Decision: "escalate", ArchiveResolutions: []string{}, DropIncompatibleAdditions: []string{}, DisableSKUs: []string{}, Reasoning: "x"})
		caps, _ := pMock.Main.GetCapabilities(t.Context())
		// Attempting to disable healthy baseline `nv` per-second SKU must be REJECTED.
		if _, _, err := pMock.compileRemediated(t.Context(), obs, []Spec{model}, b, caps, &remediationAdjustments{
			DisableSKUs: []string{"happywan-prime-1080"}, Reasoning: "try disable cheap nv",
		}); err == nil {
			t.Fatal("R2 P1-05: healthy baseline nv channel must NOT be disabled by AI")
		}
		// Attempting to disable healthy baseline partial-duration SKU (6-30s unchanged) must be REJECTED.
		if _, _, err := pMock.compileRemediated(t.Context(), obs, []Spec{model}, b, caps, &remediationAdjustments{
			DisableSKUs: []string{"happywan-prime-1080-mid"}, Reasoning: "try disable healthy partial duration",
		}); err == nil {
			t.Fatal("R2 P1-05: healthy baseline partial-duration channel must NOT be disabled by AI")
		}
		// R3 P2-01: partial-duration IMPROVEMENT (baseline 6-30s -> improved 5-35s on 4-45s model) must NOT be treated as degradation!
		obsImproved := []plugin.Observation{{
			Model: model.ID, SKU: "happywan-prime-1080-mid", Tier: model.ID + ":1080p", Structural: true,
			Costs: []N{"3.5"}, Previous: []N{"3.5"}, Risk: plugin.L2,
			Detail: plugin.JSON(detail{SKU: SKU{ID: "happywan-prime-1080-mid", Model: model.ID, Res: "1080p", Material: "all", Unit: "request", Cost: "3.5", Min: 5, Max: 35, Status: "active"}, Description: "5-35s", Family: "happywan"}),
		}}
		if _, _, err := pMock.compileRemediated(t.Context(), obsImproved, []Spec{model}, b, caps, &remediationAdjustments{
			DisableSKUs: []string{"happywan-prime-1080-mid"}, Reasoning: "try disable improved duration channel",
		}); err == nil {
			t.Fatal("R3 P2-01: duration improvement (6-30s -> 5-35s) must NOT be treated as degradation")
		}
	})

	t.Run("R2_P1-06_and_R3_P1-03_no_keyword_adopt_of_healthy_manual_ramp_group", func(t *testing.T) {
		model := Spec{
			ID: "seedance-2.5", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "active", Mode: "per_second", Label: "Seedance 2.5",
			Min: 5, Max: 30, Default: 5, Res: []string{"720p"}, Ratios: []string{"16:9"},
			Frames: true, Media: true, Exclusive: true, Images: 30, Audios: 10, Videos: 0, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-sd2.5-720", Model: model.ID, Res: "720p", Material: "all", Unit: "second", Cost: "0.22", Min: 5, Max: 30, Status: "active"},
		}
		// Group 50 (0.85) is dispatch-managed and triggers generic floor refusal;
		// Group 51 (1.0) is a HEALTHY manual group WITH base/step hybrid ramp keys (satisfying 30% floor at all 5-30s).
		b := baseline{
			Model: model,
			SKUs:  skus,
			Groups: []Group{
				{ID: 50, Managed: true, Revision: 5, Factor: "0.85", Allow: []string{model.ID}, Cards: []Card{{Model: model.ID, Owner: "dispatch", Revision: 5, CardRevision: 5, Hash: "h50", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"720p": "0.30"}}}},
				{ID: 51, Managed: true, Revision: 5, Factor: "1", Allow: []string{model.ID}, Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 5, CardRevision: 5, Hash: "h51", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"720p": "0.40", "720p:base": "4.0", "720p:step": "0.35"}}}},
			},
		}
		v := &Plugin{}
		// Even with generic keywords ("MANUAL_OWNED_CARD", "时长", "base/step") in failure message,
		// without an explicit group ID, floor breach, or concrete minSecondsShift, healthy manual ramp group #51 MUST NOT be adopted!
		if observationsRequireMinSecondsShift(nil, b) {
			t.Fatal("R3 P1-03: healthy 5-30s SKU must not trigger minSecondsShift")
		}
		if _, built := v.adoptManualCardProposal(nil, b, "primary_margin_floor negative_margin MANUAL_OWNED_CARD 时长 base/step", "reason", "gpt-6.3-astra", "medium", false); built {
			t.Fatal("R3 P1-03: generic keywords without concrete minSecondsShift must NOT adopt healthy manual ramp group 51")
		}
	})

	t.Run("R2_P2-02_defer_additions_requires_exact_coverage_of_new_skus", func(t *testing.T) {
		model := Spec{
			ID: "seedance-2.6-flash", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin,
			Status: "canary", Mode: "per_second", Label: "Seedance 2.6 Flash",
			Min: 4, Max: 30, Default: 4, Res: []string{"720p"}, Ratios: []string{"16:9"},
			Frames: true, Media: true, Exclusive: true, Images: 10, Audios: 5, Videos: 0, Prompt: 15000,
		}
		skus := []SKU{
			{ID: "cc-sd2.6-flash-720", Model: model.ID, Res: "720p", Material: "nv", Unit: "second", Cost: "0.16", Min: 4, Max: 30, Status: "canary"},
		}
		cat := plugin.MainCatalog{
			Registry: plugin.JSON(Registry{Models: []Spec{model}, SKUs: skus}),
			Groups: plugin.JSON([]Group{{
				ID: 50, Managed: true, Canary: true, Revision: 23, Factor: "1", Allow: []string{model.ID},
				Cards: []Card{{Model: model.ID, Owner: "manual", Revision: 23, CardRevision: 19, Hash: "h-sd26f", Mode: "per_second", Currency: "CNY", Tiers: map[string]N{"720p": "0.29", "720p:base": "5.3", "720p:step": "0.08"}}},
			}}),
		}
		obs := []plugin.Observation{
			{Model: model.ID, SKU: "cc-sd2.6-flash-480", Tier: model.ID + ":480p", Costs: []N{"0.1"}, Risk: plugin.L2, Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.6-flash-480", Model: model.ID, Res: "480p", Material: "all", Unit: "second", Cost: "0.1", Min: 5, Max: 30, Status: "canary"}, Description: "5-30s", Family: "seedance"})},
			{Model: model.ID, SKU: "cc-sd2.6-flash-t-480", Tier: model.ID + ":480p", Costs: []N{"1.8"}, Risk: plugin.L2, Detail: plugin.JSON(detail{SKU: SKU{ID: "cc-sd2.6-flash-t-480", Model: model.ID, Res: "480p", Material: "all", Unit: "request", Cost: "1.8", Min: 5, Max: 30, Status: "canary"}, Description: "5-30s", Family: "seedance"})},
		}
		for name, dropList := range map[string][]string{
			"empty_list":    {},
			"partial_1_of2": {"cc-sd2.6-flash-480"},
			"unknown_sku":   {"cc-sd2.6-flash-480", "non-existent"},
		} {
			pAI, _ := mockAIPlugin(t, remediationResponse{
				Decision: "defer_additions", ArchiveResolutions: []string{},
				DropIncompatibleAdditions: dropList, DisableSKUs: []string{}, Reasoning: "partial defer",
			})
			props, err := pAI.Propose(t.Context(), obs, cat)
			if err != nil || len(props) != 1 || props[0].Deferred || props[0].Risk != plugin.L3 {
				t.Fatalf("R2 P2-02 %s: expected invalid defer scope to be rejected (not silently deferred), got err=%v props=%+v", name, err, props)
			}
		}
	})
}
