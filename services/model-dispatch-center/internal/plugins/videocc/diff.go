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
		if !all && tierPayload(z, r, b).Model.Videos > 0 {
			return policyReason("%s 档位缺少支持参考视频(all)的通道（当前声明最多 %d 段参考视频，但上游候选均为 0 视频）；原通道 %s 缺失或已不支持参考视频，需确认是否调整模型视频参考上限或补充支持视频的通道。%s", r, m.Videos, skuNames(slices.DeleteFunc(slices.Clone(b.SKUs), func(x SKU) bool { return x.Material != "all" }), r), suffix)
		}
		if _, ok := primarySKU(tierPayload(available, r, b), r); !ok {
			return policyReason("%s 档位上游主渠道 %s 未覆盖 %d–%d 秒及画幅 %v（计费模式 %s，缺失或不支持视频：%v）。%s", r, skuNames(available.SKUs, r), m.Min, m.Max, m.Ratios, m.Mode, append(slices.Clone(obs[0].Unavailable), obs[0].NoVideo...), suffix)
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
	if p.Step != "" {
		return fmt.Sprintf("起步 %s（含 %d 秒）+ 续秒 %s", money(p.Base), p.Min, money(p.Step))
	}
	return money(p.Base) + "/秒"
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
			d.added = append(d.added, "新增分辨率："+r)
		}
	}
	for _, r := range a.Res {
		if !slices.Contains(m.Res, r) {
			d.removed = append(d.removed, "下架 "+r+" 分辨率，同步移除对应价卡档位")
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
			if !plugin.Positive(y.Base) {
				continue
			}
			line := fmt.Sprintf("分组 #%d · %s ", u.ID, r)
			switch {
			case !plugin.Positive(x.Base):
				line += "新增档位售价：" + sale(y)
			case sale(x) != sale(y):
				line += "售价：" + sale(x) + " → " + sale(y) + delta(x.Base, y.Base)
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
				d.prices = append(d.prices, fmt.Sprintf("分组 #%d · %s 移除档位价卡（原价 %s）", u.ID, r, sale(priceAt(old, b.Model, r))))
			}
		}
	}
}

func diff(b baseline, z Payload) string {
	var d details
	d.changes(b.Model, z.Model)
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
