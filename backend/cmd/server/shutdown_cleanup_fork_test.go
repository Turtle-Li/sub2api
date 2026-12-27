package main

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestShutdownDefaultCleanupBudgetAllowsBillingAndFlush(t *testing.T) {
	require.Equal(t, 35*time.Second, defaultCleanupTimeout)
	synctest.Test(t, func(t *testing.T) {
		var order []string
		step := func(name string, d time.Duration) cleanupStep {
			return cleanupStep{name, func() error {
				time.Sleep(d)
				order = append(order, name)
				return nil
			}}
		}
		lifecycle := newPhasedLifecycle(func(context.Context) []cleanupStep {
			return []cleanupStep{step("background", time.Second)}
		}, func(ctx context.Context, drained bool, join cleanupStep) error {
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.GreaterOrEqual(t, time.Until(deadline), 30*time.Second)
			return executePhasedCleanup(ctx, drained, []cleanupStep{join},
				[]cleanupStep{step("billing", 15*time.Second)}, []cleanupStep{step("flush", 6*time.Second)},
				[]cleanupStep{step("redis", time.Second), step("ent", time.Second)})
		})
		require.NoError(t, lifecycle.Cleanup(true))
		require.NoError(t, lifecycle.Cleanup(true))
		require.Equal(t, []string{"background", "billing", "flush", "redis", "ent"}, order)
	})
}

func TestShutdownCleanupInjectedDeadlineStopsBeforeFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		defer slog.SetDefault(old)
		closed := false
		release := make(chan struct{})
		sink := []cleanupStep{{"sink", func() error { closed = true; return nil }}}
		lifecycle := newPhasedLifecycleWithTimeout(10*time.Millisecond, func(context.Context) []cleanupStep { return nil },
			func(ctx context.Context, drained bool, join cleanupStep) error {
				return executePhasedCleanup(ctx, drained, []cleanupStep{join}, []cleanupStep{
					{"billing", func() error { <-release; return nil }},
				}, sink, sink)
			})
		err := lifecycle.Cleanup(true)
		close(release)
		synctest.Wait()
		require.ErrorContains(t, err, "timed_out=[billing]")
		require.False(t, closed)
		require.Contains(t, logs.String(), "phase=usage")
		require.Contains(t, logs.String(), "remaining_budget=0s")
	})
}
