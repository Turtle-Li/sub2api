//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRunner_PeersShareOneActiveLease(t *testing.T) {
	cache := &fakeLeaderLockCache{}
	svcA, svcB := &stubMonitorSvc{}, &stubMonitorSvc{}
	a, b := newRunnerForTest(svcA), newRunnerForTest(svcB)
	a.leaderLock = newSingletonJobLock(cache, nil, "channel-monitor", time.Minute)
	b.leaderLock = newSingletonJobLock(cache, nil, "channel-monitor", time.Minute)
	defer a.Stop()
	defer b.Stop()
	_, release, ok := a.leaderLock.trySuffix(context.Background(), "7")
	require.True(t, ok)
	defer release()
	b.runOne(7, "m7")
	require.Zero(t, svcB.runCount.Load())
	require.Contains(t, cache.heldBy("channel-monitor:7"), a.leaderLock.owner+":")
	b.runOne(8, "m8")
	require.EqualValues(t, 1, svcB.runCount.Load(), "different monitors can run concurrently")
	release()
	b.runOne(7, "m7")
	require.EqualValues(t, 2, svcB.runCount.Load())
	require.Empty(t, cache.heldBy("channel-monitor:7"))
}

func TestRunner_ScheduleChecksAtOnceUnderLease(t *testing.T) {
	cache := &fakeLeaderLockCache{}
	svc := &stubMonitorSvc{}
	r := newRunnerForTest(svc)
	r.leaderLock = newSingletonJobLock(cache, nil, "channel-monitor", time.Minute)
	defer r.Stop()
	r.Start()
	r.Schedule(&ChannelMonitor{ID: 9, Name: "m9", Enabled: true, IntervalSeconds: 60})
	waitFor(t, 2*time.Second, "edited monitor is checked at once", func() bool { return svc.runCount.Load() == 1 })
}

func TestRunner_ClaimErrorFailsClosed(t *testing.T) {
	cache := &fakeLeaderLockCache{acquireErr: errors.New("redis down")}
	svc := &stubMonitorSvc{}
	r := newRunnerForTest(svc)
	r.leaderLock = newSingletonJobLock(cache, nil, "channel-monitor", time.Minute)
	defer r.Stop()
	r.runOne(3, "m3")
	require.Zero(t, svc.runCount.Load())
}
