package videocc

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func (x SKU) at(s int) N {
	if x.Unit == "second" {
		return N(mul(rat(x.Cost), big.NewRat(int64(s), 1)).FloatString(8))
	}
	return x.Cost
}

func primarySKU(p Payload, res string) (SKU, bool) {
	var candidates []SKU
	for _, x := range p.SKUs {
		if x.Model != p.Model.ID || x.Res != res ||
			x.Status != "active" && x.Status != "canary" ||
			!plugin.Positive(x.Cost) ||
			!ledgerPrecision(x.Cost) ||
			x.Material != "all" && !(x.Material == "nv" && p.Model.Videos == 0) {
			continue
		}
		if p.Model.Mode == "per_second" && x.Unit != "second" || p.Model.Mode == "base_plus_second" && x.Unit != "request" {
			continue
		}
		candidates = append(candidates, x)
	}
	// A tier can be served by disjoint duration or ratio ranges. Use the
	// most expensive of each cell's cheapest primary, never a flat-fee fallback.
	if p.Model.Min < 1 || p.Model.Max > 120 || p.Model.Min > p.Model.Max {
		return SKU{}, false
	}
	slices.SortFunc(candidates, func(a, b SKU) int {
		if n := rat(a.Cost).Cmp(rat(b.Cost)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	ratios := p.Model.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	var best SKU
	for _, r := range ratios {
		for s := p.Model.Min; s <= p.Model.Max; s++ {
			i := slices.IndexFunc(candidates, func(x SKU) bool {
				return x.Min <= s && s <= x.Max && (len(x.Ratios) == 0 || slices.Contains(x.Ratios, r))
			})
			if i < 0 {
				return SKU{}, false
			}
			if best.ID == "" || rat(candidates[i].Cost).Cmp(rat(best.Cost)) > 0 {
				best = candidates[i]
			}
		}
	}
	return best, best.ID != ""
}

func window(x SKU, p Price, f N) string {
	first, last := 0, 0
	for s := max(x.Min, p.Min); s <= min(x.Max, 120); s++ {
		if Floor(p.At(s), x.at(s), f) {
			if first == 0 {
				first = s
			}
			last = s
		}
	}
	if first == 0 {
		return "无"
	}
	return fmt.Sprintf("%d–%ds", first, last)
}

// Only a previously approved, live nv-only tier can inherit this exception.
func tierPayload(p Payload, res string, old baseline) Payload {
	if p.Model.Videos > 0 && old.Model.ID == p.Model.ID && old.Model.Videos > 0 && (slices.Contains(old.Model.Res, res) || !old.Model.ArchivedResolutions[res].IsZero()) {
		nv := false
		for _, x := range old.SKUs {
			if x.Model != p.Model.ID || x.Res != res || !live(x) && !(x.Status == "archived" && x.ArchivedAt != nil && old.Model.ArchivedResolutions[res].Equal(*x.ArchivedAt)) {
				continue
			}
			if x.Material != "nv" {
				return p
			}
			nv = true
		}
		if nv {
			p.Model.Videos = 0
		}
	}
	return p
}
func live(x SKU) bool {
	return (x.Status == "active" || x.Status == "canary") && plugin.Positive(x.Cost) && ledgerPrecision(x.Cost)
}
func check(p Payload, u Update, f N, previous ...baseline) bool {
	var old baseline
	if len(previous) > 0 {
		old = previous[0]
	}
	m := p.Model
	if m.Min < 1 || m.Max < m.Min || m.Max > 120 || len(m.Res) == 0 || !plugin.Positive(f) {
		return false
	}
	for _, res := range m.Res {
		price := Price{Base: u.Tiers[res], Min: m.Min}
		if m.Mode == "base_plus_second" {
			price.Base = u.Tiers[res+":base"]
			price.Step = u.Tiers[res+":step"]
			if !plugin.Positive(price.Step) {
				return false
			}
		} else if m.Mode != "per_second" {
			return false
		}
		tier := tierPayload(p, res, old)
		if _, ok := primarySKU(tier, res); !ok || !coverage(tier, res, price, f) {
			return false
		}
	}
	return true
}

func (*Plugin) ValidateRevisions(p plugin.Proposal, plan plugin.Plan) bool {
	var v Payload
	var rev struct {
		Groups map[string]int64 `json:"group_pricing_revisions"`
	}
	var summary struct {
		Checks []struct {
			OK bool `json:"ok"`
		} `json:"primary_checks"`
	}
	if json.Unmarshal(p.Video, &v) != nil || json.Unmarshal(plan.Revisions, &rev) != nil {
		return false
	}
	if p.Action == "archive_model" {
		return plan.Risk == "L2" && !plan.Eligible && len(v.Updates) == 0 && rev.Groups != nil && len(rev.Groups) == 0
	}
	if p.Action == "delist_model" {
		if !validDelist(p, v) || plan.Risk != "L2" || plan.Eligible || rev.Groups == nil || len(rev.Groups) != len(v.Updates) {
			return false
		}
	} else if (p.Action == "restore_model" || p.Action == "upsert_model" || p.Cleanup()) && (plan.Risk != "L2" || plan.Eligible) {
		return false
	} else if len(v.Updates) > 0 && (json.Unmarshal(plan.Margin, &summary) != nil || len(summary.Checks) == 0) {
		return false
	}
	for _, c := range summary.Checks {
		if !c.OK {
			return false
		}
	}
	for _, u := range v.Updates {
		n, ok := rev.Groups[fmt.Sprintf("%d:%s", u.ID, v.Model.ID)]
		if !ok || n != u.Revision {
			return false
		}
	}
	return true
}

func originalCard(b baseline, group int64) (Card, bool) {
	for _, g := range b.Groups {
		if g.ID == group && len(g.Cards) == 1 {
			return g.Cards[0], true
		}
	}
	return Card{}, false
}

func isLadderDrop(old, next Spec, before, after map[string]N, key string) bool {
	hasAdded := false
	for _, r := range next.Res {
		if !slices.Contains(old.Res, r) {
			hasAdded = true
			break
		}
	}
	if !hasAdded || !plugin.Positive(before[key]) || !plugin.Positive(after[key]) || rat(after[key]).Cmp(rat(before[key])) >= 0 {
		return false
	}
	res, suffix, hasSuffix := strings.Cut(key, ":")
	if hasSuffix {
		suffix = ":" + suffix
	}
	ordered := tierOrder(nil, next.Res)
	lowIdx := slices.Index(ordered, res)
	if lowIdx < 0 {
		return false
	}
	for hiIdx := lowIdx + 1; hiIdx < len(ordered); hiIdx++ {
		hiVal := after[ordered[hiIdx]+suffix]
		if plugin.Positive(hiVal) && rat(before[key]).Cmp(rat(hiVal)) >= 0 && rat(after[key]).Cmp(rat(hiVal)) < 0 {
			return true
		}
	}
	return false
}

// Recheck the frozen proposal, including cards created before a policy upgrade.
func validTierPatch(p plugin.Proposal, v Payload, b baseline) bool {
	if p.Action != "upsert_model" && p.Action != "update_price" {
		return true
	}
	if len(v.Model.Res) == 0 || slices.ContainsFunc(v.SKUs, func(x SKU) bool {
		if at, ok := v.Model.ArchivedResolutions[x.Res]; ok {
			return at.IsZero() || slices.Contains(v.Model.Res, x.Res) || x.Status != "archived" || x.ArchivedAt == nil || !at.Equal(*x.ArchivedAt)
		}
		return !slices.Contains(v.Model.Res, x.Res) || x.ArchivedAt != nil
	}) {
		return false
	}
	for r, at := range b.Model.ArchivedResolutions {
		if next, ok := v.Model.ArchivedResolutions[r]; ok {
			if !at.Equal(next) {
				return false
			}
			continue
		}
		if !slices.Contains(v.Model.Res, r) || !slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool { return o.RestoreRes == r && o.Model == v.Model.ID }) {
			return false
		}
	}
	for _, s := range b.SKUs {
		_, was := b.Model.ArchivedResolutions[s.Res]
		at, now := v.Model.ArchivedResolutions[s.Res]
		if !now && !was {
			continue
		}
		if now {
			s.Status, s.ArchivedAt = "archived", &at
		} else {
			s.Status, s.ArchivedAt = "active", nil
		}
		if !slices.ContainsFunc(v.SKUs, func(x SKU) bool {
			want := s
			if was && !now {
				want.Cost = x.Cost
			}
			return reflect.DeepEqual(x, want)
		}) {
			return false
		}
	}
	structural := b.Model.ID != "" && !slices.Equal(b.Model.Res, v.Model.Res)
	if structural && (p.Action != "upsert_model" || p.Risk != plugin.L2 || p.Mode != "" && p.Mode != "l2") {
		return false
	}
	for _, r := range b.Model.Res {
		if !slices.Contains(v.Model.Res, r) && (v.Model.ArchivedResolutions[r].IsZero() || !slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool {
			return o.ShrinkRes == r && o.Model == v.Model.ID && o.Risk == plugin.L2
		})) {
			return false
		}
	}
	for _, u := range v.Updates {
		card, exists := originalCard(b, u.ID)
		if !exists {
			if b.Model.ID != "" {
				return false
			}
			continue
		}
		if p.Action == "update_price" && card.Owner != "dispatch" {
			return false
		}
		if len(u.Tiers) == 0 {
			if p.Action == "update_price" || structural && slices.ContainsFunc(v.Model.Res, func(r string) bool {
				return !slices.Contains(b.Model.Res, r) && b.Model.ArchivedResolutions[r].IsZero()
			}) {
				return false
			}
			continue
		}
		if card.Lock != nil && time.Now().Before(*card.Lock) || !structural && card.Owner != "dispatch" || p.Kind == "成本更新" {
			return false
		}
		old := tiers(card)
		for k, price := range old {
			r, _, _ := strings.Cut(k, ":")
			if !slices.Contains(v.Model.Res, r) {
				if v.Model.ArchivedResolutions[r].IsZero() || u.Tiers[k] != price {
					return false
				}
				continue
			}
			cmp := rat(u.Tiers[k]).Cmp(rat(price))
			if cmp < 0 {
				if card.Owner != "dispatch" || !structural || !isLadderDrop(b.Model, v.Model, old, u.Tiers, k) {
					return false
				}
				continue
			}
			if structural && cmp != 0 && (b.Model.ArchivedResolutions[r].IsZero() || card.Owner != "dispatch") {
				return false
			}
		}
	}
	return true
}

func (src *Plugin) CheckPlan(p plugin.Proposal, f N) error {
	var v Payload
	if p.Action == "delist_model" {
		if json.Unmarshal(p.Video, &v) != nil || !validDelist(p, v) {
			return errors.New("下架申请不符合二级审批要求")
		}
		return nil
	}
	bad := errors.New("主渠道加价地板或价卡保护校验失败")
	if json.Unmarshal(p.Video, &v) != nil || len(v.Updates) == 0 && p.Action != "restore_model" && p.Action != "archive_model" {
		return bad
	}
	var before baseline
	if json.Unmarshal(p.Before, &before) != nil || !validTierPatch(p, v, before) {
		return bad
	}
	if p.Cleanup() {
		if p.Mode != "l2" || p.Risk != plugin.L2 || p.PureArchive || len(p.Observations) != 1 {
			return bad
		}
		want, err := src.cleanup(p.Observations[0], before)
		if err != nil || p.Action != want.Action || !reflect.DeepEqual(p.Video, want.Video) {
			return bad
		}
	}
	if p.Action == "restore_model" {
		if p.Mode != "l2" || p.Risk != plugin.L2 || len(v.SKUs) != 0 || !v.Dry {
			return bad
		}
		v.SKUs = before.SKUs
	}
	for _, u := range v.Updates {
		if p.Action == "restore_model" && (u.Allow != "add" || len(u.Tiers) > 0) {
			return bad
		}
		if len(u.Tiers) == 0 {
			card, _ := originalCard(before, u.ID)
			u.Tiers = tiers(card)
		}
		expected := len(v.Model.Res) + len(v.Model.ArchivedResolutions)
		if v.Model.Mode == "base_plus_second" {
			expected *= 2
		}
		if len(u.Tiers) != expected || !check(v, u, f, before) {
			return bad
		}
	}
	return nil
}

func (*Plugin) Verify(p plugin.Proposal, c plugin.MainCatalog, revs map[string]int64) bool {
	var v Payload
	var groups []Group
	var reg Registry
	if json.Unmarshal(p.Video, &v) != nil || json.Unmarshal(c.Groups, &groups) != nil || json.Unmarshal(c.Registry, &reg) != nil {
		return false
	}
	var b baseline
	_ = json.Unmarshal(p.Before, &b)
	want := v.Model
	skus := v.SKUs
	if p.Action == "delist_model" {
		if !validDelist(p, v) || !verifyDelist(v, reg.Models, groups, revs) {
			return false
		}
		want.Status = "delisted"
		want.ReplacementModel = v.ReplacementModel
		skus = b.SKUs
	} else if p.Action == "restore_model" || p.Action == "archive_model" {
		skus = b.SKUs
	} else if len(v.Updates) == 0 {
		return false
	}
	found := false
	for _, got := range reg.Models {
		if got.ID != want.ID {
			continue
		}
		if found {
			return false
		}
		found = true
		// Only newly archived tiers receive a server-assigned timestamp. Keep
		// pre-existing timestamps bound and require every SKU to agree with Core.
		for r := range want.ArchivedResolutions {
			if _, existed := b.Model.ArchivedResolutions[r]; existed {
				continue
			}
			at := got.ArchivedResolutions[r]
			if at.IsZero() || !slices.Contains(b.Model.Res, r) {
				return false
			}
			want.ArchivedResolutions[r] = at
			for i, x := range skus {
				if x.Res == r {
					skus[i].ArchivedAt = &at
				}
			}
		}
		if p.Action == "delist_model" {
			got.DelistedAt = nil
			got.PlazaNoticeUntil = nil
		}
		got.PreDelist = ""
		want.PreDelist = ""
		got.Hash = ""
		want.Hash = ""
		if !reflect.DeepEqual(got, want) {
			return false
		}
	}
	if !found {
		return false
	}
	actual := slices.DeleteFunc(slices.Clone(reg.SKUs), func(x SKU) bool { return x.Model != want.ID })
	if len(actual) != len(skus) {
		return false
	}
	for _, x := range skus {
		if !slices.ContainsFunc(actual, func(y SKU) bool {
			if rat(x.Cost).Cmp(rat(y.Cost)) != 0 || rat(x.Low).Cmp(rat(y.Low)) != 0 || rat(x.High).Cmp(rat(y.High)) != 0 {
				return false
			}
			y.Cost = x.Cost
			y.Low = x.Low
			y.High = x.High
			return reflect.DeepEqual(x, y)
		}) {
			return false
		}
	}
	if len(revs) != len(v.Updates) {
		return false
	}
	// A correct revision on the requested groups does not prove that the
	// publisher didn't accidentally grant the model to another group.
	if len(p.Before) > 0 {
		seen := map[int64]bool{}
		for _, g := range groups {
			if seen[g.ID] {
				return false
			}
			seen[g.ID] = true
			if slices.ContainsFunc(v.Updates, func(u Update) bool { return u.ID == g.ID }) {
				continue
			}
			idx := slices.IndexFunc(b.Groups, func(old Group) bool { return old.ID == g.ID })
			var prev Group
			if idx >= 0 {
				prev = b.Groups[idx]
			}
			if slices.Contains(g.Allow, want.ID) != slices.Contains(prev.Allow, want.ID) {
				return false
			}
			cards := slices.DeleteFunc(slices.Clone(g.Cards), func(card Card) bool { return card.Model != want.ID })
			if len(cards) != len(prev.Cards) || len(cards) > 0 && !reflect.DeepEqual(cards, prev.Cards) {
				return false
			}
		}
		for _, g := range b.Groups {
			if !seen[g.ID] && (len(g.Cards) > 0 || slices.Contains(g.Allow, want.ID)) {
				return false
			}
		}
	}
	for _, u := range v.Updates {
		idx := slices.IndexFunc(groups, func(g Group) bool { return g.ID == u.ID })
		if idx < 0 {
			return false
		}
		g := groups[idx]
		rev := revs[fmt.Sprintf("%d:%s", u.ID, want.ID)]
		if !g.Managed || g.Enabled != nil && !*g.Enabled || rev != u.Revision+1 || g.revisionFor(want.ID) != rev || slices.Contains(g.Allow, want.ID) != (u.Allow != "remove") {
			return false
		}
		cards := slices.DeleteFunc(slices.Clone(g.Cards), func(c Card) bool { return c.Model != want.ID })
		if len(u.Tiers) == 0 {
			j := slices.IndexFunc(b.Groups, func(x Group) bool { return x.ID == g.ID })
			if j < 0 || len(cards) != len(b.Groups[j].Cards) {
				return false
			}
			for n, c := range cards {
				old := b.Groups[j].Cards[n]
				c.Revision = old.Revision
				if !reflect.DeepEqual(c, old) {
					return false
				}
			}
			continue
		}
		if len(cards) != 1 {
			return false
		}
		card := cards[0]
		owner := "dispatch"
		if orig, ok := originalCard(b, u.ID); ok {
			owner = orig.Owner
			if !reflect.DeepEqual(card.Lock, orig.Lock) {
				return false
			}
		}
		if card.Revision != rev || card.CardRevision != 0 && card.CardRevision != rev || card.Owner != owner || card.Mode != want.Mode || card.Currency != "CNY" || len(card.Tiers) != len(u.Tiers) {
			return false
		}
		for k, x := range u.Tiers {
			if rat(x).Cmp(rat(card.Tiers[k])) != 0 {
				return false
			}
		}
	}
	return true
}

// Require an affordable offer for every advertised combination, not merely a SKU per tier.
func coverage(p Payload, res string, price Price, f N) bool {
	m := p.Model
	ratios := m.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	for _, r := range ratios {
		for _, video := range []bool{false, true} {
			if video && m.Videos == 0 {
				continue
			}
			for s := m.Min; s <= m.Max; s++ {
				if !slices.ContainsFunc(p.SKUs, func(x SKU) bool {
					return x.Model == m.ID && x.Res == res && (x.Material == "all" || !video && x.Material == "nv") && (x.Status == "active" || x.Status == "canary") && (len(x.Ratios) == 0 || slices.Contains(x.Ratios, r)) && s >= x.Min && s <= x.Max && (x.Unit == "request" && m.Mode == "base_plus_second" || x.Unit == "second" && m.Mode == "per_second") && Floor(price.At(s), x.at(s), f)
				}) {
					return false
				}
			}
		}
	}
	return true
}
