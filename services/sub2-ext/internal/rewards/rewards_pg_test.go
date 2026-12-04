package rewards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/Turtle-Li/sub2-ext/internal/metrics"
	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/outbox"
	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type fixtureCore struct {
	grant        func(context.Context, string, coreclient.BonusGrantRequest) (outbox.Result, error)
	lookup       func([]int64) ([]coreclient.RewardUser, error)
	policy       func(coreclient.RewardsPolicySync) error
	calls        atomic.Int32
	captchaCalls atomic.Int32
}

func (c *fixtureCore) GrantBonusCredits(ctx context.Context, key string, req coreclient.BonusGrantRequest) (outbox.Result, error) {
	c.calls.Add(1)
	if c.grant != nil {
		return c.grant(ctx, key, req)
	}
	return grantOK(req, -1, time.Time{}), nil
}
func (*fixtureCore) GetBonusCredits(_ context.Context, _ int64, page, size int, _ string) (coreclient.BonusCredits, error) {
	return coreclient.BonusCredits{ActiveBuckets: []coreclient.BonusBucket{}, LedgerItems: []json.RawMessage{}, Page: page, PageSize: size, RetentionDays: 30, TotalRemaining: 4}, nil
}
func (*fixtureCore) GetCaptchaStatus(context.Context) (coreclient.CaptchaStatus, error) {
	return coreclient.CaptchaStatus{Configured: true, ActiveProvider: "turnstile"}, nil
}
func (c *fixtureCore) VerifyCaptcha(_ context.Context, p coreclient.CaptchaProof, ip string) error {
	c.captchaCalls.Add(1)
	if p.Token == "signed-proof" && ip == "192.0.2.7" {
		return nil
	}
	return &coreclient.HTTPError{Status: 400, Code: "INVALID_CAPTCHA", Message: "CAPTCHA failed"}
}
func (c *fixtureCore) LookupUsers(_ context.Context, ids []int64) ([]coreclient.RewardUser, error) {
	if c.lookup != nil {
		return c.lookup(ids)
	}
	users := make([]coreclient.RewardUser, 0, len(ids))
	for _, id := range ids {
		if id < 999 {
			users = append(users, coreclient.RewardUser{ID: id, Email: "fixture@example.invalid", Username: "fixture", Active: id != 2})
		}
	}
	return users, nil
}
func (c *fixtureCore) SyncRewardsPolicy(_ context.Context, p coreclient.RewardsPolicySync) error {
	if c.policy != nil {
		return c.policy(p)
	}
	return nil
}

func grantOK(req coreclient.BonusGrantRequest, each float64, expires time.Time) outbox.Result {
	r := coreclient.BonusGrantResponse{ActiveTotal: 4}
	for _, p := range req.Items {
		amt := each
		if each < 0 {
			amt = p.Amount
		}
		end := expires
		if end.IsZero() {
			end = p.ExpiresAt
		}
		r.CurrentBucketKey = p.BucketKey
		r.CurrentBucketExpiresAt = end
		r.Items = append(r.Items, coreclient.BonusGrantOutcome{ItemKey: p.ItemKey, Requested: p.Amount, Granted: amt, Clipped: amt < p.Amount, BucketKey: p.BucketKey, ExpiresAt: end})
	}
	raw, _ := json.Marshal(r)
	return outbox.HTTPResult(200, raw)
}
func reject(code string) outbox.Result {
	return outbox.HTTPResult(409, []byte(fmt.Sprintf(`{"error":{"code":%q}}`, code)))
}

type rewardFixture struct {
	t    *testing.T
	s    *RewardsService
	jobs *outbox.Store
	pool *pgxpool.Pool
	core *fixtureCore
	m    *metrics.Metrics
	date string
	now  time.Time
	cfg  RewardSystemConfig
}

func newFixture(t *testing.T, core *fixtureCore, options ...func(*RewardSystemConfig)) *rewardFixture {
	t.Helper()
	pool := testpg.Open(t)
	ctx := t.Context()
	require.NoError(t, migrations.Apply(ctx, pool))
	if core == nil {
		core = &fixtureCore{}
	}
	m := metrics.New()
	s, j := New(pool, core, false, m, nil)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	now := time.Now().UTC().Truncate(time.Microsecond)
	s.now = func() time.Time { return now }
	view, err := loadRewardConfig(ctx, s.db, false)
	require.NoError(t, err)
	cfg := view.Config
	cfg.Enabled, cfg.CheckinEnabled, cfg.LotteryEnabled, cfg.FarmEnabled, cfg.MinigamesEnabled, cfg.Minigames.DailyClaimEnabled = true, true, true, true, true, true
	cfg.Timezone = "UTC"
	cfg.AntiAbuse.RequireCaptcha = false
	cfg.AntiAbuse.MinChallengeDelayMS = 0
	cfg.AntiAbuse.MaxCheckinsPerIPDaily = 100
	cfg.AntiAbuse.DailyGlobalCreditBudget = 100
	cfg.AntiAbuse.MaxActiveBonusBalance = 8
	cfg.Eligibility.MinMembershipLevel = 0
	cfg.Eligibility.MinTotalRecharged = 0
	cfg.Checkin.RewardMode = "fixed"
	cfg.Checkin.FixedCredit = 0.35
	cfg.Checkin.StreakBonusCredit = 0.40
	cfg.Checkin.StreakBonusLotteryTickets = 2
	cfg.Checkin.DailyBonusMode = "fixed_all"
	cfg.Checkin.DailyBonusItems = []CheckinBonusItem{{ID: "water", Name: "Water", Type: "water_drops", Amount: 2, Enabled: true}, {ID: "shards", Name: "Shards", Type: "card_shards", Amount: 3, Enabled: true}}
	cfg.Lottery.DailyDrawLimit = 1
	cfg.Lottery.Prizes = []RewardPrize{{ID: "credit", Name: "Credit", Type: "bonus_credit", Amount: 0.5, Weight: 1, Enabled: true}}
	cfg.Minigames.DailyRewardBonusCredit = 0.2
	cfg.Minigames.DailyRewardCoins = 5
	cfg.Minigames.DailyRewardWaterDrops = 3
	cfg.Farm.ExchangeItems = []RewardExchange{{ID: "credit", Name: "Credit", TargetType: "bonus_credit", RewardAmount: 0.3, CostCoins: 25, WeeklyLimit: 1, Enabled: true}, {ID: "water", Name: "Water", TargetType: "water_drops", RewardAmount: 1, CostCoins: 2, WeeklyLimit: 5, Enabled: true}}
	cfg.Cards.Enabled = true
	cfg.Cards.Sources.API.Enabled = true
	cfg.Cards.Sources.API.DailySoftCap = 2
	cfg.Cards.Sources.API.AfterCapMultiplier = 0
	cfg.Cards.Sources.Checkin.DailyChance = 0
	cfg.Cards.Sources.Checkin.StreakNodeChance = 0
	cfg.Cards.Sources.Minigame.Chance = 0
	cfg.Cards.Sources.Lottery.Chance = 0
	for _, option := range options {
		option(&cfg)
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE reward_system_configs SET config_json=$1 WHERE id=1`, raw)
	require.NoError(t, err)
	require.NoError(t, s.Init(ctx))
	return &rewardFixture{t, s, j, pool, core, m, now.Format(time.DateOnly), now, cfg}
}
func (f *rewardFixture) exec(query string, args ...any) {
	f.t.Helper()
	_, err := f.pool.Exec(f.t.Context(), query, args...)
	require.NoError(f.t, err)
}
func readScalar[T any](f *rewardFixture, query string, args ...any) T {
	f.t.Helper()
	var v T
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), query, args...).Scan(&v))
	return v
}

var fixtureClient = RewardClient{IP: "192.0.2.7", UASHA256: strings.Repeat("a", 64)}

func identity(uid int64, role string, restricted bool) assertion.ExtAssertion {
	return assertion.ExtAssertion{V: 1, Authed: true, UserID: uid, Role: role, RestrictedAdmin: restricted, MembershipLevel: 0, MembershipTierName: "Signed tier", TotalRecharged: "24.50", ClientIP: fixtureClient.IP, UASHA256: fixtureClient.UASHA256}
}
func (f *rewardFixture) ctx(uid int64) context.Context {
	return context.WithValue(f.t.Context(), rewardIdentityKey{}, identity(uid, "user", false))
}
func (f *rewardFixture) proof(uid int64, action string) RewardProof {
	f.t.Helper()
	c, err := f.s.Challenge(f.ctx(uid), uid, fixtureClient, action)
	require.NoError(f.t, err)
	return RewardProof{ChallengeID: c["challenge_id"].(string), TurnstileToken: "signed-proof"}
}
func codeOf(err error) string {
	var e *rewardError
	if errors.As(err, &e) {
		return e.Reason
	}
	if err == nil {
		return ""
	}
	return err.Error()
}
func (f *rewardFixture) job(uid int64) int64 {
	return readScalar[int64](f, `SELECT id FROM ext_outbox_jobs WHERE user_id=$1 AND kind=$2 ORDER BY id DESC LIMIT 1`, uid, grantKind)
}
func (f *rewardFixture) retry(id int64) outbox.Decision {
	f.t.Helper()
	f.exec(`UPDATE ext_outbox_jobs SET next_attempt_at=clock_timestamp()-interval '1 second' WHERE id=$1`, id)
	d, claimed, err := f.jobs.Process(f.t.Context(), id)
	require.NoError(f.t, err)
	require.True(f.t, claimed)
	return d
}

func TestRewardsMigrationSeeds75PG(t *testing.T) {
	pool := testpg.Open(t)
	ctx := t.Context()
	require.NoError(t, migrations.Apply(ctx, pool))
	require.NoError(t, migrations.Apply(ctx, pool))
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM reward_card_catalog`).Scan(&count))
	require.Equal(t, 75, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM ext_schema_migrations WHERE name='002_rewards_and_cards.sql'`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname=current_schema() AND tablename=ANY(ARRAY['reward_system_configs','reward_daily_budgets','reward_checkin_networks','user_checkin_records','user_reward_wallets','user_farm_plots','user_minigame_records','reward_activity_logs','reward_card_catalog','user_card_wallets','user_cards','user_card_drop_events','ext_reward_challenges'])`).Scan(&count))
	require.Equal(t, 13, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname=current_schema() AND tablename=ANY(ARRAY['users','bonus_balance_buckets','bonus_credit_ledger'])`).Scan(&count))
	require.Zero(t, count)
	svc, _ := New(pool, &fixtureCore{}, false, nil, nil)
	defer svc.Close()
	require.NoError(t, svc.Init(ctx))
	view, err := loadRewardConfig(ctx, svc.db, false)
	require.NoError(t, err)
	require.NoError(t, view.Config.validate())
	require.NotEmpty(t, defaultCardConfigJSON)
	snap := svc.cards.snap.Load()
	require.Equal(t, 75, len(snap.byID))
	require.Len(t, snap.series, 5)
	for _, series := range snap.series {
		require.Equal(t, 15, snap.totalsBySeries[series.Key])
	}

}

func TestCheckinClipAndPendingGuardPG(t *testing.T) {
	type sentGrant struct {
		key string
		req coreclient.BonusGrantRequest
	}
	sent := make(chan sentGrant, 1)
	release := make(chan struct{})
	var once sync.Once
	done := func() { once.Do(func() { close(release) }) }
	t.Cleanup(done)
	expires := time.Now().UTC().Add(10 * time.Hour).Truncate(time.Microsecond)
	core := &fixtureCore{grant: func(ctx context.Context, key string, req coreclient.BonusGrantRequest) (outbox.Result, error) {
		sent <- sentGrant{key, req}
		select {
		case <-release:
		case <-ctx.Done():
			return outbox.Result{}, ctx.Err()
		}
		return grantOK(req, 0, expires), nil
	}}
	f := newFixture(t, core, func(cfg *RewardSystemConfig) {
		cfg.AntiAbuse.RequireCaptcha = true
		cfg.Cards.Sources.Checkin.Enabled = true
		cfg.Cards.Sources.Checkin.StreakNodeChance = 1
	})
	f.exec(`INSERT INTO user_reward_wallets(user_id,current_streak,longest_streak,last_checkin_date,water_drops) VALUES(1,$1,$1,$2::date,10)`, f.cfg.Checkin.CycleDays-1, f.now.AddDate(0, 0, -1).Format(time.DateOnly))
	proof := f.proof(1, checkingIn)
	result := make(chan RewardData, 1)
	errs := make(chan error, 1)
	go func() { d, e := f.s.Checkin(f.ctx(1), 1, fixtureClient, proof); result <- d; errs <- e }()
	select {
	case got := <-sent:
		require.Equal(t, "checkin:1:"+f.date, got.key)
		require.Equal(t, "clip", got.req.CapPolicy)
		require.Len(t, got.req.Items, 2)
		require.Equal(t, "checkin_daily", got.req.Items[0].ItemKey)
		require.Equal(t, "checkin_streak", got.req.Items[1].ItemKey)
	case err := <-errs:
		t.Fatalf("check-in finished without sending the grant: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("check-in did not send the grant")
	}
	require.Equal(t, "pending", readScalar[string](f, `SELECT status FROM user_checkin_records WHERE user_id=1`))
	require.Equal(t, int64(10), readScalar[int64](f, `SELECT water_drops FROM user_reward_wallets WHERE user_id=1`))
	require.Zero(t, readScalar[int](f, `SELECT count(*) FROM user_card_wallets WHERE user_id=1`))
	require.InDelta(t, 0.75, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date), 0.00000001)
	_, err := f.s.Checkin(f.ctx(1), 1, fixtureClient, proof)
	require.Equal(t, "CHECKIN_PENDING", codeOf(err))
	require.EqualValues(t, 1, core.captchaCalls.Load())
	f.exec(`UPDATE user_reward_wallets SET water_drops=water_drops+7 WHERE user_id=1`)
	done()
	out := <-result
	require.NoError(t, <-errs)
	require.Equal(t, expires, out["bucket_expires_at"])
	require.Equal(t, float64(0), out["granted"])
	require.Equal(t, true, out["balance_capped"])
	require.Len(t, out["card_drops"], 1)
	require.EqualValues(t, 19, readScalar[int](f, `SELECT water_drops FROM user_reward_wallets WHERE user_id=1`))
	require.EqualValues(t, 3, readScalar[int](f, `SELECT shards FROM user_card_wallets WHERE user_id=1`))
	require.Zero(t, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date))
	require.Equal(t, "committed", readScalar[string](f, `SELECT status FROM user_checkin_records WHERE user_id=1`))
	require.Equal(t, "committed", readScalar[string](f, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, f.job(1)))
}

func TestGrantCompensatesWithoutLostUpdatesPG(t *testing.T) {
	for _, action := range []string{drawingLottery, exchangingFarm} {
		t.Run(action, func(t *testing.T) {
			seen := make(chan coreclient.BonusGrantRequest, 1)
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			core := &fixtureCore{grant: func(ctx context.Context, _ string, r coreclient.BonusGrantRequest) (outbox.Result, error) {
				seen <- r
				select {
				case <-release:
				case <-ctx.Done():
					return outbox.Result{}, ctx.Err()
				}
				return reject("BONUS_BALANCE_CAP_REACHED"), nil
			}}
			f := newFixture(t, core)
			f.exec(`INSERT INTO user_reward_wallets(user_id,lottery_tickets,farm_coins,water_drops) VALUES(1,5,50,3);INSERT INTO user_farm_plots(user_id,plot_index) VALUES(1,0)`)
			run := func(p RewardProof) error {
				var e error
				if action == drawingLottery {
					_, e = f.s.DrawLottery(f.ctx(1), 1, fixtureClient, p)
				} else {
					_, e = f.s.ExchangeFarm(f.ctx(1), 1, fixtureClient, "credit", p)
				}
				return e
			}
			var proof RewardProof
			if action == exchangingFarm {
				proof = f.proof(1, action)
			}
			result := make(chan error, 1)
			go func() { result <- run(proof) }()
			select {
			case r := <-seen:
				require.Equal(t, "reject", r.CapPolicy)
				require.Len(t, r.Items, 1)
				require.Regexp(t, `^[0-9]+$`, r.Items[0].SourceRef)
			case <-time.After(3 * time.Second):
				t.Fatalf("grant not sent: %v", <-result)
			}
			if action == drawingLottery {
				require.Equal(t, "LOTTERY_DAILY_LIMIT", codeOf(run(RewardProof{})))
				require.EqualValues(t, 4, readScalar[int](f, `SELECT lottery_tickets FROM user_reward_wallets WHERE user_id=1`))
			} else {
				require.Equal(t, "FARM_WEEKLY_LIMIT", codeOf(run(f.proof(1, action))))
				require.EqualValues(t, 25, readScalar[int](f, `SELECT farm_coins FROM user_reward_wallets WHERE user_id=1`))
			}
			f.exec(`UPDATE user_reward_wallets SET water_drops=water_drops+11, farm_coins=farm_coins+3,lottery_tickets=lottery_tickets+2 WHERE user_id=1`)
			unblock()
			require.Equal(t, "BONUS_BALANCE_CAP_REACHED", codeOf(<-result))
			require.EqualValues(t, 14, readScalar[int](f, `SELECT water_drops FROM user_reward_wallets WHERE user_id=1`))
			require.EqualValues(t, 53, readScalar[int](f, `SELECT farm_coins FROM user_reward_wallets WHERE user_id=1`))
			require.EqualValues(t, 7, readScalar[int](f, `SELECT lottery_tickets FROM user_reward_wallets WHERE user_id=1`))
			require.Zero(t, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date))
			require.Equal(t, "business_rejected", readScalar[string](f, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, f.job(1)))
			require.Equal(t, "compensated", readScalar[string](f, `SELECT status FROM reward_activity_logs WHERE user_id=1`))
			report := httptest.NewRecorder()
			f.m.ServeHTTP(report, httptest.NewRequest("GET", "/metrics", nil))
			require.Contains(t, report.Body.String(), `ext_outbox_compensations_total{kind="reward_grant",reason="BONUS_BALANCE_CAP_REACHED"} 1`)
		})
	}
}

func TestGrantRetryAndManualCompensationPG(t *testing.T) {
	t.Run("pending retries preserve the reservation, dollars and operation key", func(t *testing.T) {
		var seen []string
		core := &fixtureCore{grant: func(_ context.Context, k string, r coreclient.BonusGrantRequest) (outbox.Result, error) {
			seen = append(seen, k)
			switch len(seen) {
			case 1:
				return reject("IDEMPOTENCY_IN_PROGRESS"), nil
			case 2:
				return reject("IDEMPOTENCY_RETRY_BACKOFF"), nil
			default:
				return grantOK(r, 0.1, time.Time{}), nil
			}
		}}
		f := newFixture(t, core)
		_, err := f.s.ClaimMinigame(f.ctx(1), 1, fixtureClient, "2048", 100000, f.proof(1, claimingMinigame))
		require.Equal(t, "REWARD_PENDING", codeOf(err))
		_, err = f.s.ClaimMinigame(f.ctx(1), 1, fixtureClient, "minesweeper", 100000, f.proof(1, claimingMinigame))
		require.Equal(t, "MINIGAME_ALREADY_CLAIMED", codeOf(err))
		id := f.job(1)
		require.Equal(t, outbox.Pending, f.retry(id).Status)
		require.EqualValues(t, 0, readScalar[int](f, `SELECT farm_coins FROM user_reward_wallets WHERE user_id=1`))
		require.InDelta(t, 0.2, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date), 1e-8)
		require.Equal(t, outbox.Committed, f.retry(id).Status)
		require.Equal(t, []string{"minigame:1:" + f.date, "minigame:1:" + f.date, "minigame:1:" + f.date}, seen)
		require.EqualValues(t, 5, readScalar[int](f, `SELECT farm_coins FROM user_reward_wallets WHERE user_id=1`))
		require.EqualValues(t, 3, readScalar[int](f, `SELECT water_drops FROM user_reward_wallets WHERE user_id=1`))
		require.InDelta(t, 0.1, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date), 1e-8)
	})
	t.Run("ledger-checked compensation releases checkin and permits a fresh same-day attempt", func(t *testing.T) {
		var keys []string
		core := &fixtureCore{grant: func(_ context.Context, k string, r coreclient.BonusGrantRequest) (outbox.Result, error) {
			keys = append(keys, k)
			if len(keys) == 1 {
				return reject("IDEMPOTENCY_KEY_CONFLICT"), nil
			}
			return grantOK(r, -1, time.Time{}), nil
		}}
		f := newFixture(t, core)
		_, err := f.s.Checkin(f.ctx(1), 1, fixtureClient, f.proof(1, checkingIn))
		require.Equal(t, "REWARD_PENDING", codeOf(err))
		id := f.job(1)
		require.Equal(t, "dead_letter", readScalar[string](f, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, id))
		_, err = f.s.Checkin(f.ctx(1), 1, fixtureClient, f.proof(1, checkingIn))
		require.Equal(t, "CHECKIN_PENDING", codeOf(err))
		require.NoError(t, f.jobs.Compensate(t.Context(), id))
		require.ErrorIs(t, f.jobs.Compensate(t.Context(), id), outbox.ErrNotDeadLetter)
		require.Equal(t, "compensated", readScalar[string](f, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, id))
		require.Zero(t, readScalar[int](f, `SELECT count(*) FROM user_checkin_records WHERE user_id=1`))
		require.Zero(t, readScalar[int](f, `SELECT COALESCE((SELECT checkins FROM reward_checkin_networks WHERE checkin_date=$1),0)`, f.date))
		d, err := f.s.Checkin(f.ctx(1), 1, fixtureClient, f.proof(1, checkingIn))
		require.NoError(t, err)
		require.NotEmpty(t, d)
		require.Len(t, keys, 2)
		require.Equal(t, "checkin:1:"+f.date, keys[0])
		require.Regexp(t, fmt.Sprintf(`^checkin:1:%s:[0-9]+$`, f.date), keys[1])
		require.EqualValues(t, 1, readScalar[int](f, `SELECT COALESCE((SELECT checkins FROM reward_checkin_networks WHERE checkin_date=$1),0)`, f.date))
	})
}

func TestSyncBucketClosedAndMalformedReceiptPG(t *testing.T) {
	t.Run("sync bucket closure reverses even a zero-cost grant", func(t *testing.T) {
		core := &fixtureCore{grant: func(context.Context, string, coreclient.BonusGrantRequest) (outbox.Result, error) {
			return reject("BUCKET_CLOSED"), nil
		}}
		f := newFixture(t, core)
		_, err := f.s.Checkin(f.ctx(1), 1, fixtureClient, f.proof(1, checkingIn))
		require.Equal(t, "BUCKET_CLOSED", codeOf(err))
		require.Equal(t, "business_rejected", readScalar[string](f, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, f.job(1)))
		require.Equal(t, "compensated", readScalar[string](f, `SELECT status FROM reward_activity_logs WHERE user_id=1`))
		require.Zero(t, readScalar[int](f, `SELECT count(*) FROM user_checkin_records WHERE user_id=1`))
		require.Zero(t, readScalar[int](f, `SELECT count(*) FROM reward_checkin_networks WHERE checkin_date=$1`, f.date))
		require.Zero(t, readScalar[int](f, `SELECT water_drops+total_checkins FROM user_reward_wallets WHERE user_id=1`))
		require.Zero(t, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date))
	})
	t.Run("malformed success preserves the exact grant for replay", func(t *testing.T) {
		var key string
		var first coreclient.BonusGrantRequest
		core := &fixtureCore{grant: func(_ context.Context, k string, r coreclient.BonusGrantRequest) (outbox.Result, error) {
			if key == "" {
				key, first = k, r
				return outbox.HTTPResult(200, []byte(`{"items":[]}`)), nil
			}
			require.Equal(t, key, k)
			require.Equal(t, first, r)
			return grantOK(r, -1, time.Time{}), nil
		}}
		f := newFixture(t, core)
		_, err := f.s.Checkin(f.ctx(1), 1, fixtureClient, f.proof(1, checkingIn))
		require.Equal(t, "REWARD_PENDING", codeOf(err))
		id := f.job(1)
		require.Equal(t, "pending", readScalar[string](f, `SELECT status FROM user_checkin_records WHERE user_id=1`))
		require.InDelta(t, 0.35, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date), 1e-8)
		require.Equal(t, outbox.Committed, f.retry(id).Status)
		require.Equal(t, "committed", readScalar[string](f, `SELECT status FROM user_checkin_records WHERE user_id=1`))
		require.EqualValues(t, 2, readScalar[int](f, `SELECT water_drops FROM user_reward_wallets WHERE user_id=1`))
	})
}

func TestLateBucketClosedPG(t *testing.T) {
	for _, action := range []string{checkingIn, claimingMinigame, drawingLottery, exchangingFarm} {
		t.Run(action, func(t *testing.T) {
			n := 0
			core := &fixtureCore{grant: func(context.Context, string, coreclient.BonusGrantRequest) (outbox.Result, error) {
				n++
				if n == 1 {
					return outbox.Result{}, context.DeadlineExceeded
				}
				return reject("BUCKET_CLOSED"), nil
			}}
			f := newFixture(t, core)
			f.exec(`INSERT INTO user_reward_wallets(user_id,lottery_tickets,farm_coins,water_drops) VALUES(1,3,50,10); INSERT INTO user_farm_plots(user_id,plot_index) VALUES(1,0)`)
			var err error
			switch action {
			case checkingIn:
				_, err = f.s.Checkin(f.ctx(1), 1, fixtureClient, f.proof(1, action))
			case claimingMinigame:
				_, err = f.s.ClaimMinigame(f.ctx(1), 1, fixtureClient, "2048", 99999, f.proof(1, action))
			case drawingLottery:
				_, err = f.s.DrawLottery(f.ctx(1), 1, fixtureClient, RewardProof{})
			case exchangingFarm:
				_, err = f.s.ExchangeFarm(f.ctx(1), 1, fixtureClient, "credit", f.proof(1, action))
			}
			require.Equal(t, "REWARD_PENDING", codeOf(err))
			require.Positive(t, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date))
			f.exec(`UPDATE user_reward_wallets SET water_drops=water_drops+2 WHERE user_id=1`)
			// The worker is running on a different budget date. Refund only the reservation's date.
			f.exec(`INSERT INTO reward_daily_budgets(budget_date,issued_credit) VALUES(($1::text)::date+1,55)`, f.date)
			d := f.retry(f.job(1))
			wallet, err := loadRewardWallet(t.Context(), f.s.db, 1)
			require.NoError(t, err)
			result := httptest.NewRecorder()
			f.m.ServeHTTP(result, httptest.NewRequest("GET", "/metrics", nil))
			if action == checkingIn || action == claimingMinigame {
				require.Equal(t, outbox.Committed, d.Status)
				require.Equal(t, "late_bucket_closed", d.Reason)
				require.Contains(t, result.Body.String(), `ext_outbox_late_bucket_closed_total{kind="reward_grant"} 1`)
				if action == checkingIn {
					require.EqualValues(t, 14, wallet.Water)
					require.Equal(t, 1, wallet.Checkins)
					require.Equal(t, "committed", readScalar[string](f, `SELECT status FROM user_checkin_records WHERE user_id=1`))
					require.EqualValues(t, 3, readScalar[int](f, `SELECT shards FROM user_card_wallets WHERE user_id=1`))
				} else {
					require.EqualValues(t, 15, wallet.Water)
					require.EqualValues(t, 55, wallet.Coins)
				}
			} else {
				require.Equal(t, outbox.BusinessRejected, d.Status)
				require.EqualValues(t, 12, wallet.Water)
				require.EqualValues(t, 50, wallet.Coins)
				require.EqualValues(t, 3, wallet.Tickets)
				require.Contains(t, result.Body.String(), `ext_outbox_compensations_total{kind="reward_grant",reason="BUCKET_CLOSED"} 1`)
			}
			require.Zero(t, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1`, f.date))
			require.EqualValues(t, 55, readScalar[float64](f, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=($1::text)::date+1`, f.date))
		})
	}
}

func TestChallengeSingleUseAndZeroCreditPG(t *testing.T) {
	f := newFixture(t, nil, func(c *RewardSystemConfig) {
		c.Lottery.DailyDrawLimit = 4
		c.Lottery.Prizes[0].Type = "water_drops"
		c.Lottery.Prizes[0].Amount = 2
		c.Checkin.FixedCredit = 0
		c.Checkin.StreakBonusCredit = 0
		c.Minigames.DailyRewardBonusCredit = 0
	})
	f.exec(`INSERT INTO user_reward_wallets(user_id,lottery_tickets) VALUES(1,10)`)
	proof := f.proof(1, drawingLottery)
	wrong := fixtureClient
	wrong.UASHA256 = strings.Repeat("b", 64)
	_, err := f.s.DrawLottery(f.ctx(1), 1, wrong, proof)
	require.Equal(t, "INVALID_CHALLENGE", codeOf(err))
	results := make(chan error, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { _, err := f.s.DrawLottery(f.ctx(1), 1, fixtureClient, proof); results <- err })
	}
	group.Wait()
	close(results)
	var succeeded int
	for err := range results {
		if err == nil {
			succeeded++
		} else {
			require.Equal(t, "INVALID_CHALLENGE", codeOf(err))
		}
	}
	require.Equal(t, 1, succeeded)
	require.EqualValues(t, 2, readScalar[int](f, `SELECT water_drops FROM user_reward_wallets WHERE user_id=1`))
	require.Zero(t, readScalar[int](f, `SELECT count(*) FROM ext_reward_challenges WHERE user_id=1`))
	out, err := f.s.Checkin(f.ctx(2), 2, fixtureClient, f.proof(2, checkingIn))
	require.NoError(t, err)
	require.NotEmpty(t, out["bucket_expires_at"])
	require.EqualValues(t, 4, out["total_bonus_balance"])
	_, err = f.s.ClaimMinigame(f.ctx(3), 3, fixtureClient, "2048", 99999, f.proof(3, claimingMinigame))
	require.NoError(t, err)
	require.Zero(t, f.core.calls.Load())
	require.Zero(t, readScalar[int](f, `SELECT count(*) FROM ext_outbox_jobs`))
}

const testBridgeSecret = "ext-test-bridge-local-only-key-0123456789"
const testWebhookSecret = "ext-test-webhook-local-only-key-0123456789"

func (f *rewardFixture) router(s *RewardsService) *gin.Engine {
	r := gin.New()
	verify := hmacauth.Verifier{Credentials: func() (map[string]config.Credential, error) {
		return map[string]config.Credential{config.BridgeService: {Keys: config.Keys{Secret: testBridgeSecret}, Scopes: []string{ProxyScope, outbox.AdminScope}}, config.WebhookService: {Keys: config.Keys{Secret: testWebhookSecret}, Scopes: []string{UsageScope}}}, nil
	}, Nonces: hmacauth.PGNonceStore{Pool: f.pool}, Window: 60 * time.Second, TTL: 120 * time.Second}
	s.Register(r, verify)
	f.jobs.RegisterAdmin(r, verify)
	return r
}
func call(t *testing.T, r *gin.Engine, method, path string, data any, a *assertion.ExtAssertion, service string) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	var err error
	if data != nil {
		if raw, ok := data.(json.RawMessage); ok {
			body = raw
		} else {
			body, err = json.Marshal(data)
			require.NoError(t, err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "unsigned user agent must not be trusted")
	if service != "" {
		var raw, actor string
		if a != nil {
			raw, actor, err = assertion.EncodeExtAssertion(*a)
			require.NoError(t, err)
		}
		secret := testBridgeSecret
		if service == config.WebhookService {
			secret = testWebhookSecret
		}
		require.NoError(t, hmacauth.Sign(req, body, service, actor, raw, secret, time.Now()))
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}
func success(t *testing.T, rec *httptest.ResponseRecorder) json.RawMessage {
	t.Helper()
	require.Equal(t, 200, rec.Code, rec.Body.String())
	var envelope struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	require.Zero(t, envelope.Code)
	require.Equal(t, "success", envelope.Message)
	require.NotEmpty(t, envelope.Data)
	return envelope.Data
}

func TestUsageWebhookNoRerollAndCommittedAdminStatsPG(t *testing.T) {
	f := newFixture(t, nil, func(c *RewardSystemConfig) {
		for i := range c.Cards.Sources.API.Curve {
			c.Cards.Sources.API.Curve[i].Chance = 0
		}
	})
	r := f.router(f.s)
	const usage = "/ext-internal/v1/cards/usage-events"
	const stats = "/ext-internal/v1/rewards/admin-activity-stats"
	event := func(id int64, source CardSource, key string) cardUsageHit {
		return cardUsageHit{id, source, key, "verified by Core", f.now}
	}
	send := func(r *gin.Engine, events ...cardUsageHit) *httptest.ResponseRecorder {
		return call(t, r, "POST", usage, map[string]any{"events": events}, nil, config.WebhookService)
	}
	single := event(1, cardAPI, "one")
	rec := send(r, single, single)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"capped_user_ids":[]}`, rec.Body.String())
	rec = send(r, single)
	require.JSONEq(t, `{"capped_user_ids":[]}`, rec.Body.String())
	rec = send(r, event(1, cardImage, "two"), event(1, cardAPI, "hard-cap"))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"capped_user_ids":[1]}`, rec.Body.String())
	require.EqualValues(t, 2, readScalar[int](f, `SELECT count(*) FROM user_card_drop_events WHERE user_id=1`))
	require.EqualValues(t, 2, readScalar[int](f, `SELECT sum(total_obtained) FROM user_cards WHERE user_id=1`))
	rec = call(t, r, "POST", usage, map[string]any{"events": []cardUsageHit{single}}, nil, config.BridgeService)
	require.NotEqual(t, 200, rec.Code)
	f.s.paused = true
	rec = send(f.router(f.s), event(2, cardAPI, "freeze"))
	require.Equal(t, 503, rec.Code)
	require.Contains(t, rec.Body.String(), `"MAINTENANCE_WINDOW"`)
	f.s.paused = false
	f.exec(`INSERT INTO user_checkin_records(user_id,checkin_date,cycle_day,streak_count,membership_level,multiplier_bps,base_credit,final_credit,bucket_key,status) SELECT id,$1::date,1,1,0,10000,0,0,'2026-W01',status FROM (VALUES(1,'committed'),(2,'pending'),(3,'compensated')) t(id,status)`, f.date)
	f.exec(`INSERT INTO reward_activity_logs(user_id,activity_date,activity_type,status) SELECT uid,$1::date,kind,status FROM (VALUES('lottery_draw'),('farm_exchange'),('minigame_claim')) kinds(kind) CROSS JOIN (VALUES(1,'committed'),(2,'pending'),(3,'compensated')) statuses(uid,status)`, f.date)
	full := identity(9, "admin", false)
	user := identity(9, "user", false)
	restricted := identity(9, "admin", true)
	path := stats + "?date=" + f.date
	for _, a := range []*assertion.ExtAssertion{&user, &restricted} {
		rec = call(t, r, "GET", path, nil, a, config.BridgeService)
		require.Equal(t, 403, rec.Code, rec.Body.String())
	}
	rec = call(t, r, "GET", path, nil, &full, config.BridgeService)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"today_checkin_count":1,"today_lottery_draws":1,"today_farm_exchanges":1,"today_minigame_claims":1,"daily_global_credit_budget":100}`, rec.Body.String())
	rec = call(t, r, "GET", stats+"?date=2026-02-30", nil, &full, config.BridgeService)
	require.Equal(t, 400, rec.Code)
}

func TestAllRewardsRoutesAndRolesPG(t *testing.T) {
	pushed := make(chan coreclient.RewardsPolicySync, 5)
	core := &fixtureCore{policy: func(p coreclient.RewardsPolicySync) error { pushed <- p; return nil }}
	f := newFixture(t, core, func(c *RewardSystemConfig) { c.Cards.HoloChance = 0; c.AntiAbuse.RequireCaptcha = true })
	r := f.router(f.s)
	user := identity(1, "user", false)
	full := identity(10, "admin", false)
	restricted := identity(11, "admin", true)
	const base = "/api/v1/rewards/"
	const admin = "/api/v1/admin/rewards/"
	group := func(method, path string, body any, a *assertion.ExtAssertion) *httptest.ResponseRecorder {
		return call(t, r, method, path, body, a, config.BridgeService)
	}
	userOK := func(verb, path string, body any) json.RawMessage {
		return success(t, group(verb, base+path, body, &user))
	}
	adminOK := func(verb, path string, body any) json.RawMessage {
		return success(t, group(verb, admin+path, body, &full))
	}
	var nuser, nadmin int
	for _, route := range r.Routes() {
		routePath := strings.NewReplacer(":card_id", "test-card", ":user_id", "1").Replace(route.Path)
		if strings.HasPrefix(route.Path, base) {
			nuser++
			rec := call(t, r, route.Method, routePath, nil, nil, "")
			require.Equal(t, 401, rec.Code, routePath)
		}
		if strings.HasPrefix(route.Path, admin) {
			nadmin++
			for _, a := range []*assertion.ExtAssertion{&user, &restricted} {
				rec := group(route.Method, routePath, nil, a)
				require.Equal(t, 403, rec.Code, routePath)
			}
		}
	}
	require.Equal(t, 21, nuser)
	require.Equal(t, 8, nadmin)
	overview := userOK("GET", "overview", nil)
	require.Contains(t, string(overview), `"display_name":"Signed tier"`)
	require.Contains(t, string(overview), `"current_recharged":24.5`)
	credits := userOK("GET", "credits?event_type=grant&page=2&limit=3", nil)
	require.Contains(t, string(credits), `"page_size":3`)
	require.Contains(t, string(credits), `"page":2`)
	userOK("GET", "lottery", nil)
	userOK("GET", "farm", nil)
	userOK("GET", "minigames", nil)
	userOK("GET", "cards?include_catalog=1", nil)
	challenge := func(action string) string {
		b := userOK("POST", "challenge", map[string]string{"action": action})
		var v struct {
			ID string `json:"challenge_id"`
		}
		require.NoError(t, json.Unmarshal(b, &v))
		return v.ID
	}
	userOK("POST", "checkin", RewardProof{ChallengeID: challenge(checkingIn), TurnstileToken: "signed-proof"})
	f.exec(`UPDATE user_reward_wallets SET lottery_tickets=5,farm_coins=500,water_drops=20 WHERE user_id=1`)
	userOK("POST", "lottery/draw", nil)
	crop := ""
	for _, c := range f.cfg.Farm.Crops {
		if c.Enabled && !c.RareOnly {
			crop = c.Key
			break
		}
	}
	require.NotEmpty(t, crop)
	userOK("POST", "farm/plant", map[string]any{"plot_indexes": []int{0}, "crop_key": crop})
	userOK("POST", "farm/water", map[string]int{"plot_index": 0})
	f.exec(`UPDATE user_farm_plots SET pest_active=true WHERE user_id=1 AND plot_index=0`)
	userOK("POST", "farm/clear-pest", map[string]int{"plot_index": 0})
	f.exec(`UPDATE user_farm_plots SET mature_at=planted_at WHERE user_id=1 AND plot_index=0`)
	userOK("POST", "farm/harvest", nil)
	userOK("POST", "farm/exchange", map[string]string{"item_id": "credit", "challenge_id": challenge(exchangingFarm), "turnstile_token": "signed-proof"})
	userOK("POST", "minigames/score", map[string]any{"game_key": "2048", "score": 90000, "meta": map[string]int{"level": 2}})
	userOK("POST", "minigames/claim", map[string]any{"game_key": "2048", "score": 90000, "challenge_id": challenge(claimingMinigame), "turnstile_token": "signed-proof"})
	userOK("POST", "cards/mark-seen", nil)
	require.EqualValues(t, 3, core.captchaCalls.Load())

	var v RewardConfigView
	require.NoError(t, json.Unmarshal(adminOK("GET", "config", nil), &v))
	oldRevision := v.Revision
	v.Config.AntiAbuse.DailyGlobalCreditBudget = 101
	require.NoError(t, json.Unmarshal(adminOK("PUT", "config", map[string]any{"revision": v.Revision, "config": v.Config}), &v))
	require.Equal(t, oldRevision+1, v.Revision)
	select {
	case p := <-pushed:
		require.Equal(t, v.Revision, p.Revision)
		require.Equal(t, v.Config.Timezone, p.Timezone)
		require.NotEmpty(t, p.Cards)
	case <-time.After(time.Second):
		t.Fatal("configuration update did not push policy")
	}
	body := adminOK("GET", "cards/catalog", nil)
	var catalog struct {
		Revision int64             `json:"revision"`
		Items    []CardCatalogItem `json:"items"`
	}
	require.NoError(t, json.Unmarshal(body, &catalog))
	require.Len(t, catalog.Items, 75)
	card := catalog.Items[0]
	card.CardID = card.SeriesKey + "_test"
	card.Code = "test-gold"
	card.Name = "Test collection card"
	created := adminOK("POST", "cards/catalog", CardCatalogRequest{catalog.Revision, card})
	var changed CardCatalogRequest
	require.NoError(t, json.Unmarshal(created, &changed))
	require.Equal(t, catalog.Revision+1, changed.Revision)
	changed.Item.Name = "Updated collection card"
	adminOK("PUT", "cards/catalog/"+card.CardID, changed)
	adminOK("GET", "cards/stats", nil)
	adminOK("GET", "cards/users/1", nil)
	rec := group("GET", admin+"cards/users/999", nil, &full)
	require.Equal(t, 404, rec.Code, rec.Body.String())
	grant := CardGrantRequest{RequestID: "00000000-0000-4000-8000-000000000001", UserID: 1, CardID: card.CardID, Shards: 10000, Packs: 1, Reason: "route coverage test"}
	adminOK("POST", "cards/grants", grant)
	grant.RequestID = "00000000-0000-4000-8000-000000000002"
	grant.Packs = 0
	grant.Shards = 0
	adminOK("POST", "cards/grants", grant)
	pack := CardOpenRequest{RequestID: "00000000-0000-4000-8000-000000000003", PackType: "gift"}
	// Two independently registered HTTP handlers share only PostgreSQL state.
	r2 := f.router(f.s)
	var groupWork sync.WaitGroup
	packResults := make(chan *httptest.ResponseRecorder, 2)
	for _, router := range []*gin.Engine{r, r2} {
		groupWork.Go(func() {
			packResults <- call(t, router, "POST", base+"cards/packs/open", pack, &user, config.BridgeService)
		})
	}
	groupWork.Wait()
	close(packResults)
	replay := 0
	for response := range packResults {
		if strings.Contains(string(success(t, response)), `"replayed":true`) {
			replay++
		}
	}
	require.Equal(t, 1, replay)
	userOK("POST", "cards/salvage", nil)
	userOK("POST", "cards/holo", map[string]string{"card_id": card.CardID})
	userOK("POST", "cards/showcase", map[string][]string{"card_ids": {card.CardID}})
	require.True(t, readScalar[bool](f, `SELECT is_holo FROM user_cards WHERE user_id=1 AND card_id=$1`, card.CardID))
	rec = group("GET", admin+"stats", nil, &full)
	require.Equal(t, 404, rec.Code) // retained exclusively in Core
}

func TestPolicyHeartbeatRetentionAndUserReconciliationPG(t *testing.T) {
	var sent atomic.Int32
	calls := make(chan coreclient.RewardsPolicySync, 20)
	core := &fixtureCore{policy: func(p coreclient.RewardsPolicySync) error {
		n := sent.Add(1)
		calls <- p
		if n == 1 {
			return errors.New("temporary Core failure")
		}
		return nil
	}}
	f := newFixture(t, core)
	view, err := loadRewardConfig(t.Context(), f.s.db, false)
	require.NoError(t, err)
	updated, err := f.s.PublishConfig(t.Context(), 9, view.Revision, view.Config)
	require.NoError(t, err)
	require.Equal(t, view.Revision+1, updated.Revision)
	require.Equal(t, updated.Revision, (<-calls).Revision) // failure did not roll back local config
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan struct{})
	go func() { defer close(ended); f.s.runPeriodic(ctx, f.pool, 70*time.Millisecond, time.Hour) }()
	for i := 0; i < 2; i++ {
		select {
		case p := <-calls:
			require.Equal(t, updated.Revision, p.Revision)
			require.Equal(t, updated.UpdatedAt, p.UpdatedAt)
		case <-time.After(3 * time.Second):
			t.Fatal("missing startup/heartbeat push")
		}
	}
	cancel()
	<-ended
	f.exec(`INSERT INTO user_reward_wallets(user_id) VALUES(2),(999),(1000); INSERT INTO user_minigame_records(user_id,game_key,best_score) VALUES(999,'2048',1)`)
	f.exec(`INSERT INTO ext_outbox_jobs(kind,operation_key,user_id,payload,status) VALUES('reward_grant','checkin:1000:test',1000,'{}','dead_letter')`)
	f.exec(`INSERT INTO reward_activity_logs(user_id,activity_date,activity_type,status) VALUES(2,now()::date-200,'lottery_draw','committed'),(2,now()::date-200,'lottery_draw','pending')`)
	f.exec(`INSERT INTO ext_reward_challenges VALUES(2,'checkin','expired','{}',clock_timestamp()-interval '1 day'),(2,'checkin','fresh','{}',clock_timestamp()+interval '1 day')`)
	_, err = f.s.cards.persistUsageHits(t.Context(), []cardUsageHit{{2, cardAPI, "elderly", "", f.now}})
	require.NoError(t, err)
	f.exec(`UPDATE user_card_drop_events SET created_at=clock_timestamp()-interval '200 days' WHERE user_id=2`)
	f.s.paused = true
	require.NoError(t, f.s.pruneLocal(t.Context()))
	require.NoError(t, f.s.reconcileUsers(t.Context()))
	require.EqualValues(t, 3, readScalar[int](f, `SELECT count(*) FROM user_reward_wallets`))
	require.EqualValues(t, 2, readScalar[int](f, `SELECT count(*) FROM reward_activity_logs`))
	f.s.paused = false
	require.NoError(t, f.s.pruneLocal(t.Context()))
	require.Equal(t, "pending", readScalar[string](f, `SELECT status FROM reward_activity_logs`))
	require.Equal(t, "fresh", readScalar[string](f, `SELECT challenge_id FROM ext_reward_challenges`))
	require.Zero(t, readScalar[int](f, `SELECT count(*) FROM user_card_drop_events WHERE user_id=2`))
	require.NoError(t, f.s.reconcileUsers(t.Context()))
	require.EqualValues(t, 2, readScalar[int](f, `SELECT count(*) FROM user_reward_wallets WHERE user_id IN (2,1000)`))
	require.Zero(t, readScalar[int](f, `SELECT count(*) FROM user_reward_wallets WHERE user_id=999`))
	require.Zero(t, readScalar[int](f, `SELECT count(*) FROM user_minigame_records WHERE user_id=999`))
}
