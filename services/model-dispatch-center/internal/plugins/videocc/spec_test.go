package videocc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestBandsAndFallback(t *testing.T) {
	r := Rules{Bands: []Rule{{From: "0.2", To: "0.3", Resolution: "720p", Min: 10, Markup: "1.10"}}}
	p, e := r.Price("0.20", "per_second", "720p", 5, 15)
	if e != nil || p.PerSec != "0.42" {
		t.Fatal(p, e)
	}
	p, e = r.Price("0.20", "per_second", "480p", 5, 15)
	if e != nil || p.PerSec != "0.36" {
		t.Fatal(p, e)
	}
	p = Price{PerSec: "0.40", Min: 5}
	if w := window(SKU{Unit: "request", Min: 5, Max: 30, Cost: "4.20"}, p, "0.85"); w != "17–30s" {
		t.Fatal(w)
	}
	if (Rules{Lambda: "1.01"}).Validate() == nil || (Rules{Lambda: "0.49"}).Validate() == nil {
		t.Fatal("lambda")
	}
	if (Rules{FloorMarkup: "0.25"}).Validate() == nil {
		t.Fatal("floor below 30% must be rejected")
	}
	if !strings.Contains(plugin.Example("0.36", "0.2"), "80.00% · 会计毛利率 gross_margin 44.44%") {
		t.Fatal("conversion")
	}
}

func TestStrictExtraction(t *testing.T) {
	var caps mainclient.Capabilities
	caps.Video.Adapters = []string{"adapter"}
	caps.Video.Origins = []string{origin}
	caps.Video.Max = 120
	caps.Video.Ratios = []string{"1:1"}
	caps.Video.Resolutions = []string{"720p"}
	m := Spec{ID: "template", Adapter: "adapter", Max: 15, Images: 4, Res: []string{"720p"}, Ratios: []string{"1:1"}, Min: 5, Default: 5, Prompt: 1000}
	x := extraction{Spec: m, Granularity: "per_second"}
	x.Max = 30
	if !exceedsTemplate(x, m) || validate(x, m, caps, "normal") != plugin.L2 || validate(x, m, caps, "new unknown_role") != plugin.L3 {
		t.Fatal("risk")
	}
	if _, err := (Analyzer{}).extract(t.Context(), strings.Repeat("a", 16001), m, caps); err == nil || !strings.Contains(err.Error(), "16001") || !strings.Contains(err.Error(), "16000") {
		t.Fatal(err)
	}
	x.Adapter = "arbitrary"
	if validate(x, m, caps, "") != plugin.L3 {
		t.Fatal("adapter")
	}
	for _, extra := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Format struct{ Type string } `json:"response_format"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil ||
				req.Format.Type != "json_schema" ||
				r.Header.Get("Authorization") != "Bearer sk-test" ||
				r.URL.Path != "/v1/chat/completions" {
				t.Error("schema request")
			}
			fields := map[string]any{"protocol_adapter": "adapter", "billing_granularity": "per_second", "min_seconds": 5, "max_seconds": 15, "default_seconds": 5, "max_reference_images": 2, "max_reference_audios": 0, "max_reference_videos": 0, "max_prompt_chars": 1000, "supports_frames": false, "supports_combined_frames_and_references": false, "supports_media": false, "frame_ref_exclusive": false, "ratios": []string{"1:1"}, "resolutions": []string{"720p"}}
			if extra {
				fields["price"] = 1
			}
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(plugin.JSON(fields))}}}})
		}))
		a := Analyzer{Base: server.URL + "/v1", Key: "sk-test", HTTP: server.Client()}
		_, e := a.extract(context.Background(), "normal", m, caps)
		server.Close()
		if (e != nil) != extra {
			t.Fatal(e)
		}
	}
}

func TestLiveSeedance26DiscoveryAndPricing(t *testing.T) {
	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/admin/dispatch/capabilities" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"video_cc": map[string]any{
					"protocol_adapters": []string{"cc_seedance_v1", "cc_kling_v1"},
					"origins":           []string{origin},
					"resolutions":       []string{"480p", "720p", "1080p", "4k"},
					"ratios":            []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
					"materials":         []string{"all", "nv"},
					"min_seconds_bound": 1,
					"max_seconds_bound": 120,
				},
			},
		})
	}))
	defer mainSrv.Close()

	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode ai req: %v", err)
		}
		userMsg := req.Messages[len(req.Messages)-1].Content
		maxImages, maxAudios := 30, 10
		if strings.Contains(userMsg, "cc-sd2.6-flash") {
			maxImages, maxAudios = 10, 5
		}
		fields := map[string]any{
			"protocol_adapter":                        "cc_seedance_v1",
			"billing_granularity":                     "per_second",
			"min_seconds":                             4,
			"max_seconds":                             30,
			"default_seconds":                         5,
			"max_reference_images":                    maxImages,
			"max_reference_audios":                    maxAudios,
			"max_reference_videos":                    0,
			"max_prompt_chars":                        4000,
			"supports_frames":                         true,
			"supports_combined_frames_and_references": false,
			"supports_media":                          true,
			"frame_ref_exclusive":                     true,
			"ratios":                                  []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			"resolutions":                             []string{"720p"},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": string(plugin.JSON(fields))}}},
		})
	}))
	defer aiSrv.Close()

	p := &Plugin{
		HTTP: mainSrv.Client(),
		Main: mainclient.New(mainSrv.URL, "adm_sc_testkey_1234567890", strings.Repeat("s", 32), "", 30*time.Second, nil),
		AI:   Analyzer{Base: aiSrv.URL + "/v1", Key: "sk-test-1234567890123456", Model: "gpt-5-mini", HTTP: aiSrv.Client()},
	}
	reg := Registry{
		Models: []Spec{{
			ID: "seedance-2.5", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin, Status: "active", Mode: "per_second",
			Min: 5, Max: 30, Default: 5, Res: []string{"480p", "720p", "1080p", "4k"}, Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			Frames: true, Media: true, Exclusive: true, Images: 30, Audios: 10, Videos: 10, Prompt: 4000,
		}},
		SKUs: []SKU{
			{ID: "cc-sd2.5-720", Model: "seedance-2.5", Res: "720p", Material: "all", Unit: "second", Cost: "0.22", Min: 5, Max: 30, Granularity: "per_second", Low: "0.10", High: "0.50", Status: "active"},
			{ID: "cc-sd2.5-4k", Model: "seedance-2.5", Res: "4k", Material: "all", Unit: "second", Cost: "0.35", Min: 5, Max: 30, Granularity: "per_second", Low: "0.18", High: "0.70", Status: "active"},
		},
	}
	groups := []Group{{ID: 50, Managed: true, Canary: true, Factor: "1", Revision: 1}}
	cat := plugin.MainCatalog{Registry: plugin.JSON(reg), Groups: plugin.JSON(groups)}
	raw := []byte(`{"success":true,"data":[
		{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":0.22,"description":"5-30s，720p，30图10音频10视频"},
		{"enable_groups":["default"],"model_name":"cc-sd2.5-4k","model_price":0.35,"description":"5-30s，4k，30图10音频10视频"},
		{"enable_groups":["default"],"model_name":"cc-sd2.6-720","model_price":0.3,"description":"4-30s，720p，30图10音频0视频"},
		{"enable_groups":["default"],"model_name":"cc-sd2.6-flash-720","model_price":0.16,"description":"4-30s，720p，10图5音频0视频"},
		{"enable_groups":["default"],"model_name":"cc-sd2.6-flash-t-720","model_price":2.9,"description":"4-30s，720p，10图5音频"}
	]}`)
	var seeded Registry
	_ = json.Unmarshal(cat.Registry, &seeded)
	flash := seeded.Models[0]
	flash.ID = "seedance-2.5-flash"
	seeded.Models = append(seeded.Models, flash)
	cat.Registry = plugin.JSON(seeded)
	obs, err := p.Normalize(plugin.UpstreamSnapshot{Raw: raw, Catalog: cat})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var newObs []plugin.Observation
	for _, o := range obs {
		if o.NewModel {
			newObs = append(newObs, o)
		}
	}
	if len(newObs) != 3 {
		t.Fatalf("expected 3 new 2.6 observations, got %d: %+v", len(newObs), newObs)
	}
	proposals, err := p.Propose(context.Background(), newObs, cat)
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if len(proposals) != 2 {
		t.Fatalf("expected 2 proposals (seedance-2.6 & seedance-2.6-flash), got %d", len(proposals))
	}
	byModel := map[string]plugin.Proposal{}
	for _, prop := range proposals {
		var pl Payload
		if err := json.Unmarshal(prop.Video, &pl); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		byModel[pl.Model.ID] = prop
		if prop.Risk != plugin.L2 || prop.Action != "upsert_model" {
			t.Fatalf("model %s unexpected risk=%v action=%s summary=%s", pl.Model.ID, prop.Risk, prop.Action, prop.Summary)
		}
		for _, sku := range pl.SKUs {
			if !plugin.Positive(sku.Low) || !plugin.Positive(sku.High) || rat(sku.High).Cmp(rat(sku.Low)) < 0 {
				t.Fatalf("sku %s missing valid baseline bounds: low=%s high=%s", sku.ID, sku.Low, sku.High)
			}
		}
	}
	var p26, p26f Payload
	_ = json.Unmarshal(byModel["seedance-2.6"].Video, &p26)
	_ = json.Unmarshal(byModel["seedance-2.6-flash"].Video, &p26f)
	if p26.Updates[0].Tiers["720p"] != "0.54" || p26.Updates[0].Revision != 1 {
		t.Fatalf("seedance-2.6 720p want 0.54 rev=1, got %s rev=%d", p26.Updates[0].Tiers["720p"], p26.Updates[0].Revision)
	}
	if p26f.Updates[0].Tiers["720p"] != "0.29" || p26f.Updates[0].Tiers["720p:base"] != "5.30" || p26f.Updates[0].Tiers["720p:step"] != "0.08" || len(p26f.SKUs) != 2 || p26f.Updates[0].Revision != 1 {
		t.Fatalf("seedance-2.6-flash want hybrid ramp 0.29 / 5.30+0.08 with 2 SKUs rev=1, got tiers=%v skus=%d rev=%d", p26f.Updates[0].Tiers, len(p26f.SKUs), p26f.Updates[0].Revision)
	}
	if !strings.Contains(byModel["seedance-2.6-flash"].Summary, "cc-sd2.6-flash-t-720 采购成本：¥2.90/次") || !strings.Contains(byModel["seedance-2.6-flash"].Diff, "13–30s 内均满足毛利地板") || !strings.Contains(byModel["seedance-2.6-flash"].Diff, "19–30s 更省钱") || !strings.Contains(byModel["seedance-2.6-flash"].Diff, "长片缓坡") {
		t.Fatalf("unexpected flash summary: %s", byModel["seedance-2.6-flash"].Summary)
	}

	// Verify cc-sd2-480 maps to existing seedance-2.0 as per-request (not a bogus per-second seedance-2).
	reg20 := Registry{
		Models: []Spec{{ID: "seedance-2.0", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin, Status: "active", Mode: "base_plus_second", Min: 4, Max: 15, Default: 5, Res: []string{"720p"}, Ratios: []string{"16:9"}}},
		SKUs:   []SKU{{ID: "cc-sd2-720", Model: "seedance-2.0", Res: "720p", Material: "nv", Unit: "request", Cost: "2.80", Min: 4, Max: 15, Granularity: "per_request", Low: "1.40", High: "5.60", Status: "active"}},
	}
	obs20, err := p.Normalize(plugin.UpstreamSnapshot{
		Raw:     []byte(`{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2-480","model_price":1.5,"description":"9 图 / 3 音频 / 4-15s / 480p"},{"enable_groups":["default"],"model_name":"cc-sd2-720","model_price":2.8,"description":"9 图 / 3 音频 / 4-15s / 720p"}]}`),
		Catalog: plugin.MainCatalog{Registry: plugin.JSON(reg20)},
	})
	if err != nil {
		t.Fatalf("normalize sd2: %v", err)
	}
	for _, o := range obs20 {
		if o.SKU == "cc-sd2-480" {
			var d detail
			_ = json.Unmarshal(o.Detail, &d)
			if o.Model != "seedance-2.0" || o.NewModel || d.SKU.Unit != "request" {
				t.Fatalf("cc-sd2-480 misclassified: model=%s new=%v unit=%s", o.Model, o.NewModel, d.SKU.Unit)
			}
		}
	}
}

func TestAnalyzerDeepSeekJSONObjectAndFallback(t *testing.T) {
	var caps mainclient.Capabilities
	caps.Video.Adapters = []string{"cc_seedance_v1"}
	caps.Video.Origins = []string{origin}
	caps.Video.Max = 120
	caps.Video.Ratios = []string{"16:9"}
	caps.Video.Resolutions = []string{"720p"}
	tmpl := Spec{ID: "seedance-2.5", Adapter: "cc_seedance_v1", Min: 5, Max: 30, Default: 5, Res: []string{"720p"}, Ratios: []string{"16:9"}, Images: 30, Audios: 10, Videos: 10, Prompt: 4000}
	validJSON := string(plugin.JSON(map[string]any{
		"protocol_adapter": "cc_seedance_v1", "billing_granularity": "per_second",
		"min_seconds": 4, "max_seconds": 30, "default_seconds": 5,
		"max_reference_images": 30, "max_reference_audios": 10, "max_reference_videos": 0,
		"max_prompt_chars": 4000, "supports_frames": true, "supports_combined_frames_and_references": false,
		"supports_media": true, "frame_ref_exclusive": true, "ratios": []string{"16:9"}, "resolutions": []string{"720p"},
	}))

	// 1. DeepSeek model sends json_object directly and handles markdown fence safely.
	var seenTypes []string
	dsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Format struct{ Type string } `json:"response_format"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenTypes = append(seenTypes, req.Format.Type)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "```json\n" + validJSON + "\n```"}}}})
	}))
	defer dsSrv.Close()
	x, err := (Analyzer{Base: dsSrv.URL + "/v1", Key: "sk-test-1234567890123456", Model: "deepseek-v4.1-flash", HTTP: dsSrv.Client()}).extract(context.Background(), "4-30s 720p", tmpl, caps)
	if err != nil || x.Min != 4 || len(seenTypes) != 1 || seenTypes[0] != "json_object" {
		t.Fatalf("deepseek json_object failed: err=%v min=%d types=%v", err, x.Min, seenTypes)
	}

	// 2. Non-deepseek model falls back from json_schema -> json_object on HTTP 400.
	seenTypes = nil
	fbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Format struct{ Type string } `json:"response_format"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenTypes = append(seenTypes, req.Format.Type)
		if req.Format.Type == "json_schema" {
			http.Error(w, "json_schema unsupported", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": validJSON}}}})
	}))
	defer fbSrv.Close()
	x, err = (Analyzer{Base: fbSrv.URL + "/v1", Key: "sk-test-1234567890123456", Model: "custom-model", HTTP: fbSrv.Client()}).extract(context.Background(), "4-30s 720p", tmpl, caps)
	if err != nil || x.Min != 4 || len(seenTypes) != 2 || seenTypes[0] != "json_schema" || seenTypes[1] != "json_object" {
		t.Fatalf("fallback failed: err=%v types=%v", err, seenTypes)
	}
}

func TestSeedance26FlashHybridPerRequestAIOutputStaysL2(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/admin/dispatch/capabilities":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"video_cc": map[string]any{
						"protocol_adapters": []string{"cc_seedance_v1"},
						"origins":           []string{origin},
						"resolutions":       []string{"480p", "720p", "1080p", "4k"},
						"materials":         []string{"all", "nv"},
						"ratios":            []string{"16:9", "9:16", "1:1"},
						"min_seconds_bound": 1,
						"max_seconds_bound": 60,
					},
				},
			})
		case "/v1/chat/completions":
			// Even if AI labels a hybrid per-second + per-request model as per_request,
			// deterministic per-SKU granularity keeps it at L2 instead of L3 quarantine.
			out := string(plugin.JSON(map[string]any{
				"protocol_adapter": "cc_seedance_v1", "billing_granularity": "per_request",
				"min_seconds": 4, "max_seconds": 30, "default_seconds": 5,
				"max_reference_images": 10, "max_reference_audios": 5, "max_reference_videos": 0,
				"max_prompt_chars": 4000, "supports_frames": false, "supports_combined_frames_and_references": false,
				"supports_media": true, "frame_ref_exclusive": false,
				"ratios": []string{"16:9", "9:16", "1:1"}, "resolutions": []string{"720p"},
			}))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{"content": out}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mc := mainclient.New(srv.URL, "adm_sc_test", "secret", "site-1", 5*time.Second, nil)
	p := &Plugin{
		Main: mc,
		AI:   Analyzer{Base: srv.URL + "/v1", Key: "sk-test-1234567890123456", Model: "deepseek-v4.1-flash", HTTP: srv.Client()},
	}
	reg := Registry{
		Models: []Spec{{
			ID: "seedance-2.5", Family: "seedance", Adapter: "cc_seedance_v1", Origin: origin, Status: "active", Mode: "per_second",
			Min: 5, Max: 30, Default: 5, Res: []string{"480p", "720p", "1080p", "4k"}, Ratios: []string{"16:9", "9:16", "1:1"},
			Frames: true, Media: true, Exclusive: true, Images: 30, Audios: 10, Videos: 10, Prompt: 4000,
		}},
		SKUs: []SKU{{ID: "cc-sd2.5-720", Model: "seedance-2.5", Res: "720p", Material: "all", Unit: "second", Cost: "0.22", Min: 5, Max: 30, Granularity: "per_second", Low: "0.10", High: "0.50", Status: "active"}},
	}
	cat := plugin.MainCatalog{Registry: plugin.JSON(reg), Groups: plugin.JSON([]Group{{ID: 50, Managed: true, Canary: true, Factor: "1", Revision: 2}})}
	raw := []byte(`{"success":true,"data":[
		{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":0.22,"description":"5-30s 720p"},
		{"enable_groups":["default"],"model_name":"cc-sd2.6-flash-720","model_price":0.16,"description":"4-30s 720p"},
		{"enable_groups":["default"],"model_name":"cc-sd2.6-flash-t-720","model_price":2.9,"description":"4-30s 720p"}
	]}`)
	var seeded Registry
	_ = json.Unmarshal(cat.Registry, &seeded)
	flash := seeded.Models[0]
	flash.ID = "seedance-2.5-flash"
	seeded.Models = append(seeded.Models, flash)
	cat.Registry = plugin.JSON(seeded)
	obs, err := p.Normalize(plugin.UpstreamSnapshot{Raw: raw, Catalog: cat})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var newObs []plugin.Observation
	for _, o := range obs {
		if o.NewModel {
			newObs = append(newObs, o)
		}
	}
	proposals, err := p.Propose(context.Background(), newObs, cat)
	if err != nil || len(proposals) != 1 {
		t.Fatalf("propose: err=%v len=%d", err, len(proposals))
	}
	if proposals[0].Risk != plugin.L2 {
		t.Fatalf("hybrid flash should stay L2, got %v (%s)", proposals[0].Risk, proposals[0].Summary)
	}
	var pl Payload
	_ = json.Unmarshal(proposals[0].Video, &pl)
	for _, s := range pl.SKUs {
		want := "per_second"
		if s.Unit == "request" {
			want = "per_request"
		}
		if s.Granularity != want {
			t.Fatalf("sku %s granularity want %s, got %s", s.ID, want, s.Granularity)
		}
	}
}
