import type {
  PublicBGMModel,
  PublicCatalogVoiceClone,
  PublicChatModel,
  PublicImageModel,
  PublicModelCatalog,
  PublicTTSModel,
  PublicVideoModel,
} from './api'
import {
  formatCatalogMoney,
  formatRateMultiplier,
  isDigitalHumanCatalogModel,
} from './vendors'
import { resolveHomeShowcaseAsset } from '@/components/home/homeShowcaseData'

import seriesSeedance26Video from '@/assets/home-showcase/series-seedance26.mp4'
import seriesSeedance26Poster from '@/assets/home-showcase/series-seedance26-poster.webp'
import seriesSeedance25Video from '@/assets/home-showcase/series-seedance25.mp4'
import seriesSeedance25Poster from '@/assets/home-showcase/series-seedance25-poster.webp'
import seriesKlingVideo from '@/assets/home-showcase/series-kling.mp4'
import seriesKlingPoster from '@/assets/home-showcase/series-kling-poster.webp'
import seriesWanVideo from '@/assets/home-showcase/series-wan.mp4'
import seriesWanPoster from '@/assets/home-showcase/series-wan-poster.webp'
import seriesMinimaxVideo from '@/assets/home-showcase/series-minimax.mp4'
import seriesMinimaxPoster from '@/assets/home-showcase/series-minimax-poster.webp'
import seriesDigitalHumanVideo from '@/assets/home-showcase/series-digital-human.mp4'
import seriesDigitalHumanPoster from '@/assets/home-showcase/series-digital-human-poster.webp'
import seriesGptImageVisual from '@/assets/home-showcase/series-gpt-image.webp'
import seriesOpenaiGptVisual from '@/assets/home-showcase/series-openai-gpt.webp'
import seriesClaudeVisual from '@/assets/home-showcase/series-claude.webp'
import seriesGeminiVisual from '@/assets/home-showcase/series-gemini.webp'
import modelChatVisual from '@/assets/home-showcase/model-chat.webp'
import modelImageVisual from '@/assets/home-showcase/model-image.webp'
import sceneImageVisual from '@/assets/cli-showcase/scene-image.webp'
import sceneImageMp4 from '@/assets/cli-showcase/scene-image.mp4'
import scenePlaygroundVisual from '@/assets/cli-showcase/scene-playground.webp'
import sceneAudioVisual from '@/assets/cli-showcase/scene-audio.webp'

const SERIES_MEDIA = {
  seedance26Poster: resolveHomeShowcaseAsset('home-showcase/series-seedance26-poster.webp', seriesSeedance26Poster),
  seedance26Video: resolveHomeShowcaseAsset('home-showcase/series-seedance26.mp4', seriesSeedance26Video),
  seedance25Poster: resolveHomeShowcaseAsset('home-showcase/series-seedance25-poster.webp', seriesSeedance25Poster),
  seedance25Video: resolveHomeShowcaseAsset('home-showcase/series-seedance25.mp4', seriesSeedance25Video),
  klingPoster: resolveHomeShowcaseAsset('home-showcase/series-kling-poster.webp', seriesKlingPoster),
  klingVideo: resolveHomeShowcaseAsset('home-showcase/series-kling.mp4', seriesKlingVideo),
  wanPoster: resolveHomeShowcaseAsset('home-showcase/series-wan-poster.webp', seriesWanPoster),
  wanVideo: resolveHomeShowcaseAsset('home-showcase/series-wan.mp4', seriesWanVideo),
  minimaxPoster: resolveHomeShowcaseAsset('home-showcase/series-minimax-poster.webp', seriesMinimaxPoster),
  minimaxVideo: resolveHomeShowcaseAsset('home-showcase/series-minimax.mp4', seriesMinimaxVideo),
  digitalHumanPoster: resolveHomeShowcaseAsset('home-showcase/series-digital-human-poster.webp', seriesDigitalHumanPoster),
  digitalHumanVideo: resolveHomeShowcaseAsset('home-showcase/series-digital-human.mp4', seriesDigitalHumanVideo),
  gptImageVisual: resolveHomeShowcaseAsset('home-showcase/series-gpt-image.webp', seriesGptImageVisual),
  openaiGptVisual: resolveHomeShowcaseAsset('home-showcase/series-openai-gpt.webp', seriesOpenaiGptVisual),
  claudeVisual: resolveHomeShowcaseAsset('home-showcase/series-claude.webp', seriesClaudeVisual),
  geminiVisual: resolveHomeShowcaseAsset('home-showcase/series-gemini.webp', seriesGeminiVisual),
  modelChatVisual: resolveHomeShowcaseAsset('home-showcase/model-chat.webp', modelChatVisual),
  modelImageVisual: resolveHomeShowcaseAsset('home-showcase/model-image.webp', modelImageVisual),
  sceneImageVisual: resolveHomeShowcaseAsset('cli-showcase/scene-image.webp', sceneImageVisual),
  sceneImageMp4: resolveHomeShowcaseAsset('cli-showcase/scene-image.mp4', sceneImageMp4),
  scenePlaygroundVisual: resolveHomeShowcaseAsset('cli-showcase/scene-playground.webp', scenePlaygroundVisual),
  sceneAudioVisual: resolveHomeShowcaseAsset('cli-showcase/scene-audio.webp', sceneAudioVisual),
} as const

export type ModelSeriesKind = 'video' | 'digital_human' | 'image' | 'chat' | 'audio'

export interface ModelSeriesTemplate {
  slug: string
  kind: ModelSeriesKind
  vendor: string
  badge: string
  titleZh: string
  titleEn: string
  taglineZh: string
  taglineEn: string
  summaryZh: string
  summaryEn: string
  workflowRoleZh: string
  workflowRoleEn: string
  highlightsZh: string[]
  highlightsEn: string[]
  studioRoute: string
  studioLabelZh: string
  studioLabelEn: string
  poster: string
  video?: string
  accent: string
  featuredOnHome: boolean
  fallbackStartingPriceZh: string
  fallbackStartingPriceEn: string
  fallbackResolutions: string[]
  fallbackDuration?: string
  fallbackPrimaryModelId: string
  fallbackModelCount: number
}

export interface HydratedModelSeries extends ModelSeriesTemplate {
  title: string
  tagline: string
  summary: string
  workflowRole: string
  highlights: string[]
  studioLabel: string
  modelCount: number
  startingPriceText: string
  resolutionChips: string[]
  durationText: string | null
  primaryModelId: string
  liveHydrated: boolean
  chatModels: PublicChatModel[]
  imageModels: PublicImageModel[]
  videoModels: PublicVideoModel[]
  ttsModels: PublicTTSModel[]
  bgmModels: PublicBGMModel[]
  voiceClone: PublicCatalogVoiceClone | null
  bgmPresetCount: number
}

export const MODEL_SERIES_TEMPLATES: ModelSeriesTemplate[] = [
  {
    slug: 'seedance-2-6',
    kind: 'video',
    vendor: 'bytedance',
    badge: 'Seedance 2.6',
    titleZh: 'Seedance 2.6 系列',
    titleEn: 'Seedance 2.6 Series',
    taglineZh: '旗舰影视级动态视频 · 最高 4K · 5–30s',
    taglineEn: 'Flagship Cinema Video · Up to 4K · 5–30s',
    summaryZh: '涵盖 Seedance 2.6 Pro（长片阶梯）、Seedance 2.6（按秒计费）与 2.6 Flash，兼顾 480p 极速试片与 720p/1080p 商业成片输出，全面支持首尾帧控制与复杂物理运镜。',
    summaryEn: 'Includes Seedance 2.6 Pro (long-clip tiered), Seedance 2.6 (per-second) and 2.6 Flash—from 480p rapid drafts to commercial masters with start/end frame control.',
    workflowRoleZh: '承担漫剧分镜动态化、广告主镜头渲染与无限画布成片输出的核心视频引擎。',
    workflowRoleEn: 'Core cinema motion engine for comic-drama shots, commercial hero scenes, and canvas rendering.',
    highlightsZh: ['480p / 720p / 1080p / 4K 按分辨率透明计价', '5–30 秒长镜头与精准首尾帧衔接', '同一余额直通视频工坊、无限画布与 TTAPI CLI'],
    highlightsEn: ['Transparent 480p / 720p / 1080p / 4K per-second tiers', '5–30s continuous takes with first/last frame lock', 'Shared balance across Studio, Canvas and TTAPI CLI'],
    studioRoute: '/video-studio',
    studioLabelZh: '在视频工坊试用',
    studioLabelEn: 'Open Video Studio',
    poster: SERIES_MEDIA.seedance26Poster,
    video: SERIES_MEDIA.seedance26Video,
    accent: '#38bdf8',
    featuredOnHome: true,
    fallbackStartingPriceZh: '¥0.18 / s 起',
    fallbackStartingPriceEn: 'From ¥0.18 / s',
    fallbackResolutions: ['480p', '720p', '1080p', '4K'],
    fallbackDuration: '4–30s',
    fallbackPrimaryModelId: 'seedance-2.6',
    fallbackModelCount: 3,
  },
  {
    slug: 'seedance-2-5',
    kind: 'video',
    vendor: 'bytedance',
    badge: 'Seedance 2.5 / 2.0',
    titleZh: 'Seedance 2.5 & 2.0 系列',
    titleEn: 'Seedance 2.5 & 2.0 Series',
    taglineZh: '含真人人脸免审版 · 高速批量出片',
    taglineEn: 'Portrait-Ready & High-Speed Batch Series',
    summaryZh: '聚合 Seedance 2.5（含 Portrait 人像免审、Flash 与 Flash Lite）与 Seedance 2.0 Fast/Mini 全系，适合带货口播底片、高频短剧分镜与多版本 A/B 测试。',
    summaryEn: 'Combines Seedance 2.5 (including Portrait, Flash & Flash Lite) with Seedance 2.0 Fast/Mini for rapid batch production and portrait-heavy storytelling.',
    workflowRoleZh: '负责高频批量分镜生成、真人实拍风格延续与高性价比短片产能。',
    workflowRoleEn: 'High-throughput storyboard motion and realistic portrait continuity at low unit cost.',
    highlightsZh: ['独家包含 Seedance 2.5 真人人脸免审版', '480p / 720p 高速并发，单段 4–30 秒', '适配爆款视频拆解一键批量复刻'],
    highlightsEn: ['Includes portrait-friendly Seedance 2.5 edition', 'Fast 480p / 720p batch generation up to 30s', 'Built for viral breakdown rapid remaking'],
    studioRoute: '/video-studio',
    studioLabelZh: '在视频工坊试用',
    studioLabelEn: 'Open Video Studio',
    poster: SERIES_MEDIA.seedance25Poster,
    video: SERIES_MEDIA.seedance25Video,
    accent: '#0ea5e9',
    featuredOnHome: false,
    fallbackStartingPriceZh: '¥0.18 / s 起',
    fallbackStartingPriceEn: 'From ¥0.18 / s',
    fallbackResolutions: ['480p', '720p'],
    fallbackDuration: '4–30s',
    fallbackPrimaryModelId: 'seedance-2.5',
    fallbackModelCount: 7,
  },
  {
    slug: 'kling',
    kind: 'video',
    vendor: 'kling',
    badge: 'Kling 4.5',
    titleZh: '可灵 Kling 4.5 系列',
    titleEn: 'Kling 4.5 Series',
    taglineZh: '最长 45 秒长镜头 · 多图主体参考一致',
    taglineEn: 'Up to 45s Long Takes · Multi-Ref Consistency',
    summaryZh: '覆盖可灵 4.5 与可灵 4.5 多图参考版本，支持最高 45 秒连贯动态叙事与多张角色/场景参考图一致性控制，是连载短片与漫剧长镜头的强力搭档。',
    summaryEn: 'Covers Kling 4.5 and Kling 4.5 Multi-Reference with up to 45s continuous narrative control and strong subject consistency.',
    workflowRoleZh: '与角色资产库配合，锁定多图角色外观并拉长单镜头电影感叙事。',
    workflowRoleEn: 'Locks character consistency from reference sheets across extended 45s takes.',
    highlightsZh: ['支持 10–45 秒超长单镜连续运动', '多图参考模式保持人物与服装高度稳定', '480p / 1080p 清晰度按需切换'],
    highlightsEn: ['Extended 10–45s single-shot motion continuity', 'Multi-image reference keeps cast & props consistent', 'Flexible 480p / 1080p tier selection'],
    studioRoute: '/video-studio',
    studioLabelZh: '在视频工坊试用',
    studioLabelEn: 'Open Video Studio',
    poster: SERIES_MEDIA.klingPoster,
    video: SERIES_MEDIA.klingVideo,
    accent: '#6366f1',
    featuredOnHome: true,
    fallbackStartingPriceZh: '按分辨率实付',
    fallbackStartingPriceEn: 'Per-resolution tariff',
    fallbackResolutions: ['480p', '1080p'],
    fallbackDuration: '4–45s',
    fallbackPrimaryModelId: 'kling-4.5',
    fallbackModelCount: 2,
  },
  {
    slug: 'wan-video',
    kind: 'video',
    vendor: 'qwen',
    badge: 'Wan 3.0 / 2.7',
    titleZh: '通义万相 3.0 & HappyWan',
    titleEn: 'Wan 3.0 & HappyWan Series',
    taglineZh: '原生音画同步 · 文生 / 图生 / 参考生全系',
    taglineEn: 'Native Audio-Video · T2V / I2V / R2V Suite',
    summaryZh: '包含通义万相 3.0（支持原生音效）、3.0 高速版、万相 2.7 文/图/参考生视频与 HappyWan 系列，2–45 秒弹性时长覆盖 480p 至 1080p。',
    summaryEn: 'Full Wan 3.0 (native audio), Wan 2.7 T2V/I2V/R2V and HappyWan lineup with 2–45s flexible durations across 480p–1080p.',
    workflowRoleZh: '兼顾东方影视美学与原生环境音效直出，减少后期贴音工作量。',
    workflowRoleEn: 'Delivers East Asian visual nuance with native synchronized sound.',
    highlightsZh: ['万相 3.0 支持原生环境音效与动作同步', '2–45 秒灵活时长，480p / 720p / 1080p 分档', '文生、图生、主体参考生视频全路径齐备'],
    highlightsEn: ['Native audio synthesis on Wan 3.0', '2–45s flexible range across 480p–1080p', 'Full T2V, I2V and R2V coverage'],
    studioRoute: '/video-studio',
    studioLabelZh: '在视频工坊试用',
    studioLabelEn: 'Open Video Studio',
    poster: SERIES_MEDIA.wanPoster,
    video: SERIES_MEDIA.wanVideo,
    accent: '#8b5cf6',
    featuredOnHome: true,
    fallbackStartingPriceZh: '¥0.24 / s 起',
    fallbackStartingPriceEn: 'From ¥0.24 / s',
    fallbackResolutions: ['480p', '720p', '1080p'],
    fallbackDuration: '2–45s',
    fallbackPrimaryModelId: 'wan/wan3.0-video',
    fallbackModelCount: 7,
  },
  {
    slug: 'minimax-muse-video',
    kind: 'video',
    vendor: 'minimax',
    badge: 'MiniMax H3 · Muse',
    titleZh: 'MiniMax H3 & Muse 视频',
    titleEn: 'MiniMax H3 & Muse Video',
    taglineZh: '低至 ¥0.15/s · 720p/768p 轻快成片',
    taglineEn: 'From ¥0.15/s · 720p/768p Express Cinema',
    summaryZh: '汇聚 MiniMax H3（海螺）与 Muse 视频直连通道，具备出色的人物动态流畅度与全站极具竞争力的按秒单价，适合创意探索与轻量商用成片。',
    summaryEn: 'Direct MiniMax H3 and Muse video engines delivering crisp 720p/768p motion at some of the lowest per-second rates on the platform.',
    workflowRoleZh: '高频创意预演与低成本动态氛围镜头补充。',
    workflowRoleEn: 'Cost-efficient motion exploration and B-roll production.',
    highlightsZh: ['低至 ¥0.15 / 秒起，无隐藏套餐门槛', '720p / 768p 原生输出，4–30 秒可选', '支持首尾帧引导与自然镜头运动'],
    highlightsEn: ['From ¥0.15 / sec with zero subscription lock-in', 'Native 720p / 768p clips up to 30s', 'Smooth camera physics & frame guidance'],
    studioRoute: '/video-studio',
    studioLabelZh: '在视频工坊试用',
    studioLabelEn: 'Open Video Studio',
    poster: SERIES_MEDIA.minimaxPoster,
    video: SERIES_MEDIA.minimaxVideo,
    accent: '#ec4899',
    featuredOnHome: false,
    fallbackStartingPriceZh: '¥0.15 / s 起',
    fallbackStartingPriceEn: 'From ¥0.15 / s',
    fallbackResolutions: ['720p', '768p'],
    fallbackDuration: '4–30s',
    fallbackPrimaryModelId: 'minimax/h3',
    fallbackModelCount: 2,
  },
  {
    slug: 'digital-human',
    kind: 'digital_human',
    vendor: 'digital_human',
    badge: 'Echo → Aria',
    titleZh: '五档数字人口播矩阵',
    titleEn: '5-Tier Digital Human Suite',
    taglineZh: '¥0.12/s 起 · 5–180s 单段精准对口型',
    taglineEn: 'From ¥0.12/s · 5–180s Studio Lip-Sync',
    summaryZh: '从原片无损换嘴的 Echo，到多画幅自然的 Pulse/Aura，再到原生 1080p 动作手势可控的 Nova/Aria，五档阶梯覆盖真人实拍、单张人像与虚拟动画角色。',
    summaryEn: 'Five specialized tiers from lossless mouth-only Echo to native 1080p gesture-directed Nova & Aria for real hosts and animated characters.',
    workflowRoleZh: '打通“克隆音色 → TTS 念白 → 数字人精准对口型”，分钟级输出长达 3 分钟高清口播。',
    workflowRoleEn: 'Connects voice cloning and TTS directly into 3-minute 1080p talking-head masters.',
    highlightsZh: ['Echo / Pulse / Aura / Nova / Aria 五档自由选型', '支持视频底片、单张人像与虚拟角色动画', '单段最长 180 秒直出，按画幅清晰标价'],
    highlightsEn: ['5 clear tiers tailored to budget and motion fidelity', 'Accepts plate video, single portrait, or animated rigs', 'Single-take output up to 180s with clear tier pricing'],
    studioRoute: '/video-studio?mode=digital_human',
    studioLabelZh: '进入数字人工坊',
    studioLabelEn: 'Open Digital Human',
    poster: SERIES_MEDIA.digitalHumanPoster,
    video: SERIES_MEDIA.digitalHumanVideo,
    accent: '#14b8a6',
    featuredOnHome: true,
    fallbackStartingPriceZh: '¥0.12 / s 起',
    fallbackStartingPriceEn: 'From ¥0.12 / s',
    fallbackResolutions: ['480p', '540p', '720p', '1080p'],
    fallbackDuration: '5–180s',
    fallbackPrimaryModelId: 'aura',
    fallbackModelCount: 5,
  },
  {
    slug: 'gpt-image',
    kind: 'image',
    vendor: 'openai',
    badge: 'GPT Image 2.6',
    titleZh: 'GPT Image 2.6 / 2.5 系列',
    titleEn: 'GPT Image 2.6 / 2.5 Series',
    taglineZh: '1K / 2K / 4K 统一 ¥0.20/张 · 精准图文商业设计',
    taglineEn: '1K / 2K / 4K Flat ¥0.20/img · Commercial Design',
    summaryZh: '覆盖 GPT Image 2.6 Flare/Sunburst、2.5 与 2 全系列，1K 至 4K 统一透明单价，擅长精准中英文海报排版、产品精修与多图一致性参考。',
    summaryEn: 'Includes GPT Image 2.6 Flare/Sunburst, 2.5 and 2 with flat 1K–4K pricing, excelling in typography, packaging and commercial art direction.',
    workflowRoleZh: '为视频工坊与漫剧流程提供高精度首帧、分镜设定图与电商主视觉。',
    workflowRoleEn: 'Produces crisp storyboards, hero keyframes, and typography-ready commercial stills.',
    highlightsZh: ['1K / 2K / 4K 统一按张计费，无分辨率溢价', '极强指令遵循与海报文字渲染精度', '直连生图工坊、无限画布与多图参考'],
    highlightsEn: ['Flat per-image rate across 1K, 2K and 4K', 'Superior prompt fidelity and in-image typography', 'Integrated into Image Studio & Infinite Canvas'],
    studioRoute: '/image-studio',
    studioLabelZh: '在生图工坊试用',
    studioLabelEn: 'Open Image Studio',
    poster: SERIES_MEDIA.gptImageVisual,
    accent: '#10b981',
    featuredOnHome: true,
    fallbackStartingPriceZh: '¥0.20 / 张',
    fallbackStartingPriceEn: '¥0.20 / image',
    fallbackResolutions: ['1K', '2K', '4K'],
    fallbackPrimaryModelId: 'gpt-image-2.6-flare',
    fallbackModelCount: 6,
  },
  {
    slug: 'gemini-image',
    kind: 'image',
    vendor: 'google',
    badge: 'Gemini Image',
    titleZh: 'Gemini 3 Pro & Flash 生图',
    titleEn: 'Gemini 3 Pro & Flash Image',
    taglineZh: '10 种宽银幕比例至 21:9 · 低至 ¥0.10/张',
    taglineEn: '10 Aspect Ratios up to 21:9 · From ¥0.10/img',
    summaryZh: '完整收录 Gemini 3 Pro Image、3.1 Flash/Lite 与 2.5 Flash Image，支持从 1:1 到 21:9 电影宽画幅及 1K/2K/4K 细腻光影输出。',
    summaryEn: 'Full Gemini 3 Pro, 3.1 Flash/Lite and 2.5 Flash image suite with 10 aspect ratios up to 21:9 cinema widescreen and 1K–4K output.',
    workflowRoleZh: '电影感宽画幅分镜、角色三视图定妆与超低成本批量视觉探索首选。',
    workflowRoleEn: 'Ideal for 21:9 cinema frames, character sheets, and high-volume ideation.',
    highlightsZh: ['原生支持 16:9 / 21:9 / 9:16 等 10 种画幅', '1K / 2K / 4K 分辨率阶梯明码实付', '极速低价档低至 ¥0.10 / 张'],
    highlightsEn: ['10 native aspect ratios including 21:9 cinema', 'Clear 1K / 2K / 4K resolution tier pricing', 'Ultra-fast Lite tier from ¥0.10 / image'],
    studioRoute: '/image-studio',
    studioLabelZh: '在生图工坊试用',
    studioLabelEn: 'Open Image Studio',
    poster: SERIES_MEDIA.modelImageVisual,
    accent: '#3b82f6',
    featuredOnHome: true,
    fallbackStartingPriceZh: '¥0.10 / 张起',
    fallbackStartingPriceEn: 'From ¥0.10 / img',
    fallbackResolutions: ['1K', '2K', '4K'],
    fallbackPrimaryModelId: 'gemini-3.1-flash-image',
    fallbackModelCount: 7,
  },
  {
    slug: 'seedream-wan-image',
    kind: 'image',
    vendor: 'bytedance',
    badge: 'Seedream · Wan · Hunyuan',
    titleZh: 'Seedream 5.5 & 国产专业生图',
    titleEn: 'Seedream 5.5 & Regional Image',
    taglineZh: '东方美学与质感人像 · 低至 ¥0.10/张',
    taglineEn: 'Editorial Portrait & Aesthetic Suite · From ¥0.10',
    summaryZh: '聚合即梦 Seedream 5.5、通义万相 2.7/Pro、腾讯混元生图与 Muse Image，深谙中文语境、国风漫剧画风与高真实度东方人像摄影。',
    summaryEn: 'Unifies Seedream 5.5, Wan 2.7/Pro, Hunyuan Alpha and Muse Image for nuanced Chinese prompts, anime art and studio portraiture.',
    workflowRoleZh: '漫剧国风美术风格锚定、东方人像底图生成与多引擎风格混搭。',
    workflowRoleEn: 'Anchors anime styling, character portraits, and multilingual visual concepts.',
    highlightsZh: ['Seedream 5.5 1K/2K 细腻皮肤与光影表现', '万相 2.7 / 混元 / Muse 多档弹性选型', '中文提示词原生理解无需翻译折损'],
    highlightsEn: ['Seedream 5.5 1K/2K studio lighting & textures', 'Wan 2.7, Hunyuan & Muse multi-tier options', 'Native Chinese aesthetic prompt comprehension'],
    studioRoute: '/image-studio',
    studioLabelZh: '在生图工坊试用',
    studioLabelEn: 'Open Image Studio',
    poster: SERIES_MEDIA.sceneImageVisual,
    video: SERIES_MEDIA.sceneImageMp4,
    accent: '#f59e0b',
    featuredOnHome: false,
    fallbackStartingPriceZh: '¥0.10 / 张起',
    fallbackStartingPriceEn: 'From ¥0.10 / img',
    fallbackResolutions: ['1K', '2K'],
    fallbackPrimaryModelId: 'doubao-seedream-5-5',
    fallbackModelCount: 5,
  },
  {
    slug: 'openai-gpt',
    kind: 'chat',
    vendor: 'openai',
    badge: 'OpenAI GPT',
    titleZh: 'OpenAI GPT 全系列',
    titleEn: 'OpenAI GPT Series',
    taglineZh: '0.3× 按量直连 · GPT-6.3 / 6 Astra / 5.6 全覆盖',
    taglineEn: '0.3× Pay-As-You-Go · GPT-6.3 / 6 / 5.6 Suite',
    summaryZh: '一站式覆盖 GPT-6.3 Astra、GPT-6 Astra/Sol/Luna 到 GPT-5.6 全系列 11 款对话与推理模型，标准 OpenAI 协议兼容，按量 0.3× 透明扣费。',
    summaryEn: 'Complete 11-model OpenAI lineup from GPT-6.3 Astra to GPT-6 Luna & GPT-5.6 over standard `/v1` API at transparent 0.3× rates.',
    workflowRoleZh: '驱动 AI 导演分镜拆解、爆款脚本改写、CLI 自动化编排与日常代码开发。',
    workflowRoleEn: 'Powers AI Director scripting, viral breakdown, CLI orchestration, and coding.',
    highlightsZh: ['按量实付低至 0.3×，输入/输出每百万 Token 明码可见', '全系 11 款旗舰与轻量档自由路由', '无缝接入 Codex、Cursor、OpenAI SDK 与 TTAPI CLI'],
    highlightsEn: ['Transparent 0.3× pay-as-you-go per-1M token pricing', '11 flagship and ultra-fast models in one key', 'Drop-in compatibility with OpenAI SDK & CLI'],
    studioRoute: '/playground',
    studioLabelZh: '在 Playground 试用',
    studioLabelEn: 'Open Playground',
    poster: SERIES_MEDIA.openaiGptVisual,
    accent: '#10b981',
    featuredOnHome: true,
    fallbackStartingPriceZh: '0.3× 按量',
    fallbackStartingPriceEn: '0.3× Pay-Go',
    fallbackResolutions: ['0.3× 按量', '11 款版本'],
    fallbackPrimaryModelId: 'gpt-6.3-astra',
    fallbackModelCount: 11,
  },
  {
    slug: 'anthropic-claude',
    kind: 'chat',
    vendor: 'anthropic',
    badge: 'Anthropic Claude',
    titleZh: 'Anthropic Claude 系列',
    titleEn: 'Anthropic Claude Series',
    taglineZh: 'Opus 5.6 & Sonnet 5.6 · 复杂工程与长剧主力',
    taglineEn: 'Opus 5.6 & Sonnet 5.6 · Coding & Narrative',
    summaryZh: '提供 Claude Opus 5.6 与 Sonnet 5.6 稳定直连通道，原生支持 Claude Messages 协议与 Prompt Cache 缓存读取，适配 Claude Code 与深度剧本创作。',
    summaryEn: 'Direct Claude Opus 5.6 and Sonnet 5.6 endpoints with native Messages API, prompt caching, and Claude Code readiness.',
    workflowRoleZh: '承担复杂多文件代码开发、长篇连续漫剧大纲与精细角色设定推演。',
    workflowRoleEn: 'Engineered for deep coding workflows and multi-episode narrative consistency.',
    highlightsZh: ['原生兼容 Anthropic Messages 协议与 Claude Code', '支持 Prompt Caching 大幅降低长上下文成本', '独立稳态企业通道池保障高可用'],
    highlightsEn: ['Native Anthropic Messages protocol & Claude Code ready', 'Prompt cache read discounts for long contexts', 'Dedicated high-stability enterprise routing'],
    studioRoute: '/playground',
    studioLabelZh: '在 Playground 试用',
    studioLabelEn: 'Open Playground',
    poster: SERIES_MEDIA.claudeVisual,
    accent: '#f59e0b',
    featuredOnHome: false,
    fallbackStartingPriceZh: '1.5× 旗舰池',
    fallbackStartingPriceEn: '1.5× MAX Pool',
    fallbackResolutions: ['Opus 5.6', 'Sonnet 5.6'],
    fallbackPrimaryModelId: 'claude-sonnet-5-6',
    fallbackModelCount: 2,
  },
  {
    slug: 'google-gemini',
    kind: 'chat',
    vendor: 'google',
    badge: 'Google Gemini',
    titleZh: 'Google Gemini 对话系列',
    titleEn: 'Google Gemini Chat Series',
    taglineZh: 'Gemini 3.1 Pro & 3.5 Flash · 原生视频理解与长窗',
    taglineEn: 'Gemini 3.1 Pro & 3.5 Flash · Native Multimodal',
    summaryZh: '原生多模态理解主力，轻松吞吐长视频、整部剧本与海量参考素材，是 TTAPI 爆款视频拆解与多模态理解的核心大脑。',
    summaryEn: 'Native multimodal reasoning built to inspect full videos, storyboards, and long scripts—powering TTAPI viral breakdown.',
    workflowRoleZh: '核心驱动“爆款视频逐镜拆解”、音视频画面分析与长篇分镜结构化提取。',
    workflowRoleEn: 'Core engine behind frame-by-frame viral video breakdown and multimodal extraction.',
    highlightsZh: ['原生理解视频、图像与超长上下文文档', '兼顾 Pro 深度推演与 Flash 极速响应', '支持 Gemini 原生协议与 OpenAI 兼容转发'],
    highlightsEn: ['Native video, image and ultra-long context ingestion', 'Balanced Pro reasoning and Flash speed', 'Native Gemini & OpenAI-compatible routing'],
    studioRoute: '/video-breakdown',
    studioLabelZh: '体验爆款拆解',
    studioLabelEn: 'Open Breakdown',
    poster: SERIES_MEDIA.geminiVisual,
    accent: '#3b82f6',
    featuredOnHome: false,
    fallbackStartingPriceZh: '按量实付',
    fallbackStartingPriceEn: 'Pay-As-You-Go',
    fallbackResolutions: ['3.1 Pro', '3.5 Flash'],
    fallbackPrimaryModelId: 'gemini-3.1-pro-preview',
    fallbackModelCount: 2,
  },
  {
    slug: 'deepseek',
    kind: 'chat',
    vendor: 'deepseek',
    badge: 'DeepSeek V4',
    titleZh: 'DeepSeek V4 系列',
    titleEn: 'DeepSeek V4 Series',
    taglineZh: '0.2× 超低倍率 · 百万 Token 低至 ¥0.20 起',
    taglineEn: '0.2× Ultra-Low Rate · From ¥0.20 / 1M Tokens',
    summaryZh: 'DeepSeek V4 Pro 与 V4.1 Flash 以全站 0.2× 超低按量倍率直连，兼具强逻辑推理与极高吞吐性价比，适合大批量漫剧台词、提示词扩展与自动化任务。',
    summaryEn: 'DeepSeek V4 Pro and V4.1 Flash at 0.2× rate—unbeatable throughput economics for batch script expansion and automation.',
    workflowRoleZh: '高并发自动化流水线、分镜提示词批量扩写与低成本 Agent 节点首选。',
    workflowRoleEn: 'High-concurrency automation, batch prompt expansion, and economical agent loops.',
    highlightsZh: ['0.2× 实付倍率，输入低至 ¥0.20 / 1M Tokens', 'Pro 深度推理 + Flash 极速批处理双档', '标准 `/v1/chat/completions` 一行切换'],
    highlightsEn: ['0.2× rate starting at ¥0.20 / 1M input tokens', 'Pro reasoning & Flash batch pair', 'Standard OpenAI-compatible endpoint'],
    studioRoute: '/playground',
    studioLabelZh: '在 Playground 试用',
    studioLabelEn: 'Open Playground',
    poster: SERIES_MEDIA.modelChatVisual,
    accent: '#6366f1',
    featuredOnHome: true,
    fallbackStartingPriceZh: '0.2× 超低倍率',
    fallbackStartingPriceEn: '0.2× Rate',
    fallbackResolutions: ['0.2× 按量', '¥0.20/1M起'],
    fallbackPrimaryModelId: 'deepseek-v4-pro',
    fallbackModelCount: 2,
  },
  {
    slug: 'cn-flagship-llm',
    kind: 'chat',
    vendor: 'zhipu',
    badge: 'GLM · Kimi · MiniMax',
    titleZh: 'GLM-5.4 · Kimi K3 · MiniMax M4',
    titleEn: 'GLM-5.4 · Kimi K3 · MiniMax M4',
    taglineZh: '统一 0.3× 倍率 · 中文叙事与长文全明星',
    taglineEn: 'Unified 0.3× Rate · Chinese Narrative Leaders',
    summaryZh: '汇集智谱 GLM-5.4/5.3、月之暗面 Kimi K3.1 Pro 与 MiniMax M4，统一 0.3× 按量倍率，在中文网文漫剧剧本、人物对白与角色扮演中表现卓越。',
    summaryEn: 'Brings together GLM-5.4, Kimi K3.1 Pro and MiniMax M4 at 0.3× for top-tier Chinese screenwriting, dialogue, and long-doc synthesis.',
    workflowRoleZh: '中文漫剧剧本创作、角色性格对白润色与多轮长文审校。',
    workflowRoleEn: 'Chinese comic-drama screenwriting, character voice, and narrative editing.',
    highlightsZh: ['三大国产旗舰平台统一 0.3× 透明按量', '覆盖 GLM-5.4、Kimi K3.1 Pro、MiniMax M4 等 8 款模型', '单 Key 随时热切换，免去多平台充值对账'],
    highlightsEn: ['Unified 0.3× pay-as-you-go across all three labs', '8 leading models accessible via one API key', 'Zero multi-vendor billing overhead'],
    studioRoute: '/playground',
    studioLabelZh: '在 Playground 试用',
    studioLabelEn: 'Open Playground',
    poster: SERIES_MEDIA.scenePlaygroundVisual,
    accent: '#06b6d4',
    featuredOnHome: false,
    fallbackStartingPriceZh: '0.3× 按量',
    fallbackStartingPriceEn: '0.3× Pay-Go',
    fallbackResolutions: ['0.3× 按量', '8 款版本'],
    fallbackPrimaryModelId: 'glm-5.4',
    fallbackModelCount: 8,
  },
  {
    slug: 'audio-suite',
    kind: 'audio',
    vendor: 'suno',
    badge: 'TTS · Clone · Suno V6.1',
    titleZh: '音色克隆 · TTS · Suno 配乐',
    titleEn: 'Voice Clone · TTS · Suno BGM',
    taglineZh: '克隆 ¥0.50/音色 · TTS ¥2/万字 · Suno ¥0.756/首',
    taglineEn: 'Clone ¥0.50 · TTS ¥2/10k · Suno ¥0.756/track',
    summaryZh: '全栈声音制作引擎：千问 Audio 3.1 / Gemini 3.8 / GPT-4o Mini 多引擎 TTS、¥0.50 高保真音色克隆，以及 Suno V6.1 原创影视级配乐与 6 套预设曲风。',
    summaryEn: 'Full-stack audio suite uniting multi-engine TTS, ¥0.50 custom voice cloning, and Suno V6.1 original soundtrack generation.',
    workflowRoleZh: '为漫剧角色赋予专属声线，为广告短片和数字人口播配齐人声旁白与版权无忧 BGM。',
    workflowRoleEn: 'Gives every comic character a signature voice and scores every film with Suno V6.1.',
    highlightsZh: ['高保真音色克隆仅 ¥0.50 / 个，支持多角色声线库', '多引擎 TTS 统一 ¥2.00 / 万字按字直算', 'Suno V6.1 完整原创配乐 ¥0.756 / 首直出'],
    highlightsEn: ['Custom voice cloning at ¥0.50 per voice', 'Multi-engine TTS at ¥2.00 per 10k chars', 'Suno V6.1 full tracks at ¥0.756 each'],
    studioRoute: '/video-studio',
    studioLabelZh: '进入声音与视频工坊',
    studioLabelEn: 'Open Audio & Video',
    poster: SERIES_MEDIA.sceneAudioVisual,
    accent: '#f43f5e',
    featuredOnHome: true,
    fallbackStartingPriceZh: '¥0.50 / 音色起',
    fallbackStartingPriceEn: 'From ¥0.50 / voice',
    fallbackResolutions: ['音色克隆', 'TTS', 'Suno V6.1'],
    fallbackPrimaryModelId: 'suno-v6.1',
    fallbackModelCount: 5,
  },
]

export function resolveSeriesSlugForVideoModel(model: Pick<PublicVideoModel, 'id' | 'vendor' | 'category'>): string {
  if (isDigitalHumanCatalogModel(model)) return 'digital-human'
  const id = (model.id || '').toLowerCase()
  const vendor = (model.vendor || '').toLowerCase()
  if (id.startsWith('seedance-2.6')) return 'seedance-2-6'
  if (id.startsWith('seedance-2.5') || id.startsWith('seedance-2.0') || id.startsWith('seedance')) return 'seedance-2-5'
  if (vendor === 'kling' || id.startsWith('kling')) return 'kling'
  if (vendor === 'qwen' || id.startsWith('wan/') || id.startsWith('happywan')) return 'wan-video'
  return 'minimax-muse-video'
}

export function resolveSeriesSlugForImageModel(model: Pick<PublicImageModel, 'id' | 'vendor'>): string {
  const id = (model.id || '').toLowerCase()
  const vendor = (model.vendor || '').toLowerCase()
  if (vendor === 'openai' || id.startsWith('gpt-image')) return 'gpt-image'
  if (vendor === 'google' || id.startsWith('gemini-')) return 'gemini-image'
  return 'seedream-wan-image'
}

export function resolveSeriesSlugForChatModel(model: Pick<PublicChatModel, 'id' | 'vendor'>): string {
  const vendor = (model.vendor || '').toLowerCase()
  if (vendor === 'openai') return 'openai-gpt'
  if (vendor === 'anthropic') return 'anthropic-claude'
  if (vendor === 'google') return 'google-gemini'
  if (vendor === 'deepseek') return 'deepseek'
  return 'cn-flagship-llm'
}

export function resolveSeriesSlugForAudio(): string {
  return 'audio-suite'
}

function normalizeResolutionChip(raw: string): string {
  const clean = (raw || '').trim()
  if (/^\d+k$/i.test(clean)) return clean.toUpperCase()
  return clean
}

function resolutionSortRank(label: string): number {
  const lower = label.toLowerCase()
  if (lower.includes('原片') || lower.includes('lossless')) return 10
  const pMatch = lower.match(/^(\d+)p$/)
  if (pMatch) return Number(pMatch[1])
  const kMatch = lower.match(/^(\d+)k$/)
  if (kMatch) return Number(kMatch[1]) * 2000
  return 99999
}

function uniqueOrdered(list: string[]): string[] {
  const out: string[] = []
  for (const item of list) {
    const clean = normalizeResolutionChip(item)
    if (clean && !out.includes(clean)) out.push(clean)
  }
  return out
}

function sortResolutions(list: string[]): string[] {
  return [...uniqueOrdered(list)].sort((a, b) => resolutionSortRank(a) - resolutionSortRank(b))
}

function formatCompactMoney(amount: number, currency?: string): string {
  const rounded = amount >= 0.01 ? Math.round(amount * 100) / 100 : amount
  return formatCatalogMoney(rounded, currency)
}

function hydrateSingleSeries(
  tpl: ModelSeriesTemplate,
  catalog: PublicModelCatalog | null,
  isEn: boolean,
): HydratedModelSeries {
  const title = isEn ? tpl.titleEn : tpl.titleZh
  const tagline = isEn ? tpl.taglineEn : tpl.taglineZh
  const summary = isEn ? tpl.summaryEn : tpl.summaryZh
  const workflowRole = isEn ? tpl.workflowRoleEn : tpl.workflowRoleZh
  const highlights = isEn ? tpl.highlightsEn : tpl.highlightsZh
  const studioLabel = isEn ? tpl.studioLabelEn : tpl.studioLabelZh

  const chatModels =
    tpl.kind === 'chat' && catalog
      ? catalog.chat.models.filter((m) => resolveSeriesSlugForChatModel(m) === tpl.slug)
      : []
  const imageModels =
    tpl.kind === 'image' && catalog
      ? catalog.image.models.filter((m) => resolveSeriesSlugForImageModel(m) === tpl.slug)
      : []
  const videoModels =
    (tpl.kind === 'video' || tpl.kind === 'digital_human') && catalog
      ? catalog.video.models.filter((m) => resolveSeriesSlugForVideoModel(m) === tpl.slug)
      : []
  const ttsModels = tpl.kind === 'audio' && catalog ? catalog.tts.models : []
  const bgmModels = tpl.kind === 'audio' && catalog ? catalog.bgm.models : []
  const voiceClone = tpl.kind === 'audio' && catalog ? catalog.tts.voice_clone ?? null : null
  const bgmPresetCount = tpl.kind === 'audio' && catalog ? catalog.bgm.preset_count ?? 0 : 0

  const liveCount =
    chatModels.length + imageModels.length + videoModels.length + ttsModels.length + bgmModels.length
  const liveHydrated = Boolean(catalog && liveCount > 0)

  let startingPriceText = isEn ? tpl.fallbackStartingPriceEn : tpl.fallbackStartingPriceZh
  let resolutionChips = [...tpl.fallbackResolutions]
  let durationText: string | null = tpl.fallbackDuration ?? null
  let primaryModelId = tpl.fallbackPrimaryModelId

  if (liveHydrated) {
    if (tpl.kind === 'video' || tpl.kind === 'digital_human') {
      primaryModelId = videoModels[0]?.id || primaryModelId
      const rates: number[] = []
      const tierLabels: string[] = []
      let minSec = Infinity
      let maxSec = 0
      for (const m of videoModels) {
        if (m.min_seconds && m.min_seconds < minSec) minSec = m.min_seconds
        if (m.max_seconds && m.max_seconds > maxSec) maxSec = m.max_seconds
        for (const tier of m.tiers || []) {
          if (tier.label) tierLabels.push(tier.label)
          if (tier.price_per_second && tier.price_per_second > 0) rates.push(tier.price_per_second)
        }
      }
      if (rates.length > 0) {
        const minRate = Math.min(...rates)
        const formatted = formatCompactMoney(minRate, videoModels[0]?.currency || catalog?.currency)
        startingPriceText = isEn ? `From ${formatted} / s` : `${formatted} / s 起`
      }
      if (tierLabels.length > 0) {
        resolutionChips = sortResolutions(
          tpl.kind === 'digital_human' ? ['原片无损', '480p', '540p', '720p', '1080p'] : tierLabels,
        ).slice(0, 4)
      }
      if (Number.isFinite(minSec) && maxSec > 0) {
        durationText = `${minSec}–${maxSec}s`
      }
    } else if (tpl.kind === 'image') {
      primaryModelId = imageModels[0]?.id || primaryModelId
      const prices = imageModels
        .map((m) => m.min_price)
        .filter((v): v is number => typeof v === 'number' && v > 0)
      if (prices.length > 0) {
        const formatted = formatCompactMoney(Math.min(...prices), imageModels[0]?.currency || catalog?.currency)
        startingPriceText = isEn ? `From ${formatted} / img` : `${formatted} / 张起`
      }
      const tiers = sortResolutions(imageModels.flatMap((m) => (m.tiers || []).map((t) => t.label)))
      if (tiers.length > 0) resolutionChips = tiers.slice(0, 4)
    } else if (tpl.kind === 'chat') {
      primaryModelId = chatModels[0]?.id || primaryModelId
      const minRate = Math.min(...chatModels.map((m) => m.min_rate_multiplier).filter((r) => r > 0))
      if (Number.isFinite(minRate)) {
        startingPriceText = isEn
          ? `${formatRateMultiplier(minRate)}× Pay-Go`
          : `${formatRateMultiplier(minRate)}× 实付`
      }
      resolutionChips = [
        isEn ? `${chatModels.length} Models` : `${chatModels.length} 款模型`,
        ...chatModels.slice(0, 2).map((m) => m.label),
      ]
    } else if (tpl.kind === 'audio') {
      primaryModelId = bgmModels[0]?.id || ttsModels[0]?.id || primaryModelId
      if (voiceClone?.enabled && voiceClone.price_per_voice > 0) {
        const vc = formatCatalogMoney(voiceClone.price_per_voice, voiceClone.currency)
        startingPriceText = isEn ? `Clone ${vc} · TTS ¥2/10k` : `克隆 ${vc} · TTS ¥2/万字`
      }
      resolutionChips = [
        isEn ? `${ttsModels.length} TTS` : `${ttsModels.length} 款 TTS`,
        isEn ? 'Voice Clone' : '音色克隆',
        bgmModels[0]?.label || 'Suno V6.1',
      ]
    }
  }

  return {
    ...tpl,
    title,
    tagline,
    summary,
    workflowRole,
    highlights,
    studioLabel,
    modelCount: liveHydrated ? liveCount : tpl.fallbackModelCount,
    startingPriceText,
    resolutionChips,
    durationText,
    primaryModelId,
    liveHydrated,
    chatModels,
    imageModels,
    videoModels,
    ttsModels,
    bgmModels,
    voiceClone,
    bgmPresetCount,
  }
}

export function buildModelSeriesList(
  catalog: PublicModelCatalog | null,
  isEn: boolean,
): HydratedModelSeries[] {
  return MODEL_SERIES_TEMPLATES.map((tpl) => hydrateSingleSeries(tpl, catalog, isEn))
}

export function findModelSeriesBySlug(
  catalog: PublicModelCatalog | null,
  slug: string,
  isEn: boolean,
): HydratedModelSeries | null {
  const clean = (slug || '').trim().toLowerCase()
  const tpl = MODEL_SERIES_TEMPLATES.find((item) => item.slug === clean)
  if (!tpl) return null
  return hydrateSingleSeries(tpl, catalog, isEn)
}

export function buildSeriesCodeSnippets(
  series: HydratedModelSeries,
  selectedModelId: string,
  selectedResolution?: string,
  selectedSeconds?: number,
): { curl: string; cli: string } {
  const model = selectedModelId || series.primaryModelId
  const res = selectedResolution || '720p'
  const sec = selectedSeconds || 5

  if (series.kind === 'video') {
    return {
      curl: `curl https://ttapi.cloud/v1/videos/generations \\
  -H "Authorization: Bearer $TTAPI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "prompt": "Slow anamorphic dolly shot through twilight neon rain, volumetric golden rim light",
    "resolution": "${res}",
    "duration": ${sec}
  }'`,
      cli: `ttapi video generate \\
  --model ${model} \\
  --resolution ${res} \\
  --duration ${sec} \\
  --prompt "Slow anamorphic dolly shot through twilight neon rain" \\
  --out ./shot-01.mp4`,
    }
  }

  if (series.kind === 'digital_human') {
    return {
      curl: `curl https://ttapi.cloud/v1/videos/digital-human \\
  -H "Authorization: Bearer $TTAPI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "image_url": "https://cdn.example.com/presenter.png",
    "audio_url": "https://cdn.example.com/voiceover.mp3",
    "resolution": "${res}"
  }'`,
      cli: `ttapi digital-human render \\
  --model ${model} \\
  --portrait ./host.png \\
  --audio ./narration.mp3 \\
  --out ./presenter-master.mp4`,
    }
  }

  if (series.kind === 'image') {
    return {
      curl: `curl https://ttapi.cloud/v1/images/generations \\
  -H "Authorization: Bearer $TTAPI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "prompt": "Editorial luxury glass flacon on wet obsidian basalt, golden caustic light",
    "size": "${res}",
    "aspect_ratio": "16:9"
  }'`,
      cli: `ttapi image generate \\
  --model ${model} \\
  --tier ${res} \\
  --ratio 16:9 \\
  --prompt "Editorial luxury glass flacon on wet obsidian basalt" \\
  --out ./keyframe-01.png`,
    }
  }

  if (series.kind === 'audio') {
    const isBgm = model.toLowerCase().includes('suno')
    if (isBgm) {
      return {
        curl: `curl https://ttapi.cloud/v1/audio/music \\
  -H "Authorization: Bearer $TTAPI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "prompt": "Cinematic minimalist piano and warm analog synth score for neo-noir anime trailer",
    "instrumental": true
  }'`,
        cli: `ttapi audio bgm \\
  --model ${model} \\
  --prompt "Cinematic minimalist piano and warm analog synth score" \\
  --out ./trailer-score.mp3`,
      }
    }
    return {
      curl: `curl https://ttapi.cloud/v1/audio/speech \\
  -H "Authorization: Bearer $TTAPI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "voice": "cloned_narrator_01",
    "input": "从剧本分镜到角色成片，一条指令打通全流程 AI 影视生产。"
  }' --output narration.mp3`,
      cli: `ttapi audio tts \\
  --model ${model} \\
  --voice cloned_narrator_01 \\
  --text "从剧本分镜到角色成片，一条指令打通全流程 AI 影视生产。" \\
  --out ./narration.mp3`,
    }
  }

  // Chat / LLM
  const isAnthropic = series.vendor === 'anthropic'
  if (isAnthropic) {
    return {
      curl: `curl https://ttapi.cloud/v1/messages \\
  -H "x-api-key: $TTAPI_KEY" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "max_tokens": 1024,
    "messages": [{"role": "user", "content": "拆解一段 15 秒电影感漫剧开场的 4 个分镜脚本"}]
  }'`,
      cli: `ttapi chat \\
  --model ${model} \\
  --prompt "拆解一段 15 秒电影感漫剧开场的 4 个分镜脚本"`,
    }
  }

  return {
    curl: `curl https://ttapi.cloud/v1/chat/completions \\
  -H "Authorization: Bearer $TTAPI_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "messages": [
      {"role": "system", "content": "You are a cinematic storyboard director."},
      {"role": "user", "content": "把这段商品卖点拆解成 5 个分镜，并给出 Seedance 运镜提示词"}
    ]
  }'`,
    cli: `ttapi chat \\
  --model ${model} \\
  --prompt "把这段商品卖点拆解成 5 个分镜，并给出 Seedance 运镜提示词"`,
  }
}
