package videocc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type remediationAdjustments struct {
	KeepQuarantinedSKUs, AllowSpikeSKUs []string
	ArchiveResolutions                  []string
	DropIncompatibleAdditions           []string
	SetMaxReferenceVideos               *int
	SetMinSeconds                       *int
	SetMaxSeconds                       *int
	DisableSKUs                         []string
	FailureReason                       string
	Reasoning                           string
	AIModel                             string
	AIEffort                            string
}

type remediationModelSummary struct {
	ID                  string   `json:"id"`
	Family              string   `json:"family"`
	Status              string   `json:"status"`
	PricingMode         string   `json:"pricing_mode"`
	Label               string   `json:"label"`
	BestFor             string   `json:"best_for"`
	MinSeconds          int      `json:"min_seconds"`
	MaxSeconds          int      `json:"max_seconds"`
	DefaultSeconds      int      `json:"default_seconds"`
	MaxReferenceVideos  int      `json:"max_reference_videos"`
	Resolutions         []string `json:"resolutions"`
	ArchivedResolutions []string `json:"archived_resolutions,omitempty"`
}

type remediationSKUSummary struct {
	ID       string `json:"id"`
	Res      string `json:"resolution"`
	Unit     string `json:"unit"`
	Cost     string `json:"cost_cny"`
	Material string `json:"material"`
	Min      int    `json:"min_seconds"`
	Max      int    `json:"max_seconds"`
	Status   string `json:"status"`
}

type remediationObsSummary struct {
	ReenableSKU bool   `json:"reenable_sku,omitempty"`
	PriceSpike  bool   `json:"price_spike,omitempty"`
	SpikePct    string `json:"spike_pct,omitempty"`
	SKU         string `json:"sku"`
	Res         string `json:"resolution,omitempty"`
	IsNewSKU    bool   `json:"is_new_sku,omitempty"`
	ShrinkRes   string `json:"shrink_res,omitempty"`
	RestoreRes  string `json:"restore_res,omitempty"`
	Cost        string `json:"cost_cny,omitempty"`
	PrevCost    string `json:"prev_cost_cny,omitempty"`
	Unit        string `json:"unit,omitempty"`
	Material    string `json:"material,omitempty"`
	MinSeconds  int    `json:"min_seconds,omitempty"`
	MaxSeconds  int    `json:"max_seconds,omitempty"`
	Description string `json:"description,omitempty"`
	Issue       string `json:"issue,omitempty"`
}

type remediationGroupSummary struct {
	GroupID         int64        `json:"group_id"`
	Factor          string       `json:"min_effective_factor"`
	CardOwner       string       `json:"card_owner"`
	CardLocked      bool         `json:"card_locked"`
	CardHasBaseStep bool         `json:"card_has_base_step"`
	CurrentTierKeys map[string]N `json:"current_tiers"`
}

type remediationPeerSummary struct {
	ID          string                  `json:"id"`
	Status      string                  `json:"status"`
	Resolutions []string                `json:"resolutions"`
	MinSeconds  int                     `json:"min_seconds"`
	MaxSeconds  int                     `json:"max_seconds"`
	TierCosts   []remediationSKUSummary `json:"tier_costs"`
}

type remediationRequest struct {
	FamilyPeers     []remediationPeerSummary  `json:"family_peers"`
	Model           remediationModelSummary   `json:"model"`
	RegisteredSKUs  []remediationSKUSummary   `json:"registered_skus"`
	Observations    []remediationObsSummary   `json:"observations"`
	UnavailableSKUs []string                  `json:"unavailable_skus,omitempty"`
	NoVideoSKUs     []string                  `json:"no_video_skus,omitempty"`
	Groups          []remediationGroupSummary `json:"managed_groups"`
	FailureReason   string                    `json:"failure_reason"`
	Hints           []string                  `json:"hints,omitempty"`
}

type remediationResponse struct {
	Decision                  string   `json:"decision"`
	KeepQuarantinedSKUs       []string `json:"keep_quarantined_skus"`
	AllowSpikeSKUs            []string `json:"allow_spike_skus"`
	ArchiveResolutions        []string `json:"archive_resolutions"`
	DropIncompatibleAdditions []string `json:"drop_incompatible_additions"`
	SetMaxReferenceVideos     *int     `json:"set_max_reference_videos"`
	SetMinSeconds             *int     `json:"set_min_seconds"`
	SetMaxSeconds             *int     `json:"set_max_seconds"`
	DisableSKUs               []string `json:"disable_skus"`
	Reasoning                 string   `json:"reasoning"`
}

func (r remediationResponse) hasSpecOrSKUEdits() bool {
	return len(r.ArchiveResolutions) > 0 || len(r.DropIncompatibleAdditions) > 0 || len(r.DisableSKUs) > 0 ||
		r.SetMaxReferenceVideos != nil || r.SetMinSeconds != nil || r.SetMaxSeconds != nil
}

func (a Analyzer) adviseRemediation(ctx context.Context, req remediationRequest) (remediationResponse, error) {
	if a.Base == "" || a.Model == "" || a.HTTP == nil {
		return remediationResponse{}, errors.New("ai remediator disabled")
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"decision": map[string]any{
				"type": "string",
				"enum": []string{"remediate_spec", "adopt_manual_card", "defer_additions", "keep_quarantined", "escalate"},
			},
			"keep_quarantined_skus": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"allow_spike_skus":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"archive_resolutions": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"drop_incompatible_additions": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"set_max_reference_videos": map[string]any{
				"type": []string{"integer", "null"},
			},
			"set_min_seconds": map[string]any{
				"type": []string{"integer", "null"},
			},
			"set_max_seconds": map[string]any{
				"type": []string{"integer", "null"},
			},
			"disable_skus": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"reasoning": map[string]any{"type": "string"},
		},
		"required": []string{
			"keep_quarantined_skus", "allow_spike_skus",
			"decision",
			"archive_resolutions",
			"drop_incompatible_additions",
			"set_max_reference_videos",
			"set_min_seconds",
			"set_max_seconds",
			"disable_skus",
			"reasoning",
		},
		"additionalProperties": false,
	}

	sysPrompt := strings.Join([]string{
		"You are the autonomous incident remediation strategist for an AI video model dispatch center.",
		"An upstream SKU change triggered a policy blocker or main-site route/margin refusal.",
		"Analyze ONLY the structured JSON facts provided and choose the safest, most commercially sensible L2 remediation action for human one-click approval.",
		"",
		"Hard invariants (all deterministically enforced after your response):",
		"1. NEVER expand capabilities: set_max_reference_videos must be in [0, current]; set_min_seconds >= current; set_max_seconds <= current.",
		"2. NEVER archive every resolution: at least 1 active resolution must remain.",
		"3. You may ONLY put a resolution in archive_resolutions if either (a) all of its live SKUs are absent upstream (unavailable_skus / shrink_res), OR (b) the model keeps max_reference_videos > 0 and all live SKUs on that tier lost reference-video support (nv / no_video_skus).",
		"4. drop_incompatible_additions may ONLY contain new SKUs (is_new_sku=true); never drop existing registered SKUs.",
		"5. Any manual price card (card_owner='manual') cannot have its prices edited directly, and if card_has_base_step=true, changing min_seconds is also forbidden while manual. Use decision='adopt_manual_card' first when a manual card blocks necessary repricing or min_seconds adjustment (unless card_locked=true).",
		"",
		"Strategic playbook:",
		"- For every price_spike (>=50%), compare family_peers, current alternatives, materials and billing units. If a legacy tier is no longer competitive (e.g. 2.5 vs cheaper flagship 2.6), choose keep_quarantined listing ALL spike/restore SKUs in keep_quarantined_skus with no other edits. Never swallow routine changes: for mixed batches use remediate_spec with keep_quarantined_skus instead.",
		"- For a commercially valuable flagship or essential tier at its new sustained cost, choose remediate_spec with allow_spike_skus for deterministic repricing and human L2 approval. Assign every spike exactly once to keep or allow; only spikes can be allowed, only spikes or archived returns can be held. Return [] for unused arrays.",
		"- For archive returns narrowing 4-30s to 5-30s and reenable_sku per-second savings, weigh losing 4s against restoring 1080p/4k and cheaper routing. Prefer remediate_spec with set_min_seconds=5 if justified, adopt_manual_card first for blocking manual base+step. Otherwise hold unwanted archive returns until facts change.",
		"- Upstream per-second SKU raised min_seconds (e.g. 4-45s -> 10-45s) causing short clips to lose money on per-request fallback: if no manual card has card_has_base_step=true, prefer decision='remediate_spec' with set_min_seconds=10 so all durations run profitably on per-second SKUs without raising user prices. Otherwise adopt_manual_card first.",
		"- Model is portrait/no-video oriented (primary per-second SKUs are all nv / 0视频, only a legacy per-request SKU was 'all' causing short-clip margin failure): prefer decision='remediate_spec' with set_max_reference_videos=0 to keep all tiers healthy at current retail prices.",
		"- Upstream simultaneously removed some tiers (e.g. 1080p/4k unavailable) AND downgraded another tier (e.g. 480p) to 0视频(nv) while a core tier (e.g. 720p) keeps 10视频(all): ALWAYS archive the unavailable tiers; for the nv tier, decide whether to (a) archive the nv tier too so the model preserves reference-video capability, OR (b) set_max_reference_videos=0 so the cheap nv tier stays online. Explain the tradeoff clearly.",
		"- Upstream added new tier SKUs whose duration range is narrower than the current model (e.g. model is 4-30s 720p, new 480p SKUs are 5-30s): if manual card has card_has_base_step=true and you want to onboard the new tier at 5-30s, pick decision='adopt_manual_card'; if keeping 4s on existing tiers is more valuable than onboarding ANY of the new SKUs in this batch, pick decision='defer_additions' and list ALL new SKU IDs in drop_incompatible_additions (to skip only a subset while keeping others, use decision='remediate_spec' + drop_incompatible_additions); if card allows min_seconds narrowing, pick decision='remediate_spec' with set_min_seconds=5.",
		"- If the failure is genuinely unfixable via spec/card remediation (e.g. missing upstream account credentials/permissions, all tiers missing, or locked manual card), choose decision='escalate' and explain concrete operator steps.",
		"",
		"Keep reasoning concise in Simplified Chinese (<= 160 chars), stating root cause, chosen action, and business impact.",
	}, "\n")

	remCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	content, err := a.callStructured(remCtx, "cc_video_remediation_plan", schema, sysPrompt, string(plugin.JSON(req)))
	if err != nil {
		return remediationResponse{}, err
	}
	return parseRemediationJSON(content)
}

func rejectDuplicateJSONKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch d {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			kTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := kTok.(string)
			if !ok {
				return errors.New("expected string object key")
			}
			if seen[key] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = true
			if err := rejectDuplicateJSONKeys(dec); err != nil {
				return err
			}
		}
		_, err := dec.Token() // consume '}'
		return err
	case '[':
		for dec.More() {
			if err := rejectDuplicateJSONKeys(dec); err != nil {
				return err
			}
		}
		_, err := dec.Token() // consume ']'
		return err
	default:
		return fmt.Errorf("unexpected delimiter %q", d)
	}
}

func dedupeStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func parseRemediationJSON(content string) (remediationResponse, error) {
	cleaned := strings.TrimSpace(stripCodeFence(content))
	if cleaned == "" || cleaned[0] != '{' {
		return remediationResponse{}, errors.New("invalid remediation JSON: expected object")
	}
	dec := json.NewDecoder(strings.NewReader(cleaned))
	if err := rejectDuplicateJSONKeys(dec); err != nil {
		return remediationResponse{}, fmt.Errorf("invalid remediation JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return remediationResponse{}, errors.New("invalid remediation JSON: trailing tokens")
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal([]byte(cleaned), &rawMap); err != nil {
		return remediationResponse{}, fmt.Errorf("invalid remediation JSON: %w", err)
	}
	required := []string{
		"keep_quarantined_skus", "allow_spike_skus",
		"decision",
		"archive_resolutions",
		"drop_incompatible_additions",
		"set_max_reference_videos",
		"set_min_seconds",
		"set_max_seconds",
		"disable_skus",
		"reasoning",
	}
	if len(rawMap) != len(required) {
		return remediationResponse{}, fmt.Errorf("invalid remediation JSON: expected %d fields, got %d", len(required), len(rawMap))
	}
	for _, k := range required {
		if _, ok := rawMap[k]; !ok {
			return remediationResponse{}, fmt.Errorf("invalid remediation JSON: missing required field %q", k)
		}
	}
	for _, arrKey := range []string{"archive_resolutions", "drop_incompatible_additions", "disable_skus", "keep_quarantined_skus", "allow_spike_skus"} {
		val := strings.TrimSpace(string(rawMap[arrKey]))
		if val == "null" || !strings.HasPrefix(val, "[") {
			return remediationResponse{}, fmt.Errorf("invalid remediation JSON: field %q must be an array", arrKey)
		}
		var elems []json.RawMessage
		if err := json.Unmarshal(rawMap[arrKey], &elems); err != nil {
			return remediationResponse{}, fmt.Errorf("invalid remediation JSON: field %q invalid array: %w", arrKey, err)
		}
		for idx, el := range elems {
			trimmed := strings.TrimSpace(string(el))
			if len(trimmed) == 0 || trimmed[0] != '"' {
				return remediationResponse{}, fmt.Errorf("invalid remediation JSON: field %q[%d] must be a string", arrKey, idx)
			}
		}
	}
	for _, intKey := range []string{"set_max_reference_videos", "set_min_seconds", "set_max_seconds"} {
		val := strings.TrimSpace(string(rawMap[intKey]))
		if val == "null" {
			continue
		}
		if _, err := strconv.Atoi(val); err != nil {
			return remediationResponse{}, fmt.Errorf("invalid remediation JSON: field %q must be an integer or null", intKey)
		}
	}
	var out remediationResponse
	if err := plugin.Strict([]byte(cleaned), &out); err != nil {
		return remediationResponse{}, fmt.Errorf("invalid remediation JSON: %w", err)
	}
	out.Decision = strings.TrimSpace(out.Decision)
	out.Reasoning = strings.TrimSpace(out.Reasoning)
	out.ArchiveResolutions = dedupeStrings(out.ArchiveResolutions)
	out.DropIncompatibleAdditions = dedupeStrings(out.DropIncompatibleAdditions)
	out.DisableSKUs = dedupeStrings(out.DisableSKUs)
	for _, ids := range [][]string{out.KeepQuarantinedSKUs, out.AllowSpikeSKUs} {
		if len(ids) != len(dedupeStrings(ids)) {
			return remediationResponse{}, errors.New("invalid remediation JSON: duplicate or empty arbitration SKU")
		}
	}
	if out.Decision != "remediate_spec" && (len(out.AllowSpikeSKUs) > 0 || out.Decision != "keep_quarantined" && len(out.KeepQuarantinedSKUs) > 0) {
		return remediationResponse{}, errors.New("invalid remediation JSON: unexpected arbitration edits")
	}
	if out.Reasoning == "" {
		return remediationResponse{}, errors.New("invalid remediation JSON: reasoning must be non-empty")
	}
	switch out.Decision {
	case "remediate_spec":
		return out, nil
	case "adopt_manual_card", "escalate", "keep_quarantined":
		if out.hasSpecOrSKUEdits() {
			return remediationResponse{}, fmt.Errorf("invalid remediation JSON: decision %q must not carry spec/SKU edits", out.Decision)
		}
		return out, nil
	case "defer_additions":
		if len(out.ArchiveResolutions) > 0 || len(out.DisableSKUs) > 0 ||
			out.SetMaxReferenceVideos != nil || out.SetMinSeconds != nil || out.SetMaxSeconds != nil {
			return remediationResponse{}, errors.New("invalid remediation JSON: decision \"defer_additions\" must not carry spec/archive/disable edits")
		}
		return out, nil
	default:
		return remediationResponse{}, fmt.Errorf("invalid remediation JSON: unsupported decision %q", out.Decision)
	}
}

func specPricedResolutions(m Spec) []string {
	out := slices.Clone(m.Res)
	for r := range m.ArchivedResolutions {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}

func buildRemediationRequest(obs []plugin.Observation, b baseline, failure string, reg Registry) remediationRequest {
	m := b.Model
	archived := make([]string, 0, len(m.ArchivedResolutions))
	for r := range m.ArchivedResolutions {
		archived = append(archived, r)
	}
	slices.Sort(archived)
	req := remediationRequest{
		Model: remediationModelSummary{
			ID:                  m.ID,
			Family:              m.Family,
			Status:              m.Status,
			PricingMode:         m.Mode,
			Label:               m.Label,
			BestFor:             m.Best,
			MinSeconds:          m.Min,
			MaxSeconds:          m.Max,
			DefaultSeconds:      m.Default,
			MaxReferenceVideos:  m.Videos,
			Resolutions:         m.Res,
			ArchivedResolutions: archived,
		},
		FailureReason: failure,
	}
	summarize := func(s SKU) remediationSKUSummary {
		return remediationSKUSummary{
			ID: s.ID, Res: s.Res, Unit: s.Unit, Cost: string(s.Cost),
			Material: s.Material, Min: s.Min, Max: s.Max, Status: s.Status,
		}
	}
	for _, s := range b.SKUs {
		req.RegisteredSKUs = append(req.RegisteredSKUs, summarize(s))
	}
	req.FamilyPeers = []remediationPeerSummary{}
	for _, peer := range reg.Models {
		if peer.ID == m.ID || peer.Family != m.Family || peer.Status != "active" && peer.Status != "canary" {
			continue
		}
		x := remediationPeerSummary{ID: peer.ID, Status: peer.Status, Resolutions: peer.Res, MinSeconds: peer.Min, MaxSeconds: peer.Max}
		for _, s := range reg.SKUs {
			if s.Model == peer.ID && live(s) && slices.Contains(peer.Res, s.Res) {
				x.TierCosts = append(x.TierCosts, summarize(s))
			}
		}
		req.FamilyPeers = append(req.FamilyPeers, x)
	}
	if len(obs) > 0 {
		req.UnavailableSKUs = slices.Clone(obs[0].Unavailable)
		req.NoVideoSKUs = slices.Clone(obs[0].NoVideo)
	}
	hasNewIncompatible := false
	for _, o := range obs {
		row := remediationObsSummary{
			ReenableSKU: o.ReenableSKU, PriceSpike: o.PriceSpike,
			SKU:        o.SKU,
			IsNewSKU:   !o.NewModel && o.ShrinkRes == "" && o.RestoreRes == "" && len(o.Previous) == 0,
			ShrinkRes:  o.ShrinkRes,
			RestoreRes: o.RestoreRes,
			Issue:      o.Issue,
		}
		if len(o.Costs) > 0 {
			row.Cost = string(o.Costs[0])
		}
		if len(o.Previous) > 0 {
			row.PrevCost = string(o.Previous[0])
		}
		var d detail
		if json.Unmarshal(o.Detail, &d) == nil {
			row.Res = d.SKU.Res
			row.Unit = d.SKU.Unit
			row.Material = d.SKU.Material
			row.MinSeconds = d.SKU.Min
			row.MaxSeconds = d.SKU.Max
			row.Description = d.Description
			if row.IsNewSKU && (d.SKU.Min > m.Min || (d.SKU.Max > 0 && d.SKU.Max < m.Max)) {
				hasNewIncompatible = true
			}
		}
		if o.PriceSpike && len(o.Costs) == 1 && len(o.Previous) == 1 && plugin.Positive(o.Previous[0]) {
			diff := rat(o.Costs[0])
			diff.Sub(diff, rat(o.Previous[0]))
			row.SpikePct = mul(diff.Quo(diff, rat(o.Previous[0])), rat("100")).FloatString(1) + "%"
			req.Hints = append(req.Hints, fmt.Sprintf("%s 暴涨 ≥50%%（%s），请对照同族主力仲裁。", o.SKU, row.SpikePct))
		}
		if o.ReenableSKU {
			req.Hints = append(req.Hints, fmt.Sprintf("disabled 通道 %s 回归，%d–%d 秒。", o.SKU, row.MinSeconds, row.MaxSeconds))
		}
		if o.RestoreRes != "" {
			for _, old := range b.SKUs {
				if old.ID == o.SKU {
					req.Hints = append(req.Hints, fmt.Sprintf("归档恢复 %s：%d–%d 秒 → %d–%d 秒。", o.SKU, old.Min, old.Max, row.MinSeconds, row.MaxSeconds))
					break
				}
			}
		}
		req.Observations = append(req.Observations, row)
	}
	now := time.Now()
	hasManual := false
	hasManualBaseStep := false
	for _, g := range b.Groups {
		if !appliesTo(g, m, false) || len(g.Cards) != 1 {
			continue
		}
		c := g.Cards[0]
		locked := c.Lock != nil && now.Before(*c.Lock)
		tmap := tiers(c)
		hasBS := false
		for _, r := range specPricedResolutions(m) {
			if priceAt(tmap, m, r).HasRamp() {
				hasBS = true
				break
			}
		}
		if c.Owner != "dispatch" && !locked {
			hasManual = true
			if hasBS {
				hasManualBaseStep = true
			}
		}
		req.Groups = append(req.Groups, remediationGroupSummary{
			GroupID:         g.ID,
			Factor:          string(g.Factor),
			CardOwner:       c.Owner,
			CardLocked:      locked,
			CardHasBaseStep: hasBS,
			CurrentTierKeys: tmap,
		})
	}
	if hasManual {
		if hasManualBaseStep {
			req.Hints = append(req.Hints, "存在未锁定的人工价卡且含 base/step 阶梯键：直接改价或修改 min_seconds 会被主站拒绝，需先 adopt_manual_card 或保持原 min_seconds。")
		} else {
			req.Hints = append(req.Hints, "存在未锁定的人工价卡（纯按秒无 base/step）：允许不改价直接修改 min_seconds/max_reference_videos/归档档位；如需改价则需先 adopt_manual_card。")
		}
	}
	if hasNewIncompatible {
		req.Hints = append(req.Hints, "本轮包含时长范围窄于当前模型的新增 SKU。")
	}
	if len(req.UnavailableSKUs) > 0 {
		for _, r := range m.Res {
			if tierHasArchiveEvidence(b, m, obs, r) && !slices.ContainsFunc(obs, func(o plugin.Observation) bool { return o.ShrinkRes == r }) {
				req.Hints = append(req.Hints, fmt.Sprintf("档位 %s 具备可归档证据（上游通道消失或全部失去参考视频能力）。", r))
			}
		}
	}
	return req
}

var mentionedGroupRe = regexp.MustCompile(`(?i)(?:分组\s*#|group\s*#|group_id\s*[=:]\s*)(\d+)`)

// implicatedManualGroups identifies the exact managed manual-card groups
// implicated by the current failure (never blindly adopting unrelated healthy
// manual groups on generic keywords or when another group is locked).
// minSecondsShift must only be true when a concrete MinSeconds change is
// objectively required or requested (which Core rejects on manual base/step cards).
func (v *Plugin) implicatedManualGroups(obs []plugin.Observation, b baseline, failure string, minSecondsShift bool) (targets []Group, blockedByLock bool) {
	m := b.Model
	now := time.Now()
	floor := v.Rules.Floor()

	// Build a live SKU snapshot reflecting current observations so we can
	// objectively tell which manual cards breach the floor.
	livePayload := Payload{Model: m}
	obsBySKU := map[string]detail{}
	for _, o := range obs {
		var d detail
		if json.Unmarshal(o.Detail, &d) == nil && d.SKU.ID != "" {
			obsBySKU[o.SKU] = d
		}
	}
	var unavail, noVid []string
	if len(obs) > 0 {
		unavail = obs[0].Unavailable
		noVid = obs[0].NoVideo
	}
	for _, s := range b.SKUs {
		if !live(s) || slices.Contains(unavail, s.ID) {
			continue
		}
		if d, ok := obsBySKU[s.ID]; ok {
			if plugin.Positive(d.SKU.Cost) {
				s.Cost = d.SKU.Cost
			}
			if d.SKU.Material != "" {
				s.Material = d.SKU.Material
			}
			if d.SKU.Min > 0 && d.SKU.Max >= d.SKU.Min {
				s.Min, s.Max = d.SKU.Min, d.SKU.Max
			}
		}
		if slices.Contains(noVid, s.ID) {
			s.Material = "nv"
		}
		livePayload.SKUs = append(livePayload.SKUs, s)
	}

	explicit := map[int64]bool{}
	for _, match := range mentionedGroupRe.FindAllStringSubmatch(failure, -1) {
		if id, err := strconv.ParseInt(match[1], 10, 64); err == nil && id > 0 {
			explicit[id] = true
		}
	}
	pricedRes := specPricedResolutions(m)
	var explicitManual, objectiveManual []Group
	for _, g := range b.Groups {
		if !g.Managed || !appliesTo(g, m, false) || len(g.Cards) != 1 {
			continue
		}
		c := g.Cards[0]
		if c.Owner == "dispatch" || c.Currency != "CNY" {
			continue
		}
		if explicit[g.ID] {
			explicitManual = append(explicitManual, g)
		}
		tmap := tiers(c)
		breach := false
		for _, r := range m.Res {
			pr := priceAt(tmap, m, r)
			tp := tierPayload(livePayload, r, b)
			if !pr.Valid() || (analyzeTierSupply(tp, r).AnyFull && !coverageAt(tp, r, pr, g.Factor, floor)) {
				breach = true
				break
			}
		}
		hasRamp := false
		for _, r := range pricedRes {
			if priceAt(tmap, m, r).HasRamp() {
				hasRamp = true
				break
			}
		}
		if breach || (minSecondsShift && hasRamp) {
			objectiveManual = append(objectiveManual, g)
		}
	}

	// Never fall back to adopting manual groups on generic error keywords
	// (e.g. floor/MANUAL_OWNED_CARD/时长 without explicit group ID, objective floor
	// breach, or concrete MinSeconds shift affecting a base/step manual card).
	chosen := explicitManual
	if len(chosen) == 0 {
		chosen = objectiveManual
	}
	if len(chosen) == 0 {
		return nil, false
	}
	for _, g := range chosen {
		c := g.Cards[0]
		if c.Lock != nil && now.Before(*c.Lock) {
			return nil, true
		}
		if c.Hash == "" {
			return nil, false
		}
	}
	return chosen, false
}

// observationsRequireMinSecondsShift reports objectively whether the current
// observations contain a tier whose live/incoming SKUs cannot cover b.Model.Min
// (all having Min > b.Model.Min), meaning onboarding/repairing requires raising
// MinSeconds.
func observationsRequireMinSecondsShift(obs []plugin.Observation, b baseline) bool {
	if b.Model.Min <= 0 {
		return false
	}
	byRes := map[string][]SKU{}
	var unavail []string
	if len(obs) > 0 {
		unavail = obs[0].Unavailable
	}
	obsDetail := map[string]detail{}
	returning := map[string]bool{}
	for _, o := range obs {
		returning[o.SKU] = o.ReenableSKU || o.RestoreRes != ""
		var d detail
		if json.Unmarshal(o.Detail, &d) == nil && d.SKU.ID != "" {
			obsDetail[o.SKU] = d
		}
	}
	seen := map[string]bool{}
	for _, s := range b.SKUs {
		if !live(s) && !returning[s.ID] || slices.Contains(unavail, s.ID) {
			continue
		}
		if d, ok := obsDetail[s.ID]; ok && d.SKU.Min > 0 {
			s.Min = d.SKU.Min
		}
		byRes[s.Res] = append(byRes[s.Res], s)
		seen[s.ID] = true
	}
	for _, o := range obs {
		if seen[o.SKU] || slices.Contains(unavail, o.SKU) {
			continue
		}
		if d, ok := obsDetail[o.SKU]; ok && d.SKU.Res != "" && d.SKU.Min > 0 {
			byRes[d.SKU.Res] = append(byRes[d.SKU.Res], d.SKU)
		}
	}
	for _, list := range byRes {
		if len(list) == 0 {
			continue
		}
		allAboveMin := true
		for _, s := range list {
			if s.Min <= b.Model.Min {
				allAboveMin = false
				break
			}
		}
		if allAboveMin {
			return true
		}
	}
	return false
}

func (v *Plugin) adoptManualCardProposal(obs []plugin.Observation, b baseline, failure, reasoning, model, effort string, minSecondsShift bool) (plugin.Proposal, bool) {
	m := b.Model
	if m.ID == "" || (m.Status != "active" && m.Status != "canary") {
		return plugin.Proposal{}, false
	}
	chosen, blockedByLock := v.implicatedManualGroups(obs, b, failure, minSecondsShift)
	if blockedByLock || len(chosen) == 0 {
		return plugin.Proposal{}, false
	}
	var updates []Update
	var groupIDs []int64
	for _, g := range chosen {
		c := g.Cards[0]
		rev := c.CardRevision
		updates = append(updates, Update{
			CardRevision: &rev,
			CardHash:     c.Hash,
			ID:           g.ID,
			Allow:        "keep",
			Revision:     g.revisionFor(m.ID),
			Tiers:        map[string]N{},
			Owner:        "dispatch",
		})
		groupIDs = append(groupIDs, g.ID)
	}
	if len(updates) == 0 {
		return plugin.Proposal{}, false
	}
	payload := Payload{Model: m, Dry: true, Updates: updates}
	aiTag := formatAITag(model, effort)
	notes := []string{
		fmt.Sprintf("**托管变更**：分组 `%v` 的人工价卡由 `manual` 转为 `dispatch` 托管（**本次不修改任何售价和成本**）", groupIDs),
		"**原阻断原因**：" + compactOneLine(failure, 160),
	}
	if reasoning != "" {
		notes = append(notes, fmt.Sprintf("**AI 决策（%s）**：%s", aiTag, compactOneLine(reasoning, 180)))
	}
	notes = append(notes, "**后续执行**：批准托管后，下一轮调度将自动执行所需的规格调整或保底调价并发起确认")
	view := &plugin.CardView{Notes: notes}
	if len(groupIDs) == 1 {
		view.GroupNote = fmt.Sprintf("分组 #%d", groupIDs[0])
	}
	diffText := fmt.Sprintf("分组 %v 价卡归属：manual → dispatch（保留全部原售价不变）。\nAI 决策（%s）：%s", groupIDs, aiTag, reasoning)
	p := plugin.Proposal{
		Domain:       v.Domain(),
		Action:       "adopt_manual_card",
		Kind:         "价卡托管",
		Risk:         plugin.L2,
		Mode:         "l2",
		Remediated:   true,
		Observations: obs,
		Video:        plugin.JSON(payload),
		Before:       plugin.JSON(b),
		Diff:         diffText,
		View:         view,
		Summary:      heading + diffText,
	}
	p.StructureHash, p.CostHash = digests(b.SKUs)
	if m.Family == "happywan" || m.Adapter == "cc_happywan_v1" || m.Images > 30 {
		p.Required = max(p.Required, 5)
	}
	return p, true
}

func formatAITag(model, effort string) string {
	if model == "" {
		return "AI"
	}
	if effort != "" && effort != "none" {
		return model + "/" + effort
	}
	return model
}

func compactOneLine(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

func (v *Plugin) remediateInternal(ctx context.Context, list []plugin.Observation, reg Registry, b baseline, c mainclient.Capabilities, failure string) (p plugin.Proposal, ok bool, deferred bool, aiNote string) {
	if b.Model.HybridTargetModel != "" || len(list) == 0 || b.Model.ID == "" || list[0].NewModel || list[0].Missing || list[0].CleanupKey != "" {
		return plugin.Proposal{}, false, false, ""
	}
	// Never let AI filter, defer, or transform batches containing any raw L3
	// observation (including model-level L3 propagated from unstabilized sibling SKUs).
	if slices.ContainsFunc(list, func(o plugin.Observation) bool { return o.Risk >= plugin.L3 || o.ModelHasRawL3 }) {
		return plugin.Proposal{}, false, false, ""
	}
	if v.AI.Base == "" || v.AI.Model == "" || v.AI.HTTP == nil {
		return plugin.Proposal{}, false, false, ""
	}
	req := buildRemediationRequest(list, b, failure, reg)
	resp, err := v.AI.adviseRemediation(ctx, req)
	aiTag := formatAITag(v.AI.Model, v.AI.ReasoningEffort)
	if err != nil {
		return plugin.Proposal{}, false, false, fmt.Sprintf("AI 自愈未返回合法方案（%s）：%s", aiTag, compactOneLine(err.Error(), 120))
	}
	reasonText := compactOneLine(resp.Reasoning, 180)

	if resp.Decision == "keep_quarantined" || resp.Decision == "remediate_spec" {
		if err := validateArbitration(list, resp.KeepQuarantinedSKUs, resp.AllowSpikeSKUs); err != nil {
			return plugin.Proposal{}, false, false, err.Error()
		}
		allHeld := !slices.ContainsFunc(list, func(o plugin.Observation) bool {
			return !slices.Contains(resp.KeepQuarantinedSKUs, o.SKU)
		})
		if resp.Decision == "keep_quarantined" && !allHeld {
			return plugin.Proposal{}, false, false, "AI 不得以整批隔离忽略其他变更。"
		}
		if allHeld {
			if resp.Decision == "remediate_spec" && resp.hasSpecOrSKUEdits() {
				return plugin.Proposal{}, false, false, "AI 全量隔离时不得同时修改规格或 SKU。"
			}
			return plugin.Proposal{Domain: v.Domain(), Observations: list, Reason: reasonText, Remediated: true, Deferred: true, HoldUntilChange: true, QuarantinedSKUs: slices.Clone(resp.KeepQuarantinedSKUs)}, false, true, reasonText
		}
	}
	switch resp.Decision {
	case "escalate":
		if reasonText != "" {
			return plugin.Proposal{}, false, false, fmt.Sprintf("AI 诊断（%s）：%s", aiTag, reasonText)
		}
		return plugin.Proposal{}, false, false, ""

	case "adopt_manual_card":
		needMinShift := observationsRequireMinSecondsShift(list, b)
		prop, built := v.adoptManualCardProposal(list, b, failure, reasonText, v.AI.Model, v.AI.ReasoningEffort, needMinShift)
		if !built {
			return plugin.Proposal{}, false, false, fmt.Sprintf("AI 建议先托管人工价卡（%s），但未找到存在明确阻断证据的未锁定人工价卡。", reasonText)
		}
		return prop, true, false, ""

	case "defer_additions":
		// Strict guardrail: deferring is ONLY permitted when EVERY observation in this
		// intent is a non-L3 brand-new SKU addition AND AI explicitly named ALL of those
		// new SKUs in drop_incompatible_additions (so partial deferrals cannot silently
		// suppress unrelated healthy additions for 24h).
		allNew := map[string]bool{}
		for _, o := range list {
			if o.Risk >= plugin.L3 || o.NewModel || o.ShrinkRes != "" || o.RestoreRes != "" || o.Missing || len(o.Previous) > 0 {
				return plugin.Proposal{}, false, false, fmt.Sprintf("AI 建议暂缓新增通道，但本轮包含存量或 L3 变更无法忽略（%s）。", reasonText)
			}
			allNew[o.SKU] = true
		}
		if len(resp.DropIncompatibleAdditions) == 0 {
			return plugin.Proposal{}, false, false, fmt.Sprintf("AI 建议暂缓新增通道但未指定目标 SKU（%s）。", reasonText)
		}
		matched := map[string]bool{}
		for _, id := range resp.DropIncompatibleAdditions {
			if !allNew[id] {
				return plugin.Proposal{}, false, false, fmt.Sprintf("AI 暂缓列表包含非本轮新增 SKU %s（%s）。", id, reasonText)
			}
			matched[id] = true
		}
		if len(matched) != len(allNew) {
			return plugin.Proposal{}, false, false, fmt.Sprintf("AI 仅指定暂缓部分新增通道（%d/%d），请改用 remediate_spec 局部剔除而非整批暂缓（%s）。", len(matched), len(allNew), reasonText)
		}
		return plugin.Proposal{Domain: v.Domain(), Observations: list, Reason: reasonText, Remediated: true, Deferred: true}, false, true, reasonText

	case "remediate_spec":
		adj := &remediationAdjustments{
			KeepQuarantinedSKUs: resp.KeepQuarantinedSKUs, AllowSpikeSKUs: resp.AllowSpikeSKUs,
			ArchiveResolutions:        resp.ArchiveResolutions,
			DropIncompatibleAdditions: resp.DropIncompatibleAdditions,
			SetMaxReferenceVideos:     resp.SetMaxReferenceVideos,
			SetMinSeconds:             resp.SetMinSeconds,
			SetMaxSeconds:             resp.SetMaxSeconds,
			DisableSKUs:               resp.DisableSKUs,
			FailureReason:             failure,
			Reasoning:                 reasonText,
			AIModel:                   v.AI.Model,
			AIEffort:                  v.AI.ReasoningEffort,
		}
		prop, filtered, cerr := v.compileRemediated(ctx, list, reg.Models, b, c, adj)
		if cerr != nil {
			// If remediation requires modifying a manual price card (e.g. repricing or
			// narrowing min_seconds with base+step), automatically fall back to proposing
			// adopt_manual_card so the next cycle can finish remediation cleanly.
			if strings.Contains(cerr.Error(), "人工价卡") || strings.Contains(cerr.Error(), "MANUAL_OWNED_CARD") {
				minShift := adj.SetMinSeconds != nil && *adj.SetMinSeconds != b.Model.Min
				if adopt, built := v.adoptManualCardProposal(list, b, failure+"；"+cerr.Error(), reasonText+"（因分组存在人工价卡，须先审批转为调度托管）", v.AI.Model, v.AI.ReasoningEffort, minShift); built {
					return adopt, true, false, ""
				}
			}
			return plugin.Proposal{}, false, false, fmt.Sprintf("AI 方案（%s：%s）未通过安全护栏校验：%s", aiTag, reasonText, cerr.Error())
		}
		var z Payload
		if json.Unmarshal(prop.Video, &z) == nil {
			if uerr := upstreamCoverage(z, b, filtered); uerr != nil {
				return plugin.Proposal{}, false, false, fmt.Sprintf("AI 方案（%s：%s）未通过通道覆盖校验：%s", aiTag, reasonText, uerr.Error())
			}
		}
		// Retain held observations as verification evidence, never as compiler inputs.
		for _, o := range list {
			if slices.Contains(prop.QuarantinedSKUs, o.SKU) {
				prop.Observations = append(prop.Observations, o)
			}
		}
		return prop, true, false, ""
	default:
		return plugin.Proposal{}, false, false, ""
	}
}

func validateArbitration(list []plugin.Observation, keep, allow []string) error {
	for _, id := range keep {
		if !slices.ContainsFunc(list, func(o plugin.Observation) bool { return o.SKU == id && (o.PriceSpike || o.RestoreRes != "") }) {
			return policyReason("AI 试图隔离非暴涨、非归档恢复通道 %s。", id)
		}
	}
	for _, id := range allow {
		if !slices.ContainsFunc(list, func(o plugin.Observation) bool { return o.SKU == id && o.PriceSpike }) {
			return policyReason("AI 试图放行非暴涨通道 %s。", id)
		}
	}
	for _, o := range list {
		if o.PriceSpike && slices.Contains(keep, o.SKU) == slices.Contains(allow, o.SKU) {
			return policyReason("暴涨通道 %s 必须且只能指定一种仲裁结果。", o.SKU)
		}
	}
	return nil
}

func (v *Plugin) compileRemediated(ctx context.Context, list []plugin.Observation, models []Spec, b baseline, c mainclient.Capabilities, adj *remediationAdjustments) (plugin.Proposal, []plugin.Observation, error) {
	m := b.Model
	if m.ID == "" {
		return plugin.Proposal{}, nil, policyReason("仅允许对已注册模型执行 AI 自愈调整。")
	}
	// 1. Validate drop_incompatible_additions (only new SKU additions may be dropped).
	dropSet := map[string]bool{}
	for _, id := range adj.DropIncompatibleAdditions {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		idx := slices.IndexFunc(list, func(o plugin.Observation) bool { return o.SKU == id })
		if idx < 0 || list[idx].NewModel || list[idx].ShrinkRes != "" || list[idx].RestoreRes != "" || len(list[idx].Previous) > 0 {
			return plugin.Proposal{}, nil, policyReason("AI 试图剔除非新增 SKU %s。", id)
		}
		dropSet[id] = true
	}
	filtered := make([]plugin.Observation, 0, len(list))
	for _, o := range list {
		if !dropSet[o.SKU] && !slices.Contains(adj.KeepQuarantinedSKUs, o.SKU) {
			filtered = append(filtered, o)
		}
	}
	if len(filtered) == 0 {
		return plugin.Proposal{}, nil, policyReason("剔除不兼容新增通道后无剩余变更。")
	}

	// 2. Validate capability shrink bounds (strictly non-expanding).
	nextVideos := m.Videos
	if adj.SetMaxReferenceVideos != nil {
		nv := *adj.SetMaxReferenceVideos
		if nv < 0 || nv > m.Videos {
			return plugin.Proposal{}, nil, policyReason("AI 建议的视频参考上限 %d 超出安全收缩范围 [0, %d]。", nv, m.Videos)
		}
		nextVideos = nv
	}
	nextMin, nextMax := m.Min, m.Max
	if adj.SetMinSeconds != nil {
		if *adj.SetMinSeconds < m.Min || *adj.SetMinSeconds > m.Max {
			return plugin.Proposal{}, nil, policyReason("AI 建议的最短时长 %d 超出安全收缩范围 [%d, %d]。", *adj.SetMinSeconds, m.Min, m.Max)
		}
		nextMin = *adj.SetMinSeconds
	}
	if adj.SetMaxSeconds != nil {
		if *adj.SetMaxSeconds > m.Max || *adj.SetMaxSeconds < nextMin {
			return plugin.Proposal{}, nil, policyReason("AI 建议的最长时长 %d 超出安全收缩范围 [%d, %d]。", *adj.SetMaxSeconds, nextMin, m.Max)
		}
		nextMax = *adj.SetMaxSeconds
	}
	// 3. Validate archive_resolutions (must keep >=1 resolution, each backed by objective evidence).
	probeModel := m
	probeModel.Videos = nextVideos
	extraArchive := []string{}
	for _, r := range adj.ArchiveResolutions {
		r = strings.TrimSpace(r)
		if r == "" || slices.Contains(extraArchive, r) {
			continue
		}
		if !slices.Contains(m.Res, r) {
			return plugin.Proposal{}, nil, policyReason("AI 建议归档不存在的档位 %s。", r)
		}
		if !tierHasArchiveEvidence(b, probeModel, filtered, r) {
			return plugin.Proposal{}, nil, policyReason("AI 建议归档的 %s 档位仍有健康可用通道，护栏已拒绝。", r)
		}
		extraArchive = append(extraArchive, r)
	}
	// Include any ShrinkRes already present in observations when checking remaining resolutions.
	allRemoved := slices.Clone(extraArchive)
	for _, o := range filtered {
		if o.ShrinkRes != "" && !slices.Contains(allRemoved, o.ShrinkRes) {
			allRemoved = append(allRemoved, o.ShrinkRes)
		}
	}
	remaining := 0
	for _, r := range m.Res {
		if !slices.Contains(allRemoved, r) {
			remaining++
		}
	}
	if remaining == 0 {
		return plugin.Proposal{}, nil, policyReason("AI 方案试图归档全部在售档位，请走整模型下架流程。")
	}
	// Core's compileRegistry checks s.MinSeconds >= m.MinSeconds && s.MaxSeconds <= m.MaxSeconds
	// even on archived SKUs, while validateTierLifecycle forbids mutating archived SKU fields.
	if nextMin != m.Min || nextMax != m.Max {
		for _, s := range b.SKUs {
			if slices.ContainsFunc(filtered, func(o plugin.Observation) bool { return o.RestoreRes == s.Res }) {
				continue
			}
			if (s.Status == "archived" || slices.Contains(allRemoved, s.Res)) && (s.Min < nextMin || s.Max > nextMax) {
				return plugin.Proposal{}, nil, policyReason("存在归档 SKU %s（%d–%d 秒），无法直接收缩模型时长至 %d–%d 秒。", s.ID, s.Min, s.Max, nextMin, nextMax)
			}
		}
	}

	// 4. Validate disable_skus: only live registered SKUs on remaining tiers with
	// objective anomaly evidence (unavailable upstream, duration window unable to
	// cover [nextMin, nextMax], or nv-degraded while model requires videos), and
	// disabling them must leave at least one healthy live SKU on the tier.
	disableSet := map[string]bool{}
	cleanDisable := make([]string, 0, len(adj.DisableSKUs))
	for _, id := range adj.DisableSKUs {
		id = strings.TrimSpace(id)
		if id == "" || disableSet[id] {
			continue
		}
		idx := slices.IndexFunc(b.SKUs, func(x SKU) bool { return x.ID == id && live(x) })
		if idx < 0 {
			return plugin.Proposal{}, nil, policyReason("AI 试图停用非活跃或不存在的 SKU %s。", id)
		}
		target := b.SKUs[idx]
		if slices.Contains(allRemoved, target.Res) {
			return plugin.Proposal{}, nil, policyReason("AI 试图停用已归档档位 %s 的 SKU %s。", target.Res, id)
		}
		var unavail, noVid []string
		if len(filtered) > 0 {
			unavail = filtered[0].Unavailable
			noVid = filtered[0].NoVideo
		}
		obsMin, obsMax, obsMat := target.Min, target.Max, target.Material
		for _, o := range filtered {
			if o.SKU == id {
				var d detail
				if json.Unmarshal(o.Detail, &d) == nil {
					if d.SKU.Min > 0 && d.SKU.Max >= d.SKU.Min {
						obsMin, obsMax = d.SKU.Min, d.SKU.Max
					}
					if d.SKU.Material != "" {
						obsMat = d.SKU.Material
					}
				}
			}
		}
		if slices.Contains(noVid, id) {
			obsMat = "nv"
		}
		isUnavailable := slices.Contains(unavail, id)
		// Require strict directional degradation relative to the registered baseline:
		//  - duration regression: live min increased (obsMin > target.Min) or live max
		//    decreased (obsMax < target.Max), AND the narrowed bound fails to cover [nextMin, nextMax].
		//    Never treat duration improvements (e.g. 6-30s -> 5-35s) as degradation.
		//  - material regression: baseline was `all` and live upstream dropped reference-video support to `nv`
		// Never allow disabling a healthy baseline `nv` or baseline/improved partial-duration channel.
		durDegraded := (obsMin > 0 && obsMin > target.Min && obsMin > nextMin) || (obsMax > 0 && target.Max > 0 && obsMax < target.Max && obsMax < nextMax)
		nvDegraded := nextVideos > 0 && target.Material == "all" && obsMat == "nv"
		if !isUnavailable && !durDegraded && !nvDegraded {
			return plugin.Proposal{}, nil, policyReason("AI 试图停用无退化异常证据的健康通道 %s，护栏已拒绝。", id)
		}
		disableSet[id] = true
		cleanDisable = append(cleanDisable, id)
	}
	for id := range disableSet {
		idx := slices.IndexFunc(b.SKUs, func(x SKU) bool { return x.ID == id })
		res := b.SKUs[idx].Res
		var unavail []string
		if len(filtered) > 0 {
			unavail = filtered[0].Unavailable
		}
		hasRemaining := slices.ContainsFunc(b.SKUs, func(x SKU) bool {
			return x.Model == m.ID && x.Res == res && live(x) && !disableSet[x.ID] && !slices.Contains(unavail, x.ID)
		})
		if !hasRemaining {
			return plugin.Proposal{}, nil, policyReason("停用通道 %s 后 %s 档位将无可用健康通道，护栏已拒绝。", id, res)
		}
	}

	// 5. Reject manual-card base+step MinSeconds shifts early (including archived
	// resolutions, matching Core's old.pricedSpec().Resolutions) so caller can
	// route to adopt_manual_card.
	if nextMin != m.Min {
		pricedRes := specPricedResolutions(m)
		for _, g := range b.Groups {
			if !appliesTo(g, m, false) || len(g.Cards) != 1 || g.Cards[0].Owner == "dispatch" {
				continue
			}
			tmap := tiers(g.Cards[0])
			for _, r := range pricedRes {
				if priceAt(tmap, m, r).HasRamp() {
					return plugin.Proposal{}, nil, policyReason("分组 #%d 的人工价卡包含 base/step 阶梯键，调整最短时长前须先完成价卡托管。", g.ID)
				}
			}
		}
	}

	// Must actually change something compared to plain compile.
	if len(adj.KeepQuarantinedSKUs)+len(adj.AllowSpikeSKUs) == 0 && len(extraArchive) == 0 && len(dropSet) == 0 && nextVideos == m.Videos && nextMin == m.Min && nextMax == m.Max && len(cleanDisable) == 0 {
		return plugin.Proposal{}, nil, policyReason("AI 未给出任何实质调整动作。")
	}

	cleanAdj := *adj
	cleanAdj.ArchiveResolutions = extraArchive
	cleanAdj.DisableSKUs = cleanDisable
	p, err := v.compileWith(ctx, filtered, models, b, c, &cleanAdj)
	if err == nil && len(adj.KeepQuarantinedSKUs)+len(adj.AllowSpikeSKUs) > 0 {
		// A sibling's tier restore must not reactivate a held channel. Conversely,
		// never clear a spike if compilation deferred the cost or disabled the SKU.
		var z Payload
		if json.Unmarshal(p.Video, &z) != nil {
			return plugin.Proposal{}, nil, policyReason("仲裁结果缺少可核验方案。")
		}
		for _, x := range z.SKUs {
			if slices.Contains(adj.KeepQuarantinedSKUs, x.ID) && !slices.ContainsFunc(b.SKUs, func(s SKU) bool { return s.ID == x.ID && slices.Equal(plugin.JSON(s), plugin.JSON(x)) }) {
				return plugin.Proposal{}, nil, policyReason("隔离通道 %s 不得随其他变更修改。", x.ID)
			}
			if slices.Contains(adj.AllowSpikeSKUs, x.ID) && (!live(x) || !slices.ContainsFunc(filtered, func(o plugin.Observation) bool {
				return o.SKU == x.ID && len(o.Costs) == 1 && rat(x.Cost).Cmp(rat(o.Costs[0])) == 0
			})) {
				return plugin.Proposal{}, nil, policyReason("暴涨通道 %s 未按新成本恢复。", x.ID)
			}
		}
	}
	return p, filtered, err
}

// Remediate implements plugin.Remediator for post-Plan main-site refusals (e.g.
// account_route_unavailable, no_profitable_route, primary_margin_floor, MANUAL_OWNED_CARD).
func (v *Plugin) Remediate(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog, prev plugin.Proposal, failure string) (plugin.Proposal, bool, error) {
	if prev.Remediated || len(obs) == 0 || obs[0].Model == wanID || obs[0].NewModel || obs[0].Missing || obs[0].CleanupKey != "" {
		return plugin.Proposal{}, false, nil
	}
	if slices.ContainsFunc(obs, func(o plugin.Observation) bool { return o.Risk >= plugin.L3 || o.ModelHasRawL3 }) {
		return plugin.Proposal{}, false, nil
	}
	if v.AI.Base == "" || v.AI.Model == "" || v.AI.HTTP == nil {
		return plugin.Proposal{}, false, nil
	}
	var reg Registry
	var groups []Group
	if json.Unmarshal(c.Registry, &reg) != nil || json.Unmarshal(c.Groups, &groups) != nil {
		return plugin.Proposal{}, false, nil
	}
	slices.SortFunc(groups, func(a, b Group) int { return int(a.ID - b.ID) })
	base := modelBase(reg, groups, obs[0].Model)
	if base.Model.ID == "" {
		return plugin.Proposal{}, false, nil
	}
	caps, err := v.Main.GetCapabilities(ctx)
	if err != nil {
		return plugin.Proposal{}, false, err
	}
	prop, ok, deferred, aiNote := v.remediateInternal(ctx, obs, reg, base, caps, failure)
	if deferred {
		return prop, true, nil
	}
	if !ok {
		return plugin.Proposal{Reason: aiNote}, false, nil
	}
	prop.Before = plugin.JSON(base)
	prop.Remediated = true
	if base.Model.Family == "happywan" || base.Model.Adapter == "cc_happywan_v1" || base.Model.Images > 30 {
		prop.Required = max(prop.Required, 5)
	}
	return prop, true, nil
}
