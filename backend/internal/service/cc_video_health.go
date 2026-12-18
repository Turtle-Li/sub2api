package service

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
)

type CCHealthSignal struct {
	Kind      string     `json:"kind"`
	Dimension string     `json:"dimension"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func (s *OpenAIGatewayService) saveCCHealth(ctx context.Context, scope string, signals ...CCHealthSignal) {
	repo, ok := s.ccVideoJobs().(interface {
		SaveCCHealth(context.Context, string, []CCHealthSignal) error
	})
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := repo.SaveCCHealth(ctx, scope, signals); err != nil {
		slog.Warn("cc_video.health_signal_not_saved")
	}
}

func (s *OpenAIGatewayService) noteCCHost(ctx context.Context, host string, blocked bool) {
	if !shanghaidelivery.ValidFetchHost(host) {
		return
	}
	const kind = "shanghai_host_not_allowed"
	if !blocked {
		s.saveCCHealth(ctx, kind+":"+host)
		return
	}
	// A disallowed redirect may never itself be a first-hop URL. Age out only
	// after an observation window with no further denials.
	expiry := time.Now().Add(30 * time.Minute)
	s.saveCCHealth(ctx, kind+":"+host, CCHealthSignal{kind, host, &expiry})
}

func (s *OpenAIGatewayService) noteCCCooldown(ctx context.Context, id string) {
	for _, skus := range ccSKUs {
		for _, sku := range skus {
			if sku.ID == id {
				expiry := time.Now().Add(5 * time.Minute)
				s.saveCCHealth(ctx, "model_cooldown:"+id, CCHealthSignal{"model_cooldown", id, &expiry})
				return
			}
		}
	}
}

func ccPriceAnomaly(sku ccSKU, base float64) bool {
	return base > 0 && (math.Abs(sku.UpstreamCost-base)/base >= 0.5 || sku.UpstreamUnit == "second" && sku.UpstreamCost >= 2 || sku.UpstreamUnit == "request" && sku.UpstreamCost < 0.5)
}

func ccPriceAlerts(prev, next *ccCatalogSnapshot) map[string]float64 {
	baseline := make(map[string]float64)
	if prev != nil {
		for _, list := range prev.ActiveSKUs {
			for _, sku := range list {
				baseline[sku.ID] = sku.UpstreamCost
			}
		}
		for id, cost := range prev.priceAlerts {
			baseline[id] = cost
		}
	}
	alerts := make(map[string]float64)
	for model, list := range ccSKUs {
		for _, local := range list {
			base := baseline[local.ID]
			if base == 0 {
				base = local.UpstreamCost
			}
			for _, sku := range next.ActiveSKUs[model] {
				if local.ID == sku.ID && ccPriceAnomaly(sku, base) {
					alerts[local.ID] = base
				}
			}
		}
	}
	return alerts
}

// Dimension values always come from local model definitions, not remote text.
func ccCatalogHealth(next *ccCatalogSnapshot) []CCHealthSignal {
	var signals []CCHealthSignal
	for model, spec := range ccModelSpecs {
		active := next.ActiveSKUs[model]
		if len(active) == 0 {
			signals = append(signals, CCHealthSignal{"model_delisted", model, nil})
			continue
		}
		for _, res := range spec.Resolutions {
			if !slices.ContainsFunc(active, func(sku ccSKU) bool { return sku.Resolution == res }) {
				signals = append(signals, CCHealthSignal{"tier_unavailable", model + "/" + res, nil})
			}
		}
	}
	for id := range next.priceAlerts {
		signals = append(signals, CCHealthSignal{"price_anomaly", id, nil})
	}
	return signals
}
