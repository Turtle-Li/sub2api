package videocc

import (
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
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
	Lambda N
	Bands  []Rule
}

type Price struct {
	Base, Step N
	Min        int
}

var rat = plugin.Rat

func mul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }
func ceil(v *big.Rat, scale int64) N {
	r := mul(v, big.NewRat(scale, 1))
	q, rem := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return N(new(big.Rat).SetFrac(q, big.NewInt(scale)).FloatString(2))
}

func (r Rules) Validate() error {
	if r.Lambda != "" && (rat(r.Lambda).Cmp(rat("0.5")) < 0 || rat(r.Lambda).Cmp(rat("1")) > 0) {
		return errors.New("lambda outside [0.5,1]")
	}
	for _, b := range r.Bands {
		if rat(b.Markup).Cmp(rat("0.20")) < 0 ||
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

func (r Rules) Price(cost N, mode, res string, minSec, maxSec int) (Price, error) {
	if err := r.Validate(); err != nil {
		return Price{}, err
	}
	if !plugin.Positive(cost) || !ledgerPrecision(cost) || minSec < 1 || maxSec < minSec || maxSec > 120 || mode != "per_second" && mode != "base_plus_second" {
		return Price{}, errors.New("invalid pricing inputs")
	}
	// A tier is fixed over the entire duration interval: use the highest applicable markup.
	m := new(big.Rat)
	for s := minSec; s <= maxSec; s++ {
		rate := N("0.80")
		if mode == "base_plus_second" {
			rate = "0.50"
		}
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
		if rat(rate).Cmp(m) > 0 {
			m = rat(rate)
		}
	}
	x := mul(rat(cost), m.Add(m, rat("1")))
	p := Price{Min: minSec, Base: ceil(x, 100)}
	if mode == "base_plus_second" {
		l := r.Lambda
		if l == "" {
			l = "0.65"
		}
		p.Base = ceil(x, 10)
		p.Step = ceil(mul(mul(rat(l), rat(p.Base)), big.NewRat(1, int64(minSec))), 100)
	}
	return p, nil
}

func (p Price) At(s int) N {
	v := rat(p.Base)
	if p.Step == "" {
		return N(mul(v, big.NewRat(int64(s), 1)).FloatString(8))
	}
	return N(v.Add(v, mul(rat(p.Step), big.NewRat(int64(s-p.Min), 1))).FloatString(8))
}

func Floor(sale, cost, factor N) bool {
	return plugin.Positive(cost) && mul(rat(sale), rat(factor)).Cmp(mul(rat(cost), rat("1.20"))) >= 0
}
