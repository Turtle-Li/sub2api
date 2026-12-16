import { ref } from 'vue'

export type UserShellTheme = 'dark' | 'light'

/**
 * Resolves the user-shell color mode.
 * The Next user shell uses a unified studio dark palette for visual consistency
 * across the top navigation bar, aggregated workspace, and creative studios.
 */
export function useUserShellTheme() {
  const userTheme = ref<UserShellTheme>('dark')
  return { userTheme }
}
