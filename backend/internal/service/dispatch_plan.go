package service

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

type dispatchUpdate struct {
	CardRevision *int64             `json:"expected_card_revision,omitempty"`
	CardHash     string             `json:"expected_card_hash,omitempty"`
	Group        int64              `json:"group_id"`
	Action       string             `json:"allowlist_action"`
	Expected     int64              `json:"expected_pricing_revision"`
	Tiers        map[string]float64 `json:"tiers"`
	Owner        string             `json:"target_managed_by"`
}
type dispatchVideo struct {
	ReplacementModel string           `json:"replacement_model,omitempty"`
	PlazaNoticeDays  *int             `json:"plaza_notice_days,omitempty"`
	Model            ccModelSpec      `json:"model_spec"`
	SKUs             []ccSKU          `json:"skus"`
	Updates          []dispatchUpdate `json:"group_updates"`
	Dry              bool             `json:"dry_run_probe"`
}
type dispatchProfit struct {
	Group  int64   `json:"group_id"`
	Buffer float64 `json:"buffer"`
}
type dispatchLLM struct {
	Model  string           `json:"model"`
	Input  float64          `json:"input_price_per_mtok"`
	Output float64          `json:"output_price_per_mtok"`
	Markup float64          `json:"suggested_markup_rate"`
	Groups []dispatchProfit `json:"group_profit_updates"`
}
type dispatchProposal struct {
	Proposal  string         `json:"proposal_id"`
	Site      string         `json:"site_instance_id"`
	Domain    string         `json:"domain"`
	Action    string         `json:"action"`
	Requested string         `json:"requested_mode"`
	Required  int            `json:"required_capability"`
	Video     *dispatchVideo `json:"video_payload,omitempty"`
	LLM       *dispatchLLM   `json:"llm_payload,omitempty"`

	MediaPrice *dispatchMediaPrice `json:"media_price_payload,omitempty"`
}
type dispatchRevisions struct {
	ID      string                `json:"registry_revision_id"`
	Version int64                 `json:"pointer_version"`
	Groups  map[string]int64      `json:"group_pricing_revisions"`
	Media   MediaPublishRevisions `json:"media_publish"`
}
type dispatchPlan struct {
	// Only the locked live plan carries these rows; never persist them in a proposal.
	mediaBefore map[int64]dispatchMediaGroup

	ID        string            `json:"plan_id"`
	Site      string            `json:"site_instance_id"`
	Domain    string            `json:"domain"`
	Hash      string            `json:"plan_hash"`
	SpecHash  string            `json:"spec_hash,omitempty"`
	Expires   time.Time         `json:"expires_at"`
	Eligible  bool              `json:"l1_eligible"`
	Denials   []string          `json:"l1_denial_reasons"`
	Risk      string            `json:"effective_risk_level"`
	Gate      dispatchGate      `json:"capability_gate"`
	Revisions dispatchRevisions `json:"revisions"`
	Factor    float64           `json:"min_effective_factor"`
	Dry       bool              `json:"dry_run_ok"`
	Errors    []string          `json:"dry_run_errors"`
	Margin    dispatchMap       `json:"margin_summary"`
	Blockers  []string          `json:"blockers"`
	Warnings  []string          `json:"warnings"`
}
type savedDispatchPlan struct {
	Proposal dispatchProposal
	Plan     dispatchPlan
}

func (p *dispatchPlan) deny(s string) {
	if !slices.Contains(p.Denials, s) {
		p.Denials = append(p.Denials, s)
	}
}
func (p *dispatchPlan) block(s string)   { p.Blockers = append(p.Blockers, s); p.deny(s) }
func (p *dispatchPlan) failDry(s string) { p.Errors = append(p.Errors, s); p.block(s) }

func (d *DispatchRuntime) plan(ctx context.Context, i dispatchIdentity, body []byte) (any, error) {
	var b dispatchProposal
	if decodeDispatch(body, &b) != nil || b.Site != i.Site || b.Proposal == "" || b.Required < 1 || (b.Requested != "l1" && b.Requested != "l2") {
		return nil, invalidDispatch()
	}
	current, err := readRegistry(ctx, d.db, i.Revision, i.Version)
	if err != nil {
		return nil, err
	}
	groups, err := dispatchPlanGroups(ctx, d.db, b, false)
	if err != nil {
		return nil, err
	}
	p, _, err := d.publish.dispatchPlan(ctx, d.db, i, current, b, groups)
	if err != nil {
		return nil, err
	}
	p.ID = "plan_" + uuid.NewString()
	p.Expires = time.Now().UTC().Add(dispatchPlanTTL)
	p.Hash = ccHash([]any{p, b})
	raw, err := json.Marshal(savedDispatchPlan{b, p})
	if err != nil {
		return nil, err
	}
	_, err = d.db.ExecContext(ctx, `INSERT INTO dispatch_idempotency(idempotency_key,domain,request_hash,response_json) VALUES($1,'plan',$2,$3::jsonb)`, p.ID, p.Hash, string(raw))
	return p, err
}
func dispatchPlanGroups(ctx context.Context, q dispatchDB, b dispatchProposal, lock bool) (map[int64]dispatchGroup, error) {
	if b.Domain == "media.price" {
		return nil, nil // This domain locks only its own targets in checkMediaPrice.
	}
	return dispatchGroups(ctx, q, lock)
}
func profitMargin(markup, buffer float64) (float64, bool) {
	g := markup / (1 + markup)
	return g, markup >= 0 && buffer >= 0 && g+buffer < 1 && math.Round(g*1e4)/1e4+math.Round(buffer*1e4)/1e4 < 1
}
func (p *dispatchPlan) checkLLM(b dispatchProposal) {
	p.deny("llm_requires_l2")
	l := b.LLM
	if l == nil || b.Video != nil || b.Action != "update_llm_default_price" || !dispatchLLMID.MatchString(l.Model) || !finitePositiveVideoCost(l.Input) || !finitePositiveVideoCost(l.Output) {
		p.block("invalid_llm_payload")
		return
	}
	g, ok := profitMargin(l.Markup, 0)
	if !ok {
		p.block("invalid_profit_min_margin")
		return
	}
	p.Margin["profit_min_margin"] = g
	for _, u := range l.Groups {
		if _, valid := profitMargin(l.Markup, u.Buffer); !valid || u.Group <= 0 || ValidateProfitControlConfig(PlatformOpenAI, true, g, u.Buffer) != nil {
			p.block("invalid_profit_min_margin")
		}
	}
}
func candidateRegistry(current *registrySnapshot, b dispatchProposal) (*registrySnapshot, error) {
	v := b.Video
	if v == nil || b.LLM != nil {
		return nil, invalidDispatch()
	}
	m := v.Model
	if b.Action != "delist_model" && (v.ReplacementModel != "" || v.PlazaNoticeDays != nil) {
		return nil, invalidDispatch()
	}
	old, exists := current.models[m.ID]
	if (m.HybridTargetModel != "" || old.HybridTargetModel != "") && (len(v.Updates) > 0 || b.Action == "adopt_manual_card" || exists && b.Action == "upsert_model" && old.HybridTargetModel != m.HybridTargetModel) {
		return nil, invalidDispatch()
	}
	p := current.payload
	// Recompute the payload minimum after removing the last v3 archive, while
	// preserving v4 once any live v4 tariff semantics are active (group-level
	// hybrid/reverse cards live outside the registry payload).
	if current.payload.RequiredCapability >= 4 || b.Required >= 4 {
		p.RequiredCapability = 4
	} else {
		p.RequiredCapability = min(2, max(b.Required, p.RequiredCapability))
	}
	p.Models = slices.Clone(p.Models)
	p.SKUs = slices.Clone(p.SKUs)
	switch b.Action {
	case "archive_model":
		if old.Status != "delisted" || old.DelistedAt == nil || time.Since(*old.DelistedAt) < minimumArchiveAge || len(v.SKUs) != 0 || len(v.Updates) != 0 {
			return nil, invalidDispatch()
		}
		m = old
		m.Status, m.PlazaNoticeUntil, m.ReplacementModel = "archived", nil, ""
	case "cleanup_tiers":
		if !exists || !old.orderable() || len(v.SKUs) == 0 {
			return nil, invalidDispatch()
		}
	case "delist_model", "restore_model":
		if !exists || len(v.SKUs) > 0 || b.Action == "delist_model" && !old.orderable() || b.Action == "restore_model" && old.Status != "delisted" {
			return nil, invalidDispatch()
		}
		m = old
		m.ReplacementModel, m.DelistedAt, m.PlazaNoticeUntil = "", nil, nil
		if b.Action == "restore_model" {
			m.Status = "active"
			if v.Model.Status == "canary" {
				m.Status = "canary"
			}
			break
		}
		days := 14
		if v.PlazaNoticeDays != nil {
			days = *v.PlazaNoticeDays
		}
		if days < 0 || days > 90 || v.ReplacementModel != "" && (!dispatchID.MatchString(v.ReplacementModel) || v.ReplacementModel == m.ID) {
			return nil, invalidDispatch()
		}
		now := time.Now().UTC()
		m.Status, m.ReplacementModel, m.DelistedAt = "delisted", v.ReplacementModel, &now
		if days > 0 {
			until := now.AddDate(0, 0, days)
			m.PlazaNoticeUntil = &until
		}
	case "update_price", "adopt_manual_card":
		if !exists || !old.orderable() || b.Action == "adopt_manual_card" && len(v.SKUs) > 0 {
			return nil, invalidDispatch()
		}
		if m.Family == "" {
			m = old
		}
		a, c := m, old
		a.SpecSHA256 = ""
		c.SpecSHA256 = ""
		if ccHash(a) != ccHash(c) {
			return nil, invalidDispatch()
		}
	case "upsert_model":
		if m.DelistedAt != nil || m.PlazaNoticeUntil != nil || m.ReplacementModel != "" || !m.orderable() || old.Status == "delisted" || old.Status == "archived" {
			return nil, invalidDispatch()
		}
		if len(m.Resolutions) == 0 || exists && (old.Family != m.Family || old.ProtocolAdapter != m.ProtocolAdapter || old.Origin != m.Origin) {
			return nil, invalidDispatch()
		}
		if exists && !slices.Equal(old.Resolutions, m.Resolutions) {
			base := m
			base.ArchivedResolutions = old.ArchivedResolutions
			base.Resolutions, base.Label, base.Tags, base.BestFor, base.DisplayPriority, base.SpecSHA256 = old.Resolutions, old.Label, old.Tags, old.BestFor, old.DisplayPriority, old.SpecSHA256
			// Allow strictly shrinking capability bounds alongside a resolution archive/change
			// under L2 review (e.g. dropping max_reference_videos or narrowing duration when
			// upstream simultaneously drops tiers and degrades remaining channels), while
			// continuing to reject any capability expansion or unrelated spec mutation.
			if m.MinSeconds >= old.MinSeconds && m.MaxSeconds <= old.MaxSeconds &&
				m.DefaultSeconds >= m.MinSeconds && m.DefaultSeconds <= m.MaxSeconds &&
				m.MaxReferenceVideos >= 0 && m.MaxReferenceVideos <= old.MaxReferenceVideos {
				base.MinSeconds = old.MinSeconds
				base.MaxSeconds = old.MaxSeconds
				base.DefaultSeconds = old.DefaultSeconds
				base.MaxReferenceVideos = old.MaxReferenceVideos
			}
			if ccHash(base) != ccHash(old) {
				return nil, invalidDispatch()
			}
		}
	default:
		return nil, invalidDispatch()
	}
	skus := slices.Clone(v.SKUs)
	if b.Action == "upsert_model" || b.Action == "update_price" || b.Action == "cleanup_tiers" {
		if len(skus) == 0 {
			skus = slices.Clone(current.skus[m.ID])
		}
		if err := validateTierLifecycle(old, current.skus[m.ID], &m, skus, b.Action, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	if exists {
		for j, x := range p.Models {
			if x.ID == m.ID {
				p.Models[j] = m
			}
		}
	} else {
		p.Models = append(p.Models, m)
	}
	if len(v.SKUs) > 0 {
		p.SKUs = slices.DeleteFunc(p.SKUs, func(s ccSKU) bool { return s.LogicalModel == m.ID })
		for _, s := range skus {
			if s.LogicalModel != m.ID {
				return nil, invalidDispatch()
			}
			p.SKUs = append(p.SKUs, s)
		}
	}
	p.RequiredCapability = requiredRegistryCapability(p)
	for _, u := range v.Updates {
		if ccTariffRequiresV4(m, u.Tiers) {
			p.RequiredCapability = max(4, p.RequiredCapability)
		}
	}
	return compileRegistry(uuid.NewString(), current.version+1, p)
}

// ccTariffRequiresV4 reports whether a CC video group tariff uses v4-only
// billing semantics (3-key hybrid ramp including legacy per-second keys or
// sub-cent runtime ramp steps, or single-tier per-second override on a
// base_plus_second model) that older v3 binaries would price differently.
func ccTariffRequiresV4(m ccModelSpec, tiers map[string]float64) bool {
	t := ccTariff{model: m.ID, spec: m, userPrices: tiers, factor: 1}
	for _, res := range m.Resolutions {
		basePrice, basePresent := tiers[res+":base"]
		stepPrice, stepPresent := tiers[res+":step"]
		hasBS := basePresent && stepPresent && finitePositiveVideoCost(basePrice) && finitePositiveVideoCost(stepPrice)
		hasAnySec := t.userSecondPrice(res, false) > 0 || t.userSecondPrice(res, true) > 0
		if hasAnySec && hasBS {
			return true
		}
		if hasAnySec && !hasBS && m.PricingMode == "base_plus_second" {
			return true
		}
	}
	return false
}

// Plan and Apply share the exact same validator, including the existing media
// publisher's fixed-point margin audit; no client-provided risk decision is trusted.
func (s *MediaPublishService) dispatchPlan(ctx context.Context, q dispatchDB, i dispatchIdentity, current *registrySnapshot, b dispatchProposal, groups map[int64]dispatchGroup) (dispatchPlan, *registrySnapshot, error) {
	p := dispatchPlan{Site: i.Site, Domain: b.Domain, Risk: "L2", Factor: 1, Denials: []string{}, Errors: []string{}, Blockers: []string{}, Warnings: []string{}, Revisions: dispatchRevisions{ID: i.Revision, Version: i.Version, Groups: map[string]int64{}}, Margin: dispatchMap{"floor_markup_rate": CCVideoMinMarkupFloor, "floor_gross_margin": .2308, "primary_checks": []dispatchMap{}, "fallback_windows": []dispatchMap{}}}
	p.Revisions.Media.RegistryRevision = i.Revision
	all, err := processes(ctx, q)
	if err != nil {
		return p, nil, err
	}
	p.Gate = gateFor(all, max(b.Required, current.payload.RequiredCapability))
	if !p.Gate.OK {
		p.block("CAPABILITY_GATE_BLOCKED")
	}
	if !i.Writes {
		p.deny("dispatch_writes_enabled_false")
	}
	if !i.L1 {
		p.deny("dispatch_l1_enabled_false")
	}
	if b.Domain == "media.price" {
		if err := p.checkMediaPrice(ctx, q, s.settingService, b); err != nil {
			return p, nil, err
		}
		return p, current, nil
	}
	if b.MediaPrice != nil {
		return p, nil, invalidDispatch()
	}
	if b.Domain == "llm" {
		p.checkLLM(b)
		p.Dry = len(p.Blockers) == 0
		return p, current, nil
	}
	if b.Domain != "video.cc" {
		return p, nil, invalidDispatch()
	}
	r, err := candidateRegistry(current, b)
	if err != nil {
		p.Risk = "L3"
		p.failDry("capability_matrix_exceeded")
		return p, nil, nil
	}
	v := b.Video
	m := r.models[v.Model.ID]
	p.Gate = gateFor(all, max(max(b.Required, current.payload.RequiredCapability), r.payload.RequiredCapability))
	if !p.Gate.OK && !slices.Contains(p.Blockers, "CAPABILITY_GATE_BLOCKED") {
		p.block("CAPABILITY_GATE_BLOCKED")
	}
	p.SpecHash = m.SpecSHA256
	old, exists := current.models[m.ID]
	if !exists {
		p.deny("new_logical_model_requires_l2")
	}
	if !withinDispatchFamily(m) {
		p.deny("family_template_exceeded")
	}
	if b.Action == "upsert_model" {
		p.deny("spec_change_requires_l2")
		if removed := removedTiers(old, m); len(removed) > 0 {
			p.deny("tier_shrink_requires_l2")
			if !tierShrinkEvidenceFor(current, m.ID, removed, false) {
				if m.MaxReferenceVideos > 0 && tierShrinkEvidenceFor(current, m.ID, removed, true) {
					p.deny("tier_shrink_nv_loss_requires_l2")
				} else {
					p.block("TIER_SHRINK_EVIDENCE_STALE")
				}
			}
		}
	}
	if len(v.Updates) > 64 || len(v.SKUs) > 128 {
		return p, nil, invalidDispatch()
	}
	if !v.Dry {
		p.deny("dry_run_not_requested")
	}
	if archiveCleanup(b.Action) {
		p.deny("archive_cleanup_requires_l2")
		if b.Requested != "l2" || !v.Dry {
			p.block("APPROVAL_REQUIRED")
		}
		if !cleanupEvidence(current, m, b.Action) {
			p.block("ARCHIVE_EVIDENCE_STALE")
		}
	}
	if b.Action == "delist_model" {
		p.deny("delist_requires_l2")
	} else if m.HybridTargetModel == "" && len(v.Updates) == 0 && b.Action != "restore_model" && b.Action != "archive_model" {
		p.block("missing_group_updates")
	}
	if b.Action == "restore_model" {
		p.deny("restore_requires_l2")
		if err := p.validateRestore(ctx, q, current, m, v.Updates, groups); err != nil {
			return p, nil, err
		}
	}
	if b.Action == "adopt_manual_card" {
		p.deny("adoption_requires_l2")
		if b.Requested != "l2" {
			p.block("APPROVAL_REQUIRED")
		}
	}
	if !m.orderable() && b.Action != "delist_model" {
		p.deny("not_orderable")
	}
	var n int
	var recent bool
	err = q.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE domain='video.cc:l1' AND created_at>=CURRENT_DATE),COALESCE(bool_or(domain='rollback'),false) FROM dispatch_idempotency WHERE created_at>=now()-interval '24 hours'`).Scan(&n, &recent)
	if err != nil {
		return p, nil, err
	}
	if n >= 10 || recent {
		p.deny("l1_circuit_open")
	}
	skus := r.available(m.ID, false)
	if b.Action == "delist_model" {
		if !delistEvidence(current, m.ID) {
			p.block("DELIST_EVIDENCE_STALE")
		}
	} else if !CCVideoCatalogReady("") {
		p.block("CATALOG_UNAVAILABLE")
	}
	if m.HybridTargetModel != "" && m.orderable() {
		if err := s.checkHybridRoutes(ctx, q, &p, r, m, groups, skus); err != nil {
			return p, nil, err
		}
	}
	var accounts map[int64][]VideoStudioCatalogueAccount
	if m.orderable() && len(v.Updates) > 0 && b.Action != "adopt_manual_card" {
		accounts, err = s.dispatchAccounts(ctx, q, v.Updates)
		if err != nil {
			return p, nil, err
		}
	}
	for _, u := range v.Updates {
		if m.orderable() && s.cfg != nil && (!s.cfg.Gateway.CCVideoEnabled || (u.Group != s.cfg.Gateway.CCVideoGroupID && u.Group != s.cfg.Gateway.VideoStudioUnifiedGroupID)) {
			p.failDry("group_not_configured_for_cc")
		}
		if m.orderable() && b.Action != "adopt_manual_card" && !dispatchRouteOK(ctx, current, r, m, groups[u.Group], u, accounts[u.Group]) {
			p.failDry("account_route_unavailable")
		}
	}
	for _, g := range groups {
		if b.Action == "cleanup_tiers" && g.card(m.ID) != nil && !slices.Contains(g.Allow.Models, m.ID) {
			p.block("unreviewed_group_impact")
		}
		if b.Action == "archive_model" || b.Action == "delist_model" && !g.Managed {
			continue
		}
		if !slices.Contains(g.Allow.Models, m.ID) {
			continue
		}
		if m.Status == "canary" && !g.Canary {
			p.block("canary_group_required")
		}
		if (!m.orderable() || b.Action == "upsert_model" || b.Action == "cleanup_tiers") && !slices.ContainsFunc(v.Updates, func(u dispatchUpdate) bool {
			return u.Group == g.ID && (b.Action != "delist_model" || u.Action == "remove")
		}) {
			p.block("unreviewed_group_impact")
		}
	}
	if m.orderable() && len(skus) == 0 {
		p.failDry("no_active_sku")
	}
	for _, sku := range skus {
		var stable bool
		if err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_price_observations WHERE sku_id=$1 AND cost=$2 AND samples>=2 AND last_seen-first_seen>=interval '1 hour' AND last_seen>now()-interval '30 minutes')`, sku.ID, sku.UpstreamCost).Scan(&stable); err != nil {
			return p, nil, err
		}
		if !stable {
			p.deny("upstream_price_not_stable")
		}
		if !slices.ContainsFunc(current.skus[m.ID], func(x ccSKU) bool { return x.ID == sku.ID }) {
			var probed bool
			if err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_probe_ledger WHERE model_id=$1 AND sku_id=$2 AND spec_hash=$3 AND status='passed' AND probe_kind='video_smoke' AND finished_at>now()-interval '24 hours')`, m.ID, sku.ID, m.SpecSHA256).Scan(&probed); err != nil {
				return p, nil, err
			}
			if !probed {
				p.deny("new_sku_requires_probe")
			}
			p.deny("new_sku_requires_l2")
		}
	}
	if len(v.SKUs) > 0 && ccHash(v.SKUs) != ccHash(current.skus[m.ID]) {
		p.deny("sku_change_requires_l2")
	}
	seen := map[int64]bool{}
	raised := false
	for _, u := range v.Updates {
		g, ok := groups[u.Group]
		if !ok || seen[u.Group] || !g.Allow.Enabled || !finitePositiveVideoCost(g.Factor) || u.Owner != "dispatch" || !slices.Contains([]string{"add", "keep", "remove"}, u.Action) {
			p.block("invalid_group_update")
			continue
		}
		seen[u.Group] = true
		if len(seen) == 1 || g.Factor < p.Factor {
			p.Factor = g.Factor
		}
		p.Revisions.Groups[g.key(m.ID)] = g.Revision
		p.Revisions.Media.PricingRevision = g.Revision
		p.Revisions.Media.GroupUpdatedAt = g.Updated.UTC().Format(time.RFC3339Nano)
		if g.Revision != u.Expected {
			p.block("REVISION_CONFLICT")
		}
		if !g.Managed {
			if b.Action == "adopt_manual_card" {
				p.block("group_not_dispatch_managed")
			} else {
				p.deny("group_not_dispatch_managed")
			}
		}
		if b.Action == "delist_model" && (!g.Managed || !slices.Contains(g.Allow.Models, m.ID) || len(u.Tiers) != 0) {
			p.block("invalid_delist_update")
		}
		if m.Status == "canary" && !g.Canary {
			p.block("canary_group_required")
		}
		c := g.card(m.ID)
		if b.Action == "cleanup_tiers" && (!g.Managed || u.Action != "keep" || c == nil) || !validArchivePrices(b.Action, old, m, dispatchTiers(c, old), u.Tiers) {
			p.block("invalid_archive_price_change")
		}
		p.checkCard(b.Action, u, c, old, m)
		if c != nil {
			if b.Action != "delist_model" && !slices.Equal(c.Models, []string{m.ID}) {
				p.block("shared_card")
			}
			if len(u.Tiers) > 0 || b.Action == "adopt_manual_card" {
				if c.LockedUntil != nil && time.Now().Before(*c.LockedUntil) {
					p.block("card_locked")
				}
			}
		} else {
			p.deny("new_card_requires_l2")
		}
		if b.Action == "update_price" && u.Action != "keep" || b.Action == "delist_model" && u.Action != "remove" || b.Action == "restore_model" && u.Action != "add" {
			p.deny("allowlist_change_requires_l2")
		}
		if !m.orderable() {
			if !g.Canary {
				p.deny("public_allowlist_change")
			}
			if u.Action != "remove" {
				p.block("expected_allowlist_removal")
			}
			continue
		}
		if u.Action == "add" && !g.Canary {
			p.deny("public_allowlist_change")
		}
		if u.Action == "remove" || u.Action == "keep" && !slices.Contains(g.Allow.Models, m.ID) {
			p.block("invalid_allowlist_action")
		}
		oldPriced := old.pricedSpec()
		prices := dispatchTiers(c, oldPriced)
		if len(u.Tiers) == 0 && (b.Action == "restore_model" || b.Action == "adopt_manual_card" || b.Action == "upsert_model") {
			u.Tiers = prices
		}
		for _, v := range u.Tiers {
			if !finitePositiveVideoCost(v) || v > 1e6 {
				p.block("invalid_price")
			}
		}
		oldTariff := ccTariff{model: m.ID, spec: old, userPrices: prices, factor: 1}
		newTariff := ccTariff{model: m.ID, spec: m, userPrices: u.Tiers, factor: 1}
		// Unify price-change and decrease cooldown checks at the (group, model, resolution)
		// level across all three tariff shapes, covering archive-restored tiers and
		// implicit ramp shifts caused by MinSeconds changes.
		for _, res := range m.Resolutions {
			if !slices.Contains(oldPriced.Resolutions, res) {
				continue
			}
			oldHasSec, oldHasBS, oldValid := validCCTierTariffKeys(prices, res)
			oldHasLegacySec := !oldHasSec && (oldTariff.userSecondPrice(res, false) > 0 || oldTariff.userSecondPrice(res, true) > 0)
			if oldHasLegacySec {
				oldHasSec = true
				oldValid = true
			}
			newHasSec, newHasBS, newValid := validCCTierTariffKeys(u.Tiers, res)
			if !newValid || !oldValid && !slices.Contains(old.Resolutions, res) {
				continue
			}
			shapeChanged := oldHasSec != newHasSec || oldHasBS != newHasBS
			keysChanged := shapeChanged || oldHasLegacySec ||
				(oldHasSec && prices[res] != u.Tiers[res]) ||
				(oldHasBS && (prices[res+":base"] != u.Tiers[res+":base"] || prices[res+":step"] != u.Tiers[res+":step"]))
			rampShift := (oldHasBS || newHasBS) && old.MinSeconds != m.MinSeconds
			if !keysChanged && !rampShift {
				continue
			}
			var anyLower, anyHigher bool
			loSec := max(old.MinSeconds, m.MinSeconds)
			hiSec := min(old.MaxSeconds, m.MaxSeconds)
			for _, hasVideo := range []bool{false, true} {
				for sec := loSec; sec <= hiSec; sec++ {
					_, _, _, _, oldU, ok1 := oldTariff.resolveUserCharge(res, sec, old.MinSeconds, hasVideo)
					_, _, _, _, newU, ok2 := newTariff.resolveUserCharge(res, sec, m.MinSeconds, hasVideo)
					if ok1 && ok2 {
						if newU < oldU {
							anyLower = true
						} else if newU > oldU {
							anyHigher = true
						}
					}
				}
			}
			curveCut := anyLower && !anyHigher
			// Also detect component-level decrease when shape is unchanged (e.g. lowering step while raising base).
			if !shapeChanged && !oldHasLegacySec {
				for _, tk := range []string{res, res + ":base", res + ":step"} {
					if prices[tk] > 0 && u.Tiers[tk] > 0 && u.Tiers[tk] < prices[tk] {
						anyLower = true
					}
					if prices[tk] > 0 && u.Tiers[tk] > 0 && u.Tiers[tk] > prices[tk] {
						anyHigher = true
					}
				}
			}
			if !shapeChanged && !anyLower && !anyHigher && (!keysChanged || oldHasLegacySec) {
				continue
			}
			if c != nil && c.LockedUntil != nil && time.Now().Before(*c.LockedUntil) && !slices.Contains(p.Blockers, "card_locked") {
				p.block("card_locked")
			}
			if shapeChanged {
				p.deny("tariff_shape_change_requires_l2")
			}
			var ladderOnly, requiredCorrection bool
			if curveCut && !oldHasLegacySec {
				ladderOnly, requiredCorrection = isTierLadderCorrection(b.Action, oldTariff, newTariff, res)
			}
			if ladderOnly {
				p.deny("tier_ladder_reprice_requires_l2")
			}
			var recentChange, recentCut bool
			if err = q.QueryRowContext(ctx, `SELECT COALESCE(bool_or(created_at>now()-interval '24 hours'),false),COALESCE(bool_or(decrease),false) FROM dispatch_price_changes WHERE group_id=$1 AND model_id=$2 AND tier IN ($3,$4,$5,$6,$7,$8) AND created_at>now()-interval '7 days'`, g.ID, m.ID, res, res+":base", res+":step", res+":nv:second", res+":all:second", res+":av:second").Scan(&recentChange, &recentCut); err != nil {
				return p, nil, err
			}
			var exempt bool
			if g.Managed && c != nil && c.ManagedBy == "dispatch" && (c.LockedUntil == nil || !time.Now().Before(*c.LockedUntil)) &&
				old.orderable() && slices.Contains(old.Resolutions, res) && m.HybridTargetModel == "" && (b.Action == "upsert_model" || b.Action == "update_price") {
				covered, recovery := dispatchTierFloor(current, oldTariff, newTariff, res, skus, g.Factor)
				if recovery {
					p.deny("emergency_floor_recovery_requires_l2")
				}
				exempt = covered && (recovery || requiredCorrection)
				if covered && dispatchTierSevereAnomaly(current, oldTariff, newTariff, res, skus, g.Factor) {
					p.deny("audit_anomaly_remediation_requires_l2")
					exempt = true
				}
			}
			if !exempt {
				p.checkCooldown(recentChange, recentCut, anyLower)
			}
			if !ladderOnly && !shapeChanged && b.Action == "update_price" && anyHigher && !anyLower {
				for _, tk := range []string{res, res + ":base", res + ":step"} {
					if prices[tk] > 0 && u.Tiers[tk] > 0 && u.Tiers[tk] != prices[tk] && u.Tiers[tk] < prices[tk]*1.05 {
						p.deny("price_hysteresis")
					}
				}
			}
			if anyLower {
				p.deny("price_decrease_requires_l2")
			}
			if anyHigher {
				raised = true
				if b.Action != "update_price" {
					p.deny("price_change_requires_l2")
				}
			}
		}
		if b.Action != "adopt_manual_card" {
			p.auditDispatchTariff(current, m, skus, u.Tiers, g.Factor)
		}
	}
	if b.Action == "update_price" && !raised {
		p.deny("not_price_increase")
	}
	p.Dry = len(p.Errors) == 0 && len(p.Blockers) == 0
	p.Eligible = p.Dry && len(p.Denials) == 0
	if p.Eligible {
		p.Risk = "L1"
	}
	return p, r, nil
}

func legacyNVOnlyTier(current *registrySnapshot, modelID, res string) bool {
	if current == nil {
		return false
	}
	old, ok := current.models[modelID]
	_, retired := old.ArchivedResolutions[res]
	if !ok || old.MaxReferenceVideos <= 0 || !slices.Contains(old.Resolutions, res) && !retired {
		return false
	}
	found := false
	for _, x := range current.skus[modelID] {
		if x.Resolution != res || x.Status != "active" && x.Status != "canary" && (!retired || x.Status != "archived") {
			continue
		}
		if x.Material != "nv" {
			return false
		}
		found = true
	}
	return found
}

func (p *dispatchPlan) auditDispatchTariff(current *registrySnapshot, m ccModelSpec, skus []ccSKU, prices map[string]float64, factor float64) {
	if m.HybridTargetModel != "" {
		p.auditHybridWindows(0, m, skus, prices, factor)
		return
	}
	if len(m.ArchivedResolutions) > 0 {
		prices = maps.Clone(prices)
		maps.DeleteFunc(prices, func(k string, _ float64) bool { return m.archivedPrice(k) })
	}
	for k := range prices {
		res, suffix, hasSuffix := strings.Cut(k, ":")
		if !slices.Contains(m.Resolutions, res) || (hasSuffix && suffix != "base" && suffix != "step") {
			p.failDry("incomplete_tariff")
			return
		}
	}
	t := ccTariff{model: m.ID, spec: m, userPrices: prices, factor: factor}
	var check MediaPublishMarginCheck
	var deficit big.Rat
	for _, res := range m.Resolutions {
		if _, _, valid := validCCTierTariffKeys(prices, res); !valid {
			p.failDry("incomplete_tariff")
			continue
		}
		for _, video := range []bool{false, true} {
			if video && (m.MaxReferenceVideos == 0 || legacyNVOnlyTier(current, m.ID, res)) {
				continue
			}
			candidates := slices.DeleteFunc(slices.Clone(skus), func(s ccSKU) bool { return !s.matchesMaterial(res, video) })
			if len(candidates) == 0 {
				p.failDry("no_route:" + res)
				continue
			}
			slices.SortStableFunc(candidates, func(a, b ccSKU) int {
				if a.UpstreamUnit != b.UpstreamUnit {
					if a.UpstreamUnit == "second" {
						return -1
					}
					return 1
				}
				return cmp.Compare(a.UpstreamCost, b.UpstreamCost)
			})
			check.auditCCTier(t, m, res, video, candidates, true, &deficit)
			primary := candidates[0]
			cost := primary.costUnits(m.MinSeconds)
			for _, c := range candidates[1:] {
				if u := c.costUnits(m.MinSeconds); u > 0 && (cost <= 0 || u < cost) {
					primary, cost = c, u
				}
			}
			_, _, _, amt, units, ok := t.resolveUserCharge(res, m.MinSeconds, m.MinSeconds, video)
			if !ok || cost <= 0 {
				p.failDry("invalid_primary:" + res)
				continue
			}
			markup, _ := ccMarkupAndGrossMargin(cost, units)
			price := amt / factor
			up := float64(cost) / 1e8
			const target = 0.80
			if price+1e-9 < up*(1+target) {
				p.deny("below_target_markup")
			}
			checks, _ := p.Margin["primary_checks"].([]dispatchMap)
			p.Margin["primary_checks"] = append(checks, dispatchMap{"resolution": res, "has_video": video, "primary_sku": primary.ID, "user_price": price, "upstream_cost": up, "markup_rate": price/up - 1, "gross_margin": 1 - up/price, "min_factor_markup_rate": markup, "ok": meetsCCMarginFloor(cost, units, CCVideoMinMarkupFloor)})
			for _, ratio := range m.Ratios {
				for sec := m.MinSeconds; sec <= m.MaxSeconds; sec++ {
					_, _, _, charged, total, valid := t.resolveUserCharge(res, sec, m.MinSeconds, video)
					bestCost := dispatchBestCost(candidates, res, ratio, video, sec)
					if bestCost > 0 && charged/factor+1e-9 < float64(bestCost)/1e8*(1+target) {
						p.deny("below_target_markup")
					}
					if !valid || bestCost <= 0 || !meetsCCMarginFloor(bestCost, total, CCVideoMinMarkupFloor) {
						p.failDry(fmt.Sprintf("no_profitable_route:%s:%s:%d", res, ratio, sec))
						break
					}
				}
			}
		}
	}
	if check.Status == "blocker" {
		p.block("primary_margin_floor")
	}
	for _, w := range check.FallbackWindows {
		windows, _ := p.Margin["fallback_windows"].([]dispatchMap)
		p.Margin["fallback_windows"] = append(windows, dispatchMap{"resolution": w.Tier, "has_video": w.HasVideo, "sku": w.SKU, "rate": w.Rate, "min_profitable_seconds": w.MinProfitableSeconds, "max_profitable_seconds": w.MaxProfitableSeconds, "always_blocked": w.AlwaysBlocked})
	}
}

// Bound new specs by capabilities already exercised by a compiled family.
// A larger but protocol-compatible template must go through manual review.
func withinDispatchFamily(m ccModelSpec) bool {
	for _, seed := range compiledSeed.payload.Models {
		if seed.Family == m.Family && seed.ProtocolAdapter == m.ProtocolAdapter && seed.MaxSeconds >= m.MaxSeconds && m.MinSeconds >= seed.MinSeconds && subset(m.Resolutions, seed.Resolutions) && m.MaxReferenceImages <= seed.MaxReferenceImages && m.MaxReferenceVideos <= seed.MaxReferenceVideos && m.MaxReferenceAudios <= seed.MaxReferenceAudios && (!m.SupportsFrames || seed.SupportsFrames) && (!m.SupportsCombinedFramesAndReferences || seed.SupportsCombinedFramesAndReferences) {
			return true
		}
	}
	return false
}

func (s *MediaPublishService) dispatchAccounts(ctx context.Context, q dispatchDB, updates []dispatchUpdate) (map[int64][]VideoStudioCatalogueAccount, error) {
	ids := make([]int64, 0, len(updates))
	for _, u := range updates {
		ids = append(ids, u.Group)
	}
	repo, ok := s.accountRepo.(interface {
		DispatchCatalogueAccounts(context.Context, *sql.Tx, []int64) (map[int64][]VideoStudioCatalogueAccount, error)
	})
	if !ok {
		return nil, reject(503, "DISPATCH_UNAVAILABLE")
	}
	tx, _ := q.(*sql.Tx)
	return repo.DispatchCatalogueAccounts(ctx, tx, ids)
}

// Exercise the actual pricing, account-mapping and request encoder without a hold,
// upload or network request. Inspect all advertised canvases and durations.
func dispatchRouteOK(ctx context.Context, current, r *registrySnapshot, m ccModelSpec, g dispatchGroup, u dispatchUpdate, accounts []VideoStudioCatalogueAccount) bool {
	g = patchDispatchGroup(g, m, u)
	group := &Group{ID: g.ID, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, ModelAllowlist: g.Allow, ModelPricing: g.Cards}
	if !slices.Contains(g.Allow.Models, m.ID) || IsHiAPIVideoGroup(group) {
		return false
	}
	for _, id := range g.Allow.Models {
		if _, ok := r.models[id]; !ok && videoStudioModelFamily(id) == "" && !isToleratedUnknownVideoModel(id) {
			return false
		}
	}
	table := r.priceTable(group, m.ID, g.Factor, accounts, r.available(m.ID, true))
	for _, size := range r.studioModel(m.ID).Sizes {
		res, _ := m.canvas(size)
		for _, ref := range []bool{false, true} {
			if ref && (m.MaxReferenceVideos == 0 || legacyNVOnlyTier(current, m.ID, res)) {
				continue
			}
			for sec := m.MinSeconds; sec <= m.MaxSeconds; sec++ {
				plan, ok := table.resolve(size, sec, ref)
				if !ok {
					return false
				}
				if sec == m.MinSeconds && !ref {
					data, err := (CCVideoRequest{Model: m.ID, Prompt: "A still blue sky", Seconds: sec}).body(ctx, DurableVideoJob{CCPlan: plan}, nil, "")
					if err != nil || !json.Valid(data) {
						return false
					}
				}
			}
		}
	}
	return true
}

// Hybrid SKUs are optional supply, not public tiers. Each must have a real
// profitable window, but gaps in coverage still use the original provider.
func (p *dispatchPlan) auditHybridWindows(groupID int64, m ccModelSpec, skus []ccSKU, prices map[string]float64, factor float64) {
	for _, res := range m.Resolutions {
		price := prices[res]
		found := false
		for _, sku := range skus {
			if sku.Resolution != res || sku.Status != "active" && sku.Status != "canary" {
				continue
			}
			found = true
			first, last := 0, 0
			if finitePositiveVideoCost(price) && finitePositiveVideoCost(factor) {
				for sec := sku.MinSeconds; sec <= sku.MaxSeconds; sec++ {
					units, _ := ccAmount(price, sec, factor)
					if meetsCCMarginFloor(sku.costUnits(sec), units, CCVideoMinMarkupFloor) {
						if first == 0 {
							first = sec
						}
						last = sec
					}
				}
			}
			ok := last != 0
			if !ok {
				p.block("primary_margin_floor")
			}
			checks, _ := p.Margin["primary_checks"].([]dispatchMap)
			p.Margin["primary_checks"] = append(checks, dispatchMap{"group_id": groupID, "resolution": res, "primary_sku": sku.ID, "user_price": price, "upstream_unit": sku.UpstreamUnit, "upstream_cost": sku.UpstreamCost, "rate": factor, "ok": ok})
			windows, _ := p.Margin["fallback_windows"].([]dispatchMap)
			p.Margin["fallback_windows"] = append(windows, dispatchMap{"group_id": groupID, "resolution": res, "sku": sku.ID, "rate": factor, "min_profitable_seconds": first, "max_profitable_seconds": last, "always_blocked": !ok})
		}
		if !found {
			p.failDry("no_active_sku:" + res)
		}
	}
}
func (s *MediaPublishService) checkHybridRoutes(ctx context.Context, q dispatchDB, p *dispatchPlan, r *registrySnapshot, m ccModelSpec, groups map[int64]dispatchGroup, skus []ccSKU) error {
	for _, sku := range r.skus[m.ID] {
		if (sku.Status == "active" || sku.Status == "canary") && !slices.ContainsFunc(skus, func(live ccSKU) bool { return live.ID == sku.ID }) {
			p.failDry("missing_hybrid_sku:" + sku.ID)
		}
	}
	var targets []dispatchUpdate
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		g := groups[id]
		if !g.Managed || !g.Allow.Enabled || !slices.Contains(g.Allow.Models, m.HybridTargetModel) || m.Status == "canary" && !g.Canary {
			continue
		}
		targets = append(targets, dispatchUpdate{Group: id})
	}
	if len(targets) == 0 {
		p.failDry("no_managed_hybrid_group")
		return nil
	}
	accounts, err := s.dispatchAccounts(ctx, q, targets)
	if err != nil {
		return err
	}
	for i, u := range targets {
		g := groups[u.Group]
		if i == 0 || g.Factor < p.Factor {
			p.Factor = g.Factor
		}
		p.Revisions.Groups[g.key(m.ID)] = g.Revision
		group := &Group{ID: g.ID, ModelAllowlist: g.Allow, VideoModelPrices: g.HybridVideoPrices, DispatchCanary: g.Canary}
		table := r.priceTable(group, m.ID, g.Factor, accounts[g.ID], skus)
		p.auditHybridWindows(g.ID, m, skus, table.userPrices, g.Factor)
		for _, res := range m.Resolutions {
			if !slices.ContainsFunc(table.offers, func(o ccOffer) bool { return o.SKU.Resolution == res && len(o.Accounts) > 0 }) {
				p.failDry("account_route_unavailable:" + res)
			}
		}
	}
	return nil
}
