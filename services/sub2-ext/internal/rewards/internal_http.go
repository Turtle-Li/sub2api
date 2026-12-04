package rewards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
)

type activityStats struct {
	Checkins int64   `json:"today_checkin_count"`
	Lottery  int64   `json:"today_lottery_draws"`
	Farm     int64   `json:"today_farm_exchanges"`
	Minigame int64   `json:"today_minigame_claims"`
	Budget   float64 `json:"daily_global_credit_budget"`
}

func (s *RewardsService) adminActivityStatsHTTP(c *gin.Context) {
	date := c.Query("date")
	if d, err := time.Parse(time.DateOnly, date); err != nil || d.Format(time.DateOnly) != date || d.Year() < 1 {
		internalRewardError(c, 400, "INVALID_REQUEST", "Expected date=YYYY-MM-DD")
		return
	}
	ctx := c.Request.Context()
	var stats activityStats
	err := s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM user_checkin_records WHERE checkin_date=$1::date AND status='committed'),
 count(*) FILTER (WHERE activity_type='lottery_draw'),count(*) FILTER (WHERE activity_type='farm_exchange'),count(*) FILTER (WHERE activity_type='minigame_claim'),
 (SELECT (config_json->'anti_abuse'->>'daily_global_credit_budget')::numeric FROM reward_system_configs WHERE id=1)
 FROM reward_activity_logs WHERE activity_date=$1::date AND status='committed'`, date).Scan(&stats.Checkins, &stats.Lottery, &stats.Farm, &stats.Minigame, &stats.Budget)
	if err != nil {
		internalRewardError(c, 503, "SERVICE_UNAVAILABLE", "Reward activity stats are unavailable")
		return
	}
	c.JSON(http.StatusOK, stats)
}

type cardUsageHit struct {
	UserID int64      `json:"user_id"`
	Source CardSource `json:"source"`
	Key    string     `json:"idempotency_key"`
	Detail string     `json:"detail"`
	At     time.Time  `json:"at"`
}

func internalRewardError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}
func (s *RewardsService) usageEventsHTTP(c *gin.Context) {
	if s.paused {
		internalRewardError(c, 503, "MAINTENANCE_WINDOW", errMaintenance.Error())
		return
	}
	var body struct {
		Events []cardUsageHit `json:"events"`
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || !errors.Is(dec.Decode(new(any)), io.EOF) || len(body.Events) == 0 || len(body.Events) > 64 {
		internalRewardError(c, 400, "INVALID_REQUEST", "Expected 1 to 64 card usage events")
		return
	}
	for _, ev := range body.Events {
		if ev.UserID <= 0 || (ev.Source != cardAPI && ev.Source != cardImage) || ev.Key == "" || normalizeCardKey(ev.Key) != ev.Key || ev.At.IsZero() || cardDetail(ev.Detail) != ev.Detail {
			internalRewardError(c, 400, "INVALID_REQUEST", "Invalid card usage event")
			return
		}
	}
	ids, err := s.cards.persistUsageHits(c.Request.Context(), body.Events)
	if err != nil {
		s.log.Warn("persist card usage hits", "error_type", errorType(err))
		internalRewardError(c, 503, "SERVICE_UNAVAILABLE", "Card usage events are temporarily unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"capped_user_ids": ids})
}

// These are hits, not usage observations. Only card identity and holographic
// finish are randomized here. The hard cap is enforced under the wallet lock;
// a nonzero after-cap probability was already rolled remotely.
func (s *CardCollectionService) persistUsageHits(ctx context.Context, events []cardUsageHit) ([]int64, error) {
	capped := []int64{}
	snap := s.snap.Load()
	if snap == nil {
		return nil, errCardUnavailable
	}
	api := snap.cfg.Sources.API
	perUser := make(map[int64][]cardUsageHit, len(events))
	ids := make([]int64, 0, len(events))
	for _, ev := range events {
		if len(perUser[ev.UserID]) == 0 {
			ids = append(ids, ev.UserID)
		}
		perUser[ev.UserID] = append(perUser[ev.UserID], ev)
	}
	slices.Sort(ids)
	for _, uid := range ids {
		hits := perUser[uid]
		userCapped := false
		err := s.runCardMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
			if t.policyRevision != snap.revision {
				return errRewardConfigConflict
			}
			keys := make([]string, len(hits))
			for i, h := range hits {
				keys[i] = h.Key
			}
			seen, err := t.existingDropKeys(ctx, keys)
			if err != nil {
				return err
			}
			today := t.now.In(snap.loc).Format(time.DateOnly)
			for _, h := range hits {
				day := h.At.In(snap.loc).Format(time.DateOnly)
				if day > today {
					day = today
				} // Clock skew cannot move the wallet counters into tomorrow.
				if !t.w.day.Valid || day > t.w.day.String {
					t.w.day = sql.NullString{String: day, Valid: true}
					t.w.api, t.w.farm = 0, 0
					t.changed = true
				}
				current := day == t.w.day.String
				if seen[h.Key] {
					t.skipped++
					continue
				}
				if current && t.w.api >= api.DailySoftCap && api.AfterCapMultiplier == 0 {
					s.metrics.capped.Add(1)
					continue
				}
				if snap.profiles[h.Source].total <= 0 {
					return errCardUnavailable
				}
				item, err := pickCard(snap.profiles[h.Source], cardRandom)
				if err != nil {
					return err
				}
				finish, err := cardRandom()
				if err != nil {
					return err
				}
				drops, err := t.applyDrops(ctx, []cardPendingDrop{{item: item, source: h.Source, key: h.Key, detail: h.Detail, holo: finish < snap.cfg.HoloChance}})
				if err != nil {
					return err
				}
				if len(drops) != 1 {
					return errCardUnavailable
				}
				seen[h.Key] = true
				if current {
					t.w.api = min(32767, t.w.api+1)
				}
			}
			userCapped = t.w.day.Valid && t.w.day.String == today && t.w.api >= api.DailySoftCap
			return nil
		}, s.invalidateCardView, true)
		if err != nil {
			return nil, err
		}
		if userCapped {
			capped = append(capped, uid)
		}
	}
	return capped, nil
}
