package videocc

import (
	"encoding/json"
	"testing"
)

func TestPrice(t *testing.T) {
	for in, want := range map[json.Number]json.Number{"0.20": "0.36", "0.22": "0.40", "0.16": "0.29", "0.28": "0.51", "0.20000001": "0.37"} {
		p, e := (Rules{}).Price(in, "per_second", "720p", 5, 15)
		if e != nil || p.PerSec != want || p.Shape() != "per_second" {
			t.Fatal(in, p, e)
		}
	}
	// Per-request 80% base + span-normalized ramp step (5-15s span=10 -> ceil(0.70*4.21/10)=0.30).
	p, e := (Rules{}).Price("4.21", "base_plus_second", "720p", 5, 15)
	if e != nil || p.Base != "7.60" || p.Step != "0.30" || p.Shape() != "base_plus_second" {
		t.Fatal(p, e)
	}
	// 30% hard markup floor: 0.36 vs 0.30 is +20% (rejected), 0.39 vs 0.30 is +30% (accepted).
	if Floor("0.40", "0.22", "0.65") || Floor("0.36", "0.30", "1") || !Floor("0.39", "0.30", "1") {
		t.Fatal("floor")
	}
}
