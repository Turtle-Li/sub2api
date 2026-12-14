package service

import (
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
		"gemini-2.5-flash-image",
		"gemini-3.1-flash-image-preview",
		"gpt-image-2.6-flare",
		"gpt-image-2.5-flare",
		"gpt-image-1.5",
		"doubao-seedream-5.0",
		"wan2.6-image",
	}
	videoDefaultPriority = []string{
		GoodPutH3Model,
		MuseVideoModel,
		CCVideoModel,
		CCVideoPortraitModel,
		GoodPutWan27T2VModel,
		GoodPutWan27I2VModel,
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
		"suno-v6",
		"suno-v6-mini",
	}
)

func enrichCapabilityModelGuide(kind MediaStudioKind, m *CreativeCapabilityModel) {
	if m == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(m.ID))
	var g capabilityModelGuide
	switch kind {
	case MediaStudioImage:
		switch {
		case strings.Contains(id, "gpt-image-2.6"):
			g = capabilityModelGuide{
				Label:       "GPT Image 2.6",
				Tags:        []string{"中文文字最强", "海报封面", "指令遵循强"},
				BestFor:     "海报、封面、含文字排版与精细改图",
				Recommended: true,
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
		case strings.Contains(id, "gemini-2.5-flash") || strings.Contains(id, "gemini-3.1-flash"):
			g = capabilityModelGuide{
				Label:       "Gemini Flash 生图",
				Tags:        []string{"高性价比", "极速出图", "日常首选"},
				BestFor:     "日常配图、批量分镜与快速试稿",
				Recommended: true,
			}
		case strings.Contains(id, "seedream"):
			g = capabilityModelGuide{
				Label:   "即梦 Seedream",
				Tags:    []string{"审美出众", "中文场景强"},
				BestFor: "国风视觉、电商海报与人物写实",
			}
		case strings.Contains(id, "wan"):
			g = capabilityModelGuide{
				Label:   "通义万相",
				Tags:    []string{"中文理解好", "风格多样"},
				BestFor: "中文创意插画、电商场景与多风格出图",
			}
		case strings.Contains(id, "muse"):
			g = capabilityModelGuide{
				Label:   "Muse 生图",
				Tags:    []string{"影视质感"},
				BestFor: "短片概念图与风格化画面",
			}
		}
	case MediaStudioVideo:
		switch id {
		case CCVideoModel:
			g = capabilityModelGuide{
				Label:       "Seedance 2.5 满血",
				Tags:        []string{"旗舰多参考", "音画同步", "5-30秒"},
				BestFor:     "复杂剧情短片、多图/音视频参考与人物场景一致性",
				Recommended: true,
			}
		case CCVideoPortraitModel:
			g = capabilityModelGuide{
				Label:   "Seedance 2.5 真人优选",
				Tags:    []string{"真人人像", "多参考", "5-30秒"},
				BestFor: "口播/人物主体与真人实拍风格视频",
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
				Tags:    []string{"性价比高", "6秒成片"},
				BestFor: "轻量镜头生成与快速创意试拍",
			}
		default:
			if strings.Contains(id, "wan") {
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
	if m.Label == "" && g.Label != "" {
		m.Label = g.Label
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
