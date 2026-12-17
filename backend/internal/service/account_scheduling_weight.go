package service

import (
	"encoding/json"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	AccountExtraSchedulingWeight   = "scheduling_weight"
	DefaultAccountSchedulingWeight = 100
	MinAccountSchedulingWeight     = 1
	MaxAccountSchedulingWeight     = 10000
)

// Zero means clear on input, never a zero chance of selection on read.
func parseSchedulingWeight(raw any) (int, bool) {
	var weight int
	switch v := raw.(type) {
	case nil:
		return 0, true
	case int:
		weight = v
	case int64:
		if v < 0 || v > MaxAccountSchedulingWeight {
			return 0, false
		}
		weight = int(v)
	case float64:
		weight = int(v)
		if float64(weight) != v {
			return 0, false
		}
	case json.Number:
		return parseSchedulingWeight(v.String())
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return 0, true
		}
		var err error
		weight, err = strconv.Atoi(v)
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return weight, weight >= 0 && weight <= MaxAccountSchedulingWeight
}

// NormalizeSchedulingWeight keeps an explicit clear as a tombstone for JSONB
// patches; full documents must omit the key instead of persisting JSON null.
func NormalizeSchedulingWeight(extra map[string]any, patch bool) error {
	raw, present := extra[AccountExtraSchedulingWeight]
	if !present {
		return nil
	}
	weight, valid := parseSchedulingWeight(raw)
	if !valid {
		return infraerrors.BadRequest("INVALID_SCHEDULING_WEIGHT", "extra.scheduling_weight must be an integer from 1 to 10000, or 0/null/empty to reset")
	}
	switch {
	case weight >= MinAccountSchedulingWeight:
		extra[AccountExtraSchedulingWeight] = weight
	case patch:
		extra[AccountExtraSchedulingWeight] = nil
	default:
		delete(extra, AccountExtraSchedulingWeight)
	}
	return nil
}

func (a *Account) EffectiveSchedulingWeight() int {
	if a != nil {
		if weight, ok := parseSchedulingWeight(a.Extra[AccountExtraSchedulingWeight]); ok && weight >= MinAccountSchedulingWeight {
			return weight
		}
	}
	return DefaultAccountSchedulingWeight
}

type schedulingWeightPolicy struct {
	compact     bool
	rateOrder   openAILegacyUpstreamRateOrder
	preferOAuth bool
}

func (p schedulingWeightPolicy) sameTier(a, b *Account) bool {
	return a.Priority == b.Priority && p.rateOrder.compare(a, b) == 0 &&
		(!p.compact || openAICompactSupportTier(a) == openAICompactSupportTier(b))
}

func hasSchedulingWeightVariance[T any](items []T, account func(T) *Account) bool {
	if len(items) < 2 {
		return false
	}
	first := account(items[0]).EffectiveSchedulingWeight()
	for _, item := range items[1:] {
		if account(item).EffectiveSchedulingWeight() != first {
			return true
		}
	}
	return false
}

// Callers supply legacy order, with policy tiers contiguous. Equal weights
// leave that order (including tie shuffles) and the random stream untouched.
// Only the first tier controls whether a single-pick caller needs retries.
func orderSchedulingGroups[T any](items []T, account func(T) *Account, policy schedulingWeightPolicy, exp func() float64) bool {
	firstTierWeighted := false
	total := len(items)
	for len(items) > 1 {
		end := 1
		for end < len(items) && policy.sameTier(account(items[0]), account(items[end])) {
			end++
		}
		group := items[:end]
		items = items[end:]
		if !hasSchedulingWeightVariance(group, account) {
			continue
		}
		if len(group)+len(items) == total {
			firstTierWeighted = true
		}
		if policy.preferOAuth {
			isOAuth := func(i int) bool { return account(group[i]).Type == AccountTypeOAuth }
			sort.SliceStable(group, func(i, j int) bool { return isOAuth(i) && !isOAuth(j) })
			split := sort.Search(len(group), func(i int) bool { return !isOAuth(i) })
			permuteSchedulingGroup(group[:split], account, exp)
			group = group[split:]
		}
		permuteSchedulingGroup(group, account, exp)
	}
	return firstTierWeighted
}

// The layered gateway has not sorted by load or LRU yet. When the preferred
// OAuth subset is uniform, it still needs the original load/LRU tie-break.
func preferredSchedulingLoads(tier []accountWithLoad, preferOAuth bool) []accountWithLoad {
	if !preferOAuth || !hasSchedulingWeightVariance(tier, func(a accountWithLoad) *Account { return a.account }) {
		return tier
	}
	var preferred []accountWithLoad
	for _, item := range tier {
		if item.account.Type == AccountTypeOAuth {
			preferred = append(preferred, item)
		}
	}
	if len(preferred) > 0 {
		return preferred
	}
	return tier
}

// Independent exponential clocks: P(first=i)=w_i/sum(w); memorylessness
// gives the same proportional draw after each removal, in O(n log n) total.
func permuteSchedulingGroup[T any](group []T, account func(T) *Account, exp func() float64) {
	if !hasSchedulingWeightVariance(group, account) {
		return
	}
	if exp == nil {
		exp = rand.ExpFloat64
	}
	type entry struct {
		item  T
		clock float64
	}
	ranked := make([]entry, len(group))
	for i, item := range group {
		ranked[i] = entry{item, exp() / float64(account(item).EffectiveSchedulingWeight())}
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].clock < ranked[j].clock })
	for i := range ranked {
		group[i] = ranked[i].item
	}
}

func orderAccountsBySchedulingWeight(accounts []*Account, policy schedulingWeightPolicy, exp func() float64) bool {
	return orderSchedulingGroups(accounts, func(a *Account) *Account { return a }, policy, exp)
}

func orderAccountLoadsBySchedulingWeight(accounts []accountWithLoad, policy schedulingWeightPolicy, exp func() float64) bool {
	return orderSchedulingGroups(accounts, func(a accountWithLoad) *Account { return a.account }, policy, exp)
}
