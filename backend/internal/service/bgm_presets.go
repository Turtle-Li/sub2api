package service

import (
	"strings"
	"unicode/utf8"
)

const (
	BGMModePresetPool = "preset_pool"
	BGMModeCustomDual = "custom_dual"
	BGMSpareDiscount  = 0.5
)

type AudioStudioBGMPresetTag struct {
	ID                 string `json:"id"`
	Label              string `json:"label"`
	Category           string `json:"category"`
	Description        string `json:"description"`
	Mood               string `json:"mood"`
	StyleHint          string `json:"style_hint"`
	DefaultPrompt      string `json:"default_prompt"`
	AntiJapaneseGuard  bool   `json:"anti_japanese_guard"`
	SparePoolAvailable bool   `json:"spare_pool_available"`
}

var audioBGMPresets = []AudioStudioBGMPresetTag{
	{ID: "ecommerce-promo", Label: "电商宣传", Category: "commercial", Description: "明亮、紧凑的产品展示节奏", Mood: "bright-brand", StyleHint: "upbeat pop, punchy bass, bright plucks, crisp drums, 118 BPM", DefaultPrompt: "明亮开场，随产品卖点逐层加入贝斯与鼓组，收尾干净", AntiJapaneseGuard: false},
	{ID: "ecommerce-luxury", Label: "高定轻奢", Category: "commercial", Description: "克制优雅，突出材质细节", Mood: "bright-brand", StyleHint: "minimal luxury branding, muted piano, warm strings, sparse percussion", DefaultPrompt: "克制的钢琴和弦与暖弦乐，缓慢推升，留足旁白空间", AntiJapaneseGuard: false},
	{ID: "gov-grand", Label: "政企大气", Category: "corporate", Description: "宽阔的现代管弦与坚定节奏", Mood: "cinematic-horizon", StyleHint: "cinematic orchestral, noble brass, broad strings, restrained percussion", DefaultPrompt: "舒展弦乐铺底，铜管逐层抬升，在愿景段落形成宽阔高潮", AntiJapaneseGuard: false},
	{ID: "gov-documentary", Label: "人文纪实", Category: "corporate", Description: "纪实叙事，温和但有推进", Mood: "cinematic-horizon", StyleHint: "humanist documentary, felt piano, chamber strings, light percussion", DefaultPrompt: "以毡槌钢琴记录日常，弦乐自然进入，情绪温厚克制", AntiJapaneseGuard: false},
	{ID: "guofeng-cultural", Label: "文旅国风", Category: "cultural", Description: "古筝、竹笛、二胡与堂鼓交织的东方山水气象", Mood: "oriental-mist", StyleHint: "Chinese traditional orchestral, guzheng, bamboo dizi flute, erhu, tanggu drums, pentatonic scale, majestic cinematic", DefaultPrompt: "东方山水画卷，古筝与竹笛婉转开篇，中段二胡与堂鼓齐鸣推向壮阔高潮", AntiJapaneseGuard: true},
	{ID: "guofeng-epic", Label: "国潮史诗", Category: "cultural", Description: "民族器乐与宏大鼓阵", Mood: "oriental-mist", StyleHint: "Chinese pentatonic scale, suona, pipa, erhu, tanggu war drums, hybrid orchestral", DefaultPrompt: "琵琶起势，堂鼓与唢呐将中国五声音阶主题推向史诗高潮", AntiJapaneseGuard: true},
	{ID: "tech-launch", Label: "科技发布", Category: "tech", Description: "精密律动、清晰段落", Mood: "neon-cyber", StyleHint: "futuristic product launch, sequenced synth arpeggios, precise kick, dynamic reveal", DefaultPrompt: "精准脉冲从极简开场推进，产品揭幕时打开合成器层次", AntiJapaneseGuard: false},
	{ID: "tech-cyber", Label: "赛博霓虹", Category: "tech", Description: "深色低频与霓虹音色", Mood: "neon-cyber", StyleHint: "dark synthwave, analog bass, electronic drums, neon arpeggios", DefaultPrompt: "霓虹合成器交织重低音，节奏渐紧后爆发", AntiJapaneseGuard: false},
	{ID: "warm-healing", Label: "温暖治愈", Category: "lifestyle", Description: "柔和木吉他与暖色触键", Mood: "warm-healing", StyleHint: "warm acoustic, fingerpicked guitar, felt piano, soft strings", DefaultPrompt: "轻柔木吉他和钢琴，温暖和弦缓缓舒展", AntiJapaneseGuard: false},
	{ID: "vlog-sunny", Label: "轻快日常", Category: "lifestyle", Description: "阳光、轻盈、适合小切点", Mood: "warm-healing", StyleHint: "bright indie pop, acoustic strumming, hand percussion, bouncy bass", DefaultPrompt: "轻快原声吉他搭配细碎打击乐，保留自然换气", AntiJapaneseGuard: false},
	{ID: "suspense-twist", Label: "悬疑反转", Category: "narrative", Description: "低压铺垫和明确反转", Mood: "noir-tension", StyleHint: "noir tension, sub pulse, sparse strings, sudden dramatic hit", DefaultPrompt: "低频脉冲与疏离弦乐缓慢堆叠，反转处短促落点", AntiJapaneseGuard: false},
	{ID: "epic-trailer", Label: "电影预告", Category: "narrative", Description: "三段式电影预告推进", Mood: "cinematic-horizon", StyleHint: "hybrid cinematic trailer, low brass, ostinato strings, large percussion", DefaultPrompt: "低音铺垫，弦乐固定音型持续加压，末段鼓组和铜管爆发", AntiJapaneseGuard: false},
	{ID: "youth-energy", Label: "燃情活力", Category: "commercial", Description: "强拍、明亮明快的段落切换", Mood: "bright-brand", StyleHint: "energetic pop rock, live drums, bright guitars, clear rhythmic accents", DefaultPrompt: "跳跃的电吉他与鲜活鼓组，逐步推向饱满副段", AntiJapaneseGuard: false},
	{ID: "ambient-zen", Label: "禅意留白", Category: "cultural", Description: "清疏缓慢的中国器乐空间", Mood: "oriental-mist", StyleHint: "Chinese pentatonic scale, guqin, xiao flute, sparse temple bell, ambient", DefaultPrompt: "古琴泛音与箫声在留白间回响，克制推进", AntiJapaneseGuard: true},
}

func bgmPreset(id string) (AudioStudioBGMPresetTag, bool) {
	for _, p := range audioBGMPresets {
		if p.ID == id {
			return p, true
		}
	}
	return AudioStudioBGMPresetTag{}, false
}

func normalizeBGMRequest(r BGMGenerationRequest) (BGMGenerationRequest, error) {
	r.Model = strings.ToLower(strings.TrimSpace(r.Model))
	if r.Model == "" {
		r.Model = "suno-v6"
	}
	r.Prompt = strings.TrimSpace(r.Prompt)
	r.PresetTag = strings.TrimSpace(r.PresetTag)
	r.Mode = strings.TrimSpace(r.Mode)
	r.Title = strings.TrimSpace(r.Title)
	r.Mood = strings.TrimSpace(r.Mood)
	r.Lyrics = strings.TrimSpace(r.Lyrics)
	p, ok := bgmPreset(r.PresetTag)
	if (r.PresetTag != "" && !ok) || (!ok && r.Prompt == "") || utf8.RuneCountInString(r.Prompt) > 1000 || utf8.RuneCountInString(r.Lyrics) > 5000 || utf8.RuneCountInString(r.Mood) > 100 || r.DurationSec < 0 || r.DurationSec > 360 {
		return r, ErrAudioAssetInvalid
	}
	standard := ok && (r.Prompt == "" || r.Prompt == p.DefaultPrompt) && r.Instrumental && r.Lyrics == "" && (r.Mood == "" || r.Mood == p.Mood)
	switch r.Mode {
	case "", "auto":
		if standard {
			r.Mode = BGMModePresetPool
		} else {
			r.Mode = BGMModeCustomDual
		}
	case BGMModePresetPool:
		if !standard {
			return r, ErrAudioAssetInvalid
		}
	case BGMModeCustomDual:
	default:
		return r, ErrAudioAssetInvalid
	}
	if ok {
		if r.Prompt == "" {
			r.Prompt = p.DefaultPrompt
		}
		if r.Mood == "" {
			r.Mood = p.Mood
		}
		if r.Title == "" {
			r.Title = p.Label
		}
	}
	r.Title = sanitizeAudioTitle(r.Title, CanvasAudioKindBGM)
	return r, nil
}

func firstBGMRuneString(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func bgmPromptStyle(r BGMGenerationRequest) (style, negative string) {
	p, _ := bgmPreset(r.PresetTag)
	parts := []string{p.StyleHint}
	if p.AntiJapaneseGuard {
		parts = append(parts, "Chinese pentatonic scale, traditional Chinese instruments")
	}
	if r.Mood != "" {
		parts = append(parts, r.Mood)
	}
	parts = append(parts, r.Prompt)
	style = firstBGMRuneString(strings.Trim(strings.Join(parts, ", "), ", "), 1000)
	if p.AntiJapaneseGuard {
		return style, "vocals, singing, Japanese koto, shamisen, shakuhachi"
	}
	if r.Instrumental {
		negative = "vocals, singing"
	}
	return style, negative
}
