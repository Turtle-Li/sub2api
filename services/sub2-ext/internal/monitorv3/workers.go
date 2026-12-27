package monitorv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/dblock"
	"github.com/Turtle-Li/sub2-ext/internal/metrics"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	syncLock     int64 = 0x535542324d330001
	probeLock    int64 = 0x535542324d330002
	snapshotLock int64 = 0x535542324d330003
	// Match Core's ExtMonitorV3BodyLimit without coupling the two Go modules.
	statusSnapshotLimit = 512 << 10
)

type CoreMonitor interface {
	FetchMonitorSync(context.Context, coreclient.ExtMonitorSyncQuery) (coreclient.ExtMonitorSyncPage, error)
	SyncMonitorProbeConfig(context.Context, coreclient.ExtMonitorProbeConfig) error
	WriteMonitorStatusSnapshot(context.Context, coreclient.ExtMonitorStatusSnapshot) error
}

type Extension struct {
	service  *ChannelMonitorV3Service
	repo     *channelMonitorV3Repository
	lockPool *pgxpool.Pool
	core     CoreMonitor
	paused   bool
	metrics  *metrics.Metrics
	log      *slog.Logger
	// Event is coalesced; workers always reread committed configuration.
	changes       chan struct{}
	syncCompleted chan struct{}
}

func New(pool, lockPool *pgxpool.Pool, core CoreMonitor, paused bool, m *metrics.Metrics, log *slog.Logger) *Extension {
	repo := &channelMonitorV3Repository{db: pool}
	return &Extension{service: NewChannelMonitorV3Service(repo, repo), repo: repo, lockPool: lockPool, core: core, paused: paused, metrics: m, log: log, changes: make(chan struct{}, 1), syncCompleted: make(chan struct{}, 1)}
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (e *Extension) withLock(ctx context.Context, key int64, work func(context.Context) error) error {
	lease, ok, err := dblock.AdvisoryLock(ctx, e.lockPool, key, 5*time.Second)
	if err != nil || !ok {
		return err
	}
	defer lease.Release()
	return work(lease.Work)
}

func (e *Extension) SyncNow(ctx context.Context) error {
	return e.withLock(ctx, syncLock, func(ctx context.Context) error {
		q, err := e.repo.syncQuery(ctx)
		if err != nil {
			return err
		}
		groups := true
		for {
			p, err := e.core.FetchMonitorSync(ctx, q)
			if err != nil {
				return err
			}
			if err = e.repo.applyPage(ctx, q, p, groups, e.paused); err != nil {
				return err
			}
			var lag float64
			if p.DataThrough != nil {
				lag = max(0, p.ServerTime.Sub(*p.DataThrough).Seconds())
			}
			if e.metrics != nil {
				e.metrics.MonitorLag(lag)
			}
			if groups {
				q.GroupAfterID = p.NextGroupID
				groups = p.HasMoreGroups
				// After a restart, finish the checkpointed sweep, then take a fresh
				// sweep next cycle; do not start over while draining a facts backlog.
				q.IncludeCache = groups
			}
			if !p.HasMoreFacts && !p.HasMoreProbes && !groups {
				signal(e.syncCompleted)
				return nil
			}
			q.Watermark, q.FactsCursor, q.ProbeAfterID = p.NextWatermark, p.NextFactsCursor, p.NextProbeID
		}
	})
}

func (e *Extension) SyncProbeConfigNow(ctx context.Context) error {
	if e.paused {
		return nil
	}
	return e.withLock(ctx, probeLock, func(ctx context.Context) error {
		// The heartbeat advances monotonically even with equal clocks or NTP skew.
		cfg, err := scanChannelMonitorV3Config(e.repo.db.QueryRow(ctx, `UPDATE channel_monitor_v3_config
   SET updated_at=GREATEST(clock_timestamp(),updated_at+interval '1 microsecond') WHERE id=1 RETURNING `+channelMonitorV3ConfigColumns))
		if err != nil {
			return err
		}
		return e.core.SyncMonitorProbeConfig(ctx, coreclient.ExtMonitorProbeConfig{Revision: int64(cfg.Version), UpdatedAt: cfg.UpdatedAt.UTC(), PublicEnabled: cfg.PublicEnabled, GroupProbe: cfg.GroupProbe})
	})
}

func (e *Extension) PublishStatusSnapshotNow(ctx context.Context) error {
	if e.paused {
		return nil
	}
	return e.withLock(ctx, snapshotLock, func(ctx context.Context) error {
		var ready bool
		if err := e.repo.db.QueryRow(ctx, `SELECT initial_sync_complete FROM ext_monitor_v3_sync_state WHERE id=1`).Scan(&ready); err != nil || !ready {
			return err
		}
		cfg, err := e.repo.GetConfig(ctx)
		if err != nil {
			return err
		}
		snap := coreclient.ExtMonitorStatusSnapshot{PublicEnabled: cfg.PublicEnabled, ListedGroupIDs: []int64{}, Groups: []coreclient.ExtMonitorStatusGroup{}, GeneratedAt: e.service.now().UTC()}
		targets := map[int64]ChannelMonitorV3GroupProbeTarget{}
		for _, t := range cfg.GroupProbe.Groups {
			if t.IsListed() {
				targets[t.GroupID] = t
				snap.ListedGroupIDs = append(snap.ListedGroupIDs, t.GroupID)
			}
		}
		groups, err := e.repo.groupsByID(ctx, snap.ListedGroupIDs)
		if err != nil {
			return err
		}
		public := make([]Group, 0, len(groups))
		for _, g := range groups {
			if g.Status == StatusActive && !g.IsExclusive {
				public = append(public, g)
			}
		}
		statuses, err := e.service.plazaStatuses(ctx, public, cfg)
		if err != nil {
			return err
		}
		for _, id := range snap.ListedGroupIDs {
			if status := statuses[id]; status != nil {
				t := targets[id]
				status.DisplayName, status.ProbeModel = "", ""
				snap.Groups = append(snap.Groups, coreclient.ExtMonitorStatusGroup{GroupID: id, DisplayName: t.DisplayName, ProbeModel: t.Model, Status: status})
			}
		}
		return e.publishStatusSnapshot(ctx, snap)
	})
}

func (e *Extension) publishStatusSnapshot(ctx context.Context, snap coreclient.ExtMonitorStatusSnapshot) error {
	// coreclient.monitor marshals this exact value with encoding/json.
	raw, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("encode monitor status snapshot: %w", err)
	}
	size := len(raw)
	if size*5 >= statusSnapshotLimit*4 {
		log := e.log
		if log == nil {
			log = slog.Default()
		}
		log = log.With("payload_bytes", size, "limit_bytes", statusSnapshotLimit,
			"group_count", len(snap.Groups), "utilization_pct", float64(size)*100/statusSnapshotLimit)
		if size >= statusSnapshotLimit {
			log.ErrorContext(ctx, "monitor status snapshot exceeds Core capacity")
			return fmt.Errorf("monitor status snapshot is %d bytes for %d groups, must be below %d bytes", size, len(snap.Groups), statusSnapshotLimit)
		}
		log.WarnContext(ctx, "monitor status snapshot nearing Core capacity")
	}
	return e.core.WriteMonitorStatusSnapshot(ctx, snap)
}

func (e *Extension) Run(ctx context.Context, syncEvery, probeEvery, snapshotEvery time.Duration) {
	var workers sync.WaitGroup
	run := func(name string, every time.Duration, trigger, also <-chan struct{}, f func(context.Context) error) {
		workers.Go(func() {
			ticker := time.NewTicker(every)
			defer ticker.Stop()
			for ctx.Err() == nil {
				if err := f(ctx); err != nil && ctx.Err() == nil {
					var remote *coreclient.HTTPError
					if errors.As(err, &remote) {
						e.log.Warn("monitor worker failed", "worker", name, "http_status", remote.Status, "code", remote.Code)
					} else {
						e.log.Warn("monitor worker failed", "worker", name, "error_type", fmt.Sprintf("%T", err))
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				case <-trigger:
				case <-also:
				}
			}
		})
	}
	snapshotChange := make(chan struct{}, 1)
	run("sync", syncEvery, nil, nil, e.SyncNow)
	if !e.paused {
		run("probe_config", probeEvery, e.changes, nil, func(ctx context.Context) error { err := e.SyncProbeConfigNow(ctx); signal(snapshotChange); return err })
		run("status_snapshot", snapshotEvery, snapshotChange, e.syncCompleted, e.PublishStatusSnapshotNow)
	}
	workers.Wait()
}
