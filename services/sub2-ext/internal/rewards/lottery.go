package rewards

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
)

func publicRewardPrize(p RewardPrize) RewardData {
	out := RewardData{"id": p.ID, "name": p.Name, "type": p.Type, "amount": p.Amount}
	if p.ItemKey != "" {
		out["item_key"] = p.ItemKey
	}
	return out
}

// publicWheelPrize intentionally omits prize amounts and probabilities from
// the user-facing wheel display while keeping full economics admin-only.
func publicWheelPrize(p RewardPrize) RewardData {
	out := RewardData{"id": p.ID, "name": p.Name, "type": p.Type}
	if p.ItemKey != "" {
		out["item_key"] = p.ItemKey
	}
	return out
}

func (s *RewardsService) Lottery(ctx context.Context, uid int64) (RewardData, error) {
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	c := view.Config
	date := rewardDates(s.now(), c)
	w, err := loadRewardWallet(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	count, err := rewardCount(ctx, s.db, uid, "lottery_draw", date.date, date.day.AddDate(0, 0, 1).Format(time.DateOnly), "")
	if err != nil {
		return nil, err
	}
	prizes := make([]RewardData, 0)
	for _, p := range c.Lottery.Prizes {
		if p.Enabled && p.Weight > 0 {
			prizes = append(prizes, publicWheelPrize(p))
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,payload,created_at FROM reward_activity_logs WHERE user_id=$1 AND activity_type='lottery_draw' AND status='committed' ORDER BY id DESC LIMIT 20`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	records := make([]RewardData, 0)
	for rows.Next() {
		var id int64
		var raw []byte
		var at time.Time
		var row RewardData
		if err = rows.Scan(&id, &raw, &at); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &row); err != nil {
			return nil, err
		}
		row["id"] = id
		row["created_at"] = at
		records = append(records, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return RewardData{"enabled": rewardActionEnabled(c, "lottery"), "tickets": w.Tickets, "daily_draws_used": count, "daily_draw_limit": c.Lottery.DailyDrawLimit, "prizes": prizes, "recent_records": records}, nil
}

func lotteryWeight(prizes []RewardPrize) float64 {
	var sum float64
	for _, p := range prizes {
		if p.Enabled && p.Weight > 0 {
			sum += p.Weight
		}
	}
	return sum
}
func pickRewardPrize(prizes []RewardPrize, draw float64) (RewardPrize, bool) {
	var last RewardPrize
	for _, p := range prizes {
		if p.Enabled && p.Weight > 0 {
			last = p
			if draw < p.Weight {
				return p, true
			}
			draw -= p.Weight
		}
	}
	return last, last.ID != ""
}

func (s *RewardsService) DrawLottery(ctx context.Context, uid int64, client RewardClient, proof RewardProof) (RewardData, error) {
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "lottery", nil); err != nil {
		return nil, err
	}
	m, err := requestMembership(ctx, uid)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "lottery", m); err != nil {
		return nil, err
	}
	return s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		if t.revision != view.Revision {
			return nil, errRewardConfigConflict
		}
		count, err := t.countToday(ctx, "lottery_draw")
		if err != nil {
			return nil, err
		}
		if count >= t.config.Lottery.DailyDrawLimit {
			return nil, rewardLimited("LOTTERY_DAILY_LIMIT", "Daily lottery draw limit reached")
		}
		if err := t.consumeProof(ctx, client, drawingLottery, proof, false); err != nil {
			return nil, err
		}
		w, err := loadRewardWallet(ctx, t.Tx, uid)
		if err != nil {
			return nil, err
		}
		if w.Tickets < 1 {
			return nil, rewardConflict("INSUFFICIENT_TICKETS", "No lottery tickets available")
		}
		const resolution = 1 << 53
		n, err := rewardRandom(resolution)
		if err != nil {
			return nil, err
		}
		p, ok := pickRewardPrize(t.config.Lottery.Prizes, float64(n)/resolution*lotteryWeight(t.config.Lottery.Prizes))
		if !ok {
			return nil, rewardDisabled()
		}
		out := RewardData{"prize": publicRewardPrize(p), "balance_capped": false}
		entry := RewardData{"prize_id": p.ID, "prize_name": p.Name, "prize_type": p.Type, "amount": p.Amount}
		dlt := rewardDeltas{CardSource: cardLottery}
		if profile := t.config.Cards.Sources.Lottery; profile.Enabled && t.config.Cards.Enabled {
			dlt.CardRolls = []CardRoll{{Chance: profile.Chance, Detail: p.ID}}
		}
		var items []coreclient.BonusGrantItem
		switch p.Type {
		case "bonus_credit":
			items = append(items, t.creditItem("lottery", "", rewardDecimal(p.Amount)))
			if p.Amount == 0 {
				out["bucket_key"], out["expires_at"] = t.date.week, t.date.expires
			}
		case "farm_coins":
			dlt.Coins = int64(p.Amount)
		case "water_drops":
			dlt.Water = int64(p.Amount)
		case "rare_seed":
			w.Seeds[p.ItemKey] += int64(p.Amount)
			raw, err := json.Marshal(w.Seeds)
			if err != nil {
				return nil, err
			}
			if err = sqlWriter(t.Tx).one(ctx, `UPDATE user_reward_wallets SET seed_inventory=$2,updated_at=now() WHERE user_id=$1`, uid, string(raw)); err != nil {
				return nil, err
			}
		}
		return t.stageGrant(ctx, drawingLottery, "lottery_draw", p.ID, rewardGrant{Cost: rewardCost{Tickets: 1}, Rewards: dlt, Activity: entry, Response: out, Request: coreclient.BonusGrantRequest{Items: items}})
	})
}
