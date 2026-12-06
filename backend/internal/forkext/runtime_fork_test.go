package forkext

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBackgroundRuntime_LifecycleAndPhaseOrder(t *testing.T) {
	rt := NewBackgroundRuntime()

	var (
		mu       sync.Mutex
		stopSeq  []string
		startedA bool
		dbCloses atomic.Int32
	)
	recordStop := func(name string) {
		mu.Lock()
		stopSeq = append(stopSeq, name)
		mu.Unlock()
	}

	require.NoError(t, rt.Register(ManagedJob{
		ID:    "infra-db",
		Phase: PhaseInfra,
		Stop: func(context.Context) error {
			dbCloses.Add(1)
			recordStop("infra-db")
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "infra-redis",
		Phase: PhaseInfra,
		Stop: func(context.Context) error {
			recordStop("infra-redis")
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "flush-sink",
		Phase: PhaseLocalFlush,
		Stop: func(context.Context) error {
			recordStop("flush-sink")
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "worker-a",
		Phase: PhaseSharedWorker,
		Start: func(context.Context) error {
			startedA = true
			return nil
		},
		Stop: func(context.Context) error {
			recordStop("worker-a")
			return nil
		},
	}))
	// Duplicate ID must fail.
	require.Error(t, rt.Register(ManagedJob{ID: "worker-a"}))

	require.NoError(t, rt.StartAll(context.Background()))
	require.True(t, startedA)
	// Late registration after StartAll must fail.
	require.Error(t, rt.Register(ManagedJob{ID: "late-job"}))

	rt.RecordOutcome("worker-a", "skipped_peer_lock", nil)
	snaps := rt.Snapshots()
	require.Equal(t, "skipped_peer_lock", snaps[3].LastOutcome)
	require.Nil(t, snaps[3].LastSuccessAt)

	rt.RecordTick("worker-a", nil)
	snaps = rt.Snapshots()
	require.Len(t, snaps, 4)
	require.Equal(t, JobStateRunning, snaps[3].State)
	require.Equal(t, "success", snaps[3].LastOutcome)
	require.NotNil(t, snaps[3].StartedAt)
	require.NotNil(t, snaps[3].LastTickAt)
	require.NotNil(t, snaps[3].LastSuccessAt)

	failures := rt.StopAll(context.Background())
	require.Empty(t, failures)
	require.Equal(t, []string{"worker-a", "flush-sink", "infra-redis", "infra-db"}, stopSeq)

	// Repeated StopAll must be idempotent and never close infra twice (M-2).
	failures2 := rt.StopAll(context.Background())
	require.Empty(t, failures2)
	require.EqualValues(t, 1, dbCloses.Load())

	// StartAll after StopAll must fail and not mark jobs as running (M-2).
	require.Error(t, rt.StartAll(context.Background()))
}

func TestBackgroundRuntime_StopAllHaltsDownstreamPhasesOnTimeout(t *testing.T) {
	rt := NewBackgroundRuntime()
	releaseBlocked := make(chan struct{})
	defer close(releaseBlocked)

	var flushRan, redisClosed, dbClosed atomic.Bool
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "stuck-worker",
		Phase: PhaseSharedWorker,
		Stop: func(context.Context) error {
			<-releaseBlocked
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "failing-worker",
		Phase: PhaseSharedWorker,
		Stop: func(context.Context) error {
			return errors.New("flush failed")
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "local-flusher",
		Phase: PhaseLocalFlush,
		Stop: func(context.Context) error {
			flushRan.Store(true)
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "ent",
		Phase: PhaseInfra,
		Stop: func(context.Context) error {
			dbClosed.Store(true)
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "redis",
		Phase: PhaseInfra,
		Stop: func(context.Context) error {
			redisClosed.Store(true)
			return nil
		},
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	failures := rt.StopAll(ctx)

	// Downstream phases must NOT run while stuck-worker is still active (H-3).
	require.False(t, flushRan.Load(), "local_flush must not start after shared_worker timeout")
	require.False(t, redisClosed.Load(), "redis must not close after shared_worker timeout")
	require.False(t, dbClosed.Load(), "ent must not close after shared_worker timeout")

	var sawTimeout, sawErr, sawSkippedFlush, sawSkippedRedis, sawSkippedEnt bool
	for _, f := range failures {
		switch {
		case f.ID == "stuck-worker" && f.TimedOut:
			sawTimeout = true
		case f.ID == "failing-worker" && !f.TimedOut && !f.Skipped && f.Err != nil:
			sawErr = true
		case f.ID == "local-flusher" && f.Skipped:
			sawSkippedFlush = true
		case f.ID == "redis" && f.Skipped:
			sawSkippedRedis = true
		case f.ID == "ent" && f.Skipped:
			sawSkippedEnt = true
		}
	}
	require.True(t, sawTimeout)
	require.True(t, sawErr)
	require.True(t, sawSkippedFlush)
	require.True(t, sawSkippedRedis)
	require.True(t, sawSkippedEnt)
}

func TestBackgroundRuntime_StopAllInfraTimeoutSkipsRemainingInfra(t *testing.T) {
	rt := NewBackgroundRuntime()
	releaseRedis := make(chan struct{})
	defer close(releaseRedis)

	var entClosed atomic.Bool
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "ent",
		Phase: PhaseInfra,
		Stop: func(context.Context) error {
			entClosed.Store(true)
			return nil
		},
	}))
	require.NoError(t, rt.Register(ManagedJob{
		ID:    "redis",
		Phase: PhaseInfra,
		Stop: func(context.Context) error {
			<-releaseRedis
			return nil
		},
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	failures := rt.StopAll(ctx)

	require.False(t, entClosed.Load(), "ent must not close concurrently while redis close timed out")
	require.Len(t, failures, 2)
	require.True(t, failures[0].ID == "redis" && failures[0].TimedOut)
	require.True(t, failures[1].ID == "ent" && failures[1].Skipped)
}

func TestBackgroundRuntime_ConcurrentStartStopAndConcurrentStopAll(t *testing.T) {
	t.Run("StopAll waits for in-flight Start callback before closing infra", func(t *testing.T) {
		rt := NewBackgroundRuntime()
		startEntered := make(chan struct{})
		releaseStart := make(chan struct{})
		var startReturned, infraClosedBeforeStartReturn atomic.Bool

		require.NoError(t, rt.Register(ManagedJob{
			ID:    "slow-start",
			Phase: PhaseSharedWorker,
			Start: func(context.Context) error {
				close(startEntered)
				<-releaseStart
				startReturned.Store(true)
				return nil
			},
		}))
		require.NoError(t, rt.Register(ManagedJob{
			ID:    "ent",
			Phase: PhaseInfra,
			Stop: func(context.Context) error {
				if !startReturned.Load() {
					infraClosedBeforeStartReturn.Store(true)
				}
				return nil
			},
		}))

		startDone := make(chan error, 1)
		go func() {
			startDone <- rt.StartAll(context.Background())
		}()
		<-startEntered

		stopDone := make(chan []ShutdownFailure, 1)
		go func() {
			stopDone <- rt.StopAll(context.Background())
		}()

		time.Sleep(25 * time.Millisecond)
		close(releaseStart)

		require.Empty(t, <-stopDone)
		require.Error(t, <-startDone)
		require.False(t, infraClosedBeforeStartReturn.Load(), "M-2: StopAll must wait for in-flight Start callback before closing infra")
	})

	t.Run("concurrent second StopAll awaits and returns first shutdown result", func(t *testing.T) {
		rt := NewBackgroundRuntime()
		stopEntered := make(chan struct{})
		releaseStop := make(chan struct{})
		var stopCalls atomic.Int32
		injectedErr := errors.New("redis close failed")

		require.NoError(t, rt.Register(ManagedJob{
			ID:    "redis",
			Phase: PhaseInfra,
			Stop: func(context.Context) error {
				stopCalls.Add(1)
				close(stopEntered)
				<-releaseStop
				return injectedErr
			},
		}))

		f1 := make(chan []ShutdownFailure, 1)
		f2 := make(chan []ShutdownFailure, 1)
		go func() { f1 <- rt.StopAll(context.Background()) }()
		<-stopEntered
		go func() { f2 <- rt.StopAll(context.Background()) }()

		time.Sleep(20 * time.Millisecond)
		close(releaseStop)

		res1 := <-f1
		res2 := <-f2
		require.EqualValues(t, 1, stopCalls.Load(), "infra Stop must execute exactly once")
		require.Len(t, res1, 1)
		require.Len(t, res2, 1)
		require.Equal(t, res1[0].ID, res2[0].ID)
		require.ErrorIs(t, res2[0].Err, injectedErr)
	})
}
