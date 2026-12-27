package service

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

const expiryCheckTimeout = 30 * time.Second

const (
	// paymentOrderExpiryLeaderLockKey gates the periodic reconcile, expiry,
	// fulfillment-recovery, and local-cancellation work sweep so only one
	// instance runs each cycle.
	paymentOrderExpiryLeaderLockKey = "payment:order:expiry:leader"
	// paymentOrderExpiryLeaderLockTTL must exceed the combined reconcile, expiry,
	// fulfillment-recovery, and local-cancellation work timeouts
	// (4 * expiryCheckTimeout) so the lock
	// never expires mid-run.
	paymentOrderExpiryLeaderLockTTL = 4 * time.Minute
)

// PaymentOrderExpiryService periodically expires timed-out payment orders.
type PaymentOrderExpiryService struct {
	paymentSvc *PaymentService
	interval   time.Duration
	stopCh     chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup

	lockCache  LeaderLockCache
	db         *sql.DB
	instanceID string
}

func NewPaymentOrderExpiryService(paymentSvc *PaymentService, interval time.Duration) *PaymentOrderExpiryService {
	return &PaymentOrderExpiryService{
		paymentSvc: paymentSvc,
		interval:   interval,
		stopCh:     make(chan struct{}),
		instanceID: uuid.NewString(),
	}
}

// SetLeaderLock injects the leader-lock cache and DB used to elect a single
// instance for the periodic reconcile/expiry sweep. When both are nil the job
// runs ungated (single-instance / test behavior).
func (s *PaymentOrderExpiryService) SetLeaderLock(lockCache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.lockCache = lockCache
	s.db = db
}

func (s *PaymentOrderExpiryService) Start() {
	if s == nil || s.paymentSvc == nil || s.interval <= 0 {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		s.runOnce()
		for {
			select {
			case <-ticker.C:
				s.runOnce()
			case <-s.stopCh:
				return
			}
		}
	}()
}

func (s *PaymentOrderExpiryService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.wg.Wait()
}

func (s *PaymentOrderExpiryService) runOnce() {
	// Multi-instance guard: only the leader reconciles, expires, and recovers
	// orders per cycle, avoiding N× provider calls and fulfillment races.
	jobCtx, jobCancel := context.WithTimeout(context.Background(), 4*expiryCheckTimeout+10*time.Second)
	defer jobCancel()
	leaseCtx, release, ok := tryAcquireSingletonLeaderLock(jobCtx, s.lockCache, s.db, paymentOrderExpiryLeaderLockKey, s.instanceID, paymentOrderExpiryLeaderLockTTL)
	if !ok {
		return
	}
	defer release()

	reconcileCtx, cancel := context.WithTimeout(leaseCtx, expiryCheckTimeout)
	recovered, err := s.paymentSvc.ReconcilePendingPaymentOrders(reconcileCtx)
	cancel()
	if err != nil {
		slog.Warn("[PaymentOrderExpiry] failed to reconcile pending payment orders", "error", err)
	} else if recovered > 0 {
		slog.Info("[PaymentOrderExpiry] reconciled paid orders", "count", recovered)
	}

	expireCtx, cancel := context.WithTimeout(leaseCtx, expiryCheckTimeout)
	expired, err := s.paymentSvc.ExpireTimedOutOrders(expireCtx)
	cancel()
	if err != nil {
		slog.Error("[PaymentOrderExpiry] failed to expire orders", "error", err)
	} else if expired > 0 {
		slog.Info("[PaymentOrderExpiry] expired timed-out orders", "count", expired)
	}

	recoveryCtx, cancel := context.WithTimeout(leaseCtx, expiryCheckTimeout)
	recoveredFulfillments, err := s.paymentSvc.RecoverPendingPaymentOrderFulfillments(recoveryCtx)
	cancel()
	if err != nil {
		slog.Warn("[PaymentOrderExpiry] failed to recover paid order fulfillments", "error", err)
	} else if recoveredFulfillments > 0 {
		slog.Info("[PaymentOrderExpiry] recovered paid order fulfillments", "count", recoveredFulfillments)
	}

	localCancellationCtx, cancel := context.WithTimeout(leaseCtx, expiryCheckTimeout)
	processedLocalCancellation, err := s.paymentSvc.ReconcileLocalCancellationWork(localCancellationCtx, s.instanceID)
	cancel()
	if err != nil {
		slog.Warn("[PaymentOrderExpiry] failed to reconcile local cancellation work", "processed", processedLocalCancellation, "error", err)
	} else if processedLocalCancellation > 0 {
		slog.Info("[PaymentOrderExpiry] reconciled local cancellation work", "count", processedLocalCancellation)
	}
}
