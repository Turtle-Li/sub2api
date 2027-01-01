package service

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

const (
	affiliateSettlementLeaderLockKey = "affiliate:auto-settlement:leader"
	affiliateSettlementLeaderLockTTL = 2 * time.Minute
	affiliateSettlementInterval      = time.Minute
	affiliateSettlementBatchSize     = 200
)

type AffiliateSettlementService struct {
	affiliate  *AffiliateService
	interval   time.Duration
	lockCache  LeaderLockCache
	db         *sql.DB
	instanceID string
	ctx        context.Context
	cancel     context.CancelFunc
	stopCh     chan struct{}
	startOnce  sync.Once
	stopOnce   sync.Once
	wg         sync.WaitGroup
}

func NewAffiliateSettlementService(affiliate *AffiliateService, interval time.Duration) *AffiliateSettlementService {
	workerCtx, cancel := context.WithCancel(context.Background())
	return &AffiliateSettlementService{
		affiliate:  affiliate,
		interval:   interval,
		instanceID: uuid.NewString(),
		ctx:        workerCtx,
		cancel:     cancel,
		stopCh:     make(chan struct{}),
	}
}

func (s *AffiliateSettlementService) SetLeaderLock(lockCache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.lockCache = lockCache
	s.db = db
}

func (s *AffiliateSettlementService) Start() {
	if s == nil || s.affiliate == nil || s.interval <= 0 {
		return
	}
	s.startOnce.Do(func() {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			ticker := time.NewTicker(s.interval)
			defer ticker.Stop()
			if err := s.RunOnce(s.ctx); err != nil && s.ctx.Err() == nil {
				slog.Error("affiliate auto settlement", "error", err)
			}
			for {
				select {
				case <-s.stopCh:
					return
				case <-ticker.C:
					if err := s.RunOnce(s.ctx); err != nil && s.ctx.Err() == nil {
						slog.Error("affiliate auto settlement", "error", err)
					}
				}
			}
		}()
	})
}

func (s *AffiliateSettlementService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.stopCh != nil {
			close(s.stopCh)
		}
	})
	s.wg.Wait()
}

func (s *AffiliateSettlementService) RunOnce(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.affiliate == nil || !runtimegate.SharedWorkAllowed() {
		return nil
	}
	jobCtx, cancel := context.WithTimeout(ctx, affiliateSettlementLeaderLockTTL)
	defer cancel()
	leaseCtx, release, acquired := tryAcquireSingletonLeaderLock(
		jobCtx,
		s.lockCache,
		s.db,
		affiliateSettlementLeaderLockKey,
		s.instanceID,
		affiliateSettlementLeaderLockTTL,
	)
	if !acquired {
		return nil
	}
	defer release()

	for runtimegate.SharedWorkAllowed() {
		if err := leaseCtx.Err(); err != nil {
			return err
		}
		n, err := s.affiliate.SettleDueFrozenQuotasBatch(leaseCtx, affiliateSettlementBatchSize)
		if err != nil || n == 0 {
			return err
		}
	}
	return nil
}
