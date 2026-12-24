package videocc

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var errPolicy = errors.New("模型规格或授权范围需要人工核对")

type reason string

func (r reason) Error() string { return string(r) }
func (r reason) Unwrap() error {
	return errPolicy
}
func policyReason(format string, args ...any) error { return reason(fmt.Sprintf(format, args...)) }
func short(x string) string {
	if len(x) > 32 || strings.ContainsAny(x, "\n\r") {
		return "未知"
	}
	return x
}

var identity = regexp.MustCompile(`^(seedance|kling|happywan|wan)-(\d+(?:\.\d+)*)(?:-([a-z0-9-]+))?$`)

func variant(id string) string {
	p := identity.FindStringSubmatch(id)
	if p == nil {
		return "?"
	}
	return p[3]
}
func adapter(family string) string { return "cc_" + family + "_v1" }

func builtinFamilyTemplate(family string) (Spec, bool) {
	if family == "wan" {
		return Spec{ID: wanID, Family: "wan", Adapter: adapter(family), Origin: origin, Status: "active", HybridTargetModel: wanTarget, Mode: "per_second", Priority: 27, Min: 5, Max: 30, Default: 5, Res: []string{"720p", "1080p"}, Ratios: []string{"16:9", "9:16", "1:1", "4:3", "3:4"}, Frames: true, Media: true, Exclusive: true, Images: 10, Audios: 5, Videos: 5, Prompt: 15000}, true
	}
	if family != "happywan" {
		return Spec{}, false
	}
	return Spec{
		ID:        "happywan-1.0",
		Family:    "happywan",
		Adapter:   adapter(family),
		Origin:    origin,
		Status:    "active",
		Mode:      "per_second",
		Priority:  26,
		Min:       4,
		Max:       45,
		Default:   5,
		Res:       []string{"480p", "720p", "1080p"},
		Ratios:    []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
		Frames:    true,
		Combined:  false,
		Media:     true,
		Images:    50,
		Audios:    10,
		Videos:    10,
		Prompt:    15000,
		Exclusive: true,
	}, true
}

func templateFor(id, family string, models []Spec) (Spec, bool) {
	pick := func(wantVariant string, allowSameVersion bool) (Spec, bool) {
		var best Spec
		for _, m := range models {
			if m.Family != family || m.Adapter != adapter(family) || m.Status != "active" && m.Status != "canary" || variant(m.ID) != wantVariant {
				continue
			}
			cmp := compareVersion(m.ID, id)
			if allowSameVersion && cmp > 0 || !allowSameVersion && cmp >= 0 {
				continue
			}
			if best.ID == "" || compareVersion(m.ID, best.ID) > 0 || compareVersion(m.ID, best.ID) == 0 && m.ID < best.ID {
				best = m
			}
		}
		return best, best.ID != ""
	}
	if best, ok := pick(variant(id), false); ok {
		return best, true
	}
	// First-time variants (e.g. seedance-2.6-jm) inherit protocol bounds from the same-family base model.
	if v := variant(id); v != "" && v != "?" && v != "ref" {
		if best, ok := pick("", true); ok {
			return best, true
		}
	}
	return builtinFamilyTemplate(family)
}

func enforceFamily(m *Spec) error {
	if variant(m.ID) == "?" || m.Adapter != adapter(m.Family) || !strings.HasPrefix(m.ID, m.Family+"-") {
		return policyReason("模型 %s 与系列 %s 的协议适配器 %s 不匹配。", m.ID, m.Family, m.Adapter)
	}
	m.Combined = false
	m.Media = true
	m.Frames = true
	m.Exclusive = true
	switch m.Family {
	case "seedance":
	case "wan":
		if m.ID != wanID || m.HybridTargetModel != wanTarget {
			return policyReason("万相绑定不匹配")
		}
		m.Mode = "per_second"
		m.Images = min(m.Images, 10)
		m.Audios = min(m.Audios, 5)
		m.Videos = min(m.Videos, 5)
	case "happywan":
		m.Images = min(m.Images, 50)
		m.Audios = min(m.Audios, 10)
		m.Videos = min(m.Videos, 10)
	case "kling":
		m.Videos = 0
		m.Audios = 0
		if variant(m.ID) == "ref" {
			m.Frames = false
			m.Exclusive = false
			m.Images = min(m.Images, 6)
			if m.Images < 1 {
				return policyReason("多图参考至少需要 1 张参考图，当前上限 %d。", m.Images)
			}
		} else {
			m.Images = min(m.Images, 2)
		}
	default:
		return policyReason("未支持的模型系列 %s。", m.Family)
	}
	return nil
}

func MergeModelSpec(old Spec, additions []SKU, order []string) (Spec, error) {
	m := old
	m.Res = slices.Clone(old.Res)
	for _, x := range additions {
		if x.Model != m.ID || !slices.Contains(order, x.Res) {
			return old, policyReason("新增 SKU %s 的 %s 档位或模型归属不符合主站能力 %v。", x.ID, x.Res, order)
		}
		if !slices.Contains(m.Res, x.Res) {
			m.Res = append(m.Res, x.Res)
		}
	}
	if !subset(m.Res, order) {
		return old, policyReason("声明档位 %v 超出主站能力 %v。", m.Res, order)
	}
	slices.SortFunc(m.Res, func(a, b string) int { return slices.Index(order, a) - slices.Index(order, b) })
	metadata(&m)
	return m, nil
}

const fourK = "支持 4K 超清输出；4K 生成存在一定失败几率，失败将自动全额退费不扣款"

var derived = regexp.MustCompile(`^(?:最高(?:480P|720P|1080P|2160P|4K)|\d+–\d+秒|参考图\d+张|音频\d+段|视频\d+段)$`)

func metadata(m *Spec) {
	parts := identity.FindStringSubmatch(m.ID)
	if parts == nil || len(m.Res) == 0 {
		return
	}
	family := "Seedance"
	switch m.Family {
	case "kling":
		family = "可灵"
	case "happywan":
		family = "HappyWan"
	case "wan":
		family = "万相"
	}
	name := map[string]string{"flash": "Flash", "portrait": "人像版", "ref": "多图参考版", "mini": "Mini", "fast": "Fast", "jm": "即梦版", "prime": "Prime"}[parts[3]]
	if name == "" {
		name = parts[3]
	}
	if m.Label == "" || m.Label == m.ID {
		ver := parts[2]
		if m.Family == "happywan" && ver == "1.0" {
			ver = ""
		}
		m.Label = strings.Join(slices.DeleteFunc([]string{family, ver, name}, func(s string) bool { return s == "" }), " ")
	}
	tags := []string{}
	for _, t := range m.Tags {
		if !derived.MatchString(strings.ToUpper(t)) && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	top := ""
	for _, r := range []string{"480p", "720p", "1080p", "4k"} {
		if slices.Contains(m.Res, r) {
			top = strings.ToUpper(r)
		}
	}
	tags = append(tags, fmt.Sprintf("%d–%d秒", m.Min, m.Max), "最高"+top)
	if m.Images > 0 {
		tags = append(tags, fmt.Sprintf("参考图%d张", m.Images))
	}
	if m.Audios > 0 {
		tags = append(tags, fmt.Sprintf("音频%d段", m.Audios))
	}
	if m.Videos > 0 {
		tags = append(tags, fmt.Sprintf("视频%d段", m.Videos))
	}
	m.Tags = tags
	if top != "4K" && strings.Contains(m.Best, fourK) {
		m.Best = strings.TrimSpace(strings.ReplaceAll(m.Best, fourK, ""))
	}
	if m.Best == "" {
		use := map[string]string{"flash": "快速分镜试制", "portrait": "人像短片", "ref": "多图参考创作", "mini": "短片草稿", "fast": "快速分镜试制", "jm": "即梦稳定渠道创作", "prime": "高速全模态电影级视频创作"}[parts[3]]
		if use == "" {
			if m.Family == "happywan" {
				use = "长时长音画同步全模态视频创作"
			} else {
				use = "视频创作"
			}
		}
		m.Best = fmt.Sprintf("适合%s，可生成 %d–%d 秒视频。", use, m.Min, m.Max)
	}
	if top == "4K" && !strings.Contains(m.Best, fourK) {
		m.Best = strings.TrimSpace(m.Best) + " " + fourK
	}
}
func familyDrift(old Spec) bool {
	m := old
	return enforceFamily(&m) == nil && (m.Frames != old.Frames || m.Media != old.Media || m.Exclusive != old.Exclusive || m.Combined != old.Combined || m.Images != old.Images || m.Audios != old.Audios || m.Videos != old.Videos)
}

func needsRepair(old Spec) bool {
	// Archived tiers still own their original metadata until approved cleanup.
	if len(old.ArchivedResolutions) != 0 {
		return familyDrift(old)
	}
	if old.Min < 1 || old.Default < 1 || len(old.Res) == 0 {
		return false
	}
	m := old
	if enforceFamily(&m) != nil {
		return false
	}
	metadata(&m)
	if familyDrift(old) || m.Label != old.Label || m.Best != old.Best || len(old.Tags) == 0 {
		return true
	}
	for _, tag := range old.Tags {
		if derived.MatchString(strings.ToUpper(tag)) && !slices.Contains(m.Tags, tag) {
			return true
		}
	}
	return slices.Contains(m.Res, "4k") && !slices.Contains(old.Tags, "最高4K")
}
