//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

type catalogueCountSQL struct {
	sqlExecutor
	calls *atomic.Int64
}

func (d catalogueCountSQL) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	d.calls.Add(1)
	return d.sqlExecutor.QueryContext(ctx, q, args...)
}

type catalogueCountEnt struct {
	dialect.Driver
	calls *atomic.Int64
}

func (d catalogueCountEnt) Query(ctx context.Context, q string, args, v any) error {
	d.calls.Add(1)
	return d.Driver.Query(ctx, q, args, v)
}

func TestVideoCatalogueReadBudget(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	u := mustCreateUser(t, client, &service.User{Balance: 10})
	other := mustCreateUser(t, client, &service.User{Balance: 10})
	ids := []string{service.MuseVideoModel, service.GoodPutH3Model, service.KlingVideoModel, service.GoodPutWanVideoModel}
	prices := []float64{.1, .2, .36, .67}
	groups := make([]int64, 4)
	accounts := make([]int64, 4)
	const wb = "https://studio-fixture.invalid"
	for i, id := range ids {
		g := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1, IsExclusive: i != 3, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{id}}})
		groups[i] = g.ID
		base, target := wb, id
		if i == 1 || i == 3 {
			base = "https://api.goodputai.cn"
		}
		if i == 2 {
			target = "cn:kling-video-v3"
		}
		a := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"base_url": base, "api_key": "fixture-not-a-secret", "model_mapping": map[string]any{id: target}}})
		accounts[i] = a.ID
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, a.ID, g.ID)
		require.NoError(t, err)
		var cards any
		if i == 1 || i == 2 {
			cards = []map[string]any{{"models": []string{id}, "platform": "openai", "currency": "CNY", "billing_mode": "video", "per_request_price": prices[i]}}
		}
		cardJSON, _ := json.Marshal(cards)
		rateJSON, _ := json.Marshal(map[string]map[string]float64{id: {"480p": .33, "720p": prices[i], "1080p": 1.33}})
		_, err = integrationDB.ExecContext(ctx, `UPDATE groups SET allow_image_generation=true, video_model_prices=$2,model_pricing=$3 WHERE id=$1`, g.ID, rateJSON, cardJSON)
		require.NoError(t, err)
	}
	cfg := &config.Config{}
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.VideoStudioShareConfiguredGroups = true
	cfg.Gateway.VideoStudioMuseGroupID = groups[0]
	cfg.Gateway.VideoStudioH3GroupID = groups[1]
	cfg.Gateway.GoodPutVideoPublicGroupID = groups[1]
	cfg.Gateway.VideoStudioKlingGroupID = groups[2]
	cfg.Gateway.WorkBuddyVideoKlingEnabled = true
	cfg.Gateway.WorkBuddyVideoBaseURL = wb
	cfg.Gateway.GoodPutVideoWanEnabled = true
	cfg.Gateway.GoodPutVideoWanGroupID = groups[3]
	var counter atomic.Int64
	raw := catalogueCountSQL{integrationDB, &counter}
	counted := dbent.NewClient(dbent.Driver(catalogueCountEnt{entsql.OpenDB(dialect.Postgres, integrationDB), &counter}))
	store := newAPIKeyRepositoryWithSQL(counted, raw)
	gr := newGroupRepositoryWithSQL(counted, raw)
	ur := newUserRepositoryWithSQL(counted, raw)
	ar := newAccountRepositoryWithSQL(counted, raw, nil)
	rr := &userGroupRateRepository{sql: raw}
	keys := service.NewAPIKeyService(store, ur, gr, nil, rr, nil, cfg)
	configRows := NewSettingRepository(counted)
	previous, err := configRows.GetValue(ctx, service.SettingKeyPricingCurrencySettings)
	require.True(t, err == nil || errors.Is(err, service.ErrSettingNotFound))
	missing := err != nil
	t.Cleanup(func() {
		if missing {
			_ = configRows.Delete(context.Background(), service.SettingKeyPricingCurrencySettings)
		} else {
			_ = configRows.Set(context.Background(), service.SettingKeyPricingCurrencySettings, previous)
		}
	})
	require.NoError(t, configRows.Set(ctx, service.SettingKeyPricingCurrencySettings, `{"settlement_currency":"CNY","usd_to_cny_rate":1}`))
	settings := service.NewSettingService(configRows, cfg)
	bill, err := service.ProvideCurrencyAwareBillingService(cfg, nil, settings)
	require.NoError(t, err)
	gw := service.NewOpenAIGatewayService(ar, nil, nil, ur, nil, rr, nil, cfg, nil, nil, bill, nil, nil, nil, nil, nil, nil, service.NewModelPricingResolver(nil, bill), nil, nil, settings, nil)
	paidRecheck := func(user int64) []service.VideoStudioModel {
		ids, err := store.VideoStudioGroupIDs(ctx, user)
		require.NoError(t, err)
		ids = append(ids, groups[:3]...)
		grants, err := keys.VideoStudioWalletGrants(ctx, user, ids)
		require.NoError(t, err)
		result, err := gw.VideoStudioModels(ctx, grants)
		require.NoError(t, err)
		return result
	}
	measure := func(label string, read func(int64) []service.VideoStudioModel, user int64) ([]service.VideoStudioModel, int64) {
		counter.Store(0)
		start := time.Now()
		models := read(user)
		n := counter.Load()
		t.Logf("%s: reads=%d elapsed=%s", label, n, time.Since(start))
		require.Len(t, models, 4)
		return models, n
	}
	read := func(user int64) []service.VideoStudioModel {
		result, err := gw.VideoStudioDirectory(ctx, store, user, nil)
		require.NoError(t, err)
		return result
	}
	for _, id := range groups {
		require.NotNil(t, store.videoDirectory.snapshot().entries[id].group, "startup must prepare group %d before first visitor", id)
	}
	first, n := measure("prewarmed first user", read, u.ID)
	require.LessOrEqual(t, n, int64(3))
	warm, n := measure("prewarmed same user", read, u.ID)
	require.Equal(t, int64(2), n)
	require.Equal(t, first, warm)
	second, n := measure("prewarmed second user", read, other.ID)
	require.Equal(t, int64(2), n)
	byID := func(rows []service.VideoStudioModel, id string) service.VideoStudioModel {
		t.Helper()
		for _, row := range rows {
			if row.ID == id {
				return row
			}
		}
		t.Fatalf("missing model %s", id)
		return service.VideoStudioModel{}
	}
	for _, m := range first {
		otherModel := byID(second, m.ID)
		require.Equal(t, m.Quotes, otherModel.Quotes)
		require.NotEqual(t, m.QuoteID, otherModel.QuoteID)
		require.Equal(t, "CNY", m.Currency)
	}
	require.Equal(t, first, paidRecheck(u.ID), "same key, identity, complete tables and quote_id as authoritative preflight")
	for _, tc := range []struct {
		id, size string
		sec      int
		amount   float64
	}{{ids[0], "", 6, .6}, {ids[1], "", 5, 1}, {ids[2], "", 5, 1.8}, {ids[3], "832x480", 5, 1.65}, {ids[3], "1280x720", 5, 3.35}, {ids[3], "1920x1080", 5, 6.65}} {
		p, ok := byID(first, tc.id).QuoteFor(tc.size, tc.sec)
		require.True(t, ok)
		require.Equal(t, tc.amount, p)
	}
	// A second serving slot with an empty process cache only fetches payloads in
	// its normal batch query. Concurrent cold readers cannot rebuild in the DB.
	peer := newAPIKeyRepositoryWithSQL(counted, raw)
	peerRead := func(user int64) []service.VideoStudioModel {
		rows, e := gw.VideoStudioDirectory(ctx, peer, user, nil)
		require.NoError(t, e)
		return rows
	}
	rows, n := measure("empty process cache", peerRead, u.ID)
	require.Equal(t, int64(2), n)
	require.Equal(t, first, rows)
	peer = newAPIKeyRepositoryWithSQL(counted, raw)
	counter.Store(0)
	var concurrent errgroup.Group
	start := make(chan struct{})
	startAt := time.Now()
	for range 12 {
		concurrent.Go(func() error {
			<-start
			rows, e := gw.VideoStudioDirectory(ctx, peer, u.ID, nil)
			if e == nil && (len(rows) != len(first) || rows[0].QuoteID != first[0].QuoteID) {
				return fmt.Errorf("inconsistent cold directory")
			}
			return e
		})
	}
	close(start)
	require.NoError(t, concurrent.Wait())
	require.Equal(t, int64(24), counter.Load())
	t.Logf("12 concurrent cold readers: %s, 24 SELECTs total", time.Since(startAt))
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	// Bypass the service deliberately: rollback and a different writer must be
	// correctly reflected without Redis, TTL, clock sleeps or a first-user rebuild.
	wan := groups[3]
	prior := store.videoDirectory.snapshot().entries[wan]
	const reprice = `UPDATE groups SET video_model_prices=jsonb_set(video_model_prices,ARRAY['wan/wan3.0-video','720p'],'0.81') WHERE id=$1`
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, reprice, wan)
	require.NoError(t, err)
	require.Equal(t, first, peerRead(u.ID))
	require.NoError(t, tx.Rollback())
	require.Equal(t, first, read(u.ID))
	exec(reprice, wan)
	keys.InvalidateAuthCacheByGroupID(ctx, wan)
	require.Greater(t, store.videoDirectory.snapshot().entries[wan].revision, prior.revision, "post-save hook must warm before a user read")
	updated, n := measure("other slot first read after save", peerRead, u.ID)
	require.Equal(t, int64(2), n)
	old := byID(first, ids[3])
	now := byID(updated, ids[3])
	require.NotEqual(t, old.QuoteID, now.QuoteID)
	require.Equal(t, 4.05, now.Quotes[5])
	require.Equal(t, updated, paidRecheck(u.ID))
	exec(`INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES($1,$2,0.5)`, other.ID, wan)
	require.Equal(t, 2.025, byID(read(other.ID), ids[3]).Quotes[5])
	require.Equal(t, 4.05, byID(read(u.ID), ids[3]).Quotes[5])
	require.Equal(t, read(other.ID), paidRecheck(other.ID))
	exec(`UPDATE users SET restrict_public_groups=true WHERE id=$1`, other.ID)
	require.Empty(t, read(other.ID))
	exec(`INSERT INTO user_allowed_groups(user_id,group_id) VALUES($1,$2)`, other.ID, wan)
	require.Len(t, read(other.ID), 1)
	agent := &service.APIKey{ID: 99, UserID: u.ID, User: u, GroupID: &wan, Group: &service.Group{ID: wan}, Status: service.StatusActive}
	bound, err := gw.VideoStudioDirectory(ctx, store, u.ID, agent)
	require.NoError(t, err)
	require.Len(t, bound, 1)
	require.NotEqual(t, now.QuoteID, bound[0].QuoteID)
	for _, hydration := range []*service.Group{nil, {ID: groups[1]}} {
		broken := *agent
		broken.Group = hydration
		rows, e := gw.VideoStudioDirectory(ctx, store, u.ID, &broken)
		require.NoError(t, e)
		require.Empty(t, rows, "an unhydrated or inconsistent Agent binding is not a grant")
	}
	privateID := groups[0]
	privateAgent := *agent
	privateAgent.GroupID, privateAgent.Group = &privateID, &service.Group{ID: privateID}
	rows, err = gw.VideoStudioDirectory(ctx, store, u.ID, &privateAgent)
	require.NoError(t, err)
	require.Empty(t, rows, "workspace sharing must not resurrect an Agent's revoked private grant")
	agent.Quota = 1
	agent.QuotaUsed = 1
	bound, err = gw.VideoStudioDirectory(ctx, store, u.ID, agent)
	require.NoError(t, err)
	require.Empty(t, bound)
	exec(`UPDATE groups SET status='inactive' WHERE id=$1`, wan)
	require.NotContains(t, groupIDs(peerRead(u.ID)), wan)
	require.Empty(t, read(other.ID))
	exec(`UPDATE groups SET status='active' WHERE id=$1`, wan)
	require.Equal(t, 4.05, byID(read(u.ID), ids[3]).Quotes[5])
	require.Greater(t, store.videoDirectory.snapshot().entries[wan].revision, prior.revision)
	for _, invalid := range []string{`true`, `{"unexpected":"url"}`, `["not-a-url"]`} {
		exec(`UPDATE accounts SET credentials=jsonb_set(credentials,'{base_url}',$1::jsonb) WHERE id=$2`, invalid, accounts[0])
		require.NotContains(t, groupIDs(read(u.ID)), groups[0], "a non-scalar credential must not turn into a nonempty URL")
	}
	exec(`UPDATE accounts SET credentials=jsonb_set(credentials,'{base_url}',to_jsonb($1::text)) WHERE id=$2`, wb, accounts[0])
	for _, blank := range []string{" \t\r\n", "\u0085\u00a0\u2007\u202f\u3000"} {
		exec(`UPDATE accounts SET credentials=jsonb_set(credentials,'{api_key}',to_jsonb($1::text)) WHERE id=$2`, blank, accounts[2])
		require.NotContains(t, groupIDs(read(u.ID)), groups[2], "match the dispatcher's strings.TrimSpace without fetching secrets")
	}
	exec(`UPDATE accounts SET extra=jsonb_build_object('quota_limit',1,'quota_used',1) WHERE id=$1`, accounts[0])
	require.NotContains(t, groupIDs(read(u.ID)), groups[0])
	exec(`UPDATE accounts SET credentials=credentials-'api_key' WHERE id=$1`, accounts[2])
	require.NotContains(t, groupIDs(read(u.ID)), groups[2])
	exec(`DELETE FROM account_groups WHERE account_id=$1`, accounts[1])
	require.Equal(t, []int64{wan}, groupIDs(read(u.ID)))
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM video_studio_jobs WHERE user_id IN ($1,$2)`, u.ID, other.ID).Scan(&count))
	require.Zero(t, count)
}

func groupIDs(rows []service.VideoStudioModel) []int64 {
	var ids []int64
	for _, r := range rows {
		ids = append(ids, r.GroupID)
	}
	slices.Sort(ids)
	return ids
}

// On an upgrade the warm table must already exist before the new binary or
// its first visitor touches the directory. The older binary can keep writing.
func TestVideoCatalogueMigrationBackfillsExistingPrices(t *testing.T) {
	ctx := t.Context()
	db := testEmptyDatabase(t)
	before := fstest.MapFS{}
	files, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	for _, name := range files {
		if name < "303_" {
			body, e := migrations.FS.ReadFile(name)
			require.NoError(t, e)
			before[name] = &fstest.MapFile{Data: body}
		}
	}
	require.NoError(t, applyMigrationsFS(ctx, db, before))
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO groups(name,platform,allow_image_generation,models_list_config,video_price_720p) VALUES ('legacy-price-fixture','openai',true,'{"enabled":true,"models":["muse-video"]}',0.1) RETURNING id`).Scan(&id))
	_, err = db.ExecContext(ctx, `INSERT INTO groups(name,platform,allow_image_generation,models_list_config) VALUES ('not-a-video-wallet','openai',true,'{"enabled":true,"models":["unrelated"]}')`)
	require.NoError(t, err)
	require.NoError(t, ApplyMigrations(ctx, db))
	var rev, same int64
	var price float64
	read := func(r *int64) {
		t.Helper()
		require.NoError(t, db.QueryRowContext(ctx, `SELECT revision,(card->>'video_price_720p')::numeric FROM video_studio_price_directory WHERE group_id=$1`, id).Scan(r, &price))
	}
	read(&rev)
	require.Equal(t, .1, price)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM video_studio_price_directory`).Scan(&count))
	require.Equal(t, 1, count)
	_, err = db.ExecContext(ctx, `UPDATE groups SET video_price_720p=video_price_720p WHERE id=$1`, id)
	require.NoError(t, err)
	read(&same)
	require.Equal(t, rev, same)
	_, err = db.ExecContext(ctx, `UPDATE groups SET video_price_720p=0.2 WHERE id=$1`, id)
	require.NoError(t, err)
	read(&same)
	require.Greater(t, same, rev)
	require.Equal(t, .2, price)
}
