package rewards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

func cardCacheKeys(uid int64) (data, fill string) {
	tag := "{" + strconv.FormatInt(uid, 10) + "}"
	return "rewards:cards:u:" + tag, "rewards:cards:fill:u:" + tag
}

func (s *CardCollectionService) invalidateCardView(ctx context.Context, uid int64) {
	if s.cache == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
	defer cancel()
	data, fill := cardCacheKeys(uid)
	_ = s.cache.Del(ctx, data, fill) // A Redis outage is bounded by the data TTL.
}

func (s *CardCollectionService) invalidateCardViews(ctx context.Context, uids []int64) {
	if s.cache == nil || len(uids) == 0 {
		return
	}
	if len(uids) == 1 {
		s.invalidateCardView(ctx, uids[0])
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
	defer cancel()
	pairs := make([][2]string, len(uids))
	for i, uid := range uids {
		data, fill := cardCacheKeys(uid)
		pairs[i] = [2]string{data, fill}
	}
	_ = s.cache.DelPairs(ctx, pairs)
}

func (s *CardCollectionService) loadCardView(ctx context.Context, uid int64, snap *cardSnapshot) (rawCardView, error) {
	if s.cache == nil {
		return s.readCards(ctx, uid, snap, snap.cfg.RecentDropsLimit)
	}
	data, fill := cardCacheKeys(uid)
	read := func() (rawCardView, bool) {
		var state rawCardView
		rctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		b, err := s.cache.GetBytes(rctx, data)
		ok := err == nil && json.Unmarshal(b, &state) == nil && state.Revision == snap.revision
		return state, ok
	}
	if state, ok := read(); ok {
		return state, nil
	}
	token := uuid.NewString()
	rctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	owner, _ := s.cache.SetNX(rctx, fill, token, 5*time.Second)
	cancel()
	if !owner {
		// Another reader may have filled between GET and SET NX; never write
		// without an owned token, even when falling back to PG.
		if state, ok := read(); ok {
			return state, nil
		}
	}
	state, err := s.readCards(ctx, uid, snap, snap.cfg.RecentDropsLimit)
	if err == nil && owner {
		if payload, e := json.Marshal(state); e == nil {
			rctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			written, e := s.cache.CompareAndSet(rctx, fill, data, token, payload, 80000+rand.IntN(20001))
			cancel()
			if e == nil && written == 0 {
				return s.readCards(ctx, uid, snap, snap.cfg.RecentDropsLimit)
			}
		}
	}
	return state, err
}

func (s *CardCollectionService) GetCardsView(ctx context.Context, uid int64, includeCatalog bool) (RewardData, error) {
	snap := s.snap.Load()
	if snap == nil {
		return nil, errCardUnavailable
	}
	if !snap.enabled {
		return RewardData{"enabled": false, "catalog_revision": snap.revision}, nil
	}
	ch := s.fill.DoChan(fmt.Sprintf("%d:%d", uid, snap.revision), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		return s.loadCardView(ctx, uid, snap)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
		view, ok := result.Val.(rawCardView)
		if !ok {
			return nil, errors.New("unexpected card view type")
		}
		return buildCardsView(snap, view, includeCatalog), nil
	}
}

type CardSalvageCount struct {
	Copies int   `json:"copies"`
	Shards int64 `json:"shards"`
}

type CardWalletView struct {
	Shards            int64                       `json:"shards"`
	UnopenedPacks     int                         `json:"unopened_packs"`
	SalvageableCopies int                         `json:"salvageable_copies"`
	SalvageValue      int64                       `json:"salvage_value"`
	SalvageByRarity   map[string]CardSalvageCount `json:"salvage_by_rarity"`
}

func cardSalvageMap() map[string]CardSalvageCount {
	out := make(map[string]CardSalvageCount, len(cardRarities))
	for _, r := range cardRarities {
		out[r] = CardSalvageCount{}
	}
	return out
}

func walletCardView(snap *cardSnapshot, w cardWallet, owned map[string]OwnedCard) CardWalletView {
	v := CardWalletView{Shards: w.Shards, UnopenedPacks: w.Packs, SalvageByRarity: cardSalvageMap()}
	for id, o := range owned {
		item := snap.byID[id]
		if item == nil || o.Count <= 1 {
			continue
		}
		n := o.Count - 1
		amount := int64(n) * snap.cfg.SalvageShards[item.Rarity]
		v.SalvageableCopies += n
		v.SalvageValue += amount
		p := v.SalvageByRarity[item.Rarity]
		p.Copies += n
		p.Shards += amount
		v.SalvageByRarity[item.Rarity] = p
	}
	return v
}

func (t *cardTx) walletView(ctx context.Context) (CardWalletView, error) {
	owned, err := readOwnedCards(ctx, t.Tx, t.uid)
	if err != nil {
		return CardWalletView{}, err
	}
	return walletCardView(t.snap, t.w, owned), nil
}

type cardProgress struct {
	Owned int `json:"owned"`
	Total int `json:"total"`
}

func cardPercent(n, total int) float64 {
	if total == 0 {
		return 0
	}
	return math.Round(1000*float64(n)/float64(total)) / 10
}

func buildCardsView(snap *cardSnapshot, v rawCardView, includeCatalog bool) RewardData {
	byRarity := make(map[string]cardProgress, len(cardRarities))
	for _, r := range cardRarities {
		byRarity[r] = cardProgress{Total: snap.totalsByRarity[r]}
	}
	type seriesCounts struct {
		owned int
		holo  int
	}
	bySeries := make(map[string]seriesCounts, len(snap.series))
	var owned, holo int
	for id, o := range v.Owned {
		item := snap.byID[id]
		if o.Count <= 0 || !snap.active(item) {
			continue
		}
		r, p := byRarity[item.Rarity], bySeries[item.SeriesKey]
		r.Owned++
		p.owned++
		owned++
		if o.IsHolo {
			p.holo++
			holo++
		}
		byRarity[item.Rarity] = r
		bySeries[item.SeriesKey] = p
	}
	series := make([]RewardData, 0, len(snap.series))
	for _, item := range snap.series {
		p := bySeries[item.Key]
		total := snap.totalsBySeries[item.Key]
		series = append(series, RewardData{"series_key": item.Key, "name": item.Name, "sort_order": item.SortOrder, "enabled": item.Enabled,
			"owned": p.owned, "total": total, "holo_owned": p.holo, "percent": cardPercent(p.owned, total)})
	}
	packs := snap.cfg.Packs
	total := snap.total
	out := RewardData{"enabled": snap.enabled, "catalog_revision": snap.revision, "card_assets_base_url": snap.cfg.CardAssetsBaseURL, "server_time": time.Now().UTC(),
		"progress": RewardData{"owned": owned, "total": total, "percent": cardPercent(owned, total), "holo_owned": holo, "holo_percent": cardPercent(holo, total), "by_rarity": byRarity},
		"series":   series, "wallet": walletCardView(snap, v.Wallet, v.Owned), "owned": v.Owned, "recent_drops": v.Recent, "unread_count": v.Unread,
		"last_seen_drop_id": v.Wallet.Seen, "showcase_card_ids": v.Wallet.Showcase,
		"pricing": RewardData{"packs": map[string]CardPackConfig{"all": packs.All, "series": packs.Series, "premium": packs.Premium.CardPackConfig}, "max_open_quantity": packs.MaxOpenQuantity, "holo_upgrade_shards": snap.cfg.HoloUpgradeShards, "salvage_shards": snap.cfg.SalvageShards}, "odds": snap.odds}
	if includeCatalog {
		out["catalog"] = snap.catalogJSON
	}
	return out
}

func (s *CardCollectionService) cardMutationSnapshot() (*cardSnapshot, error) {
	snap := s.snap.Load()
	if snap == nil || s.breakerOpen(time.Now()) {
		return nil, errCardUnavailable
	}
	return snap, nil
}

func (s *CardCollectionService) cardWriteSnapshot() (*cardSnapshot, error) {
	snap, err := s.cardMutationSnapshot()
	if err != nil {
		return nil, err
	}
	if !snap.enabled {
		return nil, rewardDisabled()
	}
	return snap, nil
}

type CardMarkSeenRequest struct {
	UpToEventID *int64  `json:"up_to_event_id"`
	EventIDs    []int64 `json:"event_ids"`
	CardID      string  `json:"card_id"`
}

func (s *CardCollectionService) MarkSeen(ctx context.Context, uid int64, upTo *int64) (RewardData, error) {
	return s.MarkSeenItems(ctx, uid, CardMarkSeenRequest{UpToEventID: upTo})
}

func (s *CardCollectionService) MarkSeenItems(ctx context.Context, uid int64, req CardMarkSeenRequest) (out RewardData, err error) {
	if req.UpToEventID != nil && *req.UpToEventID < 0 {
		return nil, rewardInvalid("up_to_event_id must be nonnegative")
	}
	if len(req.EventIDs) > 100 {
		return nil, rewardInvalid("event_ids cannot exceed 100 items")
	}
	var cleanEventIDs []int64
	if len(req.EventIDs) > 0 {
		cleanEventIDs = make([]int64, 0, len(req.EventIDs))
		for _, id := range req.EventIDs {
			if id <= 0 {
				return nil, rewardInvalid("event_ids must contain positive integers")
			}
			cleanEventIDs = append(cleanEventIDs, id)
		}
	}
	cardID := strings.TrimSpace(req.CardID)
	if len(cardID) > 48 {
		return nil, rewardInvalid("card_id is too long")
	}
	snap, err := s.cardWriteSnapshot()
	if err != nil {
		return nil, err
	}
	var exists bool
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	err = s.db.QueryRowContext(readCtx, `SELECT EXISTS (SELECT 1 FROM user_card_wallets WHERE user_id=$1)`, uid).Scan(&exists)
	cancel()
	if err != nil {
		return nil, err
	}
	if !exists {
		return RewardData{"last_seen_drop_id": int64(0), "unread_count": 0}, nil
	}
	targeted := req.UpToEventID == nil && (len(cleanEventIDs) > 0 || cardID != "")
	err = s.cardMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
		var largest int64
		if err := t.QueryRowContext(ctx, `SELECT COALESCE(max(id),0) FROM user_card_drop_events WHERE user_id=$1`, uid).Scan(&largest); err != nil {
			return err
		}
		if targeted {
			if len(cleanEventIDs) > 0 {
				res, err := t.ExecContext(ctx, `UPDATE user_card_drop_events SET seen_at=NOW()
WHERE user_id=$1 AND id>$2 AND seen_at IS NULL AND id=ANY($3)
AND source NOT IN ('pack_all','pack_series','pack_premium','pack_gift')`, uid, t.w.Seen, pq.Array(cleanEventIDs))
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				if n > 0 {
					t.changed = true
				}
			}
			if cardID != "" {
				res, err := t.ExecContext(ctx, `UPDATE user_card_drop_events SET seen_at=NOW()
WHERE user_id=$1 AND id>$2 AND seen_at IS NULL AND card_id=$3
AND source NOT IN ('pack_all','pack_series','pack_premium','pack_gift')`, uid, t.w.Seen, cardID)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				if n > 0 {
					t.changed = true
				}
			}
			unread, err := countUnreadCards(ctx, t.Tx, uid, t.w.Seen)
			if err != nil {
				return err
			}
			if unread == 0 && largest > t.w.Seen {
				t.w.Seen = largest
				t.changed = true
			}
			out = RewardData{"last_seen_drop_id": t.w.Seen, "unread_count": unread}
			return nil
		}
		if req.UpToEventID != nil {
			largest = min(largest, *req.UpToEventID)
		}
		if largest > t.w.Seen {
			t.w.Seen = largest
			t.changed = true
		}
		unread, err := countUnreadCards(ctx, t.Tx, uid, t.w.Seen)
		out = RewardData{"last_seen_drop_id": t.w.Seen, "unread_count": unread}
		return err
	})
	return
}

type CardOpenRequest struct {
	RequestID string `json:"request_id"`
	PackType  string `json:"pack_type"`
	SeriesKey string `json:"series_key"`
	Quantity  *int   `json:"quantity"`
}

type cardPackReceipt struct {
	PackType  string           `json:"pack_type"`
	SeriesKey string           `json:"series_key"`
	Quantity  int              `json:"quantity"`
	Cost      int64            `json:"cost"`
	Results   []CardDropResult `json:"results"`
}

func normalizeCardRequestID(v string) (string, error) {
	id, err := uuid.Parse(v)
	if err != nil || len(v) != 36 || id == uuid.Nil {
		return "", rewardInvalid("request_id must be a UUID")
	}
	return id.String(), nil
}

func (s *CardCollectionService) OpenPacks(ctx context.Context, uid int64, req CardOpenRequest) (out RewardData, err error) {
	id, err := normalizeCardRequestID(req.RequestID)
	if err != nil {
		return nil, err
	}
	qty := 1
	if req.Quantity != nil {
		qty = *req.Quantity
	}
	if !rewardInt(qty, 1, 10) || (req.PackType == "series" && !cardSeriesKey.MatchString(req.SeriesKey)) || (req.PackType != "series" && req.SeriesKey != "") {
		return nil, rewardInvalid("Invalid pack quantity or series")
	}
	src := CardSource("pack_" + req.PackType)
	switch src {
	case cardPackAll, cardPackSeries, cardPackPremium, cardPackGift:
	default:
		return nil, rewardInvalid("Invalid pack type")
	}
	snap, err := s.cardMutationSnapshot()
	if err != nil {
		return nil, err
	}
	var price CardPackConfig
	switch src {
	case cardPackAll:
		price = snap.cfg.Packs.All
	case cardPackSeries:
		price = snap.cfg.Packs.Series
	case cardPackPremium:
		price = snap.cfg.Packs.Premium.CardPackConfig
	case cardPackGift:
		price.Enabled = true
	}
	err = s.cardEconomyMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
		const activity = "card_pack_open"
		var receipt cardPackReceipt
		// The wallet lock serializes receipt readers with writers. The receipt is
		// immutable; only insertion needs a write lock, after the owned-card updates.
		replayed, err := t.receipt(ctx, activity, id, &receipt)
		if err != nil {
			return err
		}
		if replayed {
			if receipt.PackType != req.PackType || receipt.SeriesKey != req.SeriesKey || receipt.Quantity != qty {
				return errCardIdempotency
			}
		} else {
			if err := t.checkEconomyPolicy(); err != nil {
				return err
			}
			if qty > snap.cfg.Packs.MaxOpenQuantity {
				return rewardInvalid("Invalid pack quantity")
			}
			if !price.Enabled {
				return rewardDisabled()
			}
			profile := snap.profiles[src]
			if src == cardPackSeries {
				if !snap.activeSeries[req.SeriesKey] {
					return rewardConflict("SERIES_UNAVAILABLE", "No eligible cards are available")
				}
				profile = snap.seriesProfiles[req.SeriesKey]
			}
			if profile.total <= 0 {
				return rewardConflict("SERIES_UNAVAILABLE", "No eligible cards are available")
			}
			cost, err := t.w.debitPack(src, price.CostShards, qty)
			if err != nil {
				return err
			}
			drops := make([]cardPendingDrop, 0, qty)
			for i := 0; i < qty; i++ {
				item, err := pickCard(profile, cardRandom)
				if err != nil {
					return err
				}
				r, err := cardRandom()
				if err != nil {
					return err
				}
				drops = append(drops, cardPendingDrop{item: item, source: src, key: fmt.Sprintf("pack:%s:%d", id, i), detail: req.SeriesKey, holo: r < snap.cfg.HoloChance})
			}
			results, err := t.applyDrops(ctx, drops)
			if err != nil {
				return err
			}
			receipt = cardPackReceipt{req.PackType, req.SeriesKey, qty, cost, results}
			if err = t.activity(ctx, activity, id, receipt); err != nil {
				return err
			}
		}
		wallet, err := t.walletView(ctx)
		out = RewardData{"request_id": id, "replayed": replayed, "pack_type": receipt.PackType, "cost_shards": receipt.Cost, "results": receipt.Results, "wallet": wallet}
		return err
	})
	return
}

func (w *cardWallet) debitPack(src CardSource, unitPrice int64, qty int) (int64, error) {
	if !rewardInt(qty, 1, 10) {
		return 0, rewardInvalid("Invalid pack quantity")
	}
	if src == cardPackGift {
		if w.Packs < qty {
			return 0, rewardConflict("NO_UNOPENED_PACKS", "Not enough unopened packs")
		}
		w.Packs -= qty
		return 0, nil
	}
	if unitPrice <= 0 || unitPrice > math.MaxInt64/int64(qty) {
		return 0, errCardUnavailable
	}
	cost := unitPrice * int64(qty)
	if w.Shards < cost {
		return 0, errCardFunds
	}
	w.Shards -= cost
	return cost, nil
}

func (s *CardCollectionService) SalvageDuplicates(ctx context.Context, uid int64, rarities []string) (out RewardData, err error) {
	filter := make(map[string]bool, len(rarities))
	for _, rarity := range rarities {
		if !validCardRarity(rarity) {
			return nil, rewardInvalid("Invalid rarity")
		}
		filter[rarity] = true
	}
	snap, err := s.cardMutationSnapshot()
	if err != nil {
		return nil, err
	}
	err = s.cardEconomyMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
		if err := t.checkEconomyPolicy(); err != nil {
			return err
		}
		owned, err := queryOwnedCards(ctx, t.Tx, uid, true)
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(owned))
		for id := range owned {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		by := cardSalvageMap()
		var shards int64
		var copies, cards int
		for _, id := range ids {
			o := owned[id]
			item := snap.byID[id]
			if o.Count <= 1 || item == nil || (rarities != nil && !filter[item.Rarity]) {
				continue
			}
			result, err := t.ExecContext(ctx, `UPDATE user_cards SET count=1 WHERE user_id=$1 AND card_id=$2 AND count=$3 AND count>1`, uid, id, o.Count)
			if err != nil {
				return err
			}
			if err := requireCardRowUpdate(result); err != nil {
				return err
			}
			n := o.Count - 1
			amount := int64(n) * snap.cfg.SalvageShards[item.Rarity]
			if err := t.w.creditShards(amount); err != nil {
				return err
			}
			p := by[item.Rarity]
			p.Copies += n
			p.Shards += amount
			by[item.Rarity] = p
			shards += amount
			copies += n
			cards++
			o.Count = 1
			owned[id] = o
		}
		if cards > 0 {
			t.changed = true
			if err = t.activity(ctx, "card_salvage", "", RewardData{"by_rarity": by, "shards": shards}); err != nil {
				return err
			}
		}
		out = RewardData{"salvaged_cards": cards, "salvaged_copies": copies, "shards_gained": shards, "by_rarity": by, "wallet": walletCardView(snap, t.w, owned)}
		return nil
	})
	return
}

func (s *CardCollectionService) UpgradeHolo(ctx context.Context, uid int64, id string) (out RewardData, err error) {
	if !cardIDPattern.MatchString(id) {
		return nil, rewardInvalid("Invalid card_id")
	}
	snap, err := s.cardMutationSnapshot()
	if err != nil {
		return nil, err
	}
	err = s.cardEconomyMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
		if err := t.checkEconomyPolicy(); err != nil {
			return err
		}
		items, err := t.lockDropCatalog(ctx, []string{id})
		if err != nil {
			return err
		}
		item := items[id]
		if !snap.active(item) {
			return errCardNotOwned
		}
		var o OwnedCard
		err = t.QueryRowContext(ctx, `SELECT `+cardOwnedColumns+` FROM user_cards WHERE user_id=$1 AND card_id=$2 FOR UPDATE`, uid, id).Scan(o.destinations()...)
		if errors.Is(err, sql.ErrNoRows) {
			return errCardNotOwned
		}
		if err != nil {
			return err
		}
		if o.IsHolo {
			return rewardConflict("ALREADY_HOLO", "Card is already holo")
		}
		cost := snap.cfg.HoloUpgradeShards[item.Rarity]
		if t.w.Shards < cost {
			return errCardFunds
		}
		err = t.QueryRowContext(ctx, `UPDATE user_cards SET is_holo=TRUE,holo_obtained_at=NOW() WHERE user_id=$1 AND card_id=$2 AND NOT is_holo RETURNING `+cardOwnedColumns, uid, id).Scan(o.destinations()...)
		if errors.Is(err, sql.ErrNoRows) {
			return rewardConflict("ALREADY_HOLO", "Card is already holo")
		}
		if err != nil {
			return err
		}
		t.w.Shards -= cost
		t.changed = true
		if err = t.activity(ctx, "card_holo_upgrade", id, RewardData{"cost": cost}); err != nil {
			return err
		}
		wallet, err := t.walletView(ctx)
		out = RewardData{"card_id": id, "cost_shards": cost, "card": o, "wallet": wallet}
		return err
	})
	return
}

func (s *CardCollectionService) UpdateShowcase(ctx context.Context, uid int64, ids []string) (out RewardData, err error) {
	if ids == nil || len(ids) > 3 {
		return nil, rewardInvalid("card_ids must contain zero to three cards")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !cardIDPattern.MatchString(id) || seen[id] {
			return nil, rewardInvalid("Invalid or duplicate showcase card")
		}
		seen[id] = true
	}
	snap, err := s.cardWriteSnapshot()
	if err != nil {
		return nil, err
	}
	err = s.cardMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
		owned, err := readOwnedCards(ctx, t.Tx, uid)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if owned[id].Count == 0 {
				return errCardNotOwned
			}
		}
		t.w.Showcase = ids
		t.changed = true
		out = RewardData{"showcase_card_ids": ids}
		return nil
	})
	return
}

func validCardRarity(v string) bool {
	for _, r := range cardRarities {
		if v == r {
			return true
		}
	}
	return false
}

func (s *CardCollectionService) GrantInteractive(ctx context.Context, uid int64, source CardSource, rolls []CardRoll) []CardDropResult {
	empty := []CardDropResult{}
	snap := s.snap.Load()
	if snap == nil || !snap.sourceEnabled[source] || uid <= 0 {
		return empty
	}
	hits := make([]cardJob, 0, len(rolls))
	for _, roll := range rolls {
		if !(roll.Chance > 0) || roll.IdemKey == "" {
			continue
		}
		r, err := cardRandom()
		if err != nil || r >= roll.Chance {
			continue
		}
		hits = append(hits, cardJob{uid: uid, source: source, key: roll.IdemKey, detail: roll.Detail})
	}
	if len(hits) == 0 {
		return empty
	}
	if !s.breakerOpen(time.Now()) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 1500*time.Millisecond)
		results, err := s.persistCardJobs(ctx, hits)
		cancel()
		if err == nil {
			return results
		}
	}
	// Preserve the original lottery decision. Don't re-roll base chance on retry.
	for _, job := range hits {
		s.offer(job)
	}
	return empty
}

func (s *CardCollectionService) persistCardJobs(ctx context.Context, jobs []cardJob) ([]CardDropResult, error) {
	return s.persistCardJobsWithInvalidation(ctx, jobs, s.invalidateCardView)
}

func (s *CardCollectionService) persistCardJobsWithInvalidation(ctx context.Context, jobs []cardJob, invalidate func(context.Context, int64)) ([]CardDropResult, error) {
	results := []CardDropResult{}
	snap := s.snap.Load()
	if snap == nil || !snap.enabled || len(jobs) == 0 {
		return results, nil
	}
	uid := jobs[0].uid
	a, f := snap.cfg.Sources.API, snap.cfg.Sources.Farm
	var capped *cardCappedEntry
	err := s.cardMutationWithInvalidation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
		keys := make([]string, 0, len(jobs))
		for _, job := range jobs {
			keys = append(keys, normalizeCardKey(job.key))
		}
		existing, err := t.existingDropKeys(ctx, keys)
		if err != nil {
			return err
		}
		local := t.now.In(snap.loc)
		day := local.Format(time.DateOnly)
		if !t.w.day.Valid || day > t.w.day.String {
			t.w.day = sql.NullString{String: day, Valid: true}
			t.w.api = 0
			t.w.farm = 0
		}
		api, farm := t.w.api, t.w.farm
		drops := make([]cardPendingDrop, 0, len(jobs))
		for i, job := range jobs {
			if !snap.sourceEnabled[job.source] || snap.profiles[job.source].total <= 0 {
				continue
			}
			if existing[keys[i]] {
				t.skipped++
				continue
			}
			var count *int
			var limit int
			var after float64
			switch job.source {
			case cardAPI, cardImage:
				count, limit, after = &api, a.DailySoftCap, a.AfterCapMultiplier
			case cardFarm:
				count, limit, after = &farm, f.DailySoftCap, f.AfterCapMultiplier
			}
			if count != nil {
				if *count >= limit {
					if after <= 0 {
						s.metrics.capped.Add(1)
						continue
					}
					r, err := cardRandom()
					if err != nil {
						return err
					}
					if r >= after {
						s.metrics.capped.Add(1)
						continue
					}
				}
				if *count < 32767 {
					*count++
				}
			}
			item, err := pickCard(snap.profiles[job.source], cardRandom)
			if err != nil {
				return err
			}
			r, err := cardRandom()
			if err != nil {
				return err
			}
			existing[keys[i]] = true
			drops = append(drops, cardPendingDrop{item: item, source: job.source, key: keys[i], detail: job.detail, holo: r < snap.cfg.HoloChance})
		}
		results, err = t.applyDrops(ctx, drops)
		if err != nil {
			return err
		}
		for _, result := range results {
			switch result.Source {
			case cardAPI, cardImage:
				t.w.api = min(32767, t.w.api+1)
			case cardFarm:
				t.w.farm = min(32767, t.w.farm+1)
			}
		}
		if t.w.api >= a.DailySoftCap && a.AfterCapMultiplier == 0 && t.w.day.String == day {
			start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, snap.loc)
			capped = &cardCappedEntry{uid: uid, revision: snap.revision, start: start.Unix(), end: start.AddDate(0, 0, 1).Unix()}
		}
		return nil
	}, invalidate)
	if err == nil && capped != nil {
		s.capped.slot(uid).Store(capped)
	}
	return results, err
}

func (s *CardCollectionService) pruneOldCardEvents(ctx context.Context) error {
	snap := s.snap.Load()
	if snap == nil {
		return nil
	}
	cutoff := time.Now().AddDate(0, 0, -180)
	for {
		ids, err := s.cardStaleUsers(ctx, cutoff)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		for _, uid := range ids {
			err = s.cardMutation(ctx, uid, snap, func(ctx context.Context, t *cardTx) error {
				r, err := t.ExecContext(ctx, `DELETE FROM user_card_drop_events WHERE user_id=$1 AND created_at<$2`, uid, cutoff)
				if err != nil {
					return err
				}
				n, err := r.RowsAffected()
				t.changed = n > 0
				return err
			})
			if err != nil && !errors.Is(err, errCardUserNotFound) {
				return err
			}
		}
	}
}

func (s *CardCollectionService) cardStaleUsers(ctx context.Context, cutoff time.Time) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// The inner scan is bounded and can use the created_at BRIN. Each user is
	// then cleaned in its own wallet-ordered transaction.
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT user_id FROM (
SELECT user_id FROM user_card_drop_events WHERE created_at<$1 LIMIT 5000
) candidates ORDER BY user_id`, cutoff)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var uid int64
		if err = rows.Scan(&uid); err != nil {
			return nil, err
		}
		ids = append(ids, uid)
	}
	return ids, rows.Err()
}
