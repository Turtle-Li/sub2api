package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type RewardSystemConfig struct {
	Enabled          bool       `json:"enabled"`
	CheckinEnabled   bool       `json:"checkin_enabled"`
	LotteryEnabled   bool       `json:"lottery_enabled"`
	FarmEnabled      bool       `json:"farm_enabled"`
	MinigamesEnabled bool       `json:"minigames_enabled"`
	Timezone         string     `json:"timezone"`
	Cards            CardConfig `json:"cards"`
	Eligibility      struct {
		MinTotalRecharged  float64 `json:"min_total_recharged"`
		MinMembershipLevel int     `json:"min_membership_level"`
		MatchMode          string  `json:"match_mode"`
	} `json:"eligibility"`
	AntiAbuse struct {
		RequireCaptcha          bool    `json:"require_captcha"`
		MinChallengeDelayMS     int     `json:"min_challenge_delay_ms"`
		MaxCheckinsPerIPDaily   int     `json:"max_checkins_per_ip_daily"`
		MaxActiveBonusBalance   float64 `json:"max_active_bonus_balance"`
		DailyGlobalCreditBudget float64 `json:"daily_global_credit_budget"`
	} `json:"anti_abuse"`
	BonusPolicy struct {
		ExpireWeeks         int `json:"expire_weeks_after_bucket"`
		LedgerRetentionDays int `json:"ledger_retention_days,omitempty"`
	} `json:"bonus_policy"`
	Checkin struct {
		RewardMode                string             `json:"reward_mode"`
		FixedCredit               float64            `json:"fixed_credit"`
		MinCredit                 float64            `json:"min_credit"`
		MaxCredit                 float64            `json:"max_credit"`
		CycleDays                 int                `json:"cycle_days"`
		StreakBonusCredit         float64            `json:"streak_bonus_credit"`
		StreakBonusLotteryTickets int                `json:"streak_bonus_lottery_tickets"`
		DailyWaterDrops           int                `json:"daily_water_drops"`
		DailyBonusMode            string             `json:"daily_bonus_mode,omitempty"`
		DailyBonusItems           []CheckinBonusItem `json:"daily_bonus_items,omitempty"`
		LevelMultipliers          []int              `json:"level_multipliers_bps"`
		MonthlyMakeup             []int              `json:"monthly_makeup_protection_by_level"`
	} `json:"checkin"`
	Lottery struct {
		DailyDrawLimit int           `json:"daily_draw_limit"`
		Prizes         []RewardPrize `json:"prizes"`
	} `json:"lottery"`
	Farm struct {
		PlotsByLevel        []int            `json:"plots_by_level"`
		WaterSpeedupPercent int              `json:"water_speedup_percent"`
		DailyPestClearLimit int              `json:"daily_pest_clear_limit"`
		PestClearCoins      int              `json:"pest_clear_coins"`
		Crops               []RewardCrop     `json:"crops"`
		ExchangeItems       []RewardExchange `json:"exchange_items"`
	} `json:"farm"`
	Minigames struct {
		DailyClaimEnabled      bool           `json:"daily_claim_enabled"`
		DailyRewardCoins       int            `json:"daily_reward_coins"`
		DailyRewardWaterDrops  int            `json:"daily_reward_water_drops"`
		DailyRewardBonusCredit float64        `json:"daily_reward_bonus_credit"`
		Thresholds             map[string]int `json:"thresholds"`
	} `json:"minigames"`
}

type CheckinBonusItem struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Type    string  `json:"type"`
	Amount  int     `json:"amount"`
	Weight  float64 `json:"weight"`
	Enabled bool    `json:"enabled"`
}

func (c RewardSystemConfig) effectiveLedgerRetentionDays() int {
	if c.BonusPolicy.LedgerRetentionDays <= 0 {
		return 30
	}
	return c.BonusPolicy.LedgerRetentionDays
}

type RewardPrize struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Type    string  `json:"type"`
	ItemKey string  `json:"item_key,omitempty"`
	Amount  float64 `json:"amount"`
	Weight  float64 `json:"weight"`
	Enabled bool    `json:"enabled"`
}

type RewardCrop struct {
	Key                 string `json:"key"`
	Name                string `json:"name"`
	SeedCost            int    `json:"seed_cost"`
	GrowMinutes         int    `json:"grow_minutes"`
	HarvestCoins        int    `json:"harvest_coins"`
	BonusLotteryTickets int    `json:"bonus_lottery_tickets,omitempty"`
	RareOnly            bool   `json:"rare_only"`
	Enabled             bool   `json:"enabled"`
}

type RewardExchange struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	TargetType   string  `json:"target_type"`
	CostCoins    int     `json:"cost_coins"`
	RewardAmount float64 `json:"reward_amount"`
	WeeklyLimit  int     `json:"weekly_limit"`
	Enabled      bool    `json:"enabled"`
}

type RewardCaptchaStatus struct {
	Configured     bool   `json:"configured"`
	ActiveProvider string `json:"active_provider"`
}

type RewardConfigView struct {
	Revision  int64               `json:"revision"`
	Config    RewardSystemConfig  `json:"config"`
	UpdatedAt time.Time           `json:"updated_at"`
	Captcha   RewardCaptchaStatus `json:"captcha_status"`
}

const rewardMaxValue = 1_000_000

var rewardIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
var errRewardConfigConflict = infraerrors.New(409, "REVISION_CONFLICT", "Reward configuration was updated; reload before saving")
var errRewardCaptcha = infraerrors.New(503, "CAPTCHA_NOT_CONFIGURED", "No usable CAPTCHA provider is configured")

func rewardInvalid(message string) error {
	return infraerrors.New(400, "INVALID_REWARD_REQUEST", message)
}
func rewardConflict(reason, message string) error { return infraerrors.New(409, reason, message) }
func rewardLimited(reason, message string) error  { return infraerrors.New(429, reason, message) }
func rewardDisabled() error {
	return infraerrors.New(403, "DISABLED", "This reward feature is disabled")
}

func rewardInt(v, lo, hi int) bool        { return v >= lo && v <= hi }
func rewardNumber(v, lo, hi float64) bool { return v >= lo && v <= hi }
func rewardMoney(v float64) bool {
	return rewardNumber(v, 0, rewardMaxValue) && rewardDecimal(v).InexactFloat64() == v
}
func rewardKey(v string) bool  { return len(v) <= 32 && rewardIdentifier.MatchString(v) }
func rewardName(v string) bool { return strings.TrimSpace(v) != "" && len([]rune(v)) <= 100 }

func (c RewardSystemConfig) validate() error {
	if _, err := time.LoadLocation(c.Timezone); err != nil || c.Timezone == "" || c.Timezone == "Local" {
		return rewardInvalid("Invalid timezone")
	}
	e, a, d, f, m := c.Eligibility, c.AntiAbuse, c.Checkin, c.Farm, c.Minigames
	if !rewardMoney(e.MinTotalRecharged) || !rewardInt(e.MinMembershipLevel, 0, 6) || (e.MatchMode != "or" && e.MatchMode != "and") {
		return rewardInvalid("Invalid eligibility")
	}
	if !rewardInt(a.MinChallengeDelayMS, 0, 59000) || !rewardInt(a.MaxCheckinsPerIPDaily, 1, 100000) || !rewardMoney(a.MaxActiveBonusBalance) || !rewardMoney(a.DailyGlobalCreditBudget) || !rewardInt(c.BonusPolicy.ExpireWeeks, 1, 12) {
		return rewardInvalid("Invalid credit or anti-abuse policy")
	}
	if c.BonusPolicy.LedgerRetentionDays != 0 && !rewardInt(c.BonusPolicy.LedgerRetentionDays, 7, 365) {
		return rewardInvalid("Ledger retention days must be between 7 and 365")
	}
	if (d.RewardMode != "fixed" && d.RewardMode != "random_range") || !rewardMoney(d.FixedCredit) || !rewardMoney(d.MinCredit) || !rewardMoney(d.MaxCredit) || d.MinCredit > d.MaxCredit || !rewardInt(d.CycleDays, 1, 31) || !rewardMoney(d.StreakBonusCredit) || !rewardInt(d.StreakBonusLotteryTickets, 0, rewardMaxValue) || !rewardInt(d.DailyWaterDrops, 0, rewardMaxValue) {
		return rewardInvalid("Invalid check-in settings")
	}
	switch d.DailyBonusMode {
	case "", "disabled", "fixed_all", "random_one":
	default:
		return rewardInvalid("Invalid daily check-in bonus mode")
	}
	if len(d.DailyBonusItems) > 20 {
		return rewardInvalid("Too many daily check-in bonus items")
	}
	seenBonus := map[string]bool{}
	for _, item := range d.DailyBonusItems {
		if seenBonus[item.ID] || !rewardKey(item.ID) || !rewardName(item.Name) || !rewardInt(item.Amount, 1, rewardMaxValue) || !rewardNumber(item.Weight, 0, rewardMaxValue) {
			return rewardInvalid("Invalid daily check-in bonus item")
		}
		seenBonus[item.ID] = true
		switch item.Type {
		case "water_drops", "farm_coins", "card_shards", "lottery_ticket":
		default:
			return rewardInvalid("Invalid daily check-in bonus item type")
		}
	}
	if len(d.LevelMultipliers) != 7 || len(d.MonthlyMakeup) != 7 || len(f.PlotsByLevel) != 7 {
		return rewardInvalid("Exactly seven membership tiers are required")
	}
	for i := range d.LevelMultipliers {
		if !rewardInt(d.LevelMultipliers[i], 1000, 100000) || !rewardInt(d.MonthlyMakeup[i], 0, 31) || !rewardInt(f.PlotsByLevel[i], 1, 16) {
			return rewardInvalid("Invalid membership tier settings")
		}
	}
	if !rewardInt(f.WaterSpeedupPercent, 0, 100) || !rewardInt(f.DailyPestClearLimit, 0, 1000) || !rewardInt(f.PestClearCoins, 0, rewardMaxValue) || len(f.Crops) > 100 || len(f.ExchangeItems) > 100 {
		return rewardInvalid("Invalid farm settings")
	}
	crops := map[string]RewardCrop{}
	for _, p := range f.Crops {
		if _, dupe := crops[p.Key]; dupe || !rewardKey(p.Key) || !rewardName(p.Name) || !rewardInt(p.SeedCost, 0, rewardMaxValue) || !rewardInt(p.GrowMinutes, 1, 525600) || !rewardInt(p.HarvestCoins, 0, rewardMaxValue) || !rewardInt(p.BonusLotteryTickets, 0, rewardMaxValue) {
			return rewardInvalid("Invalid farm crop")
		}
		crops[p.Key] = p
	}
	seen := map[string]bool{}
	for _, p := range f.ExchangeItems {
		if seen[p.ID] || !rewardKey(p.ID) || !rewardName(p.Name) || !rewardInt(p.CostCoins, 1, rewardMaxValue) || !rewardInt(p.WeeklyLimit, 1, 10000) || !rewardMoney(p.RewardAmount) || p.RewardAmount <= 0 {
			return rewardInvalid("Invalid farm exchange item")
		}
		seen[p.ID] = true
		switch p.TargetType {
		case "bonus_credit":
		case "lottery_ticket", "water_drops":
			if math.Trunc(p.RewardAmount) != p.RewardAmount {
				return rewardInvalid("Exchange currency must be integral")
			}
		default:
			return rewardInvalid("Invalid farm exchange type")
		}
	}
	if !rewardInt(c.Lottery.DailyDrawLimit, 1, 10000) || len(c.Lottery.Prizes) > 100 {
		return rewardInvalid("Invalid lottery settings")
	}
	seen = map[string]bool{}
	positive := false
	for _, p := range c.Lottery.Prizes {
		if seen[p.ID] || !rewardKey(p.ID) || !rewardName(p.Name) || !rewardNumber(p.Weight, 0, rewardMaxValue) || !rewardMoney(p.Amount) || p.Amount <= 0 {
			return rewardInvalid("Invalid lottery prize")
		}
		seen[p.ID] = true
		positive = positive || (p.Enabled && p.Weight > 0)
		switch p.Type {
		case "bonus_credit":
		case "farm_coins", "water_drops", "rare_seed":
			if math.Trunc(p.Amount) != p.Amount {
				return rewardInvalid("Lottery items must be integral")
			}
		default:
			return rewardInvalid("Invalid lottery prize type")
		}
		if p.Type == "rare_seed" {
			if crop, ok := crops[p.ItemKey]; !ok || !crop.RareOnly || (p.Enabled && !crop.Enabled) {
				return rewardInvalid("Rare-seed prize requires a matching rare crop")
			}
		} else if p.ItemKey != "" {
			return rewardInvalid("Only seed prizes accept item_key")
		}
	}
	if !positive {
		return rewardInvalid("At least one enabled lottery prize must have positive weight")
	}
	if !rewardInt(m.DailyRewardCoins, 0, rewardMaxValue) || !rewardInt(m.DailyRewardWaterDrops, 0, rewardMaxValue) || !rewardMoney(m.DailyRewardBonusCredit) || len(m.Thresholds) != 3 {
		return rewardInvalid("Invalid minigame rewards")
	}
	for _, g := range rewardGames {
		if !rewardInt(m.Thresholds[g], 1, rewardMaxValue) {
			return rewardInvalid("Invalid minigame threshold")
		}
	}
	if !reflect.ValueOf(c.Cards).IsZero() {
		return c.Cards.validate(c.Farm.Crops)
	}
	return nil
}

type rewardRowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadRewardConfig(ctx context.Context, q rewardRowReader, lock bool) (RewardConfigView, error) {
	query := `SELECT revision,config_json,updated_at FROM reward_system_configs WHERE id=1`
	if lock {
		query += ` FOR SHARE`
	}
	var v RewardConfigView
	var raw []byte
	err := q.QueryRowContext(ctx, query).Scan(&v.Revision, &raw, &v.UpdatedAt)
	if err == nil {
		err = json.Unmarshal(raw, &v.Config)
	}
	return v, err
}

func (s *RewardsService) captchaStatus(ctx context.Context) (RewardCaptchaStatus, error) {
	cfg, err := s.settings.GetCaptchaProviderConfig(ctx)
	if err != nil {
		return RewardCaptchaStatus{}, err
	}
	return s.rewardCaptchaProviderStatus(cfg), nil
}

func (s *RewardsService) rewardCaptchaProviderStatus(cfg CaptchaProviderConfig) RewardCaptchaStatus {
	if captchaProvidersConflict(cfg.TurnstileEnabled, cfg.Tencent.Enabled, cfg.Aliyun.Enabled) {
		return RewardCaptchaStatus{}
	}
	switch {
	case cfg.TurnstileEnabled:
		return RewardCaptchaStatus{Configured: cfg.TurnstileSecretKey != "" && s.auth.turnstileService != nil, ActiveProvider: "turnstile"}
	case cfg.Tencent.Enabled:
		return RewardCaptchaStatus{Configured: cfg.Tencent.AppID != "" && cfg.Tencent.AppSecretKey != "" && cfg.Tencent.CloudSecretID != "" && cfg.Tencent.CloudSecretKey != "" && s.auth.tencentCaptchaService != nil, ActiveProvider: "tencent"}
	case cfg.Aliyun.Enabled:
		return RewardCaptchaStatus{Configured: cfg.Aliyun.AccessKeyID != "" && cfg.Aliyun.AccessKeySecret != "" && cfg.Aliyun.SceneID != "" && s.auth.aliyunCaptchaService != nil, ActiveProvider: "aliyun"}
	}
	return RewardCaptchaStatus{}
}

func (s *RewardsService) Config(ctx context.Context) (RewardConfigView, error) {
	v, err := loadRewardConfig(ctx, s.db, false)
	if err == nil {
		v.Captcha, err = s.captchaStatus(ctx)
	}
	return v, err
}

func (s *RewardsService) PublishConfig(ctx context.Context, actor, revision int64, cfg RewardSystemConfig) (RewardConfigView, error) {
	if revision <= 0 {
		return RewardConfigView{}, rewardInvalid("revision is required")
	}
	// A V1 publisher may omit cards; never erase the live V2 section.
	if reflect.ValueOf(cfg.Cards).IsZero() {
		current, err := loadRewardConfig(ctx, s.db, false)
		if err != nil {
			return RewardConfigView{}, err
		}
		if current.Revision != revision {
			return RewardConfigView{}, errRewardConfigConflict
		}
		cfg.Cards = current.Config.Cards
		if reflect.ValueOf(cfg.Cards).IsZero() {
			cfg.Cards = defaultCardConfig()
			cfg.Cards.Enabled = false
		}
	}
	capStatus, err := s.captchaStatus(ctx)
	if err != nil {
		return RewardConfigView{}, err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return RewardConfigView{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RewardConfigView{}, err
	}
	defer func() { _ = tx.Rollback() }()
	v := RewardConfigView{Config: cfg, Captcha: capStatus}
	err = tx.QueryRowContext(ctx, `UPDATE reward_system_configs SET config_json=$1,revision=revision+1,updated_at=NOW(),updated_by=$2 WHERE id=1 AND revision=$3 RETURNING revision,updated_at`, string(raw), actor, revision).Scan(&v.Revision, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return v, errRewardConfigConflict
	}
	if err != nil {
		return v, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT crop_key FROM user_farm_plots WHERE crop_key<>''`)
	if err != nil {
		return v, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return v, err
		}
		if _, ok := rewardFindCrop(cfg, key); !ok {
			return v, rewardConflict("CROP_IN_USE", "Disable, rather than remove, an existing planted crop")
		}
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	if err = checkCardSeriesInUse(ctx, tx, cfg.Cards); err != nil {
		return v, err
	}
	if err = cfg.validate(); err != nil {
		return v, err
	}
	if err = tx.Commit(); err != nil {
		return v, err
	}
	if s.cards != nil {
		s.cards.reloadAfterPublish(ctx)
	}
	return v, nil
}

func checkCardSeriesInUse(ctx context.Context, tx *sql.Tx, cfg CardConfig) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT series_key FROM reward_card_catalog`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return err
		}
		if _, ok := cfg.seriesByKey(key); !ok {
			return rewardConflict("SERIES_IN_USE", "Disable, rather than remove, a series that has cards")
		}
	}
	return rows.Err()
}
