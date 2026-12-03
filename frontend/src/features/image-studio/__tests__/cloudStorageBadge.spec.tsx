import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mediaCloudAPI, type UserMediaCloudUsage } from '@/api/mediaCloud'
import { CloudStorageBadge } from '../CloudStorageBadge'

vi.mock('@/api/mediaCloud', async original => ({
  ...await original<typeof import('@/api/mediaCloud')>(),
  mediaCloudAPI: {
    usage: vi.fn(),
  },
}))

vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)

const sampleUsage: UserMediaCloudUsage = {
  membership_level: 1,
  quota_mb: 500,
  quota_bytes: 500 * 1024 * 1024,
  retention_days: 7,
  used_bytes: 25 * 1024 * 1024,
  image_bytes: 20 * 1024 * 1024,
  video_bytes: 5 * 1024 * 1024,
  image_count: 3,
  video_count: 1,
  archive_enabled: true,
}

describe('CloudStorageBadge', () => {
  let cleanup = () => {}

  beforeEach(() => {
    vi.clearAllMocks()
  })

  afterEach(() => {
    cleanup()
    cleanup = () => {}
  })

  it('renders storage pill and popover after media cloud usage resolves', async () => {
    vi.mocked(mediaCloudAPI.usage).mockResolvedValue(sampleUsage)
    const onOpenMembership = vi.fn()
    const host = document.createElement('div')
    document.body.append(host)
    const root = createRoot(host)
    cleanup = () => {
      act(() => root.unmount())
      host.remove()
    }

    await act(async () => {
      root.render(<CloudStorageBadge userId={7} refreshKey={0} onOpenMembership={onOpenMembership} />)
    })

    expect(mediaCloudAPI.usage).toHaveBeenCalledWith(7)
    const pill = host.querySelector<HTMLButtonElement>('button.studio-cloud-pill')
    expect(pill).not.toBeNull()
    expect(pill?.textContent).toContain('25 MB / 500 MB')

    await act(async () => {
      pill?.click()
    })

    const dialog = host.querySelector<HTMLElement>('[role="dialog"]')
    expect(dialog).not.toBeNull()
    expect(dialog?.textContent).toContain('保留 7 天')
    expect(dialog?.textContent).toContain('3 组 · 20 MB')
    expect(dialog?.textContent).toContain('1 条 · 5 MB')

    const upgrade = host.querySelector<HTMLButtonElement>('button.studio-cloud-upgrade')
    expect(upgrade).not.toBeNull()
    await act(async () => {
      upgrade?.click()
    })
    expect(onOpenMembership).toHaveBeenCalledTimes(1)
    expect(host.querySelector('[role="dialog"]')).toBeNull()
  })

  it('reloads usage when refreshKey changes', async () => {
    vi.mocked(mediaCloudAPI.usage).mockResolvedValue(sampleUsage)
    const host = document.createElement('div')
    document.body.append(host)
    const root = createRoot(host)
    cleanup = () => {
      act(() => root.unmount())
      host.remove()
    }

    await act(async () => {
      root.render(<CloudStorageBadge userId={7} refreshKey={0} />)
    })
    expect(mediaCloudAPI.usage).toHaveBeenCalledTimes(1)

    await act(async () => {
      root.render(<CloudStorageBadge userId={7} refreshKey={1} />)
    })
    expect(mediaCloudAPI.usage).toHaveBeenCalledTimes(2)
  })
})
