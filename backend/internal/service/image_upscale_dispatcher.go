package service

import (
	"context"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	dispatcherDefaultMini2KEmaSec     = 18.0
	dispatcherDefaultMini4KEmaSec     = 30.0
	dispatcherDefaultColabBootEmaSec  = 35.0
	dispatcherDefaultColabWarm2KEma   = 11.0
	dispatcherDefaultColabWarm4KEma   = 18.0
	dispatcherEMAAlpha                = 0.3
	dispatcherEMAMinSec               = 2.0
	dispatcherEMAMaxSec               = 180.0
	dispatcherMiniStallFactor         = 2.5
	dispatcherMiniStallMinSec         = 45.0
	dispatcherWarmCacheDefaultSec     = 540.0
	dispatcherWarmBusyFallbackSec     = 120.0
	dispatcherWarmCacheSafetyMargin   = 10.0
	dispatcherPrewarmBackoffDuration  = 30 * time.Second
	dispatcherPrewarmPollInterval     = 3 * time.Second
	dispatcherPrewarmMaxWaitDuration  = 65 * time.Second
)

type dispatchTarget uint8

const (
	dispatchGrantNone dispatchTarget = iota
	dispatchGrantMini
	dispatchGrantColab
	dispatchGrantAliyun
)

type dispatchGrant struct {
	target          dispatchTarget
	colabColdHint   bool
	acquiredPermit  bool
	inFlightTokenID uint64
}

type centralUpscaleWaiter struct {
	ready           chan dispatchGrant
	class           imageUpscaleWorkClass
	scaleHint       int
	eligibleMini    bool
	eligibleColab   bool
	hasSourcePermit bool
	requeueHead     bool
	granted         bool
	enqueuedAt      time.Time
}

type activeExecution struct {
	id        uint64
	startedAt time.Time
	scaleHint int
}

// UpscaleDispatcherEMA reports live smoothed latency estimates used by the Makespan scheduler.
type UpscaleDispatcherEMA struct {
	Mini2KSec      float64 `json:"mini_2k_sec"`
	Mini4KSec      float64 `json:"mini_4k_sec"`
	ColabBootSec   float64 `json:"colab_boot_sec"`
	ColabWarm2KSec float64 `json:"colab_warm_2k_sec"`
	ColabWarm4KSec float64 `json:"colab_warm_4k_sec"`
}

// UpscaleMakespanDecision records the latest discrete list-scheduling decision for observability.
type UpscaleMakespanDecision struct {
	At                *time.Time `json:"at,omitempty"`
	Action            string     `json:"action"`
	MiniMakespanSec   float64    `json:"mini_makespan_sec"`
	HybridMakespanSec float64    `json:"hybrid_makespan_sec"`
	SavingSec         float64    `json:"saving_sec"`
	MiniOnlyQueued    int        `json:"mini_only_queued"`
	ColabOnlyQueued   int        `json:"colab_only_queued"`
	FlexibleQueued    int        `json:"flexible_queued"`
	MiniStalled       bool       `json:"mini_stalled"`
}

// UpscaleDispatcherSnapshot exposes live state of the central work-stealing dispatcher.
type UpscaleDispatcherSnapshot struct {
	Enabled                 bool                    `json:"enabled"`
	CentralQueueDepth       int                     `json:"central_queue_depth"`
	CentralQueueInteractive int                     `json:"central_queue_interactive"`
	CentralQueueBatch       int                     `json:"central_queue_batch"`
	CentralQueueRequeue     int                     `json:"central_queue_requeue"`
	CentralMaxQueue         int                     `json:"central_max_queue"`
	SourcePermitsInUse      int                     `json:"source_permits_in_use"`
	SourcePermitsMax        int                     `json:"source_permits_max"`
	MiniInFlight            int                     `json:"mini_in_flight"`
	MiniMaxConcurrent       int                     `json:"mini_max_concurrent"`
	ColabInFlight           int                     `json:"colab_in_flight"`
	ColabMaxConcurrent      int                     `json:"colab_max_concurrent"`
	ColabWarmCached         bool                    `json:"colab_warm_cached"`
	ColabWarmRemainingSec   float64                 `json:"colab_warm_remaining_sec"`
	ColabPrewarming         bool                    `json:"colab_prewarming"`
	PrewarmBackoffSec       float64                 `json:"prewarm_backoff_sec"`
	PrewarmTriggersTotal    int64                   `json:"prewarm_triggers_total"`
	MinSavingSec            float64                 `json:"min_saving_sec"`
	EMA                     UpscaleDispatcherEMA    `json:"ema"`
	LastDecision            UpscaleMakespanDecision `json:"last_decision"`
}

type centralUpscaleDispatcher struct {
	mu sync.Mutex

	requeueQueue     []*centralUpscaleWaiter
	interactiveQueue []*centralUpscaleWaiter
	batchQueue       []*centralUpscaleWaiter
	interactiveBurst int

	miniMax            int
	colabMax           int
	miniInFlight       []activeExecution
	colabInFlight      []activeExecution
	nextExecID         uint64
	sourcePermitsInUse int
	maxSourcePermits   int
	maxQueue           int
	minSavingSec       float64

	emaMini2K      float64
	emaMini4K      float64
	emaColabBoot   float64
	emaColabWarm2K float64
	emaColabWarm4K float64

	colabWarmUntil        time.Time
	colabPrewarming       bool
	colabPrewarmStartedAt time.Time
	prewarmBackoffUntil   time.Time
	prewarmTriggersTotal  int64
	lastDecision          UpscaleMakespanDecision

	now                 func() time.Time
	isColabCircuitOpen  func() bool
	onRemoteCooldown    func(cooldownSec float64)
	triggerPrewarm      func(context.Context) (*colabPoolStatusSnapshot, int, error)
	fetchStatus         func(context.Context) (*colabPoolStatusSnapshot, int, error)
	prewarmPollInterval time.Duration
	prewarmMaxWait      time.Duration
}

func newCentralUpscaleDispatcher(
	cfg config.ImageUpscaleConfig,
	miniMax, colabMax int,
	isCircuitOpen func() bool,
	onRemoteCooldown func(float64),
	triggerPrewarm func(context.Context) (*colabPoolStatusSnapshot, int, error),
	fetchStatus func(context.Context) (*colabPoolStatusSnapshot, int, error),
) *centralUpscaleDispatcher {
	if miniMax < 1 {
		miniMax = 1
	}
	if colabMax < 1 {
		colabMax = 1
	}
	maxQueue := cfg.CentralMaxQueue
	if maxQueue <= 0 {
		maxQueue = 32
	}
	minSaving := float64(cfg.ColabMinSavingSeconds)
	if minSaving < 0 {
		minSaving = 0
	}
	return &centralUpscaleDispatcher{
		miniMax:             miniMax,
		colabMax:            colabMax,
		maxSourcePermits:    miniMax + colabMax + 2,
		maxQueue:            maxQueue,
		minSavingSec:        minSaving,
		emaMini2K:           dispatcherDefaultMini2KEmaSec,
		emaMini4K:           dispatcherDefaultMini4KEmaSec,
		emaColabBoot:        dispatcherDefaultColabBootEmaSec,
		emaColabWarm2K:      dispatcherDefaultColabWarm2KEma,
		emaColabWarm4K:      dispatcherDefaultColabWarm4KEma,
		now:                 time.Now,
		isColabCircuitOpen:  isCircuitOpen,
		onRemoteCooldown:    onRemoteCooldown,
		triggerPrewarm:      triggerPrewarm,
		fetchStatus:         fetchStatus,
		prewarmPollInterval: dispatcherPrewarmPollInterval,
		prewarmMaxWait:      dispatcherPrewarmMaxWaitDuration,
	}
}

func normalizeScaleHint(scale int, tier string) int {
	if scale == 4 {
		return 4
	}
	if scale == 2 {
		return 2
	}
	if derived, ok := RequestedImageUpscaleScale(tier); ok && derived == 4 {
		return 4
	}
	return 2
}

func (d *centralUpscaleDispatcher) nowTime() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *centralUpscaleDispatcher) circuitOpen() bool {
	if d.isColabCircuitOpen != nil {
		return d.isColabCircuitOpen()
	}
	return false
}

// acquire enqueues a request in the central queue and blocks the caller goroutine
// until granted Mini, Colab, or Aliyun fallback (or ctx cancellation / backpressure).
func (d *centralUpscaleDispatcher) acquire(
	ctx context.Context,
	class imageUpscaleWorkClass,
	scaleHint int,
	eligibleMini, eligibleColab bool,
	hasSourcePermit bool,
	requeueHead bool,
) (dispatchGrant, error) {
	if err := ctx.Err(); err != nil {
		return dispatchGrant{}, imageUpscaleError("QUEUE_TIMEOUT", 0, true, err)
	}
	scaleHint = normalizeScaleHint(scaleHint, "")
	waiter := &centralUpscaleWaiter{
		ready:           make(chan dispatchGrant, 1),
		class:           class,
		scaleHint:       scaleHint,
		eligibleMini:    eligibleMini,
		eligibleColab:   eligibleColab,
		hasSourcePermit: hasSourcePermit,
		requeueHead:     requeueHead,
		enqueuedAt:      d.nowTime(),
	}

	var startPrewarm bool
	d.mu.Lock()
	if !requeueHead {
		if len(d.interactiveQueue)+len(d.batchQueue) >= d.maxQueue {
			// Check whether an immediate grant is possible before rejecting with backpressure.
			if !d.canGrantImmediatelyLocked(waiter) {
				d.mu.Unlock()
				return dispatchGrant{}, imageUpscaleError("BACKPRESSURE", http.StatusTooManyRequests, true, nil)
			}
		}
	}
	d.enqueueLocked(waiter)
	startPrewarm = d.scheduleLocked()
	d.mu.Unlock()

	if startPrewarm {
		go d.runPrewarm()
	}

	select {
	case grant := <-waiter.ready:
		return grant, nil
	case <-ctx.Done():
		var granted dispatchGrant
		var wasGranted bool
		d.mu.Lock()
		if waiter.granted {
			wasGranted = true
		} else {
			d.removeWaiterLocked(waiter)
		}
		d.mu.Unlock()

		if wasGranted {
			granted = <-waiter.ready
			// Return the granted slot/permit cleanly so nothing leaks on race cancellation.
			switch granted.target {
			case dispatchGrantMini:
				d.releaseMini(granted.inFlightTokenID, granted.acquiredPermit)
			case dispatchGrantColab:
				d.releaseColab(granted.inFlightTokenID, granted.acquiredPermit)
			default:
				if granted.acquiredPermit {
					d.releaseSourcePermit()
				}
			}
		}
		return dispatchGrant{}, imageUpscaleError("QUEUE_TIMEOUT", 0, true, ctx.Err())
	}
}

func (d *centralUpscaleDispatcher) canGrantImmediatelyLocked(w *centralUpscaleWaiter) bool {
	circuitOpen := d.circuitOpen()
	if !w.eligibleMini && (!w.eligibleColab || circuitOpen) {
		return true
	}
	if !w.hasSourcePermit && d.sourcePermitsInUse >= d.maxSourcePermits {
		return false
	}
	if w.eligibleMini && len(d.miniInFlight) < d.miniMax && len(d.requeueQueue) == 0 && len(d.interactiveQueue) == 0 && len(d.batchQueue) == 0 {
		return true
	}
	if w.eligibleColab && !circuitOpen && len(d.colabInFlight) < d.colabMax {
		if d.nowTime().Before(d.colabWarmUntil) || !w.eligibleMini {
			return true
		}
	}
	return false
}

func (d *centralUpscaleDispatcher) enqueueLocked(w *centralUpscaleWaiter) {
	switch {
	case w.requeueHead:
		d.requeueQueue = append(d.requeueQueue, w)
	case w.class == imageUpscaleWorkBatch:
		d.batchQueue = append(d.batchQueue, w)
	default:
		d.interactiveQueue = append(d.interactiveQueue, w)
	}
}

func (d *centralUpscaleDispatcher) removeWaiterLocked(target *centralUpscaleWaiter) bool {
	for _, q := range []*[]*centralUpscaleWaiter{&d.requeueQueue, &d.interactiveQueue, &d.batchQueue} {
		list := *q
		for i, w := range list {
			if w == target {
				copy(list[i:], list[i+1:])
				list[len(list)-1] = nil
				*q = list[:len(list)-1]
				return true
			}
		}
	}
	return false
}

// scheduleLocked enforces the non-stranding invariant, assigns idle Mini and Colab
// slots atomically with sourcePermitsInUse, and evaluates discrete Makespan prewarm.
// Returns true if the caller must spawn a single-flight prewarm goroutine after unlocking.
func (d *centralUpscaleDispatcher) scheduleLocked() bool {
	now := d.nowTime()
	circuitOpen := d.circuitOpen()

	// 1. Non-stranding invariant (P0-2): any waiter with no remaining eligible
	// provider (e.g., Mini already failed/ineligible and Colab ineligible or circuit open)
	// immediately receives grantAliyun so it never hangs waiting on a closed circuit.
	d.drainStrandedWaitersLocked(circuitOpen)

	// 2. Assign idle Mini slots.
	for len(d.miniInFlight) < d.miniMax {
		w := d.popEligibleLocked(func(cand *centralUpscaleWaiter) bool {
			return cand.eligibleMini && (cand.hasSourcePermit || d.sourcePermitsInUse < d.maxSourcePermits)
		})
		if w == nil {
			break
		}
		acquiredPermit := false
		if !w.hasSourcePermit {
			d.sourcePermitsInUse++
			w.hasSourcePermit = true
			acquiredPermit = true
		}
		d.nextExecID++
		tokenID := d.nextExecID
		d.miniInFlight = append(d.miniInFlight, activeExecution{
			id:        tokenID,
			startedAt: now,
			scaleHint: w.scaleHint,
		})
		w.granted = true
		w.ready <- dispatchGrant{
			target:          dispatchGrantMini,
			acquiredPermit:  acquiredPermit,
			inFlightTokenID: tokenID,
		}
	}

	// 3. Assign idle Colab slots (warm work-stealing OR cold direct fallback for Colab-only waiters).
	if !circuitOpen {
		warm := now.Before(d.colabWarmUntil)
		for len(d.colabInFlight) < d.colabMax {
			var w *centralUpscaleWaiter
			coldHint := false
			if warm {
				w = d.popEligibleLocked(func(cand *centralUpscaleWaiter) bool {
					return cand.eligibleColab && (cand.hasSourcePermit || d.sourcePermitsInUse < d.maxSourcePermits)
				})
			} else {
				// While cold, only dispatch tasks that cannot use Mini (e.g. Mini failed fallback);
				// flexible tasks stay in the central queue so Mini keeps draining while T4 prewarms.
				w = d.popEligibleLocked(func(cand *centralUpscaleWaiter) bool {
					return !cand.eligibleMini && cand.eligibleColab && (cand.hasSourcePermit || d.sourcePermitsInUse < d.maxSourcePermits)
				})
				coldHint = true
			}
			if w == nil {
				break
			}
			acquiredPermit := false
			if !w.hasSourcePermit {
				d.sourcePermitsInUse++
				w.hasSourcePermit = true
				acquiredPermit = true
			}
			d.nextExecID++
			tokenID := d.nextExecID
			d.colabInFlight = append(d.colabInFlight, activeExecution{
				id:        tokenID,
				startedAt: now,
				scaleHint: w.scaleHint,
			})
			if warm && d.lastDecision.Action == "" {
				decisionAt := now.UTC()
				d.lastDecision = UpscaleMakespanDecision{
					At:     &decisionAt,
					Action: "warm_steal",
				}
			}
			w.granted = true
			w.ready <- dispatchGrant{
				target:          dispatchGrantColab,
				colabColdHint:   coldHint,
				acquiredPermit:  acquiredPermit,
				inFlightTokenID: tokenID,
			}
		}
	}

	// 4. Evaluate discrete list-scheduling Makespan to decide async prewarm.
	return d.evaluatePrewarmLocked(now, circuitOpen)
}

func (d *centralUpscaleDispatcher) drainStrandedWaitersLocked(circuitOpen bool) {
	for _, q := range []*[]*centralUpscaleWaiter{&d.requeueQueue, &d.interactiveQueue, &d.batchQueue} {
		list := *q
		kept := list[:0]
		for _, w := range list {
			if !w.eligibleMini && (!w.eligibleColab || circuitOpen) {
				w.granted = true
				w.ready <- dispatchGrant{target: dispatchGrantAliyun}
				continue
			}
			kept = append(kept, w)
		}
		for i := len(kept); i < len(list); i++ {
			list[i] = nil
		}
		*q = kept
	}
}

func (d *centralUpscaleDispatcher) popEligibleLocked(match func(*centralUpscaleWaiter) bool) *centralUpscaleWaiter {
	// Requeued handoff waiters hold source permits and always have top priority.
	if w := popFirstMatch(&d.requeueQueue, match); w != nil {
		return w
	}
	preferInteractive := len(d.interactiveQueue) > 0 && (len(d.batchQueue) == 0 || d.interactiveBurst < imageUpscaleInteractiveBurst)
	if preferInteractive {
		if w := popFirstMatch(&d.interactiveQueue, match); w != nil {
			d.recordGrantedClassLocked(w.class)
			return w
		}
		if w := popFirstMatch(&d.batchQueue, match); w != nil {
			d.recordGrantedClassLocked(w.class)
			return w
		}
		return nil
	}
	if w := popFirstMatch(&d.batchQueue, match); w != nil {
		d.recordGrantedClassLocked(w.class)
		return w
	}
	if w := popFirstMatch(&d.interactiveQueue, match); w != nil {
		d.recordGrantedClassLocked(w.class)
		return w
	}
	return nil
}

func popFirstMatch(q *[]*centralUpscaleWaiter, match func(*centralUpscaleWaiter) bool) *centralUpscaleWaiter {
	list := *q
	for i, w := range list {
		if match(w) {
			copy(list[i:], list[i+1:])
			list[len(list)-1] = nil
			*q = list[:len(list)-1]
			return w
		}
	}
	return nil
}

func (d *centralUpscaleDispatcher) recordGrantedClassLocked(class imageUpscaleWorkClass) {
	if class == imageUpscaleWorkBatch {
		d.interactiveBurst = 0
		return
	}
	if d.interactiveBurst < imageUpscaleInteractiveBurst {
		d.interactiveBurst++
	}
}

func (d *centralUpscaleDispatcher) evaluatePrewarmLocked(now time.Time, circuitOpen bool) bool {
	if d.triggerPrewarm == nil {
		return false
	}
	totalQueued := len(d.requeueQueue) + len(d.interactiveQueue) + len(d.batchQueue)
	if totalQueued == 0 {
		return false
	}
	if circuitOpen {
		decisionAt := now.UTC()
		d.lastDecision = UpscaleMakespanDecision{
			At:     &decisionAt,
			Action: "cooldown_skip",
		}
		return false
	}
	if now.Before(d.colabWarmUntil) || d.colabPrewarming || now.Before(d.prewarmBackoffUntil) {
		return false
	}

	var queued []*centralUpscaleWaiter
	queued = append(queued, d.requeueQueue...)
	queued = append(queued, d.interactiveQueue...)
	queued = append(queued, d.batchQueue...)

	miniOnly, colabOnly, flexible := 0, 0, 0
	for _, w := range queued {
		switch {
		case w.eligibleMini && w.eligibleColab:
			flexible++
		case w.eligibleMini:
			miniOnly++
		case w.eligibleColab:
			colabOnly++
		}
	}
	if flexible == 0 {
		return false
	}

	// Build Mini initial finish-time vector and detect stalled Mini executions.
	miniReady := make([]float64, d.miniMax)
	miniStalled := false
	for idx := 0; idx < len(d.miniInFlight) && idx < d.miniMax; idx++ {
		exec := d.miniInFlight[idx]
		est := d.emaMiniSecLocked(exec.scaleHint)
		elapsed := now.Sub(exec.startedAt).Seconds()
		if elapsed < 0 {
			elapsed = 0
		}
		stallThreshold := math.Max(dispatcherMiniStallFactor*est, dispatcherMiniStallMinSec)
		if elapsed > stallThreshold {
			miniStalled = true
			miniReady[idx] = math.Max(est, dispatcherMiniStallMinSec)
		} else {
			miniReady[idx] = math.Max(est-elapsed, dispatcherEMAMinSec)
		}
	}

	// Scenario 1: Pure Mini list scheduling for all mini-eligible queued tasks.
	pureMini := append([]float64(nil), miniReady...)
	for _, w := range queued {
		if !w.eligibleMini {
			continue
		}
		slotIdx := minFloatIndex(pureMini)
		pureMini[slotIdx] += d.emaMiniSecLocked(w.scaleHint)
	}
	tMiniOnly := maxFloatValue(pureMini)

	// Scenario 2: Hybrid Mini + Colab discrete list scheduling.
	hybridMini := append([]float64(nil), miniReady...)
	hybridColab := make([]float64, d.colabMax)
	for i := range hybridColab {
		hybridColab[i] = d.emaColabBoot
	}
	// Account for any already in-flight Colab cold job.
	for idx := 0; idx < len(d.colabInFlight) && idx < d.colabMax; idx++ {
		exec := d.colabInFlight[idx]
		est := d.emaColabBoot + d.emaColabWarmSecLocked(exec.scaleHint)
		elapsed := math.Max(0, now.Sub(exec.startedAt).Seconds())
		hybridColab[idx] = math.Max(est-elapsed, dispatcherEMAMinSec)
	}
	colabAssigned := false
	for _, w := range queued {
		if !w.eligibleMini && !w.eligibleColab {
			continue
		}
		if !w.eligibleColab {
			mIdx := minFloatIndex(hybridMini)
			hybridMini[mIdx] += d.emaMiniSecLocked(w.scaleHint)
			continue
		}
		if !w.eligibleMini {
			cIdx := minFloatIndex(hybridColab)
			hybridColab[cIdx] += d.emaColabWarmSecLocked(w.scaleHint)
			colabAssigned = true
			continue
		}
		mIdx := minFloatIndex(hybridMini)
		cIdx := minFloatIndex(hybridColab)
		finishMini := hybridMini[mIdx] + d.emaMiniSecLocked(w.scaleHint)
		finishColab := hybridColab[cIdx] + d.emaColabWarmSecLocked(w.scaleHint)
		if finishColab < finishMini {
			hybridColab[cIdx] = finishColab
			colabAssigned = true
		} else {
			hybridMini[mIdx] = finishMini
		}
	}

	tHybrid := maxFloatValue(hybridMini)
	if colabAssigned {
		tHybrid = math.Max(tHybrid, maxFloatValue(hybridColab))
	} else {
		tHybrid = tMiniOnly
	}
	saving := math.Max(0, tMiniOnly-tHybrid)

	decisionAt := now.UTC()
	action := "mini_only"
	shouldPrewarm := (colabAssigned && saving >= d.minSavingSec) || miniStalled
	if shouldPrewarm {
		action = "prewarm"
		d.colabPrewarming = true
		d.colabPrewarmStartedAt = now
		d.prewarmTriggersTotal++
	}
	d.lastDecision = UpscaleMakespanDecision{
		At:                &decisionAt,
		Action:            action,
		MiniMakespanSec:   roundTenths(tMiniOnly),
		HybridMakespanSec: roundTenths(tHybrid),
		SavingSec:         roundTenths(saving),
		MiniOnlyQueued:    miniOnly,
		ColabOnlyQueued:   colabOnly,
		FlexibleQueued:    flexible,
		MiniStalled:       miniStalled,
	}
	return shouldPrewarm
}

func (d *centralUpscaleDispatcher) runPrewarm() {
	ctx, cancel := context.WithTimeout(context.Background(), d.prewarmMaxWait)
	defer cancel()

	var setBackoff bool
	defer func() {
		var startAgain bool
		d.mu.Lock()
		d.colabPrewarming = false
		if setBackoff {
			d.prewarmBackoffUntil = d.nowTime().Add(dispatcherPrewarmBackoffDuration)
		}
		startAgain = d.scheduleLocked()
		d.mu.Unlock()
		if startAgain {
			go d.runPrewarm()
		}
	}()

	snap, statusCode, err := d.triggerPrewarm(ctx)
	if err != nil {
		code := upscaleFailureCode(err)
		logger.L().Warn("image_upscale.colab_prewarm_failed", zap.Int("status", statusCode), zap.String("code", code))
		if code == "COLAB_COOLDOWN" && d.onRemoteCooldown != nil {
			d.onRemoteCooldown(90.0)
		}
		setBackoff = true
		return
	}
	if snap != nil {
		if done, backoff := d.handlePrewarmSnapshot(snap, statusCode == http.StatusOK); done {
			setBackoff = backoff
			return
		}
	}
	if d.fetchStatus == nil {
		setBackoff = true
		return
	}

	pollInterval := d.prewarmPollInterval
	if pollInterval <= 0 {
		pollInterval = dispatcherPrewarmPollInterval
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.L().Warn("image_upscale.colab_prewarm_timeout")
			setBackoff = true
			return
		case <-ticker.C:
			st, _, stErr := d.fetchStatus(ctx)
			if stErr != nil || st == nil {
				continue
			}
			if done, backoff := d.handlePrewarmSnapshot(st, false); done {
				setBackoff = backoff
				return
			}
		}
	}
}

func (d *centralUpscaleDispatcher) handlePrewarmSnapshot(snap *colabPoolStatusSnapshot, wasImmediate200 bool) (done bool, backoff bool) {
	if snap == nil {
		return false, false
	}
	switch snap.State {
	case "warm":
		d.mu.Lock()
		now := d.nowTime()
		warmSet := d.applyRemoteWarmStatusLocked(now, snap)
		if warmSet && !wasImmediate200 && !d.colabPrewarmStartedAt.IsZero() {
			bootSec := now.Sub(d.colabPrewarmStartedAt).Seconds()
			if bootSec >= 5.0 {
				d.emaColabBoot = smoothEMA(d.emaColabBoot, bootSec)
			}
		}
		d.mu.Unlock()
		if !warmSet {
			// Remote slot is near expiry (<= safety margin) or in maintenance gap;
			// back off instead of immediately re-entering a tight prewarm loop.
			return true, true
		}
		logger.L().Info("image_upscale.colab_prewarm_ready", zap.Float64("idle_remaining_sec", snap.IdleRemainingSec))
		return true, false
	case "cooldown":
		d.mu.Lock()
		d.colabWarmUntil = time.Time{}
		d.mu.Unlock()
		if d.onRemoteCooldown != nil && snap.CooldownRemainingSec > 0 {
			d.onRemoteCooldown(snap.CooldownRemainingSec)
		}
		return true, true
	case "cold":
		// Remote boot failed and cleaned up cleanly (e.g. LOW_BALANCE).
		d.mu.Lock()
		d.colabWarmUntil = time.Time{}
		d.mu.Unlock()
		return true, true
	case "draining":
		if snap.InFlight == 0 {
			d.mu.Lock()
			d.colabWarmUntil = time.Time{}
			d.mu.Unlock()
			return true, true
		}
		return false, false
	default:
		// "booting" or unknown transient state: continue polling until warm or timeout.
		return false, false
	}
}

func (d *centralUpscaleDispatcher) applyRemoteWarmStatusLocked(now time.Time, snap *colabPoolStatusSnapshot) bool {
	if snap == nil || snap.State != "warm" {
		return false
	}
	var ttlSec float64
	if snap.IdleRemainingSec > dispatcherWarmCacheSafetyMargin+5 {
		ttlSec = math.Min(snap.IdleRemainingSec, dispatcherWarmCacheDefaultSec) - dispatcherWarmCacheSafetyMargin
	} else if snap.InFlight > 0 {
		// Remote pool reports idle_remaining_sec=0 while busy; treat warm card as active.
		ttlSec = dispatcherWarmBusyFallbackSec
	} else {
		d.colabWarmUntil = time.Time{}
		return false
	}
	d.colabWarmUntil = now.Add(time.Duration(ttlSec * float64(time.Second)))
	return true
}

func (d *centralUpscaleDispatcher) releaseMini(tokenID uint64, releasePermit bool) {
	d.mu.Lock()
	d.miniInFlight = removeActiveExecution(d.miniInFlight, tokenID)
	if releasePermit && d.sourcePermitsInUse > 0 {
		d.sourcePermitsInUse--
	}
	startPrewarm := d.scheduleLocked()
	d.mu.Unlock()
	if startPrewarm {
		go d.runPrewarm()
	}
}

func (d *centralUpscaleDispatcher) releaseColab(tokenID uint64, releasePermit bool) {
	d.mu.Lock()
	d.colabInFlight = removeActiveExecution(d.colabInFlight, tokenID)
	if releasePermit && d.sourcePermitsInUse > 0 {
		d.sourcePermitsInUse--
	}
	startPrewarm := d.scheduleLocked()
	d.mu.Unlock()
	if startPrewarm {
		go d.runPrewarm()
	}
}

func (d *centralUpscaleDispatcher) releaseSourcePermit() {
	d.mu.Lock()
	if d.sourcePermitsInUse > 0 {
		d.sourcePermitsInUse--
	}
	startPrewarm := d.scheduleLocked()
	d.mu.Unlock()
	if startPrewarm {
		go d.runPrewarm()
	}
}

func (d *centralUpscaleDispatcher) onColabCircuitOpened() {
	d.mu.Lock()
	d.colabWarmUntil = time.Time{}
	startPrewarm := d.scheduleLocked()
	d.mu.Unlock()
	if startPrewarm {
		go d.runPrewarm()
	}
}

func (d *centralUpscaleDispatcher) recordMiniSuccess(scale int, execDuration time.Duration) {
	sec := execDuration.Seconds()
	if sec <= 0 {
		return
	}
	d.mu.Lock()
	if scale == 4 {
		d.emaMini4K = smoothEMA(d.emaMini4K, sec)
	} else {
		d.emaMini2K = smoothEMA(d.emaMini2K, sec)
	}
	d.mu.Unlock()
}

func (d *centralUpscaleDispatcher) recordColabSuccess(scale int, execDuration time.Duration, meta colabUpscaleMeta, coldHint bool) {
	sec := execDuration.Seconds()
	d.mu.Lock()
	now := d.nowTime()
	// Align local warm cache to remote remaining lifetime (respecting 3600s max session age).
	if meta.hasIdleHeader {
		if meta.idleRemainingSec > dispatcherWarmCacheSafetyMargin+5 {
			ttlSec := math.Min(meta.idleRemainingSec, dispatcherWarmCacheDefaultSec) - dispatcherWarmCacheSafetyMargin
			d.colabWarmUntil = now.Add(time.Duration(ttlSec * float64(time.Second)))
		} else {
			d.colabWarmUntil = time.Time{}
		}
	} else {
		d.colabWarmUntil = now.Add(time.Duration(dispatcherWarmCacheDefaultSec) * time.Second)
	}
	if sec > 0 {
		if coldHint && meta.coldStart {
			warmEst := d.emaColabWarmSecLocked(scale)
			if bootEst := sec - warmEst; bootEst >= 5.0 {
				d.emaColabBoot = smoothEMA(d.emaColabBoot, bootEst)
			}
		} else {
			if scale == 4 {
				d.emaColabWarm4K = smoothEMA(d.emaColabWarm4K, sec)
			} else {
				d.emaColabWarm2K = smoothEMA(d.emaColabWarm2K, sec)
			}
		}
	}
	d.mu.Unlock()
}

func (d *centralUpscaleDispatcher) Snapshot() UpscaleDispatcherSnapshot {
	if d == nil {
		return UpscaleDispatcherSnapshot{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.nowTime()
	warmRem := 0.0
	warmCached := now.Before(d.colabWarmUntil)
	if warmCached {
		warmRem = roundTenths(d.colabWarmUntil.Sub(now).Seconds())
	}
	backoffRem := 0.0
	if now.Before(d.prewarmBackoffUntil) {
		backoffRem = roundTenths(d.prewarmBackoffUntil.Sub(now).Seconds())
	}
	return UpscaleDispatcherSnapshot{
		Enabled:                 true,
		CentralQueueDepth:       len(d.requeueQueue) + len(d.interactiveQueue) + len(d.batchQueue),
		CentralQueueInteractive: len(d.interactiveQueue),
		CentralQueueBatch:       len(d.batchQueue),
		CentralQueueRequeue:     len(d.requeueQueue),
		CentralMaxQueue:         d.maxQueue,
		SourcePermitsInUse:      d.sourcePermitsInUse,
		SourcePermitsMax:        d.maxSourcePermits,
		MiniInFlight:            len(d.miniInFlight),
		MiniMaxConcurrent:       d.miniMax,
		ColabInFlight:           len(d.colabInFlight),
		ColabMaxConcurrent:      d.colabMax,
		ColabWarmCached:         warmCached,
		ColabWarmRemainingSec:   warmRem,
		ColabPrewarming:         d.colabPrewarming,
		PrewarmBackoffSec:       backoffRem,
		PrewarmTriggersTotal:    d.prewarmTriggersTotal,
		MinSavingSec:            d.minSavingSec,
		EMA: UpscaleDispatcherEMA{
			Mini2KSec:      roundTenths(d.emaMini2K),
			Mini4KSec:      roundTenths(d.emaMini4K),
			ColabBootSec:   roundTenths(d.emaColabBoot),
			ColabWarm2KSec: roundTenths(d.emaColabWarm2K),
			ColabWarm4KSec: roundTenths(d.emaColabWarm4K),
		},
		LastDecision: d.lastDecision,
	}
}

func (d *centralUpscaleDispatcher) emaMiniSecLocked(scale int) float64 {
	if scale == 4 {
		return d.emaMini4K
	}
	return d.emaMini2K
}

func (d *centralUpscaleDispatcher) emaColabWarmSecLocked(scale int) float64 {
	if scale == 4 {
		return d.emaColabWarm4K
	}
	return d.emaColabWarm2K
}

func smoothEMA(current, sample float64) float64 {
	if current <= 0 {
		current = sample
	}
	clamped := math.Max(current*0.3, math.Min(current*3.0, sample))
	next := dispatcherEMAAlpha*clamped + (1.0-dispatcherEMAAlpha)*current
	return math.Max(dispatcherEMAMinSec, math.Min(dispatcherEMAMaxSec, next))
}

func removeActiveExecution(list []activeExecution, id uint64) []activeExecution {
	for i, item := range list {
		if item.id == id {
			copy(list[i:], list[i+1:])
			return list[:len(list)-1]
		}
	}
	return list
}

func minFloatIndex(values []float64) int {
	if len(values) == 0 {
		return 0
	}
	best := 0
	for i := 1; i < len(values); i++ {
		if values[i] < values[best] {
			best = i
		}
	}
	return best
}

func maxFloatValue(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	best := values[0]
	for _, v := range values[1:] {
		if v > best {
			best = v
		}
	}
	return best
}

func roundTenths(v float64) float64 {
	return math.Round(v*10) / 10
}
