import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import CameraPresetPicker from '@/features/video-studio/CameraPresetPicker.vue'
import AudioMusicPanel from '@/features/audio-studio/AudioMusicPanel.vue'
import { audioStudioApi, type AudioStudioCatalog } from '@/features/creative-canvas/audioApi'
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

  it('automatically delivers dual takes for vocal songs and custom BGM while keeping pure preset BGM on standard single-take pool', async () => {
    const quoteSpy = vi.spyOn(audioStudioApi, 'quoteBGM').mockResolvedValue({
      model: 'suno-v6',
      provider: 'kie_suno',
      mode: 'custom_dual',
      spare_pool_hit: false,
      takes_count: 2,
      estimated_cost: 0.73,
      pool_miss_cost: 0.73,
      currency: 'CNY',
      user_balance: 100,
      can_fund: true,
      funding_source: 'permanent_balance_only',
      bonus_balance_allowed: false,
      dry_run: true,
    })

    const catalog: AudioStudioCatalog = {
      tts_enabled: true,
      bgm_enabled: true,
      vocal_song_enabled: true,
      models: [],
      system_voices: [],
      custom_voices: [],
      preset_bgm_tracks: [],
      bgm_models: [{ id: 'suno-v6', name: 'Suno V6', provider: 'kie_suno', price_per_request: 0.73, currency: 'CNY', supports_speed: false, supports_custom_voice: false }],
      bgm_preset_tags: [
        {
          id: 'ecommerce-promo',
          label: '电商宣传',
          category: 'commercial',
          description: '明亮紧凑',
          mood: 'bright-brand',
          style_hint: 'upbeat pop',
          default_prompt: '明亮开场',
          anti_japanese_guard: false,
          spare_pool_available: true,
        },
      ],
      user_balance: 100,
      max_text_runes: 1200,
      max_upload_bytes: 20 * 1024 * 1024,
    }

    const wrapper = mount(AudioMusicPanel, {
      props: { catalog, initialSubMode: 'song' },
    })

    // Vocal song mode explicitly delivers 2 takes with no manual switch
    expect(wrapper.text()).toContain('A/B 双版交付')
    expect(wrapper.find('.as-delivery-toggle').exists()).toBe(false)

    // Switch to instrumental BGM with official scene tag -> explicitly delivers 1 take, no manual dual button
    const bgmTab = wrapper.findAll('button[role="tab"]').find(b => b.text().includes('纯音乐 BGM'))
    await bgmTab!.trigger('click')
    await nextTick()
    expect(wrapper.text()).toContain('标准场景单曲')
    expect(wrapper.find('.as-delivery-toggle').exists()).toBe(false)

    // Deselect scene tag + enter unmatched custom description -> explicitly switches to 2 takes
    const tagTile = wrapper.find('button.as-mood-tile')
    await tagTile.trigger('click')
    const promptArea = wrapper.find('textarea.as-canvas-textarea')
    await promptArea.setValue('奇异节拍实验模块合成器')
    await nextTick()
    expect(wrapper.text()).toContain('A/B 双版交付')
    expect(wrapper.find('.as-delivery-toggle').exists()).toBe(false)

    quoteSpy.mockRestore()
  })
})
