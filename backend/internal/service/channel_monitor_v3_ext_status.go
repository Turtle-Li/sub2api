package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/redis/go-redis/v9"
)

const (
	extMonitorStatusKey  = "sub2:ext:monitor_v3:status_snapshot"
	extMonitorStatusTTL  = 5 * time.Minute
	extMonitorTimeFormat = "2006-01-02T15:04:05.000000000Z"
)

type ExtMonitorStatusSnapshot struct {
	PublicEnabled  bool                    `json:"public_enabled"`
	ListedGroupIDs []int64                 `json:"listed_group_ids"`
	GeneratedAt    time.Time               `json:"generated_at"`
	Groups         []ExtMonitorStatusGroup `json:"groups"`
}

type ExtMonitorStatusGroup struct {
	GroupID     int64                        `json:"group_id"`
	DisplayName string                       `json:"display_name"`
	ProbeModel  string                       `json:"probe_model"`
	Status      *ChannelMonitorV3GroupStatus `json:"status"`
}

// Fixed-width UTC timestamps sort chronologically without Lua float rounding.
// Keep the order key and payload in the same expiring Redis object.
var extMonitorWriteStatus = redis.NewScript(`
local current = redis.call('HGET', KEYS[1], 'stamp')
if current and current >= ARGV[1] then
  if current == ARGV[1] and redis.call('HGET', KEYS[1], 'payload') == ARGV[2] then return 1 end
  return 0
end
redis.call('HSET', KEYS[1], 'stamp', ARGV[1], 'payload', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1`)

func (s *ChannelMonitorV3Service) WriteExtStatusSnapshot(ctx context.Context, snap ExtMonitorStatusSnapshot) error {
	if s.ext == nil || s.ext.redis == nil {
		return infraerrors.ServiceUnavailable("STATUS_SNAPSHOT_UNAVAILABLE", "Status snapshot storage is unavailable")
	}
	now := s.ext.now().UTC()
	if snap.GeneratedAt.IsZero() || snap.GeneratedAt.After(now.Add(30*time.Second)) || !snap.GeneratedAt.Add(extMonitorStatusTTL).After(now) ||
		snap.ListedGroupIDs == nil || snap.Groups == nil || len(snap.ListedGroupIDs) > 1000 || len(snap.Groups) > len(snap.ListedGroupIDs) {
		return channelMonitorV3Invalid("Invalid status snapshot timestamp or group list")
	}
	listed := make(map[int64]bool, len(snap.ListedGroupIDs))
	for _, id := range snap.ListedGroupIDs {
		if id <= 0 || listed[id] {
			return channelMonitorV3Invalid("Listed group IDs must be positive and unique")
		}
		listed[id] = true
	}
	for _, entry := range snap.Groups {
		if !listed[entry.GroupID] || entry.Status == nil || utf8.RuneCountInString(entry.DisplayName) > 100 || len(entry.ProbeModel) > 200 || !validExtMonitorGroupStatus(entry.Status) {
			return channelMonitorV3Invalid("Invalid or duplicate listed group status")
		}
		delete(listed, entry.GroupID)
	}
	snap.GeneratedAt = snap.GeneratedAt.UTC()
	raw, err := json.Marshal(snap)
	if err != nil {
		return channelMonitorV3Invalid("Invalid status snapshot")
	}
	if size := len(raw); size*5 >= ExtMonitorV3BodyLimit*4 {
		log := slog.With("payload_bytes", size, "limit_bytes", ExtMonitorV3BodyLimit,
			"group_count", len(snap.Groups), "utilization_pct", float64(size)*100/ExtMonitorV3BodyLimit)
		if size >= ExtMonitorV3BodyLimit {
			log.ErrorContext(ctx, "monitor status snapshot exceeds storage capacity")
			return infraerrors.New(413, "PAYLOAD_TOO_LARGE", fmt.Sprintf("Status snapshot is %d bytes for %d groups, must be smaller than 512 KiB", size, len(snap.Groups)))
		}
		log.WarnContext(ctx, "monitor status snapshot nearing storage capacity")
	}
	ttl := min(extMonitorStatusTTL, snap.GeneratedAt.Add(extMonitorStatusTTL).Sub(now))
	if ttl < time.Millisecond {
		ttl = time.Millisecond
	}
	stored, err := extMonitorWriteStatus.Run(ctx, s.ext.redis, []string{extMonitorStatusKey},
		snap.GeneratedAt.Format(extMonitorTimeFormat), string(raw), ttl.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if stored == 0 {
		return infraerrors.Conflict("STATUS_SNAPSHOT_CONFLICT", "Status snapshot is older than or disagrees with the stored snapshot")
	}
	return nil
}

func validExtMonitorGroupStatus(status *ChannelMonitorV3GroupStatus) bool {
	validState := func(value string) bool {
		switch value {
		case ChannelMonitorV3StatusOperational, ChannelMonitorV3StatusDegraded, ChannelMonitorV3StatusDown,
			ChannelMonitorV3StatusInsufficient, ChannelMonitorV3StatusUnknown, "observed", "errors_observed", "collecting":
			return true
		}
		return false
	}
	sources := []string{"none", "requests", "probe", "shared_probe"}
	if !validState(status.Status) || !slices.Contains(sources, status.Source) || len(status.Cells) > 120 || status.ProbeMetricsVersion < 0 {
		return false
	}
	for _, rate := range []*float64{status.RequestSuccessRate, status.ProbeSuccessRate, status.ProbeCacheReadRate, status.CacheReadRate, status.CachePeakHourRate} {
		if rate != nil && !(*rate >= 0 && *rate <= 100) {
			return false
		}
	}
	for i, cell := range status.Cells {
		if cell.Start.IsZero() || i > 0 && !cell.Start.After(status.Cells[i-1].Start) || !validState(cell.Status) || !slices.Contains(sources, cell.Source) {
			return false
		}
	}
	return true
}

type extMonitorStatusContextKey struct{}
type extMonitorStatusRead struct{ snap *ExtMonitorStatusSnapshot }

func (m *ExtMonitorV3) readStatus(ctx context.Context) (*ExtMonitorStatusSnapshot, error) {
	if read, ok := ctx.Value(extMonitorStatusContextKey{}).(extMonitorStatusRead); ok {
		return read.snap, nil
	}
	if m.redis == nil {
		return nil, infraerrors.ServiceUnavailable("STATUS_SNAPSHOT_UNAVAILABLE", "Status snapshot storage is unavailable")
	}
	raw, err := m.redis.HGet(ctx, extMonitorStatusKey, "payload").Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snap ExtMonitorStatusSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	if !snap.GeneratedAt.Add(extMonitorStatusTTL).After(m.now()) {
		return nil, nil
	}
	return &snap, nil
}

// ModelStatus uses one publication revision for both the group names and their
// availability, even if a new Redis write lands while reading the live catalog.
func (s *ChannelMonitorV3Service) ModelStatus(ctx context.Context, anonymous bool) ([]Group, map[int64]*ChannelMonitorV3GroupStatus, error) {
	if s == nil || s.ext == nil || s.ext.ModuleState() != "ext" {
		return []Group{}, map[int64]*ChannelMonitorV3GroupStatus{}, nil
	}
	snap, err := s.ext.readStatus(ctx)
	if err != nil {
		return nil, nil, err
	}
	ctx = context.WithValue(ctx, extMonitorStatusContextKey{}, extMonitorStatusRead{snap})
	groups, err := s.PublicStatusGroups(ctx, anonymous)
	if err != nil {
		return nil, nil, err
	}
	statuses, err := s.PlazaStatuses(ctx, groups, anonymous)
	return groups, statuses, err
}
