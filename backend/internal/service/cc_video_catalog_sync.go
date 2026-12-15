package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"go.uber.org/zap"
)

const (
	ccCatalogPricingURL    = CCVideoOrigin + "/api/pricing"
	ccCatalogSyncInterval  = 10 * time.Minute
	ccCatalogInitialDelay  = 5 * time.Second
	ccCatalogResponseLimit = 2 << 20
	ccCatalogMinModels     = 5
)

type ccCatalogPricingEnvelope struct {
	Success bool            `json:"success"`
	Data    []ccCatalogItem `json:"data"`
}

type ccCatalogItem struct {
	ModelName    string   `json:"model_name"`
	ModelPrice   float64  `json:"model_price"`
	EnableGroups []string `json:"enable_groups"`
	Tags         string   `json:"tags"`
	Description  string   `json:"description"`
}

// ccCatalogSnapshot holds the latest verified read-only snapshot from api.meaicc.com/api/pricing.
// It filters out delisted upstream SKUs and refreshes real-time upstream procurement costs
// for internal least-cost scheduling without altering user-facing tariff formulas.
type ccCatalogSnapshot struct {
	SyncedAt     time.Time
	ActiveSKUs   map[string][]ccSKU
	RemovedSKUs  map[string][]string
	NewSeedance  []string
	RawItemCount int
}

var ccLiveCatalog atomic.Pointer[ccCatalogSnapshot]

// ccActiveSKUs returns the currently schedulable upstream SKUs for a logical CC model.
// Before the first live sync succeeds (or in isolated unit tests), it falls back to
// the verified static baseline ccSKUs.
func ccActiveSKUs(model string) []ccSKU {
	if snap := ccLiveCatalog.Load(); snap != nil {
		return snap.ActiveSKUs[model]
	}
	return ccSKUs[model]
}

// ResetCCVideoCatalogForTest clears any live snapshot so unit tests remain isolated.
func ResetCCVideoCatalogForTest() {
	ccLiveCatalog.Store(nil)
}

func isSeedanceCatalogName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return strings.Contains(low, "sd2") || strings.Contains(low, "sd-2") || strings.Contains(low, "seedance")
}

func ccCatalogItemUsable(item ccCatalogItem) bool {
	if strings.TrimSpace(item.ModelName) == "" || !finitePositiveVideoCost(item.ModelPrice) {
		return false
	}
	return len(item.EnableGroups) == 0 || slices.Contains(item.EnableGroups, "default")
}

func buildCCCatalogSnapshot(now time.Time, body []byte) (*ccCatalogSnapshot, error) {
	var env ccCatalogPricingEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("decode CC pricing catalog: %w", err)
	}
	if !env.Success || len(env.Data) < ccCatalogMinModels {
		return nil, fmt.Errorf("invalid CC pricing catalog: success=%t items=%d", env.Success, len(env.Data))
	}
	live := make(map[string]ccCatalogItem, len(env.Data))
	for _, item := range env.Data {
		name := strings.TrimSpace(item.ModelName)
		if name == "" || !ccCatalogItemUsable(item) {
			continue
		}
		live[name] = item
	}
	knownIDs := make(map[string]struct{}, 32)
	snap := &ccCatalogSnapshot{
		SyncedAt:     now.UTC(),
		ActiveSKUs:   make(map[string][]ccSKU, len(ccSKUs)),
		RemovedSKUs:  make(map[string][]string, len(ccSKUs)),
		RawItemCount: len(env.Data),
	}
	totalActive := 0
	for model, baseline := range ccSKUs {
		active := make([]ccSKU, 0, len(baseline))
		var removed []string
		for _, sku := range baseline {
			knownIDs[sku.ID] = struct{}{}
			item, online := live[sku.ID]
			if !online {
				removed = append(removed, sku.ID)
				continue
			}
			updated := sku
			updated.UpstreamCost = item.ModelPrice
			active = append(active, updated)
			totalActive++
		}
		snap.ActiveSKUs[model] = active
		if len(removed) > 0 {
			snap.RemovedSKUs[model] = removed
		}
	}
	if totalActive == 0 {
		return nil, errors.New("CC pricing catalog matched zero known Seedance SKUs; keeping previous snapshot")
	}
	for name := range live {
		if _, known := knownIDs[name]; !known && isSeedanceCatalogName(name) {
			snap.NewSeedance = append(snap.NewSeedance, name)
		}
	}
	slices.Sort(snap.NewSeedance)
	return snap, nil
}

func applyCCCatalogSnapshot(next *ccCatalogSnapshot) {
	if next == nil {
		return
	}
	prev := ccLiveCatalog.Swap(next)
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
		for _, list := range ccSKUs {
			for _, sku := range list {
				prevCosts[sku.ID] = sku.UpstreamCost
			}
		}
	}

	for model, spec := range ccModelSpecs {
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
				anomaly := math.Abs(sku.UpstreamCost-oldPrice)/oldPrice >= 0.5 ||
					(sku.UpstreamUnit == "second" && sku.UpstreamCost >= 2.0) ||
					(sku.UpstreamUnit == "request" && sku.UpstreamCost < 0.5)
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

func (s *OpenAIGatewayService) syncCCCatalogOnce(ctx context.Context) error {
	if s == nil || s.httpUpstream == nil || s.cfg == nil || !s.cfg.Gateway.CCVideoEnabled {
		return nil
	}
	if !runtimegate.SharedWorkAllowed() {
		return nil
	}
	if _, err := s.validateUpstreamBaseURL(CCVideoOrigin); err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reqCtx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(reqCtx))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ccCatalogPricingURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpUpstream.Do(req, "", 0, 1)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CC pricing catalog returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, ccCatalogResponseLimit+1))
	if err != nil {
		return err
	}
	if len(body) > ccCatalogResponseLimit {
		return errors.New("CC pricing catalog response exceeded size limit")
	}
	snap, err := buildCCCatalogSnapshot(time.Now(), body)
	if err != nil {
		return err
	}
	applyCCCatalogSnapshot(snap)
	return nil
}

func (s *OpenAIGatewayService) startCCCatalogSync() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		run := func() {
			if err := s.syncCCCatalogOnce(ctx); err != nil && ctx.Err() == nil {
				logger.L().Warn("cc_video.catalog_sync_failed",
					zap.String("error", sanitizeCCDiagnostic(err.Error())),
				)
			}
		}
		initial := time.NewTimer(ccCatalogInitialDelay)
		defer initial.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			run()
		}
		ticker := time.NewTicker(ccCatalogSyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
	return func() { cancel(); <-done }
}

// MediaStudioCCRoutingTier summarizes live upstream procurement costs and availability
// for one resolution tier so admins see real-time margins and delisting alerts.
type MediaStudioCCRoutingTier struct {
	PerSecondCost       *float64 `json:"per_second_cost,omitempty"`
	PerRequestCost      *float64 `json:"per_request_cost,omitempty"`
	RefVideoRequestCost *float64 `json:"ref_video_request_cost,omitempty"`
	ActiveSKUCount      int      `json:"active_sku_count"`
}

type MediaStudioCCRoutingStatus struct {
	Live        bool                                `json:"live"`
	SyncedAt    string                              `json:"synced_at,omitempty"`
	MinSeconds  int                                 `json:"min_seconds"`
	MaxSeconds  int                                 `json:"max_seconds"`
	Tiers       map[string]MediaStudioCCRoutingTier `json:"tiers"`
	RemovedSKUs []string                            `json:"removed_skus,omitempty"`
}

// CCVideoAdminRoutingStatus projects the currently active upstream SKU costs and
// delisting state for a logical CC model.
func CCVideoAdminRoutingStatus(model string) *MediaStudioCCRoutingStatus {
	spec, ok := ccModelSpecFor(model)
	if !ok {
		return nil
	}
	snap := ccLiveCatalog.Load()
	skus := ccActiveSKUs(model)
	out := &MediaStudioCCRoutingStatus{
		Live:       snap != nil,
		MinSeconds: spec.MinSeconds,
		MaxSeconds: spec.MaxSeconds,
		Tiers:      make(map[string]MediaStudioCCRoutingTier, len(spec.Resolutions)),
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
