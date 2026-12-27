package kernel

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type countedVideo struct {
	*videocc.Plugin
	proposed int
}

func (v *countedVideo) Propose(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	v.proposed++
	return v.Plugin.Propose(ctx, obs, c)
}

func syncVideo(t *testing.T, db *store.Store, obs []plugin.Observation, at time.Time) {
	t.Helper()
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs, at) }); err != nil {
		t.Fatal(err)
	}
}

func TestCooldownPreservesRampThroughRecovery(t *testing.T) {
	site := newSite(t, "preserve-ramp")
	m := site.reg.Models[0]
	m.Label, m.Tags, m.Videos = "Seedance 2.6", []string{"最高720P"}, 10
	at := time.Now().UTC().Add(-2 * time.Hour)
	m.ArchivedResolutions = map[string]time.Time{"1080p": at, "4k": at}
	sec := videocc.SKU{Model: m.ID, ID: "cc-sd2.6-720", Res: "720p", Unit: "second", Granularity: "per_second", Status: "disabled", Material: "nv", Min: 4, Max: 30, Cost: "0.16", Low: "0.08", High: "0.32"}
	req, hd, uhd := sec, sec, sec
	req.ID, req.Unit, req.Granularity, req.Status, req.Material, req.Cost, req.Low, req.High = "cc-sd2.6-t-720", "request", "per_request", "active", "all", "4.5", "2.25", "9"
	hd.ID, hd.Res, hd.Status, hd.ArchivedAt, hd.Cost, hd.Low, hd.High = "cc-sd2.6-1080", "1080p", "archived", &at, "1", "0.5", "2"
	uhd.ID, uhd.Res, uhd.Status, uhd.ArchivedAt, uhd.Cost, uhd.Low, uhd.High = "cc-sd2.6-4k", "4k", "archived", &at, "1.2", "0.6", "2.4"
	site.reg = videocc.Registry{Models: []videocc.Spec{m}, SKUs: []videocc.SKU{sec, req, hd, uhd}}
	site.group.Allow = []string{m.ID}
	site.group.Cards = []videocc.Card{{Model: m.ID, Owner: "dispatch", Mode: m.Mode, Revision: 1, CardRevision: 1, Hash: "old", Currency: "CNY", Tiers: map[string]json.Number{"720p:base": "8.10", "720p:step": "0.13", "1080p": "1.8", "4k": "2.16"}}}
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	v := k.Sources["video.cc"].(*videocc.Plugin)
	v.AI.Model = "test"
	src := localSource{v, `{"success":true,"data":[
		{"model_name":"cc-sd2.6-720","description":"5-30s，10视频，按秒计费","model_price":0.16,"enable_groups":["default"],"upstream_unit":"second"},
		{"model_name":"cc-sd2.6-t-720","model_price":4.5,"enable_groups":["default"],"upstream_unit":"request"},
		{"model_name":"cc-sd2.6-1080","description":"5-30s，10视频，按秒计费","model_price":1,"enable_groups":["default"],"upstream_unit":"second"},
		{"model_name":"cc-sd2.6-4k","description":"5-30s，10视频，按秒计费","model_price":1.2,"enable_groups":["default"],"upstream_unit":"second"}]}`}
	k.Sources[v.Domain()] = src
	cat, err := k.Main.GetCatalog(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := src.Fetch(t.Context(), cat)
	obs, err := v.Normalize(snap)
	obs = slices.DeleteFunc(obs, func(o plugin.Observation) bool { return o.SKU == req.ID })
	if err != nil || len(obs) != 3 {
		t.Fatal(err, obs)
	}
	syncVideo(t, k.DB, obs, time.Now())
	if _, err = k.DB.Exec(`INSERT INTO sku_stability_state(source,sku,tier,last_change,last_drop) VALUES('video.cc',?,?,unixepoch()-172800,unixepoch()-172800)`, m.ID+"|"+sec.ID, m.ID+":720p"); err != nil {
		t.Fatal(err)
	}
	if err = k.drain(t.Context(), src); err != nil {
		t.Fatal(err)
	}
	p, _, err := k.DB.Pending("plan1")
	var z videocc.Payload
	if err != nil || json.Unmarshal(p.Video, &z) != nil || len(z.Updates) != 1 || z.Model.Min != 5 || !slices.Equal(z.Model.Res, []string{"720p", "1080p", "4k"}) || !p.Remediated || !slices.Equal(p.RetailTiers, []string{m.ID + ":720p"}) || slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool { return o.Lower }) || v.CheckPlan(p, "1") != nil {
		t.Fatalf("preserved plan: %v %s alerts=%v", err, p.Video, site.alerts)
	}
	tiers := z.Updates[0].Tiers
	if tiers["720p:base"] != "8.23" || tiers["720p:step"] != "0.13" || tiers["720p"] != "" {
		t.Fatal(tiers)
	}
	prev, next := videocc.Price{Base: "8.10", Step: "0.13", Min: 4}, videocc.Price{Base: tiers["720p:base"], Step: tiers["720p:step"], Min: 5}
	for s := 5; s <= 30; s++ {
		if next.At(s) != prev.At(s) {
			t.Fatalf("changed at %ds", s)
		}
	}
	// A prior AI failure must be forgotten atomically when this plan verifies.
	key := "ai-backoff:video.cc:" + m.ID
	if _, err = k.DB.Exec(`INSERT INTO meta(key,value) SELECT ?,json_object('fp',fingerprint,'failures',4) FROM change_intents`, key); err != nil {
		t.Fatal(err)
	}
	if err = k.Decide(t.Context(), click(t, k, "plan1"), ref("approve")); err != nil {
		t.Fatal(err)
	}
	attempt, err := k.DB.Lookup(t.Context(), "plan1")
	if err != nil || attempt.State != "verified" || site.ai != 1 || len(site.reg.SKUs) != 4 || slices.ContainsFunc(site.reg.SKUs, func(s videocc.SKU) bool { return s.Status != "active" || s.Min != 5 }) {
		t.Fatalf("state=%s ai=%d skus=%v %v", attempt.State, site.ai, site.reg.SKUs, err)
	}
	if raw, e := k.DB.Meta(key); e != nil || raw != "" {
		t.Fatal("backoff survived verification", raw, e)
	}
}

func TestCooldownStructuralRetryAndDeferral(t *testing.T) {
	for _, mode := range []string{"first-price-cooldown", "local", "price_change_cooldown", "price_decrease_cooldown", "implicit"} {
		t.Run(mode, func(t *testing.T) {
			site := newSite(t, mode)
			if mode == "implicit" {
				site.mode = "price_decrease_cooldown"
			}
			m := site.reg.Models[0]
			m.Label, m.Tags = "Seedance 2.6", []string{"最高720P"}
			sec := videocc.SKU{Model: m.ID, ID: "cc-sd2.6-720", Res: "720p", Unit: "second", Granularity: "per_second", Status: "disabled", Material: "all", Min: 4, Max: 30, Cost: "0.16", Low: "0.08", High: "0.32"}
			req := sec
			req.ID, req.Unit, req.Granularity, req.Status, req.Cost, req.Low, req.High = "cc-sd2.6-t-720", "request", "per_request", "active", "4.5", "2.25", "9"
			site.reg = videocc.Registry{Models: []videocc.Spec{m}, SKUs: []videocc.SKU{sec, req}}
			site.group.Allow = []string{m.ID}
			site.group.Cards = []videocc.Card{{Model: m.ID, Owner: "dispatch", Mode: m.Mode, Revision: 1, CardRevision: 1, Currency: "CNY", Tiers: map[string]json.Number{"720p:base": "8.1", "720p:step": "0.13"}}}
			k := site.kernel(filepath.Join(t.TempDir(), "db"))
			v := &countedVideo{Plugin: k.Sources["video.cc"].(*videocc.Plugin)}
			v.AI.Model = "test"
			k.Sources["video.cc"] = v
			c, err := k.Main.GetCatalog(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			obs, err := v.Normalize(plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(`{"success":true,"data":[{"model_name":"cc-sd2.6-720","model_price":0.16,"enable_groups":["default"],"upstream_unit":"second"},{"model_name":"cc-sd2.6-t-720","model_price":4.5,"enable_groups":["default"],"upstream_unit":"request"}]}`)})
			if err != nil {
				t.Fatal(err)
			}
			obs = slices.DeleteFunc(obs, func(o plugin.Observation) bool { return !o.ReenableSKU })
			if len(obs) != 1 {
				t.Fatal(obs)
			}
			syncVideo(t, k.DB, obs, time.Now())
			if mode == "local" {
				if _, e := k.DB.Exec(`INSERT INTO sku_stability_state(source,sku,tier,fingerprint,streak,first_stable,last_seen,last_drop) VALUES('video.cc',?,?,'',0,0,0,unixepoch()-3600)`, m.ID+"|"+sec.ID, obs[0].Tier); e != nil {
					t.Fatal(e)
				}
			}
			drain := func() {
				t.Helper()
				if e := k.drain(t.Context(), v); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "implicit" {
				// Start with the exact recovery proposal and model a prior AI narrowing.
				in, e := k.DB.Next(t.Context(), v.Domain())
				if e != nil {
					t.Fatal(e)
				}
				ps, e := v.Propose(t.Context(), in.Obs, c)
				if e != nil || len(ps) != 1 {
					t.Fatal(e, len(ps))
				}
				p := ps[0]
				var z videocc.Payload
				if e := json.Unmarshal(p.Video, &z); e != nil {
					t.Fatal(e)
				}
				z.Model.Min = 5
				for i := range z.SKUs {
					z.SKUs[i].Min = 5
				}
				p.Video, p.IntentID, p.Remediated = plugin.JSON(z), in.ID, true
				if e := k.Publish(t.Context(), p, c); e == nil {
					t.Fatal("implicit decrease reached approval")
				}
			} else {
				drain()
			}
			if site.ai != 0 || v.proposed != 1 {
				t.Fatalf("AI=%d proposed=%d", site.ai, v.proposed)
			}
			if mode == "local" || mode == "first-price-cooldown" {
				planID := "plan2"
				if mode == "local" {
					planID = "plan1"
				}
				p, _, e := k.DB.Pending(planID)
				var z videocc.Payload
				if e != nil || !p.Remediated || p.Mode != "l2" || len(p.RetailTiers)+len(p.RepriceReasons) != 0 || p.Observations[0].Lower || json.Unmarshal(p.Video, &z) != nil || len(z.Updates[0].Tiers) != 0 || !slices.ContainsFunc(z.SKUs, func(x videocc.SKU) bool { return x.ID == sec.ID && x.Status == "active" }) || !strings.Contains(p.Diff, "恢复启用") || strings.Contains(p.Diff, "0.29") {
					t.Fatalf("missing stripped plan: %v %s %s alerts=%v", e, p.Video, p.Diff, site.alerts)
				}
				return
			}
			// If Core refuses even the stripped payload, only two plans and zero AI.
			var due, delay int64
			want := int64(2 * 3600)
			if site.mode == "price_decrease_cooldown" {
				want = 6 * 3600
			}
			wantPlans := 2 // even a shifted ramp can now be preserved on retry
			if e := k.DB.QueryRow(`SELECT due,due-unixepoch() FROM change_intents WHERE state='deferred'`).Scan(&due, &delay); e != nil || delay > want || delay < want-5 || len(site.plans) != wantPlans {
				t.Fatalf("%v delay=%d plans=%v alerts=%v", e, delay, site.plans, site.alerts)
			}
			syncVideo(t, k.DB, nil, time.Unix(due-2, 0))
			obs[0].Detail = append(obs[0].Detail, ' ')
			syncVideo(t, k.DB, obs, time.Unix(due-1, 0))
			drain()
			if v.proposed != 1 || site.ai != 0 {
				t.Fatal("early retry")
			}
			syncVideo(t, k.DB, obs, time.Unix(due, 0))
			drain()
			if v.proposed != 2 || site.ai != 0 {
				t.Fatal("missed due retry")
			}
		})
	}
}

func TestSemanticIntentWake(t *testing.T) {
	site := newSite(t, "")
	m := site.reg.Models[0]
	m.ID, m.Res, m.Videos = "seedance-2.5", []string{"1080p"}, 10
	x := videocc.SKU{Model: m.ID, ID: "cc-sd2.5-1080", Res: "1080p", Unit: "second", Granularity: "per_second", Status: "active", Material: "all", Min: 4, Max: 30, Cost: "0.28"}
	c := plugin.MainCatalog{Registry: plugin.JSON(videocc.Registry{Models: []videocc.Spec{m}, SKUs: []videocc.SKU{x}}), Groups: plugin.JSON([]videocc.Group{})}
	normalize := func(desc, unit string) []plugin.Observation {
		raw := plugin.JSON(map[string]any{"success": true, "data": []any{map[string]any{"model_name": x.ID, "model_price": 0.56, "enable_groups": []string{"default"}, "upstream_unit": unit, "description": desc}}})
		obs, err := (&videocc.Plugin{}).Normalize(plugin.UpstreamSnapshot{Raw: raw, Catalog: c})
		if err != nil || len(obs) != 1 {
			t.Fatalf("%v %v", err, obs)
		}
		return obs
	}
	base := normalize("5-30s", "second")
	copyEdit := normalize("5-30s，提示词上限10000字符", "second")
	for _, change := range [][]plugin.Observation{normalize("6-30s", "second"), normalize("5-30s，0视频", "second"), normalize("5-30s", "request")} {
		db := database(t)
		at := time.Now()
		syncVideo(t, db, base, at)
		in, err := db.Next(t.Context(), "video.cc")
		if err != nil {
			t.Fatal(err)
		}
		if err = db.HoldDeferred(in.ID, "hold"); err != nil {
			t.Fatal(err)
		}
		syncVideo(t, db, copyEdit, at)
		var raw string
		if err = db.QueryRow(`SELECT observations FROM change_intents WHERE state='deferred'`).Scan(&raw); err != nil || !strings.Contains(raw, "10000字符") || base[0].Capability != copyEdit[0].Capability {
			t.Fatalf("noise woke intent or lost detail: %v %s", err, raw)
		}
		syncVideo(t, db, change, at)
		if _, err = db.Next(t.Context(), "video.cc"); err != nil || change[0].Capability == base[0].Capability {
			t.Fatalf("real change missed %v %+v", err, change[0])
		}
	}
}

func TestCooldownClocksAndAtomicStop(t *testing.T) {
	site := newSite(t, "")
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	now := time.Now().Truncate(time.Second)
	obs := []plugin.Observation{{Model: "m", SKU: "s", Tier: "m:720p", Previous: []json.Number{"1"}, Costs: []json.Number{"0.8"}, Lower: true}}
	syncVideo(t, k.DB, obs, now)
	in, err := k.DB.Next(t.Context(), "video.cc")
	if err != nil {
		t.Fatal(err)
	}
	p := plugin.Proposal{ID: "p", Domain: "video.cc", IntentID: in.ID, Observations: obs, RetailTiers: []string{"m:720p"}, LadderTiers: []string{"m:480p"}}
	if _, err = k.DB.Exec(`INSERT INTO sku_stability_state(source,sku,tier,last_drop,last_change) VALUES
	('video.cc','s','m:720p',?1-86400,?1-12345),('video.cc','other','m:720p',?1-7200,?1-7200),
	('video.cc','ladder','m:480p',?1-1234,?1-4321),('video.cc','unrelated','m:4k',?1,?1),('llm','s','m:720p',?1,?1)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code string
		want int64
	}{
		{"price_decrease_cooldown", 7*86400 - 1234},
		{"price_change_cooldown", 86400 - 4321},
	} {
		if tc.code == "price_change_cooldown" {
			if _, err = k.DB.Exec(`UPDATE sku_stability_state SET last_drop=? WHERE source='video.cc' AND tier IN ('m:720p','m:480p')`, now.Unix()-7*86400); err != nil {
				t.Fatal(err)
			}
		}
		code, delay, e := k.DB.DraftWithCooldown(p, now)
		if e != store.Conflict || code != tc.code || delay != time.Duration(tc.want)*time.Second {
			t.Fatalf("%s %s %v", code, delay, e)
		}
		if remaining, e := k.DB.RemainingCooldown(p, now, tc.code == "price_decrease_cooldown"); e != nil || remaining != delay {
			t.Fatalf("remaining %v %v", remaining, e)
		}
	}
	if err = k.DB.Draft(p, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Force the post-trigger update to fail: neither the proposal nor its intent may move.
	if e := k.DB.StopWithPolicy(p.ID, "draft", "blocked_policy", "bad override", p.IntentID, time.Hour, false); e != store.Conflict {
		t.Fatal(e)
	}
	var status, state string
	if e := k.DB.QueryRow(`SELECT p.status,i.state FROM proposals p JOIN change_intents i ON i.id=p.intent_id WHERE p.id=?`, p.ID).Scan(&status, &state); e != nil || status != "draft" || state != "draft" {
		t.Fatalf("partial stop: %s %s %v", status, state, e)
	}
	if e := k.stopForCoreCooldown(t.Context(), p, "draft", "cooldown", "price_change_cooldown"); e == nil {
		t.Fatal("not stopped")
	}
	var due int64
	if e := k.DB.QueryRow(`SELECT due FROM change_intents WHERE state='deferred'`).Scan(&due); e != nil || due < now.Unix()+86400-4321 || due > now.Unix()+86400-4321+1 {
		t.Fatal("Core lost local clock", due, e)
	}
}

func TestFinancialBlockerWinsAndNonAIFailuresDoNotBackOff(t *testing.T) {
	t.Run("mixed-blockers", func(t *testing.T) {
		site := newSite(t, "floor-and-cooldown")
		k := site.kernel(filepath.Join(t.TempDir(), "db"))
		queueOne(t, k)
		if err := k.drain(t.Context(), k.Sources["video.cc"]); err != nil {
			t.Fatal(err)
		}
		var why string
		if err := k.DB.QueryRow(`SELECT reason FROM change_intents WHERE state='quarantined_financial'`).Scan(&why); err != nil || !strings.Contains(why, "地板") || strings.Contains(why, "冷却") {
			t.Fatal(why, err)
		}
	})
	t.Run("caps-unavailable", func(t *testing.T) {
		site := newSite(t, "caps-unavailable")
		k := site.kernel(filepath.Join(t.TempDir(), "db"))
		v := k.Sources["video.cc"].(*videocc.Plugin)
		v.AI.Model = "test"
		c, e := k.Main.GetCatalog(t.Context(), "")
		if e != nil {
			t.Fatal(e)
		}
		obs := []plugin.Observation{{Model: site.reg.Models[0].ID, SKU: "spike", PriceSpike: true, Restore: true, Risk: plugin.L2}}
		ps, e := v.Propose(t.Context(), obs, c)
		if e != nil || len(ps) != 1 || ps[0].Risk != plugin.L3 || ps[0].AIBlocked || site.ai != 0 {
			t.Fatalf("capability outage counted as AI: %v %+v", e, ps)
		}
		alt, ok, e := v.Remediate(t.Context(), obs, c, plugin.Proposal{}, "test")
		if e == nil || ok || alt.AIBlocked || site.ai != 0 {
			t.Fatal("unexpected remediation", e, ok, alt.AIBlocked)
		}
		syncVideo(t, k.DB, obs, time.Now())
		in, e := k.DB.Next(t.Context(), v.Domain())
		if e != nil {
			t.Fatal(e)
		}
		p := ps[0]
		p.IntentID, p.Remediated = in.ID, true
		if e = k.Publish(t.Context(), p, c); e == nil {
			t.Fatal("expected policy block")
		}
		var state string
		if e = k.DB.QueryRow(`SELECT state FROM change_intents`).Scan(&state); e != nil || state != "blocked_policy" {
			t.Fatal(state, e)
		}
		if raw, e := k.DB.Meta("ai-backoff:video.cc:" + in.Model); e != nil || raw != "" {
			t.Fatal("spurious backoff", raw, e)
		}
	})
	t.Run("ai-origin-core-reject-backs-off", func(t *testing.T) {
		site := newSite(t, "account_route_unavailable")
		k := site.kernel(filepath.Join(t.TempDir(), "db"))
		c, e := k.Main.GetCatalog(t.Context(), "")
		if e != nil {
			t.Fatal(e)
		}
		obs := []plugin.Observation{{Model: site.reg.Models[0].ID, SKU: "s1", Tier: site.reg.Models[0].ID + ":720p", Previous: []json.Number{"0.16"}, Costs: []json.Number{"0.18"}}}
		syncVideo(t, k.DB, obs, time.Now())
		in, e := k.DB.Next(t.Context(), "video.cc")
		if e != nil {
			t.Fatal(e)
		}
		p := plugin.Proposal{
			Domain:       "video.cc",
			Action:       "upsert_model",
			IntentID:     in.ID,
			Observations: obs,
			Risk:         plugin.L2,
			Mode:         "l2",
			Remediated:   true,
			AIBlocked:    true,
			Video: plugin.JSON(videocc.Payload{
				Model: site.reg.Models[0],
				SKUs:  site.reg.SKUs,
				Updates: []videocc.Update{{
					ID:       50,
					Allow:    "keep",
					Revision: site.pointer,
					Tiers:    map[string]videocc.N{},
				}},
				Dry: true,
			}),
		}
		for round, wantMin := range []int64{3590, 4*3600 - 10} {
			if round > 0 {
				if _, e = k.DB.Exec(`UPDATE change_intents SET due=unixepoch()-1 WHERE id=?`, in.ID); e != nil {
					t.Fatal(e)
				}
				syncVideo(t, k.DB, obs, time.Now())
				if _, e = k.DB.Next(t.Context(), "video.cc"); e != nil {
					t.Fatalf("round %d: wake failed: %v", round, e)
				}
			}
			if e = k.Publish(t.Context(), p, c); e == nil {
				t.Fatalf("round %d: expected policy block", round)
			}
			var state string
			var delay int64
			if e = k.DB.QueryRow(`SELECT state,due-unixepoch() FROM change_intents WHERE id=?`, in.ID).Scan(&state, &delay); e != nil || state != "blocked_policy" || delay < wantMin {
				t.Fatalf("round %d: state=%s delay=%d want>=%d err=%v", round, state, delay, wantMin, e)
			}
		}
		if raw, e := k.DB.Meta("ai-backoff:video.cc:" + in.Model); e != nil || !strings.Contains(raw, `"failures":2`) {
			t.Fatalf("missing ai backoff: %q %v", raw, e)
		}
	})
}
