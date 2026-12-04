package rewards

import (
	_ "embed"
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

//go:embed rewards_cards_defaults.json
var defaultCardConfigJSON []byte

func defaultCardConfig() CardConfig {
	var cfg CardConfig
	if err := json.Unmarshal(defaultCardConfigJSON, &cfg); err != nil {
		panic(err)
	}
	return cfg
}

var cardRarities = [...]string{"common", "rare", "epic", "legendary", "mythic"}
var cardSeriesKey = regexp.MustCompile(`^[a-z0-9_]{2,32}$`)
var cardIDPattern = regexp.MustCompile(`^[a-z0-9_]{3,48}$`)
var cardImageKey = regexp.MustCompile(`^[a-z0-9_/-]{3,96}$`)

type CardConfig struct {
	Enabled            bool               `json:"enabled"`
	CardAssetsBaseURL  string             `json:"card_assets_base_url"`
	HoloChance         float64            `json:"holo_chance"`
	MaxCopiesPerCard   int                `json:"max_copies_per_card"`
	RecentDropsLimit   int                `json:"recent_drops_limit"`
	DropEventRetention int                `json:"drop_event_retention"`
	RarityWeights      map[string]float64 `json:"rarity_weights"`
	SalvageShards      map[string]int64   `json:"salvage_shards"`
	HoloUpgradeShards  map[string]int64   `json:"holo_upgrade_shards"`
	Packs              CardPacksConfig    `json:"packs"`
	Series             []CardSeriesConfig `json:"series"`
	Sources            struct {
		API      CardUsageConfig         `json:"api_usage"`
		Farm     CardFarmSourceConfig    `json:"farm_harvest"`
		Checkin  CardCheckinSourceConfig `json:"checkin"`
		Lottery  CardChanceSourceConfig  `json:"lottery"`
		Minigame CardChanceSourceConfig  `json:"minigame"`
	} `json:"sources"`
}

type CardPacksConfig struct {
	MaxOpenQuantity int               `json:"max_open_quantity"`
	All             CardPackConfig    `json:"all"`
	Series          CardPackConfig    `json:"series"`
	Premium         CardPremiumConfig `json:"premium"`
}

type CardPackConfig struct {
	Enabled    bool  `json:"enabled"`
	CostShards int64 `json:"cost_shards"`
}

type CardPremiumConfig struct {
	CardPackConfig
	RarityWeights map[string]float64 `json:"rarity_weights"`
}

type CardSeriesConfig struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	CodePrefix string `json:"code_prefix"`
	SortOrder  int    `json:"sort_order"`
	Enabled    bool   `json:"enabled"`
}

type CardSourceConfig struct {
	Enabled       bool               `json:"enabled"`
	SeriesWeights map[string]float64 `json:"series_weights"`
}

type CardCappedSourceConfig struct {
	CardSourceConfig
	DailySoftCap       int     `json:"daily_soft_cap"`
	AfterCapMultiplier float64 `json:"after_cap_multiplier"`
}

type CardCurvePoint struct {
	Amount float64 `json:"amount"`
	Chance float64 `json:"chance"`
}

type CardUsageConfig struct {
	CardCappedSourceConfig
	Curve           []CardCurvePoint `json:"curve"`
	MaxChance       float64          `json:"max_chance"`
	ImageMultiplier float64          `json:"image_multiplier"`
}

type CardFarmSourceConfig struct {
	CardCappedSourceConfig
	CropChances   map[string]float64 `json:"crop_chances"`
	DefaultChance float64            `json:"default_chance"`
}

type CardCheckinSourceConfig struct {
	CardSourceConfig
	DailyChance      float64 `json:"daily_chance"`
	StreakNodeChance float64 `json:"streak_node_chance"`
}

type CardChanceSourceConfig struct {
	CardSourceConfig
	Chance float64 `json:"chance"`
}

func (c CardConfig) seriesByKey(key string) (CardSeriesConfig, bool) {
	for _, series := range c.Series {
		if series.Key == key {
			return series, true
		}
	}
	return CardSeriesConfig{}, false
}

func validCardText(v string, min, max int) bool {
	return utf8.ValidString(v) && !strings.ContainsRune(v, 0) && rewardInt(utf8.RuneCountInString(v), min, max)
}

func validCardWeights(weights map[string]float64, keys []string, complete bool) bool {
	if len(weights) > len(keys) || (complete && len(weights) != len(keys)) {
		return false
	}
	total := 0.0
	for _, key := range keys {
		if w, ok := weights[key]; ok {
			if !rewardNumber(w, 0, math.MaxFloat64) {
				return false
			}
			total += w
		} else if complete {
			return false
		}
	}
	for key := range weights {
		found := false
		for _, v := range keys {
			found = found || key == v
		}
		if !found {
			return false
		}
	}
	return total > 0 && !math.IsInf(total, 0)
}

func (c CardConfig) validate(crops []RewardCrop) error {
	if v := c.CardAssetsBaseURL; v != "" {
		u, err := url.Parse(v)
		if err != nil || len(v) > 256 || !strings.HasPrefix(v, "https://") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(v, "?#") || strings.HasSuffix(v, "/") {
			return rewardInvalid("Invalid card assets base URL")
		}
	}
	if !rewardInt(c.MaxCopiesPerCard, 1, 999) || !rewardInt(c.RecentDropsLimit, 1, 50) || !rewardInt(c.DropEventRetention, c.RecentDropsLimit, 1000) || !rewardInt(c.Packs.MaxOpenQuantity, 1, 10) {
		return rewardInvalid("Invalid card inventory or pack limits")
	}
	if !validCardWeights(c.RarityWeights, cardRarities[:], true) || !validCardWeights(c.Packs.Premium.RarityWeights, cardRarities[2:], false) {
		return rewardInvalid("Invalid card rarity weights")
	}
	for _, amounts := range []map[string]int64{c.SalvageShards, c.HoloUpgradeShards} {
		if len(amounts) != len(cardRarities) {
			return rewardInvalid("Incomplete card shard prices")
		}
		for _, r := range cardRarities {
			if n, ok := amounts[r]; !ok || n < 0 || n > rewardMaxValue {
				return rewardInvalid("Invalid card shard price")
			}
		}
	}
	for _, p := range []CardPackConfig{c.Packs.All, c.Packs.Series, c.Packs.Premium.CardPackConfig} {
		if p.CostShards < 1 || p.CostShards > rewardMaxValue {
			return rewardInvalid("Invalid pack price")
		}
	}
	if !rewardInt(len(c.Series), 1, 50) {
		return rewardInvalid("Invalid card series count")
	}
	series := make(map[string]bool, len(c.Series))
	for _, s := range c.Series {
		if series[s.Key] || !cardSeriesKey.MatchString(s.Key) || !validCardText(strings.TrimSpace(s.Name), 1, 32) || !validCardText(s.CodePrefix, 1, 12) || !rewardIdentifier.MatchString(s.CodePrefix) {
			return rewardInvalid("Invalid or duplicate card series")
		}
		series[s.Key] = true
	}
	a, f, d, l, m := c.Sources.API, c.Sources.Farm, c.Sources.Checkin, c.Sources.Lottery, c.Sources.Minigame
	for _, p := range []float64{c.HoloChance, a.MaxChance, a.AfterCapMultiplier, f.AfterCapMultiplier, f.DefaultChance, d.DailyChance, d.StreakNodeChance, l.Chance, m.Chance} {
		if !rewardNumber(p, 0, 1) {
			return rewardInvalid("Invalid card probability")
		}
	}
	if !rewardInt(a.DailySoftCap, 0, 1000) || !rewardInt(f.DailySoftCap, 0, 1000) || !rewardNumber(a.ImageMultiplier, 0, 10) || !rewardInt(len(a.Curve), 2, 8) {
		return rewardInvalid("Invalid card source parameters")
	}
	var prev CardCurvePoint
	for _, point := range a.Curve {
		if !(point.Amount > prev.Amount && point.Amount <= rewardMaxValue) || !rewardNumber(point.Chance, prev.Chance, a.MaxChance) {
			return rewardInvalid("Invalid card usage curve")
		}
		prev = point
	}
	for _, weights := range []map[string]float64{a.SeriesWeights, f.SeriesWeights, d.SeriesWeights, l.SeriesWeights, m.SeriesWeights} {
		total := 0.0
		for key, w := range weights {
			if !series[key] || !rewardNumber(w, 0, math.MaxFloat64) {
				return rewardInvalid("Invalid card source series weight")
			}
			total += w
		}
		if math.IsInf(total, 0) {
			return rewardInvalid("Invalid card source series weight total")
		}
	}
	for key, p := range f.CropChances {
		found := false
		for _, crop := range crops {
			found = found || key == crop.Key
		}
		if !found || !rewardNumber(p, 0, 1) {
			return rewardInvalid("Invalid card crop chance")
		}
	}
	return nil
}
