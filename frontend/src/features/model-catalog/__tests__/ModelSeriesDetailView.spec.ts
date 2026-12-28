import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ModelSeriesDetailView from '../ModelSeriesDetailView.vue'
import type { PublicModelCatalog } from '../api'

const mockGetPublicModelCatalog = vi.fn<() => Promise<PublicModelCatalog>>()

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    getPublicModelCatalog: () => mockGetPublicModelCatalog(),
  }
})

const sampleCatalog: PublicModelCatalog = {
  revision: 'rev-series',
  currency: 'CNY',
  usd_to_cny_rate: 7,
  chat: {
    models: [
      {
        id: 'gpt-6.3-astra',
        label: 'GPT-6.3 Astra',
        vendor: 'openai',
        best_input_per_million: 2.4,
        best_output_per_million: 12,
        best_currency: 'CNY',
        min_rate_multiplier: 0.3,
        has_payg: true,
        has_subscription: false,
        channels: [],
      },
      {
        id: 'gpt-6-luna',
        label: 'GPT-6 Luna',
        vendor: 'openai',
        best_input_per_million: 0.075,
        best_output_per_million: 0.375,
        best_currency: 'CNY',
        min_rate_multiplier: 0.3,
        has_payg: true,
        has_subscription: false,
        channels: [],
      },
    ],
  },
  image: { models: [] },
  video: {
    models: [
      {
        id: 'seedance-2.6',
        label: 'Seedance 2.6',
        vendor: 'bytedance',
        pricing_mode: 'per_second',
        currency: 'CNY',
        min_seconds: 5,
        max_seconds: 30,
        default_seconds: 5,
        supports_frames: true,
        tiers: [
          { label: '720p', price_per_second: 0.29 },
          { label: '1080p', price_per_second: 0.54 },
          { label: '4k', price_per_second: 0.72 },
        ],
      },
      {
        id: 'seedance-2.6-flash',
        label: 'Seedance 2.6 Flash',
        vendor: 'bytedance',
        pricing_mode: 'per_second',
        currency: 'CNY',
        min_seconds: 5,
        max_seconds: 30,
        default_seconds: 5,
        supports_frames: true,
        tiers: [
          { label: '480p', price_per_second: 0.18 },
          { label: '720p', price_per_second: 0.29 },
        ],
      },
    ],
  },
  tts: { models: [] },
  bgm: { models: [], preset_count: 6 },
}

async function mountSeriesRoute(path: string) {
  setActivePinia(createPinia())
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/home', component: { template: '<div />' } },
      { path: '/login', component: { template: '<div />' } },
      { path: '/model-plaza', component: { template: '<div />' } },
      { path: '/model-plaza/series/:slug', component: ModelSeriesDetailView },
    ],
  })
  await router.push(path)
  await router.isReady()

  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: {}, en: {} } })
  const wrapper = mount(ModelSeriesDetailView, {
    global: {
      plugins: [router, i18n],
      stubs: {
        LocaleSwitcher: { template: '<div />' },
        Icon: { template: '<span />' },
      },
    },
  })
  await flushPromises()
  return wrapper
}

describe('ModelSeriesDetailView', () => {
  beforeEach(() => {
    mockGetPublicModelCatalog.mockResolvedValue(sampleCatalog)
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: true } as MediaQueryList)
  })

  it('displays per-resolution video pricing tiers and recalculates clip estimates when switching duration and variant', async () => {
    const wrapper = await mountSeriesRoute('/model-plaza/series/seedance-2-6')

    expect(wrapper.text()).toContain('Seedance 2.6 系列')
    expect(wrapper.get('[data-testid="series-res-tier-720p"]').text()).toContain('¥1.45')
    expect(wrapper.get('[data-testid="series-res-tier-4k"]').text()).toContain('¥3.60')

    await wrapper.get('[data-testid="series-duration-10"]').trigger('click')
    expect(wrapper.get('[data-testid="series-res-tier-1080p"]').text()).toContain('¥5.40')

    await wrapper.get('[data-testid="series-variant-seedance-2.6-flash"]').trigger('click')
    expect(wrapper.get('[data-testid="series-res-tier-480p"]').text()).toContain('¥1.80')
    expect(wrapper.text()).toContain('"model": "seedance-2.6-flash"')
  })

  it('pre-selects deep-linked model variant via query parameter on chat series detail page', async () => {
    const wrapper = await mountSeriesRoute('/model-plaza/series/openai-gpt?model=gpt-6-luna')

    expect(wrapper.text()).toContain('OpenAI GPT 全系列')
    expect(wrapper.text()).toContain('gpt-6.3-astra')
    expect(wrapper.text()).toContain('"model": "gpt-6-luna"')
  })
})
