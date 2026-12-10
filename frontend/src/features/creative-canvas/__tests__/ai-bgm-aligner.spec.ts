import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { useAuthStore } from '@/stores/auth'
import {
  audioStudioApi,
  computeBgmClimaxStartOffsetMs,
  groupBgmAssetsByBatch,
  type AudioStudioCatalog,
  type CanvasAudioAsset,
} from '../audioApi'
import { canvasExportApi, computeClipTimelineRanges, type CanvasExportCapabilities, type CanvasExportJob } from '../exportApi'
import { parseStoryboardBlueprint, toStoryboardApplyRequest } from '../directorProtocol'
import BgmWaveformAligner from '../BgmWaveformAligner.vue'
import AIBgmComposerPanel from '../AIBgmComposerPanel.vue'
import AssemblyExportDrawer from '../AssemblyExportDrawer.vue'

const BOARD_ID = '11111111-1111-4111-8111-111111111111'
const NODE_1 = '22222222-2222-4222-8222-222222222222'
const NODE_2 = '33333333-3333-4333-8333-333333333333'
const NODE_3 = '33333333-3333-4333-8333-333333333334'
const VIDEO_1 = '44444444-4444-4444-8444-444444444444'
const VIDEO_2 = '55555555-5555-4555-8555-555555555555'
const VIDEO_3 = '55555555-5555-4555-8555-555555555556'
const BGM_A = '66666666-6666-4666-8666-666666666661'
const BGM_B = '66666666-6666-4666-8666-666666666662'
const BGM_SPARE = '66666666-6666-4666-8666-666666666663'

function makeSampleCurve(length = 96): number[] {
  return Array.from({ length }, (_, idx) => {
    const t = idx / (length - 1)
    if (Math.abs(t - 0.5) < 0.05) return 0.98
    return Number((0.2 + 0.55 * Math.sin(t * Math.PI)).toFixed(3))
  })
}

function makeAiBgmAsset(overrides: Partial<CanvasAudioAsset> & { id: string }): CanvasAudioAsset {
  return {
    board_id: BOARD_ID,
    kind: 'bgm',
    source: 'ai_bgm_generated',
    title: '文旅国风 · AI 原创配乐',
    mime_type: 'audio/mpeg',
    duration_ms: 180_000,
    byte_size: 4_200_000,
    status: 'completed',
    model: 'suno-v6',
    metadata: {
      preset_tag: 'guofeng-cultural',
      bgm_mode: 'preset_pool',
      from_spare_pool: true,
      energy_curve: makeSampleCurve(96),
      intro_ms: 8000,
      build_ms: 42_000,
      climax_ms: 90_000,
    },
    created_at: '2026-12-11T00:00:00Z',
    updated_at: '2026-12-11T00:00:00Z',
    ...overrides,
  }
}

function makeActiveCatalog(): AudioStudioCatalog {
  return {
    tts_enabled: true,
    bgm_enabled: true,
    models: [],
    system_voices: [],
    custom_voices: [],
    preset_bgm_tracks: [{ id: 'oriental-mist', title: '古风空灵', mood: '国风', duration_ms: 30_000 }],
    bgm_models: [
      {
        id: 'suno-v6',
        name: 'Suno V6',
        provider: 'kie_suno',
        price_per_request: 0.06,
        currency: 'USD',
        supports_speed: false,
        supports_custom_voice: false,
        spare_pool_discount_ratio: 0.5,
      },
    ],
    bgm_preset_tags: [
      {
        id: 'guofeng-cultural',
        label: '文旅国风',
        category: 'cultural',
        description: '古筝、竹笛、二胡与堂鼓交织的东方山水气象',
        mood: 'oriental-mist',
        anti_japanese_guard: true,
        spare_pool_available: true,
      },
      {
        id: 'ecommerce-promo',
        label: '电商宣传',
        category: 'commercial',
        description: '轻快动感节拍，强节奏种草带货氛围',
        mood: 'bright-brand',
        anti_japanese_guard: false,
        spare_pool_available: false,
      },
    ],
    user_balance: 50,
    max_text_runes: 1200,
    max_upload_bytes: 20 * 1024 * 1024,
  }
}

function makeCaps(): CanvasExportCapabilities {
  return {
    enabled: true,
    renderer_mode: 'remote',
    max_clips: 16,
    max_overlays: 3,
    max_duration_sec: 180,
    default_resolution: '720p',
    preset_bgm_tracks: [{ id: 'oriental-mist', title: '古风空灵', mood: '国风', duration_ms: 30_000 }],
  }
}

describe('AI BGM, Climax Alignment & Waveform Components', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.user = { id: 9 } as unknown as typeof auth.user
    auth.token = 'jwt-token'
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('computes climax start_offset_ms strictly with clamp formula', () => {
    // bgm=180s, climax=90s, video=20s, videoClimax=12s => 90 - 12 = 78s
    expect(computeBgmClimaxStartOffsetMs(180_000, 90_000, 20_000, 12_000)).toBe(78_000)
    // climax earlier than video climax => clamped to 0
    expect(computeBgmClimaxStartOffsetMs(180_000, 5_000, 20_000, 12_000)).toBe(0)
    // climax near track tail => clamped to bgmDuration - videoTotal = 160s
    expect(computeBgmClimaxStartOffsetMs(180_000, 175_000, 20_000, 5_000)).toBe(160_000)
    // video longer than BGM => clamped to 0
    expect(computeBgmClimaxStartOffsetMs(15_000, 10_000, 30_000, 5_000)).toBe(0)
  })

  it('groups dual-take AI BGM assets by batch_id while keeping single tracks intact', () => {
    const takeA = makeAiBgmAsset({
      id: BGM_A,
      title: '山河史诗 · 版本 A',
      metadata: {
        bgm_mode: 'custom_dual',
        batch_id: 'batch-1',
        take_label: 'A',
        sibling_asset_id: BGM_B,
        climax_ms: 72_000,
      },
    })
    const takeB = makeAiBgmAsset({
      id: BGM_B,
      title: '山河史诗 · 版本 B',
      metadata: {
        bgm_mode: 'custom_dual',
        batch_id: 'batch-1',
        take_label: 'B',
        sibling_asset_id: BGM_A,
        climax_ms: 84_000,
      },
    })
    const spare = makeAiBgmAsset({ id: BGM_SPARE })

    const grouped = groupBgmAssetsByBatch([takeA, takeB, spare])
    expect(grouped).toHaveLength(2)
    expect(grouped[0]!.isDualTake).toBe(true)
    expect(grouped[0]!.takeA.id).toBe(BGM_A)
    expect(grouped[0]!.takeB?.id).toBe(BGM_B)
    expect(grouped[1]!.isDualTake).toBe(false)
    expect(grouped[1]!.primary.id).toBe(BGM_SPARE)
  })

  it('parses AI director bgm_preset_tag and climax_shot_index into assembly spec', () => {
    const raw = JSON.stringify({
      title: '江南山水国风片',
      group_color: 'teal',
      anchors: [],
      shots: [
        { title: '镜 1 · 晨雾入画', prompt: '古镇晨雾', continuity: 'root', anchor_keys: [] },
        { title: '镜 2 · 扁舟泛水', prompt: '竹筏前行', continuity: 'continue_prev', anchor_keys: [] },
        { title: '镜 3 · 云海金顶', prompt: '航拍拉升日出云海', continuity: 'continue_prev', anchor_keys: [] },
      ],
      packaging: {
        aspect_ratio: '16:9',
        bgm_mood: 'oriental-mist',
        bgm_preset_tag: 'guofeng-cultural',
        bgm_prompt: '古筝竹笛开篇，第三镜堂鼓爆发',
        climax_shot_index: 2,
        subtitle_style: 'cinematic',
      },
    })

    const bp = parseStoryboardBlueprint(raw)
    expect(bp?.packaging?.bgm_preset_tag).toBe('guofeng-cultural')
    expect(bp?.packaging?.climax_shot_index).toBe(2)

    const req = toStoryboardApplyRequest(bp!, { revision: 3 })
    expect(req.graph_version).toBe(4)
    expect(req.assembly?.climax_shot_index).toBe(2)
    expect(req.assembly?.bgm?.preset_tag).toBe('guofeng-cultural')
    expect(req.assembly?.bgm?.preset_id).toBe('oriental-mist')
  })

  it('BgmWaveformAligner aligns climax point to selected climax shot on one click', async () => {
    const timeline = computeClipTimelineRanges([
      { enabled: true, durationMs: 5000 },
      { enabled: true, durationMs: 5000, transition: 'fade', transitionMs: 400 },
      { enabled: true, durationMs: 6000, transition: 'fade', transitionMs: 400 },
    ])
    const shotOptions = timeline.ranges.map(r => ({
      index: r.index,
      title: `镜 ${r.index + 1}`,
      startMs: r.startMs,
      endMs: r.endMs,
      climaxOffsetMs: r.centerMs,
    }))

    const wrapper = mount(BgmWaveformAligner, {
      props: {
        trackTitle: '文旅国风 · AI 原创配乐',
        sourceBadge: '⚡ 秒出独享',
        sourceBadgeTone: 'amber',
        bgmDurationMs: 180_000,
        energyCurve: makeSampleCurve(96),
        introMs: 8_000,
        buildMs: 42_000,
        climaxMs: 90_000,
        videoTotalMs: timeline.totalMs,
        startOffsetMs: 0,
        climaxShotIndex: 2,
        shotOptions,
      },
    })

    expect(wrapper.findAll('.cc-bgm-wave-bar')).toHaveLength(96)
    expect(wrapper.text()).toContain('🔥 高潮')

    const alignBtn = wrapper.findAll('button').find(b => b.text().includes('一键对齐高潮镜'))
    expect(alignBtn).toBeDefined()
    await alignBtn!.trigger('click')

    const expectedOffset = computeBgmClimaxStartOffsetMs(180_000, 90_000, timeline.totalMs, shotOptions[2]!.climaxOffsetMs)
    expect(wrapper.emitted('update:startOffsetMs')).toEqual([[expectedOffset]])
  })

  it('AIBgmComposerPanel supports preset instant claim, custom dual prompt, and A/B take switching', async () => {
    const quoteSpy = vi.spyOn(audioStudioApi, 'quoteBGM').mockResolvedValue({
      model: 'suno-v6',
      mode: 'preset_pool',
      preset_tag: 'guofeng-cultural',
      spare_pool_hit: true,
      takes_count: 1,
      estimated_cost: 0.03,
      currency: 'USD',
    })
    const submitSpy = vi.spyOn(audioStudioApi, 'submitBGM').mockResolvedValue(makeAiBgmAsset({ id: BGM_SPARE }))

    const takeA = makeAiBgmAsset({
      id: BGM_A,
      title: '山河史诗 · 版本 A',
      metadata: {
        bgm_mode: 'custom_dual',
        batch_id: 'batch-dual',
        take_label: 'A',
        sibling_asset_id: BGM_B,
        climax_ms: 72_000,
        energy_curve: makeSampleCurve(96),
      },
    })
    const takeB = makeAiBgmAsset({
      id: BGM_B,
      title: '山河史诗 · 版本 B',
      metadata: {
        bgm_mode: 'custom_dual',
        batch_id: 'batch-dual',
        take_label: 'B',
        sibling_asset_id: BGM_A,
        climax_ms: 88_000,
        energy_curve: makeSampleCurve(96),
      },
    })

    const cat = makeActiveCatalog()
    const wrapper = mount(AIBgmComposerPanel, {
      props: {
        enabled: true,
        boardId: BOARD_ID,
        models: cat.bgm_models,
        presetTags: cat.bgm_preset_tags!,
        assets: [takeA, takeB],
        selectedAudioId: BGM_A,
        playingBgmKey: '',
        directorPresetTag: 'guofeng-cultural',
        directorPromptHint: '古筝竹笛东方山水',
      },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('⚡ 秒出')
    expect(wrapper.text()).toContain('纯正国风')
    expect(wrapper.text()).toContain('版本 A')
    expect(wrapper.text()).toContain('版本 B')

    // Switch active take from A to B while batch is selected -> emits selectAsset with Take B
    const takeBBtn = wrapper.findAll('button').find(b => b.text() === '版本 B')
    expect(takeBBtn).toBeDefined()
    await takeBBtn!.trigger('click')
    expect(wrapper.emitted('selectAsset')?.[0]?.[0]).toMatchObject({ id: BGM_B })

    // Trigger preset instant claim
    const genBtn = wrapper.findAll('button').find(b => b.text().includes('秒领独享配乐'))
    expect(genBtn).toBeDefined()
    await genBtn!.trigger('click')
    await flushPromises()

    expect(submitSpy).toHaveBeenCalledTimes(1)
    expect(submitSpy.mock.calls[0]![0]).toMatchObject({
      mode: 'preset_pool',
      preset_tag: 'guofeng-cultural',
      board_id: BOARD_ID,
    })
    expect(wrapper.emitted('assetCompleted')?.[0]?.[0]).toMatchObject({ id: BGM_SPARE })
    expect(quoteSpy).toHaveBeenCalled()
  })

  it('AssemblyExportDrawer auto-aligns AI BGM climax and sends start_offset_ms + climax_shot_index on export', async () => {
    const aiAsset = makeAiBgmAsset({ id: BGM_SPARE })
    vi.spyOn(canvasExportApi, 'capabilities').mockResolvedValue(makeCaps())
    vi.spyOn(audioStudioApi, 'catalog').mockResolvedValue(makeActiveCatalog())
    vi.spyOn(audioStudioApi, 'listAssets').mockResolvedValue([aiAsset])
    vi.spyOn(audioStudioApi, 'quoteBGM').mockResolvedValue({
      model: 'suno-v6',
      mode: 'preset_pool',
      preset_tag: 'guofeng-cultural',
      spare_pool_hit: true,
      takes_count: 1,
      estimated_cost: 0.03,
      currency: 'USD',
    })
    vi.spyOn(canvasExportApi, 'listOverlays').mockResolvedValue([])
    vi.spyOn(canvasExportApi, 'listExports').mockResolvedValue({ items: [], enabled: true, renderer_mode: 'remote' })

    const createSpy = vi.spyOn(canvasExportApi, 'createExport').mockResolvedValue({
      id: '99999999-9999-4999-8999-999999999999',
      board_id: BOARD_ID,
      status: 'queued',
      progress_pct: 0,
      title: '国风成片 · 成片',
      aspect_ratio: '16:9',
      resolution: '720p',
      renderer_mode: 'remote',
      duration_ms: 0,
      byte_size: 0,
      created_at: '2026-12-11T00:05:00Z',
      updated_at: '2026-12-11T00:05:00Z',
    } as CanvasExportJob)

    const wrapper = mount(AssemblyExportDrawer, {
      props: {
        open: true,
        boardId: BOARD_ID,
        boardTitle: '国风成片',
        initialAssembly: {
          aspect_ratio: '16:9',
          climax_shot_index: 2,
          bgm: {
            preset_tag: 'guofeng-cultural',
            prompt: '古筝竹笛东方山水',
            volume: 0.28,
            loop: true,
            ducking: true,
          },
        },
        shots: [
          { nodeId: NODE_1, videoId: VIDEO_1, title: '镜 1 · 晨雾', durationMs: 5000 },
          { nodeId: NODE_2, videoId: VIDEO_2, title: '镜 2 · 行舟', durationMs: 5000 },
          { nodeId: NODE_3, videoId: VIDEO_3, title: '镜 3 · 云海爆发', durationMs: 6000 },
        ],
      },
      global: { stubs: { Teleport: true } },
    })
    await flushPromises()

    // Switch to BGM tab (auto-focused to AI BGM since enabled and no audio selected yet)
    const bgmTab = wrapper.findAll('[role="tab"]').find(t => t.text().includes('配乐 BGM'))
    await bgmTab!.trigger('click')
    await flushPromises()

    // Select the AI BGM asset -> auto-aligns to climax shot 2 (index 2)
    const selectBtn = wrapper.findAll('button').find(b => b.text() === '选用')
    expect(selectBtn).toBeDefined()
    await selectBtn!.trigger('click')
    await flushPromises()

    // Waveform aligner is now visible
    expect(wrapper.find('.cc-bgm-aligner').exists()).toBe(true)

    const submitBtn = wrapper.findAll('button').find(b => b.text().includes('开始异步合成导出 MP4'))
    await submitBtn!.trigger('click')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const spec = createSpy.mock.calls[0]![1].assembly
    expect(spec.climax_shot_index).toBe(2)
    expect(spec.bgm?.audio_id).toBe(BGM_SPARE)
    expect(spec.bgm?.preset_tag).toBe('guofeng-cultural')
    expect(spec.bgm?.start_offset_ms).toBeGreaterThan(70_000)
    expect(spec.bgm?.start_offset_ms).toBeLessThan(90_000)

    wrapper.unmount()
  })
})
