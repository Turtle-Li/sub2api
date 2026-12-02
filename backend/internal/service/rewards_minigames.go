package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
)

func rewardValidScore(game string, score int) bool {
	if score < 0 || score > math.MaxInt32 {
		return false
	}
	for _, key := range rewardGames {
		if key == game {
			return true
		}
	}
	return false
}

func (s *RewardsService) Minigames(ctx context.Context, uid int64) (RewardData, error) {
	cfg, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	c := cfg.Config
	date := rewardDates(s.now(), c)
	count, err := rewardCount(ctx, s.db, uid, "minigame_claim", date.date, date.day.AddDate(0, 0, 1).Format(time.DateOnly), "")
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT game_key,best_score,best_meta,play_count,last_played_at FROM user_minigame_records WHERE user_id=$1 ORDER BY game_key`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	records := make([]RewardData, 0, 3)
	for rows.Next() {
		var key string
		var best, plays int
		var meta json.RawMessage
		var at time.Time
		if err = rows.Scan(&key, &best, &meta, &plays, &at); err != nil {
			return nil, err
		}
		records = append(records, RewardData{"game_key": key, "best_score": best, "best_meta": meta, "play_count": plays, "last_played_at": at})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	m := c.Minigames
	return RewardData{"enabled": c.Enabled && c.MinigamesEnabled, "daily_claim_enabled": rewardActionEnabled(c, "minigame_claim"), "daily_claimed_today": count > 0, "daily_reward_coins": m.DailyRewardCoins, "daily_reward_water_drops": m.DailyRewardWaterDrops, "daily_reward_bonus_credit": m.DailyRewardBonusCredit, "thresholds": m.Thresholds, "records": records}, nil
}

func (s *RewardsService) SaveMinigameScore(ctx context.Context, uid int64, game string, score int, meta map[string]json.RawMessage) (RewardData, error) {
	if !rewardValidScore(game, score) {
		return nil, rewardInvalid("Invalid minigame or score")
	}
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(meta)
	if err != nil || len(raw) > 4096 {
		return nil, rewardInvalid("Minigame metadata must be an object of at most 4096 bytes")
	}
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if !view.Config.Enabled || !view.Config.MinigamesEnabled {
		return nil, rewardDisabled()
	}
	var best, plays int
	var record bool
	// The conflict update serializes only the game record and reports whether
	// this submission beat the prior score, even under concurrent submissions.
	err = s.db.QueryRowContext(ctx, `INSERT INTO user_minigame_records AS r(user_id,game_key,best_score,best_meta,play_count,last_play_new_record)
  SELECT id,$2,$3,$4,1,TRUE FROM users WHERE id=$1 AND deleted_at IS NULL
  ON CONFLICT(user_id,game_key) DO UPDATE SET play_count=r.play_count+1,last_played_at=NOW(),
  last_play_new_record=EXCLUDED.best_score>r.best_score,best_score=GREATEST(r.best_score,EXCLUDED.best_score),
  best_meta=CASE WHEN EXCLUDED.best_score>r.best_score THEN EXCLUDED.best_meta ELSE r.best_meta END
  RETURNING best_score,play_count,last_play_new_record`, uid, game, score, string(raw)).Scan(&best, &plays, &record)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return RewardData{"game_key": game, "best_score": best, "is_new_record": record, "play_count": plays}, nil
}

func (s *RewardsService) ClaimMinigame(ctx context.Context, uid int64, client RewardClient, game string, score int, proof RewardProof) (RewardData, error) {
	if !rewardValidScore(game, score) {
		return nil, rewardInvalid("Invalid minigame or score")
	}
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "minigame_claim", nil); err != nil {
		return nil, err
	}
	m, err := s.members.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	if err = rewardGate(view.Config, "minigame_claim", m); err != nil {
		return nil, err
	}
	if score < view.Config.Minigames.Thresholds[game] {
		return nil, rewardInvalid("Minigame score is below the reward threshold")
	}
	if err = s.verifyProof(ctx, view.Config, uid, client, "minigame_claim", proof, true, true); err != nil {
		return nil, err
	}
	var roll CardRoll
	out, err := s.userMutation(ctx, uid, func(t *rewardTx) (RewardData, error) {
		if view.Revision != t.revision {
			return nil, errRewardConfigConflict
		}
		count, err := t.countToday(ctx, "minigame_claim")
		if err != nil {
			return nil, err
		}
		if count > 0 {
			return nil, rewardConflict("MINIGAME_ALREADY_CLAIMED", "The daily reward was already claimed")
		}
		w, err := loadRewardWallet(ctx, t.Tx, uid)
		if err != nil {
			return nil, err
		}
		m := t.config.Minigames
		amount, b, _, err := t.grant(ctx, rewardDecimal(m.DailyRewardBonusCredit), "minigame_daily", t.date.date, "", nil, false)
		if err != nil {
			return nil, err
		}
		w.Coins += int64(m.DailyRewardCoins)
		w.Water += int64(m.DailyRewardWaterDrops)
		if err = w.save(ctx, t.Tx, uid); err != nil {
			return nil, err
		}
		out := RewardData{"coins_gained": m.DailyRewardCoins, "water_drops_gained": m.DailyRewardWaterDrops, "bonus_credit_gained": rewardAmount(amount), "daily_claimed_today": true}
		if b.ID != 0 {
			out["bucket_key"] = b.Key
			out["expires_at"] = b.Expires
		}
		log := RewardData{"game_key": game, "score": score, "coins_gained": m.DailyRewardCoins, "water_drops_gained": m.DailyRewardWaterDrops, "bonus_credit_gained": rewardAmount(amount)}
		if _, err = t.activity(ctx, "minigame_claim", game, log); err != nil {
			return nil, err
		}
		out["wallet"] = w.view()
		if profile := t.config.Cards.Sources.Minigame; profile.Enabled && t.config.Cards.Enabled {
			roll = CardRoll{Chance: profile.Chance, IdemKey: "minigame:" + t.date.date, Detail: game}
		}
		return out, nil
	})
	return s.withCardDrops(ctx, uid, cardMinigame, out, err, []CardRoll{roll})
}
