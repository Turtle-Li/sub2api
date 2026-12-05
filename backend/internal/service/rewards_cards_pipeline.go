package service

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"golang.org/x/sync/singleflight"
)

type cardCollectionCache interface {
	GetBytes(ctx context.Context, key string) ([]byte, error)
	SetNX(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
	CompareAndSet(ctx context.Context, fillKey, dataKey, token string, payload []byte, ttlMs int) (int, error)
	Del(ctx context.Context, keys ...string) error
	DelPairs(ctx context.Context, pairs [][2]string) error
}

const (
	cardQueueCapacity = 8192
	cardBatchSize     = 128
	cardClosedBit     = uint64(1) << 63
)

type CardUsageEvent struct {
	UserID          int64
	Amount          float64
	Image           bool
	IdemKey, Detail string
	At              time.Time
	TeamPrincipal   bool
}

type CardDropSink interface{ OfferUsage(CardUsageEvent) }

type cardSinkPointer struct{ p atomic.Pointer[CardDropSink] }

func (p *cardSinkPointer) set(s CardDropSink) {
	if s == nil {
		p.p.Store(nil)
		return
	}
	p.p.Store(&s)
}
func (p *cardSinkPointer) get() CardDropSink {
	if p := p.p.Load(); p != nil {
		return *p
	}
	return nil
}

type CardRoll struct {
	Chance          float64
	IdemKey, Detail string
}

type cardJob struct {
	uid         int64
	source      CardSource
	key, detail string
}

type cardPipelineMetrics struct {
	offered, hits, enqueued, droppedFull, droppedClosed, droppedBreaker, droppedShutdown, capped atomic.Uint64
	persisted, skipped, failed, flushMillis                                                      atomic.Uint64
	lastError                                                                                    atomic.Int64
}

type cardCappedEntry struct{ uid, revision, start, end int64 }

// Direct-mapped, bounded, advisory cache. Collisions only cause a DB cap check;
// revision and local-day boundaries prevent false hits after a config/day change.
type cardCappedCache [1 << 17]atomic.Pointer[cardCappedEntry]

func (c *cardCappedCache) slot(uid int64) *atomic.Pointer[cardCappedEntry] {
	return &c[(uint64(uid)*11400714819323198485)>>(64-17)]
}

func (c *cardCappedCache) has(uid int64, snap *cardSnapshot, now int64) bool {
	e := c.slot(uid).Load()
	return e != nil && e.uid == uid && e.revision == snap.revision && now >= e.start && now < e.end
}

type CardCollectionService struct {
	db                            *sql.DB
	cache                         cardCollectionCache
	snap                          atomic.Pointer[cardSnapshot]
	queue                         chan cardJob
	admission                     atomic.Uint64
	stopping, producersDone, done chan struct{}
	stopOnce                      sync.Once
	workerCancel                  context.CancelFunc
	pollCancel                    context.CancelFunc
	pollDone                      chan struct{}
	metrics                       cardPipelineMetrics
	breakerUntil                  atomic.Int64
	capped                        *cardCappedCache
	fill                          singleflight.Group
	instanceID                    string
	collectorStats                atomic.Pointer[cardCollectorCache]
	collectors                    singleflight.Group
}

func newCardCollectionServiceWithCache(db *sql.DB, cache cardCollectionCache, capacity int) *CardCollectionService {
	return &CardCollectionService{db: db, cache: cache, queue: make(chan cardJob, capacity), stopping: make(chan struct{}), producersDone: make(chan struct{}, 1), done: make(chan struct{}), pollDone: make(chan struct{}), capped: new(cardCappedCache), instanceID: uuid.NewString()}
}

func (s *CardCollectionService) start() {
	s.startMode(true)
}

func (s *CardCollectionService) startMode(writeDrops bool) {
	pollCtx, pollCancel := context.WithCancel(context.Background())
	s.pollCancel = pollCancel
	if err := s.reload(pollCtx, true); err != nil {
		slog.Warn("card collection snapshot unavailable", "error", err)
	}
	if writeDrops {
		ctx, cancel := context.WithCancel(context.Background())
		s.workerCancel = cancel
		go s.runCardWorker(ctx)
	} else {
		s.admission.Or(cardClosedBit)
	}
	go func() {
		defer close(s.pollDone)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				if err := s.reload(pollCtx, false); err != nil && pollCtx.Err() == nil {
					slog.Warn("reload card collection snapshot", "error", err)
				}
			}
		}
	}()
}

// OfferUsage does not touch the DB, Redis, logger, or a mutex, even on overflow.
// The queue is never closed; an atomic admission gate fences shutdown.
func (s *CardCollectionService) OfferUsage(ev CardUsageEvent) {
	s.metrics.offered.Add(1)
	snap := s.snap.Load()
	if snap == nil || !snap.usageEnabled || ev.TeamPrincipal || ev.UserID <= 0 || ev.IdemKey == "" {
		return
	}
	if p := snap.usageChance(ev.Amount, ev.Image); p <= 0 || rand.Float64() >= p {
		return
	}
	s.metrics.hits.Add(1)
	now := ev.At.Unix()
	if ev.At.IsZero() {
		now = time.Now().Unix()
	}
	if snap.cfg.Sources.API.AfterCapMultiplier == 0 && s.capped.has(ev.UserID, snap, now) {
		s.metrics.capped.Add(1)
		return
	}
	if s.breakerOpen(time.Now()) {
		s.metrics.droppedBreaker.Add(1)
		return
	}
	source := cardAPI
	if ev.Image {
		source = cardImage
	}
	s.offer(cardJob{uid: ev.UserID, source: source, key: ev.IdemKey, detail: ev.Detail})
}

func (s *CardCollectionService) offer(job cardJob) {
	for {
		prev := s.admission.Load()
		if prev&cardClosedBit != 0 {
			s.metrics.droppedClosed.Add(1)
			return
		}
		if s.admission.CompareAndSwap(prev, prev+1) {
			break
		}
	}
	select {
	case s.queue <- job:
		s.metrics.enqueued.Add(1)
	default:
		s.metrics.droppedFull.Add(1)
	}
	if s.admission.Add(^uint64(0)) == cardClosedBit {
		select {
		case s.producersDone <- struct{}{}:
		default:
		}
	}
}

func (s *CardCollectionService) breakerOpen(now time.Time) bool {
	return s.breakerUntil.Load() > now.UnixNano()
}

func (s *CardCollectionService) Stop() {
	if s == nil || s.pollCancel == nil {
		return
	}
	s.stopOnce.Do(func() {
		s.admission.Or(cardClosedBit)
		close(s.stopping)
		s.pollCancel()
		if s.workerCancel != nil {
			timer := time.AfterFunc(5*time.Second, s.workerCancel)
			<-s.done
			timer.Stop()
			s.workerCancel()
		}
		<-s.pollDone
	})
}

func (s *CardCollectionService) runCardWorker(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	logTicker := time.NewTicker(time.Minute)
	defer logTicker.Stop()
	var lastFull uint64
	batch := make([]cardJob, 0, cardBatchSize)
	failures := 0
	flush := func() {
		if len(batch) == 0 {
			return
		}
		s.flushCardBatch(ctx, batch, &failures)
		clear(batch)
		batch = batch[:0]
	}
	for {
		select {
		case job := <-s.queue:
			batch = append(batch, job)
			if len(batch) == cardBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-logTicker.C:
			if n := s.metrics.droppedFull.Load(); n != lastFull {
				slog.Warn("card drop queue full", "dropped", n-lastFull)
				lastFull = n
			}
		case <-s.stopping:
			if s.admission.Load() != cardClosedBit {
				<-s.producersDone
			}
			for len(s.queue) > 0 && ctx.Err() == nil {
				batch = append(batch, <-s.queue)
				if len(batch) == cardBatchSize {
					flush()
				}
			}
			flush()
			for len(s.queue) > 0 {
				<-s.queue
				s.metrics.droppedShutdown.Add(1)
			}
			if n := s.metrics.droppedShutdown.Load(); n > 0 {
				slog.Warn("card drop shutdown deadline exceeded", "dropped", n)
			}
			return
		}
	}
}

func cardTransient(err error) bool {
	var pg *pq.Error
	if !errors.As(err, &pg) {
		return false
	}
	switch pg.Code {
	case "40001", "40P01", "55P03":
		return true
	}
	return false
}

func (s *CardCollectionService) flushCardBatch(ctx context.Context, batch []cardJob, failures *int) {
	start := time.Now()
	defer func() { s.metrics.flushMillis.Store(uint64(time.Since(start).Milliseconds())) }()
	pending := make([]int64, 0, len(batch))
	var firstCommitted time.Time
	flushInvalidations := func() {
		s.invalidateCardViews(ctx, pending)
		pending = pending[:0]
	}
	defer flushInvalidations()
	invalidate := func(_ context.Context, uid int64) {
		if len(pending) == 0 {
			firstCommitted = time.Now()
		}
		pending = append(pending, uid)
	}
	sort.SliceStable(batch, func(i, j int) bool { return batch[i].uid < batch[j].uid })
	for i := 0; i < len(batch); {
		j := i + 1
		for j < len(batch) && batch[j].uid == batch[i].uid {
			j++
		}
		if ctx.Err() != nil {
			s.metrics.droppedShutdown.Add(uint64(len(batch) - i))
			return
		}
		if s.breakerOpen(time.Now()) {
			s.metrics.droppedBreaker.Add(uint64(len(batch) - i))
			return
		}
		if len(pending) > 0 && time.Since(firstCommitted) >= 250*time.Millisecond {
			flushInvalidations()
		}
		_, err := s.persistCardJobsWithInvalidation(ctx, batch[i:j], invalidate)
		if cardTransient(err) {
			flushInvalidations()
			t := time.NewTimer(50 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
			case <-t.C:
				_, err = s.persistCardJobsWithInvalidation(ctx, batch[i:j], invalidate)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				s.metrics.droppedShutdown.Add(uint64(len(batch) - i))
				return
			}
			s.metrics.failed.Add(1)
			s.metrics.lastError.Store(time.Now().Unix())
			*failures++
			if *failures >= 5 {
				s.breakerUntil.Store(time.Now().Add(30 * time.Second).UnixNano())
			}
		} else {
			*failures = 0
			s.breakerUntil.Store(0)
		}
		i = j
	}
}
