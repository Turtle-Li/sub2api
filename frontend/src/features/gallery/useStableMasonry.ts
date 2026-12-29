import { computed, onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

export interface MasonryBreakpoint {
  readonly minWidth: number
  readonly columns: number
}

export interface StableMasonryEntry<T> {
  readonly item: T
  readonly index: number
}

const DEFAULT_BREAKPOINTS: readonly MasonryBreakpoint[] = [
  { minWidth: 1520, columns: 5 },
  { minWidth: 1180, columns: 4 },
  { minWidth: 768, columns: 3 },
  { minWidth: 0, columns: 2 },
]

/**
 * Resolve deterministic relative height weight from a known media ratio string
 * (width = 1.0). Keeps masonry placement strictly stable without waiting for
 * image decode or DOM layout measurement.
 */
export function ratioHeightWeight(ratio?: string, compactPortrait = false): number {
  switch (ratio) {
    case '16:9':
      return 9 / 16
    case '4:3':
      return 3 / 4
    case '1:1':
      return 1
    case '3:4':
      return 4 / 3
    case '9:16':
      return compactPortrait ? 4 / 3 : 16 / 9
    default:
      return 4 / 3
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
