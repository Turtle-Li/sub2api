package service

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

// AccountExpiryService periodically pauses expired accounts when auto-pause is enabled.
type AccountExpiryService struct {
	accountRepo AccountRepository
	interval    time.Duration
	leaderLock  *singletonJobLock

	mu      sync.Mutex
	onTick  WorkerTickObserver
	started bool
	stopped bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func NewAccountExpiryService(accountRepo AccountRepository, interval time.Duration) *AccountExpiryService {
	return &AccountExpiryService{
		accountRepo: accountRepo,
		interval:    interval,
	}
}

func (s *AccountExpiryService) SetLeaderLock(cache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.leaderLock = newStrictSingletonJobLock(cache, db, "account-expiry", 30*time.Second)
}

func (s *AccountExpiryService) SetObserver(fn WorkerTickObserver) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onTick = fn
	s.mu.Unlock()
}

func (s *AccountExpiryService) notifyTick(outcome string, err error) {
	s.mu.Lock()
	fn := s.onTick
	s.mu.Unlock()
	if fn != nil {
		fn(outcome, err)
	}
}

func (s *AccountExpiryService) Start() {
	if s == nil || s.accountRepo == nil || s.interval <= 0 {
		return
	}
	s.mu.Lock()
	if s.started || s.stopped {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.started = true
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		if runCtx.Err() == nil {
			s.runOnceWithContext(runCtx)
		}
		for {
			select {
			case <-ticker.C:
				s.runOnceWithContext(runCtx)
			case <-runCtx.Done():
				return
			}
		}
	}()
}

func (s *AccountExpiryService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *AccountExpiryService) runOnce() {
	s.runOnceWithContext(context.Background())
}

func (s *AccountExpiryService) runOnceWithContext(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()

	leaseCtx, release, outcome, lockErr := s.leaderLock.tryWithOutcome(ctx)
	if outcome != lockOutcomeAcquired {
		s.notifyTick(string(outcome), lockErr)
		return
	}
	defer release()

	updated, err := s.accountRepo.AutoPauseExpiredAccounts(leaseCtx, time.Now())
	if err != nil {
		s.notifyTick("error", err)
		log.Printf("[AccountExpiry] Auto pause expired accounts failed: %v", err)
		return
	}
	s.notifyTick("success", nil)
	if updated > 0 {
		log.Printf("[AccountExpiry] Auto paused %d expired accounts", updated)
	}
}
