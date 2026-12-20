import { watch } from 'vue'
import { useI18n } from 'vue-i18n'

/**
 * Watches the active UI locale while the calling component is mounted,
 * allowing views with backend-localized fields to refresh data silently
 * in place without triggering a full-page reload.
 */
export function useLocaleChange(callback: (nextLocale: string, prevLocale: string) => void): void {
  const i18nContext = useI18n()
  const localeRef = i18nContext?.locale
  if (!localeRef) return

  watch(
    () => String(localeRef.value || ''),
    (next, prev) => {
      if (next && prev && next !== prev) {
        callback(next, prev)
      }
    },
  )
}
