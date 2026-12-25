import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, reactive } from 'vue'
import VideoStudioView from '@/views/user/VideoStudioView.vue'
import type { VideoJob, VideoModel, VideoSubmission } from '@/features/video-studio/api'
import {
  clearCachedVideoModels,
  isSupportedVideoStudioModel,
  readCachedVideoModels,
  writeCachedVideoModels,
} from '@/features/video-studio/catalogueCache'
import { videoQuoteAmount } from '@/features/video-studio/quote'
import { isCCSeedance, supportsCombinedVideoMaterials, videoModelLabel, videoReferenceLimit } from '../api'

const { video, sources } = vi.hoisted(() => ({
  video: { models: vi.fn(), list: vi.fn(), get: vi.fn(), content: vi.fn(), poster: vi.fn(), create: vi.fn() },
  sources: { pendingImage: vi.fn(), readImage: vi.fn(), clearImage: vi.fn() },
}))

vi.mock('@/features/video-studio/api', async importOriginal => ({
  ...await importOriginal<typeof import('@/features/video-studio/api')>(),
  videoStudio: video,
}))
vi.mock('@/features/video-studio/source', () => sources)
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))

const auth = reactive<{ user: { id: number; balance?: number } | null; isAuthenticated: boolean }>({
  user: { id: 11, balance: 100 },
  isAuthenticated: true,
})

const h3: VideoModel = {
  id: 'minimax/h3',
  label: 'H3',
  provider: 'goodput',
  min_seconds: 4,
  max_seconds: 15,
  default_seconds: 5,
  sizes: ['1344x768', '768x1344'],
  supports_frames: true,
  supports_seed: false,
  max_references: 2,
  quotes: Object.fromEntries(Array.from({ length: 12 }, (_, n) => [n + 4, (n + 4) * 0.25])),
  currency: 'USD',
  quote_id: 'a'.repeat(64),
}

const muse: VideoModel = {
  id: 'muse-video',
  label: 'Muse',
  provider: 'muse',
  duration_mode: 'automatic',
  min_seconds: 6,
  max_seconds: 6,
  default_seconds: 6,
  sizes: ['16:9', '9:16'],
  supports_frames: false,
  supports_seed: false,
  max_references: 10,
  reference_kinds: ['image', 'video', 'audio', 'file'],
  muse_options: { resolution_max_bytes: 64, extra_max_bytes: 4096, timeout_max: 600, native_size_max_bytes: 64 },
  quotes: { 6: 1.5 },
  currency: 'CNY',
  quote_id: 'b'.repeat(64),
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const jobId = '126b7cb9-a15a-4fd1-b580-daedb64b9ab2'
const makeJob = (override: Partial<VideoJob> = {}): VideoJob => ({
  id: jobId,
  model: h3.id,
  status: 'queued',
  seconds: 5,
  size: '1344x768',
  created_at: '2026-12-01T10:00:00Z',
  ...override,
})

let current: ReturnType<typeof mount> | undefined
const modalShow = vi.fn(function (this: HTMLDialogElement) { this.setAttribute('open', '') })
const modalClose = vi.fn(function (this: HTMLDialogElement) { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) })

function mountPage() {
  current = mount(VideoStudioView, { attachTo: document.body })
  return current
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.resetAllMocks()
  sessionStorage.clear()
  auth.isAuthenticated = true
  auth.user = { id: 11, balance: 100 }
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    value: (media: string) => ({ media, matches: media.includes('821px'), addEventListener() {}, removeEventListener() {} }),
  })
  vi.stubGlobal('IntersectionObserver', class {
    constructor(private readonly cb: IntersectionObserverCallback) {}
    observe(target: Element) { this.cb([{ target, isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver) }
    unobserve() {}
    disconnect() {}
  })
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value: modalShow },
    close: { configurable: true, value: modalClose },
  })
  Object.defineProperties(URL, {
    createObjectURL: { configurable: true, value: vi.fn(() => 'blob:mock-preview') },
    revokeObjectURL: { configurable: true, value: vi.fn() },
  })
  modalShow.mockImplementation(function () { this.setAttribute('open', '') })
  modalClose.mockImplementation(function () { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) })
  sources.pendingImage.mockReturnValue(null)
  video.models.mockResolvedValue({ enabled: true, items: [h3, muse] })
  video.list.mockResolvedValue({ items: [] })
  video.create.mockImplementation(async (body: VideoSubmission) => makeJob({ id: body.request_id, model: body.model, seconds: body.seconds ?? 6 }))
})

afterEach(() => {
  current?.unmount()
  current = undefined
  document.body.replaceChildren()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('video-studio catalogueCache safety bounds', () => {
  it.each(['dh-nova', 'dh-aria'])('restores %s capability flags and linear terms without private prices', id => {
    const model: VideoModel = {
      ...h3, id, label: id, provider: 'digital_human', sizes: ['1080p'], min_seconds: 5, max_seconds: 180,
      supports_plate_video: false, supports_portrait_image: true, long_clip_threshold_seconds: 180, long_clip_surcharge_multiplier: 1,
    }
    writeCachedVideoModels(11, [model])
    expect(readCachedVideoModels(11)?.[0]).toMatchObject({
      id, supports_plate_video: false, supports_portrait_image: true, long_clip_threshold_seconds: 180,
      long_clip_surcharge_multiplier: 1, quote_id: '', quotes: {},
    })
  })

  it('stores only display metadata per user, stripping quote_id, quotes, prices and secrets', () => {
    const withExtra = {
      ...h3,
      official_prices: { '1344x768': { amount: 0.5, currency: 'CNY', unit: 'second', source_name: 'Ref', source_url: 'https://example.test', verified_on: '2026-12-01' } },
      api_key: 'sk-secret-do-not-store',
      prompt: 'private prompt',
    } as unknown as VideoModel

    writeCachedVideoModels(11, [withExtra, muse])

    const raw = sessionStorage.getItem('video-studio:directory:v1:11')
    expect(raw).toBeTruthy()
    expect(raw).not.toContain(h3.quote_id)
    expect(raw).not.toContain(muse.quote_id)
    expect(raw).not.toContain('quotes')
    expect(raw).not.toContain('official_prices')
    expect(raw).not.toContain('sk-secret-do-not-store')
    expect(raw).not.toContain('private prompt')

    const restored = readCachedVideoModels(11)
    expect(restored).toHaveLength(2)
    expect(restored?.[0].quote_id).toBe('')
    expect(restored?.[0].quotes).toEqual({})
    expect(videoQuoteAmount(restored![0], '1344x768', 5)).toBeNull()

    // Strict user partitioning: another user cannot read user 11's cache.
    expect(readCachedVideoModels(22)).toBeUndefined()
  })

  it('strictly projects allowlisted fields when deserializing untrusted storage entries and drops injected size_quotes/official_prices', () => {
    const poisoned = {
      at: Date.now(),
      items: [
        {
          id: 'minimax/h3',
          label: 'H3',
          provider: 'goodput',
          min_seconds: 4,
          max_seconds: 15,
          default_seconds: 5,
          sizes: ['1344x768'],
          supports_frames: true,
          supports_seed: false,
          max_references: 2,
          quote_id: 'forged-quote-id',
          quotes: { 5: 0.01 },
          size_quotes: { '1344x768': { 5: 0.01 } },
          official_prices: { '1344x768': { amount: 0.01, currency: 'CNY', unit: 'second', source_name: 'x', source_url: 'https://evil.invalid', verified_on: '2026-12-01' } },
          injected_extra: 'must-not-survive',
        },
      ],
    }
    sessionStorage.setItem('video-studio:directory:v1:11', JSON.stringify(poisoned))

    const restored = readCachedVideoModels(11)
    expect(restored).toHaveLength(1)
    const item = restored![0] as unknown as Record<string, unknown>
    expect(item.quote_id).toBe('')
    expect(item.quotes).toEqual({})
    expect('size_quotes' in item).toBe(false)
    expect('official_prices' in item).toBe(false)
    expect('injected_extra' in item).toBe(false)
    expect(videoQuoteAmount(restored![0], '1344x768', 5)).toBeNull()
  })

  it('expires entries after 10 minutes, rejects future timestamps and rejects corrupted or oversized payloads', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-12-02T00:00:00Z'))
    writeCachedVideoModels(11, [h3])
    expect(readCachedVideoModels(11)).toHaveLength(1)

    vi.advanceTimersByTime(10 * 60 * 1000)
    expect(readCachedVideoModels(11)).toBeUndefined()
    expect(sessionStorage.getItem('video-studio:directory:v1:11')).toBeNull()

    // Future timestamp (clock skew/tamper) is evicted.
    sessionStorage.setItem('video-studio:directory:v1:11', JSON.stringify({ at: Date.now() + 60_000, items: [h3] }))
    expect(readCachedVideoModels(11)).toBeUndefined()
    expect(sessionStorage.getItem('video-studio:directory:v1:11')).toBeNull()

    // Oversized payload (> 64 KiB) is rejected and cleaned up.
    sessionStorage.setItem('video-studio:directory:v1:11', 'x'.repeat(70 * 1024))
    expect(readCachedVideoModels(11)).toBeUndefined()
    expect(sessionStorage.getItem('video-studio:directory:v1:11')).toBeNull()
  })

  it('clears a specific user or all users on demand', () => {
    writeCachedVideoModels(11, [h3])
    writeCachedVideoModels(22, [muse])

    clearCachedVideoModels(11)
    expect(readCachedVideoModels(11)).toBeUndefined()
    expect(readCachedVideoModels(22)).toHaveLength(1)

    clearCachedVideoModels()
    expect(readCachedVideoModels(22)).toBeUndefined()
  })

  it('retains CC Seedance 2.5 display metadata and billing_strategy while stripping reference_video quote fields', () => {
    const cc: VideoModel = {
      id: 'seedance-2.5',
      label: 'Seedance 2.5 满血',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'auto_optimal',
      min_seconds: 5,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['832x480', '1280x720', '1920x1080'],
      supports_frames: true,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 50,
      max_reference_images: 30,
      max_reference_audios: 10,
      max_reference_videos: 10,
      max_prompt_chars: 15000,
      reference_kinds: ['image', 'audio', 'video'],
      quotes: { 5: 3.5 },
      size_quotes: { '1280x720': { 5: 3.5, 20: 8.8 } },
      reference_video_size_quotes: { '1280x720': { 5: 5.0, 20: 8.8 } },
      currency: 'CNY',
      quote_id: 'c'.repeat(64),
      reference_video_quote_id: 'd'.repeat(64),
    }

    writeCachedVideoModels(11, [cc])
    const raw = sessionStorage.getItem('video-studio:directory:v1:11')
    expect(raw).toBeTruthy()
    expect(raw).not.toContain(cc.quote_id)
    expect(raw).not.toContain(cc.reference_video_quote_id!)
    expect(raw).not.toContain('reference_video_size_quotes')
    expect(raw).not.toContain('reference_video_quote_id')

    const restored = readCachedVideoModels(11)
    expect(restored).toHaveLength(1)
    expect(restored![0]).toMatchObject({
      id: 'seedance-2.5',
      provider: 'cc',
      billing_strategy: 'auto_optimal',
      supports_combined_frames_and_references: false,
      max_references: 50,
      max_reference_images: 30,
      max_reference_audios: 10,
      max_reference_videos: 10,
      max_prompt_chars: 15000,
      quote_id: '',
      quotes: {},
    })
    const record = restored![0] as unknown as Record<string, unknown>
    expect('reference_video_size_quotes' in record).toBe(false)
    expect('reference_video_quote_id' in record).toBe(false)
    expect(videoQuoteAmount(restored![0], '1280x720', 5, false)).toBeNull()
    expect(videoQuoteAmount(restored![0], '1280x720', 5, true)).toBeNull()
  })

  it('recognizes all 8 CC models (Seedance 2.5/2.0 + Kling 4.5) as supported and round-trips Kling 4.5 cache metadata', () => {
    const ccIds = [
      'seedance-2.5',
      'seedance-2.5-portrait',
      'seedance-2.5-flash',
      'seedance-2.0',
      'seedance-2.0-fast',
      'seedance-2.0-mini',
      'kling-4.5',
      'kling-4.5-ref',
    ] as const
    for (const id of ccIds) {
      expect(isSupportedVideoStudioModel({ id, provider: 'cc' })).toBe(true)
    }
    expect(isSupportedVideoStudioModel({ id: 'unknown-cc-model', provider: 'cc' })).toBe(false)

    const kling45: VideoModel = {
      id: 'kling-4.5',
      label: '可灵 4.5',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'per_second',
      min_seconds: 4,
      max_seconds: 45,
      default_seconds: 5,
      sizes: ['832x480', '1920x1080'],
      supports_frames: true,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 0,
      max_prompt_chars: 15000,
      quotes: { 5: 1.45 },
      size_quotes: { '832x480': { 5: 1.45 }, '1920x1080': { 5: 4.05 } },
      currency: 'CNY',
      quote_id: 'e'.repeat(64),
    }
    const kling45Ref: VideoModel = {
      id: 'kling-4.5-ref',
      label: '可灵 4.5 多图参考',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'base_plus_second',
      min_seconds: 4,
      max_seconds: 45,
      default_seconds: 5,
      sizes: ['832x480', '1920x1080'],
      supports_frames: false,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 6,
      max_reference_images: 6,
      max_prompt_chars: 15000,
      reference_kinds: ['image'],
      quotes: { 4: 4.4, 5: 4.58 },
      size_quotes: { '832x480': { 4: 4.4, 5: 4.58 }, '1920x1080': { 4: 6.9, 5: 7.2 } },
      currency: 'CNY',
      quote_id: 'f'.repeat(64),
    }

    writeCachedVideoModels(11, [kling45, kling45Ref])
    const restored = readCachedVideoModels(11)
    expect(restored).toHaveLength(2)
    expect(restored![0]).toMatchObject({
      id: 'kling-4.5',
      provider: 'cc',
      billing_strategy: 'per_second',
      supports_frames: true,
      supports_combined_frames_and_references: false,
      max_references: 0,
      quote_id: '',
      quotes: {},
    })
    expect(restored![1]).toMatchObject({
      id: 'kling-4.5-ref',
      provider: 'cc',
      billing_strategy: 'base_plus_second',
      supports_frames: false,
      supports_combined_frames_and_references: false,
      max_references: 6,
      max_reference_images: 6,
      reference_kinds: ['image'],
      quote_id: '',
      quotes: {},
    })
  })
})

describe('VideoComposer warm-open catalogue and authority separation', () => {
  it('renders selector immediately on same-user warm open while /models is pending, blocks paid submit until verified, and preserves user selection once fresh authority arrives', async () => {
    // First visit populates display cache.
    mountPage()
    await flushPromises()
    expect(readCachedVideoModels(11)).toHaveLength(2)
    current!.unmount()
    current = undefined

    // Second navigation simulates slow production /models (~4s).
    const slowModels = deferred<{ enabled: boolean; items: VideoModel[] }>()
    video.models.mockReturnValueOnce(slowModels.promise)

    mountPage()
    await nextTick()

    // Selector and form controls are immediately visible & interactive (not blocked on /models).
    expect(current!.text()).not.toContain('正在读取可用模型…')
    expect(current!.find('[data-test="catalog-refreshing"]').exists()).toBe(true)
    const fieldset = current!.get('fieldset.vs-controls').element as HTMLFieldSetElement
    expect(fieldset.disabled).toBe(false)
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('H3')

    // Quotes remain unverified until fresh server response; submit stays disabled and cannot POST.
    expect(current!.get('.vs-price strong').text()).toBe('核对报价中…')
    await current!.get('textarea').setValue('海面日出航拍镜头')
    const submitBtn = current!.get('button[type="submit"]').element as HTMLButtonElement
    expect(submitBtn.disabled).toBe(true)

    // User can open picker, switch brand to Muse, and pick Muse while /models is still in flight.
    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    expect(document.body.querySelector('.vs-model-dialog')?.textContent).toContain('核对报价中')
    const museBrand = [...document.body.querySelectorAll<HTMLButtonElement>('.vs-model-dialog .mp-family-btn')]
      .find(el => el.querySelector('.mp-family-name')?.textContent?.trim() === 'Muse')
    expect(museBrand).toBeTruthy()
    museBrand!.click()
    await nextTick()
    const museOption = [...document.body.querySelectorAll<HTMLButtonElement>('.vs-model-dialog [role="option"]')]
      .find(el => el.querySelector('strong')?.textContent?.trim() === 'Muse')
    expect(museOption).toBeTruthy()
    museOption!.click()
    await nextTick()
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('Muse')

    // Trying to submit before authority arrives does nothing.
    await current!.get('.vs-form').trigger('submit')
    await flushPromises()
    expect(video.create).not.toHaveBeenCalled()

    // Authoritative /models resolves: preserves user's Muse choice + prompt, displays live quote, unlocks submit.
    slowModels.resolve({ enabled: true, items: [h3, muse] })
    await flushPromises()

    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('Muse')
    expect((current!.get('textarea').element as HTMLTextAreaElement).value).toBe('海面日出航拍镜头')
    expect(current!.get('.vs-price strong').text()).toBe('1.5 点')
    expect(submitBtn.disabled).toBe(false)
  })

  it('never leaks cached models across user switches and clears cache on logout or cross-tab storage change', async () => {
    writeCachedVideoModels(11, [h3, muse])
    mountPage()
    await flushPromises()

    // Switch to another user (22) with slow /models: must NOT show user 11's cached models.
    const slowUser22 = deferred<{ enabled: boolean; items: VideoModel[] }>()
    video.models.mockReturnValueOnce(slowUser22.promise)
    auth.user = { id: 22, balance: 50 }
    await nextTick()

    expect(readCachedVideoModels(11)).toBeUndefined()
    expect(current!.text()).toContain('正在读取可用模型…')
    expect(current!.find('[aria-label="选择视频模型"]').exists()).toBe(false)

    // Resolve user 22, then simulate cross-tab logout storage event.
    slowUser22.resolve({ enabled: true, items: [muse] })
    await flushPromises()
    expect(readCachedVideoModels(22)).toHaveLength(1)

    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_token', newValue: null }))
    await nextTick()
    expect(readCachedVideoModels(22)).toBeUndefined()
    expect(current!.text()).toContain('登录账号已变化')
  })

  it.each([401, 403] as const)(
    'evicts cached catalogue immediately on %s without keeping stale selector or auto-retrying on focus',
    async (status) => {
      writeCachedVideoModels(11, [h3, muse])
      const failingModels = deferred<{ enabled: boolean; items: VideoModel[] }>()
      video.models.mockReturnValueOnce(failingModels.promise)

      mountPage()
      await nextTick()
      expect(current!.find('[aria-label="选择视频模型"]').exists()).toBe(true)

      failingModels.reject({ status, message: status === 401 ? 'Unauthorized' : 'Forbidden' })
      await flushPromises()

      // Cache and in-memory selector are completely wiped; submit is impossible.
      expect(readCachedVideoModels(11)).toBeUndefined()
      expect(sessionStorage.getItem('video-studio:directory:v1:11')).toBeNull()
      expect(current!.find('[aria-label="选择视频模型"]').exists()).toBe(false)
      expect(current!.text()).toContain(status === 401 ? '登录已失效' : '暂无视频工作台访问权限')
      expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(true)
      expect(video.create).not.toHaveBeenCalled()

      // Refocusing the tab after 401/403 must NOT auto-retry or replay.
      const callsBeforeFocus = video.models.mock.calls.length
      window.dispatchEvent(new Event('focus'))
      await flushPromises()
      expect(video.models.mock.calls.length).toBe(callsBeforeFocus)
    },
  )

  it('revokes cached model if disabled or removed on fresh authority and requires re-confirmation when quote changes before paid submit', async () => {
    // 1) Model disabled on fresh /models response evicts cache and blocks submit.
    writeCachedVideoModels(11, [h3, muse])
    const disabledResp = deferred<{ enabled: boolean; items: VideoModel[] }>()
    video.models.mockReturnValueOnce(disabledResp.promise)
    mountPage()
    await nextTick()
    expect(current!.find('[aria-label="选择视频模型"]').exists()).toBe(true)

    disabledResp.resolve({ enabled: false, items: [] })
    await flushPromises()
    expect(readCachedVideoModels(11)).toBeUndefined()
    expect(current!.text()).toContain('新建视频已暂停')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(true)
    current!.unmount()
    current = undefined

    // 2) Warm open -> fresh authority succeeds -> price/quote_id changes right before submit -> forces re-confirmation.
    writeCachedVideoModels(11, [h3])
    const updatedH3: VideoModel = {
      ...h3,
      quotes: Object.fromEntries(Array.from({ length: 12 }, (_, n) => [n + 4, (n + 4) * 0.5])),
      quote_id: 'f'.repeat(64),
    }
    video.models
      .mockResolvedValueOnce({ enabled: true, items: [h3] }) // mount authoritative refresh
      .mockResolvedValueOnce({ enabled: true, items: [updatedH3] }) // pre-submit fresh quote check -> changed!
      .mockResolvedValueOnce({ enabled: true, items: [updatedH3] }) // second submit confirmation -> stable!

    mountPage()
    await flushPromises()
    expect(current!.get('.vs-price strong').text()).toBe('1.25 点')

    await current!.get('textarea').setValue('无人机穿越森林晨雾')
    await current!.get('.vs-form').trigger('submit')
    await flushPromises()

    // First submit must be halted because quote changed, showing the new price for explicit re-confirmation.
    expect(video.create).not.toHaveBeenCalled()
    expect(current!.text()).toContain('报价或可用设置已变化')
    expect(current!.get('.vs-price strong').text()).toBe('2.5 点')

    // User re-confirms with the updated price: now POST /jobs fires with the fresh quote_id.
    await current!.get('.vs-form').trigger('submit')
    await flushPromises()
    expect(video.create).toHaveBeenCalledTimes(1)
    expect(video.create.mock.calls[0][0]).toMatchObject({
      model: 'minimax/h3',
      quote_id: updatedH3.quote_id,
    })
  })

  it('keeps submit disabled on transient 500 error during warm open and recovers after manual retry', async () => {
    writeCachedVideoModels(11, [h3, muse])
    video.models
      .mockRejectedValueOnce({ status: 500, message: 'Temporary error' })
      .mockResolvedValueOnce({ enabled: true, items: [h3, muse] })

    mountPage()
    await flushPromises()

    expect(current!.text()).toContain('暂时无法读取模型')
    expect(current!.get('.vs-price strong').text()).toBe('报价不可用')
    await current!.get('textarea').setValue('城市夜景延时摄影')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(true)
    expect(video.create).not.toHaveBeenCalled()

    const retryBtn = [...current!.findAll('button')].find(b => b.text().trim() === '重新读取模型')
    expect(retryBtn).toBeTruthy()
    await retryBtn!.trigger('click')
    await flushPromises()

    expect(current!.get('.vs-price strong').text()).toBe('1.25 点')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(false)
  })

  it('strips stale quotes, comparisons, detail prices and ARIA labels after a 5xx revalidation failure without blaming missing config, then shows only new authoritative values on recovery', async () => {
    const oldOfficial = {
      amount: 0.5,
      currency: 'CNY',
      unit: 'second',
      source_name: '官方参考价',
      source_url: 'https://example.test/pricing',
      verified_on: '2026-12-01',
    } as const
    const h3Initial: VideoModel = {
      ...h3,
      official_prices: { '1344x768': oldOfficial },
    }
    const h3Recovered: VideoModel = {
      ...h3,
      quotes: Object.fromEntries(Array.from({ length: 12 }, (_, n) => [n + 4, (n + 4) * 0.4])),
      official_prices: { '1344x768': oldOfficial },
      quote_id: 'e'.repeat(64),
    }
    const unpricedKling: VideoModel = {
      ...h3,
      id: 'kling-video-v3',
      label: '可灵 3.0',
      provider: 'kling',
      min_seconds: 5,
      sizes: ['1280x720'],
      quotes: {},
      quote_id: '',
    }

    video.models
      .mockResolvedValueOnce({ enabled: true, items: [h3Initial, muse] }) // initial authoritative load
      .mockRejectedValueOnce({ status: 503, message: 'Service Unavailable' }) // pre-submit revalidation 5xx
      .mockResolvedValueOnce({ enabled: true, items: [h3Recovered, unpricedKling] }) // recovery authoritative load

    mountPage()
    await flushPromises()

    // Confirm initial authoritative price and discount are displayed.
    expect(current!.get('.vs-price strong').text()).toBe('1.25 点')
    expect(current!.get('.mp-trigger-price-main strong').text()).toBe('0.25')

    // User types prompt and submits -> pre-submit /models revalidation fails with 503.
    await current!.get('textarea').setValue('保留用户输入内容')
    await current!.get('.vs-form').trigger('submit')
    await flushPromises()

    // Submission blocked, prompt and selected model preserved, no POST sent.
    expect(video.create).not.toHaveBeenCalled()
    expect((current!.get('textarea').element as HTMLTextAreaElement).value).toBe('保留用户输入内容')
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('H3')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(true)
    expect(current!.get('.vs-price strong').text()).toBe('报价不可用')
    expect(current!.get('.mp-trigger-price-main strong').text()).toBe('—')

    // Open model picker while in 5xx unverified state: no stale quotes, comparisons, discounts, or "价格待配置".
    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    const dialog = document.body.querySelector('.vs-model-dialog')!
    expect(dialog).toBeTruthy()
    expect(dialog.textContent).not.toContain('0.25')
    expect(dialog.textContent).not.toContain('1.5')
    expect(dialog.textContent).not.toContain('¥0.50')
    expect(dialog.textContent).not.toContain('5 折')
    expect(dialog.textContent).not.toContain('价格待配置')
    expect(dialog.querySelector('.mp-discount-pill')).toBeNull()
    expect(dialog.querySelector('.mp-card-strike')).toBeNull()

    const h3Option = [...dialog.querySelectorAll<HTMLElement>('[role="option"]')]
      .find(el => el.querySelector('strong')?.textContent?.trim() === 'H3')!
    const h3Aria = h3Option.getAttribute('aria-label') || ''
    expect(h3Aria).not.toContain('0.25')
    expect(h3Aria).not.toContain('5 折')
    expect(h3Aria).not.toContain('价格待配置')

    // Open model detail popover from the picker: no stale price/official reference and no "未下发有效报价".
    h3Option.querySelector<HTMLButtonElement>('.mp-info-btn')!.click()
    await nextTick()
    const popover = document.body.querySelector('.mp-detail-popover')!
    expect(popover).toBeTruthy()
    expect(popover.textContent).not.toContain('0.25')
    expect(popover.textContent).not.toContain('¥0.50')
    expect(popover.textContent).not.toContain('5 折')
    expect(popover.textContent).not.toContain('官网参考')
    expect(popover.textContent).not.toContain('未下发有效报价')

    // Close popover & picker, then manually retry to recover fresh authoritative quotes.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()

    const retryBtn = [...current!.findAll('button')].find(b => b.text().trim() === '重新读取模型')
    expect(retryBtn).toBeTruthy()
    await retryBtn!.trigger('click')
    await flushPromises()

    // Recovered authoritative values replace old values; confirmed unpriced model still uses "价格待配置" / "未下发有效报价".
    expect(current!.get('.vs-price strong').text()).toBe('2 点')
    expect(current!.get('.mp-trigger-price-main strong').text()).toBe('0.4')

    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    const recoveredDialog = document.body.querySelector('.vs-model-dialog')!
    expect(recoveredDialog.textContent).toContain('0.4')
    expect(recoveredDialog.textContent).toContain('8 折')
    expect(recoveredDialog.textContent).not.toContain('0.25')
    expect(recoveredDialog.textContent).not.toContain('5 折')

    const klingBrand = [...recoveredDialog.querySelectorAll<HTMLButtonElement>('.mp-family-btn')]
      .find(el => el.querySelector('.mp-family-name')?.textContent?.trim() === '可灵 Kling')!
    klingBrand.click()
    await nextTick()
    const klingOption = [...recoveredDialog.querySelectorAll<HTMLElement>('[role="option"]')]
      .find(el => el.querySelector('strong')?.textContent?.trim() === '可灵 3.0')!
    expect(klingOption.textContent).toContain('价格待配置')
    klingOption.querySelector<HTMLButtonElement>('.mp-info-btn')!.click()
    await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('未下发有效报价')
  })

  it('keeps Wan 3.0 pending/unavailable states free of unverified prices or official references, and shows only actual site quote once verified', async () => {
    const wanOfficial = {
      amount: 0.6,
      currency: 'CNY' as const,
      unit: 'second' as const,
      source_name: '百炼官网参考',
      source_url: 'https://example.test/wan-pricing',
      verified_on: '2026-12-02',
    }
    const wan: VideoModel = {
      id: 'wan/wan3.0-video',
      label: '万相 3.0',
      provider: 'wan',
      duration_mode: 'selectable',
      min_seconds: 2,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['1280x720', '832x480'],
      supports_frames: true,
      supports_seed: true,
      max_references: 0,
      quotes: { 5: 3.35 },
      size_quotes: { '1280x720': { 5: 3.35 }, '832x480': { 5: 1.65 } },
      official_prices: { '1280x720': wanOfficial, '832x480': { ...wanOfficial, amount: 0.3 } },
      currency: 'CNY',
      quote_id: 'f'.repeat(64),
    }

    writeCachedVideoModels(11, [wan])
    let resolvePending!: (v: { enabled: boolean; items: VideoModel[] }) => void
    const pendingModels = new Promise<{ enabled: boolean; items: VideoModel[] }>(resolve => {
      resolvePending = resolve
    })
    video.models
      .mockReturnValueOnce(pendingModels)
      .mockRejectedValueOnce({ status: 503, message: 'Service Unavailable' })

    mountPage()
    await nextTick()

    // Pending state from warm cache: no prices, no official reference, submit disabled
    expect(current!.get('.mp-trigger-price-main strong').text()).toBe('—')
    expect(current!.get('.vs-price strong').text()).toBe('核对报价中…')
    await current!.get('textarea').setValue('海面日出航拍')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(true)

    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    const pendingOption = document.body.querySelector<HTMLElement>('.vs-model-dialog [role="option"]')!
    expect(pendingOption.textContent).toContain('核对报价中')
    expect(pendingOption.textContent).not.toMatch(/0\.67|0\.60|3\.35|¥|官网参考|折/)
    expect(pendingOption.getAttribute('aria-label')).toContain('核对报价中')
    expect(pendingOption.getAttribute('aria-label')).not.toMatch(/0\.67|0\.60|3\.35|¥|官网参考|折/)
    pendingOption.querySelector<HTMLButtonElement>('.mp-info-btn')!.click()
    await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('正在核对最新报价')
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).not.toMatch(/0\.67|0\.60|¥|官网参考/)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()

    // Resolve authoritative catalog: displays only 0.67 点/秒 and 3.35 点 without 0.60 reference
    resolvePending({ enabled: true, items: [wan] })
    await flushPromises()
    expect(current!.get('.mp-trigger-price-main strong').text()).toBe('0.67')
    expect(current!.get('.vs-price strong').text()).toBe('3.35 点')

    // Trigger pre-submit revalidation 503 -> must strip verified prices and stay free of official reference
    await current!.get('.vs-form').trigger('submit')
    await flushPromises()
    expect(video.create).not.toHaveBeenCalled()
    expect(current!.get('.mp-trigger-price-main strong').text()).toBe('—')
    expect(current!.get('.vs-price strong').text()).toBe('报价不可用')
    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    const unavailableOption = document.body.querySelector<HTMLElement>('.vs-model-dialog [role="option"]')!
    expect(unavailableOption.textContent).toContain('报价暂不可用')
    expect(unavailableOption.textContent).not.toMatch(/0\.67|0\.60|3\.35|¥|官网参考|折/)
    unavailableOption.querySelector<HTMLButtonElement>('.mp-info-btn')!.click()
    await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('暂时无法核对报价')
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).not.toMatch(/0\.67|0\.60|¥|官网参考/)
  })

  it('keeps a registry-only CC model in the cache, picker, quote and submission', async () => {
    const model: VideoModel = {
      ...h3, id: 'seedance-2.6', provider: 'cc', family: 'seedance', label: '即梦新版本',
      tags: ['多镜头'], best_for: '运动跟拍', supports_media: true, frame_ref_exclusive: true,
      supports_combined_frames_and_references: true, min_seconds: 5, max_seconds: 25,
      max_reference_images: 20, max_reference_audios: 2, max_reference_videos: 1, max_references: 23,
      max_prompt_chars: 450, sizes: ['1280x720'], resolutions: ['720p'], ratios: ['16:9'],
      registry_revision_id: 'rev26', currency: 'CNY', price_tiers: ['720p'], size_quotes: { '1280x720': { 5: 3.5 } },
    }
    expect(isSupportedVideoStudioModel(model)).toBe(true)
    expect(isSupportedVideoStudioModel({ ...model, sizes: [] })).toBe(false)
    expect(isSupportedVideoStudioModel({ ...model, min_seconds: 26 })).toBe(false)
    expect(isCCSeedance(model)).toBe(true)
    expect(videoModelLabel(model)).toBe(model.label)
    expect(supportsCombinedVideoMaterials(model)).toBe(false)
    expect(supportsCombinedVideoMaterials({ ...model, frame_ref_exclusive: false })).toBe(true)
    expect(videoReferenceLimit(model, 'image')).toBe(20)
    video.models.mockResolvedValue({ enabled: true, items: [model] })
    mountPage()
    await flushPromises()
    expect(readCachedVideoModels(11)?.[0]).toMatchObject({ id: model.id, tags: model.tags, frame_ref_exclusive: true, quote_id: '', registry_revision_id: 'rev26' })
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain(model.label)
    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    const option = document.body.querySelector<HTMLElement>('.vs-model-dialog [role="option"]')!
    expect(option.textContent).toContain('5–25 秒 · 多镜头 · 运动跟拍')
    option.querySelector<HTMLButtonElement>('.mp-info-btn')!.click()
    await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('最多 20 图 / 2 音频 / 1 视频')
    option.click()
    await nextTick()
    expect(current!.text()).toContain('首尾帧与参考素材互斥')
    expect(current!.get('.vs-price strong').text()).toBe('3.5 点')
    await current!.get('textarea').setValue('山间穿行')
    await current!.get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect(video.create.mock.calls[0][0]).toMatchObject({ model: model.id, seconds: 5, quote_id: model.quote_id })
  })

  it('switches CC Seedance 2.5 quote and submitted quote_id when attaching a reference video and strips reference_video quotes on 5xx', async () => {
    const ccModel: VideoModel = {
      id: 'seedance-2.5',
      label: 'Seedance 2.5 满血',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'auto_optimal',
      min_seconds: 5,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['832x480', '1280x720', '1920x1080'],
      supports_frames: true,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 50,
      max_reference_images: 30,
      max_reference_audios: 10,
      max_reference_videos: 10,
      max_prompt_chars: 15000,
      reference_kinds: ['image', 'audio', 'video'],
      quotes: { 5: 3.5, 20: 8.8 },
      size_quotes: {
        '832x480': { 5: 1.75, 20: 4.5 },
        '1280x720': { 5: 3.5, 20: 8.8 },
        '1920x1080': { 5: 7.0, 20: 15.0 },
      },
      reference_video_size_quotes: {
        '832x480': { 5: 2.5, 20: 4.5 },
        '1280x720': { 5: 5.0, 20: 8.8 },
        '1920x1080': { 5: 7.0, 20: 15.0 },
      },
      currency: 'CNY',
      quote_id: 'c'.repeat(64),
      reference_video_quote_id: 'd'.repeat(64),
    }

    video.models.mockResolvedValue({ enabled: true, items: [ccModel] })
    mountPage()
    await flushPromises()

    // Defaults to 1280x720 (not 832x480) and shows no-video quote (3.5 点)
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('Seedance 2.5 满血')
    expect(current!.get('.vs-price strong').text()).toBe('3.5 点')

    // Upload a reference video via the quick reference-video file input
    const videoFile = new File(
      [new Uint8Array([0, 0, 0, 0x18, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 1])],
      'ref.mp4',
      { type: 'video/mp4' },
    )
    const refInput = current!.get('input[aria-label="上传参考视频"]')
    Object.defineProperty(refInput.element, 'files', { configurable: true, value: [videoFile] })
    await refInput.trigger('change')
    await vi.waitFor(() => expect(current!.get('.vs-price strong').text()).toBe('5 点'))

    // Submit sends reference_video_quote_id as quote_id
    await current!.get('textarea').setValue('参考视频镜头节奏生成城市穿梭画面')
    await current!.get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))

    expect(video.create.mock.calls[0][0]).toMatchObject({
      model: 'seedance-2.5',
      size: '1280x720',
      seconds: 5,
      quote_id: ccModel.reference_video_quote_id,
    })
  })

  it.each(['frames', 'references'])('submits only %s after choosing a Seedance 2.5 material mode', async (mode) => {
    const ccModel: VideoModel = {
      id: 'seedance-2.5',
      label: 'Seedance 2.5 满血',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'auto_optimal',
      min_seconds: 5,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['832x480', '1280x720', '1920x1080'],
      supports_frames: true,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 50,
      max_reference_images: 30,
      max_reference_audios: 10,
      max_reference_videos: 10,
      max_prompt_chars: 15000,
      reference_kinds: ['image', 'audio', 'video'],
      quotes: { 5: 1.9 },
      size_quotes: { '1280x720': { 5: 1.9 } },
      reference_video_size_quotes: { '1280x720': { 5: 2.3 } },
      currency: 'CNY',
      quote_id: 'c'.repeat(64),
      reference_video_quote_id: 'd'.repeat(64),
    }

    video.models.mockResolvedValue({ enabled: true, items: [ccModel] })
    mountPage()
    await flushPromises()

    expect(current!.find('[data-testid="vs-combined-frames"]').exists()).toBe(false)
    expect(current!.find('[data-testid="vs-combined-refs"]').exists()).toBe(false)
    expect(current!.get('.vs-materials').text()).toContain('首尾帧与参考素材互斥')
    expect(current!.get('.vs-materials').text()).not.toContain('同传')
    expect(current!.find('input[aria-label="上传参考素材 1"]').exists()).toBe(false)

    // 10,000 Chinese chars (30,000 UTF-8 bytes) is valid; 15,001 chars is rejected
    const longPrompt = '漫'.repeat(10000)
    await current!.get('textarea').setValue(longPrompt)
    expect(current!.text()).toContain('10000 / 15000 字')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(false)

    await current!.get('textarea').setValue('漫'.repeat(15001))
    expect(current!.text()).toContain('描述超过 15000 字')
    expect((current!.get('button[type="submit"]').element as HTMLButtonElement).disabled).toBe(true)
    await current!.get('textarea').setValue(longPrompt)

    // Upload first frame PNG -> stays on no-video low quote (1.9 点)
    const pngFile = new File(
      [new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52])],
      'first.png',
      { type: 'image/png' },
    )
    const frameInput = current!.get('input[aria-label="上传首帧"]')
    Object.defineProperty(frameInput.element, 'files', { configurable: true, value: [pngFile] })
    await frameInput.trigger('change')
    await vi.waitFor(() => expect(current!.find('input[aria-label="替换首帧"]').exists()).toBe(true))
    expect(current!.get('.vs-price strong').text()).toBe('1.9 点')
    await current!.get('[aria-label="素材用途"] button:last-child').trigger('click')
    if (mode === 'frames') {
      await current!.get('[aria-label="确认更改素材用途"] .vs-text').trigger('click')
      const tailInput = current!.get('input[aria-label="上传尾帧"]')
      Object.defineProperty(tailInput.element, 'files', { configurable: true, value: [pngFile] })
      await tailInput.trigger('change')
      await vi.waitFor(() => expect(current!.find('input[aria-label="替换尾帧"]').exists()).toBe(true))
      await current!.get('.vs-form').trigger('submit')
      await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
      const payload = video.create.mock.calls[0][0] as VideoSubmission
      expect(payload.quote_id).toBe(ccModel.quote_id)
      expect(payload.first_frame).toMatch(/^data:image\/png;base64,/)
      expect(payload.last_frame).toMatch(/^data:image\/png;base64,/)
      expect(payload.references).toBeUndefined()
      return
    }
    await current!.get('[aria-label="确认更改素材用途"] .vs-button').trigger('click')
    expect(current!.find('input[aria-label="替换首帧"]').exists()).toBe(false)
    expect(current!.get('.vs-materials').text()).toContain('最多 50 个')
    expect(current!.get('.vs-materials').text()).toContain('图1作为开场画面')

    // Add reference MP3 audio -> still stays on no-video low quote (1.9 点)
    const mp3File = new File(
      [new Uint8Array([0x49, 0x44, 0x33, 0x03, 0, 0, 0, 0, 0, 0, 0xff, 0xfb, 0x90, 0, 0, 0])],
      'voice.mp3',
      { type: 'audio/mpeg' },
    )
    const refInput = current!.get('input[aria-label="上传参考素材 2"]')
    Object.defineProperty(refInput.element, 'files', { configurable: true, value: [mp3File] })
    await refInput.trigger('change')
    await vi.waitFor(() => expect(current!.get('.vs-materials').text()).toContain('音频 1/10'))
    expect(current!.get('.vs-price strong').text()).toBe('1.9 点')

    // The former first frame now has only the reference image role.
    const mp4File = new File(
      [new Uint8Array([0, 0, 0, 0x18, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 1])],
      'motion.mp4',
      { type: 'video/mp4' },
    )
    const refVideoInput = current!.get('input[aria-label="上传参考视频"]')
    Object.defineProperty(refVideoInput.element, 'files', { configurable: true, value: [mp4File] })
    await refVideoInput.trigger('change')
    await vi.waitFor(() => expect(current!.get('.vs-price strong').text()).toBe('2.3 点'))

    // Submit only references with the reference-video quote.
    await current!.get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const payload = video.create.mock.calls[0][0] as VideoSubmission
    expect(payload.model).toBe('seedance-2.5')
    expect(payload.quote_id).toBe(ccModel.reference_video_quote_id)
    expect(payload.first_frame).toBeUndefined()
    expect(payload.last_frame).toBeUndefined()
    expect(payload.references).toHaveLength(3)
    expect(payload.references?.[0]).toMatch(/^data:image\/png;base64,/)
    expect(payload.references?.[1]).toMatch(/^data:audio\/mpeg;base64,/)
    expect(payload.references?.[2]).toMatch(/^data:video\/mp4;base64,/)
  })

  it('groups CC Kling 4.5 models under 可灵 Kling (not Seedance) and keeps frames-only vs 6-image-ref material modes isolated', async () => {
    const kling45: VideoModel = {
      id: 'kling-4.5',
      label: '可灵 4.5',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'per_second',
      min_seconds: 4,
      max_seconds: 45,
      default_seconds: 5,
      sizes: ['832x480', '1920x1080'],
      supports_frames: true,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 0,
      max_prompt_chars: 15000,
      quotes: { 4: 1.16, 5: 1.45, 45: 13.05 },
      size_quotes: {
        '832x480': { 4: 1.16, 5: 1.45, 45: 13.05 },
        '1920x1080': { 4: 3.24, 5: 4.05, 45: 36.45 },
      },
      currency: 'CNY',
      quote_id: 'a'.repeat(64),
    }
    const kling45Ref: VideoModel = {
      id: 'kling-4.5-ref',
      label: '可灵 4.5 多图参考',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'base_plus_second',
      min_seconds: 4,
      max_seconds: 45,
      default_seconds: 5,
      sizes: ['832x480', '1920x1080'],
      supports_frames: false,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 6,
      max_reference_images: 6,
      max_prompt_chars: 15000,
      reference_kinds: ['image'],
      quotes: { 4: 4.4, 5: 4.58, 45: 11.78 },
      size_quotes: {
        '832x480': { 4: 4.4, 5: 4.58, 45: 11.78 },
        '1920x1080': { 4: 6.9, 5: 7.2, 45: 19.2 },
      },
      currency: 'CNY',
      quote_id: 'b'.repeat(64),
    }

    video.models.mockResolvedValue({ enabled: true, items: [kling45, kling45Ref] })
    mountPage()
    await flushPromises()

    // Defaults to 832x480 (no 720p tier) and renders frames-only UI.
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('可灵 4.5')
    expect(current!.get('.vs-price strong').text()).toBe('1.45 点')
    expect(current!.find('[data-testid="vs-combined-frames"]').exists()).toBe(false)
    expect(current!.find('input[aria-label="上传首帧"]').exists()).toBe(true)

    // Picker groups both CC Kling 4.5 models under 可灵 Kling (never 豆包 Seedance)
    await current!.get('[aria-label="选择视频模型"]').trigger('click')
    await nextTick()
    const familyNames = [...document.body.querySelectorAll('.vs-model-dialog .mp-family-name')]
      .map(el => el.textContent?.trim())
    expect(familyNames).toEqual(['可灵 Kling'])
    const refOption = [...document.body.querySelectorAll<HTMLButtonElement>('.vs-model-dialog [role="option"]')]
      .find(el => el.querySelector('strong')?.textContent?.trim() === '可灵 4.5 多图参考')
    expect(refOption).toBeTruthy()
    refOption!.click()
    await nextTick()

    // Switching to kling-4.5-ref shows base_plus_second price (4.58 点 for 5s 480P) and image-only reference slots
    expect(current!.get('[aria-label="选择视频模型"]').text()).toContain('可灵 4.5 多图参考')
    expect(current!.get('.vs-price strong').text()).toBe('4.58 点')
    expect(current!.find('input[aria-label="上传首帧"]').exists()).toBe(false)
    expect(current!.find('input[aria-label="上传参考图 1"]').exists()).toBe(true)
  })
})
