package videocc

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

var noVideo = regexp.MustCompile(`(?:^|[^\d])0\s*视频`)

type offer struct {
	Name             string   `json:"model_name"`
	Price            float64  `json:"model_price"`
	Groups           []string `json:"enable_groups"`
	Description      string   `json:"description"`
	Unit             string   `json:"upstream_unit"`
	Billing          string   `json:"billing_granularity"`
	PerSecondBilling *bool    `json:"per_second_billing,omitempty"`
	cost             N
	material         string
}

func (o offer) perSecondUnit() string {
	if o.PerSecondBilling == nil {
		return ""
	}
	if *o.PerSecondBilling {
		return "second"
	}
	return "request"
}

// Match NormalizeCCOffer: decimalize the shortest round-trip representation
// of each JSON float before multiplication, not the float product.
func normalizeOffer(row offer, ratio float64) (offer, bool) {
	if row.Price <= 0 || ratio <= 0 || !slices.Contains(row.Groups, "default") {
		return row, false
	}
	decimal := func(f float64) *big.Rat {
		r, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'f', -1, 64))
		return r
	}
	amount := mul(decimal(row.Price), decimal(ratio)).FloatString(6)
	n, e := strconv.ParseFloat(amount, 64)
	if e != nil || n <= 0 {
		return row, false
	}
	row.cost = N(strconv.FormatFloat(n, 'f', -1, 64))
	row.material = "all"
	if noVideo.MatchString(row.Description) {
		row.material = "nv"
	}
	return row, true
}

const wanID = "wan-3.0"
const wanTarget = "wan/wan3.0-video"

var wanShort = regexp.MustCompile(`^w3-(?:p-)?c[0-9]+$`)
var wanNamed = regexp.MustCompile(`^(?:cc-)?wan3(?:\.0)?(?:-t)?-(480|720|1080)p?$`)
var wanResolution = regexp.MustCompile(`(?i)\b(480|720|1080)p\b`)

func discover(id string, row offer) SKU {
	if wanShort.MatchString(id) || wanNamed.MatchString(id) {
		x := SKU{ID: id, Model: wanID, Status: "canary", Ratios: []string{}}
		if named := wanNamed.FindStringSubmatch(id); named != nil {
			x.Res = named[1] + "p"
		} else {
			found := wanResolution.FindAllStringSubmatch(row.Description, -1)
			if len(found) != 1 {
				return x
			}
			x.Res = found[0][1] + "p"
			ranges := skuRangeSecondsRE.FindAllStringSubmatch(row.Description, -1)
			if len(ranges) != 1 {
				return x
			}
			lo, _ := strconv.Atoi(ranges[0][1])
			hi, _ := strconv.Atoi(ranges[0][2])
			if lo < 1 || hi < lo {
				return x
			}
		}
		var ok bool
		x.Min, x.Max, ok = parseSKUDurationBounds(row.Description, 5, 30)
		if !ok {
			return x
		}
		for _, u := range []string{row.Unit, strings.TrimPrefix(row.Billing, "per_"), row.perSecondUnit()} {
			if u == "" {
				continue
			}
			if u != "second" && u != "request" || x.Unit != "" && x.Unit != u {
				x.Unit = ""
				return x
			}
			x.Unit = u
		}
		if row.Billing != "" && row.Billing != "per_"+x.Unit || strings.Contains(id, "-t-") && x.Unit != "request" || x.Unit == "request" && (strings.Contains(row.Description, "按秒") || strings.Contains(row.Description, "/秒")) || x.Unit == "second" && (strings.Contains(row.Description, "按次") || strings.Contains(row.Description, "/次")) {
			x.Unit = ""
		}
		return x
	}

	parts := suffix.FindStringSubmatch(id)
	if len(parts) == 0 {
		return SKU{}
	}
	res := parts[1] + "p"
	if res == "2160p" || res == "4kp" {
		res = "4k"
	}
	stem := suffix.ReplaceAllString(id, "")
	fixed := strings.HasSuffix(stem, "-t")
	stem = strings.TrimSuffix(stem, "-t")
	model := strings.Replace(stem, "cc-sd", "seedance-", 1)
	if model == "seedance-2" || strings.HasPrefix(model, "seedance-2-") {
		model = "seedance-2.0" + strings.TrimPrefix(model, "seedance-2")
	}
	if strings.HasPrefix(stem, "cc-kling") {
		model = "kling-" + strings.TrimPrefix(strings.TrimPrefix(stem, "cc-kling"), "-")
	}
	if stem == "happywan" || stem == "cc-happywan" || strings.HasPrefix(stem, "happywan-") || strings.HasPrefix(stem, "cc-happywan-") {
		rest := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(stem, "cc-"), "happywan"), "-")
		switch {
		case rest == "":
			model = "happywan-1.0"
		case rest[0] >= '0' && rest[0] <= '9':
			model = "happywan-" + rest
		default:
			model = "happywan-1.0-" + rest
		}
	}
	psUnit := row.perSecondUnit()
	descReq := strings.Contains(row.Description, "按次") || strings.Contains(row.Description, "/次")
	descSec := strings.Contains(row.Description, "按秒") || strings.Contains(row.Description, "/秒")
	unit := strings.ToLower(strings.TrimSpace(row.Unit))
	if unit != "" && unit != "second" && unit != "request" {
		unit = ""
	}
	billingUnit := ""
	if b := strings.ToLower(strings.TrimSpace(row.Billing)); b != "" {
		switch b {
		case "per_second":
			billingUnit = "second"
		case "per_request":
			billingUnit = "request"
		default:
			return SKU{ID: id, Model: model, Res: res, Unit: "", Status: "canary", Ratios: []string{}}
		}
	}
	if row.Unit != "" && unit == "" {
		return SKU{ID: id, Model: model, Res: res, Unit: "", Status: "canary", Ratios: []string{}}
	}
	if unit == "" {
		unit = billingUnit
	}
	if unit == "" {
		unit = psUnit
	}
	isHappyWan := strings.HasPrefix(model, "happywan-")
	if unit == "" && !isHappyWan {
		// HappyWan intentionally NEVER guesses billing unit from -t suffix or description;
		// it requires explicit structured unit evidence (per_second_billing / upstream_unit / billing_granularity).
		switch {
		case descReq && descSec || (fixed && descSec):
			unit = ""
		case fixed || model == "seedance-2.0" || strings.HasPrefix(model, "seedance-2.0-") || descReq:
			unit = "request"
		case descSec:
			unit = "second"
		case strings.HasPrefix(model, "kling-") && variant(model) == "":
			unit = "second"
		case strings.HasPrefix(model, "seedance-") && (variant(model) == "" || variant(model) == "flash" || variant(model) == "portrait"):
			unit = "second"
		case (strings.HasPrefix(model, "seedance-") || strings.HasPrefix(model, "kling-")) && plugin.Positive(row.cost) && rat(row.cost).Cmp(rat("1")) < 0:
			// Non-fixed (-t) Seedance/Kling SKUs priced under ¥1 (e.g. ¥0.30) are unmistakably per-second.
			unit = "second"
		}
	}
	if billingUnit != "" && billingUnit != unit || psUnit != "" && psUnit != unit || fixed && unit != "request" || (unit == "request" && descSec) || (unit == "second" && descReq) {
		unit = ""
	}
	return SKU{ID: id, Model: model, Res: res, Unit: unit, Status: "canary", Ratios: []string{}}
}

func (v *Plugin) Normalize(s plugin.UpstreamSnapshot) ([]plugin.Observation, error) {
	var feed struct {
		Success    bool
		GroupRatio json.RawMessage `json:"group_ratio"`
		Data       []json.RawMessage
	}
	var reg Registry
	var groups []Group
	if len(s.Catalog.Groups) > 0 && json.Unmarshal(s.Catalog.Groups, &groups) != nil {
		return nil, errors.New("视频分组数据无效")
	}
	slices.SortFunc(groups, func(a, b Group) int { return int(a.ID - b.ID) })
	if s.Catalog.CatalogState != "" && s.Catalog.CatalogState != "fresh" || json.Unmarshal(s.Raw, &feed) != nil || !feed.Success || len(feed.Data) == 0 || json.Unmarshal(s.Catalog.Registry, &reg) != nil {
		return nil, errors.New("无有效视频目录")
	}
	ratio := 1.0
	if trimmedGR := strings.TrimSpace(string(feed.GroupRatio)); trimmedGR != "" {
		var groupRatios map[string]json.RawMessage
		if trimmedGR == "null" || json.Unmarshal(feed.GroupRatio, &groupRatios) != nil {
			return nil, errors.New("默认采购倍率无效")
		}
		if rawDefault, ok := groupRatios["default"]; ok {
			trimmedDef := strings.TrimSpace(string(rawDefault))
			var parsed float64
			if trimmedDef == "" || trimmedDef == "null" || json.Unmarshal(rawDefault, &parsed) != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
				return nil, errors.New("默认采购倍率无效")
			}
			ratio = parsed
		}
		for grp, rawVal := range groupRatios {
			if grp == "default" {
				continue
			}
			var ignored float64
			if json.Unmarshal(rawVal, &ignored) != nil {
				return nil, errors.New("无有效视频目录")
			}
		}
	}
	owners := map[string][]SKU{}
	models := map[string]Spec{}
	for _, m := range reg.Models {
		models[m.ID] = m
	}
	for _, x := range reg.SKUs {
		owners[x.ID] = append(owners[x.ID], x)
	}
	names := v.Names
	if names == nil {
		names = Names
	}
	physical := map[string]offer{}
	descriptions := map[string][]string{}
	conflicts := map[string]bool{}
	conflictIssue := map[string]string{}
	present := map[string]bool{}
	presentTier := map[string]bool{}
	presentSecTier := map[string]bool{}
	presentReqTier := map[string]bool{}
	for _, rawMsg := range feed.Data {
		var raw offer
		if err := json.Unmarshal(rawMsg, &raw); err != nil {
			var head struct {
				Name string `json:"model_name"`
			}
			if json.Unmarshal(rawMsg, &head) == nil {
				id := strings.TrimSpace(head.Name)
				if id != "" && (len(owners[id]) > 0 || (len(id) <= 128 && names.MatchString(id))) {
					conflicts[id] = true
					conflictIssue[id] = fmt.Sprintf("SKU %s 在上游目录中存在非法字段类型，已阻断自动处理。", id)
					if _, exists := physical[id]; !exists {
						physical[id] = offer{Name: id}
					}
				}
			}
			continue
		}
		id := strings.TrimSpace(raw.Name)
		if id == "" || len(owners[id]) == 0 && (len(id) > 128 || !names.MatchString(id)) {
			continue
		}
		r, ok := normalizeOffer(raw, ratio)
		if !ok {
			continue
		}
		descriptions[id] = append(descriptions[id], r.Description)
		if prev, exists := physical[id]; exists && prev.cost != "" {
			if prev.cost != r.cost || prev.material != r.material || prev.Unit != r.Unit || prev.Billing != r.Billing || prev.perSecondUnit() != r.perSecondUnit() {
				conflicts[id] = true
				conflictIssue[id] = fmt.Sprintf("SKU %s 在上游目录中出现重复报价或字段冲突，已阻断自动处理。", id)
			}
			if string(plugin.JSON(prev)) < string(plugin.JSON(r)) {
				continue
			}
		}
		physical[id] = r
	}
	mergedDescriptions := map[string][]string{}
	for id, row := range physical {
		descList := uniqueNonEmptyDescriptions(descriptions[id])
		mergedDescriptions[id] = descList
		row.Description = mergeSKUDescriptions(descList)
		physical[id] = row
	}
	// Tier-level aggregation for archived resolutions: when a model requires
	// reference videos and an archived tier historically carried at least one
	// archived `all` SKU, the entire archived tier (including sibling `nv` SKUs)
	// must stay quietly archived until at least one archived SKU on that tier
	// regains `all` support upstream.
	archivedTierRequiresAll := map[string]bool{}
	archivedTierHasLiveAll := map[string]bool{}
	for _, x := range reg.SKUs {
		m, exists := models[x.Model]
		if !exists || m.Videos <= 0 {
			continue
		}
		at, retired := m.ArchivedResolutions[x.Res]
		if !retired || x.Status != "archived" || x.ArchivedAt == nil || !x.ArchivedAt.Equal(at) {
			continue
		}
		tierKey := x.Model + ":" + x.Res
		if x.Material == "all" {
			archivedTierRequiresAll[tierKey] = true
		}
		if row, ok := physical[x.ID]; ok && !conflicts[x.ID] && row.material == "all" {
			archivedTierHasLiveAll[tierKey] = true
		}
	}
	rawL3Issue := map[string]string{}
	var out []plugin.Observation
	for _, id := range slices.Sorted(maps.Keys(physical)) {
		row := physical[id]
		list, known := owners[id]
		if !known {
			list = []SKU{discover(id, row)}
		}
		for _, x := range list {
			if x.ID == "" {
				continue
			}
			m, exists := models[x.Model]
			if exists && m.Status != "active" && m.Status != "canary" && m.Status != "delisted" {
				continue
			}
			present[x.Model] = true // Conflict is not evidence of absence.
			tierKey := x.Model + ":" + x.Res
			presentTier[tierKey] = true
			if x.Unit == "second" {
				presentSecTier[tierKey] = true
			} else if x.Unit == "request" {
				presentReqTier[tierKey] = true
			}
			at, retired := m.ArchivedResolutions[x.Res]
			reenable := !retired && m.Status != "delisted" && x.Status == "disabled"
			restoreTier := retired && x.Status == "archived" && x.ArchivedAt != nil && x.ArchivedAt.Equal(at)
			if restoreTier && archivedTierRequiresAll[tierKey] && !archivedTierHasLiveAll[tierKey] {
				// Keep the entire archived tier (including sibling `nv` SKUs) quietly
				// archived until `all` capability actually returns on this tier.
				continue
			}
			if conflicts[id] {
				// Record model-level raw L3 conflict without emitting a phantom row
				// or marking the SKU as ordinarily Unavailable.
				if m.Status != "delisted" && (!retired || restoreTier) && (reenable || restoreTier || x.Status == "active" || x.Status == "canary") {
					if _, has := rawL3Issue[x.Model]; !has {
						issue := conflictIssue[id]
						if issue == "" {
							issue = fmt.Sprintf("%s 档位 SKU %s 在上游目录存在重复报价或字段冲突，已阻断。", x.Res, id)
						}
						rawL3Issue[x.Model] = issue
					}
				}
				continue
			}
			if m.Status == "delisted" && (!known || retired) || retired && !restoreTier || !restoreTier && !reenable && x.Status != "active" && x.Status != "canary" {
				continue
			}
			o := plugin.Observation{Model: x.Model, SKU: id, Tier: tierKey, NewModel: !exists, Risk: plugin.L1, Costs: []N{row.cost}, Restore: m.Status == "delisted"}
			o.Internal = exists && slices.Contains(m.Res, x.Res) && m.Mode == "per_second" && x.Unit == "request"
			material := row.material
			psUnit := row.perSecondUnit()
			if known && exists && m.Videos == 0 && (x.Material == "all" || x.Material == "nv") && (row.Unit == "" || row.Unit == x.Unit) && (row.Billing == "" || row.Billing == "per_"+x.Unit) && (psUnit == "" || psUnit == x.Unit) {
				material = x.Material
			}
			skuMin, skuMax, durationOK := x.Min, x.Max, true
			if exists && m.Min > 0 && m.Max >= m.Min {
				parsedMin, parsedMax, ok := parseMergedSKUDurationBounds(mergedDescriptions[id], m.Min, m.Max)
				durationOK = ok
				if ok {
					if known {
						if parsedMin != m.Min || parsedMax != m.Max {
							skuMin, skuMax = parsedMin, parsedMax
						} else if x.Min == 0 || x.Max == 0 {
							skuMin, skuMax = m.Min, m.Max
						}
					} else {
						skuMin, skuMax = parsedMin, parsedMax
					}
				}
			}
			if known {
				o.Previous = []N{x.Cost}
				o.Structural = x.Material != "" && x.Material != material || !durationOK || (skuMin > 0 && skuMax >= skuMin && (skuMin != x.Min || skuMax != x.Max))
				o.Repair = m.Status != "delisted" && needsRepair(m)
				if reenable {
					o.ReenableSKU, o.Structural, o.Risk = true, true, plugin.L2
				}
				if restoreTier {
					o.RestoreRes, o.Structural, o.Risk = x.Res, true, plugin.L2
					if !durationOK {
						o.Risk = plugin.L3
						o.Issue = fmt.Sprintf("归档通道时长限制与模型区间（%d–%d 秒）无交集，需人工核实。", m.Min, m.Max)
					}
				}
			}
			if !durationOK && o.Risk < plugin.L3 {
				o.Risk = plugin.L3
				o.Issue = fmt.Sprintf("%s 档位 SKU %s 的上游时长限制与模型区间（%d–%d 秒）无有效交集，需人工核实。", x.Res, id, m.Min, m.Max)
			}
			x.Cost, x.Material, x.Min, x.Max = row.cost, material, skuMin, skuMax
			family, _, _ := strings.Cut(x.Model, "-")
			if exists {
				family = m.Family
			}
			descReq := strings.Contains(row.Description, "按次") || strings.Contains(row.Description, "/次")
			descSec := strings.Contains(row.Description, "按秒") || strings.Contains(row.Description, "/秒")
			missingStructuredUnit := known && (family == "happywan" || family == "wan") && row.Unit == "" && row.Billing == "" && psUnit == ""
			descUnitConflict := known && ((x.Unit == "request" && descSec) || (x.Unit == "second" && descReq))
			if unfamiliar(row.Description) || !known && x.Unit != "second" && x.Unit != "request" || missingStructuredUnit || descUnitConflict || known && (row.Unit != "" && x.Unit != row.Unit || row.Billing != "" && row.Billing != "per_"+x.Unit || psUnit != "" && x.Unit != psUnit) {
				o.Risk = plugin.L3
				o.Issue = fmt.Sprintf("%s 档位 SKU %s 未标明按秒还是按次或字段冲突（单价 %s，上游 %q / %q），请核实。", x.Res, id, money(row.cost), short(row.Unit), short(row.Billing))
				if missingStructuredUnit {
					label := "HappyWan"
					if family == "wan" {
						label = "万相"
					}
					o.Issue = fmt.Sprintf("%s 档位 %s SKU %s 缺少结构化计费单位字段（per_second_billing / upstream_unit / billing_granularity），已阻断。", x.Res, label, id)
				}
				if unfamiliar(row.Description) {
					o.Issue = fmt.Sprintf("%s 档位 SKU %s 出现未支持的参数或素材角色，请核对协议。", x.Res, id)
				}
			}
			if family == "wan" && (wanShort.MatchString(id) || wanNamed.MatchString(id)) {
				evidence := discover(id, row)
				if evidence.Res == "" || evidence.Res != x.Res || evidence.Unit == "" || evidence.Unit != x.Unit {
					o.Risk = plugin.L3
					o.Issue = fmt.Sprintf("万相 SKU %s 缺少唯一分辨率、时长范围或结构化计费单位，或证据冲突，已阻断。", id)
				}
			}
			o.Detail = plugin.JSON(detail{SKU: x, Description: row.Description, Descriptions: mergedDescriptions[id], Family: family})
			x.Cost = ""
			// A sibling approval may change the registered spec or tariff without
			// changing this offer. Reset stability, but not its quarantine decision.
			if known {
				rawMin, rawMax, rawDurOK := parseMergedSKUDurationBounds(mergedDescriptions[id], 1, 120)
				o.Capability = "cap2:" + plugin.Hash(plugin.JSON([]any{x.Res, row.material, x.Unit, row.Unit, row.Billing, psUnit, rawMin, rawMax, rawDurOK, unfamiliar(row.Description), descSec, descReq}))
			} else {
				o.Capability = plugin.Hash(plugin.JSON([]any{mergedDescriptions[id], row.material, row.Unit, row.Billing, psUnit}))
			}
			o.Policy = plugin.Hash(plugin.JSON([]any{x, m}))
			out = append(out, o)
		}
	}
	// Detect per-second tier degradation to per-request-only (e.g. cc-sd2.5-720 delisted leaving only cc-sd2.5-t-720),
	// floor violations, or severe hybrid-overprice distortion on dispatch-managed cards.
	if len(out) > 0 {
		degradedTier := map[string]bool{}
		for _, id := range slices.Sorted(maps.Keys(models)) {
			m := models[id]
			if m.Status != "active" && m.Status != "canary" {
				continue
			}
			for _, res := range m.Res {
				tierKey := id + ":" + res
				if presentSecTier[tierKey] || !presentReqTier[tierKey] {
					continue
				}
				hadActiveSec := slices.ContainsFunc(reg.SKUs, func(x SKU) bool {
					return x.Model == id && x.Res == res && x.Unit == "second" && (x.Status == "active" || x.Status == "canary") && !conflicts[x.ID]
				})
				if hadActiveSec {
					degradedTier[tierKey] = true
				}
			}
		}
		// Check whether any dispatch-managed active tier violates the 30% floor or has severe hybrid overpricing (> overpriceRequest).
		needsRepriceTier := map[string]bool{}
		floor := v.Rules.Floor()
		for _, id := range slices.Sorted(maps.Keys(models)) {
			m := models[id]
			if m.Status != "active" && m.Status != "canary" {
				continue
			}
			base := modelBase(reg, groups, id)
			// Build live SKU snapshot for this model using current upstream offers.
			livePayload := Payload{Model: m}
			for _, x := range base.SKUs {
				if !live(x) {
					continue
				}
				row, ok := physical[x.ID]
				if !ok || conflicts[x.ID] {
					continue
				}
				x.Cost = row.cost
				if m.Videos > 0 && row.material == "nv" {
					x.Material = "nv"
				}
				parsedMin, parsedMax, durationOK := parseMergedSKUDurationBounds(mergedDescriptions[x.ID], m.Min, m.Max)
				if !durationOK {
					continue
				}
				if parsedMin != m.Min || parsedMax != m.Max {
					x.Min, x.Max = parsedMin, parsedMax
				}
				livePayload.SKUs = append(livePayload.SKUs, x)
			}
			if len(livePayload.SKUs) == 0 {
				continue
			}
			for _, g := range base.Groups {
				if !appliesTo(g, m, false) || len(g.Cards) != 1 {
					continue
				}
				card := g.Cards[0]
				if card.Lock != nil && time.Now().Before(*card.Lock) {
					continue
				}
				tmap := tiers(card)
				orderedRes := tierOrder(nil, m.Res)
				for idx, res := range orderedRes {
					tierKey := id + ":" + res
					curPrice := priceAt(tmap, m, res)
					tp := tierPayload(livePayload, res, base)
					if !curPrice.Valid() || !coverageAt(tp, res, curPrice, g.Factor, floor) {
						needsRepriceTier[tierKey] = true
						continue
					}
					if card.Owner == "dispatch" && isTierOverpriced(tp, res, curPrice, v.Rules) {
						// Do not re-trigger overprice on a higher tier held above an
						// adjacent lower tier (e.g. post ladder_lift) when dropping to
						// its deterministic target would re-introduce ladder inversion.
						if idx > 0 {
							lowPrice := priceAt(tmap, m, orderedRes[idx-1])
							if lowPrice.Valid() && !priceNotBelow(lowPrice, curPrice, m) {
								if target, err := deterministicTierTarget(v.Rules, tp, res, g.Factor); err == nil {
									target = recoveryTarget(m, curPrice, target)
									if priceNotBelow(lowPrice, target, m) {
										continue
									}
								}
							}
						}
						needsRepriceTier[tierKey] = true
					}
				}
			}
		}
		for i := range out {
			tierKey := out[i].Tier
			if degradedTier[tierKey] {
				out[i].Internal = false
				out[i].Structural = true
				out[i].Risk = max(out[i].Risk, plugin.L2)
				out[i].Policy = plugin.Hash(plugin.JSON([]any{out[i].Policy, "per_second_degraded"}))
			} else if needsRepriceTier[tierKey] && !out[i].NewModel && !out[i].Restore && out[i].RestoreRes == "" {
				out[i].Internal = false
				out[i].Structural = true
				out[i].Risk = max(out[i].Risk, plugin.L2)
				out[i].Policy = plugin.Hash(plugin.JSON([]any{out[i].Policy, "tariff_reprice_needed", v.Rules.Floor(), v.Rules.OverpriceRequest()}))
			}
		}
	}
	if len(out) > 0 {
		var seen []string
		observeArchive := func(m Spec, res string, at time.Time, back bool) {
			if back {
				seen = append(seen, archiveKey(m.ID, res, at))
			} else if !at.IsZero() && time.Since(at) >= time.Duration(v.retention())*24*time.Hour {
				out = append(out, v.cleanupObservation(m, res, at))
			}
		}
		for _, id := range slices.Sorted(maps.Keys(models)) {
			m := models[id]
			if m.Status == "delisted" && m.DelistedAt != nil {
				observeArchive(m, "", *m.DelistedAt, present[id])
			}
			if m.Status != "active" && m.Status != "canary" {
				continue
			}
			if !present[id] {
				out = append(out, plugin.Observation{SKU: "missing:" + id, Model: id, Tier: id + ":delist", Missing: true, Risk: plugin.L2, Capability: m.Hash})
				continue
			}
			for _, res := range slices.Sorted(maps.Keys(m.ArchivedResolutions)) {
				observeArchive(m, res, m.ArchivedResolutions[res], presentTier[id+":"+res])
			}
			for _, res := range m.Res {
				tier := id + ":" + res
				if presentTier[tier] || slices.ContainsFunc(reg.SKUs, func(x SKU) bool {
					return x.Model == id && x.Res == res && conflicts[x.ID]
				}) {
					continue
				}
				out = append(out, plugin.Observation{SKU: "missing_tier:" + tier, Model: id, Tier: tier, ShrinkRes: res, Risk: plugin.L2, Capability: m.Hash})
			}
		}
		out[0].ArchiveSeen = seen // consumed only by Observe, never a pricing input
	}
	// Only policy affecting this model contributes. A sibling publication
	// advances the group CAS too, but must not reset the next model's clock.
	policies := map[string]string{}
	for i, o := range out {
		if _, ok := policies[o.Model]; !ok {
			var projection []any
			for _, g := range groups {
				cards := []Card{}
				for _, card := range g.Cards {
					if card.Model == o.Model {
						card.Revision = 0
						cards = append(cards, card)
					}
				}
				if o.Model == wanID {
					projection = append(projection, []any{slices.Contains(g.Allow, wanTarget), g.HybridVideoPrices[wanTarget]})
				}
				projection = append(projection, []any{g.ID, g.Enabled, g.Canary, g.Managed, g.Factor, slices.Contains(g.Allow, o.Model), cards})
			}
			policies[o.Model] = plugin.Hash(plugin.JSON(projection))
		}
		out[i].Policy = plugin.Hash(plugin.JSON([]any{o.Policy, policies[o.Model]}))
	}
	// Stability gates may select just one changed SKU. Preserve the full model's
	// evidence (including any raw L3 risk on sibling SKUs) so an absent channel
	// cannot silently cover a hole and an unstabilized L3 anomaly cannot be
	// bypassed by AI remediation on another SKU of the same model.
	facts := map[string][]any{}
	unavailable := map[string][]string{}
	noVideos := map[string][]string{}
	for _, o := range out {
		if o.CleanupKey != "" {
			continue // Local deadlines must not change a sibling's evidence.
		}
		if o.Risk >= plugin.L3 {
			if _, exists := rawL3Issue[o.Model]; !exists {
				msg := o.Issue
				if msg == "" {
					msg = fmt.Sprintf("同模型通道 %s 触发 L3 异常，已阻断自动自愈。", o.SKU)
				}
				rawL3Issue[o.Model] = msg
			}
		}
		facts[o.Model] = append(facts[o.Model], []any{o.SKU, o.Costs, o.Capability, o.Policy, o.Risk, o.Missing})
	}
	for _, x := range reg.SKUs {
		row, ok := physical[x.ID]
		if !ok {
			unavailable[x.Model] = append(unavailable[x.Model], x.ID)
		} else if conflicts[x.ID] {
			if _, exists := rawL3Issue[x.Model]; !exists {
				msg := conflictIssue[x.ID]
				if msg == "" {
					msg = fmt.Sprintf("%s 档位 SKU %s 存在上游报价或字段冲突，已阻断。", x.Res, x.ID)
				}
				rawL3Issue[x.Model] = msg
			}
		} else if x.Material == "all" && models[x.Model].Videos > 0 && row.material == "nv" {
			noVideos[x.Model] = append(noVideos[x.Model], x.ID)
		}
	}
	hashes := map[string]string{}
	// The policy map also covers delisted models with only a cleanup observation.
	for id := range policies {
		slices.Sort(unavailable[id])
		slices.Sort(noVideos[id])
		hashes[id] = plugin.Hash(plugin.JSON([]any{facts[id], policies[id], unavailable[id], noVideos[id], rawL3Issue[id]}))
	}
	for i, o := range out {
		out[i].SnapshotHash = hashes[o.Model]
		out[i].Unavailable = unavailable[o.Model]
		out[i].NoVideo = noVideos[o.Model]
		if msg, hasL3 := rawL3Issue[o.Model]; hasL3 {
			out[i].ModelHasRawL3 = true
			out[i].ModelRawL3Issue = msg
		}
	}
	return out, nil
}
