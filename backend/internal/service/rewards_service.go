package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type RewardData map[string]any

var rewardGames = []string{"turtle_run", "2048", "minesweeper"}

const rewardChallengeLife = 60 * time.Second

type rewardChallengeCache interface {
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
	Get(ctx context.Context, key string) (val string, found bool, err error)
	ConsumeIfEquals(ctx context.Context, key, val string) (bool, error)
}

// RewardsService uses the same PostgreSQL row-lock protocol as usage settlement.
// Reward wallet, activity, week-bucket and credit ledger writes commit together.
type RewardsService struct {
	db             *sql.DB
	challengeCache rewardChallengeCache
	members        MembershipStore
	auth           *AuthService
	settings       *SettingService
	balances       *BillingCacheService
	cards          *CardCollectionService
	challenges     sync.Map
	now            func() time.Time
	cancel         context.CancelFunc
	done           chan struct{}
	extCfg         config.ExtBridgeConfig
	idempotency    *IdempotencyCoordinator
	extPolicy      atomic.Pointer[extRewardsPolicySnapshot]
	extPolicyMu    sync.Mutex
	extMetrics     extRewardsMetrics
	remoteCards    *RemoteCardDropSink
	policyDone     chan struct{}
}

func newRewardsService(db *sql.DB, cache rewardChallengeCache, members MembershipStore, auth *AuthService, settings *SettingService, balances *BillingCacheService, cards ...*CardCollectionService) *RewardsService {
	s := &RewardsService{db: db, challengeCache: cache, members: members, auth: auth, settings: settings, balances: balances, now: time.Now}
	if len(cards) > 0 {
		s.cards = cards[0]
	}
	return s
}

func (s *RewardsService) startExpiryLoop() {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})
	if s.RewardsModuleState() == "ext" {
		s.policyDone = make(chan struct{})
		go func() {
			defer close(s.policyDone)
			s.runExtPolicyPoll(ctx)
		}()
	}
	go s.expiryLoop(ctx)
}

func (s *RewardsService) Stop() {
	if s != nil && s.cancel != nil {
		s.cancel()
		<-s.done
		if s.policyDone != nil {
			<-s.policyDone
		}
		if s.remoteCards != nil {
			s.remoteCards.Stop()
		}
	}
}

func (s *RewardsService) CardCollection() *CardCollectionService { return s.cards }

func (s *RewardsService) invalidate(uid int64) {
	if s.balances == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.balances.InvalidateUserBalanceWithFence(ctx, uid); err != nil {
		slog.Error("invalidate rewards balance cache", "user_id", uid, "error", err)
	}
}

func (s *RewardsService) expiryLoop(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	var lastCardSweep string
	var lastHistoryPrune string
	for {
		s.challenges.Range(func(k, v any) bool {
			ch, ok := v.(rewardChallenge)
			if !ok || s.now().Sub(ch.Created) >= rewardChallengeLife {
				s.challenges.CompareAndDelete(k, v)
			}
			return true
		})
		if err := s.SweepExpired(ctx); err != nil && ctx.Err() == nil {
			slog.Error("expire rewards balances", "error", err)
		}
		loc := time.UTC
		if p := s.extPolicy.Load(); p != nil && s.RewardsModuleState() == "ext" {
			loc = p.cards.loc
		}
		day := s.now().In(loc).Format(time.DateOnly)
		if day != lastHistoryPrune {
			if _, err := s.PruneExpiredHistory(ctx); err != nil {
				if ctx.Err() == nil {
					slog.Error("prune expired rewards history", "error", err)
				}
			} else {
				lastHistoryPrune = day
			}
		}
		if s.cards != nil && s.RewardsModuleState() == "core" {
			if day != lastCardSweep {
				if err := s.cards.pruneOldCardEvents(ctx); err != nil {
					if ctx.Err() == nil {
						slog.Error("expire old card drop events", "error", err)
					}
				} else {
					lastCardSweep = day
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PruneExpiredHistory removes settled bonus ledger entries and ephemeral reward logs
// older than the configured retention window (default 30 days). Active buckets and
// their ledger rows are never pruned.
func (s *RewardsService) PruneExpiredHistory(ctx context.Context) (int64, error) {
	state := s.RewardsModuleState()
	if state == "frozen" {
		return 0, nil
	}
	loc := time.UTC
	days := 30
	if state == "ext" {
		if s.extPolicy.Load() == nil {
			if err := s.refreshExtPolicy(ctx); err != nil {
				return 0, err
			}
		}
		if p := s.extPolicy.Load(); p != nil {
			days, loc = p.policy.LedgerRetentionDays, p.cards.loc
		} else if view, err := loadRewardConfig(ctx, s.db, false); err == nil {
			days = view.Config.effectiveLedgerRetentionDays()
		}
	} else {
		view, err := loadRewardConfig(ctx, s.db, false)
		if err != nil {
			return 0, err
		}
		days = view.Config.effectiveLedgerRetentionDays()
	}
	cutoff := s.now().In(loc).AddDate(0, 0, -days)
	cutoffDate := cutoff.Format(time.DateOnly)
	var totalDeleted int64
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM bonus_credit_ledger
WHERE ctid IN (
	SELECT l.ctid
	FROM bonus_credit_ledger l
	JOIN bonus_balance_buckets b ON b.id = l.bucket_id
	WHERE l.created_at < $1 AND b.status <> 'active'
	LIMIT 2000
)`, cutoff)
		if err != nil {
			return totalDeleted, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return totalDeleted, err
		}
		totalDeleted += n
		if n < 2000 || ctx.Err() != nil {
			break
		}
	}
	if state == "ext" {
		return totalDeleted, nil
	}
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM reward_activity_logs
WHERE ctid IN (
	SELECT ctid FROM reward_activity_logs
	WHERE activity_type = 'lottery_draw' AND created_at < $1
	LIMIT 2000
)`, cutoff)
		if err != nil {
			return totalDeleted, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return totalDeleted, err
		}
		totalDeleted += n
		if n < 2000 || ctx.Err() != nil {
			break
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM reward_checkin_networks WHERE checkin_date < $1::date`, cutoffDate); err != nil {
		return totalDeleted, err
	}
	return totalDeleted, nil
}

func (s *RewardsService) SweepExpired(ctx context.Context) error {
	var cursor int64
	for {
		rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT b.user_id FROM bonus_balance_buckets b JOIN users u ON u.id=b.user_id WHERE u.deleted_at IS NULL AND b.status='active' AND b.expires_at<=NOW() AND b.user_id>$1 ORDER BY b.user_id LIMIT 200`, cursor)
		if err != nil {
			return err
		}
		ids := make([]int64, 0, 200)
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		for _, id := range ids {
			if err = s.expireUser(ctx, id); err != nil && ctx.Err() == nil {
				slog.Error("expire user reward buckets", "user_id", id, "error", err)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			cursor = id
		}
	}
}

func (s *RewardsService) expireUser(ctx context.Context, uid int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = bonusbalance.LockUser(ctx, tx, uid); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return err
	}
	live, changed, err := bonusbalance.ExpireLocked(ctx, tx, uid, now)
	if err != nil || !changed {
		return err
	}
	if err = bonusbalance.SyncLocked(ctx, tx, uid, bonusbalance.Sum(live)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.invalidate(uid)
	return nil
}

type RewardClient struct{ IP, UserAgent string }

func (c RewardClient) address() string {
	v, err := netip.ParseAddr(c.IP)
	if err != nil {
		return ""
	}
	return v.Unmap().WithZone("").String()
}

func (c RewardClient) checkinNetwork() string {
	v, err := netip.ParseAddr(c.address())
	if err != nil {
		return ""
	}
	bits := 32
	if v.Is6() {
		bits = 64
	}
	return netip.PrefixFrom(v.WithZone(""), bits).Masked().String()
}

type RewardProof struct {
	ChallengeID    string `json:"challenge_id"`
	TurnstileToken string `json:"turnstile_token"`
	TencentTicket  string `json:"tencent_captcha_ticket"`
	TencentRandstr string `json:"tencent_captcha_randstr"`
	AliyunParam    string `json:"aliyun_captcha_param"`
}

type rewardChallenge struct {
	ID      string    `json:"id"`
	UserID  int64     `json:"user_id"`
	Action  string    `json:"action"`
	IP      string    `json:"ip"`
	UAHash  [32]byte  `json:"ua_hash"`
	Created time.Time `json:"created_at"`
}

func rewardActionEnabled(c RewardSystemConfig, action string) bool {
	if !c.Enabled {
		return false
	}
	switch action {
	case "checkin":
		return c.CheckinEnabled
	case "lottery":
		return c.LotteryEnabled
	case "farm_exchange":
		return c.FarmEnabled
	case "minigame_claim":
		return c.MinigamesEnabled && c.Minigames.DailyClaimEnabled
	}
	return false
}
func rewardChallengeKey(uid int64, action string) string {
	return fmt.Sprintf("rewards:challenge:v1:%d:%s", uid, action)
}

func (s *RewardsService) Challenge(ctx context.Context, uid int64, client RewardClient, action string) (RewardData, error) {
	switch action {
	case "checkin", "lottery", "farm_exchange", "minigame_claim":
	default:
		return nil, rewardInvalid("Invalid challenge action")
	}
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if !rewardActionEnabled(view.Config, action) {
		return nil, rewardDisabled()
	}
	token := rewardChallenge{ID: uuid.NewString(), UserID: uid, Action: action, IP: client.address(), UAHash: sha256.Sum256([]byte(client.UserAgent)), Created: s.now()}
	key := rewardChallengeKey(uid, action)
	if s.challengeCache != nil {
		raw, err := json.Marshal(token)
		if err != nil {
			return nil, err
		}
		if err = s.challengeCache.Set(ctx, key, raw, rewardChallengeLife); err != nil {
			return nil, ErrServiceUnavailable
		}
	} else {
		s.challenges.Store(key, token)
	}
	return RewardData{"challenge_id": token.ID, "expires_in_seconds": 60, "min_delay_ms": view.Config.AntiAbuse.MinChallengeDelayMS}, nil
}

var errRewardChallenge = infraerrors.New(400, "INVALID_CHALLENGE", "Challenge is missing, expired or already used")

func (s *RewardsService) consumeChallenge(ctx context.Context, uid int64, client RewardClient, action, id string, delay int) error {
	if _, err := uuid.Parse(id); err != nil {
		return errRewardChallenge
	}
	key := rewardChallengeKey(uid, action)
	var ch rewardChallenge
	var raw string
	if s.challengeCache != nil {
		var found bool
		var err error
		raw, found, err = s.challengeCache.Get(ctx, key)
		if err != nil {
			return ErrServiceUnavailable
		}
		if !found {
			return errRewardChallenge
		}
		if err = json.Unmarshal([]byte(raw), &ch); err != nil {
			return errRewardChallenge
		}
	} else {
		v, ok := s.challenges.Load(key)
		if !ok {
			return errRewardChallenge
		}
		ch, ok = v.(rewardChallenge)
		if !ok {
			return errRewardChallenge
		}
	}
	if err := validateRewardChallenge(ch, uid, client, action, id, delay, s.now()); err != nil {
		return err
	}
	if s.challengeCache != nil {
		consumed, err := s.challengeCache.ConsumeIfEquals(ctx, key, raw)
		if err != nil {
			return ErrServiceUnavailable
		}
		if !consumed {
			return errRewardChallenge
		}
	} else if !s.challenges.CompareAndDelete(key, ch) {
		return errRewardChallenge
	}
	return nil
}

func validateRewardChallenge(ch rewardChallenge, uid int64, client RewardClient, action, id string, delay int, now time.Time) error {
	age := now.Sub(ch.Created)
	if ch.ID != id || ch.UserID != uid || ch.Action != action || ch.IP == "" || ch.IP != client.address() || ch.UAHash != sha256.Sum256([]byte(client.UserAgent)) || age >= rewardChallengeLife || age < 0 {
		return errRewardChallenge
	}
	if age < time.Duration(delay)*time.Millisecond {
		return infraerrors.New(400, "CHALLENGE_TOO_EARLY", "Wait before using this challenge")
	}
	return nil
}

func (s *RewardsService) verifyProof(ctx context.Context, cfg RewardSystemConfig, uid int64, client RewardClient, action string, proof RewardProof, needChallenge, needCaptcha bool) error {
	if needChallenge || proof.ChallengeID != "" {
		if err := s.consumeChallenge(ctx, uid, client, action, proof.ChallengeID, cfg.AntiAbuse.MinChallengeDelayMS); err != nil {
			return err
		}
	}
	if !needCaptcha || !cfg.AntiAbuse.RequireCaptcha {
		return nil
	}
	status, err := s.captchaStatus(ctx)
	if err != nil {
		return ErrServiceUnavailable
	}
	if !status.Configured {
		return errRewardCaptcha
	}
	token := proof.TurnstileToken
	if status.ActiveProvider == "aliyun" {
		token = proof.AliyunParam
	}
	if err = s.auth.VerifyCaptcha(context.WithValue(ctx, requiredActionCaptchaKey{}, true), CaptchaProof{TurnstileToken: token, TencentTicket: proof.TencentTicket, TencentRandstr: proof.TencentRandstr}, client.address()); err != nil {
		if errors.Is(err, ErrTurnstileNotConfigured) || errors.Is(err, ErrAliyunCaptchaNotConfigured) || errors.Is(err, ErrTencentCaptchaNotConfigured) || errors.Is(err, ErrCaptchaProviderConflict) {
			return errRewardCaptcha
		}
		return err
	}
	return nil
}

func rewardDecimal(v float64) decimal.Decimal { return decimal.NewFromFloat(v).Round(8) }
func rewardAmount(v decimal.Decimal) float64  { return v.InexactFloat64() }

type rewardCalendar struct {
	now, day, monday, expires time.Time
	date, month, week         string
}

func rewardDates(now time.Time, cfg RewardSystemConfig) rewardCalendar {
	loc, _ := time.LoadLocation(cfg.Timezone)
	if loc == nil {
		loc = time.UTC
	}
	t := now.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	y, w := day.ISOWeek()
	return rewardCalendar{now: now, day: day, monday: monday, expires: monday.AddDate(0, 0, 7*(1+cfg.BonusPolicy.ExpireWeeks)), date: day.Format(time.DateOnly), month: day.Format("2006-01"), week: fmt.Sprintf("%04d-W%02d", y, w)}
}

func rewardEligibility(c RewardSystemConfig, m *Membership) bool {
	r, l := m.TotalRecharged >= c.Eligibility.MinTotalRecharged, m.Level >= c.Eligibility.MinMembershipLevel
	if c.Eligibility.MatchMode == "and" {
		return r && l
	}
	return r || l
}

func rewardGate(cfg RewardSystemConfig, action string, m *Membership) error {
	if !rewardActionEnabled(cfg, action) {
		return rewardDisabled()
	}
	if m != nil && !rewardEligibility(cfg, m) {
		return infraerrors.New(403, "RECHARGE_OR_LEVEL_REQUIRED", "Recharge or membership level requirement not met")
	}
	return nil
}

func rewardLevel(m *Membership) int {
	if m.Level < 0 || m.Level > 6 {
		return 0
	}
	return m.Level
}

type rewardWallet struct {
	Tickets                   int64            `json:"lottery_tickets"`
	Coins                     int64            `json:"farm_coins"`
	Water                     int64            `json:"water_drops"`
	Seeds                     map[string]int64 `json:"seed_inventory"`
	Streak, Longest, Checkins int
	LastDate, MakeupMonth     string
	MakeupUsed                int
}

func (w rewardWallet) view() RewardData {
	return RewardData{"lottery_tickets": w.Tickets, "farm_coins": w.Coins, "water_drops": w.Water, "seed_inventory": w.Seeds}
}

func loadRewardWallet(ctx context.Context, q rewardRowReader, uid int64) (rewardWallet, error) {
	w := rewardWallet{Seeds: make(map[string]int64)}
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT lottery_tickets,farm_coins,water_drops,seed_inventory,current_streak,longest_streak,total_checkins,COALESCE(last_checkin_date::text,''),makeup_used_month,makeup_used_count FROM user_reward_wallets WHERE user_id=$1`, uid).Scan(&w.Tickets, &w.Coins, &w.Water, &raw, &w.Streak, &w.Longest, &w.Checkins, &w.LastDate, &w.MakeupMonth, &w.MakeupUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	return w, json.Unmarshal(raw, &w.Seeds)
}

func (w rewardWallet) save(ctx context.Context, tx *sql.Tx, uid int64) error {
	raw, err := json.Marshal(w.Seeds)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_reward_wallets(user_id,lottery_tickets,farm_coins,water_drops,seed_inventory,current_streak,longest_streak,total_checkins,last_checkin_date,makeup_used_month,makeup_used_count)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::date,$10,$11) ON CONFLICT(user_id) DO UPDATE SET lottery_tickets=$2,farm_coins=$3,water_drops=$4,seed_inventory=$5,current_streak=$6,longest_streak=$7,total_checkins=$8,last_checkin_date=NULLIF($9,'')::date,makeup_used_month=$10,makeup_used_count=$11,updated_at=NOW()`, uid, w.Tickets, w.Coins, w.Water, string(raw), w.Streak, w.Longest, w.Checkins, w.LastDate, w.MakeupMonth, w.MakeupUsed)
	return err
}

type rewardTx struct {
	*sql.Tx
	uid          int64
	config       RewardSystemConfig
	revision     int64
	date         rewardCalendar
	bonusChanged bool
	bonusLoaded  bool
	active       decimal.Decimal
	reserved     decimal.Decimal
}

func (s *RewardsService) userMutation(ctx context.Context, uid int64, fn func(*rewardTx) (RewardData, error)) (RewardData, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = bonusbalance.LockUser(ctx, tx, uid); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	} else if err != nil {
		return nil, err
	}
	view, err := loadRewardConfig(ctx, tx, true)
	if err != nil {
		return nil, err
	}
	t := &rewardTx{Tx: tx, uid: uid, config: view.Config, revision: view.Revision, date: rewardDates(s.now(), view.Config)}
	result, err := fn(t)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if t.bonusChanged {
		s.invalidate(uid)
	}
	return result, nil
}

func (t *rewardTx) expire(ctx context.Context) error {
	if t.bonusLoaded {
		return nil
	}
	live, changed, err := bonusbalance.ExpireLocked(ctx, t.Tx, t.uid, t.date.now)
	if err != nil {
		return err
	}
	t.active = bonusbalance.Sum(live)
	for _, b := range live {
		t.reserved = t.reserved.Add(b.Reserved)
	}
	t.bonusLoaded = true
	if changed {
		t.bonusChanged = true
		return bonusbalance.SyncLocked(ctx, t.Tx, t.uid, t.active)
	}
	return nil
}

func (t *rewardTx) consumeDailyBudget(ctx context.Context, amount decimal.Decimal) error {
	limit := rewardDecimal(t.config.AntiAbuse.DailyGlobalCreditBudget)
	result, err := t.ExecContext(ctx, `INSERT INTO reward_daily_budgets AS b (budget_date, issued_credit)
SELECT $1::date, $2::numeric WHERE $2::numeric <= $3::numeric
ON CONFLICT (budget_date) DO UPDATE SET issued_credit=b.issued_credit+EXCLUDED.issued_credit, updated_at=NOW()
WHERE b.issued_credit+EXCLUDED.issued_credit <= $3::numeric`, t.date.date, amount, limit)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return rewardLimited("DAILY_BUDGET_EXHAUSTED", "Daily credit budget exhausted")
	}
	return nil
}

func (t *rewardTx) grant(ctx context.Context, amount decimal.Decimal, source, ref, notes string, actor any, manual bool) (decimal.Decimal, bonusbalance.Bucket, bool, error) {
	empty := bonusbalance.Bucket{Key: t.date.week, Expires: t.date.expires}
	if !amount.IsPositive() {
		return decimal.Zero, empty, false, nil
	}
	if err := t.expire(ctx); err != nil {
		return decimal.Zero, empty, false, err
	}
	requested := amount
	if !manual {
		remaining := rewardDecimal(t.config.AntiAbuse.MaxActiveBonusBalance).Sub(t.active).Sub(t.reserved)
		if remaining.LessThan(amount) {
			switch source {
			case "lottery":
				return decimal.Zero, empty, false, rewardConflict("BONUS_BALANCE_CAP_REACHED", "活跃免费余额空间不足，请先消耗部分免费额度后再抽奖")
			case "farm_exchange":
				return decimal.Zero, empty, false, rewardConflict("BONUS_BALANCE_CAP_REACHED", "活跃免费余额空间不足，请先消耗部分免费额度后再兑换")
			}
		}
		amount = decimal.Min(amount, remaining)
		if !amount.IsPositive() {
			return decimal.Zero, empty, true, nil
		}
		if err := t.consumeDailyBudget(ctx, amount); err != nil {
			return decimal.Zero, empty, false, err
		}
	}
	b, err := bonusbalance.GrantLocked(ctx, t.Tx, t.uid, t.date.week, t.date.expires, t.date.now, amount, source, ref, notes, actor)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, empty, false, rewardConflict("BUCKET_CLOSED", "The current weekly bucket is closed")
	}
	if err != nil {
		return decimal.Zero, empty, false, err
	}
	t.active = t.active.Add(amount)
	t.bonusChanged = true
	return amount, b, amount.LessThan(requested), bonusbalance.SyncLocked(ctx, t.Tx, t.uid, t.active)
}

func rewardCount(ctx context.Context, q rewardRowReader, uid int64, kind, since, until, ref string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM reward_activity_logs WHERE user_id=$1 AND activity_type=$2 AND activity_date >=$3::date AND activity_date <$4::date AND ($5='' OR ref_key=$5)`, uid, kind, since, until, ref).Scan(&n)
	return n, err
}
func (t *rewardTx) countToday(ctx context.Context, kind string) (int, error) {
	return rewardCount(ctx, t.Tx, t.uid, kind, t.date.date, t.date.day.AddDate(0, 0, 1).Format(time.DateOnly), "")
}
func (t *rewardTx) activity(ctx context.Context, kind, ref string, payload RewardData) (int64, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	var id int64
	err = t.QueryRowContext(ctx, `INSERT INTO reward_activity_logs(user_id,activity_type,activity_date,ref_key,payload) VALUES($1,$2,$3::date,$4,$5) RETURNING id`, t.uid, kind, t.date.date, ref, string(raw)).Scan(&id)
	return id, err
}

func (s *RewardsService) withCardDrops(ctx context.Context, uid int64, source CardSource, out RewardData, err error, rolls []CardRoll) (RewardData, error) {
	if err != nil {
		return out, err
	}
	drops := []CardDropResult{}
	if s.cards != nil && len(rolls) > 0 {
		drops = s.cards.GrantInteractive(ctx, uid, source, rolls)
	}
	out["card_drops"] = drops
	return out, nil
}
