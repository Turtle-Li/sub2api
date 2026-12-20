package videocc

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

// Availability reports evidence, not an authorization to submit. Only the
// main site can check a particular group, account and live catalog together.
func (*Plugin) Availability(s plugin.UpstreamSnapshot, obs []plugin.Observation) []byte {
	var r Registry
	if json.Unmarshal(s.Catalog.Registry, &r) != nil {
		return nil
	}
	declared := map[string][]string{}
	available := map[string][]string{}
	for _, m := range r.Models {
		declared[m.ID] = m.Res
	}
	for _, o := range obs {
		var d detail
		if o.Missing || o.Risk >= plugin.L3 || json.Unmarshal(o.Detail, &d) != nil {
			continue
		}
		if !slices.Contains(available[o.Model], d.SKU.Res) {
			available[o.Model] = append(available[o.Model], d.SKU.Res)
		}
	}
	for _, res := range available {
		slices.Sort(res)
	}
	state := s.Catalog.CatalogState
	if state == "" {
		state = "unknown"
	}
	return plugin.JSON(map[string]any{"registry_revision_id": s.Catalog.Revision, "pointer_version": s.Catalog.Pointer, "snapshot_sha256": plugin.Hash(s.Raw), "observed_at": time.Now().UTC(), "catalog_state": state, "declared_capabilities": declared, "available_capabilities": available, "routable_offers": nil, "routing_state": "requires_main_site_preflight"})
}
