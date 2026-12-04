package rewards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/dblock"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	rewardsPolicyLock    = 0x5355423202010001
	rewardsRetentionLock = 0x5355423202010002
	rewardsReconcileLock = 0x5355423202010003
)

func errorType(err error) string { return fmt.Sprintf("%T", err) }

func (s *RewardsService) syncPolicyNow(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, coreclient.SyncTimeout)
	defer cancel()
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(view.Config.Cards)
	if err != nil {
		return err
	}
	return s.core.SyncRewardsPolicy(ctx, coreclient.RewardsPolicySync{Revision: view.Revision, UpdatedAt: view.UpdatedAt, Timezone: view.Config.Timezone, LedgerRetentionDays: view.Config.effectiveLedgerRetentionDays(), Cards: raw})
}

func (s *RewardsService) Init(ctx context.Context) error { return s.cards.reload(ctx, true) }

// Run owns the periodic tasks and the legacy interactive-card fallback queue.
// Use a small distinct pool for advisory sessions so workers can never consume
// the only data connection while trying to do work on a second one.
func (s *RewardsService) Run(ctx context.Context) {
	s.cards.start()
	defer s.cards.Stop()
	cfg := s.pool.Config()
	cfg.MinConns = 0
	cfg.MinIdleConns = 0
	cfg.MaxConns = 3
	locks, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		s.log.Warn("reward workers could not create lock pool", "error_type", errorType(err))
		return
	}
	defer locks.Close()
	s.runPeriodic(ctx, locks, 5*time.Minute, 24*time.Hour)
}

func (s *RewardsService) runPeriodic(ctx context.Context, locks *pgxpool.Pool, heartbeat, daily time.Duration) {
	step := func(name string, key int64, max time.Duration, task func(context.Context) error) {
		if ctx.Err() != nil {
			return
		}
		work, cancel := context.WithTimeout(ctx, max)
		defer cancel()
		lease, held, err := dblock.AdvisoryLock(work, locks, key, 15*time.Second)
		if err == nil && held {
			defer lease.Release()
			err = task(lease.Work)
			if err == nil && lease.Work.Err() != nil {
				err = context.Cause(lease.Work)
			}
		}
		if err != nil && ctx.Err() == nil {
			s.log.Warn("rewards background task failed", "task", name, "error_type", errorType(err))
		}
	}
	var workers sync.WaitGroup
	loop := func(interval time.Duration, run func()) {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			run()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}
	workers.Go(func() {
		loop(heartbeat, func() { step("policy-sync", rewardsPolicyLock, 15*time.Second, s.syncPolicyNow) })
	})
	if !s.paused {
		workers.Go(func() { loop(daily, func() { step("retention", rewardsRetentionLock, 4*time.Minute, s.pruneLocal) }) })
		workers.Go(func() {
			loop(daily, func() { step("user-reconciliation", rewardsReconcileLock, 4*time.Minute, s.reconcileUsers) })
		})
	}
	workers.Wait()
}

func (s *RewardsService) pruneLocal(ctx context.Context) error {
	if s.paused {
		return nil
	}
	cfg, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return err
	}
	date := rewardDates(s.now(), cfg.Config)
	cutoff := date.day.AddDate(0, 0, -cfg.Config.effectiveLedgerRetentionDays()).Format(time.DateOnly)
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM reward_activity_logs WHERE id IN (SELECT id FROM reward_activity_logs WHERE activity_date < $1::date AND status <> 'pending' ORDER BY id LIMIT 5000)`, cutoff)
		if err != nil {
			return err
		}
		if tag.RowsAffected() < 5000 {
			break
		}
	}
	if _, err = s.pool.Exec(ctx, `DELETE FROM ext_reward_challenges WHERE expires_at<=clock_timestamp()`); err != nil {
		return err
	}
	return s.cards.pruneOldCardEvents(ctx)
}

var userTables = []string{"user_checkin_records", "user_farm_plots", "user_minigame_records", "reward_activity_logs", "user_card_drop_events", "user_cards", "user_card_wallets", "ext_reward_challenges", "user_reward_wallets"}

func (s *RewardsService) reconcileUsers(ctx context.Context) error {
	if s.paused {
		return nil
	}
	var cursor int64
	for {
		rows, err := s.pool.Query(ctx, `SELECT DISTINCT user_id FROM (
    SELECT user_id FROM user_reward_wallets WHERE user_id>$1 UNION ALL SELECT user_id FROM user_card_wallets WHERE user_id>$1
    UNION ALL SELECT user_id FROM user_checkin_records WHERE user_id>$1 UNION ALL SELECT user_id FROM user_farm_plots WHERE user_id>$1
    UNION ALL SELECT user_id FROM user_minigame_records WHERE user_id>$1 UNION ALL SELECT user_id FROM reward_activity_logs WHERE user_id>$1
    UNION ALL SELECT user_id FROM user_cards WHERE user_id>$1 UNION ALL SELECT user_id FROM user_card_drop_events WHERE user_id>$1
    UNION ALL SELECT user_id FROM ext_reward_challenges WHERE user_id>$1) candidates ORDER BY user_id LIMIT 200`, cursor)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		users, err := s.core.LookupUsers(ctx, ids)
		if err != nil {
			return err
		}
		if users == nil {
			return errors.New("Core user reconciliation received no lookup result")
		}
		live := make(map[int64]bool, len(users))
		for _, u := range users {
			live[u.ID] = true
		} // Inactive is not deleted.
		for _, uid := range ids {
			if !live[uid] {
				if err = s.removeDeletedUser(ctx, uid); err != nil {
					return err
				}
			}
		}
		cursor = ids[len(ids)-1]
	}
}

func (s *RewardsService) removeDeletedUser(ctx context.Context, uid int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var wallet, cardWallet int64
		if err := tx.QueryRow(ctx, `SELECT user_id FROM user_reward_wallets WHERE user_id=$1 FOR UPDATE`, uid).Scan(&wallet); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var ownsUnsettled bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ext_outbox_jobs WHERE kind=$1 AND user_id=$2 AND status IN ('pending','dead_letter','dead_letter_expired'))`, grantKind, uid).Scan(&ownsUnsettled); err != nil {
			return err
		}
		if ownsUnsettled {
			return nil
		} // Keep the exact placeholders until a ledger-checked terminal decision.
		if err := tx.QueryRow(ctx, `SELECT user_id FROM user_card_wallets WHERE user_id=$1 FOR UPDATE`, uid).Scan(&cardWallet); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		for _, table := range userTables {
			if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id=$1`, uid); err != nil {
				return err
			}
		}
		return nil
	})
}
