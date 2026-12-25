package mediaprice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
)

func proposals(t *testing.T, s *Plugin, c plugin.MainCatalog, q pricewatch.MediaQuote) []plugin.Proposal {
	t.Helper()
	obs, e := s.Normalize(plugin.UpstreamSnapshot{Raw: plugin.JSON([]pricewatch.MediaQuote{q}), Catalog: c})
	if e != nil {
		t.Fatal(e)
	}
	for _, o := range obs {
		if o.SKU != "media:"+q.Provider+":"+q.ModelID || o.Model != q.ModelID || o.Tier != q.ModelID || o.Risk != plugin.L2 || o.SnapshotHash == "" || len(o.Costs) != len(q.Costs) {
			t.Fatal(o)
		}
	}
	ps, e := s.Propose(t.Context(), obs, c)
	if e != nil {
		t.Fatal(e)
	}
	return ps
}

func TestFloorAndRounding(t *testing.T) {
	s := &Plugin{}
	for _, tc := range []struct{ id, provider, currency, mode, upstream, factor, safe, low, want string }{
		{"suno-v6", "kie", "CNY", "per_request", "0.06", "0.5", "1.053", "1.052999999", "1.46"},
		{"suno-v6", "kie", "USD", "per_request", "0.06", "1", "0.078", "0.077", "0.108"},
		{"wan2.7-image", "kie", "CNY", "image", "0.024", "0.5", "0.4212", "0.42", "0.59"},
		{"wan2.7-image-pro", "kie", "CNY", "image", "0.06", "1", "0.5265", "0.5", "0.73"},
		{"wan2.7-image", "goodput", "CNY", "per_request", "0.1", "1", "0.13", "0.1", "0.18"},
		{"minimax/h3", "goodput", "USD", "video", "0.5", "1", "0.097", "0.096", "0.134"},
		{"minimax/h3-fast", "goodput", "CNY", "video", "0.5", "0.5", "1.3", "1.29", "1.80"},
	} {
		t.Run(tc.id+tc.currency+tc.provider, func(t *testing.T) {
			q := pricewatch.MediaQuote{Provider: tc.provider, ModelID: tc.id, Costs: map[string]string{"default": tc.upstream}, UpstreamCurrency: map[string]string{"kie": "USD", "goodput": "CNY"}[tc.provider], SourceURL: "https://source.example"}
			g := group{ID: 50, Revision: 12, Name: "创意生图", Cards: []card{{Model: tc.id, Hash: "a", tariff: tariff{Price: N(tc.safe), Mode: tc.mode, Currency: tc.currency}}}}
			switch q.Kind() {
			case "image":
				g.MinImage = N(tc.factor)
			case "bgm":
				g.MinRate = N(tc.factor)
			case "video":
				g.MinVideo = N(tc.factor)
			}
			cur := func() plugin.MainCatalog {
				return plugin.MainCatalog{USDToCNYRate: "6.75", MediaGroups: plugin.JSON([]group{g})}
			}
			if ps := proposals(t, s, cur(), q); len(ps) != 0 {
				t.Fatal("safe", ps)
			}
			g.Cards[0].Price = N(tc.low)
			ps := proposals(t, s, cur(), q)
			if len(ps) != 1 {
				t.Fatal(ps)
			}
			p := ps[0]
			m, e := decode(p)
			if e != nil || m.Updates[0].Price != N(tc.want) || len(p.View.Rows) != 1 || !strings.Contains(p.View.GroupNote, "创意生图(#50)") || !strings.Contains(strings.Join(p.View.Notes, ""), "6.75") {
				t.Fatal(e, string(p.MediaPrice), p.View)
			}
			if s.Classify(plugin.Proposal{Risk: plugin.L1}) != plugin.L2 || s.Classify(plugin.Proposal{Risk: plugin.L3}) != plugin.L3 {
				t.Fatal("risk")
			}
			bad := p
			bad.Mode = "l1"
			if _, _, e := s.PlanRequest(bad, "site"); e == nil {
				t.Fatal("L1")
			}
			bad = p
			bad.MediaPrice = []byte(`{}`)
			if s.CheckPlan(bad, "1") == nil {
				t.Fatal("empty payload")
			}
			g.Revision++
			g.Cards[0].Hash = "b"
			rebased, e := s.Rebase(p, cur())
			if e != nil {
				t.Fatal(e)
			}
			m, e = decode(rebased)
			if e != nil || m.Updates[0].Expected != 13 || m.Updates[0].Hash != "b" || s.TariffHash(rebased) != s.TariffHash(p) {
				t.Fatal(e, m)
			}
			revs := map[string]int64{revisionKey(50, tc.id): 13}
			if s.Verify(p, cur(), revs) {
				t.Fatal("old price")
			}
			g.Cards[0].Price = N(tc.want)
			if !s.Verify(p, cur(), revs) || s.Verify(p, cur(), nil) {
				t.Fatal("verification")
			}
			if _, e = s.Rebase(p, cur()); e == nil {
				t.Fatal("safe")
			}
			g.Cards[0].Price = N(tc.low)
			locked := time.Now().Add(time.Hour)
			g.Cards[0].Locked = &locked
			if _, e = s.Rebase(p, cur()); e == nil || len(proposals(t, s, cur(), q)) != 0 {
				t.Fatal("locked")
			}
			g.Cards = nil
			if _, e = s.Rebase(p, cur()); e == nil {
				t.Fatal("deleted")
			}
		})
	}
}

func TestSeedreamAndVideoTiers(t *testing.T) {
	const seed = "doubao-seedream-5-5"
	const video = "wan/wan3.0-video"
	g := group{ID: 1, MinImage: "1", MinVideo: "1", Revision: 1, Cards: []card{{Model: seed, Hash: "h", tariff: tariff{Mode: "image", Currency: "CNY", Price: "0.2", Tiers: map[string]N{"1K": "0.20", "2K": "0.24", "4K": "0.32"}}}}, Prices: map[string]map[string]N{video: {"480P": "0.1", "720p": "0.01", "1080p": "0.5"}}, Hashes: map[string]string{video: "v"}}
	c := func() plugin.MainCatalog {
		return plugin.MainCatalog{USDToCNYRate: "6.75", MediaGroups: plugin.JSON([]group{g})}
	}
	s := &Plugin{}
	q := pricewatch.MediaQuote{Provider: "kie", ModelID: seed, UpstreamCurrency: "USD", Costs: map[string]string{"1K": "0.018", "2K": "0.0315", "default": "0.0315"}}
	p := proposals(t, s, c(), q)[0]
	m, e := decode(p)
	u := m.Updates[0]
	if e != nil || u.Tiers["1K"] != "0.20" || u.Tiers["2K"] != "0.39" || u.Tiers["4K"] != "0.39" || u.Price != "0.39" || len(p.View.Rows) != 3 {
		t.Fatal(e, u)
	}
	g.Cards[0].tariff = u.tariff
	if len(proposals(t, s, c(), q)) != 0 {
		t.Fatal("safe seedream")
	}
	q = pricewatch.MediaQuote{Provider: "goodput", ModelID: video, UpstreamCurrency: "CNY", Costs: map[string]string{"480p": "0.1", "720p": "0.45", "1080p": "0.8"}}
	p = proposals(t, s, c(), q)[0]
	m, e = decode(p)
	u = m.Updates[0]
	if e != nil || u.Storage != videoStorage || u.Tiers["480p"] != "0.1" || u.Tiers["720p"] != "0.120" || u.Tiers["1080p"] != "0.5" || len(p.View.Rows) != 1 {
		t.Fatal(e, u)
	}
	g.Prices[video] = u.Tiers
	g.Revision++
	if !s.Verify(p, c(), map[string]int64{"1:" + video: 2}) || len(proposals(t, s, c(), q)) != 0 {
		t.Fatal("safe wan")
	}
	delete(g.Prices[video], "720p")
	if s.Verify(p, c(), map[string]int64{"1:" + video: 2}) {
		t.Fatal("missing tier")
	}
}

func TestFetchRoutePriorityAndOutage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/down":
			w.WriteHeader(502)
			return
		case "/goodput":
			fmt.Fprint(w, `{"models":[{"public_model":"wan/wan2.7-image","price":{"currency":"CNY","meter_prices":[{"meter":"images","price_per_unit":"0.1"}]}},{"public_model":"minimax/h3","price":{"currency":"CNY","meter_prices":[{"meter":"video_seconds","price_per_unit":"0.5"}]}}]}`)
			return
		}
		fmt.Fprint(w, `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"pricingIndex":{"rows":[{"name":"wan 2.7 image","href":"/wan-2-7-image"}]},"pageData":{"groupData":[{"userPath":"wan","path":"2-7-image","pricingDesc":"WAN-2.7 Image costs 4.8 credits ($0.024)"}]}}}}</script>`)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		gp, kie, wan string
		h3, disabled bool
	}{{"/goodput", "/pricing", "kie", true, false}, {"/goodput", "/down", "", true, false}, {"/down", "/pricing", "kie", false, false}, {"/goodput", "/down", "goodput", true, true}, {"/down", "/down", "", false, false}} {
		s := Plugin{Watcher: pricewatch.New(srv.Client(), nil, nil, pricewatch.Config{GoodPutCatalogURL: srv.URL + tc.gp, KiePricingURL: srv.URL + tc.kie, KieDetailBaseURL: srv.URL, KieDisabled: tc.disabled})}
		v, e := s.Fetch(t.Context(), plugin.MainCatalog{})
		if tc.gp == "/down" && tc.kie == "/down" {
			if e == nil {
				t.Fatal("both down")
			}
			continue
		}
		var qs []pricewatch.MediaQuote
		if e != nil || json.Unmarshal(v.Raw, &qs) != nil {
			t.Fatal(e)
		}
		var wan string
		var h3 bool
		for _, q := range qs {
			if q.Kind() == "" {
				continue
			}
			if q.ModelID == "wan2.7-image" {
				wan += q.Provider
			}
			if q.ModelID == "minimax/h3" {
				h3 = true
			}
		}
		if wan != tc.wan || h3 != tc.h3 {
			t.Fatal(tc, qs)
		}
	}
}

func TestVideoFallbackAndCustomMarkup(t *testing.T) {
	const model = "wan/wan2.7-i2v"
	q := pricewatch.MediaQuote{Provider: "goodput", ModelID: model, UpstreamCurrency: "CNY", Costs: map[string]string{"720p": "0.3", "1080p": "0.5"}}
	g := group{ID: 8, Name: "Video", Revision: 9, MinVideo: "0.5", Cards: []card{{Model: model, Hash: "v", tariff: tariff{Currency: "CNY", Mode: "video", Tiers: map[string]N{"720p": "0.9", "1080p": "1.4"}, Price: "0.99"}}}}
	c := plugin.MainCatalog{USDToCNYRate: "6.75", MediaGroups: plugin.JSON([]group{g})}
	s := &Plugin{DefaultMarkup: "0.30"}
	p := proposals(t, s, c, q)[0]
	m, e := decode(p)
	if e != nil || m.Updates[0].Price != "1.30" || m.Costs["default"] != "0.5" || len(p.View.Rows) != 1 {
		t.Fatal(e, m)
	}
	s.DefaultMarkup = "0.29"
	if _, e = s.Normalize(plugin.UpstreamSnapshot{Catalog: c, Raw: plugin.JSON([]pricewatch.MediaQuote{q})}); e == nil {
		t.Fatal("unsafe markup accepted")
	}
}
