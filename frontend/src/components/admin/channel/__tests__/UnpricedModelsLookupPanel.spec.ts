import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import channelsAPI from '@/api/admin/channels'
import settingsAPI from '@/api/admin/settings'
import UnpricedModelsLookupPanel from '../UnpricedModelsLookupPanel.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key }),
}))

vi.mock('@/stores', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }),
}))

vi.mock('@/api/admin/channels', () => ({
  default: {
    lookupModelPricing: vi.fn(),
  },
}))

vi.mock('@/api/admin/settings', () => ({
  default: {
    upsertCustomModelPricingDefaults: vi.fn(),
  },
}))

const lookupModelPricing = vi.mocked(channelsAPI.lookupModelPricing)
const upsertCustomModelPricingDefaults = vi.mocked(settingsAPI.upsertCustomModelPricingDefaults)

describe('UnpricedModelsLookupPanel', () => {
  beforeEach(() => {
    lookupModelPricing.mockReset()
    upsertCustomModelPricingDefaults.mockReset()
  })

  it('looks up unpriced models, saves to global defaults when checked, and emits channel entries', async () => {
    lookupModelPricing.mockResolvedValue({
      results: [
        {
          model: 'gpt-6.9-nova',
          found: true,
          source: 'models_dev',
          currency: 'USD',
          input_price: 3e-6,
          output_price: 15e-6,
          cache_read_price: 0.3e-6,
          source_url: 'https://openai.com/api/pricing/',
          confidence: 'high',
        },
        {
          model: 'unknown-mystery-model',
          found: false,
          notes: 'Not found',
        },
      ],
    })
    upsertCustomModelPricingDefaults.mockResolvedValue({ items: [] })

    const wrapper = mount(UnpricedModelsLookupPanel, {
      props: {
        models: ['gpt-6.9-nova', 'unknown-mystery-model'],
        platform: 'openai',
      },
    })

    await wrapper.get('[data-testid="unpriced-models-lookup-btn"]').trigger('click')
    await flushPromises()

    expect(lookupModelPricing).toHaveBeenCalledWith({
      models: ['gpt-6.9-nova', 'unknown-mystery-model'],
      platform: 'openai',
      currency: 'USD',
      skip_local: false,
    })

    await wrapper.get('[data-testid="unpriced-models-apply-btn"]').trigger('click')
    await flushPromises()

    expect(upsertCustomModelPricingDefaults).toHaveBeenCalledTimes(1)
    expect(upsertCustomModelPricingDefaults).toHaveBeenCalledWith([
      expect.objectContaining({
        model: 'gpt-6.9-nova',
        platform: 'openai',
        currency: 'USD',
        input_price: 3e-6,
        output_price: 15e-6,
        cache_read_price: 0.3e-6,
      }),
    ])

    const emitted = wrapper.emitted('apply')
    expect(emitted).toBeTruthy()
    expect(emitted?.[0]?.[0]).toMatchObject({
      savedToGlobal: true,
      entries: [
        expect.objectContaining({
          models: ['gpt-6.9-nova'],
          currency: 'USD',
          input_price: 3,
          output_price: 15,
          cache_read_price: 0.3,
        }),
      ],
    })
  })
})
