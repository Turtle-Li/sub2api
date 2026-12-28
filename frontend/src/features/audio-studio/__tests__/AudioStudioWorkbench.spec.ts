import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { shallowMount } from '@vue/test-utils'
import { clearStudioSession } from '@/features/studio-ui/sessionCache'
import AudioStudioWorkbench from '../AudioStudioWorkbench.vue'

const auth = vi.hoisted(() => ({ user: { id: 1 } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))

const api = vi.hoisted(() => ({
  catalog: vi.fn(),
  listAssets: vi.fn(),
  fetchAssetBlobUrl: vi.fn(),
  deleteAsset: vi.fn(),
}))

vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({}) }))
vi.mock('@/features/creative-canvas/audioApi', () => ({ audioStudioApi: api }))
vi.mock('@/features/character-cards/handoff', () => ({ consumeCharacterWorkbenchHandoff: () => null }))

const revoke = vi.fn()
const processing = { id: 'busy', status: 'processing' }
const completed = (id: string) => ({ id, status: 'completed', duration_ms: 5000 })
let visibility: DocumentVisibilityState

function changeVisibility(value: DocumentVisibilityState) {
  visibility = value
  document.dispatchEvent(new Event('visibilitychange'))
}

function mountWorkbench() {
  return shallowMount(AudioStudioWorkbench, { global: { stubs: { RouterLink: true } } })
}

beforeEach(() => {
  clearStudioSession()
  auth.user.id = 1
  vi.useFakeTimers()
  vi.resetAllMocks()
  visibility = 'visible'
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility)
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  vi.stubGlobal('URL', class extends URL { static revokeObjectURL = revoke })
  vi.stubGlobal('Audio', class {
    addEventListener = vi.fn()
    removeAttribute = vi.fn()
    play = vi.fn().mockResolvedValue(undefined)
    pause = vi.fn()
    load = vi.fn()
  })
  api.catalog.mockResolvedValue({})
  api.listAssets.mockResolvedValue([processing])
  api.fetchAssetBlobUrl.mockImplementation(async (id: string) => 'blob:' + id)
  api.deleteAsset.mockResolvedValue(undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('AudioStudioWorkbench asset lifecycle', () => {
  it('reserves the balance and revalidates the cached catalog only for its owner', async () => {
    api.catalog.mockResolvedValueOnce({ user_balance: 45 })
    const first = mountWorkbench()
    expect(first.get('.as-balance-pill.wb-skel').attributes('aria-hidden')).toBe('true')
    await vi.advanceTimersByTimeAsync(0)
    first.unmount()
    api.catalog.mockReturnValue(new Promise(() => {}))
    const warm = mountWorkbench()
    expect(warm.get('.as-balance-pill').text()).toContain('45.00')
    expect(api.catalog).toHaveBeenCalledTimes(2)
    warm.unmount()
    auth.user.id = 2
    const other = mountWorkbench()
    expect(other.find('.as-balance-pill.wb-skel').exists()).toBe(true)
    other.unmount()
  })

  it('polls only after completion, backs off to 60s and resumes at six seconds', async () => {
    let finish!: (items: unknown[]) => void
    api.listAssets.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountWorkbench()
    await vi.advanceTimersByTimeAsync(30000)
    await (wrapper.vm as any).loadAssets()
    expect(api.listAssets).toHaveBeenCalledTimes(1)
    finish([processing])
    for (const [index, delay] of [6000, 12000, 24000, 48000, 60000, 60000].entries()) {
      if (index < 5) api.listAssets.mockRejectedValueOnce(new Error('offline'))
      await vi.advanceTimersByTimeAsync(delay - 1)
      expect(api.listAssets).toHaveBeenCalledTimes(index + 1)
      await vi.advanceTimersByTimeAsync(1)
      expect(api.listAssets).toHaveBeenCalledTimes(index + 2)
    }
    api.listAssets.mockResolvedValueOnce([completed('busy')])
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.listAssets).toHaveBeenCalledTimes(8)
    await vi.advanceTimersByTimeAsync(60000)
    expect(api.listAssets).toHaveBeenCalledTimes(8)
    expect(api.catalog).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('aborts hidden reads, resumes once and never schedules after unmount', async () => {
    let finish!: (items: unknown[]) => void
    api.listAssets.mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountWorkbench()
    changeVisibility('hidden')
    expect(api.listAssets.mock.calls[0][1].aborted).toBe(true)
    finish([processing])
    await vi.advanceTimersByTimeAsync(120000)
    expect(api.listAssets).toHaveBeenCalledTimes(1)
    changeVisibility('visible')
    expect(api.listAssets).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    expect(api.listAssets.mock.calls[1][1].aborted).toBe(true)
    finish([processing])
    changeVisibility('visible')
    await vi.advanceTimersByTimeAsync(120000)
    expect(api.listAssets).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('evicts the least recently played URL and revokes deleted and remaining URLs once', async () => {
    const wrapper = mountWorkbench()
    const vm = wrapper.vm as any
    for (let id = 0; id < 16; id++) await vm.togglePlay(completed(String(id)))
    await vm.togglePlay(completed('0'))
    expect(api.fetchAssetBlobUrl).toHaveBeenCalledTimes(16)
    await vm.togglePlay(completed('16'))
    expect(revoke.mock.calls).toEqual([['blob:1']])
    await vm.deleteAsset(completed('16'))
    expect(revoke).toHaveBeenLastCalledWith('blob:16')
    wrapper.unmount()
    expect(revoke).toHaveBeenCalledTimes(17)
    expect(new Set(revoke.mock.calls.map(([url]) => url)).size).toBe(17)
  })

  it.each(['unmount', 'delete'])('revokes a late playback blob after %s', async (action) => {
    let finish!: (url: string) => void
    api.fetchAssetBlobUrl.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountWorkbench()
    const vm = wrapper.vm as any
    const playing = vm.togglePlay(completed('late'))
    if (action === 'delete') await vm.deleteAsset(completed('late'))
    else wrapper.unmount()
    expect(api.fetchAssetBlobUrl.mock.calls[0][1].aborted).toBe(true)
    finish('blob:late')
    await playing
    expect(revoke).toHaveBeenCalledWith('blob:late')
    if (action === 'delete') wrapper.unmount()
    expect(revoke).toHaveBeenCalledTimes(1)
  })
})
