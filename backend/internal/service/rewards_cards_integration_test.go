//go:build integration

package service

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func cardIntegrationStores(t *testing.T) (*sql.DB, *redis.Client) {
	t.Helper()
	return cardIntegrationStoresWithIsolation(t, "read committed")
}

func cardIntegrationStoresWithIsolation(t *testing.T, isolation string) (*sql.DB, *redis.Client) {
	t.Helper()
	dsn, addr := os.Getenv("SUB2API_CARD_TEST_DSN"), os.Getenv("SUB2API_CARD_TEST_REDIS")
	if dsn == "" || addr == "" {
		t.Skip("set SUB2API_CARD_TEST_DSN and SUB2API_CARD_TEST_REDIS for the isolated PostgreSQL and Redis instances")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	local := []string{"localhost", "127.0.0.1", "::1"}
	require.Contains(t, local, u.Hostname())
	host, _, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	require.Contains(t, local, host)
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	schema := "card_integration_" + fmt.Sprint(time.Now().UnixNano())
	_, err = root.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := root.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
		require.NoError(t, e)
	})
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("default_transaction_isolation", isolation)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(60)
	_, err = db.Exec(`CREATE TABLE users(id bigint PRIMARY KEY, balance numeric(20,8) NOT NULL DEFAULT 10, deleted_at timestamptz);
CREATE TABLE usage_logs(id bigint PRIMARY KEY); INSERT INTO users(id) SELECT n FROM generate_series(1,20) n`)
	require.NoError(t, err)
	for _, name := range []string{"301_rewards_and_games.sql", "302_card_collection.sql"} {
		b, e := migrations.FS.ReadFile(name)
		require.NoError(t, e)
		_, e = db.Exec(string(b))
		require.NoError(t, e)
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 11, ContextTimeoutEnabled: true, MaxRetries: -1})
	require.NoError(t, rdb.Ping(context.Background()).Err())
	t.Cleanup(func() { _ = rdb.Close() })
	return db, rdb
}

func setupCardIntegration(t *testing.T) (*CardCollectionService, *sql.DB, *redis.Client) {
	t.Helper()
	db, rdb := cardIntegrationStores(t)
	s := newCardCollectionService(db, rdb, cardQueueCapacity)
	s.start()
	t.Cleanup(s.Stop)
	require.NotNil(t, s.snap.Load())
	return s, db, rdb
}

type cardEconomyRaceResult struct {
	data RewardData
	err  error
}

func raceCardEconomy(n int, run func(int) (RewardData, error)) []cardEconomyRaceResult {
	results := make([]cardEconomyRaceResult, n)
	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Add(n)
	for i := range n {
		go func() {
			defer workers.Done()
			<-start
			results[i].data, results[i].err = run(i)
		}()
	}
	close(start)
	workers.Wait()
	return results
}

func TestCardsIntegrationConcurrentPackDebitsAndReceipts(t *testing.T) {
	// A connection default of REPEATABLE READ makes this exercise the service's
	// explicit READ COMMITTED choice, not just PostgreSQL's usual default.
	db, rdb := cardIntegrationStoresWithIsolation(t, "repeatable read")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var isolation string
	require.NoError(t, db.QueryRowContext(ctx, `SHOW default_transaction_isolation`).Scan(&isolation))
	require.Equal(t, "repeatable read", isolation)
	left, right := newCardCollectionService(db, rdb, 1), newCardCollectionService(db, rdb, 1)
	require.NoError(t, left.reload(ctx, true))
	require.NoError(t, right.reload(ctx, true))
	services := []*CardCollectionService{left, right}
	cfg := left.snap.Load().cfg
	const series = "protocol_chronicles"
	for j, tc := range []struct {
		typ, series, exhausted string
		shards                 int64
		packs                  int
	}{
		{"all", "", "INSUFFICIENT_SHARDS", cfg.Packs.All.CostShards, 0},
		{"series", series, "INSUFFICIENT_SHARDS", cfg.Packs.Series.CostShards, 0},
		{"premium", "", "INSUFFICIENT_SHARDS", cfg.Packs.Premium.CostShards, 0},
		{"gift", "", "NO_UNOPENED_PACKS", 0, 1},
	} {
		for k, sameID := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/same-request=%t", tc.typ, sameID), func(t *testing.T) {
				uid := int64(1 + 2*j + k)
				_, err := db.ExecContext(ctx, `INSERT INTO user_card_wallets(user_id,shards,unopened_packs) VALUES($1,$2,$3)`, uid, tc.shards, tc.packs)
				require.NoError(t, err)
				id := uuid.NewString()
				one := 1
				results := raceCardEconomy(10, func(i int) (RewardData, error) {
					req := CardOpenRequest{RequestID: id, PackType: tc.typ, SeriesKey: tc.series}
					if !sameID {
						req.RequestID = uuid.NewString()
					} else if i%2 == 1 {
						req.RequestID, req.Quantity = strings.ToUpper(id), &one
					}
					return services[i%2].OpenPacks(ctx, uid, req)
				})
				var opened, replays, denied int
				var expected RewardData
				for _, result := range results {
					if result.err != nil {
						require.Equal(t, tc.exhausted, infraerrors.Reason(result.err), "%v", result.err)
						denied++
						continue
					}
					if result.data["replayed"].(bool) {
						replays++
					} else {
						opened++
					}
					require.Equal(t, tc.shards, result.data["cost_shards"])
					drops := result.data["results"].([]CardDropResult)
					require.Len(t, drops, 1)
					require.Positive(t, drops[0].EventID)
					require.Equal(t, CardSource("pack_"+tc.typ), drops[0].Source)
					if tc.typ == "series" {
						require.Equal(t, series, drops[0].SeriesKey)
					}
					if tc.typ == "premium" {
						require.Contains(t, []string{"epic", "legendary", "mythic"}, drops[0].Rarity)
					}
					if expected == nil {
						expected = result.data
					} else {
						for _, key := range []string{"request_id", "pack_type", "cost_shards", "results", "wallet"} {
							require.Equal(t, expected[key], result.data[key], key)
						}
					}
				}
				require.Equal(t, 1, opened)
				if sameID {
					require.Equal(t, 9, replays)
					require.Zero(t, denied)
				} else {
					require.Zero(t, replays)
					require.Equal(t, 9, denied)
				}
				var receipts, drops, owned int
				require.NoError(t, db.QueryRowContext(ctx, `SELECT
(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type='card_pack_open'),
(SELECT count(*) FROM user_card_drop_events WHERE user_id=$1),
(SELECT COALESCE(sum(count),0) FROM user_cards WHERE user_id=$1)`, uid).Scan(&receipts, &drops, &owned))
				require.Equal(t, [3]int{1, 1, 1}, [3]int{receipts, drops, owned})
				wallet, err := readCardWallet(ctx, db, uid, false)
				require.NoError(t, err)
				require.Zero(t, wallet.Packs)
				require.Zero(t, wallet.Shards)
			})
		}
	}
	uid := int64(4) // Account that opened the shared series receipt.
	var receiptID string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT ref_key FROM reward_activity_logs WHERE user_id=$1 AND activity_type='card_pack_open'`, uid).Scan(&receiptID))
	two := 2
	for _, changed := range []CardOpenRequest{
		{RequestID: receiptID, PackType: "premium"},
		{RequestID: receiptID, PackType: "series", SeriesKey: series, Quantity: &two},
		{RequestID: receiptID, PackType: "series", SeriesKey: "neural_pantheon"},
	} {
		out, err := right.OpenPacks(ctx, uid, changed)
		require.Nil(t, out)
		require.Equal(t, "IDEMPOTENCY_CONFLICT", infraerrors.Reason(err))
	}
}

func TestCardsIntegrationConcurrentInventoryWrites(t *testing.T) {
	db, rdb := cardIntegrationStores(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const card = "proto_200_slime"
	// One eligible card and no random holos make exact accounting independent of scheduling.
	_, err := db.ExecContext(ctx, `UPDATE reward_card_catalog SET enabled=(card_id='proto_200_slime');
UPDATE reward_system_configs SET revision=revision+1,config_json=jsonb_set(config_json,'{cards,holo_chance}','0') WHERE id=1`)
	require.NoError(t, err)
	a, b := newCardCollectionService(db, rdb, 1), newCardCollectionService(db, rdb, 1)
	require.NoError(t, a.reload(ctx, true))
	require.NoError(t, b.reload(ctx, true))
	services := []*CardCollectionService{a, b}
	cfg := a.snap.Load().cfg
	salvage, holo, pack := cfg.SalvageShards["common"], cfg.HoloUpgradeShards["common"], cfg.Packs.All.CostShards
	seed := func(t *testing.T, uid, shards int64, packs, copies int) {
		t.Helper()
		_, err := db.ExecContext(ctx, `INSERT INTO user_card_wallets(user_id,shards,unopened_packs) VALUES($1,$2,$3)`, uid, shards, packs)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `INSERT INTO user_cards(user_id,card_id,count,total_obtained,first_source) VALUES($1,$2,$3,$3,'admin_grant')`, uid, card, copies)
		require.NoError(t, err)
	}
	t.Run("salvage once", func(t *testing.T) {
		const uid = 1
		seed(t, uid, 0, 0, 5)
		var credits int64
		for _, result := range raceCardEconomy(10, func(i int) (RewardData, error) {
			return services[i%2].SalvageDuplicates(ctx, uid, nil)
		}) {
			require.NoError(t, result.err)
			credits += result.data["shards_gained"].(int64)
		}
		require.Equal(t, 4*salvage, credits)
		var count, total, logs int
		var shards int64
		require.NoError(t, db.QueryRowContext(ctx, `SELECT c.count,c.total_obtained,w.shards,
(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type='card_salvage')
FROM user_cards c JOIN user_card_wallets w USING(user_id) WHERE c.user_id=$1`, uid).Scan(&count, &total, &shards, &logs))
		require.Equal(t, [3]int{1, 5, 1}, [3]int{count, total, logs})
		require.Equal(t, credits, shards)
	})
	t.Run("holo once even with funds for retries", func(t *testing.T) {
		const uid = 2
		seed(t, uid, 10*holo, 0, 1)
		var upgrades int
		for _, result := range raceCardEconomy(10, func(i int) (RewardData, error) {
			return services[i%2].UpgradeHolo(ctx, uid, card)
		}) {
			if result.err == nil {
				upgrades++
				require.Equal(t, holo, result.data["cost_shards"])
				continue
			}
			require.Equal(t, "ALREADY_HOLO", infraerrors.Reason(result.err), "%v", result.err)
		}
		require.Equal(t, 1, upgrades)
		var upgraded bool
		var shards int64
		var logs int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT c.is_holo AND c.holo_obtained_at IS NOT NULL,w.shards,
(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type='card_holo_upgrade')
FROM user_cards c JOIN user_card_wallets w USING(user_id) WHERE c.user_id=$1`, uid).Scan(&upgraded, &shards, &logs))
		require.True(t, upgraded)
		require.Equal(t, 1, logs)
		require.Equal(t, 9*holo, shards)
	})
	t.Run("mixed open salvage and holo preserve the ledger", func(t *testing.T) {
		const uid = 3
		seed(t, uid, holo+pack, 4, 4)
		results := raceCardEconomy(10, func(i int) (RewardData, error) {
			s := services[i%2]
			switch {
			case i < 4:
				return s.OpenPacks(ctx, uid, CardOpenRequest{RequestID: uuid.NewString(), PackType: "gift"})
			case i == 4:
				return s.OpenPacks(ctx, uid, CardOpenRequest{RequestID: uuid.NewString(), PackType: "all"})
			case i < 8:
				return s.SalvageDuplicates(ctx, uid, nil)
			default:
				return s.UpgradeHolo(ctx, uid, card)
			}
		})
		var salvaged, alreadyHolo int
		for i, result := range results {
			if i >= 8 && result.err != nil {
				require.Equal(t, "ALREADY_HOLO", infraerrors.Reason(result.err), "%v", result.err)
				alreadyHolo++
				continue
			}
			require.NoError(t, result.err)
			if i >= 5 && i < 8 {
				salvaged += result.data["salvaged_copies"].(int)
			}
		}
		require.Equal(t, 1, alreadyHolo)
		var count, total, packs, receipts int
		var shards int64
		var upgraded bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT c.count,c.total_obtained,c.is_holo,w.shards,w.unopened_packs,
(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type='card_pack_open')
FROM user_cards c JOIN user_card_wallets w USING(user_id) WHERE c.user_id=$1`, uid).Scan(&count, &total, &upgraded, &shards, &packs, &receipts))
		require.True(t, upgraded)
		require.Equal(t, [4]int{9, 9, 0, 5}, [4]int{count + salvaged, total, packs, receipts})
		require.Equal(t, int64(salvaged)*salvage, shards)
	})
	t.Run("salvage overflow rolls back all card changes", func(t *testing.T) {
		const uid = 4
		seed(t, uid, math.MaxInt64-salvage, 0, 2)
		_, err := db.ExecContext(ctx, `INSERT INTO user_cards(user_id,card_id,count,total_obtained,first_source) VALUES($1,'proto_304_sprite',2,2,'admin_grant')`, uid)
		require.NoError(t, err)
		out, err := a.SalvageDuplicates(ctx, uid, nil)
		require.Nil(t, out)
		require.Equal(t, "WALLET_CAPACITY", infraerrors.Reason(err))
		var copies, logs int
		var shards int64
		require.NoError(t, db.QueryRowContext(ctx, `SELECT w.shards,
(SELECT sum(count) FROM user_cards WHERE user_id=$1),
(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type='card_salvage')
FROM user_card_wallets w WHERE w.user_id=$1`, uid).Scan(&shards, &copies, &logs))
		require.Equal(t, math.MaxInt64-salvage, shards)
		require.Equal(t, 4, copies)
		require.Zero(t, logs)
	})
}

func TestCardsIntegrationPolicyAndLockContentionRejectWithoutMutation(t *testing.T) {
	db, rdb := cardIntegrationStores(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s := newCardCollectionService(db, rdb, 1)
	require.NoError(t, s.reload(ctx, true))
	const uid = 1
	const series = "protocol_chronicles"
	_, err := db.ExecContext(ctx, `INSERT INTO user_card_wallets(user_id,shards,unopened_packs) VALUES($1,10000,1)`, uid)
	require.NoError(t, err)
	req := CardOpenRequest{RequestID: uuid.NewString(), PackType: "series", SeriesKey: series}
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = readCardWallet(ctx, tx, uid, true)
	require.NoError(t, err)
	_, err = s.OpenPacks(ctx, uid, req)
	require.ErrorIs(t, err, ErrCardEconomyBusy)
	require.NoError(t, tx.Rollback())
	original, err := s.OpenPacks(ctx, uid, req)
	require.NoError(t, err)
	w := original["wallet"].(CardWalletView)
	_, err = db.ExecContext(ctx, `UPDATE reward_system_configs SET revision=revision+1,
config_json=jsonb_set(config_json,'{cards,series,0,enabled}','false') WHERE id=1`)
	require.NoError(t, err)
	changed := req
	changed.RequestID = uuid.NewString()
	_, err = s.OpenPacks(ctx, uid, changed)
	require.ErrorIs(t, err, errRewardConfigConflict)
	_, err = s.SalvageDuplicates(ctx, uid, nil)
	require.ErrorIs(t, err, errRewardConfigConflict)
	_, err = s.UpgradeHolo(ctx, uid, "proto_200_slime")
	require.ErrorIs(t, err, errRewardConfigConflict)
	require.NoError(t, s.reload(ctx, false))
	require.False(t, s.snap.Load().activeSeries[series])
	_, err = s.OpenPacks(ctx, uid, changed)
	require.Equal(t, "SERIES_UNAVAILABLE", infraerrors.Reason(err))
	changed.SeriesKey = "unknown_series"
	_, err = s.OpenPacks(ctx, uid, changed)
	require.Equal(t, "SERIES_UNAVAILABLE", infraerrors.Reason(err))
	_, err = db.ExecContext(ctx, `UPDATE reward_card_catalog SET enabled=false;
UPDATE reward_system_configs SET revision=revision+1 WHERE id=1`)
	require.NoError(t, err)
	require.NoError(t, s.reload(ctx, false))
	for _, req := range []CardOpenRequest{
		{RequestID: uuid.NewString(), PackType: "all"},
		{RequestID: uuid.NewString(), PackType: "series", SeriesKey: "neural_pantheon"},
		{RequestID: uuid.NewString(), PackType: "premium"},
		{RequestID: uuid.NewString(), PackType: "gift"},
	} {
		_, err = s.OpenPacks(ctx, uid, req)
		require.Equal(t, "SERIES_UNAVAILABLE", infraerrors.Reason(err))
	}
	_, err = db.ExecContext(ctx, `UPDATE reward_system_configs SET revision=revision+1,
config_json=jsonb_set(config_json,'{cards,enabled}','false') WHERE id=1`)
	require.NoError(t, err)
	require.NoError(t, s.reload(ctx, false))
	replay, err := s.OpenPacks(ctx, uid, req)
	require.NoError(t, err)
	require.Equal(t, true, replay["replayed"])
	require.Equal(t, original["results"], replay["results"])
	wallet, err := readCardWallet(ctx, db, uid, false)
	require.NoError(t, err)
	require.Equal(t, w.Shards, wallet.Shards)
	require.Equal(t, w.UnopenedPacks, wallet.Packs)
	var receipts, events int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1),
(SELECT count(*) FROM user_card_drop_events WHERE user_id=$1)`, uid).Scan(&receipts, &events))
	require.Equal(t, [2]int{1, 1}, [2]int{receipts, events})
}

func TestCardsIntegration(t *testing.T) {
	s, db, rdb := setupCardIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	const card = "proto_200_slime"
	const card2 = "proto_204_droplet"
	grant := func(uid int64, id string, shards int64, packs int, holo bool) RewardData {
		out, err := s.AdminGrantCards(ctx, 1, CardGrantRequest{RequestID: uuid.NewString(), UserID: uid, CardID: id, IsHolo: holo, Shards: shards, Packs: packs, Reason: "integration fixture"})
		require.NoError(t, err)
		return out
	}
	cardJobs := func(uid int64, prefix string, source CardSource, n int) []cardJob {
		out := make([]cardJob, 0, n)
		for i := range n {
			out = append(out, cardJob{uid: uid, key: fmt.Sprintf("%s:%d", prefix, i), source: source})
		}
		return out
	}
	t.Run("view cache, idempotent packs, unread and watermark", func(t *testing.T) {
		const uid int64 = 2
		data, fill := cardCacheKeys(uid)
		require.NoError(t, rdb.Del(ctx, data, fill).Err())
		fresh, err := s.MarkSeen(ctx, uid, nil)
		require.NoError(t, err)
		require.Equal(t, int64(0), fresh["last_seen_drop_id"])
		grant(uid, card, 2000, 3, false)
		require.Equal(t, int64(0), rdb.Exists(ctx, data, fill).Val(), "writes must not create Redis keys")
		view, err := s.GetCardsView(ctx, uid, true)
		require.NoError(t, err)
		require.Equal(t, 1, view["unread_count"])
		require.Contains(t, view, "catalog")
		require.InDelta(t, 90, rdb.TTL(ctx, data).Val().Seconds(), 11)
		view, err = s.GetCardsView(ctx, uid, false)
		require.NoError(t, err)
		require.NotContains(t, view, "catalog")
		require.Equal(t, 1, view["unread_count"])
		qty := 2
		request := CardOpenRequest{RequestID: uuid.NewString(), PackType: "gift", Quantity: &qty}
		pack, err := s.OpenPacks(ctx, uid, request)
		require.NoError(t, err)
		require.Equal(t, false, pack["replayed"])
		packDrops := pack["results"].([]CardDropResult)
		require.Len(t, packDrops, 2)
		require.Less(t, packDrops[0].EventID, packDrops[1].EventID)
		for _, drop := range packDrops {
			var cardID string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT card_id FROM user_card_drop_events WHERE user_id=$1 AND id=$2`, uid, drop.EventID).Scan(&cardID))
			require.Equal(t, drop.CardID, cardID)
		}
		require.Equal(t, int64(0), rdb.Exists(ctx, data, fill).Val())
		replay, err := s.OpenPacks(ctx, uid, request)
		require.NoError(t, err)
		require.Equal(t, true, replay["replayed"])
		require.Equal(t, pack["results"], replay["results"])
		view, err = s.GetCardsView(ctx, uid, false)
		require.NoError(t, err)
		require.Equal(t, 1, view["unread_count"])
		for _, d := range view["recent_drops"].([]RecentCardDrop) {
			if d.Source == cardPackGift {
				require.False(t, d.IsUnread)
			}
		}
		mark, err := s.MarkSeen(ctx, uid, nil)
		require.NoError(t, err)
		require.Equal(t, 0, mark["unread_count"])
		older := int64(1)
		markAgain, err := s.MarkSeen(ctx, uid, &older)
		require.NoError(t, err)
		require.Equal(t, mark, markAgain)
		grant(uid, card, 0, 0, false)
		grant(uid, card2, 0, 0, false)
		view, err = s.GetCardsView(ctx, uid, false)
		require.NoError(t, err)
		require.Equal(t, 2, view["unread_count"])
		drops := view["recent_drops"].([]RecentCardDrop)
		var firstUnreadID int64
		for _, d := range drops {
			if d.IsUnread && d.CardID == card2 {
				firstUnreadID = d.EventID
				break
			}
		}
		require.Greater(t, firstUnreadID, int64(0))
		partial, err := s.MarkSeenItems(ctx, uid, CardMarkSeenRequest{EventIDs: []int64{firstUnreadID}})
		require.NoError(t, err)
		require.Equal(t, 1, partial["unread_count"])
		afterPartial, err := s.GetCardsView(ctx, uid, false)
		require.NoError(t, err)
		require.Equal(t, 1, afterPartial["unread_count"])
		for _, d := range afterPartial["recent_drops"].([]RecentCardDrop) {
			if d.EventID == firstUnreadID {
				require.False(t, d.IsUnread)
			}
		}
		byCard, err := s.MarkSeenItems(ctx, uid, CardMarkSeenRequest{CardID: card})
		require.NoError(t, err)
		require.Equal(t, 0, byCard["unread_count"])
		grant(uid, card, 0, 0, false)
		view, err = s.GetCardsView(ctx, uid, false)
		require.NoError(t, err)
		require.Equal(t, 1, view["unread_count"])
		// Pruning presentation history must not let an old paid/gift request charge twice.
		_, err = db.Exec(`UPDATE user_card_drop_events SET created_at=NOW()-interval '181 days' WHERE user_id=$1`, uid)
		require.NoError(t, err)
		require.NoError(t, s.pruneOldCardEvents(ctx))
		replay, err = s.OpenPacks(ctx, uid, request)
		require.NoError(t, err)
		require.Equal(t, true, replay["replayed"])
		require.Equal(t, 1, replay["wallet"].(CardWalletView).UnopenedPacks)
		qty = 1
		_, err = s.OpenPacks(ctx, uid, request)
		require.Equal(t, "IDEMPOTENCY_CONFLICT", infraerrors.Reason(err))
	})
	t.Run("fifty concurrent operations serialize on wallet", func(t *testing.T) {
		const uid int64 = 3
		grant(uid, card, 100000, 30, false)
		begin := make(chan struct{})
		results := make(chan error, 50)
		for i := range 50 {
			go func() {
				<-begin
				var err error
				switch i % 4 {
				case 0:
					_, err = s.persistCardJobs(ctx, cardJobs(uid, fmt.Sprintf("race-%d", i), cardAPI, 1))
				case 1:
					_, err = s.OpenPacks(ctx, uid, CardOpenRequest{RequestID: uuid.NewString(), PackType: "all"})
				case 2:
					_, err = s.SalvageDuplicates(ctx, uid, nil)
				case 3:
					_, err = s.UpgradeHolo(ctx, uid, card)
					if infraerrors.Reason(err) == "ALREADY_HOLO" {
						err = nil
					}
				}
				results <- err
			}()
		}
		close(begin)
		for range 50 {
			require.NoError(t, <-results)
		}
		var shards int64
		var api, broken int
		require.NoError(t, db.QueryRow(`SELECT shards,daily_api_drops FROM user_card_wallets WHERE user_id=$1`, uid).Scan(&shards, &api))
		require.GreaterOrEqual(t, shards, int64(0))
		require.Equal(t, 6, api)
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_cards WHERE user_id=$1 AND (count<1 OR total_obtained<count OR is_holo<>(holo_obtained_at IS NOT NULL))`, uid).Scan(&broken))
		require.Zero(t, broken)
		data, fill := cardCacheKeys(uid)
		require.Equal(t, int64(0), rdb.Exists(ctx, data, fill).Val())
	})
	t.Run("FK locks coexist with bonusbalance lock on a new card wallet", func(t *testing.T) {
		const uid int64 = 4
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = bonusbalance.LockUser(ctx, tx, uid)
		require.NoError(t, err)
		short, done := context.WithTimeout(ctx, 900*time.Millisecond)
		defer done()
		out, err := s.persistCardJobs(short, cardJobs(uid, "wallet-vs-billing", cardCheckin, 1))
		require.NoError(t, err)
		require.Len(t, out, 1)
		// The billing transaction is still holding the user row here.
		require.NoError(t, tx.Rollback())
		walletHeld := make(chan struct{})
		release := make(chan struct{})
		finished := make(chan error, 1)
		go func() {
			finished <- s.cardMutation(ctx, uid, s.snap.Load(), func(context.Context, *cardTx) error { close(walletHeld); <-release; return nil })
		}()
		var once sync.Once
		defer once.Do(func() { close(release) })
		select {
		case <-walletHeld:
		case err = <-finished:
			t.Fatalf("wallet acquisition failed: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		billingCtx, finishBilling := context.WithTimeout(ctx, 900*time.Millisecond)
		defer finishBilling()
		tx, err = db.BeginTx(billingCtx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = bonusbalance.LockUser(billingCtx, tx, uid)
		require.NoError(t, err)
		once.Do(func() { close(release) })
		require.NoError(t, <-finished)
	})
	t.Run("caps, repeated keys, day rollover and rolling prune", func(t *testing.T) {
		const uid int64 = 5
		drops, err := s.persistCardJobs(ctx, cardJobs(uid, "hardcap", cardAPI, 20))
		require.NoError(t, err)
		require.Len(t, drops, 6)
		drops, err = s.persistCardJobs(ctx, cardJobs(uid, "hardcap", cardAPI, 20))
		require.NoError(t, err)
		require.Empty(t, drops)
		_, err = db.Exec(`UPDATE user_card_wallets SET daily_drop_date=daily_drop_date-1 WHERE user_id=$1`, uid)
		require.NoError(t, err)
		drops, err = s.persistCardJobs(ctx, cardJobs(uid, "otherday", cardImage, 1))
		require.NoError(t, err)
		require.Len(t, drops, 1)
		drops, err = s.persistCardJobs(ctx, cardJobs(uid, "farm", cardFarm, 15))
		require.NoError(t, err)
		require.Len(t, drops, 8)
		_, err = db.Exec(`UPDATE reward_system_configs SET config_json=jsonb_set(config_json,'{cards,sources,api_usage,after_cap_multiplier}','1'),revision=revision+1`)
		require.NoError(t, err)
		require.NoError(t, s.reload(ctx, true))
		drops, err = s.persistCardJobs(ctx, cardJobs(uid, "softcap", cardAPI, 10))
		require.NoError(t, err)
		require.Len(t, drops, 10)
		for n := range 4 {
			drops, err = s.persistCardJobs(ctx, cardJobs(uid, fmt.Sprintf("prune-%d", n), cardLottery, 32))
			require.NoError(t, err)
			require.Len(t, drops, 32)
		}
		var count int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_card_drop_events WHERE user_id=$1`, uid).Scan(&count))
		require.Equal(t, 100, count)
	})
	t.Run("holo outcomes, auto-salvage and admin conflicts", func(t *testing.T) {
		const uid int64 = 6
		initial := grant(uid, card, 0, 0, false)["results"].([]CardDropResult)[0]
		require.True(t, initial.IsNew)
		require.Equal(t, 1, initial.CountAfter)
		holo := grant(uid, card, 0, 0, true)["results"].([]CardDropResult)[0]
		require.True(t, holo.IsNewHolo)
		require.False(t, holo.IsDuplicate)
		require.Equal(t, 2, holo.CountAfter)
		repeated := grant(uid, card, 0, 0, true)["results"].([]CardDropResult)[0]
		require.True(t, repeated.IsDuplicate)
		require.False(t, repeated.IsNewHolo)
		require.Equal(t, 3, repeated.CountAfter)
		holoFirst := grant(uid, "proto_404_ghost", 0, 0, true)["results"].([]CardDropResult)[0]
		require.True(t, holoFirst.IsNew)
		require.True(t, holoFirst.IsNewHolo)
		_, err := db.Exec(`UPDATE user_cards SET count=20,total_obtained=20 WHERE user_id=$1 AND card_id=$2`, uid, card)
		require.NoError(t, err)
		auto := grant(uid, card, 0, 0, false)["results"].([]CardDropResult)[0]
		require.Equal(t, 20, auto.CountAfter)
		require.Equal(t, int64(10), auto.ShardsAwarded)
		grantReq := CardGrantRequest{RequestID: uuid.NewString(), UserID: uid, Shards: 20, Packs: 2, Reason: "wallet-only"}
		out, err := s.AdminGrantCards(ctx, 1, grantReq)
		require.NoError(t, err)
		require.Empty(t, out["results"])
		out, err = s.AdminGrantCards(ctx, 1, grantReq)
		require.NoError(t, err)
		require.Equal(t, true, out["replayed"])
		require.Equal(t, int64(30), out["wallet"].(CardWalletView).Shards)
		grantReq.Packs = 1
		_, err = s.AdminGrantCards(ctx, 1, grantReq)
		require.Equal(t, "IDEMPOTENCY_CONFLICT", infraerrors.Reason(err))
		catalog, err := s.AdminListCatalog(ctx)
		require.NoError(t, err)
		require.Len(t, catalog["items"], 75)
		snap := s.snap.Load()
		item := *snap.byID[card]
		item.Name = "Updated title"
		_, err = s.AdminUpdateCard(ctx, 1, card, CardCatalogRequest{Revision: snap.revision - 1, Item: item})
		require.Equal(t, "REVISION_CONFLICT", infraerrors.Reason(err))
		item.Rarity = "mythic"
		_, err = s.AdminUpdateCard(ctx, 1, card, CardCatalogRequest{Revision: snap.revision, Item: item})
		require.Equal(t, "CARD_IN_USE", infraerrors.Reason(err))
		rw := NewRewardsService(db, rdb, nil, nil, NewSettingService(cardTestSettingRepo{}, &config.Config{}), nil, s)
		published, err := rw.Config(ctx)
		require.NoError(t, err)
		_, err = rw.PublishConfig(ctx, 1, published.Revision-1, published.Config)
		require.Equal(t, "REVISION_CONFLICT", infraerrors.Reason(err))
		published.Config.Cards.Series = published.Config.Cards.Series[1:]
		_, err = rw.PublishConfig(ctx, 1, published.Revision, published.Config)
		require.Equal(t, "SERIES_IN_USE", infraerrors.Reason(err))
		item.Rarity = "common"
		updated, err := s.AdminUpdateCard(ctx, 1, card, CardCatalogRequest{Revision: snap.revision, Item: item})
		require.NoError(t, err)
		require.Equal(t, snap.revision+1, updated["revision"])
		require.Equal(t, item.Name, s.snap.Load().byID[card].Name)
		list, err := s.AdminGetUserCards(ctx, uid)
		require.NoError(t, err)
		require.Contains(t, list, "recent_drops")
		stats, err := s.AdminGetCardStats(ctx)
		require.NoError(t, err)
		require.Contains(t, stats, "collectors")
		require.Contains(t, stats, "today")
	})
	t.Run("shutdown drains pending events and invalidates cached views", func(t *testing.T) {
		const readerUID, dormantUID int64 = 7, 8
		data, fill := cardCacheKeys(readerUID)
		dormantData, dormantFill := cardCacheKeys(dormantUID)
		require.NoError(t, rdb.Del(ctx, data, fill, dormantData, dormantFill).Err())
		_, err := s.GetCardsView(ctx, readerUID, false)
		require.NoError(t, err)
		require.EqualValues(t, 1, rdb.Exists(ctx, data).Val())
		for _, uid := range []int64{readerUID, dormantUID} {
			for _, j := range cardJobs(uid, "shutdown", cardCheckin, 12) {
				s.offer(j)
			}
		}
		s.Stop()
		for _, uid := range []int64{readerUID, dormantUID} {
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_card_drop_events WHERE user_id=$1`, uid).Scan(&n))
			require.Equal(t, 12, n)
		}
		require.Zero(t, rdb.Exists(ctx, data, fill, dormantData, dormantFill).Val())
		require.Zero(t, s.metrics.droppedShutdown.Load())
	})
}

type cardTestSettingRepo struct{ SettingRepository }

func (cardTestSettingRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return nil, nil
}

type cardCachePause struct {
	seen             atomic.Bool
	entered, resumed chan struct{}
}

func (h *cardCachePause) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *cardCachePause) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *cardCachePause) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "evalsha" && h.seen.CompareAndSwap(false, true) {
			close(h.entered)
			<-h.resumed
		}
		return next(ctx, cmd)
	}
}

func TestCardsIntegrationRedisFillCannotRestoreStaleView(t *testing.T) {
	s, _, rdb := setupCardIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const uid int64 = 17
	data, fill := cardCacheKeys(uid)
	require.NoError(t, rdb.Del(ctx, data, fill).Err())
	hook := &cardCachePause{entered: make(chan struct{}), resumed: make(chan struct{})}
	var unblock sync.Once
	defer unblock.Do(func() { close(hook.resumed) })
	rdb.AddHook(hook)
	done := make(chan error, 1)
	result := make(chan RewardData, 1)
	go func() { v, err := s.GetCardsView(ctx, uid, false); result <- v; done <- err }()
	select {
	case <-hook.entered:
	case err := <-done:
		t.Fatalf("fill never attempted CAS: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Equal(t, int64(1), rdb.Exists(ctx, fill).Val())
	_, err := s.AdminGrantCards(ctx, 1, CardGrantRequest{RequestID: uuid.NewString(), UserID: uid, Shards: 17, Reason: "concurrent write"})
	require.NoError(t, err)
	require.Equal(t, int64(0), rdb.Exists(ctx, data, fill).Val())
	unblock.Do(func() { close(hook.resumed) })
	require.NoError(t, <-done)
	require.Equal(t, int64(0), rdb.Exists(ctx, data, fill).Val(), "the old read cannot publish after writer deletes its token")
	require.Equal(t, int64(17), (<-result)["wallet"].(CardWalletView).Shards)
	v, err := s.GetCardsView(ctx, uid, false)
	require.NoError(t, err)
	require.Equal(t, int64(17), v["wallet"].(CardWalletView).Shards)
	cache, err := rdb.Get(ctx, data).Result()
	require.NoError(t, err)
	require.Contains(t, cache, `"shards":17`)
}

func TestCardsIntegrationFailedInteractiveGrantQueuesWithoutReroll(t *testing.T) {
	s, db, _ := setupCardIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	const uid int64 = 18
	_, err := db.Exec(`INSERT INTO user_card_wallets(user_id) VALUES($1)`, uid)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT user_id FROM user_card_wallets WHERE user_id=$1 FOR UPDATE`, uid)
	require.NoError(t, err)
	drops := s.GrantInteractive(ctx, uid, cardCheckin, []CardRoll{{Chance: 1, IdemKey: "checkin:fixture", Detail: "day_1"}})
	require.Equal(t, []CardDropResult{}, drops)
	require.Equal(t, uint64(1), s.metrics.enqueued.Load())
	require.NoError(t, tx.Rollback())
	s.Stop()
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM user_card_drop_events WHERE user_id=$1 AND idempotency_key='checkin:fixture'`, uid).Scan(&count))
	require.Equal(t, 1, count)
}

func TestCardsIntegrationShutdownDeadlineCountsUnflushedEvents(t *testing.T) {
	s, db, _ := setupCardIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	_, err := db.Exec(`INSERT INTO user_card_wallets(user_id) SELECT n FROM generate_series(8,16) n`)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT user_id FROM user_card_wallets WHERE user_id BETWEEN 8 AND 16 ORDER BY user_id FOR UPDATE`)
	require.NoError(t, err)
	for uid := int64(8); uid <= 16; uid++ {
		s.offer(cardJob{uid: uid, source: cardCheckin, key: "deadline-test"})
	}
	started := time.Now()
	s.Stop()
	elapsed := time.Since(started)
	require.Less(t, elapsed, 6*time.Second)
	require.Greater(t, s.metrics.droppedShutdown.Load(), uint64(0))
	require.Equal(t, uint64(0), s.metrics.persisted.Load())
	require.Empty(t, s.queue)
}
