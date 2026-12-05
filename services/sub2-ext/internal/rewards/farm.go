package rewards

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
)

type rewardFarmPlot struct {
	Index    int        `json:"plot_index"`
	Unlocked bool       `json:"unlocked"`
	Crop     string     `json:"crop_key"`
	Planted  *time.Time `json:"planted_at,omitempty"`
	Mature   *time.Time `json:"mature_at,omitempty"`
	Watered  bool       `json:"watered"`
	Pest     bool       `json:"pest_active"`
	Ready    bool       `json:"ready"`
	Cleared  *time.Time `json:"-"`
}

func rewardFindCrop(cfg RewardSystemConfig, key string) (RewardCrop, bool) {
	for _, p := range cfg.Farm.Crops {
		if p.Key == key {
			return p, true
		}
	}
	return RewardCrop{}, false
}
func rewardFindExchange(cfg RewardSystemConfig, key string) (RewardExchange, bool) {
	for _, p := range cfg.Farm.ExchangeItems {
		if p.ID == key && p.Enabled {
			return p, true
		}
	}
	return RewardExchange{}, false
}

func (t *rewardTx) farmState(ctx context.Context, m *Membership, write bool) ([]rewardFarmPlot, rewardWallet, error) {
	unlocked := t.config.Farm.PlotsByLevel[rewardLevel(m)]
	w, err := loadRewardWallet(ctx, t.Tx, t.uid)
	if err != nil {
		return nil, w, err
	}
	var first bool
	if err = t.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM user_farm_plots WHERE user_id=$1)`, t.uid).Scan(&first); err != nil {
		return nil, w, err
	}
	if write {
		if _, err = t.ExecContext(ctx, `INSERT INTO user_farm_plots(user_id,plot_index) SELECT $1,i FROM generate_series(0,$2::int-1) i ON CONFLICT DO NOTHING`, t.uid, unlocked); err != nil {
			return nil, w, err
		}
	}
	if first && unlocked > 0 && rewardActionEnabled(t.config, "farm_exchange") && rewardEligibility(t.config, m) {
		w.Coins += 50
		if write {
			if err = sqlWriter(t.Tx).one(ctx, `UPDATE user_reward_wallets SET farm_coins=farm_coins+50,updated_at=now() WHERE user_id=$1`, t.uid); err != nil {
				return nil, w, err
			}
		}
	}
	rows, err := t.QueryContext(ctx, `SELECT plot_index,crop_key,planted_at,mature_at,watered,pest_active,pest_cleared_at FROM user_farm_plots WHERE user_id=$1 ORDER BY plot_index`, t.uid)
	if err != nil {
		return nil, w, err
	}
	var plots []rewardFarmPlot
	for rows.Next() {
		var p rewardFarmPlot
		if err = rows.Scan(&p.Index, &p.Crop, &p.Planted, &p.Mature, &p.Watered, &p.Pest, &p.Cleared); err != nil {
			_ = rows.Close()
			return nil, w, err
		}
		p.Unlocked = p.Index < unlocked
		plots = append(plots, p)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, w, err
	}
	maxPlots := len(plots)
	for _, n := range t.config.Farm.PlotsByLevel {
		if n > maxPlots {
			maxPlots = n
		}
	}
	for i := len(plots); i < maxPlots; i++ {
		plots = append(plots, rewardFarmPlot{Index: i, Unlocked: i < unlocked})
	}
	for i := range plots {
		p := &plots[i]
		if rewardShouldSpawnPest(t.uid, *p, t.date.now) {
			p.Pest = true
			if write {
				if err = t.savePlot(ctx, *p); err != nil {
					return nil, w, err
				}
			}
		}
		p.Ready = p.Unlocked && p.Mature != nil && !p.Mature.After(t.date.now) && !p.Pest
	}
	return plots, w, nil
}

// Roll once per planting, deterministically. Polling the farm or repeatedly
// visiting it across replicas cannot reroll pests or mint more clear rewards.
func rewardShouldSpawnPest(uid int64, p rewardFarmPlot, now time.Time) bool {
	if !p.Unlocked || p.Pest || p.Cleared != nil || p.Planted == nil || p.Mature == nil || now.Before(p.Planted.Add(p.Mature.Sub(*p.Planted)/2)) {
		return false
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d", uid, p.Index, p.Planted.UnixMicro())))
	return sum[0] < 38
}

func (t *rewardTx) savePlot(ctx context.Context, p rewardFarmPlot) error {
	_, err := t.ExecContext(ctx, `UPDATE user_farm_plots SET crop_key=$3,planted_at=$4,mature_at=$5,watered=$6,pest_active=$7,pest_cleared_at=$8 WHERE user_id=$1 AND plot_index=$2`, t.uid, p.Index, p.Crop, p.Planted, p.Mature, p.Watered, p.Pest, p.Cleared)
	return err
}

func (t *rewardTx) weeklyExchange(ctx context.Context, id string) (int, error) {
	return rewardCount(ctx, t.Tx, t.uid, "farm_exchange", t.date.monday.Format(time.DateOnly), t.date.monday.AddDate(0, 0, 7).Format(time.DateOnly), id)
}

type farmOptions struct {
	plots  []rewardFarmPlot
	wallet rewardWallet
}

func (s *RewardsService) farmMutation(ctx context.Context, uid int64, fn func(*rewardTx, farmOptions) (RewardData, error)) (RewardData, error) {
	m, err := requestMembership(ctx, uid)
	if err != nil {
		return nil, err
	}
	return s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		if err := rewardGate(t.config, "farm_exchange", m); err != nil {
			return nil, err
		}
		plots, w, err := t.farmState(ctx, m, true)
		if err != nil {
			return nil, err
		}
		return fn(t, farmOptions{plots, w})
	})
}

func (s *RewardsService) Farm(ctx context.Context, uid int64) (RewardData, error) {
	m, err := requestMembership(ctx, uid)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	view, err := loadRewardConfig(ctx, tx, false)
	if err != nil {
		return nil, err
	}
	t := &rewardTx{Tx: tx, uid: uid, config: view.Config, date: rewardDates(s.now(), view.Config)}
	plots, wallet, err := t.farmState(ctx, m, false)
	if err != nil {
		return nil, err
	}
	cfg := t.config
	used, err := t.countToday(ctx, "farm_pest")
	if err != nil {
		return nil, err
	}
	exchanges := make([]RewardData, 0, len(cfg.Farm.ExchangeItems))
	for _, p := range cfg.Farm.ExchangeItems {
		n, err := t.weeklyExchange(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		exchanges = append(exchanges, RewardData{"id": p.ID, "name": p.Name, "target_type": p.TargetType, "cost_coins": p.CostCoins, "reward_amount": p.RewardAmount, "weekly_limit": p.WeeklyLimit, "enabled": p.Enabled, "used_this_week": n, "remaining_this_week": max(0, p.WeeklyLimit-n)})
	}
	return RewardData{"enabled": rewardActionEnabled(cfg, "farm_exchange"), "eligible": rewardEligibility(cfg, m), "unlocked_plots": cfg.Farm.PlotsByLevel[rewardLevel(m)], "water_speedup_percent": cfg.Farm.WaterSpeedupPercent, "daily_pest_clears_used": used, "daily_pest_clear_limit": cfg.Farm.DailyPestClearLimit, "pest_clear_coins": cfg.Farm.PestClearCoins, "server_time": t.date.now, "plots": plots, "crops": append([]RewardCrop{}, cfg.Farm.Crops...), "exchange_items": exchanges, "wallet": wallet.view()}, nil
}

func rewardPlots(plots []rewardFarmPlot, indexes []int, allReady bool) ([]int, error) {
	if len(indexes) == 0 && allReady {
		out := make([]int, 0)
		for _, p := range plots {
			if p.Ready {
				out = append(out, p.Index)
			}
		}
		return out, nil
	}
	if len(indexes) == 0 || len(indexes) > 16 {
		return nil, rewardInvalid("Select between 1 and 16 farm plots")
	}
	seen := map[int]bool{}
	for _, i := range indexes {
		if i < 0 || i >= len(plots) || !plots[i].Unlocked || seen[i] {
			return nil, rewardInvalid("Invalid, locked or repeated plot index")
		}
		seen[i] = true
	}
	return indexes, nil
}

func (s *RewardsService) Plant(ctx context.Context, uid int64, indexes []int, crop string) (RewardData, error) {
	return s.farmMutation(ctx, uid, func(t *rewardTx, o farmOptions) (RewardData, error) {
		indices, err := rewardPlots(o.plots, indexes, false)
		if err != nil {
			return nil, err
		}
		c, ok := rewardFindCrop(t.config, crop)
		if !ok || !c.Enabled {
			return nil, rewardInvalid("Unknown or disabled crop")
		}
		cost := int64(c.SeedCost) * int64(len(indices))
		w := o.wallet
		if c.RareOnly {
			cost = 0
			if w.Seeds[crop] < int64(len(indices)) {
				return nil, rewardConflict("INSUFFICIENT_SEEDS", "Not enough rare seeds")
			}
			w.Seeds[crop] -= int64(len(indices))
		}
		if w.Coins < cost {
			return nil, rewardConflict("INSUFFICIENT_COINS", "Not enough farm coins")
		}
		w.Coins -= cost
		planted := t.date.now.Truncate(time.Microsecond)
		mature := planted.Add(time.Duration(c.GrowMinutes) * time.Minute)
		for _, i := range indices {
			p := &o.plots[i]
			if p.Crop != "" {
				return nil, rewardConflict("PLOT_OCCUPIED", "Farm plot already contains a crop")
			}
			p.Crop = crop
			p.Planted = &planted
			p.Mature = &mature
			if err = t.savePlot(ctx, *p); err != nil {
				return nil, err
			}
		}
		if err = w.save(ctx, t.Tx, uid); err != nil {
			return nil, err
		}
		return RewardData{"plots": o.plots, "wallet": w.view(), "planted_count": len(indices), "cost_coins": cost}, nil
	})
}

func (s *RewardsService) Water(ctx context.Context, uid int64, index int) (RewardData, error) {
	return s.farmMutation(ctx, uid, func(t *rewardTx, o farmOptions) (RewardData, error) {
		if _, err := rewardPlots(o.plots, []int{index}, false); err != nil {
			return nil, err
		}
		p := o.plots[index]
		if p.Planted == nil || p.Mature == nil || !p.Mature.After(t.date.now) || p.Watered {
			return nil, rewardConflict("CANNOT_WATER_PLOT", "Only an unwatered growing crop can be watered")
		}
		w := o.wallet
		if w.Water < 1 {
			return nil, rewardConflict("INSUFFICIENT_WATER_DROPS", "No acceleration water drops available")
		}
		w.Water--
		speedup := p.Mature.Sub(*p.Planted) * time.Duration(t.config.Farm.WaterSpeedupPercent) / 100
		mature := p.Mature.Add(-speedup)
		if mature.Before(t.date.now) {
			mature = t.date.now
		}
		p.Mature = &mature
		p.Watered = true
		p.Ready = !mature.After(t.date.now) && !p.Pest
		if err := t.savePlot(ctx, p); err != nil {
			return nil, err
		}
		if err := w.save(ctx, t.Tx, uid); err != nil {
			return nil, err
		}
		return RewardData{"plot": p, "wallet": w.view()}, nil
	})
}

func (s *RewardsService) Harvest(ctx context.Context, uid int64, indexes []int) (RewardData, error) {
	var rolls []CardRoll
	out, err := s.farmMutation(ctx, uid, func(t *rewardTx, o farmOptions) (RewardData, error) {
		indices, err := rewardPlots(o.plots, indexes, true)
		if err != nil {
			return nil, err
		}
		var coins, tickets int64
		harvested := make(map[int]string, len(indices))
		for _, i := range indices {
			p := &o.plots[i]
			if !p.Ready {
				return nil, rewardConflict("PLOT_NOT_READY", "Crop is not ready or has an active pest")
			}
			c, ok := rewardFindCrop(t.config, p.Crop)
			if !ok {
				return nil, rewardConflict("CROP_UNAVAILABLE", "Planted crop no longer exists")
			}
			coins += int64(c.HarvestCoins)
			tickets += int64(c.BonusLotteryTickets)
			harvested[i] = p.Crop
			*p = rewardFarmPlot{Index: i, Unlocked: true}
			if err = t.savePlot(ctx, *p); err != nil {
				return nil, err
			}
		}
		w := o.wallet
		w.Coins += coins
		w.Tickets += tickets
		if len(indices) > 0 {
			if err = w.save(ctx, t.Tx, uid); err != nil {
				return nil, err
			}
			id, err := t.activity(ctx, "farm_harvest", "", RewardData{"plot_indexes": indices, "coins_gained": coins, "tickets_gained": tickets})
			if err != nil {
				return nil, err
			}
			if profile := t.config.Cards.Sources.Farm; profile.Enabled && t.config.Cards.Enabled {
				for _, index := range indices {
					crop := harvested[index]
					chance, ok := profile.CropChances[crop]
					if !ok {
						chance = profile.DefaultChance
					}
					rolls = append(rolls, CardRoll{Chance: chance, IdemKey: "harvest:" + strconv.FormatInt(id, 10) + ":" + strconv.Itoa(index), Detail: crop})
				}
			}
		}
		return RewardData{"harvested_count": len(indices), "coins_gained": coins, "tickets_gained": tickets, "plots": o.plots, "wallet": w.view()}, nil
	})
	return s.withCardDrops(ctx, uid, cardFarm, out, err, rolls)
}

func (s *RewardsService) ClearPest(ctx context.Context, uid int64, index int) (RewardData, error) {
	return s.farmMutation(ctx, uid, func(t *rewardTx, o farmOptions) (RewardData, error) {
		if _, err := rewardPlots(o.plots, []int{index}, false); err != nil {
			return nil, err
		}
		p := o.plots[index]
		if !p.Pest {
			return nil, rewardConflict("NO_ACTIVE_PEST", "This plot has no active pest")
		}
		count, err := t.countToday(ctx, "farm_pest")
		if err != nil {
			return nil, err
		}
		limit := t.config.Farm.DailyPestClearLimit
		now := t.date.now
		p.Pest = false
		p.Cleared = &now
		p.Ready = p.Mature != nil && !p.Mature.After(now)
		gain := 0
		usedAfter := count
		if count < limit {
			gain = t.config.Farm.PestClearCoins
			usedAfter = count + 1
		}
		w := o.wallet
		if gain > 0 {
			w.Coins += int64(gain)
		}
		if err = t.savePlot(ctx, p); err != nil {
			return nil, err
		}
		if gain > 0 {
			if err = w.save(ctx, t.Tx, uid); err != nil {
				return nil, err
			}
			if _, err = t.activity(ctx, "farm_pest", "", RewardData{"plot_index": index, "coins_gained": gain}); err != nil {
				return nil, err
			}
		}
		return RewardData{"coins_gained": gain, "daily_pest_clears_used": usedAfter, "daily_pest_clear_limit": limit, "plot": p, "wallet": w.view()}, nil
	})
}

func (s *RewardsService) ExchangeFarm(ctx context.Context, uid int64, client RewardClient, id string, proof RewardProof) (RewardData, error) {
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "farm_exchange", nil); err != nil {
		return nil, err
	}
	item, ok := rewardFindExchange(view.Config, id)
	if !ok {
		return nil, rewardInvalid("Unknown or disabled farm exchange")
	}
	m, err := requestMembership(ctx, uid)
	if err != nil {
		return nil, err
	}
	credit := item.TargetType == "bonus_credit"
	if err = rewardGate(view.Config, "farm_exchange", m); err != nil {
		return nil, err
	}
	if err = s.verifyCaptcha(ctx, view.Config, client, proof, credit); err != nil {
		return nil, err
	}
	return s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		if t.revision != view.Revision {
			return nil, errRewardConfigConflict
		}
		count, err := t.weeklyExchange(ctx, id)
		if err != nil {
			return nil, err
		}
		if count >= item.WeeklyLimit {
			return nil, rewardLimited("FARM_WEEKLY_LIMIT", "Weekly exchange limit reached")
		}
		if err := t.consumeProof(ctx, client, exchangingFarm, proof, credit || item.TargetType == "lottery_ticket"); err != nil {
			return nil, err
		}
		_, w, err := t.farmState(ctx, m, true)
		if err != nil {
			return nil, err
		}
		if w.Coins < int64(item.CostCoins) {
			return nil, rewardConflict("INSUFFICIENT_COINS", "Not enough farm coins")
		}
		activity := RewardData{"item_id": id, "target_type": item.TargetType, "reward_amount": item.RewardAmount, "balance_capped": false}
		out := RewardData{"item_id": id, "target_type": item.TargetType, "reward_amount": item.RewardAmount, "balance_capped": false, "used_this_week": count + 1, "remaining_this_week": item.WeeklyLimit - count - 1}
		var items []coreclient.BonusGrantItem
		dlt := rewardDeltas{}
		switch item.TargetType {
		case "bonus_credit":
			items = append(items, t.creditItem("farm_exchange", "", rewardDecimal(item.RewardAmount)))
			if item.RewardAmount == 0 {
				out["bucket_key"], out["expires_at"] = t.date.week, t.date.expires
				activity["bucket_key"], activity["expires_at"] = t.date.week, t.date.expires
			}
		case "water_drops":
			dlt.Water = int64(item.RewardAmount)
		case "lottery_ticket":
			dlt.Tickets = int64(item.RewardAmount)
		}
		return t.stageGrant(ctx, exchangingFarm, "farm_exchange", id, rewardGrant{Cost: rewardCost{Coins: int64(item.CostCoins)}, Rewards: dlt, Activity: activity, Response: out, Request: coreclient.BonusGrantRequest{Items: items}})
	})
}
