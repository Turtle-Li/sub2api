import heroAmbientReel from '@/assets/home-showcase/hero-ambient-reel.mp4'
import heroAmbientPoster from '@/assets/home-showcase/hero-ambient-poster.webp'
import caseProductVideo from '@/assets/home-showcase/case-product.mp4'
import caseProductPoster from '@/assets/home-showcase/case-product-poster.webp'
import caseCinemaVideo from '@/assets/home-showcase/case-cinema.mp4'
import caseCinemaPoster from '@/assets/home-showcase/case-cinema-poster.webp'
import caseLuxuryVideo from '@/assets/home-showcase/case-luxury.mp4'
import caseLuxuryPoster from '@/assets/home-showcase/case-luxury-poster.webp'
import caseAutoVideo from '@/assets/home-showcase/case-auto.mp4'
import caseAutoPoster from '@/assets/home-showcase/case-auto-poster.webp'
import cliPipelineVisual from '@/assets/home-showcase/cli-pipeline.webp'
import cliSecurityVisual from '@/assets/home-showcase/cli-security.webp'
import teamStudioVisual from '@/assets/home-showcase/team-studio.webp'
import modelChatVisual from '@/assets/home-showcase/model-chat.webp'
import modelImageVisual from '@/assets/home-showcase/model-image.webp'
import modelVideoVisual from '@/assets/home-showcase/model-video.webp'
import modelAudioVisual from '@/assets/home-showcase/model-audio.webp'
import sceneAudioVisual from '@/assets/cli-showcase/scene-audio.webp'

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

/** Dedicated 14s multi-scene hero ambient showreel (decoupled from the 4 showcase cases below) */
export const HERO_AMBIENT_REEL = {
  poster: resolveHomeShowcaseAsset('home-showcase/hero-ambient-poster.webp', heroAmbientPoster),
  video: resolveHomeShowcaseAsset('home-showcase/hero-ambient-reel.mp4', heroAmbientReel),
}

/** Curated section visuals anchoring below-the-fold modules with cohesive cinema/industrial aesthetics */
export const HOME_SECTION_VISUALS = {
  cliPipeline: resolveHomeShowcaseAsset('home-showcase/cli-pipeline.webp', cliPipelineVisual),
  cliSecurity: resolveHomeShowcaseAsset('home-showcase/cli-security.webp', cliSecurityVisual),
  teamStudio: resolveHomeShowcaseAsset('home-showcase/team-studio.webp', teamStudioVisual),
}

export interface HeroShowcaseCase {
  id: HeroSceneId
  badge: string
  tabKey: string
  titleKey: string
  subtitleKey: string
  promptKey: string
  ctaKey: string
  targetRoute: string
  poster: string
  video: string
  cliSnippet?: string
}

export const HERO_SHOWCASE_CASES: HeroShowcaseCase[] = [
  {
    id: 'product',
    badge: 'Seedance 2.6 · Video Studio',
    tabKey: 'home.ttai.scenes.video.tab',
    titleKey: 'home.ttai.hero.caseProductTitle',
    subtitleKey: 'home.ttai.hero.caseProductSub',
    promptKey: 'home.ttai.scenes.video.prompt',
    ctaKey: 'home.ttai.scenes.video.cta',
    targetRoute: '/video-studio',
    poster: resolveHomeShowcaseAsset('home-showcase/case-product-poster.webp', caseProductPoster),
    video: resolveHomeShowcaseAsset('home-showcase/case-product.mp4', caseProductVideo),
  },
  {
    id: 'cinema',
    badge: 'Infinite Canvas · AI Director',
    tabKey: 'home.ttai.scenes.canvas.tab',
    titleKey: 'home.ttai.hero.caseCinemaTitle',
    subtitleKey: 'home.ttai.hero.caseCinemaSub',
    promptKey: 'home.ttai.scenes.canvas.prompt',
    ctaKey: 'home.ttai.scenes.canvas.cta',
    targetRoute: '/creative-canvas',
    poster: resolveHomeShowcaseAsset('home-showcase/case-cinema-poster.webp', caseCinemaPoster),
    video: resolveHomeShowcaseAsset('home-showcase/case-cinema.mp4', caseCinemaVideo),
  },
  {
    id: 'luxury',
    badge: 'GPT Image 2.6 · Image Studio',
    tabKey: 'home.ttai.scenes.image.tab',
    titleKey: 'home.ttai.hero.caseLuxuryTitle',
    subtitleKey: 'home.ttai.hero.caseLuxurySub',
    promptKey: 'home.ttai.scenes.image.prompt',
    ctaKey: 'home.ttai.scenes.image.cta',
    targetRoute: '/image-studio',
    poster: resolveHomeShowcaseAsset('home-showcase/case-luxury-poster.webp', caseLuxuryPoster),
    video: resolveHomeShowcaseAsset('home-showcase/case-luxury.mp4', caseLuxuryVideo),
  },
  {
    id: 'auto',
    badge: 'TTAPI CLI · Batch Pipeline',
    tabKey: 'home.ttai.scenes.cli.tab',
    titleKey: 'home.ttai.hero.caseAutoTitle',
    subtitleKey: 'home.ttai.hero.caseAutoSub',
    promptKey: 'home.ttai.scenes.cli.prompt',
    ctaKey: 'home.ttai.scenes.cli.cta',
    targetRoute: '/settings/cli',
    poster: resolveHomeShowcaseAsset('home-showcase/case-auto-poster.webp', caseAutoPoster),
    video: resolveHomeShowcaseAsset('home-showcase/case-auto.mp4', caseAutoVideo),
    cliSnippet: 'ttapi director run --storyboard ./coupe-ad.md --model seedance-2.5 --export ./final.mp4',
  },
]

export interface ModelCategoryItem {
  id: 'chat' | 'image' | 'video' | 'digitalHuman' | 'audio'
  catalogTab: 'chat' | 'image' | 'video' | 'digital_human' | 'tts'
  titleKey: string
  descKey: string
  image: string
  models: string[]
}

export const MODEL_MATRIX_CATEGORIES: ModelCategoryItem[] = [
  {
    id: 'chat',
    catalogTab: 'chat',
    titleKey: 'home.ttai.models.chat.title',
    descKey: 'home.ttai.models.chat.desc',
    image: resolveHomeShowcaseAsset('home-showcase/model-chat.webp', modelChatVisual),
    models: ['Claude', 'GPT / Codex', 'Gemini', 'Antigravity'],
  },
  {
    id: 'image',
    catalogTab: 'image',
    titleKey: 'home.ttai.models.image.title',
    descKey: 'home.ttai.models.image.desc',
    image: resolveHomeShowcaseAsset('home-showcase/model-image.webp', modelImageVisual),
    models: ['GPT Image 2.6', 'Gemini Image', 'Seedream', 'Wanx'],
  },
  {
    id: 'video',
    catalogTab: 'video',
    titleKey: 'home.ttai.models.video.title',
    descKey: 'home.ttai.models.video.desc',
    image: resolveHomeShowcaseAsset('home-showcase/model-video.webp', modelVideoVisual),
    models: ['Seedance 2.6', 'Kling 4.5', 'MiniMax H3', 'Muse Video 2'],
  },
  {
    id: 'digitalHuman',
    catalogTab: 'digital_human',
    titleKey: 'home.ttai.models.digitalHuman.title',
    descKey: 'home.ttai.models.digitalHuman.desc',
    image: resolveHomeShowcaseAsset('cli-showcase/scene-audio.webp', sceneAudioVisual),
    models: ['InfiniteTalk Fast', 'InfiniteTalk Pro', 'LatentSync Lite', '5–180s'],
  },
  {
    id: 'audio',
    catalogTab: 'tts',
    titleKey: 'home.ttai.models.audio.title',
    descKey: 'home.ttai.models.audio.desc',
    image: resolveHomeShowcaseAsset('home-showcase/model-audio.webp', modelAudioVisual),
    models: ['Qwen 3.1 TTS', 'Gemini TTS', 'Voice Clone', 'Suno BGM'],
  },
]
