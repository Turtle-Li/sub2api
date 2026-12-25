package mediaprice

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
)

func converted(cost N, from, to string, rate N) *big.Rat {
	v := plugin.Rat(cost)
	if from == to {
		return v
	}
	if to == "CNY" {
		return v.Mul(v, plugin.Rat(rate))
	}
	return v.Quo(v, plugin.Rat(rate))
}

func suggest(cost, factor, markup *big.Rat, currency string) N {
	digits, scale := 2, big.NewInt(100)
	if currency == "USD" {
		digits, scale = 3, big.NewInt(1000)
	}
	target := new(big.Rat).Add(big.NewRat(1, 1), markup)
	target.Mul(target, cost).Quo(target, factor).Mul(target, new(big.Rat).SetInt(scale))
	units, rem := new(big.Int).QuoRem(target.Num(), target.Denom(), new(big.Int))
	if rem.Sign() > 0 {
		units.Add(units, big.NewInt(1))
	}
	return N(new(big.Rat).SetFrac(units, scale).FloatString(digits))
}

var ladder = map[string]int{"480p": 1, "720p": 2, "1080p": 3, "1k": 4, "1.5k": 5, "2k": 6, "3k": 7, "4k": 8}

func maxTierCost(costs map[string]N) N {
	var highest N
	for k, v := range costs {
		if k != "default" && plugin.Rat(v).Cmp(plugin.Rat(highest)) > 0 {
			highest = v
		}
	}
	return highest
}

func (m payload) cost(tier string) N {
	for k, v := range m.Costs {
		if strings.EqualFold(k, tier) {
			return v
		}
	}
	if m.Provider == "goodput" && len(m.Costs) > 1 && tier != "default" {
		return ""
	}
	return m.Costs["default"]
}

// Check every configured price, but do not correct an unrelated inversion on
// an otherwise safe card. Higher resolutions never decrease to repair a ladder.
func (m payload) adjust(u update, factor, rate N, markup *big.Rat) (update, []plugin.CardRow, *big.Rat, error) {
	keys := slices.Sorted(maps.Keys(u.Tiers))
	slices.SortStableFunc(keys, func(a, b string) int { return cmp.Compare(ladder[strings.ToLower(a)], ladder[strings.ToLower(b)]) })
	if u.Price != "" {
		keys = append(keys, "")
	}
	u.Tiers = maps.Clone(u.Tiers)
	f := plugin.Rat(factor)
	var rows []plugin.CardRow
	var worst *big.Rat
	var previous N
	breach := false
	for _, key := range keys {
		before, tier := u.Tiers[key], key
		if key == "" {
			before, tier = u.Price, "default"
		}
		raw := m.cost(tier)
		if !plugin.Positive(raw) || !plugin.Positive(before) {
			return u, nil, nil, errInvalid
		}
		cost := converted(raw, m.Currency, u.Currency, rate)
		floor := new(big.Rat).Mul(cost, big.NewRat(13, 10))
		after := before
		if new(big.Rat).Mul(plugin.Rat(before), f).Cmp(floor) < 0 {
			breach = true
			after = suggest(cost, f, markup, u.Currency)
		}
		if ladder[strings.ToLower(key)] > 0 {
			if plugin.Rat(after).Cmp(plugin.Rat(previous)) < 0 {
				after = previous
			}
			previous = after
		}
		sale := new(big.Rat).Mul(plugin.Rat(after), f)
		if sale.Cmp(floor) < 0 {
			return u, nil, nil, errInvalid
		}
		ratio := sale.Quo(sale, cost)
		if worst == nil || ratio.Cmp(worst) < 0 {
			worst = ratio
		}
		if key == "" {
			u.Price = after
			tier = "单次/兜底"
		} else {
			u.Tiers[key] = after
		}
		if plugin.Rat(before).Cmp(plugin.Rat(after)) != 0 {
			rows = append(rows, plugin.CardRow{Tier: fmt.Sprintf("#%d · %s", u.Group, tier), Before: u.Currency + " " + string(before), After: u.Currency + " " + string(after), Cost: m.Currency + " " + string(raw)})
		}
	}
	if !breach {
		return u, nil, nil, nil
	}
	return u, rows, worst, nil
}

func (s *Plugin) compile(q pricewatch.MediaQuote, groups []group, rate N) (plugin.Proposal, error) {
	var p plugin.Proposal
	markup := plugin.Rat(s.DefaultMarkup)
	if s.DefaultMarkup == "" {
		markup = plugin.Rat(DefaultMarkup)
	}
	if markup.Cmp(plugin.Rat(FloorMarkup)) < 0 {
		return p, errInvalid
	}
	m := payload{Provider: q.Provider, Model: q.ModelID, Currency: q.UpstreamCurrency, Costs: map[string]N{}}
	for k, v := range q.Costs {
		m.Costs[k] = N(v)
	}
	var names, factors []string
	var worst *big.Rat
	view := &plugin.CardView{}
	now := time.Now()
	before := []any{rate, q.SourceURL}
	kind := q.Kind()
	for _, g := range groups {
		u, factor, ok := g.target(q.ModelID, kind, now)
		if !ok || u.Hash == "" || !plugin.Positive(factor) {
			continue
		}
		if u.Price != "" && m.Costs["default"] == "" {
			m.Costs["default"] = maxTierCost(m.Costs)
		}
		adjusted, rows, ratio, err := m.adjust(u, factor, rate, markup)
		if err != nil {
			return p, fmt.Errorf("分组 #%d %s: %w", g.ID, q.ModelID, err)
		}
		if len(rows) == 0 {
			continue
		}
		if worst == nil || ratio.Cmp(worst) < 0 {
			worst = ratio
		}
		m.Updates = append(m.Updates, adjusted)
		before = append(before, []any{g.ID, g.Name, factor, u.tariff})
		names = append(names, fmt.Sprintf("%s(#%d)", g.Name, g.ID))
		factors = append(factors, fmt.Sprintf("#%d ×%s", g.ID, factor))
		view.Rows = append(view.Rows, rows...)
	}
	if len(m.Updates) == 0 {
		return p, nil
	}
	view.GroupNote = "涉及分组：" + strings.Join(names, "、")
	profit := new(big.Rat).Sub(worst, big.NewRat(1, 1))
	markupPct := new(big.Rat).Mul(profit, big.NewRat(100, 1))
	marginPct := new(big.Rat).Quo(markupPct, worst)
	view.Notes = []string{
		fmt.Sprintf("渠道：%s · %s · 主站汇率 1 USD = %s CNY", q.Provider, q.SourceURL, rate),
		"最低有效倍率：" + strings.Join(factors, "、"),
		"成本上涨或有效售价变化，击穿 30% 成本加价底线。",
		fmt.Sprintf("调后最低有效加价率约 %s%%，对应毛利率约 %s%%。", markupPct.FloatString(2), marginPct.FloatString(2)),
	}
	p = plugin.Proposal{Domain: domain, Mode: "l2", Risk: plugin.L2, Action: action, Kind: "媒体渠道调价", View: view, MediaPrice: plugin.JSON(m), Before: plugin.JSON(before), Summary: q.ModelID + " · " + view.GroupNote}
	return p, s.CheckPlan(p, "")
}
