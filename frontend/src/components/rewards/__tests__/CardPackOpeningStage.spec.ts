import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhRewards from '@/i18n/locales/zh/fork/rewards'
import CardPackOpeningStage, { type PackRevealItem } from '../CardPackOpeningStage.vue'
import type { CardCatalogItem } from '@/types/rewards'

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  messages: {
    zh: {
      rewards: zhRewards,
    },
  },
})

const catalogById: Record<string, CardCatalogItem> = {
  card_n: {
    card_id: 'card_n',
    series_key: 'compute',
    code: 'SUB2-001',
    name: '初号星龟',
    rarity: 'common',
    lore: '普通藏卡',
    image_key: 'compute_01',
    image_version: 1,
    sources: ['pack_all'],
    enabled: true,
    sort_order: 1,
  },
  card_ssr: {
    card_id: 'card_ssr',
    series_key: 'arcade',
    code: 'SUB2-042',
    name: '星轨巨龟',
    rarity: 'legendary',
    lore: '传说藏卡',
    image_key: 'arcade_astral_turtle',
    image_version: 1,
    sources: ['pack_premium'],
    enabled: true,
    sort_order: 42,
  },
}

const sampleItems: PackRevealItem[] = [
  { event_id: 101, card_id: 'card_n', is_new: false, is_holo: false, is_new_holo: false, shards_awarded: 15 },
  { event_id: 102, card_id: 'card_ssr', is_new: true, is_holo: true, is_new_holo: true, shards_awarded: 0 },
]

describe('CardPackOpeningStage', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('starts in sealed pack stage and seamlessly reveals face-up cards after cutting without an awkward back-side flip', async () => {
    const wrapper = mount(CardPackOpeningStage, {
      props: {
        open: true,
        mode: 'pack',
        packType: 'premium',
        quantity: 2,
        items: sampleItems,
        catalogById,
        assetsBaseUrl: 'https://static.totools.cn/cards',
      },
      global: {
        plugins: [i18n],
        stubs: {
          Teleport: { template: '<div><slot /></div>' },
          CollectibleCard: {
            props: ['card', 'isHolo', 'isNew'],
            template: '<div class="stub-card">{{ card.name }}</div>',
          },
        },
      },
    })

    // Stage 1: Sealed Foil Pack visible
    expect(wrapper.find('[data-test="pack-stage-sealed"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="pack-stage-reveal"]').exists()).toBe(false)

    // Click to cut open -> seamlessly arrives face-up (no back-side hesitation)
    await wrapper.get('[data-test="pack-tear-action-btn"]').trigger('click')
    vi.advanceTimersByTime(1000)
    await wrapper.vm.$nextTick()

    expect(wrapper.find('[data-test="pack-stage-reveal"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="pack-reveal-card-0"]').classes()).toContain('is-flipped')
    expect(wrapper.get('[data-test="pack-reveal-card-1"]').classes()).toContain('is-flipped')

    // Click revealed card emits inspect event directly
    await wrapper.get('[data-test="pack-reveal-card-0"]').trigger('click')
    expect(wrapper.emitted('inspect')?.[0]).toEqual(['card_n'])
  })

  it('still supports manual card-by-card flip and reveal-all when mounted directly in reveal stage', async () => {
    const wrapper = mount(CardPackOpeningStage, {
      props: {
        open: true,
        mode: 'pack',
        initialStage: 'reveal',
        items: sampleItems,
        catalogById,
      },
      global: {
        plugins: [i18n],
        stubs: {
          Teleport: { template: '<div><slot /></div>' },
          CollectibleCard: {
            props: ['card'],
            template: '<div class="stub-card">{{ card.name }}</div>',
          },
        },
      },
    })

    expect(wrapper.get('[data-test="pack-reveal-card-0"]').classes()).not.toContain('is-flipped')
    await wrapper.get('[data-test="pack-reveal-card-0"]').trigger('click')
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-test="pack-reveal-card-0"]').classes()).toContain('is-flipped')
    expect(wrapper.get('[data-test="pack-reveal-card-1"]').classes()).not.toContain('is-flipped')

    await wrapper.get('[data-test="pack-reveal-all-btn"]').trigger('click')
    vi.advanceTimersByTime(300)
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-test="pack-reveal-card-1"]').classes()).toContain('is-flipped')
    expect(wrapper.find('[data-test="pack-reveal-all-btn"]').exists()).toBe(false)
  })

  it('opens directly in revealed state when mode is replay', () => {
    const wrapper = mount(CardPackOpeningStage, {
      props: {
        open: true,
        mode: 'replay',
        items: sampleItems,
        catalogById,
      },
      global: {
        plugins: [i18n],
        stubs: {
          Teleport: { template: '<div><slot /></div>' },
          CollectibleCard: {
            props: ['card'],
            template: '<div class="stub-card">{{ card.name }}</div>',
          },
        },
      },
    })

    expect(wrapper.find('[data-test="pack-stage-sealed"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="pack-stage-reveal"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="pack-reveal-card-0"]').classes()).toContain('is-flipped')
    expect(wrapper.get('[data-test="pack-reveal-card-1"]').classes()).toContain('is-flipped')
  })

  it('toggles procedural pack SFX mute state and persists preference', async () => {
    window.localStorage.removeItem('sub2api:pack-sfx-muted')
    const wrapper = mount(CardPackOpeningStage, {
      props: {
        open: true,
        mode: 'pack',
        packType: 'premium',
        quantity: 2,
        items: sampleItems,
        catalogById,
      },
      global: {
        plugins: [i18n],
        stubs: {
          Teleport: { template: '<div><slot /></div>' },
          CollectibleCard: {
            props: ['card'],
            template: '<div class="stub-card">{{ card.name }}</div>',
          },
        },
      },
    })

    const btn = wrapper.get('[data-test="pack-sfx-toggle-btn"]')
    expect(btn.text()).toContain('音效开')
    await btn.trigger('click')
    await wrapper.vm.$nextTick()
    expect(window.localStorage.getItem('sub2api:pack-sfx-muted')).toBe('1')
    expect(wrapper.get('[data-test="pack-sfx-toggle-btn"]').text()).toContain('已静音')
    await wrapper.get('[data-test="pack-sfx-toggle-btn"]').trigger('click')
    await wrapper.vm.$nextTick()
    expect(window.localStorage.getItem('sub2api:pack-sfx-muted')).toBe('0')
    expect(wrapper.get('[data-test="pack-sfx-toggle-btn"]').text()).toContain('音效开')
  })

  it('hides rarity aura before cutting, supports skip-cut quick slam, and emits next-pack actions', async () => {
    const wrapper = mount(CardPackOpeningStage, {
      props: {
        open: true,
        mode: 'pack',
        packType: 'gift',
        quantity: 2,
        items: sampleItems,
        catalogById,
        canOpenNext: true,
        nextPackCostLabel: '×7',
        remainingGiftPacks: 7,
        maxOpenQuantity: 10,
      },
      global: {
        plugins: [i18n],
        stubs: {
          Teleport: { template: '<div><slot /></div>' },
          CollectibleCard: {
            props: ['card'],
            template: '<div class="stub-card">{{ card.name }}</div>',
          },
        },
      },
    })

    // Anti-spoiler: ambient aura stays neutral 'aura-sealed' before cutting starts
    expect(wrapper.find('.cpos-aura').classes()).toContain('aura-sealed')
    expect(wrapper.find('.cpos-aura').classes()).not.toContain('aura-legendary')

    // Click Skip Cut · Slam All -> immediately switches to reveal stage with all cards revealed
    await wrapper.get('[data-test="pack-quick-slam-btn"]').trigger('click')
    await wrapper.vm.$nextTick()
    expect(wrapper.find('[data-test="pack-stage-reveal"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="pack-reveal-card-0"]').classes()).toContain('is-flipped')
    expect(wrapper.get('[data-test="pack-reveal-card-1"]').classes()).toContain('is-flipped')

    // Next Pack, Quick Open Next, and Open All Remaining Gifts buttons emit events directly
    await wrapper.get('[data-test="pack-open-next-btn"]').trigger('click')
    expect(wrapper.emitted('open-next')).toHaveLength(1)
    await wrapper.get('[data-test="pack-quick-next-btn"]').trigger('click')
    expect(wrapper.emitted('open-next-fast')).toHaveLength(1)
    await wrapper.get('[data-test="pack-open-all-gifts-btn"]').trigger('click')
    expect(wrapper.emitted('open-all-gifts')).toHaveLength(1)
  })
})
