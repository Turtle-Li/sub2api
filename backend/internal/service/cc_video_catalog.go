package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"go.uber.org/zap"
)

func (a *Account) supportsCCLogicalModel(model string) bool {
	r := currentRegistry()
	return slices.ContainsFunc(r.skus[model], func(s ccSKU) bool { return r.allowsSKU(a, model, s.ID) })
}

const ccPricingLimit = 4 << 20

var ccNoReferenceVideo = regexp.MustCompile(`(?:^|[^\d])0\s*视频`)

type ccCatalogEntry struct {
	ModelPrice             float64
	SupportsReferenceVideo bool
}

// ccCatalogSnapshot holds the latest verified read-only snapshot from api.meaicc.com/api/pricing.
// It filters out delisted upstream SKUs, refreshes real-time upstream procurement costs
// (including default group_ratio), and enforces live "0 视频" capability restrictions for
// internal least-cost routing without altering user-facing per-second tariffs.
type ccCatalogSnapshot struct {
	Conflicts         map[string]bool
	SyncedAt          time.Time
	DefaultGroupRatio float64
	Models            map[string]ccCatalogEntry
	Discovered        map[string]ccCatalogEntry
	ActiveSKUs        map[string][]ccSKU
	RemovedSKUs       map[string][]string
	NewSeedance       []string
	RawItemCount      int
	// Preserve the last non-anomalous cost so an unchanged abnormal price
	// does not appear recovered on the very next refresh.
	priceAlerts map[string]float64
}

var ErrCCCatalogUnavailable = errors.New("视频报价暂不可用，本次未提交，请稍后重试")
var ccCatalogTTL = 30 * time.Minute

func (s *ccCatalogSnapshot) state(sku string) string {
	if s == nil || s.SyncedAt.IsZero() {
		return "uninitialized"
	}
	if age := time.Since(s.SyncedAt); age < 0 || age >= ccCatalogTTL {
		return "stale"
	}
	if s.Conflicts[sku] {
		return "conflicting"
	}
	return "fresh"
}

func CCVideoCatalogReady(sku string) bool {
	ccVideoCatalog.RLock()
	defer ccVideoCatalog.RUnlock()
	return ccVideoCatalog.snapshot.state(sku) == "fresh"
}

// Only failing a particular tier's complete procurement set is a catalogue
// outage. A healthy fallback remains usable even if one price conflicts.
func CCVideoCatalogUnavailable(model, size string, video bool) bool {
	r := currentRegistry()
	m := r.models[model]
	if !m.orderable() {
		return false
	}
	snap, _ := currentCCVideoCatalog()
	if snap.state("") != "fresh" {
		return true
	}
	if len(snap.Conflicts) == 0 {
		return false
	}
	res, ratio := m.canvas(size)
	matches := func(s ccSKU) bool { return s.matchesCanvas(res, ratio, video) }
	return !slices.ContainsFunc(r.available(model, true), matches) && slices.ContainsFunc(r.skus[model], func(s ccSKU) bool { return snap.Conflicts[s.ID] && matches(s) })
}

// NormalizeCCOffer is the procurement contract, independent of account and retail tariffs.
func NormalizeCCOffer(price, ratio float64, groups []string, description string) (cost float64, material string, eligible bool) {
	if !slices.Contains(groups, "default") {
		return 0, "", false
	}
	cost = ccLiveUpstreamCost(price, ratio)
	if cost <= 0 {
		return 0, "", false
	}
	material = "all"
	if ccNoReferenceVideo.MatchString(description) {
		material = "nv"
	}
	return cost, material, true
}

func isSeedanceCatalogName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if toleratedUnknownVideoModel.MatchString(strings.TrimPrefix(low, "cc-")) {
		return true
	}
	for _, m := range currentRegistry().models {
		if strings.Contains(low, m.Family) {
			return true
		}
	}
	return strings.Contains(low, "sd2") || strings.Contains(low, "sd-2") || strings.Contains(low, "seedance") || strings.Contains(low, "kling")
}

func ccLiveUpstreamCost(price, ratio float64) float64 {
	if !finitePositiveVideoCost(price) || !finitePositiveVideoCost(ratio) {
		return 0
	}
	v := ccDecimal(price)
	v.Mul(v, ccDecimal(ratio))
	out, err := strconv.ParseFloat(v.FloatString(6), 64)
	if err != nil || !finitePositiveVideoCost(out) {
		return 0
	}
	return out
}

func parseCCVideoPricingResponse(r io.Reader) (*ccCatalogSnapshot, error) {
	b, err := io.ReadAll(io.LimitReader(r, ccPricingLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > ccPricingLimit {
		return nil, errors.New("oversized CC pricing response")
	}
	// model_availability also lists historical SKUs. Only data is authoritative.
	var payload struct {
		Success    bool               `json:"success"`
		GroupRatio map[string]float64 `json:"group_ratio"`
		Data       []struct {
			Name        string   `json:"model_name"`
			Price       float64  `json:"model_price"`
			Groups      []string `json:"enable_groups"`
			Description string   `json:"description"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &payload) != nil || !payload.Success {
		return nil, errors.New("invalid CC pricing response")
	}
	ratio, ok := payload.GroupRatio["default"]
	if !ok {
		ratio = 1
	}
	if !finitePositiveVideoCost(ratio) {
		return nil, errors.New("invalid CC default group ratio")
	}
	registry := currentRegistry()
	known := make(map[string]bool, 32)
	for _, list := range registry.skus {
		for _, sku := range list {
			known[sku.ID] = true
		}
	}
	snapshot := &ccCatalogSnapshot{
		Conflicts:         make(map[string]bool),
		SyncedAt:          time.Now().UTC(),
		DefaultGroupRatio: ratio,
		Models:            make(map[string]ccCatalogEntry),
		Discovered:        make(map[string]ccCatalogEntry),
		ActiveSKUs:        make(map[string][]ccSKU, len(registry.skus)),
		RemovedSKUs:       make(map[string][]string, len(registry.skus)),
		RawItemCount:      len(payload.Data),
	}
	discovered := make(map[string]struct{})
	for _, row := range payload.Data {
		name := strings.TrimSpace(row.Name)
		cost, material, eligible := NormalizeCCOffer(row.Price, ratio, row.Groups, row.Description)
		if name == "" || !eligible || snapshot.Conflicts[name] {
			continue
		}
		entries := snapshot.Models
		if !known[name] {
			if !isSeedanceCatalogName(name) {
				continue
			}
			entries = snapshot.Discovered
			discovered[name] = struct{}{}
		}
		entry := ccCatalogEntry{ModelPrice: row.Price, SupportsReferenceVideo: material == "all"}
		if prev, exists := entries[name]; exists && (ccLiveUpstreamCost(prev.ModelPrice, ratio) != cost || prev.SupportsReferenceVideo != entry.SupportsReferenceVideo) {
			snapshot.Conflicts[name] = true
			delete(entries, name)
			delete(discovered, name)
			continue
		}
		entries[name] = entry
	}
	if len(snapshot.Models) == 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(snapshot.Conflicts)), func(id string) bool { return known[id] }) {
		return nil, errors.New("no active CC video models")
	}
	for model, baseline := range registry.skus {
		active := make([]ccSKU, 0, len(baseline))
		var removed []string
		for _, sku := range baseline {
			if sku.Status == "archived" {
				continue
			}
			entry, online := snapshot.Models[sku.ID]
			if !online {
				removed = append(removed, sku.ID)
				continue
			}
			cost := ccLiveUpstreamCost(entry.ModelPrice, ratio)
			if cost <= 0 {
				removed = append(removed, sku.ID)
				continue
			}
			updated := sku
			updated.UpstreamCost = cost
			if !entry.SupportsReferenceVideo {
				updated.Material = "nv"
			}
			active = append(active, updated)
		}
		snapshot.ActiveSKUs[model] = active
		if len(removed) > 0 {
			snapshot.RemovedSKUs[model] = removed
		}
	}
	for name := range discovered {
		snapshot.NewSeedance = append(snapshot.NewSeedance, name)
	}
	slices.Sort(snapshot.NewSeedance)
	return snapshot, nil
}

// Snapshots are immutable once published. Cooldowns survive catalog replacement.
var ccVideoCatalog = struct {
	sync.RWMutex
	snapshot      *ccCatalogSnapshot
	pendingLoss   map[string]bool
	cooldownUntil map[string]time.Time
}{cooldownUntil: make(map[string]time.Time)}

func currentCCVideoCatalog() (*ccCatalogSnapshot, map[string]time.Time) {
	ccVideoCatalog.RLock()
	defer ccVideoCatalog.RUnlock()
	return ccVideoCatalog.snapshot, maps.Clone(ccVideoCatalog.cooldownUntil)
}

func markCCUpstreamModelCooldown(id string, duration time.Duration) {
	ccVideoCatalog.Lock()
	defer ccVideoCatalog.Unlock()
	ccVideoCatalog.cooldownUntil[id] = time.Now().Add(duration)
}

// No static fallback for quotes, holds, probes or dispatch.
func ccCatalogSKUs(model string) []ccSKU {
	return currentRegistry().available(model, false)
}
func ccActiveSKUs(model string) []ccSKU { return currentRegistry().available(model, true) }
func (r *registrySnapshot) available(model string, schedule bool) []ccSKU {
	if !r.models[model].orderable() {
		return nil
	}
	snap, cooldown := currentCCVideoCatalog()
	if snap.state("") != "fresh" {
		return nil
	}
	var active []ccSKU
	for _, s := range r.skus[model] {
		if s.Status != "active" && s.Status != "canary" || schedule && time.Now().Before(cooldown[s.ID]) {
			continue
		}
		if snap.Conflicts[s.ID] {
			continue
		}
		regSKU := s
		entry, ok := snap.Models[s.ID]
		if !ok {
			entry, ok = snap.Discovered[s.ID]
		}
		if ok {
			s.UpstreamCost = ccLiveUpstreamCost(entry.ModelPrice, snap.DefaultGroupRatio)
			if !entry.SupportsReferenceVideo {
				s.Material = "nv"
			}
		} else if live, known := snap.ActiveSKUs[model]; known {
			i := slices.IndexFunc(live, func(x ccSKU) bool { return x.ID == s.ID })
			if i < 0 {
				continue
			}
			s.UpstreamCost = live[i].UpstreamCost
			if live[i].Material == "nv" {
				s.Material = "nv"
			}
		} else {
			continue
		}
		if !finitePositiveVideoCost(s.UpstreamCost) {
			continue
		}
		if oldAlertBase, quarantine := snap.priceAlerts[s.ID]; quarantine {
			// Only lift a prior price_anomaly quarantine when the candidate/active registry
			// has explicitly updated the SKU's baseline & registered cost to match live cost.
			if !ccPriceAnomalyClearedByRegistry(regSKU, s.UpstreamCost, oldAlertBase) {
				continue
			}
		}
		if !ccPriceAnomaly(s, 0) {
			active = append(active, s)
		}
	}
	return active
}

func CCVideoUpstreamStatus(model string) (delisted, coolingDown bool) {
	registry := currentRegistry()
	spec, known := registry.models[model]
	if !known || spec.Status == "draft" {
		return false, false
	}
	if !spec.orderable() {
		return true, false
	}
	snap, cooldown := currentCCVideoCatalog()
	list := registry.skus[model]
	if snap != nil {
		list = snap.ActiveSKUs[model]
		if len(list) == 0 {
			return true, false
		}
	}
	now := time.Now()
	return false, len(list) > 0 && !slices.ContainsFunc(list, func(s ccSKU) bool { return !now.Before(cooldown[s.ID]) })
}

func CCVideoTierUpstreamDelisted(model, size string) (resolution string, availableResolutions []string, delisted bool) {
	resolution, _ = ccCanvas(model, size)
	if resolution == "" {
		return "", nil, false
	}
	active := ccActiveSKUs(model)
	for _, tier := range currentRegistry().models[model].Resolutions {
		if slices.ContainsFunc(active, func(s ccSKU) bool { return s.Resolution == tier }) {
			availableResolutions = append(availableResolutions, tier)
		}
	}
	return resolution, availableResolutions, !slices.Contains(availableResolutions, resolution)
}

func CCVideoSuggestedAlternatives(requestedModel string, available []VideoStudioModel) []string {
	family, _, _ := strings.Cut(requestedModel, "-")
	preferred, other := []string{}, []string{}
	seen := map[string]bool{requestedModel: true, "": true}
	for _, m := range available {
		if seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		if IsCCVideoModel(m.ID) {
			// Display-only suggestions use the caller's authorized list on cold start.
			if CCVideoCatalogReady("") && len(ccActiveSKUs(m.ID)) == 0 {
				continue
			}
			if strings.HasPrefix(m.ID, family+"-") {
				preferred = append(preferred, m.ID)
				continue
			}
		}
		other = append(other, m.ID)
	}
	return append(preferred, other...)
}

func applyCCVideoCatalogSnapshot(next *ccCatalogSnapshot) {
	if next == nil {
		return
	}
	ccVideoCatalog.Lock()
	prev := ccVideoCatalog.snapshot
	if prev != nil {
		lost := make(map[string]bool)
		for id := range prev.Models {
			if _, ok := next.Models[id]; !ok && !next.Conflicts[id] {
				lost[id] = true
			}
		}
		if 2*len(lost) > len(prev.Models) && !maps.Equal(lost, ccVideoCatalog.pendingLoss) {
			ccVideoCatalog.pendingLoss = lost
			if len(next.Conflicts) > 0 {
				// Retaining previous prices must never reopen a conflicting SKU.
				retained := *prev
				retained.Conflicts = make(map[string]bool)
				maps.Copy(retained.Conflicts, prev.Conflicts)
				maps.Copy(retained.Conflicts, next.Conflicts)
				ccVideoCatalog.snapshot = &retained
			}
			ccVideoCatalog.Unlock()
			slog.Warn("CC video pricing snapshot incomplete; waiting for confirmation", "lost", len(lost), "previous", len(prev.Models))
			return
		}
	}
	ccVideoCatalog.pendingLoss = nil
	ccVideoCatalog.snapshot = next
	ccVideoCatalog.Unlock()

	prevCosts := map[string]float64{}
	prevRemoved := map[string]bool{}
	if prev != nil {
		for _, list := range prev.ActiveSKUs {
			for _, sku := range list {
				prevCosts[sku.ID] = sku.UpstreamCost
			}
		}
		for _, ids := range prev.RemovedSKUs {
			for _, id := range ids {
				prevRemoved[id] = true
			}
		}
	} else {
		for _, list := range currentRegistry().skus {
			for _, sku := range list {
				prevCosts[sku.ID] = sku.UpstreamCost
			}
		}
	}

	for model, spec := range currentRegistry().models {
		removed := next.RemovedSKUs[model]
		newlyRemoved := make([]string, 0, len(removed))
		for _, id := range removed {
			if !prevRemoved[id] {
				newlyRemoved = append(newlyRemoved, id)
			}
		}
		if len(newlyRemoved) > 0 {
			logger.L().Warn("cc_video.upstream_sku_removed",
				zap.String("logical_model", model),
				zap.Strings("removed_skus", newlyRemoved),
				zap.Int("remaining_skus", len(next.ActiveSKUs[model])),
			)
		}
		for _, sku := range next.ActiveSKUs[model] {
			if oldPrice, ok := prevCosts[sku.ID]; ok && math.Abs(oldPrice-sku.UpstreamCost) > 1e-8 {
				fields := []zap.Field{
					zap.String("logical_model", model),
					zap.String("upstream_sku", sku.ID),
					zap.String("upstream_unit", sku.UpstreamUnit),
					zap.Float64("old_cost", oldPrice),
					zap.Float64("new_cost", sku.UpstreamCost),
				}
				anomaly := ccPriceAnomaly(sku, oldPrice)
				if anomaly {
					logger.L().Warn("cc_video.upstream_sku_price_anomaly", fields...)
				} else {
					logger.L().Info("cc_video.upstream_sku_price_changed", fields...)
				}
			}
		}
		for _, res := range spec.Resolutions {
			hasActive := slices.ContainsFunc(next.ActiveSKUs[model], func(s ccSKU) bool {
				return s.Resolution == res
			})
			if !hasActive {
				logger.L().Warn("cc_video.upstream_tier_unavailable",
					zap.String("logical_model", model),
					zap.String("resolution", res),
				)
			}
		}
	}
	if len(next.NewSeedance) > 0 && (prev == nil || !slices.Equal(prev.NewSeedance, next.NewSeedance)) {
		logger.L().Info("cc_video.upstream_new_sku_discovered",
			zap.Strings("discovered_skus", next.NewSeedance),
		)
	}
}

var ccCatalogRefresh = make(chan struct{}, 1)

func triggerCCVideoCatalogRefresh() {
	select {
	case ccCatalogRefresh <- struct{}{}:
	default:
	}
}

func (s *OpenAIGatewayService) refreshCCVideoCatalog(ctx context.Context, client *http.Client) error {
	target, err := s.validateOutboundURL(CCVideoOrigin + "/api/pricing")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CC pricing HTTP %d", resp.StatusCode)
	}
	snapshot, err := parseCCVideoPricingResponse(resp.Body)
	if err != nil {
		return err
	}
	prev, _ := currentCCVideoCatalog()
	snapshot.priceAlerts = ccPriceAlerts(prev, snapshot)
	applyCCVideoCatalogSnapshot(snapshot)
	if accepted, _ := currentCCVideoCatalog(); accepted == snapshot {
		s.saveCCHealth(ctx, "catalog", ccCatalogHealth(snapshot)...)
	}
	return nil
}

func (s *OpenAIGatewayService) startCCVideoCatalogSync() func() {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runCCVideoCatalogSync(ctx, client, ccCatalogRefresh)
	}()
	return func() { cancel(); <-done }
}

func (s *OpenAIGatewayService) runCCVideoCatalogSync(ctx context.Context, client *http.Client, refresh <-chan struct{}) {
	failures := 0
	timer := time.NewTimer(0)
	defer timer.Stop()
	var earliest time.Time
	ready, _ := currentCCVideoCatalog()
	loaded := ready != nil
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh:
			// Coalesce bursts without losing a rejection just after a scheduled refresh.
			if delay := time.Until(earliest); delay > 0 {
				timer.Reset(delay)
				continue
			}
		case <-timer.C:
		}
		if !runtimegate.SharedWorkAllowed() {
			timer.Reset(30 * time.Second)
			continue
		}
		earliest = time.Now().Add(5 * time.Second)
		if err := s.refreshCCVideoCatalog(ctx, client); err == nil {
			loaded = true
			failures = 0
			s.saveCCHealth(ctx, "catalog_sync_failed:pricing")
		} else if ctx.Err() == nil {
			failures++
			if failures >= 3 {
				s.saveCCHealth(ctx, "catalog_sync_failed:pricing", CCHealthSignal{Kind: "catalog_sync_failed", Dimension: "pricing"})
			}
			slog.Warn("CC video catalog refresh failed; retaining last snapshot", "consecutive_failures", failures)
		}
		if loaded {
			timer.Reset(5 * time.Minute)
		} else {
			timer.Reset(30 * time.Second)
		}
	}
}

// MediaStudioCCRoutingTier summarizes live upstream procurement costs and availability
// for one resolution tier so admins see real-time margins and delisting alerts.
type MediaStudioCCRoutingTier struct {
	PerSecondCost       *float64 `json:"per_second_cost,omitempty"`
	PerRequestCost      *float64 `json:"per_request_cost,omitempty"`
	RefVideoRequestCost *float64 `json:"ref_video_request_cost,omitempty"`
	MaxRequestCost      *float64 `json:"max_request_cost,omitempty"`
	ActiveSKUCount      int      `json:"active_sku_count"`
}

type MediaStudioCCRoutingStatus struct {
	VideoStudioModel
	CatalogState string                              `json:"catalog_state"`
	SKUs         []DynamicCCSKU                      `json:"skus"`
	Live         bool                                `json:"live"`
	SyncedAt     string                              `json:"synced_at,omitempty"`
	PricingModel string                              `json:"pricing_model,omitempty"`
	MinSeconds   int                                 `json:"min_seconds"`
	MaxSeconds   int                                 `json:"max_seconds"`
	Tiers        map[string]MediaStudioCCRoutingTier `json:"tiers"`
	RemovedSKUs  []string                            `json:"removed_skus,omitempty"`
}

// CCVideoAdminRoutingStatus projects the currently active upstream SKU costs and
// delisting state for a logical CC model.
func CCVideoAdminRoutingStatus(model string) *MediaStudioCCRoutingStatus {
	registry := currentRegistry()
	spec, ok := registry.models[model]
	if !ok {
		return nil
	}
	snap, _ := currentCCVideoCatalog()
	skus := registry.available(model, true)
	pricingModel := spec.PricingMode
	out := &MediaStudioCCRoutingStatus{VideoStudioModel: registry.studioModel(model), SKUs: slices.Clone(registry.skus[model]),
		CatalogState: snap.state(""),
		Live:         snap.state("") == "fresh",
		PricingModel: pricingModel,
		MinSeconds:   spec.MinSeconds,
		MaxSeconds:   spec.MaxSeconds,
		Tiers:        make(map[string]MediaStudioCCRoutingTier, len(spec.Resolutions)),
	}
	out.Currency = PricingCurrencyCNY
	for i, sku := range out.SKUs {
		if sku.Status == "archived" {
			continue
		}
		if snap != nil {
			if snap.state(sku.ID) == "conflicting" {
				out.CatalogState = "conflicting"
			}
			for _, live := range snap.ActiveSKUs[model] {
				if live.ID == sku.ID {
					sku.UpstreamCost = live.UpstreamCost
					break
				}
			}
			if _, bad := snap.priceAlerts[sku.ID]; bad || snap.Conflicts[sku.ID] {
				sku.Status = "quarantine"
			} else if slices.Contains(snap.RemovedSKUs[model], sku.ID) {
				sku.Status = "delisted"
			}
		}
		if ccPriceAnomaly(sku, 0) {
			sku.Status = "quarantine"
		}
		out.SKUs[i] = sku
	}
	if snap != nil {
		out.SyncedAt = snap.SyncedAt.Format(time.RFC3339)
		if removed := snap.RemovedSKUs[model]; len(removed) > 0 {
			out.RemovedSKUs = slices.Clone(removed)
		}
	}
	for _, res := range spec.Resolutions {
		var tier MediaStudioCCRoutingTier
		for _, sku := range skus {
			if sku.Resolution != res {
				continue
			}
			tier.ActiveSKUCount++
			c := sku.UpstreamCost
			switch sku.UpstreamUnit {
			case "second":
				if tier.PerSecondCost == nil || c < *tier.PerSecondCost {
					v := c
					tier.PerSecondCost = &v
				}
			case "request":
				if tier.PerRequestCost == nil || c < *tier.PerRequestCost {
					v := c
					tier.PerRequestCost = &v
				}
				if tier.MaxRequestCost == nil || c > *tier.MaxRequestCost {
					v := c
					tier.MaxRequestCost = &v
				}
				if sku.Material == "all" && (tier.RefVideoRequestCost == nil || c < *tier.RefVideoRequestCost) {
					v := c
					tier.RefVideoRequestCost = &v
				}
			}
		}
		out.Tiers[res] = tier
	}
	return out
}
