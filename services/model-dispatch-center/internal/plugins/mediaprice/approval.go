package mediaprice

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
)

func (m payload) quote() pricewatch.MediaQuote {
	q := pricewatch.MediaQuote{ModelID: m.Model, Provider: m.Provider, UpstreamCurrency: m.Currency, Costs: map[string]string{}}
	for k, v := range m.Costs {
		q.Costs[k] = string(v)
	}
	// A tier-priced video can also carry an explicit per-request fallback.
	// Only accept the maximum quoted resolution cost for that derived field.
	if m.Provider == "goodput" && len(m.Costs) > 1 && m.Costs["default"] != "" {
		if m.Costs["default"] != maxTierCost(m.Costs) {
			return pricewatch.MediaQuote{}
		}
		delete(q.Costs, "default")
	}
	return q
}

func (u update) valid(kind string) bool {
	if u.Expected < 0 || u.Group <= 0 || strings.TrimSpace(u.Hash) == "" || u.Currency != "USD" && u.Currency != "CNY" || u.Price == "" && len(u.Tiers) == 0 {
		return false
	}
	validPrice := func(v N) bool { return plugin.Positive(v) && plugin.Rat(v).Cmp(plugin.Rat("10000")) <= 0 }
	if u.Price != "" && !validPrice(u.Price) {
		return false
	}
	seen := map[string]bool{}
	for k, v := range u.Tiers {
		key := strings.ToLower(k)
		if key == "" || strings.TrimSpace(key) != key || seen[key] || !validPrice(v) {
			return false
		}
		if u.Storage == videoStorage && (k != key || ladder[key] == 0) {
			return false
		}
		seen[key] = true
	}
	if u.Storage == videoStorage {
		return kind == "video" && u.Mode == "video" && u.Currency == "USD" && u.Price == ""
	}
	if u.Storage != cardStorage {
		return false
	}
	switch kind {
	case "bgm":
		return u.Mode == "per_request"
	case "image":
		return u.Currency == "CNY" && (u.Mode == "image" || u.Mode == "per_request")
	case "video":
		return u.Mode == "video"
	}
	return false
}

func decode(p plugin.Proposal) (payload, error) {
	var m payload
	if p.Domain != domain || p.Action != action || p.Mode != "l2" || p.Risk != plugin.L2 || len(p.Video)+len(p.LLM) > 0 || plugin.Strict(p.MediaPrice, &m) != nil || len(m.Updates) == 0 || len(m.Updates) > 64 {
		return m, errInvalid
	}
	kind := m.quote().Kind()
	if kind == "" {
		return m, errInvalid
	}
	seen := map[int64]bool{}
	for _, u := range m.Updates {
		if seen[u.Group] || !u.valid(kind) || u.Price != "" && m.Costs["default"] == "" {
			return m, errInvalid
		}
		seen[u.Group] = true
		for tier := range u.Tiers {
			if !plugin.Positive(m.cost(tier)) {
				return m, errInvalid
			}
		}
	}
	return m, nil
}

func (*Plugin) CheckPlan(p plugin.Proposal, _ N) error { _, err := decode(p); return err }
func (s *Plugin) PlanRequest(p plugin.Proposal, site string) (string, []byte, error) {
	if err := s.CheckPlan(p, ""); err != nil {
		return "", nil, err
	}
	return p.Request(site)
}

func (*Plugin) ValidateRevisions(p plugin.Proposal, v plugin.Plan) bool {
	m, e := decode(p)
	var rev struct {
		Groups map[string]int64 `json:"group_pricing_revisions"`
	}
	if e != nil || v.Risk != "L2" || v.Eligible || json.Unmarshal(v.Revisions, &rev) != nil || len(rev.Groups) != len(m.Updates) {
		return false
	}
	for _, u := range m.Updates {
		if r, ok := rev.Groups[revisionKey(u.Group, m.Model)]; !ok || r != u.Expected {
			return false
		}
	}
	return true
}

// Core hashes the complete payload including CAS tokens. Only those tokens
// may change when a preceding item of a batch increments a shared revision.
func (*Plugin) TariffHash(p plugin.Proposal) string {
	m, e := decode(p)
	if e != nil {
		return ""
	}
	for i := range m.Updates {
		m.Updates[i].Expected = 0
		m.Updates[i].Hash = ""
	}
	return plugin.Hash(plugin.JSON([]any{m, p.Before}))
}

// Core decodes the request as float64 before hashing it. Reproduce only its
// serialization here, never its floating point representation for pricing.
func (*Plugin) MatchesSpec(p plugin.Proposal, hash string) bool {
	m, err := decode(p)
	if err != nil || hash == "" {
		return false
	}
	canonical := func(n N) N {
		if n == "" {
			return n
		}
		v, _ := n.Float64()
		return N(plugin.JSON(v))
	}
	for k, v := range m.Costs {
		m.Costs[k] = canonical(v)
	}
	for i := range m.Updates {
		u := &m.Updates[i]
		u.Price = canonical(u.Price)
		for k, v := range u.Tiers {
			u.Tiers[k] = canonical(v)
		}
	}
	return plugin.Hash(plugin.JSON(m)) == hash
}

func (s *Plugin) Rebase(p plugin.Proposal, c plugin.MainCatalog) (plugin.Proposal, error) {
	_, e := decode(p)
	if e != nil {
		return p, e
	}
	groups, e := catalog(c)
	if e != nil {
		return p, e
	}
	var q pricewatch.MediaQuote
	if len(p.Observations) != 1 || plugin.Strict(p.Observations[0].Detail, &q) != nil || q.Kind() == "" {
		return p, errInvalid
	}
	next, e := s.compile(q, groups, c.USDToCNYRate)
	if e != nil || s.TariffHash(next) != s.TariffHash(p) {
		return p, errors.New("媒体价卡、倍率或汇率已变化，或已无需调价，请重新审批。")
	}
	p.MediaPrice = next.MediaPrice
	return p, nil
}

func (*Plugin) Verify(p plugin.Proposal, c plugin.MainCatalog, revs map[string]int64) bool {
	m, e := decode(p)
	if e != nil {
		return false
	}
	var groups []group
	if json.Unmarshal(c.MediaGroups, &groups) != nil {
		return false
	}
	equal := func(a, b N) bool {
		return a == b || plugin.Positive(a) && plugin.Positive(b) && plugin.Rat(a).Cmp(plugin.Rat(b)) == 0
	}
	for _, u := range m.Updates {
		rev := revs[revisionKey(u.Group, m.Model)]
		if rev != u.Expected+1 {
			return false
		}
		found := false
		for _, g := range groups {
			if g.ID != u.Group {
				continue
			}
			live, _, ok := g.target(m.Model, m.quote().Kind(), time.Time{})
			if !ok || found || g.Revision != rev || live.Storage != u.Storage || live.Currency != u.Currency || live.Mode != u.Mode || !equal(live.Price, u.Price) || !maps.EqualFunc(live.Tiers, u.Tiers, equal) {
				return false
			}
			found = true
		}
		if !found {
			return false
		}
	}
	return true
}
