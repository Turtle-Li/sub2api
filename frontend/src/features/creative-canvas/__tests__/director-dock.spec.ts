import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { parseScriptBreakdownOutput } from '../directorProtocol'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick, ref } from 'vue'
import { useAuthStore } from '@/stores/auth'
import * as playgroundApi from '@/api/playground'
import { PlaygroundSSEParser } from '@/features/playground/protocols'
import { createWorkspaceDurationStore } from '@/features/video-studio/mediaDuration'
import { creativeCanvasApi } from '../api'
import CanvasDirectorDock from '../CanvasDirectorDock.vue'
import CanvasInspector from '../CanvasInspector.vue'
import { useCanvasDirector } from '../useCanvasDirector'
import type { CanvasNodeDoc, CreativeCanvas } from '../types'

const BOARD_ID = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa'
const GROUP_ID = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb'
const NOTE_ID = 'cccccccc-cccc-4ccc-8ccc-cccccccccccc'
const SHOT1_ID = 'dddddddd-dddd-4ddd-8ddd-dddddddddddd'
const SHOT2_ID = 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee'

function makeBoard(rev = 1): CreativeCanvas {
  return {
    id: BOARD_ID,
    title: '测试分镜画布',
    revision: rev,
    updated_at: '2026-12-04T09:00:00Z',
    document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [], edges: [] },
    assets: {},
    attempts: [],
  }
}

function mockCatalogReady() {
  vi.spyOn(creativeCanvasApi, 'getDirectorCapabilities').mockResolvedValue({
    enabled: true,
    playground_enabled: true,
    max_shots: 8,
    min_shots: 1,
    max_anchors: 6,
    max_nodes_per_board: 160,
    max_edges_per_board: 320,
    presets: [{ id: 'cinematic', label: '电影叙事', default_shots: 4 }],
  })

  vi.spyOn(playgroundApi, 'getPlaygroundCatalog').mockResolvedValue({
    groups: [
      {
        id: 7,
        name: '标准文本组',
        description: '',
        platform: 'openai',
        subscription_type: 'standard',
        rate_multiplier: 1,
        peak_rate_enabled: false,
        peak_start: '',
        peak_end: '',
        peak_rate_multiplier: 1,
        is_exclusive: false,
        long_context_pricing_enabled: false,
        has_active_subscription: false,
        models: [
          {
            name: 'gpt-4.1-mini',
            platform: 'openai',
            supported_protocols: ['openai_chat'],
            default_protocol: 'openai_chat',
            capabilities: {
              supports_thinking: false,
              thinking_mode: 'none',
              allows_temperature: true,
              allows_top_p: true,
              forbid_temp_and_top_p_together: false,
              forbid_sampling_when_thinking: false,
              supports_prompt_cache: false,
              prompt_cache_mode: 'none',
              min_cache_tokens: 0,
              is_coding_featured: false,
            },
            pricing: null,
            official_pricing: null,
          },
        ],
      },
    ],
    keys: [
      {
        id: 99,
        name: 'Playground Key',
        group_id: 7,
        status: 'active',
        masked_key: 'sk-***99',
        quota: 0,
        quota_used: 0,
        expires_at: null,
        has_ip_restriction: false,
      },
    ],
    user_summary: {
      balance: 10,
      concurrency: 2,
      is_simple_mode: false,
      has_any_key: true,
      active_subscription_group_ids: [],
    },
    limits: {
      max_request_body_bytes: 512000,
      max_concurrent_runs: 2,
      rate_limit_per_minute: 30,
      default_max_tokens: 4096,
    },
  })
}

describe('CanvasDirectorDock & useCanvasDirector flow', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.user = { id: 42 } as unknown as typeof auth.user
    auth.token = 'test-jwt-token'
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('parses complete scripts, creates safe cards, writes scenes and prepares an episode without auto-submitting', async () => {
    mockCatalogReady()
    const raw = {
      title: '夜雨', style_bible: '青色冷光', complete: true,
      characters: [{ name: '林默', handle: '@Lin', role_title: '侦探', voice_style_instruction: '低沉', bound_voice_id: 'forbidden' }],
      scenes: [{ name: '巷口', lighting: '霓虹', environment_prompt: '雨夜' }],
      episodes: [{ title: '追逐', summary: '发现线索', target_shots: 7, character_handles: ['@Lin', '陌生人'], scene_keys: ['scene_1'], storyboard_brief: '追到巷口' }],
    }
    expect(parseScriptBreakdownOutput(JSON.stringify({ ...raw, complete: false }))).toBeNull()
    expect(parseScriptBreakdownOutput(JSON.stringify({ episodes: Array(9).fill(raw.episodes[0]) }))).toBeNull()
    expect(parseScriptBreakdownOutput(JSON.stringify({ episodes: [{}] }))).toBeNull()
    const stream = vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementation(async opts => {
      const output = JSON.stringify(raw)
      opts.onEvent({ type: 'text_delta', text: output.slice(0, 50) })
      opts.onEvent({ type: 'text_delta', text: output.slice(50) })
      opts.onEvent({ type: 'done', finishReason: 'stop' })
      return { clientRequestId: 'req-drama' }
    })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)
    const card = { asset: { id: 'da_cc_1234', name: '林默' }, handle: 'Lin', mention_token: '@Lin' } as CharacterCardBundle
    const create = vi.spyOn(digitalAssetAPI, 'assembleCharacterCard').mockResolvedValue(card)
    const addSceneAnchor = vi.fn(() => true)
    const director = useCanvasDirector({ getBoard: () => makeBoard(), getNotes: () => [], applyStoryboard: vi.fn() })
    const dock = mount(CanvasDirectorDock, { props: { open: true, director, selectedNode: null, addSceneAnchor } })
    await director.ensureReady()
    const click = async (label: string) => {
      await dock.findAll('button').find(b => b.text() === label)!.trigger('click')
      await flushPromises()
    }
    await click('小说拆解')
    expect(dock.get('.cc-dir-input').attributes('maxlength')).toBe('12000')
    expect(await director.generateScriptBreakdown('字'.repeat(12001))).toBe(false)
    await dock.get('.cc-dir-input').setValue('字'.repeat(12000))
    await dock.get('form.cc-dir-composer').trigger('submit')
    await flushPromises()
    expect(director.breakdown.value?.episodes[0]?.character_handles).toEqual(['Lin'])
    await click('一键创建角色卡')
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: '林默', spec: expect.objectContaining({ handle: 'Lin', voice_style_instruction: '低沉' }) }))
    expect(JSON.stringify(create.mock.calls)).not.toContain('forbidden')
    expect(dock.emitted('characterCreated')?.[0]).toEqual([card])
    expect(dock.text()).toContain('已创建')
    await click('写入场景锚点')
    expect(addSceneAnchor).toHaveBeenCalledWith(expect.objectContaining({ name: '巷口', lighting: '霓虹' }))
    expect(dock.text()).toContain('已写入')
    await click('生成本场分镜')
    expect(director.mode.value).toBe('storyboard')
    expect(director.presetId.value).toBe('comic_drama')
    expect(director.shotCount.value).toBe(7)
    const value = (dock.get('.cc-dir-input').element as HTMLTextAreaElement).value
    for (const part of ['青色冷光', '追到巷口', '@Lin']) expect(value).toContain(part)
    expect(stream).toHaveBeenCalledTimes(1)
    dock.unmount()
  })

  it('streams a storyboard blueprint, applies it via editor lock without paid media calls, and reveals batch queue trigger', async () => {
    mockCatalogReady()

    const streamedJson = JSON.stringify({
      title: '暴雨霓虹夜巷',
      group_color: 'teal',
      anchors: [{ key: 'char_1', title: '黑风衣侦探', content: '短发、左颊细疤、冷青霓虹光影', color: 'amber' }],
      shots: [
        { title: '镜 1 · 雨巷远景', prompt: '低机位缓推，暴雨积水倒映青橙霓虹', continuity: 'root', anchor_keys: ['char_1'] },
        { title: '镜 2 · 怀表特写', prompt: '衔接上一镜拉近至特写，发光怀表滴落雨水', continuity: 'continue_prev', anchor_keys: ['char_1'] },
      ],
    })

    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementation(async opts => {
      opts.onEvent({ type: 'meta', clientRequestId: 'req-123' })
      opts.onEvent({ type: 'text_delta', text: streamedJson.slice(0, 80) })
      opts.onEvent({ type: 'text_delta', text: streamedJson.slice(80) })
      opts.onEvent({ type: 'usage', inputTokens: 220, outputTokens: 310 })
      opts.onEvent({ type: 'done', finishReason: 'stop' })
      return { clientRequestId: 'req-123' }
    })

    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)

    const boardRef = ref<CreativeCanvas | null>(makeBoard(1))
    const applyStoryboardSpy = vi.fn(async buildPayload => {
      const payload = buildPayload(boardRef.value!)
      expect(payload).not.toBeNull()
      expect(payload!.revision).toBe(1)
      return {
        ok: true as const,
        created: {
          group_id: GROUP_ID,
          anchor_node_ids: [NOTE_ID],
          shot_node_ids: [SHOT1_ID, SHOT2_ID],
          edge_count: 3,
        },
      }
    })

    const director = useCanvasDirector({
      getBoard: () => boardRef.value,
      getNotes: () => [],
      applyStoryboard: applyStoryboardSpy,
    })

    const wrapper = mount(CanvasDirectorDock, {
      props: {
        open: true,
        director,
        selectedNode: null as CanvasNodeDoc | null,
      },
    })

    await director.ensureReady()
    await nextTick()

    expect(wrapper.find('.cc-dir-advanced').exists()).toBe(false)
    await wrapper.find('.cc-dir-input').setValue('暴雨霓虹夜巷，黑风衣侦探发现发光怀表')
    await wrapper.find('form.cc-dir-composer').trigger('submit')
    await nextTick()

    expect(director.blueprint.value?.title).toBe('暴雨霓虹夜巷')
    expect(director.blueprint.value?.shots).toHaveLength(2)
    expect(wrapper.text()).toContain('放到画布')

    const applyBtn = wrapper.findAll('button').find(b => b.text() === '放到画布')
    expect(applyBtn).toBeDefined()
    await applyBtn!.trigger('click')
    await nextTick()

    expect(applyStoryboardSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('未触发扣费')
    expect(wrapper.text()).toContain('批量生成视频')
    expect(wrapper.text()).toContain('批量配音')

    const frameBtn = wrapper.findAll('button').find(b => b.text() === '先批量定帧首图')
    await frameBtn!.trigger('click')
    expect(wrapper.emitted('openBatchKeyframes')?.[0]).toEqual([[SHOT1_ID, SHOT2_ID]])
    const batchBtn = wrapper.findAll('button').find(b => b.text() === '批量生成视频')
    await batchBtn!.trigger('click')
    expect(wrapper.emitted('openBatchQueue')?.[0]).toEqual([[SHOT1_ID, SHOT2_ID]])

    const voiceBtn = wrapper.findAll('button').find(b => b.text() === '批量配音')
    await voiceBtn!.trigger('click')
    expect(wrapper.emitted('openBatchVoiceover')?.[0]).toEqual([[SHOT1_ID, SHOT2_ID]])

    const exportBtn = wrapper.findAll('button').find(b => b.text() === '合成导出')
    await exportBtn!.trigger('click')
    expect(wrapper.emitted('openExportDrawer')).toHaveLength(1)

    wrapper.unmount()
  })

  it('fails closed when capabilities returns 404 and never fetches Playground catalog or streams text', async () => {
    vi.spyOn(creativeCanvasApi, 'getDirectorCapabilities').mockRejectedValue({ status: 404, message: 'Not found' })
    const catalogSpy = vi.spyOn(playgroundApi, 'getPlaygroundCatalog')
    const streamSpy = vi.spyOn(playgroundApi, 'streamPlaygroundInvocation')

    const director = useCanvasDirector({
      getBoard: () => makeBoard(1),
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'disabled' }),
    })

    expect(director.directorEnabled.value).toBe(false)
    const ok = await director.generateStoryboard('测试创意')
    expect(ok).toBe(false)
    expect(director.directorEnabled.value).toBe(false)
    expect(catalogSpy).not.toHaveBeenCalled()
    expect(streamSpy).not.toHaveBeenCalled()
  })

  it('blocks duplicate concurrent text calls synchronously and guards state against stale aborts', async () => {
    mockCatalogReady()
    let resolveStream!: () => void
    const streamSpy = vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementation(
      opts =>
        new Promise(resolve => {
          resolveStream = () => {
            opts.onEvent({ type: 'text_delta', text: '润色结果' })
            opts.onEvent({ type: 'done', finishReason: 'stop' })
            resolve({ clientRequestId: 'req-lock' })
          }
        }),
    )

    const director = useCanvasDirector({
      getBoard: () => makeBoard(1),
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
    })
    await director.ensureReady()

    const nodeA: CanvasNodeDoc = { id: SHOT1_ID, kind: 'video-draft', x: 0, y: 0, title: '镜 1', prompt: '原描述' }
    const firstRun = director.quickPolishNode(nodeA, 'expand')
    const secondRun = director.quickPolishNode(nodeA, 'camera')

    expect(await secondRun).toBe(false)
    expect(streamSpy).toHaveBeenCalledTimes(1)

    resolveStream()
    await firstRun
    expect(director.status.value).toBe('done')
    expect(director.boundAssistantTarget.value?.id).toBe(SHOT1_ID)
  })

  it('marks truncated storyboard responses as incomplete instead of done and locks replacement target', async () => {
    mockCatalogReady()
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementation(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: '{"title":"未闭合分镜","shots":[{"title":"镜 1","prompt":"推镜头","continuity":"root"},{"title":"镜 2","prompt":"半截',
      })
      opts.onEvent({ type: 'done', finishReason: 'length' })
      return { clientRequestId: 'req-trunc' }
    })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)

    const director = useCanvasDirector({
      getBoard: () => makeBoard(1),
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
    })
    await director.ensureReady()
    director.sourceEdgeRole.value = 'reference'

    const refImage: CanvasNodeDoc = {
      id: NOTE_ID,
      kind: 'image',
      x: 0,
      y: 0,
      title: '定妆图',
    }
    const ok = await director.generateStoryboard('截断测试', refImage)
    expect(ok).toBe(false)
    expect(director.status.value).toBe('error')
    expect(director.blueprintIncomplete.value).toBe(true)
    expect(director.boundStoryboardSource.value?.edgeRole).toBe('reference')

    const wrapper = mount(CanvasDirectorDock, {
      props: { open: true, director, selectedNode: null, boardNodes: [refImage] },
    })
    expect(wrapper.text()).toContain('未完整')
    expect(wrapper.text()).toContain('参考图')
    expect(wrapper.text()).toContain('应用已解析的 1 镜')
    wrapper.unmount()
  })

  it('keeps explicit label-to-textarea association in CanvasInspector without nesting AI button inside label', async () => {
    const draft: CanvasNodeDoc = {
      id: SHOT1_ID,
      kind: 'video-draft',
      x: 0,
      y: 0,
      title: '镜 1',
      prompt: '广角推近',
    }
    const wrapper = mount(CanvasInspector, {
      props: {
        node: draft,
        sourceNode: null,
        branchCount: 0,
        takes: [],
        durations: createWorkspaceDurationStore(),
        directorBusy: true,
      },
    })
    for (const [label, key] of Object.entries({ 景别: 'shot_size', 运镜: 'camera_move', 说话人: 'speaker', 首帧定帧提示词: 'keyframe_prompt' })) {
      await wrapper.get(`[aria-label="${label}"]`).setValue('测试')
      expect(wrapper.emitted('updateShotFields')?.at(-1)).toEqual([draft.id, { [key]: '测试' }])
    }
    const textarea = wrapper.find('textarea.cc-textarea')
    const id = textarea.attributes('id')
    expect(id).toBeTruthy()
    const label = wrapper.find(`label[for="${id}"]`)
    expect(label.exists()).toBe(true)
    expect(label.find('button').exists()).toBe(false)
    expect(wrapper.find('button.cc-ai-inline-btn').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('flags length-truncated closed JSON as incomplete, prefers unrestricted keys, and blocks silent drop of deleted bound source', async () => {
    mockCatalogReady()
    vi.spyOn(playgroundApi, 'getPlaygroundCatalog').mockResolvedValueOnce({
      groups: [
        {
          id: 7,
          name: '标准文本组',
          description: '',
          platform: 'openai',
          subscription_type: 'standard',
          rate_multiplier: 1,
          peak_rate_enabled: false,
          peak_start: '',
          peak_end: '',
          peak_rate_multiplier: 1,
          is_exclusive: false,
          long_context_pricing_enabled: false,
          has_active_subscription: false,
          models: [
            {
              name: 'gpt-4.1-mini',
              platform: 'openai',
              supported_protocols: ['openai_chat'],
              default_protocol: 'openai_chat',
              capabilities: {
                supports_thinking: false,
                thinking_mode: 'none',
                allows_temperature: true,
                allows_top_p: true,
                forbid_temp_and_top_p_together: false,
                forbid_sampling_when_thinking: false,
                supports_prompt_cache: false,
                prompt_cache_mode: 'none',
                min_cache_tokens: 0,
                is_coding_featured: false,
              },
              pricing: null,
              official_pricing: null,
            },
          ],
        },
      ],
      keys: [
        {
          id: 101,
          name: 'IP Restricted Key',
          group_id: 7,
          status: 'active',
          masked_key: 'sk-***101',
          quota: 0,
          quota_used: 0,
          expires_at: null,
          has_ip_restriction: true,
        },
        {
          id: 102,
          name: 'Unrestricted Key',
          group_id: 7,
          status: 'active',
          masked_key: 'sk-***102',
          quota: 0,
          quota_used: 0,
          expires_at: null,
          has_ip_restriction: false,
        },
      ],
      user_summary: {
        balance: 10,
        concurrency: 2,
        is_simple_mode: false,
        has_any_key: true,
        active_subscription_group_ids: [],
      },
      limits: {
        max_request_body_bytes: 512000,
        max_concurrent_runs: 2,
        rate_limit_per_minute: 30,
        default_max_tokens: 4096,
      },
    })

    let invokedPath = ''
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementation(async opts => {
      invokedPath = opts.path
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          title: '长度截断闭环',
          shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'length' })
      return { clientRequestId: 'req-len' }
    })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)

    const refImage: CanvasNodeDoc = { id: NOTE_ID, kind: 'image', x: 0, y: 0, title: '原定妆图' }
    const boardWithSource: CreativeCanvas = {
      ...makeBoard(1),
      document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [refImage], edges: [] },
    }
    const boardRef = ref<CreativeCanvas | null>(boardWithSource)
    const applySpy = vi.fn()

    const director = useCanvasDirector({
      getBoard: () => boardRef.value,
      getNotes: () => [],
      applyStoryboard: applySpy,
    })
    await director.ensureReady()
    director.shotCount.value = 4

    const ok = await director.generateStoryboard('长度测试', refImage)
    expect(invokedPath).toContain('/playground/keys/102/')
    expect(ok).toBe(false)
    expect(director.blueprintIncomplete.value).toBe(true)
    expect(director.status.value).toBe('error')

    // Remove bound source from canvas -> apply must refuse silent drop until detached
    boardRef.value = makeBoard(2)
    const applied = await director.applyBlueprintToCanvas()
    expect(applied).toBeNull()
    expect(applySpy).not.toHaveBeenCalled()
    expect(director.applyError.value).toContain('原绑定的素材')

    // Even when boardNodes becomes empty, Dock must still show missing-source warning & detach button
    const dock = mount(CanvasDirectorDock, {
      props: { open: true, director, selectedNode: null, boardNodes: [] },
    })
    expect(dock.text()).toContain('原绑定素材')
    expect(dock.text()).toContain('解绑素材')
    dock.unmount()
  })

  it('aborts in-flight stream on board switch and preserves length finishReason across trailing [DONE]', async () => {
    mockCatalogReady()
    let emitLateChunk!: () => void
    let finishStream!: () => void
    let markStreamStarted!: () => void
    const streamStarted = new Promise<void>(resolve => {
      markStreamStarted = resolve
    })
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(
      opts =>
        new Promise(resolve => {
          emitLateChunk = () => {
            opts.onEvent({
              type: 'text_delta',
              text: JSON.stringify({
                title: 'A 画布晚到蓝图',
                shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
              }),
            })
            opts.onEvent({ type: 'done', finishReason: 'stop' })
          }
          finishStream = () => resolve({ clientRequestId: 'req-switch' })
          markStreamStarted()
        }),
    )

    const boardA = makeBoard(1)
    const boardB: CreativeCanvas = { ...makeBoard(1), id: '99999999-9999-4999-8999-999999999999', title: '画布 B' }
    const boardRef = ref<CreativeCanvas | null>(boardA)
    const applySpy = vi.fn()

    const director = useCanvasDirector({
      getBoard: () => boardRef.value,
      getNotes: () => [],
      applyStoryboard: applySpy,
    })
    await director.ensureReady()

    const genPromise = director.generateStoryboard('A 画布创意')
    await streamStarted
    // Switch to board B mid-stream
    boardRef.value = boardB
    director.onBoardChanged(boardB.id)
    emitLateChunk()
    finishStream()
    await genPromise

    expect(director.blueprint.value).toBeNull()
    expect(await director.applyBlueprintToCanvas()).toBeNull()
    expect(applySpy).not.toHaveBeenCalled()

    // Verify trailing empty [DONE], whitespace, or stop does not clear an earlier finishReason='length'
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          title: '满镜但长度截断',
          shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'length' })
      opts.onEvent({ type: 'done', finishReason: ' ' })
      opts.onEvent({ type: 'done', finishReason: 'stop' })
      opts.onEvent({ type: 'done' })
      return { clientRequestId: 'req-done-sentinel' }
    })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)
    director.shotCount.value = 1
    const okLen = await director.generateStoryboard('单镜长度截断')
    expect(okLen).toBe(false)
    expect(director.blueprintIncomplete.value).toBe(true)
    expect(director.status.value).toBe('error')
  })

  it('shows adaptive 4-tab Dock on non-empty board, streams structured canvas patch, respects unchecked items, and applies cleanly', async () => {
    mockCatalogReady()

    const shot1: CanvasNodeDoc = { id: SHOT1_ID, kind: 'video-draft', x: 80, y: 120, title: '镜 1 · 进场', prompt: '人物进场' }
    const shot2: CanvasNodeDoc = { id: SHOT2_ID, kind: 'video-draft', x: 480, y: 120, title: '镜 2 · 特写', prompt: '表情特写' }
    const existingBoard: CreativeCanvas = {
      ...makeBoard(3),
      document: {
        viewport: { x: 0, y: 0, zoom: 1 },
        nodes: [shot1, shot2],
        edges: [{ source: SHOT1_ID, target: SHOT2_ID, role: 'first_frame' }],
      },
    }

    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      // System prompt maps shot1 -> N1, shot2 -> N2
      const patchJson = JSON.stringify({
        summary: '建议补强镜 1 运镜并在镜 2 后无缝续写第 3 镜。',
        updates: [{ ref: 'N1', prompt: '低机位慢推跟随主角推门进入雨夜咖啡馆', reason: '补充景别与光影' }],
        append_shots: [{ after_ref: 'N2', title: '镜 3 · 窗外黑影', prompt: '镜头顺着主角视线摇向窗外霓虹街角', continuity: 'continue_prev' }],
      })
      opts.onEvent({ type: 'text_delta', text: patchJson })
      opts.onEvent({ type: 'done', finishReason: 'stop' })
      return { clientRequestId: 'req-patch' }
    })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)

    const appliedPayloads: unknown[] = []
    const applyPatchSpy = vi.fn(async buildPayload => {
      const req = buildPayload(existingBoard)
      appliedPayloads.push(req)
      return {
        ok: true as const,
        applied: {
          updated_node_ids: [],
          created_anchor_ids: [],
          created_shot_ids: [NOTE_ID],
          edge_count: 1,
        },
      }
    })

    const director = useCanvasDirector({
      getBoard: () => existingBoard,
      getDoc: () => existingBoard.document,
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
      applyDirectorPatch: applyPatchSpy,
    })

    const wrapper = mount(CanvasDirectorDock, {
      props: {
        open: true,
        director,
        selectedNode: null,
        boardNodes: existingBoard.document.nodes,
        boardEdges: existingBoard.document.edges,
      },
    })
    await director.ensureReady()
    await nextTick()

    // Non-empty board displays 4 tabs including 续写与调优
    expect(wrapper.findAll('[role="tab"]')).toHaveLength(4)
    const optTab = wrapper.findAll('[role="tab"]').find(t => t.text() === '续写与调优')
    expect(optTab).toBeDefined()
    await optTab!.trigger('click')
    await nextTick()

    expect(wrapper.text()).toContain('已读取当前画布（2 个节点）')
    const quickBtn = wrapper.findAll('button.cc-dir-quick-chip').find(b => b.text() === '续写下 2 镜')
    expect(quickBtn).toBeDefined()
    await quickBtn!.trigger('click')
    await nextTick()

    expect(director.patchPlan.value?.updates).toHaveLength(1)
    expect(director.patchPlan.value?.appendShots).toHaveLength(1)
    expect(wrapper.text()).toContain('应用已选（2 项）')

    // Uncheck the update item, keeping only the appended shot
    const checkboxes = wrapper.findAll('input.cc-dir-patch-check')
    expect(checkboxes).toHaveLength(2)
    await checkboxes[0]!.trigger('change')
    await nextTick()
    expect(wrapper.text()).toContain('应用已选（1 项）')

    const applyPatchBtn = wrapper.findAll('button').find(b => b.text().includes('应用已选'))
    await applyPatchBtn!.trigger('click')
    await nextTick()

    expect(applyPatchSpy).toHaveBeenCalledTimes(1)
    const sent = appliedPayloads[0] as { updates?: unknown[]; append_shots?: Array<{ after_node_id?: string }> }
    expect(sent.updates).toBeUndefined()
    expect(sent.append_shots).toHaveLength(1)
    expect(sent.append_shots![0]!.after_node_id).toBe(SHOT2_ID)

    wrapper.unmount()
  })

  it('P1: clears actionable patch/blueprint on content_filter safety finishReason, locks re-submit on 503 unconfirmed, and invalidates stale plan on same-board reload', async () => {
    mockCatalogReady()

    const shot1: CanvasNodeDoc = { id: SHOT1_ID, kind: 'video-draft', x: 80, y: 120, title: '镜 1', prompt: '原始画面' }
    const boardRef = ref<CreativeCanvas>({
      ...makeBoard(2),
      document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [shot1], edges: [] },
    })
    const applyPatchSpy = vi.fn(async () => ({
      ok: false as const,
      error: '写入结果尚未确认',
      unconfirmed: true,
    }))

    const director = useCanvasDirector({
      getBoard: () => boardRef.value,
      getDoc: () => boardRef.value.document,
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
      applyDirectorPatch: applyPatchSpy,
    })
    await director.ensureReady()

    // 1. content_filter after valid JSON must wipe patchPlan and block apply
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: '看似完整的输出',
          updates: [{ ref: 'N1', prompt: '改写后的文本', reason: '优化' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'content_filter' })
      opts.onEvent({ type: 'done', finishReason: 'stop' })
      opts.onEvent({ type: 'done' })
      return { clientRequestId: 'req-safety' }
    })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)

    const safetyOk = await director.analyzeAndPlanPatch('优化镜 1')
    expect(safetyOk).toBe(false)
    expect(director.status.value).toBe('error')
    expect(director.patchPlan.value).toBeNull()
    expect(director.runError.value).toContain('安全')

    // 2. Normal patch -> post-analysis manual edit blocks apply without calling backend
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: '建议细化镜 1',
          updates: [{ ref: 'N1', prompt: 'AI 建议文本', reason: '细化运镜' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'stop' })
      return { clientRequestId: 'req-ok' }
    })
    expect(await director.analyzeAndPlanPatch('优化镜 1')).toBe(true)
    const itemId = director.patchPlan.value!.updates[0]!.itemId

    boardRef.value = {
      ...boardRef.value,
      document: {
        ...boardRef.value.document,
        nodes: [{ ...shot1, prompt: '用户刚手改的画面' }],
      },
    }
    expect(await director.applyPatchPlanToCanvas(new Set([itemId]))).toBeNull()
    expect(applyPatchSpy).not.toHaveBeenCalled()
    expect(director.applyError.value).toContain('手动修改')

    // 3. Revert manual edit -> 503 unconfirmed locks further submissions; same-board reload clears old plan
    boardRef.value = {
      ...boardRef.value,
      document: { ...boardRef.value.document, nodes: [shot1] },
    }
    expect(await director.applyPatchPlanToCanvas(new Set([itemId]))).toBeNull()
    expect(applyPatchSpy).toHaveBeenCalledTimes(1)
    expect(director.applySubmissionLocked.value).toBe(true)

    // Trying to submit again while unconfirmed must be blocked without a second POST
    expect(await director.applyPatchPlanToCanvas(new Set([itemId]))).toBeNull()
    expect(applyPatchSpy).toHaveBeenCalledTimes(1)

    // Same-board reload invalidates old plan & clears lock
    director.onBoardReloaded()
    expect(director.patchPlan.value).toBeNull()
    expect(director.applySubmissionLocked.value).toBe(false)
  })

  it('P1/P2 regressions: preserves 503 lock and applied blueprint guard across assistant runs, maps Responses content_filter, and clears safety-blocked stream even on disconnect', async () => {
    mockCatalogReady()

    // 1. PlaygroundSSEParser preserves response.incomplete content_filter instead of mapping to length
    const parser = new PlaygroundSSEParser('openai_responses')
    const events = parser.push(
      'event: response.incomplete\n' +
        'data: {"type":"response.incomplete","response":{"id":"resp_1","incomplete_details":{"reason":"content_filter"}}}\n\n',
    )
    expect(events.some(e => e.type === 'done' && e.finishReason === 'content_filter')).toBe(true)

    const shot1: CanvasNodeDoc = { id: SHOT1_ID, kind: 'video-draft', x: 80, y: 120, title: '镜 1', prompt: '原始画面' }
    const boardRef = ref<CreativeCanvas>({
      ...makeBoard(2),
      document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [shot1], edges: [] },
    })
    const applyStoryboardSpy = vi.fn(async () => ({
      ok: true as const,
      created: { group_id: GROUP_ID, anchor_node_ids: [], shot_node_ids: [SHOT2_ID], edge_count: 0 },
    }))
    const applyPatchSpy = vi.fn(async () => ({
      ok: false as const,
      error: '写入尚未确认',
      unconfirmed: true,
    }))

    const director = useCanvasDirector({
      getBoard: () => boardRef.value,
      getDoc: () => boardRef.value.document,
      getNotes: () => [],
      applyStoryboard: applyStoryboardSpy,
      applyDirectorPatch: applyPatchSpy,
    })
    await director.ensureReady()

    // 2. Safety finishReason followed by stream disconnect must still purge patchPlan
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: '被安全拦截前的输出',
          updates: [{ ref: 'N1', prompt: '不应落盘的文本', reason: '测试' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'safety' })
      throw new Error('socket hang up')
    })
    expect(await director.analyzeAndPlanPatch('断线安全测试')).toBe(false)
    expect(director.patchPlan.value).toBeNull()
    expect(director.status.value).toBe('error')

    // 3. Patch hits 503 unconfirmed -> run assistant -> returning to optimize keeps 503 lock & reload hint
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation')
      .mockImplementationOnce(async opts => {
        opts.onEvent({
          type: 'text_delta',
          text: JSON.stringify({
            summary: '建议细化镜 1',
            updates: [{ ref: 'N1', prompt: '细化后画面', reason: '优化' }],
          }),
        })
        opts.onEvent({ type: 'done', finishReason: 'stop' })
        return { clientRequestId: 'req-patch-503' }
      })
      .mockImplementationOnce(async opts => {
        opts.onEvent({ type: 'text_delta', text: '助手润色回复' })
        opts.onEvent({ type: 'done', finishReason: 'stop' })
        return { clientRequestId: 'req-asst-1' }
      })
    vi.spyOn(playgroundApi, 'getPlaygroundUsage').mockResolvedValue(null)

    expect(await director.analyzeAndPlanPatch('优化镜 1')).toBe(true)
    const updId = director.patchPlan.value!.updates[0]!.itemId
    expect(await director.applyPatchPlanToCanvas(new Set([updId]))).toBeNull()
    expect(director.applySubmissionLocked.value).toBe(true)
    expect(director.applyNeedsReload.value).toBe(true)

    expect(await director.askAssistant('顺便问一个运镜问题', shot1)).toBe(true)
    director.mode.value = 'optimize'
    expect(director.applySubmissionLocked.value).toBe(true)
    expect(director.applyNeedsReload.value).toBe(true)
    expect(await director.applyPatchPlanToCanvas(new Set([updId]))).toBeNull()
    expect(applyPatchSpy).toHaveBeenCalledTimes(1)

    // 4. Storyboard blueprint applied -> run assistant -> returning to storyboard cannot re-apply same blueprint
    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation')
      .mockImplementationOnce(async opts => {
        opts.onEvent({
          type: 'text_delta',
          text: JSON.stringify({
            title: '新分镜组',
            shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
          }),
        })
        opts.onEvent({ type: 'done', finishReason: 'stop' })
        return { clientRequestId: 'req-sb-1' }
      })
      .mockImplementationOnce(async opts => {
        opts.onEvent({ type: 'text_delta', text: '另一句助手回答' })
        opts.onEvent({ type: 'done', finishReason: 'stop' })
        return { clientRequestId: 'req-asst-2' }
      })

    expect(await director.generateStoryboard('新故事')).toBe(true)
    expect(await director.applyBlueprintToCanvas()).not.toBeNull()
    expect(applyStoryboardSpy).toHaveBeenCalledTimes(1)

    expect(await director.askAssistant('再问一句', shot1)).toBe(true)
    director.mode.value = 'storyboard'
    expect(director.lastCreated.value).not.toBeNull()
    expect(director.applySubmissionLocked.value).toBe(true)
    expect(await director.applyBlueprintToCanvas()).toBeNull()
    expect(applyStoryboardSpy).toHaveBeenCalledTimes(1)

    // 5. Gemini non-allowlisted promptFeedback.blockReason ("OTHER") & Responses response.failed (content_policy) both purge plan
    const geminiParser = new PlaygroundSSEParser('gemini_native')
    const gemEvents = geminiParser.push(
      'data: {"promptFeedback":{"blockReason":"OTHER"}}\n\n',
    )
    expect(gemEvents.some(e => e.type === 'done' && e.finishReason === 'content_filter:OTHER')).toBe(true)

    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: 'Gemini 拦截前输出',
          updates: [{ ref: 'N1', prompt: '非法内容', reason: '测试' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'OTHER' })
      return { clientRequestId: 'req-gem-other' }
    })
    expect(await director.analyzeAndPlanPatch('Gemini 拦截测试')).toBe(false)
    expect(director.patchPlan.value).toBeNull()

    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: 'Responses failed 前输出',
          updates: [{ ref: 'N1', prompt: '违规内容', reason: '测试' }],
        }),
      })
      opts.onEvent({
        type: 'error',
        error: {
          status: 400,
          code: 'content_policy_violation',
          message: 'Content policy violation',
          action: 'none',
          retryable: false,
        },
      })
      return { clientRequestId: 'req-resp-failed' }
    })
    expect(await director.analyzeAndPlanPatch('Responses 失败拦截测试')).toBe(false)
    expect(director.patchPlan.value).toBeNull()
    expect(director.status.value).toBe('error')

    // 6. Unexplained response.incomplete (no incomplete_details.reason) & silent EOF without terminal done frame must both purge plan
    const unexplainedIncomplete = new PlaygroundSSEParser('openai_responses').push(
      'event: response.incomplete\n' +
        'data: {"type":"response.incomplete","response":{"id":"resp_unexplained"}}\n\n',
    )
    expect(unexplainedIncomplete.some(e => e.type === 'done' && e.finishReason === 'incomplete')).toBe(true)

    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: '未发 done 就静默关流',
          updates: [{ ref: 'N1', prompt: '未确认文本', reason: '测试' }],
        }),
      })
      return { clientRequestId: 'req-silent-eof' }
    })
    expect(await director.analyzeAndPlanPatch('静默关流测试')).toBe(false)
    expect(director.patchPlan.value).toBeNull()
    expect(director.status.value).toBe('error')

    vi.spyOn(playgroundApi, 'streamPlaygroundInvocation').mockImplementationOnce(async opts => {
      opts.onEvent({
        type: 'text_delta',
        text: JSON.stringify({
          summary: '无原因 incomplete',
          updates: [{ ref: 'N1', prompt: '未声明原因', reason: '测试' }],
        }),
      })
      opts.onEvent({ type: 'done', finishReason: 'incomplete' })
      return { clientRequestId: 'req-incomplete-unknown' }
    })
    expect(await director.analyzeAndPlanPatch('无原因 incomplete 测试')).toBe(false)
    expect(director.patchPlan.value).toBeNull()
    expect(director.status.value).toBe('error')
  })

  it('requests director-scoped catalog, hides unavailable groups, renders hierarchical model picker, and remembers browser selection', async () => {
    localStorage.clear()
    vi.spyOn(creativeCanvasApi, 'getDirectorCapabilities').mockResolvedValue({
      enabled: true,
      playground_enabled: true,
      max_shots: 8,
      min_shots: 1,
      max_anchors: 6,
      max_nodes_per_board: 160,
      max_edges_per_board: 320,
      presets: [{ id: 'cinematic', label: '电影叙事', default_shots: 4 }],
    })

    const baseCaps = {
      supports_thinking: false,
      thinking_mode: 'none' as const,
      allows_temperature: true,
      allows_top_p: true,
      forbid_temp_and_top_p_together: false,
      forbid_sampling_when_thinking: false,
      supports_prompt_cache: false,
      prompt_cache_mode: 'none' as const,
      min_cache_tokens: 0,
      is_coding_featured: false,
    }
    const catalogSpy = vi.spyOn(playgroundApi, 'getPlaygroundCatalog').mockResolvedValue({
      groups: [
        {
          id: 10, name: 'Claude MAX', description: '', platform: 'anthropic',
          subscription_type: 'standard', rate_multiplier: 1.5, peak_rate_enabled: false,
          peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
          long_context_pricing_enabled: false, has_active_subscription: false,
          claude_code_only: true, has_fallback_group: false,
          models: [{ name: 'claude-sonnet-4-6', platform: 'anthropic', supported_protocols: ['anthropic_messages'], default_protocol: 'anthropic_messages', capabilities: baseCaps, pricing: null, official_pricing: null }],
        },
        {
          id: 4, name: 'GPT PLUS', description: '', platform: 'openai',
          subscription_type: 'subscription', rate_multiplier: 1, peak_rate_enabled: false,
          peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: true,
          long_context_pricing_enabled: false, has_active_subscription: true,
          models: [{ name: 'gpt-5.6-sol', platform: 'openai', supported_protocols: ['openai_responses'], default_protocol: 'openai_responses', capabilities: baseCaps, pricing: null, official_pricing: null }],
        },
        {
          id: 17, name: 'DeepSeek', description: '', platform: 'deepseek',
          subscription_type: 'standard', rate_multiplier: 0.2, peak_rate_enabled: false,
          peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
          long_context_pricing_enabled: false, has_active_subscription: false,
          models: [
            { name: 'deepseek-v4-pro', platform: 'deepseek', supported_protocols: ['openai_chat'], default_protocol: 'openai_chat', capabilities: { ...baseCaps, supports_thinking: true, thinking_mode: 'deepseek_reasoner' }, pricing: null, official_pricing: null },
          ],
        },
        {
          id: 6, name: '按量', description: '', platform: 'openai',
          subscription_type: 'standard', rate_multiplier: 0.3, peak_rate_enabled: false,
          peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
          long_context_pricing_enabled: false, has_active_subscription: false,
          models: [
            { name: 'gpt-6-astra', platform: 'openai', supported_protocols: ['openai_responses'], default_protocol: 'openai_responses', capabilities: baseCaps, pricing: null, official_pricing: null },
          ],
        },
      ],
      keys: [],
      user_summary: { balance: 10, concurrency: 2, is_simple_mode: false, has_any_key: false, active_subscription_group_ids: [] },
      limits: { max_request_body_bytes: 512000, max_concurrent_runs: 2, rate_limit_per_minute: 30, default_max_tokens: 4096 },
    })

    const director = useCanvasDirector({
      getBoard: () => makeBoard(1),
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
    })
    const wrapper = mount(CanvasDirectorDock, {
      attachTo: document.body,
      props: { open: true, director, selectedNode: null },
    })

    await director.ensureReady()
    await nextTick()

    expect(catalogSpy).toHaveBeenCalledWith(expect.objectContaining({ scope: 'director' }))
    // CLI-only and subscription groups must be hidden completely; GPT/OpenAI group sorts first and is selected by default
    expect(director.modelGroups.value.map(g => g.groupId)).toEqual([6, 17])
    expect(director.modelOptions.value.map(o => o.modelName)).toEqual(['gpt-6-astra', 'deepseek-v4-pro'])
    expect(director.selectedModelId.value).toBe('6::gpt-6-astra')

    // Open hierarchical model picker and choose deepseek-v4-pro
    await wrapper.get('button[aria-label="选择文本模型"]').trigger('click')
    await nextTick()
    const popover = document.body.querySelector('.cc-dir-model-popover')
    expect(popover).not.toBeNull()
    expect(popover!.textContent).toContain('DeepSeek')
    expect(popover!.textContent).toContain('按量')
    expect(popover!.textContent).not.toContain('Claude MAX')
    expect(popover!.textContent).not.toContain('GPT PLUS')
    const renderedGroups = Array.from(popover!.querySelectorAll<HTMLElement>('.cc-dir-model-group-name')).map(
      el => el.textContent?.trim(),
    )
    expect(renderedGroups).toEqual(['按量', 'DeepSeek'])

    const dsOption = Array.from(popover!.querySelectorAll<HTMLButtonElement>('button[role="option"]'))
      .find(b => b.textContent?.includes('deepseek-v4-pro'))
    expect(dsOption).toBeDefined()
    dsOption!.click()
    await nextTick()

    expect(director.selectedModelId.value).toBe('17::deepseek-v4-pro')
    expect(localStorage.getItem('sub2:canvas-director:model:42')).toBe('17::deepseek-v4-pro')

    // Re-mounting a fresh director instance restores the remembered browser selection
    const directorReloaded = useCanvasDirector({
      getBoard: () => makeBoard(1),
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
    })
    await directorReloaded.ensureReady()
    expect(directorReloaded.selectedModelId.value).toBe('17::deepseek-v4-pro')

    wrapper.unmount()
    localStorage.clear()
  })

  it('places GPT first and defaults to the latest GPT model even when Gemini appears earlier or an outdated model was cached', async () => {
    localStorage.clear()
    // Simulate a legacy cached model that was retired by the latest-two-generations filter
    localStorage.setItem('sub2:canvas-director:model:42', '20::gemini-2.5-flash')

    vi.spyOn(creativeCanvasApi, 'getDirectorCapabilities').mockResolvedValue({
      enabled: true,
      playground_enabled: true,
      max_shots: 8,
      min_shots: 1,
      max_anchors: 6,
      max_nodes_per_board: 160,
      max_edges_per_board: 320,
      presets: [{ id: 'cinematic', label: '电影叙事', default_shots: 4 }],
    })

    const baseCaps = {
      supports_thinking: false,
      thinking_mode: 'none' as const,
      allows_temperature: true,
      allows_top_p: true,
      forbid_temp_and_top_p_together: false,
      forbid_sampling_when_thinking: false,
      supports_prompt_cache: false,
      prompt_cache_mode: 'none' as const,
      min_cache_tokens: 0,
      is_coding_featured: false,
    }
    vi.spyOn(playgroundApi, 'getPlaygroundCatalog').mockResolvedValue({
      groups: [
        {
          id: 20, name: 'Gemini', description: '', platform: 'gemini',
          subscription_type: 'standard', rate_multiplier: 0.4, peak_rate_enabled: false,
          peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
          long_context_pricing_enabled: false, has_active_subscription: false,
          models: [
            { name: 'gemini-4-neon', platform: 'gemini', supported_protocols: ['gemini_native'], default_protocol: 'gemini_native', capabilities: baseCaps, pricing: null, official_pricing: null },
            { name: 'gemini-3.8-flash', platform: 'gemini', supported_protocols: ['gemini_native'], default_protocol: 'gemini_native', capabilities: baseCaps, pricing: null, official_pricing: null },
          ],
        },
        {
          id: 6, name: 'OpenAI 按量', description: '', platform: 'openai',
          subscription_type: 'standard', rate_multiplier: 0.9, peak_rate_enabled: false,
          peak_start: '', peak_end: '', peak_rate_multiplier: 1, is_exclusive: false,
          long_context_pricing_enabled: false, has_active_subscription: false,
          models: [
            { name: 'gpt-6.1-sol', platform: 'openai', supported_protocols: ['openai_responses'], default_protocol: 'openai_responses', capabilities: baseCaps, pricing: null, official_pricing: null },
            { name: 'gpt-6.2-sol', platform: 'openai', supported_protocols: ['openai_responses'], default_protocol: 'openai_responses', capabilities: baseCaps, pricing: null, official_pricing: null },
            { name: 'gpt-6.2-astra', platform: 'openai', supported_protocols: ['openai_responses'], default_protocol: 'openai_responses', capabilities: baseCaps, pricing: null, official_pricing: null },
          ],
        },
      ],
      keys: [],
      user_summary: { balance: 10, concurrency: 2, is_simple_mode: false, has_any_key: false, active_subscription_group_ids: [] },
      limits: { max_request_body_bytes: 512000, max_concurrent_runs: 2, rate_limit_per_minute: 30, default_max_tokens: 4096 },
    })

    const director = useCanvasDirector({
      getBoard: () => makeBoard(1),
      getNotes: () => [],
      applyStoryboard: async () => ({ ok: false, error: 'noop' }),
    })
    await director.ensureReady()

    expect(director.modelGroups.value.map(g => g.groupId)).toEqual([6, 20])
    expect(director.modelGroups.value[0].options.map(o => o.modelName)).toEqual([
      'gpt-6.2-astra',
      'gpt-6.2-sol',
      'gpt-6.1-sol',
    ])
    expect(director.selectedModelId.value).toBe('6::gpt-6.2-astra')

    localStorage.clear()
  })
})
