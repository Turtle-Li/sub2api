package rewards

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/lib/pq"
)

type CardSource string

const (
	cardAPI         CardSource = "api_usage"
	cardImage       CardSource = "image_usage"
	cardFarm        CardSource = "farm_harvest"
	cardCheckin     CardSource = "checkin"
	cardLottery     CardSource = "lottery"
	cardMinigame    CardSource = "minigame"
	cardPackAll     CardSource = "pack_all"
	cardPackSeries  CardSource = "pack_series"
	cardPackPremium CardSource = "pack_premium"
	cardPackGift    CardSource = "pack_gift"
	cardAdmin       CardSource = "admin_grant"
)

type CardCatalogItem struct {
	CardID       string   `json:"card_id"`
	SeriesKey    string   `json:"series_key"`
	Code         string   `json:"code"`
	Name         string   `json:"name"`
	Rarity       string   `json:"rarity"`
	Lore         string   `json:"lore"`
	Sources      []string `json:"sources"`
	ImageKey     string   `json:"image_key"`
	ImageVersion int      `json:"image_version"`
	PopoutMode   string   `json:"popout_mode"`
	HasPopout    bool     `json:"has_popout"`
	SortOrder    int      `json:"sort_order"`
	Enabled      bool     `json:"enabled"`
}

const cardCatalogColumns = `card_id,series_key,code,name,rarity,lore,sources,image_key,image_version,popout_mode,has_popout,sort_order,enabled`

func (c *CardCatalogItem) destinations() []any {
	return []any{&c.CardID, &c.SeriesKey, &c.Code, &c.Name, &c.Rarity, &c.Lore, pq.Array(&c.Sources), &c.ImageKey, &c.ImageVersion, &c.PopoutMode, &c.HasPopout, &c.SortOrder, &c.Enabled}
}

type cardSnapshot struct {
	revision              int64
	cfg                   CardConfig
	loc                   *time.Location
	enabled, usageEnabled bool
	sourceEnabled         map[CardSource]bool
	byID                  map[string]*CardCatalogItem
	activeSeries          map[string]bool
	total                 int
	totalsBySeries        map[string]int
	totalsByRarity        map[string]int
	series                []CardSeriesConfig
	catalogJSON           json.RawMessage
	curveLog              []float64
	profiles              map[CardSource]cardProfile
	seriesProfiles        map[string]cardProfile
	odds                  RewardData
}

type cardSeriesPool struct {
	cards  []*CardCatalogItem
	weight float64
}

type cardRarityPool struct {
	rarity              string
	series              []cardSeriesPool
	seriesTotal, weight float64
}

type cardProfile struct {
	rarity []cardRarityPool
	total  float64
}

func buildCardProfile(pools map[string]map[string][]*CardCatalogItem, series []CardSeriesConfig, rarityWeights, weights map[string]float64, fixed string) cardProfile {
	build := func(uniform bool) (p cardProfile) {
		for _, rarity := range cardRarities {
			r := cardRarityPool{rarity: rarity, weight: rarityWeights[rarity]}
			if r.weight <= 0 {
				continue
			}
			for _, v := range series {
				if fixed != "" && v.Key != fixed {
					continue
				}
				cards := pools[rarity][v.Key]
				if len(cards) == 0 {
					continue
				}
				w := 1.0
				if !uniform && weights != nil {
					w = weights[v.Key]
				}
				if w <= 0 {
					continue
				}
				r.series = append(r.series, cardSeriesPool{cards, w})
				r.seriesTotal += w
			}
			if r.seriesTotal > 0 {
				p.rarity = append(p.rarity, r)
				p.total += r.weight
			}
		}
		return p
	}
	p := build(false)
	if p.total == 0 && weights != nil {
		return build(true)
	}
	return p
}

func (p cardProfile) odds(all bool) map[string]float64 {
	out := make(map[string]float64, len(cardRarities))
	if all {
		for _, r := range cardRarities {
			out[r] = 0
		}
	}
	for _, r := range p.rarity {
		out[r.rarity] = r.weight / p.total
	}
	return out
}

func cardRandom() (float64, error) {
	n, err := rewardRandom(1 << 53)
	return float64(n) / (1 << 53), err
}

func pickCard(p cardProfile, rng func() (float64, error)) (*CardCatalogItem, error) {
	if p.total <= 0 {
		return nil, rewardConflict("SERIES_UNAVAILABLE", "No eligible cards are available")
	}
	u, err := rng()
	if err != nil {
		return nil, err
	}
	r := p.rarity[len(p.rarity)-1]
	for _, candidate := range p.rarity {
		if u*p.total < candidate.weight {
			r = candidate
			break
		}
		u -= candidate.weight / p.total
	}
	u, err = rng()
	if err != nil {
		return nil, err
	}
	s := r.series[len(r.series)-1]
	for _, candidate := range r.series {
		if u*r.seriesTotal < candidate.weight {
			s = candidate
			break
		}
		u -= candidate.weight / r.seriesTotal
	}
	u, err = rng()
	if err != nil {
		return nil, err
	}
	return s.cards[min(len(s.cards)-1, int(u*float64(len(s.cards))))], nil
}

func newCardSnapshot(v RewardConfigView, catalog []CardCatalogItem) (*cardSnapshot, error) {
	cfg := v.Config.Cards
	loc, err := time.LoadLocation(v.Config.Timezone)
	if err != nil {
		return nil, err
	}
	if cfg.Series == nil {
		cfg = defaultCardConfig()
		cfg.Enabled = false
	}
	if err = cfg.validate(v.Config.Farm.Crops); err != nil {
		return nil, err
	}
	s := &cardSnapshot{revision: v.Revision, cfg: cfg, loc: loc, enabled: v.Config.Enabled && cfg.Enabled,
		byID: make(map[string]*CardCatalogItem, len(catalog)), series: append([]CardSeriesConfig(nil), cfg.Series...),
		activeSeries: make(map[string]bool, len(cfg.Series)), totalsBySeries: make(map[string]int), totalsByRarity: make(map[string]int),
		profiles: make(map[CardSource]cardProfile), seriesProfiles: make(map[string]cardProfile), sourceEnabled: make(map[CardSource]bool)}
	for _, series := range s.series {
		s.activeSeries[series.Key] = series.Enabled
	}
	sort.Slice(s.series, func(i, j int) bool {
		a, b := s.series[i], s.series[j]
		if a.SortOrder == b.SortOrder {
			return a.Key < b.Key
		}
		return a.SortOrder < b.SortOrder
	})
	s.usageEnabled = s.enabled && cfg.Sources.API.Enabled && cfg.Sources.API.DailySoftCap > 0
	s.sourceEnabled[cardAPI] = s.usageEnabled
	s.sourceEnabled[cardImage] = s.usageEnabled
	s.sourceEnabled[cardFarm] = s.enabled && v.Config.FarmEnabled && cfg.Sources.Farm.Enabled && cfg.Sources.Farm.DailySoftCap > 0
	s.sourceEnabled[cardCheckin] = s.enabled && v.Config.CheckinEnabled && cfg.Sources.Checkin.Enabled
	s.sourceEnabled[cardLottery] = s.enabled && v.Config.LotteryEnabled && cfg.Sources.Lottery.Enabled
	s.sourceEnabled[cardMinigame] = s.enabled && v.Config.MinigamesEnabled && v.Config.Minigames.DailyClaimEnabled && cfg.Sources.Minigame.Enabled
	for _, point := range cfg.Sources.API.Curve {
		s.curveLog = append(s.curveLog, math.Log10(point.Amount))
	}
	pool := make(map[string]map[string][]*CardCatalogItem)
	for i := range catalog {
		item := &catalog[i]
		s.byID[item.CardID] = item
		if !s.active(item) {
			continue
		}
		s.total++
		s.totalsBySeries[item.SeriesKey]++
		s.totalsByRarity[item.Rarity]++
		if pool[item.Rarity] == nil {
			pool[item.Rarity] = make(map[string][]*CardCatalogItem)
		}
		pool[item.Rarity][item.SeriesKey] = append(pool[item.Rarity][item.SeriesKey], item)
	}
	for source, weights := range map[CardSource]map[string]float64{cardAPI: cfg.Sources.API.SeriesWeights, cardFarm: cfg.Sources.Farm.SeriesWeights, cardCheckin: cfg.Sources.Checkin.SeriesWeights, cardLottery: cfg.Sources.Lottery.SeriesWeights, cardMinigame: cfg.Sources.Minigame.SeriesWeights, cardPackAll: nil} {
		s.profiles[source] = buildCardProfile(pool, s.series, cfg.RarityWeights, weights, "")
	}
	s.profiles[cardImage] = s.profiles[cardAPI]
	s.profiles[cardPackGift] = s.profiles[cardPackAll]
	s.profiles[cardPackPremium] = buildCardProfile(pool, s.series, cfg.Packs.Premium.RarityWeights, nil, "")
	for _, v := range s.series {
		s.seriesProfiles[v.Key] = buildCardProfile(pool, s.series, cfg.RarityWeights, nil, v.Key)
	}
	descriptions := make([]RewardData, 0, 6)
	for _, src := range []CardSource{cardAPI, cardImage, cardFarm, cardCheckin, cardLottery, cardMinigame} {
		if !s.sourceEnabled[src] {
			continue
		}
		var desc string
		switch src {
		case cardAPI, cardImage:
			desc = fmt.Sprintf("单次消费 1.00 额度约 %.2f%%（累计约 10–14 额度期望掉落 1 张），共享每日软上限 %d 张", s.usageChance(1.0, src == cardImage)*100, cfg.Sources.API.DailySoftCap)
		case cardFarm:
			desc = fmt.Sprintf("每块收获独立判定，默认 %.2f%%，每日软上限 %d 张", cfg.Sources.Farm.DefaultChance*100, cfg.Sources.Farm.DailySoftCap)
		case cardCheckin:
			desc = fmt.Sprintf("每日 %.2f%%，满签节点 %.2f%%", cfg.Sources.Checkin.DailyChance*100, cfg.Sources.Checkin.StreakNodeChance*100)
		case cardLottery:
			desc = fmt.Sprintf("每次抽奖 %.2f%%", cfg.Sources.Lottery.Chance*100)
		case cardMinigame:
			desc = fmt.Sprintf("每日打卡 %.2f%%", cfg.Sources.Minigame.Chance*100)
		}
		descriptions = append(descriptions, RewardData{"source": src, "description": desc})
	}
	s.odds = RewardData{"holo_chance": cfg.HoloChance, "rarity": s.profiles[cardPackAll].odds(true), "premium_rarity": s.profiles[cardPackPremium].odds(false), "sources": descriptions}
	s.catalogJSON, err = json.Marshal(catalog)
	return s, err
}

func (s *cardSnapshot) active(c *CardCatalogItem) bool {
	return c != nil && c.Enabled && s.activeSeries[c.SeriesKey]
}

func (s *cardSnapshot) usageChance(amount float64, image bool) float64 {
	if !(amount > 0) || math.IsInf(amount, 0) {
		return 0
	}
	c := s.cfg.Sources.API
	points := c.Curve
	p := points[len(points)-1].Chance
	if amount <= points[0].Amount {
		p = points[0].Chance * (amount / points[0].Amount)
	} else {
		for i := 1; i < len(points); i++ {
			if amount <= points[i].Amount {
				a, b := points[i-1], points[i]
				width := s.curveLog[i] - s.curveLog[i-1]
				if width == 0 {
					p = b.Chance
				} else {
					p = a.Chance + (b.Chance-a.Chance)*(math.Log10(amount)-s.curveLog[i-1])/width
				}
				break
			}
		}
	}
	if image {
		p *= c.ImageMultiplier
	}
	return min(p, c.MaxChance)
}

func (s *CardCollectionService) reload(ctx context.Context, force bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if cur := s.snap.Load(); cur != nil && !force {
		var revision int64
		if err := s.db.QueryRowContext(ctx, `SELECT revision FROM reward_system_configs WHERE id=1`).Scan(&revision); err != nil {
			return err
		}
		if revision == cur.revision {
			return nil
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	v, err := loadRewardConfig(ctx, tx, false)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+cardCatalogColumns+` FROM reward_card_catalog ORDER BY series_key,sort_order,card_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	catalog := make([]CardCatalogItem, 0)
	for rows.Next() {
		var item CardCatalogItem
		if err = rows.Scan(item.destinations()...); err != nil {
			return err
		}
		catalog = append(catalog, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	snap, err := newCardSnapshot(v, catalog)
	if err != nil {
		return err
	}
	for {
		old := s.snap.Load()
		if old != nil && old.revision >= snap.revision {
			return nil
		}
		if s.snap.CompareAndSwap(old, snap) {
			return nil
		}
	}
}
