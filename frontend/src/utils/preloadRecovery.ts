export const CHUNK_RELOAD_STORAGE_KEY = 'chunk_reload_attempted'
export const CHUNK_RELOAD_COOLDOWN_MS = 10_000

const CHUNK_ERROR_PATTERNS = [
  'Failed to fetch dynamically imported module',
  'Importing a module script failed',
  'Unable to preload CSS',
  'Loading chunk',
  'Loading CSS chunk',
]

export function isChunkLoadError(error: unknown): boolean {
  if (!error || typeof error !== 'object') {
    return false
  }
  const maybeError = error as { name?: unknown; message?: unknown }
  if (maybeError.name === 'ChunkLoadError') {
    return true
  }
  const message = typeof maybeError.message === 'string' ? maybeError.message : ''
  return CHUNK_ERROR_PATTERNS.some((pattern) => message.includes(pattern))
}

export function attemptChunkErrorReload(
  storage: Pick<Storage, 'getItem' | 'setItem'> | null | undefined = typeof sessionStorage !==
  'undefined'
    ? sessionStorage
    : null,
  reload: () => void = () => window.location.reload(),
  now: number = Date.now(),
): boolean {
  let lastReloadRaw: string | null = null
  try {
    lastReloadRaw = storage?.getItem(CHUNK_RELOAD_STORAGE_KEY) ?? null
  } catch {
    lastReloadRaw = null
  }

  const lastReload = lastReloadRaw ? Number.parseInt(lastReloadRaw, 10) : Number.NaN
  if (!Number.isNaN(lastReload) && now - lastReload <= CHUNK_RELOAD_COOLDOWN_MS) {
    return false
  }

  try {
    storage?.setItem(CHUNK_RELOAD_STORAGE_KEY, String(now))
  } catch {
    // Ignore storage quota/privacy-mode errors and still attempt one reload.
  }
  reload()
  return true
}

/**
 * Registers a handler for Vite's `vite:preloadError` event so dynamic chunk or
 * CSS preload failures triggered outside vue-router (e.g. async modals, charts,
 * or entry preloads after a release) automatically reload once instead of
 * throwing an uncaught error and rendering a blank screen.
 */
export function installVitePreloadErrorRecovery(
  target: Pick<Window, 'addEventListener' | 'removeEventListener'> | null | undefined =
    typeof window !== 'undefined' ? window : null,
  storage?: Pick<Storage, 'getItem' | 'setItem'> | null,
  reload?: () => void,
): () => void {
  if (!target) {
    return () => {}
  }

  const handler = (event: Event) => {
    const reloaded = attemptChunkErrorReload(storage, reload)
    if (reloaded) {
      event.preventDefault()
    }
  }

  target.addEventListener('vite:preloadError', handler)
  return () => target.removeEventListener('vite:preloadError', handler)
}
