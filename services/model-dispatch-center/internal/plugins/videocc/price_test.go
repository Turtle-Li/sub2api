package videocc

import (
	"encoding/json"
	"testing"
)

func TestPrice(t *testing.T) {
	for in, want := range map[json.Number]json.Number{"0.20": "0.36", "0.22": "0.40", "0.16": "0.29", "0.28": "0.51", "0.20000001": "0.37"} {
		p, e := (Rules{}).Price(in, "per_second", "720p", 5, 15)
		if e != nil || p.Base != want {
			t.Fatal(in, p, e)
		}
	}
	p, e := (Rules{}).Price("4.21", "base_plus_second", "720p", 5, 15)
	if e != nil || p.Base != "6.40" || p.Step != "0.84" {
		t.Fatal(p, e)
	}
	if Floor("0.40", "0.22", "0.65") || !Floor("0.36", "0.30", "1") {
		t.Fatal("floor")
	}
}
