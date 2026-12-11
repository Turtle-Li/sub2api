import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhRewards from '@/i18n/locales/zh/fork/rewards'
import { resetCardIntroVideoSupportCacheForTest } from '@/utils/cardAssets'
import type { CardCatalogItem } from '@/types/rewards'
import MythicCutsceneOverlay from '../MythicCutsceneOverlay.vue'

enableAutoUnmount(afterEach)

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  messages: {
    zh: {
      rewards: zhRewards,
    },
  },
})

const mythicCard: CardCatalogItem = {
  card_id: 'card_proto_mythic',
  series_key: 'protocol',
  code: 'PROTO-010',
  name: '创世路由灵',
  rarity: 'mythic',
  lore: '神话藏卡',
  image_key: 'proto_genesis_router',
  image_version: 1,
  sources: ['pack_all'],
  enabled: true,
  sort_order: 10,
}

function mountOverlay(overrides?: Partial<{ open: boolean; runKey: number }>) {
  return mount(MythicCutsceneOverlay, {
    attachTo: document.body,
    props: {
      open: overrides?.open ?? true,
      card: mythicCard,
      assetsBaseUrl: 'https://static.totools.cn/cards',
      runKey: overrides?.runKey ?? 1,
    },
    global: {
      plugins: [i18n],
    },
  })
}

function getTeleportedRoot(): HTMLElement {
  const el = document.body.querySelector('[data-test="mythic-cutscene-overlay"]') as HTMLElement | null
  if (!el) {
    throw new Error('Expected teleported mythic-cutscene-overlay in document.body')
  }
  return el
}

function getTeleportedVideo(): HTMLVideoElement {
  const el = getTeleportedRoot().querySelector('video') as HTMLVideoElement | null
  if (!el) {
    throw new Error('Expected video element inside mythic-cutscene-overlay')
  }
  return el
}

describe('MythicCutsceneOverlay reliability & watchdog', () => {
  let playSpy: ReturnType<typeof vi.spyOn>
  let pauseSpy: ReturnType<typeof vi.spyOn>
  let warnSpy: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    resetCardIntroVideoSupportCacheForTest()
    vi.useFakeTimers()
    // Simulate real browser buffering: initial play() stays pending until first frame / canplay arrives
    playSpy = vi.spyOn(HTMLMediaElement.prototype, 'play').mockImplementation(() => new Promise<void>(() => {}))
    pauseSpy = vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
    warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    resetCardIntroVideoSupportCacheForTest()
  })

  it('shows subtle loading pill only after 350ms and hides it as soon as video becomes ready', async () => {
    const wrapper = mountOverlay()
    await wrapper.vm.$nextTick()

    // No flash before 350ms
    vi.advanceTimersByTime(300)
    await wrapper.vm.$nextTick()
    expect(document.body.querySelector('[data-test="mythic-cutscene-loading"]')).toBeNull()

    // Appears smoothly after 350ms when cold network is still buffering
    vi.advanceTimersByTime(100)
    await wrapper.vm.$nextTick()
    expect(document.body.querySelector('[data-test="mythic-cutscene-loading"]')).not.toBeNull()

    // Immediately hides when first frame arrives
    const videoEl = getTeleportedVideo()
    videoEl.dispatchEvent(new Event('loadeddata'))
    await wrapper.vm.$nextTick()
    expect(document.body.querySelector('[data-test="mythic-cutscene-loading"]')).toBeNull()
    expect(wrapper.emitted('error')).toBeUndefined()
  })

  it('keeps waiting past 6.5s when progress events arrive and only falls back on real stall or 20s hard cap', async () => {
    const wrapper = mountOverlay()
    await wrapper.vm.$nextTick()

    const videoEl = getTeleportedVideo()
    let bufferedEnd = 0
    Object.defineProperty(videoEl, 'buffered', {
      configurable: true,
      get: () => ({
        length: bufferedEnd > 0 ? 1 : 0,
        start: () => 0,
        end: () => bufferedEnd,
      }),
    })

    // Simulate slow cold CDN delivering steady chunks at 4s, 8s, 12s (well past old 6.5s timeout)
    vi.advanceTimersByTime(4000)
    bufferedEnd = 0.8
    videoEl.dispatchEvent(new Event('progress'))
    await wrapper.vm.$nextTick()

    vi.advanceTimersByTime(4000)
    bufferedEnd = 1.7
    videoEl.dispatchEvent(new Event('progress'))
    await wrapper.vm.$nextTick()

    vi.advanceTimersByTime(4000)
    bufferedEnd = 2.6
    videoEl.dispatchEvent(new Event('progress'))
    await wrapper.vm.$nextTick()

    expect(warnSpy.mock.calls).toEqual([])
    expect(wrapper.emitted('error')).toBeUndefined()

    // Now simulate complete stall for 8s -> watchdog fires fallback & structured warning
    vi.advanceTimersByTime(8000)
    await wrapper.vm.$nextTick()
    expect(wrapper.emitted('error')).toHaveLength(1)
    expect(warnSpy).toHaveBeenCalledWith(
      '[MythicCutscene] falling back to CSS intro',
      expect.objectContaining({
        cardId: 'card_proto_mythic',
        reason: expect.stringMatching(/^load-(stalled|max-wait)-timeout$/),
      }),
    )
  })

  it('falls back after 8s if zero progress is ever received', async () => {
    const wrapper = mountOverlay()
    await wrapper.vm.$nextTick()

    vi.advanceTimersByTime(7900)
    expect(wrapper.emitted('error')).toBeUndefined()

    vi.advanceTimersByTime(200)
    await wrapper.vm.$nextTick()
    expect(wrapper.emitted('error')).toHaveLength(1)
    expect(warnSpy).toHaveBeenCalledWith(
      '[MythicCutscene] falling back to CSS intro',
      expect.objectContaining({ reason: 'load-stalled-timeout' }),
    )
  })

  it('ignores non-final source errors and tolerates transient AbortError / mid-load NotSupportedError', async () => {
    // Initial auto startPlayback() hits AbortError, next canplay hits NotSupportedError while NETWORK_LOADING, final canplay succeeds
    const abortErr = Object.assign(new Error('interrupted by new load'), { name: 'AbortError' })
    const notSupportedErr = Object.assign(new Error('probing next source'), { name: 'NotSupportedError' })
    playSpy
      .mockRejectedValueOnce(abortErr)
      .mockRejectedValueOnce(notSupportedErr)
      .mockResolvedValueOnce(undefined)

    const wrapper = mountOverlay()
    await wrapper.vm.$nextTick()

    const videoEl = getTeleportedVideo()
    Object.defineProperty(videoEl, 'networkState', {
      configurable: true,
      value: 2, // NETWORK_LOADING
    })
    Object.defineProperty(videoEl, 'paused', {
      configurable: true,
      value: true,
    })

    // First <source> fails -> browser should move on without aborting overlay
    const sources = Array.from(videoEl.querySelectorAll('source'))
    expect(sources.length).toBeGreaterThanOrEqual(3)
    sources[0].dispatchEvent(new Event('error'))
    await wrapper.vm.$nextTick()
    expect(wrapper.emitted('error')).toBeUndefined()

    // Flush initial AbortError rejection from mounted startPlayback()
    await Promise.resolve()
    expect(playSpy).toHaveBeenCalledTimes(1)
    expect(playSpy.mock.instances[0]).toBe(videoEl)
    expect(wrapper.emitted('error')).toBeUndefined()
    expect(videoEl.defaultMuted).toBe(true)

    // First canplay hits NotSupportedError while NETWORK_LOADING -> ignored
    videoEl.dispatchEvent(new Event('canplay'))
    await Promise.resolve()
    expect(wrapper.emitted('error')).toBeUndefined()

    // Next canplay succeeds cleanly
    videoEl.dispatchEvent(new Event('canplay'))
    await Promise.resolve()
    expect(wrapper.emitted('error')).toBeUndefined()
    expect(playSpy).toHaveBeenCalledTimes(3)
    expect(pauseSpy).not.toHaveBeenCalled()
  })

  it('emits error only when the final source candidate fails', async () => {
    const wrapper = mountOverlay()
    await wrapper.vm.$nextTick()

    const sources = Array.from(getTeleportedVideo().querySelectorAll('source'))
    sources[0].dispatchEvent(new Event('error'))
    sources[1].dispatchEvent(new Event('error'))
    await wrapper.vm.$nextTick()
    expect(wrapper.emitted('error')).toBeUndefined()

    sources[sources.length - 1].dispatchEvent(new Event('error'))
    await wrapper.vm.$nextTick()
    expect(wrapper.emitted('error')).toHaveLength(1)
    expect(warnSpy).toHaveBeenCalledWith(
      '[MythicCutscene] falling back to CSS intro',
      expect.objectContaining({ reason: 'sources-exhausted' }),
    )
  })
})
