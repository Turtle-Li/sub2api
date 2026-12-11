import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  detectPreferredCardIntroVideoFormat,
  prefetchCardIntroVideo,
  resetCardIntroVideoSupportCacheForTest,
  resolveOrderedCardIntroVideoCandidates,
} from '../cardAssets'

const originalCreateElement = document.createElement.bind(document)
const originalUserAgentDescriptor = Object.getOwnPropertyDescriptor(window.navigator, 'userAgent')
const originalConnectionDescriptor = Object.getOwnPropertyDescriptor(window.navigator, 'connection')
const originalFetch = window.fetch
const originalCreateObjectURL = URL.createObjectURL
const originalRevokeObjectURL = URL.revokeObjectURL

function mockBrowserVideoEnv(opts: {
  userAgent: string
  canPlayTypes: Record<string, CanPlayTypeResult>
  saveData?: boolean
}) {
  Object.defineProperty(window.navigator, 'userAgent', {
    configurable: true,
    value: opts.userAgent,
  })
  Object.defineProperty(window.navigator, 'connection', {
    configurable: true,
    value: opts.saveData !== undefined ? { saveData: opts.saveData } : undefined,
  })
  vi.spyOn(document, 'createElement').mockImplementation(((tagName: string, options?: ElementCreationOptions) => {
    const el = originalCreateElement(tagName, options)
    if (tagName.toLowerCase() === 'video') {
      const videoEl = el as HTMLVideoElement
      videoEl.canPlayType = vi.fn((type: string) => opts.canPlayTypes[type] ?? '')
    }
    return el
  }) as typeof document.createElement)
}

async function flushMicrotasks(rounds = 6) {
  for (let i = 0; i < rounds; i += 1) {
    await Promise.resolve()
  }
}

describe('cardAssets mythic intro video selection & preloading', () => {
  beforeEach(() => {
    resetCardIntroVideoSupportCacheForTest()
    vi.restoreAllMocks()
  })

  afterEach(() => {
    resetCardIntroVideoSupportCacheForTest()
    vi.restoreAllMocks()
    if (originalUserAgentDescriptor) {
      Object.defineProperty(window.navigator, 'userAgent', originalUserAgentDescriptor)
    }
    if (originalConnectionDescriptor) {
      Object.defineProperty(window.navigator, 'connection', originalConnectionDescriptor)
    } else {
      delete (window.navigator as Navigator & { connection?: unknown }).connection
    }
    window.fetch = originalFetch
    URL.createObjectURL = originalCreateObjectURL
    URL.revokeObjectURL = originalRevokeObjectURL
  })

  it('prefers WebM first on Chromium even when hardware HEVC reports playable', () => {
    mockBrowserVideoEnv({
      userAgent:
        'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36',
      canPlayTypes: {
        'video/quicktime; codecs="hvc1"': 'probably',
        'video/webm; codecs="vp9"': 'probably',
        'video/webm': 'maybe',
      },
    })

    expect(detectPreferredCardIntroVideoFormat()).toBe('webm')
    const candidates = resolveOrderedCardIntroVideoCandidates('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      imageVersion: 1,
    })
    expect(candidates.map((c) => c.format)).toEqual(['webm', 'mov', 'mp4'])
    expect(candidates[0].src).toBe('https://static.totools.cn/cards/v1/proto_genesis_router-intro.webm')
  })

  it('prefers HEVC MOV first on Safari', () => {
    mockBrowserVideoEnv({
      userAgent:
        'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15',
      canPlayTypes: {
        'video/quicktime; codecs="hvc1"': 'probably',
        'video/webm; codecs="vp9"': 'maybe',
      },
    })

    expect(detectPreferredCardIntroVideoFormat()).toBe('mov')
    const candidates = resolveOrderedCardIntroVideoCandidates('arcade_astral_turtle', {
      baseUrl: 'https://static.totools.cn/cards',
      imageVersion: 2,
    })
    expect(candidates.map((c) => c.format)).toEqual(['mov', 'webm', 'mp4'])
    expect(candidates[0].src).toBe('https://static.totools.cn/cards/v2/arcade_astral_turtle-intro.mov')
  })

  it('falls back to MP4 first when neither WebM nor HEVC MOV is supported', () => {
    mockBrowserVideoEnv({
      userAgent: 'Mozilla/5.0 CustomBrowser/1.0',
      canPlayTypes: {},
    })

    expect(detectPreferredCardIntroVideoFormat()).toBe('mp4')
    const candidates = resolveOrderedCardIntroVideoCandidates('farm_world_tree_lotus', {
      baseUrl: 'https://static.totools.cn/cards',
    })
    expect(candidates.map((c) => c.format)).toEqual(['mp4', 'webm', 'mov'])
  })

  it('prefetches only the single preferred format, caches a Blob URL ahead of network fallbacks, and deduplicates repeats', async () => {
    mockBrowserVideoEnv({
      userAgent: 'Mozilla/5.0 Chrome/131.0.0.0 Safari/537.36',
      canPlayTypes: {
        'video/webm; codecs="vp9"': 'probably',
      },
    })

    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      blob: async () => new Blob([new Uint8Array([1, 2, 3, 4])], { type: 'video/webm' }),
    })
    window.fetch = fetchMock as unknown as typeof window.fetch
    let blobSeq = 0
    URL.createObjectURL = vi.fn(() => `blob:mock-video-${++blobSeq}`)
    URL.revokeObjectURL = vi.fn()

    prefetchCardIntroVideo('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      imageVersion: 1,
      priority: 'high',
    })
    prefetchCardIntroVideo('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      imageVersion: 1,
      priority: 'high',
    })

    await flushMicrotasks()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledWith(
      'https://static.totools.cn/cards/v1/proto_genesis_router-intro.webm',
      expect.objectContaining({
        mode: 'cors',
        credentials: 'omit',
        referrerPolicy: 'no-referrer',
      }),
    )

    const candidates = resolveOrderedCardIntroVideoCandidates('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      imageVersion: 1,
    })
    expect(candidates.map((c) => c.src)).toEqual([
      'blob:mock-video-1',
      'https://static.totools.cn/cards/v1/proto_genesis_router-intro.webm',
      'https://static.totools.cn/cards/v1/proto_genesis_router-intro.mov',
      'https://static.totools.cn/cards/v1/proto_genesis_router-intro.mp4',
    ])
  })

  it('skips prefetch when navigator.connection.saveData is enabled', () => {
    mockBrowserVideoEnv({
      userAgent: 'Mozilla/5.0 Chrome/131.0.0.0 Safari/537.36',
      canPlayTypes: { 'video/webm; codecs="vp9"': 'probably' },
      saveData: true,
    })
    const fetchMock = vi.fn()
    window.fetch = fetchMock as unknown as typeof window.fetch

    prefetchCardIntroVideo('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      priority: 'high',
    })

    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('allows retry after a failed prefetch and serializes idle queue fetches', async () => {
    mockBrowserVideoEnv({
      userAgent: 'Mozilla/5.0 Chrome/131.0.0.0 Safari/537.36',
      canPlayTypes: { 'video/webm; codecs="vp9"': 'probably' },
    })

    const resolvers: Array<() => void> = []
    let callCount = 0
    const fetchMock = vi.fn().mockImplementation(() => {
      callCount += 1
      if (callCount === 1) {
        return Promise.reject(new Error('temporary network blip'))
      }
      return new Promise((resolve) => {
        resolvers.push(() =>
          resolve({
            ok: true,
            blob: async () => new Blob([new Uint8Array([9, 8, 7])], { type: 'video/webm' }),
          }),
        )
      })
    })
    window.fetch = fetchMock as unknown as typeof window.fetch
    URL.createObjectURL = vi.fn(() => 'blob:mock-ok')
    URL.revokeObjectURL = vi.fn()

    // First high-priority attempt fails -> should clear dedupe so subsequent retry fires
    prefetchCardIntroVideo('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      priority: 'high',
    })
    await flushMicrotasks()
    expect(fetchMock).toHaveBeenCalledTimes(1)

    // Queue two idle prefetches -> second must wait for first to settle
    prefetchCardIntroVideo('proto_genesis_router', {
      baseUrl: 'https://static.totools.cn/cards',
      priority: 'idle',
    })
    prefetchCardIntroVideo('dev_architect_cosmos', {
      baseUrl: 'https://static.totools.cn/cards',
      priority: 'idle',
    })
    await flushMicrotasks()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(fetchMock).toHaveBeenLastCalledWith(
      'https://static.totools.cn/cards/v1/proto_genesis_router-intro.webm',
      expect.any(Object),
    )

    // Settle first idle fetch -> second starts automatically
    resolvers.shift()?.()
    await flushMicrotasks()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(fetchMock).toHaveBeenLastCalledWith(
      'https://static.totools.cn/cards/v1/dev_architect_cosmos-intro.webm',
      expect.any(Object),
    )
    resolvers.shift()?.()
    await flushMicrotasks()
  })
})
