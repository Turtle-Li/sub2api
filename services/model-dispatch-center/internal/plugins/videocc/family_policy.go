package videocc

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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

// Reserve independent major/minor/patch ranges (within signed 32-bit int bounds)
// so two releases discovered against the same old registry are ordered even
// before either is published. Longer or oversized versions share a prefix and
// are disambiguated by compareVersion.
func displayVersionPrefix(id string) int {
	parts := identity.FindStringSubmatch(id)
	if parts == nil {
		return 0
	}
	version := strings.Split(parts[2], ".")
	prefix := 0
	for i, weight := range []int{10_000, 100, 1} {
		if i == len(version) {
			break
		}
		n, err := strconv.Atoi(version[i])
		if err != nil || n >= 99 {
			// Keep oversized segments in one bucket regardless of later digits.
			return prefix + 99*weight
		}
		prefix += n * weight
	}
	return prefix
}

// The old 9 and 10 priorities leave no space for variants. Use a compact,
// 32-bit-safe family/version/variant range for new specs; Core projects mixed
// registries onto a unified display scale without rewriting persisted specs.
func computeDisplayPriority(id, family string, models []Spec) int {
	const versionRange = 100 // Up to 9 extra subversions per prefix, 10 variant slots each.
	const familyRange = 1_000_000 * versionRange
	base := familyRange * 5
	switch family {
	case "seedance":
		base = familyRange
	case "kling":
		base = familyRange * 2
	case "happywan":
		base = familyRange * 3
	case "wan":
		base = familyRange * 4
	}
	prefix := displayVersionPrefix(id)
	var older []string
	for _, model := range models {
		if model.Family == family && displayVersionPrefix(model.ID) == prefix && compareVersion(model.ID, id) < 0 {
			older = append(older, model.ID)
		}
	}
	slices.SortFunc(older, compareVersion)
	older = slices.CompactFunc(older, func(a, b string) bool { return compareVersion(a, b) == 0 })
	rank := 8
	switch variant(id) {
	case "":
		rank = 0
	case "prime", "pro":
		rank = 1
	case "flash":
		rank = 2
	case "portrait":
		rank = 3
	case "jm":
		rank = 4
	case "ref":
		rank = 5
	case "fast":
		rank = 6
	case "mini", "lite":
		rank = 7
	}
	return base - prefix*versionRange - min(len(older), 9)*10 + rank
}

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

func canonicalModelLabel(m Spec, family, ver, variant string) string {
	if m.Family == "happywan" && ver == "1.0" {
		ver = ""
	}
	if m.ID == "seedance-2.6" {
		return "Seedance 2.6 Pro"
	}
	suffixMap := map[string]string{
		"flash":    "Flash",
		"flash-nv": "Flash Lite",
		"portrait": "Portrait（人像免审）",
		"ref":      "多图参考版",
		"mini":     "Mini",
		"fast":     "Fast",
		"jm":       "",
		"prime":    "Prime",
	}
	name, mapped := suffixMap[variant]
	if !mapped {
		name = variant
	}
	return strings.Join(slices.DeleteFunc([]string{family, ver, name}, func(s string) bool { return s == "" }), " ")
}

func isLegacyAutoLabel(m Spec, family, ver, variant string) bool {
	label := strings.TrimSpace(m.Label)
	if label == "" || label == m.ID {
		return true
	}
	if m.ID == "seedance-2.6" && label == "Seedance 2.6" {
		return true
	}
	if m.Family == "seedance" {
		switch variant {
		case "jm":
			return label == fmt.Sprintf("%s %s 即梦版", family, ver) ||
				label == fmt.Sprintf("%s %s（即梦版）", family, ver) ||
				label == fmt.Sprintf("%s %s jm", family, ver)
		case "flash-nv":
			return label == fmt.Sprintf("%s %s flash-nv", family, ver)
		case "portrait":
			return label == fmt.Sprintf("%s %s（真人人脸免审）", family, ver) ||
				label == fmt.Sprintf("%s %s 人像版", family, ver)
		}
	}
	return false
}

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
	if isLegacyAutoLabel(*m, family, parts[2], parts[3]) {
		m.Label = canonicalModelLabel(*m, family, parts[2], parts[3])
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
		use := map[string]string{
			"flash":    "快速分镜试制",
			"flash-nv": "轻量高速创作（不含参考视频）",
			"portrait": "真人照片与人像短片创作（人脸免审）",
			"ref":      "多图参考创作",
			"mini":     "短片草稿",
			"fast":     "快速分镜试制",
			"jm":       "标准按秒创作（短片更灵活）",
			"prime":    "高速全模态电影级视频创作",
		}[parts[3]]
		if use == "" {
			if m.Family == "happywan" {
				use = "长时长音画同步全模态视频创作"
			} else if m.ID == "seedance-2.6" {
				use = "长片阶梯旗舰创作（长时长更划算）"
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
