import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import BatchVoiceoverModal from '../BatchVoiceoverModal.vue'
import { audioStudioApi, type AudioStudioCatalog, type CanvasAudioAsset } from '../audioApi'

const card = (handle: string, accessible = true) => ({
  asset: { id: 'da_cc_' + handle, name: '演员 ' + handle, spec: { aliases: ['别名' + handle] } },
  handle, voice: { accessible, voice_id: 'voice-' + handle, name: '音色' + handle },
}) as unknown as CharacterCardBundle
const nodes = ['@lIN', '演员wu', '别名LIN', 'unknown', '@blocked', ''].map((speaker, i) => ({
  id: String(i), kind: 'video-draft' as const, x: i, y: 0, speaker, narration: '对白' + i,
  characters: i < 4 ? [{ character_id: 'da_cc_Wu' }] : i === 5 ? [{ character_id: 'da_cc_old', handle: '@Lin' }] : [],
}))

async function setup(bundles?: CharacterCardBundle[]) {
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
  vi.spyOn(audioStudioApi, 'catalog').mockResolvedValue({
    models: [{ id: 'tts', name: 'TTS', supports_custom_voice: true }],
    system_voices: [{ id: 'Cherry', name: '旁白' }], custom_voices: [],
  } as unknown as AudioStudioCatalog)
  const tts = vi.spyOn(audioStudioApi, 'generateTTS').mockResolvedValue({ id: 'audio', duration_ms: 1000 } as CanvasAudioAsset)
  const modal = mount(BatchVoiceoverModal, {
    props: { open: true, boardId: 'board', nodes, characterBundles: bundles },
    global: { stubs: { teleport: true } },
  })
  await flushPromises()
  const run = async () => {
    await modal.get('.cc-vo-footer-btns .is-primary').trigger('click')
    await flushPromises()
    return tts.mock.calls.map(([payload]) => payload.voice)
  }
  return { modal, tts, run }
}

afterEach(() => vi.restoreAllMocks())

describe('batch TTS voice selection', () => {
  it('keeps the switch and shots mounted while waiting for the catalog', async () => {
    vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
    let resolve!: (catalog: AudioStudioCatalog) => void
    vi.spyOn(audioStudioApi, 'catalog').mockReturnValue(new Promise(done => { resolve = done }))
    const modal = mount(BatchVoiceoverModal, {
      props: { open: true, boardId: 'board', nodes },
      global: { stubs: { teleport: true } },
    })
    expect(modal.get('[role="status"]').text()).toContain('正在加载可用 TTS 模型与音色')
    expect(modal.findAll('.cc-config-placeholder')).toHaveLength(3)
    const list = modal.get('.cc-vo-shot-list').element
    expect(modal.findAll('.cc-vo-shot-row')).toHaveLength(nodes.length)
    expect(modal.get('[role="switch"]').attributes('disabled')).toBeDefined()
    expect(modal.get('.cc-vo-footer-btns .is-primary').attributes('disabled')).toBeDefined()
    resolve({ models: [{ id: 'tts', name: 'TTS' }], system_voices: [], custom_voices: [] } as unknown as AudioStudioCatalog)
    await flushPromises()
    expect(modal.get('.cc-vo-shot-list').element).toBe(list)
    expect(modal.findAll('.cc-vo-config-grid select')).toHaveLength(3)
    expect(modal.get('[role="switch"]').attributes('disabled')).toBeUndefined()
    modal.unmount()
  })

  it('uses speaker, then the first cast member, then the selected narrator and isolates errors', async () => {
    const { modal, tts, run } = await setup([card('Lin'), card('Wu'), card('blocked', false)])
    expect(modal.findAll('[data-voice-source]')[0]?.text()).toContain('音色Lin · 角色声纹 · @Lin')
    expect(modal.findAll('[data-voice-source]')[4]?.text()).toContain('旁白 · 默认音色')
    tts.mockRejectedValueOnce(new Error('unavailable'))
    expect(await run()).toEqual(['voice-Lin', 'voice-Wu', 'voice-Lin', 'voice-Wu', 'Cherry', 'voice-Lin'])
    expect(modal.emitted('generated')).toHaveLength(5)
    expect(modal.text()).toContain('失败')
    modal.unmount()
  })

  it('stops the remaining queue without submitting another voice request', async () => {
    const { modal, tts, run } = await setup([card('Lin'), card('Wu')])
    let finish!: (asset: CanvasAudioAsset) => void
    tts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const pending = run()
    await flushPromises()
    await modal.get('.cc-vo-footer-btns .is-danger').trigger('click')
    finish({ id: 'audio', duration_ms: 800 } as CanvasAudioAsset)
    expect(await pending).toEqual(['voice-Lin'])
    expect(modal.emitted('generated')).toHaveLength(1)
    modal.unmount()
  })

  it('uses the default for all shots when disabled or no cards were provided', async () => {
    for (const bundles of [[card('Lin'), card('Wu')], undefined]) {
      const { modal, run } = await setup(bundles)
      if (bundles) await modal.get('label.cc-vo-meta input').setValue(false)
      expect(await run()).toEqual(nodes.map(() => 'Cherry'))
      modal.unmount()
      vi.restoreAllMocks()
    }
  })
})
