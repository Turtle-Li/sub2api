import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import LibraryLiveTile, { __resetLiveTileSchedulerForTest } from '../LibraryLiveTile.vue'

interface RecordedObserver {
  el: Element
  rootMargin: string
  cb: (entries: Array<{ isIntersecting: boolean; intersectionRatio: number }>) => void
}

function flushRafQueue(queue: FrameRequestCallback[]) {
  const pending = queue.splice(0, queue.length)
  for (const cb of pending) cb(performance.now())
}

describe('LibraryLiveTile scroll-instant scheduler v2', () => {
  const observers: RecordedObserver[] = []
  const rafQueue: FrameRequestCallback[] = []
  let originalIO: typeof IntersectionObserver | undefined
  let originalRaf: typeof window.requestAnimationFrame
  let originalMatchMedia: typeof window.matchMedia
  let originalPlay: typeof HTMLMediaElement.prototype.play
  let originalPause: typeof HTMLMediaElement.prototype.pause
  let originalLoad: typeof HTMLMediaElement.prototype.load
  let activeWrappers: VueWrapper[] = []

  beforeEach(() => {
    __resetLiveTileSchedulerForTest()
    observers.length = 0
    rafQueue.length = 0
    activeWrappers = []

    originalIO = globalThis.IntersectionObserver
    originalRaf = window.requestAnimationFrame
    originalMatchMedia = window.matchMedia
    originalPlay = HTMLMediaElement.prototype.play
    originalPause = HTMLMediaElement.prototype.pause
    originalLoad = HTMLMediaElement.prototype.load

    Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true })
    Object.defineProperty(window, 'innerHeight', { value: 900, configurable: true })

    window.matchMedia = vi.fn((query: string) => ({
      matches: !query.includes('prefers-reduced-motion'),
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })) as unknown as typeof window.matchMedia

    window.requestAnimationFrame = vi.fn((cb: FrameRequestCallback) => {
      rafQueue.push(cb)
      return rafQueue.length
    })

    HTMLMediaElement.prototype.play = vi.fn(() => Promise.resolve())
    HTMLMediaElement.prototype.pause = vi.fn()
    HTMLMediaElement.prototype.load = vi.fn()

    class MockIO {
      private cb: (entries: Array<{ isIntersecting: boolean; intersectionRatio: number }>) => void
      private rootMargin: string
      constructor(
        cb: (entries: Array<{ isIntersecting: boolean; intersectionRatio: number }>) => void,
        opts?: IntersectionObserverInit
      ) {
        this.cb = cb
        this.rootMargin = opts?.rootMargin ?? ''
      }
      observe(el: Element) {
        observers.push({ el, rootMargin: this.rootMargin, cb: this.cb })
      }
      disconnect() {}
    }
    globalThis.IntersectionObserver = MockIO as unknown as typeof IntersectionObserver
  })

  afterEach(() => {
    for (const w of activeWrappers) w.unmount()
    activeWrappers = []
    flushRafQueue(rafQueue)

    globalThis.IntersectionObserver = originalIO as typeof IntersectionObserver
    window.requestAnimationFrame = originalRaf
    window.matchMedia = originalMatchMedia
    HTMLMediaElement.prototype.play = originalPlay
    HTMLMediaElement.prototype.pause = originalPause
    HTMLMediaElement.prototype.load = originalLoad
    vi.restoreAllMocks()
  })

  function mockTileRect(el: Element, rect: Partial<DOMRect>) {
    vi.spyOn(el, 'getBoundingClientRect').mockReturnValue({
      x: rect.left ?? 0,
      y: rect.top ?? 0,
      top: rect.top ?? 0,
      left: rect.left ?? 0,
      bottom: rect.bottom ?? 200,
      right: rect.right ?? 300,
      width: rect.width ?? 300,
      height: rect.height ?? 200,
      toJSON: () => ({}),
    } as DOMRect)
  }

  function triggerObserver(el: Element, marginKeyword: string, intersecting: boolean, ratio = 1) {
    const rec = observers.find((o) => o.el === el && o.rootMargin.includes(marginKeyword))
    if (!rec) throw new Error(`Observer with rootMargin "${marginKeyword}" not found`)
    rec.cb([{ isIntersecting: intersecting, intersectionRatio: ratio }])
  }

  it('caps simultaneous cold-start downloads at 4 in visual order and relays immediately on canplay', async () => {
    const Grid = defineComponent({
      render() {
        return h(
          'div',
          Array.from({ length: 6 }, (_, i) =>
            h(LibraryLiveTile, {
              key: i,
              poster: `https://cdn.example.test/p${i}.jpg`,
              videoSrc: `https://cdn.example.test/v${i}.mp4`,
              alt: `Tile ${i}`,
              mode: 'viewport',
              eager: true,
            })
          )
        )
      },
    })

    const wrapper = mount(Grid)
    activeWrappers.push(wrapper)
    const tiles = wrapper.findAll('.live-tile')

    // Arrange 2 rows x 3 columns strictly on-screen
    tiles.forEach((tile, idx) => {
      const row = Math.floor(idx / 3)
      const col = idx % 3
      mockTileRect(tile.element, {
        top: row * 280 + 40,
        bottom: row * 280 + 240,
        left: col * 340 + 20,
        right: col * 340 + 320,
      })
    })

    flushRafQueue(rafQueue)
    await nextTick()

    // Only the first 4 tiles attach <video> initially so Row 1 gets full bandwidth
    expect(tiles.slice(0, 4).every((t) => t.find('video').exists())).toBe(true)
    expect(tiles[4].find('video').exists()).toBe(false)
    expect(tiles[5].find('video').exists()).toBe(false)

    // As soon as tile 0 reaches `canplay`, tile 4 immediately receives the freed cold-start slot
    await tiles[0].find('video').trigger('canplay')
    flushRafQueue(rafQueue)
    await nextTick()

    expect(tiles[4].find('video').exists()).toBe(true)
    expect(tiles[5].find('video').exists()).toBe(false)

    // Hovering queued tile 5 bypasses the queue immediately
    await tiles[5].trigger('mouseenter')
    flushRafQueue(rafQueue)
    await nextTick()
    expect(tiles[5].find('video').exists()).toBe(true)
  })

  it('pre-warms upcoming cards below the fold once on-screen cards are ready, then drops to preload=metadata', async () => {
    const Pair = defineComponent({
      render() {
        return h('div', [
          h(LibraryLiveTile, {
            poster: 'https://cdn.example.test/on.jpg',
            videoSrc: 'https://cdn.example.test/on.mp4',
            mode: 'viewport',
            eager: true,
          }),
          h(LibraryLiveTile, {
            poster: 'https://cdn.example.test/below.jpg',
            videoSrc: 'https://cdn.example.test/below.mp4',
            mode: 'viewport',
            eager: false,
          }),
        ])
      },
    })

    const wrapper = mount(Pair)
    activeWrappers.push(wrapper)
    const [onScreen, belowFold] = wrapper.findAll('.live-tile')

    mockTileRect(onScreen.element, { top: 60, bottom: 260, left: 20, right: 320 })
    mockTileRect(belowFold.element, { top: 1200, bottom: 1400, left: 20, right: 320 })

    // Below-fold card enters warm ring (+1350px) while on-screen card is still cold-starting
    triggerObserver(belowFold.element, '1350px', true, 0.1)
    flushRafQueue(rafQueue)
    await nextTick()

    // On-screen card takes priority; below-fold card waits so it doesn't steal first-paint bandwidth
    expect(onScreen.find('video').exists()).toBe(true)
    expect(belowFold.find('video').exists()).toBe(false)

    // Once on-screen card reaches canplay, below-fold card automatically starts pre-warming (without play())
    await onScreen.find('video').trigger('canplay')
    flushRafQueue(rafQueue)
    await nextTick()

    const belowVideo = belowFold.find('video')
    expect(belowVideo.exists()).toBe(true)
    expect(belowVideo.attributes('preload')).toBe('auto')

    // Once pre-warm hits canplay, preload drops back to metadata so whole file isn't pulled unnecessarily
    await belowVideo.trigger('canplay')
    flushRafQueue(rafQueue)
    await nextTick()
    expect(belowFold.find('video').attributes('preload')).toBe('metadata')
  })

  it('aborts incomplete scrolled-past downloads when new on-screen cards need bandwidth', async () => {
    const Pair = defineComponent({
      render() {
        return h('div', [
          h(LibraryLiveTile, {
            poster: 'https://cdn.example.test/old.jpg',
            videoSrc: 'https://cdn.example.test/old.mp4',
            mode: 'viewport',
            eager: true,
          }),
          h(LibraryLiveTile, {
            poster: 'https://cdn.example.test/new.jpg',
            videoSrc: 'https://cdn.example.test/new.mp4',
            mode: 'viewport',
            eager: false,
          }),
        ])
      },
    })

    const wrapper = mount(Pair)
    activeWrappers.push(wrapper)
    const [oldTile, newTile] = wrapper.findAll('.live-tile')

    // Initially oldTile is on-screen and starts loading (not finished buffering)
    mockTileRect(oldTile.element, { top: 40, bottom: 240, left: 20, right: 320 })
    mockTileRect(newTile.element, { top: 1800, bottom: 2000, left: 20, right: 320 })
    flushRafQueue(rafQueue)
    await nextTick()
    expect(oldTile.find('video').exists()).toBe(true)

    // User scrolls down: oldTile leaves play zone while still buffering, newTile enters viewport
    mockTileRect(oldTile.element, { top: -600, bottom: -400, left: 20, right: 320 })
    mockTileRect(newTile.element, { top: 80, bottom: 280, left: 20, right: 320 })
    triggerObserver(oldTile.element, '360px', false, 0)
    triggerObserver(newTile.element, '360px', true, 1)
    flushRafQueue(rafQueue)
    await nextTick()

    // Old incomplete preload="auto" download is detached to free bandwidth for newTile
    expect(oldTile.find('video').exists()).toBe(false)
    expect(newTile.find('video').exists()).toBe(true)
  })

  it('直链封面再次挂载首帧直接显示，浏览器已解码图片同样跳过渐入', async () => {
    const props = { poster: 'https://cdn.example.test/instant.jpg' }
    const first = mount(LibraryLiveTile, { props })
    await first.get('img').trigger('load')
    first.unmount()
    const restored = mount(LibraryLiveTile, { props })
    activeWrappers.push(restored)
    expect(restored.get('img').classes()).toContain('is-instant')
    expect(restored.find('.live-tile-skel').exists()).toBe(false)
    vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(true)
    vi.spyOn(HTMLImageElement.prototype, 'naturalWidth', 'get').mockReturnValue(100)
    const cached = mount(LibraryLiveTile, { props: { poster: 'https://cdn.example.test/browser.jpg' } })
    activeWrappers.push(cached)
    await nextTick()
    expect(cached.get('img').classes()).toContain('is-instant')
  })

  it('renders same-origin showcase-thumb directly, marks cached images ready, and falls back on error', async () => {
    const wrapper = mount(LibraryLiveTile, {
      props: {
        poster: '/api/v1/library/showcase-thumb/0123456789abcdef.jpg',
        fallbackPoster: 'https://cdn.example.test/fallback.jpg',
        alt: 'Safe Ad Poster',
        mode: 'hover',
        eager: false,
        posterEager: true,
      },
    })
    activeWrappers.push(wrapper)
    await nextTick()

    const img = wrapper.get('img.live-tile-poster')
    expect(img.attributes('src')).toBe('/api/v1/library/showcase-thumb/0123456789abcdef.jpg')
    expect(img.attributes('loading')).toBe('eager')

    // Simulate primary poster failing -> switches automatically to fallbackPoster.
    await img.trigger('error')
    await nextTick()
    const fallbackImg = wrapper.get('img.live-tile-poster')
    expect(fallbackImg.attributes('src')).toBe('https://cdn.example.test/fallback.jpg')
    await fallbackImg.trigger('load')
    expect(fallbackImg.classes()).toContain('is-ready')
  })
})
