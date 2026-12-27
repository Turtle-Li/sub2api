package pricewatch

import (
	"encoding/json"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

// MediaQuote retains decimal strings until the numeric Core request is built.
type MediaQuote struct {
	Provider, ModelID, UpstreamCurrency string
	Costs                               map[string]string
	SourceURL, UnparsedReason           string
}

func (q MediaQuote) invalid(reason string) MediaQuote {
	q.Costs, q.UnparsedReason = nil, reason
	return q
}

// Kind also checks the model/provider pair and complete cost vector. Reuse the
// same definition when decoding persisted observations and approval payloads.
func (q MediaQuote) Kind() string {
	if q.UnparsedReason != "" || len(q.Costs) == 0 {
		return ""
	}
	for _, v := range q.Costs {
		if !plugin.Positive(json.Number(v)) {
			return ""
		}
	}
	if q.Provider == "kie" && q.UpstreamCurrency == "USD" && q.Costs["default"] != "" {
		switch q.ModelID {
		case "suno-v6":
			if len(q.Costs) == 1 {
				return "bgm"
			}
		case "wan2.7-image", "wan2.7-image-pro":
			if len(q.Costs) == 1 {
				return "image"
			}
		case "doubao-seedream-5-5":
			if len(q.Costs) == 3 && q.Costs["1K"] != "" && q.Costs["2K"] != "" {
				return "image"
			}
		}
	}
	if q.Provider == "goodput" && q.UpstreamCurrency == "CNY" {
		if q.ModelID == "wan2.7-image" && len(q.Costs) == 1 && q.Costs["default"] != "" {
			return "image"
		}
		meters := goodPutMeters(q.ModelID)
		if len(meters) != len(q.Costs) || q.ModelID == "wan/wan2.7-image" {
			return ""
		}
		for _, k := range meters {
			if q.Costs[k] == "" {
				return ""
			}
		}
		return "video"
	}
	return ""
}

func goodPutMeters(id string) map[string]string {
	switch id {
	case "minimax/h3", "minimax/h3-fast":
		return map[string]string{"video_seconds": "default"}
	case "wan/wan2.7-image":
		return map[string]string{"images": "default"}
	case "wan/wan2.7-t2v", "wan/wan2.7-i2v", "wan/wan2.7-r2v":
		return map[string]string{"video_seconds_720p": "720p", "video_seconds_1080p": "1080p"}
	case "wan/wan3.0-video", "wan/wan3.0-video-prime":
		return map[string]string{"video_seconds_480p": "480p", "video_seconds_720p": "720p", "video_seconds_1080p": "1080p"}
	}
	return nil
}

func goodPutQuote(id string, m GoodPutModelSnapshot) MediaQuote {
	q := MediaQuote{Provider: "goodput", ModelID: id, UpstreamCurrency: "CNY", SourceURL: DefaultGoodPutCatalogURL, Costs: map[string]string{}}
	if id == "wan/wan2.7-image" {
		q.ModelID = "wan2.7-image"
	}
	meters := goodPutMeters(id)
	if !m.Present || m.Currency != "CNY" || len(meters) == 0 {
		return q.invalid("模型缺失或币种/计费项不支持")
	}
	for _, v := range m.Meters {
		key, ok := meters[v.Meter]
		if !ok {
			continue
		}
		if q.Costs[key] != "" || !plugin.Positive(json.Number(v.PricePerUnit)) {
			return q.invalid("计费项重复或价格异常: " + v.Meter)
		}
		q.Costs[key] = v.PricePerUnit
	}
	if len(q.Costs) != len(meters) {
		return q.invalid("计费项不完整")
	}
	return q
}

func ExtractGoodPutQuotes(s GoodPutSnapshot) []MediaQuote {
	var out []MediaQuote
	for _, id := range slices.Sorted(maps.Keys(s.Models)) {
		if goodPutMeters(id) != nil {
			out = append(out, goodPutQuote(id, s.Models[id]))
		}
	}
	return out
}

const (
	suno         = "detail:ai-music-api/generate"
	seedream     = "detail:seedream/5-5-text-to-image"
	seedreamEdit = "detail:seedream/5-5-image-to-image"
	wan          = "detail:wan/2-7-image"
	wanPro       = "detail:wan/2-7-image-pro"
)

// Each dispatched quote is derived from exactly one detail endpoint.
// Seedream edit and input-image charges are monitored but never dispatched.
var kieCoverage = map[string]string{
	"index:suno": suno, "index:seedream-5-5": seedream,
	"index:wan-2-7-image": wan, "index:wan-2-7-image-pro": wanPro,
}

// A pair must belong to the same price clause. Never scan past a different
// model, another credit amount or a subsequent resolution to find a dollar sign.
var (
	wanPrice  = regexp.MustCompile(`(?i)\bWAN[- ]2\.7\s+Image(\s+Pro)?\s+(?:costs?|is priced at)\s+`)
	seedPrice = regexp.MustCompile(`(?i)\b([12]K)\b(?:\s+and\s+1\.5K)?(?:\s+output)?(?:\s+images?)?\s*(?::|costs?)\s*`)
	pricePair = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*credits?\b(?:\s+per\s+(?:request|image|generation|song))?\s*\(?\s*(?:≈|~|about|approximately)?\s*\$\s*([0-9]+(?:\.[0-9]+)?)\b`)
)

func pairedUSD(text string) string {
	m := pricePair.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	credit, usd := plugin.Rat(json.Number(m[1])), plugin.Rat(json.Number(m[2]))
	want := credit.Mul(credit, big.NewRat(1, 200))
	delta := new(big.Rat).Sub(usd, want)
	if usd.Sign() <= 0 || delta.Abs(delta).Mul(delta, big.NewRat(20, 1)).Cmp(want) > 0 {
		return ""
	}
	return normalizeDecimal(m[2])
}

func kieQuote(key string, item KieItemSnapshot) MediaQuote {
	q := MediaQuote{Provider: "kie", UpstreamCurrency: "USD", Costs: map[string]string{}, SourceURL: DefaultKieDetailBaseURL}
	text := item.PricingText
	switch key {
	case suno:
		q.ModelID = "suno-v6"
		q.SourceURL += "/music-api"
		if loc := kieCreditNumPattern.FindStringIndex(text); loc != nil {
			q.Costs["default"] = pairedUSD(text[loc[0]:])
		}
	case seedream, seedreamEdit:
		q.ModelID = "doubao-seedream-5-5"
		q.SourceURL += "/seedream-5-5"
		for _, m := range seedPrice.FindAllStringSubmatchIndex(text, -1) {
			tier := strings.ToUpper(text[m[2]:m[3]])
			if _, dup := q.Costs[tier]; dup {
				return q.invalid("档位重复")
			}
			q.Costs[tier] = pairedUSD(text[m[1]:])
		}
		if key == seedream && q.Costs["1K"] == "" {
			return q.invalid("1K 价格缺失或校验失败")
		}
		q.Costs["default"] = q.Costs["2K"]
	case wan, wanPro:
		q.ModelID = "wan2.7-image"
		q.SourceURL += "/wan-2-7-image"
		if key == wanPro {
			q.ModelID += "-pro"
		}
		for _, m := range wanPrice.FindAllStringSubmatchIndex(text, -1) {
			if (m[2] >= 0) == (key == wanPro) {
				if _, dup := q.Costs["default"]; dup {
					return q.invalid("模型报价重复")
				}
				q.Costs["default"] = pairedUSD(text[m[1]:])
			}
		}
	}
	if !item.Present || q.Costs["default"] == "" || slices.Contains(slices.Collect(maps.Values(q.Costs)), "") {
		return q.invalid("详情价格缺失或 credits/USD 校验失败")
	}
	return q
}

// Strip only the exact credit/USD clauses used by kieQuote. Other tiers
// or input charges on the same page still need ordinary price alerts.
func uncoveredNumbers(key, text string) string {
	var offsets []int
	switch key {
	case suno:
		if loc := kieCreditNumPattern.FindStringIndex(text); loc != nil {
			offsets = append(offsets, loc[0])
		}
	case seedream:
		for _, m := range seedPrice.FindAllStringIndex(text, -1) {
			offsets = append(offsets, m[1])
		}
	case wan, wanPro:
		for _, m := range wanPrice.FindAllStringSubmatchIndex(text, -1) {
			if (m[2] >= 0) == (key == wanPro) {
				offsets = append(offsets, m[1])
			}
		}
	}
	for _, i := range slices.Backward(offsets) {
		if pair := pricePair.FindStringIndex(text[i:]); pair != nil {
			text = text[:i] + " " + text[i+pair[1]:]
		}
	}
	return extractKiePricingNumbers(text)
}

func coveredKieChange(key string, old, current KieItemSnapshot, snapshot KieSnapshot) bool {
	for index, detail := range kieCoverage {
		if key != detail {
			continue
		}
		if item, ok := snapshot.Items[index]; ok && !item.Present {
			return false
		}
		return kieQuote(key, old).Kind() != "" && kieQuote(key, current).Kind() != "" &&
			uncoveredNumbers(key, old.PricingText) == uncoveredNumbers(key, current.PricingText)
	}
	return false
}

func ExtractKieQuotes(s KieSnapshot) []MediaQuote {
	var out []MediaQuote
	for _, index := range slices.Sorted(maps.Keys(kieCoverage)) {
		key := kieCoverage[index]
		q := kieQuote(key, s.Items[key])
		if item, ok := s.Items[index]; ok && !item.Present {
			q = q.invalid("目录条目已下架")
		}
		out = append(out, q)
	}
	return out
}
