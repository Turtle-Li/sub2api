package videocc

import (
	"encoding/json"
	"testing"
)

func TestPriceTierDurationGrid(t *testing.T) {
	if validateRetailCurve(Price{Base: "3.60", Step: "0.91", Min: 4}, 4, 4) {
		t.Fatal("single duration accepted a rising average")
	}
	check := func(lo, hi int, sec, req, factor N) {
		p, err := (Rules{}).PriceTier(sec, req, req, factor, "720p", lo, hi)
		if err != nil || !validateRetailCurve(p, lo, hi) {
			t.Fatalf("%d-%ds sec=%s req=%s factor=%s: %+v %v", lo, hi, sec, req, factor, p, err)
		}
	}
	for lo := 1; lo <= 120; lo++ {
		for hi := lo; hi <= 120; hi++ {
			factor := [...]N{"0.3", "1", "2"}[(lo+hi)%3]
			check(lo, hi, "", "2.00", factor)
			check(lo, hi, "0.16", "2.00", factor)
			if hi-lo <= 2 {
				check(lo, hi, "", "2.00", "1")
				check(lo, hi, "2", "2.00", "1") // mixed fallback to request
				check(lo, hi, "", "0.001", "2") // even one cent needs a higher base
			}
		}
	}
}

func TestRequestRampDefaults(t *testing.T) {
	var previous Price
	for _, tc := range []struct {
		model, res string
		cost       N
		min, max   int
		base, step N
	}{
		{"seedance-2.6", "720p", "4.50", 5, 30, "6.80", "0.24"},
		{"kling-4.5", "480p", "2.90", 10, 45, "4.40", "0.11"},
		{"kling-4.5", "1080p", "4.60", 10, 45, "6.90", "0.18"},
		{"seedance-2.0", "480p", "1.50", 4, 15, "2.30", "0.18"},
		{"seedance-2.0", "720p", "2.80", 4, 15, "4.20", "0.34"},
	} {
		p, err := (Rules{}).PriceTier("", tc.cost, tc.cost, "1", tc.res, tc.min, tc.max)
		if err != nil || p != (Price{Base: tc.base, Step: tc.step, Min: tc.min}) || !validateRetailCurve(p, tc.min, tc.max) {
			t.Fatalf("%s %s: %+v %v", tc.model, tc.res, p, err)
		}
		if tc.res != "480p" && previous.Valid() {
			for s := tc.min; s <= tc.max; s++ {
				if previous.atRat(s).Cmp(p.atRat(s)) >= 0 {
					t.Fatalf("%s inverted at %ds", tc.model, s)
				}
			}
		}
		previous = p
	}
}

func TestRequestBaseRules(t *testing.T) {
	for _, r := range []Rules{
		{RequestBaseMarkup: "0.29"}, {RequestBaseMarkup: "1.81"}, {RequestBaseMarkup: "bad"},
		{RequestBaseMarkup: "3.01", MaxDurationMarkup: "4", OverpriceRequestMarkup: "5"},
		{MaxDurationMarkup: "0.79"}, {OverpriceRequestMarkup: "1.79"},
	} {
		if r.Validate() == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	r := Rules{RequestBaseMarkup: "0.60", Bands: []Rule{{Resolution: "720p", Markup: "0.70"}}}
	for _, tc := range []struct {
		res         string
		worst, want N
	}{
		{"480p", "2", "3.20"}, {"720p", "2", "3.40"}, {"720p", "3", "3.90"},
	} {
		p, err := r.PriceTier("", "2", tc.worst, "1", tc.res, 5, 30)
		if err != nil || p.Base != tc.want {
			t.Fatalf("%+v: %+v %v", tc, p, err)
		}
	}
}

func TestPrice(t *testing.T) {
	for in, want := range map[json.Number]json.Number{"0.20": "0.36", "0.22": "0.40", "0.16": "0.29", "0.28": "0.51", "0.20000001": "0.37"} {
		p, e := (Rules{}).Price(in, "per_second", "720p", 5, 15)
		if e != nil || p.PerSec != want || p.Shape() != "per_second" {
			t.Fatal(in, p, e)
		}
	}
	// Per-request 50% base with the remaining 130% spread across ten seconds.
	p, e := (Rules{}).Price("4.21", "base_plus_second", "720p", 5, 15)
	if e != nil || p.Base != "6.40" || p.Step != "0.55" || p.Shape() != "base_plus_second" {
		t.Fatal(p, e)
	}
	// 30% hard markup floor: 0.36 vs 0.30 is +20% (rejected), 0.39 vs 0.30 is +30% (accepted).
	if Floor("0.40", "0.22", "0.65") || Floor("0.36", "0.30", "1") || !Floor("0.39", "0.30", "1") {
		t.Fatal("floor")
	}
}
