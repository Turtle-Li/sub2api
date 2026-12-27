package pricewatch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type memStore struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *memStore) Meta(key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[key], nil
}

func (m *memStore) Set(k, v string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string]string{}
	}
	m.data[k] = v
	return nil
}

type memNotifier struct {
	mu   sync.Mutex
	msgs []string
}

func (n *memNotifier) Alert(_ context.Context, text string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.msgs = append(n.msgs, text)
	return nil
}

func (n *memNotifier) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.msgs...)
}

func TestGoodPutPriceWatchBaselineDiffAndDelist(t *testing.T) {
	var mu sync.Mutex
	payload := `{"models":[
		{"public_model":"minimax/h3","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"video_seconds","unit":"second","pricing_mode":"meter_discount","price_per_unit":"0.090000000000000","list_price_per_unit":"0.500000000000000","discount_ratio":"0.1800"}]}},
		{"public_model":"wan/wan2.7-image","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"images","unit":"image","pricing_mode":"meter_discount","price_per_unit":"0.100000000000000","list_price_per_unit":"0.200000000000000","discount_ratio":"0.5000"}]}}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body := payload
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	st := &memStore{}
	nt := &memNotifier{}
	w := New(srv.Client(), st, nt, Config{
		Enabled:           true,
		GoodPutCatalogURL: srv.URL,
		GoodPutModels:     []string{"minimax/h3", "wan/wan2.7-image"},
	})
	w.Now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }

	// 1) Initial run persists baseline silently.
	if err := w.CheckGoodPutOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(nt.all()) != 0 {
		t.Fatalf("expected silent baseline, got %v", nt.all())
	}

	// 2) Same prices with different trailing zeroes -> no alert.
	mu.Lock()
	payload = `{"models":[
		{"public_model":"minimax/h3","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"video_seconds","unit":"second","pricing_mode":"meter_discount","price_per_unit":"0.09","list_price_per_unit":"0.5","discount_ratio":"0.18"}]}},
		{"public_model":"wan/wan2.7-image","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"images","unit":"image","pricing_mode":"meter_discount","price_per_unit":"0.1","list_price_per_unit":"0.2","discount_ratio":"0.5"}]}}
	]}`
	mu.Unlock()
	if err := w.CheckGoodPutOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(nt.all()) != 0 {
		t.Fatalf("expected no alert for equivalent decimal formatting, got %v", nt.all())
	}

	// 3) H3 discount ends (0.09 -> 0.50, discount removed) -> high-risk alert!
	mu.Lock()
	payload = `{"models":[
		{"public_model":"minimax/h3","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"video_seconds","unit":"second","pricing_mode":"meter","price_per_unit":"0.50","list_price_per_unit":"0.50","discount_ratio":""}]}},
		{"public_model":"wan/wan2.7-image","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"images","unit":"image","pricing_mode":"meter_discount","price_per_unit":"0.10","list_price_per_unit":"0.20","discount_ratio":"0.50"}]}}
	]}`
	mu.Unlock()
	if err := w.CheckGoodPutOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs := nt.all()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 alert, got %d", len(msgs))
	}
	for _, want := range []string{"高危", "minimax/h3", "0.09", "0.5", "无折扣"} {
		if !contains(msgs[0], want) {
			t.Fatalf("alert missing %q: %s", want, msgs[0])
		}
	}

	// 4) wan/wan2.7-image removed from catalog -> high-risk delist alert.
	mu.Lock()
	payload = `{"models":[
		{"public_model":"minimax/h3","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"video_seconds","unit":"second","pricing_mode":"meter","price_per_unit":"0.50","list_price_per_unit":"0.50","discount_ratio":""}]}}
	]}`
	mu.Unlock()
	if err := w.CheckGoodPutOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs = nt.all()
	if len(msgs) != 2 || !contains(msgs[1], "wan/wan2.7-image") || !contains(msgs[1], "下架") {
		t.Fatalf("expected delist alert, got %v", msgs)
	}
}

func TestKiePriceWatchSunoSeedreamWanAndFetchFailureAlert(t *testing.T) {
	var mu sync.Mutex
	sunoPrice := "Generate Music costs 12 credits per request (≈ $0.06)."
	seedreamT2I := "1K and 1.5K images: 3.6 credits per image ($0.018); 2K images: 6.3 credits per image ($0.0315)."
	wanProFrom := "12"
	variants, from := "29", "0.4"
	failMode := false

	wrapNext := func(inner string) string {
		return `<html><head></head><body><script id="__NEXT_DATA__" type="application/json">` + inner + `</script></body></html>`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		isFail := failMode
		suno := sunoPrice
		sd := seedreamT2I
		wp := wanProFrom
		v, f := variants, from
		mu.Unlock()
		if isFail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/pricing":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pricingIndex":{"rows":[
				{"name":"seedream 5.5","href":"/seedream-5-5","fromUsd":"0.0072","fromCredits":"1.44","unit":"per image","variants":12},
				{"name":"wan 2.7 image","href":"/wan-2-7-image","fromUsd":"0.024","fromCredits":"4.8","unit":"per image","variants":1},
				{"name":"wan 2.7 image pro","href":"/wan-2-7-image","fromUsd":"0.06","fromCredits":"` + wp + `","unit":"per image","variants":1},
				{"name":"Suno","href":"/music-api","fromUsd":"0.002","fromCredits":"` + f + `","unit":"per request","variants":` + v + `}
			]}}}}`)))
		case "/seedream-5-5":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pageData":{"groupData":[
				{"userPath":"seedream","path":"5-5-text-to-image","pricingDesc":"` + sd + `"},
				{"userPath":"seedream","path":"5-5-image-to-image","pricingDesc":"2K output images: 6.3 credits ($0.0315). Each input image: 1.44 credits ($0.0072)."}
			]}}}}`)))
		case "/wan-2-7-image":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pageData":{"groupData":[
				{"userPath":"wan","path":"2-7-image","pricingDesc":"WAN-2.7 Image costs 4.8 credits per image (≈ $0.024)."},
				{"userPath":"wan","path":"2-7-image-pro","pricingDesc":"WAN-2.7 Image Pro costs ` + wp + ` credits per image (≈ $0.06)."}
			]}}}}`)))
		case "/music-api":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pageData":{"groupData":[
				{"userPath":"ai-music-api","path":"generate","pricingDesc":"` + suno + `"}
			]}}}}`)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := &memStore{}
	nt := &memNotifier{}
	w := New(srv.Client(), st, nt, Config{
		Enabled:          true,
		KiePricingURL:    srv.URL + "/pricing",
		KieDetailBaseURL: srv.URL,
	})

	// 1) Initial baseline silent.
	if err := w.CheckKieOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(nt.all()) != 0 {
		t.Fatalf("expected silent baseline, got %v", nt.all())
	}

	// 2) Pure cosmetic wording edit with same numbers -> no false alert.
	for _, change := range []func(){func() { variants = "30" }, func() { from = "0.8" }} {
		mu.Lock()
		change()
		mu.Unlock()
		if err := w.CheckKieOnce(context.Background()); err != nil || len(nt.all()) != 0 {
			t.Fatalf("index noise: %v %v", err, nt.all())
		}
		var snap KieSnapshot
		raw, _ := st.Meta(kieMetaKey)
		if json.Unmarshal([]byte(raw), &snap) != nil || snap.Items["index:suno"].Variants != 30 || snap.Items["index:suno"].FromCredits != from {
			t.Fatal("silent baseline not refreshed")
		}
	}
	mu.Lock()
	sunoPrice = "Generate Music is priced at 12 credits ($0.06) right now."
	mu.Unlock()
	if err := w.CheckKieOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(nt.all()) != 0 {
		t.Fatalf("expected no alert on wording-only edit, got %v", nt.all())
	}

	// 3) Seedream 5.5 2K rises 6.3 -> 8.5 credits AND Suno rises 12 -> 16 credits AND Wan Pro rises 12 -> 15 -> single consolidated high-risk alert.
	mu.Lock()
	seedreamT2I = "1K and 1.5K images: 3.6 credits per image ($0.018); 2K images: 8.5 credits per image ($0.0425)."
	sunoPrice = "Generate Music costs 16 credits per request (≈ $0.08)."
	wanProFrom = "15"
	mu.Unlock()
	if err := w.CheckKieOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs := nt.all()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 Kie price alert, got %d", len(msgs))
	}
	for _, want := range []string{"高危", "Seedream 5.5 文生图", "8.5cr", "Suno Generate Music", "16cr", "Wan 2.7 Image Pro", "15"} {
		if !contains(msgs[0], want) {
			t.Fatalf("Kie alert missing %q: %s", want, msgs[0])
		}
	}

	// 4) Three consecutive fetch failures trigger failure notice, then recovery triggers recovery notice.
	w.Config.SuppressCoveredPriceAlerts = true
	mu.Lock()
	sunoPrice = "20 credits ($0.10)"
	mu.Unlock()
	if err := w.CheckKieOnce(context.Background()); err != nil || len(nt.all()) != 1 {
		t.Fatal(err, nt.all())
	}
	mu.Lock()
	failMode = true
	mu.Unlock()
	for range 3 {
		if err := w.CheckKieOnce(context.Background()); err == nil {
			t.Fatal("expected error on 502")
		}
	}
	msgs = nt.all()
	if len(msgs) != 2 || !contains(msgs[1], "连续 3 次") {
		t.Fatalf("expected 3-streak failure alert, got %v", msgs)
	}
	mu.Lock()
	failMode = false
	mu.Unlock()
	if err := w.CheckKieOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs = nt.all()
	if len(msgs) != 3 || !contains(msgs[2], "恢复") {
		t.Fatalf("expected recovery alert, got %v", msgs)
	}
	mu.Lock()
	sunoPrice = "20 credits ($1.00)"
	mu.Unlock()
	if err := w.CheckKieOnce(context.Background()); err != nil || len(nt.all()) != 4 || !contains(nt.all()[3], "解析异常") {
		t.Fatal(err, nt.all())
	}
}

func TestQuoteDetailsAndCoverage(t *testing.T) {
	mixed := "WAN-2.7 Image Pro costs 12 credits (≈ $0.06), while WAN-2.7 Image costs 4.8 credits (≈ $0.024)"
	items := map[string]KieItemSnapshot{}
	for k, desc := range map[string]string{wan: mixed, wanPro: mixed, suno: "12 credits ($0.06)", seedream: "1K and 1.5K images: 3.6 credits per image ($0.018); 3K images: 9 credits ($0.045); 2K images: 6.3 credits per image ($0.0315)"} {
		items[k] = KieItemSnapshot{Present: true, PricingText: desc, Label: k, Numbers: extractKiePricingNumbers(desc)}
	}
	want := map[string]string{"suno-v6": "0.06", "doubao-seedream-5-5": "0.0315", "wan2.7-image": "0.024", "wan2.7-image-pro": "0.06"}
	for _, q := range ExtractKieQuotes(KieSnapshot{Items: items}) {
		if q.UnparsedReason != "" || q.Costs["default"] != want[q.ModelID] || q.UpstreamCurrency != "USD" || q.ModelID == "doubao-seedream-5-5" && (q.Costs["1K"] != "0.018" || q.Costs["2K"] != "0.0315") {
			t.Fatal(q)
		}
		delete(want, q.ModelID)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
	for key, desc := range map[string]string{wan: "WAN-2.7 Image Pro costs 12 credits ($0.06)", seedream: "1K images: 3.6 credits ($0.018); 3K images: 6 credits ($0.03)", suno: "12 credits ($0.0631)"} {
		if q := kieQuote(key, KieItemSnapshot{Present: true, PricingText: desc}); q.UnparsedReason == "" || q.Costs != nil {
			t.Fatal(q)
		}
	}
	if pairedUSD("12 credits ($0.063)") != "0.063" {
		t.Fatal("5% boundary")
	}
	prev := KieSnapshot{Items: map[string]KieItemSnapshot{suno: items[suno], "index:suno": {Present: true, Unit: "request"}}}
	for _, curr := range []KieSnapshot{{Items: map[string]KieItemSnapshot{"index:suno": prev.Items["index:suno"]}}, {Items: map[string]KieItemSnapshot{suno: items[suno], "index:suno": {Present: true, Unit: "minute"}}}} {
		if changes, high := diffKieSnapshots(prev, curr, true); !high || len(changes) == 0 {
			t.Fatal(changes)
		}
	}
}

func TestSeedreamOnlyDispatchedDimensionsAreSuppressed(t *testing.T) {
	snap := func(t2i, edit string) KieSnapshot {
		s := KieSnapshot{Items: map[string]KieItemSnapshot{}}
		for key, txt := range map[string]string{seedream: t2i, seedreamEdit: edit} {
			s.Items[key] = KieItemSnapshot{Present: true, Label: key, PricingText: txt, Numbers: extractKiePricingNumbers(txt)}
		}
		return s
	}
	const t2i = "1K images: 4 credits ($0.02); 2K images: 6 credits ($0.03); 3K images: 9 credits ($0.045)"
	const edit = "2K output images: 6 credits ($0.03). Each input image: 2 credits ($0.01)"
	prev := snap(t2i, edit)
	indexOld, indexNew := snap(t2i, edit), snap(t2i, edit)
	indexOld.Items["index:seedream-5-5"] = KieItemSnapshot{Present: true, FromCredits: "1"}
	indexNew.Items["index:seedream-5-5"] = KieItemSnapshot{Present: true, FromCredits: "2"}
	if changes, high := diffKieSnapshots(indexOld, indexNew, true); !high || len(changes) != 1 {
		t.Fatal(changes)
	}
	for _, next := range []KieSnapshot{
		snap(t2i, strings.Replace(edit, "6 credits ($0.03)", "8 credits ($0.04)", 1)),
		snap(t2i, strings.Replace(edit, "2 credits ($0.01)", "4 credits ($0.02)", 1)),
		snap(strings.Replace(t2i, "9 credits ($0.045)", "10 credits ($0.05)", 1), edit),
	} {
		if changes, high := diffKieSnapshots(prev, next, true); !high || len(changes) != 1 {
			t.Fatal(changes)
		}
	}
	if changes, _ := diffKieSnapshots(prev, snap(strings.Replace(t2i, "6 credits ($0.03)", "8 credits ($0.04)", 1), edit), true); len(changes) != 0 {
		t.Fatal(changes)
	}
}

func TestGoodPutCoveredAlerts(t *testing.T) {
	ids := []string{"minimax/h3"}
	snap := func(price, unit, mode string) GoodPutSnapshot {
		return GoodPutSnapshot{Models: map[string]GoodPutModelSnapshot{ids[0]: {Present: true, Currency: "CNY", Mode: "meter", Meters: []GoodPutMeterSnapshot{{Meter: "video_seconds", Unit: unit, PricingMode: mode, PricePerUnit: price}}}}}
	}
	prev := snap("0.1", "second", "meter_discount")
	if changes, _ := diffGoodPutSnapshots(prev, snap("0.5", "second", "meter"), ids, true); len(changes) != 0 {
		t.Fatal(changes)
	}
	for _, curr := range []GoodPutSnapshot{{}, snap("0.5", "minute", "meter"), snap("0.5", "second", "flat"), snap("invalid", "second", "meter")} {
		if changes, high := diffGoodPutSnapshots(prev, curr, ids, true); !high || len(changes) == 0 {
			t.Fatal(changes)
		}
	}
}

func TestGoodPutResolutionQuotes(t *testing.T) {
	for _, id := range DefaultGoodPutModels {
		m := GoodPutModelSnapshot{Present: true, Currency: "CNY", Meters: []GoodPutMeterSnapshot{
			{Meter: "images", PricePerUnit: "0.09"}, {Meter: "video_seconds", PricePerUnit: "0.12345678"},
			{Meter: "video_seconds_1080p", PricePerUnit: "0.5"}, {Meter: "video_seconds_720p", PricePerUnit: "0.3"}, {Meter: "video_seconds_480p", PricePerUnit: "0.1"},
		}}
		q := ExtractGoodPutQuotes(GoodPutSnapshot{Models: map[string]GoodPutModelSnapshot{id: m}})[0]
		if q.Kind() == "" || q.UpstreamCurrency != "CNY" {
			t.Fatal(q)
		}
		switch id {
		case "wan/wan2.7-image":
			if q.ModelID != "wan2.7-image" || q.Costs["default"] != "0.09" {
				t.Fatal(q)
			}
		case "minimax/h3", "minimax/h3-fast":
			if q.Costs["default"] != "0.12345678" {
				t.Fatal(q)
			}
		default:
			if q.Costs["720p"] != "0.3" || q.Costs["1080p"] != "0.5" || contains(id, "3.0") != (q.Costs["480p"] == "0.1") {
				t.Fatal(q)
			}
			m.Meters = m.Meters[:3]
			if bad := goodPutQuote(id, m); bad.Costs != nil || bad.UnparsedReason == "" {
				t.Fatal(bad)
			}
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestKieUsesDedicatedHTTPClientAndCanBeDisabled(t *testing.T) {
	var mu sync.Mutex
	var defaultHits, kieHits int

	wrapNext := func(inner string) string {
		return `<html><body><script id="__NEXT_DATA__" type="application/json">` + inner + `</script></body></html>`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/goodput":
			_, _ = w.Write([]byte(`{"models":[{"public_model":"minimax/h3","price":{"mode":"meter","currency":"CNY","meter_prices":[{"meter":"video_seconds","unit":"second","pricing_mode":"meter_discount","price_per_unit":"0.09","list_price_per_unit":"0.5","discount_ratio":"0.18"}]}}]}`))
		case "/pricing":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pricingIndex":{"rows":[
				{"name":"seedream 5.5","href":"/seedream-5-5","fromUsd":"0.0072","fromCredits":"1.44","unit":"per image","variants":12},
				{"name":"wan 2.7 image","href":"/wan-2-7-image","fromUsd":"0.024","fromCredits":"4.8","unit":"per image","variants":1},
				{"name":"wan 2.7 image pro","href":"/wan-2-7-image","fromUsd":"0.06","fromCredits":"12","unit":"per image","variants":1},
				{"name":"Suno","href":"/music-api","fromUsd":"0.002","fromCredits":"0.4","unit":"per request","variants":29}
			]}}}}`)))
		case "/seedream-5-5":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pageData":{"groupData":[
				{"userPath":"seedream","path":"5-5-text-to-image","pricingDesc":"3.6 credits ($0.018)"},
				{"userPath":"seedream","path":"5-5-image-to-image","pricingDesc":"6.3 credits ($0.0315)"}
			]}}}}`)))
		case "/wan-2-7-image":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pageData":{"groupData":[
				{"userPath":"wan","path":"2-7-image","pricingDesc":"4.8 credits ($0.024)"},
				{"userPath":"wan","path":"2-7-image-pro","pricingDesc":"12 credits ($0.06)"}
			]}}}}`)))
		case "/music-api":
			_, _ = w.Write([]byte(wrapNext(`{"props":{"pageProps":{"pageData":{"groupData":[
				{"userPath":"ai-music-api","path":"generate","pricingDesc":"12 credits ($0.06)"}
			]}}}}`)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	baseRT := srv.Client().Transport
	defaultClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defaultHits++
		mu.Unlock()
		return baseRT.RoundTrip(r)
	})}
	kieClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		kieHits++
		mu.Unlock()
		return baseRT.RoundTrip(r)
	})}

	st := &memStore{}
	nt := &memNotifier{}
	w := New(defaultClient, st, nt, Config{
		Enabled:           true,
		GoodPutCatalogURL: srv.URL + "/goodput",
		GoodPutModels:     []string{"minimax/h3"},
		KiePricingURL:     srv.URL + "/pricing",
		KieDetailBaseURL:  srv.URL,
	})
	w.KieHTTP = kieClient

	if err := w.CheckGoodPutOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := w.CheckKieOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotDefault, gotKie := defaultHits, kieHits
	mu.Unlock()
	if gotDefault != 1 || gotKie != 4 {
		t.Fatalf("expected GoodPut on default client (1) and Kie on dedicated client (4), got default=%d kie=%d", gotDefault, gotKie)
	}

	// Verify KieDisabled skips the Kie loop in Run().
	mu.Lock()
	defaultHits, kieHits = 0, 0
	mu.Unlock()
	w2 := New(defaultClient, &memStore{}, nt, Config{
		Enabled:           true,
		GoodPutCatalogURL: srv.URL + "/goodput",
		GoodPutInterval:   time.Hour,
		GoodPutModels:     []string{"minimax/h3"},
		KieDisabled:       true,
		KiePricingURL:     srv.URL + "/pricing",
		KieDetailBaseURL:  srv.URL,
		KieInterval:       time.Hour,
	})
	w2.KieHTTP = kieClient
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	w2.Run(ctx)
	mu.Lock()
	gotDefault, gotKie = defaultHits, kieHits
	mu.Unlock()
	if gotDefault != 1 || gotKie != 0 {
		t.Fatalf("expected KieDisabled Run to poll GoodPut once and skip Kie, got default=%d kie=%d", gotDefault, gotKie)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
