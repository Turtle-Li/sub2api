package kernel

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

func TestVideoSpikeDecisionLifecycle(t *testing.T) {
	const id = "cc-sd2.5-1080"
	const key = "seedance-2.5|" + id
	const decisionKey = "spike-decision:video.cc:" + key
	for _, mode := range []string{"hold", "mixed", "allow", "no-ai", "invalid-ai"} {
		t.Run(mode, func(t *testing.T) {
			site := newSite(t, "")
			m := site.reg.Models[0]
			m.ID = "seedance-2.5"
			m.Res = []string{"1080p"}
			m.Min = 5
			primary := videocc.SKU{ID: id, Model: m.ID, Res: "1080p", Status: "active", Unit: "second", Granularity: "per_second", Material: "all", Min: 5, Max: 30, Cost: "0.28", Low: "0.14", High: "0.75"}
			if mode == "hold" {
				m.Min, primary.Min = 4, 4
			}
			site.reg.SKUs = []videocc.SKU{primary}
			prices := map[string]json.Number{"1080p": "0.54"}
			offers := `{"model_name":"cc-sd2.5-1080","model_price":0.56,"enable_groups":["default"],"upstream_unit":"second"}`
			if mode == "mixed" {
				m.Res = []string{"720p", "1080p"}
				sec := primary
				sec.ID, sec.Res, sec.Status, sec.Cost = "cc-sd2.5-720", "720p", "disabled", "0.16"
				req := sec
				req.ID, req.Unit, req.Granularity, req.Status, req.Cost, req.Low, req.High = "cc-sd2.5-t-720", "request", "per_request", "active", "4.2", "2.1", "8.4"
				site.reg.SKUs = append(site.reg.SKUs, sec, req)
				prices["720p:base"], prices["720p:step"] = "7.6", "0.12"
				offers += `,{"model_name":"cc-sd2.5-720","model_price":0.16,"enable_groups":["default"],"upstream_unit":"second"},{"model_name":"cc-sd2.5-t-720","model_price":4.2,"enable_groups":["default"],"upstream_unit":"request"}`
			}
			site.reg.Models = []videocc.Spec{m}
			site.group.Allow = []string{m.ID}
			site.group.Cards = []videocc.Card{{Owner: "dispatch", Model: m.ID, Revision: 1, CardRevision: 1, Mode: m.Mode, Hash: "old", Currency: "CNY", Tiers: prices}}
			k := site.kernel(filepath.Join(t.TempDir(), "spike.db"))
			k.Mode = "l1"
			v := k.Sources["video.cc"].(*videocc.Plugin)
			var calls atomic.Int32
			ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				decision, keep, allow := "remediate_spec", []string{id}, []string{}
				if mode == "hold" {
					decision = "keep_quarantined"
				} else if mode == "invalid-ai" {
					decision = "adopt_manual_card" // illegal with keep populated
				} else if mode == "allow" {
					allow, keep = keep, allow
				}
				result := plugin.JSON(map[string]any{"decision": decision, "allow_spike_skus": allow, "keep_quarantined_skus": keep, "archive_resolutions": []string{}, "drop_incompatible_additions": []string{}, "disable_skus": []string{}, "set_min_seconds": nil, "set_max_seconds": nil, "set_max_reference_videos": nil, "reasoning": "同族主力更便宜"})
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(result)}}}})
			}))
			defer ai.Close()
			if mode != "no-ai" {
				v.AI = videocc.Analyzer{Base: ai.URL + "/v1", HTTP: ai.Client(), Model: "gpt-6.3-astra"}
			}
			src := localSource{v, `{"success":true,"data":[` + offers + `]}`}
			k.Sources["video.cc"] = src
			ctx := t.Context()
			cat, err := k.Main.GetCatalog(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			snap, _ := src.Fetch(ctx, cat)
			obs, err := src.Normalize(snap)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().Add(-2 * time.Hour)
			poll := func(at time.Time) []plugin.Observation {
				t.Helper()
				ready, alerts, err := Observe(k.DB, "video.cc", snap, obs, at)
				if err != nil || len(alerts) > 0 {
					t.Fatalf("poll: %v %v", err, alerts)
				}
				return ready
			}
			assertState := func(blocked, recorded bool) {
				t.Helper()
				var got bool
				var ec string
				if err := k.DB.QueryRow(`SELECT quarantined,economic_fingerprint FROM sku_stability_state WHERE source='video.cc' AND sku=?`, key).Scan(&got, &ec); err != nil || got != blocked {
					t.Fatalf("blocked=%v, %v", got, err)
				}
				raw, e := k.DB.Meta(decisionKey)
				if e != nil || (raw != "") != recorded || recorded && (!strings.Contains(raw, ec) || !strings.Contains(raw, "keep_quarantined") || !strings.Contains(raw, "同族主力更便宜")) {
					t.Fatalf("decision=%s err=%v", raw, e)
				}
			}
			for i := range 5 {
				if ready := poll(now.Add(time.Duration(i) * 15 * time.Minute)); len(ready) > 0 {
					t.Fatal("premature ready", i)
				}
				assertState(true, false)
			}
			ready := poll(now.Add(75 * time.Minute))
			if !slices.ContainsFunc(ready, func(o plugin.Observation) bool { return o.SKU == id && o.PriceSpike && o.Risk == plugin.L2 }) {
				t.Fatal("missing L2 spike")
			}
			if err = k.drain(ctx, src); err != nil {
				t.Fatal(err)
			}
			if mode == "invalid-ai" || mode == "no-ai" {
				for i, hours := range []int64{1, 4, 12, 24, 24} {
					var state, why string
					var due, delay int64
					if err := k.DB.QueryRow(`SELECT state,reason,due,due-unixepoch() FROM change_intents`).Scan(&state, &why, &due, &delay); err != nil || state != "blocked_policy" || delay > hours*3600 || delay < hours*3600-5 {
						t.Fatalf("%v state=%s delay=%d want=%dh reason=%s", err, state, delay, hours, why)
					}
					if mode == "invalid-ai" && (!strings.Contains(why, `decision="adopt_manual_card" keep=1 allow=0`) || calls.Load() != int32(i+1)) {
						t.Fatalf("%d calls: %s", calls.Load(), why)
					}
					assertState(true, false)
					before := calls.Load()
					poll(time.Unix(due-1, 0))
					if e := k.drain(ctx, src); e != nil || calls.Load() != before {
						t.Fatalf("early retry: %d %v", calls.Load(), e)
					}
					if i != 4 {
						poll(time.Unix(due, 0))
						if e := k.drain(ctx, src); e != nil {
							t.Fatal(e)
						}
					}
				}
				if len(site.alerts) != 1 || !strings.Contains(site.alerts[0], "P0 暴涨隔离 "+id) {
					t.Fatal(site.alerts)
				}
				// A real capability change starts a fresh stability window, not a 24h wait.
				snap.Raw = []byte(strings.Replace(src.feed, `"model_price"`, `"description":"6-30s","model_price"`, 1))
				obs, err = src.Normalize(snap)
				if err != nil {
					t.Fatal(err)
				}
				for j := range 6 {
					poll(time.Now().Add(time.Duration(j) * 12 * time.Minute))
				}
				if e := k.drain(ctx, src); e != nil {
					t.Fatal(e)
				}
				var delay int64
				if e := k.DB.QueryRow(`SELECT due-unixepoch() FROM change_intents WHERE state='blocked_policy'`).Scan(&delay); e != nil || delay > 3600 || delay < 3595 {
					t.Fatalf("backoff not reset: %d %v", delay, e)
				}
				assertState(true, false)
				if mode == "invalid-ai" && calls.Load() != 6 || mode == "no-ai" && calls.Load() != 0 {
					t.Fatal(calls.Load())
				}
				return
			}
			if calls.Load() != 1 {
				t.Fatalf("calls=%d alerts=%v", calls.Load(), site.alerts)
			}
			if mode == "hold" {
				assertState(true, true)
				if _, e := k.DB.Exec(`UPDATE meta SET value=json_set(value,'$.cap','legacy-hash') WHERE key=?`, decisionKey); e != nil {
					t.Fatal(e)
				}
				old := obs[0]
				snap.Raw = []byte(strings.Replace(src.feed, `"model_price"`, `"description":"，提示词上限10000字符","model_price"`, 1))
				obs, err = src.Normalize(snap)
				if err != nil || !strings.HasPrefix(old.Capability, "cap2:") || old.Capability != obs[0].Capability || string(old.Detail) == string(obs[0].Detail) {
					t.Fatalf("copy changed capability: %s %s %v", old.Capability, obs[0].Capability, err)
				}
				if len(poll(now.Add(90*time.Minute))) != 0 {
					t.Fatal("legacy hold invalidated")
				}
				if raw, e := k.DB.Meta(decisionKey); e != nil || !strings.Contains(raw, old.Capability) {
					t.Fatalf("legacy hold not upgraded: %v %s", e, raw)
				}
				// A sibling approval narrows the registry, not the upstream offer.
				site.reg.Models[0].Min, site.reg.SKUs[0].Min = 5, 5
				snap.Catalog.Registry = plugin.JSON(site.reg)
				obs, err = src.Normalize(snap)
				if err != nil || len(obs) != 1 || old.Capability != obs[0].Capability || old.Policy == obs[0].Policy || len(poll(now.Add(105*time.Minute))) != 0 {
					t.Fatalf("registry-only change woke held SKU: %v %+v", err, obs)
				}
				assertState(true, true)
				if newly, e := k.DB.RecordSpikeQuarantines("video.cc", m.ID, ready, []string{id}, "不同表述", now); e != nil || len(newly) > 0 {
					t.Fatalf("duplicate: %v %v", newly, e)
				}
				for day := 1; day <= 3; day++ {
					if len(poll(now.Add(time.Duration(day)*24*time.Hour))) != 0 {
						t.Fatal("requeued")
					}
					if err = k.drain(ctx, src); err != nil {
						t.Fatal(err)
					}
				}
				var state string
				var due int64
				if err = k.DB.QueryRow(`SELECT state,due FROM change_intents`).Scan(&state, &due); err != nil || state != "deferred" || due != 0 || calls.Load() != 1 || len(site.alerts) != 1 || !strings.Contains(site.alerts[0], id) || !strings.Contains(site.alerts[0], "同族主力更便宜") || site.cards != 0 {
					t.Fatalf("%v state=%s due=%d calls=%d alerts=%v", err, state, due, calls.Load(), site.alerts)
				}
				snap.Raw = []byte(strings.Replace(src.feed, "0.56", "0.30", 1))
				obs, err = src.Normalize(snap)
				if err != nil {
					t.Fatal(err)
				}
				now = now.Add(4 * 24 * time.Hour)
				poll(now)
				assertState(false, false)
				for i := 1; i <= 5; i++ {
					ready = poll(now.Add(time.Duration(i) * 12 * time.Minute))
				}
				if len(ready) != 1 || ready[0].PriceSpike {
					t.Fatal("not released")
				}
				if _, err = k.DB.Next(ctx, "video.cc"); err != nil {
					t.Fatal(err)
				}
				return
			}
			assertState(true, false)
			pending, _, err := k.DB.Pending("plan1")
			if err != nil || pending.Mode != "l2" || pending.Risk != plugin.L2 || site.cards != 1 || site.applies != 0 {
				t.Fatalf("pending=%v cards=%d alerts=%v", err, site.cards, site.alerts)
			}
			if err = k.Decide(ctx, click(t, k, "plan1"), ref("approve")); err != nil {
				t.Fatal(err)
			}
			attempt, e := k.DB.Lookup(ctx, "plan1")
			if e != nil || attempt.State != "verified" {
				t.Fatalf("verification %s: %v", attempt.State, e)
			}
			assertState(mode == "mixed", mode == "mixed")
			if mode == "mixed" && (!slices.Contains(pending.QuarantinedSKUs, id) || !slices.ContainsFunc(site.reg.SKUs, func(s videocc.SKU) bool { return s.ID == "cc-sd2.5-720" && s.Status == "active" })) {
				t.Fatal("missing partial restoration")
			}
			if mode == "mixed" {
				snap.Catalog, err = k.Main.GetCatalog(ctx, "")
				if err != nil {
					t.Fatal(err)
				}
				obs, err = src.Normalize(snap)
				if err != nil {
					t.Fatal(err)
				}
				for i := range 6 {
					if slices.ContainsFunc(poll(now.Add(time.Duration(90+12*i)*time.Minute)), func(o plugin.Observation) bool { return o.SKU == id }) {
						t.Fatal("healthy sibling approval woke held SKU")
					}
					assertState(true, true)
				}
			}
			if mode == "allow" && (!slices.Contains(pending.ApprovedSpikeSKUs, id) || site.reg.SKUs[0].Cost != "0.56") {
				t.Fatal("approved spike not applied")
			}
		})
	}
}

func TestVideoSpikeDecisionOwnsCapability(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback bool
	}{
		{"null_stability_cap", false},
		{"already_refreshed_stability_cap", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := database(t)
			now := time.Now()
			o := plugin.Observation{Model: "seedance-2.6", SKU: "cc-sd2.6-720", Tier: "seedance-2.6:720p", Previous: []json.Number{"0.16"}, Costs: []json.Number{"0.24"}, Capability: "5-30s"}
			next := o
			next.Capability = "6-30s"
			var stateCap any
			if tc.fallback {
				o.Capability, next.Capability = "", ""
				o.Detail, next.Detail = plugin.JSON("5-30s"), plugin.JSON("6-30s")
				stateCap = plugin.Hash(next.Detail)
			}
			key := o.Model + "|" + o.SKU
			poll := func(obs plugin.Observation, minutes int) []plugin.Observation {
				t.Helper()
				r, a, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{obs}, now.Add(time.Duration(minutes)*time.Minute))
				if err != nil || len(a) > 0 {
					t.Fatalf("poll: %v %v", a, err)
				}
				return r
			}
			hold := func(obs plugin.Observation, want int) {
				t.Helper()
				fresh, err := db.RecordSpikeQuarantines("video.cc", o.Model, []plugin.Observation{obs}, []string{o.SKU}, "hold", now)
				if err != nil || len(fresh) != want {
					t.Fatalf("fresh=%v want=%d: %v", fresh, want, err)
				}
			}
			poll(o, 0)
			hold(o, 1)
			if _, err := db.Exec(`UPDATE sku_stability_state SET capability_fingerprint=? WHERE source='video.cc' AND sku=?`, stateCap, key); err != nil {
				t.Fatal(err)
			}
			var ready []plugin.Observation
			for i := range 6 {
				ready = poll(next, 12+i*12)
			}
			if raw, err := db.Meta("spike-decision:video.cc:" + key); err != nil || raw != "" || len(ready) != 1 || !ready[0].PriceSpike {
				t.Fatalf("spec change did not wake: ready=%d meta=%s err=%v", len(ready), raw, err)
			}
			// A later verification may replace a decision even at identical cost.
			hold(o, 1)
			hold(next, 1)
			hold(next, 0)
			if len(poll(next, 84)) != 0 {
				t.Fatal("replacement decision did not hold")
			}
		})
	}
}

func TestVideoSpikeSpecWakeAndReenableWindow(t *testing.T) {
	db := database(t)
	now := time.Now()
	o := plugin.Observation{Model: "seedance-2.6", SKU: "cc-sd2.6-720", Tier: "seedance-2.6:720p", Previous: []json.Number{"0.16"}, Costs: []json.Number{"0.16"}, Risk: plugin.L2, ReenableSKU: true, Capability: "5-30s"}
	poll := func(min int) []plugin.Observation {
		t.Helper()
		r, a, e := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{o}, now.Add(time.Duration(min)*time.Minute))
		if e != nil || len(a) != 0 {
			t.Fatalf("%v %v", a, e)
		}
		return r
	}
	for i := range 6 {
		if len(poll(i*10)) != 0 {
			t.Fatal("before hour")
		}
	}
	if len(poll(60)) != 1 {
		t.Fatal("reenable missing")
	}
	o.Costs[0] = "0.24"
	for i := range 5 {
		if len(poll(70+i*15)) != 0 {
			t.Fatal("before six samples")
		}
	}
	r := poll(145)
	if len(r) != 1 || !r[0].PriceSpike {
		t.Fatal("50% boundary")
	}
	if _, e := db.RecordSpikeQuarantines("video.cc", o.Model, r, []string{o.SKU}, "hold", now); e != nil {
		t.Fatal(e)
	}
	if len(poll(160)) > 0 {
		t.Fatal("unexpected wake")
	}
	o.Capability = "6-30s"
	for i := range 6 {
		r = poll(180 + i*12)
	}
	if len(r) != 1 || !r[0].PriceSpike {
		t.Fatal("spec did not wake")
	}
	in, err := db.Next(t.Context(), "video.cc")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.HoldDeferred(in.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if len(poll(2000)) != 1 {
		t.Fatal("expected stable input")
	}
	if _, err = db.Next(t.Context(), "video.cc"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("held intent woke: %v", err)
	}
	o.Costs[0] = "0.32"
	for i := range 6 {
		r = poll(2010 + i*12)
	}
	if _, err = db.Next(t.Context(), "video.cc"); err != nil {
		t.Fatal(err)
	}
}
