import { computed, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'

export interface MasonryBreakpoint {
  readonly minWidth: number
  readonly columns: number
}

export interface StableMasonryEntry<T> {
  readonly item: T
  readonly index: number
}

export interface AdaptiveMasonryPlacement<T> {
  readonly item: T
  readonly index: number
  readonly row: number
  readonly col: number
  readonly colSpan: number
  readonly x: number
  readonly y: number
  readonly width: number
  readonly height: number
  readonly rowJustified: boolean
  readonly isWide: boolean
  readonly isHero: boolean
  readonly isCompact: boolean
}

export interface AdaptiveMasonryLayout<T> {
  readonly columnCount: number
  readonly rowCount: number
  readonly gap: number
  readonly containerWidth: number
  readonly totalHeight: number
  readonly placements: AdaptiveMasonryPlacement<T>[]
}

export interface JustifiedRowMetrics {
  readonly targetRowHeight: number
  readonly minRowHeight: number
  readonly maxRowHeight: number
  readonly heroRowHeight: number
  readonly maxHeroRowHeight: number
  readonly minCardWidth: number
  readonly gap: number
}

const DEFAULT_BREAKPOINTS: readonly MasonryBreakpoint[] = [
  { minWidth: 1520, columns: 5 },
  { minWidth: 1180, columns: 4 },
  { minWidth: 768, columns: 3 },
  { minWidth: 0, columns: 2 },
]

/**
 * Parse a ratio string such as "16:9", "9:16", "4:3", "3:4", "1:1", "21:9".
 */
export function parseRatioDimensions(ratio?: string): { w: number; h: number } | null {
  if (!ratio) return null
  const m = /^\s*(\d+(?:\.\d+)?)\s*[:/x×]\s*(\d+(?:\.\d+)?)\s*$/i.exec(ratio)
  if (!m) return null
  const w = Number(m[1])
  const h = Number(m[2])
  if (!Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) return null
  return { w, h }
}

export function isLandscapeRatio(ratio?: string): boolean {
  const parsed = parseRatioDimensions(ratio)
  return Boolean(parsed && parsed.w > parsed.h * 1.05)
}

export function isWidescreenRatio(ratio?: string): boolean {
  const parsed = parseRatioDimensions(ratio)
  return Boolean(parsed && parsed.w >= parsed.h * 1.45)
}

/**
 * Resolve natural width/height aspect ratio for Justified Row Layout.
 * Clamped to [9/16, 21/9] so extreme malformed ratios never distort a row.
 */
export function ratioAspectValue(ratio?: string): number {
  switch (ratio) {
    case '21:9':
      return 21 / 9
    case '16:9':
      return 16 / 9
    case '4:3':
      return 4 / 3
    case '1:1':
      return 1
    case '3:4':
      return 3 / 4
    case '9:16':
      return 9 / 16
    default: {
      const parsed = parseRatioDimensions(ratio)
      if (parsed) {
        return Math.min(21 / 9, Math.max(9 / 16, parsed.w / parsed.h))
      }
      return 3 / 4
    }
  }
}

export function resolveJustifiedMetrics(containerWidth: number): JustifiedRowMetrics {
  if (containerWidth >= 1420) {
    return {
      targetRowHeight: 336,
      minRowHeight: 232,
      maxRowHeight: 458,
      heroRowHeight: 406,
      maxHeroRowHeight: 486,
      minCardWidth: 186,
      gap: 16,
    }
  }
  if (containerWidth >= 1120) {
    return {
      targetRowHeight: 306,
      minRowHeight: 214,
      maxRowHeight: 428,
      heroRowHeight: 368,
      maxHeroRowHeight: 456,
      minCardWidth: 174,
      gap: 15,
    }
  }
  if (containerWidth >= 740) {
    return {
      targetRowHeight: 262,
      minRowHeight: 186,
      maxRowHeight: 372,
      heroRowHeight: 312,
      maxHeroRowHeight: 396,
      minCardWidth: 156,
      gap: 14,
    }
  }
  return {
    targetRowHeight: 212,
    minRowHeight: 154,
    maxRowHeight: 320,
    heroRowHeight: 232,
    maxHeroRowHeight: 336,
    minCardWidth: 128,
    gap: 10,
  }
}

/**
 * Resolve deterministic relative height weight from a known media ratio string
 * (width = 1.0). Keeps masonry placement strictly stable without waiting for
 * image decode or DOM layout measurement.
 */
export function ratioHeightWeight(ratio?: string, compactPortrait = false): number {
  switch (ratio) {
    case '16:9':
      return 9 / 16
    case '21:9':
      return 9 / 21
    case '4:3':
      return 3 / 4
    case '1:1':
      return 1
    case '3:4':
      return 4 / 3
    case '9:16':
      return compactPortrait ? 4 / 3 : 16 / 9
    default: {
      const parsed = parseRatioDimensions(ratio)
      if (parsed) {
        const raw = parsed.h / parsed.w
        return Math.min(16 / 9, Math.max(9 / 21, raw))
      }
      return 4 / 3
    }
  }
}

export function resolveColumnCount(
  viewportWidth: number,
  breakpoints: readonly MasonryBreakpoint[] = DEFAULT_BREAKPOINTS,
): number {
  for (const bp of breakpoints) {
    if (viewportWidth >= bp.minWidth) {
      return Math.max(1, bp.columns)
    }
  }
  return 2
}

export function resolveMasonryGap(width: number): number {
  if (width >= 1120) return 18
  if (width >= 720) return 16
  return 14
}

/**
 * Pure deterministic shortest-column distributor.
 * Appending more items to the end of `items` NEVER alters the column assignment
 * or vertical order of any previously placed item, eliminating multi-column reshuffling.
 */
export function distributeShortestColumns<T>(
  items: readonly T[],
  columnCount: number,
  getWeight: (item: T, index: number) => number,
  gapWeight = 0.08,
): StableMasonryEntry<T>[][] {
  const cols = Math.max(1, Math.floor(columnCount))
  const buckets: StableMasonryEntry<T>[][] = Array.from({ length: cols }, () => [])
  const heights = new Array<number>(cols).fill(0)

  for (let index = 0; index < items.length; index += 1) {
    const item = items[index]
    let targetCol = 0
    for (let c = 1; c < cols; c += 1) {
      if (heights[c] < heights[targetCol]) {
        targetCol = c
      }
    }
    buckets[targetCol].push({ item, index })
    heights[targetCol] += Math.max(0.35, getWeight(item, index)) + gapWeight
  }

  return buckets
}

/**
 * Zero-gap Justified Row Layout (Google Photos / Flickr / Midjourney style).
 *
 * Guarantees:
 * 1. ZERO inter-column holes or black gaps: every sealed row fills 100% of
 *    `containerWidth` edge-to-edge with uniform row height and exact natural
 *    aspect ratios for every card (16:9 landscape naturally commands ~3.16x the
 *    width of a 9:16 portrait card in the same row).
 * 2. Hero showcase emphasis: the leading flagship widescreen card on desktop
 *    elevates its row target height so high-quality widescreen video gets an
 *    editorial cinema plate (~700-850px wide) without leaving any gap below it.
 * 3. Streaming zero-reshuffle pagination: each sealed row depends ONLY on its
 *    own prefix items, so appending a new page NEVER shifts any already-sealed
 *    row (0px drift), while any incomplete trailing row seamlessly merges with
 *    the new page so even pagination seams stay gap-free.
 */
export function computeJustifiedGalleryLayout<T>(
  items: readonly T[],
  options: {
    containerWidth: number
    getRatio: (item: T, index: number) => string | undefined
    isHeroCandidate?: (item: T, index: number) => boolean
    metrics?: Partial<JustifiedRowMetrics>
  },
): AdaptiveMasonryLayout<T> {
  const safeWidth = Math.max(280, Math.floor(options.containerWidth))
  const baseMetrics = resolveJustifiedMetrics(safeWidth)
  const metrics: JustifiedRowMetrics = {
    ...baseMetrics,
    ...options.metrics,
  }
  const gap = Math.max(0, metrics.gap)
  const placements: AdaptiveMasonryPlacement<T>[] = []

  if (!items.length) {
    return {
      columnCount: resolveColumnCount(safeWidth),
      rowCount: 0,
      gap,
      containerWidth: safeWidth,
      totalHeight: 0,
      placements,
    }
  }

  const aspects = items.map((item, idx) => ratioAspectValue(options.getRatio(item, idx)))
  const baseUnitWidth = Math.max(160, Math.round(metrics.targetRowHeight * 0.82))

  let start = 0
  let rowIndex = 0
  let currentY = 0
  let maxItemsPerRow = 1

  while (start < items.length) {
    const firstAspect = aspects[start]
    const firstIsHero = Boolean(
      rowIndex === 0 &&
        safeWidth >= 740 &&
        firstAspect >= 1.45 &&
        (options.isHeroCandidate ? options.isHeroCandidate(items[start], start) : true),
    )
    const idealH = firstIsHero ? metrics.heroRowHeight : metrics.targetRowHeight
    const maxH = firstIsHero ? metrics.maxHeroRowHeight : metrics.maxRowHeight

    let sumAspect = 0
    let minAspectInRow = Infinity
    let end = start
    let chosenCount = 1
    let rowHeight = idealH
    let justified = false

    let prevCount = 0
    let prevHeight = Infinity
    let prevMinCardW = Infinity

    while (end < items.length) {
      const a = aspects[end]
      const nextSum = sumAspect + a
      const nextMinAspect = Math.min(minAspectInRow, a)
      const count = end - start + 1
      const availW = Math.max(1, safeWidth - gap * (count - 1))
      const nextHeight = availW / nextSum
      const nextMinCardW = nextHeight * nextMinAspect

      // Once adding this item drops rowHeight below idealH (or squeezes a portrait card below minCardWidth),
      // pick the closer of [start..end-1] vs [start..end] using symmetric log-scale distance.
      const portraitSqueezed = count > 1 && nextMinCardW < metrics.minCardWidth
      if (nextHeight <= idealH || portraitSqueezed) {
        const prevValid = prevCount > 0 && prevHeight <= maxH && prevMinCardW >= metrics.minCardWidth * 0.85
        const nextValid = nextHeight >= metrics.minRowHeight && !portraitSqueezed

        if (prevValid && !nextValid) {
          chosenCount = prevCount
          rowHeight = prevHeight
          justified = true
        } else if (!prevValid && nextValid) {
          chosenCount = count
          rowHeight = nextHeight
          justified = true
        } else if (prevValid && nextValid) {
          const prevErr = Math.abs(Math.log(prevHeight / idealH))
          const nextErr = Math.abs(Math.log(nextHeight / idealH))
          if (prevErr <= nextErr) {
            chosenCount = prevCount
            rowHeight = prevHeight
          } else {
            chosenCount = count
            rowHeight = nextHeight
          }
          justified = true
        } else if (prevCount > 0 && prevHeight <= maxH * 1.18) {
          chosenCount = prevCount
          rowHeight = prevHeight
          justified = true
        } else {
          chosenCount = count
          rowHeight = Math.max(metrics.minRowHeight * 0.72, Math.min(maxH, nextHeight))
          justified = true
        }
        break
      }

      sumAspect = nextSum
      minAspectInRow = nextMinAspect
      prevCount = count
      prevHeight = nextHeight
      prevMinCardW = nextMinCardW
      end += 1
    }

    // Reached end of items before filling a full row:
    // If the natural full-width height stays within maxH, justify cleanly;
    // otherwise keep natural target height left-aligned so trailing items never blow up awkwardly.
    if (!justified) {
      chosenCount = items.length - start
      const availW = Math.max(1, safeWidth - gap * (chosenCount - 1))
      const naturalH = availW / Math.max(0.1, sumAspect)
      if (naturalH <= maxH) {
        rowHeight = naturalH
        justified = true
      } else {
        rowHeight = Math.min(maxH, Math.max(metrics.minRowHeight, Math.round(idealH * 1.04)))
        justified = false
      }
    }

    const roundedRowH = Math.max(120, Math.round(rowHeight))
    let cursorX = 0
    maxItemsPerRow = Math.max(maxItemsPerRow, chosenCount)

    for (let col = 0; col < chosenCount; col += 1) {
      const idx = start + col
      const a = aspects[idx]
      const isLastInRow = col === chosenCount - 1
      let width = isLastInRow && justified
        ? Math.max(80, safeWidth - cursorX)
        : Math.max(80, Math.round(roundedRowH * a))

      // Never exceed remaining container width on non-justified trailing rows either
      if (!justified && cursorX + width > safeWidth) {
        width = Math.max(80, safeWidth - cursorX)
      }

      const widthShare = width / safeWidth
      const isHero = Boolean((firstIsHero && col === 0) || (a >= 1.45 && widthShare >= 0.52 && safeWidth >= 740))
      const isWide = Boolean(isHero || (a >= 1.3 && width >= 360) || (a >= 1.45 && widthShare >= 0.36))
      const isCompact = width < 236
      const colSpan = isHero ? 3 : isWide ? 2 : Math.max(1, Math.min(3, Math.round(width / baseUnitWidth)))

      placements.push({
        item: items[idx],
        index: idx,
        row: rowIndex,
        col,
        colSpan,
        x: cursorX,
        y: currentY,
        width,
        height: roundedRowH,
        rowJustified: justified,
        isWide,
        isHero,
        isCompact,
      })

      cursorX += width + gap
    }

    currentY += roundedRowH + gap
    start += chosenCount
    rowIndex += 1
  }

  const totalHeight = currentY > 0 ? Math.max(0, currentY - gap) : 0

  return {
    columnCount: maxItemsPerRow,
    rowCount: rowIndex,
    gap,
    containerWidth: safeWidth,
    totalHeight,
    placements,
  }
}

/**
 * Backwards-compatible alias kept for unit tests and legacy imports.
 */
export function computeAdaptiveMasonryLayout<T>(
  items: readonly T[],
  options: {
    containerWidth: number
    columnCount?: number
    gap?: number
    getRatio: (item: T, index: number) => string | undefined
    isHeroCandidate?: (item: T, index: number) => boolean
  },
): AdaptiveMasonryLayout<T> {
  return computeJustifiedGalleryLayout(items, {
    containerWidth: options.containerWidth,
    getRatio: options.getRatio,
    isHeroCandidate: options.isHeroCandidate,
    metrics: options.gap !== undefined ? { gap: options.gap } : undefined,
  })
}

export function useStableMasonry<T>(
  items: Ref<readonly T[]>,
  options: {
    breakpoints?: readonly MasonryBreakpoint[]
    getWeight: (item: T, index: number) => number
  },
) {
  const breakpoints = options.breakpoints ?? DEFAULT_BREAKPOINTS
  const initialWidth = typeof window !== 'undefined' ? window.innerWidth : 1440
  const columnCount = ref(resolveColumnCount(initialWidth, breakpoints))

  let rafId = 0
  function handleResize() {
    if (typeof window === 'undefined') return
    if (rafId) cancelAnimationFrame(rafId)
    rafId = requestAnimationFrame(() => {
      rafId = 0
      const next = resolveColumnCount(window.innerWidth, breakpoints)
      if (next !== columnCount.value) {
        columnCount.value = next
      }
    })
  }

  onMounted(() => {
    if (typeof window === 'undefined') return
    columnCount.value = resolveColumnCount(window.innerWidth, breakpoints)
    window.addEventListener('resize', handleResize, { passive: true })
  })

  onBeforeUnmount(() => {
    if (typeof window !== 'undefined') {
      window.removeEventListener('resize', handleResize)
    }
    if (rafId) {
      cancelAnimationFrame(rafId)
      rafId = 0
    }
  })

  const columns = computed<StableMasonryEntry<T>[][]>(() =>
    distributeShortestColumns(items.value, columnCount.value, options.getWeight),
  )

  return {
    columnCount,
    columns,
  }
}

export function useJustifiedGallery<T>(
  items: Ref<readonly T[]>,
  containerRef: Ref<HTMLElement | null>,
  options: {
    getRatio: (item: T, index: number) => string | undefined
    isHeroCandidate?: (item: T, index: number) => boolean
    metrics?: Partial<JustifiedRowMetrics>
  },
) {
  const fallbackWidth = () => {
    if (typeof window === 'undefined') return 1360
    return Math.min(1376, Math.max(320, window.innerWidth - 48))
  }
  const containerWidth = ref(fallbackWidth())

  let observer: ResizeObserver | null = null
  let rafId = 0

  function syncWidth() {
    const el = containerRef.value
    const measured = el ? el.clientWidth : 0
    const next = measured >= 240 ? measured : fallbackWidth()
    if (Math.abs(next - containerWidth.value) >= 1) {
      containerWidth.value = next
    }
  }

  function scheduleSync() {
    if (typeof window === 'undefined') return
    if (rafId) cancelAnimationFrame(rafId)
    rafId = requestAnimationFrame(() => {
      rafId = 0
      syncWidth()
    })
  }

  function bindObserver() {
    observer?.disconnect()
    observer = null
    syncWidth()
    if (typeof ResizeObserver !== 'undefined' && containerRef.value) {
      observer = new ResizeObserver(() => {
        scheduleSync()
      })
      observer.observe(containerRef.value)
    }
  }

  watch(containerRef, () => {
    bindObserver()
  })

  onMounted(() => {
    bindObserver()
    if (typeof window !== 'undefined') {
      window.addEventListener('resize', scheduleSync, { passive: true })
    }
  })

  onBeforeUnmount(() => {
    observer?.disconnect()
    observer = null
    if (typeof window !== 'undefined') {
      window.removeEventListener('resize', scheduleSync)
    }
    if (rafId) {
      cancelAnimationFrame(rafId)
      rafId = 0
    }
  })

  const layout = computed<AdaptiveMasonryLayout<T>>(() =>
    computeJustifiedGalleryLayout(items.value, {
      containerWidth: containerWidth.value,
      getRatio: options.getRatio,
      isHeroCandidate: options.isHeroCandidate,
      metrics: options.metrics,
    }),
  )

  const columnCount = computed(() => layout.value.columnCount)

  return {
    containerWidth,
    columnCount,
    layout,
  }
}

export const useAdaptiveMasonry = useJustifiedGallery

const preconnectedOrigins = new Set<string>()

export function ensureGalleryMediaPreconnect(url?: string): void {
  if (!url || typeof document === 'undefined' || !document.head) return
  try {
    const parsed = new URL(url, window.location.origin)
    if (parsed.origin === window.location.origin) return
    if (preconnectedOrigins.has(parsed.origin)) return
    preconnectedOrigins.add(parsed.origin)
    const link = document.createElement('link')
    link.rel = 'preconnect'
    link.href = parsed.origin
    link.crossOrigin = 'anonymous'
    document.head.appendChild(link)
  } catch {
    // Ignore invalid relative/non-URL values
  }
}
