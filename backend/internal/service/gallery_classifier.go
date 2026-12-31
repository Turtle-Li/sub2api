package service

import (
	"slices"
	"sort"
	"strings"
)

// GalleryPresetTags defines the canonical Level-2 gallery topic taxonomy.
// Must stay aligned with frontend/src/api/gallery.ts GALLERY_PRESET_TAGS.
var GalleryPresetTags = []string{
	"国风仙侠",
	"动漫二次元",
	"影视短剧",
	"电商产品",
	"商业广告",
	"人像摄影",
	"3D 潮玩",
	"自媒体爆款",
	"治愈风景",
	"科幻赛博",
	"海报设计",
}

// IsGalleryPresetTag reports whether tag belongs to the official gallery taxonomy.
func IsGalleryPresetTag(tag string) bool {
	return slices.Contains(GalleryPresetTags, strings.TrimSpace(tag))
}

// GalleryClassifyInput carries safe metadata used to infer canonical topic tags.
type GalleryClassifyInput struct {
	Title      string
	Subtitle   string
	Prompt     string
	Channel    string
	MediaType  string
	DurationMS int64
}

type galleryTagRule struct {
	tag    string
	strong []string
	weak   []string
}

var galleryTagRules = []galleryTagRule{
	{
		tag: "国风仙侠",
		strong: []string{
			"仙侠", "修仙", "剑修", "御剑", "国风", "新国风", "汉服", "古风", "水墨",
			"敦煌", "武侠", "江湖", "狐火", "油纸伞", "紫禁", "长安", "盛唐", "道士",
			"剑气", "剑阵", "玄幻", "古装", "青花瓷", "仙鹤", "红墙",
			"xianxia", "wuxia", "hanfu", "guofeng", "chinese ink", "oriental fantasy",
		},
		weak: []string{
			"竹林", "宫灯", "灯笼", "古殿", "飞檐", "书生", "侠客", "古代", "朝代", "水墨画",
		},
	},
	{
		tag: "动漫二次元",
		strong: []string{
			"动漫", "二次元", "日系动画", "剧场版", "手绘动画", "吉卜力", "新海诚", "漫剧",
			"番剧", "漫画", "赛璐璐", "机甲少女", "怪兽动画", "动画短片", "动画微电影",
			"anime", "manga", "ghibli", "2d animation", "cel shading", "chibi", "otaku", "vtuber",
		},
		weak: []string{
			"二次", "动画", "手绘", "插画风", "萌妹", "日系", "少年", "少女", "cartoon", "illustration",
		},
	},
	{
		tag: "影视短剧",
		strong: []string{
			"短剧", "影视短剧", "权谋", "悬疑", "商战", "复仇", "反转", "霸总", "豪门",
			"微电影", "真人短剧", "古装剧", "35mm", "变形宽银幕", "高能桥段",
			"short drama", "short film", "cinematic drama", "thriller", "plot twist", "film noir",
		},
		weak: []string{
			"皇子", "暗卫", "密折", "天台", "对峙", "起承转合", "剧情", "叙事", "电影感", "演员", "对话",
		},
	},
	{
		tag: "电商产品",
		strong: []string{
			"电商", "带货", "商品展示", "产品展示", "产品特写", "开箱", "腕表", "手表", "香水",
			"护肤", "口红", "冲锋衣", "防泼水", "球鞋", "运动鞋", "耳机", "咖啡", "抹茶", "拿铁",
			"饮品广告", "微距广告", "数码3c", "服饰电商", "产品卖点", "包装展示",
			"e-commerce", "ecommerce", "product showcase", "product shot", "unboxing", "packaging",
			"perfume", "cosmetics", "sneaker", "watch commercial", "skincare",
		},
		weak: []string{
			"微距", "水珠", "冰块", "面料", "质感特写", "影棚", "台面", "单品", "商品", "product", "macro",
		},
	},
	{
		tag: "商业广告",
		strong: []string{
			"tvc", "商业广告", "品牌大片", "发布会", "品牌宣传片", "宣传片", "广告大片",
			"创意广告", "品牌视觉", "品牌短片", "商业实拍",
			"commercial", "brand film", "advertisement", "ad campaign", "launch film", "promo video",
		},
		weak: []string{
			"奢华", "旗舰", "高端", "商业", "广告", "品牌", "logo", "brand", "luxury",
		},
	},
	{
		tag: "人像摄影",
		strong: []string{
			"人像摄影", "人像写真", "写真", "肖像", "时尚大片", "胶片人像", "棚拍人像",
			"editorial portrait", "fashion portrait", "photoshoot", "headshot", "beauty portrait",
		},
		weak: []string{
			"人像", "模特", "特写侧颜", "眼神特写", "妆容", "portrait", "editorial", "model", "studio lighting",
		},
	},
	{
		tag: "3D 潮玩",
		strong: []string{
			"潮玩", "盲盒", "手办", "公仔", "皮克斯", "黏土风", "粘土", "毛绒玩具",
			"q版3d", "pop mart", "泡泡玛特", "3d动画", "c4d", "octane", "blender",
			"blind box", "pixar", "3d toy", "vinyl figure", "claymation", "3d character", "collectible toy",
		},
		weak: []string{
			"3d", "珠光", "涂装", "超萌", "迷你", "q版", "立体模型", "figurine", "plush",
		},
	},
	{
		tag: "自媒体爆款",
		strong: []string{
			"自媒体", "爆款", "萌宠", "拟人", "胖橘", "橘猫", "猫咪做饭", "蛋炒饭",
			"美食短视频", "历史科普", "科普大v", "视觉奇观", "超现实奇观", "一镜到底延时",
			"viral video", "cute cat", "cat chef", "pet vlog", "food vlog", "timelapse evolution",
		},
		weak: []string{
			"猫咪", "小猫", "小狗", "宠物", "厨师", "颠勺", "做饭", "延时", "奇观", "vlog", "trending",
		},
	},
	{
		tag: "治愈风景",
		strong: []string{
			"治愈风景", "治愈系", "橘子海", "落日海", "晚霞", "日出日落", "极光", "星空银河",
			"云海", "海浪沙滩", "森林秘境", "樱花雨", "田园风光", "自然风光", "空镜",
			"healing scenery", "peaceful landscape", "sunset ocean", "aurora borealis", "nature landscape",
		},
		weak: []string{
			"治愈", "风景", "日落", "夕阳", "雪山", "海边", "海岸", "草原", "星空", "星河", "桃花",
			"landscape", "scenery", "sunset", "sunrise", "ocean", "forest", "peaceful", "serene",
		},
	},
	{
		tag: "科幻赛博",
		strong: []string{
			"赛博朋克", "赛博", "科幻", "机甲", "宇航员", "星际", "太空", "飞船", "未来城市",
			"未来古城", "全息", "机器人", "废土", "霓虹都市", "激光路障", "能量刃", "无人机追击",
			"cyberpunk", "sci-fi", "scifi", "mecha", "astronaut", "spaceship", "futuristic", "hologram", "neon city",
		},
		weak: []string{
			"霓虹", "未来", "外星", "科技感", "激光", "无人机", "战舰", "星球", "neon", "robot", "space", "galaxy",
		},
	},
	{
		tag: "海报设计",
		strong: []string{
			"海报设计", "电影海报", "平面设计", "字体设计", "主视觉", "banner设计", "封面设计",
			"招贴", "排版设计", "kv视觉",
			"poster design", "graphic design", "typography", "key visual", "cover art", "editorial poster",
		},
		weak: []string{
			"海报", "排版", "版式", "封面", "字体", "poster", "layout", "banner",
		},
	},
}

// ClassifyGalleryTags infers 0–2 high-confidence canonical topic tags from the
// artwork's title, subtitle, prompt, and channel. Generic or ambiguous test
// clips return an empty slice so they stay cleanly under "全部题材" without
// polluting vertical topic filters.
func ClassifyGalleryTags(in GalleryClassifyInput) []string {
	titleText := strings.ToLower(strings.TrimSpace(in.Title + " " + in.Subtitle))
	promptText := strings.ToLower(strings.TrimSpace(in.Prompt))
	if titleText == "" && promptText == "" {
		return []string{}
	}

	type scoredTag struct {
		tag   string
		score float64
		order int
	}

	var scored []scoredTag
	for idx, rule := range galleryTagRules {
		var score float64
		strongHits := 0
		for _, kw := range rule.strong {
			inTitle := titleText != "" && strings.Contains(titleText, kw)
			inPrompt := promptText != "" && strings.Contains(promptText, kw)
			if !inTitle && !inPrompt {
				continue
			}
			strongHits++
			if inTitle {
				score += 3.5
			} else {
				score += 3.0
			}
		}
		weakHits := 0
		for _, kw := range rule.weak {
			inTitle := titleText != "" && strings.Contains(titleText, kw)
			inPrompt := promptText != "" && strings.Contains(promptText, kw)
			if !inTitle && !inPrompt {
				continue
			}
			weakHits++
			if inTitle {
				score += 1.6
			} else {
				score += 1.3
			}
		}

		// Light contextual reinforcement (never enough on its own to trigger a tag).
		if score > 0 {
			if rule.tag == "影视短剧" && in.Channel == "drama" {
				score += 1.5
			}
			if rule.tag == "海报设计" && in.MediaType == "image" {
				score += 0.6
			}
			if rule.tag == "人像摄影" && in.MediaType == "image" {
				score += 0.5
			}
		}

		// Require either a strong signal or at least two corroborating weak signals.
		if strongHits == 0 && weakHits < 2 {
			continue
		}
		if score >= 3.0 {
			scored = append(scored, scoredTag{tag: rule.tag, score: score, order: idx})
		}
	}

	if len(scored) == 0 {
		return []string{}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].order < scored[j].order
	})

	result := []string{scored[0].tag}
	if len(scored) > 1 {
		second := scored[1]
		// Only attach a second tag when it is genuinely prominent alongside the primary tag.
		if second.score >= 4.5 || second.score >= scored[0].score*0.55 {
			result = append(result, second.tag)
		}
	}
	return result
}
