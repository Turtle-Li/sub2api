package videocc

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

// The epoch, not a changing price or poll date, identifies a cleanup decision.
func archiveKey(model, res string, at time.Time) string {
	return plugin.Hash(plugin.JSON([]any{model, res, at.UTC()}))
}

func (v *Plugin) retention() int { return max(7, v.ArchiveRetentionDays) }

func (v *Plugin) cleanupObservation(m Spec, res string, at time.Time) plugin.Observation {
	key := archiveKey(m.ID, res, at)
	return plugin.Observation{Model: m.ID, Tier: m.ID + ":cleanup:" + res, SKU: "cleanup:" + key, CleanupKey: key, CleanupRes: res, RetentionDays: v.retention(), Risk: plugin.L2, Capability: m.Hash}
}

// One explicit decision per retired tier. Whole models keep the registry row,
// all tariffs and SKUs for historical reads; only their notice is withdrawn.
func (v *Plugin) cleanup(o plugin.Observation, b baseline) (plugin.Proposal, error) {
	m := b.Model
	p := plugin.Proposal{Domain: v.Domain(), Action: "cleanup_tiers", Kind: fmt.Sprintf("归档满 %d 天清理确认", v.retention()), Risk: plugin.L2, Mode: "l2", Required: 3, Observations: []plugin.Observation{o}}
	z := Payload{Dry: true, Updates: []Update{}}
	res := o.CleanupRes
	at := m.ArchivedResolutions[res]
	if res == "" && m.Status == "delisted" && m.DelistedAt != nil {
		at = *m.DelistedAt
	}
	if m.ID != o.Model || at.IsZero() || o.CleanupKey != archiveKey(m.ID, res, at) || o.RetentionDays != v.retention() || time.Since(at) < time.Duration(v.retention())*24*time.Hour || o.Risk != plugin.L2 {
		return p, policyReason("归档记录或保留期已变化，禁止清理。")
	}
	if res == "" {
		p.Action = "archive_model"
		m.Status, m.ReplacementModel, m.PlazaNoticeUntil = "archived", "", nil
		p.Diff = "永久归档整模型，撤下公示；保留价卡、SKU 与历史任务查询及下载。"
	} else {
		if m.Status != "active" && m.Status != "canary" {
			return p, policyReason("模型不在售，禁止单独清理档位。")
		}
		m.ArchivedResolutions = maps.Clone(m.ArchivedResolutions)
		delete(m.ArchivedResolutions, res)
		var ids []string
		for _, x := range b.SKUs {
			if x.Res != res {
				z.SKUs = append(z.SKUs, x)
				continue
			}
			if x.Status != "archived" || x.ArchivedAt == nil || !x.ArchivedAt.Equal(at) {
				return p, policyReason("归档 SKU 记录不一致。")
			}
			ids = append(ids, x.ID)
		}
		if len(ids) == 0 || len(z.SKUs) == 0 {
			return p, policyReason("归档 SKU 记录缺失。")
		}
		if m.HybridTargetModel == "" {
			for _, g := range b.Groups {
				if len(g.Cards) == 0 && !slices.Contains(g.Allow, m.ID) {
					continue
				}
				if !appliesTo(g, m, false) || len(g.Cards) != 1 || g.Cards[0].Lock != nil && time.Now().Before(*g.Cards[0].Lock) {
					return p, policyReason("分组 #%d 价卡锁定、授权或托管范围已变化，禁止清理。", g.ID)
				}
				t := maps.Clone(g.Cards[0].Tiers)
				maps.DeleteFunc(t, func(k string, _ N) bool { r, _, _ := strings.Cut(k, ":"); return r == res })
				z.Updates = append(z.Updates, Update{ID: g.ID, Revision: g.revisionFor(m.ID), Owner: "dispatch", Allow: "keep", Tiers: t})
			}
			if len(z.Updates) == 0 {
				return p, policyReason("无可核验的原价卡，禁止清理。")
			}
			p.Diff = fmt.Sprintf("删除 %s 归档配置、SKU（%s）和对应价卡项；其余售价与历史任务不变。", res, strings.Join(ids, "、"))
		} else {
			p.Diff = fmt.Sprintf("仅清理 CC 优先通道 %s 的归档 SKU（%s），绑定 %s 的现网售价、授权与 GoodPut 通道不变。", res, strings.Join(ids, "、"), m.HybridTargetModel)
		}
	}
	z.Model = m
	p.Video = plugin.JSON(z)
	p.Summary = fmt.Sprintf("%s · %s\n归档时间：%s。上游仍未恢复。%s\n拒绝或过期将继续保留，不自动删除。", p.Kind, m.ID, at.UTC().Format(time.RFC3339), p.Diff)
	p.View = &plugin.CardView{Notes: []string{p.Summary}}
	return p, nil
}

func archiveSKUs(skus []SKU, archived map[string]time.Time) {
	for i, x := range skus {
		if at, ok := archived[x.Res]; ok {
			skus[i].Status, skus[i].ArchivedAt = "archived", &at
		}
	}
}
