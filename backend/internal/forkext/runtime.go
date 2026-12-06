package forkext

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// JobPhase defines shutdown ordering: workers stop first, then local flushers,
// and infrastructure resources close last.
type JobPhase string

const (
	PhaseSharedWorker JobPhase = "shared_worker"
	PhaseLocalFlush   JobPhase = "local_flush"
	PhaseInfra        JobPhase = "infra"
)

// JobState reports the current lifecycle state of a managed background job.
type JobState string

const (
	JobStateRegistered JobState = "registered"
	JobStateRunning    JobState = "running"
	JobStateStopped    JobState = "stopped"
	JobStateFailed     JobState = "failed"
)

type runtimeLifecycleState int

const (
	rtStateIdle runtimeLifecycleState = iota
	rtStateRunning
	rtStateStopping
	rtStateStopped
)

// JobSnapshot is an immutable observability record exposed by worker status probes.
type JobSnapshot struct {
	ID            string     `json:"id"`
	Phase         JobPhase   `json:"phase"`
	State         JobState   `json:"state"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	StoppedAt     *time.Time `json:"stopped_at,omitempty"`
	LastTickAt    *time.Time `json:"last_tick_at,omitempty"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	LastOutcome   string     `json:"last_outcome,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
}

// ManagedJob describes one background execution unit owned by a BackgroundRuntime.
type ManagedJob struct {
	ID    string
	Phase JobPhase
	Start func(context.Context) error
	Stop  func(context.Context) error
}

type jobEntry struct {
	job           ManagedJob
	state         JobState
	startedAt     *time.Time
	stoppedAt     *time.Time
	lastTickAt    *time.Time
	lastSuccessAt *time.Time
	lastOutcome   string
	lastError     string
}

// ShutdownFailure captures one step that returned an error, exceeded the
// shutdown deadline, or was intentionally skipped because a prior phase timed out.
type ShutdownFailure struct {
	ID       string
	Phase    JobPhase
	TimedOut bool
	Skipped  bool
	Err      error
}

func (f ShutdownFailure) Error() string {
	if f.Skipped {
		return fmt.Sprintf("%s (%s): skipped (%v)", f.ID, f.Phase, f.Err)
	}
	if f.TimedOut {
		return fmt.Sprintf("%s (%s): timed out", f.ID, f.Phase)
	}
	return fmt.Sprintf("%s (%s): %v", f.ID, f.Phase, f.Err)
}

// BackgroundRuntime owns typed registration, single-transition startup/shutdown
// state machine, live status reporting, and completion-ordered shutdown (H-3 / M-2).
type BackgroundRuntime struct {
	mu          sync.RWMutex
	lifecycle   runtimeLifecycleState
	order       []string
	entries     map[string]*jobEntry
	startWG     sync.WaitGroup
	stopDone    chan struct{}
	stopResults []ShutdownFailure
	now         func() time.Time
}

func NewBackgroundRuntime() *BackgroundRuntime {
	return &BackgroundRuntime{
		lifecycle: rtStateIdle,
		entries:   make(map[string]*jobEntry),
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// Register registers a managed job before startup. Duplicate IDs or late
// registration after startup fail explicitly.
func (r *BackgroundRuntime) Register(job ManagedJob) error {
	if r == nil {
		return errors.New("background runtime is nil")
	}
	if job.ID == "" {
		return errors.New("managed job ID is required")
	}
	if job.Phase == "" {
		job.Phase = PhaseSharedWorker
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lifecycle != rtStateIdle {
		return fmt.Errorf("cannot register job %q: runtime already started or stopped", job.ID)
	}
	if _, exists := r.entries[job.ID]; exists {
		return fmt.Errorf("managed job %q already registered", job.ID)
	}
	r.order = append(r.order, job.ID)
	r.entries[job.ID] = &jobEntry{
		job:   job,
		state: JobStateRegistered,
	}
	return nil
}

// StartAll transitions the runtime once from Idle -> Running and starts jobs
// in registration order. Calling StartAll after StopAll fails explicitly rather
// than marking already-stopped jobs as running (M-2).
func (r *BackgroundRuntime) StartAll(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.Lock()
	switch r.lifecycle {
	case rtStateRunning:
		r.mu.Unlock()
		return nil
	case rtStateStopping, rtStateStopped:
		r.mu.Unlock()
		return errors.New("background runtime already stopping or stopped")
	}
	r.lifecycle = rtStateRunning
	ids := append([]string(nil), r.order...)
	r.mu.Unlock()

	var startErrs []error
	for _, id := range ids {
		r.mu.Lock()
		if r.lifecycle != rtStateRunning {
			r.mu.Unlock()
			return errors.Join(append(startErrs, errors.New("background runtime stopped during startup"))...)
		}
		entry := r.entries[id]
		if entry == nil || entry.state == JobStateRunning {
			r.mu.Unlock()
			continue
		}
		startFn := entry.job.Start
		// Track in-flight start callbacks so concurrent StopAll waits for
		// startFn to return before tearing down workers/infra (M-2).
		r.startWG.Add(1)
		r.mu.Unlock()

		var err error
		if startFn != nil {
			err = startFn(ctx)
		}
		now := r.now()
		r.mu.Lock()
		if r.lifecycle != rtStateRunning {
			r.mu.Unlock()
			r.startWG.Done()
			return errors.Join(append(startErrs, errors.New("background runtime stopped during startup"))...)
		}
		if err != nil {
			entry.state = JobStateFailed
			entry.lastOutcome = "start_error"
			entry.lastError = err.Error()
			startErrs = append(startErrs, fmt.Errorf("start %s: %w", id, err))
		} else {
			entry.state = JobStateRunning
			entry.startedAt = &now
			entry.lastError = ""
		}
		r.mu.Unlock()
		r.startWG.Done()
	}
	return errors.Join(startErrs...)
}

// RecordTick updates observability timestamps for a registered job.
func (r *BackgroundRuntime) RecordTick(id string, err error) {
	if err != nil {
		r.RecordOutcome(id, "error", err)
		return
	}
	r.RecordOutcome(id, "success", nil)
}

// RecordOutcome records an explicit job execution outcome (e.g. success, error,
// skipped_standby, skipped_peer_lock, skipped_unconfigured_lock, lock_error) (M-3).
func (r *BackgroundRuntime) RecordOutcome(id, outcome string, err error) {
	if r == nil || id == "" {
		return
	}
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.entries[id]
	if !ok {
		return
	}
	entry.lastTickAt = &now
	entry.lastOutcome = outcome
	if err != nil {
		entry.lastError = err.Error()
	} else if outcome == "success" {
		entry.lastSuccessAt = &now
		entry.lastError = ""
	}
}

// Snapshots returns an ordered snapshot of all registered jobs.
func (r *BackgroundRuntime) Snapshots() []JobSnapshot {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]JobSnapshot, 0, len(r.order))
	for _, id := range r.order {
		entry := r.entries[id]
		if entry == nil {
			continue
		}
		snap := JobSnapshot{
			ID:          entry.job.ID,
			Phase:       entry.job.Phase,
			State:       entry.state,
			LastOutcome: entry.lastOutcome,
			LastError:   entry.lastError,
		}
		if entry.startedAt != nil {
			t := *entry.startedAt
			snap.StartedAt = &t
		}
		if entry.stoppedAt != nil {
			t := *entry.stoppedAt
			snap.StoppedAt = &t
		}
		if entry.lastTickAt != nil {
			t := *entry.lastTickAt
			snap.LastTickAt = &t
		}
		if entry.lastSuccessAt != nil {
			t := *entry.lastSuccessAt
			snap.LastSuccessAt = &t
		}
		out = append(out, snap)
	}
	return out
}

// StopAll transitions the runtime once to Stopping -> Stopped and stops jobs
// strictly by completion order:
//  1. PhaseSharedWorker (parallel, bounded by ctx)
//  2. PhaseLocalFlush (only starts if PhaseSharedWorker completed without timeout)
//  3. PhaseInfra (reverse registration order, only starts if prior phases completed
//     without timeout; aborts remaining infra steps if an earlier Close times out)
//
// Repeated StopAll calls return the first shutdown result without closing
// infrastructure resources twice (H-3 / M-2).
func (r *BackgroundRuntime) StopAll(ctx context.Context) []ShutdownFailure {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.Lock()
	if r.lifecycle == rtStateStopped {
		out := append([]ShutdownFailure(nil), r.stopResults...)
		r.mu.Unlock()
		return out
	}
	if r.lifecycle == rtStateStopping {
		doneCh := r.stopDone
		r.mu.Unlock()
		if doneCh != nil {
			select {
			case <-doneCh:
				r.mu.RLock()
				out := append([]ShutdownFailure(nil), r.stopResults...)
				r.mu.RUnlock()
				return out
			case <-ctx.Done():
				return []ShutdownFailure{{
					ID:       "background-runtime",
					Phase:    PhaseSharedWorker,
					TimedOut: true,
					Err:      ctx.Err(),
				}}
			}
		}
		return nil
	}
	r.lifecycle = rtStateStopping
	stopDone := make(chan struct{})
	r.stopDone = stopDone
	r.mu.Unlock()

	var failures []ShutdownFailure

	// Wait for any in-flight StartAll callback to finish before tearing down
	// shared workers or infra so a late Start callback never races closed pools (M-2).
	startDrained := make(chan struct{})
	go func() {
		r.startWG.Wait()
		close(startDrained)
	}()
	startTimedOut := false
	select {
	case <-startDrained:
	case <-ctx.Done():
		startTimedOut = true
		failures = append(failures, ShutdownFailure{
			ID:       "background-runtime-startup",
			Phase:    PhaseSharedWorker,
			TimedOut: true,
			Err:      ctx.Err(),
		})
	}

	if startTimedOut {
		reason := errors.New("in-flight startup callback timed out; refusing to close workers/flushers/infra")
		failures = append(failures, r.markPhaseSkipped(PhaseSharedWorker, reason)...)
		failures = append(failures, r.markPhaseSkipped(PhaseLocalFlush, reason)...)
		failures = append(failures, r.markPhaseSkipped(PhaseInfra, reason)...)
	} else {
		workerFailures, workerTimedOut := r.stopPhaseParallel(ctx, PhaseSharedWorker)
		failures = append(failures, workerFailures...)

		if workerTimedOut {
			reason := errors.New("prior shared_worker phase timed out; refusing to close downstream flushers/infra while workers remain active")
			failures = append(failures, r.markPhaseSkipped(PhaseLocalFlush, reason)...)
			failures = append(failures, r.markPhaseSkipped(PhaseInfra, reason)...)
		} else {
			flushFailures, flushTimedOut := r.stopPhaseParallel(ctx, PhaseLocalFlush)
			failures = append(failures, flushFailures...)
			if flushTimedOut {
				reason := errors.New("prior local_flush phase timed out; refusing to close infra while flushers remain active")
				failures = append(failures, r.markPhaseSkipped(PhaseInfra, reason)...)
			} else {
				failures = append(failures, r.stopPhaseSequentialReverse(ctx, PhaseInfra)...)
			}
		}
	}

	r.mu.Lock()
	r.lifecycle = rtStateStopped
	r.stopResults = append([]ShutdownFailure(nil), failures...)
	r.mu.Unlock()
	close(stopDone)
	return failures
}

func (r *BackgroundRuntime) entriesForPhase(phase JobPhase) []*jobEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var list []*jobEntry
	for _, id := range r.order {
		if entry := r.entries[id]; entry != nil && entry.job.Phase == phase {
			list = append(list, entry)
		}
	}
	return list
}

func (r *BackgroundRuntime) markPhaseSkipped(phase JobPhase, reason error) []ShutdownFailure {
	entries := r.entriesForPhase(phase)
	if len(entries) == 0 {
		return nil
	}
	failures := make([]ShutdownFailure, 0, len(entries))
	for _, entry := range entries {
		failures = append(failures, ShutdownFailure{
			ID:      entry.job.ID,
			Phase:   phase,
			Skipped: true,
			Err:     reason,
		})
	}
	return failures
}

func (r *BackgroundRuntime) stopPhaseParallel(ctx context.Context, phase JobPhase) ([]ShutdownFailure, bool) {
	entries := r.entriesForPhase(phase)
	if len(entries) == 0 {
		return nil, false
	}

	type result struct {
		entry *jobEntry
		err   error
	}
	doneCh := make(chan result, len(entries))
	pending := make(map[string]*jobEntry, len(entries))
	for _, entry := range entries {
		pending[entry.job.ID] = entry
		go func(e *jobEntry) {
			var err error
			if e.job.Stop != nil {
				err = e.job.Stop(ctx)
			}
			doneCh <- result{entry: e, err: err}
		}(entry)
	}

	var failures []ShutdownFailure
	for len(pending) > 0 {
		select {
		case res := <-doneCh:
			delete(pending, res.entry.job.ID)
			r.markStopped(res.entry, res.err)
			if res.err != nil {
				failures = append(failures, ShutdownFailure{
					ID:    res.entry.job.ID,
					Phase: phase,
					Err:   res.err,
				})
			}
		case <-ctx.Done():
			for _, e := range entries {
				if _, stillPending := pending[e.job.ID]; stillPending {
					failures = append(failures, ShutdownFailure{
						ID:       e.job.ID,
						Phase:    phase,
						TimedOut: true,
						Err:      ctx.Err(),
					})
				}
			}
			return failures, true
		}
	}
	return failures, false
}

func (r *BackgroundRuntime) stopPhaseSequentialReverse(ctx context.Context, phase JobPhase) []ShutdownFailure {
	entries := r.entriesForPhase(phase)
	if len(entries) == 0 {
		return nil
	}

	var failures []ShutdownFailure
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		if entry.job.Stop == nil {
			r.markStopped(entry, nil)
			continue
		}
		doneCh := make(chan error, 1)
		go func(e *jobEntry) {
			doneCh <- e.job.Stop(ctx)
		}(entry)
		select {
		case err := <-doneCh:
			r.markStopped(entry, err)
			if err != nil {
				failures = append(failures, ShutdownFailure{
					ID:    entry.job.ID,
					Phase: phase,
					Err:   err,
				})
			}
		case <-ctx.Done():
			failures = append(failures, ShutdownFailure{
				ID:       entry.job.ID,
				Phase:    phase,
				TimedOut: true,
				Err:      ctx.Err(),
			})
			// Do not close remaining infra dependencies concurrently while this Close is still blocked (H-3).
			reason := fmt.Errorf("prior infra step %s timed out", entry.job.ID)
			for j := i - 1; j >= 0; j-- {
				failures = append(failures, ShutdownFailure{
					ID:      entries[j].job.ID,
					Phase:   phase,
					Skipped: true,
					Err:     reason,
				})
			}
			return failures
		}
	}
	return failures
}

func (r *BackgroundRuntime) markStopped(entry *jobEntry, err error) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	entry.stoppedAt = &now
	if err != nil {
		entry.state = JobStateFailed
		entry.lastError = err.Error()
		return
	}
	entry.state = JobStateStopped
}
