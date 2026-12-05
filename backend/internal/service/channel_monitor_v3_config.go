package service

import (
	"context"
	"time"
)

type ChannelMonitorV3Repository interface {
	// SlotFacts sums V2's one-minute facts of the groups into interval slots of
	// [from, to); latency histograms are read only when asked for.
	SlotFacts(ctx context.Context, groupIDs []int64, from, to time.Time, interval time.Duration, withLatency bool) (*ChannelMonitorV3Facts, error)
	// DataThrough is how far the passive aggregation has processed; nil before its first run.
	DataThrough(ctx context.Context) (*time.Time, error)
	// GroupRequestCache uses real text usage on the group's bound account pool,
	// across active groups on the same platform, grouped by UTC hour.
	GroupRequestCache(ctx context.Context, groupIDs []int64, from, to time.Time) (map[int64][]ChannelMonitorV3RequestCache, error)
}

type channelMonitorV3Groups interface {
	GetByID(ctx context.Context, id int64) (*Group, error)
}

type ChannelMonitorV3Service struct {
	repo   ChannelMonitorV3Repository
	groups channelMonitorV3Groups
	now    func() time.Time
	ext    *ExtMonitorV3
}

func NewChannelMonitorV3Service(repo ChannelMonitorV3Repository, groups channelMonitorV3Groups) *ChannelMonitorV3Service {
	return &ChannelMonitorV3Service{repo: repo, groups: groups, now: time.Now}
}
