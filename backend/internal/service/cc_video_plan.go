package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	CCVideoModel                                             = "seedance-2.5"
	CCVideoPortraitModel                                     = "seedance-2.5-portrait"
	CCVideoOrigin                                            = "https://api.meaicc.com"
	OpenAIEndpointCapabilityCCVideo OpenAIEndpointCapability = "cc_video"
)

var ErrCCQuoteChanged = errors.New("CC video quote or route changed; refresh and confirm again")

func IsCCVideoModel(model string) bool { return model == CCVideoModel || model == CCVideoPortraitModel }
func IsCCVideoGroup(g *Group) bool {
	return isVideoStudioModelOnly(g) && !slices.ContainsFunc(g.ModelAllowlist.Models, func(id string) bool { return !IsCCVideoModel(id) })
}
func configuredCCGroup(cfg *config.Config, g *Group) bool {
	return cfg != nil && g != nil && g.ID > 0 && (isConfiguredUnifiedVideoGroup(cfg, g) || (g.ID == cfg.Gateway.CCVideoGroupID && IsCCVideoGroup(g)))
}
func (a *Account) ccOrigin() bool {
	base := strings.TrimSuffix(strings.TrimSpace(a.GetCredential("base_url")), "/")
	return strings.EqualFold(base, CCVideoOrigin) || strings.EqualFold(base, CCVideoOrigin+"/v1")
}
func (a *Account) supportsCCVideo() bool {
	if a == nil || a.IsShadow() || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || !a.ccOrigin() {
		return false
	}
	if flag, exists := a.Extra["openai_cc_video_supported"]; exists {
		return flag == true
	}
	caps, _ := a.openAIEndpointCapabilitySet()
	return caps["cc_video"]
}

// A configured mapping is an exact SKU allowlist, never a model rewrite.
func (a *Account) ccAllows(sku string) bool {
	raw := a.Credentials["model_mapping"]
	if raw == nil {
		return true
	}
	switch m := raw.(type) {
	case map[string]any:
		return len(m) == 0 || m[sku] == sku
	case map[string]string:
		return len(m) == 0 || m[sku] == sku
	}
	return false
}

type ccSKU struct{ Tier, ID string }

// The admin editor exposes the original eight/four tiers, not live alternatives.
var ccSKUs = func() map[string][]ccSKU {
	base := make(map[string][]ccSKU)
	for model, candidates := range ccCandidates {
		for _, c := range candidates {
			if !c.LiveOnly {
				base[model] = append(base[model], ccSKU{Tier: c.PriceTier, ID: c.ID})
			}
		}
	}
	return base
}()
var ccRatios = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}
var ccSizes = map[string][]string{
	"480p":  append(goodPutWan480Sizes[:], "1120x480"),
	"720p":  append(goodPutWan720Sizes[:], "1680x720"),
	"1080p": append(goodPutWan1080Sizes[:], "2520x1080"),
}

func ccCanvas(model, size string) (string, string) {
	if !IsCCVideoModel(model) {
		return "", ""
	}
	if size == "" {
		size = goodPutWanDefaultSize
	}
	for _, tier := range mediaStudioVideoOfficialTiers(model) {
		if i := slices.Index(ccSizes[tier], size); i >= 0 {
			return tier, ccRatios[i]
		}
	}
	return "", ""
}

type CCVideoPlan struct {
	LogicalModel, UpstreamModel, Resolution, Ratio string
	Seconds                                        int
	HasReferenceVideo                              bool
	BillingUnit                                    string
	BillingQuantity                                int
	UnitPrice, FinalAmount                         float64
	Currency, PriceRevision, RouteRevision         string
	AccountID                                      int64
}

func ValidCCReservation(j DurableVideoJob, g *Group, factor float64, accounts []VideoStudioCatalogueAccount) bool {
	p := j.CCPlan
	if !isVideoStudioModelOnly(g) || !slices.Contains(g.ModelAllowlist.Models, j.Model) || !IsCCVideoModel(j.Model) || j.GroupID != g.ID || j.Multiplier != factor || j.RelayOrigin != CCVideoOrigin {
		return false
	}
	idx := slices.Index(ccRatios, p.Ratio)
	if idx < 0 || len(ccSizes[j.Resolution]) <= idx {
		return false
	}
	plan, quote, ok := ResolveCCVideoQuote(&APIKey{UserID: j.UserID, Group: g}, j.Model, ccSizes[j.Resolution][idx], j.Seconds, p.HasReferenceVideo, factor, accounts)
	_, reference := ccAmount(plan.UnitPrice, plan.BillingQuantity, 1)
	return ok && quote == j.CCQuoteID && reference == j.ReferenceAmount && plan == p && plan.AccountID == j.AccountID && plan.FinalAmount == j.HoldAmount && plan.Currency == j.Currency
}

type ccOffer struct {
	SKU      ccCandidate
	Price    float64
	Accounts []int64
}
type ccTariff struct {
	model, priceRevision, routeRevision string
	factor                              float64
	offers                              []ccOffer
}

func ccHash(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func ccPriceTable(g *Group, model string, factor float64, accounts []VideoStudioCatalogueAccount) ccTariff {
	t := ccTariff{model: model, factor: factor}
	card := matchGroupModelPricing(g, model)
	if !finitePositiveVideoCost(factor) || card == nil || card.BillingMode != BillingModeVideo || card.Currency != PricingCurrencyCNY || !slices.Equal(card.Models, []string{model}) {
		return t
	}
	prices := map[string]float64{}
	for _, v := range card.Intervals {
		if _, dupe := prices[v.TierLabel]; dupe {
			return t
		}
		if v.PerRequestPrice != nil && finitePositiveVideoCost(*v.PerRequestPrice) {
			prices[v.TierLabel] = *v.PerRequestPrice
		}
	}
	snapshot, cooldown := currentCCVideoCatalog()
	now := time.Now()
	effective := make(map[string]float64)
	for _, sku := range ccCandidates[model] {
		price := prices[sku.PriceTier]
		if price <= 0 || now.Before(cooldown[sku.ID]) || (snapshot == nil && sku.LiveOnly) {
			continue
		}
		if snapshot != nil {
			entry, active := snapshot.Models[sku.ID]
			if !active {
				continue
			}
			if !entry.SupportsReferenceVideo {
				sku.VideoScope = "nv"
			}
			price = ccLivePrice(price, entry.ModelPrice, snapshot.DefaultGroupRatio, sku.BaseUpstreamPrice)
			if price <= 0 {
				continue
			}
		}
		effective[sku.ID] = price
		o := ccOffer{SKU: sku, Price: price}
		for i := range accounts {
			a := &accounts[i]
			if a.ID > 0 && a.HasAPIKey && a.IsSchedulable() && a.supportsCCVideo() && a.ccAllows(sku.ID) {
				o.Accounts = append(o.Accounts, a.ID)
			}
		}
		slices.Sort(o.Accounts)
		t.offers = append(t.offers, o)
	}
	t.priceRevision = ccHash([]any{"cc-cny-v2", model, effective, factor})
	t.routeRevision = ccHash([]any{"cc-v1", CCVideoOrigin, g.ID, t.offers})
	return t
}

func ccDecimal(n float64) *big.Rat {
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'f', -1, 64))
	return r
}

// All inputs are validated decimal prices/ratios. Round only the final unit price.
func ccLivePrice(card, live, ratio, base float64) float64 {
	if !finitePositiveVideoCost(card) || !finitePositiveVideoCost(live) || !finitePositiveVideoCost(ratio) || !finitePositiveVideoCost(base) {
		return 0
	}
	v := ccDecimal(card)
	v.Mul(v, ccDecimal(live)).Mul(v, ccDecimal(ratio)).Quo(v, ccDecimal(base))
	price, err := strconv.ParseFloat(v.FloatString(4), 64)
	if err != nil || !finitePositiveVideoCost(price) {
		return 0
	}
	return price
}

// Compute once at the ledger's 8-decimal precision, without a USD conversion.
func ccAmount(price float64, quantity int, factor float64) (int64, float64) {
	if !finitePositiveVideoCost(price) || !finitePositiveVideoCost(factor) || quantity <= 0 {
		return 0, 0
	}
	v := big.NewRat(int64(quantity)*100000000, 1)
	for _, n := range []float64{price, factor} {
		v.Mul(v, ccDecimal(n))
	}
	v.Add(v, big.NewRat(1, 2))
	u := new(big.Int).Quo(v.Num(), v.Denom())
	if !u.IsInt64() {
		return 0, 0
	}
	return u.Int64(), float64(u.Int64()) / 1e8
}
func ResolveCCVideoPlan(g *Group, model, size string, seconds int, hasVideo bool, factor float64, accounts []VideoStudioCatalogueAccount) (CCVideoPlan, bool) {
	return ccPriceTable(g, model, factor, accounts).resolve(size, seconds, hasVideo)
}

// ResolveCCVideoQuote binds a price and its hidden routing snapshot to the same catalogue.
func ResolveCCVideoQuote(k *APIKey, model, size string, seconds int, hasVideo bool, factor float64, accounts []VideoStudioCatalogueAccount) (CCVideoPlan, string, bool) {
	if k == nil || k.Group == nil {
		return CCVideoPlan{}, "", false
	}
	t := ccPriceTable(k.Group, model, factor, accounts)
	p, ok := t.resolve(size, seconds, hasVideo)
	if !ok {
		return CCVideoPlan{}, "", false
	}
	return p, t.catalogue(k).ForReferenceVideo(hasVideo).QuoteID, true
}

func (t ccTariff) resolve(size string, seconds int, hasVideo bool) (CCVideoPlan, bool) {
	var best CCVideoPlan
	res, ratio := ccCanvas(t.model, size)
	if res == "" || seconds < 5 || seconds > 30 {
		return best, false
	}
	var lowest int64
	for _, o := range t.offers {
		unit := o.SKU.Unit
		if o.SKU.Resolution != res || len(o.Accounts) == 0 || o.SKU.VideoScope == "av" && !hasVideo || o.SKU.VideoScope == "nv" && hasVideo {
			continue
		}
		qty := seconds
		if unit == "request" {
			qty = 1
		}
		cost, total := ccAmount(o.Price, qty, t.factor)
		if cost == 0 || lowest > 0 && (cost > lowest || cost == lowest && ((best.BillingUnit == "second" && unit != "second") || best.BillingUnit == unit && best.UpstreamModel <= o.SKU.ID)) {
			continue
		}
		lowest = cost
		best = CCVideoPlan{LogicalModel: t.model, UpstreamModel: o.SKU.ID, Resolution: res, Ratio: ratio, Seconds: seconds, HasReferenceVideo: hasVideo, BillingUnit: unit, BillingQuantity: qty, UnitPrice: o.Price, FinalAmount: total, Currency: PricingCurrencyCNY, PriceRevision: t.priceRevision, RouteRevision: t.routeRevision, AccountID: o.Accounts[0]}
	}
	return best, lowest > 0
}
func (t ccTariff) catalogue(k *APIKey) VideoStudioModel {
	m := studioModel(t.model)
	m.GroupID = k.Group.ID
	m.KeyID = k.ID
	m.Currency = PricingCurrencyCNY
	m.BillingStrategy = "auto_optimal"
	m.SizeQuotes = map[string]map[int]float64{}
	m.ReferenceVideoSizeQuotes = map[string]map[int]float64{}
	var sizes []string
	// The tariff varies by resolution, never by aspect ratio.
	byTier := map[string]map[int]float64{}
	for _, size := range m.Sizes {
		tier, _ := ccCanvas(t.model, size)
		for _, video := range []bool{false, true} {
			table := m.SizeQuotes
			if video {
				table = m.ReferenceVideoSizeQuotes
			}
			key := tier + strconv.FormatBool(video)
			if row, ready := byTier[key]; ready {
				if len(row) > 0 {
					table[size] = row
				}
				continue
			}
			for sec := m.MinSeconds; sec <= m.MaxSeconds; sec++ {
				if plan, ok := t.resolve(size, sec, video); ok {
					if table[size] == nil {
						table[size] = map[int]float64{}
					}
					table[size][sec] = plan.FinalAmount
				}
			}
			byTier[key] = table[size]
		}
		if len(m.SizeQuotes[size])+len(m.ReferenceVideoSizeQuotes[size]) > 0 {
			sizes = append(sizes, size)
		}
	}
	m.Sizes = sizes
	m.Quotes = m.SizeQuotes[goodPutWanDefaultSize]
	if m.Quotes == nil {
		m.Quotes = map[int]float64{}
	}
	// The version, full candidate set and deterministic tie-break rule commit to
	// every winning SKU even when an account change has no effect on price.
	digest := func(video bool, quotes map[string]map[int]float64) string {
		return ccHash([]any{"cc-optimal-v1", k.UserID, m.GroupID, m.ID, video, t.priceRevision, t.routeRevision, ccRatios, ccSizes, quotes})
	}
	m.QuoteID = digest(false, m.SizeQuotes)
	m.ReferenceVideoQuoteID = digest(true, m.ReferenceVideoSizeQuotes)
	return m
}
func (m VideoStudioModel) ForReferenceVideo(video bool) VideoStudioModel {
	if video && IsCCVideoModel(m.ID) {
		m.SizeQuotes = m.ReferenceVideoSizeQuotes
		m.QuoteID = m.ReferenceVideoQuoteID
		m.Quotes = m.SizeQuotes[goodPutWanDefaultSize]
	}
	return m
}
