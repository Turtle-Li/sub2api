package videocc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestBandsAndFallback(t *testing.T) {
	r := Rules{Bands: []Rule{{From: "0.2", To: "0.3", Resolution: "720p", Min: 10, Markup: "1.10"}}}
	p, e := r.Price("0.20", "per_second", "720p", 5, 15)
	if e != nil || p.Base != "0.42" {
		t.Fatal(p, e)
	}
	p, e = r.Price("0.20", "per_second", "480p", 5, 15)
	if e != nil || p.Base != "0.36" {
		t.Fatal(p, e)
	}
	p = Price{Base: "0.40", Min: 5}
	if w := window(SKU{Unit: "request", Min: 5, Max: 30, Cost: "4.20"}, p, "0.85"); w != "15–30s" {
		t.Fatal(w)
	}
	if (Rules{Lambda: "1.01"}).Validate() == nil || (Rules{Lambda: "0.49"}).Validate() == nil {
		t.Fatal("lambda")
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
