import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, reactive } from 'vue'
import VideoStudioView from '@/views/user/VideoStudioView.vue'
import type { VideoJob, VideoModel, VideoSubmission } from '@/features/video-studio/api'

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

const auth = reactive<{ user: { id: number } | null; isAuthenticated: boolean }>({ user: { id: 19 }, isAuthenticated: true })

const h3Standard: VideoModel = {
  id: 'minimax/h3',
  label: 'H3',
  provider: 'h3',
  duration_mode: 'selectable',
  min_seconds: 4,
  max_seconds: 15,
  default_seconds: 5,
  sizes: ['1344x768', '768x1344', '768x768'],
  supports_frames: true,
  supports_seed: false,
  max_references: 10,
  reference_kinds: ['image', 'video', 'audio'],
  quotes: Object.fromEntries(Array.from({ length: 12 }, (_, n) => [n + 4, (n + 4) * 0.25])),
  currency: 'CNY',
  quote_id: 'a'.repeat(64),
}

const h3LegacyImageOnly: VideoModel = {
  ...h3Standard,
  max_references: 2,
  reference_kinds: ['image'],
  quote_id: 'b'.repeat(64),
}

const klingModel: VideoModel = {
  ...h3Standard,
  id: 'kling-video-v3',
  label: '可灵 3.0',
  provider: 'kling',
  min_seconds: 5,
  sizes: ['1280x720', '720x1280'],
  max_references: 0,
  reference_kinds: ['image'],
  quotes: { 5: 1.6 },
  quote_id: 'c'.repeat(64),
}

const museModel: VideoModel = {
  ...h3Standard,
  id: 'muse-video',
  label: 'Muse',
  provider: 'muse',
  duration_mode: 'automatic',
  min_seconds: 6,
  max_seconds: 6,
  default_seconds: 6,
  sizes: ['16:9', '9:16'],
  supports_frames: false,
  max_references: 10,
  reference_kinds: ['image', 'video', 'audio', 'file'],
  quotes: { 6: 1.5 },
  quote_id: 'd'.repeat(64),
}

const pngFile = (name = '首帧.png') =>
  new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52])], name, { type: 'image/png' })

const mp4File = (name = '参考镜头.mp4', extraBytes = 0) => {
  const head = new Uint8Array([0, 0, 0, 0x18, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 1])
  const data = extraBytes > 0 ? new Uint8Array(head.length + extraBytes) : head
  if (extraBytes > 0) data.set(head, 0)
  return new File([data], name, { type: 'video/mp4' })
}

const job = (overrides: Partial<VideoJob> = {}): VideoJob => ({
  id: '11111111-2222-4333-8444-555555555555',
  model: h3Standard.id,
  status: 'queued',
  seconds: 5,
  size: '1344x768',
  created_at: '2026-12-02T04:00:00Z',
  ...overrides,
})

let current: ReturnType<typeof mount> | undefined
const mountPage = () => {
  current = mount(VideoStudioView, { attachTo: document.body })
  return current
}
const get = (selector: string) => current!.get(selector)

function button(label: string, area = 'body') {
  const el = [...document.querySelectorAll<HTMLButtonElement>(`${area} button`)]
    .find(b => b.textContent?.trim() === label || b.getAttribute('aria-label') === label)
  if (!el) throw new Error(`缺少按钮：${label}`)
  return el
}

async function click(label: string, area?: string) {
  button(label, area).click()
  await flushPromises()
}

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

async function uploadByAria(label: string, file: File) {
  const input = get(`input[aria-label="${label}"]`)
  Object.defineProperty(input.element, 'files', { configurable: true, value: [file] })
  await input.trigger('change')
  await vi.waitFor(() => expect(document.body.textContent).not.toContain('正在检查素材…'))
}

async function describeShot(text = '镜头缓慢推近，光影自然流动。') {
  await get('textarea').setValue(text)
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.resetAllMocks()
  sessionStorage.clear()
  auth.isAuthenticated = true
  auth.user = { id: 19 }
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    value: (media: string) => ({ media, matches: media.includes('821px'), addEventListener() {}, removeEventListener() {} }),
  })
  vi.stubGlobal('IntersectionObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  })
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value: vi.fn(function (this: HTMLDialogElement) { this.setAttribute('open', '') }) },
    close: { configurable: true, value: vi.fn(function (this: HTMLDialogElement) { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) }) },
  })
  Object.defineProperties(URL, {
    createObjectURL: { configurable: true, value: vi.fn(() => 'blob:mock-preview') },
    revokeObjectURL: { configurable: true, value: vi.fn() },
  })
  sources.pendingImage.mockReturnValue(null)
  video.models.mockResolvedValue({ enabled: true, items: [h3Standard, klingModel, museModel] })
  video.list.mockResolvedValue({ items: [] })
  video.create.mockImplementation(async (body: VideoSubmission) => job({ id: body.request_id, model: body.model, seconds: body.seconds ?? 5 }))
  video.get.mockImplementation(async (id: string) => job({ id }))
})

afterEach(() => {
  current?.unmount()
  current = undefined
  document.body.replaceChildren()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('目标 A：标准 H3 参考视频入口、校验复用与路由说明', () => {
  it('标准 H3 在默认首尾帧视图即提供清楚可达的“上传参考视频”入口与诚实路由提示，不暴露内部渠道或账号；不支持视频参考的模型不展示', async () => {
    mountPage()
    await flushPromises()

    const refVideoInput = current!.find('input[type=file][aria-label="上传参考视频"]')
    expect(refVideoInput.exists()).toBe(true)
    expect(refVideoInput.attributes('accept')).toContain('video/mp4')
    expect(refVideoInput.attributes('accept')).toContain('video/webm')
    expect(current!.find('.vs-ref-video-bar').text()).toContain('上传参考视频')
    expect(current!.find('.vs-ref-video-bar').text()).toMatch(/支持视频.*渠道/)
    expect(current!.find('.vs-ref-video-bar').text()).toMatch(/兼容.*默认路由/)
    expect(current!.text()).not.toMatch(/GoodPut|WorkBuddy|account/i)

    await chooseModel('可灵 3.0')
    expect(current!.find('.vs-ref-video-bar').exists()).toBe(false)
    await chooseModel('Muse')
    expect(current!.find('.vs-ref-video-bar').exists()).toBe(false)

    current!.unmount()
    video.models.mockResolvedValue({ enabled: true, items: [h3LegacyImageOnly] })
    mountPage()
    await flushPromises()
    expect(current!.find('.vs-ref-video-bar').exists()).toBe(false)
  })

  it('通过“上传参考视频”直传 MP4 复用统一槽位（不重复控件），保留顺序且仅发送 JSON references 不混发首尾帧', async () => {
    mountPage()
    await flushPromises()
    await describeShot()

    await uploadByAria('上传参考视频', mp4File('运镜参考.mp4'))
    expect(current!.text()).toContain('运镜参考.mp4')
    expect(current!.findAll('.vs-slot .vs-drop.is-filled')).toHaveLength(1)
    expect(current!.find('.vs-ref-video-bar').text()).toMatch(/当前包含参考视频|已添加参考视频/)

    // 追加一张参考图并调整顺序，验证与原有 VideoMaterials 槽位完全统一
    await uploadByAria('上传参考素材 2', pngFile('人物图.png'))
    expect(current!.findAll('.vs-slot .vs-drop.is-filled')).toHaveLength(2)
    await click('交换参考素材顺序')

    await get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const body: VideoSubmission = video.create.mock.calls[0][0]
    expect(body.model).toBe('minimax/h3')
    expect(body.first_frame).toBeUndefined()
    expect(body.last_frame).toBeUndefined()
    expect(body.references).toEqual([
      expect.stringMatching(/^data:image\/png;base64,/),
      expect.stringMatching(/^data:video\/mp4;base64,/),
    ])
  })

  it('首尾帧已有图片时点“上传参考视频”先确认模式转换以保证模式隔离；取消保留原首帧，确认后保留顺序再追加参考视频', async () => {
    mountPage()
    await flushPromises()
    await describeShot()

    await uploadByAria('上传首帧', pngFile('开场首帧.png'))
    expect(current!.find('input[type=file][aria-label="上传参考视频"]').exists()).toBe(false)
    await click('上传参考视频', '.vs-ref-video-bar')
    expect(current!.text()).toContain('更改素材用途')

    await click('取消切换')
    expect(current!.find('input[aria-label="替换首帧"]').exists()).toBe(true)

    await click('上传参考视频', '.vs-ref-video-bar')
    await click('确认改作参考素材')
    await uploadByAria('上传参考视频', mp4File('动作参考.mp4'))

    // 含参考视频时切换回首尾帧被阻止
    await click('首尾帧', '.vs-segment')
    expect(current!.text()).toContain('首尾帧仅支持图片')
    await click('撤销这次选择')

    await get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const body: VideoSubmission = video.create.mock.calls[0][0]
    expect(body.first_frame).toBeUndefined()
    expect(body.references).toEqual([
      expect.stringMatching(/^data:image\/png;base64,/),
      expect.stringMatching(/^data:video\/mp4;base64,/),
    ])
  })

  it('“上传参考视频”复用原文件校验与 8 MiB 整份请求预算，阻止非法/伪装/超限文件且零提交', async () => {
    mountPage()
    await flushPromises()
    await describeShot()

    await uploadByAria('上传参考视频', new File(['plain'], 'note.txt', { type: 'text/plain' }))
    expect(current!.text()).toContain('MP4')
    expect((get('button[type=submit]').element as HTMLButtonElement).disabled).toBe(true)

    await uploadByAria('上传参考视频', new File(['not-mp4-header'], 'fake.mp4', { type: 'video/mp4' }))
    expect(current!.text()).toContain('内容与声明格式不符')
    expect((get('button[type=submit]').element as HTMLButtonElement).disabled).toBe(true)

    await uploadByAria('上传参考视频', mp4File('oversize.mp4', 6 * 1024 * 1024))
    expect(current!.text()).toContain('整份请求的 8 MiB')
    expect((get('button[type=submit]').element as HTMLButtonElement).disabled).toBe(true)

    await get('.vs-form').trigger('submit')
    await flushPromises()
    expect(video.create).not.toHaveBeenCalled()
  })
})

describe('目标 B：慢提交实时在途卡片、去重、权威轮询与防重复提交', () => {
  it('整页重载后列表已查到同一运行中任务：解除待核提示，但绝不重发', async () => {
    const id = '11111111-2222-4333-8444-555555555555'
    sessionStorage.setItem('sub2:video-studio:intents:19', JSON.stringify({ heldByScope: { standalone: id }, pending: [id] }))
    video.list.mockResolvedValueOnce({ items: [job({ id, status: 'running' })] })
    mountPage()
    await flushPromises()
    expect(get(`#vs-job-${id} .vs-status`).attributes('data-state')).toBe('running')
    expect(current!.find('.vs-outstanding').exists()).toBe(false)
    expect(get('.vs-receipt').text()).toContain('正在生成')
    expect(current!.find('button[type=submit]').exists()).toBe(false)
    expect(video.create).not.toHaveBeenCalled()
  })

  it('列表先返回已完成，随后收到较早的排队回执：保留完成状态、真实时长和结算', async () => {
    let ack!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { ack = resolve }))
    mountPage()
    await flushPromises()
    await describeShot()
    await get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const id = video.create.mock.calls[0][0].request_id as string
    video.list.mockResolvedValueOnce({ items: [job({ id, status: 'completed', actual_duration_ms: 5017, charged_amount: 1, charged_currency: 'CNY' })] })
    await click('刷新索引')
    expect(get(`#vs-job-${id} .vs-status`).attributes('data-state')).toBe('completed')
    ack(job({ id, status: 'queued' }))
    await flushPromises()
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(get(`#vs-job-${id} .vs-status`).attributes('data-state')).toBe('completed')
    expect(get('.vs-receipt').text()).not.toContain('正在生成')
    expect(get('.vs-follow').text()).toContain('已完成')
    await get(`#vs-job-${id} .vs-details-button`).trigger('click')
    await nextTick()
    expect(get('.vs-job-details').text()).toContain('视频时长5 秒')
    expect(get('.vs-job-details').text()).toContain('1 CNY · 已结算')
    expect(video.create).toHaveBeenCalledTimes(1)
  })

  it.each(['submitting', 'uncertain'] as const)('整页重载后列表仅查到 %s 或未查到时保持待核，不冒充已确认或成功，也不重发', async status => {
    const id = '22222222-3333-4444-8555-666666666666'
    sessionStorage.setItem('sub2:video-studio:intents:19', JSON.stringify({ heldByScope: { standalone: id }, pending: [id] }))
    video.list.mockResolvedValueOnce({ items: [job({ id, status })] })
    mountPage()
    await flushPromises()

    expect(current!.find('.vs-outstanding').exists()).toBe(true)
    expect(get('.vs-receipt').text()).toContain('未收到服务端回执')
    expect(get('.vs-receipt').text()).not.toContain('另起新草稿')
    expect(current!.find('button[type=submit]').exists()).toBe(false)
    expect(video.create).not.toHaveBeenCalled()
    expect(video.get).not.toHaveBeenCalled()
  })

  it('列表先返回 running 时，较早的 queued 回执不倒退且继续轮询；若前一观测较旧（queued）则允许回执推进到 completed 且不重启轮询', async () => {
    vi.useFakeTimers()
    let ack1!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { ack1 = resolve }))
    mountPage()
    await flushPromises()
    await describeShot()

    await get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const id1 = video.create.mock.calls[0][0].request_id as string

    // 列表先拿到 running
    video.list.mockResolvedValueOnce({ items: [job({ id: id1, status: 'running' })] })
    await click('刷新索引')
    expect(get(`#vs-job-${id1} .vs-status`).attributes('data-state')).toBe('running')

    // 较早的 queued 回执到达 -> 保持 running 且表单与跟踪均使用 running，继续轮询
    ack1(job({ id: id1, status: 'queued' }))
    await flushPromises()
    expect(get(`#vs-job-${id1} .vs-status`).attributes('data-state')).toBe('running')
    expect(get('.vs-receipt').text()).toContain('正在生成')
    expect(get('.vs-follow').text()).toContain('生成中')

    video.get.mockResolvedValueOnce(job({ id: id1, status: 'completed', charged_amount: 1.25, charged_currency: 'CNY' }))
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(get(`#vs-job-${id1} .vs-status`).attributes('data-state')).toBe('completed')

    // 第二单：列表先拿到较旧的 queued，随后 POST 回执返回更新的 completed -> 允许向前推进，且不启动多余轮询
    await click('另起新草稿')
    await describeShot('验证较旧观测可推进')
    let ack2!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { ack2 = resolve }))
    await get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    const id2 = video.create.mock.calls[1][0].request_id as string

    video.list.mockResolvedValueOnce({ items: [job({ id: id2, status: 'queued' }), job({ id: id1, status: 'completed' })] })
    await click('刷新索引')
    expect(get(`#vs-job-${id2} .vs-status`).attributes('data-state')).toBe('queued')

    ack2(job({ id: id2, status: 'completed', actual_duration_ms: 4800, charged_amount: 1.5, charged_currency: 'CNY' }))
    await flushPromises()
    expect(get(`#vs-job-${id2} .vs-status`).attributes('data-state')).toBe('completed')
    expect(get('.vs-follow').text()).toContain('已完成')
    expect(get('.vs-receipt').text()).not.toContain('正在生成')

    const getsBefore = video.get.mock.calls.length
    await vi.advanceTimersByTimeAsync(12_000)
    await flushPromises()
    expect(video.get).toHaveBeenCalledTimes(getsBefore)
    expect(video.create).toHaveBeenCalledTimes(2)
  })

  it('已过期任务不被较早的 completed 或 queued 快照倒退覆盖', async () => {
    let ack!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { ack = resolve }))
    mountPage()
    await flushPromises()
    await describeShot()

    await get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const id = video.create.mock.calls[0][0].request_id as string

    video.list.mockResolvedValueOnce({ items: [job({ id, status: 'expired' })] })
      .mockResolvedValueOnce({ items: [job({ id, status: 'expired' })] })
    await click('刷新索引')
    // 过期后默认列表自动隐藏，迟到的 completed 回执不得把已过期任务倒退复活回默认列表
    expect(current!.find(`#vs-job-${id}`).exists()).toBe(false)

    ack(job({ id, status: 'completed', has_poster: true }))
    await flushPromises()
    expect(current!.find(`#vs-job-${id}`).exists()).toBe(false)
    await click('已过期')
    expect(get(`#vs-job-${id} .vs-status`).attributes('data-state')).toBe('expired')
    expect(video.poster).not.toHaveBeenCalled()
    expect(video.create).toHaveBeenCalledTimes(1)
  })

  it('无历史请求时页面加载不发生成也不造假卡片；提交发出回执未到时“我的视频”立刻显示同 request_id 在途卡片且不误报待核网络错误', async () => {
    let resolveCreate!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { resolveCreate = resolve }))

    mountPage()
    await flushPromises()
    expect(video.create).not.toHaveBeenCalled()
    expect(video.get).not.toHaveBeenCalled()
    expect(current!.findAll('.vs-card')).toHaveLength(0)

    await describeShot()
    const submitPromise = get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    await nextTick()

    const reqId = video.create.mock.calls[0][0].request_id as string
    // 1. 列表立刻有一张同 request_id 的卡片
    const cards = current!.findAll('.vs-card')
    expect(cards).toHaveLength(1)
    expect(cards[0].attributes('id')).toBe(`vs-job-${reqId}`)
    expect(cards[0].get('.vs-status').attributes('data-state')).toBe('submitting')
    expect(cards[0].text()).toContain('正在提交，等待服务端确认')

    // 2. 区分正常在途与真实待核网络错误：顶部不弹出黄色未确认警报，不抢跑 GET/poster/content
    expect(current!.find('.vs-outstanding').exists()).toBe(false)
    expect(video.get).not.toHaveBeenCalled()
    expect(video.poster).not.toHaveBeenCalled()
    expect(video.content).not.toHaveBeenCalled()

    // 3. 表单立刻锁定原单号，不能重复确认生成，不出现“确认生成视频”发送按钮或“另起新草稿”
    expect(current!.find('button[type=submit]').exists()).toBe(false)
    expect(get('.vs-receipt').text()).toContain(reqId)
    expect(get('.vs-receipt').text()).toContain('等待服务端确认')
    expect(get('.vs-receipt').text()).not.toContain('另起新草稿')
    await get('.vs-form').trigger('submit')
    expect(video.create).toHaveBeenCalledTimes(1)

    // 4. 打开该在途卡片详情不伪造账单、时长或媒体
    await cards[0].get('.vs-details-button').trigger('click')
    await nextTick()
    expect(get('.vs-job-id code').text()).toBe(reqId)
    expect(get('.vs-job-details').text()).toContain('未知（未返回真实结算）')
    expect((get('.vs-delivery-download-btn').element as HTMLButtonElement).disabled).toBe(true)
    await get('[aria-label="关闭详情"]').trigger('click')

    // 5. HTTP 回执返回 queued：同 ID 去重合并为 1 张卡，表单在未完成前仍不恢复为发送按钮
    resolveCreate(job({ id: reqId, status: 'queued', model: h3Standard.id, seconds: 5 }))
    await submitPromise
    await flushPromises()

    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('queued')
    expect(current!.find('button[type=submit]').exists()).toBe(false)
    expect(get('.vs-receipt').text()).toContain(reqId)
  })

  it('慢请求回执后轮询权威状态并更新同一张卡片，绝不重复建卡或伪造完成状态', async () => {
    vi.useFakeTimers()
    let resolveCreate!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { resolveCreate = resolve }))

    mountPage()
    await flushPromises()
    await describeShot()

    const submitPromise = get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const reqId = video.create.mock.calls[0][0].request_id as string

    resolveCreate(job({ id: reqId, status: 'running' }))
    await submitPromise
    await flushPromises()
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('running')

    video.get.mockResolvedValueOnce(job({ id: reqId, status: 'completed', charged_amount: 1.25, charged_currency: 'CNY' }))
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    expect(video.get).toHaveBeenCalledWith(reqId, expect.any(AbortSignal))
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('completed')
    expect(video.create).toHaveBeenCalledTimes(1)
  })

  it('慢请求发生超时/503 网络错误时，同卡片切换为“状态待核实”并显示待核警报，仅允许查原单不重发', async () => {
    let rejectCreate!: (reason: unknown) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>((_, reject) => { rejectCreate = reject }))

    mountPage()
    await flushPromises()
    await describeShot()

    const submitPromise = get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const reqId = video.create.mock.calls[0][0].request_id as string
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('submitting')
    expect(current!.find('.vs-outstanding').exists()).toBe(false)

    rejectCreate(new Error('timeout'))
    await submitPromise
    await flushPromises()

    // 区分真实待核网络错误
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('uncertain')
    expect(current!.find('.vs-outstanding').exists()).toBe(true)
    expect(get('.vs-receipt').text()).toContain('未收到服务端回执')
    expect(get('.vs-receipt').text()).not.toContain('另起新草稿')

    // 点击卡片上的“核对原任务”只查原单，同 ID 替换为服务端权威结果
    video.get.mockResolvedValueOnce(job({ id: reqId, status: 'running' }))
    await get(`#vs-job-${reqId} .vs-query-button`).trigger('click')
    await flushPromises()

    expect(video.get).toHaveBeenCalledWith(reqId, expect.any(AbortSignal))
    expect(video.create).toHaveBeenCalledTimes(1)
    expect(current!.findAll('.vs-card')).toHaveLength(1)
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('running')
    expect(current!.find('.vs-outstanding').exists()).toBe(false)
  })

  it('在途期间刷新索引与分页去重：后端未落库时保留本地卡片，后端已落库时用权威状态覆盖且不重复；明确 400 拒绝则撤销本地卡片', async () => {
    const existingId = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa'
    const olderId = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb'
    video.list.mockResolvedValueOnce({ items: [job({ id: existingId, status: 'completed' })], next_cursor: existingId })

    let resolveCreate!: (value: VideoJob) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>(resolve => { resolveCreate = resolve }))

    mountPage()
    await flushPromises()
    await describeShot()

    const submitPromise = get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(1))
    const reqId = video.create.mock.calls[0][0].request_id as string
    expect(current!.findAll('.vs-card')).toHaveLength(2)

    // 刷新索引 1：后端尚未返回 reqId -> 本地卡片必须保留，不丢失
    video.list.mockResolvedValueOnce({ items: [job({ id: existingId, status: 'completed' })], next_cursor: existingId })
    await click('刷新索引')
    expect(current!.findAll('.vs-card')).toHaveLength(2)
    expect(current!.find(`#vs-job-${reqId}`).exists()).toBe(true)

    // 分页加载：下一页恰好返回同 reqId 的权威记录 -> 服务端权威记录覆盖本地占位并去重
    video.list.mockResolvedValueOnce({ items: [job({ id: reqId, status: 'running' }), job({ id: olderId, status: 'completed' })] })
    await click('加载更多记录')
    expect(current!.findAll(`#vs-job-${reqId}`)).toHaveLength(1)
    expect(get(`#vs-job-${reqId} .vs-status`).attributes('data-state')).toBe('running')
    expect(current!.findAll('.vs-card')).toHaveLength(3)

    // 原 POST 回执到达 -> 依然严格去重
    resolveCreate(job({ id: reqId, status: 'running' }))
    await submitPromise
    await flushPromises()
    expect(current!.findAll(`#vs-job-${reqId}`)).toHaveLength(1)
    expect(current!.findAll('.vs-card')).toHaveLength(3)

    // 另起新草稿并触发明确 400 拒绝 -> 临时本地卡片被撤销移除，表单恢复可用
    await click('另起新草稿')
    await describeShot('再次测试拒绝')
    let reject400!: (err: unknown) => void
    video.create.mockImplementationOnce(() => new Promise<VideoJob>((_, reject) => { reject400 = reject }))
    const rejectPromise = get('.vs-form').trigger('submit')
    await vi.waitFor(() => expect(video.create).toHaveBeenCalledTimes(2))
    const rejectedId = video.create.mock.calls[1][0].request_id as string
    expect(current!.find(`#vs-job-${rejectedId}`).exists()).toBe(true)

    reject400({ status: 400, message: '参数无效' })
    await rejectPromise
    await flushPromises()
    expect(current!.find(`#vs-job-${rejectedId}`).exists()).toBe(false)
    expect(current!.find('button[type=submit]').exists()).toBe(true)
    expect(current!.text()).toContain('参数无效')
  })
})

describe('补充契约：Muse 提交前固定计费秒说明', () => {
  it('Muse 有效报价时按目录 default_seconds 显示固定计费秒且不写死价格/币种；缺少有效报价或秒数时不显示推算值', async () => {
    video.models.mockResolvedValue({
      enabled: true,
      items: [{ ...museModel, default_seconds: 8, min_seconds: 8, max_seconds: 8, quotes: { 8: 2.4 } }],
    })
    mountPage()
    await flushPromises()

    const hint = get('.vs-submit .vs-hint').text()
    expect(hint).toContain('按默认档报价')
    expect(hint).toContain('固定 8 个计费秒')
    expect(hint).toContain('成片时长由渠道决定，不按播放时长补扣')
    expect(hint).not.toMatch(/CNY|USD|¥|\$|2\.4/)
    expect(current!.text()).not.toContain('渠道自动')

    current!.unmount()
    video.models.mockResolvedValue({
      enabled: true,
      items: [{ ...museModel, default_seconds: 6, quotes: {} }],
    })
    mountPage()
    await flushPromises()

    expect(current!.text()).not.toContain('固定 6 个计费秒')
    expect(current!.text()).toContain('报价不可用')
  })
})
