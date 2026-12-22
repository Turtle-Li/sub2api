import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ChannelModelPricing } from '@/api/admin/channels'
import { getById, update } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import MediaModelPriceEditor from './MediaModelPriceEditor.vue'
import type { MediaPriceTarget } from './mediaGroupPrice'

vi.mock('@/api/admin/groups', () => ({ getById: vi.fn(), update: vi.fn() }))

const target: MediaPriceTarget = {
  id: 'wan/wan3.0-video', kind: 'video', groupId: 43, storage: 'video_model_prices', tiers: ['480p', '720p', '1080p'],
}
const first = '2026-11-23T12:00:00.123456Z'
const second = '2026-11-23T12:00:00.123937Z'
const group = (updated_at: string, secondTier = .6, firstTier = .3) => ({
  id: target.groupId, platform: 'openai', name: '本地价卡分组', model_pricing: [], updated_at,
  video_model_prices: { [target.id]: { '480p': firstTier, '720p': secondTier, '1080p': 1.2 }, unrelated: { '720p': .48 } },
} as AdminGroup)

beforeEach(() => vi.resetAllMocks())

describe('admin media site-price editor', () => {
  it('uses registry duration, ownership and live costs only', async () => {
    vi.mocked(getById).mockResolvedValue(group(first))
    const dynamic: MediaPriceTarget = {
      ...target, id: 'seedance-2.6', storage: 'model_pricing', tiers: ['720p:base', '720p:step'],
      provider: 'cc', managed_by: 'dispatch', min_seconds: 5,
      upstreamRouting: { live: true, pricing_model: 'base_plus_second', min_seconds: 5, max_seconds: 25,
        tiers: { '720p': { active_sku_count: 1, per_request_cost: 3.27 } } },
    }
    const wrapper = mount(MediaModelPriceEditor, { props: { label: '新模型', target: dynamic } })
    await flushPromises()
    expect(wrapper.text()).toContain('含最短 5 秒')
    expect(wrapper.text()).toContain('第 6 秒起每秒')
    expect(wrapper.text()).toContain('dispatch')
    expect(wrapper.get('[data-testid="cc-profit-preview"]').text()).toContain('¥3.27')
    await wrapper.setProps({ target: { ...dynamic, id: 'seedance-2.0', upstreamRouting: undefined } })
    await flushPromises()
    expect(wrapper.text()).toContain('暂无实时成本')
    expect(wrapper.find('[data-testid="cc-profit-preview"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('retains the amended tier on conflict, reads other current values, and waits for a second save', async () => {
    vi.mocked(getById).mockResolvedValueOnce(group(first)).mockResolvedValueOnce(group(second, .65))
    vi.mocked(update).mockRejectedValueOnce({ status: 409, reason: 'GROUP_CHANGED' }).mockResolvedValueOnce(group(second, .65, .24))
    const wrapper = mount(MediaModelPriceEditor, { props: { label: '万相 3.0', target } })
    await flushPromises()
    const fields = wrapper.findAll('input')
    expect(fields.map(field => field.element.value)).toEqual(['0.3', '0.6', '1.2'])
    await fields[0]?.setValue('0.24')
    const save = wrapper.get('button[type="submit"]')
    expect(save.element).not.toHaveProperty('disabled', true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledTimes(1)
    expect(vi.mocked(update).mock.calls[0]?.[1].expected_updated_at).toBe(first)
    expect(save.element).toHaveProperty('disabled', true)
    expect(wrapper.get('[role="alert"]').text()).toContain('409 GROUP_CHANGED')
    expect(fields[0]?.element.value).toBe('0.24')

    const reload = wrapper.findAll('button').find(button => button.text() === '重新读取')
    if (!reload) throw new Error('missing explicit conflict read')
    await reload.trigger('click')
    await flushPromises()
    expect(update).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('input').map(field => field.element.value)).toEqual(['0.24', '0.65', '1.2'])
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledTimes(2)
    expect(vi.mocked(update).mock.calls[1]).toEqual([target.groupId, {
      expected_updated_at: second, video_model_prices: group(second, .65, .24).video_model_prices,
    }])
    expect(wrapper.emitted('saved')).toHaveLength(1)
    wrapper.unmount()
  })

  it('does not fetch or edit an unbound model', async () => {
    const wrapper = mount(MediaModelPriceEditor, { props: { label: '未固定组', target: { ...target, groupId: 0 } } })
    await flushPromises()
    expect(wrapper.text()).toContain('未绑定固定分组')
    expect(wrapper.find('button[type="submit"]').exists()).toBe(false)
    expect(getById).not.toHaveBeenCalled()
    expect(update).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps the draft when a conflict reload finds a card that can no longer be edited safely', async () => {
    const h3 = { ...target, id: 'minimax/h3', storage: 'model_pricing', tiers: ['720p'] } as const
    const card: ChannelModelPricing = {
      platform: 'openai', billing_mode: 'video', currency: 'USD', models: [h3.id], per_request_price: .25,
      input_price: null, output_price: null, cache_read_price: null, cache_write_price: null,
      image_input_price: null, image_output_price: null, intervals: [], time_pricing: null,
    }
    vi.mocked(getById).mockResolvedValueOnce({ ...group(first), model_pricing: [card] })
      .mockResolvedValueOnce({ ...group(second), model_pricing: [card, { ...card, models: ['minimax/*'] }] })
      .mockResolvedValueOnce({ ...group(second), model_pricing: [{ ...card, per_request_price: .27 }] })
    vi.mocked(update).mockRejectedValueOnce({ status: 409, reason: 'GROUP_CHANGED' })
    const wrapper = mount(MediaModelPriceEditor, { props: { label: 'H3', target: h3 } })
    const reload = async () => {
      const action = wrapper.findAll('button').find(button => button.text() === '重新读取')
      if (!action) throw new Error('missing explicit reload action')
      await action.trigger('click')
      await flushPromises()
    }
    await flushPromises()
    await wrapper.get('input[data-tier="720p"]').setValue('0.2')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await reload()
    expect(wrapper.get('[role="alert"]').text()).toContain('不能安全拆分')
    expect(wrapper.find('button[type="submit"]').exists()).toBe(false)
    await reload()
    expect(wrapper.get('input[data-tier="720p"]').element.value).toBe('0.2')
    expect(update).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('renders CC Seedance per-second resolution tiers with live internal routing, 80% markup suggestion, delisting alert, and profit/loss preview', async () => {
    const ccTarget: MediaPriceTarget = {
      id: 'seedance-2.5',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p', '720p', '1080p'],
      upstreamRouting: {
        live: true,
        synced_at: '2026-12-16T01:20:00Z',
        min_seconds: 5,
        max_seconds: 30,
        removed_skus: ['cc-sd2.5-t-1080'],
        tiers: {
          '480p': { per_second_cost: 0.18, per_request_cost: 4.4, active_sku_count: 2 },
          '720p': { per_second_cost: 0.22, per_request_cost: 4.2, ref_video_request_cost: 4.2, active_sku_count: 2 },
          '1080p': { per_second_cost: 0.28, active_sku_count: 1 },
        },
      },
    }
    vi.mocked(getById).mockResolvedValueOnce({
      id: 50,
      platform: 'openai',
      name: '生视频',
      model_pricing: [],
      updated_at: first,
    } as unknown as AdminGroup)

    const wrapper = mount(MediaModelPriceEditor, {
      props: { label: 'Seedance 2.5', target: ccTarget },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('CNY')
    expect(wrapper.text()).toContain('720P · 按秒售价')
    expect(wrapper.text()).toContain('CNY / 每计费秒')
    expect(wrapper.text()).toContain('时长越长越贵')
    expect(wrapper.text()).toContain('上游实时巡检已同步')
    expect(wrapper.text()).toContain('已自动剔除上游下架通道：cc-sd2.5-t-1080')
    expect(wrapper.text()).toContain('约 80% 加价参考：¥0.33/s')
    expect(wrapper.text()).toContain('约 80% 加价参考：¥0.40/s')

    await wrapper.get('input[data-tier="720p"]').setValue('0.40')
    const preview = wrapper.get('[data-testid="cc-profit-preview"]').text()
    expect(preview).toContain('720P')
    expect(preview).toContain('5–19s 按秒(¥0.22/s)，20–30s 切按次(¥4.20)')
    expect(preview).toContain('用户实付 5s ¥2.00 → 30s ¥12.00')
    expect(preview).toContain('毛利 ¥0.90 → ¥7.80')

    // Below shortest-duration upstream cost triggers a live breakeven warning
    await wrapper.get('input[data-tier="720p"]').setValue('0.15')
    expect(wrapper.get('[data-testid="cc-profit-preview"]').text()).toContain('低于上游成本')

    wrapper.unmount()
  })

  it('renders Seedance 2.0 paired base+step inputs with paired validation, one-click suggested pricing, and margin preview', async () => {
    const fastTarget: MediaPriceTarget = {
      id: 'seedance-2.0-fast',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['720p:base', '720p:step'],
      upstreamRouting: {
        live: true,
        pricing_model: 'base_plus_second',
        min_seconds: 4,
        max_seconds: 15,
        tiers: {
          '720p': { per_request_cost: 1.6, ref_video_request_cost: 1.8, max_request_cost: 2.8, active_sku_count: 4 },
        },
      },
    }
    vi.mocked(getById).mockResolvedValueOnce({
      id: 50,
      platform: 'openai',
      name: '生视频',
      model_pricing: [],
      updated_at: first,
    } as unknown as AdminGroup)

    const wrapper = mount(MediaModelPriceEditor, {
      props: { label: 'Seedance 2.0 Fast', target: fastTarget },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('720P · 起步价（含最短 4 秒）')
    expect(wrapper.text()).toContain('720P · 续秒加价（第 5 秒起每秒）')
    expect(wrapper.get('[data-testid="cc-profit-preview"]').text()).toContain('推荐起步 ¥3.70（含 4s）+ 续秒 ¥0.11/s → 15s 合计 ¥4.91')

    // Filling only base without step blocks save with paired validation error
    await wrapper.get('input[data-tier="720p:base"]').setValue('3.70')
    expect(wrapper.text()).toContain('起步价与续秒加价须成对配置')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()

    // One-click apply fills both recommended base and step and shows positive margins
    await wrapper.get('[data-testid="apply-cc-suggested-prices"]').trigger('click')
    expect((wrapper.get('input[data-tier="720p:base"]').element as HTMLInputElement).value).toBe('3.70')
    expect((wrapper.get('input[data-tier="720p:step"]').element as HTMLInputElement).value).toBe('0.11')
    const preview = wrapper.get('[data-testid="cc-profit-preview"]').text()
    expect(preview).toContain('用户实付 4s ¥3.70 · 10s ¥4.36 · 15s ¥4.91')
    expect(preview).toContain('常规毛利 ¥2.10 → ¥3.31')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()

    // Setting base below 30% hard floor against worst cost (2.8 * 1.3 = 3.64) shows 30% floor warning
    await wrapper.get('input[data-tier="720p:base"]').setValue('3.00')
    expect(wrapper.get('[data-testid="cc-profit-preview"]').text()).toContain('低于 30% 防倒挂硬地板')

    // Setting base below upstream per-request cost shows loss warning
    await wrapper.get('input[data-tier="720p:base"]').setValue('1.20')
    expect(wrapper.get('[data-testid="cc-profit-preview"]').text()).toContain('短时长会亏损')

    wrapper.unmount()
  })

  it('renders Kling 4.5 (per-second with 19s/11s internal switchover) and Kling 4.5 Ref (480p/1080p base+step) recommendations accurately', async () => {
    const kling45Target: MediaPriceTarget = {
      id: 'kling-4.5',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p', '1080p'],
      upstreamRouting: {
        live: true,
        pricing_model: 'per_second',
        min_seconds: 4,
        max_seconds: 45,
        tiers: {
          '480p': { per_second_cost: 0.16, per_request_cost: 2.9, active_sku_count: 2 },
          '1080p': { per_second_cost: 0.45, per_request_cost: 4.6, active_sku_count: 2 },
        },
      },
    }
    vi.mocked(getById).mockResolvedValueOnce({
      id: 50,
      platform: 'openai',
      name: '生视频',
      model_pricing: [],
      updated_at: first,
    } as unknown as AdminGroup)

    const w1 = mount(MediaModelPriceEditor, {
      props: { label: '可灵 4.5', target: kling45Target },
    })
    await flushPromises()
    await w1.get('[data-testid="apply-cc-suggested-prices"]').trigger('click')
    expect((w1.get('input[data-tier="480p"]').element as HTMLInputElement).value).toBe('0.29')
    expect((w1.get('input[data-tier="1080p"]').element as HTMLInputElement).value).toBe('0.81')
    const p1 = w1.get('[data-testid="cc-profit-preview"]').text()
    expect(p1).toContain('4–18s 按秒(¥0.16/s)，19–45s 切按次(¥2.90)')
    expect(p1).toContain('4–10s 按秒(¥0.45/s)，11–45s 切按次(¥4.60)')
    w1.unmount()

    const kling45RefTarget: MediaPriceTarget = {
      id: 'kling-4.5-ref',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p:base', '480p:step', '1080p:base', '1080p:step'],
      upstreamRouting: {
        live: true,
        pricing_model: 'base_plus_second',
        min_seconds: 4,
        max_seconds: 45,
        tiers: {
          '480p': { per_request_cost: 2.9, max_request_cost: 2.9, active_sku_count: 1 },
          '1080p': { per_request_cost: 4.6, max_request_cost: 4.6, active_sku_count: 1 },
        },
      },
    }
    vi.mocked(getById).mockResolvedValueOnce({
      id: 50,
      platform: 'openai',
      name: '生视频',
      model_pricing: [],
      updated_at: first,
    } as unknown as AdminGroup)

    const w2 = mount(MediaModelPriceEditor, {
      props: { label: '可灵 4.5 多图参考', target: kling45RefTarget },
    })
    await flushPromises()
    await w2.get('[data-testid="apply-cc-suggested-prices"]').trigger('click')
    expect((w2.get('input[data-tier="480p:base"]').element as HTMLInputElement).value).toBe('5.30')
    expect((w2.get('input[data-tier="480p:step"]').element as HTMLInputElement).value).toBe('0.05')
    expect((w2.get('input[data-tier="1080p:base"]').element as HTMLInputElement).value).toBe('8.30')
    expect((w2.get('input[data-tier="1080p:step"]').element as HTMLInputElement).value).toBe('0.08')
    const p2 = w2.get('[data-testid="cc-profit-preview"]').text()
    expect(p2).toContain('480P')
    expect(p2).toContain('1080P')
    expect(p2).toContain('45s ¥7.35')
    expect(p2).toContain('45s ¥11.58')
    w2.unmount()
  })

  it('supports hybrid ramp editing and monotonic profit preview when a tier has per-second + base + step keys', async () => {
    const hybridCard: ChannelModelPricing = {
      platform: 'openai',
      models: ['kling-4.5'],
      billing_mode: 'video',
      currency: 'CNY',
      managed_by: 'dispatch',
      input_price: null,
      output_price: null,
      cache_write_price: null,
      cache_read_price: null,
      image_input_price: null,
      image_output_price: null,
      per_request_price: null,
      time_pricing: null,
      intervals: [
        { min_tokens: 0, max_tokens: null, tier_label: '1080p', sort_order: 0, per_request_price: 0.81, input_price: null, output_price: null, cache_write_price: null, cache_read_price: null, input_multiplier: null, output_multiplier: null, cache_write_multiplier: null, cache_read_multiplier: null },
        { min_tokens: 0, max_tokens: null, tier_label: '1080p:base', sort_order: 1, per_request_price: 8.3, input_price: null, output_price: null, cache_write_price: null, cache_read_price: null, input_multiplier: null, output_multiplier: null, cache_write_multiplier: null, cache_read_multiplier: null },
        { min_tokens: 0, max_tokens: null, tier_label: '1080p:step', sort_order: 2, per_request_price: 0.09, input_price: null, output_price: null, cache_write_price: null, cache_read_price: null, input_multiplier: null, output_multiplier: null, cache_write_multiplier: null, cache_read_multiplier: null },
      ],
    }
    vi.mocked(getById).mockResolvedValueOnce({
      id: 50,
      platform: 'openai',
      name: '生视频',
      model_pricing: [hybridCard],
      updated_at: first,
    } as unknown as AdminGroup)

    const hybridTarget: MediaPriceTarget = {
      id: 'kling-4.5',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['1080p'],
      upstreamRouting: {
        live: true,
        pricing_model: 'per_second',
        min_seconds: 5,
        max_seconds: 45,
        tiers: {
          '1080p': { per_second_cost: 0.45, per_request_cost: 4.6, active_sku_count: 2 },
        },
      },
    }
    const wrapper = mount(MediaModelPriceEditor, { props: { label: '可灵 4.5', target: hybridTarget } })
    await flushPromises()
    expect((wrapper.get('input[data-tier="1080p"]').element as HTMLInputElement).value).toBe('0.81')
    expect((wrapper.get('input[data-tier="1080p:base"]').element as HTMLInputElement).value).toBe('8.3')
    expect((wrapper.get('input[data-tier="1080p:step"]').element as HTMLInputElement).value).toBe('0.09')
    const preview = wrapper.get('[data-testid="cc-profit-preview"]').text()
    expect(preview).toContain('混合缓坡实付 5s ¥4.05 · 20s ¥9.65 · 45s ¥11.90')
    wrapper.unmount()
  })
})
