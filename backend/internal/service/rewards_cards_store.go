package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
)

type OwnedCard struct {
	Count             int        `json:"count"`
	TotalObtained     int        `json:"total_obtained"`
	IsHolo            bool       `json:"is_holo"`
	HoloObtainedAt    *time.Time `json:"holo_obtained_at"`
	FirstObtainedAt   time.Time  `json:"first_obtained_at"`
	FirstSource       CardSource `json:"first_source"`
	FirstSourceDetail string     `json:"first_source_detail"`
	LastObtainedAt    time.Time  `json:"last_obtained_at"`
}

const cardOwnedColumns = `count,total_obtained,is_holo,holo_obtained_at,first_obtained_at,first_source,first_source_detail,last_obtained_at`

func (o *OwnedCard) destinations() []any {
	return []any{&o.Count, &o.TotalObtained, &o.IsHolo, &o.HoloObtainedAt, &o.FirstObtainedAt, &o.FirstSource, &o.FirstSourceDetail, &o.LastObtainedAt}
}

type CardDropResult struct {
	EventID       int64      `json:"event_id"`
	CardID        string     `json:"card_id"`
	Rarity        string     `json:"rarity"`
	SeriesKey     string     `json:"series_key"`
	Source        CardSource `json:"source"`
	IsNew         bool       `json:"is_new"`
	IsHolo        bool       `json:"is_holo"`
	IsNewHolo     bool       `json:"is_new_holo"`
	IsDuplicate   bool       `json:"is_duplicate"`
	ShardsAwarded int64      `json:"shards_awarded"`
	CountAfter    int        `json:"count_after"`
}

type RecentCardDrop struct {
	EventID       int64      `json:"event_id"`
	CardID        string     `json:"card_id"`
	Source        CardSource `json:"source"`
	SourceDetail  string     `json:"source_detail"`
	IsNew         bool       `json:"is_new"`
	IsHolo        bool       `json:"is_holo"`
	IsNewHolo     bool       `json:"is_new_holo"`
	IsDuplicate   bool       `json:"is_duplicate"`
	ShardsAwarded int64      `json:"shards_awarded"`
	IsUnread      bool       `json:"is_unread"`
	CreatedAt     time.Time  `json:"created_at"`
}

type cardWallet struct {
	Shards            int64    `json:"shards"`
	Packs             int      `json:"unopened_packs"`
	Seen              int64    `json:"last_seen_drop_id"`
	Showcase          []string `json:"showcase_card_ids"`
	day               sql.NullString
	api, farm, events int
}

func (w *cardWallet) creditShards(amount int64) error {
	if amount < 0 {
		return errCardUnavailable
	}
	if w.Shards > math.MaxInt64-amount {
		return rewardConflict("WALLET_CAPACITY", "Shard wallet capacity exceeded")
	}
	w.Shards += amount
	return nil
}

const cardWalletColumns = `shards,unopened_packs,last_seen_drop_id,showcase_card_ids,daily_drop_date::text,daily_api_drops,daily_farm_drops,events_since_prune`

func readCardWallet(ctx context.Context, q rewardRowReader, uid int64, lock bool) (cardWallet, error) {
	w := cardWallet{Showcase: []string{}}
	query := `SELECT ` + cardWalletColumns + ` FROM user_card_wallets WHERE user_id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	err := q.QueryRowContext(ctx, query, uid).Scan(&w.Shards, &w.Packs, &w.Seen, pq.Array(&w.Showcase), &w.day, &w.api, &w.farm, &w.events)
	if !lock && errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return w, err
}

var errCardUnavailable = infraerrors.New(503, "SERVICE_UNAVAILABLE", "Card collection is temporarily unavailable")
var errCardFunds = rewardConflict("INSUFFICIENT_SHARDS", "Not enough shards")
var errCardNotOwned = rewardConflict("CARD_NOT_OWNED", "Card is not owned or is unavailable")
var errCardIdempotency = rewardConflict("IDEMPOTENCY_CONFLICT", "Request ID was already used with different parameters")
var errCardUserNotFound = infraerrors.New(404, "USER_NOT_FOUND", "User not found")

// ErrCardEconomyBusy is safe to retry with the same open-pack request ID.
var ErrCardEconomyBusy = infraerrors.TooManyRequests("CARD_ECONOMY_BUSY", "Card collection is busy; try again shortly")

type cardTx struct {
	*sql.Tx
	uid                int64
	w                  cardWallet
	snap               *cardSnapshot
	policyRevision     int64
	now                time.Time
	changed            bool
	persisted, skipped uint64
}

func (s *CardCollectionService) cardMutation(ctx context.Context, uid int64, snap *cardSnapshot, fn func(context.Context, *cardTx) error) error {
	return s.cardMutationWithInvalidation(ctx, uid, snap, fn, s.invalidateCardView)
}

func (s *CardCollectionService) cardMutationWithInvalidation(ctx context.Context, uid int64, snap *cardSnapshot, fn func(context.Context, *cardTx) error, invalidate func(context.Context, int64)) error {
	return s.runCardMutation(ctx, uid, snap, fn, invalidate, false)
}

func (s *CardCollectionService) cardEconomyMutation(ctx context.Context, uid int64, snap *cardSnapshot, fn func(context.Context, *cardTx) error) error {
	err := s.runCardMutation(ctx, uid, snap, fn, s.invalidateCardView, true)
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "55P03" {
		return ErrCardEconomyBusy
	}
	return err
}

func (t *cardTx) checkEconomyPolicy() error {
	if t.policyRevision != t.snap.revision {
		return errRewardConfigConflict
	}
	if !t.snap.enabled {
		return rewardDisabled()
	}
	return nil
}

func (s *CardCollectionService) runCardMutation(ctx context.Context, uid int64, snap *cardSnapshot, fn func(context.Context, *cardTx) error, invalidate func(context.Context, int64), lockPolicy bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Receipt lookups must see the previous writer's commit after the wallet lock wait.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout = '1s'; SET LOCAL statement_timeout = '3s'`); err != nil {
		return err
	}
	var team bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_principals WHERE user_id=$1)`, uid).Scan(&team); err != nil {
		return err
	}
	if team {
		return ErrTeamPrincipalProtected
	}
	var policyRevision int64
	if lockPolicy {
		// Check-in takes the config lock before crediting the card wallet. Keep that
		// same order and prevent publication while an economy mutation uses its policy.
		if err = tx.QueryRowContext(ctx, `SELECT revision FROM reward_system_configs WHERE id=1 FOR SHARE`).Scan(&policyRevision); err != nil {
			return err
		}
	}
	// FK KEY SHARE is compatible with bonusbalance.LockUser (NO KEY UPDATE).
	if _, err = tx.ExecContext(ctx, `INSERT INTO user_card_wallets(user_id) VALUES($1) ON CONFLICT DO NOTHING`, uid); err != nil {
		var pg *pq.Error
		if errors.As(err, &pg) && pg.Code == "23503" {
			return errCardUserNotFound
		}
		return err
	}
	w, err := readCardWallet(ctx, tx, uid, true)
	if err != nil {
		return err
	}
	t := &cardTx{Tx: tx, uid: uid, w: w, snap: snap, policyRevision: policyRevision, now: time.Now()}
	if err = fn(ctx, t); err != nil {
		return err
	}
	if t.changed {
		result, err := t.ExecContext(ctx, `UPDATE user_card_wallets SET shards=$2,unopened_packs=$3,last_seen_drop_id=$4,showcase_card_ids=$5,
daily_drop_date=$6::date,daily_api_drops=$7,daily_farm_drops=$8,events_since_prune=$9,version=version+1,updated_at=NOW()
WHERE user_id=$1 AND shards=$10 AND unopened_packs=$11`,
			uid, t.w.Shards, t.w.Packs, t.w.Seen, pq.Array(t.w.Showcase), t.w.day, t.w.api, t.w.farm, t.w.events, w.Shards, w.Packs)
		if err != nil {
			return err
		}
		if err := requireCardRowUpdate(result); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.metrics.persisted.Add(t.persisted)
	s.metrics.skipped.Add(t.skipped)
	if t.changed {
		invalidate(ctx, uid)
	}
	return nil
}

func requireCardRowUpdate(result sql.Result) error {
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errCardUnavailable
	}
	return nil
}

type cardPendingDrop struct {
	item        *CardCatalogItem
	source      CardSource
	key, detail string
	holo        bool
}

func normalizeCardKey(key string) string {
	if utf8.RuneCountInString(key) <= 128 && utf8.ValidString(key) && !strings.ContainsRune(key, 0) {
		return key
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(key)))
}

func cardDetail(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
	n := 0
	for i := range s {
		if n == 64 {
			return s[:i]
		}
		n++
	}
	return s
}

func (t *cardTx) existingDropKeys(ctx context.Context, keys []string) (map[string]bool, error) {
	rows, err := t.QueryContext(ctx, `SELECT idempotency_key FROM user_card_drop_events WHERE user_id=$1 AND idempotency_key=ANY($2)`, t.uid, pq.Array(keys))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make(map[string]bool, len(keys))
	for rows.Next() {
		var k string
		if err = rows.Scan(&k); err != nil {
			return nil, err
		}
		result[k] = true
	}
	return result, rows.Err()
}

// Catalog rows are locked before evaluating holdings. This fences catalog
// edits against the first acquisition, including workers using an old snapshot.
func (t *cardTx) lockDropCatalog(ctx context.Context, ids []string) (map[string]*CardCatalogItem, error) {
	rows, err := t.QueryContext(ctx, `SELECT `+cardCatalogColumns+` FROM reward_card_catalog WHERE card_id=ANY($1) ORDER BY card_id FOR SHARE`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]*CardCatalogItem, len(ids))
	for rows.Next() {
		c := new(CardCatalogItem)
		if err = rows.Scan(c.destinations()...); err != nil {
			return nil, err
		}
		out[c.CardID] = c
	}
	return out, rows.Err()
}

func (t *cardTx) applyDrops(ctx context.Context, drops []cardPendingDrop) ([]CardDropResult, error) {
	out := make([]CardDropResult, 0, len(drops))
	if len(drops) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(drops))
	for _, d := range drops {
		ids = append(ids, d.item.CardID)
	}
	sort.Strings(ids)
	items, err := t.lockDropCatalog(ctx, ids)
	if err != nil {
		return nil, err
	}
	owned, err := t.lockOwnedCardRows(ctx, ids)
	if err != nil {
		return nil, err
	}
	changed := make(map[string]bool, len(ids))
	accepted := make([]cardPendingDrop, 0, len(drops))
	for _, d := range drops {
		item := items[d.item.CardID]
		if item == nil || !t.snap.active(item) || item.Rarity != d.item.Rarity || item.SeriesKey != d.item.SeriesKey {
			if d.source == cardAdmin || strings.HasPrefix(string(d.source), "pack_") {
				return nil, errCardUnavailable
			}
			continue
		}
		o := owned[item.CardID]
		r := CardDropResult{CardID: item.CardID, Rarity: item.Rarity, SeriesKey: item.SeriesKey, Source: d.source, IsNew: o.Count == 0, IsHolo: d.holo, IsNewHolo: d.holo && !o.IsHolo}
		r.IsDuplicate = !r.IsNew && !r.IsNewHolo
		d.detail = cardDetail(d.detail)
		if r.IsNew {
			o.FirstObtainedAt = t.now
			o.FirstSource = d.source
			o.FirstSourceDetail = d.detail
		}
		if r.IsNewHolo {
			o.IsHolo = true
			o.HoloObtainedAt = &t.now
		}
		if o.Count < t.snap.cfg.MaxCopiesPerCard {
			o.Count++
		} else {
			r.ShardsAwarded = t.snap.cfg.SalvageShards[item.Rarity]
			if err := t.w.creditShards(r.ShardsAwarded); err != nil {
				return nil, err
			}
		}
		o.TotalObtained++
		o.LastObtainedAt = t.now
		r.CountAfter = o.Count
		owned[item.CardID] = o
		changed[item.CardID] = true
		accepted = append(accepted, d)
		out = append(out, r)
	}
	for _, id := range ids {
		if !changed[id] {
			continue
		}
		delete(changed, id)
		o := owned[id]
		if _, err = t.ExecContext(ctx, `INSERT INTO user_cards(user_id,card_id,`+cardOwnedColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT(user_id,card_id) DO UPDATE SET count=EXCLUDED.count,total_obtained=EXCLUDED.total_obtained,is_holo=EXCLUDED.is_holo,
holo_obtained_at=EXCLUDED.holo_obtained_at,last_obtained_at=EXCLUDED.last_obtained_at`, t.uid, id, o.Count, o.TotalObtained, o.IsHolo, o.HoloObtainedAt, o.FirstObtainedAt, o.FirstSource, o.FirstSourceDetail, o.LastObtainedAt); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	if err = t.insertDropEvents(ctx, accepted, out); err != nil {
		return nil, err
	}
	t.persisted += uint64(len(out))
	t.changed = true
	t.w.events += len(out)
	if t.w.events >= 20 {
		if _, err = t.ExecContext(ctx, `DELETE FROM user_card_drop_events WHERE user_id=$1 AND id <= (SELECT id FROM user_card_drop_events WHERE user_id=$1 ORDER BY id DESC OFFSET $2 LIMIT 1)`, t.uid, t.snap.cfg.DropEventRetention); err != nil {
			return nil, err
		}
		t.w.events = 0
	}
	return out, nil
}

func (t *cardTx) lockOwnedCardRows(ctx context.Context, ids []string) (map[string]OwnedCard, error) {
	rows, err := t.QueryContext(ctx, `SELECT card_id,`+cardOwnedColumns+` FROM user_cards WHERE user_id=$1 AND card_id=ANY($2) ORDER BY card_id FOR UPDATE`, t.uid, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanOwnedCardRows(rows)
}

func (t *cardTx) insertDropEvents(ctx context.Context, drops []cardPendingDrop, results []CardDropResult) error {
	n := len(drops)
	ids, sources, details, keys := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	newCard, holo, newHolo, duplicate := make([]bool, n), make([]bool, n), make([]bool, n), make([]bool, n)
	shards := make([]int64, n)
	byKey := make(map[string]int, n)
	for i, d := range drops {
		r := results[i]
		ids[i], sources[i], details[i], keys[i] = r.CardID, string(r.Source), d.detail, d.key
		newCard[i], holo[i], newHolo[i], duplicate[i], shards[i] = r.IsNew, r.IsHolo, r.IsNewHolo, r.IsDuplicate, r.ShardsAwarded
		byKey[d.key] = i
	}
	rows, err := t.QueryContext(ctx, `INSERT INTO user_card_drop_events(user_id,card_id,source,source_detail,is_new,is_holo,is_new_holo,is_duplicate,shards_awarded,idempotency_key)
SELECT $1,card_id,source,detail,is_new,is_holo,is_new_holo,is_duplicate,shards,idem
FROM unnest($2::text[],$3::text[],$4::text[],$5::boolean[],$6::boolean[],$7::boolean[],$8::boolean[],$9::int[],$10::text[])
WITH ORDINALITY AS v(card_id,source,detail,is_new,is_holo,is_new_holo,is_duplicate,shards,idem,position)
ORDER BY position RETURNING id,idempotency_key`, t.uid, pq.Array(ids), pq.Array(sources), pq.Array(details), pq.Array(newCard), pq.Array(holo), pq.Array(newHolo), pq.Array(duplicate), pq.Array(shards), pq.Array(keys))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var key string
		if err = rows.Scan(&id, &key); err != nil {
			return err
		}
		results[byKey[key]].EventID = id
	}
	return rows.Err()
}

func (t *cardTx) activity(ctx context.Context, kind, ref string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, `INSERT INTO reward_activity_logs(user_id,activity_type,activity_date,ref_key,payload) VALUES($1,$2,$3::date,$4,$5)`, t.uid, kind, t.now.In(t.snap.loc).Format(time.DateOnly), ref, string(raw))
	return err
}

func (t *cardTx) receipt(ctx context.Context, kind, ref string, dest any) (bool, error) {
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT payload FROM reward_activity_logs WHERE user_id=$1 AND activity_type=$2 AND ref_key=$3 AND activity_type IN ('card_pack_open','card_admin_grant')`, t.uid, kind, ref).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, dest)
}

func readOwnedCards(ctx context.Context, tx *sql.Tx, uid int64) (map[string]OwnedCard, error) {
	return queryOwnedCards(ctx, tx, uid, false)
}

func queryOwnedCards(ctx context.Context, tx *sql.Tx, uid int64, lock bool) (map[string]OwnedCard, error) {
	query := `SELECT card_id,` + cardOwnedColumns + ` FROM user_cards WHERE user_id=$1 ORDER BY card_id`
	if lock {
		query += ` FOR UPDATE`
	}
	rows, err := tx.QueryContext(ctx, query, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanOwnedCardRows(rows)
}

func scanOwnedCardRows(rows *sql.Rows) (map[string]OwnedCard, error) {
	out := make(map[string]OwnedCard)
	for rows.Next() {
		var id string
		var o OwnedCard
		if err := rows.Scan(append([]any{&id}, o.destinations()...)...); err != nil {
			return nil, err
		}
		out[id] = o
	}
	return out, rows.Err()
}

func countUnreadCards(ctx context.Context, tx *sql.Tx, uid, seen int64) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user_card_drop_events WHERE user_id=$1 AND id>$2 AND seen_at IS NULL AND source NOT IN ('pack_all','pack_series','pack_premium','pack_gift')`, uid, seen).Scan(&count)
	return count, err
}

type rawCardView struct {
	Revision int64                `json:"revision"`
	Wallet   cardWallet           `json:"wallet"`
	Owned    map[string]OwnedCard `json:"owned"`
	Recent   []RecentCardDrop     `json:"recent"`
	Unread   int                  `json:"unread"`
}

func (s *CardCollectionService) readCards(ctx context.Context, uid int64, snap *cardSnapshot, limit int) (rawCardView, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	v := rawCardView{Revision: snap.revision, Recent: make([]RecentCardDrop, 0)}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return v, err
	}
	defer func() { _ = tx.Rollback() }()
	if v.Wallet, err = readCardWallet(ctx, tx, uid, false); err != nil {
		return v, err
	}
	if v.Owned, err = readOwnedCards(ctx, tx, uid); err != nil {
		return v, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,card_id,source,source_detail,is_new,is_holo,is_new_holo,is_duplicate,shards_awarded,created_at,seen_at
FROM user_card_drop_events WHERE user_id=$1 ORDER BY id DESC LIMIT $2`, uid, limit)
	if err != nil {
		return v, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d RecentCardDrop
		var seenAt sql.NullTime
		if err = rows.Scan(&d.EventID, &d.CardID, &d.Source, &d.SourceDetail, &d.IsNew, &d.IsHolo, &d.IsNewHolo, &d.IsDuplicate, &d.ShardsAwarded, &d.CreatedAt, &seenAt); err != nil {
			return v, err
		}
		d.IsUnread = d.EventID > v.Wallet.Seen && !seenAt.Valid && !strings.HasPrefix(string(d.Source), "pack_")
		v.Recent = append(v.Recent, d)
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	if v.Unread, err = countUnreadCards(ctx, tx, uid, v.Wallet.Seen); err != nil {
		return v, err
	}
	return v, tx.Commit()
}
