package videocc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type Plugin struct {
	DelistNoticeDays    *int
	DelistConfirmWindow time.Duration
	HTTP                *http.Client
	Main                *mainclient.Client
	AI                  Analyzer
	Rules               Rules
	Names               *regexp.Regexp
}

func (*Plugin) Domain() string { return "video.cc" }
func (*Plugin) Classify(p plugin.Proposal) plugin.RiskLevel {
	if p.Action != "update_price" {
		return max(plugin.L2, p.Risk)
	}
	return max(plugin.L1, p.Risk)
}

func (*Plugin) PlanRequest(p plugin.Proposal, id string) (string, []byte, error) {
	return p.Request(id)
}

func (v *Plugin) Fetch(ctx context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	const endpoint = origin + "/api/pricing"
	b, e := plugin.Fetch(ctx, v.HTTP, endpoint)
	return plugin.UpstreamSnapshot{Raw: b, Catalog: c, Evidence: []plugin.Evidence{{URL: endpoint, Domain: "meaicc.com", Hash: plugin.Hash(b), Summary: "CC public pricing"}}}, e
}

var Names = regexp.MustCompile(`^cc-(sd|kling-?)[0-9]+(\.[0-9]+)?(-[a-z0-9]+)*-(480|720|1080|2160|4k)p?$`)
var suffix = regexp.MustCompile(`-(480|720|1080|2160|4k)p?$`)

type detail struct {
	SKU         SKU
	Description string
	Family      string
}

func (v *Plugin) Normalize(s plugin.UpstreamSnapshot) ([]plugin.Observation, error) {
	var feed struct {
		Success *bool `json:"success"`
		Data    []struct {
			Name        string          `json:"model_name"`
			Price       N               `json:"model_price"`
			Description string          `json:"description"`
			ID          json.RawMessage `json:"id"`
			Cost        N               `json:"upstream_cost"`
		}
	}
	var reg Registry
	if json.Unmarshal(s.Raw, &feed) != nil || feed.Success != nil && !*feed.Success || len(feed.Data) == 0 || json.Unmarshal(s.Catalog.Registry, &reg) != nil {
		return nil, errors.New("invalid CC catalog")
	}
	skus := map[string]SKU{}
	// Several logical models share a physical SKU. Presence applies to all
	// owners, including registered legacy aliases outside the discovery regex.
	owners := map[string][]string{}
	present := map[string]bool{}
	models := map[string]Spec{}
	for _, x := range reg.SKUs {
		skus[x.ID] = x
		if x.Status == "active" || x.Status == "canary" {
			owners[x.ID] = append(owners[x.ID], x.Model)
		}
	}
	for _, x := range reg.Models {
		models[x.ID] = x
	}
	var out []plugin.Observation
	names := v.Names
	if names == nil {
		names = Names
	}
	ignored := 0
	for _, row := range feed.Data {
		id := row.Name
		if id == "" {
			_ = json.Unmarshal(row.ID, &id)
		}
		id = strings.TrimSpace(id)
		cost := row.Price
		if cost == "" {
			cost = row.Cost
		}
		if !plugin.Positive(cost) {
			continue
		}
		for _, model := range owners[id] {
			present[model] = true
		}
		if len(id) > 128 || !names.MatchString(id) {
			ignored++
			continue
		}
		x, known := skus[id]
		var prev []N
		if known {
			if x.Status != "active" && x.Status != "canary" {
				continue
			}
			prev = []N{x.Cost}
		} else {
			parts := suffix.FindStringSubmatch(id)
			if len(parts) == 0 {
				continue
			}
			res := parts[1] + "p"
			if res == "4kp" || res == "2160p" {
				res = "4k"
			}
			stem := suffix.ReplaceAllString(id, "")
			unit := "second"
			if strings.HasSuffix(stem, "-t") {
				unit = "request"
				stem = strings.TrimSuffix(stem, "-t")
			}
			model := strings.Replace(stem, "cc-sd", "seedance-", 1)
			if model == "seedance-2" {
				model = "seedance-2.0"
			} else if strings.HasPrefix(model, "seedance-2-") {
				model = "seedance-2.0-" + strings.TrimPrefix(model, "seedance-2-")
			}
			if strings.HasPrefix(stem, "cc-kling") {
				model = "kling-" + strings.TrimPrefix(strings.TrimPrefix(stem, "cc-kling"), "-")
			}
			if existing, ok := models[model]; ok && existing.Mode == "base_plus_second" {
				unit = "request"
			}
			x = SKU{ID: id, Model: model, Res: res, Material: "all", Unit: unit, Status: "canary", Ratios: []string{}}
		}
		x.Cost = cost
		m, exists := models[x.Model]
		if exists && m.Status != "active" && m.Status != "canary" {
			continue
		}
		family := m.Family
		if family == "" {
			family, _, _ = strings.Cut(x.Model, "-")
		}
		risk := plugin.L1
		if unfamiliar(row.Description) {
			risk = plugin.L3
		}
		out = append(out, plugin.Observation{SKU: id, Model: x.Model, Tier: x.Model + ":" + x.Res, NewModel: !exists, Previous: prev, Costs: []N{cost}, Risk: risk, Detail: plugin.JSON(detail{x, row.Description, family})})
		present[x.Model] = true
	}
	if ignored > 0 {
		log.Printf("CC: ignored %d non-allowlisted names", ignored)
	}
	if len(out) > 0 {
		for _, m := range reg.Models {
			if (m.Status == "active" || m.Status == "canary") && !present[m.ID] {
				out = append(out, plugin.Observation{SKU: "missing:" + m.ID, Model: m.ID, Tier: m.ID + ":delist", Missing: true, Risk: plugin.L2})
			}
		}
	}
	return out, nil
}

type Card struct {
	Model    string       `json:"model_id"`
	Owner    string       `json:"managed_by"`
	Revision int64        `json:"pricing_revision"`
	Lock     *time.Time   `json:"locked_until"`
	Tiers    map[string]N `json:"tiers"`
	Mode     string       `json:"pricing_mode"`
	Currency string       `json:"currency"`
}

type Group struct {
	Revision int64    `json:"pricing_revision"`
	ID       int64    `json:"group_id"`
	Managed  bool     `json:"dispatch_managed"`
	Canary   bool     `json:"dispatch_canary"`
	Factor   N        `json:"min_effective_factor"`
	Cards    []Card   `json:"price_cards"`
	Allow    []string `json:"allowlist_models"`
}

type Update struct {
	ID       int64        `json:"group_id"`
	Allow    string       `json:"allowlist_action"`
	Revision int64        `json:"expected_pricing_revision"`
	Tiers    map[string]N `json:"tiers"`
	Owner    string       `json:"target_managed_by"`
}

type Payload struct {
	ReplacementModel string   `json:"replacement_model,omitempty"`
	PlazaNoticeDays  *int     `json:"plaza_notice_days,omitempty"`
	Model            Spec     `json:"model_spec"`
	SKUs             []SKU    `json:"skus"`
	Updates          []Update `json:"group_updates"`
	Dry              bool     `json:"dry_run_probe"`
}

func (v *Plugin) Propose(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	var reg Registry
	var groups []Group
	if json.Unmarshal(c.Registry, &reg) != nil || json.Unmarshal(c.Groups, &groups) != nil {
		return nil, errors.New("invalid video catalog")
	}
	var out []plugin.Proposal
	by := map[string][]plugin.Observation{}
	for _, o := range obs {
		if o.Missing {
			if o.Risk == plugin.L2 && len(out) == 0 {
				p, err := v.delistProposal(o, reg.Models, groups)
				if err != nil {
					return nil, err
				}
				out = append(out, p)
			} else {
				return nil, errors.New("unconfirmed or multiple missing models")
			}
			continue
		}
		by[o.Model] = append(by[o.Model], o)
	}
	if len(by) == 0 {
		return out, nil
	}
	caps, e := v.Main.GetCapabilities(ctx)
	if e != nil {
		return nil, e
	}
	for id, list := range by {
		p := plugin.Proposal{Domain: v.Domain(), Action: "update_price", Risk: plugin.L1, Observations: list}
		payload := Payload{Dry: true}
		var text strings.Builder
		var family string
		changed := map[string]SKU{}
		tiers := map[string]bool{}
		for _, o := range list {
			var d detail
			if e = json.Unmarshal(o.Detail, &d); e != nil {
				return nil, e
			}
			p.Risk = max(p.Risk, o.Risk)
			family = d.Family
			changed[o.SKU] = d.SKU
			tiers[d.SKU.Res] = true
			if len(o.Previous) == 0 {
				p.Action = "upsert_model"
				p.Risk = max(p.Risk, plugin.L2)
			}
			fmt.Fprintf(&text, "%s: %s\n", o.SKU, d.Description)
		}
		var template Spec
		var exceeded bool
		for _, m := range reg.Models {
			if m.ID == id {
				payload.Model = m
			}
			if m.Family == family && m.Status == "active" && m.Max > template.Max {
				template = m
			}
		}
		for _, x := range reg.SKUs {
			if x.Model == id {
				if y, ok := changed[x.ID]; ok {
					x = y
					delete(changed, x.ID)
				}
				payload.SKUs = append(payload.SKUs, x)
			}
		}
		if len(changed) > 0 && p.Risk != plugin.L3 {
			if payload.Model.ID != "" {
				template = payload.Model
			}
			x, err := v.AI.extract(ctx, text.String(), template, caps)
			if err != nil || template.ID == "" {
				p.Risk = plugin.L3
			} else {
				exceeded = exceedsTemplate(x, template)
				if payload.Model.ID == "" {
					m := x.Spec
					m.ID = id
					m.Family = family
					m.Origin = origin
					m.Label = id
					m.Status = "canary"
					m.Tags = []string{}
					m.Mode = "base_plus_second"
					for _, sku := range changed {
						if sku.Unit == "second" {
							m.Mode = "per_second"
						}
					}
					m.Hash = plugin.Hash(plugin.JSON(m))
					payload.Model = m
				} else if x.Min != template.Min || x.Max != template.Max {
					p.Risk = plugin.L3
				}
				hasSecond, hasRequest := false, false
				for _, sku := range changed {
					if sku.Unit == "second" {
						hasSecond = true
					} else if sku.Unit == "request" {
						hasRequest = true
					}
				}
				hybrid := hasSecond && hasRequest
				for _, sku := range changed {
					sku.Min = x.Min
					sku.Max = x.Max
					sku.Granularity = x.Granularity
					if sku.Unit == "request" {
						sku.Granularity = "per_request"
					} else if hybrid {
						sku.Granularity = "per_second"
					} else if x.Granularity != "per_second" {
						p.Risk = plugin.L3
					}
					if !plugin.Positive(sku.Low) || !plugin.Positive(sku.High) || rat(sku.High).Cmp(rat(sku.Low)) < 0 {
						low := ceil(mul(rat(sku.Cost), rat("0.50")), 100)
						high := ceil(mul(rat(sku.Cost), rat("2.00")), 100)
						if rat(low).Cmp(rat("0.01")) < 0 {
							low = "0.01"
						}
						if rat(high).Cmp(rat(low)) < 0 {
							high = low
						}
						sku.Low, sku.High = low, high
					}
					if !slices.Contains(payload.Model.Res, sku.Res) || !slices.Contains(caps.Video.Materials, sku.Material) {
						p.Risk = plugin.L3
					}
					payload.SKUs = append(payload.SKUs, sku)
				}
			}
		}
		if p.Risk == plugin.L3 || !slices.Contains(caps.Video.Adapters, payload.Model.Adapter) {
			p.Risk = plugin.L3
			p.Summary = "协议或新参数需人工审查"
			out = append(out, p)
			continue
		}
		slices.SortFunc(payload.SKUs, func(a, b SKU) int { return strings.Compare(a.ID, b.ID) })
		m := payload.Model
		var summary strings.Builder
		actionName := "调价"
		if p.Action == "upsert_model" {
			actionName = "新增模型/新档位"
		}
		fmt.Fprintf(&summary, "模型：%s（%s）\n", id, actionName)
		fmt.Fprintf(&summary, "规格：%d–%d 秒 · 分辨率 %s · 参考图 %d / 音频 %d / 视频 %d\n", m.Min, m.Max, strings.Join(m.Res, "/"), m.Images, m.Audios, m.Videos)
		if exceeded {
			summary.WriteString("提示：部分能力范围超出同系列旧模板，请确认无误后再点批准。\n")
		}
		for _, g := range groups {
			if !g.Managed || m.Status == "canary" && !g.Canary {
				continue
			}
			u := Update{ID: g.ID, Owner: "dispatch", Allow: "keep", Revision: g.Revision, Tiers: map[string]N{}}
			var card Card
			for _, a := range g.Cards {
				if a.Model == id {
					card = a
					break
				}
			}
			if card.Lock != nil && card.Lock.After(time.Now()) {
				continue
			}
			if card.Model == "" {
				if !g.Canary {
					continue
				}
				u.Allow = "add"
				p.Risk = max(p.Risk, plugin.L2)
			} else {
				if card.Owner != "dispatch" {
					p.Risk = max(p.Risk, plugin.L2)
				}
				u.Revision = card.Revision
				for k, x := range card.Tiers {
					u.Tiers[k] = x
				}
			}
			for res := range tiers {
				primary, ok := primarySKU(payload, res)
				if !ok {
					p.Risk = plugin.L3
					break
				}
				price, er := v.Rules.Price(primary.Cost, m.Mode, res, m.Min, m.Max)
				if er != nil {
					p.Risk = plugin.L3
					break
				}
				if price.Step != "" {
					u.Tiers[res+":base"] = price.Base
					u.Tiers[res+":step"] = price.Step
					fmt.Fprintf(&summary, "分组 #%d · %s 建议售价：起步 ¥%s（含 %ds）+ 续秒 ¥%s/秒（主渠道 %s 成本 ¥%s/次）\n", g.ID, res, price.Base, m.Min, price.Step, primary.ID, primary.Cost)
				} else {
					u.Tiers[res] = price.Base
					fmt.Fprintf(&summary, "分组 #%d · %s 建议售价：¥%s / 秒（主渠道 %s 上游成本 ¥%s/秒）\n", g.ID, res, price.Base, primary.ID, primary.Cost)
				}
				for _, s := range []int{max(m.Min, min(5, m.Max)), max(m.Min, min(15, m.Max))} {
					fmt.Fprintf(&summary, "  • %ds 示例：%s\n", s, plugin.Example(price.At(s), primary.at(s)))
				}
				for _, sku := range payload.SKUs {
					if sku.Res == res && sku.ID != primary.ID {
						fmt.Fprintf(&summary, "  • 内部按次调控/备选 %s（¥%s/次）：%s 内均满足毛利地板，长秒数自动切按次省成本\n", sku.ID, sku.Cost, window(sku, price, g.Factor))
					}
				}
			}
			for k, value := range u.Tiers {
				if old, ok := card.Tiers[k]; !ok || rat(value).Cmp(rat(old)) < 0 {
					if ok {
						for i, o := range p.Observations {
							res, _, _ := strings.Cut(k, ":")
							if o.Tier == id+":"+res {
								p.Observations[i].Lower = true
							}
						}
					}
					p.Risk = max(p.Risk, plugin.L2)
				}
			}
			if !check(payload, u, g.Factor) {
				p.Risk = plugin.L3
			}
			payload.Updates = append(payload.Updates, u)
		}
		if len(payload.Updates) == 0 {
			p.Risk = plugin.L3
		}
		p.Video = plugin.JSON(payload)
		p.Summary = summary.String()
		out = append(out, p)
	}
	return out, nil
}
