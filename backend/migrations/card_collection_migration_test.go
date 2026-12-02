package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestCardCollectionMigrationSeed(t *testing.T) {
	raw, err := FS.ReadFile("302_card_collection.sql")
	require.NoError(t, err)
	s := string(raw)
	seed := strings.Split(strings.Split(s, "\nVALUES\n")[1], "\nON CONFLICT")[0]
	require.Len(t, strings.Split(seed, "\n"), 75)
	// Canonical values from the reviewed catalog, including lore and approved popouts.
	require.Equal(t, "f7706fb1eb269a430be01bbc3272d8daf083991def388db310d0b3faece45804", fmt.Sprintf("%x", sha256.Sum256([]byte(seed))))
	var cfg map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(strings.Split(s, "$cards$")[1]), &cfg))
	for _, key := range []string{"enabled", "sources", "series", "packs", "card_assets_base_url", "holo_chance", "max_copies_per_card", "recent_drops_limit", "drop_event_retention", "rarity_weights", "salvage_shards", "holo_upgrade_shards"} {
		require.Contains(t, cfg, key)
	}
}

func TestCardCollectionMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("SUB2API_CARD_TEST_DSN")
	if dsn == "" {
		t.Skip("set SUB2API_CARD_TEST_DSN to an isolated loopback PostgreSQL database")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"localhost", "127.0.0.1", "::1"}, u.Hostname())
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	// All DDL and fixtures are rolled back; pg_temp is not suitable for FK tables.
	schema := pq.QuoteIdentifier(fmt.Sprintf("card_migration_test_%d", time.Now().UnixNano()))
	_, err = tx.ExecContext(ctx, `CREATE SCHEMA `+schema+`; SET LOCAL search_path TO `+schema+`; CREATE TABLE users(id bigint PRIMARY KEY); CREATE TABLE usage_logs(id bigint PRIMARY KEY); INSERT INTO users(id) VALUES(1)`)
	require.NoError(t, err)
	execMigration := func(name string) {
		b, e := FS.ReadFile(name)
		require.NoError(t, e)
		_, e = tx.ExecContext(ctx, string(b))
		require.NoError(t, e)
	}
	execMigration("301_rewards_and_games.sql")
	for range 2 {
		execMigration("302_card_collection.sql")
		var count, codes int
		require.NoError(t, tx.QueryRowContext(ctx, `SELECT count(*),count(DISTINCT code) FROM reward_card_catalog`).Scan(&count, &codes))
		require.Equal(t, 75, count)
		require.Equal(t, 75, codes)
		var cards bool
		var revision int
		require.NoError(t, tx.QueryRowContext(ctx, `SELECT config_json ? 'cards',revision FROM reward_system_configs`).Scan(&cards, &revision))
		require.True(t, cards)
		require.Equal(t, 2, revision)
	}
	rows, err := tx.QueryContext(ctx, `SELECT series_key,count(*) FILTER(WHERE rarity='common'),count(*) FILTER(WHERE rarity='rare'),count(*) FILTER(WHERE rarity='epic'),count(*) FILTER(WHERE rarity='legendary'),count(*) FILTER(WHERE rarity='mythic') FROM reward_card_catalog GROUP BY series_key`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	series := map[string]bool{}
	for rows.Next() {
		var key string
		var n, r, e, l, m int
		require.NoError(t, rows.Scan(&key, &n, &r, &e, &l, &m))
		require.Equal(t, []int{5, 4, 3, 2, 1}, []int{n, r, e, l, m})
		series[key] = true
	}
	require.NoError(t, rows.Err())
	require.Equal(t, map[string]bool{"protocol_chronicles": true, "neural_pantheon": true, "midnight_coder": true, "compute_meadow": true, "arcade_relics": true}, series)
	var enabled, top, right, plain int
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE has_popout),count(*) FILTER(WHERE rarity='mythic' AND popout_mode='top'),count(*) FILTER(WHERE card_id='arcade_astral_turtle' AND popout_mode='right'),count(*) FILTER(WHERE rarity<>'mythic' AND NOT has_popout AND popout_mode='none') FROM reward_card_catalog`).Scan(&enabled, &top, &right, &plain))
	require.Equal(t, []int{5, 4, 1, 70}, []int{enabled, top, right, plain})
	for _, statement := range []string{
		`INSERT INTO user_cards(user_id,card_id,count,total_obtained,first_source) VALUES(1,'proto_200_slime',0,1,'checkin')`,
		`INSERT INTO user_card_wallets(user_id,showcase_card_ids) VALUES(1,ARRAY['a','b','c','d'])`,
		`UPDATE reward_card_catalog SET popout_mode='frame_break' WHERE card_id='proto_genesis_router'`,
		`UPDATE reward_card_catalog SET has_popout=false WHERE card_id='arcade_astral_turtle'`,
		`INSERT INTO user_card_drop_events(user_id,card_id,source,is_new,is_holo,is_new_holo,is_duplicate,idempotency_key) VALUES(1,'proto_200_slime','invalid',true,false,false,false,'test')`,
	} {
		_, err = tx.ExecContext(ctx, `SAVEPOINT invalid_card`)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, statement)
		var pg *pq.Error
		require.ErrorAs(t, err, &pg)
		require.Equal(t, pq.ErrorCode("23514"), pg.Code)
		_, err = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT invalid_card; RELEASE SAVEPOINT invalid_card`)
		require.NoError(t, err)
	}
}
