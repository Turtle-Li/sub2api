package service

import (
	"context"
	"log"
	"sync"
	"time"
)

// DeferredService provides deferred batch update functionality
type DeferredService struct {
	accountRepo AccountRepository
	timingWheel *TimingWheelService
	interval    time.Duration

	flushMu         sync.Mutex
	stopped         bool
	lastUsedUpdates sync.Map
}

// NewDeferredService creates a new DeferredService instance
func NewDeferredService(accountRepo AccountRepository, timingWheel *TimingWheelService, interval time.Duration) *DeferredService {
	return &DeferredService{
		accountRepo: accountRepo,
		timingWheel: timingWheel,
		interval:    interval,
	}
}

// Start starts the deferred service
func (s *DeferredService) Start() {
	s.flushMu.Lock()
	s.stopped = false
	s.flushMu.Unlock()
	s.timingWheel.ScheduleRecurring("deferred:last_used", s.interval, s.flushLastUsed)
	log.Printf("[DeferredService] Started (interval: %v)", s.interval)
}

// Stop stops the deferred service, waiting for any in-flight scheduled flush
// callback to finish before performing one final serialized drain.
func (s *DeferredService) Stop() {
	_ = s.StopWithError()
}

// StopWithError stops the deferred service, waits for any in-flight scheduled
// flush callback, performs one final serialized drain, and returns any final
// persistence error so shutdown orchestration never reports a silent success (M-4).
func (s *DeferredService) StopWithError() error {
	s.timingWheel.Cancel("deferred:last_used")
	s.flushMu.Lock()
	s.stopped = true
	err := s.flushLastUsedLocked(false)
	s.flushMu.Unlock()
	log.Printf("[DeferredService] Service stopped")
	return err
}

func (s *DeferredService) ScheduleLastUsedUpdate(accountID int64) {
	s.lastUsedUpdates.Store(accountID, time.Now())
}

func (s *DeferredService) flushLastUsed() {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	if s.stopped {
		return
	}
	_ = s.flushLastUsedLocked(true)
}

func (s *DeferredService) flushLastUsedLocked(requeueOnError bool) error {
	updates := make(map[int64]time.Time)
	s.lastUsedUpdates.Range(func(key, _ any) bool {
		id, ok := key.(int64)
		if !ok {
			return true
		}
		// M-3: use atomic LoadAndDelete so a concurrent ScheduleLastUsedUpdate
		// writing a newer timestamp between Range and Delete is never discarded.
		raw, loaded := s.lastUsedUpdates.LoadAndDelete(key)
		if !loaded {
			return true
		}
		ts, ok := raw.(time.Time)
		if !ok {
			return true
		}
		updates[id] = ts
		return true
	})

	if len(updates) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := s.accountRepo.BatchUpdateLastUsed(ctx, updates); err != nil {
		log.Printf("[DeferredService] BatchUpdateLastUsed failed (%d accounts): %v", len(updates), err)
		if requeueOnError {
			for id, ts := range updates {
				// Avoid overwriting a newer timestamp scheduled while this flush was in flight.
				s.lastUsedUpdates.LoadOrStore(id, ts)
			}
		}
		return err
	}
	log.Printf("[DeferredService] BatchUpdateLastUsed flushed %d accounts", len(updates))
	return nil
}
