package service

import (
	"net/http"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Core retains only the narrow monitor-v3 boundary needed for passive fact
// sync, scheduled group probe execution, and Redis status snapshot reads.
// The status page, incident history, and catalog CRUD live in sub2-ext.

const (
	ChannelMonitorV3StatusOperational  = "operational"
	ChannelMonitorV3StatusDegraded     = "degraded"
	ChannelMonitorV3StatusDown         = "down"
	ChannelMonitorV3StatusInsufficient = "insufficient"
	ChannelMonitorV3StatusUnknown      = "unknown"

	// ChannelMonitorV3History is how far back V2 retains one-minute facts.
	ChannelMonitorV3History = 7 * 24 * time.Hour
)

var ErrChannelMonitorV3NotFound = infraerrors.NotFound("CHANNEL_MONITOR_V3_NOT_FOUND", "channel monitor v3 item not found")

func channelMonitorV3Invalid(format string, args ...any) error {
	return infraerrors.Newf(http.StatusBadRequest, "CHANNEL_MONITOR_V3_INVALID", format, args...)
}

type ChannelMonitorV3Config struct {
	GroupProbe    ChannelMonitorV3GroupProbeConfig `json:"group_probe"`
	PublicEnabled bool                             `json:"public_enabled"`
}

// Passive facts read from the V2 aggregates for sync to sub2-ext.
type ChannelMonitorV3Fact struct {
	GroupID               int64
	Model                 string
	Slot                  time.Time
	Success               int64
	Errors                int64
	OpenAIFaults          int64 `json:"-"`
	OpenAICoverageMissing bool  `json:"-"`
	InputTokens           int64
	CacheCreationTokens   int64
	CacheReadTokens       int64
}

type ChannelMonitorV3ErrorFact struct {
	GroupID  int64
	Model    string
	Slot     time.Time
	Category string
	Errors   int64
}

type ChannelMonitorV3LatencyFact struct {
	GroupID    int64
	Model      string
	Slot       time.Time
	UpperBound int64
	Count      int64
}

type ChannelMonitorV3Facts struct {
	Metrics []ChannelMonitorV3Fact
	Errors  []ChannelMonitorV3ErrorFact
	Latency []ChannelMonitorV3LatencyFact
}
