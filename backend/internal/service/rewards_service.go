package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/shopspring/decimal"
)

type RewardData map[string]any

const (
	defaultRewardTimezone            = "Asia/Shanghai"
	defaultRewardExpireWeeks         = 1
	defaultRewardLedgerRetentionDays = 30
)

// RewardsService manages the Core-owned bonus credit ledger, internal extension
// callbacks, synced extension rewards policy, and remote card drop forwarding.
type RewardsService struct {
	db          *sql.DB
	auth        *AuthService
	settings    *SettingService
	balances    *BillingCacheService
	now         func() time.Time
	cancel      context.CancelFunc
	done        chan struct{}
	extCfg      config.ExtBridgeConfig
	idempotency *IdempotencyCoordinator
	extPolicy   atomic.Pointer[extRewardsPolicySnapshot]
	extPolicyMu sync.Mutex
	extMetrics  extRewardsMetrics
	remoteCards *RemoteCardDropSink
	policyDone  chan struct{}
	expiryLock  *singletonJobLock
}

func newRewardsService(db *sql.DB, auth *AuthService, settings *SettingService, balances *BillingCacheService) *RewardsService {
	return &RewardsService{db: db, auth: auth, settings: settings, balances: balances, now: time.Now}
}

func (s *RewardsService) SetExpiryLeaderLock(cache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.expiryLock = newStrictSingletonJobLock(cache, db, "rewards-expiry", 2*time.Minute)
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

// StopBackgroundLoops stops only the periodic expiry sweep and ext policy poll,
// leaving RemoteCardDropSink open until usage producers finish draining (H-4).
func (s *RewardsService) StopBackgroundLoops() {
	if s != nil && s.cancel != nil {
		s.cancel()
		<-s.done
		if s.policyDone != nil {
			<-s.policyDone
		}
	}
}

// StopCardDropSink drains and closes the remote card-drop sink after usage
// workers have completed all in-flight settlements (H-4).
func (s *RewardsService) StopCardDropSink() {
	if s != nil && s.remoteCards != nil {
		s.remoteCards.Stop()
	}
}

func (s *RewardsService) Stop() {
	s.StopBackgroundLoops()
	s.StopCardDropSink()
}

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
	var lastHistoryPrune string
	for {
		s.runExpiryCycle(ctx, &lastHistoryPrune)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *RewardsService) runExpiryCycle(ctx context.Context, lastHistoryPrune *string) {
	leaseCtx, release, outcome, lockErr := s.expiryLock.tryWithOutcome(ctx)
	if outcome != lockOutcomeAcquired {
		if outcome == lockOutcomeError || outcome == lockOutcomeUnconfigured {
			slog.Warn("rewards expiry cycle skipped due to leader lock fault", "outcome", string(outcome), "error", lockErr)
		}
		return
	}
	defer release()

	if err := s.SweepExpired(leaseCtx); err != nil && leaseCtx.Err() == nil {
		slog.Error("expire rewards balances", "error", err)
	}
	loc := time.UTC
	if p := s.extPolicy.Load(); p != nil && s.RewardsModuleState() == "ext" {
		loc = p.cards.loc
	}
	day := s.now().In(loc).Format(time.DateOnly)
	if day != *lastHistoryPrune {
		if _, err := s.PruneExpiredHistory(leaseCtx); err != nil {
			if leaseCtx.Err() == nil {
				slog.Error("prune expired rewards history", "error", err)
			}
		} else {
			*lastHistoryPrune = day
		}
	}
}

// PruneExpiredHistory removes settled bonus ledger entries older than the
// configured retention window (default 30 days). Active buckets and their
// ledger rows are never pruned.
func (s *RewardsService) PruneExpiredHistory(ctx context.Context) (int64, error) {
	state := s.RewardsModuleState()
	if state == "frozen" {
		return 0, nil
	}
	loc := time.UTC
	days := defaultRewardLedgerRetentionDays
	if s.extPolicy.Load() == nil {
		if err := s.refreshExtPolicy(ctx); err != nil && state == "ext" {
			return 0, err
		}
	}
	if p := s.extPolicy.Load(); p != nil {
		days, loc = p.policy.LedgerRetentionDays, p.cards.loc
	}
	cutoff := s.now().In(loc).AddDate(0, 0, -days)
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

func rewardDecimal(v float64) decimal.Decimal { return decimal.NewFromFloat(v).Round(8) }
func rewardAmount(v decimal.Decimal) float64  { return v.InexactFloat64() }

type rewardCalendar struct {
	now, day, monday, expires time.Time
	date, week                string
}

func (s *RewardsService) rewardLocation() *time.Location {
	if p := s.extPolicy.Load(); p != nil && p.cards != nil && p.cards.loc != nil {
		return p.cards.loc
	}
	if loc, err := time.LoadLocation(defaultRewardTimezone); err == nil {
		return loc
	}
	return time.UTC
}

func rewardDates(now time.Time, loc *time.Location, expireWeeks int) rewardCalendar {
	if loc == nil {
		loc = time.UTC
	}
	if expireWeeks <= 0 {
		expireWeeks = defaultRewardExpireWeeks
	}
	t := now.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	y, w := day.ISOWeek()
	return rewardCalendar{
		now:     now,
		day:     day,
		monday:  monday,
		expires: monday.AddDate(0, 0, 7*(1+expireWeeks)),
		date:    day.Format(time.DateOnly),
		week:    fmt.Sprintf("%04d-W%02d", y, w),
	}
}

type rewardTx struct {
	*sql.Tx
	uid          int64
	date         rewardCalendar
	bonusChanged bool
	bonusLoaded  bool
	active       decimal.Decimal
}

func (s *RewardsService) ledgerMutation(ctx context.Context, uid int64, fn func(*rewardTx) (RewardData, error)) (RewardData, error) {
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
	t := &rewardTx{Tx: tx, uid: uid, date: rewardDates(s.now(), s.rewardLocation(), defaultRewardExpireWeeks)}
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
	t.bonusLoaded = true
	if changed {
		t.bonusChanged = true
		return bonusbalance.SyncLocked(ctx, t.Tx, t.uid, t.active)
	}
	return nil
}

func (t *rewardTx) grantManual(ctx context.Context, amount decimal.Decimal, source, ref, notes string, actor any) (bonusbalance.Bucket, error) {
	empty := bonusbalance.Bucket{Key: t.date.week, Expires: t.date.expires}
	if !amount.IsPositive() {
		return empty, nil
	}
	if err := t.expire(ctx); err != nil {
		return empty, err
	}
	b, err := bonusbalance.GrantLocked(ctx, t.Tx, t.uid, t.date.week, t.date.expires, t.date.now, amount, source, ref, notes, actor)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, rewardConflict("BUCKET_CLOSED", "The current weekly bucket is closed")
	}
	if err != nil {
		return empty, err
	}
	t.active = t.active.Add(amount)
	t.bonusChanged = true
	return b, bonusbalance.SyncLocked(ctx, t.Tx, t.uid, t.active)
}
