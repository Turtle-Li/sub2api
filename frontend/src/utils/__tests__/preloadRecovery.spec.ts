import { describe, expect, it, vi } from 'vitest'
import {
  attemptChunkErrorReload,
  CHUNK_RELOAD_COOLDOWN_MS,
  CHUNK_RELOAD_STORAGE_KEY,
  installVitePreloadErrorRecovery,
  isChunkLoadError,
} from '../preloadRecovery'

function createMemoryStorage(): Pick<Storage, 'getItem' | 'setItem'> {
  const store = new Map<string, string>()
  return {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, value)
    },
  }
}

describe('preloadRecovery', () => {
  it('detects Chrome, Safari, CSS preload, and webpack/vite chunk load errors', () => {
    expect(isChunkLoadError(new Error('Failed to fetch dynamically imported module: /assets/a.js'))).toBe(true)
    expect(isChunkLoadError(new Error('Importing a module script failed.'))).toBe(true)
    expect(isChunkLoadError(new Error('Unable to preload CSS for /assets/a.css'))).toBe(true)
    expect(isChunkLoadError(new Error('Loading chunk 42 failed'))).toBe(true)
    const err = new Error('boom')
    err.name = 'ChunkLoadError'
    expect(isChunkLoadError(err)).toBe(true)
    expect(isChunkLoadError(new Error('Network timeout'))).toBe(false)
    expect(isChunkLoadError(null)).toBe(false)
  })

  it('reloads once and suppresses repeat reloads within cooldown window', () => {
    const storage = createMemoryStorage()
    const reload = vi.fn()

    expect(attemptChunkErrorReload(storage, reload, 100_000)).toBe(true)
    expect(reload).toHaveBeenCalledTimes(1)
    expect(storage.getItem(CHUNK_RELOAD_STORAGE_KEY)).toBe('100000')

    // Within 10s cooldown -> must not loop
    expect(attemptChunkErrorReload(storage, reload, 100_000 + CHUNK_RELOAD_COOLDOWN_MS - 1)).toBe(false)
    expect(reload).toHaveBeenCalledTimes(1)

    // After cooldown expires -> allowed again
    expect(attemptChunkErrorReload(storage, reload, 100_000 + CHUNK_RELOAD_COOLDOWN_MS + 1)).toBe(true)
    expect(reload).toHaveBeenCalledTimes(2)
  })

  it('prevents default and reloads on vite:preloadError, and cleans up listener', () => {
    const storage = createMemoryStorage()
    const reload = vi.fn()
    const target = new EventTarget() as unknown as Pick<
      Window,
      'addEventListener' | 'removeEventListener'
    > &
      EventTarget

    const dispose = installVitePreloadErrorRecovery(target, storage, reload)

    const firstEvent = new Event('vite:preloadError', { cancelable: true })
    target.dispatchEvent(firstEvent)
    expect(firstEvent.defaultPrevented).toBe(true)
    expect(reload).toHaveBeenCalledTimes(1)

    // Immediate second event within cooldown should not trigger reload loop
    const secondEvent = new Event('vite:preloadError', { cancelable: true })
    target.dispatchEvent(secondEvent)
    expect(secondEvent.defaultPrevented).toBe(false)
    expect(reload).toHaveBeenCalledTimes(1)

    dispose()
  })
})
