package service

import (
	"cmp"
	"slices"
	"strings"
)

const mediaPlazaBundlePreviewLimit = 6

// projectVisibleBundles resolves published bundles visible to the caller and returns:
//   - bundle reference cards (billing="leaf", no bundle rate_multiplier, no copied price cards)
//   - the set of media leaf group IDs referenced by those visible bundles (so exclusive media
//     leaves can be surfaced with via_bundle_only=true).
//
// Bundle client model profiles are deliberately ignored on Model Plaza.
func (s *ModelPlazaMediaService) projectVisibleBundles(
	base *cachedMediaPlazaBase,
	projCfg ModelPlazaMediaProjectionConfig,
	allowedGroups map[int64]struct{},
	restrictPublicGroups bool,
) ([]MediaPlazaBundle, map[int64]struct{}) {
	referencedMediaLeaves := make(map[int64]struct{})
	if base == nil || !base.hasGraph || !base.graph.Enabled || !projCfg.IncludePublishedBundles {
		return []MediaPlazaBundle{}, referencedMediaLeaves
	}

	out := make([]MediaPlazaBundle, 0, len(base.graph.Bundles))
	for _, b := range base.graph.Bundles {
		if b == nil || b.State != "published" {
			continue
		}
		entry := base.graph.Groups[b.GroupID]
		if entry == nil || !entry.IsActive() || entry.IsSubscriptionType() {
			continue
		}
		if !plazaGroupVisible(entry.ID, entry.IsExclusive, allowedGroups, restrictPublicGroups) {
			continue
		}
		slots := buildMediaPlazaBundleSlots(base, b, allowedGroups, restrictPublicGroups, referencedMediaLeaves)
		if len(slots) == 0 {
			continue
		}
		out = append(out, MediaPlazaBundle{
			ID:          b.GroupID,
			Name:        entry.Name,
			Description: entry.Description,
			I18n:        entry.I18n,
			Tier:        b.Tier,
			IsExclusive: entry.IsExclusive,
			Revision:    b.Revision,
			Billing:     "leaf",
			Slots:       slots,
		})
	}
	sortMediaPlazaBundles(out)
	return out, referencedMediaLeaves
}

func buildMediaPlazaBundleSlots(
	base *cachedMediaPlazaBase,
	bundle *VirtualBundle,
	allowedGroups map[int64]struct{},
	restrictPublicGroups bool,
	referencedMediaLeaves map[int64]struct{},
) []MediaPlazaBundleSlot {
	// Collect candidate endpoints per route in priority order, resolving nested bundles to concrete leaves.
	type slotKey struct {
		capability string
		endpoint   string
		leafID     int64
	}
	type slotAcc struct {
		slot     MediaPlazaBundleSlot
		priority int
		models   []string
		seen     map[string]struct{}
	}
	byKey := make(map[slotKey]*slotAcc)
	order := make([]slotKey, 0, len(bundle.Published))

	routes := slices.Clone(bundle.Published)
	slices.SortFunc(routes, func(a, b BundleRoute) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	for _, r := range routes {
		if !r.Enabled || r.Capability == "bgm" {
			continue
		}
		endpoints := bundleRouteEndpoints(r)
		for _, ep := range endpoints {
			candidateLeaves := collectCandidateLeafGroups(base, r.TargetID, ep)
			for _, leaf := range candidateLeaves {
				candidates := leafModelsForBundleSlot(base, leaf, ep)
				matched := make([]string, 0, len(candidates))
				for _, modelID := range candidates {
					if !BundleAllowsModel(nil, base.policy.Models, ep, modelID) {
						continue
					}
					d, err := base.graph.Resolve(bundle.GroupID, ep, modelID, false, false, false, 0, func(*Group) bool {
						return BundleAllowsModel(nil, base.policy.Models, ep, modelID)
					})
					if err != nil || d.LeafGroupID != leaf.ID {
						continue
					}
					matched = append(matched, modelID)
				}
				if len(matched) == 0 {
					continue
				}
				leafKind := bundleSlotLeafKind(base, leaf.ID, ep.Capability)
				if leafKind == MediaPlazaKindImage || leafKind == MediaPlazaKindVideo || leafKind == MediaPlazaKindTTS {
					referencedMediaLeaves[leaf.ID] = struct{}{}
				}
				epKey := r.Endpoint
				if epKey == "" {
					epKey = "any"
				}
				epLabel := epKey
				if epLabel == "any" {
					epLabel = ep.Scope
				}
				leafName := leaf.Name
				// L3: Do not leak exclusive chat/stt leaf group names to callers who cannot see that group.
				if (leafKind == "chat" || leafKind == "stt") && !plazaGroupVisible(leaf.ID, leaf.IsExclusive, allowedGroups, restrictPublicGroups) {
					leafName = ""
				}
				key := slotKey{capability: ep.Capability, endpoint: epKey, leafID: leaf.ID}
				acc := byKey[key]
				if acc == nil {
					acc = &slotAcc{
						slot: MediaPlazaBundleSlot{
							Capability:    ep.Capability,
							Endpoint:      epLabel,
							Match:         r.MatchType,
							Pattern:       r.Pattern,
							LeafGroupID:   leaf.ID,
							LeafGroupName: leafName,
							LeafKind:      leafKind,
						},
						priority: r.Priority,
						seen:     make(map[string]struct{}, len(matched)),
					}
					byKey[key] = acc
					order = append(order, key)
				}
				for _, id := range matched {
					if _, dup := acc.seen[id]; !dup {
						acc.seen[id] = struct{}{}
						acc.models = append(acc.models, id)
					}
				}
			}
		}
	}

	slots := make([]MediaPlazaBundleSlot, 0, len(order))
	for _, key := range order {
		acc := byKey[key]
		slices.Sort(acc.models)
		if acc.slot.Capability == "video" {
			acc.models = canonicalDigitalHumanListing(acc.models)
			if IsDigitalHumanVideoModel(acc.slot.Pattern) {
				acc.slot.Pattern = CanonicalDigitalHumanModel(acc.slot.Pattern)
			}
		}
		acc.slot.ModelCount = len(acc.models)
		previewLen := min(len(acc.models), mediaPlazaBundlePreviewLimit)
		acc.slot.ModelPreview = slices.Clone(acc.models[:previewLen])
		slots = append(slots, acc.slot)
	}
	return slots
}

func bundleRouteEndpoints(r BundleRoute) []BundleEndpoint {
	if r.Endpoint != "" && r.Endpoint != "any" {
		if ep, ok := bundleEndpoints[r.Endpoint]; ok {
			return []BundleEndpoint{ep}
		}
		return nil
	}
	scopes := make([]string, 0, len(bundleEndpoints))
	for scope, ep := range bundleEndpoints {
		if ep.Capability == r.Capability {
			scopes = append(scopes, scope)
		}
	}
	slices.Sort(scopes)
	out := make([]BundleEndpoint, 0, len(scopes))
	for _, scope := range scopes {
		out = append(out, bundleEndpoints[scope])
	}
	return out
}

func collectCandidateLeafGroups(base *cachedMediaPlazaBase, targetID int64, ep BundleEndpoint) []*Group {
	visited := map[int64]bool{}
	var out []*Group
	var walk func(id int64, depth int)
	walk = func(id int64, depth int) {
		if id <= 0 || visited[id] || depth > base.graph.MaxDepth+1 {
			return
		}
		visited[id] = true
		if childBundle := base.graph.Bundles[id]; childBundle != nil && childBundle.State == "published" {
			for _, cr := range childBundle.Published {
				if !cr.Enabled || cr.Capability != ep.Capability {
					continue
				}
				if cr.Endpoint != "any" && cr.Endpoint != "" && cr.Endpoint != ep.Scope {
					continue
				}
				walk(cr.TargetID, depth+1)
			}
			return
		}
		g := base.graph.Groups[id]
		if g != nil && g.IsActive() && !g.IsSubscriptionType() && BundleGroupSupports(g, ep) {
			out = append(out, g)
		}
	}
	walk(targetID, 0)
	slices.SortFunc(out, func(a, b *Group) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func leafModelsForBundleSlot(base *cachedMediaPlazaBase, leaf *Group, ep BundleEndpoint) []string {
	if leaf == nil {
		return nil
	}
	// Media capabilities (image/video/tts) are strictly gated by L0∩L1∩L2∩L3 projection
	// so bundle slots never advertise unschedulable or unpriced media models.
	switch ep.Capability {
	case "image", "video", "tts":
		cg := base.groupsByID[leaf.ID]
		if cg == nil || cg.kind != ep.Capability {
			return nil
		}
		ids := make([]string, 0, len(cg.models))
		for _, m := range cg.models {
			if m.model.Availability == MediaPlazaAvailabilityTemporarilyUnavailable || m.model.Availability == MediaPlazaAvailabilityDelisted {
				continue // A notice is not an orderable bundle route.
			}
			ids = append(ids, m.model.ID)
		}
		return ids
	}
	// For chat/stt leaves, prefer regular Model Plaza models, falling back to explicit allowlist.
	if chatIDs := base.chatModels[leaf.ID]; len(chatIDs) > 0 {
		out := make([]string, 0, len(chatIDs))
		for _, id := range chatIDs {
			if leaf.ModelAllowlist.Allows(id) {
				out = append(out, id)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if leaf.ModelAllowlist.Enabled && len(leaf.ModelAllowlist.Models) > 0 {
		out := make([]string, 0, len(leaf.ModelAllowlist.Models))
		for _, id := range leaf.ModelAllowlist.Models {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" {
				out = append(out, trimmed)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return nil
}

func bundleSlotLeafKind(base *cachedMediaPlazaBase, leafID int64, capability string) string {
	if cg := base.groupsByID[leafID]; cg != nil && cg.kind != "" {
		return cg.kind
	}
	switch capability {
	case "image":
		return MediaPlazaKindImage
	case "video":
		return MediaPlazaKindVideo
	case "tts":
		return MediaPlazaKindTTS
	case "stt":
		return "stt"
	default:
		return "chat"
	}
}
