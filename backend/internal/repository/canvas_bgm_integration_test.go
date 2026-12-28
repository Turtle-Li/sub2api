//go:build integration

package repository

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCanvasBGMExpiredSpareIsUnavailableAndWorkerDeletesBlob(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	user := mustCreateUser(t, testEntClient(t), &service.User{Balance: 1})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id=$1`, user.ID)
	cleanupCommittedFixture(t, `DELETE FROM canvas_audio_assets WHERE user_id=$1`, user.ID)
	cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_jobs WHERE user_id=$1`, user.ID)
	store := &canvasAudioAssetRepository{db: db}
	blobs := NewCanvasAudioBlobStore(nil, "", t.TempDir())
	tag := "expiry-" + uuid.NewString()
	insert := func(age, status string) (string, string) {
		t.Helper()
		id := uuid.NewString()
		key := "test/" + id + ".mp3"
		cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_spare_pool WHERE id=$1`, id)
		cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_spare_blob_deletes WHERE id=$1`, id)
		_, e := db.ExecContext(ctx, `INSERT INTO canvas_bgm_spare_pool(id,preset_tag,model,provider_id,title,storage_key,status,created_at)
		 VALUES ($1,$2,'suno-v6','kie_suno','expiry fixture',$3,$4, NOW() - CAST($5 AS INTERVAL))`, id, tag, key, status, age)
		require.NoError(t, e)
		require.NoError(t, blobs.Put(ctx, key, "audio/mpeg", []byte("fixture")))
		return id, key
	}
	expiredID, expiredKey := insert("31 days", "available")
	claimedID, claimedKey := insert("35 days", "claimed")
	tags, err := store.BGMSpareTags(ctx, "suno-v6")
	require.NoError(t, err)
	require.False(t, tags[tag], "expired inventory not shown before the worker runs")
	reqID := uuid.NewString()
	now := time.Now().UTC()
	asset := &service.CanvasAudioAsset{ID: uuid.NewString(), UserID: user.ID, Kind: service.CanvasAudioKindBGM, Source: service.CanvasAudioSourceAIBGMGenerated, Title: "expiry fixture", Model: "suno-v6", MimeType: "audio/mpeg", Status: service.CanvasAudioStatusProcessing, BillingRequestID: &reqID, CreatedAt: now, UpdatedAt: now, Metadata: &service.CanvasAudioMetadata{PresetTag: tag, BGMMode: service.BGMModePresetPool, ProviderID: "kie_suno"}}
	got, dispatch, err := store.ReserveBGM(ctx, asset, service.BGMReservation{RequestHash: "expire-test", GroupID: 1, Currency: "USD", FullCost: .06, PoolCost: .06})
	require.NoError(t, err)
	require.True(t, dispatch, "expired inventory cannot fulfill a new request")
	require.False(t, got.Metadata.FromSparePool)
	got.Status = service.CanvasAudioStatusFailed
	_, err = store.FinishBGM(ctx, got, nil, nil, "")
	require.NoError(t, err)
	freshID, freshKey := insert("29 days", "available")

	svc := service.ProvideAudioStudioService(store, blobs, nil, nil, nil, nil, nil, nil, nil, nil)
	defer func() { require.NoError(t, svc.StopBGMWorker(ctx)) }()
	require.Eventually(t, func() bool {
		var count int
		e := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM canvas_bgm_spare_pool WHERE id=$1) +
		 (SELECT COUNT(*) FROM canvas_bgm_spare_blob_deletes WHERE id=$1)`, expiredID).Scan(&count)
		if e != nil || count != 0 {
			return false
		}
		r, _, _, e := blobs.Open(ctx, expiredKey)
		if r != nil {
			_ = r.Close()
		}
		return os.IsNotExist(e)
	}, 5*time.Second, 50*time.Millisecond, "worker deletes expired rows and blobs and acknowledges the cleanup")
	for id, key := range map[string]string{claimedID: claimedKey, freshID: freshKey} {
		var count int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM canvas_bgm_spare_pool WHERE id=$1`, id).Scan(&count))
		require.Equal(t, 1, count)
		r, _, _, e := blobs.Open(ctx, key)
		require.NoError(t, e)
		require.NoError(t, r.Close())
	}
}

func TestCanvasBGMPostgresClaimAndSettle(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	db := integrationDB
	repo := &canvasAudioAssetRepository{db: db}
	account := mustCreateAccount(t, client, &service.Account{Name: "BGM fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 1, Extra: map[string]any{"bgm_provider": "kie_suno"}})
	cleanupCommittedFixture(t, `DELETE FROM accounts WHERE id=$1`, account.ID)
	u1 := mustCreateUser(t, client, &service.User{Balance: 1})
	u2 := mustCreateUser(t, client, &service.User{Balance: 1})
	for _, u := range []*service.User{u1, u2} {
		cleanupCommittedFixture(t, `DELETE FROM users WHERE id=$1`, u.ID)
		cleanupCommittedFixture(t, `DELETE FROM canvas_audio_assets WHERE user_id=$1`, u.ID)
		cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_jobs WHERE user_id=$1`, u.ID)
	}
	enableCommittedWalletHolds(t, u1.ID, u2.ID)
	assertComponent := func(asset *service.CanvasAudioAsset, want string) {
		t.Helper()
		assertCommittedWalletHold(t, asset.UserID, "canvas_bgm", "bgm:"+asset.ID, want)
	}
	tag := "test-" + uuid.NewString()
	cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_spare_pool WHERE preset_tag=$1`, tag)
	a := func(user int64, mode string) *service.CanvasAudioAsset {
		id, req := uuid.NewString(), uuid.NewString()
		now := time.Now().UTC()
		return &service.CanvasAudioAsset{ID: id, UserID: user, Kind: service.CanvasAudioKindBGM, Source: service.CanvasAudioSourceAIBGMGenerated, Title: "test", Model: "suno-v6", MimeType: "audio/mpeg", Status: service.CanvasAudioStatusProcessing, BillingRequestID: &req, CreatedAt: now, UpdatedAt: now, Metadata: &service.CanvasAudioMetadata{PresetTag: tag, BGMMode: mode, ProviderID: "kie_suno"}}
	}
	spec := service.BGMReservation{RequestHash: "fixture", GroupID: 1, FullCost: .06, PoolCost: .06, Currency: "USD"}
	balance := func(u int64, wantBalance, wantHold float64) {
		var b, f float64
		require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, u).Scan(&b, &f))
		require.InDelta(t, wantBalance, b, 1e-8)
		require.InDelta(t, wantHold, f, 1e-8)
	}
	first := a(u1.ID, service.BGMModePresetPool)
	confirmed, send, e := repo.ReserveBGM(ctx, first, spec)
	require.NoError(t, e)
	require.True(t, send)
	require.Equal(t, first.ID, confirmed.ID)
	balance(u1.ID, .94, .06)
	assertComponent(first, "held")
	reused, send, e := repo.ReserveBGM(ctx, first, spec)
	require.NoError(t, e)
	require.False(t, send)
	require.Equal(t, first.ID, reused.ID)
	_, e = repo.FindBGMRequest(ctx, u1.ID, *first.BillingRequestID, "changed")
	require.ErrorIs(t, e, service.ErrBGMIdempotencyConflict)
	ok, e := repo.TryBGMAccount(ctx, first.ID, account.ID, 1)
	require.NoError(t, e)
	require.True(t, ok)
	first.Metadata.UpstreamTask = "fixture-task"
	require.NoError(t, repo.SetBGMSubmitted(ctx, first, "fixture-task", false))
	op := uuid.NewString()
	lock, e := repo.AcquireBGMPoll(ctx, first.ID, op)
	require.NoError(t, e)
	require.NotNil(t, lock)
	lock, e = repo.AcquireBGMPoll(ctx, first.ID, uuid.NewString())
	require.NoError(t, e)
	require.Nil(t, lock)
	spare := &service.BGMSpare{ID: uuid.NewString(), PresetTag: tag, Model: first.Model, ProviderID: "kie_suno", Title: "spare", StorageKey: "test/" + uuid.NewString(), MimeType: "audio/mpeg", ByteSize: 100, DurationMS: 10000, ClimaxMS: 6500, EnergyCurve: make([]float64, 96)}
	first.Status = service.CanvasAudioStatusCompleted
	first.StorageKey = "test/" + uuid.NewString()
	ok, e = repo.FinishBGM(ctx, first, nil, spare, op)
	require.NoError(t, e)
	require.True(t, ok)
	ok, e = repo.FinishBGM(ctx, first, nil, spare, op)
	require.NoError(t, e)
	require.False(t, ok)
	balance(u1.ID, .94, 0)
	assertComponent(first, "captured")
	type outcome struct {
		asset *service.CanvasAudioAsset
		send  bool
		err   error
	}
	requests := []*service.CanvasAudioAsset{a(u1.ID, service.BGMModePresetPool), a(u2.ID, service.BGMModePresetPool)}
	replies := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, request := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			asset, send, e := repo.ReserveBGM(ctx, request, spec)
			replies <- outcome{asset, send, e}
		}()
	}
	wg.Wait()
	close(replies)
	var hit, miss *service.CanvasAudioAsset
	for r := range replies {
		require.NoError(t, r.err)
		if r.send {
			miss = r.asset
		} else {
			hit = r.asset
		}
	}
	require.NotNil(t, hit)
	require.NotNil(t, miss)
	require.True(t, hit.Metadata.FromSparePool)
	require.Equal(t, spare.StorageKey, hit.StorageKey)
	require.Equal(t, spare.ClimaxMS, hit.Metadata.ClimaxMS)
	before := func(id int64) float64 {
		if id == u1.ID {
			return .94
		}
		return 1
	}
	balance(hit.UserID, before(hit.UserID)-.06, 0)
	balance(miss.UserID, before(miss.UserID)-.06, .06)
	assertComponent(hit, "")
	assertComponent(miss, "held")
	miss.Status = service.CanvasAudioStatusFailed
	ok, e = repo.FinishBGM(ctx, miss, nil, nil, "")
	require.NoError(t, e)
	require.True(t, ok)
	balance(miss.UserID, before(miss.UserID), 0)
	assertComponent(miss, "released")
	_, e = db.ExecContext(ctx, `SELECT 1 FROM canvas_bgm_spare_pool WHERE id=$1 AND status='claimed' AND claimed_by_user_id=$2`, spare.ID, hit.UserID)
	require.NoError(t, e)

	dual := a(u2.ID, service.BGMModeCustomDual)
	dual.Metadata.BatchID = uuid.NewString()
	dual.Metadata.TakeLabel = "A"
	_, send, e = repo.ReserveBGM(ctx, dual, spec)
	require.NoError(t, e)
	require.True(t, send)
	acquired, e := repo.TryBGMAccount(ctx, dual.ID, account.ID, 1)
	require.NoError(t, e)
	require.True(t, acquired)
	concurrent := a(u1.ID, service.BGMModeCustomDual)
	_, _, e = repo.ReserveBGM(ctx, concurrent, spec)
	require.NoError(t, e)
	acquired, e = repo.TryBGMAccount(ctx, concurrent.ID, account.ID, 1)
	require.NoError(t, e)
	require.False(t, acquired, "running job owns the slot")
	concurrent.Status = service.CanvasAudioStatusFailed
	_, e = repo.FinishBGM(ctx, concurrent, nil, nil, "")
	require.NoError(t, e)
	dual.Metadata.UpstreamTask = "fixture-dual"
	require.NoError(t, repo.SetBGMSubmitted(ctx, dual, "fixture-dual", false))
	op = uuid.NewString()
	lock, e = repo.AcquireBGMPoll(ctx, dual.ID, op)
	require.NoError(t, e)
	require.NotNil(t, lock)
	dual.Status = service.CanvasAudioStatusCompleted
	dual.StorageKey = "test/" + uuid.NewString()
	b := *dual
	b.ID = uuid.NewString()
	b.BillingRequestID = nil
	b.Title += " · 版本 B"
	b.StorageKey = "test/" + uuid.NewString()
	meta := *dual.Metadata
	b.Metadata = &meta
	b.Metadata.TakeLabel = "B"
	b.Metadata.SiblingAssetID = dual.ID
	dual.Metadata.SiblingAssetID = b.ID
	ok, e = repo.FinishBGM(ctx, dual, nil, spare, op)
	require.ErrorIs(t, e, service.ErrAudioAssetInvalid)
	require.False(t, ok)
	ok, e = repo.FinishBGM(ctx, dual, &b, nil, op)
	require.NoError(t, e)
	require.True(t, ok)
	bRead, e := repo.GetByIDForUser(ctx, u2.ID, b.ID)
	require.NoError(t, e)
	require.Equal(t, dual.ID, bRead.Metadata.SiblingAssetID)
	other, e := repo.GetByIDForUser(ctx, u1.ID, b.ID)
	require.NoError(t, e)
	require.Nil(t, other)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM canvas_bgm_spare_pool WHERE preset_tag=$1`, tag).Scan(&count))
	require.Equal(t, 1, count)
	var total float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT SUM(actual_amount) FROM canvas_bgm_jobs WHERE user_id IN ($1,$2)`, u1.ID, u2.ID).Scan(&total))
	require.InDelta(t, .18, total, 1e-8, fmt.Sprintf("actual charges = %f", total))

	// An administrator may submit a differently cased UUID. Settlement must
	// use the stored business key so it cannot fall back to the legacy pool.
	admin := &userRepository{sql: db}
	for _, tc := range []struct{ action, state string }{
		{service.FrozenHoldActionReleaseToBalance, "released"},
		{service.FrozenHoldActionConfirmCaptured, "captured"},
	} {
		stuck := a(u1.ID, service.BGMModePresetPool)
		_, send, e = repo.ReserveBGM(ctx, stuck, spec)
		require.NoError(t, e)
		require.True(t, send)
		assertComponent(stuck, "held")
		_, e = db.ExecContext(ctx, `UPDATE canvas_bgm_jobs SET deadline_at=NOW()-INTERVAL '1 hour' WHERE asset_id=$1`, stuck.ID)
		require.NoError(t, e)
		res, e := admin.ReleaseUserFrozenHold(ctx, u1.ID, service.ReleaseFrozenHoldInput{
			Source: service.FrozenHoldSourceCanvasBGM, RecordID: strings.ToUpper(stuck.ID), Action: tc.action,
		})
		require.NoError(t, e)
		require.Equal(t, stuck.ID, res.RecordID)
		assertComponent(stuck, tc.state)
	}
}

func TestCanvasBGMCLIPoolQuoteAndReplay(t *testing.T) {
	ctx := t.Context()
	client, db := testEntClient(t), integrationDB
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 2, IsExclusive: true})
	user := mustCreateUser(t, client, &service.User{Balance: 1, AllowedGroups: []int64{group.ID}})
	account := mustCreateAccount(t, client, &service.Account{
		Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture", "base_url": "https://no-network.invalid"},
		Extra:       map[string]any{"bgm_provider": "kie_suno"},
	})
	cleanupCommittedFixture(t, `DELETE FROM groups WHERE id=$1`, group.ID)
	cleanupCommittedFixture(t, `DELETE FROM accounts WHERE id=$1`, account.ID)
	cleanupCommittedFixture(t, `DELETE FROM account_groups WHERE account_id=$1`, account.ID)
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id=$1`, user.ID)
	cleanupCommittedFixture(t, `DELETE FROM canvas_audio_assets WHERE user_id=$1`, user.ID)
	cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_jobs WHERE user_id=$1`, user.ID)
	_, err := db.ExecContext(ctx, `INSERT INTO account_groups(account_id,group_id) VALUES ($1,$2)`, account.ID, group.ID)
	require.NoError(t, err)
	spareID := uuid.NewString()
	cleanupCommittedFixture(t, `DELETE FROM canvas_bgm_spare_pool WHERE id=$1`, spareID)
	_, err = db.ExecContext(ctx, `INSERT INTO canvas_bgm_spare_pool(id,preset_tag,model,provider_id,title,storage_key,byte_size,duration_ms,climax_ms,energy_curve_json)
	 VALUES ($1,'ecommerce-promo','suno-v6.1','kie_suno','fixture',$2,100,6000,5000,(SELECT jsonb_agg(0) FROM generate_series(1,96)))`, spareID, "test/"+spareID)
	require.NoError(t, err)

	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.CreativeCanvasEnabled = true
	users := NewUserRepository(client, db)
	oa := service.NewCLIOAuthService(NewCLIOAuthRepository(db), users)
	token := issueM2Token(t, oa, user.ID, useraccess.AudioBGM)
	settings := service.NewSettingService(NewSettingRepository(client), cfg)
	store := NewCanvasAudioAssetRepository(db)
	svc := service.ProvideAudioStudioService(store, NewCanvasAudioBlobStore(nil, "", t.TempDir()), NewAccountRepository(client, db, nil), users, NewGroupRepository(client, db), nil, nil, service.NewBillingService(cfg, nil), nil, cfg)
	defer func() { require.NoError(t, svc.StopBGMWorker(ctx)) }()
	audio := handler.NewAudioStudioHandler(svc, nil, nil, nil, nil, nil, settings, cfg)
	cli := handler.NewCLIOAuthHandler(oa, nil, settings, cfg)
	r := gin.New()
	g := r.Group("/cli/v1/audio/bgm", middleware.CLIOAuthAuth(oa), middleware.RequireCLIScope(useraccess.AudioBGM))
	g.POST("/quote", cli.CLIBGM(audio, true))
	g.POST("", cli.CLIBGM(audio, false))

	const path = "/cli/v1/audio/bgm"
	const body = `{"preset_tag":"ecommerce-promo"}`
	_, err = svc.QuoteBGM(ctx, user.ID, service.BGMGenerationRequest{PresetTag: "ecommerce-promo", Instrumental: true})
	require.NoError(t, err)
	quote := m2Call(r, http.MethodPost, path+"/quote", token, "", body)
	require.Equal(t, http.StatusOK, quote.Code, quote.Body.String())
	require.True(t, gjson.Get(quote.Body.String(), "data.dry_run").Bool())
	require.True(t, gjson.Get(quote.Body.String(), "data.spare_pool_hit").Bool())
	require.InDelta(t, .216, gjson.Get(quote.Body.String(), "data.estimated_cost").Float(), 1e-8)
	require.InDelta(t, .216, gjson.Get(quote.Body.String(), "data.pool_miss_cost").Float(), 1e-8)
	require.Equal(t, "ecommerce-promo", gjson.Get(quote.Body.String(), "data.preset_tag").String())
	require.EqualValues(t, 1, gjson.Get(quote.Body.String(), "data.takes_count").Int())
	require.Equal(t, "permanent_balance_only", gjson.Get(quote.Body.String(), "data.funding_source").String())
	// Instrumental requests that classify to or tag an official preset reuse the spare pool.
	for _, pooled := range []string{
		`{"prompt":"为新品电商宣传写一首轻盈的纯音乐"}`,
		`{"preset_tag":"ecommerce-promo","mode":"preset_pool","mood":"retro"}`,
		`{"preset_tag":"ecommerce-promo","prompt":"heartbeats and bells"}`,
	} {
		q := m2Call(r, http.MethodPost, path+"/quote", token, "", pooled)
		require.Equal(t, http.StatusOK, q.Code, q.Body.String())
		require.Equal(t, service.BGMModePresetPool, gjson.Get(q.Body.String(), "data.mode").String())
		require.Equal(t, "ecommerce-promo", gjson.Get(q.Body.String(), "data.preset_tag").String())
		require.EqualValues(t, 1, gjson.Get(q.Body.String(), "data.takes_count").Int())
		require.True(t, gjson.Get(q.Body.String(), "data.spare_pool_hit").Bool())
		require.InDelta(t, .216, gjson.Get(q.Body.String(), "data.estimated_cost").Float(), 1e-8)
	}
	// Unmatched instrumentals, vocals, and explicit custom_dual stay private A/B dual takes.
	for _, custom := range []string{
		`{"prompt":"Ten dozen rubber ducks in odd meters"}`,
		`{"instrumental":false,"lyrics":"Verse","vocal_gender":"f"}`,
		`{"prompt":"Product showcase","mode":"custom_dual"}`,
	} {
		q := m2Call(r, http.MethodPost, path+"/quote", token, "", custom)
		require.Equal(t, http.StatusOK, q.Code, q.Body.String())
		require.Equal(t, service.BGMModeCustomDual, gjson.Get(q.Body.String(), "data.mode").String())
		require.EqualValues(t, 2, gjson.Get(q.Body.String(), "data.takes_count").Int())
		require.False(t, gjson.Get(q.Body.String(), "data.spare_pool_hit").Bool())
		require.InDelta(t, .216, gjson.Get(q.Body.String(), "data.estimated_cost").Float(), 1e-8)
	}
	var jobs int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM canvas_bgm_jobs WHERE user_id=$1`, user.ID).Scan(&jobs))
	require.Zero(t, jobs)

	missing := m2Call(r, http.MethodPost, path, token, "", body)
	require.Equal(t, http.StatusBadRequest, missing.Code)
	require.Contains(t, missing.Body.String(), "IDEMPOTENCY_KEY_REQUIRED")
	first := m2Call(r, http.MethodPost, path, token, "cli-bgm-pool-key", body)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, "completed", gjson.Get(first.Body.String(), "data.status").String())
	require.True(t, gjson.Get(first.Body.String(), "data.metadata.from_spare_pool").Bool())
	require.Equal(t, service.BGMModePresetPool, gjson.Get(first.Body.String(), "data.metadata.bgm_mode").String())
	require.NotEmpty(t, gjson.Get(first.Body.String(), "data.metadata.prompt").String())
	require.Equal(t, int64(5000), gjson.Get(first.Body.String(), "data.metadata.climax_ms").Int())
	replay := m2Call(r, http.MethodPost, path, token, "cli-bgm-pool-key", body)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	require.Equal(t, gjson.Get(first.Body.String(), "data.id").String(), gjson.Get(replay.Body.String(), "data.id").String())
	conflict := m2Call(r, http.MethodPost, path, token, "cli-bgm-pool-key", `{"preset_tag":"tech-launch"}`)
	require.Equal(t, http.StatusConflict, conflict.Code, conflict.Body.String())
	var balance, frozen float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, user.ID).Scan(&balance, &frozen))
	require.InDelta(t, .784, balance, 1e-8)
	require.Zero(t, frozen)
	missQuote := m2Call(r, http.MethodPost, path+"/quote", token, "", body)
	require.Equal(t, http.StatusOK, missQuote.Code, missQuote.Body.String())
	require.False(t, gjson.Get(missQuote.Body.String(), "data.spare_pool_hit").Bool())
	require.InDelta(t, .216, gjson.Get(missQuote.Body.String(), "data.estimated_cost").Float(), 1e-8)
	require.EqualValues(t, 1, gjson.Get(missQuote.Body.String(), "data.takes_count").Int())
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM canvas_bgm_jobs WHERE user_id=$1 AND account_id IS NULL`, user.ID).Scan(&jobs))
	require.Equal(t, 1, jobs)

	// Even a funded user cannot delegate generation without the BGM group.
	unauthorized := mustCreateUser(t, client, &service.User{Balance: 1})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id=$1`, unauthorized.ID)
	denied := m2Call(r, http.MethodPost, path+"/quote", issueM2Token(t, oa, unauthorized.ID, useraccess.AudioBGM), "", body)
	require.Equal(t, http.StatusNotImplemented, denied.Code, denied.Body.String())

	// Bonus money cannot fund a new generation. This check must fail before
	// the provider can see a submit (the test account has no live endpoint).
	_, err = db.ExecContext(ctx, `UPDATE users SET balance=0, bonus_balance=5 WHERE id=$1`, user.ID)
	require.NoError(t, err)
	unfunded := m2Call(r, http.MethodPost, path, token, "cli-bgm-no-cash-key", body)
	require.Equal(t, http.StatusPaymentRequired, unfunded.Code, unfunded.Body.String())
	var bonus float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,bonus_balance FROM users WHERE id=$1`, user.ID).Scan(&balance, &bonus))
	require.Zero(t, balance)
	require.EqualValues(t, 5, bonus)
}
