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
		if !o.NewModel && len(o.Previous) == 0 {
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

func diff(b baseline, z Payload, kind string) string {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	a, m := b.Model, z.Model
	yn := func(x bool) string {
		if x {
			return "支持"
		}
		return "不支持"
	}
	change := func(name string, x, y any) {
		if x != y {
			add("%s：%v → %v", name, x, y)
		}
	}
	if a.ID == "" {
		add("全新上线：%s · %d–%d 秒 · %s · 首尾帧%s · 参考图/音/视频上限 %d/%d/%d", m.Label, m.Min, m.Max, strings.Join(m.Res, " / "), yn(m.Frames), m.Images, m.Audios, m.Videos)
	} else {
		change("分辨率", strings.Join(a.Res, " / "), strings.Join(m.Res, " / "))
		change("名称", a.Label, m.Label)
		change("最短秒数", a.Min, m.Min)
		change("最长秒数", a.Max, m.Max)
		change("默认秒数", a.Default, m.Default)
		change("画幅", strings.Join(a.Ratios, " / "), strings.Join(m.Ratios, " / "))
		change("提示词上限", a.Prompt, m.Prompt)
		change("展示优先级", a.Priority, m.Priority)
		change("首尾帧", yn(a.Frames), yn(m.Frames))
		change("素材参考", yn(a.Media), yn(m.Media))
		change("首尾帧与参考组合", yn(a.Combined), yn(m.Combined))
		change("首尾帧与参考互斥", yn(a.Exclusive), yn(m.Exclusive))
		change("参考图上限", a.Images, m.Images)
		change("参考音频上限", a.Audios, m.Audios)
		change("参考视频上限", a.Videos, m.Videos)
		change("标签", strings.Join(a.Tags, "、"), strings.Join(m.Tags, "、"))
		change("适用场景", a.Best, m.Best)
	}
	changed := false
	for _, u := range z.Updates {
		if len(u.Tiers) == 0 {
			continue
		}
		var old map[string]N
		for _, g := range b.Groups {
			if g.ID == u.ID && len(g.Cards) == 1 {
				old = tiers(g.Cards[0])
			}
		}
		for _, r := range m.Res {
			x, y := priceAt(old, m, r), priceAt(u.Tiers, m, r)
			if !plugin.Positive(x.Base) {
				add("分组 #%d 新增 %s 售价 %s", u.ID, r, sale(y))
				changed = true
			} else if sale(x) != sale(y) {
				add("分组 #%d · %s 售价：%s → %s%s", u.ID, r, sale(x), sale(y), delta(x.Base, y.Base))
				changed = true
			} else if kind == "扩档" {
				add("分组 #%d 原 %s %s 保持不变", u.ID, r, sale(x))
			}
		}
	}
	for _, x := range z.SKUs {
		i := slices.IndexFunc(b.SKUs, func(o SKU) bool { return x.ID == o.ID })
		unit := "/秒"
		if x.Unit == "request" {
			unit = "/次"
		}
		if i < 0 {
			what, extra := "新增 SKU", ""
			if x.Unit == "request" && m.Mode == "per_second" {
				what = "新增内部按次备选"
				if primary, ok := primarySKU(tierPayload(z, x.Res, b), x.Res); ok {
					for _, u := range z.Updates {
						i := slices.IndexFunc(b.Groups, func(g Group) bool { return g.ID == u.ID })
						if i < 0 {
							continue
						}
						g := b.Groups[i]
						prices := u.Tiers
						if len(prices) == 0 && len(g.Cards) == 1 {
							prices = tiers(g.Cards[0])
						}
						span := savings(x, primary, priceAt(prices, m, x.Res), g.Factor)
						if span != "无" {
							extra += fmt.Sprintf("；分组 #%d 在 %s 更省钱", g.ID, span)
						}
					}
				}
			}
			add("%s：%s（%s 成本 %s%s%s）", what, x.ID, x.Res, money(x.Cost), unit, extra)
			continue
		}
		prev := b.SKUs[i]
		if rat(prev.Cost).Cmp(rat(x.Cost)) != 0 {
			add("%s 成本：%s%s → %s%s%s", x.ID, money(prev.Cost), unit, money(x.Cost), unit, delta(prev.Cost, x.Cost))
		}
		change(x.ID+" 素材", prev.Material, x.Material)
	}
	if !changed {
		if kind == "路由更新" && !slices.ContainsFunc(z.SKUs, func(x SKU) bool {
			return slices.ContainsFunc(b.SKUs, func(y SKU) bool { return x.ID == y.ID && x.Material != y.Material })
		}) {
			add("用户售价与可用功能保持不变")
		} else {
			add("用户售价不变")
		}
	}
	return strings.Join(lines, "\n")
}
