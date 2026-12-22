package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
)

type CCHealthSignal struct {
	Kind      string     `json:"kind"`
	Dimension string     `json:"dimension"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	HitCount  int64      `json:"hit_count,omitempty"`
}

type ccMarginBuffer struct {
	mu      sync.Mutex
	pending map[string]CCHealthSignal
}

// A real Studio POST may be rejected by the fresh catalogue before reaching
// SubmitCCVideoJob. Observe only its requested tuple in the same wallet pass.
type ccSubmissionKey struct{}
type ccSubmissionProbe struct {
	model, size string
	seconds     int
	video       bool
	decision    ccRouteDecision
}

func (s *OpenAIGatewayService) WatchCCSubmission(ctx context.Context, model, size string, seconds int, video bool) (context.Context, func() bool) {
	p := &ccSubmissionProbe{model: model, size: size, seconds: seconds, video: video}
	return context.WithValue(ctx, ccSubmissionKey{}, p), func() bool {
		if !p.decision.BlockedByMarginFloor {
			return false
		}
		s.noteCCMargin(model, seconds, p.decision)
		return true
	}
}

type ccHealthHitWriter interface {
	RecordCCHealthHit(context.Context, CCHealthSignal) error
}

// Only the submission path calls this. All identity fields originate in local
// SKU definitions; never pass request bodies, account IDs or upstream errors.
func (s *OpenAIGatewayService) noteCCMargin(model string, seconds int, d ccRouteDecision) {
	repo, ok := s.ccVideoJobs().(ccHealthHitWriter)
	if !ok {
		return
	}
	kind, res, sku, cost := "fallback_low_margin", d.Plan.Resolution, d.Plan.UpstreamModel, d.SelectedUpCostUnits
	if d.BlockedByMarginFloor {
		kind, res, sku, cost = "margin_floor_blocked", d.WorstBlockedSKU.Resolution, d.WorstBlockedSKU.ID, d.BlockedUpCostUnits
	} else if !d.OK || !d.FallbackLowMargin {
		return
	}
	markup, gross := ccMarkupAndGrossMargin(cost, d.FinalUnits)
	signal := CCHealthSignal{Kind: kind, Dimension: fmt.Sprintf("%s/%s/%s", model, res, sku), HitCount: 1,
		Detail: fmt.Sprintf("样本 %ds，售价 ¥%.8f，上游成本 ¥%.8f，成本加价率 markup %.2f%%，会计毛利率 gross_margin %.2f%%，主 SKU %s，当前 SKU %s，地板 +%.0f%% / %.2f%%", seconds, float64(d.FinalUnits)/1e8, float64(cost)/1e8, markup*100, gross*100, d.PrimarySKUID, sku, 100*CCVideoMinMarkupFloor, 100*CCVideoMinMarkupFloor/(1+CCVideoMinMarkupFloor))}
	s.ccMarginHits.record(repo, signal, 10*time.Second)
}

// One bounded writer per active (kind, model, tier, SKU). Send the first hit
// immediately, merge bursts into the newest sample, retire after an idle tick.
func (b *ccMarginBuffer) record(repo ccHealthHitWriter, signal CCHealthSignal, interval time.Duration) {
	key := signal.Kind + ":" + signal.Dimension
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		b.pending = make(map[string]CCHealthSignal)
	}
	if prev, ok := b.pending[key]; ok {
		signal.HitCount += prev.HitCount
		b.pending[key] = signal
		return
	}
	b.pending[key] = CCHealthSignal{}
	go func() {
		const maxConsecutiveFailures = 3
		failures := 0
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
			err := repo.RecordCCHealthHit(ctx, signal)
			cancel()
			if err != nil {
				failures++
				slog.Warn("cc_video.margin_signal_not_saved", "kind", signal.Kind, "dimension", signal.Dimension, "attempt", failures)
				if failures < maxConsecutiveFailures {
					b.mu.Lock()
					if newer := b.pending[key]; newer.HitCount > 0 {
						newer.HitCount += signal.HitCount
						b.pending[key] = newer
					} else {
						b.pending[key] = signal
					}
					b.mu.Unlock()
				}
			} else {
				failures = 0
			}
			<-time.After(interval)
			b.mu.Lock()
			signal = b.pending[key]
			if signal.HitCount == 0 {
				delete(b.pending, key)
				b.mu.Unlock()
				return
			}
			b.pending[key] = CCHealthSignal{}
			b.mu.Unlock()
		}
	}()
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
	s.saveCCHealth(ctx, kind+":"+host, CCHealthSignal{Kind: kind, Dimension: host, ExpiresAt: &expiry})
}

func (s *OpenAIGatewayService) noteCCCooldown(ctx context.Context, id string) {
	for _, skus := range currentRegistry().skus {
		for _, sku := range skus {
			if sku.ID == id {
				expiry := time.Now().Add(5 * time.Minute)
				s.saveCCHealth(ctx, "model_cooldown:"+id, CCHealthSignal{Kind: "model_cooldown", Dimension: id, ExpiresAt: &expiry})
				return
			}
		}
	}
}

func ccPriceAnomaly(sku ccSKU, base float64) bool {
	return (base > 0 && math.Abs(sku.UpstreamCost-base)/base >= 0.5) || (sku.BaselineCostMin > 0 && sku.UpstreamCost < sku.BaselineCostMin) || (sku.BaselineCostMax > 0 && sku.UpstreamCost > sku.BaselineCostMax)
}

// ccPriceAnomalyClearedByRegistry reports whether an explicitly approved registry
// SKU baseline update supersedes a previously recorded price_anomaly alert base.
// Unapproved spikes or unchanged registry baselines continue to stay quarantined.
func ccPriceAnomalyClearedByRegistry(regSKU ccSKU, liveCost, oldAlertBase float64) bool {
	if !finitePositiveVideoCost(liveCost) || !finitePositiveVideoCost(regSKU.UpstreamCost) {
		return false
	}
	if regSKU.BaselineCostMin <= 0 || regSKU.BaselineCostMax < regSKU.BaselineCostMin {
		return false
	}
	// Must represent an explicit baseline/cost update away from the old quarantined base
	// that closely matches the live upstream cost (<5% drift), never an unapproved price jump.
	if oldAlertBase > 0 && math.Abs(regSKU.UpstreamCost-oldAlertBase) < 1e-9 {
		return false
	}
	if math.Abs(liveCost-regSKU.UpstreamCost)/regSKU.UpstreamCost >= 0.05 {
		return false
	}
	probe := regSKU
	probe.UpstreamCost = liveCost
	return !ccPriceAnomaly(probe, regSKU.UpstreamCost)
}

func ccPriceAlertsForRegistry(reg *registrySnapshot, prev, next *ccCatalogSnapshot) map[string]float64 {
	baseline := make(map[string]float64)
	prevAlerts := make(map[string]float64)
	if prev != nil {
		for _, list := range prev.ActiveSKUs {
			for _, sku := range list {
				baseline[sku.ID] = sku.UpstreamCost
			}
		}
		for id, cost := range prev.priceAlerts {
			baseline[id] = cost
			prevAlerts[id] = cost
		}
	}
	alerts := make(map[string]float64)
	for model, list := range reg.skus {
		for _, local := range list {
			base := baseline[local.ID]
			if base == 0 {
				base = local.UpstreamCost
			}
			for _, sku := range next.ActiveSKUs[model] {
				if local.ID != sku.ID {
					continue
				}
				// Apply the registry's latest baseline window when re-evaluating.
				eval := sku
				eval.BaselineCostMin = local.BaselineCostMin
				eval.BaselineCostMax = local.BaselineCostMax
				if oldBase, hadAlert := prevAlerts[local.ID]; hadAlert && ccPriceAnomalyClearedByRegistry(local, eval.UpstreamCost, oldBase) {
					base = local.UpstreamCost
				}
				if ccPriceAnomaly(eval, base) {
					alerts[local.ID] = base
				}
			}
		}
	}
	return alerts
}

func ccPriceAlerts(prev, next *ccCatalogSnapshot) map[string]float64 {
	return ccPriceAlertsForRegistry(currentRegistry(), prev, next)
}

func recomputeCCPriceAlertsForRegistry(reg *registrySnapshot) {
	if reg == nil {
		return
	}
	ccVideoCatalog.Lock()
	defer ccVideoCatalog.Unlock()
	if ccVideoCatalog.snapshot == nil || len(ccVideoCatalog.snapshot.priceAlerts) == 0 {
		return
	}
	cloned := *ccVideoCatalog.snapshot
	cloned.priceAlerts = ccPriceAlertsForRegistry(reg, ccVideoCatalog.snapshot, &cloned)
	ccVideoCatalog.snapshot = &cloned
}

// Dimension values always come from local model definitions, not remote text.
func ccCatalogHealth(next *ccCatalogSnapshot) []CCHealthSignal {
	var signals []CCHealthSignal
	for model, spec := range currentRegistry().models {
		active := next.ActiveSKUs[model]
		if len(active) == 0 {
			signals = append(signals, CCHealthSignal{Kind: "model_delisted", Dimension: model})
			continue
		}
		for _, res := range spec.Resolutions {
			if !slices.ContainsFunc(active, func(sku ccSKU) bool { return sku.Resolution == res }) {
				signals = append(signals, CCHealthSignal{Kind: "tier_unavailable", Dimension: model + "/" + res})
			}
		}
	}
	for id := range next.priceAlerts {
		signals = append(signals, CCHealthSignal{Kind: "price_anomaly", Dimension: id})
	}
	return signals
}
