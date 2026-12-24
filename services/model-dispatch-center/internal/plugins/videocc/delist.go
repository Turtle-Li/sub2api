package videocc

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

var versionDigits = regexp.MustCompile(`[0-9]+`)

func validDelist(p plugin.Proposal, v Payload) bool {
	if v.Model.HybridTargetModel != "" && (len(v.Updates) > 0 || p.Required < 6) {
		return false
	}
	if p.Mode != "l2" || p.Risk != plugin.L2 || v.Model.ID == "" || !v.Dry || len(v.SKUs) != 0 || v.ReplacementModel == v.Model.ID || v.PlazaNoticeDays != nil && (*v.PlazaNoticeDays < 0 || *v.PlazaNoticeDays > 90) {
		return false
	}
	seen := map[int64]bool{}
	for _, u := range v.Updates {
		if u.ID <= 0 || seen[u.ID] || u.Allow != "remove" || u.Owner != "dispatch" || len(u.Tiers) != 0 {
			return false
		}
		seen[u.ID] = true
	}
	return true
}

func (g Group) revisionFor(model string) int64 {
	// Older catalogs expose the group CAS only on each price card.
	if g.Revision == 0 {
		for _, c := range g.Cards {
			if c.Model == model {
				return c.Revision
			}
		}
	}
	return g.Revision
}

func verifyDelist(v Payload, models []Spec, groups []Group, revs map[string]int64) bool {
	days := 14
	if v.PlazaNoticeDays != nil {
		days = *v.PlazaNoticeDays
	}
	if !slices.ContainsFunc(models, func(m Spec) bool {
		if m.ID != v.Model.ID || m.Status != "delisted" || m.ReplacementModel != v.ReplacementModel || m.DelistedAt == nil {
			return false
		}
		if days == 0 {
			return m.PlazaNoticeUntil == nil
		}
		return m.PlazaNoticeUntil != nil && m.PlazaNoticeUntil.Equal(m.DelistedAt.UTC().AddDate(0, 0, days))
	}) {
		return false
	}
	// Removal leaves existing manual price cards intact. The group revision,
	// not the presence or ownership of a price card, fences this operation.
	byID := map[int64]Group{}
	for _, g := range groups {
		if g.Managed && slices.Contains(g.Allow, v.Model.ID) {
			return false
		}
		byID[g.ID] = g
	}
	for _, u := range v.Updates {
		g := byID[u.ID]
		want := revs[strconv.FormatInt(u.ID, 10)+":"+v.Model.ID]
		if !g.Managed || want <= u.Revision || g.revisionFor(v.Model.ID) != want {
			return false
		}
	}
	return true
}

// Compare numeric components without converting an arbitrary model ID to int.
func compareVersion(a, b string) int {
	parts := func(id string) []string {
		if v := identity.FindStringSubmatch(id); v != nil {
			id = v[2]
		}
		p := versionDigits.FindAllString(id, -1)
		for len(p) > 1 && strings.Trim(p[len(p)-1], "0") == "" {
			p = p[:len(p)-1]
		}
		return p
	}
	return slices.CompareFunc(parts(a), parts(b), func(x, y string) int {
		x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
		if len(x) != len(y) {
			return len(x) - len(y)
		}
		return strings.Compare(x, y)
	})
}

func pickReplacement(m Spec, models []Spec) string {
	best := ""
	for _, candidate := range models {
		if variant(m.ID) == "?" || m.Combined && !candidate.Combined || !m.Exclusive && candidate.Exclusive && m.Frames && m.Media {
			continue
		}
		if candidate.ID == m.ID || candidate.Family != m.Family || candidate.Status != "active" || candidate.Adapter != m.Adapter || compareVersion(candidate.ID, m.ID) <= 0 || variant(candidate.ID) != variant(m.ID) || candidate.Min > m.Min || candidate.Max < m.Max || candidate.Images < m.Images || candidate.Videos < m.Videos || candidate.Audios < m.Audios || candidate.Prompt < m.Prompt || m.Frames && !candidate.Frames || m.Media && !candidate.Media || !subset(m.Res, candidate.Res) || !subset(m.Ratios, candidate.Ratios) {
			continue
		}
		cmp := compareVersion(candidate.ID, best)
		if best == "" || cmp > 0 || cmp == 0 && candidate.ID < best {
			best = candidate.ID
		}
	}
	return best
}

func (v *Plugin) delistProposal(o plugin.Observation, models []Spec, groups []Group) (plugin.Proposal, error) {
	idx := slices.IndexFunc(models, func(m Spec) bool { return m.ID == o.Model && (m.Status == "active" || m.Status == "canary") })
	if idx < 0 {
		return plugin.Proposal{}, policyReason("登记状态已变化，不能下架非活跃模型 %s。", o.Model)
	}
	m := models[idx]
	days := 14
	if v.DelistNoticeDays != nil {
		days = *v.DelistNoticeDays
	}
	if days < 0 || days > 90 {
		return plugin.Proposal{}, policyReason("下架公示天数 %d 超出 0–90 天范围。", days)
	}
	window := v.DelistConfirmWindow
	if window <= 0 {
		window = 6 * time.Hour
	}
	payload := Payload{Model: m, Updates: []Update{}, Dry: true, ReplacementModel: pickReplacement(m, models), PlazaNoticeDays: &days}
	if m.HybridTargetModel != "" {
		days = 0
		payload.ReplacementModel = ""
		payload.Updates = nil
		summary := fmt.Sprintf("停用 CC 优先通道 %s：全部 SKU 持续缺失。绑定 %s 继续由 GoodPut 提供，不改现网售价、白名单与历史任务。", m.ID, m.HybridTargetModel)
		return plugin.Proposal{Kind: "通道下架", Diff: summary, View: &plugin.CardView{Notes: []string{summary}}, Domain: v.Domain(), Action: "delist_model", Mode: "l2", Risk: plugin.L2, Required: 6, Observations: []plugin.Observation{o}, Video: plugin.JSON(payload), Summary: heading + summary}, nil
	}
	var affected []int64
	for _, g := range groups {
		if !g.Managed || !slices.Contains(g.Allow, m.ID) {
			continue
		}
		payload.Updates = append(payload.Updates, Update{ID: g.ID, Revision: g.revisionFor(m.ID), Allow: "remove", Owner: "dispatch"})
		affected = append(affected, g.ID)
	}
	repl := payload.ReplacementModel
	if repl == "" {
		repl = "暂无"
	}
	notice := fmt.Sprintf("模型广场置灰标注「已下架」，公示 %d 天后隐藏", days)
	if days == 0 {
		notice = "模型广场立即隐藏（公示 0 天）"
	}
	summary := fmt.Sprintf("%s 全部 SKU 连续缺失，已确认至少 6 次、持续至少 %g 小时。\n建议正式下架并移出托管分组白名单 %v，不改价。\n%s。推荐替代模型：%s。\n不影响在途及历史任务的查询、下载与结算。", m.ID, window.Hours(), affected, notice, repl)
	d := details{removed: []string{summary}}
	d.retail(modelBase(Registry{Models: models}, groups, m.ID), payload)
	d.prices = append(d.prices, "仅停止新订单，保留原价卡和采购成本。")
	summary = d.String()
	view := &plugin.CardView{
		Notes: []string{
			fmt.Sprintf("**原因**：全部通道连续缺失 ≥6 次且满 %g 小时", window.Hours()),
			fmt.Sprintf("**操作**：移出托管分组白名单 `%v`（%s；替代：%s）", affected, notice, repl),
			"**价格**：不改价，不影响在途与历史任务",
		},
	}
	return plugin.Proposal{Kind: "下架", Diff: summary, View: view, Domain: v.Domain(), Action: "delist_model", Mode: "l2", Risk: plugin.L2, Observations: []plugin.Observation{o}, Video: plugin.JSON(payload), Summary: heading + summary}, nil
}
