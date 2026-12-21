package videocc

import (
	"encoding/json"
	"fmt"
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
		if m.Status == "active" || m.Status == "canary" {
			declared[m.ID] = m.Res
		}
	}
	for _, o := range obs {
		var d detail
		if o.Missing || o.Restore || o.RestoreRes != "" || o.CleanupKey != "" || o.Risk >= plugin.L3 || json.Unmarshal(o.Detail, &d) != nil {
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

// Do not diagnose a route refusal using another registry revision.
func (*Plugin) RouteReason(p plugin.Proposal, raw string, revision string) string {
	var z Payload
	var b baseline
	var a struct {
		Revision  string              `json:"registry_revision_id"`
		Declared  map[string][]string `json:"declared_capabilities"`
		Available map[string][]string `json:"available_capabilities"`
	}
	if json.Unmarshal(p.Video, &z) != nil || json.Unmarshal(p.Before, &b) != nil {
		return ""
	}
	m := z.Model
	if json.Unmarshal([]byte(raw), &a) == nil && revision != "" && a.Revision == revision && a.Available != nil {
		for _, res := range a.Declared[m.ID] {
			// A partial diagnostic payload may contain only the model ID.
			if (len(m.Res) == 0 || slices.Contains(m.Res, res)) && !slices.Contains(a.Available[m.ID], res) {
				return fmt.Sprintf("声明的 %s 档位在上游目录中已缺失可用通道（如 %s），导致主站路由预检未通过；请确认是否下架该档位或核查账号策略。", res, skuNames(b.SKUs, res))
			}
		}
	}
	for _, res := range m.Res {
		if m.Videos > 0 && tierPayload(z, res, b).Model.Videos == 0 && !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.Res == res && live(x) && x.Material == "all" }) {
			return fmt.Sprintf("%s 档位沿用仅支持无参考视频的历史通道（nv）：%s。主站路由预检未通过，请核查这些通道的可用性、画幅、时长和账号授权。", res, skuNames(b.SKUs, res))
		}
	}
	return ""
}
