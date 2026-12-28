import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { useAuthStore } from '@/stores/auth'
import { audioStudioApi, type AudioStudioCatalog, type CanvasAudioAsset } from '../audioApi'
import {
  canvasExportApi,
  type CanvasAssemblySpec,
  type CanvasExportCapabilities,
  type CanvasExportJob,
} from '../exportApi'
import { parseStoryboardBlueprint, toStoryboardApplyRequest } from '../directorProtocol'
import NodeVoiceoverSection from '../NodeVoiceoverSection.vue'
import BatchVoiceoverModal from '../BatchVoiceoverModal.vue'
import AssemblyExportDrawer from '../AssemblyExportDrawer.vue'
import type { CanvasNodeDoc } from '../types'

const BOARD_ID = '11111111-1111-4111-8111-111111111111'
const NODE_1 = '22222222-2222-4222-8222-222222222222'
const NODE_2 = '33333333-3333-4333-8333-333333333333'
const VIDEO_1 = '44444444-4444-4444-8444-444444444444'
const VIDEO_2 = '55555555-5555-4555-8555-555555555555'
const AUDIO_1 = '66666666-6666-4666-8666-666666666666'
const AUDIO_2 = '77777777-7777-4777-8777-777777777777'

function makeAudioCatalog(): AudioStudioCatalog {
  return {
    enabled: true,
    user_balance: 25.5,
    models: [
      {
        id: 'speech-2.6-hd',
        name: 'speech-2.6-hd',
        group_id: 12,
        group_name: 'TTS 语音组',
        provider: 'minimax',
        price_per_1k_chars: 0.05,
        unit_mode: 'cjk_weighted_chars',
        currency: 'USD',
        supports_speed: true,
      },
    ],
    system_voices: [
      { id: 'male-qn-qingse', name: '青涩男声', language: 'zh', gender: 'male' },
      { id: 'female-shaonv', name: '清新女声', language: 'zh', gender: 'female' },
    ],
    custom_voices: [
      { id: 'voice-clone-1', name: '我的品牌解说', voice_type: 'cloned', status: 'ready' },
    ],
    bgm_enabled: false,
    bgm_models: [],
    preset_bgm_tracks: [
      { id: 'neon-cyber', title: '赛博霓虹脉冲', mood: '赛博', duration_ms: 20000 },
      { id: 'bright-brand', title: '轻快商业节拍', mood: '商业', duration_ms: 20000 },
    ],
  }
}

function makeAudioAsset(id: string, nodeId: string, text: string): CanvasAudioAsset {
  return {
    id,
    board_id: BOARD_ID,
    node_id: nodeId,
    kind: 'tts',
    title: '配音成片',
    mime_type: 'audio/mpeg',
    duration_ms: 3600,
    byte_size: 48000,
    provider: 'minimax',
    model: 'speech-2.6-hd',
    voice_id: 'voice-clone-1',
    text_preview: text,
    created_at: '2026-12-10T01:00:00Z',
  }
}

function makeExportCapabilities(): CanvasExportCapabilities {
  return {
    enabled: true,
    renderer_mode: 'remote',
    max_clips: 16,
    max_overlays: 3,
    max_duration_sec: 180,
    preset_bgm_tracks: [
      { id: 'neon-cyber', title: '赛博霓虹脉冲', mood: '赛博', duration_ms: 20000 },
      { id: 'bright-brand', title: '轻快商业节拍', mood: '商业', duration_ms: 20000 },
    ],
  }
}

describe('M2 & M3 Creative Canvas interactive components', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.user = { id: 7 } as unknown as typeof auth.user
    auth.token = 'test-jwt'
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('parses AI director packaging recipe safely and converts it to v4 assembly payload', () => {
    const raw = JSON.stringify({
      title: '暴雨霓虹短片',
      group_color: 'teal',
      anchors: [{ key: 'hero', title: '侦探主角', content: '黑风衣、雨夜霓虹', color: 'amber' }],
      shots: [
        {
          title: '镜 1 · 霓虹雨巷',
          prompt: '暴雨夜巷低机位缓推',
          narration: '这座城在午夜才露出真相。',
          continuity: 'root',
          anchor_keys: ['hero'],
        },
      ],
      packaging: {
        aspect_ratio: '9:16',
        bgm_mood: 'neon-cyber',
        bgm_prompt: 'Dark synthwave bassline with soft rain texture',
        subtitle_style: 'bold_short',
        outro_title: '暴雨霓虹',
        outro_subtitle: 'AI 创作无限画布出品',
      },
    })

    const bp = parseStoryboardBlueprint(raw)
    expect(bp).not.toBeNull()
    expect(bp!.packaging?.aspect_ratio).toBe('9:16')
    expect(bp!.packaging?.bgm_mood).toBe('neon-cyber')
    expect(bp!.packaging?.subtitle_style).toBe('bold_short')

    const req = toStoryboardApplyRequest(bp!, { revision: 2 })
    expect(req.graph_version).toBe(4)
    expect(req.assembly).toBeDefined()
    expect(req.assembly!.aspect_ratio).toBe('9:16')
    expect(req.assembly!.bgm?.preset_id).toBe('neon-cyber')
    expect(req.assembly!.bgm?.prompt).toContain('synthwave')
    expect(req.assembly!.subtitles?.style).toBe('bold_short')
    expect(req.assembly!.outro_card?.enabled).toBe(true)
    expect(req.assembly!.outro_card?.title).toBe('暴雨霓虹')

    // Invalid enums from hallucinating models are stripped instead of breaking apply
    const invalidBp = parseStoryboardBlueprint(
      JSON.stringify({
        title: '测试',
        shots: [{ title: '镜1', prompt: '画面' }],
        packaging: { aspect_ratio: '21:9', bgm_mood: 'unknown-track', subtitle_style: 'rainbow' },
      }),
    )
    expect(invalidBp?.packaging).toBeUndefined()
    expect(toStoryboardApplyRequest(invalidBp!, { revision: 1 }).graph_version).toBe(3)
  })

  it('NodeVoiceoverSection loads catalog, estimates cost, generates TTS, and emits audio id', async () => {
    vi.spyOn(audioStudioApi, 'catalog').mockResolvedValue(makeAudioCatalog())
    const genSpy = vi
      .spyOn(audioStudioApi, 'generateTTS')
      .mockResolvedValue(makeAudioAsset(AUDIO_1, NODE_1, '雨滴敲打着赛博高架桥。'))

    const wrapper = mount(NodeVoiceoverSection, {
      props: {
        boardId: BOARD_ID,
        nodeId: NODE_1,
        nodeTitle: '镜 1 · 霓虹雨巷',
        narration: '雨滴敲打着赛博高架桥。',
      },
    })

    const toggleBtn = wrapper.findAll('button').find(b => b.text().includes('生成单镜配音'))
    expect(toggleBtn).toBeDefined()
    await toggleBtn!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('我的品牌解说（个人）')
    expect(wrapper.text()).toContain('预计')

    const confirmBtn = wrapper.findAll('button').find(b => b.text().includes('确认扣费并生成配音'))
    expect(confirmBtn).toBeDefined()
    await confirmBtn!.trigger('click')
    await flushPromises()

    expect(genSpy).toHaveBeenCalledTimes(1)
    const payload = genSpy.mock.calls[0]![0]
    expect(payload.board_id).toBe(BOARD_ID)
    expect(payload.node_id).toBe(NODE_1)
    expect(payload.model).toBe('speech-2.6-hd')
    expect(payload.request_id).toMatch(/^[0-9a-f-]{36}$/i)
    expect(wrapper.emitted('setVoiceoverAudio')).toEqual([[NODE_1, AUDIO_1]])
  })

  it('BatchVoiceoverModal selects unvoiced shots and generates TTS sequentially with distinct request_ids', async () => {
    vi.spyOn(audioStudioApi, 'catalog').mockResolvedValue(makeAudioCatalog())
    const genSpy = vi
      .spyOn(audioStudioApi, 'generateTTS')
      .mockResolvedValueOnce(makeAudioAsset(AUDIO_1, NODE_1, '第一镜旁白内容。'))
      .mockResolvedValueOnce(makeAudioAsset(AUDIO_2, NODE_2, '第二镜旁白内容。'))

    const nodes: CanvasNodeDoc[] = [
      { id: NODE_1, kind: 'video-draft', x: 0, y: 0, title: '镜 1', prompt: '画面一', narration: '第一镜旁白内容。' },
      { id: NODE_2, kind: 'video-draft', x: 320, y: 0, title: '镜 2', prompt: '画面二', narration: '第二镜旁白内容。' },
    ]

    const wrapper = mount(BatchVoiceoverModal, {
      props: {
        open: true,
        boardId: BOARD_ID,
        nodes,
      },
      global: {
        stubs: { Teleport: true },
      },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('本次待合成 2 镜')

    const runBtn = wrapper.findAll('button').find(b => b.text().includes('确认并批量生成配音'))
    expect(runBtn).toBeDefined()
    await runBtn!.trigger('click')
    await flushPromises()

    expect(genSpy).toHaveBeenCalledTimes(2)
    expect(genSpy.mock.calls[0]![0].node_id).toBe(NODE_1)
    expect(genSpy.mock.calls[1]![0].node_id).toBe(NODE_2)
    expect(genSpy.mock.calls[0]![0].request_id).not.toBe(genSpy.mock.calls[1]![0].request_id)
    expect(wrapper.emitted('generated')).toEqual([
      [NODE_1, expect.objectContaining({ id: AUDIO_1 })],
      [NODE_2, expect.objectContaining({ id: AUDIO_2 })],
    ])
  })

  it('AssemblyExportDrawer hydrates AI director recipe, navigates tabs, and submits export spec', async () => {
    vi.spyOn(canvasExportApi, 'capabilities').mockResolvedValue(makeExportCapabilities())
    vi.spyOn(audioStudioApi, 'catalog').mockResolvedValue(makeAudioCatalog())
    vi.spyOn(audioStudioApi, 'listAssets').mockResolvedValue([])
    vi.spyOn(canvasExportApi, 'listOverlays').mockResolvedValue([])
    vi.spyOn(canvasExportApi, 'listExports').mockResolvedValue({
      items: [],
      enabled: true,
      renderer_mode: 'remote',
    })

    const createdJob: CanvasExportJob = {
      id: '88888888-8888-4888-8888-888888888888',
      board_id: BOARD_ID,
      status: 'queued',
      progress_pct: 5,
      title: '测试成片 · 成片',
      aspect_ratio: '9:16',
      resolution: '720p',
      renderer_mode: 'remote',
      duration_ms: 0,
      byte_size: 0,
      created_at: '2026-12-10T01:10:00Z',
      updated_at: '2026-12-10T01:10:00Z',
    }
    const createSpy = vi.spyOn(canvasExportApi, 'createExport').mockResolvedValue(createdJob)

    const initialAssembly: CanvasAssemblySpec = {
      aspect_ratio: '9:16',
      bgm: {
        preset_id: 'neon-cyber',
        prompt: 'Cyberpunk rain ambient synth',
        volume: 0.25,
        loop: true,
        ducking: true,
      },
      subtitles: {
        enabled: true,
        style: 'bold_short',
      },
      outro_card: {
        enabled: true,
        title: '暴雨霓虹',
        subtitle: 'Sub2API Studio',
        duration_ms: 2500,
      },
    }

    const wrapper = mount(AssemblyExportDrawer, {
      props: {
        open: true,
        boardId: BOARD_ID,
        boardTitle: '测试成片',
        initialAssembly,
        shots: [
          {
            nodeId: NODE_1,
            videoId: VIDEO_1,
            title: '镜 1 · 霓虹雨巷',
            durationMs: 4000,
            narration: '这座城在午夜才露出真相。',
            voiceoverAudioId: AUDIO_1,
          },
          {
            nodeId: NODE_2,
            videoId: VIDEO_2,
            title: '镜 2 · 怀表特写',
            durationMs: 4000,
            narration: '怀表指针逆向转动。',
            voiceoverAudioId: AUDIO_2,
          },
        ],
      },
      global: {
        stubs: { Teleport: true },
      },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('已自动承接 AI 导演整片配方')

    const reelBtn = wrapper.findAll('button').find(b => b.text() === '原片连播')
    expect(reelBtn).toBeDefined()
    await reelBtn!.trigger('click')
    expect(wrapper.emitted('openReel')).toHaveLength(1)

    // Switch to BGM tab -> AI BGM reserved slot shows director prompt hint
    const bgmTab = wrapper.findAll('[role="tab"]').find(t => t.text().includes('配乐 BGM'))
    await bgmTab!.trigger('click')
    const aiSubTab = wrapper.findAll('button').find(b => b.text().includes('AI 生成 BGM'))
    await aiSubTab!.trigger('click')
    expect(wrapper.text()).toContain('AI 生成 BGM 插件槽位已就绪')
    expect(wrapper.text()).toContain('Cyberpunk rain ambient synth')

    // Switch to Subtitles tab -> cues already auto-populated from shots narration
    const subTab = wrapper.findAll('[role="tab"]').find(t => t.text().includes('自动字幕'))
    await subTab!.trigger('click')
    expect(wrapper.findAll('.cc-export-cue-row').length).toBeGreaterThanOrEqual(2)

    const downloads: string[] = []
    const createUrl = vi.fn((_blob: Blob) => 'blob:local')
    vi.stubGlobal('URL', class extends URL {
      static createObjectURL = createUrl
      static revokeObjectURL = vi.fn()
    })
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      downloads.push(this.download)
    })
    for (const label of ['导出 TT Cut 工程', '下载 SRT 字幕']) {
      await wrapper.findAll('button').find(b => b.text().includes(label))!.trigger('click')
    }
    expect(downloads).toEqual(['project.json', 'subtitles.srt'])
    expect(createUrl).toHaveBeenCalledTimes(2)
    const read = (blob: Blob) => new Promise<string>(resolve => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.readAsText(blob)
    })
    const project = JSON.parse(await read(createUrl.mock.calls[0]![0]))
    expect(project.sequences.seq_main.spine).toEqual(['c01', 'c02'])
    expect(await read(createUrl.mock.calls[1]![0])).toContain('这座城在午夜才露出真相。')
    expect(createSpy).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('已导出')
    // Submit export and verify assembled spec payload
    const submitBtn = wrapper.findAll('button').find(b => b.text().includes('开始异步合成导出 MP4'))
    expect(submitBtn).toBeDefined()
    await submitBtn!.trigger('click')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledTimes(1)
    const [boardId, body] = createSpy.mock.calls[0]!
    expect(boardId).toBe(BOARD_ID)
    expect(body.assembly.aspect_ratio).toBe('9:16')
    expect(body.assembly.bgm?.preset_id).toBe('neon-cyber')
    expect(body.assembly.subtitles?.enabled).toBe(true)
    expect(body.assembly.subtitles?.style).toBe('bold_short')
    expect(body.assembly.outro_card?.enabled).toBe(true)
    expect(body.assembly.outro_card?.title).toBe('暴雨霓虹')
    expect(body.assembly.clips).toHaveLength(2)
    expect(body.assembly.clips![0]!.voiceover_audio_id).toBe(AUDIO_1)
    expect(body.assembly.clips![1]!.voiceover_audio_id).toBe(AUDIO_2)

    wrapper.unmount()
  })
})
