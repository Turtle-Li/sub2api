import { onBeforeUnmount, onMounted, ref } from 'vue'

export type UserShellTheme = 'dark' | 'light'

function resolveUserShellTheme(): UserShellTheme {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return 'dark'
  }
  const saved = window.localStorage?.getItem('theme')
  if (saved === 'light' && !document.documentElement.classList.contains('dark')) {
    return 'light'
  }
  return 'dark'
}

/**
 * Resolves the user-shell color mode.
 * Style A defaults to dark theater unless the user explicitly selected light mode.
 */
export function useUserShellTheme() {
  const userTheme = ref<UserShellTheme>(resolveUserShellTheme())
  let observer: MutationObserver | null = null

  const sync = () => {
    userTheme.value = resolveUserShellTheme()
  }

  onMounted(() => {
    sync()
    if (typeof MutationObserver !== 'undefined' && typeof document !== 'undefined') {
      observer = new MutationObserver(sync)
      observer.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['class']
      })
    }
    window.addEventListener('storage', sync)
  })

  onBeforeUnmount(() => {
    observer?.disconnect()
    observer = null
    if (typeof window !== 'undefined') {
      window.removeEventListener('storage', sync)
    }
  })

  return { userTheme }
}
