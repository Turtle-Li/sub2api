/**
 * Centralized brand media URLs with Vite content-hashed asset imports by default
 * and optional external CDN base override.
 *
 * Bundling through `src/assets/` emits `/assets/<name>-<hash>.<ext>` (and inlines
 * tiny SVGs), automatically hitting the backend/Caddy/Cloudflare 1-year immutable
 * cache without manual cache purges. To offload to a separate bucket, set:
 *   VITE_MEDIA_CDN_BASE=https://cdn.example.com/turtleroute
 */

import brandMarkAsset from '@/assets/brand-media/brand-mark.svg'
import authAmbientVideoAsset from '@/assets/brand-media/auth-ambient.mp4'
import authAmbientPosterAsset from '@/assets/brand-media/auth-ambient-poster.webp'
import dashboardHeroBackdropAsset from '@/assets/brand-media/dashboard-hero-bg.webp'
import sceneImageAsset from '@/assets/cli-showcase/scene-image.webp'
import sceneImageVideoAsset from '@/assets/cli-showcase/scene-image.mp4'
import sceneVideoAsset from '@/assets/cli-showcase/scene-video.webp'
import sceneVideoVideoAsset from '@/assets/cli-showcase/scene-video.mp4'
import sceneCanvasAsset from '@/assets/cli-showcase/scene-canvas.webp'
import sceneCanvasVideoAsset from '@/assets/cli-showcase/scene-canvas.mp4'
import sceneAudioAsset from '@/assets/cli-showcase/scene-audio.webp'
import scenePlaygroundAsset from '@/assets/cli-showcase/scene-playground.webp'

const rawCdnBase = (import.meta.env.VITE_MEDIA_CDN_BASE as string | undefined)?.trim() || ''
const normalizedCdnBase = rawCdnBase.replace(/\/+$/, '')

export function resolveBrandMediaUrl(relativePath: string, bundledAssetUrl?: string): string {
  const cleanPath = relativePath.replace(/^\/+/, '')
  if (normalizedCdnBase) {
    return `${normalizedCdnBase}/${cleanPath}`
  }
  return bundledAssetUrl || `/${cleanPath}`
}

export const BRAND_MEDIA = {
  brandMark: resolveBrandMediaUrl('brand-media/brand-mark.svg', brandMarkAsset),
  authAmbientVideo: resolveBrandMediaUrl('brand-media/auth-ambient.mp4', authAmbientVideoAsset),
  authAmbientPoster: resolveBrandMediaUrl('brand-media/auth-ambient-poster.webp', authAmbientPosterAsset),
  dashboardHeroBackdrop: resolveBrandMediaUrl('brand-media/dashboard-hero-bg.webp', dashboardHeroBackdropAsset),
  sceneImage: resolveBrandMediaUrl('cli-showcase/scene-image.webp', sceneImageAsset),
  sceneImageVideo: resolveBrandMediaUrl('cli-showcase/scene-image.mp4', sceneImageVideoAsset),
  sceneVideo: resolveBrandMediaUrl('cli-showcase/scene-video.webp', sceneVideoAsset),
  sceneVideoVideo: resolveBrandMediaUrl('cli-showcase/scene-video.mp4', sceneVideoVideoAsset),
  sceneCanvas: resolveBrandMediaUrl('cli-showcase/scene-canvas.webp', sceneCanvasAsset),
  sceneCanvasVideo: resolveBrandMediaUrl('cli-showcase/scene-canvas.mp4', sceneCanvasVideoAsset),
  sceneAudio: resolveBrandMediaUrl('cli-showcase/scene-audio.webp', sceneAudioAsset),
  scenePlayground: resolveBrandMediaUrl('cli-showcase/scene-playground.webp', scenePlaygroundAsset),
} as const

export interface AuthShowcaseSlide {
  id: 'all' | 'image' | 'video' | 'canvas'
  type: 'video' | 'image'
  poster: string
  video?: string
  labelZh: string
  labelEn: string
  captionZh: string
  captionEn: string
  models: string[]
}

/**
 * Jimeng-style cinematic crossfade showcase slides for AuthLayout.
 * All 4 slides run lightweight 720p H.264 loops on desktop with instant WebP poster fallbacks.
 */
export const AUTH_SHOWCASE_SLIDES: AuthShowcaseSlide[] = [
  {
    id: 'all',
    type: 'video',
    poster: BRAND_MEDIA.authAmbientPoster,
    video: BRAND_MEDIA.authAmbientVideo,
    labelZh: '全线模型',
    labelEn: 'All Models',
    captionZh: '对话编程与多模态能力统一路由',
    captionEn: 'Unified routing for coding, chat & multimodal AI',
    models: ['Claude', 'Codex', 'Gemini', 'Seedream'],
  },
  {
    id: 'image',
    type: 'video',
    poster: BRAND_MEDIA.sceneImage,
    video: BRAND_MEDIA.sceneImageVideo,
    labelZh: '图像创作',
    labelEn: 'Image Studio',
    captionZh: '多模型画廊生成、连续改图与高清超分',
    captionEn: 'Multi-model gallery generation, iterative edits & upscale',
    models: ['Seedream', 'Image 2.6', 'Wanx'],
  },
  {
    id: 'video',
    type: 'video',
    poster: BRAND_MEDIA.sceneVideo,
    video: BRAND_MEDIA.sceneVideoVideo,
    labelZh: '视频与数字人',
    labelEn: 'Video & Digital Human',
    captionZh: '文生、首尾帧视频与 5–180s 数字人口播对口型',
    captionEn: 'Text/frame video generation plus 5–180s digital human lip-sync',
    models: ['Seedance 2.6', 'Kling 4.5', 'Digital Human'],
  },
  {
    id: 'canvas',
    type: 'video',
    poster: BRAND_MEDIA.sceneCanvas,
    video: BRAND_MEDIA.sceneCanvasVideo,
    labelZh: '画布与直连',
    labelEn: 'Canvas & CLI',
    captionZh: '节点式创意画布，同时兼容 CLI、MCP 与标准 API',
    captionEn: 'Node workflow canvas plus native CLI, MCP & /v1 API',
    models: ['Canvas', 'POST /v1', 'CLI', 'MCP'],
  },
]

/**
 * Gate ambient background video playback to desktop viewports without reduced-motion
 * or data-saver constraints; mobile & constrained environments show lightweight WebP posters.
 */
export function shouldPlayAmbientVideo(): boolean {
  if (typeof window === 'undefined') return false
  if (window.innerWidth < 1024) return false
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return false
  const nav = navigator as Navigator & { connection?: { saveData?: boolean } }
  if (nav.connection?.saveData) return false
  return true
}
