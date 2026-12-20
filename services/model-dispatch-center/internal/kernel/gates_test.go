package kernel

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func database(t *testing.T) *store.Store {
	t.Helper()
	s, e := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func obs(id string, cost json.Number) plugin.Observation {
	return plugin.Observation{Model: id, SKU: id, Tier: id, NewModel: true, Costs: []json.Number{cost}}
}

func TestStableAndBatch(t *testing.T) {
	s := database(t)
	now := time.Now()
	p := obs("m", "1")
	for i := range 7 {
		ready, _, e := Observe(s, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{p}, now.Add(time.Duration(i)*10*time.Minute))
		if e != nil || (len(ready) == 1) != (i == 6) {
			t.Fatal(i, e, ready)
		}
	}
	for i, list := range [][]plugin.Observation{{obs("a", "1"), obs("b", "1")}, {obs("a", "1"), obs("b", "1"), obs("c", "1"), obs("d", "1")}} {
		if i == 1 {
			for j := range list {
				list[j].Model = "a"
			}
		}
		_, alerts, e := Observe(s, fmt.Sprint(i), plugin.UpstreamSnapshot{}, list, now)
		if e != nil || len(alerts) != 1 {
			t.Fatal(alerts, e)
		}
	}
	for i := range 6 {
		p.Costs[0] = "2"
		ready, _, e := Observe(s, "new", plugin.UpstreamSnapshot{}, []plugin.Observation{p}, now.Add(time.Duration(i)*time.Hour))
		if e != nil || (len(ready) == 1) != (i == 5) {
			t.Fatal(i, e)
		}
	}
	for i := range 3 {
		p.Model = fmt.Sprint(i)
		e := s.Draft(plugin.Proposal{ID: p.Model, Domain: "video.cc", Observations: []plugin.Observation{p}}, now)
		if (e == nil) != (i < 2) {
			t.Fatal(i, e)
		}
	}
}

func TestHysteresis(t *testing.T) {
	for _, tc := range []struct {
		cost                string
		ready, lower, spike bool
	}{{"1.0499", false, false, false}, {"1.05", true, false, false}, {"0.95", true, true, false}, {"0.96", false, false, false}, {"1.4999", true, false, false}, {"1.50", false, false, true}} {
		t.Run(tc.cost, func(t *testing.T) {
			db := database(t)
			now := time.Now()
			o := obs("a", json.Number(tc.cost))
			o.NewModel = false
			o.Previous = []json.Number{"1"}
			step := func(elapsed time.Duration) ([]plugin.Observation, []string) {
				r, a, e := Observe(db, "s", plugin.UpstreamSnapshot{}, []plugin.Observation{o}, now.Add(elapsed))
				if e != nil {
					t.Fatal(e)
				}
				return r, a
			}
			r, a := step(0)
			if len(r) != 0 || (len(a) > 0) != tc.spike {
				t.Fatal(r, a)
			}
			r, _ = step(time.Hour)
			if (len(r) > 0) != tc.ready {
				t.Fatal(r)
			}
			if tc.lower {
				if !r[0].Lower || r[0].Risk != plugin.L2 {
					t.Fatal(r)
				}
				if _, e := db.Exec("UPDATE sku_stability_state SET last_drop=?,last_change=?", now.Unix(), now.Unix()); e != nil {
					t.Fatal(e)
				}
				if r, _ = step(6 * 24 * time.Hour); len(r) > 0 {
					t.Fatal("drop before 7d")
				}
				if r, _ = step(7 * 24 * time.Hour); len(r) != 1 {
					t.Fatal("7d not released")
				}
			}
		})
	}
}

func TestShadow(t *testing.T) {
	db := database(t)
	now := time.Now()
	if e := db.ObserveL2(now); e != nil {
		t.Fatal(e)
	}
	if _, e := Reconcile(db, Sample{"ok", "llm", "m", "10", "10"}); e != nil {
		t.Fatal(e)
	}
	if db.Automatic("llm", now) || !db.Automatic("llm", now.Add(14*24*time.Hour)) {
		t.Fatal("soak gate")
	}
	for i, cost := range []json.Number{"11", "9", "11.01", "8.99"} {
		alert, e := Reconcile(db, Sample{fmt.Sprint(i), "llm", "m", "10", cost})
		if e != nil || alert != (i >= 2) {
			t.Fatal(i, e)
		}
	}
	if db.Automatic("llm", now.Add(15*24*time.Hour)) {
		t.Fatal("not frozen")
	}
}

func TestUnitOnlyConflictReachesPolicyDiagnosis(t *testing.T) {
	db := database(t)
	o := plugin.Observation{Model: "legacy", SKU: "stable-cost", Tier: "legacy:720p", Costs: []json.Number{"0.2"}, Previous: []json.Number{"0.20"}, Risk: plugin.L3, Issue: "计费单位冲突"}
	now := time.Now()
	for i := range 7 {
		ready, _, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{o}, now.Add(time.Duration(i)*10*time.Minute))
		if err != nil || i == 6 && (len(ready) != 1 || ready[0].Issue != o.Issue || ready[0].Risk != plugin.L3) {
			t.Fatal(err, ready)
		}
	}
}
