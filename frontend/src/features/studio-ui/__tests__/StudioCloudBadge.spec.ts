import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import StudioCloudBadge from '../StudioCloudBadge.vue'
import { clearCachedCloudUsage, formatStorageBytes, formatStorageQuotaMB, mediaCloudAPI, mediaCloudUsagePercent } from '@/api/mediaCloud'

describe('mediaCloud formatting helpers', () => {
  it('formats byte sizes and quota MB cleanly', () => {
    expect(formatStorageBytes(0)).toBe('0 MB')
    expect(formatStorageBytes(512 * 1024)).toBe('512 KB')
    expect(formatStorageBytes(128 * 1024 * 1024)).toBe('128 MB')
    expect(formatStorageBytes(1.5 * 1024 * 1024 * 1024)).toBe('1.5 GB')
    expect(formatStorageQuotaMB(512)).toBe('512 MB')
    expect(formatStorageQuotaMB(2048)).toBe('2 GB')
    expect(mediaCloudUsagePercent({ used_bytes: 900, quota_bytes: 1000 })).toBe(90)
  })
})

describe('StudioCloudBadge', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    clearCachedCloudUsage()
  })

  it('renders compact quota pill and expands breakdown popover on click', async () => {
    vi.spyOn(mediaCloudAPI, 'usage').mockResolvedValue({
      membership_level: 2,
      quota_mb: 2048,
      quota_bytes: 2048 * 1024 * 1024,
      retention_days: 30,
      used_bytes: 1740 * 1024 * 1024,
      image_bytes: 740 * 1024 * 1024,
      video_bytes: 1000 * 1024 * 1024,
      image_count: 14,
      video_count: 6,
      archive_enabled: true,
    })

    const wrapper = mount(StudioCloudBadge, {
      props: { userId: 7 },
      global: { stubs: { RouterLink: { template: '<a :href="to"><slot /></a>', props: ['to'] } } },
    })
    expect(wrapper.get('.wb-skel-pill').attributes('aria-hidden')).toBe('true')
    expect(wrapper.find('button').exists()).toBe(false)
    await flushPromises()

    const pill = wrapper.get('button.studio-cloud-pill')
    expect(pill.text()).toContain('1.7 GB / 2 GB')
    expect(pill.classes()).toContain('is-warn')

    await pill.trigger('click')
    await flushPromises()

    const dialog = wrapper.get('[role="dialog"]')
    expect(dialog.text()).toContain('保留 30 天')
    expect(dialog.text()).toContain('14 组')
    expect(dialog.text()).toContain('6 条')
    expect(dialog.text()).toContain('升级会员扩容')
    wrapper.unmount()
    vi.mocked(mediaCloudAPI.usage).mockReturnValue(new Promise(() => {}))
    const next = mount(StudioCloudBadge, { props: { userId: 7 } })
    expect(next.text()).toContain('1.7 GB / 2 GB')
    expect(mediaCloudAPI.usage).toHaveBeenCalledTimes(3)
    await next.setProps({ userId: 8 })
    expect(next.find('.wb-skel-pill').exists()).toBe(true)
    expect(next.text()).not.toContain('1.7 GB')
    next.unmount()
  })

  it('stays hidden cleanly when endpoint is unavailable', async () => {
    vi.spyOn(mediaCloudAPI, 'usage').mockRejectedValue(new Error('network error'))
    const wrapper = mount(StudioCloudBadge, { props: { userId: 7 } })
    await flushPromises()
    expect(wrapper.find('button.studio-cloud-pill').exists()).toBe(false)
  })
})
