import { computed, getCurrentInstance, onBeforeUnmount, onMounted, ref } from 'vue'

export type UserUiVersion = 'classic' | 'next'

export const USER_UI_VERSION_STORAGE_KEY = 'tr_user_ui_version'

/**
 * Single switch to graduate the new UI to default once validated in production:
 * - Set `VITE_DEFAULT_USER_UI_VERSION=next` in env (or change fallback below to `'next'`).
 * - Users can still toggle back and forth at any time via the header/user menu or `?ui=classic|next`.
 */
export const DEFAULT_USER_UI_VERSION: UserUiVersion =
  import.meta.env.VITE_DEFAULT_USER_UI_VERSION === 'classic' ? 'classic' : 'next'

function parseUiVersion(raw: string | null | undefined): UserUiVersion | null {
  if (raw === 'next' || raw === 'classic') return raw
  return null
}

function readUrlOverride(): UserUiVersion | null {
  if (typeof window === 'undefined') return null
  try {
    const params = new URLSearchParams(window.location.search)
    return parseUiVersion(params.get('ui'))
  } catch {
    return null
  }
}

function readStoredVersion(): UserUiVersion | null {
  if (typeof window === 'undefined') return null
  try {
    return parseUiVersion(window.localStorage?.getItem(USER_UI_VERSION_STORAGE_KEY))
  } catch {
    return null
  }
}

function resolveInitialUiVersion(): UserUiVersion {
  const fromUrl = readUrlOverride()
  if (fromUrl) {
    try {
      window.localStorage?.setItem(USER_UI_VERSION_STORAGE_KEY, fromUrl)
    } catch {
      // Ignore storage failures (private mode / restricted sandbox)
    }
    return fromUrl
  }
  return readStoredVersion() ?? DEFAULT_USER_UI_VERSION
}

function applyThemeForUiVersion(version: UserUiVersion): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return
  const savedTheme = (() => {
    try {
      return window.localStorage?.getItem('theme')
    } catch {
      return null
    }
  })()

  if (version === 'next' && !window.location.pathname.startsWith('/admin')) {
    // New user workspace UI uses an always-dark studio aesthetic (like Jimeng)
    // so legacy light-mode preferences from Classic UI never break the dark shell.
    document.documentElement.classList.add('dark')
    return
  }

  // Classic UI & /admin restore the standard user/system light-dark preference
  if (savedTheme === 'dark') {
    document.documentElement.classList.add('dark')
  } else if (savedTheme === 'light') {
    document.documentElement.classList.remove('dark')
  } else {
    const prefersDark =
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-color-scheme: dark)').matches
    document.documentElement.classList.toggle('dark', prefersDark)
  }
}

const currentVersion = ref<UserUiVersion>(resolveInitialUiVersion())
let initialized = false

function ensureInitialized() {
  if (initialized) return
  initialized = true
  currentVersion.value = resolveInitialUiVersion()
}

export function setUserUiVersion(version: UserUiVersion): void {
  currentVersion.value = version
  initialized = true
  if (typeof window !== 'undefined') {
    try {
      window.localStorage?.setItem(USER_UI_VERSION_STORAGE_KEY, version)
    } catch {
      // Ignore storage errors
    }
  }
  applyThemeForUiVersion(version)
}

export function toggleUserUiVersion(): UserUiVersion {
  const next: UserUiVersion = currentVersion.value === 'next' ? 'classic' : 'next'
  setUserUiVersion(next)
  return next
}

/** Test-only helper to reset shared module state between test cases. */
export function __resetUserUiVersionForTest(override?: UserUiVersion): void {
  initialized = false
  currentVersion.value = override ?? resolveInitialUiVersion()
  initialized = true
}

export function useUserUiVersion() {
  ensureInitialized()

  const isNextUi = computed(() => currentVersion.value === 'next')
  const isClassicUi = computed(() => currentVersion.value === 'classic')

  const handleStorage = (event: StorageEvent) => {
    if (event.key !== USER_UI_VERSION_STORAGE_KEY) return
    const next = parseUiVersion(event.newValue) ?? DEFAULT_USER_UI_VERSION
    if (next !== currentVersion.value) {
      currentVersion.value = next
      applyThemeForUiVersion(next)
    }
  }

  if (getCurrentInstance()) {
    onMounted(() => {
      const fromUrl = readUrlOverride()
      if (fromUrl && fromUrl !== currentVersion.value) {
        setUserUiVersion(fromUrl)
      }
      if (typeof window !== 'undefined') {
        window.addEventListener('storage', handleStorage)
      }
    })

    onBeforeUnmount(() => {
      if (typeof window !== 'undefined') {
        window.removeEventListener('storage', handleStorage)
      }
    })
  }

  return {
    uiVersion: currentVersion,
    isNextUi,
    isClassicUi,
    setUserUiVersion,
    toggleUserUiVersion,
  }
}
