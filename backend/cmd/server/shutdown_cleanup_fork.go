package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

type cleanupStep struct {
	name string
	fn   func() error
}

// newPhasedLifecycle lets background work wind down during a long handoff.
// The join is itself a bounded phase-1 producer: a stuck worker must never
// block HTTP shutdown or allow the settlement chain to close underneath it.
func newPhasedLifecycle(background func(context.Context) []cleanupStep, cleanup func(context.Context, bool, cleanupStep) error) *AppLifecycle {
	var stopOnce, cleanupOnce sync.Once
	var stopErr, cleanupErr error
	stop := func() {
		stopOnce.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			steps := background(ctx)
			errs := make([]error, len(steps))
			var wg sync.WaitGroup
			for i, step := range steps {
				wg.Go(func() {
					if err := step.fn(); err != nil {
						errs[i] = fmt.Errorf("%s: %w", step.name, err)
					}
				})
			}
			wg.Wait()
			stopErr = errors.Join(errs...)
		})
	}
	return &AppLifecycle{StopBackground: stop, Cleanup: func(ingressDrained bool) error {
		cleanupOnce.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cleanupErr = cleanup(ctx, ingressDrained, cleanupStep{"StopBackground", func() error {
				stop()
				return stopErr
			}})
		})
		return cleanupErr
	}}
}

// executePhasedCleanup executes the strict causal shutdown sequence under ctx:
//  1. producerSteps (parallel): periodic/pubsub workers and loops (incl. RewardsServiceLoops)
//  2. (gated by ingressDrained) usageConsumerSteps (parallel): UsageRecordWorkerPool, UsageBillingLaneCombiner
//  3. flushSteps (parallel): DeferredService and other local buffered flushers that depend on usage settlement
//  4. infraSteps (sequential): TimingWheelService -> RewardsCardDropSink -> Redis -> Ent
//
// When ingressDrained is false (ordinary HTTP Shutdown or upgraded WebSocket/sync-fallback
// draining did not complete within budget), Phase 2a/2b/3 are refused and reported skipped so
// in-flight settlements never race against closed sinks or DB/Redis pools (H-3 / H-4).
func executePhasedCleanup(
	ctx context.Context,
	ingressDrained bool,
	producerSteps []cleanupStep,
	usageConsumerSteps []cleanupStep,
	flushSteps []cleanupStep,
	infraSteps []cleanupStep,
) error {
	var (
		mu       sync.Mutex
		failed   []string
		timedOut []string
		skipped  []string
	)

	recordFailure := func(name string, err error) {
		mu.Lock()
		failed = append(failed, fmt.Sprintf("%s: %v", name, err))
		mu.Unlock()
		log.Printf("[Cleanup] %s failed: %v", name, err)
	}
	markSkipped := func(steps []cleanupStep) {
		if len(steps) == 0 {
			return
		}
		mu.Lock()
		for _, step := range steps {
			skipped = append(skipped, step.name)
		}
		mu.Unlock()
	}

	runParallelBounded := func(steps []cleanupStep) bool {
		if len(steps) == 0 {
			return true
		}
		if ctx.Err() != nil {
			markSkipped(steps)
			return false
		}
		type stepResult struct {
			name string
			err  error
		}
		doneCh := make(chan stepResult, len(steps))
		pending := make(map[string]struct{}, len(steps))
		for _, step := range steps {
			pending[step.name] = struct{}{}
			s := step
			go func() {
				doneCh <- stepResult{name: s.name, err: s.fn()}
			}()
		}
		succeeded := true
		for len(pending) > 0 {
			select {
			case res := <-doneCh:
				delete(pending, res.name)
				if res.err != nil {
					succeeded = false
					recordFailure(res.name, res.err)
				} else {
					log.Printf("[Cleanup] %s succeeded", res.name)
				}
			case <-ctx.Done():
				mu.Lock()
				for _, step := range steps {
					if _, stillPending := pending[step.name]; stillPending {
						timedOut = append(timedOut, step.name)
					}
				}
				mu.Unlock()
				return false
			}
		}
		return succeeded
	}

	runSequentialBounded := func(steps []cleanupStep) bool {
		for i, step := range steps {
			if ctx.Err() != nil {
				markSkipped(steps[i:])
				return false
			}
			s := step
			doneCh := make(chan error, 1)
			go func() {
				doneCh <- s.fn()
			}()
			select {
			case err := <-doneCh:
				if err != nil {
					recordFailure(s.name, err)
				} else {
					log.Printf("[Cleanup] %s succeeded", s.name)
				}
			case <-ctx.Done():
				mu.Lock()
				timedOut = append(timedOut, s.name)
				mu.Unlock()
				markSkipped(steps[i+1:])
				return false
			}
		}
		return true
	}

	producersDone := runParallelBounded(producerSteps)
	if !ingressDrained {
		recordFailure("IngressDrain", fmt.Errorf("HTTP/WebSocket ingress drain did not complete within budget; refusing to close settlement consumers and infra"))
		markSkipped(usageConsumerSteps)
		markSkipped(flushSteps)
		markSkipped(infraSteps)
	} else if !producersDone {
		markSkipped(usageConsumerSteps)
		markSkipped(flushSteps)
		markSkipped(infraSteps)
	} else if !runParallelBounded(usageConsumerSteps) {
		markSkipped(flushSteps)
		markSkipped(infraSteps)
	} else if !runParallelBounded(flushSteps) {
		markSkipped(infraSteps)
	} else {
		runSequentialBounded(infraSteps)
	}

	if len(failed) > 0 || len(timedOut) > 0 || len(skipped) > 0 {
		err := fmt.Errorf("cleanup finished with issues (failed=[%s], timed_out=[%s], skipped=[%s])",
			strings.Join(failed, ", "),
			strings.Join(timedOut, ", "),
			strings.Join(skipped, ", "),
		)
		log.Printf("[Cleanup] ERROR: %v", err)
		return err
	}
	log.Printf("[Cleanup] All cleanup steps completed")
	return nil
}

// evaluateIngressDrainOutcome translates Phase 0 HTTP/WS/fallback drain results
// and any post-exit WS session finalize errors (e.g. Live usage-log DB failures)
// into (ingressDrained, exitCode).
//
// M-2 invariant: a single session's post-exit finalize error sets exitCode=1
// WITHOUT setting ingressDrained=false, so Phase 2a/2b settlement consumers and
// flushers (UsageRecordWorkerPool, UsageBillingLaneCombiner, DeferredService)
// still flush all other requests cleanly.
func evaluateIngressDrainOutcome(httpErr, wsErr, fallbackErr, wsFinalizeErr error) (ingressDrained bool, exitCode int) {
	ingressDrained = true
	if httpErr != nil {
		log.Printf("Server HTTP shutdown did not complete within budget: %v", httpErr)
		ingressDrained = false
		exitCode = 1
	}
	if wsErr != nil {
		log.Printf("Server WebSocket/settlement drain did not complete within budget: %v", wsErr)
		ingressDrained = false
		exitCode = 1
	}
	if fallbackErr != nil {
		log.Printf("Server sync usage-settlement fallback drain did not complete within budget: %v", fallbackErr)
		ingressDrained = false
		exitCode = 1
	}
	if wsFinalizeErr != nil {
		log.Printf("Server WebSocket session finalize reported errors: %v", wsFinalizeErr)
		exitCode = 1
	}
	return ingressDrained, exitCode
}
