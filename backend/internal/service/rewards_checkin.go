package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/shopspring/decimal"
)

type CheckinGrantedBonus struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Amount int    `json:"amount"`
}

func publicCheckinBonusItems(c RewardSystemConfig) (string, []RewardData) {
	mode := c.Checkin.DailyBonusMode
	if mode == "disabled" {
		return "disabled", []RewardData{}
	}
	if mode == "" && len(c.Checkin.DailyBonusItems) == 0 {
		if c.Checkin.DailyWaterDrops <= 0 {
			return "disabled", []RewardData{}
		}
		return "fixed_all", []RewardData{{"id": "legacy_water", "name": "加速露水", "type": "water_drops", "amount": c.Checkin.DailyWaterDrops}}
	}
	if mode == "" {
		mode = "fixed_all"
	}
	out := make([]RewardData, 0, len(c.Checkin.DailyBonusItems))
	for _, item := range c.Checkin.DailyBonusItems {
		if !item.Enabled {
			continue
		}
		if mode == "random_one" && item.Weight <= 0 {
			continue
		}
		out = append(out, RewardData{"id": item.ID, "name": item.Name, "type": item.Type, "amount": item.Amount})
	}
	return mode, out
}

func resolveCheckinBonusItems(c RewardSystemConfig) ([]CheckinGrantedBonus, error) {
	mode := c.Checkin.DailyBonusMode
	if mode == "disabled" {
		return nil, nil
	}
	if mode == "" && len(c.Checkin.DailyBonusItems) == 0 {
		if c.Checkin.DailyWaterDrops <= 0 {
			return nil, nil
		}
		return []CheckinGrantedBonus{{ID: "legacy_water", Name: "加速露水", Type: "water_drops", Amount: c.Checkin.DailyWaterDrops}}, nil
	}
	if mode == "random_one" {
		var total float64
		enabled := make([]CheckinBonusItem, 0, len(c.Checkin.DailyBonusItems))
		for _, item := range c.Checkin.DailyBonusItems {
			if item.Enabled && item.Weight > 0 {
				enabled = append(enabled, item)
				total += item.Weight
			}
		}
		if len(enabled) == 0 || total <= 0 {
			return nil, nil
		}
		const resolution = 1 << 53
		n, err := rewardRandom(resolution)
		if err != nil {
			return nil, err
		}
		draw := float64(n) / resolution * total
		picked := enabled[len(enabled)-1]
		for _, item := range enabled {
			if draw < item.Weight {
				picked = item
				break
			}
			draw -= item.Weight
		}
		return []CheckinGrantedBonus{{ID: picked.ID, Name: picked.Name, Type: picked.Type, Amount: picked.Amount}}, nil
	}
	out := make([]CheckinGrantedBonus, 0, len(c.Checkin.DailyBonusItems))
	for _, item := range c.Checkin.DailyBonusItems {
		if item.Enabled {
			out = append(out, CheckinGrantedBonus{ID: item.ID, Name: item.Name, Type: item.Type, Amount: item.Amount})
		}
	}
	return out, nil
}

func rewardRandom(n int64) (int64, error) {
	x, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0, err
	}
	return x.Int64(), nil
}

func rewardCreditRange(cfg RewardSystemConfig) (decimal.Decimal, decimal.Decimal) {
	d := cfg.Checkin
	if d.RewardMode == "fixed" {
		v := rewardDecimal(d.FixedCredit)
		return v, v
	}
	return rewardDecimal(d.MinCredit), rewardDecimal(d.MaxCredit)
}
func rewardMultiply(amount decimal.Decimal, bps int) decimal.Decimal {
	return amount.Mul(decimal.NewFromInt(int64(bps))).Shift(-4).Round(8)
}

func rewardStreak(w rewardWallet, date rewardCalendar, limit int) (streak, used int, makeup bool) {
	if w.MakeupMonth == date.month {
		used = w.MakeupUsed
	}
	switch w.LastDate {
	case date.date, date.day.AddDate(0, 0, -1).Format(time.DateOnly):
		return w.Streak, used, false
	case date.day.AddDate(0, 0, -2).Format(time.DateOnly):
		if used < limit {
			return w.Streak, used, true
		}
	}
	return 0, used, false
}

func rewardTierName(m *Membership, level int) string {
	for _, tier := range m.Tiers {
		if tier.Level == level && tier.DisplayName != "" {
			return tier.DisplayName
		}
	}
	return [...]string{"普通", "白银", "黄金", "白金", "钻石", "星耀", "至尊"}[level]
}

func (s *RewardsService) Overview(ctx context.Context, uid int64) (RewardData, error) {
	cfg, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	m, err := s.members.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	c := cfg.Config
	date := rewardDates(s.now(), c)
	level := rewardLevel(m)
	w, err := loadRewardWallet(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	buckets, err := bonusbalance.Active(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	active := make([]RewardData, 0, len(buckets))
	expiry := date.expires
	for _, b := range buckets {
		if b.Key == date.week {
			expiry = b.Expires
		}
		active = append(active, RewardData{"id": b.ID, "bucket_key": b.Key, "granted_amount": rewardAmount(b.Granted), "consumed_amount": rewardAmount(b.Consumed), "remaining_amount": rewardAmount(b.Remaining), "expires_at": b.Expires, "status": "active"})
	}
	records, err := s.checkinHistory(ctx, uid)
	if err != nil {
		return nil, err
	}
	claims, err := rewardCount(ctx, s.db, uid, "minigame_claim", date.date, date.day.AddDate(0, 0, 1).Format(time.DateOnly), "")
	if err != nil {
		return nil, err
	}
	captcha, err := s.captchaStatus(ctx)
	if err != nil {
		return nil, err
	}
	eligible := rewardEligibility(c, m) && c.Enabled && c.CheckinEnabled
	reason := ""
	if !c.Enabled || !c.CheckinEnabled {
		reason = "DISABLED"
	} else if !eligible {
		reason = "RECHARGE_OR_LEVEL_REQUIRED"
	}
	min, max := rewardCreditRange(c)
	bps := c.Checkin.LevelMultipliers[level]
	streak, makeupUsed, _ := rewardStreak(w, date, c.Checkin.MonthlyMakeup[level])
	cycle := 0
	checked := w.LastDate == date.date
	if streak > 0 {
		cycle = (streak-1)%c.Checkin.CycleDays + 1
	}
	if checked && len(records) > 0 {
		if previous, ok := records[0]["cycle_day"].(int); ok && previous <= c.Checkin.CycleDays {
			cycle = previous
		}
	}
	bonusMode, bonusPreview := publicCheckinBonusItems(c)
	return RewardData{
		"enabled": c.Enabled, "checkin_enabled": c.CheckinEnabled, "lottery_enabled": c.LotteryEnabled, "farm_enabled": c.FarmEnabled, "minigames_enabled": c.MinigamesEnabled, "timezone": c.Timezone,
		"eligibility":   RewardData{"eligible": eligible, "reason": reason, "current_recharged": m.TotalRecharged, "min_total_recharged": c.Eligibility.MinTotalRecharged, "current_level": level, "min_membership_level": c.Eligibility.MinMembershipLevel, "match_mode": c.Eligibility.MatchMode},
		"membership":    RewardData{"level": level, "display_name": rewardTierName(m, level), "multiplier_bps": bps, "multiplier_percent": float64(bps) / 100, "unlocked_plots": c.Farm.PlotsByLevel[level], "monthly_makeup_limit": c.Checkin.MonthlyMakeup[level], "monthly_makeup_used": makeupUsed},
		"bonus_balance": RewardData{"total_remaining": rewardAmount(bonusbalance.Sum(buckets)), "max_active_limit": c.AntiAbuse.MaxActiveBonusBalance, "expire_weeks_after_bucket": c.BonusPolicy.ExpireWeeks, "ledger_retention_days": c.effectiveLedgerRetentionDays(), "current_bucket_key": date.week, "current_bucket_expires_at": expiry, "active_buckets": active},
		"checkin":       RewardData{"today_date": date.date, "checked_in_today": checked, "cycle_day": cycle, "cycle_days": c.Checkin.CycleDays, "current_streak": streak, "longest_streak": w.Longest, "total_checkins": w.Checkins, "reward_mode": c.Checkin.RewardMode, "estimated_min_credit": rewardAmount(rewardMultiply(min, bps)), "estimated_max_credit": rewardAmount(rewardMultiply(max, bps)), "streak_bonus_credit": c.Checkin.StreakBonusCredit, "streak_bonus_lottery_tickets": c.Checkin.StreakBonusLotteryTickets, "daily_water_drops": c.Checkin.DailyWaterDrops, "daily_bonus_mode": bonusMode, "daily_bonus_items": bonusPreview, "recent_records": records},
		"wallet":        w.view(), "captcha": RewardData{"required": c.AntiAbuse.RequireCaptcha, "provider_configured": captcha.Configured}, "minigame_daily_claimed": claims > 0,
	}, nil
}

func (s *RewardsService) checkinHistory(ctx context.Context, uid int64) ([]RewardData, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT checkin_date::text,cycle_day,final_credit,streak_bonus_credit,bonus_lottery_tickets,bonus_water_drops,multiplier_bps,used_makeup_protection,COALESCE(bonus_extra_items,'[]'::jsonb) FROM user_checkin_records WHERE user_id=$1 ORDER BY checkin_date DESC LIMIT 31`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]RewardData, 0)
	for rows.Next() {
		var date string
		var cycle, tickets, water, bps int
		var final, bonus float64
		var makeup bool
		var extraRaw []byte
		if err = rows.Scan(&date, &cycle, &final, &bonus, &tickets, &water, &bps, &makeup, &extraRaw); err != nil {
			return nil, err
		}
		var extras []CheckinGrantedBonus
		if len(extraRaw) > 0 {
			_ = json.Unmarshal(extraRaw, &extras)
		}
		if extras == nil {
			extras = []CheckinGrantedBonus{}
		}
		out = append(out, RewardData{"checkin_date": date, "cycle_day": cycle, "final_credit": final, "streak_bonus_credit": bonus, "bonus_lottery_tickets": tickets, "bonus_water_drops": water, "bonus_extra_items": extras, "multiplier_bps": bps, "used_makeup_protection": makeup})
	}
	return out, rows.Err()
}

func rewardCheckinExists(ctx context.Context, q rewardRowReader, uid int64, date string) error {
	var exists bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_checkin_records WHERE user_id=$1 AND checkin_date=$2::date)`, uid, date).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return rewardConflict("ALREADY_CHECKED_IN", "Already checked in today")
	}
	return nil
}

func (s *RewardsService) Checkin(ctx context.Context, uid int64, client RewardClient, proof RewardProof) (RewardData, error) {
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "checkin", nil); err != nil {
		return nil, err
	}
	m, err := s.members.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "checkin", m); err != nil {
		return nil, err
	}
	if err = rewardCheckinExists(ctx, s.db, uid, rewardDates(s.now(), view.Config).date); err != nil {
		return nil, err
	}
	if err = s.verifyProof(ctx, view.Config, uid, client, "checkin", proof, true, true); err != nil {
		return nil, err
	}
	var roll CardRoll
	var grantedCardShards int
	out, err := s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		if t.revision != view.Revision {
			return nil, errRewardConfigConflict
		}
		if err := rewardCheckinExists(ctx, t.Tx, uid, t.date.date); err != nil {
			return nil, err
		}
		if network := client.checkinNetwork(); network != "" {
			result, err := t.ExecContext(ctx, `INSERT INTO reward_checkin_networks AS n (checkin_date, network, checkins)
SELECT $1::date, $2::cidr, 1 WHERE $3::integer >= 1
ON CONFLICT (checkin_date, network) DO UPDATE SET checkins=n.checkins+1 WHERE n.checkins < $3::integer`, t.date.date, network, t.config.AntiAbuse.MaxCheckinsPerIPDaily)
			if err != nil {
				return nil, err
			}
			if n, err := result.RowsAffected(); err != nil {
				return nil, err
			} else if n == 0 {
				return nil, rewardLimited("IP_DAILY_LIMIT", "Daily check-in limit for this IP reached")
			}
		}
		w, err := loadRewardWallet(ctx, t.Tx, uid)
		if err != nil {
			return nil, err
		}
		d := t.config.Checkin
		level := rewardLevel(m)
		bps := d.LevelMultipliers[level]
		streak, used, protected := rewardStreak(w, t.date, d.MonthlyMakeup[level])
		streak++
		if protected {
			used++
		}
		cycle := (streak-1)%d.CycleDays + 1
		min, max := rewardCreditRange(t.config)
		base := min
		if max.GreaterThan(min) {
			steps, err := rewardRandom(max.Sub(min).Shift(8).IntPart() + 1)
			if err != nil {
				return nil, err
			}
			base = base.Add(decimal.New(steps, -8))
		}
		if err = t.expire(ctx); err != nil {
			return nil, err
		}
		final, b, capped, err := t.grant(ctx, rewardMultiply(base, bps), "checkin_daily", t.date.date, "", nil, false)
		if err != nil {
			return nil, err
		}
		extra := decimal.Zero
		var tickets int
		if cycle == d.CycleDays {
			var b2 bonusbalance.Bucket
			var extraCapped bool
			extra, b2, extraCapped, err = t.grant(ctx, rewardDecimal(d.StreakBonusCredit), "checkin_streak", t.date.date, "", nil, false)
			if err != nil {
				return nil, err
			}
			if b2.ID != 0 {
				b = b2
			}
			capped = capped || extraCapped
			tickets = d.StreakBonusLotteryTickets
		}
		if b.ID == 0 {
			err = t.QueryRowContext(ctx, `SELECT expires_at FROM bonus_balance_buckets WHERE user_id=$1 AND bucket_key=$2`, uid, b.Key).Scan(&b.Expires)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		extraItems, err := resolveCheckinBonusItems(t.config)
		if err != nil {
			return nil, err
		}
		if extraItems == nil {
			extraItems = []CheckinGrantedBonus{}
		}
		var waterDrops, farmCoins, cardShards int
		for _, item := range extraItems {
			switch item.Type {
			case "water_drops":
				waterDrops += item.Amount
			case "farm_coins":
				farmCoins += item.Amount
			case "lottery_ticket":
				tickets += item.Amount
			case "card_shards":
				cardShards += item.Amount
			}
		}
		if cardShards > 0 {
			if _, err = t.ExecContext(ctx, `INSERT INTO user_card_wallets(user_id, shards) VALUES($1, $2) ON CONFLICT (user_id) DO UPDATE SET shards = user_card_wallets.shards + $2, updated_at = NOW()`, uid, cardShards); err != nil {
				return nil, err
			}
			grantedCardShards = cardShards
		}
		w.Streak = streak
		if streak > w.Longest {
			w.Longest = streak
		}
		w.Checkins++
		w.LastDate = t.date.date
		w.MakeupMonth = t.date.month
		w.MakeupUsed = used
		w.Tickets += int64(tickets)
		w.Coins += int64(farmCoins)
		w.Water += int64(waterDrops)
		extraRaw, err := json.Marshal(extraItems)
		if err != nil {
			return nil, err
		}
		_, err = t.ExecContext(ctx, `INSERT INTO user_checkin_records(user_id,checkin_date,cycle_day,streak_count,membership_level,multiplier_bps,base_credit,final_credit,streak_bonus_credit,bucket_key,bonus_lottery_tickets,bonus_water_drops,bonus_extra_items,used_makeup_protection,client_ip) VALUES($1,$2::date,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14,$15::inet)`, uid, t.date.date, cycle, streak, level, bps, base, final, extra, b.Key, tickets, waterDrops, string(extraRaw), protected, client.address())
		if err != nil {
			return nil, err
		}
		if err = w.save(ctx, t.Tx, uid); err != nil {
			return nil, err
		}
		profile := t.config.Cards.Sources.Checkin
		if profile.Enabled && t.config.Cards.Enabled {
			chance := profile.DailyChance
			if cycle == d.CycleDays {
				chance = profile.StreakNodeChance
			}
			roll = CardRoll{Chance: chance, IdemKey: "checkin:" + t.date.date, Detail: "day_" + strconv.Itoa(cycle)}
		}
		return RewardData{"checkin_date": t.date.date, "cycle_day": cycle, "current_streak": streak, "base_credit": rewardAmount(base), "multiplier_bps": bps, "final_credit": rewardAmount(final), "streak_bonus_credit": rewardAmount(extra), "bonus_lottery_tickets": tickets, "bonus_water_drops": waterDrops, "bonus_farm_coins": farmCoins, "bonus_card_shards": cardShards, "bonus_extra_items": extraItems, "used_makeup_protection": protected, "balance_capped": capped, "bucket_key": b.Key, "expires_at": b.Expires, "total_bonus_balance": rewardAmount(t.active)}, nil
	})
	if err == nil && grantedCardShards > 0 && s.cards != nil {
		s.cards.invalidateCardView(ctx, uid)
	}
	return s.withCardDrops(ctx, uid, cardCheckin, out, err, []CardRoll{roll})
}
