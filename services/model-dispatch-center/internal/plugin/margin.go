package plugin

import (
	"encoding/json"
	"fmt"
	"math/big"
)

func Example(sale, cost json.Number) string {
	u, c := Rat(sale), Rat(cost)
	if c.Sign() <= 0 || u.Sign() <= 0 {
		return "无有效价格"
	}
	profit := new(big.Rat).Sub(u, c)
	percent := func(base *big.Rat) string {
		return new(big.Rat).Mul(new(big.Rat).Quo(profit, base), Rat("100")).FloatString(2)
	}
	return fmt.Sprintf("上游成本 %s / 售价 %s / 利润 %s · 成本加价率 markup %s%% · 会计毛利率 gross_margin %s%%", c.FloatString(6), u.FloatString(6), profit.FloatString(6), percent(c), percent(u))
}
