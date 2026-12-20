package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"golang.org/x/net/publicsuffix"
)

type N = json.Number
type Price struct {
	Model  string `json:"model"`
	Input  N      `json:"input_price_per_mtok"`
	Output N      `json:"output_price_per_mtok"`
}

type Quote struct {
	Price
	Original string `json:"source_url"`
	Official bool   `json:"-"`
}

type Plugin struct {
	Main    *mainclient.Client
	HTTP    *http.Client
	Ref     string
	Vendors map[string]string
	Markup  N
}

func (*Plugin) Domain() string                              { return "llm" }
func (*Plugin) Classify(p plugin.Proposal) plugin.RiskLevel { return max(plugin.L2, p.Risk) }
func (*Plugin) PlanRequest(p plugin.Proposal, site string) (string, []byte, error) {
	var q Price
	if json.Unmarshal(p.LLM, &q) != nil || !validID(q.Model) {
		return "", nil, errors.New("语言模型标识无效")
	}
	p.Mode = "l2"
	return p.Request(site)
}

func (*Plugin) CheckPlan(p plugin.Proposal, _ N) error {
	var q Price
	if p.Mode != "l2" || p.Risk != plugin.L2 || json.Unmarshal(p.LLM, &q) != nil || !validID(q.Model) || !plugin.Positive(q.Input) || !plugin.Positive(q.Output) {
		return errors.New("LLM requires approval")
	}
	return nil
}

func Domain(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	d, e := publicsuffix.EffectiveTLDPlusOne(host)
	if e != nil {
		return ""
	}
	return d
}

func Independent(e []plugin.Evidence) bool {
	domains := map[string]bool{}
	official := false
	for _, x := range e {
		if d := Domain(x.URL); d != "" {
			domains[d] = true
			official = official || x.Official
		}
	}
	return len(domains) >= 2 && official
}

func Outlier(n N, peers []N) bool {
	var a []*big.Rat
	for _, p := range peers {
		if plugin.Positive(p) {
			a = append(a, plugin.Rat(p))
		}
	}
	if len(a) == 0 {
		return true
	}
	slices.SortFunc(a, func(x, y *big.Rat) int { return x.Cmp(y) })
	mid := new(big.Rat).Add(a[(len(a)-1)/2], a[len(a)/2])
	mid.Quo(mid, big.NewRat(2, 1))
	r := new(big.Rat).Quo(plugin.Rat(n), mid)
	return r.Cmp(big.NewRat(3, 1)) > 0 || r.Cmp(big.NewRat(3, 10)) < 0
}

func same(a, b Price) bool {
	return a.Model == b.Model && plugin.Rat(a.Input).Cmp(plugin.Rat(b.Input)) == 0 && plugin.Rat(a.Output).Cmp(plugin.Rat(b.Output)) == 0
}

func mtok(v N) N { return N(new(big.Rat).Mul(plugin.Rat(v), big.NewRat(1000000, 1)).FloatString(12)) }

var allowed = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{1,127}$`)

func validID(s string) bool {
	return allowed.MatchString(s) && !strings.HasPrefix(strings.ToLower(s), "sk-")
}

type record struct {
	Price
	Evidence []plugin.Evidence
	Conflict bool
}

func (l *Plugin) Fetch(ctx context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	s := plugin.UpstreamSnapshot{Catalog: c}
	models, e := l.Main.GetUpstreamModels(ctx, "llm", l.Ref)
	if e != nil {
		return s, e
	}
	ids := map[string]string{}
	for _, m := range models.Models {
		if validID(m.ID) {
			ids[m.ID] = m.Owner
		}
	}
	quotes := map[string][]Quote{}
	add := func(q Quote, hash string) {
		id := q.Model
		if _, ok := ids[id]; !ok {
			owner, short, found := strings.Cut(id, "/")
			if !found || owner == "" || ids[short] != owner {
				return
			}
			id = short
			q.Model = id
		}
		if !plugin.Positive(q.Input) || !plugin.Positive(q.Output) {
			return
		}
		if q.Official && l.Vendors[ids[id]] != q.Original {
			return
		}
		quotes[id] = append(quotes[id], q)
		s.Evidence = append(s.Evidence, plugin.Evidence{URL: q.Original, Domain: Domain(q.Original), Hash: hash, Official: q.Official, Summary: string(plugin.JSON(q.Price))})
	}
	const dev = "https://models.dev/api.json"
	const router = "https://openrouter.ai/api/v1/models"
	b, e := plugin.Fetch(ctx, l.HTTP, dev)
	if e != nil {
		return s, e
	}
	var d map[string]struct {
		Models map[string]struct {
			ID       string
			Cost     struct{ Input, Output N }
			Original string `json:"source_url"`
		}
	}
	if e = json.Unmarshal(b, &d); e != nil {
		return s, e
	}
	hash := plugin.Hash(b)
	for _, provider := range slices.Sorted(maps.Keys(d)) {
		v := d[provider]
		for _, key := range slices.Sorted(maps.Keys(v.Models)) {
			m := v.Models[key]
			if provider != ids[m.ID] {
				continue
			}
			src := m.Original
			if src == "" {
				src = dev
			}
			add(Quote{Price{m.ID, m.Cost.Input, m.Cost.Output}, src, false}, hash)
		}
	}
	b, e = plugin.Fetch(ctx, l.HTTP, router)
	if e != nil {
		return s, e
	}
	var r struct {
		Data []struct {
			ID       string
			Pricing  struct{ Prompt, Completion N }
			Original string `json:"source_url"`
		}
	}
	if e = json.Unmarshal(b, &r); e != nil {
		return s, e
	}
	hash = plugin.Hash(b)
	for _, m := range r.Data {
		src := m.Original
		if src == "" {
			src = router
		}
		add(Quote{Price{m.ID, mtok(m.Pricing.Prompt), mtok(m.Pricing.Completion)}, src, false}, hash)
	}
	for _, vendor := range slices.Sorted(maps.Values(l.Vendors)) {
		b, e = plugin.Fetch(ctx, l.HTTP, vendor)
		if e != nil {
			return s, e
		}
		var prices []Price
		if e = json.Unmarshal(b, &prices); e != nil {
			return s, e
		}
		hash = plugin.Hash(b)
		for _, p := range prices {
			add(Quote{p, vendor, true}, hash)
		}
	}
	var records []record
	for _, id := range slices.Sorted(maps.Keys(quotes)) {
		list := quotes[id]
		rec := record{Price: list[0].Price}
		for _, q := range list {
			if !same(q.Price, rec.Price) {
				rec.Conflict = true
			}
			// An aggregator without an original citation is useful for comparison,
			// but is not independent evidence merely because its host differs.
			if q.Original != dev && q.Original != router {
				rec.Evidence = append(rec.Evidence, plugin.Evidence{URL: q.Original, Official: q.Official})
			}
		}
		if id != "" {
			records = append(records, rec)
		}
	}
	s.Raw = plugin.JSON(records)
	return s, nil
}

func (l *Plugin) Normalize(s plugin.UpstreamSnapshot) ([]plugin.Observation, error) {
	var records []record
	var cur []Price
	if json.Unmarshal(s.Raw, &records) != nil || json.Unmarshal(s.Catalog.Defaults, &cur) != nil {
		return nil, errors.New("invalid LLM feed")
	}
	var out []plugin.Observation
	for _, r := range records {
		if !validID(r.Model) {
			continue
		}
		o := plugin.Observation{SKU: r.Model, Model: r.Model, Tier: r.Model, Costs: []N{r.Input, r.Output}, NewModel: true, Risk: plugin.L2, Detail: plugin.JSON(r)}
		for _, p := range cur {
			if p.Model == r.Model {
				o.NewModel = false
				o.Previous = []N{p.Input, p.Output}
			}
		}
		if r.Conflict || !Independent(r.Evidence) {
			o.Risk = plugin.L3
		}
		o.SnapshotHash = plugin.Hash(plugin.JSON(o))
		out = append(out, o)
	}
	return out, nil
}

var version = regexp.MustCompile(`[-_.]?[0-9].*$`)

func (l *Plugin) Propose(_ context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	var cur []Price
	if e := json.Unmarshal(c.Defaults, &cur); e != nil {
		return nil, e
	}
	var out []plugin.Proposal
	for _, o := range obs {
		var r record
		if e := json.Unmarshal(o.Detail, &r); e != nil {
			return nil, e
		}
		var in, output []N
		for _, p := range cur {
			if version.ReplaceAllString(p.Model, "") == version.ReplaceAllString(o.Model, "") {
				in = append(in, p.Input)
				output = append(output, p.Output)
			}
		}
		risk := max(o.Risk, plugin.L2)
		if r.Conflict || !Independent(r.Evidence) {
			risk = plugin.L3
		}
		note := ""
		if Outlier(r.Input, in) || Outlier(r.Output, output) {
			note = "高风险 L2：超出同族中位数区间或无基线，请核对单位和币种。"
		}
		m := l.Markup
		if m == "" {
			m = "0.80"
		}
		summary := fmt.Sprintf("%s %s USD/MTok（目录基准，非实扣）", note, o.Model)
		for _, cost := range []N{r.Input, r.Output} {
			sale := new(big.Rat).Mul(plugin.Rat(cost), new(big.Rat).Add(plugin.Rat(m), big.NewRat(1, 1)))
			summary += "\n" + plugin.Example(N(sale.FloatString(12)), cost)
		}
		for _, ev := range r.Evidence {
			summary += "\n来源：" + Domain(ev.URL)
		}
		why := ""
		if risk == plugin.L3 {
			why = fmt.Sprintf("报价来源冲突或证据不足（%d 条，至少需 2 个独立域且包含官方来源）。", len(r.Evidence))
		}
		diff := fmt.Sprintf("目录输入/输出成本（USD/MTok）：%v → %s / %s", o.Previous, r.Input, r.Output)
		summary = "📋 本次变更明细（改前 → 改后）\n" + diff + "\n" + summary
		out = append(out, plugin.Proposal{Kind: "调价", Reason: why, Diff: diff, Domain: l.Domain(), Action: "update_llm_default_price", Observations: []plugin.Observation{o}, Risk: risk, Summary: summary, LLM: plugin.JSON(struct {
			Price
			Markup  N        `json:"suggested_markup_rate"`
			Updates []string `json:"group_profit_updates"`
		}{r.Price, m, []string{}})})
	}
	return out, nil
}

func (l *Plugin) Verify(p plugin.Proposal, c plugin.MainCatalog, _ map[string]int64) bool {
	var want Price
	var cur []Price
	return json.Unmarshal(p.LLM, &want) == nil && json.Unmarshal(c.Defaults, &cur) == nil && slices.ContainsFunc(cur, func(x Price) bool { return same(x, want) })
}

func (*Plugin) TariffHash(p plugin.Proposal) string { return plugin.Hash(p.LLM) }

// Normalize binds both the current directory price and upstream quotes. There is no group CAS in the LLM payload.
func (*Plugin) Rebase(p plugin.Proposal, _ plugin.MainCatalog) (plugin.Proposal, error) {
	return p, nil
}
