package videocc

import (
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

const (
	DefaultFloorMarkup            N = "0.30"
	DefaultBaseMarkup             N = "0.80"
	DefaultRequestBaseMarkup      N = "0.50"
	DefaultMaxDurMarkup           N = "1.80"
	DefaultOverpricePerSecMarkup  N = "1.50"
	DefaultOverpriceRequestMarkup N = "2.60"
)

type N = json.Number

type Rule struct {
	From       N      `json:"min_cost"`
	To         N      `json:"max_cost"`
	Resolution string `json:"resolution"`
	Min        int    `json:"min_seconds"`
	Max        int    `json:"max_seconds"`
	Markup     N      `json:"markup_rate"`
}

type Rules struct {
	Lambda                 N
	FloorMarkup            N
	DefaultMarkup          N
	RequestBaseMarkup      N
	MaxDurationMarkup      N
	OverpricePerSecMarkup  N
	OverpriceRequestMarkup N
	Bands                  []Rule
}

// Price represents a single resolution tier's tariff in one of three valid shapes:
//   - per_second:       PerSec > 0, Base == "", Step == ""
//   - base_plus_second: PerSec == "", Base > 0, Step > 0
//   - hybrid_ramp:      PerSec > 0, Base > 0, Step > 0, Step < PerSec
//     charged at min(PerSec*s, Base + (s-Min)*Step) — monotonically increasing, never flat-capped.
type Price struct {
	PerSec     N
	Base, Step N
	Min        int
}

var rat = plugin.Rat

func mul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }

func addRat(a, b *big.Rat) *big.Rat { return new(big.Rat).Add(a, b) }

func subRat(a, b *big.Rat) *big.Rat { return new(big.Rat).Sub(a, b) }

func divRat(a, b *big.Rat) *big.Rat { return new(big.Rat).Quo(a, b) }

func maxRat(a, b *big.Rat) *big.Rat {
	if a.Cmp(b) >= 0 {
		return new(big.Rat).Set(a)
	}
	return new(big.Rat).Set(b)
}

func ceil(v *big.Rat, scale int64) N {
	r := mul(v, big.NewRat(scale, 1))
	q, rem := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return N(new(big.Rat).SetFrac(q, big.NewInt(scale)).FloatString(2))
}

func (r Rules) Floor() N {
	if r.FloorMarkup != "" {
		return r.FloorMarkup
	}
	return DefaultFloorMarkup
}

func (r Rules) Default() N {
	if r.DefaultMarkup != "" {
		return r.DefaultMarkup
	}
	return DefaultBaseMarkup
}

func (r Rules) RequestBase() N {
	if r.RequestBaseMarkup != "" {
		return r.RequestBaseMarkup
	}
	return DefaultRequestBaseMarkup
}

func (r Rules) MaxDur() N {
	if r.MaxDurationMarkup != "" {
		return r.MaxDurationMarkup
	}
	return DefaultMaxDurMarkup
}

func (r Rules) OverpricePerSec() N {
	if r.OverpricePerSecMarkup != "" {
		return r.OverpricePerSecMarkup
	}
	return DefaultOverpricePerSecMarkup
}

func (r Rules) OverpriceRequest() N {
	if r.OverpriceRequestMarkup != "" {
		return r.OverpriceRequestMarkup
	}
	return DefaultOverpriceRequestMarkup
}

func (r Rules) Validate() error {
	if r.Lambda != "" && (rat(r.Lambda).Cmp(rat("0.5")) < 0 || rat(r.Lambda).Cmp(rat("1")) > 0) {
		return errors.New("lambda outside [0.5,1]")
	}
	floor := r.Floor()
	if !plugin.Positive(floor) || rat(floor).Cmp(rat(DefaultFloorMarkup)) < 0 || rat(floor).Cmp(rat("2.00")) > 0 {
		return errors.New("floor markup must be within [0.30, 2.00]")
	}
	def := r.Default()
	if !plugin.Positive(def) || rat(def).Cmp(rat(floor)) < 0 || rat(def).Cmp(rat("3.00")) > 0 {
		return errors.New("default markup outside valid range")
	}
	maxDur := r.MaxDur()
	if !plugin.Positive(maxDur) || rat(maxDur).Cmp(rat(def)) < 0 || rat(maxDur).Cmp(rat("5.00")) > 0 {
		return errors.New("max duration markup outside valid range")
	}
	requestBase := r.RequestBase()
	if !plugin.Positive(requestBase) || rat(requestBase).Cmp(rat(floor)) < 0 || rat(requestBase).Cmp(rat(maxDur)) > 0 || rat(requestBase).Cmp(rat("3.00")) > 0 {
		return errors.New("request base markup outside valid range")
	}
	overSec := r.OverpricePerSec()
	if !plugin.Positive(overSec) || rat(overSec).Cmp(rat(def)) < 0 || rat(overSec).Cmp(rat("5.00")) > 0 {
		return errors.New("overprice per-second markup outside valid range")
	}
	overReq := r.OverpriceRequest()
	if !plugin.Positive(overReq) || rat(overReq).Cmp(rat(maxDur)) < 0 || rat(overReq).Cmp(rat("8.00")) > 0 {
		return errors.New("overprice request markup outside valid range")
	}
	for _, b := range r.Bands {
		if rat(b.Markup).Cmp(rat(floor)) < 0 ||
			b.Min < 0 ||
			b.Max < 0 ||
			b.Max > 0 && b.Max < b.Min ||
			b.From != "" && b.From != "0" && !plugin.Positive(b.From) ||
			b.To != "" && rat(b.To).Cmp(rat(b.From)) <= 0 {
			return errors.New("invalid price band")
		}
	}
	return nil
}

func ledgerPrecision(cost N) bool {
	_, frac, _ := strings.Cut(cost.String(), ".")
	return len(strings.TrimRight(frac, "0")) <= 8
}

func (r Rules) resolvedMarkup(cost N, res string, minSec, maxSec int) *big.Rat {
	return r.bandMarkup(cost, res, minSec, maxSec, r.Default())
}

func (r Rules) resolvedRequestBaseMarkup(cost N, res string, minSec, maxSec int) *big.Rat {
	return r.bandMarkup(cost, res, minSec, maxSec, r.RequestBase())
}

func (r Rules) bandMarkup(cost N, res string, minSec, maxSec int, fallback N) *big.Rat {
	floor := rat(r.Floor())
	m := new(big.Rat).Set(floor)
	for s := minSec; s <= maxSec; s++ {
		rate := fallback
		for _, b := range r.Bands {
			if b.Resolution != "" && b.Resolution != res ||
				s < b.Min ||
				b.Max > 0 && s > b.Max ||
				rat(cost).Cmp(rat(b.From)) < 0 ||
				b.To != "" && rat(cost).Cmp(rat(b.To)) >= 0 {
				continue
			}
			rate = b.Markup
			break
		}
		if rv := rat(rate); rv.Cmp(m) > 0 {
			m = rv
		}
	}
	return m
}

func (r Rules) calcPerSec(cost N, factor N, res string, minSec, maxSec int) N {
	markup := r.resolvedMarkup(cost, res, minSec, maxSec)
	floor := divRat(addRat(rat("1"), rat(r.Floor())), rat(factor))
	return ceil(mul(rat(cost), maxRat(addRat(rat("1"), markup), floor)), 100)
}

// PriceTier computes the deterministic baseline tariff for a resolution tier given
// available per-second cost and/or per-request cost under minimum effective factor.
//   - Per-second only: pure per_second at max(1+defaultMarkup, (1+floor)/factor).
//   - Per-request only: base_plus_second with span-normalized ramp step.
//   - Both (hybrid): per_second up to crossover, then gentle monotonic ramp with no flat cap.
func (r Rules) PriceTier(secCost, reqCost, worstReqCost, factor N, res string, minSec, maxSec int) (Price, error) {
	if err := r.Validate(); err != nil {
		return Price{}, err
	}
	if minSec < 1 || maxSec < minSec || maxSec > 120 {
		return Price{}, errors.New("invalid duration bounds")
	}
	hasSec := plugin.Positive(secCost)
	hasReq := plugin.Positive(reqCost)
	if !hasSec && !hasReq {
		return Price{}, errors.New("missing cost input")
	}
	if hasSec && !ledgerPrecision(secCost) || hasReq && !ledgerPrecision(reqCost) {
		return Price{}, errors.New("invalid cost precision")
	}
	if hasReq {
		if !plugin.Positive(worstReqCost) {
			worstReqCost = reqCost
		}
		if !ledgerPrecision(worstReqCost) {
			return Price{}, errors.New("invalid worst request cost precision")
		}
		if rat(worstReqCost).Cmp(rat(reqCost)) < 0 {
			worstReqCost = reqCost
		}
	}
	if !plugin.Positive(factor) {
		factor = "1"
	}
	floorMult := addRat(rat("1"), rat(r.Floor()))
	floorDivFactor := divRat(floorMult, rat(factor))

	calcRamp := func(c, worstC N, baseM *big.Rat) (N, N) {
		maxM := maxRat(rat(r.MaxDur()), baseM)
		baseRaw := maxRat(mul(rat(c), addRat(rat("1"), baseM)), mul(rat(worstC), floorDivFactor))
		base := ceil(baseRaw, 10)
		step := N("0.05")
		if span := maxSec - minSec; span > 0 {
			spread := subRat(maxM, baseM)
			if spread.Cmp(rat("0.30")) < 0 {
				spread = rat("0.30")
			}
			stepRaw := divRat(mul(spread, rat(c)), big.NewRat(int64(span), 1))
			step = ceil(stepRaw, 100)
			if rat(step).Cmp(rat("0.05")) < 0 {
				step = "0.05"
			}
		}
		// Both request-only and hybrid fallback branches use this bound. The
		// hybrid slope adjustment below can only reduce the step further.
		return boundRamp(base, step, minSec)
	}

	if hasSec && !hasReq {
		return Price{PerSec: r.calcPerSec(secCost, factor, res, minSec, maxSec), Min: minSec}, nil
	}
	if !hasSec && hasReq {
		base, step := calcRamp(reqCost, worstReqCost, r.resolvedRequestBaseMarkup(reqCost, res, minSec, maxSec))
		return Price{Base: base, Step: step, Min: minSec}, nil
	}
	// Hybrid: both full-range per-second and per-request SKUs exist.
	perSec := r.calcPerSec(secCost, factor, res, minSec, maxSec)
	base, step := calcRamp(reqCost, worstReqCost, r.resolvedMarkup(reqCost, res, minSec, maxSec))
	// Ensure ramp slope is strictly gentler than per-second rate so crossover is unique and monotonic.
	if rat(step).Cmp(rat(perSec)) >= 0 {
		adjusted := subRat(rat(perSec), rat("0.01"))
		if adjusted.Sign() <= 0 {
			return Price{PerSec: perSec, Min: minSec}, nil
		}
		step = N(adjusted.FloatString(2))
	}
	l1Min := mul(rat(perSec), big.NewRat(int64(minSec), 1))
	l2Min := rat(base)
	if l2Min.Cmp(l1Min) <= 0 {
		// Even at minimum duration the ramp curve is cheaper/equal: pure base_plus_second is cleaner.
		return Price{Base: base, Step: step, Min: minSec}, nil
	}
	l1Max := mul(rat(perSec), big.NewRat(int64(maxSec), 1))
	l2Max := addRat(rat(base), mul(rat(step), big.NewRat(int64(maxSec-minSec), 1)))
	if l2Max.Cmp(l1Max) < 0 {
		return Price{PerSec: perSec, Base: base, Step: step, Min: minSec}, nil
	}
	return Price{PerSec: perSec, Min: minSec}, nil
}

// boundRamp caps the slope at the starting average, including one-second
// windows. If even a cent is too steep, raise the base rather than the floor risk.
func boundRamp(base, step N, minSec int) (N, N) {
	seconds := big.NewRat(int64(minSec), 1)
	if mul(rat(step), seconds).Cmp(rat(base)) <= 0 {
		return base, step
	}
	capStep := floorCents(divRat(rat(base), seconds))
	if !plugin.Positive(capStep) {
		return ceil(mul(rat("0.01"), seconds), 10), "0.01"
	}
	return base, capStep
}

func floorCents(v *big.Rat) N {
	cents := mul(v, rat("100"))
	whole := new(big.Int).Quo(cents.Num(), cents.Denom())
	return N(new(big.Rat).SetFrac(whole, big.NewInt(100)).FloatString(2))
}

// Price preserves backwards compatibility for single-mode callers.
func (r Rules) Price(cost N, mode, res string, minSec, maxSec int) (Price, error) {
	switch mode {
	case "per_second":
		return r.PriceTier(cost, "", "", "1", res, minSec, maxSec)
	case "base_plus_second":
		return r.PriceTier("", cost, cost, "1", res, minSec, maxSec)
	default:
		return Price{}, errors.New("invalid pricing mode")
	}
}

func (p Price) HasPerSec() bool { return plugin.Positive(p.PerSec) }
func (p Price) HasRamp() bool   { return plugin.Positive(p.Base) && plugin.Positive(p.Step) }
func (p Price) IsHybrid() bool  { return p.HasPerSec() && p.HasRamp() }

func (p Price) Shape() string {
	switch {
	case p.IsHybrid():
		return "hybrid_ramp"
	case p.HasRamp():
		return "base_plus_second"
	case p.HasPerSec():
		return "per_second"
	default:
		return ""
	}
}

func (p Price) Valid() bool {
	if p.HasPerSec() && p.HasRamp() {
		return rat(p.Step).Cmp(rat(p.PerSec)) < 0
	}
	if p.HasPerSec() {
		return p.Base == "" && p.Step == ""
	}
	if p.HasRamp() {
		return p.PerSec == ""
	}
	return false
}

func (p Price) Anchor() N {
	if p.HasPerSec() {
		return p.PerSec
	}
	return p.Base
}

func (p Price) At(s int) N {
	sale := p.atRat(s)
	if sale.Sign() == 0 {
		return "0"
	}
	return N(sale.FloatString(8))
}

func (p Price) atRat(s int) *big.Rat {
	if s < p.Min && p.Min > 0 {
		s = p.Min
	}
	var l1, l2 *big.Rat
	if p.HasPerSec() {
		l1 = mul(rat(p.PerSec), big.NewRat(int64(s), 1))
	}
	if p.HasRamp() {
		extra := max(0, s-p.Min)
		l2 = addRat(rat(p.Base), mul(rat(p.Step), big.NewRat(int64(extra), 1)))
	}
	switch {
	case l1 != nil && l2 != nil:
		if l2.Cmp(l1) < 0 {
			return l2
		}
		return l1
	case l2 != nil:
		return l2
	case l1 != nil:
		return l1
	default:
		return new(big.Rat)
	}
}

func validateRetailCurve(p Price, lo, hi int) bool {
	if lo < 1 || hi < lo || hi > 120 || p.Min != lo || !p.Valid() {
		return false
	}
	seconds := func(s int) *big.Rat { return big.NewRat(int64(s), 1) }
	if p.HasRamp() && mul(seconds(lo), rat(p.Step)).Cmp(rat(p.Base)) > 0 {
		return false
	}
	if p.IsHybrid() {
		end := addRat(rat(p.Base), mul(seconds(hi-lo), rat(p.Step)))
		if rat(p.Base).Cmp(mul(seconds(lo), rat(p.PerSec))) <= 0 || end.Cmp(mul(seconds(hi), rat(p.PerSec))) >= 0 {
			return false
		}
	}
	prev := p.atRat(lo)
	var delta *big.Rat
	for s := lo + 1; s <= hi; s++ {
		next := p.atRat(s)
		d := subRat(next, prev)
		if d.Sign() <= 0 || mul(seconds(s-1), next).Cmp(mul(seconds(s), prev)) > 0 || delta != nil && d.Cmp(delta) > 0 {
			return false
		}
		prev, delta = next, d
	}
	return true
}

// Floor enforces the default 30% minimum cost markup floor (gross margin >= 23.08%).
func Floor(sale, cost, factor N) bool {
	return FloorAt(sale, cost, factor, DefaultFloorMarkup)
}

func FloorAt(sale, cost, factor, floorMarkup N) bool {
	if !plugin.Positive(cost) || !plugin.Positive(sale) || !plugin.Positive(factor) {
		return false
	}
	if !plugin.Positive(floorMarkup) || rat(floorMarkup).Cmp(rat(DefaultFloorMarkup)) < 0 {
		floorMarkup = DefaultFloorMarkup
	}
	mult := addRat(rat("1"), rat(floorMarkup))
	return mul(rat(sale), rat(factor)).Cmp(mul(rat(cost), mult)) >= 0
}
