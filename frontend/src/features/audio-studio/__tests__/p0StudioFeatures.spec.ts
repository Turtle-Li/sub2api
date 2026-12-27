import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import CameraPresetPicker from '@/features/video-studio/CameraPresetPicker.vue'
import AudioMusicPanel from '@/features/audio-studio/AudioMusicPanel.vue'
import {
  formatLyricsForDisplay,
  normalizeLyricsForSuno,
  parseTextToLyricBlocks,
  serializeBlocksToChineseText,
} from '@/features/audio-studio/lyricsStructure'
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

  it('avoids flashing channel-disabled warning during initial catalog load, omits redundant dual-take banner, supports Liquid Glass model picker with Suno V6.1, and uses Chinese lyric blocks', async () => {
    const quoteSpy = vi.spyOn(audioStudioApi, 'quoteBGM').mockResolvedValue({
      model: 'suno-v6.1',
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
    const submitSpy = vi.spyOn(audioStudioApi, 'submitBGM').mockResolvedValue({
      id: '00000000-0000-4000-8000-000000000001',
      kind: 'bgm',
      source: 'ai_bgm_generated',
      title: '测试歌曲',
      mime_type: 'audio/mpeg',
      duration_ms: 0,
      byte_size: 0,
      status: 'processing',
      model: 'suno-v6.1',
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    })

    const catalog: AudioStudioCatalog = {
      tts_enabled: true,
      bgm_enabled: true,
      vocal_song_enabled: true,
      models: [],
      system_voices: [],
      custom_voices: [],
      preset_bgm_tracks: [],
      bgm_models: [
        {
          id: 'suno-v6.1',
          name: 'Suno V6.1',
          label: 'Suno V6.1',
          recommended: true,
          tags: ['最新旗舰', '人声清晰'],
          best_for: '最新旗舰版，人声质感全面提升',
          provider: 'kie_suno',
          price_per_request: 0.73,
          currency: 'CNY',
          supports_speed: false,
          supports_custom_voice: false,
        },
        {
          id: 'suno-v6',
          name: 'Suno V6',
          label: 'Suno V6',
          recommended: true,
          tags: ['高质量'],
          best_for: '高质量主题配乐',
          provider: 'kie_suno',
          price_per_request: 0.73,
          currency: 'CNY',
          supports_speed: false,
          supports_custom_voice: false,
        },
      ],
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

    // 1) While catalog is loading, show skeleton instead of Suno disabled alert
    const wrapper = mount(AudioMusicPanel, {
      props: { catalog: null, catalogLoading: true, initialSubMode: 'song' },
      attachTo: document.body,
    })
    expect(wrapper.find('.as-panel-skeleton').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('当前账号暂未开启 AI 音乐与写歌渠道')

    // 2) After catalog resolves, redundant A/B delivery strip & English [Verse]/[Chorus] buttons are absent
    await wrapper.setProps({ catalog, catalogLoading: false })
    await nextTick()
    expect(wrapper.find('.as-panel-skeleton').exists()).toBe(false)
    expect(wrapper.find('.as-delivery-strip').exists()).toBe(false)
    expect(wrapper.find('.as-delivery-toggle').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('A/B 双版交付')
    expect(wrapper.text()).not.toContain('一次 2 首')
    expect(wrapper.text()).not.toContain('[Verse]')
    expect(wrapper.text()).not.toContain('[Chorus]')
    expect(wrapper.text()).toContain('分段写词')
    expect(wrapper.text()).toContain('主歌')
    expect(wrapper.text()).toContain('副歌')

    // 3) Custom Liquid Glass model picker shows Suno V6.1 and switches cleanly
    const trigger = wrapper.find('button.mp-trigger')
    expect(trigger.exists()).toBe(true)
    expect(trigger.text()).toContain('Suno V6.1')
    expect(trigger.text()).toContain('最新旗舰')
    await trigger.trigger('click')
    await nextTick()
    const options = Array.from(document.body.querySelectorAll<HTMLElement>('.as-model-dropdown [role="option"]'))
    expect(options).toHaveLength(2)
    expect(options[0]!.textContent).toContain('Suno V6.1')
    expect(options[1]!.textContent).toContain('Suno V6')
    options[0]!.click()
    await nextTick()

    // 4) Fill Chinese section blocks and submit -> backend receives standard Suno tags & suno-v6.1
    const blockInputs = wrapper.findAll('textarea.as-lyric-block-input')
    expect(blockInputs.length).toBeGreaterThanOrEqual(2)
    await blockInputs[0]!.setValue('晚风吹过城市街道')
    await blockInputs[1]!.setValue('星光照亮你我梦想')
    await nextTick()

    await wrapper.find('button.as-cta-btn').trigger('click')
    await nextTick()
    expect(submitSpy).toHaveBeenCalledTimes(1)
    const sent = submitSpy.mock.calls[0]![0]
    expect(sent.model).toBe('suno-v6.1')
    expect(sent.mode).toBe('custom_dual')
    expect(sent.instrumental).toBe(false)
    expect(sent.lyrics).toBe('[Verse]\n晚风吹过城市街道\n\n[Chorus]\n星光照亮你我梦想')

    wrapper.unmount()
    quoteSpy.mockRestore()
    submitSpy.mockRestore()
  })

  it('converts Chinese and English lyric section markers losslessly in both directions', () => {
    const chineseText = '[主歌]\n微风拂面\n\n[导歌]\n心跳加速\n\n[副歌]\n奔向远方\n\n[尾声]\n余音袅袅'
    const forSuno = normalizeLyricsForSuno(chineseText)
    expect(forSuno).toBe('[Verse]\n微风拂面\n\n[Pre-Chorus]\n心跳加速\n\n[Chorus]\n奔向远方\n\n[Outro]\n余音袅袅')

    const blocks = parseTextToLyricBlocks(forSuno)
    expect(blocks.map(b => b.type)).toEqual(['verse', 'pre_chorus', 'chorus', 'outro'])
    expect(serializeBlocksToChineseText(blocks)).toBe(chineseText)
    expect(formatLyricsForDisplay('[Verse 1]\n微风\n\n[Chorus]\n远方')).toBe('【主歌 1】\n微风\n\n【副歌】\n远方')
  })
})
