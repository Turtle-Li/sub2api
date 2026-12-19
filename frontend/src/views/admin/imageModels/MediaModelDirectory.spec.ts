import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getMediaStudioModelPolicy, updateMediaStudioModelPolicy, type MediaStudioModelPolicyResponse, type MediaStudioVideoModel } from '@/api/admin/mediaStudio'
import { getImageModels, getImageStudioWalletGroup, type AdminImageModel } from '@/api/admin/imageModels'
import { getById, update as updateGroup } from '@/api/admin/groups'
import MediaModelDirectory from './MediaModelDirectory.vue'
import MediaModelPriceEditor from './MediaModelPriceEditor.vue'

vi.mock('@/api/admin/mediaStudio', () => ({ getMediaStudioModelPolicy: vi.fn(), updateMediaStudioModelPolicy: vi.fn() }))
vi.mock('@/api/admin/imageModels', () => ({ getImageModels: vi.fn(), getImageStudioWalletGroup: vi.fn() }))
vi.mock('@/api/admin/groups', () => ({ getById: vi.fn(), update: vi.fn() }))

const baseModel = { group_id: 40, dispatch_enabled: true, price_storage: 'model_pricing', price_tiers: ['720p'], official_price_tiers: ['720p'] } as const
const video = (id: string, label: string, overrides?: Partial<MediaStudioVideoModel>): MediaStudioVideoModel => ({
  ...baseModel, price_tiers: ['720p'], official_price_tiers: ['720p'], id, label, ...overrides,
})
const snapshot: MediaStudioModelPolicyResponse = {
  policy: { revision: 'a'.repeat(64), models: { image: {}, video: { 'minimax/h3': { disabled: true } } } },
  video: { enabled: true, models: [
    video('minimax/h3', 'H3'),
    video('kling-video-v3', '可灵 3.0', { dispatch_enabled: false }),
    video('wan/wan3.0-video', 'Wan 3.0', { group_id: 0, dispatch_enabled: false }),
    video('muse-video', 'Muse', { group_id: 0 }),
    video('test-ready-video', '夹具测试模型'),
  ] },
}

beforeEach(() => vi.resetAllMocks())

describe('video model admin directory', () => {
  it('passes the live CC routing projection through to the price editor', async () => {
    const upstream_routing = {
      provider: 'cc', live: true, min_seconds: 5, max_seconds: 25, pricing_model: 'base_plus_second',
      tiers: { '720p': { active_sku_count: 2, per_request_cost: 3.17 } },
    }
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue({ ...snapshot, video: { enabled: true, models: [
      video('seedance-2.6', '新模型', { price_tiers: [], upstream_routing }),
    ] } })
    vi.mocked(getById).mockImplementation(() => new Promise(() => undefined))
    const wrapper = mount(MediaModelDirectory)
    await flushPromises()
    await wrapper.get('[aria-label="编辑本站价：新模型"]').trigger('click')
    expect(wrapper.getComponent(MediaModelPriceEditor).props('target')).toMatchObject({
      id: 'seedance-2.6', tiers: ['720p'], upstreamRouting: upstream_routing,
    })
    wrapper.unmount()
  })

  it('retains disabled and unbound rows without calling a route ready or exposing an H3 channel', async () => {
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue(snapshot)
    const wrapper = mount(MediaModelDirectory)
    await flushPromises()

    const rows = wrapper.findAll('li').map(row => row.text())
    expect(rows).toHaveLength(5)
    expect(rows.filter(row => row.includes('(minimax/h3)'))).toEqual([expect.stringContaining('暂停')])
    expect(rows.find(row => row.includes('kling-video-v3'))).toContain('运行配置未启用')
    const wan = rows.find(row => row.includes('wan/wan3.0-video'))
    expect(wan).toContain('未绑组')
    expect(wan).not.toContain('Muse')
    expect(rows.find(row => row.includes('(muse-video)'))).toContain('Muse 可按用户授权选组')
    expect(rows.find(row => row.includes('test-ready-video'))).toContain('配置允许未实测')
    expect(wrapper.text()).not.toMatch(/WorkBuddy|GoodPut/)
    wrapper.unmount()
  })

  it('shows a plain API error and recovers by re-reading on an explicit retry', async () => {
    let rejectInitial: (error: unknown) => void = () => undefined
    const initial = new Promise<MediaStudioModelPolicyResponse>((_, reject) => { rejectInitial = reject })
    vi.mocked(getMediaStudioModelPolicy).mockReturnValueOnce(initial)
      .mockResolvedValueOnce({ ...snapshot, video: { enabled: true, models: [] } })
    const wrapper = mount(MediaModelDirectory)
    await nextTick()
    expect(wrapper.get('[role="status"]').text()).toContain('加载')
    rejectInitial({ status: 503, message: '配置暂不可读取' })
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('配置暂不可读取')
    expect(getMediaStudioModelPolicy).toHaveBeenCalledTimes(1)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()

    expect(getMediaStudioModelPolicy).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('暂无视频模型')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('only opens the correct exact price tiers for video rows with a fixed group', async () => {
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue({ ...snapshot, video: { enabled: true, models: [
      video('wan/wan3.0-video', '万相 3.0', { group_id: 43, price_storage: 'video_model_prices', price_tiers: ['480p', '720p', '1080p'] }),
      video('muse-video', 'Muse', { group_id: 0 }),
    ] } })
    vi.mocked(getById).mockImplementation(() => new Promise(() => undefined))
    const wrapper = mount(MediaModelDirectory)
    await flushPromises()
    expect(wrapper.get('[aria-label="编辑本站价：Muse"]').element).toHaveProperty('disabled', true)
    expect(getById).not.toHaveBeenCalled()
    await wrapper.get('[aria-label="编辑本站价：万相 3.0"]').trigger('click')
    expect(wrapper.getComponent(MediaModelPriceEditor).props('target')).toEqual({
      groupId: 43, kind: 'video', id: 'wan/wan3.0-video', storage: 'video_model_prices', tiers: ['480p', '720p', '1080p'],
    })
    expect(vi.mocked(getById).mock.calls).toEqual([[43]])
    expect(updateMediaStudioModelPolicy).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('reenables a paused H3 while preserving the official reference and group price', async () => {
    const policy = {
      disabled: true,
      official_prices: { '768p': {
        amount: 0.5, unit: 'second', currency: 'CNY', source_name: '官网',
        source_url: 'https://example.test/h3', verified_on: '2026-11-22',
      } },
    } as const
    const prior = {
      policy: { ...snapshot.policy, models: { image: {}, video: { 'minimax/h3': policy } } },
      video: { enabled: true, models: [video('minimax/h3', 'H3', { official_price_tiers: ['768p'] })] },
    }
    const savedEntry = { ...policy, disabled: false }
    const saved = { revision: 'b'.repeat(64), models: { image: {}, video: { 'minimax/h3': savedEntry } } }
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue(prior)
    vi.mocked(updateMediaStudioModelPolicy).mockResolvedValue(saved)
    const wrapper = mount(MediaModelDirectory)
    await flushPromises()

    expect(wrapper.get('li').text()).toContain('暂停')
    await wrapper.get('[aria-label="编辑启停与原价：H3"]').trigger('click')
    const editor = wrapper.get('[aria-label="启停与官方原价：H3"]')
    expect(editor.get<HTMLInputElement>('[data-tier="768p"][data-field="amount"]').element.value).toBe('0.5')
    expect(editor.find('[data-tier="720p"]').exists()).toBe(false)
    await editor.get('[data-field="enabled"]').setValue(true)
    await editor.get('form').trigger('submit')
    await flushPromises()

    expect(updateMediaStudioModelPolicy).toHaveBeenCalledWith({
      kind: 'video', model: 'minimax/h3', expected_revision: prior.policy.revision, policy: savedEntry,
    })
    expect(getById).not.toHaveBeenCalled()
    expect(updateGroup).not.toHaveBeenCalled()
    expect(wrapper.get('li').text()).toContain('配置允许未实测')
    expect(editor.get('[role="status"]').text()).toContain('未修改本站配置价')
    expect(wrapper.emitted('policy-snapshot')).toEqual([[saved]])
    wrapper.unmount()
  })
})

describe('image wallet model admin directory', () => {
  const model = (id: string, provider = 'vertex'): AdminImageModel => ({ id, object: 'model', provider })

  it('skips catalogue and policy reads when no wallet group is bound, then refreshes after binding', async () => {
    const active = model('fixture-image')
    vi.mocked(getImageStudioWalletGroup).mockResolvedValueOnce({ group_id: 0, account_ids: [] })
      .mockResolvedValueOnce({ group_id: 42, account_ids: [19] })
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue(snapshot)
    vi.mocked(getImageModels).mockResolvedValue({ candidates: [active], models: [active], unavailable_reason: null })
    const wrapper = mount(MediaModelDirectory, { props: { kind: 'image', refreshToken: 0 } })
    await flushPromises()

    expect(wrapper.text()).toContain('未绑定图片工作室分组')
    expect(getImageModels).not.toHaveBeenCalled()
    expect(getMediaStudioModelPolicy).not.toHaveBeenCalled()

    await wrapper.setProps({ refreshToken: 1 })
    await flushPromises()
    expect(getImageModels).toHaveBeenCalledTimes(1)
    expect(getImageModels).toHaveBeenCalledWith(42)
    expect(getMediaStudioModelPolicy).toHaveBeenCalledOnce()
    expect(wrapper.get('li').text()).toMatch(/fixture-image.*配置允许未实测/)
    wrapper.unmount()
  })

  it('keeps paused candidates and matches availability on both model and provider', async () => {
    const paused = model('fixture-paused')
    const active = model('fixture-shared')
    const unavailable = model(active.id, 'gemini_api')
    vi.mocked(getImageStudioWalletGroup).mockResolvedValue({ group_id: 42, account_ids: [19] })
    vi.mocked(getImageModels).mockResolvedValue({
      candidates: [paused, active, unavailable], models: [active], unavailable_reason: '不在组内',
    })
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue({
      ...snapshot,
      policy: {
        ...snapshot.policy, models: { ...snapshot.policy.models, image: { [paused.id]: { disabled: true } } },
      },
    })
    const wrapper = mount(MediaModelDirectory, { props: { kind: 'image' } })
    await flushPromises()

    expect(wrapper.findAll('li').map(row => row.text())).toEqual([
      expect.stringMatching(/fixture-paused.*暂停/),
      expect.stringMatching(/vertex.*配置允许未实测/),
      expect.stringMatching(/gemini_api.*当前分组不可用.*不在组内/),
    ])
    wrapper.unmount()
  })

  it('keeps the image draft through a refresh token and preserves undisplayed references on toggle', async () => {
    const active = { ...model('wan2.7-image'), capabilities: { image_sizes: ['1K'] } }
    const reference = { amount: 0.2, unit: 'image', currency: 'CNY', source_name: '官网',
      source_url: 'https://example.test/image', verified_on: '2026-11-22' } as const
    const official_prices = { '1K': reference, '2K': reference }
    const prior = { ...snapshot, policy: { ...snapshot.policy, models: {
      image: { [active.id]: { disabled: false, official_prices } }, video: {},
    } } }
    const savedEntry = { disabled: true, official_prices }
    const saved = { revision: 'b'.repeat(64), models: { image: { [active.id]: savedEntry }, video: {} } }
    vi.mocked(getImageStudioWalletGroup).mockResolvedValue({ group_id: 42, account_ids: [19] })
    vi.mocked(getImageModels).mockResolvedValue({ candidates: [active], models: [active], unavailable_reason: null })
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValueOnce(prior).mockResolvedValue({ ...prior, policy: saved })
    vi.mocked(updateMediaStudioModelPolicy).mockResolvedValue(saved)
    const wrapper = mount(MediaModelDirectory, { props: { kind: 'image', refreshToken: 0 } })
    await flushPromises()
    const action = wrapper.get('[aria-label="编辑启停与原价：wan2.7-image"]')
    await action.trigger('click')
    const editor = wrapper.get('[aria-label="启停与官方原价：wan2.7-image"]')
    expect(editor.find('[data-tier="2K"]').exists()).toBe(false)
    await editor.get('[data-field="enabled"]').setValue(false)
    await wrapper.setProps({ refreshToken: 1 })

    expect(editor.get<HTMLInputElement>('[data-field="enabled"]').element.checked).toBe(false)
    expect(wrapper.get('[aria-label="图片模型目录"] [role="status"]').text()).toContain('关闭编辑后会刷新')
    expect(getMediaStudioModelPolicy).toHaveBeenCalledOnce()
    await editor.get('form').trigger('submit')
    await flushPromises()
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledWith({
      expected_revision: prior.policy.revision, kind: 'image', model: active.id, policy: savedEntry,
    })
    expect(wrapper.get('li').text()).toContain('暂停')
    await action.trigger('click')
    await flushPromises()
    expect(wrapper.find('[aria-label="启停与官方原价：wan2.7-image"]').exists()).toBe(false)
    expect(getMediaStudioModelPolicy).toHaveBeenCalledTimes(2)
    expect(updateGroup).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('displays delisted and hidden video plaza badges and passes active replacement candidates', async () => {
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue({
      policy: {
        revision: 'e'.repeat(64),
        models: {
          image: {},
          video: {
            'seedance-2.0': { disabled: false, plaza_status: 'hidden' },
          },
        },
      },
      video: {
        enabled: true,
        models: [
          video('seedance-2.6', 'Seedance 2.6'),
          video('seedance-2.5', 'Seedance 2.5', {
            registry_status: 'delisted',
            replacement_model: 'seedance-2.6',
          }),
          video('seedance-2.0', 'Seedance 2.0'),
        ],
      },
    })
    const wrapper = mount(MediaModelDirectory)
    await flushPromises()

    const items = wrapper.findAll('li').map((row) => row.text())
    expect(items.find((row) => row.includes('(seedance-2.5)'))).toContain('已下架（替代：seedance-2.6）')
    expect(items.find((row) => row.includes('(seedance-2.0)'))).toContain('广场已隐藏')

    await wrapper.get('[aria-label="编辑启停与原价：Seedance 2.5"]').trigger('click')
    const options = wrapper.findAll('datalist option').map((el) => el.attributes('value'))
    expect(options).toEqual(['seedance-2.6', 'seedance-2.0'])
    wrapper.unmount()
  })
})
