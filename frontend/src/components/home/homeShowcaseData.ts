import heroAmbientReel from '@/assets/home-showcase/hero-ambient-reel.mp4'
import {
  FALLBACK_FLAGSHIPS,
  formatDigitalHumanTierLabel,
  type FlagshipModelSummary,
} from '@/features/model-catalog/flagships'

import heroAmbientPoster from '@/assets/home-showcase/hero-ambient-poster.webp'
import heroReelVideoMp4 from '@/assets/home-showcase/hero-reel-video.mp4'
import heroReelVideoPoster from '@/assets/home-showcase/hero-reel-video-poster.webp'
import heroReelComicMp4 from '@/assets/home-showcase/hero-reel-comic.mp4'
import heroReelComicPoster from '@/assets/home-showcase/hero-reel-comic-poster.webp'
import heroReelPresenterMp4 from '@/assets/home-showcase/hero-reel-presenter.mp4'
import heroReelPresenterPoster from '@/assets/home-showcase/hero-reel-presenter-poster.webp'
import heroReelCliMp4 from '@/assets/home-showcase/hero-reel-cli.mp4'
import heroReelCliPoster from '@/assets/home-showcase/hero-reel-cli-poster.webp'
import pipelineVideoMp4 from '@/assets/home-showcase/pipeline-video.mp4'
import pipelineVideoPoster from '@/assets/home-showcase/pipeline-video-poster.webp'
import pipelinePresenterMp4 from '@/assets/home-showcase/pipeline-presenter.mp4'
import pipelinePresenterPoster from '@/assets/home-showcase/pipeline-presenter-poster.webp'
import pipelineComicMp4 from '@/assets/home-showcase/pipeline-comic.mp4'
import pipelineComicPoster from '@/assets/home-showcase/pipeline-comic-poster.webp'
import ctaAmbientReelMp4 from '@/assets/home-showcase/cta-ambient-reel.mp4'
import ctaAmbientReelPoster from '@/assets/home-showcase/cta-ambient-reel-poster.webp'
import caseProductVideo from '@/assets/home-showcase/case-product.mp4'
import caseProductPoster from '@/assets/home-showcase/case-product-poster.webp'
import caseCinemaVideo from '@/assets/home-showcase/case-cinema.mp4'
import caseCinemaPoster from '@/assets/home-showcase/case-cinema-poster.webp'
import caseLuxuryVideo from '@/assets/home-showcase/case-luxury.mp4'
import caseLuxuryPoster from '@/assets/home-showcase/case-luxury-poster.webp'
import caseAutoVideo from '@/assets/home-showcase/case-auto.mp4'
import caseAutoPoster from '@/assets/home-showcase/case-auto-poster.webp'
import caseComicVideo from '@/assets/home-showcase/case-comic-drama.mp4'
import caseComicPoster from '@/assets/home-showcase/case-comic-drama-poster.webp'
import caseDigitalHumanVideo from '@/assets/home-showcase/case-digital-human.mp4'
import caseDigitalHumanPoster from '@/assets/home-showcase/case-digital-human-poster.webp'
import cliPipelineVisual from '@/assets/home-showcase/cli-pipeline.webp'
import cliSecurityVisual from '@/assets/home-showcase/cli-security.webp'
import teamStudioVisual from '@/assets/home-showcase/team-studio.webp'
import modelChatVisual from '@/assets/home-showcase/model-chat.webp'
import modelImageVisual from '@/assets/home-showcase/model-image.webp'
import modelVideoVisual from '@/assets/home-showcase/model-video.webp'
import modelAudioVisual from '@/assets/home-showcase/model-audio.webp'
import sceneCanvasVideo from '@/assets/cli-showcase/scene-canvas.mp4'
import sceneCanvasPoster from '@/assets/cli-showcase/scene-canvas.webp'
import sceneVideoMp4 from '@/assets/cli-showcase/scene-video.mp4'
import sceneVideoPoster from '@/assets/cli-showcase/scene-video.webp'
import sceneImageVideo from '@/assets/cli-showcase/scene-image.mp4'
import sceneImagePoster from '@/assets/cli-showcase/scene-image.webp'

export type HeroSceneId = 'product' | 'cinema' | 'luxury' | 'auto'

const showcaseCdnBase = (
  (import.meta.env.VITE_HOME_SHOWCASE_CDN_BASE as string | undefined) ||
  (import.meta.env.VITE_MEDIA_CDN_BASE as string | undefined) ||
  ''
)
  .trim()
  .replace(/\/+$/, '')

/**
 * Resolve Cloudflare R2 / CDN showcase media URL when configured; otherwise
 * serve the Vite-bundled local 720p/WebP showcase asset directly.
 */
export function resolveHomeShowcaseAsset(relativePath: string, bundledAsset: string): string {
  if (showcaseCdnBase) {
    return `${showcaseCdnBase}/${relativePath.replace(/^\/+/, '')}`
  }
  return bundledAsset
}

/** Dedicated multi-scene ambient reel (primary full-bleed cinema showreel) */
export const HERO_AMBIENT_REEL = {
  poster: resolveHomeShowcaseAsset('home-showcase/hero-ambient-poster.webp', heroAmbientPoster),
  video: resolveHomeShowcaseAsset('home-showcase/hero-ambient-reel.mp4', heroAmbientReel),
}

/** Dedicated closing CTA backdrop reel (distinct from ACT 1 hero ambient reel) */
export const FINAL_CTA_REEL = {
  poster: resolveHomeShowcaseAsset('home-showcase/cta-ambient-reel-poster.webp', ctaAmbientReelPoster),
  video: resolveHomeShowcaseAsset('home-showcase/cta-ambient-reel.mp4', ctaAmbientReelMp4),
}

export const HOME_SECTION_VISUALS = {
  cliPipeline: resolveHomeShowcaseAsset('home-showcase/cli-pipeline.webp', cliPipelineVisual),
  cliSecurity: resolveHomeShowcaseAsset('home-showcase/cli-security.webp', cliSecurityVisual),
  teamStudio: resolveHomeShowcaseAsset('home-showcase/team-studio.webp', teamStudioVisual),
}

export interface HeroShowcaseCase {
  id: HeroSceneId
  badge: string
  rateHintKey: string
  tabKey: string
  titleKey: string
  subtitleKey: string
  promptKey: string
  ctaKey: string
  targetRoute: string
  seriesSlug: string
  poster: string
  video: string
  cliSnippet?: string
}

/**
 * 4 Interactive Cinema Reels on Hero Filmstrip.
 * Preserves exact IDs ('product' | 'cinema' | 'luxury' | 'auto') for regression compatibility.
 */
export function resolveHeroShowcaseCases(
  flagships: FlagshipModelSummary,
  isEn = false,
): HeroShowcaseCase[] {
  return [
    {
      id: 'product',
      badge: `Showreel · ${flagships.seedance}`,
      rateHintKey: 'home.ttai.hero.rateVideo',
      tabKey: 'home.ttai.scenes.video.tab',
      titleKey: 'home.ttai.hero.caseProductTitle',
      subtitleKey: 'home.ttai.hero.caseProductSub',
      promptKey: 'home.ttai.scenes.video.prompt',
      ctaKey: 'home.ttai.scenes.video.cta',
      targetRoute: '/video-studio',
      seriesSlug: 'seedance-2-6',
      poster: resolveHomeShowcaseAsset('home-showcase/hero-reel-video-poster.webp', heroReelVideoPoster),
      video: resolveHomeShowcaseAsset('home-showcase/hero-reel-video.mp4', heroReelVideoMp4),
    },
    {
      id: 'cinema',
      badge: isEn ? 'AI Comic Drama · Auto Storyboard' : 'AI 漫剧 · 全自动分镜演进中',
      rateHintKey: 'home.ttai.hero.rateCanvas',
      tabKey: 'home.ttai.scenes.canvas.tab',
      titleKey: 'home.ttai.hero.caseCinemaTitle',
      subtitleKey: 'home.ttai.hero.caseCinemaSub',
      promptKey: 'home.ttai.scenes.canvas.prompt',
      ctaKey: 'home.ttai.scenes.canvas.cta',
      targetRoute: '/creative-canvas',
      seriesSlug: 'seedance-2-6',
      poster: resolveHomeShowcaseAsset('home-showcase/hero-reel-comic-poster.webp', heroReelComicPoster),
      video: resolveHomeShowcaseAsset('home-showcase/hero-reel-comic.mp4', heroReelComicMp4),
    },
    {
      id: 'luxury',
      badge: isEn
        ? `${formatDigitalHumanTierLabel(flagships.digitalHumanCount, true)} · Precision Lip-Sync`
        : `${formatDigitalHumanTierLabel(flagships.digitalHumanCount, false)} · 精准对口型`,
      rateHintKey: 'home.ttai.hero.rateImage',
      tabKey: 'home.ttai.scenes.image.tab',
      titleKey: 'home.ttai.hero.caseLuxuryTitle',
      subtitleKey: 'home.ttai.hero.caseLuxurySub',
      promptKey: 'home.ttai.scenes.image.prompt',
      ctaKey: 'home.ttai.scenes.image.cta',
      targetRoute: '/video-studio?mode=digital_human',
      seriesSlug: 'digital-human',
      poster: resolveHomeShowcaseAsset('home-showcase/hero-reel-presenter-poster.webp', heroReelPresenterPoster),
      video: resolveHomeShowcaseAsset('home-showcase/hero-reel-presenter.mp4', heroReelPresenterMp4),
    },
    {
      id: 'auto',
      badge: 'TTAPI CLI · Batch Pipeline',
      rateHintKey: 'home.ttai.hero.rateCli',
      tabKey: 'home.ttai.scenes.cli.tab',
      titleKey: 'home.ttai.hero.caseAutoTitle',
      subtitleKey: 'home.ttai.hero.caseAutoSub',
      promptKey: 'home.ttai.scenes.cli.prompt',
      ctaKey: 'home.ttai.scenes.cli.cta',
      targetRoute: '/settings/cli',
      seriesSlug: 'openai-gpt',
      poster: resolveHomeShowcaseAsset('home-showcase/hero-reel-cli-poster.webp', heroReelCliPoster),
      video: resolveHomeShowcaseAsset('home-showcase/hero-reel-cli.mp4', heroReelCliMp4),
      cliSnippet: `ttapi director run --storyboard ./episode-01.md --model ${flagships.seedanceCliId} --export ./final.mp4`,
    },
  ]
}

export const HERO_SHOWCASE_CASES: HeroShowcaseCase[] = resolveHeroShowcaseCases(FALLBACK_FLAGSHIPS, false)

export interface PipelineStageItem {
  id: string
  step: string
  status: 'live' | 'upcoming'
  shortTitleKey: string
  titleKey: string
  taglineKey: string
  flowChainKey: string
  ctaKey: string
  targetRoute: string
  poster: string
  video: string
  seriesLinks: Array<{ slug: string; label: string }>
}

/** End-to-End Connected AI Production Pipeline (Act 2) */
export function resolveHomePipelineStages(
  flagships: FlagshipModelSummary,
  isEn = false,
): PipelineStageItem[] {
  const kling = isEn ? flagships.klingEn : flagships.klingZh
  const wanVideo = isEn ? flagships.wanVideoEn : flagships.wanVideoZh
  const dhLabel = formatDigitalHumanTierLabel(flagships.digitalHumanCount, isEn)
  return [
    {
      id: 'breakdown',
      step: '01',
      status: 'live',
      shortTitleKey: 'home.ttai.pipeline.s1.short',
      titleKey: 'home.ttai.pipeline.s1.title',
      taglineKey: 'home.ttai.pipeline.s1.tagline',
      flowChainKey: 'home.ttai.pipeline.s1.chain',
      ctaKey: 'home.ttai.pipeline.s1.cta',
      targetRoute: '/video-breakdown',
      poster: resolveHomeShowcaseAsset('home-showcase/case-cinema-poster.webp', caseCinemaPoster),
      video: resolveHomeShowcaseAsset('home-showcase/case-cinema.mp4', caseCinemaVideo),
      seriesLinks: [
        { slug: 'google-gemini', label: flagships.geminiFull },
        { slug: 'openai-gpt', label: flagships.gptFull },
        { slug: 'deepseek', label: flagships.deepseek },
      ],
    },
    {
      id: 'canvas',
      step: '02',
      status: 'live',
      shortTitleKey: 'home.ttai.pipeline.s2.short',
      titleKey: 'home.ttai.pipeline.s2.title',
      taglineKey: 'home.ttai.pipeline.s2.tagline',
      flowChainKey: 'home.ttai.pipeline.s2.chain',
      ctaKey: 'home.ttai.pipeline.s2.cta',
      targetRoute: '/creative-canvas',
      poster: resolveHomeShowcaseAsset('cli-showcase/scene-canvas.webp', sceneCanvasPoster),
      video: resolveHomeShowcaseAsset('cli-showcase/scene-canvas.mp4', sceneCanvasVideo),
      seriesLinks: [
        { slug: 'gpt-image', label: flagships.gptImage },
        { slug: 'gemini-image', label: flagships.geminiImage },
        { slug: 'seedream-wan-image', label: flagships.seedream },
      ],
    },
    {
      id: 'video',
      step: '03',
      status: 'live',
      shortTitleKey: 'home.ttai.pipeline.s3.short',
      titleKey: 'home.ttai.pipeline.s3.title',
      taglineKey: 'home.ttai.pipeline.s3.tagline',
      flowChainKey: 'home.ttai.pipeline.s3.chain',
      ctaKey: 'home.ttai.pipeline.s3.cta',
      targetRoute: '/video-studio',
      poster: resolveHomeShowcaseAsset('home-showcase/pipeline-video-poster.webp', pipelineVideoPoster),
      video: resolveHomeShowcaseAsset('home-showcase/pipeline-video.mp4', pipelineVideoMp4),
      seriesLinks: [
        { slug: 'seedance-2-6', label: flagships.seedance },
        { slug: 'kling', label: kling },
        { slug: 'wan-video', label: wanVideo },
      ],
    },
    {
      id: 'presenter',
      step: '04',
      status: 'live',
      shortTitleKey: 'home.ttai.pipeline.s4.short',
      titleKey: 'home.ttai.pipeline.s4.title',
      taglineKey: 'home.ttai.pipeline.s4.tagline',
      flowChainKey: 'home.ttai.pipeline.s4.chain',
      ctaKey: 'home.ttai.pipeline.s4.cta',
      targetRoute: '/video-studio?mode=digital_human',
      poster: resolveHomeShowcaseAsset('home-showcase/pipeline-presenter-poster.webp', pipelinePresenterPoster),
      video: resolveHomeShowcaseAsset('home-showcase/pipeline-presenter.mp4', pipelinePresenterMp4),
      seriesLinks: [
        { slug: 'digital-human', label: dhLabel },
        { slug: 'audio-suite', label: isEn ? `Voice Clone · ${flagships.suno}` : `音色克隆 · ${flagships.suno}` },
      ],
    },
    {
      id: 'comic-drama',
      step: '05',
      status: 'upcoming',
      shortTitleKey: 'home.ttai.pipeline.s5.short',
      titleKey: 'home.ttai.pipeline.s5.title',
      taglineKey: 'home.ttai.pipeline.s5.tagline',
      flowChainKey: 'home.ttai.pipeline.s5.chain',
      ctaKey: 'home.ttai.pipeline.s5.cta',
      targetRoute: '/assets',
      poster: resolveHomeShowcaseAsset('home-showcase/pipeline-comic-poster.webp', pipelineComicPoster),
      video: resolveHomeShowcaseAsset('home-showcase/pipeline-comic.mp4', pipelineComicMp4),
      seriesLinks: [
        { slug: 'seedance-2-6', label: flagships.seedance },
        { slug: 'kling', label: kling },
        { slug: 'audio-suite', label: isEn ? `TTS & ${flagships.suno}` : `TTS & ${flagships.suno}` },
      ],
    },
  ]
}

export const HOME_PIPELINE_STAGES: PipelineStageItem[] = resolveHomePipelineStages(FALLBACK_FLAGSHIPS, false)

export interface FeaturedCaseStudy {
  id: string
  span: 'hero' | 'standard'
  status?: 'upcoming'
  categoryKey: string
  titleKey: string
  specLine: string
  poster: string
  video: string
  targetRoute: string
  pipelineModels: Array<{ slug: string; label: string }>
}

/**
 * Extensible Featured Case Studies Wall (Act 4).
 * Add new automated comic-drama, commercial, or music-video showcases by appending one entry here.
 */
export function resolveHomeFeaturedCases(
  flagships: FlagshipModelSummary,
  isEn = false,
): FeaturedCaseStudy[] {
  const kling = isEn ? flagships.klingEn : flagships.klingZh
  const wanVideo = isEn ? flagships.wanVideoEn : flagships.wanVideoZh
  return [
    {
      id: 'case-comic-swordsman',
      span: 'hero',
      status: 'upcoming',
      categoryKey: 'home.ttai.cases.comic.cat',
      titleKey: 'home.ttai.cases.comic.title',
      specLine: isEn ? '16:9 · 1080p · Automated Comic Drama' : '16:9 · 1080p · 全流程自动化漫剧演进中',
      poster: resolveHomeShowcaseAsset('home-showcase/case-comic-drama-poster.webp', caseComicPoster),
      video: resolveHomeShowcaseAsset('home-showcase/case-comic-drama.mp4', caseComicVideo),
      targetRoute: '/assets',
      pipelineModels: [
        { slug: 'deepseek', label: isEn ? `${flagships.deepseek} Script` : `${flagships.deepseek} 剧本` },
        { slug: 'seedream-wan-image', label: isEn ? 'Seedream Cast' : 'Seedream 角色定妆' },
        { slug: 'seedance-2-6', label: isEn ? `${flagships.seedance} Video` : `${flagships.seedance} 成片` },
        { slug: 'audio-suite', label: isEn ? `Voice Clone & ${flagships.suno}` : `音色克隆 & ${flagships.suno}` },
      ],
    },
    {
      id: 'case-digital-presenter',
      span: 'standard',
      categoryKey: 'home.ttai.cases.presenter.cat',
      titleKey: 'home.ttai.cases.presenter.title',
      specLine: isEn ? '1080p · 5–180s · Studio Lip-Sync' : '1080p · 5–180s · 棚拍级对口型',
      poster: resolveHomeShowcaseAsset('home-showcase/case-digital-human-poster.webp', caseDigitalHumanPoster),
      video: resolveHomeShowcaseAsset('home-showcase/case-digital-human.mp4', caseDigitalHumanVideo),
      targetRoute: '/video-studio?mode=digital_human',
      pipelineModels: [
        { slug: 'audio-suite', label: isEn ? 'Qwen Voice Clone' : 'Qwen 音色克隆' },
        { slug: 'digital-human', label: isEn ? 'Digital Human Aura / Nova' : '数字人 Aura / Nova' },
      ],
    },
    {
      id: 'case-hypercar-tvc',
      span: 'standard',
      categoryKey: 'home.ttai.cases.auto.cat',
      titleKey: 'home.ttai.cases.auto.title',
      specLine: isEn ? '4K · Salt-Flat Mirror Commercial' : '4K · 盐湖镜面商业片',
      poster: resolveHomeShowcaseAsset('home-showcase/case-auto-poster.webp', caseAutoPoster),
      video: resolveHomeShowcaseAsset('home-showcase/case-auto.mp4', caseAutoVideo),
      targetRoute: '/video-studio',
      pipelineModels: [
        { slug: 'gpt-image', label: flagships.gptImage },
        { slug: 'seedance-2-6', label: `${flagships.seedance} 4K` },
      ],
    },
    {
      id: 'case-amber-luxury',
      span: 'standard',
      categoryKey: 'home.ttai.cases.luxury.cat',
      titleKey: 'home.ttai.cases.luxury.title',
      specLine: isEn ? '2K–4K · Caustic Macro Optics' : '2K–4K · 焦散光学微距',
      poster: resolveHomeShowcaseAsset('home-showcase/case-luxury-poster.webp', caseLuxuryPoster),
      video: resolveHomeShowcaseAsset('home-showcase/case-luxury.mp4', caseLuxuryVideo),
      targetRoute: '/image-studio',
      pipelineModels: [
        { slug: 'gemini-image', label: isEn ? `${flagships.geminiImage} Image` : `${flagships.geminiImage} 生图` },
        { slug: 'kling', label: isEn ? `${kling} Motion` : `${kling} 动效` },
      ],
    },
    {
      id: 'case-coastal-film',
      span: 'standard',
      categoryKey: 'home.ttai.cases.arch.cat',
      titleKey: 'home.ttai.cases.arch.title',
      specLine: isEn ? '1080p · Native Audio & Score' : '1080p · 原生音画与配乐',
      poster: resolveHomeShowcaseAsset('cli-showcase/scene-video.webp', sceneVideoPoster),
      video: resolveHomeShowcaseAsset('cli-showcase/scene-video.mp4', sceneVideoMp4),
      targetRoute: '/creative-canvas',
      pipelineModels: [
        { slug: 'wan-video', label: wanVideo },
        { slug: 'audio-suite', label: isEn ? `${flagships.suno} Score` : `${flagships.suno} 配乐` },
      ],
    },
    {
      id: 'case-product-craft',
      span: 'standard',
      categoryKey: 'home.ttai.cases.product.cat',
      titleKey: 'home.ttai.cases.product.title',
      specLine: isEn ? '720p–1080p · E-Commerce Industrial Craft' : '720p–1080p · 电商工业质感',
      poster: resolveHomeShowcaseAsset('home-showcase/case-product-poster.webp', caseProductPoster),
      video: resolveHomeShowcaseAsset('home-showcase/case-product.mp4', caseProductVideo),
      targetRoute: '/video-studio',
      pipelineModels: [
        { slug: 'seedance-2-6', label: flagships.seedance },
        { slug: 'openai-gpt', label: isEn ? 'TTAPI CLI Batch' : 'TTAPI CLI 批量' },
      ],
    },
  ]
}

export const HOME_FEATURED_CASES: FeaturedCaseStudy[] = resolveHomeFeaturedCases(FALLBACK_FLAGSHIPS, false)

export const HOME_EXTRA_MEDIA = {
  sceneImagePoster: resolveHomeShowcaseAsset('cli-showcase/scene-image.webp', sceneImagePoster),
  sceneImageVideo: resolveHomeShowcaseAsset('cli-showcase/scene-image.mp4', sceneImageVideo),
}

export interface ModelCategoryItem {
  id: 'chat' | 'image' | 'video' | 'audio'
  titleKey: string
  descKey: string
  models: string[]
  image: string
  seriesSlug: string
}

export function resolveModelMatrixCategories(
  flagships: FlagshipModelSummary,
  isEn = false,
): ModelCategoryItem[] {
  return [
    {
      id: 'chat',
      titleKey: 'home.ttai.models.chat.title',
      descKey: 'home.ttai.models.chat.desc',
      models: [flagships.gpt, flagships.claude, flagships.gemini, flagships.deepseek, flagships.glm],
      image: resolveHomeShowcaseAsset('home-showcase/model-chat.webp', modelChatVisual),
      seriesSlug: 'openai-gpt',
    },
    {
      id: 'image',
      titleKey: 'home.ttai.models.image.title',
      descKey: 'home.ttai.models.image.desc',
      models: [
        flagships.gptImage,
        flagships.geminiImage,
        flagships.seedream,
        isEn ? flagships.wanImageEn : flagships.wanImageZh,
      ],
      image: resolveHomeShowcaseAsset('home-showcase/model-image.webp', modelImageVisual),
      seriesSlug: 'gpt-image',
    },
    {
      id: 'video',
      titleKey: 'home.ttai.models.video.title',
      descKey: 'home.ttai.models.video.desc',
      models: [
        flagships.seedance,
        isEn ? flagships.klingEn : flagships.klingZh,
        isEn ? flagships.wanVideoEn : flagships.wanVideoZh,
        flagships.minimaxVideo,
      ],
      image: resolveHomeShowcaseAsset('home-showcase/model-video.webp', modelVideoVisual),
      seriesSlug: 'seedance-2-6',
    },
    {
      id: 'audio',
      titleKey: 'home.ttai.models.audio.title',
      descKey: 'home.ttai.models.audio.desc',
      models: [
        formatDigitalHumanTierLabel(flagships.digitalHumanCount, isEn),
        isEn ? 'Voice Cloning' : '音色克隆',
        flagships.qwenTts,
        flagships.suno,
      ],
      image: resolveHomeShowcaseAsset('home-showcase/model-audio.webp', modelAudioVisual),
      seriesSlug: 'digital-human',
    },
  ]
}

export const MODEL_MATRIX_CATEGORIES: ModelCategoryItem[] = resolveModelMatrixCategories(FALLBACK_FLAGSHIPS, false)
