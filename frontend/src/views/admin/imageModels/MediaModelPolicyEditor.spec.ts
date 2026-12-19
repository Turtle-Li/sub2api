import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  getMediaStudioModelPolicy,
  updateMediaStudioModelPolicy,
  type MediaStudioModelPolicySnapshot,
  type MediaStudioOfficialPrice,
} from '@/api/admin/mediaStudio'
import MediaModelPolicyEditor from './MediaModelPolicyEditor.vue'

vi.mock('@/api/admin/mediaStudio', () => ({ getMediaStudioModelPolicy: vi.fn(), updateMediaStudioModelPolicy: vi.fn() }))

const wan = 'wan/wan3.0-video'
const source = { currency: 'CNY', source_name: '官网计费文档', source_url: 'https://example.test/pricing', verified_on: '2026-11-22' } as const
const refPrice = (amount: number, unit: MediaStudioOfficialPrice['unit'] = 'second') => ({ ...source, amount, unit })
const revision = (ch: string) => ch.repeat(64)
const emptyPolicy: MediaStudioModelPolicySnapshot = { revision: revision('a'), models: { image: {}, video: {} } }
const withWan = (rev: string, prices: Record<string, MediaStudioOfficialPrice>, disabled = false): MediaStudioModelPolicySnapshot => ({
  revision: revision(rev), models: { image: {}, video: { [wan]: { disabled, official_prices: prices } } },
})
const field = (tier: string, name: string) => `[data-tier="${tier}"][data-field="${name}"]`

beforeEach(() => vi.resetAllMocks())

describe('model policy editor', () => {
  it('preserves field edits on 409 and writes only after reread and a second save', async () => {
    const prior = withWan('a', { '480p': refPrice(0.3), '720p': refPrice(0.6) })
    const fresh480 = { ...refPrice(0.3), source_name: '官网最新费率及适用范围' }
    const fresh = withWan('b', { '480p': fresh480, '720p': refPrice(0.68) }, true)
    const saved = withWan('c', { '480p': { ...fresh480, amount: 0.34 }, '720p': refPrice(0.68) }, true)
    vi.mocked(updateMediaStudioModelPolicy)
      .mockRejectedValueOnce({ status: 409, reason: 'MEDIA_STUDIO_POLICY_CHANGED' }).mockResolvedValueOnce(saved)
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue({ policy: fresh, video: { enabled: true, models: [] } })
    const wrapper = mount(MediaModelPolicyEditor, { props: { kind: 'video', model: wan, label: '万相 3.0', tiers: ['480p', '720p'], policy: prior } })

    const amount = wrapper.get<HTMLInputElement>(field('480p', 'amount'))
    const submit = wrapper.get<HTMLButtonElement>('button[type="submit"]')
    await amount.setValue('0.34')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toMatch(/409.*保留草稿/)
    expect(amount.element.value).toBe('0.34')
    expect(submit.element.disabled).toBe(true)
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledOnce()
    expect(vi.mocked(updateMediaStudioModelPolicy).mock.calls[0]?.[0].expected_revision).toBe(prior.revision)
    expect(getMediaStudioModelPolicy).not.toHaveBeenCalled()

    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(amount.element.value).toBe('0.34')
    expect(wrapper.get<HTMLInputElement>(field('480p', 'source_name')).element.value).toBe(fresh480.source_name)
    expect(wrapper.get<HTMLInputElement>(field('720p', 'amount')).element.value).toBe('0.68')
    expect(wrapper.get<HTMLInputElement>('[data-field="enabled"]').element.checked).toBe(false)
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledOnce()
    expect(wrapper.emitted('reloaded')).toEqual([[fresh]])
    expect(submit.element.disabled).toBe(false)

    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(updateMediaStudioModelPolicy).toHaveBeenLastCalledWith({
      kind: 'video', model: wan, expected_revision: fresh.revision, policy: saved.models.video[wan],
    })
    expect(wrapper.emitted('saved')).toEqual([[saved]])
    expect(wrapper.get('[role="status"]').text()).toContain('未修改本站配置价')
    wrapper.unmount()
  })

  it('does not restore a concurrently removed price using old fields the admin did not edit', async () => {
    const prior = withWan('a', { '480p': refPrice(0.3) })
    const fresh = withWan('b', {})
    vi.mocked(updateMediaStudioModelPolicy).mockRejectedValue({ status: 409, reason: 'MEDIA_STUDIO_POLICY_CHANGED' })
    vi.mocked(getMediaStudioModelPolicy).mockResolvedValue({ policy: fresh, video: { enabled: true, models: [] } })
    const wrapper = mount(MediaModelPolicyEditor, { props: { kind: 'video', model: wan, label: '万相 3.0', tiers: ['480p'], policy: prior } })
    await wrapper.get(field('480p', 'amount')).setValue('0.38')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()

    expect(wrapper.get<HTMLInputElement>(field('480p', 'amount')).element.value).toBe('0.38')
    expect(wrapper.get<HTMLInputElement>(field('480p', 'source_url')).element.value).toBe('')
    expect(wrapper.get<HTMLButtonElement>('button[type="submit"]').element.disabled).toBe(true)
    await wrapper.get('form').trigger('submit')
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('clears the last reference only after unchecking its tier and saving', async () => {
    const prior = withWan('a', { '480p': refPrice(0.3) })
    vi.mocked(updateMediaStudioModelPolicy).mockResolvedValue(withWan('b', {}))
    const wrapper = mount(MediaModelPolicyEditor, { props: { kind: 'video', model: wan, label: '万相 3.0', tiers: ['480p', '720p'], policy: prior } })
    await wrapper.get(field('480p', 'included')).setValue(false)
    expect(wrapper.find(field('480p', 'amount')).exists()).toBe(false)
    expect(updateMediaStudioModelPolicy).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledOnce()
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledWith({
      expected_revision: prior.revision, kind: 'video', model: wan, policy: { disabled: false, official_prices: {} },
    })
    wrapper.unmount()
  })

  it('requires a verified public source and saves the Muse default in whole-video units', async () => {
    const props = { kind: 'video', model: 'muse-video', label: 'Muse', tiers: ['default'], policy: emptyPolicy } as const
    const expected = { disabled: false, official_prices: { default: { ...refPrice(0.93, 'video'), currency: 'USD' } } }
    vi.mocked(updateMediaStudioModelPolicy).mockResolvedValue({ revision: revision('b'), models: { image: {}, video: { 'muse-video': expected } } })
    const wrapper = mount(MediaModelPolicyEditor, { props })
    await wrapper.get(field('default', 'included')).setValue(true)
    await wrapper.get(field('default', 'amount')).setValue('0.93')
    await wrapper.get(field('default', 'currency')).setValue('USD')
    await wrapper.get(field('default', 'source_name')).setValue(source.source_name)
    await wrapper.get(field('default', 'source_url')).setValue('https://example.test/pricing?session=fixture')
    await wrapper.get(field('default', 'verified_on')).setValue(source.verified_on)
    expect(wrapper.get('legend').text()).toContain('每条')
    expect(wrapper.get('[role="alert"]').text()).toContain('公开 HTTPS')
    await wrapper.get('form').trigger('submit')
    expect(updateMediaStudioModelPolicy).not.toHaveBeenCalled()
    await wrapper.get(field('default', 'source_url')).setValue(source.source_url)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledOnce()
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledWith({
      kind: 'video', model: 'muse-video', expected_revision: emptyPolicy.revision, policy: expected,
    })
    wrapper.unmount()
  })

  it('saves video plaza delisted status, replacement model, and notice cutoff while rejecting self replacement', async () => {
    const savedPolicy = {
      disabled: false,
      official_prices: {},
      plaza_status: 'delisted' as const,
      replacement_model: 'seedance-2.6',
      plaza_notice_until: '2027-01-05',
    }
    vi.mocked(updateMediaStudioModelPolicy).mockResolvedValue({
      revision: revision('d'),
      models: { image: {}, video: { 'seedance-2.5': savedPolicy } },
    })
    const wrapper = mount(MediaModelPolicyEditor, {
      props: {
        kind: 'video',
        model: 'seedance-2.5',
        label: 'Seedance 2.5',
        tiers: ['720p'],
        policy: emptyPolicy,
        replacementOptions: ['seedance-2.6', 'seedance-2.5'],
      },
    })

    expect(wrapper.find('[data-testid="video-plaza-lifecycle-section"]').exists()).toBe(true)
    await wrapper.get('[data-field="plaza_status"]').setValue('delisted')
    await wrapper.get('[data-field="replacement_model"]').setValue('seedance-2.5')
    expect(wrapper.get('[role="alert"]').text()).toContain('不能与当前模型相同')
    expect(wrapper.get<HTMLButtonElement>('button[type="submit"]').element.disabled).toBe(true)

    await wrapper.get('[data-field="replacement_model"]').setValue('seedance-2.6')
    await wrapper.get('[data-field="plaza_notice_until"]').setValue('2027-01-05')
    expect(wrapper.get<HTMLButtonElement>('button[type="submit"]').element.disabled).toBe(false)

    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(updateMediaStudioModelPolicy).toHaveBeenCalledWith({
      kind: 'video',
      model: 'seedance-2.5',
      expected_revision: emptyPolicy.revision,
      policy: savedPolicy,
    })
    wrapper.unmount()
  })

  it('does not show the video plaza lifecycle section for image models', () => {
    const wrapper = mount(MediaModelPolicyEditor, {
      props: { kind: 'image', model: 'wan2.7-image', label: 'Wan 2.7', tiers: ['1K'], policy: emptyPolicy },
    })
    expect(wrapper.find('[data-testid="video-plaza-lifecycle-section"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
