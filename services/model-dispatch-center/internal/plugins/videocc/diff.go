package videocc

import (
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

const heading = "📋 本次变更明细（改前 → 改后）\n"

func skuNames(xs []SKU, res string) string {
	var a []string
	for _, x := range xs {
		if x.Res == res && live(x) {
			a = append(a, x.ID)
		}
	}
	slices.Sort(a)
	return strings.Join(a, "、")
}

func upstreamCoverage(z Payload, b baseline, obs []plugin.Observation) error {
	m := z.Model
	if len(obs) == 0 {
		return policyReason("缺少上游快照。")
	}
	var added []string
	for _, o := range obs {
		if !o.NewModel && o.ShrinkRes == "" && len(o.Previous) == 0 {
			added = append(added, o.SKU)
		}
	}
	suffix := ""
	if len(added) > 0 {
		suffix = fmt.Sprintf("因此暂不能合并新增 SKU %s。", strings.Join(added, "、"))
	}
	// Work on a projection only: never delete a registered SKU or change the
	// submitted model's capabilities to make an incomplete route appear valid.
	available := z
	available.SKUs = nil
	for _, x := range z.SKUs {
		if !live(x) || slices.Contains(obs[0].Unavailable, x.ID) {
			continue
		}
		if slices.Contains(obs[0].NoVideo, x.ID) {
			x.Material = "nv"
		}
		available.SKUs = append(available.SKUs, x)
	}
	for _, r := range m.Res {
		var present, all bool
		for _, x := range available.SKUs {
			if x.Res != r {
				continue
			}
			present = true
			all = all || x.Material == "all"
		}
		if !present {
			return policyReason("声明的 %s 档位在上游目录中已缺失可用通道（如 %s），无法通过主站路由预检；请确认是否下架该档位或核查账号策略。%s", r, skuNames(b.SKUs, r), suffix)
		}
		if m.HybridTargetModel != "" {
			continue
		}
		if !all && tierPayload(z, r, b).Model.Videos > 0 {
			return policyReason("%s 档位缺少支持参考视频(all)的通道（当前声明最多 %d 段参考视频，但上游候选均为 0 视频）；原通道 %s 缺失或已不支持参考视频，需确认是否调整模型视频参考上限或补充支持视频的通道。%s", r, m.Videos, skuNames(slices.DeleteFunc(slices.Clone(b.SKUs), func(x SKU) bool { return x.Material != "all" }), r), suffix)
		}
		if !analyzeTierSupply(tierPayload(available, r, b), r).AnyFull {
			if m.Videos > 0 {
				nvTier := tierPayload(available, r, b)
				nvTier.Model.Videos = 0
				if nvSKU, hasNV := primarySKU(nvTier, r); hasNV {
					return policyReason("%s 档位缺少支持参考视频的主渠道（当前主渠道 %s 仅支持无参考视频），已暂停自动更新。%s", r, nvSKU.ID, suffix)
				}
			}
			return policyReason("%s 档位上游通道 %s 未覆盖 %d–%d 秒及画幅 %v（计费模式 %s，缺失或不支持视频：%v）。%s", r, skuNames(available.SKUs, r), m.Min, m.Max, m.Ratios, m.Mode, append(slices.Clone(obs[0].Unavailable), obs[0].NoVideo...), suffix)
		}
	}
	return nil
}

func money(n N) string {
	a, d, _ := strings.Cut(string(n), ".")
	d = strings.TrimRight(d, "0")
	for len(d) < 2 {
		d += "0"
	}
	return "¥" + a + "." + d
}

func arbitrationNotes(p plugin.Proposal) []string {
	var notes []string
	if len(p.ApprovedSpikeSKUs) > 0 {
		notes = append(notes, "⚠️ 暴涨复核放行（待 L2 审批）："+strings.Join(p.ApprovedSpikeSKUs, "、"))
	}
	if len(p.QuarantinedSKUs) > 0 {
		notes = append(notes, "🛡️ 继续隔离暴涨/归档通道："+strings.Join(p.QuarantinedSKUs, "、"))
	}
	return notes
}

func recoveryDetail(prev, x SKU) string {
	if !live(x) {
		return ""
	}
	if prev.Status == "disabled" {
		return fmt.Sprintf("恢复启用 %s 通道 %s（disabled → %s，%d–%d 秒，%s%s）", x.Res, x.ID, x.Status, x.Min, x.Max, money(x.Cost), unitLabel(x.Unit))
	}
	if prev.Status == "archived" && (prev.Min != x.Min || prev.Max != x.Max) {
		return fmt.Sprintf("归档恢复 %s 通道 %s 时长：%d–%d 秒 → %d–%d 秒", x.Res, x.ID, prev.Min, prev.Max, x.Min, x.Max)
	}
	return ""
}

func delta(a, b N) string {
	if !plugin.Positive(a) || rat(a).Cmp(rat(b)) == 0 {
		return ""
	}
	r := new(big.Rat).Sub(rat(b), rat(a))
	arrow := "↑"
	if r.Sign() < 0 {
		arrow = "↓"
	}
	return "（" + arrow + mul(r.Quo(r.Abs(r), rat(a)), rat("100")).FloatString(1) + "%）"
}

func sale(p Price) string {
	switch p.Shape() {
	case "hybrid_ramp":
		return fmt.Sprintf("%s/秒，长片缓坡 %s（含 %d 秒）+ 续秒 %s", money(p.PerSec), money(p.Base), p.Min, money(p.Step))
	case "base_plus_second":
		return fmt.Sprintf("起步 %s（含 %d 秒）+ 续秒 %s", money(p.Base), p.Min, money(p.Step))
	case "per_second":
		return money(p.PerSec) + "/秒"
	default:
		return "—"
	}
}

type details struct{ added, removed, prices, other []string }

func (d details) String() string {
	var sections []string
	for _, part := range []struct {
		title string
		lines []string
	}{{"➕ 增加了什么", d.added}, {"➖ 去掉了什么", d.removed}, {"💰 价格变化", d.prices}} {
		if len(part.lines) > 0 {
			sections = append(sections, part.title+"\n• "+strings.Join(part.lines, "\n• "))
		}
	}
	if len(d.other) > 0 {
		sections = append(sections, "其他调整："+strings.Join(d.other, "；"))
	}
	return strings.Join(sections, "\n\n")
}

func (d *details) changes(a, m Spec) {
	for _, r := range m.Res {
		if !slices.Contains(a.Res, r) {
			if _, ok := a.ArchivedResolutions[r]; ok {
				d.added = append(d.added, "恢复归档分辨率："+r)
			} else {
				d.added = append(d.added, "新增分辨率："+r)
			}
		}
	}
	for _, r := range a.Res {
		if !slices.Contains(m.Res, r) {
			d.removed = append(d.removed, "归档 "+r+" 分辨率，保留原 SKU 与价卡")
		}
	}
	for _, tag := range m.Tags {
		if !slices.Contains(a.Tags, tag) {
			d.added = append(d.added, "标签："+tag)
		}
	}
	for _, tag := range a.Tags {
		if !slices.Contains(m.Tags, tag) {
			d.removed = append(d.removed, "标签："+tag)
		}
	}
	if strings.Contains(a.Best, fourK) != strings.Contains(m.Best, fourK) {
		if strings.Contains(m.Best, fourK) {
			d.added = append(d.added, "4K 提示："+fourK)
		} else {
			d.removed = append(d.removed, "4K 失败全额退费提示")
		}
	}
	if a.ID == "" {
		d.added = append(d.added, fmt.Sprintf("新模型 %s，%d–%d 秒，画幅 %s", m.Label, m.Min, m.Max, strings.Join(m.Ratios, " / ")))
	}
	for _, f := range []struct {
		name      string
		old, next bool
	}{{"首尾帧", a.Frames, m.Frames}, {"素材参考", a.Media, m.Media}, {"首尾帧与参考组合", a.Combined, m.Combined}, {"首尾帧与参考互斥", a.Exclusive, m.Exclusive}} {
		if f.old == f.next {
			continue
		}
		if f.next {
			d.added = append(d.added, f.name+"：不支持 → 支持")
		} else {
			d.removed = append(d.removed, f.name+"：支持 → 不支持")
		}
	}
	for _, f := range []struct {
		name      string
		old, next int
	}{{"参考图上限", a.Images, m.Images}, {"参考音频上限", a.Audios, m.Audios}, {"参考视频上限", a.Videos, m.Videos}} {
		line := fmt.Sprintf("%s：%d → %d", f.name, f.old, f.next)
		if f.old < f.next {
			d.added = append(d.added, line)
		} else if f.old > f.next {
			d.removed = append(d.removed, line)
		}
	}
	if a.ID == "" {
		return
	}
	change := func(name string, x, y any) {
		if x != y {
			d.other = append(d.other, fmt.Sprintf("%s：%v → %v", name, x, y))
		}
	}
	change("名称", a.Label, m.Label)
	change("最短秒数", a.Min, m.Min)
	change("最长秒数", a.Max, m.Max)
	change("默认秒数", a.Default, m.Default)
	change("画幅", strings.Join(a.Ratios, " / "), strings.Join(m.Ratios, " / "))
	change("提示词上限", a.Prompt, m.Prompt)
	change("展示优先级", a.Priority, m.Priority)
	withoutHint := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, fourK, "")) }
	change("适用场景", withoutHint(a.Best), withoutHint(m.Best))
}

func marginAtMin(price Price, x SKU, f N) string {
	revenue := mul(rat(price.At(price.Min)), rat(f))
	return mul(new(big.Rat).Quo(new(big.Rat).Sub(revenue, rat(x.at(price.Min))), revenue), rat("100")).FloatString(1) + "%"
}

func (d *details) retail(b baseline, z Payload) {
	m := z.Model
	for _, u := range z.Updates {
		card, exists := originalCard(b, u.ID)
		old := tiers(card)
		next := u.Tiers
		if len(next) == 0 {
			next = old
		}
		var f N
		for _, g := range b.Groups {
			if g.ID == u.ID {
				f = g.Factor
			}
		}
		for _, r := range m.Res {
			x, y := priceAt(old, b.Model, r), priceAt(next, m, r)
			if !y.Valid() {
				continue
			}
			line := fmt.Sprintf("分组 #%d · %s ", u.ID, r)
			switch {
			case !x.Valid():
				line += "新增档位售价：" + sale(y)
			case sale(x) != sale(y):
				line += "售价：" + sale(x) + " → " + sale(y) + delta(x.Anchor(), y.Anchor())
				if step := delta(x.Step, y.Step); step != "" {
					line += "，续秒" + step
				}
			default:
				why := sale(x)
				prev, had := primarySKU(tierPayload(Payload{Model: b.Model, SKUs: b.SKUs}, r, b), r)
				cur, ok := primarySKU(tierPayload(z, r, b), r)
				if had && ok && plugin.Positive(f) && rat(prev.Cost).Cmp(rat(cur.Cost)) != 0 {
					why += fmt.Sprintf("，按最低倍率和 %d 秒计算，主渠道毛利率 %s → %s", m.Min, marginAtMin(x, prev, f), marginAtMin(y, cur, f))
				}
				if exists && card.Owner != "dispatch" {
					why += "；人工价卡保留原价"
				}
				line += "售价保持不变（" + why + "）"
			}
			d.prices = append(d.prices, line)
		}
		for _, r := range b.Model.Res {
			if !slices.Contains(m.Res, r) {
				d.prices = append(d.prices, fmt.Sprintf("分组 #%d · %s 归档保留原价卡（原价 %s）", u.ID, r, sale(priceAt(old, b.Model, r))))
			}
		}
	}
}

func saleCompact(p Price) string {
	switch p.Shape() {
	case "hybrid_ramp":
		return fmt.Sprintf("%s/s·缓坡%s+%s/s", money(p.PerSec), money(p.Base), strings.TrimPrefix(money(p.Step), "¥"))
	case "base_plus_second":
		return fmt.Sprintf("%s+%s/s", money(p.Base), strings.TrimPrefix(money(p.Step), "¥"))
	case "per_second":
		return money(p.PerSec) + "/秒"
	default:
		return "—"
	}
}

func tierOrder(a, b []string) []string {
	standard := []string{"480p", "720p", "1080p", "4k"}
	seen := map[string]bool{}
	var out []string
	for _, r := range standard {
		if slices.Contains(a, r) || slices.Contains(b, r) {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, src := range [][]string{a, b} {
		for _, r := range src {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

func unitLabel(u string) string {
	if u == "request" {
		return "/次"
	}
	return "/秒"
}

func cardView(b baseline, z Payload) *plugin.CardView {
	m := z.Model
	view := &plugin.CardView{}
	multiGroup := len(z.Updates) > 1
	if len(z.Updates) == 1 {
		view.GroupNote = fmt.Sprintf("分组 #%d", z.Updates[0].ID)
	}
	allRes := tierOrder(b.Model.Res, m.Res)
	var marginNotes, ladderNotes, ladderWarnings []string
	for _, u := range z.Updates {
		card, exists := originalCard(b, u.ID)
		oldTiers := tiers(card)
		nextTiers := u.Tiers
		if len(nextTiers) == 0 {
			nextTiers = oldTiers
		}
		var f N
		for _, g := range b.Groups {
			if g.ID == u.ID {
				f = g.Factor
			}
		}
		for _, r := range allRes {
			inOld := slices.Contains(b.Model.Res, r)
			inNew := slices.Contains(m.Res, r)
			label := "**" + r + "**"
			if multiGroup {
				label = fmt.Sprintf("#%d **%s**", u.ID, r)
			}
			x := priceAt(oldTiers, b.Model, r)
			y := priceAt(nextTiers, m, r)
			prevPrimary, hadPrev := primarySKU(tierPayload(Payload{Model: b.Model, SKUs: b.SKUs}, r, b), r)
			curPrimary, hasCur := primarySKU(tierPayload(z, r, b), r)

			switch {
			case !inOld && inNew:
				costStr := "—"
				if hasCur {
					costStr = money(curPrimary.Cost) + unitLabel(curPrimary.Unit)
				}
				afterStr := "—"
				if y.Valid() {
					afterStr = "**" + saleCompact(y) + "**"
				}
				view.Rows = append(view.Rows, plugin.CardRow{
					Tier:   label + " 🆕",
					Before: "—",
					After:  afterStr,
					Cost:   costStr,
				})
			case inOld && !inNew:
				beforeStr := "—"
				if x.Valid() {
					beforeStr = saleCompact(x)
				}
				view.Rows = append(view.Rows, plugin.CardRow{
					Tier:   label + " ❌",
					Before: beforeStr,
					After:  "<font color='red'>归档停售，保留原价</font>",
					Cost:   "已下线",
				})
			default:
				beforeStr := "—"
				if x.Valid() {
					beforeStr = saleCompact(x)
				}
				afterStr := "不变"
				if exists && card.Owner != "dispatch" {
					afterStr = "不变(人工)"
				}
				if y.Valid() && sale(x) != sale(y) {
					if strictlyLower(y, x, m) {
						afterStr = fmt.Sprintf("<font color='green'>**%s**</font>", saleCompact(y))
						prefix := r
						if multiGroup {
							prefix = fmt.Sprintf("#%d %s", u.ID, r)
						}
						ladderNotes = append(ladderNotes, fmt.Sprintf("%s %s → **%s**%s", prefix, saleCompact(x), saleCompact(y), delta(x.Anchor(), y.Anchor())))
					} else {
						afterStr = fmt.Sprintf("<font color='orange'>**%s**</font>", saleCompact(y))
					}
				}
				costStr := "—"
				if hasCur {
					uLbl := unitLabel(curPrimary.Unit)
					if hadPrev && rat(prevPrimary.Cost).Cmp(rat(curPrimary.Cost)) != 0 {
						if rat(curPrimary.Cost).Cmp(rat(prevPrimary.Cost)) < 0 {
							costStr = fmt.Sprintf("%s → **%s%s**", money(prevPrimary.Cost), money(curPrimary.Cost), uLbl)
						} else {
							costStr = fmt.Sprintf("%s → <font color='orange'>**%s%s**</font>", money(prevPrimary.Cost), money(curPrimary.Cost), uLbl)
						}
						if plugin.Positive(f) && x.Valid() && sale(x) == sale(y) {
							mBefore := marginAtMin(x, prevPrimary, f)
							mAfter := marginAtMin(y, curPrimary, f)
							if mBefore != mAfter {
								prefix := r
								if multiGroup {
									prefix = fmt.Sprintf("#%d %s", u.ID, r)
								}
								marginNotes = append(marginNotes, fmt.Sprintf("%s 毛利率 %s → **%s**", prefix, mBefore, mAfter))
							}
						}
					} else {
						costStr = money(curPrimary.Cost) + uLbl
					}
				}
				view.Rows = append(view.Rows, plugin.CardRow{
					Tier:   label,
					Before: beforeStr,
					After:  afterStr,
					Cost:   costStr,
				})
			}
		}
		ordered := tierOrder(nil, m.Res)
		for idx := 0; idx+1 < len(ordered); idx++ {
			lo, hi := ordered[idx], ordered[idx+1]
			lp, hp := priceAt(nextTiers, m, lo), priceAt(nextTiers, m, hi)
			if lp.Valid() && hp.Valid() && priceNotBelow(lp, hp, m) {
				prefix := lo
				if multiGroup {
					prefix = fmt.Sprintf("#%d %s", u.ID, lo)
				}
				ladderWarnings = append(ladderWarnings, fmt.Sprintf("%s（%s）不低于 %s（%s），建议按需核价", prefix, saleCompact(lp), hi, saleCompact(hp)))
			}
		}
	}

	var added, removed, altNotes, other []string
	for _, r := range m.Res {
		if !slices.Contains(b.Model.Res, r) {
			if names := skuNames(z.SKUs, r); names != "" {
				added = append(added, fmt.Sprintf("%s（`%s`）", r, names))
			} else {
				added = append(added, r)
			}
		}
	}
	for _, r := range b.Model.Res {
		if !slices.Contains(m.Res, r) {
			if names := skuNames(b.SKUs, r); names != "" {
				removed = append(removed, fmt.Sprintf("归档 %s（`%s`），保留原价卡", r, names))
			} else {
				removed = append(removed, r)
			}
		}
	}
	for _, prev := range b.SKUs {
		if slices.Contains(m.Res, prev.Res) && !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.ID == prev.ID }) {
			removed = append(removed, fmt.Sprintf("失效通道 `%s`", prev.ID))
		}
	}
	var altCostDrops []string
	for _, x := range z.SKUs {
		i := slices.IndexFunc(b.SKUs, func(y SKU) bool { return y.ID == x.ID })
		if i < 0 {
			if slices.Contains(b.Model.Res, x.Res) {
				uLbl := unitLabel(x.Unit)
				extra := ""
				if x.Unit == "request" && m.Mode == "per_second" {
					if primary, ok := primarySKU(tierPayload(z, x.Res, b), x.Res); ok && len(z.Updates) > 0 {
						for _, g := range b.Groups {
							if g.ID == z.Updates[0].ID {
								t := z.Updates[0].Tiers
								if len(t) == 0 && len(g.Cards) == 1 {
									t = tiers(g.Cards[0])
								}
								if span := savings(x, primary, priceAt(t, m, x.Res), g.Factor); span != "无" {
									extra = "，" + span + "更省钱"
								}
							}
						}
					}
				}
				added = append(added, fmt.Sprintf("%s 备选 `%s`（%s%s%s）", x.Res, x.ID, money(x.Cost), uLbl, extra))
			}
			continue
		}
		prev := b.SKUs[i]
		if note := recoveryDetail(prev, x); note != "" {
			added = append(added, note)
		}
		if live(prev) && x.Status == "disabled" && slices.Contains(m.Res, x.Res) {
			rem := skuNames(z.SKUs, x.Res)
			if rem == "" {
				rem = "无"
			}
			removed = append(removed, fmt.Sprintf("停用 %s 通道 `%s`（%s → disabled，原成本 %s%s，剩余：`%s`）", x.Res, x.ID, prev.Status, money(prev.Cost), unitLabel(x.Unit), rem))
		}
		primary, hasPrimary := primarySKU(tierPayload(z, x.Res, b), x.Res)
		if rat(prev.Cost).Cmp(rat(x.Cost)) != 0 && (!hasPrimary || primary.ID != x.ID) {
			altCostDrops = append(altCostDrops, fmt.Sprintf("`%s` %s→%s%s", x.ID, money(prev.Cost), money(x.Cost), unitLabel(x.Unit)))
		}
		if prev.Material != x.Material {
			if x.Material == "all" {
				added = append(added, fmt.Sprintf("`%s` 支持参考视频", x.ID))
			} else {
				removed = append(removed, fmt.Sprintf("`%s` 仅 0 视频", x.ID))
			}
		}
	}
	if len(altCostDrops) > 0 {
		if len(altCostDrops) <= 2 {
			altNotes = append(altNotes, strings.Join(altCostDrops, "、"))
		} else {
			altNotes = append(altNotes, fmt.Sprintf("%s 等 %d 条通道成本更新", altCostDrops[0], len(altCostDrops)))
		}
	}
	for _, tag := range m.Tags {
		if !slices.Contains(b.Model.Tags, tag) {
			added = append(added, "标签「"+tag+"」")
		}
	}
	for _, tag := range b.Model.Tags {
		if !slices.Contains(m.Tags, tag) {
			removed = append(removed, "标签「"+tag+"」")
		}
	}
	if strings.Contains(b.Model.Best, fourK) != strings.Contains(m.Best, fourK) {
		if strings.Contains(m.Best, fourK) {
			added = append(added, "4K 失败全额退费提示")
		} else {
			removed = append(removed, "4K 失败全额退费提示")
		}
	}
	if b.Model.ID == "" {
		added = append(added, fmt.Sprintf("新模型 %s（%d–%d秒）", m.Label, m.Min, m.Max))
	} else {
		if b.Model.Label != m.Label {
			other = append(other, fmt.Sprintf("名称 %s → %s", b.Model.Label, m.Label))
		}
		if b.Model.Min != m.Min || b.Model.Max != m.Max {
			other = append(other, fmt.Sprintf("时长 %d–%d → %d–%d秒", b.Model.Min, b.Model.Max, m.Min, m.Max))
		}
		if b.Model.Frames != m.Frames {
			if m.Frames {
				added = append(added, "首尾帧")
			} else {
				removed = append(removed, "首尾帧")
			}
		}
		if b.Model.Videos != m.Videos {
			other = append(other, fmt.Sprintf("参考视频上限 %d → %d", b.Model.Videos, m.Videos))
		}
	}

	if len(added) > 0 {
		view.Notes = append(view.Notes, "**新增**："+strings.Join(added, " · "))
	}
	if len(removed) > 0 {
		view.Notes = append(view.Notes, "**移除**："+strings.Join(removed, " · "))
	}
	if len(ladderNotes) > 0 {
		view.Notes = append(view.Notes, "**阶梯降价**："+strings.Join(ladderNotes, " · "))
	}
	if len(ladderWarnings) > 0 {
		view.Notes = append(view.Notes, "**价差提醒**："+strings.Join(ladderWarnings, " · "))
	}
	if len(marginNotes) > 0 {
		view.Notes = append(view.Notes, "**毛利**："+strings.Join(marginNotes, " · "))
	}
	if len(altNotes) > 0 {
		view.Notes = append(view.Notes, "**按次备选**："+strings.Join(altNotes, " · "))
	}
	if len(other) > 0 {
		view.Notes = append(view.Notes, "**调整**："+strings.Join(other, " · "))
	}
	return view
}

func diff(b baseline, z Payload) string {
	var d details
	d.changes(b.Model, z.Model)
	for _, x := range z.SKUs {
		if x.Status == "archived" && slices.Contains(b.Model.Res, x.Res) {
			d.removed = append(d.removed, "归档停售，保留通道："+x.ID)
		}
	}
	d.retail(b, z)
	for _, prev := range b.SKUs {
		if !slices.ContainsFunc(z.SKUs, func(x SKU) bool { return x.ID == prev.ID }) {
			d.removed = append(d.removed, "移除失效通道："+prev.ID+"（"+prev.Res+"）")
		}
	}
	for _, x := range z.SKUs {
		unit := "/秒"
		if x.Unit == "request" {
			unit = "/次"
		}
		i := slices.IndexFunc(b.SKUs, func(y SKU) bool { return y.ID == x.ID })
		if i >= 0 {
			prev := b.SKUs[i]
			if note := recoveryDetail(prev, x); note != "" {
				d.added = append(d.added, note)
			}
			if live(prev) && x.Status == "disabled" && slices.Contains(z.Model.Res, x.Res) {
				rem := skuNames(z.SKUs, x.Res)
				if rem == "" {
					rem = "无"
				}
				d.removed = append(d.removed, fmt.Sprintf("停用 %s 通道：%s（%s → disabled，原成本 %s%s，剩余通道：%s）", x.Res, x.ID, prev.Status, money(prev.Cost), unit, rem))
			}
			if rat(prev.Cost).Cmp(rat(x.Cost)) != 0 {
				d.prices = append(d.prices, fmt.Sprintf("%s 成本：%s%s → %s%s%s", x.ID, money(prev.Cost), unit, money(x.Cost), unit, delta(prev.Cost, x.Cost)))
			}
			if prev.Material != x.Material {
				if x.Material == "all" {
					d.added = append(d.added, x.ID+" 支持参考视频")
				} else {
					d.removed = append(d.removed, x.ID+" 不再支持参考视频")
				}
			}
			continue
		}
		primary, ok := primarySKU(tierPayload(z, x.Res, b), x.Res)
		role := "备选通道"
		if ok && primary.ID == x.ID {
			role = "主通道"
		}
		if x.Unit == "request" && z.Model.Mode == "per_second" {
			role = "按次备选通道"
		}
		d.added = append(d.added, x.Res+" "+role+"："+x.ID)
		d.prices = append(d.prices, "新增 "+x.ID+" 采购成本："+money(x.Cost)+unit)
		if !ok || x.Unit != "request" || primary.Unit != "second" {
			continue
		}
		for _, u := range z.Updates {
			for _, g := range b.Groups {
				if g.ID != u.ID {
					continue
				}
				t := u.Tiers
				if len(t) == 0 && len(g.Cards) == 1 {
					t = tiers(g.Cards[0])
				}
				price := priceAt(t, z.Model, x.Res)
				span := savings(x, primary, price, g.Factor)
				msg := "暂无更省钱的时长"
				if span != "无" {
					msg = span + " 更省钱"
				}
				if safe := window(x, price, g.Factor); safe != "无" {
					msg = safe + " 内均满足毛利地板，" + msg
				}
				d.added = append(d.added, fmt.Sprintf("分组 #%d：%s（仅限适用素材和画幅）", g.ID, msg))
			}
		}
	}
	if len(d.prices) == 0 {
		d.prices = []string{"用户售价和采购成本不变"}
	}
	return d.String()
}
