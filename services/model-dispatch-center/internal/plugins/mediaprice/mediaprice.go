// Package mediaprice proposes increases only for configured media tariffs below
// the Core cost-markup floor. It never creates a model or grants access.
package mediaprice

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
)

type N = json.Number

const (
	domain          = "media.price"
	action          = "update_media_price"
	cardStorage     = "model_pricing"
	videoStorage    = "video_model_prices"
	FloorMarkup   N = "0.30"
	DefaultMarkup N = "0.80"
)

type Plugin struct {
	Watcher       *pricewatch.Watcher
	DefaultMarkup N
}

var _ plugin.Source = (*Plugin)(nil)
var errInvalid = errors.New("媒体报价或价卡不符合调价契约")

func (*Plugin) Domain() string                              { return domain }
func (*Plugin) Classify(p plugin.Proposal) plugin.RiskLevel { return max(plugin.L2, p.Risk) }

func (s *Plugin) Fetch(ctx context.Context, cur plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	snap := plugin.UpstreamSnapshot{Catalog: cur}
	w := s.Watcher
	if w == nil {
		return snap, errInvalid
	}
	var quotes []pricewatch.MediaQuote
	var failures []error
	add := func(provider, url string, items []pricewatch.MediaQuote, err error) {
		e := plugin.Evidence{URL: url, Domain: provider, Hash: plugin.Hash(plugin.JSON(items)), Official: true, Summary: "媒体成本报价"}
		if err != nil {
			failures = append(failures, err)
			e.Summary = "渠道拉取失败"
		}
		snap.Evidence = append(snap.Evidence, e)
		for _, q := range items {
			// An outage is not authorization to price the primary route from its backup.
			if provider == "goodput" && q.ModelID == "wan2.7-image" && !w.Config.KieDisabled {
				continue
			}
			if provider == "goodput" {
				q.SourceURL = url
			} else {
				q.SourceURL = strings.Replace(q.SourceURL, pricewatch.DefaultKieDetailBaseURL, w.Config.KieDetailBaseURL, 1)
			}
			quotes = append(quotes, q)
		}
	}
	if !w.Config.GoodPutDisabled {
		v, e := w.FetchGoodPutSnapshot(ctx)
		add("goodput", w.Config.GoodPutCatalogURL, pricewatch.ExtractGoodPutQuotes(v), e)
	}
	if !w.Config.KieDisabled {
		v, e := w.FetchKieSnapshot(ctx)
		var items []pricewatch.MediaQuote
		if e == nil {
			items = pricewatch.ExtractKieQuotes(v)
		}
		add("kie", w.Config.KiePricingURL, items, e)
	}
	if len(quotes) == 0 {
		return snap, errors.Join(append(failures, errInvalid)...)
	}
	snap.Raw = plugin.JSON(quotes)
	return snap, nil
}

type group struct {
	ID       int64                   `json:"group_id"`
	Name     string                  `json:"name"`
	Revision int64                   `json:"pricing_revision"`
	MinRate  N                       `json:"min_rate_factor"`
	MinImage N                       `json:"min_image_factor"`
	MinVideo N                       `json:"min_video_factor"`
	Cards    []card                  `json:"media_price_cards"`
	Prices   map[string]map[string]N `json:"video_model_prices"`
	Hashes   map[string]string       `json:"video_model_price_hashes"`
}

type card struct {
	Model  string     `json:"model_id"`
	Hash   string     `json:"card_hash"`
	Locked *time.Time `json:"locked_until"`
	tariff
}

type tariff struct {
	Mode     string       `json:"billing_mode"`
	Currency string       `json:"currency"`
	Price    N            `json:"per_request_price,omitempty"`
	Tiers    map[string]N `json:"tiers,omitempty"`
}

type update struct {
	Group    int64  `json:"group_id"`
	Expected int64  `json:"expected_pricing_revision"`
	Hash     string `json:"expected_card_hash"`
	Storage  string `json:"target_storage"`
	tariff
}

type payload struct {
	Provider string       `json:"provider"`
	Model    string       `json:"model_id"`
	Currency string       `json:"upstream_currency"`
	Costs    map[string]N `json:"upstream_costs"`
	Updates  []update     `json:"group_updates"`
}

func catalog(c plugin.MainCatalog) ([]group, error) {
	var groups []group
	if !plugin.Positive(c.USDToCNYRate) || json.Unmarshal(c.MediaGroups, &groups) != nil {
		return nil, errInvalid
	}
	slices.SortFunc(groups, func(a, b group) int { return cmp.Compare(a.ID, b.ID) })
	return groups, nil
}

func (g group) target(id, kind string, now time.Time) (update, N, bool) {
	u := update{Group: g.ID, Expected: g.Revision, Storage: cardStorage}
	factor := g.MinRate
	switch kind {
	case "image":
		factor = g.MinImage
	case "video":
		factor = g.MinVideo
	}
	var found bool
	for _, c := range g.Cards {
		if c.Model != id {
			continue
		}
		if found || !now.IsZero() && c.Locked != nil && c.Locked.After(now) {
			return u, factor, false
		}
		found = true
		u.Hash, u.tariff = c.Hash, c.tariff
	}
	// Core accepts one update per group. H3 settles a configured group card
	// first, whereas Wan uses the explicit resolution table when present.
	if tiers := g.Prices[id]; kind == "video" && len(tiers) > 0 && (!found || strings.HasPrefix(id, "wan/")) {
		u.Hash, u.Storage = g.Hashes[id], videoStorage
		u.tariff = tariff{Mode: "video", Currency: "USD", Tiers: map[string]N{}}
		for k, v := range tiers {
			key := strings.ToLower(k)
			if _, exists := u.Tiers[key]; exists {
				return u, factor, false
			}
			u.Tiers[key] = v
		}
		found = true
	}
	return u, factor, found
}

func (s *Plugin) Normalize(snap plugin.UpstreamSnapshot) ([]plugin.Observation, error) {
	groups, e := catalog(snap.Catalog)
	if e != nil {
		return nil, e
	}
	var quotes []pricewatch.MediaQuote
	if json.Unmarshal(snap.Raw, &quotes) != nil {
		return nil, errInvalid
	}
	var obs []plugin.Observation
	for _, q := range quotes {
		if q.Kind() == "" {
			continue
		}
		p, err := s.compile(q, groups, snap.Catalog.USDToCNYRate)
		if err != nil {
			return nil, err
		}
		if len(p.MediaPrice) == 0 {
			continue
		}
		o := plugin.Observation{SKU: "media:" + q.Provider + ":" + q.ModelID, Model: q.ModelID, Tier: q.ModelID, Detail: plugin.JSON(q), Risk: plugin.L2, SnapshotHash: s.TariffHash(p)}
		o.Capability = o.SnapshotHash
		for _, tier := range slices.Sorted(maps.Keys(q.Costs)) {
			o.Costs = append(o.Costs, N(q.Costs[tier]))
		}
		obs = append(obs, o)
	}
	return obs, nil
}

func (s *Plugin) Propose(_ context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	groups, e := catalog(c)
	if e != nil {
		return nil, e
	}
	var ps []plugin.Proposal
	for _, o := range obs {
		var q pricewatch.MediaQuote
		if plugin.Strict(o.Detail, &q) != nil || q.Kind() == "" || q.ModelID != o.Model || o.SKU != "media:"+q.Provider+":"+o.Model {
			return nil, errInvalid
		}
		p, err := s.compile(q, groups, c.USDToCNYRate)
		if err != nil {
			return nil, err
		}
		if len(p.MediaPrice) == 0 || s.TariffHash(p) != o.SnapshotHash {
			continue
		}
		p.Observations = []plugin.Observation{o}
		p.Risk = max(p.Risk, o.Risk)
		ps = append(ps, p)
	}
	return ps, nil
}

func revisionKey(id int64, model string) string { return fmt.Sprintf("%d:%s", id, model) }
