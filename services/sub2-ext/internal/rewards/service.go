package rewards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/shopspring/decimal"
)

type RewardData map[string]any

var rewardGames = []string{"turtle_run", "2048", "minesweeper"}

const rewardChallengeLife = 60 * time.Second

type RewardClient struct{ IP, UASHA256 string }

func (c RewardClient) address() string {
	v, err := netip.ParseAddr(c.IP)
	if err != nil {
		return ""
	}
	return v.Unmap().WithZone("").String()
}

func (c RewardClient) checkinNetwork() string {
	v, err := netip.ParseAddr(c.address())
	if err != nil {
		return ""
	}
	bits := 32
	if v.Is6() {
		bits = 64
	}
	return netip.PrefixFrom(v.WithZone(""), bits).Masked().String()
}

type RewardProof struct {
	ChallengeID    string `json:"challenge_id"`
	TurnstileToken string `json:"turnstile_token"`
	TencentTicket  string `json:"tencent_captcha_ticket"`
	TencentRandstr string `json:"tencent_captcha_randstr"`
	AliyunParam    string `json:"aliyun_captcha_param"`
}

type rewardChallenge struct {
	ID      string    `json:"id"`
	UserID  int64     `json:"user_id"`
	Action  string    `json:"action"`
	IP      string    `json:"ip"`
	UAHash  string    `json:"ua_hash"`
	Created time.Time `json:"created_at"`
}

func rewardActionEnabled(c RewardSystemConfig, action string) bool {
	if !c.Enabled {
		return false
	}
	switch action {
	case "checkin":
		return c.CheckinEnabled
	case "lottery":
		return c.LotteryEnabled
	case "farm_exchange":
		return c.FarmEnabled
	case "minigame_claim":
		return c.MinigamesEnabled && c.Minigames.DailyClaimEnabled
	}
	return false
}
func rewardDecimal(v float64) decimal.Decimal { return decimal.NewFromFloat(v).Round(8) }
func rewardAmount(v decimal.Decimal) float64  { return v.InexactFloat64() }

type rewardCalendar struct {
	now, day, monday, expires time.Time
	date, month, week         string
}

func rewardDates(now time.Time, cfg RewardSystemConfig) rewardCalendar {
	loc, _ := time.LoadLocation(cfg.Timezone)
	if loc == nil {
		loc = time.UTC
	}
	t := now.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	y, w := day.ISOWeek()
	return rewardCalendar{now: now, day: day, monday: monday, expires: monday.AddDate(0, 0, 7*(1+cfg.BonusPolicy.ExpireWeeks)), date: day.Format(time.DateOnly), month: day.Format("2006-01"), week: fmt.Sprintf("%04d-W%02d", y, w)}
}

func rewardEligibility(c RewardSystemConfig, m *Membership) bool {
	r, l := m.TotalRecharged >= c.Eligibility.MinTotalRecharged, m.Level >= c.Eligibility.MinMembershipLevel
	if c.Eligibility.MatchMode == "and" {
		return r && l
	}
	return r || l
}

func rewardGate(cfg RewardSystemConfig, action string, m *Membership) error {
	if !rewardActionEnabled(cfg, action) {
		return rewardDisabled()
	}
	if m != nil && !rewardEligibility(cfg, m) {
		return newError(403, "RECHARGE_OR_LEVEL_REQUIRED", "Recharge or membership level requirement not met")
	}
	return nil
}

func rewardLevel(m *Membership) int {
	if m.Level < 0 || m.Level > 6 {
		return 0
	}
	return m.Level
}

type rewardWallet struct {
	Tickets                   int64            `json:"lottery_tickets"`
	Coins                     int64            `json:"farm_coins"`
	Water                     int64            `json:"water_drops"`
	Seeds                     map[string]int64 `json:"seed_inventory"`
	Streak, Longest, Checkins int
	LastDate, MakeupMonth     string
	MakeupUsed                int
}

func (w rewardWallet) view() RewardData {
	return RewardData{"lottery_tickets": w.Tickets, "farm_coins": w.Coins, "water_drops": w.Water, "seed_inventory": w.Seeds}
}

func loadRewardWallet(ctx context.Context, q rewardRowReader, uid int64) (rewardWallet, error) {
	w := rewardWallet{Seeds: make(map[string]int64)}
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT lottery_tickets,farm_coins,water_drops,seed_inventory,current_streak,longest_streak,total_checkins,COALESCE(last_checkin_date::text,''),makeup_used_month,makeup_used_count FROM user_reward_wallets WHERE user_id=$1`, uid).Scan(&w.Tickets, &w.Coins, &w.Water, &raw, &w.Streak, &w.Longest, &w.Checkins, &w.LastDate, &w.MakeupMonth, &w.MakeupUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	return w, json.Unmarshal(raw, &w.Seeds)
}

func (w rewardWallet) save(ctx context.Context, tx *sql.Tx, uid int64) error {
	raw, err := json.Marshal(w.Seeds)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_reward_wallets(user_id,lottery_tickets,farm_coins,water_drops,seed_inventory,current_streak,longest_streak,total_checkins,last_checkin_date,makeup_used_month,makeup_used_count)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::date,$10,$11) ON CONFLICT(user_id) DO UPDATE SET lottery_tickets=$2,farm_coins=$3,water_drops=$4,seed_inventory=$5,current_streak=$6,longest_streak=$7,total_checkins=$8,last_checkin_date=NULLIF($9,'')::date,makeup_used_month=$10,makeup_used_count=$11,updated_at=NOW()`, uid, w.Tickets, w.Coins, w.Water, string(raw), w.Streak, w.Longest, w.Checkins, w.LastDate, w.MakeupMonth, w.MakeupUsed)
	return err
}

type rewardTx struct {
	*sql.Tx
	uid        int64
	config     RewardSystemConfig
	revision   int64
	date       rewardCalendar
	jobID      int64
	localDrops rewardDeltas
	service    *RewardsService
}

func (s *RewardsService) userMutation(ctx context.Context, uid int64, fn func(*rewardTx) (RewardData, error)) (RewardData, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockWallet(ctx, tx, uid); err != nil {
		return nil, err
	}
	view, err := loadRewardConfig(ctx, tx, true)
	if err != nil {
		return nil, err
	}
	t := &rewardTx{Tx: tx, uid: uid, config: view.Config, revision: view.Revision, date: rewardDates(s.now(), view.Config), service: s}
	result, err := fn(t)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if t.jobID != 0 {
		return s.finishSync(ctx, t.jobID)
	}
	if t.localDrops.CardSource != "" {
		return s.withCardDrops(ctx, uid, t.localDrops.CardSource, result, nil, t.localDrops.CardRolls)
	}
	return result, nil
}

func (t *rewardTx) consumeDailyBudget(ctx context.Context, amount decimal.Decimal) error {
	limit := rewardDecimal(t.config.AntiAbuse.DailyGlobalCreditBudget)
	result, err := t.ExecContext(ctx, `INSERT INTO reward_daily_budgets AS b (budget_date, issued_credit)
SELECT $1::date, $2::numeric WHERE $2::numeric <= $3::numeric
ON CONFLICT (budget_date) DO UPDATE SET issued_credit=b.issued_credit+EXCLUDED.issued_credit, updated_at=NOW()
WHERE b.issued_credit+EXCLUDED.issued_credit <= $3::numeric`, t.date.date, amount, limit)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return rewardLimited("DAILY_BUDGET_EXHAUSTED", "Daily credit budget exhausted")
	}
	return nil
}

func rewardCount(ctx context.Context, q rewardRowReader, uid int64, kind, since, until, ref string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type=$2 AND activity_date >=$3::date AND activity_date <$4::date AND ($5='' OR ref_key=$5) AND status IN ('pending','committed')`, uid, kind, since, until, ref).Scan(&n)
	return n, err
}
func (t *rewardTx) countToday(ctx context.Context, kind string) (int, error) {
	return rewardCount(ctx, t.Tx, t.uid, kind, t.date.date, t.date.day.AddDate(0, 0, 1).Format(time.DateOnly), "")
}
func (t *rewardTx) activity(ctx context.Context, kind, ref string, payload RewardData) (int64, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	var id int64
	err = t.QueryRowContext(ctx, `INSERT INTO reward_activity_logs(user_id,activity_type,activity_date,ref_key,payload) VALUES($1,$2,$3::date,$4,$5) RETURNING id`, t.uid, kind, t.date.date, ref, string(raw)).Scan(&id)
	return id, err
}

func (s *RewardsService) withCardDrops(ctx context.Context, uid int64, source CardSource, out RewardData, err error, rolls []CardRoll) (RewardData, error) {
	if err != nil {
		return out, err
	}
	drops := []CardDropResult{}
	if s.cards != nil && len(rolls) > 0 {
		drops = s.cards.GrantInteractive(ctx, uid, source, rolls)
	}
	out["card_drops"] = drops
	return out, nil
}
