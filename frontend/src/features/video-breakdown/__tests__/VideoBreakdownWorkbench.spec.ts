import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import apiClient from '@/api/client'
import { i18n, initI18n } from '@/i18n'
import VideoBreakdownWorkbench from '../VideoBreakdownWorkbench.vue'

const base = '/video-breakdown'
const caps = {
  enabled: true, daily_limit: 8, remaining_today: 5, job_ttl_minutes: 43200, max_video_bytes: 1048576, max_duration_seconds: 60,
  use_media_tools_asr: true, default_model: 'auto', models: [
    { id: 'av', label: 'Native', available: true, adapter_tier: 'native_av', driver: 'gemini_native', supports_audio: true, estimated_credits_per_min: 5, max_duration_seconds: 30 },
    { id: 'local', label: 'Local', available: false, adapter_tier: 'contact_sheet', driver: 'local_mlx', estimated_credits_per_min: 1 },
  ],
}
const estimate = { requested_model: 'auto', resolved_label: 'Auto model', estimated_credits_min: 2, estimated_credits_max: 4, estimated_seconds_hint: 10, remaining_today: 5 }
const queued = { job_id: 'j1', status: 'queued', progress_pct: 0, requested_model: 'auto', created_at: '2026-12-25T00:00:00Z' }
const shots = Array.from({ length: 4 }, (_, i) => ({
  shot_id: `S${i + 1}`, start_ms: i * 1001, end_ms: (i + 1) * 1001, duration_ms: 1001,
  shot_size: '近景', camera_movement: '推镜', transition_out: '叠化', subject_action: '少女转身',
  lighting_color: '暖色', on_screen_text: '初夏', narration: '第一句',
  clone_blueprint: { first_frame_prompt: '窗边', video_prompt: '缓慢推近', replaceable_slots: ['主角'] },
}))
const completed = {
  ...queued, status: 'completed', progress_pct: 100, resolved_provider_id: 'av', failover_trace: [{ provider_id: 'other', reason: 'busy' }],
  breakdown: { schema_version: 'video_breakdown.v1', global_profile: { category: '广告', hook_0_3s: '转身', visual_style: '纪实', narrative_formula: ['开场', '结尾'] }, shots },
}
const plan = { job_id: 'j1', style: 'organic', summary: '新品展示', shots: shots.map(({ shot_id, start_ms, end_ms, duration_ms }) => ({
  shot_id, start_ms, end_ms, duration_ms, recommended_model: 'video-model', recommended_lane: 'studio', reference_strategy: '视频参考',
  rewritten_first_frame_prompt: '玻璃瓶特写', rewritten_video_prompt: '绕瓶一周', rewritten_narration: '清凉一夏',
})) }
const get = vi.mocked(apiClient.get)
const post = vi.mocked(apiClient.post)
vi.mock('@/api/client', async importOriginal => ({ ...await importOriginal<typeof import('@/api/client')>(), default: { get: vi.fn(), post: vi.fn() } }))
let wrapper: VueWrapper

beforeAll(async () => {
  i18n.global.locale.value = 'zh'
  await initI18n()
})
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  let serial = 0
  URL.createObjectURL = vi.fn(() => `blob:test-${++serial}`)
  URL.revokeObjectURL = vi.fn()
  get.mockImplementation(async path => {
    if (path === `${base}/capabilities`) return { data: { code: 0, message: 'success', data: structuredClone(caps) } }
    if (path === `${base}/jobs`) return { data: { items: [queued] } }
    if (path === `${base}/jobs/j1`) return { data: completed }
    if (path === `${base}/jobs/j1/markdown`) return { data: { video_md: '# Shot report' } }
    throw new Error(`Unexpected GET ${path}`)
  })
  post.mockImplementation(async (path, data) => {
    if (path === `${base}/quote`) return { data: data.model === 'auto' ? estimate : { ...estimate, requested_model: 'av', resolved_label: 'Chosen model' } }
    if (path === `${base}/jobs`) return { data: queued }
    if (path === `${base}/jobs/j1/clone-plan`) return { data: plan }
    if (path === `${base}/jobs/j1/to-canvas`) return { data: { board_id: 'board-1', shot_count: 4, created: false } }
    throw new Error(`Unexpected POST ${path}`)
  })
})
afterEach(() => {
  if (wrapper?.exists()) wrapper.unmount()
  vi.useRealTimers()
  vi.resetAllMocks()
})
async function mountWorkbench(boardId?: string) {
  wrapper = mount(VideoBreakdownWorkbench, { attachTo: document.body, props: { boardId }, global: { plugins: [createPinia(), i18n], stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
}
async function pick(duration = 4.004, bytes = 16) {
  const file = new File([new Uint8Array(bytes)], 'sample.mp4', { type: 'video/mp4' })
  await wrapper.get('.vb-drop').trigger('drop', { dataTransfer: { files: [file] } })
  const video = wrapper.find('video')
  if (video.exists()) {
    Object.defineProperties(video.element, { duration: { value: duration }, videoWidth: { value: 1080 }, videoHeight: { value: 1920 } })
    await video.trigger('loadedmetadata')
    await flushPromises()
  }
  return file
}
function button(text: string) {
  return wrapper.findAll('button').find(item => item.text() === text)!
}

describe('Video breakdown workbench', () => {
  it('reserves the topbar, upload panel and history while capabilities load', async () => {
    get.mockReturnValueOnce(new Promise(() => {}))
    await mountWorkbench()
    expect(wrapper.findAll('.vb-topbar-actions .wb-skel')).toHaveLength(1)
    expect(wrapper.find('.vb-workspace[role="status"] .vb-drop-skel').exists()).toBe(true)
    expect(wrapper.findAll('.vb-recent-grid .wb-skel')).toHaveLength(3)
  })
  it('hides daily quota pill when daily_limit is 0 and formats single-value prorated quotes cleanly', async () => {
    get.mockImplementation(async path => {
      if (path === `${base}/capabilities`) return { data: { code: 0, message: 'success', data: { ...structuredClone(caps), daily_limit: 0, remaining_today: 0 } } }
      if (path === `${base}/jobs`) return { data: { items: [] } }
      throw new Error(`Unexpected GET ${path}`)
    })
    post.mockImplementation(async path => {
      if (path === `${base}/quote`) {
        return { data: { requested_model: 'auto', resolved_label: 'Gemini 4 Neon', estimated_credits_min: 0.9, estimated_credits_max: 0.9, estimated_seconds_hint: 45, remaining_today: 0 } }
      }
      throw new Error(`Unexpected POST ${path}`)
    })
    await mountWorkbench()
    expect(wrapper.find('.vb-quota-pill').exists()).toBe(false)
    await pick(29.5)
    expect(wrapper.text()).toContain('预计 0.9 点 · 约 45 秒')
    expect(wrapper.text()).toContain('成功后按实扣点')
    expect(wrapper.text()).toContain('按实际时长折算')
    expect(wrapper.text()).not.toContain('预估不扣点')
    expect(button('开始拆解').attributes('disabled')).toBeUndefined()
  })
  it('displays 30-day automatic cleanup notice and per-job remaining TTL in history panel and drawer', async () => {
    const recentJob = { ...queued, created_at: new Date(Date.now() - 2 * 86_400_000).toISOString() }
    get.mockImplementation(async path => {
      if (path === `${base}/capabilities`) return { data: { code: 0, message: 'success', data: structuredClone(caps) } }
      if (path === `${base}/jobs`) return { data: { items: [recentJob] } }
      throw new Error(`Unexpected GET ${path}`)
    })
    await mountWorkbench()
    expect(wrapper.find('.vb-recent-panel .vb-retention-banner').text()).toContain('历史记录仅保留 30 天，到期自动清理')
    expect(wrapper.find('.vb-recent-panel .vb-expiry-tag').text()).toBe('剩余 28 天')
    await wrapper.findAll('.vb-top-btn').find(btn => btn.text().includes('历史任务'))!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.vb-history-drawer .vb-retention-banner').text()).toContain('历史记录仅保留 30 天，到期自动清理')
    expect(wrapper.find('.vb-history-drawer .vb-expiry-tag').text()).toBe('剩余 28 天')
  })
  it('loads capabilities, reads metadata locally and refreshes free quotes on model changes', async () => {
    await mountWorkbench()
    expect(get.mock.calls.map(([path]) => path)).toEqual([`${base}/capabilities`, `${base}/jobs`])
    expect(wrapper.get('[value="local"]').attributes('disabled')).toBeDefined()
    expect(post).not.toHaveBeenCalled()
    await pick()
    expect(wrapper.text()).toContain('1080 × 1920')
    expect(wrapper.text()).toContain('2–4 点')
    expect(post).toHaveBeenCalledWith(`${base}/quote`, { duration_seconds: 5, model: 'auto' }, expect.anything())
    await wrapper.get('[value="av"]').setValue()
    await flushPromises()
    expect(post).toHaveBeenLastCalledWith(`${base}/quote`, { duration_seconds: 5, model: 'av' }, expect.anything())
    expect(wrapper.text()).toContain('Chosen model')
    expect(post).toHaveBeenCalledTimes(2)
  })

  it.each([{ enabled: false }, { models: [] }])('does not fetch history or quote when unavailable: %j', async overrides => {
    get.mockResolvedValueOnce({ data: { ...caps, ...overrides } })
    await mountWorkbench()
    expect(wrapper.text()).toContain('视频拆解功能待管理员配置识别渠道后开启')
    expect(wrapper.find('input').exists()).toBe(false)
    expect(get).toHaveBeenCalledTimes(1)
    expect(post).not.toHaveBeenCalled()
  })

  it('does not replace the new model quote with a late response', async () => {
    let finish!: (value: { data: typeof estimate }) => void
    post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    await mountWorkbench()
    await pick()
    await wrapper.get('[value="av"]').setValue()
    await flushPromises()
    expect(post.mock.calls[0][2]?.signal?.aborted).toBe(true)
    finish({ data: estimate })
    await flushPromises()
    expect(wrapper.text()).toContain('Chosen model')
    expect(wrapper.text()).not.toContain('Auto model')
  })

  it('rejects oversized, overlong and model-incompatible videos before quoting', async () => {
    await mountWorkbench()
    await pick(2, caps.max_video_bytes + 1)
    expect(wrapper.text()).toContain('文件过大')
    await pick(61)
    expect(wrapper.text()).toContain('超出时长限制')
    await wrapper.get('[value="av"]').setValue()
    await pick(31)
    expect(button('开始拆解').attributes('disabled')).toBeDefined()
    expect(post).not.toHaveBeenCalled()
  })

  it('submits a multipart job, waits 1.5 seconds and stops at four shots with a failover notice', async () => {
    await mountWorkbench()
    const file = await pick()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    const [, body, config] = post.mock.calls[1]
    expect(post.mock.calls[1][0]).toBe(`${base}/jobs`)
    expect(config?.skipAuthReplay).toBe(true)
    expect(Object.fromEntries(body.entries())).toEqual({ file, detector: 'histogram', transcribe: 'true', model: 'auto', idempotency_key: expect.any(String) })
    expect(wrapper.get('progress').attributes('value')).toBe('0')
    await vi.advanceTimersByTimeAsync(1499)
    expect(get.mock.calls.some(([p]) => p.endsWith('/j1'))).toBe(false)
    await vi.advanceTimersByTimeAsync(1)
    expect(wrapper.findAll('.vb-shot')).toHaveLength(4)
    expect(wrapper.text()).toContain('00:01.001')
    expect(wrapper.text()).toContain('已自动切换至备用模型完成')
    await vi.advanceTimersByTimeAsync(5000)
    expect(get.mock.calls.filter(([p]) => p.endsWith('/j1'))).toHaveLength(1)
  })

  it('sends the selected clone plan to the originating board and links to the receipt', async () => {
    await mountWorkbench('board-1')
    await wrapper.get('.vb-history button').trigger('click')
    await flushPromises()
    await button('爆款复刻').trigger('click')
    await wrapper.get('[value="organic"]').setValue()
    await wrapper.get('[name="target_product"]').setValue('汽水')
    await wrapper.get('.vb-fields + div input').setValue(true)
    await button('生成复刻蓝图').trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith(`${base}/jobs/j1/clone-plan`, { style: 'organic', target_product: '汽水', use_source_video_ref: true }, expect.objectContaining({ skipAuthReplay: true }))
    expect(wrapper.text()).toContain('绕瓶一周')
    expect(wrapper.text()).toContain('video-model')
    await button('导入无限画布').trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith(`${base}/jobs/j1/to-canvas`, { board_id: 'board-1', use_clone_plan: true, clone_plan: plan }, expect.objectContaining({ skipAuthReplay: true }))
    expect(wrapper.getComponent(RouterLinkStub).props('to')).toEqual({ path: '/creative-canvas', query: { board: 'board-1' } })
  })

  it('retrieves missing Markdown only on export and can import the original shots into a new board', async () => {
    await mountWorkbench()
    await wrapper.get('.vb-history button').trigger('click')
    await flushPromises()
    expect(get.mock.calls.some(([p]) => p.endsWith('/markdown'))).toBe(false)
    await button('导出').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('# Shot report')
    expect(wrapper.text()).toContain('video_breakdown.v1')
    await button('导入无限画布').trigger('click')
    expect(post).toHaveBeenCalledWith(`${base}/jobs/j1/to-canvas`, { use_clone_plan: false }, expect.anything())
  })

  it('cancels tracking on unmount', async () => {
    await mountWorkbench()
    await pick()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(3000)
    expect(get.mock.calls.some(([p]) => p.endsWith('/j1'))).toBe(false)
  })
})
