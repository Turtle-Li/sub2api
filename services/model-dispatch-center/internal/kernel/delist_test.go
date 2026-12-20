package kernel

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

func TestVideoDelistContinuityAndBatchFuse(t *testing.T) {
	db := database(t)
	src := &videocc.Plugin{}
	const id = "seedance-2.5"
	const next = "seedance-2.6"
	reg := videocc.Registry{Models: []videocc.Spec{{ID: id, Family: "seedance", Status: "active"}, {ID: next, Family: "seedance", Status: "active"}}, SKUs: []videocc.SKU{
		{ID: "cc-sd2.5-720", Model: id, Res: "720p", Cost: "1", Status: "active"}, {ID: "cc-sd2.6-720", Model: next, Res: "720p", Cost: "1", Status: "active"},
	}}
	c := plugin.MainCatalog{Registry: plugin.JSON(reg), Groups: plugin.JSON([]videocc.Group{{ID: 50, Managed: true, Revision: 3, Allow: []string{id}}, {ID: 51, Allow: []string{id}}, {ID: 52, Managed: true, Allow: []string{next}}})}
	const partial = `{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.6-720","model_price":1}]}`
	const recovered = `{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":1},{"enable_groups":["default"],"model_name":"cc-sd2.6-720","model_price":1}]}`
	start := time.Now().UTC().Truncate(time.Second)
	poll := func(hour int, raw string, wantReady bool) []plugin.Observation {
		t.Helper()
		snap := plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(raw)}
		obs, err := src.Normalize(snap)
		if err != nil && raw != "" {
			t.Fatal(err)
		}
		ready, alerts, err := Observe(db, src.Domain(), snap, obs, start.Add(time.Duration(hour)*time.Hour))
		if err != nil || len(alerts) != 0 || (len(ready) > 0) != wantReady {
			t.Fatal(hour, ready, alerts, err)
		}
		return ready
	}
	for i := range 5 {
		poll(i, partial, false)
	}
	poll(5, recovered, false)
	for i := range 5 {
		poll(6+i, partial, false)
	}
	poll(11, "", false) // Fetch failure
	for i := range 6 {
		poll(12+i, partial, false)
	} // Six polls but only five elapsed hours
	ready := poll(18, partial, true)
	ps, err := src.Propose(t.Context(), ready, c)
	if err != nil || len(ps) != 1 || ps[0].Action != "delist_model" || ps[0].Risk != plugin.L2 || ps[0].Mode != "l2" {
		t.Fatal(ps, err)
	}
	p := ps[0]
	var v videocc.Payload
	if json.Unmarshal(p.Video, &v) != nil || v.ReplacementModel != next || v.PlazaNoticeDays == nil || *v.PlazaNoticeDays != 14 || len(v.Updates) != 1 || v.Updates[0].ID != 50 || v.Updates[0].Revision != 3 || v.Updates[0].Allow != "remove" {
		t.Fatal(string(p.Video))
	}
	p.ID = "pending"
	if err = db.Draft(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = db.Planned(p.ID, plugin.Plan{ID: "p", Expires: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err = db.Move(p.ID, "planned", "pending_approval"); err != nil {
		t.Fatal(err)
	}
	poll(19, recovered, false)
	if _, _, err = db.Pending("p"); err == nil {
		t.Fatal("recovered model still approvable")
	}
	for i := range 5 {
		poll(20+i, partial, false)
	}
	snap := plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(`{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-kling-4.5-480","model_price":1}]}`)}
	obs, err := src.Normalize(snap)
	if err != nil || len(obs) != 3 {
		t.Fatal(obs, err)
	}
	ready, alerts, err := Observe(db, src.Domain(), snap, obs, start.Add(26*time.Hour))
	if err != nil || len(ready) != 0 || len(alerts) != 1 || !strings.Contains(alerts[0], "L3") || obs[1].Risk != plugin.L3 || obs[2].Risk != plugin.L3 {
		t.Fatal(ready, alerts, err)
	}
	poll(27, partial, false)
}

func TestVideoDelistSixSamplesCustomWindow(t *testing.T) {
	db := database(t)
	now := time.Now()
	for i, minutes := range []int{0, 10, 20, 30, 60, 61} {
		ready, _, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{}, []plugin.Observation{{SKU: "missing:m", Model: "m", Tier: "m:delist", Missing: true}}, now.Add(time.Duration(minutes)*time.Minute), ObserveOptions{DelistConfirmWindow: time.Hour})
		if err != nil || (len(ready) == 1) != (i == 5) {
			t.Fatal(i, ready, err)
		}
	}
	if err := db.CheckContinuity(now.Add(24*time.Hour), 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	var streak int
	if err := db.QueryRow("SELECT streak FROM sku_stability_state WHERE sku='missing:m'").Scan(&streak); err != nil || streak != 0 {
		t.Fatal(streak, err)
	}
}
