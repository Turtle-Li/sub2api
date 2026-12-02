package service

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,payload,created_at FROM reward_activity_logs WHERE user_id=$1 AND activity_type='lottery_draw' ORDER BY id DESC LIMIT 20`, uid)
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
	m, err := s.members.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "lottery", m); err != nil {
		return nil, err
	}
	if err = s.verifyProof(ctx, view.Config, uid, client, "lottery", proof, false, false); err != nil {
		return nil, err
	}
	var roll CardRoll
	out, err := s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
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
		w.Tickets--
		capped := false
		out := RewardData{}
		entry := RewardData{"prize_id": p.ID, "prize_name": p.Name, "prize_type": p.Type}
		switch p.Type {
		case "bonus_credit":
			amount, b, cap, err := t.grant(ctx, rewardDecimal(p.Amount), "lottery", uuid.NewString(), "", nil, false)
			if err != nil {
				return nil, err
			}
			p.Amount = rewardAmount(amount)
			capped = cap
			if b.ID != 0 {
				out["bucket_key"] = b.Key
				out["expires_at"] = b.Expires
				entry["bucket_key"] = b.Key
				entry["expires_at"] = b.Expires
			}
		case "farm_coins":
			w.Coins += int64(p.Amount)
		case "water_drops":
			w.Water += int64(p.Amount)
		case "rare_seed":
			w.Seeds[p.ItemKey] += int64(p.Amount)
		}
		entry["amount"] = p.Amount
		id, err := t.activity(ctx, "lottery_draw", p.ID, entry)
		if err != nil {
			return nil, err
		}
		if err = w.save(ctx, t.Tx, uid); err != nil {
			return nil, err
		}
		out["prize"] = publicRewardPrize(p)
		out["remaining_tickets"] = w.Tickets
		out["balance_capped"] = capped
		out["wallet"] = w.view()
		if profile := t.config.Cards.Sources.Lottery; profile.Enabled && t.config.Cards.Enabled {
			roll = CardRoll{Chance: profile.Chance, IdemKey: "lottery:" + strconv.FormatInt(id, 10), Detail: p.ID}
		}
		return out, nil
	})
	return s.withCardDrops(ctx, uid, cardLottery, out, err, []CardRoll{roll})
}
