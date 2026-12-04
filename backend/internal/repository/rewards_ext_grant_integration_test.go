//go:build integration

package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type pgRewardsNonce struct{ redis *redis.Client }

type pgRewardsCaptcha func(secret, token, ip string) bool

func (v pgRewardsCaptcha) VerifyToken(_ context.Context, secret, token, ip string) (*service.TurnstileVerifyResponse, error) {
	return &service.TurnstileVerifyResponse{Success: v(secret, token, ip)}, nil
}

func (n pgRewardsNonce) Claim(ctx context.Context, caller, nonce string, ttl time.Duration) (bool, error) {
	return n.redis.SetNX(ctx, "ext-test-nonce:"+caller+":"+nonce, 1, ttl).Result()
}

func TestInternalExtRewardsGrantPostgres(t *testing.T) {
	const caller = "sub2-ext"
	const scope = "internal:bonus_grant:" + caller
	const secret = "integration-only-key-not-used-by-any-deployed-service"
	ctx := t.Context()
	rdb := testRedis(t)
	client := testEntClient(t)
	user := func() *service.User {
		return mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.test", PasswordHash: "hash", Balance: 2})
	}
	u := user()
	cache := NewBillingCache(rdb).(*billingCache)
	balances := service.NewBillingCacheService(cache, NewUserRepository(client, integrationDB), nil, nil, nil, nil, &config.Config{}, nil)
	t.Cleanup(balances.Stop)
	repo := NewIdempotencyRepository(client, integrationDB)
	idem := service.DefaultIdempotencyConfig()
	idem.MaxStoredResponseLen = 128 // the fenced endpoint keeps its exact bounded response
	settingsRepo := NewSettingRepository(client)
	settings := service.NewSettingService(settingsRepo, &config.Config{})
	turnstile := service.NewTurnstileService(settings, pgRewardsCaptcha(func(key, token, ip string) bool {
		return key == "test-captcha-private" && token == "from-browser" && ip == "203.0.113.20"
	}))
	authService := service.NewAuthService(client, nil, nil, nil, &config.Config{}, settings, nil, turnstile, nil, nil, nil, nil, nil)
	s, err := service.ProvideRewardsService(integrationDB, rdb, nil, authService, settings, balances, nil, nil, service.NewIdempotencyCoordinator(repo, idem), nil, nil)
	require.NoError(t, err)
	t.Cleanup(s.Stop)
	enabled := true
	cfg := &config.Config{InternalAPI: config.InternalAPIConfig{Enabled: true, AllowedCIDRs: []string{"127.0.0.0/8"}, MaxTimestampSkewSec: 60, NonceTTLSec: 120,
		Services: map[string]config.InternalServiceCredential{caller: {Enabled: &enabled, Secret: secret, Scopes: []string{middleware.InternalRewardsScope}}}}}
	auth := middleware.NewInternalHMAC(cfg.InternalAPI, cfg.InternalAPI, pgRewardsNonce{rdb})
	router := gin.New()
	routes.RegisterForkRootRoutes(routes.RootScope{Engine: router, V1: router.Group("/api/v1"), Cfg: cfg,
		Handlers: &handler.Handlers{Rewards: handler.NewRewardsHandler(s)}, InternalDeps: &routes.ForkInternalServerDeps{HMAC: auth}})
	request := func(method, path, idemKey string, body []byte, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.RemoteAddr = "127.0.0.1:50123"
		if idemKey != "" {
			r.Header.Set("Idempotency-Key", idemKey)
		}
		if signed {
			if err := internalrequest.Sign(r, body, caller, secret, "", time.Now()); err != nil {
				panic(err)
			}
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	post := func(key string, r service.ExtBonusGrantRequest) *httptest.ResponseRecorder {
		body, err := json.Marshal(r)
		if err != nil {
			panic(err)
		}
		return request("POST", service.ExtBonusGrantPath, key, body, true)
	}
	errorCode := func(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		require.Equal(t, status, w.Code, w.Body.String())
		var body struct {
			Error struct{ Code, Message string }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, code, body.Error.Code)
		require.NotEmpty(t, body.Error.Message)
	}
	decode := func(t *testing.T, w *httptest.ResponseRecorder) service.ExtBonusGrantResponse {
		t.Helper()
		require.Equal(t, 200, w.Code, w.Body.String())
		var out service.ExtBonusGrantResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	expiry := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Microsecond)
	item := func(key, ref, bucket string, amount float64) service.ExtBonusGrantItem {
		return service.ExtBonusGrantItem{ItemKey: key, SourceType: "lottery", SourceRef: ref, Amount: amount, BucketKey: bucket, ExpiresAt: expiry, Description: "rewards test"}
	}
	key := fmt.Sprintf("checkin:%d:2026-12-05", u.ID)
	clip := service.ExtBonusGrantRequest{UserID: u.ID, CapPolicy: "clip", MaxBalance: 1,
		Items: []service.ExtBonusGrantItem{item("first", "ordered-1", "2026-W49", .8), item("second", "ordered-2", "2026-W49", .6), item("zero", "ordered-3", "2026-W49", .3)}}
	t.Run("envelope-before-and-after-authentication", func(t *testing.T) {
		errorCode(t, request("POST", service.ExtBonusGrantPath, key, []byte(`{}`), false), 401, "INTERNAL_AUTH_FAILED")
		errorCode(t, request("POST", service.ExtBonusGrantPath, key, []byte(`{"unexpected":1}`), true), 400, "INVALID_REQUEST")
		errorCode(t, request("POST", service.ExtBonusGrantPath, key, []byte(`{}`+strings.Repeat(" ", 33<<10)), true), 413, "PAYLOAD_TOO_LARGE")
		errorCode(t, post("bad key", clip), 400, "IDEMPOTENCY_KEY_INVALID")
	})
	t.Run("ordered-clip-fenced-replay-and-cache", func(t *testing.T) {
		require.NoError(t, cache.SetUserBalance(ctx, u.ID, 2))
		fence, err := cache.CaptureBalanceCacheFence(ctx, u.ID)
		require.NoError(t, err)
		out := decode(t, post(key, clip))
		require.Equal(t, 1.0, out.ActiveTotal)
		require.Zero(t, out.ReservedTotal)
		require.Len(t, out.Items, 3)
		require.Equal(t, []float64{.8, .2, 0}, []float64{out.Items[0].Granted, out.Items[1].Granted, out.Items[2].Granted})
		require.False(t, out.Items[0].Clipped)
		require.True(t, out.Items[1].Clipped)
		require.True(t, out.Items[2].Clipped)
		require.Equal(t, "2026-W49", out.Items[2].BucketKey)
		require.Equal(t, expiry, out.Items[2].ExpiresAt)
		require.Equal(t, expiry, out.CurrentBucketExpiresAt)
		require.Equal(t, out, decode(t, post(key, clip)))
		requireRewardBalance(t, u.ID, 2, 1)
		store, err := repo.GetByScopeAndKeyHash(ctx, scope, service.HashIdempotencyKey(key))
		require.NoError(t, err)
		require.Equal(t, service.IdempotencyStatusSucceeded, store.Status)
		require.WithinDuration(t, time.Now().Add(168*time.Hour), store.ExpiresAt, time.Minute)
		written, err := cache.SetUserBalanceIfFence(ctx, u.ID, 2, fence)
		require.NoError(t, err)
		require.False(t, written)
		credits := request("GET", fmt.Sprintf("/internal/v1/wallet/bonus-credits/user/%d?page=1&page_size=1&event_type=grant", u.ID), "", nil, true)
		require.Equal(t, 200, credits.Code, credits.Body.String())
		require.Contains(t, credits.Body.String(), `"ledger_total":2`)
		require.Contains(t, credits.Body.String(), `"notes":"rewards test"`)
		require.NotContains(t, credits.Body.String(), "sub2-ext-grant-v1")
		lookup := request("POST", "/internal/v1/users/lookup", "", []byte(fmt.Sprintf(`{"user_ids":[%d,9000000000]}`, u.ID)), true)
		require.Equal(t, 200, lookup.Code, lookup.Body.String())
		require.Contains(t, lookup.Body.String(), u.Email)
		require.NotContains(t, lookup.Body.String(), "9000000000")
		changed := clip
		changed.MaxBalance = 2
		errorCode(t, post(key, changed), 409, "IDEMPOTENCY_KEY_CONFLICT")
	})
	t.Run("reject-atomically-and-closed-even-with-zero-headroom", func(t *testing.T) {
		v := user()
		r := service.ExtBonusGrantRequest{UserID: v.ID, CapPolicy: "reject", MaxBalance: 1,
			Items: []service.ExtBonusGrantItem{item("first", "reject-1", "2026-W49", .8), item("second", "reject-2", "2026-W49", .6)}}
		errorCode(t, post(key+":reject", r), 409, "BONUS_BALANCE_CAP_REACHED")
		errorCode(t, post(key+":reject", r), 409, "IDEMPOTENCY_RETRY_BACKOFF")
		requireRewardBalance(t, v.ID, 2, 0)
		var rows int
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM bonus_credit_ledger WHERE user_id=$1`, v.ID).Scan(&rows))
		require.Zero(t, rows)
		r.CapPolicy, r.MaxBalance = "clip", 0
		r.Items = r.Items[:1]
		r.Items[0].ExpiresAt = time.Now().Add(-time.Hour)
		errorCode(t, post(key+":closed", r), 409, "BUCKET_CLOSED")
	})
	t.Run("live-processing-claim", func(t *testing.T) {
		claimKey := key + ":processing"
		fingerprint, err := service.BuildIdempotencyFingerprint("POST", service.ExtBonusGrantPath, caller, clip)
		require.NoError(t, err)
		lease := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
		owned, err := repo.CreateProcessing(ctx, &service.IdempotencyRecord{Scope: scope, IdempotencyKeyHash: service.HashIdempotencyKey(claimKey),
			RequestFingerprint: fingerprint, Status: service.IdempotencyStatusProcessing, LockedUntil: &lease, ExpiresAt: lease.Add(168 * time.Hour)})
		require.NoError(t, err)
		require.True(t, owned)
		w := post(claimKey, clip)
		errorCode(t, w, 409, "IDEMPOTENCY_IN_PROGRESS")
		require.NotEmpty(t, w.Header().Get("Retry-After"))
	})
	t.Run("lost-finalizer-claim-rolls-back-bucket-and-ledger", func(t *testing.T) {
		v := user()
		claimKey := fmt.Sprintf("lottery:%d:stolen", v.ID)
		_, err := integrationDB.ExecContext(ctx, fmt.Sprintf(`CREATE FUNCTION test_ext_grant_steal_claim() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN IF NEW.source_ref='stolen' THEN UPDATE idempotency_records SET locked_until=locked_until+INTERVAL '10 seconds'
 WHERE scope='internal:bonus_grant:sub2-ext' AND idempotency_key_hash='%s'; END IF; RETURN NEW; END $$;
 CREATE TRIGGER test_ext_grant_steal_claim AFTER INSERT ON bonus_credit_ledger FOR EACH ROW EXECUTE FUNCTION test_ext_grant_steal_claim()`, service.HashIdempotencyKey(claimKey)))
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = integrationDB.Exec(`DROP TRIGGER test_ext_grant_steal_claim ON bonus_credit_ledger; DROP FUNCTION test_ext_grant_steal_claim()`)
		})
		r := service.ExtBonusGrantRequest{UserID: v.ID, CapPolicy: "clip", MaxBalance: 1,
			Items: []service.ExtBonusGrantItem{item("success", "stolen", "2026-W49", .8)}}
		errorCode(t, post(claimKey, r), 409, "IDEMPOTENCY_IN_PROGRESS")
		requireRewardBalance(t, v.ID, 2, 0)
		var buckets, ledger int
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM bonus_balance_buckets WHERE user_id=$1),(SELECT count(*) FROM bonus_credit_ledger WHERE user_id=$1)`, v.ID).Scan(&buckets, &ledger))
		require.Zero(t, buckets)
		require.Zero(t, ledger)
	})
	t.Run("captcha-passes-explicit-client-ip", func(t *testing.T) {
		require.NoError(t, settingsRepo.SetMultiple(ctx, map[string]string{service.SettingKeyTurnstileEnabled: "true", service.SettingKeyTurnstileSecretKey: "test-captcha-private", service.SettingKeyTurnstileSiteKey: "public-test-id"}))
		t.Cleanup(func() {
			_ = settingsRepo.SetMultiple(context.Background(), map[string]string{service.SettingKeyTurnstileEnabled: "false", service.SettingKeyTurnstileSecretKey: "", service.SettingKeyTurnstileSiteKey: ""})
		})
		w := request("GET", "/internal/v1/auth/captcha-status", "", nil, true)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"site_key":"public-test-id"`)
		require.Contains(t, w.Body.String(), `"configured":true`)
		require.NotContains(t, w.Body.String(), "test-captcha-private")
		w = request("POST", "/internal/v1/auth/verify-captcha", "", []byte(`{"token":"from-browser","client_ip":"203.0.113.20"}`), true)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.JSONEq(t, `{"verified":true}`, w.Body.String())
		errorCode(t, request("POST", "/internal/v1/auth/verify-captcha", "", []byte(`{"token":"from-browser","client_ip":"not-an-ip"}`), true), 400, "INVALID_REWARD_REQUEST")
	})
	t.Run("policy-sync-shared-state-and-ledger-only-cleanup", func(t *testing.T) {
		var cards service.CardConfig
		var raw []byte
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT config_json->'cards' FROM reward_system_configs WHERE id=1`).Scan(&raw))
		require.NoError(t, json.Unmarshal(raw, &cards))
		policy := service.ExtRewardsPolicy{Revision: 81, UpdatedAt: time.Now().UTC().Truncate(time.Microsecond), Timezone: "America/Los_Angeles", LedgerRetentionDays: 7, Cards: &cards}
		put := func(p service.ExtRewardsPolicy) *httptest.ResponseRecorder {
			raw, err := json.Marshal(p)
			require.NoError(t, err)
			return request("PUT", "/internal/v1/rewards/policy-sync", "", raw, true)
		}
		t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM settings WHERE key='ext_rewards_policy_snapshot'`) })
		w := put(policy)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NotNil(t, s.ExtMetricsSnapshot().PolicySnapshotAgeSeconds)
		policy.UpdatedAt = policy.UpdatedAt.Add(time.Minute)
		w = put(policy)
		require.Equal(t, 200, w.Code, w.Body.String())
		conflict := policy
		conflict.Timezone = "UTC"
		errorCode(t, put(conflict), 409, "POLICY_REVISION_CONFLICT")
		conflict.Revision = 80
		errorCode(t, put(conflict), 409, "POLICY_REVISION_CONFLICT")
		conflict.Revision, conflict.Timezone = 82, "Invalid/Timezone"
		errorCode(t, put(conflict), 400, "INVALID_REWARD_REQUEST")
		v := user()
		var bucketID int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO bonus_balance_buckets(user_id,bucket_key,expires_at,granted_amount,expired_amount,remaining_amount,status) VALUES($1,'2026-W40',NOW()-INTERVAL '7 days',.5,.5,0,'expired') RETURNING id`, v.ID).Scan(&bucketID))
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO bonus_credit_ledger(user_id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,created_at) VALUES($1,$2,'2026-W40','grant','lottery','cleanup',.5,NOW()-INTERVAL '7 days',NOW()-INTERVAL '8 days')`, v.ID, bucketID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `INSERT INTO reward_activity_logs(user_id,activity_type,activity_date,created_at) VALUES($1,'lottery_draw',CURRENT_DATE-50,NOW()-INTERVAL '50 days')`, v.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `INSERT INTO user_card_drop_events(user_id,card_id,source,is_new,is_holo,is_new_holo,is_duplicate,idempotency_key,created_at) SELECT $1,card_id,'api_usage',true,false,false,false,'prune-test',NOW()-INTERVAL '50 days' FROM reward_card_catalog ORDER BY card_id LIMIT 1`, v.ID)
		require.NoError(t, err)
		serviceForState := func(state string) *service.RewardsService {
			cfg := &config.Config{ExtBridge: config.ExtBridgeConfig{Enabled: true, Modules: map[string]config.ExtBridgeModuleConfig{"rewards": {State: state}}, TargetBaseURL: "http://127.0.0.1:1"}}
			svc, err := service.ProvideRewardsService(integrationDB, rdb, nil, nil, nil, nil, nil, cfg, nil, nil, nil)
			require.NoError(t, err)
			t.Cleanup(svc.Stop)
			return svc
		}
		frozen := serviceForState("frozen")
		count, err := frozen.PruneExpiredHistory(ctx)
		require.NoError(t, err)
		require.Zero(t, count)
		var ledger, activity, drops int
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM bonus_credit_ledger WHERE user_id=$1`, v.ID).Scan(&ledger))
		require.Equal(t, 1, ledger)
		ext := serviceForState("ext")
		require.Eventually(t, func() bool { return ext.ExtMetricsSnapshot().PolicySnapshotAgeSeconds != nil }, time.Second, time.Millisecond)
		_, err = ext.PruneExpiredHistory(ctx)
		require.NoError(t, err)
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM bonus_credit_ledger WHERE user_id=$1),(SELECT count(*) FROM reward_activity_logs WHERE user_id=$1),(SELECT count(*) FROM user_card_drop_events WHERE user_id=$1)`, v.ID).Scan(&ledger, &activity, &drops))
		require.Zero(t, ledger)
		require.Equal(t, 1, activity)
		require.Equal(t, 1, drops)
	})
	t.Run("expired-claim-with-existing-ledger", func(t *testing.T) {
		// Physically remove the expired coordinator receipt, including for a
		// retry whose new cap would prevent reaching an INSERT at all.
		for _, change := range []bool{false, true} {
			_, err := integrationDB.ExecContext(ctx, `UPDATE idempotency_records SET expires_at=NOW()-INTERVAL '1 second' WHERE scope=$1 AND idempotency_key_hash=$2`, scope, service.HashIdempotencyKey(key))
			require.NoError(t, err)
			_, err = integrationDB.ExecContext(ctx, `DELETE FROM idempotency_records WHERE scope=$1 AND idempotency_key_hash=$2 AND expires_at<NOW()`, scope, service.HashIdempotencyKey(key))
			require.NoError(t, err)
			r := clip
			if change {
				r.MaxBalance = 2
				errorCode(t, post(key, r), 409, "IDEMPOTENCY_KEY_CONFLICT")
			} else {
				out := decode(t, post(key, r))
				require.Equal(t, []float64{.8, .2, 0}, []float64{out.Items[0].Granted, out.Items[1].Granted, out.Items[2].Granted})
			}
		}
		requireRewardBalance(t, u.ID, 2, 1)
		require.EqualValues(t, 2, s.ExtMetricsSnapshot().IdempotencyConflictsTotal[scope])
	})
	t.Run("actual-23505-after-precheck-rolls-back-and-replays-or-conflicts", func(t *testing.T) {
		_, err := integrationDB.ExecContext(ctx, `CREATE FUNCTION test_ext_grant_pause() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN IF NEW.notes='fixture-collision' THEN PERFORM pg_advisory_xact_lock(9470812); END IF; RETURN NEW; END $$;
 CREATE TRIGGER test_ext_grant_pause BEFORE INSERT ON bonus_credit_ledger FOR EACH ROW EXECUTE FUNCTION test_ext_grant_pause()`)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = integrationDB.Exec(`DROP TRIGGER test_ext_grant_pause ON bonus_credit_ledger; DROP FUNCTION test_ext_grant_pause()`)
		})
		for _, consistent := range []bool{true, false} {
			v := user()
			var bucketID int64
			err := integrationDB.QueryRowContext(ctx, `INSERT INTO bonus_balance_buckets(user_id,bucket_key,expires_at,granted_amount,remaining_amount) VALUES($1,'2026-W49',$2,.5,.5) RETURNING id`, v.ID, expiry).Scan(&bucketID)
			require.NoError(t, err)
			a := item("race", "race-ref", "2026-W49", .5)
			a.Description = "fixture-collision"
			r := service.ExtBonusGrantRequest{UserID: v.ID, CapPolicy: "clip", MaxBalance: 2, Items: []service.ExtBonusGrantItem{a}}
			fingerprint, err := service.BuildIdempotencyFingerprint("POST", service.ExtBonusGrantPath, caller, r)
			require.NoError(t, err)
			lock, err := integrationDB.BeginTx(ctx, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = lock.Rollback() })
			_, err = lock.ExecContext(ctx, `SELECT pg_advisory_xact_lock(9470812)`)
			require.NoError(t, err)
			response := make(chan *httptest.ResponseRecorder, 1)
			go func() { response <- post(fmt.Sprintf("lottery:%d:race", v.ID), r) }()
			require.Eventually(t, func() bool {
				var blocked bool
				return integrationDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND NOT granted AND objid=9470812)`).Scan(&blocked) == nil && blocked
			}, 2*time.Second, 15*time.Millisecond)
			receipt := "sub2-ext-grant-v1:" + fingerprint + ":0001:0.5\nfixture"
			if !consistent {
				receipt = "legacy conflicting record"
			}
			// The fixture deliberately bypasses the other writer's wallet lock.
			// Disable FK trigger locking only on the injector; the bucket/user
			// already exist, and the competing grant still uses normal triggers.
			_, err = lock.ExecContext(ctx, `SET LOCAL session_replication_role = replica`)
			require.NoError(t, err)
			_, err = lock.ExecContext(ctx, `INSERT INTO bonus_credit_ledger (user_id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,notes)
 VALUES ($1,$2,'2026-W49','grant','lottery','race-ref',.5,$3,$4)`, v.ID, bucketID, expiry, receipt)
			require.NoError(t, err)
			require.NoError(t, lock.Commit())
			w := <-response
			if consistent {
				out := decode(t, w)
				require.Equal(t, .5, out.Items[0].Granted)
				require.Equal(t, .5, out.ActiveTotal)
			} else {
				errorCode(t, w, 409, "IDEMPOTENCY_KEY_CONFLICT")
			}
			var remaining float64
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT remaining_amount FROM bonus_balance_buckets WHERE id=$1`, bucketID).Scan(&remaining))
			require.Equal(t, .5, remaining)
		}
	})
}
