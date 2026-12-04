package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/redis/go-redis/v9"
)

const (
	ExtMonitorV3Module        = "channel_monitor_v3"
	ExtMonitorV3BodyLimit     = 512 << 10
	extMonitorProbeConfigKey  = "ext_monitor_v3_probe_config_snapshot"
	extMonitorProbeStaleAfter = 15 * time.Minute
)

var (
	errExtMonitorProbeUnavailable = infraerrors.ServiceUnavailable("PROBE_CONFIG_UNAVAILABLE", "Extension monitor probe configuration is unavailable")
	errExtMonitorProbeConflict    = infraerrors.Conflict("CONFIG_REVISION_CONFLICT", "Probe configuration is older than or disagrees with the persisted revision")
)

type ExtMonitorV3 struct {
	state            string
	db               *sql.DB
	redis            *redis.Client
	ops              extMonitorOpsPrefs
	email            extMonitorEmailSender
	now              func() time.Time
	configMu         sync.Mutex // Prevent out-of-order publication inside this slot.
	probeConfig      atomic.Pointer[extMonitorProbeSnapshot]
	probeStaleTotal  atomic.Uint64
	probeStaleWarnAt atomic.Int64
}

func ProvideExtMonitorV3(cfg *config.Config, db *sql.DB, rdb *redis.Client, ops *OpsService, email *NotificationEmailService) *ExtMonitorV3 {
	m := &ExtMonitorV3{state: "core", db: db, redis: rdb, now: time.Now}
	if cfg != nil {
		m.state = cfg.ExtBridge.ModuleState(ExtMonitorV3Module)
	}
	if ops != nil {
		m.ops = ops
	}
	if email != nil {
		m.email = email
	}
	return m
}

func (m *ExtMonitorV3) ModuleState() string {
	if m == nil {
		return "core"
	}
	return m.state
}

type ExtMonitorV3MetricsSnapshot struct {
	ProbeConfigStaleTotal uint64 `json:"ext_monitor_probe_config_stale_total"`
}

func (m *ExtMonitorV3) MetricsSnapshot() ExtMonitorV3MetricsSnapshot {
	return ExtMonitorV3MetricsSnapshot{ProbeConfigStaleTotal: m.probeStaleTotal.Load()}
}

type ExtMonitorProbeConfig struct {
	Revision      int64                            `json:"revision"`
	UpdatedAt     time.Time                        `json:"updated_at"`
	PublicEnabled bool                             `json:"public_enabled"`
	GroupProbe    ChannelMonitorV3GroupProbeConfig `json:"group_probe"`
}

type extMonitorProbeSnapshot struct {
	revision   int64
	receivedAt time.Time // Database receipt clock, never the caller's timestamp.
	config     ChannelMonitorV3Config
}

func (p ExtMonitorProbeConfig) snapshot() *extMonitorProbeSnapshot {
	return &extMonitorProbeSnapshot{revision: p.Revision, config: ChannelMonitorV3Config{PublicEnabled: p.PublicEnabled, GroupProbe: p.GroupProbe}}
}

func (s *ChannelMonitorV3Service) SyncExtProbeConfig(ctx context.Context, p ExtMonitorProbeConfig) error {
	if s.ext == nil || s.ext.db == nil {
		return errExtMonitorProbeUnavailable
	}
	if p.Revision <= 0 || p.UpdatedAt.IsZero() {
		return channelMonitorV3Invalid("revision and updated_at are required")
	}
	// Clone all caller-owned storage before validating or publishing.
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var committed ExtMonitorProbeConfig
	if err := json.Unmarshal(raw, &committed); err != nil {
		return err
	}
	persisted := committed
	persisted.GroupProbe.Groups = slices.Clone(committed.GroupProbe.Groups)
	m := s.ext
	m.configMu.Lock()
	defer m.configMu.Unlock()
	previous, err := m.readProbeSnapshot(ctx)
	if err != nil {
		return err
	}
	if previous != nil && p.Revision < previous.revision {
		return errExtMonitorProbeConflict
	}
	// A heartbeat must continue working if Core later removes a target. The
	// live admission checks still suppress that target, without pausing all peers.
	if previous == nil || p.Revision > previous.revision {
		if err := normalizeChannelMonitorV3ProbeTargets(&committed.GroupProbe, nil); err != nil {
			return err
		}
		if err := s.validateGroupProbesWithPrevious(ctx, &committed.GroupProbe, func(context.Context) (*ChannelMonitorV3Config, error) {
			if previous == nil {
				return nil, nil
			}
			return &previous.config, nil
		}); errors.Is(err, ErrGroupNotFound) {
			return channelMonitorV3Invalid("probe group or text model is unavailable")
		} else if err != nil {
			return err
		}
	}
	stamp := committed.UpdatedAt.UTC().Format(extMonitorTimeFormat)
	// PostgreSQL timestamptz is microsecond-precision. The fixed-width UTC
	// timestamp retains nanosecond ordering for equal-revision heartbeats.
	raw, err = json.Marshal(struct {
		ExtMonitorProbeConfig
		UpdatedAt string `json:"updated_at"`
	}{persisted, stamp})
	if err != nil {
		return err
	}
	snap := committed.snapshot()
	if previous != nil && previous.revision == p.Revision {
		// Only an exact (already validated) payload is eligible in PostgreSQL.
		snap.config = previous.config
	}
	err = m.db.QueryRowContext(ctx, `INSERT INTO settings AS s(key,value,updated_at) VALUES($1,$2,clock_timestamp())
 ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value, updated_at=clock_timestamp()
 WHERE (s.value::jsonb->>'revision')::bigint < $3
    OR ((s.value::jsonb - 'updated_at') = (EXCLUDED.value::jsonb - 'updated_at')
        AND (s.value::jsonb->>'updated_at') COLLATE "C" <= $4)
 RETURNING updated_at`, extMonitorProbeConfigKey, string(raw), committed.Revision, stamp).Scan(&snap.receivedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return errExtMonitorProbeConflict
	}
	if err != nil {
		return err
	}
	m.probeConfig.Store(snap)
	return nil
}

func (m *ExtMonitorV3) readProbeSnapshot(ctx context.Context) (*extMonitorProbeSnapshot, error) {
	var received time.Time
	var raw string
	err := m.db.QueryRowContext(ctx, `SELECT value, updated_at FROM settings WHERE key=$1`, extMonitorProbeConfigKey).Scan(&raw, &received)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p ExtMonitorProbeConfig
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	if p.Revision <= 0 || p.UpdatedAt.IsZero() || received.IsZero() {
		return nil, errExtMonitorProbeUnavailable
	}
	if err := normalizeChannelMonitorV3ProbeTargets(&p.GroupProbe, nil); err != nil {
		return nil, err
	}
	snap := p.snapshot()
	snap.receivedAt = received
	return snap, nil
}

func (m *ExtMonitorV3) RefreshProbeConfig(ctx context.Context) error {
	if m.db == nil {
		return errExtMonitorProbeUnavailable
	}
	m.configMu.Lock()
	defer m.configMu.Unlock()
	snap, err := m.readProbeSnapshot(ctx)
	if err == nil {
		m.probeConfig.Store(snap)
	}
	return err
}

func (m *ExtMonitorV3) pollProbeConfig(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		refresh, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := m.RefreshProbeConfig(refresh)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("ext_monitor_probe_config_refresh_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *ExtMonitorV3) activeProbeConfig(ctx context.Context) (*ChannelMonitorV3Config, error) {
	snap := m.probeConfig.Load()
	if snap == nil {
		_ = m.RefreshProbeConfig(ctx)
		snap = m.probeConfig.Load()
	}
	now := m.now()
	if snap == nil || now.Sub(snap.receivedAt) > extMonitorProbeStaleAfter {
		m.probeStaleTotal.Add(1)
		if last := m.probeStaleWarnAt.Load(); (last == 0 || now.Unix()-last >= 60) && m.probeStaleWarnAt.CompareAndSwap(last, now.Unix()) {
			slog.Warn("ext_monitor_probe_config_stale", "missing", snap == nil)
		}
		return nil, errExtMonitorProbeUnavailable
	}
	return &snap.config, nil
}
