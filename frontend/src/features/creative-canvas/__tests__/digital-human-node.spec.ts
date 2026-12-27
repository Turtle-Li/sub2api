import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import type { VideoModel } from '@/features/video-studio/api'
import NodeDigitalHumanSection from '../NodeDigitalHumanSection.vue'
import type { CanvasNodeDoc } from '../types'

const mocks = vi.hoisted(() => ({
  models: vi.fn(),
  create: vi.fn(),
  content: vi.fn(),
  bindAttempt: vi.fn(),
  getAudioAsset: vi.fn(),
  fetchAudioBlob: vi.fn(),
  listUsable: vi.fn(),
  listCharacters: vi.fn(),
}))

vi.mock('@/features/video-studio/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/video-studio/api')>()
  return {
    ...actual,
    videoStudio: {
      ...actual.videoStudio,
      models: mocks.models,
      create: mocks.create,
      content: mocks.content,
    },
  }
})

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    creativeCanvasApi: {
      ...actual.creativeCanvasApi,
      bindAttempt: mocks.bindAttempt,
    },
  }
})

vi.mock('../audioApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../audioApi')>()
  return {
    ...actual,
    audioStudioApi: {
      ...actual.audioStudioApi,
      getAsset: mocks.getAudioAsset,
      fetchAssetBlob: mocks.fetchAudioBlob,
    },
  }
})

vi.mock('@/api/digitalAsset', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/digitalAsset')>()
  return {
    ...actual,
    default: {
      ...actual.default,
      listUsable: mocks.listUsable,
      listCharacters: mocks.listCharacters,
    },
  }
})

function buildPerSecTable(rate: number): Record<string, number> {
  const out: Record<string, number> = {}
  for (let s = 5; s <= 180; s += 1) {
    out[String(s)] = Number((rate * s).toFixed(4))
  }
  return out
}

const dhModels: VideoModel[] = [
  {
    id: 'pulse',
    label: '数字人 · Pulse',
    provider: 'digital_human',
    recommended: true,
    min_seconds: 5,
    max_seconds: 60,
    default_seconds: 10,
    sizes: ['480x480', '448x832', '832x480', '720x720', '720x1280', '1280x720'],
    crop_modes: ['avatar_square', 'none'],
    default_crop_mode: 'avatar_square',
    supports_plate_video: true,
    supports_portrait_image: true,
    supports_frames: false,
    supports_seed: false,
    max_references: 2,
    quotes: buildPerSecTable(0.18),
    size_quotes: {
      '480x480': buildPerSecTable(0.18),
      '448x832': buildPerSecTable(0.22),
      '832x480': buildPerSecTable(0.22),
      '720x720': buildPerSecTable(0.22),
      '720x1280': buildPerSecTable(0.36),
      '1280x720': buildPerSecTable(0.36),
    },
    currency: 'CNY',
    quote_id: '2'.repeat(64),
  },
  {
    id: 'echo',
    label: '数字人 · Echo',
    provider: 'digital_human',
    min_seconds: 5,
    max_seconds: 60,
    default_seconds: 10,
    sizes: ['original'],
    crop_modes: ['none'],
    default_crop_mode: 'none',
    supports_plate_video: true,
    supports_portrait_image: false,
    supports_frames: false,
    supports_seed: false,
    max_references: 2,
    quotes: buildPerSecTable(0.12),
    size_quotes: { original: buildPerSecTable(0.12) },
    currency: 'CNY',
    quote_id: '1'.repeat(64),
  },
]

describe('CreativeCanvas NodeDigitalHumanSection', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.user = { id: 9, username: 'director', balance: 50 } as never
    auth.token = 'tok'

    mocks.models.mockResolvedValue({ enabled: true, items: dhModels })
    mocks.bindAttempt.mockResolvedValue(undefined)
    mocks.getAudioAsset.mockResolvedValue({
      id: '11111111-1111-4111-8111-111111111111',
      title: '镜 1 配音',
      duration_ms: 9200,
      mime_type: 'audio/wav',
      status: 'completed',
    })
    mocks.listCharacters.mockResolvedValue([])
    mocks.listUsable.mockImplementation(async ({ type }: { type?: string }) => {
      if (type === 'digital_human_plate') {
        return [
          {
            id: 'ast_plate_canvas',
            asset_type: 'digital_human_plate',
            owner_space: 'personal',
            access_scope: 'personal',
            can_manage: true,
            can_share: true,
            name: '画布主播底片',
            tags: [],
            status: 'active',
            source_kind: 'upload',
            items: [{ id: 1, slot: 'plate_video', sort_order: 0, mime_type: 'video/mp4', duration_ms: 12000, created_at: '', updated_at: '' }],
            created_at: '',
            updated_at: '',
          },
        ]
      }
      if (type === 'audio_asset') {
        return [
          {
            id: 'ast_audio_canvas',
            asset_type: 'audio_asset',
            owner_space: 'personal',
            access_scope: 'personal',
            can_manage: true,
            can_share: true,
            name: '画布口播音频',
            tags: [],
            status: 'active',
            source_kind: 'tts',
            items: [{ id: 2, slot: 'audio_file', sort_order: 0, mime_type: 'audio/wav', duration_ms: 9200, created_at: '', updated_at: '' }],
            created_at: '',
            updated_at: '',
          },
        ]
      }
      return []
    })
    mocks.create.mockImplementation(async (body: { request_id: string; model: string; seconds: number; size: string }) => ({
      id: body.request_id,
      model: body.model,
      status: 'queued',
      seconds: body.seconds,
      size: body.size,
      created_at: new Date().toISOString(),
    }))
  })

  it('switches incompatible subjects on linked node changes and prices native 1080p linearly', async () => {
    const native: VideoModel = {
      ...dhModels[0], id: 'nova', label: '数字人 · Nova', supports_plate_video: false, recommended: false,
      max_seconds: 180, sizes: ['540p', '720p', '1080p'], long_clip_threshold_seconds: 180, long_clip_surcharge_multiplier: 1,
      size_quotes: { '540p': buildPerSecTable(0.24), '720p': buildPerSecTable(0.36), '1080p': buildPerSecTable(0.48) },
    }
    mocks.models.mockResolvedValueOnce({ enabled: true, items: [...dhModels, native, { ...native, id: 'aria', sizes: ['1080p'], supports_plate_video: true }] })
    mocks.getAudioAsset.mockResolvedValueOnce({ duration_ms: 120000 })
    const image: CanvasNodeDoc = { id: 'i', kind: 'image', x: 0, y: 0, image: { route: 0, batchId: 'b1', itemId: 'i1', index: 0 } }
    const wrapper = mount(NodeDigitalHumanSection, { props: {
      boardId: 'board-1', sourceNode: image,
      node: { id: 'draft', kind: 'video-draft', x: 0, y: 0, voiceover_audio_id: '11111111-1111-4111-8111-111111111111' },
    } })
    await wrapper.get('[data-testid="canvas-dh-toggle"]').trigger('click')
    await flushPromises()
    const model = wrapper.get<HTMLSelectElement>('[data-testid="canvas-dh-model-select"]')
    expect(Array.from(model.element.options, option => option.value)).toEqual(['echo', 'pulse', 'nova', 'aria'])
    expect(model.element.value).toBe('pulse')
    expect(model.get('option[value="echo"]').attributes('disabled')).toBeDefined()
    await model.setValue('nova')
    expect(wrapper.get<HTMLSelectElement>('[data-testid="canvas-dh-size-select"]').element.value).toBe('1080p')
    expect(wrapper.get('[data-testid="canvas-dh-quote"]').text()).toContain('¥57.6')
    expect(wrapper.find('[data-testid="canvas-dh-avatar-crop"]').exists()).toBe(false)
    await wrapper.setProps({ sourceNode: { id: 'v', kind: 'video', x: 0, y: 0, video_id: 'video' } })
    expect(model.element.value).toBe('pulse')
    expect(model.get('option[value="nova"]').attributes('disabled')).toBeDefined()
    expect(model.get('option[value="aria"]').attributes('disabled')).toBeUndefined()
    await model.setValue('aria')
    expect(wrapper.text()).toContain('不支持真人视频')
    await model.setValue('echo')
    await wrapper.setProps({ sourceNode: image })
    expect(model.element.value).toBe('pulse')
    wrapper.unmount()
  })

  it('stays collapsed with zero network requests on mount, then binds and submits digital human job after explicit confirmation', async () => {
    const draftNode: CanvasNodeDoc = {
      id: 'node-draft-1',
      kind: 'video-draft',
      x: 100,
      y: 100,
      title: '主播开场口播',
      prompt: '自然微笑讲述',
      voiceover_audio_id: '11111111-1111-4111-8111-111111111111',
    }
    const prepareBind = vi.fn().mockResolvedValue({ boardId: 'board-1', revision: 7 })

    const wrapper = mount(NodeDigitalHumanSection, {
      props: {
        boardId: 'board-1',
        node: draftNode,
        sourceNode: null,
        prepareBind,
      },
    })
    await flushPromises()

    // Contract invariant: no API call while collapsed
    expect(mocks.models).not.toHaveBeenCalled()
    expect(mocks.create).not.toHaveBeenCalled()

    // Open digital human panel
    await wrapper.find('[data-testid="canvas-dh-toggle"]').trigger('click')
    await flushPromises()
    expect(mocks.models).toHaveBeenCalledTimes(1)
    expect(mocks.getAudioAsset).toHaveBeenCalledWith('11111111-1111-4111-8111-111111111111', expect.any(AbortSignal))

    // Quote reflects 9.2s -> 10 billed seconds * 0.18 = ¥1.8
    expect(wrapper.find('[data-testid="canvas-dh-quote"]').text()).toContain('10 秒')
    expect(wrapper.find('[data-testid="canvas-dh-quote"]').text()).toContain('¥1.8')

    // Pick persistent plate video & persistent audio asset
    await wrapper.find('[data-testid="canvas-dh-pick-subject-asset"]').trigger('click')
    await flushPromises()
    await wrapper.find('.cc-dh-asset-item').trigger('click')

    await wrapper.find('[data-testid="canvas-dh-pick-audio-asset"]').trigger('click')
    await flushPromises()
    await wrapper.find('.cc-dh-asset-item').trigger('click')

    // Click explicit submit button
    await wrapper.find('[data-testid="canvas-dh-submit"]').trigger('click')
    await flushPromises()

    expect(prepareBind).toHaveBeenCalledTimes(1)
    expect(mocks.bindAttempt).toHaveBeenCalledWith(
      'board-1',
      'node-draft-1',
      expect.any(String),
      7,
      expect.any(AbortSignal),
    )
    expect(mocks.create).toHaveBeenCalledTimes(1)
    const body = mocks.create.mock.calls[0][0]
    expect(body.model).toBe('pulse')
    expect(body.crop_mode).toBe('avatar_square')
    expect(body.seconds).toBe(10)
    expect(body.media).toEqual([
      { type: 'reference_video', url: 'asset://ast_plate_canvas#plate_video' },
      { type: 'reference_audio', url: 'asset://ast_audio_canvas#audio_file' },
    ])
    expect(wrapper.emitted('submitted')).toHaveLength(1)
    wrapper.unmount()
  })
})
