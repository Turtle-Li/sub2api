package service

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

// ProxyExpiryService 周期扫描到期代理并把绑定账号改投备用/直连。
type ProxyExpiryService struct {
	proxyRepo  ProxyRepository
	interval   time.Duration
	leaderLock *singletonJobLock

	mu      sync.Mutex
	onTick  WorkerTickObserver
	started bool
	stopped bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func NewProxyExpiryService(proxyRepo ProxyRepository, interval time.Duration) *ProxyExpiryService {
	return &ProxyExpiryService{proxyRepo: proxyRepo, interval: interval}
}

func (s *ProxyExpiryService) SetLeaderLock(cache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.leaderLock = newStrictSingletonJobLock(cache, db, "proxy-expiry", 30*time.Second)
}

func (s *ProxyExpiryService) SetObserver(fn WorkerTickObserver) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onTick = fn
	s.mu.Unlock()
}

func (s *ProxyExpiryService) notifyTick(outcome string, err error) {
	s.mu.Lock()
	fn := s.onTick
	s.mu.Unlock()
	if fn != nil {
		fn(outcome, err)
	}
}

func (s *ProxyExpiryService) Start() {
	if s == nil || s.proxyRepo == nil || s.interval <= 0 {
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

func (s *ProxyExpiryService) Stop() {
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

func (s *ProxyExpiryService) runOnce() {
	s.runOnceWithContext(context.Background())
}

func (s *ProxyExpiryService) runOnceWithContext(parent context.Context) {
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
	changed, err := s.proxyRepo.SweepExpiredProxies(leaseCtx, time.Now())
	if err != nil {
		s.notifyTick("error", err)
		log.Printf("[ProxyExpiry] sweep expired proxies failed: %v", err)
		return
	}
	s.notifyTick("success", nil)
	if changed > 0 {
		log.Printf("[ProxyExpiry] invalidated routing state for %d accounts while sweeping expired proxies", changed)
	}
}
