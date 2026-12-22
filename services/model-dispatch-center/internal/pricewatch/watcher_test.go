package pricewatch

import (
	"context"
	"net/http"
	"net/http/httptest"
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
				{"name":"Suno","href":"/music-api","fromUsd":"0.002","fromCredits":"0.4","unit":"per request","variants":29}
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
