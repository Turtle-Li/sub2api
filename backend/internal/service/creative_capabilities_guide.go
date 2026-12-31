package service

import (
	"math"
	"slices"
	"strings"
)

type capabilityModelGuide struct {
	Label       string
	Tags        []string
	BestFor     string
	Recommended bool
}

var (
	imageDefaultPriority = []string{
		"gemini-3.1-flash-image",
		"gemini-3.1-flash-image-preview",
		"gpt-image-2.6-flare",
		"gpt-image-2.6-sunburst",
		"gemini-3-pro-image",
		"wan2.7-image",
		"wan2.7-image-pro",
		KieSeedream55Model,
		"doubao-seedream-5-0-pro-260628",
		"doubao-seedream-5-0-lite-260128",
		"doubao-seedream-5.0",
		"gemini-2.5-flash-image",
		"gpt-image-2.5-flare",
		"gpt-image-2.5-sunburst",
		"gpt-image-2",
		"gpt-image-1.5",
		"wan2.6-image",
	}
	ttsDefaultPriority = []string{
		"qwen-audio-3.1-tts-plus",
		"gemini-3.8-flash-tts",
		"gemini-3.8-flash-lite-tts",
		"qwen3-tts-flash",
	}
	voiceCloneDefaultPriority = []string{
		"qwen-audio-3.1-tts-plus",
		"qwen3-tts-vc",
	}
	bgmDefaultPriority = []string{
		"suno-v6.1",
		"suno-v6.1-wild",
		"suno-v6",
		"suno-v6-wild",
		"suno-v6-mini",
	}
)

func enrichCapabilityModelGuide(kind MediaStudioKind, m *CreativeCapabilityModel) {
	enrichCapabilityModelGuideAt(kind, m, currentRegistry())
}

func enrichCapabilityModelGuideAt(kind MediaStudioKind, m *CreativeCapabilityModel, registry *registrySnapshot) {
	if m == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(m.ID))
	var g capabilityModelGuide
	switch kind {
	case MediaStudioImage:
		switch {
		case strings.Contains(id, "gpt-image-2.6") && strings.Contains(id, "sunburst"):
			g = capabilityModelGuide{
				Label:   "GPT Image 2.6 Sunburst",
				Tags:    []string{"最新代", "高亮明快", "广告视觉", "中文文字强"},
				BestFor: "明亮清新风海报、电商主图与高饱和商业创意",
			}
		case strings.Contains(id, "gpt-image-2.6"):
			label := "GPT Image 2.6"
			if strings.Contains(id, "flare") {
				label = "GPT Image 2.6 Flare"
			}
			g = capabilityModelGuide{
				Label:       label,
				Tags:        []string{"最新代", "中文文字最强", "均衡质感", "指令遵循强"},
				BestFor:     "海报、封面、含中文排版与精细商业改图",
				Recommended: true,
			}
		case strings.Contains(id, "gpt-image-2.5") && strings.Contains(id, "sunburst"):
			g = capabilityModelGuide{
				Label:   "GPT Image 2.5 Sunburst",
				Tags:    []string{"高亮明快", "商业设计"},
				BestFor: "明快色调广告图与带文字电商海报",
			}
		case strings.Contains(id, "gpt-image-2.5") && strings.Contains(id, "flare"):
			g = capabilityModelGuide{
				Label:   "GPT Image 2.5 Flare",
				Tags:    []string{"均衡写实", "图文准确"},
				BestFor: "写实商业视觉、封面与多元素构图",
			}
		case strings.Contains(id, "gpt-image"):
			g = capabilityModelGuide{
				Label:   "GPT Image",
				Tags:    []string{"图文准确", "商业设计"},
				BestFor: "广告创意、带文字海报与写实插画",
			}
		case strings.Contains(id, "gemini-3") && strings.Contains(id, "pro"):
			g = capabilityModelGuide{
				Label:       "Nano Banana Pro (Gemini)",
				Tags:        []string{"高画质", "4K", "细节丰富"},
				BestFor:     "高质量电影分镜、产品精修与多图参考",
				Recommended: true,
			}
		case strings.Contains(id, "gemini-3.1-flash") && strings.Contains(id, "lite"):
			g = capabilityModelGuide{
				Label:   "Gemini 3.1 Flash Lite 生图",
				Tags:    []string{"极速低价", "轻量草稿"},
				BestFor: "极速草稿预览、大批量低预算概念试稿",
			}
		case strings.Contains(id, "gemini-3.1-flash"):
			g = capabilityModelGuide{
				Label:       "Gemini 3.1 Flash 生图",
				Tags:        []string{"最新代", "日常默认", "画质升级", "高性价比"},
				BestFor:     "日常配图、批量分镜与细腻材质多轮迭代出图",
				Recommended: true,
			}
		case strings.Contains(id, "gemini-2.5-flash"):
			g = capabilityModelGuide{
				Label:   "Gemini 2.5 Flash 生图",
				Tags:    []string{"高性价比", "极速出图"},
				BestFor: "日常配图、批量分镜与稳定快速试稿",
			}
		case strings.Contains(id, "hunyuan"):
			g = capabilityModelGuide{
				Label:   "混元图像",
				Tags:    []string{"中文理解强", "国风写实", "高性价比"},
				BestFor: "中文创意海报、国风场景与本土化商业插画",
			}
		case strings.Contains(id, "seedream") && strings.Contains(id, "5-5"):
			g = capabilityModelGuide{
				Label:       "即梦 Seedream 5.5",
				Tags:        []string{"最新代", "高性价比", "中文场景强"},
				BestFor:     "旗舰商业海报、人物精修与多图参考高质感视觉",
				Recommended: true,
			}
		case strings.Contains(id, "seedream") && strings.Contains(id, "pro"):
			g = capabilityModelGuide{
				Label:   "即梦 Seedream Pro",
				Tags:    []string{"旗舰审美", "写实精修", "中文场景强"},
				BestFor: "高精度商业海报、人物精修与高质感国风视觉",
			}
		case strings.Contains(id, "seedream") && strings.Contains(id, "lite"):
			g = capabilityModelGuide{
				Label:   "即梦 Seedream Lite",
				Tags:    []string{"高性价比", "极速出图", "中文场景强"},
				BestFor: "日常国风视觉、快速海报出稿与批量电商创意",
			}
		case strings.Contains(id, "seedream"):
			g = capabilityModelGuide{
				Label:   "即梦 Seedream",
				Tags:    []string{"审美出众", "中文场景强"},
				BestFor: "国风视觉、电商海报与人物写实",
			}
		case strings.Contains(id, "wan") && strings.Contains(id, "pro"):
			g = capabilityModelGuide{
				Label:   "通义万相 Pro",
				Tags:    []string{"高画质精修", "原生16:9", "中文理解好"},
				BestFor: "高阶电影概念帧、商业主视觉与精细材质渲染",
			}
		case strings.Contains(id, "wan"):
			g = capabilityModelGuide{
				Label:   "通义万相",
				Tags:    []string{"高性价比", "原生16:9", "中文理解好"},
				BestFor: "中文创意插画、电商场景与多图参考一致出图",
			}
		case strings.Contains(id, "muse"):
			g = capabilityModelGuide{
				Label:   "Muse 生图",
				Tags:    []string{"影视质感"},
				BestFor: "短片概念图与风格化画面",
			}
		}
	case MediaStudioVideo:
		if spec, ok := DigitalHumanModelSpecFor(id); ok {
			m.ID = spec.ID
			// Keep the five selection guides and input limits identical to the public cards.
			m.Label, m.Tags, m.BestFor = spec.Label, slices.Clone(spec.Tags), spec.BestFor
			m.Recommended, m.DisplayPriority = spec.Recommended, spec.DisplayPriority
			m.SupportsPlateVideo, m.SupportsPortraitImage = spec.SupportsPlateVideo, spec.SupportsPortraitImage
			m.DefaultSize, m.DefaultCropMode = spec.DefaultSize, spec.DefaultCropMode
			return
		}
		switch id {
		case CCVideoModel:
			g = capabilityModelGuide{
				Label:   "Seedance 2.5",
				Tags:    []string{"音画同步", "5-30秒", "旗舰画质", "最高1080P"},
				BestFor: "旗舰剧情短片、音画同步与复杂多模态参考（上传真人人脸照片易触发审核，真人实拍请选真人人脸免审版）",
			}
		case CCVideoPortraitModel:
			g = capabilityModelGuide{
				Label:   "Seedance 2.5 Portrait（人像免审）",
				Tags:    []string{"真人不卡脸", "音画同步", "5-30秒"},
				BestFor: "上传真人照片/人脸参考不易触发风控拦截，适合口播、实拍人像与多镜头人物一致性（480P/720P）",
			}
		case CCVideoFlashModel:
			g = capabilityModelGuide{
				Label:   "Seedance 2.5 Flash",
				Tags:    []string{"极速高性价比", "真人不卡脸", "5-30秒"},
				BestFor: "2.5 高性价比高速版，出片快且支持真人人脸免审，适合高频短视频创作与批量分镜（480P/720P）",
			}
		case CCVideo20Model:
			g = capabilityModelGuide{
				Label:   "Seedance 2.0",
				Tags:    []string{"经典满血", "真人不卡脸", "4-15秒"},
				BestFor: "经典 2.0 满血版，画面与叙事稳定、支持真人人脸免审与多模态参考（720P，4-15秒）",
			}
		case CCVideo20FastModel:
			g = capabilityModelGuide{
				Label:   "Seedance 2.0 Fast",
				Tags:    []string{"快速出片", "真人不卡脸", "4-15秒"},
				BestFor: "2.0 快速版，生成速度更快且支持真人人脸免审，适合短视频试稿与高频迭代（720P，4-15秒）",
			}
		case CCVideo20MiniModel:
			g = capabilityModelGuide{
				Label:   "Seedance 2.0 Mini",
				Tags:    []string{"轻量低价", "真人不卡脸", "4-15秒"},
				BestFor: "2.0 轻量入门版，单价更低且支持真人人脸参考（不含参考视频），适合低预算草稿预览（480P/720P）",
			}
		case CCVideoKling45Model:
			g = capabilityModelGuide{
				Label:       "可灵 4.5",
				Tags:        []string{"物理写实", "4-45秒长镜头", "最高1080P"},
				BestFor:     "写实物理运动、长镜头叙事与首尾帧过渡控制，支持文生与首尾帧（最多 2 张图），480P/1080P 可选 4-45 秒",
				Recommended: true,
			}
		case CCVideoKling45RefModel:
			g = capabilityModelGuide{
				Label:   "可灵 4.5 多图参考",
				Tags:    []string{"最多6图参考", "4-45秒长镜头", "最高1080P"},
				BestFor: "支持上传最多 6 张参考图锁定多角色、场景与服装一致性，适合连续分镜与商业广告长片（480P/1080P，4-45 秒）",
			}
		case GoodPutH3Model:
			g = capabilityModelGuide{
				Label:       "MiniMax H3 (海螺)",
				Tags:        []string{"高性价比", "快速出片", "日常首选"},
				BestFor:     "常规短视频镜头、快速预览与性价比批量出片",
				Recommended: true,
			}
		case MuseVideoModel:
			g = capabilityModelGuide{
				Label:   "Muse 视频",
				Tags:    []string{"性价比高", "4-30秒长镜头", "原生音画同步"},
				BestFor: "4-30 秒原生音画同步视频生成，支持多图/视频/音频参考与参考视频编辑、续拍",
			}
		default:
			switch {
			case strings.HasPrefix(id, "seedance-"):
				g = capabilityModelGuide{
					Label:   strings.TrimSpace(m.ID),
					Tags:    []string{"音画同步", "多模态参考"},
					BestFor: "Seedance 系列视频生成与多镜头创作",
				}
			case strings.HasPrefix(id, "kling"):
				g = capabilityModelGuide{
					Label:   strings.TrimSpace(m.ID),
					Tags:    []string{"物理写实", "镜头控制"},
					BestFor: "写实物理运动与长镜头叙事",
				}
			case strings.Contains(id, "wan"):
				g = capabilityModelGuide{
					Label:   "通义万相视频",
					Tags:    []string{"中文场景", "动态稳定"},
					BestFor: "中文提示词镜头、产品展示与图生视频",
				}
			}
		}
	case MediaStudioAudio, MediaStudioVoiceClone:
		switch {
		case strings.Contains(id, "qwen-audio-3."):
			g = capabilityModelGuide{
				Label:       "千问 Audio 3.1 TTS Plus",
				Tags:        []string{"中文自然", "支持声纹克隆", "默认推荐"},
				BestFor:     "中文旁白、广告配音以及自定义声纹复刻合成",
				Recommended: true,
			}
		case strings.Contains(id, "gemini") && strings.Contains(id, "lite"):
			g = capabilityModelGuide{
				Label:   "Gemini Flash Lite TTS",
				Tags:    []string{"极低成本", "多语种"},
				BestFor: "大批量草稿配音与低预算多语种播报",
			}
		case strings.Contains(id, "gemini"):
			g = capabilityModelGuide{
				Label:       "Gemini Flash TTS",
				Tags:        []string{"多语种", "自然流畅", "高性价比"},
				BestFor:     "英文/多语种旁白与低成本标准配音",
				Recommended: true,
			}
		case strings.Contains(id, "qwen"):
			g = capabilityModelGuide{
				Label:   "千问 TTS",
				Tags:    []string{"中文清晰"},
				BestFor: "中文语音合成",
			}
		}
	}
	if kind == MediaStudioVideo && registry != nil {
		if spec, ok := registry.models[id]; ok {
			g.Label = normalizeCCVideoDisplayLabel(id, spec.Label)
			g.Tags, g.BestFor = spec.visibleGuide()
		}
	}
	if kind == MediaStudioVideo {
		g.Label = normalizeCCVideoDisplayLabel(id, g.Label)
	}
	if kind == MediaStudioVideo && strings.HasPrefix(id, "seedance-") {
		m.Recommended = id == latestSeedanceFlagship(registry)
		if videoKey(id, registry).flagship() {
			if g.Label == "" {
				g.Label = "Seedance " + strings.TrimPrefix(id, "seedance-")
			}
			if len(g.Tags) == 0 {
				g.Tags = []string{"旗舰版", "剧情短片"}
			}
			if g.BestFor == "" {
				g.BestFor = "适合剧情短片、广告创意与多镜头叙事"
			}
		}
	}
	if m.Label == "" && g.Label != "" {
		m.Label = g.Label
	}
	if len(m.Tags) == 0 && len(g.Tags) > 0 {
		m.Tags = append([]string(nil), g.Tags...)
	}
	if m.BestFor == "" && g.BestFor != "" {
		m.BestFor = g.BestFor
		if kind == MediaStudioVideo && registry != nil && registry.models[id].FrameRefExclusive && registry.models[id].Family == "seedance" {
			m.BestFor += "。首尾帧与参考素材互斥：锁定画面仅传首帧和可选尾帧；多素材仅传参考，提示词可用「图1作为开场画面」弱引导。"
		}
	}
	if g.Recommended {
		m.Recommended = true
	}
}

func selectDefaultCapabilityModel(models []CreativeCapabilityModel, priority []string) string {
	if len(models) == 0 {
		return ""
	}
	pick := func(requireDelegable bool) string {
		available := make(map[string]string, len(models))
		for _, m := range models {
			if requireDelegable && !m.Delegable {
				continue
			}
			if id := strings.TrimSpace(m.ID); id != "" {
				available[strings.ToLower(id)] = id
			}
		}
		if len(available) == 0 {
			return ""
		}
		for _, want := range priority {
			if actual, ok := available[strings.ToLower(strings.TrimSpace(want))]; ok {
				return actual
			}
		}
		for _, m := range models {
			if requireDelegable && !m.Delegable {
				continue
			}
			if m.Recommended && strings.TrimSpace(m.ID) != "" {
				return strings.TrimSpace(m.ID)
			}
		}
		for _, m := range models {
			if requireDelegable && !m.Delegable {
				continue
			}
			if id := strings.TrimSpace(m.ID); id != "" {
				return id
			}
		}
		return ""
	}
	if chosen := pick(true); chosen != "" {
		return chosen
	}
	return pick(false)
}

func selectDefaultBGMModel(models []AudioStudioModel) string {
	if len(models) == 0 {
		return ""
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		if id := strings.TrimSpace(m.ID); id != "" {
			ids = append(ids, id)
		}
	}
	for _, want := range bgmDefaultPriority {
		if idx := slices.IndexFunc(ids, func(id string) bool { return strings.EqualFold(id, want) }); idx >= 0 {
			return ids[idx]
		}
	}
	if len(ids) > 0 {
		return ids[0]
	}
	return ""
}

func enrichBGMModelGuide(m *AudioStudioModel) {
	if m == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(m.ID))
	var g capabilityModelGuide
	switch {
	case id == "suno-v6.1" || id == "suno-v6-1":
		g = capabilityModelGuide{
			Label:       "Suno V6.1",
			Tags:        []string{"最新旗舰", "人声清晰", "结构稳定"},
			BestFor:     "最新旗舰版，人声质感、乐器层次与歌词结构遵循全面提升",
			Recommended: true,
		}
	case id == "suno-v6.1-wild" || id == "suno-v6-1-wild":
		g = capabilityModelGuide{
			Label:   "Suno V6.1 Wild",
			Tags:    []string{"创意发散", "风格实验", "人声/纯音乐"},
			BestFor: "更具惊喜感的旋律编排与先锋风格探索",
		}
	case id == "suno-v6":
		g = capabilityModelGuide{
			Label:       "Suno V6",
			Tags:        []string{"高质量", "纯音乐/人声", "默认推荐"},
			BestFor:     "品牌宣传片、剧情短片与高质量主题配乐",
			Recommended: true,
		}
	case id == "suno-v6-wild":
		g = capabilityModelGuide{
			Label:   "Suno V6 Wild",
			Tags:    []string{"创意发散", "纯音乐/人声"},
			BestFor: "多样化旋律灵感与多风格探索",
		}
	case id == "suno-v6-mini" || (strings.Contains(id, "suno") && strings.Contains(id, "mini")):
		g = capabilityModelGuide{
			Label:   "Suno V6 Mini",
			Tags:    []string{"快速轻量", "高并发", "高性价比"},
			BestFor: "快速出曲试听、短视频轻量配乐与批量生成",
		}
	case strings.Contains(id, "suno"):
		g = capabilityModelGuide{
			Label:   strings.TrimSpace(m.Name),
			Tags:    []string{"AI 配乐", "纯音乐/人声"},
			BestFor: "短视频、广告与通用场景配乐",
		}
	case strings.Contains(id, "lyria"):
		g = capabilityModelGuide{
			Label:   "Google Lyria",
			Tags:    []string{"纯音乐", "电影氛围"},
			BestFor: "影视纯音乐与环境氛围配乐",
		}
	}
	if m.Label == "" {
		if g.Label != "" {
			m.Label = g.Label
		} else if strings.TrimSpace(m.Name) != "" {
			m.Label = strings.TrimSpace(m.Name)
		}
	}
	if len(m.Tags) == 0 && len(g.Tags) > 0 {
		m.Tags = append([]string(nil), g.Tags...)
	}
	if m.BestFor == "" && g.BestFor != "" {
		m.BestFor = g.BestFor
	}
	if g.Recommended {
		m.Recommended = true
	}
	if m.PricePerRequest > 0 {
		rounded := math.Round(m.PricePerRequest*1e6) / 1e6
		m.PricePerRequest = rounded
		if m.UnitPrice == nil {
			m.UnitPrice = &rounded
		}
		if m.PriceUnit == "" {
			m.PriceUnit = "per_track"
		}
	}
}
