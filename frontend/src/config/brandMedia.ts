/**
 * Centralized brand media URLs with optional CDN base override.
 *
 * Local preview serves files directly from `public/brand-media` and `public/cli-showcase`.
 * For production CDN offloading, upload those directories to your CDN/COS/R2 bucket and set:
 *   VITE_MEDIA_CDN_BASE=https://cdn.example.com/turtleroute
 */

const rawCdnBase = (import.meta.env.VITE_MEDIA_CDN_BASE as string | undefined)?.trim() || ''
const normalizedCdnBase = rawCdnBase.replace(/\/+$/, '')

export function resolveBrandMediaUrl(relativePath: string): string {
  const cleanPath = relativePath.replace(/^\/+/, '')
  return normalizedCdnBase ? `${normalizedCdnBase}/${cleanPath}` : `/${cleanPath}`
}

export const BRAND_MEDIA = {
  brandMark: resolveBrandMediaUrl('brand-media/brand-mark.svg'),
  authAmbientVideo: resolveBrandMediaUrl('brand-media/auth-ambient.mp4'),
  authAmbientPoster: resolveBrandMediaUrl('brand-media/auth-ambient-poster.webp'),
  dashboardHeroBackdrop: resolveBrandMediaUrl('brand-media/dashboard-hero-bg.webp'),
  sceneImage: resolveBrandMediaUrl('cli-showcase/scene-image.webp'),
  sceneVideo: resolveBrandMediaUrl('cli-showcase/scene-video.webp'),
  sceneCanvas: resolveBrandMediaUrl('cli-showcase/scene-canvas.webp'),
  sceneAudio: resolveBrandMediaUrl('cli-showcase/scene-audio.webp'),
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
 * Any slide can be upgraded to a real AI-generated MP4 loop by adding `video` on CDN.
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
    type: 'image',
    poster: BRAND_MEDIA.sceneImage,
    labelZh: '图像创作',
    labelEn: 'Image Studio',
    captionZh: '多模型画廊生成、连续改图与高清超分',
    captionEn: 'Multi-model gallery generation, iterative edits & upscale',
    models: ['Seedream', 'Image 2.5', 'Wanx'],
  },
  {
    id: 'video',
    type: 'image',
    poster: BRAND_MEDIA.sceneVideo,
    labelZh: '视频生成',
    labelEn: 'Video Studio',
    captionZh: '文生与首尾帧图生视频，会话级镜头管理',
    captionEn: 'Text & frame-to-video with session storyboard control',
    models: ['Seedance', 'Wanx Video', 'H3'],
  },
  {
    id: 'canvas',
    type: 'image',
    poster: BRAND_MEDIA.sceneCanvas,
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
