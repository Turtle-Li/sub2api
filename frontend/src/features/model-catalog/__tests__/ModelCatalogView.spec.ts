import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import zhCatalog from '@/i18n/locales/zh/fork/modelCatalog'
import ModelCatalogContent from '../ModelCatalogContent.vue'
import type { PublicModelCatalog } from '../api'
import { estimateVideoTierCost } from '../vendors'

function makeSampleCatalog(): PublicModelCatalog {
  return {
    revision: 'rev-test',
    description: '',
    currency: 'CNY',
    usd_to_cny_rate: 7.2,
    chat: {
      models: [
        {
          id: 'gpt-5.4',
          label: 'GPT 5.4',
          vendor: 'openai',
          best_input_per_million: 1.5,
          best_output_per_million: 6.0,
          best_currency: 'CNY',
          min_rate_multiplier: 0.6,
          has_payg: true,
          has_subscription: true,
          official_pricing: {
            input_price: 2.5e-6,
            output_price: 10e-6,
            cache_write_price: null,
            cache_read_price: 0.25e-6,
          },
          official_currency: 'USD',
          channels: [
            {
              group_id: 1,
              group_name: '按量通道',
              platform: 'openai',
              subscription_type: 'standard',
              rate_multiplier: 0.6,
              display_currency: 'CNY',
              display_usd_rate: 1,
              long_context_pricing_enabled: true,
              effective_input_per_million: 1.5,
              effective_output_per_million: 6.0,
              pricing: {
                billing_mode: 'token',
                input_price: 2.5e-6,
                output_price: 10e-6,
                cache_read_price: 0.25e-6,
              },
            },
            {
              group_id: 2,
              group_name: '订阅通道',
              platform: 'openai',
              subscription_type: 'subscription',
              rate_multiplier: 1.0,
              display_currency: 'USD',
              display_usd_rate: 7.2,
              long_context_pricing_enabled: true,
              effective_input_per_million: 2.5,
              effective_output_per_million: 10.0,
              pricing: {
                billing_mode: 'token',
                input_price: 2.5e-6,
                output_price: 10e-6,
              },
            },
          ],
        },
        {
          id: 'claude-opus-4-6',
          label: 'Claude Opus 4 6',
          vendor: 'anthropic',
          best_input_per_million: 18,
          best_output_per_million: 90,
          best_currency: 'CNY',
          min_rate_multiplier: 0.8,
          has_payg: true,
          has_subscription: false,
          channels: [
            {
              group_id: 3,
              group_name: 'Claude 通道',
              platform: 'anthropic',
              subscription_type: 'standard',
              rate_multiplier: 0.8,
              display_currency: 'CNY',
              display_usd_rate: 7.2,
              long_context_pricing_enabled: true,
              effective_input_per_million: 18,
              effective_output_per_million: 90,
              pricing: {
                billing_mode: 'token',
                input_price: 5e-6,
                output_price: 25e-6,
              },
            },
          ],
        },
      ],
    },
    image: {
      models: [
        {
          id: 'gpt-image-2.6-flare',
          label: 'GPT Image 2.6 Flare',
          vendor: 'openai',
          recommended: true,
          tags: ['中文文字最强', '指令遵循强'],
          best_for: '海报、封面与商业改图',
          currency: 'CNY',
          min_price: 0.28,
          tiers: [
            { label: '1K', min: 0.28, max: 0.28 },
            { label: '2K', min: 0.42, max: 0.42 },
            { label: '4K', min: 0.68, max: 0.68 },
          ],
          max_reference_images: 4,
          aspect_ratios: ['1:1', '16:9', '9:16'],
        },
      ],
    },
    video: {
      models: [
        {
          id: 'seedance-2.5',
          label: 'Seedance 2.5',
          vendor: 'bytedance',
          recommended: true,
          tags: ['音画同步', '旗舰画质'],
          best_for: '旗舰剧情短片与音画同步',
          pricing_mode: 'per_second',
          currency: 'CNY',
          min_seconds: 5,
          max_seconds: 30,
          default_seconds: 5,
          supports_audio: true,
          supports_frames: true,
          max_reference_images: 3,
          tiers: [
            { label: '480p', price_per_second: 0.4 },
            { label: '1080p', price_per_second: 1.2 },
          ],
          example: { resolution: '480p', seconds: 5, amount: 2.0, currency: 'CNY' },
        },
        {
          id: 'kling-4.5-ref',
          label: '可灵 4.5 多图参考',
          vendor: 'kling',
          pricing_mode: 'base_plus_second',
          currency: 'CNY',
          min_seconds: 4,
          max_seconds: 45,
          default_seconds: 5,
          max_reference_images: 6,
          tiers: [
            { label: '1080p', base_seconds: 4, base_price: 2.4, step_price: 0.6 },
          ],
          example: { resolution: '1080p', seconds: 5, amount: 3.0, currency: 'CNY' },
        },
        {
          id: 'pulse',
          label: '数字人 · Pulse',
          vendor: 'digital_human',
          category: 'digital_human',
          recommended: true,
          tags: ['数字人', '默认推荐', '底片 / 单图', '多画幅', '多画幅', '表情自然', '其他'],
          best_for: '面部表情自然微动、底片/单图均可驱动',
          pricing_mode: 'per_second',
          currency: 'CNY',
          min_seconds: 5,
          max_seconds: 180,
          default_seconds: 10,
          supports_plate_video: true,
          supports_portrait_image: true,
          long_clip_threshold_seconds: 60,
          long_clip_surcharge_multiplier: 1.25,
          tiers: [
            { label: '标清方形 (480×480)', price_per_second: 0.18 },
            { label: '标清全画幅 / 高清方形', price_per_second: 0.22 },
            { label: '720p 高清全画幅', price_per_second: 0.36 },
          ],
          example: { resolution: '480p', seconds: 10, amount: 1.8, currency: 'CNY' },
        },
        ...['Aura', 'Echo'].map(name => ({
          id: name.toLowerCase(), label: '数字人 · ' + name, vendor: 'virtual',
          pricing_mode: 'per_second', currency: 'CNY', min_seconds: 5, max_seconds: 180, default_seconds: 10,
          tiers: [{ label: 'default', price_per_second: name === 'Echo' ? 0.12 : 0.15 }],
        })),
        ...['Nova', 'Aria'].map(name => ({
          id: name.toLowerCase(), label: '数字人 · ' + name, vendor: 'digital_human',
          category: 'digital_human' as const, pricing_mode: 'per_second' as const, currency: 'CNY',
          min_seconds: 5, max_seconds: 180, default_seconds: 10,
          supports_plate_video: name === 'Aria', supports_portrait_image: true,
          long_clip_threshold_seconds: 180, long_clip_surcharge_multiplier: 1,
          tiers: [{ label: '1080p', price_per_second: name === 'Nova' ? 0.48 : 0.68 }],
        })),
      ],
    },
    tts: {
      models: [
        {
          id: 'qwen-audio-3.1-tts-plus',
          label: '千问 Audio 3.1 TTS Plus',
          vendor: 'qwen',
          recommended: true,
          currency: 'CNY',
          price_per_10k_chars: 0.8,
          price_per_million_chars: 80,
          char_counting_rule: 'qwen_han2_no_ssml',
        },
      ],
      voice_clone: {
        enabled: true,
        price_per_voice: 9.9,
        currency: 'CNY',
        max_voices_per_user: 3,
        supported_models: ['千问 Audio 3.1 TTS Plus'],
      },
    },
    bgm: {
      models: [
        {
          id: 'suno-v6',
          label: 'Suno V6',
          vendor: 'suno',
          recommended: true,
          currency: 'CNY',
          price_per_track: 1.2,
          spare_pool_price: 0.6,
          spare_pool_discount_ratio: 0.5,
        },
      ],
      preset_count: 6,
    },
  }
}

async function mountCatalog(initialPath = '/model-plaza') {
  const pinia = createPinia()
  setActivePinia(pinia)
  const i18n = createI18n({
    legacy: false,
    locale: 'zh',
    messages: { zh: { modelCatalog: zhCatalog } },
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/model-plaza', component: { template: '<div />' } },
      { path: '/playground', component: { template: '<div />' } },
      { path: '/image-studio', component: { template: '<div />' } },
      { path: '/video-studio', component: { template: '<div />' } },
      { path: '/creative-canvas', component: { template: '<div />' } },
    ],
  })
  await router.push(initialPath)
  await router.isReady()

  const wrapper = mount(ModelCatalogContent, {
    props: {
      catalog: makeSampleCatalog(),
      loading: false,
      loadFailed: false,
    },
    global: {
      plugins: [pinia, i18n, router],
    },
  })
  await flushPromises()
  return { wrapper, router }
}

describe('ModelCatalogContent', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('renders 6 capability tabs including Digital Human and never shows aggregate bundle cards', async () => {
    const { wrapper } = await mountCatalog()
    expect(wrapper.find('[data-testid="catalog-tab-chat"]').text()).toContain('对话与编程')
    expect(wrapper.find('[data-testid="catalog-tab-image"]').text()).toContain('AI 生图')
    expect(wrapper.find('[data-testid="catalog-tab-video"]').text()).toContain('AI 生视频')
    expect(wrapper.find('[data-testid="catalog-tab-digital_human"]').text()).toContain('数字人')
    expect(wrapper.find('[data-testid="catalog-tab-tts"]').text()).toContain('语音合成与克隆')
    expect(wrapper.find('[data-testid="catalog-tab-bgm"]').text()).toContain('AI 配乐')

    expect(wrapper.findAll('[data-testid="catalog-chat-card"]')).toHaveLength(2)
    expect(wrapper.text()).not.toContain('聚合分组')
  })

  it('filters chat models by vendor and switches to pricing table', async () => {
    const { wrapper } = await mountCatalog()
    await wrapper.find('[data-testid="catalog-vendor-anthropic"]').trigger('click')
    expect(wrapper.findAll('[data-testid="catalog-chat-card"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('claude-opus-4-6')

    await wrapper.find('[data-testid="catalog-view-table"]').trigger('click')
    expect(wrapper.find('[data-testid="catalog-chat-table"]').exists()).toBe(true)
  })

  it('shows image 1K/2K/4K effective prices in dedicated Image tab', async () => {
    const { wrapper } = await mountCatalog('/model-plaza?tab=image')
    expect(wrapper.findAll('[data-testid="catalog-image-card"]')).toHaveLength(1)
    const text = wrapper.text()
    expect(text).toContain('GPT Image 2.6 Flare')
    expect(text).toContain('¥0.28')
    expect(text).toContain('¥0.42')
    expect(text).toContain('¥0.68')
  })

  it('updates live video cost estimate when switching resolution and duration', async () => {
    const { wrapper } = await mountCatalog('/model-plaza?tab=video')
    const estimator = wrapper.find('[data-testid="video-estimator-seedance-2.5"]')
    expect(wrapper.find('[data-testid="video-estimated-cost-seedance-2.5"]').text()).toContain('¥2.00')

    // Click 1080p button and 10s button -> 1.2 * 10 = 12.00
    const buttons = estimator.findAll('button')
    const btn1080 = buttons.find((b) => b.text().trim().toLowerCase() === '1080p')
    const btn10s = buttons.find((b) => b.text().trim() === '10s')
    expect(btn1080).toBeTruthy()
    expect(btn10s).toBeTruthy()
    await btn1080!.trigger('click')
    await btn10s!.trigger('click')
    expect(wrapper.find('[data-testid="video-estimated-cost-seedance-2.5"]').text()).toContain('¥12.00')

    // Verify base_plus_second model renders base + step pricing formula
    expect(wrapper.text()).toContain('可灵 4.5 多图参考')
    expect(wrapper.find('[data-testid="video-estimated-cost-kling-4.5-ref"]').text()).toContain('¥3.00')

    // Verify hybrid ramp estimator takes min(perSec*s, base+(s-min)*step) with no flat cap
    const hybridTier = { label: '1080p', price_per_second: 0.81, base_seconds: 5, base_price: 8.3, step_price: 0.09 }
    expect(estimateVideoTierCost('per_second', hybridTier, 5)).toBe(4.05)
    expect(estimateVideoTierCost('per_second', hybridTier, 10)).toBe(8.1)
    expect(estimateVideoTierCost('per_second', hybridTier, 20)).toBe(9.65)
    expect(estimateVideoTierCost('per_second', hybridTier, 45)).toBe(11.9)
  })

  it('renders TTS per-10k pricing, voice clone banner, and BGM track + spare-pool pricing', async () => {
    const { wrapper } = await mountCatalog('/model-plaza?tab=tts')
    expect(wrapper.find('[data-testid="catalog-voice-clone-banner"]').text()).toContain('¥9.90')
    expect(wrapper.find('[data-testid="catalog-tts-card"]').text()).toContain('¥0.80')
    expect(wrapper.text()).toContain('汉字计 2 字符')

    await wrapper.find('[data-testid="catalog-tab-bgm"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="catalog-bgm-card"]').text()).toContain('¥1.20')
    expect(wrapper.find('[data-testid="catalog-bgm-card"]').text()).toContain('¥0.60')
    expect(wrapper.find('[data-testid="catalog-bgm-preset-banner"]').text()).toContain('6')
  })

  it('separates Digital Human models into their own tab with 1.25x long-clip estimation and studio CTA', async () => {
    const { wrapper } = await mountCatalog('/model-plaza?tab=video')
    expect(wrapper.findAll('[data-testid="catalog-video-card"]')).toHaveLength(2)
    expect(wrapper.text()).not.toContain('pulse')

    await wrapper.find('[data-testid="catalog-tab-digital_human"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="catalog-digital-human-section"]').exists()).toBe(true)
    const cards = wrapper.findAll('[data-testid="catalog-video-card"]')
    const ids = () => wrapper.findAll('[data-testid="catalog-video-card"]').map(card => card.get('p.font-mono').text())
    expect(ids()).toEqual(['echo', 'pulse', 'aura', 'nova', 'aria'])
    const description = cards[1].get('p[title="面部表情自然微动、底片/单图均可驱动"]')
    expect(description.text()).toBe(description.attributes('title'))
    expect(description.classes()).not.toContain('line-clamp-2')
    expect(cards[1].get('.mt-auto').findAll('span').map(tag => tag.text())).toEqual(['底片 / 单图', '多画幅', '表情自然'])
    for (const card of cards) expect(card.get('[class~="space-y-1.5"]').classes()).toContain('md:min-h-[108px]')
    expect(cards[0].get('[data-testid="video-estimator-echo"]').text()).toContain('Standard')
    expect(wrapper.text()).toContain('5–180s 原生单段直出，超 60s 不加价')
    for (const [id, cost] of [['nova', '¥57.60'], ['aria', '¥81.60']]) {
      const estimator = wrapper.get('[data-testid="video-estimator-' + id + '"]')
      await estimator.findAll('button').find(btn => btn.text().trim() === '120s')!.trigger('click')
      expect(wrapper.get('[data-testid="video-estimated-cost-' + id + '"]').text()).toContain(cost)
      expect(estimator.text()).not.toContain('长口播系数')
    }
    expect(wrapper.text()).toContain('数字人 · Pulse')
    expect(cards[0].text()).toContain('仅视频底片')
    expect(cards[3].text()).toContain('仅单张人像')
    expect(cards[4].text()).toContain('人像 / 动画视频')
    expect(wrapper.find('[data-testid="catalog-open-digital-human-studio"]').exists()).toBe(true)

    // 10s @ 0.18 = ¥1.80; clicking 120s applies 1.25x long-clip surcharge -> 0.18 * (60 + 60 * 1.25) = ¥24.30
    expect(wrapper.find('[data-testid="video-estimated-cost-pulse"]').text()).toContain('¥1.80')
    const dhEstimator = wrapper.find('[data-testid="video-estimator-pulse"]')
    const tierB = dhEstimator.get('button[title="标清全画幅 / 高清方形"]')
    expect(tierB.text()).toBe('B')
    await tierB.trigger('click')
    expect(dhEstimator.text()).toContain('¥2.20')
    await dhEstimator.get('button[title="标清方形 (480×480)"]').trigger('click')
    const btn120s = dhEstimator.findAll('button').find((b) => b.text().trim() === '120s')
    expect(btn120s).toBeTruthy()
    await btn120s!.trigger('click')
    expect(wrapper.find('[data-testid="video-estimated-cost-pulse"]').text()).toContain('¥24.30')
    expect(wrapper.text()).toContain('含 1.25x 长口播系数')
    await wrapper.get('[data-testid="catalog-sort-toggle"]').trigger('click')
    expect(ids()).toEqual(['echo', 'aura', 'pulse', 'nova', 'aria'])
  })

  it('offers cross-tab search jump when query matches models in another capability tab', async () => {
    const { wrapper } = await mountCatalog('/model-plaza?tab=chat')
    await wrapper.find('[data-testid="catalog-search-input"]').setValue('suno')
    await flushPromises()
    expect(wrapper.find('[data-testid="catalog-empty-state"]').exists()).toBe(true)
    const jumpBtn = wrapper.find('[data-testid="cross-tab-hit-bgm"]')
    expect(jumpBtn.exists()).toBe(true)

    await jumpBtn.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="catalog-bgm-card"]')).toHaveLength(1)
  })

  it('shows lightweight AI Lab deep-link test CTA on chat cards and table rows only when playground is enabled', async () => {
    const { wrapper } = await mountCatalog('/model-plaza?tab=chat')
    // Default (playground_enabled unset/false): CTA stays hidden
    expect(wrapper.find('[data-testid="catalog-chat-try-btn"]').exists()).toBe(false)

    // Enable playground feature flag dynamically
    const appStore = useAppStore()
    appStore.cachedPublicSettings = {
      ...(appStore.cachedPublicSettings ?? {}),
      playground_enabled: true,
    } as typeof appStore.cachedPublicSettings
    await flushPromises()

    const cardTryBtns = wrapper.findAll('[data-testid="catalog-chat-try-btn"]')
    expect(cardTryBtns).toHaveLength(2)
    expect(cardTryBtns[0].attributes('href')).toBe('/playground?groupId=1&model=gpt-5.4')

    // Switch to table view and verify table row CTA
    await wrapper.find('[data-testid="catalog-view-table"]').trigger('click')
    await flushPromises()
    const tableTryBtns = wrapper.findAll('[data-testid="catalog-chat-table-try-btn"]')
    expect(tableTryBtns).toHaveLength(2)
    expect(tableTryBtns[0].attributes('href')).toBe('/playground?groupId=1&model=gpt-5.4')
  })
})
