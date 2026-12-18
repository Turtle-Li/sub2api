package llm

import (
	"strings"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestIndependent(t *testing.T) {
	a := plugin.Evidence{URL: "https://pricing.vendor.co.uk/1", Official: true}
	b := plugin.Evidence{URL: "https://api.vendor.co.uk/2"}
	if Independent([]plugin.Evidence{a, b}) {
		t.Fatal("syndication")
	}
	b.URL = "https://independent.example/path"
	if !Independent([]plugin.Evidence{a, b}) {
		t.Fatal("distinct")
	}
	a.Official = false
	if Independent([]plugin.Evidence{a, b}) {
		t.Fatal("no official")
	}
}

func TestMedian(t *testing.T) {
	for val, want := range map[N]bool{"0.59": true, "0.60": false, "6": false, "6.01": true} {
		if Outlier(val, []N{"1", "3", "2"}) != want {
			t.Fatal(val)
		}
	}
	if mtok("0.0000025") != "2.500000000000" {
		t.Fatal("per token conversion")
	}
}

func TestLLMNeverL1(t *testing.T) {
	l := &Plugin{}
	c := plugin.MainCatalog{Defaults: []byte(`[{"model":"family-1","input_price_per_mtok":1,"output_price_per_mtok":2}]`)}
	r := record{Price: Price{"family-2", "4", "8"}, Evidence: []plugin.Evidence{{URL: "https://official.example/price", Official: true}, {URL: "https://another.example/list"}}}
	o, e := l.Normalize(plugin.UpstreamSnapshot{Raw: plugin.JSON([]record{r}), Catalog: c})
	if e != nil {
		t.Fatal(e)
	}
	p, e := l.Propose(t.Context(), o, c)
	if e != nil || len(p) != 1 || !strings.Contains(p[0].Summary, "高风险") {
		t.Fatal(e, p)
	}
	p[0].Risk = plugin.L1
	p[0].Mode = "l1"
	_, body, e := l.PlanRequest(p[0], "site")
	if e != nil || l.Classify(p[0]) != plugin.L2 || strings.Contains(string(body), "profit_min_margin") || !strings.Contains(string(body), "suggested_markup_rate") || !strings.Contains(string(body), `"requested_mode":"l2"`) {
		t.Fatal(e, string(body))
	}
	p[0].Risk = plugin.L3
	if l.Classify(p[0]) != plugin.L3 {
		t.Fatal("downgraded L3")
	}
}
