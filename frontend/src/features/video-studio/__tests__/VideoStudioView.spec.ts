import { clearStudioSession } from '@/features/studio-ui/sessionCache'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, reactive } from 'vue'
import VideoStudioView from '@/views/user/VideoStudioView.vue'
import VideoComposer from '@/features/video-studio/VideoComposer.vue'
import { createVideoPosterCache } from '../posterCache'
import type { VideoJob, VideoModel, VideoSubmission } from '@/features/video-studio/api'
import type { VideoSource } from '@/features/video-studio/source'

const { video, sources } = vi.hoisted(() => ({
  video: { models: vi.fn(), list: vi.fn(), get: vi.fn(), content: vi.fn(), poster: vi.fn(), create: vi.fn() },
  sources: { pendingImage: vi.fn(), readImage: vi.fn(), clearImage: vi.fn() },
}))
vi.mock('@/features/video-studio/api', async importOriginal => ({ ...await importOriginal<typeof import('@/features/video-studio/api')>(), videoStudio: video }))
vi.mock('@/features/video-studio/source', () => sources)
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
const auth = reactive<{ user: { id: number } | null; isAuthenticated: boolean }>({ user: { id: 11 }, isAuthenticated: true })
const h3: VideoModel = { id: 'minimax/h3', label: 'H3', provider: 'goodput', min_seconds: 4, max_seconds: 15, default_seconds: 5,
  sizes: ['1344x768', '768x1344'], supports_frames: true, supports_seed: false, max_references: 2,
  quotes: Object.fromEntries(Array.from({ length: 12 }, (_, n) => [n + 4, (n + 4) * .25])), currency: 'USD', quote_id: 'a'.repeat(64) }
const muse: VideoModel = { ...h3, id: 'muse-video', label: 'Muse', provider: 'muse', min_seconds: 6, max_seconds: 6, default_seconds: 6,
  supports_frames: false, sizes: ['16:9', '9:16'], currency: 'CNY', quote_id: 'b'.repeat(64) }
const museRich: VideoModel = {
  ...muse, duration_mode: 'automatic', max_references: 10, reference_kinds: ['image', 'video', 'audio', 'file'],
  muse_options: { resolution_max_bytes: 64, extra_max_bytes: 4096, timeout_max: 600, native_size_max_bytes: 64 },
}
const fast: VideoModel = { ...h3, id: 'minimax/h3-fast', label: 'H3 Fast', supports_seed: true, max_seconds: 15, quote_id: 'c'.repeat(64) }
const kling: VideoModel = { ...h3, id: 'kling-video-v3', label: '可灵 3.0', provider: 'kling', min_seconds: 5, sizes: ['1280x720', '720x1280'],
  max_references: 0, reference_kinds: ['image'], quotes: { 5: 1.6 }, quote_id: 'd'.repeat(64) }
const id = '126b7cb9-a15a-4fd1-b580-daedb64b9ab2'
const job = (other: Partial<VideoJob> = {}): VideoJob => ({ id, model: h3.id, status: 'queued', seconds: 5, size: '1344x768', created_at: '2026-11-20T18:22:01Z', ...other })
const png = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADElEQVR42mP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC'
const pngFile = (name = '真实图.png') => new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52])], name, { type: 'image/png' })
const pdfFile = (name = '脚本文档.pdf') => new File([new TextEncoder().encode('%PDF-1.4\n1 0 obj\n<<>>\nendobj\n')], name, { type: 'application/pdf' })
const mp4File = (name = '参考片段.mp4') => new File([new Uint8Array([0, 0, 0, 0x18, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 1])], name, { type: 'video/mp4' })
const jpg = new File([new Uint8Array([255, 216, 255, 224, 0, 16, 74, 70, 73, 70, 0, 1])], '结尾.jpg', { type: 'image/jpeg' })
const source: VideoSource = Object.freeze({ userId: 11, label: '生图作品 · 第 1 张' })
let current: ReturnType<typeof mount> | undefined
let desktop = true
function mountPage() {
  current = mount(VideoStudioView, {
    attachTo: document.body,
    global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } },
  })
  return current
}
const get = (css: string) => current!.get(css)
function button(label: string, area = 'body') {
  const element = [...document.querySelectorAll<HTMLButtonElement>(`${area} button`)].find(b => b.textContent?.trim() === label || b.getAttribute('aria-label') === label)
  if (!element) throw new Error(`缺少按钮：${label}`)
  return element
}
const form = () => get('.vs-form')
async function submit() { await form().trigger('submit'); await flushPromises() }
async function describeShot() { await get('textarea').setValue('镜头拉远，露出山谷。') }
const generate = () => get('button[type=submit]').element as HTMLButtonElement
async function click(label: string, area?: string) { button(label, area).click(); await flushPromises() }
async function chooseModel(label: string) {
  await get('[aria-label="选择视频模型"]').trigger('click')
  await nextTick()
  const findOption = () => [...document.querySelectorAll<HTMLButtonElement>('.vs-model-dialog [role="option"]')]
    .find(node => node.querySelector('strong')?.textContent?.trim() === label)
  let option = findOption()
  if (!option) {
    for (const brandBtn of document.querySelectorAll<HTMLButtonElement>('.vs-model-dialog .mp-family-btn')) {
      brandBtn.click()
      await nextTick()
      option = findOption()
      if (option) break
    }
  }
  if (!option) throw new Error(`缺少模型选项：${label}`)
  option.click()
  await flushPromises()
}
async function upload(label: string, file: File) {
  const input = get(`input[aria-label="${label}"]`)
  Object.defineProperty(input.element, 'files', { configurable: true, value: [file] })
  await input.trigger('change'); await vi.waitFor(() => expect(document.body.textContent).not.toContain('正在检查素材…'))
}
const modalShow = vi.fn(function (this: HTMLDialogElement) { this.setAttribute('open', '') })
const modalClose = vi.fn(function (this: HTMLDialogElement) { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) })
let createdUrl: ReturnType<typeof vi.fn>
let revokedUrl: ReturnType<typeof vi.fn>
beforeEach(() => {
  clearStudioSession()
  setActivePinia(createPinia())
  vi.resetAllMocks(); sessionStorage.clear(); desktop = true; auth.isAuthenticated = true; auth.user = { id: 11 }
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  Object.defineProperty(window, 'matchMedia', { configurable: true, value: (media: string) => ({ media, matches: media.includes('821px') && desktop, addEventListener() {}, removeEventListener() {} }) })
  vi.stubGlobal('IntersectionObserver', class {
    constructor(private readonly callback: IntersectionObserverCallback) {}
    observe(target: Element) { this.callback([{ target, isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver) }
    unobserve() {}
    disconnect() {}
  })
  Object.defineProperties(HTMLDialogElement.prototype, { showModal: { configurable: true, value: modalShow }, close: { configurable: true, value: modalClose } })
  modalShow.mockImplementation(function () { this.setAttribute('open', '') }); modalClose.mockImplementation(function () { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) })
  createdUrl = vi.fn((_blob: Blob) => `blob:studio-${createdUrl.mock.calls.length}`); revokedUrl = vi.fn()
  Object.defineProperties(URL, { createObjectURL: { configurable: true, value: createdUrl }, revokeObjectURL: { configurable: true, value: revokedUrl } })
  sources.pendingImage.mockReturnValue(null); video.models.mockResolvedValue({ enabled: true, items: [h3, muse, fast] }); video.list.mockResolvedValue({ items: [] })
  video.create.mockImplementation(async (body: VideoSubmission) => job({ id: body.request_id, model: body.model, seconds: body.seconds ?? 6 }))
  video.get.mockImplementation(async (key: string) => job({ id: key }))
})
afterEach(() => { current?.unmount(); current = undefined; document.body.replaceChildren(); vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers() })

describe('创作栏：能力、素材和原图归属', () => {
  it('预留模式卡、表单与六张封面，仅为上次明确无数字人模型的账号跳过模式占位', async () => {
    video.list.mockReturnValue(new Promise(() => {}))
    let resolveModels!: (data: { enabled: boolean; items: VideoModel[] }) => void
    video.models.mockReturnValueOnce(new Promise(resolve => { resolveModels = resolve }))
    const first = mountPage()
    await nextTick()
    expect(first.findAll('.wb-mode-tabs-skel .wb-mode-tab-skel')).toHaveLength(2)
    expect(first.get('.vs-form-skel').text()).toContain('正在读取可用模型')
    resolveModels({ enabled: true, items: [h3] })
    await flushPromises()
    expect(first.findAll('.vs-cards .wb-skel-card')).toHaveLength(6)
    await vi.waitFor(() => expect(first.find('.wb-mode-tabs').exists()).toBe(false))
    first.unmount()
    sessionStorage.clear()
    video.models.mockReturnValue(new Promise(() => {}))
    const warm = mountPage()
    expect(warm.find('.wb-mode-tabs-skel').exists()).toBe(false)
    warm.unmount()
    auth.user = { id: 12 }
    expect(mountPage().find('.wb-mode-tabs-skel').exists()).toBe(true)
  })

  it('H3 与可灵分别报价，不展示内部渠道；可灵可提交完整首尾帧', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [{ ...h3, provider: 'h3' }, kling] })
    mountPage(); await flushPromises()
    expect(get('.vs-price').text()).toContain('最高冻结')
    expect(get('.vs-price strong').text()).toBe('1.25 点')
    await chooseModel('可灵 3.0')
    expect(get('.vs-price').text()).toContain('预计消耗')
    expect(get('.vs-price strong').text()).toBe('1.6 点')
    expect(current!.find('.mp-discount-pill').exists()).toBe(false)
    expect(current!.text()).not.toMatch(/GoodPut|WorkBuddy/)
    expect(current!.find('[aria-label="素材用途"]').exists()).toBe(false)
    expect(current!.find('[aria-label="随机种子"]').exists()).toBe(false)
    const start = get('input[aria-label="上传首帧"]')
    const end = get('input[aria-label="上传尾帧"]')
    expect((end.element as HTMLInputElement).disabled).toBe(true)
    expect((start.element as HTMLInputElement).disabled).toBe(false)
    await upload('上传首帧', pngFile('首帧.png'))
    await upload('上传尾帧', pngFile('尾帧.png'))
    await get('textarea').setValue('平静的湖面逐渐泛起涟漪')
    expect(generate().disabled).toBe(false)
    await submit()
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect(video.create.mock.calls[0][0]).toMatchObject({ model: 'kling-video-v3', seconds: 5, quote_id: kling.quote_id,
      first_frame: expect.stringMatching(/^data:image\/png;base64,/), last_frame: expect.stringMatching(/^data:image\/png;base64,/) })
  })
  it('打开只读目录和元数据；示例填入草稿；点数随时长变化（Muse 自动时长无滑块）', async () => {
    mountPage(); await flushPromises()
    expect(current!.text()).toContain('还没有视频作品'); expect(get('.vs-price strong').text()).toBe('1.25 点')
    expect(video.create).not.toHaveBeenCalled(); expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
    await click('使用示例描述'); expect((get('textarea').element as HTMLTextAreaElement).value).toContain('蒸汽')
    await get('[aria-label="请求时长"]').setValue('7'); expect(get('.vs-price strong').text()).toBe('1.75 点')
    await chooseModel('Muse'); expect(get('.vs-price strong').text()).toBe('1.5 点')
    expect(current!.find('[aria-label="请求时长"]').exists()).toBe(false)
    expect(current!.text()).toContain('按默认档报价')
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('时长自动')
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')).toBeNull()
    expect(current!.text()).not.toContain('渠道自动')
    expect(current!.find('[aria-label="上传首帧"]').exists()).toBe(false); expect(current!.find('[aria-label="上传参考图 1"]').exists()).toBe(true)
    expect(video.create).not.toHaveBeenCalled()
  })
  it('Wan 仅展示当前档位本站单价与按时长实付，触发器/卡片/详情/ARIA 均不展示第二个官方参考价、折扣或空占位，且保留非 Wan 原有折扣', async () => {
    const wanOfficial = (amount: number) => ({
      amount,
      currency: 'CNY' as const,
      unit: 'second' as const,
      source_name: '百炼官网参考',
      source_url: 'https://example.test/wan-pricing',
      verified_on: '2026-12-02',
    })
    const h3Official = {
      amount: 0.5,
      currency: 'CNY' as const,
      unit: 'second' as const,
      source_name: 'H3 官网参考',
      source_url: 'https://example.test/h3-pricing',
      verified_on: '2026-12-02',
      comparison_material_modes: ['text', 'first_frame', 'first_last_frame'] as const,
    }
    const wan: VideoModel = {
      ...h3,
      id: 'wan/wan3.0-video',
      label: '万相 3.0',
      provider: 'wan',
      min_seconds: 2,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['1280x720', '832x480', '1920x1080'],
      max_references: 0,
      currency: 'CNY',
      quotes: { 5: 3.35, 6: 4.02 },
      size_quotes: {
        '1280x720': { 5: 3.35, 6: 4.02 },
        '832x480': { 5: 1.65, 6: 1.98 },
        '1920x1080': { 5: 6.65 },
      },
      official_prices: {
        '1280x720': wanOfficial(0.6),
        '832x480': wanOfficial(0.3),
        '1920x1080': wanOfficial(1.2),
      },
    }
    const h3WithDiscount: VideoModel = { ...h3, official_prices: { '1344x768': h3Official } }
    video.models.mockResolvedValue({ enabled: true, items: [wan, h3WithDiscount] })
    mountPage(); await flushPromises(); await describeShot()

    // 720P default: 0.67 点/秒 and 5s = 3.35 点, zero official reference / discount / placeholder
    expect(get('.vs-price').text()).toContain('最高冻结')
    expect(get('.vs-price strong').text()).toBe('3.35 点')
    expect(get('.mp-trigger-price-main strong').text()).toBe('0.67')
    expect(get('.mp-trigger-price-unit').text()).toBe('点/秒')
    expect(get('.vs-model-trigger').text()).not.toMatch(/0\.60|¥|折|官网参考/)
    expect(current!.find('.vs-price .mp-discount-pill').exists()).toBe(false)
    expect(current!.find('.mp-trigger .mp-discount-pill').exists()).toBe(false)
    expect(current!.find('.mp-trigger .mp-card-price-sub').exists()).toBe(false)

    // Trigger info popover for Wan 720P: only actual site quote, no 官网参考 row
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()
    const triggerPopover = document.body.querySelector('.mp-detail-popover')!
    expect(triggerPopover).toBeTruthy()
    expect(triggerPopover.textContent).toContain('0.67 点/秒')
    expect(triggerPopover.textContent).not.toMatch(/0\.60|¥|官网参考|百炼官网参考|折/)
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()

    // Open model picker: Wan card + ARIA + detail show only 0.67 点/秒; switching brand to MiniMax preserves H3 5 折 comparison
    await get('.vs-model-trigger').trigger('click'); await nextTick()
    const wanOption = [...document.body.querySelectorAll<HTMLElement>('.mp-dropdown [role="option"]')]
      .find(el => el.querySelector('.mp-card-name')?.textContent?.trim() === '万相 3.0')!
    expect(wanOption.querySelector('.mp-card-price-top strong')?.textContent).toBe('0.67')
    expect(wanOption.querySelector('.mp-card-price-top small')?.textContent).toBe('点/秒')
    expect(wanOption.querySelector('.mp-card-price-sub')).toBeNull()
    expect(wanOption.querySelector('.mp-card-strike')).toBeNull()
    expect(wanOption.querySelector('.mp-discount-pill')).toBeNull()
    expect(wanOption.textContent).not.toMatch(/0\.60|¥|官网参考|折/)
    const wanAria720 = wanOption.getAttribute('aria-label') || ''
    expect(wanAria720).toContain('0.67')
    expect(wanAria720).not.toMatch(/0\.60|¥|官网参考|折/)

    // Picker detail popover for Wan
    wanOption.querySelector<HTMLButtonElement>('.mp-info-btn')!.click(); await nextTick()
    const pickerWanPopover = document.body.querySelector('.mp-detail-popover')!
    expect(pickerWanPopover.textContent).toContain('0.67 点/秒')
    expect(pickerWanPopover.textContent).not.toMatch(/0\.60|¥|官网参考|百炼官网参考|折/)

    // Non-Wan H3 keeps its meaningful 5 折 card and detail reference after switching brand
    const minimaxBrand = [...document.body.querySelectorAll<HTMLButtonElement>('.mp-dropdown .mp-family-btn')]
      .find(el => el.querySelector('.mp-family-name')?.textContent?.trim() === 'MiniMax')!
    minimaxBrand.click(); await nextTick()
    const h3Option = [...document.body.querySelectorAll<HTMLElement>('.mp-dropdown [role="option"]')]
      .find(el => el.querySelector('.mp-card-name')?.textContent?.trim() === 'H3')!
    expect(h3Option.querySelector('.mp-card-strike')?.textContent).toBe('¥0.50/秒')
    expect(h3Option.querySelector('.mp-discount-pill')?.textContent).toBe('5 折')
    h3Option.querySelector<HTMLButtonElement>('.mp-info-btn')!.click(); await nextTick()
    const pickerH3Popover = document.body.querySelector('.mp-detail-popover')!
    expect(pickerH3Popover.textContent).toContain('官网参考')
    expect(pickerH3Popover.textContent).toContain('¥0.50/秒')
    expect(pickerH3Popover.textContent).toContain('5 折')

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()

    // Switch tier to 480P: trigger, footer, picker card, ARIA, and detail all sync to 0.33 点/秒 & 5s = 1.65 点
    const tierSelect = get('select[aria-label="清晰度"]')
    await tierSelect.setValue('480p')
    expect(get('.mp-trigger-price-main strong').text()).toBe('0.33')
    expect(get('.vs-price strong').text()).toBe('1.65 点')
    expect(generate().disabled).toBe(false)

    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('0.33 点/秒')
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).not.toMatch(/0\.30|0\.60|0\.67|¥|官网参考|折/)
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()

    await get('.vs-model-trigger').trigger('click'); await nextTick()
    const wanOption480 = [...document.body.querySelectorAll<HTMLElement>('.mp-dropdown [role="option"]')]
      .find(el => el.querySelector('.mp-card-name')?.textContent?.trim() === '万相 3.0')!
    expect(wanOption480.querySelector('.mp-card-price-top strong')?.textContent).toBe('0.33')
    expect(wanOption480.querySelector('.mp-card-price-sub')).toBeNull()
    expect(wanOption480.getAttribute('aria-label')).toContain('0.33')
    expect(wanOption480.getAttribute('aria-label')).not.toMatch(/0\.30|0\.60|0\.67|¥|官网参考|折/)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()

    // Duration 6s on 480P -> 1.98 点, unit rate stays 0.33 点/秒
    await get('[aria-label="请求时长"]').setValue('6')
    expect(get('.vs-price strong').text()).toBe('1.98 点')
    expect(get('.mp-trigger-price-main strong').text()).toBe('0.33')

    // Switch tier to 1080P at 6s (missing 6s quote): footer blocks submission, never borrows 480P/720P or official 1.20
    await tierSelect.setValue('1080p')
    expect(get('.vs-price strong').text()).toBe('报价不可用')
    expect(generate().disabled).toBe(true)
    expect(get('.mp-trigger-price-main strong').text()).toBe('—')
    expect(get('.mp-trigger-price').attributes('title')).toBe('当前档位暂无报价')
    await get('.vs-model-trigger').trigger('click'); await nextTick()
    const missingDurationCard = [...document.body.querySelectorAll<HTMLElement>('.mp-dropdown [role="option"]')]
      .find(el => el.querySelector('.mp-card-name')?.textContent?.trim() === '万相 3.0')!
    expect(missingDurationCard.textContent).toContain('价格待配置')
    expect(missingDurationCard.getAttribute('aria-label')).not.toMatch(/1\.33|1\.20/)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()

    // Back to 5s on 1080P: 6.65 点, card & detail sync to 1.33 点/秒 without 1.20 reference
    await get('[aria-label="请求时长"]').setValue('5')
    expect(get('.vs-price strong').text()).toBe('6.65 点')
    expect(generate().disabled).toBe(false)
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('1.33 点/秒')
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).not.toMatch(/1\.20|¥|官网参考|折/)
    await get('.mp-trigger .mp-trigger-info-btn').trigger('click'); await nextTick()

    // Auto aspect ratio ('') falls back to default quotes (720P 0.67 点/秒, 3.35 点) consistently across trigger, footer, and card
    await get('select[aria-label="画幅比例"]').setValue('')
    expect(get('.mp-trigger-price-main strong').text()).toBe('0.67')
    expect(get('.vs-price strong').text()).toBe('3.35 点')
    await get('.vs-model-trigger').trigger('click'); await nextTick()
    const wanOptionAuto = [...document.body.querySelectorAll<HTMLElement>('.mp-dropdown [role="option"]')]
      .find(el => el.querySelector('.mp-card-name')?.textContent?.trim() === '万相 3.0')!
    expect(wanOptionAuto.querySelector('.mp-card-price-top strong')?.textContent).toBe('0.67')
    expect(wanOptionAuto.querySelector('.mp-card-price-sub')).toBeNull()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()
    expect(video.create).not.toHaveBeenCalled()
  })
  it('Wan 档位缺失实际报价或存在低于参考价时，绝不用官方参考价推断报价也不展示折扣', async () => {
    const reference = { amount: 0.6, currency: 'CNY', unit: 'second', source_name: '百炼官网参考', source_url: 'https://example.test/pricing', verified_on: '2026-12-02' } as const
    const wanMissingTier: VideoModel = {
      ...h3,
      id: 'wan/wan3.0-video',
      label: '万相 3.0',
      provider: 'wan',
      min_seconds: 2,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['832x480', '1280x720'],
      max_references: 0,
      currency: 'CNY',
      quotes: { 5: 3.35 },
      // 480P priced below 0.30 reference (0.24/s), 720P missing actual size_quotes while official_prices still exists
      size_quotes: { '832x480': { 5: 1.2 } },
      official_prices: {
        '832x480': { ...reference, amount: 0.3 },
        '1280x720': reference,
      },
    }
    video.models.mockResolvedValue({ enabled: true, items: [wanMissingTier] })
    mountPage(); await flushPromises(); await describeShot()

    // Even when 480P (0.24) is below official 0.30, no strike price or discount pill is shown for Wan
    expect(get('.mp-trigger-price-main strong').text()).toBe('0.24')
    expect(get('.vs-price strong').text()).toBe('1.2 点')
    await get('.vs-model-trigger').trigger('click'); await nextTick()
    const opt480 = document.body.querySelector('.mp-dropdown [role="option"]')!
    expect(opt480.querySelector('.mp-card-price-top strong')?.textContent).toBe('0.24')
    expect(opt480.querySelector('.mp-card-price-sub')).toBeNull()
    expect(opt480.textContent).not.toMatch(/0\.30|0\.60|¥|8 折|官网参考/)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()

    // Switch to 720P where size_quotes is absent but official_prices (0.60) exists: must show unavailable, never infer 0.60 or default quotes
    await get('select[aria-label="清晰度"]').setValue('720p')
    expect(get('.mp-trigger-price-main strong').text()).toBe('—')
    expect(get('.vs-price strong').text()).toBe('报价不可用')
    expect(generate().disabled).toBe(true)
    await get('.vs-model-trigger').trigger('click'); await nextTick()
    const opt720 = document.body.querySelector('.mp-dropdown [role="option"]')!
    expect(opt720.querySelector('.mp-card-price-top strong')?.textContent).toBe('价格待配置')
    expect(opt720.querySelector('.mp-card-price-sub')).toBeNull()
    expect(opt720.textContent).not.toMatch(/0\.60|0\.67|¥|官网参考/)
    expect(opt720.getAttribute('aria-label')).toContain('价格待配置')
    expect(opt720.getAttribute('aria-label')).not.toMatch(/0\.60|0\.67|¥|官网参考/)
    opt720.querySelector<HTMLButtonElement>('.mp-info-btn')!.click(); await nextTick()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('未下发有效报价')
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).not.toMatch(/0\.60|0\.67|¥|官网参考/)
    expect(video.create).not.toHaveBeenCalled()
  })
  it('Wan 3.0 布尔开关默认省略、显式 false 保留提交，且切到非 Wan 模型自动清空不发送', async () => {
    const wan: VideoModel = {
      ...h3, id: 'wan/wan3.0-video', label: '万相 3.0', provider: 'wan', min_seconds: 2, max_seconds: 30,
      sizes: ['1280x720'], max_references: 0, supports_seed: true,
      supports_audio: true, supports_watermark: true, supports_prompt_extend: true,
      quotes: { 5: 2 }, size_quotes: { '1280x720': { 5: 2 } },
    }
    video.models.mockResolvedValue({ enabled: true, items: [wan, h3] })
    mountPage(); await flushPromises(); await describeShot()

    // Default state omits all three booleans
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const defaultBody: VideoSubmission = video.create.mock.calls[0][0]
    expect('audio' in defaultBody).toBe(false)
    expect('watermark' in defaultBody).toBe(false)
    expect('prompt_extend' in defaultBody).toBe(false)

    // Explicit false and true values are preserved
    await click('另起新草稿'); await describeShot()
    await click('关闭', '[aria-label="原生配音"]')
    await click('开启', '[aria-label="画面水印"]')
    await click('关闭', '[aria-label="提示词扩展"]')
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    const explicitBody: VideoSubmission = video.create.mock.calls[1][0]
    expect(explicitBody.audio).toBe(false)
    expect(explicitBody.watermark).toBe(true)
    expect(explicitBody.prompt_extend).toBe(false)

    // Switching to H3 clears and omits unsupported switches
    await click('另起新草稿'); await describeShot()
    await chooseModel('H3')
    expect(current!.find('[aria-label="原生配音"]').exists()).toBe(false)
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(3))
    const h3Body: VideoSubmission = video.create.mock.calls[2][0]
    expect('audio' in h3Body).toBe(false)
    expect('watermark' in h3Body).toBe(false)
    expect('prompt_extend' in h3Body).toBe(false)
  })
  it('H3 保留冻结报价且下拉面板显示原价与折扣，外侧保持极简现价', async () => {
    const price = { amount: .5, currency: 'CNY', unit: 'second', source_name: '测试参考', source_url: 'https://example.test/pricing', verified_on: '2026-11-22', comparison_material_modes: ['text', 'first_frame', 'first_last_frame'] } as const
    video.models.mockResolvedValue({ enabled: true, items: [{ ...h3, official_prices: { '1344x768': price } }] })
    mountPage(); await flushPromises()
    expect(get('.vs-price strong').text()).toBe('1.25 点')
    expect(get('.mp-trigger-price-main strong').text()).toBe('0.25')
    expect(current!.find('.vs-price .mp-discount-pill').exists()).toBe(false)
    await get('.vs-model-trigger').trigger('click'); await nextTick()
    expect(document.body.querySelector('.mp-dropdown .mp-card-strike')?.textContent).toBe('¥0.50/秒')
    expect(document.body.querySelector('.mp-dropdown .mp-discount-pill')?.textContent).toBe('5 折')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await nextTick()
    await click('参考图', '.vs-segment')
    expect(get('.vs-price strong').text()).toBe('1.25 点')
    await click('首尾帧', '.vs-segment')
    expect(get('.vs-price strong').text()).toBe('1.25 点')
    expect(video.create).not.toHaveBeenCalled()
  })
  it('只在付费确认之后按原授权读取原图；两张帧切到 Muse 必须同意，取消不切模型，提交省略 seconds 且可调整顺序', async () => {
    sources.pendingImage.mockReturnValue(source); sources.readImage.mockResolvedValue(png)
    mountPage(); await flushPromises(); expect(current!.text()).toContain(source.label)
    await upload('上传尾帧', jpg)
    await chooseModel('Muse'); expect(get('.vs-model-trigger').text()).toContain('H3')
    expect(generate().disabled).toBe(true); await click('取消切换'); expect(get('.vs-model-trigger').text()).toContain('H3')
    expect(current!.find('[aria-label="替换尾帧"]').exists()).toBe(true)
    await chooseModel('Muse'); await click('确认改作参考图'); await click('交换参考图顺序')
    expect(sources.readImage).not.toHaveBeenCalled(); expect(video.create).not.toHaveBeenCalled()
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect(sources.readImage).toHaveBeenCalledWith(source, expect.any(AbortSignal))
    const body: VideoSubmission = video.create.mock.calls[0][0]
    expect(body.references).toEqual([expect.stringMatching(/^data:image\/jpeg;base64,/), png]); expect(body.model).toBe(muse.id)
    expect('seconds' in body).toBe(false); expect(body.seconds).toBeUndefined()
    expect(body.first_frame).toBeUndefined(); expect(body.last_frame).toBeUndefined(); expect(revokedUrl).toHaveBeenCalledTimes(1)
  })
  it('H3 不允许只有尾帧；重新放入首帧后只提交两个帧字段并保留整数 seconds', async () => {
    sources.pendingImage.mockReturnValue(source); mountPage(); await flushPromises(); await upload('上传尾帧', jpg)
    await get('[aria-label="移除首帧"]').trigger('click'); expect(generate().disabled).toBe(true); expect(current!.text()).toContain('尾帧需要搭配首帧')
    await submit(); expect(video.create).not.toHaveBeenCalled(); await upload('上传首帧', jpg); await submit()
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1)); expect(video.create.mock.calls[0][0]).toMatchObject({ first_frame: expect.any(String), last_frame: expect.any(String), seconds: 5 })
    expect(video.create.mock.calls[0][0].references).toBeUndefined(); expect(sources.readImage).not.toHaveBeenCalled()
  })
  it('Muse 转 H3 可显式保留参考模式；H3 不混发帧字段并发送整数 seconds', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [{ ...muse, max_references: 9 }, h3] }); sources.pendingImage.mockReturnValue(source); sources.readImage.mockResolvedValue(png)
    mountPage(); await flushPromises(); expect(current!.findAll('input[type=file]')).toHaveLength(2)
    await chooseModel('H3'); await click('沿用参考图'); expect(get('.vs-model-trigger').text()).toContain('H3')
    await submit(); const body: VideoSubmission = video.create.mock.calls[0][0]; expect(body.references).toEqual([png]); expect(body.seconds).toBe(5); expect(body.first_frame).toBeUndefined(); expect(body.last_frame).toBeUndefined()
  })
  it('带入图片本身合规、但加上提示词后 H3 请求超过 8 MiB 时仍不 POST', async () => {
    const head = 'iVBORw0KGgoA'
    sources.pendingImage.mockReturnValue(source); sources.readImage.mockResolvedValue('data:image/png;base64,' + head + 'A'.repeat(8 * 1024 * 1024 - 1000 - head.length))
    mountPage(); await flushPromises(); await get('textarea').setValue('镜'.repeat(1000)); await submit()
    expect(current!.text()).toContain('编码后的请求超过 8 MiB'); expect(sources.readImage).toHaveBeenCalledTimes(1); expect(video.create).not.toHaveBeenCalled()
  })
  it('Fast 即使拿到 15 秒也不出售；种子校验仅限 Fast', async () => {
    mountPage(); await flushPromises(); await describeShot(); expect(current!.find('[aria-label="随机种子"]').exists()).toBe(false)
    await chooseModel('H3 Fast')
    const slider = get('input[type=range][aria-label="请求时长"]')
    expect(slider.attributes('min')).toBe('5'); expect(slider.attributes('max')).toBe('14')
    await get('[aria-label="随机种子"]').setValue('2147483648'); expect(generate().disabled).toBe(true)
    await get('[aria-label="随机种子"]').setValue('0'); await submit(); expect(video.create.mock.calls[0][0]).toMatchObject({ seed: 0, model: fast.id, seconds: 5 })
  })
  it.each([
    ['非图像', new File(['x'], '说明.txt', { type: 'text/plain' }), 'PNG、JPEG 或 WebP'],
    ['伪装 PNG', new File(['not png'], '错误.png', { type: 'image/png' }), '原图数据无效'],
    ['超过编码预算', new File([new Uint8Array(6 * 1024 * 1024)], '大图.jpg', { type: 'image/jpeg' }), '整份请求的 8 MiB'],
    ['超过单张上限', new File([new Uint8Array(8 * 1024 * 1024 + 1)], '大图.png', { type: 'image/png' }), '单张图片超过'],
  ] as const)('在浏览器阻止%s；不得降级为纯文字生成', async (_, file, message) => {
    mountPage(); await flushPromises(); await describeShot(); await upload('上传首帧', file)
    expect(current!.text()).toContain(message); expect(generate().disabled).toBe(true); await submit(); expect(video.create).not.toHaveBeenCalled()
  })
  it('Muse 接受真实 PNG 参考素材（保留切片 MIME），并支持排序且提交不带 seconds', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [museRich, h3] })
    mountPage(); await flushPromises(); await describeShot()
    await upload('上传参考素材 1', pngFile('第一张.png'))
    expect(current!.text()).not.toContain('格式不符'); expect(current!.text()).toContain('第一张.png')
    await upload('上传参考素材 2', jpg)
    await upload('上传参考素材 3', pdfFile('分镜.pdf'))
    await get('[aria-label="前移参考素材 3"]').trigger('click'); await nextTick()
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const body: VideoSubmission = video.create.mock.calls[0][0]
    expect('seconds' in body).toBe(false)
    expect(body.references).toEqual([
      expect.stringMatching(/^data:image\/png;base64,/),
      expect.stringMatching(/^data:application\/pdf;base64,/),
      expect.stringMatching(/^data:image\/jpeg;base64,/),
    ])
  })
  it('超过 2 个参考或包含非图片素材时禁止静默转为首尾帧或切换不兼容模型', async () => {
    const h3Media: VideoModel = { ...h3, max_references: 10, reference_kinds: ['image', 'video', 'audio'] }
    video.models.mockResolvedValue({ enabled: true, items: [museRich, h3Media] })
    mountPage(); await flushPromises(); await describeShot()
    await upload('上传参考素材 1', pngFile('图1.png'))
    await upload('上传参考素材 2', pdfFile('说明.pdf'))
    await chooseModel('H3')
    expect(get('.vs-model-trigger').text()).toContain('Muse')
    expect(current!.text()).toContain('未切换模型')
    await get('[aria-label="移除参考素材 2"]').trigger('click'); await nextTick()
    await upload('上传参考素材 2', mp4File('镜头.mp4'))
    await chooseModel('H3')
    expect(get('.vs-model-trigger').text()).toContain('H3')
    await click('首尾帧', '.vs-segment')
    expect(current!.text()).toContain('首尾帧仅支持图片')
    expect(generate().disabled).toBe(true)
  })
  it('Muse 允许上传超过 8 MiB（最高 40 MiB）的 MP4/MOV 参考视频并开启接尾帧续拍，超 40 MiB 拦截且携带大视频时禁止切换到 8 MiB 模型', async () => {
    const h3Media: VideoModel = { ...h3, max_references: 10, reference_kinds: ['image', 'video', 'audio'] }
    const museExtend: VideoModel = {
      ...museRich,
      muse_options: { resolution_max_bytes: 64, extra_max_bytes: 4096, timeout_max: 600, native_size_max_bytes: 64, video_modes: ['edit', 'extend'] },
    }
    video.models.mockResolvedValue({ enabled: true, items: [museExtend, h3Media] })
    mountPage(); await flushPromises(); await describeShot()

    const fakeSizedVideo = (name: string, type: string, brand: string, fakeBytes: number) => {
      const bytes = new Uint8Array(24)
      bytes[3] = 0x18
      bytes.set([0x66, 0x74, 0x79, 0x70], 4) // ftyp
      for (let idx = 0; idx < 4; idx += 1) bytes[8 + idx] = brand.charCodeAt(idx)
      const file = new File([bytes], name, { type })
      Object.defineProperty(file, 'size', { value: fakeBytes })
      return file
    }

    // 41 MiB video is rejected with 40 MiB hint
    await upload('上传参考素材 1', fakeSizedVideo('超大续拍.mp4', 'video/mp4', 'mp42', 41 * 1024 * 1024))
    expect(current!.text()).toContain('单个参考视频超过 40 MiB')

    // 25 MiB QuickTime MOV video is accepted for Muse and exposes extend mode
    await upload('上传参考素材 1', fakeSizedVideo('上一段.mov', 'video/quicktime', 'qt  ', 25 * 1024 * 1024))
    expect(current!.text()).not.toContain('单个参考视频超过 40 MiB')
    expect(current!.text()).toContain('上一段.mov')
    expect(current!.find('[data-testid="muse-video-mode-field"]').exists()).toBe(true)

    // Switching to H3 (8 MiB reference limit) while holding a 25 MiB video is blocked
    await chooseModel('H3')
    expect(get('.vs-model-trigger').text()).toContain('Muse')
    expect(current!.text()).toContain('超过目标模型的网页单文件上限')
    await click('撤销这次选择')

    // Selecting "接尾帧续拍" submits video_mode: 'extend'
    await click('接尾帧续拍', '[data-testid="muse-video-mode-field"]')
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const sent: VideoSubmission = video.create.mock.calls[0][0]
    expect(sent.video_mode).toBe('extend')
    expect(sent.references?.[0]).toMatch(/^data:video\/quicktime;base64,/)
  })
  it('Muse 原生画布意图与“自动”画幅在刷新同一报价目录时保持不变，不冲突可正常提交', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [museRich] })
    mountPage(); await flushPromises(); await describeShot()
    await get('[aria-label="原生画布意图"]').setValue('1280x720')
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const firstBody: VideoSubmission = video.create.mock.calls[0][0]
    expect(firstBody.native_size).toBe('1280x720'); expect(firstBody.size).toBeUndefined(); expect('seconds' in firstBody).toBe(false)

    await click('另起新草稿'); await describeShot()
    await get('select[aria-label="画幅比例"]').setValue('')
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    const secondBody: VideoSubmission = video.create.mock.calls[1][0]
    expect(secondBody.size).toBeUndefined(); expect(secondBody.native_size).toBeUndefined(); expect('seconds' in secondBody).toBe(false)
  })
  it('Muse 等待上限禁止 0 和 601；留空省略，1 和 600 有效', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [museRich] })
    mountPage(); await flushPromises(); await describeShot()
    const input = get('[aria-label="原生任务等待上限"]')
    await input.setValue('0'); expect(generate().disabled).toBe(true); expect(current!.text()).toContain('1–600')
    await submit(); expect(video.create).not.toHaveBeenCalled()
    await input.setValue('601'); expect(generate().disabled).toBe(true)
    await input.setValue('1'); expect(generate().disabled).toBe(false)
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect(video.create.mock.calls[0][0].timeout).toBe(1)
    await click('另起新草稿'); await describeShot()
    await input.setValue('600'); await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    expect(video.create.mock.calls[1][0].timeout).toBe(600)
    await click('另起新草稿'); await describeShot()
    await input.setValue(''); await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(3))
    expect('timeout' in video.create.mock.calls[2][0]).toBe(false)
  })
  it('模型下拉按 Escape 收起不切换模型且回焦；点击遮罩同样收起', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [museRich, fast] })
    mountPage(); await flushPromises()
    const trigger = get('[aria-label="选择视频模型"]').element as HTMLButtonElement
    trigger.focus(); trigger.click(); await nextTick()
    expect(document.body.querySelector('.vs-model-dialog')).not.toBeNull()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await flushPromises()
    expect(document.body.querySelector('.vs-model-dialog')).toBeNull()
    expect(get('.vs-model-trigger').text()).toContain('Muse')
    expect(document.activeElement).toBe(trigger)
  })
  it('从 H3 切回 Muse 不带入时长；历史 Muse 参数复用也不带入 seconds', async () => {
    video.models.mockResolvedValue({ enabled: true, items: [h3, museRich] })
    mountPage(); await flushPromises(); await describeShot()
    await get('[aria-label="请求时长"]').setValue('10')
    await chooseModel('Muse')
    expect(current!.find('[aria-label="请求时长"]').exists()).toBe(false)
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect('seconds' in video.create.mock.calls[0][0]).toBe(false)

    current!.findComponent(VideoComposer).vm.reuse(job({
      model: museRich.id, seconds: 6, size: '',
      parameters: { material_mode: 'text', reference_count: 0, duration_mode: 'automatic', native_size: '1280x720', timeout: 120 },
    }))
    await flushPromises(); await describeShot()
    expect(current!.find('[aria-label="请求时长"]').exists()).toBe(false)
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    const reusedBody: VideoSubmission = video.create.mock.calls[1][0]
    expect('seconds' in reusedBody).toBe(false)
    expect(reusedBody.native_size).toBe('1280x720')
    expect(reusedBody.timeout).toBe(120)
  })
  it('新带入的原图打开独立的未付费草稿，仍保留旧意图的查单入口', async () => {
    sessionStorage.setItem('sub2:video-studio:intents:11', JSON.stringify({ held: id, pending: [id] })); sources.pendingImage.mockReturnValue(source)
    mountPage(); await flushPromises(); expect(current!.text()).toContain(source.label); expect(get('.vs-outstanding').text()).toContain(id)
    expect(current!.find('.vs-receipt').exists()).toBe(false); expect(generate().disabled).toBe(false); expect(sources.readImage).not.toHaveBeenCalled(); expect(video.create).not.toHaveBeenCalled()
  })
  it('生图草稿明确提示未提交；清除只释放原图，不读图也不生成', async () => {
    sources.pendingImage.mockReturnValue(source); mountPage(); await flushPromises()
    expect(get('.vs-draft').text()).toContain('尚未提交'); await click('清除草稿')
    expect(current!.find('.vs-draft').exists()).toBe(false); expect(current!.text()).not.toContain(source.label); expect(sources.clearImage).toHaveBeenCalledTimes(1)
    expect(sources.readImage).not.toHaveBeenCalled(); expect(video.create).not.toHaveBeenCalled()
  })
  it('原件授权过期不提交，不使用旧缩略图或站外链接代替', async () => {
    sources.pendingImage.mockReturnValue(source); sources.readImage.mockRejectedValue({ status: 410 }); mountPage(); await flushPromises(); await submit()
    expect(sources.readImage).toHaveBeenCalledTimes(1); expect(current!.text()).toContain('无法读取带入的原图'); expect(video.create).not.toHaveBeenCalled()
  })
  it('标准 minimax/h3 选择 4 秒 + 1344x768 + 纯文本时阻塞并禁止二次提交，不自动改时长或换模型', async () => {
    mountPage(); await flushPromises(); await describeShot()
    const slider = get('[aria-label="请求时长"]')
    await slider.setValue('4')
    expect((slider.element as HTMLInputElement).value).toBe('4')
    expect(get('.vs-model-trigger').text()).toContain('H3')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    expect(get('.vs-combo-notice').text()).toContain('4 秒 + 1344 × 768 + 纯文本')
    expect(get('.vs-combo-notice').text()).not.toContain('H3 Fast')
    expect(generate().disabled).toBe(true)

    await Promise.all([form().trigger('submit'), form().trigger('submit')])
    await flushPromises()
    expect(video.create).not.toHaveBeenCalled()

    await upload('上传首帧', new File(['not png'], '错误.png', { type: 'image/png' }))
    expect(current!.text()).toContain('原图数据无效')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    expect(generate().disabled).toBe(true)
    await submit()
    expect(video.create).not.toHaveBeenCalled()
  })
  it('标准 minimax/h3 4 秒 + 1344x768 上传可用首帧或参考图后立即恢复；移除后重新阻塞', async () => {
    mountPage(); await flushPromises(); await describeShot()
    await get('[aria-label="请求时长"]').setValue('4')
    expect(generate().disabled).toBe(true)

    await upload('上传首帧', pngFile('有效首帧.png'))
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)
    expect((get('[aria-label="请求时长"]').element as HTMLInputElement).value).toBe('4')
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect(video.create.mock.calls[0][0]).toMatchObject({ model: h3.id, seconds: 4, size: '1344x768', first_frame: expect.stringMatching(/^data:image\/png;base64,/) })

    await click('另起新草稿'); await describeShot()
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    expect(generate().disabled).toBe(true)
    await click('参考图', '.vs-segment')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    await upload('上传参考图 1', pngFile('参考图.png'))
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)

    await get('[aria-label="移除参考图 1"]').trigger('click'); await nextTick()
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    expect(generate().disabled).toBe(true)
  })
  it('标准 minimax/h3 4 秒 + 1344x768 携带生图原图时不误伤；换尺寸、换 5 秒或切 H3 Fast / Muse 均恢复可用', async () => {
    sources.pendingImage.mockReturnValue(source); sources.readImage.mockResolvedValue(png)
    mountPage(); await flushPromises(); await describeShot()
    await get('[aria-label="请求时长"]').setValue('4')
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)

    await get('[aria-label="移除首帧"]').trigger('click'); await nextTick()
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    expect(generate().disabled).toBe(true)

    await get('select[aria-label="画幅比例"]').setValue('768x1344')
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect((get('[aria-label="请求时长"]').element as HTMLInputElement).value).toBe('4')
    expect(generate().disabled).toBe(false)
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    expect(video.create.mock.calls[0][0]).toMatchObject({ model: h3.id, seconds: 4, size: '768x1344' })

    await click('另起新草稿'); await describeShot()
    await get('select[aria-label="画幅比例"]').setValue('1344x768')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    await get('select[aria-label="画幅比例"]').setValue('')
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)

    await get('select[aria-label="画幅比例"]').setValue('1344x768')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    await get('[aria-label="请求时长"]').setValue('5')
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)
    await submit(); await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    expect(video.create.mock.calls[1][0]).toMatchObject({ model: h3.id, seconds: 5, size: '1344x768' })

    await click('另起新草稿'); await describeShot()
    await get('[aria-label="请求时长"]').setValue('4')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    await chooseModel('H3 Fast')
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)

    await chooseModel('Muse')
    expect(current!.find('.vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)
  })
  it('复填历史 4 秒 1344x768 任务与 390px 移动端抽屉均显示约束提示、禁止误发并可恢复', async () => {
    mountPage(); await flushPromises()
    current!.findComponent(VideoComposer).vm.reuse(job({ model: h3.id, seconds: 4, size: '1344x768' }))
    await flushPromises(); await describeShot()
    expect((get('[aria-label="请求时长"]').element as HTMLInputElement).value).toBe('4')
    expect(current!.find('.vs-combo-notice').exists()).toBe(true)
    expect(generate().disabled).toBe(true)
    await submit(); expect(video.create).not.toHaveBeenCalled()

    current!.unmount(); desktop = false
    mountPage(); await flushPromises()
    await click('展开 ↑'); await describeShot()
    await get('[aria-label="请求时长"]').setValue('4')
    expect(get('#vs-composer .vs-combo-notice').text()).toContain('4 秒 + 1344 × 768 + 纯文本')
    expect(generate().disabled).toBe(true)
    await get('[aria-label="请求时长"]').setValue('5')
    expect(current!.find('#vs-composer .vs-combo-notice').exists()).toBe(false)
    expect(generate().disabled).toBe(false)
  })
})

describe('收费意图与恢复', () => {
  it.each([{ currency: undefined }, { currency: 'EUR' }, { quotes: { '5': 0 } }, { quotes: {} }, { quote_id: '' }])('不接受不完整报价 %j', async (invalid) => {
    video.models.mockResolvedValue({ enabled: true, items: [{ ...h3, ...invalid }] }); mountPage(); await flushPromises(); await describeShot()
    expect(current!.text()).toContain('报价不可用'); expect(generate().disabled).toBe(true); await submit(); expect(video.create).not.toHaveBeenCalled()
  })
  it.each([{ quote_id: 'd'.repeat(64) }, { currency: 'CNY' }, { quotes: { '5': 7.5 } }])('报价标识、币种或金额单独变化均须重新确认 %j', async changed => {
    sources.pendingImage.mockReturnValue(source); sources.readImage.mockResolvedValue(png); mountPage(); await flushPromises()
    video.models.mockResolvedValue({ enabled: true, items: [{ ...h3, ...changed }] }); await submit()
    expect(current!.text()).toContain('再次确认生成'); expect(video.create).not.toHaveBeenCalled(); expect(sources.readImage).not.toHaveBeenCalled()
    await submit(); expect(video.create).toHaveBeenCalledTimes(1); expect(video.create.mock.calls[0][0].quote_id).toBe(changed.quote_id ?? h3.quote_id)
  })
  it('服务器二次拒绝旧报价：更新展示，不跟发 POST', async () => {
    mountPage(); await flushPromises(); await describeShot()
    video.create.mockRejectedValueOnce({ status: 409, message: '视频报价或通道已变化，请刷新并重新确认' }); video.models.mockResolvedValueOnce({ enabled: true, items: [h3] }).mockResolvedValue({ enabled: true, items: [{ ...h3, quotes: { '5': 9 }, currency: 'CNY' }] })
    await submit(); expect(current!.text()).toContain('重新确认'); expect(current!.text()).toContain('9 点'); expect(video.create).toHaveBeenCalledTimes(1)
    const old = video.create.mock.calls[0][0].request_id; await submit(); expect(video.create.mock.calls[1][0].request_id).not.toBe(old)
  })
  it.each([400, 401, 402, 403, 413, 415, 422, 429])('明确拒绝 %i 不标记为待核对，也不自动重发', async status => {
    mountPage(); await flushPromises(); await describeShot(); video.create.mockRejectedValue({ status, message: '请求被拒绝' }); await submit()
    expect(current!.text()).toContain('拒绝'); expect(current!.text()).not.toContain('尚未确认的提交'); expect(video.create).toHaveBeenCalledTimes(1)
  })
  it('双击、超时、重载和原号查无记录均不重发；明确分类后才可另起全新 UUID', async () => {
    mountPage(); await flushPromises(); await describeShot(); video.create.mockRejectedValueOnce(new Error('timeout'))
    await Promise.all([form().trigger('submit'), form().trigger('submit')]); await flushPromises()
    expect(video.create).toHaveBeenCalledTimes(1); const old = video.create.mock.calls[0][0].request_id
    expect(old).toMatch(/^[0-9a-f-]{36}$/); expect(sessionStorage.getItem('sub2:video-studio:intents:11')).not.toContain('山谷')
    current!.unmount(); mountPage(); await flushPromises(); expect(current!.text()).toContain(old); expect(video.get).not.toHaveBeenCalled(); expect(video.create).toHaveBeenCalledTimes(1)
    video.get.mockRejectedValueOnce({ status: 404 }); await click('查询原任务', '.vs-receipt'); expect(video.get).toHaveBeenCalledWith(old, expect.any(AbortSignal)); expect(current!.text()).toContain('暂未找到原任务')
    expect(current!.find('.vs-receipt').text()).not.toContain('另起新草稿'); expect(video.create).toHaveBeenCalledTimes(1)
    video.get.mockResolvedValueOnce(job({ id: old, status: 'failed' })); await click('查询原任务', '.vs-receipt'); expect(current!.text()).toContain(old)
    await click('另起新草稿'); await describeShot(); await submit(); expect(video.create).toHaveBeenCalledTimes(2); expect(video.create.mock.calls[1][0].request_id).not.toBe(old)
    expect(get('.vs-card.is-failed').text()).not.toContain(old)
    await get('.vs-card.is-failed .vs-details-button').trigger('click'); expect(get('.vs-job-id').text()).toContain(old)
  })
  it('503 回执不能当作失败断言：按原 ID 查询到 failed 后展示后端结果，不重发', async () => {
    mountPage(); await flushPromises(); await describeShot()
    video.create.mockRejectedValueOnce({ status: 503, message: '暂时无法确认准入或报价' }); await submit()
    const original = video.create.mock.calls[0][0].request_id
    expect(current!.text()).toContain('未收到服务端回执'); video.get.mockResolvedValueOnce(job({ id: original, status: 'failed' }))
    await click('查询原任务', '.vs-receipt'); expect(video.get).toHaveBeenCalledWith(original, expect.any(AbortSignal))
    expect(get('.vs-status').text()).toBe('生成失败'); expect(get('.vs-receipt').text()).toContain('本次生成失败'); expect(video.create).toHaveBeenCalledTimes(1)
  })
  it('中途暂停准入后，原图不读取，新提交为零，已有视频仍显示', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', billing_review: true })] }); sources.pendingImage.mockReturnValue(source)
    mountPage(); await flushPromises(); video.models.mockResolvedValue({ enabled: false, items: [] }); await submit()
    expect(current!.text()).toContain('新建视频已暂停'); expect(generate().disabled).toBe(true); expect(sources.readImage).not.toHaveBeenCalled(); expect(video.create).not.toHaveBeenCalled()
    expect(button('加载播放')).toBeDefined(); expect(current!.text()).toContain('账务待核对')
  })
})

describe('作品、跟踪、取片与移动端', () => {
  it('卡片不显示编号，详情保留完整原任务 ID；进行中自动同步，待核实保留原 ID 手动核对', async () => {
    vi.useFakeTimers()
    const ids = ['10000000-0000-4000-8000-000000000001', '10000000-0000-4000-8000-000000000002']
    video.list.mockResolvedValue({ items: [job({ id: ids[0], status: 'queued' }), job({ id: ids[1], status: 'uncertain' })] })
    mountPage(); await flushPromises()
    expect(current!.findAll('.vs-card-head code')).toHaveLength(0)
    expect(current!.findAll('.vs-card-stage')).toHaveLength(2)
    expect(current!.findAll('.vs-card')[0].find('.vs-sync-tag').exists()).toBe(true)
    expect(current!.findAll('.vs-card')[0].find('.vs-query-button').exists()).toBe(false)
    for (const [index, taskId] of ids.entries()) {
      expect(current!.findAll('.vs-card')[index].text()).not.toContain(taskId)
      await current!.findAll('.vs-card')[index].get('.vs-details-button').trigger('click')
      expect(get('.vs-job-id code').text()).toBe(taskId)
      await get('[aria-label="关闭详情"]').trigger('click'); await flushPromises()
    }
    // 队列中任务由后台自动按原 ID 轮询
    await vi.advanceTimersByTimeAsync(5000); await flushPromises()
    expect(video.get).toHaveBeenCalledWith(ids[0], expect.any(AbortSignal))
    // 状态待核实任务保留手动「核对原任务」按钮并按原 ID 查询
    await current!.findAll('.vs-card')[1].get('.vs-query-button').trigger('click'); await flushPromises()
    expect(video.get).toHaveBeenCalledWith(ids[1], expect.any(AbortSignal)); expect(video.create).not.toHaveBeenCalled()
  })
  it('完成、运行、排队分别提供对勾、动态菱形和空心圆的状态图形挂载点', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' }), job({ id: `${id}-running`, status: 'running' }), job({ id: `${id}-queued`, status: 'queued' })] })
    mountPage(); await flushPromises()
    for (const state of ['completed', 'running', 'queued']) expect(get(`.vs-status[data-state=${state}] > i[aria-hidden=true]`).exists()).toBe(true)
  })
  it('VIDEO 焦点下的非冒泡 Escape 收起审片弹层，释放媒体并回实际加载按钮', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', billing_review: true })] }); video.content.mockResolvedValue(new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }))
    mountPage(); await flushPromises(); const opener = button('加载播放'); opener.focus(); opener.click()
    await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true)); const media = get('video').element as HTMLVideoElement
    media.tabIndex = 0; media.focus(); expect(document.activeElement).toBe(media)
    const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: false, cancelable: true })
    media.dispatchEvent(escape); await nextTick()
    expect(escape.defaultPrevented).toBe(true); expect(current!.find('.vs-player[open]').exists()).toBe(false)
    expect(document.activeElement).toBe(opener); expect(video.content).toHaveBeenCalledTimes(1); expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
  })
  it('原生全屏时 Escape 不由审片区处理，独立关闭按钮仍收起并回焦', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' })] }); video.content.mockResolvedValue(new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }))
    mountPage(); await flushPromises(); const opener = button('加载播放'); opener.click()
    await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true)); const media = get('video').element as HTMLVideoElement
    Object.defineProperty(document, 'fullscreenElement', { configurable: true, value: media }); media.tabIndex = 0; media.focus()
    const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: false, cancelable: true })
    media.dispatchEvent(escape); await nextTick()
    expect(escape.defaultPrevented).toBe(false); expect(current!.find('.vs-player[open]').exists()).toBe(true); expect(document.activeElement).toBe(media)
    Object.defineProperty(document, 'fullscreenElement', { configurable: true, value: null })
    await get('[aria-label="收起审片"]').trigger('click'); expect(current!.find('.vs-player[open]').exists()).toBe(false); expect(document.activeElement).toBe(opener)
  })
  it('默认列表仅请求并展示未过期记录，已过期记录移入独立「已过期」筛选；列表顶栏内置紧凑「接入 AI」入口', async () => {
    video.list.mockResolvedValueOnce({ items: [job({ status: 'failed', detail: '内容检查未通过' })], next_cursor: id })
      .mockResolvedValueOnce({ items: [job({ status: 'failed' }), job({ id: 'older', status: 'expired' })] })
      .mockResolvedValueOnce({ items: [job({ id: 'older', status: 'expired' })] })
    mountPage(); await flushPromises(); await click('加载更多记录')
    expect(video.list.mock.calls.map(args => [args[0], args[2], args[3]])).toEqual([[undefined, 'current', 'wallet'], [id, 'current', 'wallet']])
    // 默认「全部」不展示已过期卡片
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(current!.text()).not.toContain('内容检查未通过'); await click('详情', '.vs-card.is-failed')
    expect(get('.vs-job-details').text()).toContain('内容检查未通过'); await get('[aria-label="关闭详情"]').trigger('click'); await flushPromises()
    await click('失败'); expect(current!.findAll('.vs-card')).toHaveLength(1); await click('已完成'); expect(current!.findAll('.vs-card')).toHaveLength(0)
    // 切换至「已过期」时向后端请求 status='expired' 且 scope='wallet'
    await click('已过期'); await flushPromises()
    expect(video.list).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal), 'expired', 'wallet')
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(current!.find('.wb-studio-header .vs-ai-guide-btn, .vs-gallery-head .vs-ai-guide-btn').exists()).toBe(true)
    expect(current!.text()).not.toContain('管理生视频 Key')
    expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled(); expect(video.list).toHaveBeenCalledTimes(3)
  })
  it('自动后台同步全部进行中任务；单次波动退避重试，隐藏中止、恢复即刷、登出全停', async () => {
    vi.useFakeTimers()
    video.list.mockResolvedValue({ items: [job({ status: 'running' }), job({ id: 'another', status: 'queued' })] })
    mountPage(); await flushPromises()
    // 浮岛展示多任务自动同步总览（脱离文档流零位移）
    expect(get('.vs-follow').text()).toContain('2 个视频生成中')
    // 5 秒后自动并行同步两个活跃任务，无需手动点击
    video.get.mockResolvedValueOnce(job({ status: 'running' })).mockResolvedValueOnce(job({ id: 'another', status: 'completed' }))
    await vi.advanceTimersByTimeAsync(5000); await flushPromises()
    expect(video.get.mock.calls.map(c => c[0])).toEqual([id, 'another'])
    // 第二个已完成，后续仅继续同步未完成的第一个；即使单次 503 波动也会自动退避重试而不永久停摆
    video.get.mockRejectedValueOnce({ status: 503 })
    await vi.advanceTimersByTimeAsync(5000); await flushPromises()
    expect(video.get).toHaveBeenCalledTimes(3)
    expect(get('.vs-follow').text()).toContain('自动重试')
    // 退避 10 秒后发起在途请求，隐藏页面时立即中止，期间不再继续轮询
    video.get.mockImplementationOnce(() => new Promise(() => {}))
    await vi.advanceTimersByTimeAsync(10_000)
    const inflightSignal = video.get.mock.calls[3][1] as AbortSignal
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    expect(inflightSignal.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(video.get).toHaveBeenCalledTimes(4)
    // 切回前台立即补刷一次，恢复成功后清除波动提示
    video.get.mockResolvedValueOnce(job({ status: 'running' }))
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange')); await flushPromises()
    expect(video.get).toHaveBeenCalledTimes(5)
    expect(get('.vs-follow').text()).not.toContain('自动重试')
    // 登出后立刻停止全部轮询且绝不自动拉取视频 Blob
    auth.user = null; await nextTick(); await vi.advanceTimersByTimeAsync(30_000)
    expect(video.get).toHaveBeenCalledTimes(5)
    expect(video.list.mock.calls[0][1].aborted).toBe(true)
    expect(video.content).not.toHaveBeenCalled()
  })
  it('桌面只在明确打开后取一次 Blob；按需审片解码失败可下载，收起释放并还焦', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', billing_review: true })] }); video.content.mockResolvedValue(new Blob([new Uint8Array([0x1a, 0x45, 0xdf, 0xa3, 0, 0, 0])], { type: 'video/mp4' }))
    mountPage(); await flushPromises(); expect(video.content).not.toHaveBeenCalled(); expect(current!.find('.vs-player[open]').exists()).toBe(false)
    const opener = button('加载播放'); opener.focus(); opener.click()
    await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true)); expect(get('.vs-player').element.tagName).toBe('DIALOG'); expect(document.activeElement).toBe(get('[aria-label="收起审片"]').element)
    expect(get('video').attributes('autoplay')).toBeUndefined(); expect(get('video').attributes('src')).toMatch(/^blob:/); expect(current!.text()).toContain('不影响播放与下载')
    expect(get('a[download]').attributes('download')).toBe(`video-${id}.webm`); await get('video').trigger('error'); expect(current!.text()).toContain('浏览器无法解码'); expect(current!.find('a[download]').exists()).toBe(true)
    await get('[aria-label="收起审片"]').trigger('click'); expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1'); expect(document.activeElement).toBe(opener); expect(video.content).toHaveBeenCalledTimes(1)
  })
  it('下载是独立授权动作，不实例化播放器；过期响应不是解码失败', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' })] }); video.content.mockResolvedValueOnce(new Blob(['\u0000\u0000\u0000\u0018ftypqt  '], { type: 'video/quicktime' })).mockRejectedValueOnce({ status: 410 })
    const save = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    mountPage(); await flushPromises(); await click('下载', '.vs-card'); await vi.waitFor(() => expect(save).toHaveBeenCalledTimes(1))
    expect(current!.find('video').exists()).toBe(false); expect(get('a[download]').attributes('download')).toBe(`video-${id}.mov`)
    await get('[aria-label="收起审片"]').trigger('click'); const opener = button('加载播放'); opener.focus(); opener.click(); await flushPromises()
    expect(current!.text()).toContain('视频文件已过期'); expect(current!.text()).not.toContain('无法解码')
    // 410 标记过期后，默认列表自动隐藏过期卡片，Esc 收起审片焦点安全回落到列表标题
    expect(current!.find('.vs-card').exists()).toBe(false)
    await get('.vs-player').trigger('keydown', { key: 'Escape' }); expect(document.activeElement).toBe(get('#vs-gallery-title').element)
  })
  it('若完成筛选在 410 后移除了整条记录，Esc 收起审片时焦点回到记录标题', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' })] }); video.content.mockRejectedValue({ status: 410 })
    mountPage(); await flushPromises(); await click('已完成'); await click('加载播放')
    expect(current!.find('.vs-card').exists()).toBe(false); await get('.vs-player').trigger('keydown', { key: 'Escape' })
    expect(document.activeElement).toBe(get('#vs-gallery-title').element)
  })
  it('另一标签页退出会撤销当前打开的 Blob，不能再用旧会话提交', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' })] }); video.content.mockResolvedValue(new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }))
    mountPage(); await flushPromises(); await click('加载播放'); await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true))
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_token', newValue: null })); await nextTick()
    expect(revokedUrl).toHaveBeenCalledTimes(1); expect(current!.find('.vs-form').exists()).toBe(false); expect(video.create).not.toHaveBeenCalled()
  })
  it('超出预览预算只允许受控下载；超出读取预算不创建 Blob URL', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' })] })
    const mockSize = (size: number) => { const blob = new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }); Object.defineProperty(blob, 'size', { value: size }); return blob }
    video.content.mockResolvedValueOnce(mockSize(51_000_000)).mockResolvedValueOnce(mockSize(300_000_001))
    mountPage(); await flushPromises(); await click('加载播放'); await vi.waitFor(() => expect(current!.text()).toContain('文件较大'))
    expect(current!.find('video').exists()).toBe(false); expect(current!.find('a[download]').exists()).toBe(true); await get('[aria-label="收起审片"]').trigger('click')
    await click('加载播放'); expect(current!.text()).toContain('300 MB 读取上限'); expect(createdUrl).toHaveBeenCalledTimes(1); expect(revokedUrl).toHaveBeenCalledTimes(1)
  })
  it('换号后中止旧媒体响应，不显示或留存前一用户的成片', async () => {
    video.list.mockResolvedValueOnce({ items: [job({ status: 'completed' })] }); let finish!: (b: Blob) => void
    video.content.mockImplementation(() => new Promise<Blob>(r => { finish = r })); mountPage(); await flushPromises(); await click('加载播放')
    const signal: AbortSignal = video.content.mock.calls[0][1]; auth.user = { id: 12 }; await flushPromises(); expect(signal.aborted).toBe(true)
    finish(new Blob(['data'], { type: 'video/mp4' })); await flushPromises(); expect(createdUrl).not.toHaveBeenCalled(); expect(current!.text()).not.toContain(id)
  })
  it('真实封面只在可见时读取；详情共享原 URL，参数 0 保留且关闭详情不提前回收', async () => {
    let intersect!: IntersectionObserverCallback
    const disconnect = vi.fn()
    vi.stubGlobal('IntersectionObserver', class {
      constructor(callback: IntersectionObserverCallback) { intersect = callback }
      observe() {}
      unobserve() {}
      disconnect() { disconnect() }
    })
    const completed = job({ status: 'completed', has_poster: true, parameters: { material_mode: 'references', reference_count: 0, seed: 0 } })
    video.list.mockResolvedValue({ items: [completed] })
    video.poster.mockResolvedValue(new Blob(['real-private-frame'], { type: 'image/jpeg' }))
    mountPage(); await flushPromises()
    expect(video.poster).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled(); expect(get('.vs-card-stage').text()).toContain('7:4')
    expect(get('.vs-poster').text()).toContain('正在读取封面帧')
    expect(get('.vs-poster').text()).not.toContain('历史成片暂无封面')
    expect(get('.vs-poster-placeholder').classes()).toContain('has-wave')
    intersect([{ isIntersecting: false } as IntersectionObserverEntry], null as unknown as IntersectionObserver)
    expect(video.poster).not.toHaveBeenCalled()
    intersect([{ isIntersecting: true } as IntersectionObserverEntry], null as unknown as IntersectionObserver)
    await vi.waitFor(() => expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1'))
    expect(disconnect).toHaveBeenCalled(); expect(video.poster).toHaveBeenCalledWith(id, expect.any(AbortSignal))
    await click('详情', '.vs-card')
    expect(get('.vs-player').attributes('open')).toBeDefined(); expect(get('.vs-job-details').text()).toContain('提交尺寸1344 × 768')
    expect(get('.vs-job-details').text()).not.toContain('请求时长'); expect(get('.vs-job-details').text()).toContain('0 个参考素材')
    expect(get('.vs-job-details').text()).toContain('Seed0'); expect(get('.vs-job-details').text()).not.toContain('成片尺寸')
    expect(get('.vs-details-poster').attributes('src')).toBe('blob:studio-1'); expect(current!.find('.vs-player-foot').exists()).toBe(false)
    expect(video.poster).toHaveBeenCalledTimes(1); expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
    await get('[aria-label="关闭详情"]').trigger('click'); await flushPromises(); expect(revokedUrl).not.toHaveBeenCalled()
    expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1')
    current!.unmount(); current = undefined
    expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
  })
  it('过期时间重置不替换 URL，无效或过期时间取消共享并回收', () => {
    vi.useFakeTimers()
    const cache = createVideoPosterCache()
    const future = (ms: number) => new Date(Date.now() + ms).toISOString()
    expect(cache.updateExpiry(id, future(1000))).toBe(false)
    expect(cache.put(id, 'blob:cached', future(1000))).toBe(true)
    expect(cache.updateExpiry(id, future(3000))).toBe(true)
    vi.advanceTimersByTime(1500)
    expect(cache.url(id)).toBe('blob:cached')
    expect(revokedUrl).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1500)
    expect(cache.url(id)).toBe('')
    expect(revokedUrl).toHaveBeenCalledTimes(1)
    for (const expiry of ['invalid', future(-1)]) {
      cache.put(id, 'blob:next', future(1000))
      expect(cache.updateExpiry(id, expiry)).toBe(false)
      expect(cache.url(id)).toBe('')
    }
    expect(revokedUrl).toHaveBeenCalledTimes(3)
    cache.dispose()
  })
  it('筛选隐藏期间索引明确返回成片过期，切回不恢复旧缓存', async () => {
    const completed = job({ status: 'completed', has_poster: true })
    video.list.mockResolvedValueOnce({ items: [completed] })
      .mockResolvedValueOnce({ items: [{ ...completed, expires_at: '2020-01-01T00:00:00Z' }] })
    video.poster.mockResolvedValue(new Blob(['frame']))
    mountPage(); await flushPromises()
    await click('失败')
    await click('刷新索引')
    expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
    await click('已完成')
    expect(current!.find('.vs-poster img').exists()).toBe(false)
    expect(video.poster).toHaveBeenCalledTimes(1)
  })
  it('切换筛选复用已验证封面，不重新请求或播放入场动画', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true })] })
    video.poster.mockResolvedValue(new Blob(['frame']))
    mountPage(); await flushPromises()
    expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1')
    await click('失败')
    expect(current!.find('.vs-poster').exists()).toBe(false)
    expect(revokedUrl).not.toHaveBeenCalled()
    await click('已完成')
    expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1')
    expect(get('.vs-poster img').classes()).not.toContain('studio-media-reveal')
    expect(video.poster).toHaveBeenCalledTimes(1)
  })
  it('纳秒变化不打断首次读取，重验期间保留封面，明确过期时立即撤销', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-11-21T00:00:00Z'))
    const completed = job({ status: 'completed', has_poster: true })
    const withExpiry = (seconds: string) => ({ items: [{ ...completed, poster_expires_at: '2026-11-21T00:00:' + seconds + 'Z' }] })
    video.list.mockResolvedValueOnce(withExpiry('05.000000001')).mockResolvedValueOnce(withExpiry('05.000000002'))
      .mockResolvedValueOnce(withExpiry('10.000000003')).mockResolvedValueOnce(withExpiry('01'))
    let finish!: (blob: Blob) => void
    video.poster.mockImplementationOnce(() => new Promise<Blob>(resolve => { finish = resolve }))
      .mockImplementationOnce(() => new Promise<Blob>(resolve => { finish = resolve }))
    mountPage(); await flushPromises()
    const signal = video.poster.mock.calls[0][1] as AbortSignal
    await click('刷新索引')
    expect(signal.aborted).toBe(false)
    expect(video.poster).toHaveBeenCalledTimes(1)
    finish(new Blob(['first'])); await flushPromises()
    await click('刷新索引')
    expect(video.poster).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(6000)
    expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1')
    expect(revokedUrl).not.toHaveBeenCalled()
    finish(new Blob(['second'])); await flushPromises()
    expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-2')
    await click('刷新索引')
    expect(current!.find('.vs-poster img').exists()).toBe(false)
    expect(revokedUrl).toHaveBeenCalledWith('blob:studio-2')
    expect(video.poster).toHaveBeenCalledTimes(2)
  })
  it('列表探查暂时无封面时保留真实帧，重验返回 404 仍撤图', async () => {
    const completed = job({ status: 'completed', has_poster: true })
    video.list.mockResolvedValueOnce({ items: [completed] }).mockResolvedValue({ items: [{ ...completed, has_poster: false }] })
    video.poster.mockResolvedValueOnce(new Blob(['first'])).mockRejectedValueOnce({ status: 503 }).mockRejectedValueOnce({ status: 404 })
    mountPage(); await flushPromises()
    await click('刷新索引')
    expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1')
    expect(revokedUrl).not.toHaveBeenCalled()
    await click('刷新索引')
    expect(current!.find('.vs-poster img').exists()).toBe(false)
    expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
    expect(get('.vs-poster').text()).toContain('暂无可用封面帧')
  })
  it('无封面老记录使用诚实占位，仍可手动播放；老参数不倒推', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: false, size: '' })] })
    video.content.mockResolvedValue(new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }))
    mountPage(); await flushPromises()
    expect(current!.text()).toContain('历史成片暂无封面'); expect(current!.text()).toContain('仍可手动加载播放'); expect(video.poster).not.toHaveBeenCalled()
    await click('详情', '.vs-card'); expect(get('.vs-job-details').text()).toContain('未指定'); expect(get('.vs-job-details').text()).toContain('未记录')
    await get('[aria-label="关闭详情"]').trigger('click'); await click('加载播放')
    await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true)); expect(video.content).toHaveBeenCalledTimes(1)
  })
  it('排队、生成、失败、过期与待核实都不伪造封面或进度', async () => {
    const statuses = ['submitting', 'queued', 'running', 'failed', 'uncertain', 'expired'] as const
    video.list
      .mockResolvedValueOnce({ items: statuses.map((status, index) => job({ id: `${id}-${index}`, status, has_poster: true })) })
      .mockResolvedValueOnce({ items: [job({ id: `${id}-expired`, status: 'expired', has_poster: true })] })
    mountPage(); await flushPromises()
    // 默认「全部」不展示过期项，仅渲染其余 5 种状态占位
    expect(current!.findAll('.vs-poster-placeholder')).toHaveLength(statuses.length - 1); expect(current!.find('.vs-poster img').exists()).toBe(false)
    await click('已过期'); await flushPromises()
    expect(current!.findAll('.vs-poster-placeholder')).toHaveLength(1); expect(current!.find('.vs-poster img').exists()).toBe(false)
    expect(video.poster).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled(); expect(current!.text()).not.toContain('%')
  })
  it('单张封面过期不读取整片，也不影响其他真实帧', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true }), job({ id: `${id}-next`, status: 'completed', has_poster: true })] })
    video.poster.mockRejectedValueOnce({ status: 410 }).mockResolvedValueOnce(new Blob(['frame'], { type: 'image/jpeg' }))
    mountPage(); await vi.waitFor(() => expect(current!.findAll('.vs-poster img')).toHaveLength(1))
    expect(current!.text()).toContain('封面已过期'); expect(video.poster).toHaveBeenCalledTimes(2); expect(video.content).not.toHaveBeenCalled()
    expect(current!.findAll('.vs-stage-play')).toHaveLength(2); expect(current!.find('.vs-card-play').exists()).toBe(false)
  })
  it('已完成作品提供长期资产、下载和详情入口，封面直接按需播放', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed' })] })
    video.content.mockResolvedValue(new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }))
    mountPage(); await flushPromises()
    expect(current!.findAll('.vs-card-actions button').map(node => node.attributes('aria-label'))).toEqual(['存为长期资产', '发布到画廊', '下载', '详情'])
    expect(current!.findAll('.vs-card button').filter(node => node.text().trim() === '加载播放')).toHaveLength(0)
    expect(get('.vs-card-stage').attributes('aria-label')).toBe('加载播放')
    await get('.vs-card-stage').trigger('click'); await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true))
    expect(video.content).toHaveBeenCalledTimes(1); expect(video.get).not.toHaveBeenCalled()
  })
  it('JPEG 解码失败立即撤掉卡片及详情的裂图，回收 URL 且不自动重试', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true })] })
    video.poster.mockResolvedValue(new Blob(['broken-jpeg'], { type: 'image/jpeg' }))
    mountPage(); await vi.waitFor(() => expect(current!.find('.vs-poster img').exists()).toBe(true))
    await click('详情', '.vs-card'); expect(get('.vs-details-poster').attributes('src')).toBe('blob:studio-1')
    await get('.vs-poster img').trigger('error'); await flushPromises()
    expect(current!.find('.vs-poster img').exists()).toBe(false); expect(current!.find('.vs-details-poster').exists()).toBe(false)
    expect(current!.text()).toContain('封面图片无法解码'); expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
    expect(video.poster).toHaveBeenCalledTimes(1); expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it('同值新对象与异步观察器下，手动刷新仍重验封面；403 同步撤销详情共享帧', async () => {
    let intersect!: IntersectionObserverCallback
    vi.stubGlobal('IntersectionObserver', class {
      constructor(callback: IntersectionObserverCallback) { intersect = callback }
      observe() {}
      unobserve() {}
      disconnect() {}
    })
    const completed = job({ status: 'completed', has_poster: true })
    video.list.mockImplementation(async () => ({ items: [{ ...completed }] }))
    video.poster.mockResolvedValueOnce(new Blob(['frame'], { type: 'image/jpeg' })).mockRejectedValueOnce({ status: 403 })
    mountPage(); await flushPromises(); expect(video.poster).not.toHaveBeenCalled()
    await new Promise(resolve => setTimeout(resolve, 0))
    intersect([{ isIntersecting: true } as IntersectionObserverEntry], null as unknown as IntersectionObserver)
    await vi.waitFor(() => expect(current!.find('.vs-poster img').exists()).toBe(true))
    await click('详情', '.vs-card'); expect(current!.find('.vs-details-poster').exists()).toBe(true)
    await click('刷新索引'); await vi.waitFor(() => expect(video.poster).toHaveBeenCalledTimes(2)); await flushPromises()
    expect(current!.find('.vs-poster img').exists()).toBe(false); expect(current!.find('.vs-details-poster').exists()).toBe(false)
    expect(current!.text()).toContain('封面授权不可用'); expect(current!.text()).toContain('当前登录或原任务授权已失效')
    expect(get('.vs-card-stage').text()).not.toContain('不影响播放'); expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
    expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it.each([{ status: 410, message: '封面已过期' }, { status: 404, message: '暂无可用封面帧' }])('刷新收到 $status 时撤图并准确区分 $message', async ({ status, message }) => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true })] })
    video.poster.mockResolvedValueOnce(new Blob(['frame'], { type: 'image/jpeg' })).mockRejectedValueOnce({ status })
    mountPage(); await vi.waitFor(() => expect(current!.find('.vs-poster img').exists()).toBe(true))
    await click('刷新索引'); await vi.waitFor(() => expect(video.poster).toHaveBeenCalledTimes(2)); await flushPromises()
    expect(current!.find('.vs-poster img').exists()).toBe(false); expect(current!.text()).toContain(message)
    expect(current!.text()).not.toContain('封面授权不可用'); expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
    expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it.each(['1970-01-01T00:00:00.000Z', '2020-01-01T00:00:00.000Z'])('已过去的封面有效期 %s 不请求也不展示', async expires => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true, poster_expires_at: expires })] })
    mountPage(); await flushPromises()
    expect(current!.text()).toContain('封面已过期'); expect(current!.find('.vs-poster img').exists()).toBe(false)
    expect(video.poster).not.toHaveBeenCalled(); expect(createdUrl).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it('封面到期即时撤销卡片与详情，并在引用释放后回收对象 URL', async () => {
    vi.useFakeTimers(); vi.setSystemTime(new Date('2026-11-21T00:00:00.000Z'))
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true, poster_expires_at: '2026-11-21T00:00:05.000Z' })] })
    video.poster.mockResolvedValue(new Blob(['frame'], { type: 'image/jpeg' }))
    mountPage(); await vi.waitFor(() => expect(current!.find('.vs-poster img').exists()).toBe(true))
    await click('详情', '.vs-card'); expect(current!.find('.vs-details-poster').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(5001); await flushPromises()
    expect(current!.find('.vs-poster img').exists()).toBe(false); expect(current!.find('.vs-details-poster').exists()).toBe(false)
    expect(current!.text()).toContain('封面已过期'); expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1')
    expect(video.poster).toHaveBeenCalledTimes(1); expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it('记录切换为失效状态时回收真实帧 URL，不重复读取或额外取片', async () => {
    video.list.mockResolvedValueOnce({ items: [job({ status: 'completed', has_poster: true })] })
      .mockResolvedValueOnce({ items: [job({ status: 'expired', has_poster: false })] })
      .mockResolvedValueOnce({ items: [job({ status: 'expired', has_poster: false })] })
    video.poster.mockResolvedValue(new Blob(['frame'], { type: 'image/jpeg' }))
    mountPage(); await vi.waitFor(() => expect(current!.find('.vs-poster img').exists()).toBe(true))
    await click('刷新索引')
    expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1'); expect(current!.find('.vs-poster img').exists()).toBe(false)
    expect(current!.find('.vs-card').exists()).toBe(false)
    await click('已过期'); await flushPromises()
    expect(current!.text()).toContain('成片已经过期'); expect(video.poster).toHaveBeenCalledTimes(1); expect(video.content).not.toHaveBeenCalled(); expect(video.get).not.toHaveBeenCalled()
  })
  it('卸载中止在途封面请求，迟到字节不会创建或保留跨会话 URL', async () => {
    let finish!: (blob: Blob) => void
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true })] })
    video.poster.mockImplementation(() => new Promise<Blob>(resolve => { finish = resolve }))
    mountPage(); await vi.waitFor(() => expect(video.poster).toHaveBeenCalledTimes(1))
    const signal = video.poster.mock.calls[0][1] as AbortSignal
    current!.unmount(); current = undefined
    expect(signal.aborted).toBe(true); finish(new Blob(['late-frame'], { type: 'image/jpeg' })); await flushPromises()
    expect(createdUrl).not.toHaveBeenCalled(); expect(revokedUrl).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it('切换用户后回收旧封面并重新授权读取，不跨用户复用对象 URL', async () => {
    video.list.mockResolvedValue({ items: [job({ status: 'completed', has_poster: true })] })
    video.poster.mockResolvedValue(new Blob(['frame'], { type: 'image/jpeg' }))
    mountPage(); await vi.waitFor(() => expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-1'))
    auth.user = { id: 12 }; await vi.waitFor(() => expect(get('.vs-poster img').attributes('src')).toBe('blob:studio-2'))
    expect(revokedUrl).toHaveBeenCalledWith('blob:studio-1'); expect(video.poster).toHaveBeenCalledTimes(2)
    expect(video.get).not.toHaveBeenCalled(); expect(video.content).not.toHaveBeenCalled()
  })
  it('手机模型菜单和详情挂在创作抽屉内，Escape 每次只收起最内层', async () => {
    desktop = false; mountPage(); await flushPromises(); await click('展开 ↑')
    const sheet = get('#vs-composer').element as HTMLDialogElement
    const trigger = get('.mp-trigger').element as HTMLButtonElement
    await get('.mp-trigger-info-btn').trigger('click'); await nextTick()
    expect(sheet.querySelector('.mp-detail-popover')).not.toBeNull()
    sheet.querySelector<HTMLButtonElement>('.mp-detail-close')!.click(); await nextTick()
    trigger.click(); await nextTick()
    sheet.querySelector<HTMLButtonElement>('.mp-card .mp-info-btn')!.click(); await nextTick()
    const esc = async () => {
      document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })); await nextTick()
    }
    await esc(); expect(sheet.querySelector('.mp-detail-popover')).toBeNull(); expect(sheet.querySelector('.mp-dropdown')).not.toBeNull()
    await esc(); expect(sheet.querySelector('.mp-dropdown')).toBeNull(); expect(sheet.open).toBe(true); expect(document.activeElement).toBe(trigger)
    expect(video.create).not.toHaveBeenCalled()
  })
  it('手机先看作品；创作抽屉支持 Esc 回焦且不丢失未提交描述', async () => {
    desktop = false; mountPage(); await flushPromises(); const launcher = button('展开 ↑'); expect(get('#vs-composer').attributes('open')).toBeUndefined()
    launcher.focus(); launcher.click(); await flushPromises(); expect(modalShow).toHaveBeenCalledTimes(1); expect(document.activeElement).toBe(get('textarea').element)
    await describeShot(); await get('#vs-composer').trigger('keydown', { key: 'Escape' }); expect(document.activeElement).toBe(launcher)
    launcher.click(); await flushPromises(); expect((get('textarea').element as HTMLTextAreaElement).value).toContain('山谷'); expect(video.create).not.toHaveBeenCalled()
    await get('[aria-label="关闭创作栏"]').trigger('click'); expect(document.activeElement).toBe(launcher)
  })
  it('手机明确点击才用模态框取片，Esc 退出后还焦且释放媒体', async () => {
    desktop = false; video.list.mockResolvedValue({ items: [job({ status: 'completed' })] }); video.content.mockResolvedValue(new Blob(['\u0000\u0000\u0000\u0018ftypisom'], { type: 'video/mp4' }))
    mountPage(); await flushPromises(); expect(video.content).not.toHaveBeenCalled(); const opener = button('加载播放'); opener.focus(); opener.click()
    await vi.waitFor(() => expect(current!.find('video').exists()).toBe(true)); expect(get('.vs-player').element.tagName).toBe('DIALOG'); expect(get('.vs-player').attributes('open')).toBeDefined()
    await get('.vs-player').trigger('keydown', { key: 'Escape' }); expect(document.activeElement).toBe(opener); expect(revokedUrl).toHaveBeenCalledTimes(1); expect(video.content).toHaveBeenCalledTimes(1)
  })
})
