package kernel

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func TestGapContinuityAndTierCooldown(t *testing.T) {
	db := database(t)
	now := time.Now()
	if e := db.ObserveL2(now.Add(-15 * 24 * time.Hour)); e != nil {
		t.Fatal(e)
	}
	if e := db.Set("last_video_poll", strconv.FormatInt(now.Add(-2*time.Hour).Unix(), 10)); e != nil {
		t.Fatal(e)
	}
	if e := db.CheckContinuity(now, time.Minute); e != nil {
		t.Fatal(e)
	}
	if s, e := db.Meta("l2_since"); e != nil || s != "" {
		t.Fatal(s, e)
	}
	x := obs("s", "0.90")
	x.NewModel = false
	x.Previous = []json.Number{"1"}
	step := func(i time.Duration, items ...plugin.Observation) int {
		r, alerts, e := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, items, now.Add(i))
		if len(alerts) != 0 || len(r) > 0 && r[0].Lower {
			t.Fatal("采购降价错误触发零售冷却", alerts, r)
		}
		if e != nil {
			t.Fatal(e)
		}
		return len(r)
	}
	step(0, x)
	step(30 * time.Minute)
	if step(time.Hour, x) != 0 {
		t.Fatal("missing poll counted")
	}
	if _, e := db.Exec("UPDATE sku_stability_state SET last_change=?,last_drop=?", now.Unix(), now.Unix()); e != nil {
		t.Fatal(e)
	}
	if step(2*time.Hour, x) != 1 || step(24*time.Hour, x) != 1 {
		t.Fatal("成本更新不应被零售冷却期阻断")
	}
	x.Lower = true
	p := plugin.Proposal{ID: "retail-cut", Domain: "video.cc", Action: "update_price", RetailTiers: []string{x.Tier}, Observations: []plugin.Observation{x}}
	if db.Draft(p, now.Add(7*24*time.Hour-time.Second)) != store.Conflict || db.Draft(p, now.Add(7*24*time.Hour)) != nil {
		t.Fatal("实际零售降价未遵守七天冷却")
	}
}

func TestT19SecondIncreaseWaitsForRetailCooldown(t *testing.T) {
	db := database(t)
	now := time.Now().UTC().Truncate(time.Second)
	o := plugin.Observation{Model: "m", SKU: "sku", Tier: "m:720p", Costs: []json.Number{"1.1"}, Previous: []json.Number{"1"}}
	step := func(at time.Time) int {
		r, _, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{o}, at)
		if err != nil {
			t.Fatal(err)
		}
		return len(r)
	}
	if step(now.Add(-time.Hour)) != 0 || step(now) != 1 {
		t.Fatal("first increase")
	}
	p := plugin.Proposal{ID: "increase", Domain: "video.cc", Kind: "调价", Action: "update_price", RetailTiers: []string{o.Tier}, Observations: []plugin.Observation{o}}
	if err := db.Draft(p, now); err != nil {
		t.Fatal(err)
	}
	if err := db.Planned(p.ID, plugin.Plan{ID: "plan", Expires: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := db.BeginApply(p, "planned"); err != nil {
		t.Fatal(err)
	}
	if err := db.Move(p.ID, "applying", "applied"); err != nil {
		t.Fatal(err)
	}
	if err := db.Verified(p, "r2", now); err != nil {
		t.Fatal(err)
	}
	o.Previous, o.Costs = o.Costs, []json.Number{"1.21"}
	p.ID = "second-increase"
	p.Observations = []plugin.Observation{o}
	if step(now.Add(time.Hour)) != 0 || step(now.Add(24*time.Hour-time.Second)) != 1 || db.Draft(p, now.Add(24*time.Hour-time.Second)) != store.Conflict || db.Draft(p, now.Add(24*time.Hour)) != nil {
		t.Fatal("second increase crossed 24h boundary incorrectly")
	}
}

func TestTierShrinkStabilityAndRecovery(t *testing.T) {
	db := database(t)
	now := time.Now().Truncate(time.Second)
	missing := plugin.Observation{Model: "kling-4.5-ref", SKU: "missing_tier:kling-4.5-ref:1080p", Tier: "kling-4.5-ref:1080p", ShrinkRes: "1080p", Risk: plugin.L2}
	present := plugin.Observation{Model: missing.Model, SKU: "cc-kling-4.5-t-1080", Tier: missing.Tier, Costs: []json.Number{"4.6"}, Previous: []json.Number{"4.6"}, Risk: plugin.L1}
	step := func(minute int, o plugin.Observation, want int) {
		t.Helper()
		got, alerts, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{o}, now.Add(time.Duration(minute)*time.Minute))
		if err != nil || len(alerts) > 0 || len(got) != want || want > 0 && (got[0].Risk != plugin.L2 || got[0].Missing || got[0].ShrinkRes != "1080p") {
			t.Fatal(minute, got, alerts, err)
		}
	}
	for _, m := range []int{0, 15, 30, 45, 60} {
		step(m, missing, 0)
	}
	step(61, missing, 1)
	step(62, present, 0)
	for _, m := range []int{63, 65, 67, 69, 71, 73, 122} {
		step(m, missing, 0)
	}
	step(123, missing, 1)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 3 {
		t.Fatal(version, err)
	}
}

func TestApprovalNonceCAS(t *testing.T) {
	db := database(t)
	now := time.Now()
	for _, id := range []string{"a", "b"} {
		p := plugin.Proposal{ID: id, Domain: "llm", Observations: []plugin.Observation{obs(id, "1")}}
		if db.Draft(p, now) != nil || db.Planned(id, plugin.Plan{ID: id, Expires: now.Add(time.Minute)}) != nil || db.Move(id, "planned", "pending_approval") != nil {
			t.Fatal(id)
		}
		e := db.Decide(id, plugin.Approval{ID: "one-nonce", At: now}, false)
		if (e == nil) != (id == "a") {
			t.Fatal(e)
		}
	}
	if _, _, e := db.Pending("b"); e != nil {
		t.Fatal("failed nonce must roll back", e)
	}
	if db.Move("b", "approved", "applied") != store.Conflict {
		t.Fatal("state changed")
	}
}
