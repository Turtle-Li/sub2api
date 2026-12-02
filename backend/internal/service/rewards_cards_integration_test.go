//go:build integration

package service

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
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

func TestCardsIntegration(t *testing.T) {
	s, db, rdb := setupCardIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	const card = "proto_200_slime"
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
