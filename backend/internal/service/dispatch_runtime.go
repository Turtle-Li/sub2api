package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
)

const registryChanged = "video_registry_changed"
const pricingChanged = "pricing_overrides_changed"

type DispatchPubSub interface {
	Publish(ctx context.Context, channel, payload string) error
	Subscribe(ctx context.Context, channels ...string) (<-chan string, func() error)
	SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error)
}

type DispatchRuntime struct {
	db          *sql.DB
	pubsub      DispatchPubSub
	settings    *SettingService
	publish     *MediaPublishService
	refreshMu   sync.Mutex
	lastPricing time.Time
	lastCatalog time.Time
	nonceMu     sync.Mutex
	nonces      map[string]time.Time
	upstreamMu  sync.Mutex
	upstream    map[string]dispatchUpstream
}

func NewDispatchRuntime(db *sql.DB, pubsub DispatchPubSub, settings *SettingService, publish *MediaPublishService) *DispatchRuntime {
	d := &DispatchRuntime{db: db, pubsub: pubsub, settings: settings, publish: publish, nonces: map[string]time.Time{}, upstream: map[string]dispatchUpstream{}}
	if settings != nil {
		settings.broadcastPricing = d.broadcastPricing
	}
	return d
}
func NewWorkerDispatchRuntime(db *sql.DB, pubsub DispatchPubSub) *DispatchRuntime {
	return NewDispatchRuntime(db, pubsub, nil, nil)
}

func (d *DispatchRuntime) broadcastPricing(ctx context.Context) { d.broadcast(ctx, pricingChanged) }
func (d *DispatchRuntime) broadcast(ctx context.Context, channel string) {
	if d.pubsub != nil {
		if err := d.pubsub.Publish(ctx, channel, "reload"); err != nil {
			slog.Warn("dispatch notification unavailable", "channel", channel)
		}
	}
}
func (d *DispatchRuntime) refresh(ctx context.Context) error {
	d.refreshMu.Lock()
	defer d.refreshMu.Unlock()
	var id string
	var v int64
	err := d.db.QueryRowContext(ctx, `SELECT active_revision_id,pointer_version FROM video_model_registry_pointer WHERE singleton`).Scan(&id, &v)
	if errors.Is(err, sql.ErrNoRows) {
		// Only the API runtime bootstraps persistent state. The narrow worker waits for it.
		if d.publish == nil {
			return sql.ErrNoRows
		}
		seed := compiledSeed
		raw, _ := json.Marshal(seed.payload)
		if _, err = d.db.ExecContext(ctx, `INSERT INTO video_model_registry_revisions(id,payload,sha256,required_capability,created_by) VALUES($1,$2::jsonb,$3,$4,'bootstrap') ON CONFLICT DO NOTHING`, seed.id, string(raw), ccHash(seed.payload), seed.payload.RequiredCapability); err != nil {
			return err
		}
		if _, err = d.db.ExecContext(ctx, `INSERT INTO video_model_registry_pointer(active_revision_id) VALUES($1) ON CONFLICT DO NOTHING`, seed.id); err != nil {
			return err
		}
		if err = d.db.QueryRowContext(ctx, `SELECT active_revision_id,pointer_version FROM video_model_registry_pointer WHERE singleton`).Scan(&id, &v); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if r := currentRegistry(); r != compiledSeed && r.id == id && r.version == v {
		return nil
	}
	r, err := readRegistry(ctx, d.db, id, v)
	if err != nil {
		return err
	}
	installRegistry(r)
	if d.publish != nil {
		d.publish.invalidatePlazaCaches()
	}
	triggerCCVideoCatalogRefresh()
	return nil
}
func (d *DispatchRuntime) reloadPricing(ctx context.Context, force bool) {
	if d.settings == nil {
		return
	}
	d.refreshMu.Lock()
	defer d.refreshMu.Unlock()
	var at time.Time
	err := d.db.QueryRowContext(ctx, `SELECT updated_at FROM settings WHERE key=$1`, SettingKeyCustomModelPricingDefaults).Scan(&at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return
	}
	if force || !at.Equal(d.lastPricing) {
		if d.settings.SyncCustomModelPricingToPricingService(ctx) == nil {
			d.lastPricing = at
		}
	}
}

func (d *DispatchRuntime) Start(version, slot string) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	id := uuid.NewString()
	if s := os.Getenv("SUB2API_SLOT"); s != "" && slot != "worker" {
		slot = s
	}
	heartbeat := func() {
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		_, err := d.db.ExecContext(c, `INSERT INTO process_heartbeats(process_id,slot,binary_version,registry_capability_version) VALUES($1,$2,$3,$4) ON CONFLICT(process_id) DO UPDATE SET last_seen=now()`, id, slot, version, RegistryCapability)
		if refreshErr := d.refresh(c); err != nil || refreshErr != nil {
			slog.Warn("registry_degraded=1", "slot", slot)
		}
	}
	heartbeat()
	go func() {
		defer close(done)
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		pricing := time.NewTicker(30 * time.Second)
		defer pricing.Stop()
		var events <-chan string
		if d.pubsub != nil {
			ch, closeSub := d.pubsub.Subscribe(ctx, registryChanged, pricingChanged)
			if closeSub != nil {
				defer func() { _ = closeSub() }()
			}
			events = ch
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				heartbeat()
			case <-pricing.C:
				d.observePrices(ctx)
				d.reloadPricing(ctx, false)
			case channel, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				if channel == pricingChanged {
					d.reloadPricing(ctx, true)
				} else if d.refresh(ctx) != nil {
					slog.Warn("registry_degraded=1")
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (d *DispatchRuntime) ClaimNonce(ctx context.Context, nonce string) bool {
	if d.pubsub != nil {
		ok, err := d.pubsub.SetNX(ctx, "dispatch:nonce:"+nonce, 1, 5*time.Minute)
		return err == nil && ok
	}
	d.nonceMu.Lock()
	defer d.nonceMu.Unlock()
	now := time.Now()
	if d.nonces[nonce].After(now) {
		return false
	}
	if len(d.nonces) >= 16384 {
		for k, expiry := range d.nonces {
			if !expiry.After(now) {
				delete(d.nonces, k)
			}
		}
		if len(d.nonces) >= 16384 {
			return false
		}
	}
	d.nonces[nonce] = now.Add(5 * time.Minute)
	return true
}
func (s *SettingService) SetDispatchSwitches(ctx context.Context, values map[string]bool) error {
	patch := map[string]string{}
	for k, v := range values {
		if k != "dispatch_writes_enabled" && k != "dispatch_l1_enabled" {
			return errors.New("unsupported switch")
		}
		patch[k] = strconv.FormatBool(v)
	}
	return s.settingRepo.SetMultiple(ctx, patch)
}

// Distinct successful upstream polls only. A gap breaks the stability window;
// neither a registry seed nor a repeated sample can establish L1 eligibility.
func (d *DispatchRuntime) observePrices(ctx context.Context) {
	snap, _ := currentCCVideoCatalog()
	if snap.state("") != "fresh" || !snap.SyncedAt.After(d.lastCatalog) {
		return
	}
	for _, list := range snap.ActiveSKUs {
		for _, sku := range list {
			if _, quarantined := snap.priceAlerts[sku.ID]; quarantined {
				continue
			}
			_, err := d.db.ExecContext(ctx, `INSERT INTO dispatch_price_observations AS o(sku_id,cost,first_seen,last_seen) VALUES($1,$2,$3,$3)
 ON CONFLICT(sku_id) DO UPDATE SET cost=excluded.cost,last_seen=excluded.last_seen,
 samples=CASE WHEN o.cost=excluded.cost AND excluded.last_seen-o.last_seen<interval '30 minutes' THEN o.samples+1 ELSE 1 END,
 first_seen=CASE WHEN o.cost=excluded.cost AND excluded.last_seen-o.last_seen<interval '30 minutes' THEN o.first_seen ELSE excluded.first_seen END
 WHERE excluded.last_seen>o.last_seen+interval '1 minute' OR o.cost<>excluded.cost AND excluded.last_seen>o.last_seen`, sku.ID, sku.UpstreamCost, snap.SyncedAt)
			if err != nil {
				return
			}
		}
	}
	d.lastCatalog = snap.SyncedAt
}
