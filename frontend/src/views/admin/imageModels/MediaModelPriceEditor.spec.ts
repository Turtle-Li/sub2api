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

  it('renders CC Seedance 2.5 mixed second/request tier units and live auto-optimal cutover preview (tie goes to per-second)', async () => {
    const ccTarget: MediaPriceTarget = {
      id: 'seedance-2.5',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p:nv:second', '480p:av:second', '480p:all:request', '720p:nv:second', '720p:av:second', '720p:all:request', '1080p:all:second', '1080p:all:request'],
    }
    vi.mocked(getById).mockResolvedValueOnce({
      id: 50,
      platform: 'openai',
      name: '生视频',
      model_pricing: [],
      updated_at: first,
    } as unknown as AdminGroup)

    const wrapper = mount(MediaModelPriceEditor, {
      props: { label: 'Seedance 2.5 满血', target: ccTarget },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('CNY')
    expect(wrapper.text()).toContain('按秒 / 按次混合分档')
    expect(wrapper.text()).toContain('720P 常规 · 按秒')
    expect(wrapper.text()).toContain('720P 通用 · 按次封顶')
    expect(wrapper.text()).toContain('CNY / 每计费秒')
    expect(wrapper.text()).toContain('CNY / 每次（5–30s）')

    // Exact tie at 12s: 0.70 * 12 = 8.40 == 8.40 -> per-second wins at 12s, switches to per-request at 13s
    await wrapper.get('input[data-tier="720p:nv:second"]').setValue('0.7')
    await wrapper.get('input[data-tier="720p:all:request"]').setValue('8.4')
    const preview = wrapper.get('[data-testid="cc-cutover-preview"]').text()
    expect(preview).toContain('720P · 无参考视频')
    expect(preview).toContain('5–12s 按秒，13–30s 自动切换按次封顶（¥8.40）')

    // Raising per-second price shifts cutover lower in real time
    await wrapper.get('input[data-tier="720p:av:second"]').setValue('1.0')
    expect(wrapper.get('[data-testid="cc-cutover-preview"]').text()).toContain(
      '5–8s 按秒，9–30s 自动切换按次封顶（¥8.40）',
    )

    wrapper.unmount()
  })
})
