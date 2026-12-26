import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import PlazaMediaSection from '../PlazaMediaSection.vue'
import PlazaMediaPriceCell from '../PlazaMediaPriceCell.vue'
import PlazaBundleCard from '../PlazaBundleCard.vue'
import type { MediaPlazaCatalog } from '@/api/modelPlazaMedia'
import zhLocale from '@/i18n/locales/zh/fork/modelPlazaMedia'
import enLocale from '@/i18n/locales/en/fork/modelPlazaMedia'

const getModelPlazaMediaMock = vi.fn()

vi.mock('@/api/modelPlazaMedia', () => ({
  getModelPlazaMedia: () => getModelPlazaMediaMock(),
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => {
        if (!params) return key
        return `${key}:${JSON.stringify(params)}`
      },
    }),
  }
})

function sampleCatalog(): MediaPlazaCatalog {
  return {
    revision: 'rev-1',
    groups: [
      {
        id: 45,
        name: 'Image Wallet',
        description: 'Image generation group',
        kind: 'image',
        is_exclusive: true,
        via_bundle_only: true,
        rate: { group: 1.5, user: null, media_independent: 0.8, effective: 0.8 },
        models: [
          {
            id: 'gpt-image-2',
            label: 'GPT Image 2',
            provider: 'openai',
            pricing: {
              mode: 'per_image',
              currency: 'CNY',
              tiers: [{ label: '1K', min: 0.25, max: 0.375 }],
            },
            example: { size: '1K', count: 1, amount: 0.2, amount_max: 0.3, currency: 'CNY' },
            limits: { image_sizes: ['1K'], max_reference_images: 4 },
            official: [
              {
                tier: '1K',
                amount: 0.3,
                currency: 'CNY',
                unit: 'image',
                source_name: 'OpenAI',
                source_url: 'https://openai.com/pricing',
                verified_on: '2026-12-01',
              },
            ],
          },
        ],
      },
      {
        id: 50,
        name: 'Unified Video',
        description: 'Video models',
        kind: 'video',
        is_exclusive: false,
        via_bundle_only: false,
        rate: { group: 1.0, user: 0.9, media_independent: null, effective: 0.9 },
        models: [
          {
            id: 'seedance-2.5',
            label: 'Seedance 2.5',
            provider: 'cc',
            pricing: {
              mode: 'per_second',
              currency: 'CNY',
              tiers: [{ label: '480p', price_per_second: 0.36 }],
            },
            example: { resolution: '480p', seconds: 5, amount: 1.62, currency: 'CNY' },
            limits: { min_seconds: 4, max_seconds: 15, resolutions: ['480p'] },
          },
          {
            id: 'seedance-2.0',
            label: 'Seedance 2.0',
            provider: 'cc',
            pricing: {
              mode: 'base_plus_second',
              currency: 'CNY',
              tiers: [{ label: '720p', base_seconds: 4, base_price: 3.2, step_price: 0.8 }],
            },
            example: { resolution: '720p', seconds: 5, amount: 3.6, currency: 'CNY' },
            limits: { min_seconds: 4, max_seconds: 15, resolutions: ['720p'] },
          },
          {
            id: 'muse-video',
            label: 'Muse',
            provider: 'muse',
            pricing: {
              mode: 'per_video',
              currency: 'CNY',
              tiers: [{ label: 'default', price_per_video: 1.5 }],
            },
            example: { resolution: 'default', seconds: 5, amount: 1.35, currency: 'CNY' },
          },
        ],
      },
      {
        id: 51,
        name: 'Audio Wallet',
        description: 'TTS models',
        kind: 'tts',
        is_exclusive: false,
        via_bundle_only: false,
        rate: { group: 1.0, user: null, media_independent: null, effective: 1.0 },
        models: [
          {
            id: 'qwen3-tts-flash',
            label: 'qwen3-tts-flash',
            provider: 'openai',
            pricing: {
              mode: 'per_million_chars',
              currency: 'CNY',
              price_per_million_chars: 150,
              display_per_10k_chars: 1.5,
            },
            example: { chars: 10000, amount: 1.5, currency: 'CNY' },
            limits: { char_counting_rule: 'qwen_han2_no_ssml' },
          },
        ],
      },
    ],
    bundles: [
      {
        id: 52,
        name: 'Video Suite',
        description: 'All-in-one suite',
        tier: 'scenario_l2',
        is_exclusive: true,
        revision: 7,
        billing: 'leaf',
        slots: [
          {
            capability: 'video',
            endpoint: 'videos',
            match: 'any',
            leaf_group_id: 50,
            leaf_group_name: 'Unified Video',
            leaf_kind: 'video',
            model_count: 3,
            model_preview: ['seedance-2.5', 'seedance-2.0'],
          },
          {
            capability: 'chat',
            endpoint: 'responses',
            match: 'any',
            leaf_group_id: 10,
            leaf_group_name: 'Chat Main',
            leaf_kind: 'chat',
            model_count: 2,
            model_preview: ['gpt-5'],
          },
        ],
      },
    ],
  }
}

describe('PlazaMediaSection', () => {
  beforeEach(() => {
    getModelPlazaMediaMock.mockReset()
  })

  it('renders all 5 pricing modes, bundle leaf-billing card, and omits monitor status badges', async () => {
    getModelPlazaMediaMock.mockResolvedValue(sampleCatalog())

    const wrapper = mount(PlazaMediaSection, {
      props: { search: '', chatGroups: [{ id: 10 }] },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="plaza-media-section"]').exists()).toBe(true)

    const cells = wrapper.findAllComponents(PlazaMediaPriceCell)
    const renderedModes = cells.map((c) => c.attributes('data-pricing-mode'))
    expect(renderedModes).toEqual([
      'per_image',
      'per_second',
      'base_plus_second',
      'per_video',
      'per_million_chars',
    ])

    // Verify per_image range, base_plus_second formula, and per_million_chars display.
    expect(wrapper.text()).toContain('¥0.25–¥0.375')
    expect(wrapper.text()).toContain('¥3.2 + ¥0.8')
    expect(wrapper.text()).toContain('¥1.5')
    expect(wrapper.find('[data-testid="via-bundle-only-badge"]').exists()).toBe(true)

    // Bundle card shows fixed leaf-billing badge and never renders monitor availability badges.
    const bundleCard = wrapper.findComponent(PlazaBundleCard)
    expect(bundleCard.exists()).toBe(true)
    expect(bundleCard.find('[data-testid="bundle-leaf-billing-badge"]').text()).toBe(
      'modelPlazaMedia.badges.leafBilling'
    )
    expect(wrapper.findAll('[data-testid="plaza-group-status"]')).toHaveLength(0)

    // Clicking chat leaf slot emits select-group with leaf group ID.
    await bundleCard.find('[data-testid="bundle-slot-jump-10"]').trigger('click')
    expect(wrapper.emitted('select-group')).toEqual([[10]])
  })

  it('silently hides when the media projection endpoint returns 404 or fails', async () => {
    getModelPlazaMediaMock.mockRejectedValue(new Error('404 Not Found'))

    const wrapper = mount(PlazaMediaSection, { props: { search: '' } })
    await flushPromises()

    expect(wrapper.find('[data-testid="plaza-media-section"]').exists()).toBe(false)
  })

  it('filters media groups by capability chip and search query', async () => {
    getModelPlazaMediaMock.mockResolvedValue(sampleCatalog())

    const wrapper = mount(PlazaMediaSection, { props: { search: '' } })
    await flushPromises()

    await wrapper.find('[data-testid="media-filter-video"]').trigger('click')
    expect(wrapper.find('[data-testid="plaza-media-group-50"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="plaza-media-group-45"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="plaza-media-group-51"]').exists()).toBe(false)

    await wrapper.find('[data-testid="media-filter-all"]').trigger('click')
    await wrapper.setProps({ search: 'qwen3-tts' })
    expect(wrapper.find('[data-testid="plaza-media-group-51"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="plaza-media-group-50"]').exists()).toBe(false)
  })

  it('resets active capability filter when jumping to a hidden media leaf and preserves 8-decimal prices (L5)', async () => {
    const cat = sampleCatalog()
    const firstPricing = cat.groups[1].models[0].pricing
    if (firstPricing && firstPricing.mode === 'per_second') {
      firstPricing.tiers = [{ label: '480p', price_per_second: 0.00012345 }]
    }
    getModelPlazaMediaMock.mockResolvedValue(cat)

    const wrapper = mount(PlazaMediaSection, {
      props: { search: '', chatGroups: [{ id: 10 }] },
    })
    await flushPromises()

    // Switch to bundle-only view where media groups are hidden.
    await wrapper.find('[data-testid="media-filter-bundle"]').trigger('click')
    expect(wrapper.find('[data-testid="plaza-media-group-50"]').exists()).toBe(false)

    // Clicking video leaf slot inside the bundle card resets the filter so group 50 renders.
    await wrapper.find('[data-testid="bundle-slot-jump-50"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="plaza-media-group-50"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('¥0.00012345')
  })

  it('renders dimmed temporarily_unavailable and delisted cards with replacement copy and zero upstream wording', async () => {
    const cat = sampleCatalog()
    cat.groups[1].models = [
      {
        id: 'seedance-2.6',
        label: 'Seedance 2.6',
        provider: 'cc',
        availability: 'available',
        pricing: {
          mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '720p', price_per_second: 0.42 }],
        },
        example: { resolution: '720p', seconds: 5, amount: 2.1, currency: 'CNY' },
      },
      {
        id: 'seedance-2.5-flash',
        label: 'Seedance 2.5 Flash',
        provider: 'cc',
        availability: 'temporarily_unavailable',
        pricing: {
          mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '720p', price_per_second: 0.35 }],
        },
        example: { resolution: '720p', seconds: 5, amount: 1.75, currency: 'CNY' },
      },
      {
        id: 'seedance-2.5',
        label: 'Seedance 2.5',
        provider: 'cc',
        availability: 'delisted',
        replacement_model: 'seedance-2.6',
        delisted_at: '2026-12-19T12:00:00Z',
        plaza_notice_until: '2027-01-02T12:00:00Z',
      },
    ]
    getModelPlazaMediaMock.mockResolvedValue(cat)
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    const wrapper = mount(PlazaMediaSection, { props: { search: '' } })
    await flushPromises()

    const cards = wrapper.findAll('[data-testid="plaza-media-group-50"] [data-testid="plaza-media-model-card"]')
    expect(cards).toHaveLength(3)

    // 1) Available card stays normal and has no status badge.
    expect(cards[0].attributes('data-availability')).toBe('available')
    expect(cards[0].find('[data-testid="plaza-model-status-badge"]').exists()).toBe(false)

    // 2) Temporarily unavailable card is dimmed, disables copy, hides example charge, and shows neutral hint.
    expect(cards[1].attributes('data-availability')).toBe('temporarily_unavailable')
    expect(cards[1].classes()).toContain('opacity-80')
    expect(cards[1].find('[data-testid="plaza-model-status-badge"]').text()).toBe('modelPlazaMedia.status.temporarilyUnavailable')
    expect(cards[1].find('[data-testid="plaza-model-maintenance-hint"]').text()).toBe('modelPlazaMedia.status.temporarilyUnavailableHint')
    expect(cards[1].find('[data-testid="media-example-charge"]').exists()).toBe(false)
    expect(cards[1].get('button').attributes('disabled')).toBeDefined()

    // 3) Delisted card is dimmed, hides pricing, shows discontinued notice and replacement copy button.
    expect(cards[2].attributes('data-availability')).toBe('delisted')
    expect(cards[2].classes()).toContain('opacity-75')
    expect(cards[2].find('[data-testid="plaza-model-status-badge"]').text()).toBe('modelPlazaMedia.status.delisted')
    expect(cards[2].find('[data-testid="plaza-model-delisted-notice"]').exists()).toBe(true)
    expect(cards[2].find('[data-testid="plaza-model-replacement"]').text()).toContain('seedance-2.6')
    expect(cards[2].findComponent(PlazaMediaPriceCell).exists()).toBe(false)

    await cards[2].get('[data-testid="copy-replacement-model-btn"]').trigger('click')
    expect(writeText).toHaveBeenCalledWith('seedance-2.6')

    // User-facing zh/en locale copy must never leak upstream/relay/cooling terminology.
    const serializedLocales = JSON.stringify({ zh: zhLocale.status, en: enLocale.status })
    expect(serializedLocales).not.toMatch(/上游|渠道|冷却|代理|upstream|relay|cooling/i)
  })

  it('renders standalone digital_human filter chip, recommended badge and plate/portrait capability limits', async () => {
    const dhCatalog: MediaPlazaCatalog = {
      revision: 'rev-dh',
      groups: [
        {
          id: 501,
          name: '数字人 / 口播对口型',
          description: '支持万能视频底片与单张人像图',
          kind: 'digital_human',
          is_exclusive: false,
          via_bundle_only: false,
          rate: { group: 1, user: null, media_independent: null, effective: 1 },
          models: [
            {
              id: 'pulse',
              label: '数字人 · Pulse',
              provider: 'digital_human',
              recommended: true,
              best_for: '面部表情与头部自然微动，支持标清/高清多画幅与底片/单图直出',
              pricing: {
                mode: 'per_second',
                currency: 'CNY',
                tiers: [
                  { label: '标清方形 (480×480)', price_per_second: 0.18 },
                  { label: '标清全画幅 / 高清方形', price_per_second: 0.22 },
                  { label: '720p 高清全画幅', price_per_second: 0.36 },
                ],
              },
              limits: {
                min_seconds: 5,
                max_seconds: 60,
                sizes: ['480x480', '448x832', '832x480', '720x720', '720x1280', '1280x720'],
                supports_plate_video: true,
                supports_portrait_image: true,
              },
            },
            {
              id: 'echo',
              label: '数字人 · Echo',
              provider: 'digital_human',
              pricing: {
                mode: 'per_second',
                currency: 'CNY',
                tiers: [{ label: '原片无损画幅', price_per_second: 0.12 }],
              },
              limits: {
                min_seconds: 5,
                max_seconds: 60,
                sizes: ['original'],
                supports_plate_video: true,
                supports_portrait_image: false,
              },
            },
            ...['Nova', 'Aria'].map(name => ({
              id: name.toLowerCase(), label: '数字人 · ' + name, provider: 'digital_human',
              pricing: {
                mode: 'per_second' as const, currency: 'CNY', long_clip_threshold_seconds: 180, long_clip_surcharge_multiplier: 1,
                tiers: [{ label: '1080p', price_per_second: name === 'Nova' ? 0.48 : 0.68 }],
              },
              limits: { min_seconds: 5, max_seconds: 180, sizes: ['1080p'], supports_plate_video: name === 'Aria', supports_portrait_image: true },
            })),
          ],
        },
      ],
      bundles: [],
    }
    getModelPlazaMediaMock.mockResolvedValueOnce(dhCatalog)
    const wrapper = mount(PlazaMediaSection)
    await flushPromises()

    const dhChip = wrapper.find('[data-testid="media-filter-digital_human"]')
    expect(dhChip.exists()).toBe(true)
    await dhChip.trigger('click')

    const cards = wrapper.findAll('[data-testid="plaza-media-model-card"]')
    expect(cards).toHaveLength(4)
    expect(cards[1].get('p[title="面部表情与头部自然微动，支持标清/高清多画幅与底片/单图直出"]').text()).toBe('面部表情与头部自然微动，支持标清/高清多画幅与底片/单图直出')
    expect(cards[2].text()).toContain('modelCatalog.video.inputPortraitOnly')
    expect(cards[2].text()).not.toContain('modelPlazaMedia.pricing.longClip')
    expect(cards[2].find('[data-testid="plaza-limit-plate-video"]').exists()).toBe(false)
    expect(cards[3].get('[data-testid="plaza-limit-plate-video"]').text()).toContain('modelPlazaMedia.limits.animatedPlateVideo')
    expect(cards[3].find('[data-testid="plaza-limit-portrait-image"]').exists()).toBe(true)
    expect(cards[3].text()).not.toContain('modelPlazaMedia.pricing.longClip')
    expect(cards[1].find('[data-testid="plaza-model-recommended-badge"]').exists()).toBe(true)
    expect(cards[1].find('[data-testid="plaza-limit-plate-video"]').exists()).toBe(true)
    expect(cards[1].find('[data-testid="plaza-limit-portrait-image"]').exists()).toBe(true)
    expect(cards[0].find('[data-testid="plaza-limit-plate-only"]').exists()).toBe(true)
  })
})
