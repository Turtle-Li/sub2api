package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type dispatchMediaPriceUpdate struct {
	Group            int64              `json:"group_id"`
	Expected         int64              `json:"expected_pricing_revision"`
	ExpectedCardHash string             `json:"expected_card_hash"`
	TargetStorage    string             `json:"target_storage"`
	BillingMode      string             `json:"billing_mode,omitempty"`
	Currency         string             `json:"currency"`
	PerRequestPrice  *float64           `json:"per_request_price,omitempty"`
	Tiers            map[string]float64 `json:"tiers,omitempty"`
}

type dispatchMediaPrice struct {
	Provider         string                     `json:"provider"`
	ModelID          string                     `json:"model_id"`
	UpstreamCurrency string                     `json:"upstream_currency"`
	UpstreamCosts    map[string]float64         `json:"upstream_costs"`
	Updates          []dispatchMediaPriceUpdate `json:"group_updates"`
}

const (
	mediaCardStorage  = "model_pricing"
	mediaVideoStorage = "video_model_prices"
)

// This is a write boundary, not the set of models accepted by the generation APIs.
func dispatchMediaKind(id string) string {
	switch id {
	case "suno-v6", "suno-v6.1", "suno-v6.1-wild", "suno-v6-wild", "suno-v6-mini":
		return "bgm"
	case KieSeedream55Model, KieWan27ImageProModel, GoodPutWanImageModel:
		return "image"
	case GoodPutH3Model, GoodPutH3FastModel, GoodPutWan27T2VModel, GoodPutWan27I2VModel, GoodPutWan27R2VModel, GoodPutWanVideoModel, GoodPutWanVideoPrimeModel:
		return "video"
	}
	if resolveDefaultKieSunoUpstream(id) != "" {
		return "bgm"
	}
	return ""
}

func dispatchMediaRate(ctx context.Context, settings *SettingService) (float64, error) {
	if settings == nil || settings.settingRepo == nil {
		return DefaultPricingCurrencySettings().USDToCNYRate, nil
	}
	// Bypass the 15s display cache: an approval may straddle a rate change.
	policy, err := settings.readPricingCurrencySettings(ctx)
	return policy.USDToCNYRate, err
}

type dispatchMediaGroupView struct {
	ID               int64                         `json:"group_id"`
	Name             string                        `json:"name"`
	Managed          bool                          `json:"dispatch_managed"`
	Revision         int64                         `json:"pricing_revision"`
	Rate             float64                       `json:"rate_multiplier"`
	ImageIndependent bool                          `json:"image_rate_independent"`
	ImageRate        float64                       `json:"image_rate_multiplier"`
	VideoIndependent bool                          `json:"video_rate_independent"`
	VideoRate        float64                       `json:"video_rate_multiplier"`
	MinRate          float64                       `json:"min_rate_factor"`
	MinImage         float64                       `json:"min_image_factor"`
	MinVideo         float64                       `json:"min_video_factor"`
	AllowEnabled     bool                          `json:"allowlist_enabled"`
	AllowModels      []string                      `json:"allowlist_models"`
	Cards            []dispatchMap                 `json:"media_price_cards"`
	Prices           map[string]map[string]float64 `json:"video_model_prices"`
	Hashes           map[string]string             `json:"video_model_price_hashes"`
}

type dispatchMediaGroup struct {
	dispatchMediaGroupView
	pricing             []ChannelModelPricing
	rawCards, rawPrices json.RawMessage
}

func (g dispatchMediaGroup) view() dispatchMediaGroupView {
	v := g.dispatchMediaGroupView
	v.Cards = []dispatchMap{}
	for _, c := range g.pricing {
		for _, id := range c.Models {
			if dispatchMediaKind(id) == "" {
				continue
			}
			owner := c.ManagedBy
			if owner == "" {
				owner = "manual"
			}
			tiers := tiersOf(&c)
			maps.DeleteFunc(tiers, func(k string, _ float64) bool { return strings.TrimSpace(k) == "" })
			v.Cards = append(v.Cards, dispatchMap{
				"model_id": id, "billing_mode": c.BillingMode, "currency": c.Currency, "managed_by": owner,
				"pricing_revision": g.Revision, "card_revision": c.PricingRevision, "card_hash": ccHash(c),
				"locked_until": c.LockedUntil, "per_request_price": c.PerRequestPrice, "tiers": tiers,
			})
		}
	}
	v.Prices, v.Hashes = map[string]map[string]float64{}, map[string]string{}
	for id, tiers := range g.Prices {
		if dispatchMediaKind(id) != "" && tiers != nil {
			v.Prices[id], v.Hashes[id] = tiers, ccHash(tiers)
		}
	}
	return v
}

func (g dispatchMediaGroup) controlled() bool {
	known := func(id string) bool { return dispatchMediaKind(id) != "" }
	if slices.ContainsFunc(g.AllowModels, known) {
		return true
	}
	for _, c := range g.pricing {
		if slices.ContainsFunc(c.Models, known) {
			return true
		}
	}
	for id := range g.Prices {
		if known(id) {
			return true
		}
	}
	return false
}

func dispatchMediaGroups(ctx context.Context, q dispatchDB, ids []int64, lock bool) (map[int64]dispatchMediaGroup, error) {
	query := `SELECT g.id,g.name,g.dispatch_managed,g.pricing_revision,g.rate_multiplier,
 g.image_rate_independent,COALESCE(g.image_rate_multiplier,1),g.video_rate_independent,COALESCE(g.video_rate_multiplier,1),
 LEAST(g.rate_multiplier,COALESCE((SELECT min(u.rate_multiplier) FROM user_group_rate_multipliers u WHERE u.group_id=g.id),g.rate_multiplier)),
 COALESCE(g.models_list_config,'{}'),COALESCE(g.model_pricing,'[]'),COALESCE(g.video_model_prices,'{}')
 FROM groups g WHERE g.deleted_at IS NULL AND g.platform='openai' AND g.status='active' AND g.subscription_type='standard'`
	var args []any
	if ids != nil {
		query += ` AND g.id=ANY($1::bigint[])`
		args = append(args, pq.Array(ids))
	}
	query += ` ORDER BY g.id`
	if lock {
		query += ` FOR UPDATE OF g`
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := map[int64]dispatchMediaGroup{}
	for rows.Next() {
		var g dispatchMediaGroup
		var allow GroupModelAllowlist
		var a, cards, prices []byte
		if err = rows.Scan(&g.ID, &g.Name, &g.Managed, &g.Revision, &g.Rate, &g.ImageIndependent, &g.ImageRate, &g.VideoIndependent, &g.VideoRate, &g.MinRate, &a, &cards, &prices); err != nil {
			return nil, err
		}
		if json.Unmarshal(a, &allow) != nil || json.Unmarshal(cards, &g.pricing) != nil || json.Unmarshal(prices, &g.Prices) != nil {
			return nil, errors.New("invalid media group pricing")
		}
		g.AllowEnabled, g.AllowModels = allow.Enabled, append([]string{}, allow.Models...)
		if !g.controlled() {
			continue
		}
		g.rawCards, g.rawPrices = cards, prices
		g.MinImage, g.MinVideo = g.MinRate, g.MinRate
		if g.ImageIndependent {
			g.MinImage = g.ImageRate
		}
		if g.VideoIndependent {
			g.MinVideo = g.VideoRate
		}
		groups[g.ID] = g
	}
	return groups, rows.Err()
}

// No wildcard, alias or duplicate may authorize a write to a different card.
func (g dispatchMediaGroup) card(id string) *ChannelModelPricing {
	var card *ChannelModelPricing
	for i := range g.pricing {
		for _, model := range g.pricing[i].Models {
			if normalizeChannelPricingModelName(model) == id {
				if model != id || card != nil {
					return nil
				}
				card = &g.pricing[i]
			}
		}
	}
	return card
}

func (g dispatchMediaGroup) hash(id, storage string) string {
	if storage == mediaVideoStorage {
		if tiers := g.Prices[id]; tiers != nil {
			return ccHash(tiers)
		}
	} else if c := g.card(id); c != nil {
		return ccHash(c)
	}
	return ""
}

func mediaCurrency(c string) bool  { return c == PricingCurrencyUSD || c == PricingCurrencyCNY }
func mediaPositive(n float64) bool { return n > 0 && !math.IsInf(n, 0) }

func (u dispatchMediaPriceUpdate) valid(kind string) bool {
	if !mediaCurrency(u.Currency) || u.Group <= 0 || (u.PerRequestPrice == nil && len(u.Tiers) == 0) {
		return false
	}
	if u.PerRequestPrice != nil && (!mediaPositive(*u.PerRequestPrice) || *u.PerRequestPrice > 10000) {
		return false
	}
	seen := map[string]bool{}
	for k, v := range u.Tiers {
		if strings.TrimSpace(k) != k || k == "" || seen[strings.ToLower(k)] || !mediaPositive(v) || v > 10000 {
			return false
		}
		if u.TargetStorage == mediaVideoStorage {
			if tier, ok := LookupVideoBillingResolution(k); !ok || tier != k {
				return false
			}
		}
		seen[strings.ToLower(k)] = true
	}
	mode := BillingMode(u.BillingMode)
	if u.TargetStorage == mediaVideoStorage {
		return kind == "video" && u.Currency == PricingCurrencyUSD && u.PerRequestPrice == nil && (mode == "" || mode == BillingModeVideo)
	}
	if u.TargetStorage != mediaCardStorage {
		return false
	}
	switch kind {
	case "bgm":
		return mode == BillingModePerRequest
	case "image":
		return u.Currency == PricingCurrencyCNY && (mode == BillingModeImage || mode == BillingModePerRequest)
	case "video":
		return mode == BillingModeVideo
	}
	return false
}

func (p *dispatchPlan) checkMediaPrice(ctx context.Context, q dispatchDB, settings *SettingService, b dispatchProposal) error {
	m := b.MediaPrice
	if b.Action != "update_media_price" || m == nil || b.Video != nil || b.LLM != nil || !mediaCurrency(m.UpstreamCurrency) || len(m.UpstreamCosts) == 0 || len(m.Updates) < 1 || len(m.Updates) > 64 {
		return invalidDispatch()
	}
	kind := dispatchMediaKind(m.ModelID)
	allowed := (m.Provider == "kie" && kind != "video") || (m.Provider == "goodput" && (kind == "video" || m.ModelID == GoodPutWanImageModel))
	if kind == "" || !allowed {
		return invalidDispatch()
	}
	costs := make(map[string]float64, len(m.UpstreamCosts))
	for k, v := range m.UpstreamCosts {
		key := strings.ToLower(k)
		if key == "" || strings.TrimSpace(key) != key || !mediaPositive(v) || costs[key] != 0 {
			return invalidDispatch()
		}
		costs[key] = v
	}
	ids := make([]int64, 0, len(m.Updates))
	for _, u := range m.Updates {
		if slices.Contains(ids, u.Group) || !u.valid(kind) {
			return invalidDispatch()
		}
		ids = append(ids, u.Group)
	}
	slices.Sort(ids)
	_, lock := q.(*sql.Tx)
	groups, err := dispatchMediaGroups(ctx, q, ids, lock)
	if err != nil {
		return err
	}
	if lock {
		p.mediaBefore = groups
	}
	rate, err := dispatchMediaRate(ctx, settings)
	if err != nil {
		return err
	}
	p.Risk, p.Eligible, p.SpecHash = "L2", false, ccHash(m)
	p.deny("media_price_requires_l2")
	if b.Requested != "l2" {
		p.block("APPROVAL_REQUIRED")
	}
	p.Margin["usd_to_cny_rate"] = rate
	for _, u := range m.Updates {
		g, found := groups[u.Group]
		if !found {
			p.block("group_not_found")
			continue
		}
		factor := g.MinRate
		switch kind {
		case "image":
			factor = g.MinImage
		case "video":
			factor = g.MinVideo
		}
		if len(p.Revisions.Groups) == 0 || factor < p.Factor {
			p.Factor = factor
		}
		p.Revisions.Groups[fmt.Sprintf("%d:%s", u.Group, m.ModelID)] = g.Revision
		if u.Expected != g.Revision || u.ExpectedCardHash == "" || u.ExpectedCardHash != g.hash(m.ModelID, u.TargetStorage) {
			p.block("REVISION_CONFLICT")
			continue
		}
		if u.TargetStorage == mediaCardStorage {
			card := g.card(m.ModelID)
			if card.LockedUntil != nil && card.LockedUntil.After(time.Now()) {
				p.block("price_card_locked")
			}
			if card.Currency != u.Currency || string(card.BillingMode) != u.BillingMode {
				p.block("price_card_mismatch")
			}
		}
		if !mediaPositive(factor) {
			p.block("invalid_effective_factor")
			continue
		}
		check := func(tier string, price float64) {
			cost := costs[strings.ToLower(tier)]
			if cost == 0 {
				cost = costs["default"]
			}
			if cost == 0 {
				p.block("missing_upstream_cost")
				return
			}
			converted := ccDecimal(cost)
			if m.UpstreamCurrency != u.Currency {
				if u.Currency == PricingCurrencyCNY {
					converted.Mul(converted, ccDecimal(rate))
				} else {
					converted.Quo(converted, ccDecimal(rate))
				}
			}
			sale := new(big.Rat).Mul(ccDecimal(price), ccDecimal(factor))
			ok := sale.Cmp(new(big.Rat).Mul(converted, big.NewRat(13, 10))) >= 0
			checks, _ := p.Margin["primary_checks"].([]dispatchMap)
			p.Margin["primary_checks"] = append(checks, dispatchMap{"group_id": u.Group, "tier": tier, "user_price": price, "currency": u.Currency, "rate": factor, "upstream_cost": cost, "upstream_currency": m.UpstreamCurrency, "ok": ok})
			if !ok {
				p.block("margin_floor_breached")
			}
		}
		if u.PerRequestPrice != nil {
			check("default", *u.PerRequestPrice)
		}
		for _, k := range slices.Sorted(maps.Keys(u.Tiers)) {
			check(k, u.Tiers[k])
		}
	}
	p.Dry = len(p.Blockers) == 0
	return nil
}

type mediaPriceProof struct {
	ModelID string                     `json:"model_id"`
	Groups  map[int64]mediaPriceChange `json:"groups"`
}

type mediaPriceChange struct {
	Storage    string `json:"target_storage"`
	Before     int64  `json:"before_revision"`
	After      int64  `json:"after_revision"`
	BeforeHash string `json:"before_hash"`
	AfterHash  string `json:"after_hash"`
	// Full columns are local compensation guards, not part of the public result or durable proof.
	beforeData, afterData json.RawMessage
}

func (g dispatchMediaGroup) patch(id string, u dispatchMediaPriceUpdate) (mediaPriceChange, error) {
	c := mediaPriceChange{Storage: u.TargetStorage, Before: g.Revision, After: g.Revision + 1, BeforeHash: g.hash(id, u.TargetStorage)}
	if c.BeforeHash == "" || c.BeforeHash != u.ExpectedCardHash || c.Before != u.Expected {
		return c, revisionConflict()
	}
	if u.TargetStorage == mediaVideoStorage {
		prices := maps.Clone(g.Prices)
		prices[id] = maps.Clone(prices[id])
		maps.Copy(prices[id], u.Tiers)
		c.AfterHash = ccHash(prices[id])
		c.beforeData = g.rawPrices
		raw, err := json.Marshal(prices)
		c.afterData = raw
		return c, err
	}
	card := g.card(id).Clone()
	card.Models = []string{id}
	card.PricingRevision = c.After
	if u.PerRequestPrice != nil {
		card.PerRequestPrice = u.PerRequestPrice
	}
	// A partial adjustment must not remove other tiers, change their ordering or
	// discard interval metadata. Matching an existing tier keeps its authored label.
	for _, k := range slices.Sorted(maps.Keys(u.Tiers)) {
		price := u.Tiers[k]
		found := false
		for i := range card.Intervals {
			if strings.EqualFold(card.Intervals[i].TierLabel, k) {
				card.Intervals[i].PerRequestPrice = &price
				found = true
			}
		}
		if !found {
			card.Intervals = append(card.Intervals, PricingInterval{TierLabel: k, PerRequestPrice: &price, SortOrder: len(card.Intervals)})
		}
	}
	c.AfterHash = ccHash(card)
	c.beforeData = g.rawCards
	raw, err := json.Marshal(replaceOrAppendModelPricingCard(g.pricing, id, card))
	c.afterData = raw
	return c, err
}

func (p *mediaPriceProof) write(ctx context.Context, tx *sql.Tx, restore bool) error {
	if _, err := tx.ExecContext(ctx, `SELECT set_config('sub2.dispatch_write','on',true)`); err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(p.Groups)) {
		c := p.Groups[id]
		want, old, data := c.Before, c.beforeData, c.afterData
		if restore {
			want, old, data = c.After, c.afterData, c.beforeData
		}
		// Guard the entire JSONB column too: legacy video price edits may not
		// advance pricing_revision. Restoration still advances the CAS sequence.
		query := `UPDATE groups SET model_pricing=$1::jsonb,pricing_revision=pricing_revision+1,updated_at=now() WHERE id=$2 AND pricing_revision=$3 AND deleted_at IS NULL AND model_pricing=$4::jsonb`
		if c.Storage == mediaVideoStorage {
			query = `UPDATE groups SET video_model_prices=$1::jsonb,pricing_revision=pricing_revision+1,updated_at=now() WHERE id=$2 AND pricing_revision=$3 AND deleted_at IS NULL AND video_model_prices=$4::jsonb`
		}
		result, err := tx.ExecContext(ctx, query, string(data), id, want, string(old))
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return revisionConflict()
		}
	}
	if dispatchMediaKind(p.ModelID) == "video" {
		_, err := tx.ExecContext(ctx, `INSERT INTO video_studio_price_directory(group_id,card) SELECT id,video_studio_directory_card(g) FROM groups g WHERE id=ANY($1::bigint[]) AND video_studio_directory_card(g) IS NOT NULL ON CONFLICT(group_id) DO UPDATE SET card=excluded.card,revision=DEFAULT WHERE video_studio_price_directory.card IS DISTINCT FROM excluded.card`, pq.Array(slices.Sorted(maps.Keys(p.Groups))))
		return err
	}
	return nil
}

func applyMediaPrice(ctx context.Context, tx *sql.Tx, m *dispatchMediaPrice, before map[int64]dispatchMediaGroup, res *dispatchResult) (*mediaPriceProof, error) {
	p := &mediaPriceProof{ModelID: m.ModelID, Groups: map[int64]mediaPriceChange{}}
	for _, u := range m.Updates {
		change, err := before[u.Group].patch(m.ModelID, u)
		if err != nil {
			return nil, err
		}
		p.Groups[u.Group] = change
		res.Groups[fmt.Sprintf("%d:%s", u.Group, m.ModelID)] = change.After
	}
	return p, p.write(ctx, tx, false)
}

func (p *mediaPriceProof) verify(ctx context.Context, q dispatchDB, res dispatchResult, lock bool) (bool, error) {
	if len(p.Groups) == 0 || len(p.Groups) != len(res.Groups) || dispatchMediaKind(p.ModelID) == "" {
		return false, nil
	}
	groups, err := dispatchMediaGroups(ctx, q, slices.Sorted(maps.Keys(p.Groups)), lock)
	if err != nil {
		return false, err
	}
	for id, c := range p.Groups {
		g, found := groups[id]
		if !found || c.After != res.Groups[fmt.Sprintf("%d:%s", id, p.ModelID)] || g.Revision != c.After || c.AfterHash == "" || g.hash(p.ModelID, c.Storage) != c.AfterHash {
			return false, nil
		}
	}
	return true, nil
}

func (p *mediaPriceProof) invalidate(ctx context.Context, s *MediaPublishService) {
	for id := range p.Groups {
		s.invalidatePostCommitCaches(ctx, id, nil, "")
	}
}

func (d *DispatchRuntime) compensateMediaPrice(ctx context.Context, p *mediaPriceProof, res dispatchResult, site, key string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Fence against an idempotent replay proving the write while we compensate.
	if err = savePublicationStatus(ctx, tx, site, key, publicationRolledBack); err != nil {
		return err
	}
	ok, err := p.verify(ctx, tx, res, true)
	if err != nil {
		return err
	}
	if !ok {
		return revisionConflict()
	}
	if err = p.write(ctx, tx, true); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	p.invalidate(ctx, d.publish)
	return nil
}
