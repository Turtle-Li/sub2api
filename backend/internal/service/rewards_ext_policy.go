package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"regexp"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const extRewardsPolicyKey = "ext_rewards_policy_snapshot"
const extPolicyStaleAfter = 15 * time.Minute

var cardSeriesKey = regexp.MustCompile(`^[a-z0-9_]{2,32}$`)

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

type cardSnapshot struct {
	revision     int64
	cfg          CardConfig
	loc          *time.Location
	usageEnabled bool
	curveLog     []float64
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

type ExtRewardsPolicy struct {
	Revision            int64       `json:"revision"`
	UpdatedAt           time.Time   `json:"updated_at"`
	Timezone            string      `json:"timezone"`
	LedgerRetentionDays int         `json:"ledger_retention_days"`
	Cards               *CardConfig `json:"cards"`
}

type extRewardsPolicySnapshot struct {
	policy     ExtRewardsPolicy
	receivedAt time.Time
	cards      *cardSnapshot
}

func (p ExtRewardsPolicy) snapshot(received time.Time) (*extRewardsPolicySnapshot, error) {
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil || p.Timezone == "" || p.Timezone == "Local" || p.Revision <= 0 || p.UpdatedAt.IsZero() || !rewardInt(p.LedgerRetentionDays, 7, 365) || p.Cards == nil {
		return nil, rewardInvalid("Invalid rewards policy snapshot")
	}
	c := p.Cards
	a, f, d, l, m := c.Sources.API, c.Sources.Farm, c.Sources.Checkin, c.Sources.Lottery, c.Sources.Minigame
	for _, chance := range []float64{a.MaxChance, a.AfterCapMultiplier, f.AfterCapMultiplier, f.DefaultChance, d.DailyChance, d.StreakNodeChance, l.Chance, m.Chance} {
		if !rewardNumber(chance, 0, 1) {
			return nil, rewardInvalid("Invalid card source probability")
		}
	}
	if !rewardInt(a.DailySoftCap, 0, 1000) || !rewardInt(f.DailySoftCap, 0, 1000) || !rewardNumber(a.ImageMultiplier, 0, 10) || !rewardInt(len(a.Curve), 2, 8) {
		return nil, rewardInvalid("Invalid card source parameters")
	}
	snap := &cardSnapshot{revision: p.Revision, cfg: *c, loc: loc, usageEnabled: c.Enabled && a.Enabled && a.DailySoftCap > 0}
	var prev CardCurvePoint
	for _, point := range a.Curve {
		if !(point.Amount > prev.Amount && point.Amount <= rewardMaxValue) || !rewardNumber(point.Chance, prev.Chance, a.MaxChance) {
			return nil, rewardInvalid("Invalid card usage curve")
		}
		snap.curveLog = append(snap.curveLog, math.Log10(point.Amount))
		prev = point
	}
	for _, weights := range []map[string]float64{a.SeriesWeights, f.SeriesWeights, d.SeriesWeights, l.SeriesWeights, m.SeriesWeights} {
		total := 0.0
		for key, weight := range weights {
			if !cardSeriesKey.MatchString(key) || !rewardNumber(weight, 0, math.MaxFloat64) {
				return nil, rewardInvalid("Invalid card source series weights")
			}
			total += weight
		}
		if math.IsInf(total, 0) {
			return nil, rewardInvalid("Invalid card source series weights")
		}
	}
	for key, chance := range f.CropChances {
		if !rewardKey(key) || !rewardNumber(chance, 0, 1) {
			return nil, rewardInvalid("Invalid card crop chance")
		}
	}
	return &extRewardsPolicySnapshot{policy: p, receivedAt: received, cards: snap}, nil
}

func (s *RewardsService) SyncExtPolicy(ctx context.Context, p ExtRewardsPolicy) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return rewardInvalid("Invalid rewards policy snapshot")
	}
	// Decode our persisted representation so no caller-owned slices or maps
	// can mutate the published snapshot.
	var committed ExtRewardsPolicy
	if err := json.Unmarshal(raw, &committed); err != nil {
		return err
	}
	snap, err := committed.snapshot(time.Time{})
	if err != nil {
		return err
	}
	s.extPolicyMu.Lock()
	defer s.extPolicyMu.Unlock()
	// Compare in PG, not in a single slot's memory. The same revision may
	// refresh its heartbeat but cannot change the policy or regress time.
	err = s.db.QueryRowContext(ctx, `INSERT INTO settings AS s(key,value,updated_at) VALUES($1,$2,clock_timestamp())
 ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value, updated_at=clock_timestamp()
 WHERE (s.value::jsonb->>'revision')::bigint < $3
    OR ((s.value::jsonb - 'updated_at') = (EXCLUDED.value::jsonb - 'updated_at')
        AND (s.value::jsonb->>'updated_at')::timestamptz <= $4)
 RETURNING updated_at`, extRewardsPolicyKey, string(raw), p.Revision, p.UpdatedAt).Scan(&snap.receivedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return infraerrors.Conflict("POLICY_REVISION_CONFLICT", "The policy snapshot is older than or disagrees with the persisted revision")
	}
	if err != nil {
		return err
	}
	s.extPolicy.Store(snap)
	return nil
}

func (s *RewardsService) refreshExtPolicy(ctx context.Context) error {
	s.extPolicyMu.Lock()
	defer s.extPolicyMu.Unlock()
	var received time.Time
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value,updated_at FROM settings WHERE key=$1`, extRewardsPolicyKey).Scan(&raw, &received)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p := s.extPolicy.Load(); p != nil && !received.After(p.receivedAt) {
		return nil
	}
	var policy ExtRewardsPolicy
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return err
	}
	snapshot, err := policy.snapshot(received)
	if err != nil {
		return err
	}
	s.extPolicy.Store(snapshot)
	return nil
}

func (s *RewardsService) runExtPolicyPoll(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var lastWarning time.Time
	for {
		refresh, cancel := context.WithTimeout(ctx, 3*time.Second)
		if err := s.refreshExtPolicy(refresh); err != nil && ctx.Err() == nil {
			slog.Warn("refresh extension rewards policy", "error", err)
		}
		cancel()
		now := s.now()
		p := s.extPolicy.Load()
		if p != nil && now.Sub(p.receivedAt) > extPolicyStaleAfter && now.Sub(lastWarning) >= time.Minute {
			slog.Warn("extension rewards policy snapshot is stale; using last persisted policy", "ext_policy_snapshot_age_seconds", now.Sub(p.receivedAt).Seconds(), "revision", p.policy.Revision)
			lastWarning = now
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
