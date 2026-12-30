package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestRetailRecoveryCooldownIsScopedToTierAndGroup(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	const tier = "model:720p"
	if _, err = s.Exec(`INSERT INTO sku_stability_state(source,sku,tier,last_change,last_drop) VALUES('video.cc','sku',?,?,?)`, tier, now.Unix()-3600, now.Unix()-3600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, reason, other string
		cut, required     bool
		want              string
	}{
		{"floor", "floor_guard", "", false, false, ""},
		{"expensive", "severe_overprice", "", true, false, ""},
		{"inversion", "ladder_inversion", "", true, false, ""},
		{"imbalance", "ramp_imbalance", "", true, false, "price_decrease_cooldown"},
		{"mixed_audit", "ladder_inversion", "ramp_imbalance", true, false, "price_decrease_cooldown"},
		{"degraded", "degraded_to_request", "floor_guard", true, false, ""},
		{"restored", "per_sec_recovered", "", true, true, ""},
		{"ladder", "ladder", "", true, true, ""},
		{"optional", "per_sec_recovered", "", true, false, "price_decrease_cooldown"},
		{"ordinary", "cost_rise", "", false, false, "price_change_cooldown"},
		{"optional_ladder", "ladder", "", true, false, "price_decrease_cooldown"},
		{"mixed", "degraded_to_request", "overprice_or_drop", true, false, "price_decrease_cooldown"},
		{"one_proof", "per_sec_recovered", "per_sec_recovered", true, true, "price_decrease_cooldown"},
		{"unknown", "", "", false, false, "price_change_cooldown"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			p := plugin.Proposal{ID: tc.id, Domain: "video.cc", Mode: "l2", Risk: plugin.L2, Action: "upsert_model", RetailTiers: []string{tier}, Observations: []plugin.Observation{{Model: "model", Tier: tier, Previous: []json.Number{"0.22"}, Lower: tc.cut}}, RepriceReasons: map[string]string{tier + "#50": tc.reason}}
			if tc.other != "" {
				p.RepriceReasons[tier+"#51"] = tc.other
			}
			if tc.required {
				p.RequiredLadderCuts = []string{tier + "#50"}
			}
			code, delay, e := s.DraftWithCooldown(p, now)
			if code != tc.want || code != "" && (e != Conflict || delay <= 0) || code == "" && (e != nil || delay != 0) {
				t.Fatalf("want %q, got %q %v %v", tc.want, code, delay, e)
			}
			if code == "" {
				if e := s.Transition(p.ID, "draft", "stale", "next test case"); e != nil {
					t.Fatal(e)
				}
			}
			p.Mode = "l1"
			if exemptRetailTier(p, tier) {
				t.Fatal("L1 bypassed cooldown")
			}
		})
	}
	p := plugin.Proposal{ID: "linked", Domain: "video.cc", Observations: []plugin.Observation{{Model: "model", Tier: tier}}, RetailTiers: []string{"model:4k"}, RepriceReasons: map[string]string{"model:4k#50": "ladder_lift"}}
	if err = s.Draft(p, now); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec("UPDATE proposals SET status='applied' WHERE id='linked'"); err != nil {
		t.Fatal(err)
	}
	if err = s.Verified(p, "revision", now); err != nil {
		t.Fatal(err)
	}
	var change, cut int64
	if err = s.QueryRow("SELECT last_change,last_drop FROM sku_stability_state WHERE tier='model:4k'").Scan(&change, &cut); err != nil || change != now.Unix() || cut != 0 {
		t.Fatal(err, change, cut)
	}
}
