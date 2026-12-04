// Ported from this fork’s Core monitor (b6d6426d01), derived from ranxi2001/Sub2API (LGPL-3.0).
package monitorv3

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
)

const ChannelMonitorV3ProbeInterval = 10 * time.Minute

type ChannelMonitorV3GroupProbeConfig = coreclient.ChannelMonitorV3GroupProbeConfig
type ChannelMonitorV3GroupProbeTarget = coreclient.ChannelMonitorV3GroupProbeTarget

type ChannelMonitorV3GroupProbeResult struct {
	ID                   int64
	GroupID              int64
	Model                string
	Slot                 time.Time
	FinishedAt           *time.Time
	Outcome              string
	LatencyMs            int64
	FirstTokenMs         *int64
	CacheInputTokens     *int64
	CacheReadTokens      *int64
	InputTokens          int64
	OutputTokens         int64
	AttemptCount         int
	MissingUsageAttempts int
}

type ChannelMonitorV3GroupProbeRepository interface {
	GroupProbes(context.Context, []int64, time.Time, time.Time) ([]ChannelMonitorV3GroupProbeResult, error)
}

func (s *ChannelMonitorV3Service) validateGroupProbes(ctx context.Context, cfg *ChannelMonitorV3GroupProbeConfig) error {
	return s.validateGroupProbesWithPrevious(ctx, cfg, func(ctx context.Context) (*ChannelMonitorV3Config, error) {
		return s.repo.GetConfig(ctx)
	})
}

func (s *ChannelMonitorV3Service) validateGroupProbesWithPrevious(ctx context.Context, cfg *ChannelMonitorV3GroupProbeConfig, previous channelMonitorV3ConfigReader) error {
	if err := normalizeChannelMonitorV3ProbeTargets(cfg, func(target ChannelMonitorV3GroupProbeTarget) error {
		if !cfg.Enabled || !target.Enabled {
			return nil
		}
		if s.groups == nil {
			return channelMonitorV3Invalid("group lookup unavailable")
		}
		group, err := s.groups.GetByID(ctx, target.GroupID)
		if err != nil {
			return err
		}
		if group == nil || group.Status != StatusActive || !channelMonitorV3ProbeGroupSupported(group) || !group.ModelAllowlist.Allows(target.Model) || channelMonitorV3ProbeMediaModel(target.Model) {
			return channelMonitorV3Invalid("probe group or text model is unavailable")
		}
		return nil
	}); err != nil {
		return err
	}
	return s.validateSharedGroupProbes(ctx, *cfg, previous)
}

func normalizeChannelMonitorV3ProbeTargets(cfg *ChannelMonitorV3GroupProbeConfig, check func(ChannelMonitorV3GroupProbeTarget) error) error {
	if cfg.Groups == nil {
		cfg.Groups = []ChannelMonitorV3GroupProbeTarget{}
	}
	if len(cfg.Groups) > 1000 {
		return channelMonitorV3Invalid("too many status groups")
	}
	seen := map[int64]bool{}
	enabled := 0
	for i := range cfg.Groups {
		target := &cfg.Groups[i]
		target.Model = strings.TrimSpace(target.Model)
		target.DisplayName = strings.TrimSpace(target.DisplayName)
		if target.SourceGroupID < 0 || (target.SourceGroupID > 0 && target.Enabled) {
			return channelMonitorV3Invalid("shared checks cannot also run independently")
		}
		if target.GroupID <= 0 || len(target.Model) > 200 || seen[target.GroupID] || utf8.RuneCountInString(target.DisplayName) > 100 {
			return channelMonitorV3Invalid("status groups must be unique and display names at most 100 characters")
		}
		seen[target.GroupID] = true
		if target.Enabled {
			enabled++
			if !target.IsListed() || target.Model == "" || enabled > 10 {
				return channelMonitorV3Invalid("at most ten checks may be enabled, each with an exact text model")
			}
		}
		if check != nil {
			if err := check(*target); err != nil {
				return err
			}
		}
	}
	return nil
}

func channelMonitorV3ProbeGroupSupported(group *Group) bool {
	return group != nil && !group.IsExclusive && group.ProbeSupported
}

func channelMonitorV3ProbeMediaModel(model string) bool {
	model = strings.ToLower(model)
	for _, part := range []string{"image", "video", "audio", "tts", "whisper", "embedding", "realtime", "sora"} {
		if strings.Contains(model, part) {
			return true
		}
	}
	return false
}
