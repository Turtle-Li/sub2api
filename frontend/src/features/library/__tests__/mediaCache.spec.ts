import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { cacheLibraryMeta, readLibraryMeta } from '../listCache'
import { authedImage, clearLibraryMediaCache, markImageLoaded, wasImageLoaded } from '../mediaCache'
import LibraryLiveTile from '../LibraryLiveTile.vue'
import LibraryMedia from '../LibraryMedia.vue'

const src = '/api/v1/library/media/cover.jpg'
const direct = 'https://cdn.example.test/cover.jpg'
const revoke = vi.fn()
let counter = 0

describe('library media ownership', () => {
  beforeEach(() => {
    counter = 0
    revoke.mockClear()
    setActivePinia(createPinia())
    localStorage.setItem('auth_user', JSON.stringify({ id: 11 }))
    vi.spyOn(apiClient, 'get').mockResolvedValue({ data: new Blob(['image']) })
    vi.stubGlobal('URL', class extends URL {
      static createObjectURL() { return 'blob:library-' + ++counter }
      static revokeObjectURL = revoke
    })
  })
  afterEach(() => {
    clearLibraryMediaCache()
    localStorage.removeItem('auth_user')
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('直链 800 个，已访问项移到队尾', () => {
    for (let i = 0; i < 800; i++) markImageLoaded(String(i))
    expect(wasImageLoaded('0')).toBe(true)
    markImageLoaded('800')
    expect(wasImageLoaded('1')).toBe(false)
    expect(wasImageLoaded('0')).toBe(true)
  })

  it('只缓存 120 张代理图片，复用并发请求，按用户隔离，逐出即回收', async () => {
    const first = authedImage(src)
    expect(authedImage(src)).toBe(first)
    expect(await first).toBe('blob:library-1')
    for (let i = 1; i < 120; i++) await authedImage(src + i)
    expect(authedImage(src)).toBe('blob:library-1')
    await authedImage(src + 120)
    expect(revoke.mock.calls).toEqual([['blob:library-2']])
    localStorage.setItem('auth_user', JSON.stringify({ id: 22 }))
    expect(await authedImage(src)).toBe('blob:library-122')
    clearLibraryMediaCache()
    expect(revoke).toHaveBeenCalledTimes(122)
  })

  it('切号、登出和跨标签页清除同时释放列表与图片，迟到请求不可重新写入', async () => {
    const auth = useAuthStore()
    auth.user = { id: 11 } as NonNullable<typeof auth.user>
    await authedImage(src)
    markImageLoaded(direct)
    cacheLibraryMeta(11, { enabled: true, counts: {} })
    auth.user = { ...auth.user, id: 22 }
    expect(readLibraryMeta(11)).toBeUndefined()
    expect(wasImageLoaded(direct)).toBe(false)
    expect(revoke).toHaveBeenCalledWith('blob:library-1')
    localStorage.setItem('auth_user', JSON.stringify({ id: 22 }))
    await authedImage(src)
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_user', oldValue: '{"id":22}', newValue: null }))
    expect(revoke).toHaveBeenCalledWith('blob:library-2')
    const late = authedImage(src)
    auth.user = null
    await expect(late).rejects.toThrow('session changed')
    expect(revoke).toHaveBeenCalledWith('blob:library-3')
    auth.$dispose()
  })

  it('两种组件共享代理图，卸载保留静态帧，视频 Blob 独立回收', async () => {
    const first = mount(LibraryMedia, { props: { src } })
    await flushPromises()
    await first.get('img').trigger('load')
    first.unmount()
    const tile = mount(LibraryLiveTile, { props: { poster: src } })
    expect(tile.get('img').classes()).toContain('is-instant')
    expect(tile.get('img').attributes('src')).toBe('blob:library-1')
    tile.unmount()
    const restored = mount(LibraryMedia, { props: { src } })
    expect(restored.get('img').classes()).toContain('is-instant')
    expect(restored.find('.lib-media-skeleton').exists()).toBe(false)
    restored.unmount()
    expect(apiClient.get).toHaveBeenCalledTimes(1)
    expect(revoke).not.toHaveBeenCalled()
    const video = mount(LibraryMedia, { props: { src: '/media/test.mp4', kind: 'video', poster: src } })
    await flushPromises()
    expect(video.get('video').attributes('poster')).toBe('blob:library-1')
    video.unmount()
    expect(revoke.mock.calls).toEqual([['blob:library-2']])
  })

  it('ASO 与指南图再次挂载和浏览器已解码时首帧直显', async () => {
    const first = mount(LibraryMedia, { props: { src: direct } })
    await first.get('img').trigger('load')
    first.unmount()
    const restored = mount(LibraryMedia, { props: { src: direct } })
    expect(restored.get('img').classes()).toContain('is-instant')
    restored.unmount()
    vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(true)
    vi.spyOn(HTMLImageElement.prototype, 'naturalWidth', 'get').mockReturnValue(10)
    const cached = mount(LibraryMedia, { props: { src: direct + '?cached' } })
    await nextTick()
    expect(cached.get('img').classes()).toContain('is-instant')
    cached.unmount()
  })
})
