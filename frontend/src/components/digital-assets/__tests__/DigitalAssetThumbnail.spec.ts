import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DigitalAssetThumbnail from '../DigitalAssetThumbnail.vue'

const { fetchItemBlobUrl, fetchAuthorizedBlobUrl } = vi.hoisted(() => ({
  fetchItemBlobUrl: vi.fn(),
  fetchAuthorizedBlobUrl: vi.fn(),
}))

vi.mock('@/api/digitalAsset', () => ({
  digitalAssetAPI: {
    fetchItemBlobUrl,
    fetchAuthorizedBlobUrl,
  },
}))

beforeEach(() => {
  vi.clearAllMocks()
  const urlObj = URL as unknown as Record<string, unknown>
  if (typeof URL.createObjectURL !== 'function') {
    urlObj.createObjectURL = vi.fn(() => 'blob:mock-url')
  }
  if (typeof URL.revokeObjectURL !== 'function') {
    urlObj.revokeObjectURL = vi.fn()
  }
  const globalObj = globalThis as unknown as Record<string, unknown>
  globalObj.IntersectionObserver = class {
    private cb: IntersectionObserverCallback
    constructor(cb: IntersectionObserverCallback) {
      this.cb = cb
    }
    observe() {
      this.cb([{ isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver)
    }
    disconnect() {}
    unobserve() {}
  }
})

describe('DigitalAssetThumbnail', () => {
  it('fetches authenticated image thumbnail preferring front/cover slot for turnaround assets', async () => {
    fetchItemBlobUrl.mockResolvedValue('blob:turnaround-front')

    const wrapper = mount(DigitalAssetThumbnail, {
      props: {
        asset: {
          id: 'da_ct_1',
          asset_type: 'character_turnaround',
          owner_space: 'personal',
          access_scope: 'personal',
          can_manage: true,
          can_share: true,
          name: '主播小夏三视图',
          tags: [],
          status: 'ready',
          source_kind: 'native',
          items: [
            { id: 12, slot: 'side', sort_order: 1, mime_type: 'image/png', byte_size: 2048, created_at: '', updated_at: '' },
            { id: 11, slot: 'front', sort_order: 0, mime_type: 'image/png', byte_size: 2048, created_at: '', updated_at: '' },
          ],
          created_at: '',
          updated_at: '',
        },
      },
    })

    await flushPromises()

    expect(fetchItemBlobUrl).toHaveBeenCalledWith('da_ct_1', 11)
    expect(wrapper.find('img').attributes('src')).toBe('blob:turnaround-front')
  })

  it('defers auto-downloading large >25MB video plates and renders video placeholder', async () => {
    const wrapper = mount(DigitalAssetThumbnail, {
      props: {
        asset: {
          id: 'da_dh_1',
          asset_type: 'digital_human_plate',
          owner_space: 'personal',
          access_scope: 'personal',
          can_manage: true,
          can_share: true,
          name: '高清数字人底片',
          tags: [],
          status: 'ready',
          source_kind: 'native',
          items: [
            { id: 21, slot: 'plate_video', sort_order: 0, mime_type: 'video/mp4', byte_size: 40 * 1024 * 1024, created_at: '', updated_at: '' },
          ],
          created_at: '',
          updated_at: '',
        },
      },
    })

    await flushPromises()

    expect(fetchItemBlobUrl).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('视频底片')
  })

  it('fetches authenticated ephemeral preview thumbnail via previewPath', async () => {
    fetchAuthorizedBlobUrl.mockResolvedValue('blob:ephemeral-thumb')

    const wrapper = mount(DigitalAssetThumbnail, {
      props: {
        previewPath: '/api/v1/image-studio/wallet/batches/b1/items/img_1/thumbnail',
        kind: 'image',
        compact: true,
      },
    })

    await flushPromises()

    expect(fetchAuthorizedBlobUrl).toHaveBeenCalledWith('/api/v1/image-studio/wallet/batches/b1/items/img_1/thumbnail')
    expect(wrapper.find('img').attributes('src')).toBe('blob:ephemeral-thumb')
  })
})
