package service

import (
	"context"
	"slices"
)

// Binding identities stay private. Equal URLs alone cannot prove equal account
// pools, authorization, quota or egress. Recheck bindings on every status read.
type channelMonitorV3ProbePoolReader interface {
	GroupProbePools(context.Context, []int64) (map[int64][]int64, error)
}

func channelMonitorV3SameProbePool(a, b []int64) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

type channelMonitorV3ConfigReader func(context.Context) (*ChannelMonitorV3Config, error)

func (s *ChannelMonitorV3Service) validateSharedGroupProbes(ctx context.Context, cfg ChannelMonitorV3GroupProbeConfig, readPrevious channelMonitorV3ConfigReader) error {
	targets := make(map[int64]ChannelMonitorV3GroupProbeTarget, len(cfg.Groups))
	ids := make([]int64, 0, len(cfg.Groups))
	for _, t := range cfg.Groups {
		targets[t.GroupID] = t
		ids = append(ids, t.GroupID)
	}
	var active []ChannelMonitorV3GroupProbeTarget
	for _, t := range cfg.Groups {
		if t.SourceGroupID == 0 || !t.IsListed() {
			continue
		}
		source, exists := targets[t.SourceGroupID]
		if !exists || source.GroupID == t.GroupID || source.SourceGroupID != 0 {
			return channelMonitorV3Invalid("shared check source must be another independent configured group")
		}
		// Removing/pausing a source preserves the reference without starting a
		// replacement paid check. An inactive reference publishes no observation.
		if cfg.Enabled && t.IsListed() && source.IsListed() && source.Enabled {
			active = append(active, t)
		}
	}
	if len(active) == 0 {
		return nil
	}
	reader, ok := s.repo.(channelMonitorV3ProbePoolReader)
	if !ok {
		return channelMonitorV3Invalid("shared check pool lookup unavailable")
	}
	pools, err := reader.GroupProbePools(ctx, ids)
	if err != nil {
		return err
	}
	var previous *ChannelMonitorV3Config
	for _, t := range active {
		if !channelMonitorV3SameProbePool(pools[t.GroupID], pools[t.SourceGroupID]) {
			if previous == nil {
				previous, err = readPrevious(ctx)
				if err != nil {
					return err
				}
			}
			// Preserve an already-active relationship after bindings are revoked.
			// Every status read still rejects it; unrelated saves must remain usable.
			if !channelMonitorV3SharedProbeWasActive(previous, t) {
				return channelMonitorV3Invalid("shared check group %d and source %d must use the same nonempty public account pool", t.GroupID, t.SourceGroupID)
			}
		}
	}
	return nil
}

func channelMonitorV3SharedProbeWasActive(cfg *ChannelMonitorV3Config, target ChannelMonitorV3GroupProbeTarget) bool {
	if cfg == nil || !cfg.GroupProbe.Enabled {
		return false
	}
	var follower, source bool
	for _, previous := range cfg.GroupProbe.Groups {
		follower = follower || previous.GroupID == target.GroupID && previous.IsListed() && !previous.Enabled && previous.SourceGroupID == target.SourceGroupID
		source = source || previous.GroupID == target.SourceGroupID && previous.IsListed() && previous.Enabled && previous.SourceGroupID == 0
	}
	return follower && source
}
