import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { isDigitalHumanVideoModel, videoModelDisplayName, type VideoJob, type VideoModel } from '../api'
import { DIGITAL_HUMAN_LEGACY_ALIASES, digitalHumanOrderIndex, acceptsDigitalHumanSubject } from '../digitalHumanPolicy'
import {
  extractDigitalHumanAssetOption,
  parseWavDurationMs,
  resolveDigitalHumanBilledSeconds,
} from '../digitalHumanAudio'
import VideoComposer from '../VideoComposer.vue'
import VideoDelivery from '../VideoDelivery.vue'
import { createVideoPosterCache } from '../posterCache'

const legacyNames = new RegExp([...DIGITAL_HUMAN_LEGACY_ALIASES.keys()]
  .map(alias => alias.split('-').length > 2 ? alias.split('-')[1] : alias).join('|'), 'i')

it('recognizes only exact video IDs, normalizes historical aliases and preserves subject limits', () => {
  for (const [alias, id] of DIGITAL_HUMAN_LEGACY_ALIASES) {
    const model = { id: ' ' + alias.toUpperCase() + ' ', provider: 'digital_human' as const }
    expect(isDigitalHumanVideoModel(model)).toBe(true)
    expect(videoModelDisplayName(model.id)).toBe('数字人 · ' + id[0].toUpperCase() + id.slice(1))
    expect(digitalHumanOrderIndex(model.id)).toBe(['echo', 'pulse', 'aura', 'nova', 'aria'].indexOf(id))
    expect(acceptsDigitalHumanSubject(model, 'image')).toBe(id !== 'echo')
    expect(acceptsDigitalHumanSubject(model, 'video')).toBe(id !== 'nova')
  }
  expect(isDigitalHumanVideoModel({ id: 'echo', provider: 'cc' })).toBe(false)
  expect(isDigitalHumanVideoModel({ id: 'nova-voice', provider: 'digital_human' })).toBe(false)
  expect(digitalHumanOrderIndex('nova-voice')).toBe(999)
})

const mocks = vi.hoisted(() => ({
  models: vi.fn(),
  create: vi.fn(),
  content: vi.fn(),
  listUsable: vi.fn(),
}))

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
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

vi.mock('@/api/digitalAsset', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/digitalAsset')>()
  return {
    ...actual,
    default: {
      ...actual.default,
      listUsable: mocks.listUsable,
    },
    digitalAssetAPI: {
      ...actual.digitalAssetAPI,
      listUsable: mocks.listUsable,
    },
  }
})

function buildPerSecTable(rate: number, multiplier = 1.25): Record<string, number> {
  const out: Record<string, number> = {}
  for (let s = 5; s <= 180; s += 1) {
    const effective = s <= 60 ? s : 60 + (s - 60) * multiplier
    out[String(s)] = Number((rate * effective).toFixed(4))
  }
  return out
}

const standardModel: VideoModel = {
  id: 'minimax/h3-fast',
  label: 'H3 Fast',
  provider: 'goodput',
  min_seconds: 5,
  max_seconds: 10,
  default_seconds: 5,
  sizes: ['1280x720'],
  supports_frames: true,
  supports_seed: false,
  max_references: 0,
  quotes: { '5': 1.5, '10': 3.0 },
  currency: 'CNY',
  quote_id: 'a'.repeat(64),
}

const dhModels: VideoModel[] = [
  {
    id: 'echo',
    label: '数字人 · Echo',
    provider: 'digital_human',
    min_seconds: 5,
    max_seconds: 180,
    default_seconds: 10,
    long_clip_threshold_seconds: 60,
    long_clip_surcharge_multiplier: 1.25,
    sizes: ['original'],
    crop_modes: ['none'],
    default_crop_mode: 'none',
    supports_plate_video: true,
    supports_portrait_image: false,
    supports_frames: false,
    supports_seed: false,
    max_references: 2,
    reference_kinds: ['video', 'audio'],
    quotes: buildPerSecTable(0.12),
    size_quotes: { original: buildPerSecTable(0.12) },
    currency: 'CNY',
    quote_id: '1'.repeat(64),
  },
  {
    id: 'pulse',
    label: '数字人 · Pulse',
    provider: 'digital_human',
    recommended: true,
    min_seconds: 5,
    max_seconds: 180,
    default_seconds: 10,
    long_clip_threshold_seconds: 60,
    long_clip_surcharge_multiplier: 1.25,
    sizes: ['480x480', '448x832', '832x480', '720x720', '720x1280', '1280x720'],
    crop_modes: ['avatar_square', 'none'],
    default_crop_mode: 'avatar_square',
    supports_plate_video: true,
    supports_portrait_image: true,
    supports_frames: false,
    supports_seed: false,
    max_references: 2,
    reference_kinds: ['video', 'image', 'audio'],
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
    id: 'aura',
    label: '数字人 · Aura',
    provider: 'digital_human',
    min_seconds: 5,
    max_seconds: 180,
    default_seconds: 10,
    long_clip_threshold_seconds: 60,
    long_clip_surcharge_multiplier: 1.25,
    sizes: ['480x480', '448x832', '832x480', '720x720', '720x1280', '1280x720'],
    crop_modes: ['avatar_square', 'none'],
    default_crop_mode: 'avatar_square',
    supports_plate_video: true,
    supports_portrait_image: true,
    supports_frames: false,
    supports_seed: false,
    max_references: 2,
    reference_kinds: ['video', 'image', 'audio'],
    quotes: buildPerSecTable(0.24),
    size_quotes: {
      '480x480': buildPerSecTable(0.24),
      '448x832': buildPerSecTable(0.32),
      '832x480': buildPerSecTable(0.32),
      '720x720': buildPerSecTable(0.32),
      '720x1280': buildPerSecTable(0.48),
      '1280x720': buildPerSecTable(0.48),
    },
    currency: 'CNY',
    quote_id: '3'.repeat(64),
  },
]

function nativeModel(id: 'nova' | 'aria'): VideoModel {
  const nova = id === 'nova'
  const quotes = buildPerSecTable(nova ? 0.48 : 0.68, 1)
  return {
    ...dhModels[1], id, label: nova ? '数字人 · Nova' : '数字人 · Aria', recommended: false,
    sizes: nova ? ['540p', '720p', '1080p'] : ['1080p'], crop_modes: ['none'], default_crop_mode: 'none',
    supports_plate_video: nova ? false : true, supports_portrait_image: true, reference_kinds: nova ? ['image', 'audio'] : ['video', 'image', 'audio'],
    long_clip_threshold_seconds: 180, long_clip_surcharge_multiplier: 1, quotes,
    size_quotes: nova ? { '540p': buildPerSecTable(0.24, 1), '720p': buildPerSecTable(0.36, 1), '1080p': quotes } : { '1080p': quotes },
  }
}

function makeSyntheticWav(durationSeconds: number, sampleRate = 16000): ArrayBuffer {
  const bytesPerSample = 2
  const dataSize = Math.round(durationSeconds * sampleRate * bytesPerSample)
  const buf = new ArrayBuffer(44)
  const view = new DataView(buf)
  const writeAscii = (offset: number, text: string) => {
    for (let i = 0; i < text.length; i += 1) view.setUint8(offset + i, text.charCodeAt(i))
  }
  writeAscii(0, 'RIFF')
  view.setUint32(4, 36 + dataSize, true)
  writeAscii(8, 'WAVE')
  writeAscii(12, 'fmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, sampleRate, true)
  view.setUint32(28, sampleRate * bytesPerSample, true)
  view.setUint16(32, bytesPerSample, true)
  view.setUint16(34, 16, true)
  writeAscii(36, 'data')
  view.setUint32(40, dataSize, true)
  return buf
}

describe('Digital Human Studio audio utilities', () => {
  it('parses WAV duration accurately and clamps billed seconds to 5..180s', () => {
    expect(parseWavDurationMs(makeSyntheticWav(12.4))).toBe(12400)
    expect(resolveDigitalHumanBilledSeconds(2300)).toEqual({
      seconds: 5,
      actualSeconds: 2.3,
      clampedMin: true,
      exceedsMax: false,
    })
    expect(resolveDigitalHumanBilledSeconds(12400)).toEqual({
      seconds: 13,
      actualSeconds: 12.4,
      clampedMin: false,
      exceedsMax: false,
    })
    expect(resolveDigitalHumanBilledSeconds(90000)).toEqual({
      seconds: 90,
      actualSeconds: 90,
      clampedMin: false,
      exceedsMax: false,
    })
    expect(resolveDigitalHumanBilledSeconds(180250)).toMatchObject({ seconds: 180, exceedsMax: false })
    expect(resolveDigitalHumanBilledSeconds(180251).exceedsMax).toBe(true)
    expect(resolveDigitalHumanBilledSeconds(60001).seconds).toBe(61)
    expect(resolveDigitalHumanBilledSeconds(185000)).toEqual({
      seconds: 180,
      actualSeconds: 185,
      clampedMin: false,
      exceedsMax: true,
    })
  })

  it('extracts plate_video, front portrait and audio_file slots into asset:// URIs', () => {
    const plate = extractDigitalHumanAssetOption(
      {
        id: 'ast_plate_1',
        asset_type: 'digital_human_plate',
        owner_space: 'personal',
        access_scope: 'personal',
        can_manage: true,
        can_share: true,
        name: '主播底片 A',
        tags: [],
        status: 'active',
        source_kind: 'upload',
        items: [
          { id: 1, slot: 'plate_video', sort_order: 0, mime_type: 'video/mp4', duration_ms: 15000, created_at: '', updated_at: '' },
        ],
        created_at: '',
        updated_at: '',
      },
      'video',
    )
    expect(plate?.uri).toBe('asset://ast_plate_1#plate_video')
    expect(plate?.durationMs).toBe(15000)

    const audio = extractDigitalHumanAssetOption(
      {
        id: 'ast_audio_9',
        asset_type: 'audio_asset',
        owner_space: 'personal',
        access_scope: 'personal',
        can_manage: true,
        can_share: true,
        name: '开场口播',
        tags: [],
        status: 'active',
        source_kind: 'tts',
        items: [
          { id: 2, slot: 'audio_file', sort_order: 0, mime_type: 'audio/wav', duration_ms: 14200, created_at: '', updated_at: '' },
        ],
        created_at: '',
        updated_at: '',
      },
      'audio',
    )
    expect(audio?.uri).toBe('asset://ast_audio_9#audio_file')
    expect(audio?.durationMs).toBe(14200)
  })
})

describe('VideoComposer Digital Human Tab', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    sessionStorage.clear()
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.user = { id: 42, username: 'tester', balance: 100 } as never
    auth.token = 'tok'
    mocks.models.mockResolvedValue({
      enabled: true,
      items: [standardModel, ...dhModels],
    })
    mocks.listUsable.mockImplementation(async ({ type }: { type?: string }) => {
      if (type === 'digital_human_plate') {
        return [
          {
            id: 'ast_plate_1',
            asset_type: 'digital_human_plate',
            owner_space: 'personal',
            access_scope: 'personal',
            can_manage: true,
            can_share: true,
            name: '主播底片 A',
            tags: [],
            status: 'active',
            source_kind: 'upload',
            items: [{ id: 1, slot: 'plate_video', sort_order: 0, mime_type: 'video/mp4', duration_ms: 15000, created_at: '', updated_at: '' }],
            created_at: '',
            updated_at: '',
          },
        ]
      }
      if (type === 'audio_asset') {
        return [
          {
            id: 'ast_audio_9',
            asset_type: 'audio_asset',
            owner_space: 'personal',
            access_scope: 'personal',
            can_manage: true,
            can_share: true,
            name: '开场口播',
            tags: [],
            status: 'active',
            source_kind: 'tts',
            items: [{ id: 2, slot: 'audio_file', sort_order: 0, mime_type: 'audio/wav', duration_ms: 14200, created_at: '', updated_at: '' }],
            created_at: '',
            updated_at: '',
          },
        ]
      }
      return []
    })
  })

  it('switches subjects in both directions and uses native resolution quotes above 60 seconds', async () => {
    mocks.models.mockResolvedValue({ enabled: true, items: [standardModel, ...dhModels, nativeModel('aria'), nativeModel('nova')] })
    const wrapper = mount(VideoComposer, {
      props: { userId: 42, source: null, mobile: false, heldId: '', unconfirmed: false, failed: false, example: '示例', reserve: vi.fn() },
      global: { stubs: { Icon: true, Teleport: false } },
    })
    await flushPromises()
    const byId = (id: string) => wrapper.get('[data-testid="' + id + '"]')
    await byId('vs-mode-tab-digital-human').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('.dh-tier-title-wrap strong').map(el => el.text())).toEqual(['Echo', 'Pulse', 'Aura', 'Nova', 'Aria'])
    const oldAura = [...DIGITAL_HUMAN_LEGACY_ALIASES].find(([, id]) => id === 'aura')![0]
    wrapper.vm.reuse({ id: 'old-job', model: oldAura, status: 'completed', seconds: 10, size: '448x832', created_at: '2026-12-25T00:00:00Z' })
    await flushPromises()
    expect(byId('dh-tier-aura').attributes('aria-checked')).toBe('true')
    await byId('dh-subject-asset-toggle').trigger('click')
    await flushPromises()
    await wrapper.get('.dh-asset-option').trigger('click')
    expect(wrapper.text()).toContain('主播底片 A')
    await byId('dh-tier-nova').trigger('click')
    expect(wrapper.text()).not.toContain('主播底片 A')
    expect(byId('dh-input-mode-video').attributes('disabled')).toBeDefined()
    expect(byId('dh-input-mode-image').attributes('aria-pressed')).toBe('true')
    expect(byId('dh-size-1080p').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('.dh-crop-toggle').exists()).toBe(false)
    expect(wrapper.find('[data-testid="dh-quality-switch"]').exists()).toBe(false)
    await wrapper.get('.dh-est-range').setValue('120')
    expect(wrapper.get('.vs-price strong').text()).toContain('57.6')
    await byId('dh-size-540p').trigger('click')
    expect(wrapper.get('.vs-price strong').text()).toContain('28.8')
    await byId('dh-size-720p').trigger('click')
    expect(wrapper.get('.vs-price strong').text()).toContain('43.2')
    const input = byId('dh-subject-file-input')
    Object.defineProperty(input.element, 'files', { value: [new File(['photo'], 'front.jpg', { type: 'image/jpeg' })] })
    await input.trigger('change')
    expect(wrapper.text()).toContain('front.jpg')
    await byId('dh-tier-aria').trigger('click')
    expect(wrapper.text()).toContain('1080p 原生画幅直出')
    expect(wrapper.text()).toContain('front.jpg')
    expect(byId('dh-input-mode-video').attributes('disabled')).toBeUndefined()
    expect(byId('dh-aria-stylized-video-hint').text()).toContain('不支持真人视频')
    await wrapper.get('.dh-est-range').setValue('120')
    expect(wrapper.get('.vs-price strong').text()).toContain('81.6')
    expect(byId('dh-native-clip-hint').text()).toContain('超过 60 秒不加价')
    expect(wrapper.text()).not.toContain('×1.25')
    await byId('dh-tier-echo').trigger('click')
    expect(wrapper.text()).not.toContain('front.jpg')
    expect(byId('dh-input-mode-video').attributes('aria-pressed')).toBe('true')
    await wrapper.get('.dh-est-range').setValue('120')
    expect(byId('dh-long-clip-hint').text()).toContain('×1.25')
    wrapper.unmount()
  })

  it('keeps a configured 1.0 multiplier on the 180s estimate and labels base rates', async () => {
    mocks.models.mockResolvedValueOnce({
      enabled: true,
      items: [standardModel, ...dhModels.map(m => ({ ...m, long_clip_surcharge_multiplier: 1 }))],
    })
    const wrapper = mount(VideoComposer, {
      props: { userId: 42, source: null, mobile: false, heldId: '', unconfirmed: false, failed: false, example: '示例', reserve: vi.fn() },
      global: { stubs: { Icon: true, Teleport: false } },
    })
    await flushPromises()
    await wrapper.get('[data-testid="vs-mode-tab-digital-human"]').trigger('click')
    await flushPromises()
    const estimate = wrapper.get('.dh-est-range')
    expect(estimate.attributes('max')).toBe('180')
    await estimate.setValue('180')
    await flushPromises()
    expect(wrapper.find('[data-testid="dh-long-clip-hint"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('基础价')
    expect(wrapper.text()).not.toContain('×1.25')
    expect(wrapper.text()).not.toMatch(legacyNames)
    wrapper.unmount()
  })

  it('switches to digital human tab, disables single portrait on Echo, calculates audio cost and submits typed media', async () => {
    const reserve = vi.fn()
    mocks.create.mockImplementation(async (body: { request_id: string; model: string; seconds: number; size: string }) => ({
      id: body.request_id,
      model: body.model,
      status: 'queued',
      seconds: body.seconds,
      size: body.size,
      created_at: new Date().toISOString(),
    }))

    const wrapper = mount(VideoComposer, {
      props: {
        userId: 42,
        source: null,
        mobile: false,
        heldId: '',
        unconfirmed: false,
        failed: false,
        example: '示例',
        reserve,
      },
      global: {
        stubs: {
          Icon: true,
          Teleport: false,
        },
      },
    })
    await flushPromises()

    // Switch to Digital Human tab
    const dhTab = wrapper.find('[data-testid="vs-mode-tab-digital-human"]')
    expect(dhTab.exists()).toBe(true)
    await dhTab.trigger('click')
    await flushPromises()

    // Default recommended model is pulse and hides underlying algorithm names
    expect(wrapper.find('[data-testid="dh-tier-pulse"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.text()).not.toMatch(legacyNames)

    // Switching to echo disables single portrait input
    await wrapper.find('[data-testid="dh-tier-echo"]').trigger('click')
    expect((wrapper.find('[data-testid="dh-input-mode-image"]').element as HTMLButtonElement).disabled).toBe(true)

    // Switch to aura, switch quality to HD 720p and choose 16:9 landscape 1280x720
    await wrapper.find('[data-testid="dh-tier-aura"]').trigger('click')
    expect((wrapper.find('[data-testid="dh-input-mode-image"]').element as HTMLButtonElement).disabled).toBe(false)
    await wrapper.find('[data-testid="dh-quality-hd"]').trigger('click')
    await wrapper.find('[data-testid="dh-size-1280x720"]').trigger('click')

    // Pick persistent plate video asset
    await wrapper.find('[data-testid="dh-subject-asset-toggle"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="dh-subject-asset-drawer"] .dh-asset-option').trigger('click')

    // Pick persistent audio asset (14.2s -> 15 billed seconds * 0.48 = 7.2)
    await wrapper.find('[data-testid="dh-audio-asset-toggle"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="dh-audio-asset-drawer"] .dh-asset-option').trigger('click')
    await flushPromises()

    expect(wrapper.find('.vs-price strong').text()).toContain('7.2')

    // Submit without filling optional prompt
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(mocks.create).toHaveBeenCalledTimes(1)
    const body = mocks.create.mock.calls[0][0]
    expect(body.model).toBe('aura')
    expect(body.seconds).toBe(15)
    expect(body.size).toBe('1280x720')
    expect(body.crop_mode).toBe('none')
    expect(body.references).toBeUndefined()
    expect(body.media).toEqual([
      { type: 'reference_video', url: 'asset://ast_plate_1#plate_video' },
      { type: 'reference_audio', url: 'asset://ast_audio_9#audio_file' },
    ])
    wrapper.unmount()
  })
})

describe('VideoDelivery Digital Human Circle Preview & Save Asset', () => {
  it('shows circular PiP preview toggle and save-as-asset action for digital human jobs', async () => {
    const cache = createVideoPosterCache(42)
    vi.spyOn(cache, 'url').mockReturnValue('blob:mock-poster')
    vi.spyOn(cache, 'retain').mockReturnValue(() => {})

    const dhJob: VideoJob = {
      id: 'dhv-job-001',
      model: 'pulse',
      status: 'completed',
      seconds: 10,
      size: '480x480',
      created_at: new Date().toISOString(),
      parameters: {
        material_mode: 'references',
        reference_count: 2,
        reference_kinds: ['video', 'audio'],
        crop_mode: 'avatar_square',
        input_kind: 'video',
      },
    }

    const wrapper = mount(VideoDelivery, {
      props: {
        mobile: false,
        cache,
        saveAssetEnabled: true,
      },
      global: {
        stubs: { Icon: true, GenerationWave: true },
      },
    })

    const trigger = document.createElement('button')
    const vm = wrapper.vm as unknown as { open: (job: VideoJob, kind: 'details' | 'play' | 'download', el: HTMLElement) => Promise<void> }
    // Patch showModal/close for jsdom
    const dialogProto = HTMLDialogElement.prototype as HTMLDialogElement & { showModal?: () => void; close?: () => void }
    dialogProto.showModal = vi.fn(function (this: HTMLDialogElement) { this.setAttribute('open', '') })
    dialogProto.close = vi.fn(function (this: HTMLDialogElement) { this.removeAttribute('open') })

    await vm.open(dhJob, 'details', trigger)
    await flushPromises()

    // Digital human specs rendered without leaking underlying model names
    expect(wrapper.text()).toContain('万能视频底片（V2V）')
    expect(wrapper.text()).toContain('1:1 人像居中裁切（适配圆形画中画）')
    expect(wrapper.text()).not.toMatch(legacyNames)

    // Toggle circle preview
    const circleBtn = wrapper.find('[data-testid="vs-circle-preview-toggle"]')
    expect(circleBtn.exists()).toBe(true)
    expect(circleBtn.attributes('aria-pressed')).toBe('false')
    await circleBtn.trigger('click')
    expect(circleBtn.attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('.vs-stage-canvas').classes()).toContain('is-circle-pip')

    // Click save-as-asset emits saveAsset with job
    const saveBtn = wrapper.find('[data-testid="vs-delivery-save-asset"]')
    expect(saveBtn.exists()).toBe(true)
    await saveBtn.trigger('click')
    expect(wrapper.emitted('saveAsset')?.[0]?.[0]).toEqual(dhJob)

    wrapper.unmount()
  })
})
