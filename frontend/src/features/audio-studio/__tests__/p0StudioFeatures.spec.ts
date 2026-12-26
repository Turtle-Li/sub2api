import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import CameraPresetPicker from '@/features/video-studio/CameraPresetPicker.vue'
import {
  normalizeSummaryModels,
  resolveCustomVoiceId,
  resolveCustomVoiceName,
} from '@/features/audio-studio/voiceApi'

describe('P0 Creative Studio frontend helpers & CameraPresetPicker', () => {
  it('inserts, replaces without duplicating, and toggles off camera movement clauses', async () => {
    const wrapper = mount(CameraPresetPicker, {
      props: { prompt: '清晨薄雾中的海边咖啡馆' },
    })

    const pushIn = wrapper.findAll('button.vs-cam-card').find(b => b.text().includes('缓慢推进'))
    expect(pushIn).toBeTruthy()
    await pushIn!.trigger('click')
    const emitted1 = wrapper.emitted('updatePrompt')?.[0]?.[0] as string
    expect(emitted1).toContain('清晨薄雾中的海边咖啡馆')
    expect(emitted1).toContain('镜头缓慢平滑推进至主体特写')

    await wrapper.setProps({ prompt: emitted1 })
    const orbit = wrapper.findAll('button.vs-cam-card').find(b => b.text().includes('环绕主体'))
    await orbit!.trigger('click')
    const emitted2 = wrapper.emitted('updatePrompt')?.[1]?.[0] as string
    expect(emitted2).not.toContain('镜头缓慢平滑推进至主体特写')
    expect(emitted2).toContain('镜头围绕主体 180 度弧形环绕运镜')

    await wrapper.setProps({ prompt: emitted2 })
    await orbit!.trigger('click')
    const emitted3 = wrapper.emitted('updatePrompt')?.[2]?.[0] as string
    expect(emitted3).toBe('清晨薄雾中的海边咖啡馆')
  })

  it('normalizes voice summary models and resolves custom voice identifiers cleanly', () => {
    const models = normalizeSummaryModels({
      default_model: 'cosyvoice-v3-flash',
      enrollment_price: 2.5,
      currency: 'CNY',
      models: ['cosyvoice-v3-flash', { id: 'cosyvoice-v3-plus', name: 'CosyVoice V3 Plus' }],
    })
    expect(models).toHaveLength(2)
    expect(models[0]).toMatchObject({ id: 'cosyvoice-v3-flash', enrollment_price: 2.5, currency: 'CNY' })
    expect(models[1]).toMatchObject({ id: 'cosyvoice-v3-plus', name: 'CosyVoice V3 Plus', enrollment_price: 2.5 })

    expect(resolveCustomVoiceId({ public_id: 'cv_123', voice_id: 'old' })).toBe('cv_123')
    expect(resolveCustomVoiceName({ preferred_name: '主讲人', public_id: 'cv_123' })).toBe('主讲人')
  })
})
