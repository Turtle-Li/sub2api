export type GenerationWaveMode = 'running' | 'queued' | 'loading'
export type GenerationWaveSurface = 'auto' | 'dark' | 'light'
export type GenerationWaveDensity = 'compact' | 'normal' | 'stage'
export type ResolvedWaveSurface = 'dark' | 'light'

export interface GenerationWaveOptions {
  mode?: GenerationWaveMode
  surface?: GenerationWaveSurface
  density?: GenerationWaveDensity
  seed?: string | number
}

interface PaletteSpec {
  readonly dots: readonly (readonly [number, number, number])[]
  readonly bgTop: string
  readonly bgMid: string
  readonly bgBot: string
  readonly glowA: string
  readonly glowB: string
  readonly glowC: string
  readonly softLight: boolean
}

const DARK_PALETTE: PaletteSpec = {
  dots: [
    [236, 76, 86],   // Coral Crimson
    [44, 212, 114],  // Emerald Green
    [88, 108, 252],  // Indigo Blue
    [244, 206, 72],  // Warm Gold Yellow
    [156, 98, 248],  // Luminous Violet
    [218, 198, 178], // Soft Warm Silver
  ],
  bgTop: '#17181c',
  bgMid: '#181a20',
  bgBot: '#212330',
  glowA: 'rgba(116, 102, 224, 0.28)',
  glowB: 'rgba(56, 178, 148, 0.16)',
  glowC: 'rgba(232, 112, 92, 0.14)',
  softLight: false,
}

const LIGHT_PALETTE: PaletteSpec = {
  dots: [
    [224, 62, 74],   // Vibrant Coral
    [16, 176, 104],  // Clear Emerald
    [58, 98, 240],   // Vivid Cobalt
    [232, 158, 16],  // Warm Amber
    [134, 72, 242],  // Radiant Violet
    [118, 132, 154], // Cool Mist Slate
  ],
  bgTop: '#f8fafc',
  bgMid: '#f3f6fb',
  bgBot: '#eaf0f8',
  glowA: 'rgba(99, 102, 241, 0.11)',
  glowB: 'rgba(20, 184, 166, 0.09)',
  glowC: 'rgba(244, 114, 182, 0.08)',
  softLight: true,
}

const MODE_CONFIG: Record<GenerationWaveMode, { speed: number; intensity: number }> = {
  running: { speed: 0.56, intensity: 0.96 },
  queued: { speed: 0.25, intensity: 0.72 },
  loading: { speed: 0.42, intensity: 0.7 },
}

const DENSITY_CONFIG: Record<GenerationWaveDensity, { step: number; minCols: number; maxCols: number; dotRatio: number }> = {
  compact: { step: 7.4, minCols: 28, maxCols: 44, dotRatio: 0.024 },
  normal: { step: 6.8, minCols: 34, maxCols: 54, dotRatio: 0.0205 },
  stage: { step: 6.4, minCols: 44, maxCols: 68, dotRatio: 0.0165 },
}

const TARGET_FRAME_INTERVAL_MS = 1000 / 30

export function hashWaveSeed(seed?: string | number): number {
  if (seed === undefined || seed === null || seed === '') return 0.85
  const text = String(seed)
  let h = 2166136261
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return ((h >>> 0) % 1000) / 1000 * Math.PI * 2
}

export function detectDocumentDarkMode(): boolean {
  if (typeof document === 'undefined') return false
  const root = document.documentElement
  if (root.classList.contains('dark')) return true
  if (root.getAttribute('data-theme') === 'dark') return true
  if (document.body?.classList.contains('dark')) return true
  return false
}

export function resolveWaveSurface(surface: GenerationWaveSurface = 'auto', isDocDark = detectDocumentDarkMode()): ResolvedWaveSurface {
  if (surface === 'dark' || surface === 'light') return surface
  return isDocDark ? 'dark' : 'light'
}

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  try {
    return window.matchMedia('(prefers-reduced-motion: reduce)').matches
  } catch {
    return false
  }
}

type SpriteSet = HTMLCanvasElement[]
const spriteCache: Partial<Record<ResolvedWaveSurface, SpriteSet>> = {}

function getSafe2dContext(canvas: HTMLCanvasElement, options?: CanvasRenderingContext2DSettings): CanvasRenderingContext2D | null {
  if (typeof canvas.getContext !== 'function') return null
  // Avoid triggering jsdom's unmocked "Not implemented: HTMLCanvasElement.prototype.getContext" stderr noise
  if (
    typeof navigator !== 'undefined' &&
    /jsdom/i.test(navigator.userAgent) &&
    !('mock' in canvas.getContext)
  ) {
    return null
  }
  try {
    return canvas.getContext('2d', options)
  } catch {
    return null
  }
}

function getSprites(surface: ResolvedWaveSurface): SpriteSet | null {
  if (spriteCache[surface]) return spriteCache[surface]!
  if (typeof document === 'undefined') return null
  const pal = surface === 'dark' ? DARK_PALETTE : LIGHT_PALETTE
  const size = 18
  const half = size / 2
  const set: SpriteSet = []
  for (const [r, g, b] of pal.dots) {
    const c = document.createElement('canvas')
    c.width = size
    c.height = size
    const g2 = getSafe2dContext(c)
    if (!g2) return null
    const grad = g2.createRadialGradient(half, half, 0.4, half, half, half)
    if (pal.softLight) {
      grad.addColorStop(0.0, `rgba(${r},${g},${b},0.96)`)
      grad.addColorStop(0.52, `rgba(${r},${g},${b},0.82)`)
      grad.addColorStop(0.84, `rgba(${r},${g},${b},0.22)`)
      grad.addColorStop(1.0, `rgba(${r},${g},${b},0)`)
    } else {
      const cr = Math.min(255, r + 34)
      const cg = Math.min(255, g + 34)
      const cb = Math.min(255, b + 34)
      grad.addColorStop(0.0, `rgba(${cr},${cg},${cb},1)`)
      grad.addColorStop(0.46, `rgba(${r},${g},${b},0.92)`)
      grad.addColorStop(0.78, `rgba(${r},${g},${b},0.32)`)
      grad.addColorStop(1.0, `rgba(${r},${g},${b},0)`)
    }
    g2.fillStyle = grad
    g2.fillRect(0, 0, size, size)
    set.push(c)
  }
  spriteCache[surface] = set
  return set
}

// Shared document-level dark mode subscriber
const themeListeners = new Set<(isDark: boolean) => void>()
let themeObserver: MutationObserver | null = null
let cachedDocDark = false

export function subscribeDocumentDarkMode(listener: (isDark: boolean) => void): () => void {
  if (themeListeners.size === 0) {
    cachedDocDark = detectDocumentDarkMode()
    if (typeof MutationObserver !== 'undefined' && typeof document !== 'undefined' && document.documentElement) {
      themeObserver = new MutationObserver(() => {
        const next = detectDocumentDarkMode()
        if (next === cachedDocDark) return
        cachedDocDark = next
        themeListeners.forEach(fn => fn(next))
      })
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['class', 'data-theme'],
      })
    }
  }
  themeListeners.add(listener)
  return () => {
    themeListeners.delete(listener)
    if (themeListeners.size === 0 && themeObserver) {
      themeObserver.disconnect()
      themeObserver = null
    }
  }
}

// Shared single-rAF scheduler across all active wave instances
const activeInstances = new Set<WaveInstance>()
let rafId: number | null = null
let lastTickMs = 0
let visibilityBound = false
let pageHidden = false

function onVisibilityChange() {
  pageHidden = typeof document !== 'undefined' && document.visibilityState === 'hidden'
  if (pageHidden) {
    stopScheduler()
  } else {
    ensureScheduler()
  }
}

function bindVisibilityListener() {
  if (visibilityBound || typeof document === 'undefined') return
  visibilityBound = true
  pageHidden = document.visibilityState === 'hidden'
  document.addEventListener('visibilitychange', onVisibilityChange)
}

function unbindVisibilityListener() {
  if (!visibilityBound || typeof document === 'undefined') return
  visibilityBound = false
  document.removeEventListener('visibilitychange', onVisibilityChange)
}

function stopScheduler() {
  if (rafId !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(rafId)
  }
  rafId = null
}

function tick(now: number) {
  rafId = null
  if (activeInstances.size === 0 || pageHidden) return
  if (now - lastTickMs >= TARGET_FRAME_INTERVAL_MS) {
    lastTickMs = now
    const timeSec = 1.6 + now * 0.001
    let anyAnimating = false
    activeInstances.forEach(instance => {
      if (instance.shouldAnimate()) {
        anyAnimating = true
        instance.renderFrame(timeSec)
      }
    })
    if (!anyAnimating) return
  }
  if (typeof requestAnimationFrame === 'function') {
    rafId = requestAnimationFrame(tick)
  }
}

function ensureScheduler() {
  if (rafId !== null || pageHidden || typeof requestAnimationFrame !== 'function') return
  let anyAnimating = false
  activeInstances.forEach(instance => {
    if (instance.shouldAnimate()) anyAnimating = true
  })
  if (!anyAnimating) return
  rafId = requestAnimationFrame(tick)
}

export interface GenerationWaveController {
  update(next: GenerationWaveOptions): void
  destroy(): void
}

class WaveInstance implements GenerationWaveController {
  private readonly canvas: HTMLCanvasElement
  private readonly ctx: CanvasRenderingContext2D | null
  private mode: GenerationWaveMode
  private surface: GenerationWaveSurface
  private density: GenerationWaveDensity
  private phaseOffset: number
  private resolvedSurface: ResolvedWaveSurface
  private width = 280
  private height = 180
  private dpr = 1
  private visible = true
  private reducedMotion = prefersReducedMotion()
  private destroyed = false
  private resizeObserver: ResizeObserver | null = null
  private intersectionObserver: IntersectionObserver | null = null
  private unsubscribeTheme: (() => void) | null = null
  private motionQuery: MediaQueryList | null = null
  private onMotionChange: ((event: MediaQueryListEvent) => void) | null = null

  constructor(canvas: HTMLCanvasElement, opts: GenerationWaveOptions = {}) {
    this.canvas = canvas
    this.ctx = getSafe2dContext(canvas, { alpha: false })
    this.mode = opts.mode ?? 'running'
    this.surface = opts.surface ?? 'auto'
    this.density = opts.density ?? 'normal'
    this.phaseOffset = hashWaveSeed(opts.seed)
    this.resolvedSurface = resolveWaveSurface(this.surface)

    this.syncSize()
    this.bindObservers()

    if (this.ctx) {
      activeInstances.add(this)
      bindVisibilityListener()
      this.renderFrame(1.6)
      ensureScheduler()
    }
  }

  private bindObservers() {
    if (typeof ResizeObserver !== 'undefined') {
      this.resizeObserver = new ResizeObserver(() => {
        if (this.destroyed) return
        if (this.syncSize()) {
          this.renderFrame(1.6 + (typeof performance !== 'undefined' ? performance.now() : 0) * 0.001)
        }
      })
      this.resizeObserver.observe(this.canvas)
    }

    if (typeof IntersectionObserver !== 'undefined') {
      this.intersectionObserver = new IntersectionObserver(
        entries => {
          if (this.destroyed) return
          const isVisible = entries.some(entry => entry.isIntersecting)
          this.visible = isVisible
          if (isVisible) {
            this.renderFrame(1.6 + (typeof performance !== 'undefined' ? performance.now() : 0) * 0.001)
            ensureScheduler()
          }
        },
        { rootMargin: '120px 0px', threshold: 0.01 },
      )
      this.intersectionObserver.observe(this.canvas)
    }

    this.unsubscribeTheme = subscribeDocumentDarkMode(isDark => {
      if (this.destroyed || this.surface !== 'auto') return
      const next = resolveWaveSurface('auto', isDark)
      if (next !== this.resolvedSurface) {
        this.resolvedSurface = next
        this.renderFrame(1.6 + (typeof performance !== 'undefined' ? performance.now() : 0) * 0.001)
      }
    })

    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      try {
        const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
        this.motionQuery = mq
        this.onMotionChange = event => {
          this.reducedMotion = event.matches
          if (!this.reducedMotion) ensureScheduler()
        }
        mq.addEventListener?.('change', this.onMotionChange)
      } catch {
        // Ignore environments without matchMedia event listeners
      }
    }
  }

  private syncSize(): boolean {
    const rect = this.canvas.getBoundingClientRect()
    const nextW = Math.max(96, Math.round(rect.width || this.canvas.clientWidth || 280))
    const nextH = Math.max(64, Math.round(rect.height || this.canvas.clientHeight || 180))
    const nextDpr = Math.min(typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1, 2)
    const pixelW = Math.round(nextW * nextDpr)
    const pixelH = Math.round(nextH * nextDpr)
    if (
      nextW === this.width &&
      nextH === this.height &&
      nextDpr === this.dpr &&
      this.canvas.width === pixelW &&
      this.canvas.height === pixelH
    ) {
      return false
    }
    this.width = nextW
    this.height = nextH
    this.dpr = nextDpr
    this.canvas.width = pixelW
    this.canvas.height = pixelH
    return true
  }

  shouldAnimate(): boolean {
    return !this.destroyed && Boolean(this.ctx) && this.visible && !this.reducedMotion
  }

  update(next: GenerationWaveOptions) {
    if (this.destroyed) return
    let dirty = false
    if (next.mode !== undefined && next.mode !== this.mode) {
      this.mode = next.mode
      dirty = true
    }
    if (next.surface !== undefined && next.surface !== this.surface) {
      this.surface = next.surface
      this.resolvedSurface = resolveWaveSurface(this.surface)
      dirty = true
    }
    if (next.density !== undefined && next.density !== this.density) {
      this.density = next.density
      dirty = true
    }
    if (next.seed !== undefined) {
      const nextPhase = hashWaveSeed(next.seed)
      if (nextPhase !== this.phaseOffset) {
        this.phaseOffset = nextPhase
        dirty = true
      }
    }
    if (dirty && this.ctx) {
      this.renderFrame(1.6 + (typeof performance !== 'undefined' ? performance.now() : 0) * 0.001)
      ensureScheduler()
    }
  }

  renderFrame(timeSec: number) {
    const ctx = this.ctx
    if (!ctx || this.destroyed) return
    const surface = this.resolvedSurface
    const sprites = getSprites(surface)
    if (!sprites) return

    const pal = surface === 'dark' ? DARK_PALETTE : LIGHT_PALETTE
    const modeCfg = MODE_CONFIG[this.mode]
    const densityCfg = DENSITY_CONFIG[this.density]
    const w = this.width
    const h = this.height
    const dpr = this.dpr
    const t = timeSec * modeCfg.speed + this.phaseOffset

    ctx.save()
    ctx.scale(dpr, dpr)

    // 1. Atmospheric surface backdrop
    const bgGrad = ctx.createLinearGradient(0, 0, w * 0.95, h)
    bgGrad.addColorStop(0, pal.bgTop)
    bgGrad.addColorStop(0.52, pal.bgMid)
    bgGrad.addColorStop(1, pal.bgBot)
    ctx.fillStyle = bgGrad
    ctx.fillRect(0, 0, w, h)

    // 2. Flowing silk ambient under-glow beneath the dots
    const gx1 = w * (0.68 + Math.sin(t * 0.5) * 0.06)
    const gy1 = h * (0.76 + Math.cos(t * 0.42) * 0.05)
    const g1 = ctx.createRadialGradient(gx1, gy1, w * 0.02, gx1, gy1, Math.max(w, h) * 0.65)
    g1.addColorStop(0, pal.glowA)
    g1.addColorStop(0.52, pal.glowB)
    g1.addColorStop(1, pal.softLight ? 'rgba(248, 250, 252, 0)' : 'rgba(18, 19, 24, 0)')
    ctx.fillStyle = g1
    ctx.fillRect(0, 0, w, h)

    const gx2 = w * (0.86 + Math.cos(t * 0.45) * 0.04)
    const gy2 = h * (0.42 + Math.sin(t * 0.38) * 0.06)
    const g2 = ctx.createRadialGradient(gx2, gy2, w * 0.02, gx2, gy2, Math.max(w, h) * 0.5)
    g2.addColorStop(0, pal.glowC)
    g2.addColorStop(1, pal.softLight ? 'rgba(248, 250, 252, 0)' : 'rgba(18, 19, 24, 0)')
    ctx.fillStyle = g2
    ctx.fillRect(0, 0, w, h)

    // 3. 3D tilted silk heightfield grid with diagonal sweep & soft RGBY subpixel dots
    const diagLen = Math.hypot(w, h)
    const gridCount = Math.round(
      Math.max(densityCfg.minCols, Math.min(densityCfg.maxCols, diagLen / densityCfg.step)),
    )
    const scaleGrid = diagLen * 0.98
    const cosA = Math.cos(-0.44) // ~ -25 deg diagonal flow
    const sinA = Math.sin(-0.44)
    const cx = w * 0.56
    const cy = h * 0.56
    const minDim = Math.min(w, h)
    const baseDot = Math.max(3.0, Math.min(8.2, minDim * densityCfg.dotRatio))
    const alphaScale = modeCfg.intensity * (pal.softLight ? 0.84 : 0.98)

    for (let j = 0; j < gridCount; j++) {
      const nv = (j / (gridCount - 1)) * 2 - 1
      for (let i = 0; i < gridCount; i++) {
        const nu = (i / (gridCount - 1)) * 2 - 1

        // 3D silk wave heightfield + lower-right S-fold crease
        const wave1 = Math.sin(nu * 3.1 - nv * 1.6 + t * 0.95)
        const wave2 = Math.cos(nu * 1.9 + nv * 3.8 - t * 0.72)
        const foldDist = Math.hypot(nu - 0.38, nv - 0.44)
        const fold = Math.sin(foldDist * 7.8 - t * 1.15) * Math.exp(-foldDist * 1.25)
        const z = wave1 * 0.42 + wave2 * 0.34 + fold * 0.56

        // Tangential curl produces natural wave compression & fold ribbons
        const du = Math.cos(nu * 2.8 - nv * 1.8 + t * 0.85) * 0.068 + (nu - 0.36) * fold * 0.075
        const dv = Math.sin(nu * 2.1 + nv * 3.1 - t * 0.7) * 0.065 + (nv - 0.42) * fold * 0.088

        const lx = (nu + du) * 0.5 * scaleGrid
        const ly = (nv + dv) * 0.5 * scaleGrid

        const rx = lx * cosA - ly * sinA
        const ry = lx * sinA + ly * cosA
        const persp = 1.0 / (1.0 - z * 0.14 - (ry / diagLen) * 0.18)

        const sx = cx + rx * persp
        const sy = cy + ry * persp

        if (sx < -10 || sx > w + 10 || sy < -10 || sy > h + 10) continue

        const su = sx / w
        const sv = sy / h

        // Curved diagonal reveal mask: upper-left serenely fades into the canvas base
        const arcBoundary = 0.72 - su * 0.62 - Math.sin(su * 2.6 + t * 0.45) * 0.08
        const revealRaw = (sv - arcBoundary + 0.35) / 0.53
        if (revealRaw <= 0.01) continue
        const rClamped = Math.min(1, revealRaw)
        const mask = rClamped * rClamped * (3 - 2 * rClamped)

        // Soft inner edge feathering
        const fx = Math.min(sx / (w * 0.085), (w - sx) / (w * 0.085), 1)
        const fy = Math.min(sy / (h * 0.085), (h - sy) / (h * 0.085), 1)
        const edgeFade = Math.max(0, Math.min(fx, fy))

        const crest = 0.48 + 0.52 * Math.max(0, Math.min(1, (z + 1.05) / 2.1))
        const shimmer = 0.88 + 0.12 * Math.sin(t * 2.1 + i * 1.45 + j * 1.95)
        const alpha = Math.min(1, mask * crest * edgeFade * shimmer * alphaScale)
        if (alpha < 0.025) continue

        // RGBY staggered subpixel weave with regional color harmony
        let colorIdx = ((i + (j % 2) * 2 + Math.floor(j / 2)) % 4 + 4) % 4
        if (colorIdx === 2 && su > 0.48 && sv > 0.52 && ((i + j) & 1) === 0) {
          colorIdx = 4
        }
        if (su < 0.36 && sv > 0.66 && colorIdx === 2) {
          colorIdx = 5
        }

        const dotSize = baseDot * (0.62 + 0.44 * mask) * (0.86 + 0.22 * persp)
        ctx.globalAlpha = alpha
        ctx.drawImage(
          sprites[colorIdx],
          sx - dotSize * 0.5,
          sy - dotSize * 0.5,
          dotSize,
          dotSize,
        )
      }
    }

    ctx.globalAlpha = 1
    ctx.restore()
  }

  destroy() {
    if (this.destroyed) return
    this.destroyed = true
    activeInstances.delete(this)
    if (activeInstances.size === 0) {
      stopScheduler()
      unbindVisibilityListener()
    }
    this.resizeObserver?.disconnect()
    this.resizeObserver = null
    this.intersectionObserver?.disconnect()
    this.intersectionObserver = null
    this.unsubscribeTheme?.()
    this.unsubscribeTheme = null
    if (this.motionQuery && this.onMotionChange) {
      this.motionQuery.removeEventListener?.('change', this.onMotionChange)
    }
    this.motionQuery = null
    this.onMotionChange = null
  }
}

export function mountGenerationWave(
  canvas: HTMLCanvasElement,
  options: GenerationWaveOptions = {},
): GenerationWaveController {
  return new WaveInstance(canvas, options)
}

export function __getActiveGenerationWaveCountForTest(): number {
  return activeInstances.size
}
