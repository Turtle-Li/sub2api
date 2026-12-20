package videocc

import (
	"encoding/json"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestDelistPresenceRequiresValidFeedAndCountsSharedAliases(t *testing.T) {
	m := Spec{ID: "seedance-2.5", Family: "seedance", Status: "active"}
	other := Spec{ID: "seedance-2.5-portrait", Family: "seedance", Status: "canary"}
	reg := Registry{Models: []Spec{m, other, {ID: "retired", Status: "delisted"}}, SKUs: []SKU{
		{ID: "cc-sd2.5-t-720", Model: m.ID, Status: "active", Cost: "1"}, {ID: "cc-sd2.5-t-720", Model: other.ID, Status: "active", Cost: "1"}, {ID: "sd-2.5-d2", Model: other.ID, Status: "active", Cost: "1"},
	}}
	src := &Plugin{}
	if _, err := src.Normalize(plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(reg)}, Raw: []byte(`{"success":false,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":1}]}`)}); err == nil {
		t.Fatal("failed feed accepted")
	}
	for _, raw := range []string{`{"success":true,"data":[]}`, `{"success":true,"data":[{"enable_groups":["default"],"model_name":"unknown","model_price":1}]}`, `{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":0}]}`, `{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.5-t-720","model_price":1}]}`, `{"success":true,"data":[{"enable_groups":["default"],"model_name":"cc-sd2.5-720","model_price":1},{"enable_groups":["default"],"model_name":"sd-2.5-d2","model_price":1}]}`} {
		obs, err := src.Normalize(plugin.UpstreamSnapshot{Catalog: plugin.MainCatalog{Registry: plugin.JSON(reg)}, Raw: []byte(raw)})
		if err != nil && raw != `{"success":true,"data":[]}` {
			t.Fatal(err)
		}
		for _, o := range obs {
			if o.Missing {
				t.Fatalf("false missing for %s: %v", raw, o)
			}
		}
	}
}

func TestDelistL2OnlyZeroDayRegistryOnly(t *testing.T) {
	m := Spec{ID: "seedance-2.5", Family: "seedance", Status: "active"}
	models := []Spec{m, {ID: "seedance-2.9", Family: m.Family, Status: "active"}, {ID: "seedance-2.10", Family: m.Family, Status: "active"}, {ID: "seedance-3", Family: m.Family, Status: "canary"}, {ID: "kling-4.5", Family: "kling", Status: "active"}}
	zero := 0
	src := &Plugin{DelistNoticeDays: &zero}
	p, err := src.delistProposal(plugin.Observation{Missing: true, Model: m.ID, Risk: plugin.L2}, models, nil)
	var payload Payload
	if err != nil || json.Unmarshal(p.Video, &payload) != nil || payload.ReplacementModel != "seedance-2.10" || payload.PlazaNoticeDays == nil || *payload.PlazaNoticeDays != 0 || len(payload.Updates) != 0 {
		t.Fatal(err, string(p.Video))
	}
	plan := plugin.Plan{Risk: "L2", Revisions: []byte(`{"group_pricing_revisions":{}}`)}
	if src.CheckPlan(p, "") != nil || !src.ValidateRevisions(p, plan) {
		t.Fatal("valid registry-only delist rejected")
	}
	for _, bad := range []plugin.Proposal{{Action: p.Action, Video: p.Video, Mode: "l1", Risk: plugin.L2}, {Action: p.Action, Video: p.Video, Mode: "l2", Risk: plugin.L1}} {
		if src.CheckPlan(bad, "1") == nil || src.ValidateRevisions(bad, plan) {
			t.Fatal("accepted bypass")
		}
	}
	plan.Eligible = true
	if src.ValidateRevisions(p, plan) {
		t.Fatal("accepted automatic delist")
	}
}
