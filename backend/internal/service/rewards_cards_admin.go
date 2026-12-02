package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/lib/pq"
	"log/slog"
	"math"
	"strings"
	"time"
)

type CardCatalogRequest struct {
	Revision int64           `json:"revision"`
	Item     CardCatalogItem `json:"item"`
}

func validateCardCatalogItem(c CardCatalogItem) error {
	if !cardIDPattern.MatchString(c.CardID) || !cardSeriesKey.MatchString(c.SeriesKey) || !validCardRarity(c.Rarity) ||
		!validCardText(c.Code, 1, 16) || !rewardIdentifier.MatchString(c.Code) || !validCardText(c.Name, 1, 64) || strings.TrimSpace(c.Name) == "" ||
		!validCardText(c.Lore, 0, 500) || !cardImageKey.MatchString(c.ImageKey) || !rewardInt(c.ImageVersion, 1, 1000000) ||
		int64(c.SortOrder) < math.MinInt32 || int64(c.SortOrder) > math.MaxInt32 {
		return rewardInvalid("Invalid card metadata")
	}
	if c.PopoutMode != "none" && (!c.HasPopout || (c.PopoutMode != "top" && c.PopoutMode != "right")) {
		return rewardInvalid("Invalid popout mode")
	}
	if len(c.Sources) > 6 {
		return rewardInvalid("Invalid catalog sources")
	}
	seen := make(map[string]bool, len(c.Sources))
	for _, src := range c.Sources {
		switch CardSource(src) {
		case cardAPI, cardImage, cardFarm, cardCheckin, cardLottery, cardMinigame:
		default:
			return rewardInvalid("Invalid catalog source")
		}
		if seen[src] {
			return rewardInvalid("Duplicate catalog source")
		}
		seen[src] = true
	}
	return nil
}

func (s *CardCollectionService) AdminListCatalog(ctx context.Context) (RewardData, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var revision int64
	if err = tx.QueryRowContext(ctx, `SELECT revision FROM reward_system_configs WHERE id=1`).Scan(&revision); err != nil {
		return nil, err
	}
	type catalogAdminItem struct {
		CardCatalogItem
		Holders int64 `json:"holders"`
	}
	items := make([]catalogAdminItem, 0)
	rows, err := tx.QueryContext(ctx, `SELECT `+cardCatalogColumns+`,COALESCE(h.holders,0) FROM reward_card_catalog c
LEFT JOIN (SELECT card_id AS owned_card_id,count(*) AS holders FROM user_cards GROUP BY card_id) h ON h.owned_card_id=c.card_id
ORDER BY series_key,sort_order,card_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item catalogAdminItem
		if err = rows.Scan(append(item.destinations(), &item.Holders)...); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return RewardData{"revision": revision, "items": items}, tx.Commit()
}

func (s *CardCollectionService) AdminCreateCard(ctx context.Context, actor int64, req CardCatalogRequest) (RewardData, error) {
	return s.adminSaveCard(ctx, actor, "", req)
}

func (s *CardCollectionService) AdminUpdateCard(ctx context.Context, actor int64, id string, req CardCatalogRequest) (RewardData, error) {
	if id == "" || id != req.Item.CardID {
		return nil, rewardInvalid("card_id is immutable")
	}
	return s.adminSaveCard(ctx, actor, id, req)
}

func (s *CardCollectionService) adminSaveCard(ctx context.Context, actor int64, id string, req CardCatalogRequest) (RewardData, error) {
	if req.Revision < 1 {
		return nil, rewardInvalid("revision is required")
	}
	item := req.Item
	if item.Sources == nil {
		item.Sources = []string{}
	}
	if err := validateCardCatalogItem(item); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout = '1s'; SET LOCAL statement_timeout = '3s'`); err != nil {
		return nil, err
	}
	var revision int64
	var raw []byte
	err = tx.QueryRowContext(ctx, `UPDATE reward_system_configs SET revision=revision+1,updated_at=NOW(),updated_by=$1 WHERE id=1 AND revision=$2 RETURNING revision,config_json`, actor, req.Revision).Scan(&revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRewardConfigConflict
	}
	if err != nil {
		return nil, err
	}
	var cfg RewardSystemConfig
	if err = json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if _, ok := cfg.Cards.seriesByKey(item.SeriesKey); !ok {
		return nil, rewardInvalid("Unknown series_key")
	}
	args := []any{item.CardID, item.SeriesKey, item.Code, item.Name, item.Rarity, item.Lore, pq.Array(item.Sources), item.ImageKey, item.ImageVersion, item.PopoutMode, item.HasPopout, item.SortOrder, item.Enabled}
	if id == "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO reward_card_catalog(`+cardCatalogColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, args...)
	} else {
		var rarity, series string
		if err = tx.QueryRowContext(ctx, `SELECT rarity,series_key FROM reward_card_catalog WHERE card_id=$1 FOR NO KEY UPDATE`, id).Scan(&rarity, &series); errors.Is(err, sql.ErrNoRows) {
			return nil, rewardInvalid("Unknown card_id")
		}
		if err != nil {
			return nil, err
		}
		if rarity != item.Rarity || series != item.SeriesKey {
			var held bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_cards WHERE card_id=$1)`, id).Scan(&held); err != nil {
				return nil, err
			}
			if held {
				return nil, rewardConflict("CARD_IN_USE", "Cannot change rarity or series of a collected card")
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE reward_card_catalog SET series_key=$2,code=$3,name=$4,rarity=$5,lore=$6,sources=$7,image_key=$8,image_version=$9,
popout_mode=$10,has_popout=$11,sort_order=$12,enabled=$13,updated_at=NOW() WHERE card_id=$1`, args...)
	}
	if err != nil {
		var pg *pq.Error
		if errors.As(err, &pg) && pg.Code == "23505" {
			return nil, rewardConflict("CARD_CATALOG_CONFLICT", "card_id or code already exists")
		}
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.reloadAfterPublish(ctx)
	return RewardData{"revision": revision, "item": item}, nil
}

func (s *CardCollectionService) reloadAfterPublish(ctx context.Context) {
	if err := s.reload(context.WithoutCancel(ctx), true); err != nil {
		slog.Warn("reload published card configuration", "error", err)
	}
}

type CardGrantRequest struct {
	RequestID string `json:"request_id"`
	UserID    int64  `json:"user_id"`
	CardID    string `json:"card_id,omitempty"`
	IsHolo    bool   `json:"is_holo,omitempty"`
	Shards    int64  `json:"shards,omitempty"`
	Packs     int    `json:"packs,omitempty"`
	Reason    string `json:"reason"`
}

type cardGrantReceipt struct {
	CardGrantRequest
	OperatorID int64            `json:"operator_id"`
	Results    []CardDropResult `json:"results"`
}

func (s *CardCollectionService) AdminGrantCards(ctx context.Context, actor int64, req CardGrantRequest) (out RewardData, err error) {
	id, err := normalizeCardRequestID(req.RequestID)
	if err != nil {
		return nil, err
	}
	req.RequestID = id
	req.Reason = strings.TrimSpace(req.Reason)
	if req.UserID <= 0 || !validCardText(req.Reason, 1, 200) || req.Shards < 0 || req.Shards > math.MaxInt32 || req.Packs < 0 || req.Packs > math.MaxInt32 ||
		(req.CardID == "" && (req.IsHolo || (req.Shards == 0 && req.Packs == 0))) || (req.CardID != "" && !cardIDPattern.MatchString(req.CardID)) {
		return nil, rewardInvalid("Invalid card grant")
	}
	snap, err := s.cardWriteSnapshot()
	if err != nil {
		return nil, err
	}
	err = s.cardMutation(ctx, req.UserID, snap, func(ctx context.Context, t *cardTx) error {
		const activity = "card_admin_grant"
		var receipt cardGrantReceipt
		replayed, err := t.receipt(ctx, activity, id, &receipt)
		if err != nil {
			return err
		}
		if replayed {
			if receipt.CardGrantRequest != req {
				return errCardIdempotency
			}
		} else {
			if t.w.Shards > math.MaxInt64-req.Shards || t.w.Packs > math.MaxInt32-req.Packs {
				return rewardInvalid("Grant would exceed wallet capacity")
			}
			receipt = cardGrantReceipt{CardGrantRequest: req, OperatorID: actor, Results: []CardDropResult{}}
			if req.CardID != "" {
				item := snap.byID[req.CardID]
				if !snap.active(item) {
					return rewardInvalid("Unknown or disabled card_id")
				}
				receipt.Results, err = t.applyDrops(ctx, []cardPendingDrop{{item: item, source: cardAdmin, key: "admin:" + id, holo: req.IsHolo}})
				if err != nil {
					return err
				}
			}
			if t.w.Shards > math.MaxInt64-req.Shards {
				return rewardInvalid("Grant would exceed wallet capacity")
			}
			t.w.Shards += req.Shards
			t.w.Packs += req.Packs
			t.changed = true
			if err = t.activity(ctx, activity, id, receipt); err != nil {
				return err
			}
		}
		wallet, err := t.walletView(ctx)
		out = RewardData{"request_id": id, "replayed": replayed, "results": receipt.Results, "wallet": wallet}
		return err
	})
	return
}

func (s *CardCollectionService) AdminGetUserCards(ctx context.Context, uid int64) (RewardData, error) {
	snap := s.snap.Load()
	if snap == nil {
		return nil, errCardUnavailable
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND deleted_at IS NULL)`, uid).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, errCardUserNotFound
	}
	v, err := s.readCards(ctx, uid, snap, 100)
	if err != nil {
		return nil, err
	}
	return buildCardsView(snap, v, true), nil
}

type cardCollectorCache struct {
	revision int64
	at       time.Time
	stats    RewardData
}

func (s *CardCollectionService) cardCollectorStats(ctx context.Context, snap *cardSnapshot) (RewardData, error) {
	if p := s.collectorStats.Load(); p != nil && p.revision == snap.revision && time.Since(p.at) < time.Minute {
		return p.stats, nil
	}
	v, err, _ := s.collectors.Do("collectors", func() (any, error) {
		if p := s.collectorStats.Load(); p != nil && p.revision == snap.revision && time.Since(p.at) < time.Minute {
			return p.stats, nil
		}
		ids := make([]string, 0, len(snap.byID))
		for _, c := range snap.byID {
			if snap.active(c) {
				ids = append(ids, c.CardID)
			}
		}
		var users, complete, holo int64
		err := s.db.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE $2>0 AND owned=$2),count(*) FILTER(WHERE $2>0 AND holo=$2)
FROM (SELECT count(*) FILTER(WHERE card_id=ANY($1)) AS owned,count(*) FILTER(WHERE is_holo AND card_id=ANY($1)) AS holo FROM user_cards GROUP BY user_id) x`, pq.Array(ids), len(ids)).Scan(&users, &complete, &holo)
		if err != nil {
			return nil, err
		}
		stats := RewardData{"users_with_cards": users, "users_completed": complete, "users_holo_completed": holo}
		s.collectorStats.Store(&cardCollectorCache{snap.revision, time.Now(), stats})
		return stats, nil
	})
	if err != nil {
		return nil, err
	}
	stats, ok := v.(RewardData)
	if !ok {
		return nil, errors.New("unexpected collector stats type")
	}
	return stats, nil
}

func (s *CardCollectionService) AdminGetCardStats(ctx context.Context) (RewardData, error) {
	snap := s.snap.Load()
	if snap == nil {
		return nil, errCardUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	now := time.Now()
	local := now.In(snap.loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, snap.loc)
	next := day.AddDate(0, 0, 1)
	counts := map[CardSource]int64{}
	for _, src := range []CardSource{cardAPI, cardImage, cardFarm, cardCheckin, cardLottery, cardMinigame, cardPackAll, cardPackSeries, cardPackPremium, cardPackGift, cardAdmin} {
		counts[src] = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT source,count(*) FROM user_card_drop_events WHERE created_at >=$1 AND created_at<$2 AND source NOT IN ('pack_all','pack_series','pack_premium','pack_gift') GROUP BY source`, day, next)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var source CardSource
		var n int64
		if err = rows.Scan(&source, &n); err != nil {
			return nil, err
		}
		counts[source] = n
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT payload->>'pack_type',sum((payload->>'quantity')::bigint) FROM reward_activity_logs WHERE activity_date=$1::date AND activity_type='card_pack_open' GROUP BY 1`, day.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var packs int64
	for rows.Next() {
		var pack string
		var n int64
		if err = rows.Scan(&pack, &n); err != nil {
			return nil, err
		}
		counts[CardSource("pack_"+pack)] = n
		packs += n
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var spent, holo int64
	if err = s.db.QueryRowContext(ctx, `SELECT COALESCE(sum((payload->>'cost')::bigint),0),count(*) FILTER(WHERE activity_type='card_holo_upgrade') FROM reward_activity_logs WHERE activity_date=$1::date AND activity_type IN ('card_pack_open','card_holo_upgrade')`, day.Format(time.DateOnly)).Scan(&spent, &holo); err != nil {
		return nil, err
	}
	collectors, err := s.cardCollectorStats(ctx, snap)
	if err != nil {
		return nil, err
	}
	m := &s.metrics
	return RewardData{"pipeline": RewardData{"instance_id": s.instanceID, "offered": m.offered.Load(), "hits": m.hits.Load(), "enqueued": m.enqueued.Load(),
		"dropped_full": m.droppedFull.Load(), "dropped_closed": m.droppedClosed.Load(), "dropped_breaker": m.droppedBreaker.Load(), "dropped_shutdown": m.droppedShutdown.Load(), "capped": m.capped.Load(),
		"persisted_events": m.persisted.Load(), "skipped_idempotent": m.skipped.Load(), "failed_tx": m.failed.Load(), "queue_len": len(s.queue), "queue_cap": cap(s.queue), "breaker_open": s.breakerOpen(now), "last_error_at": cardErrorTime(m.lastError.Load()), "last_flush_ms": m.flushMillis.Load()},
		"today": RewardData{"drops_by_source": counts, "packs_opened": packs, "shards_spent": spent, "holo_upgrades": holo}, "collectors": collectors}, nil
}

func cardErrorTime(t int64) *time.Time {
	if t == 0 {
		return nil
	}
	v := time.Unix(t, 0).UTC()
	return &v
}
