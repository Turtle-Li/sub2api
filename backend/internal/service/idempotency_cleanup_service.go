package service

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// IdempotencyCleanupService 定期清理已过期的幂等记录，避免表无限增长。
type IdempotencyCleanupService struct {
	repo       IdempotencyRepository
	interval   time.Duration
	batch      int
	leaderLock *singletonJobLock

	mu      sync.Mutex
	onTick  WorkerTickObserver
	started bool
	stopped bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func NewIdempotencyCleanupService(repo IdempotencyRepository, cfg *config.Config) *IdempotencyCleanupService {
	interval := 60 * time.Second
	batch := 500
	if cfg != nil {
		if cfg.Idempotency.CleanupIntervalSeconds > 0 {
			interval = time.Duration(cfg.Idempotency.CleanupIntervalSeconds) * time.Second
		}
		if cfg.Idempotency.CleanupBatchSize > 0 {
			batch = cfg.Idempotency.CleanupBatchSize
		}
	}
	return &IdempotencyCleanupService{
		repo:     repo,
		interval: interval,
		batch:    batch,
	}
}

func (s *IdempotencyCleanupService) SetLeaderLock(cache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.leaderLock = newStrictSingletonJobLock(cache, db, "idempotency-cleanup", 30*time.Second)
}

func (s *IdempotencyCleanupService) SetObserver(fn WorkerTickObserver) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onTick = fn
	s.mu.Unlock()
}

func (s *IdempotencyCleanupService) notifyTick(outcome string, err error) {
	s.mu.Lock()
	fn := s.onTick
	s.mu.Unlock()
	if fn != nil {
		fn(outcome, err)
	}
}

func (s *IdempotencyCleanupService) Start() {
	if s == nil || s.repo == nil {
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

	logger.LegacyPrintf("service.idempotency_cleanup", "[IdempotencyCleanup] started interval=%s batch=%d", s.interval, s.batch)
	go s.runLoop(runCtx)
}

func (s *IdempotencyCleanupService) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	wasStopped := s.stopped
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if !wasStopped {
		logger.LegacyPrintf("service.idempotency_cleanup", "[IdempotencyCleanup] stopped")
	}
	s.wg.Wait()
}

func (s *IdempotencyCleanupService) runLoop(runCtx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	// 启动后先清理一轮，防止重启后积压。
	if runCtx.Err() == nil {
		s.cleanupOnceWithContext(runCtx)
	}

	for {
		select {
		case <-ticker.C:
			s.cleanupOnceWithContext(runCtx)
		case <-runCtx.Done():
			return
		}
	}
}

func (s *IdempotencyCleanupService) cleanupOnce() {
	s.cleanupOnceWithContext(context.Background())
}

func (s *IdempotencyCleanupService) cleanupOnceWithContext(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()

	leaseCtx, release, outcome, lockErr := s.leaderLock.tryWithOutcome(ctx)
	if outcome != lockOutcomeAcquired {
		s.notifyTick(string(outcome), lockErr)
		return
	}
	defer release()

	deleted, err := s.repo.DeleteExpired(leaseCtx, time.Now(), s.batch)
	if err != nil {
		s.notifyTick("error", err)
		logger.LegacyPrintf("service.idempotency_cleanup", "[IdempotencyCleanup] cleanup failed err=%v", err)
		return
	}
	s.notifyTick("success", nil)
	if deleted > 0 {
		logger.LegacyPrintf("service.idempotency_cleanup", "[IdempotencyCleanup] cleaned expired records count=%d", deleted)
	}
}
