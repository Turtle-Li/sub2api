import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  DEFAULT_USER_UI_VERSION,
  USER_UI_VERSION_STORAGE_KEY,
  __resetUserUiVersionForTest,
  setUserUiVersion,
  toggleUserUiVersion,
  useUserUiVersion,
} from '../useUserUiVersion'

describe('useUserUiVersion', () => {
  beforeEach(() => {
    window.localStorage.clear()
    document.documentElement.classList.remove('dark')
    window.history.replaceState({}, '', '/')
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: false } as MediaQueryList)
    __resetUserUiVersionForTest()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('defaults to classic UI during gradual rollout when no preference is stored', () => {
    expect(DEFAULT_USER_UI_VERSION).toBe('classic')
    const { uiVersion, isClassicUi, isNextUi } = useUserUiVersion()
    expect(uiVersion.value).toBe('classic')
    expect(isClassicUi.value).toBe(true)
    expect(isNextUi.value).toBe(false)
  })

  it('persists toggle between classic and next and restores theme on classic return', () => {
    const { uiVersion, isNextUi } = useUserUiVersion()

    // Switch to new UI: applies dark charcoal by default when user has no saved light preference
    const next1 = toggleUserUiVersion()
    expect(next1).toBe('next')
    expect(uiVersion.value).toBe('next')
    expect(isNextUi.value).toBe(true)
    expect(window.localStorage.getItem(USER_UI_VERSION_STORAGE_KEY)).toBe('next')
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    // Switch back to classic UI: restores light mode when system prefers light & no saved theme
    const next2 = toggleUserUiVersion()
    expect(next2).toBe('classic')
    expect(uiVersion.value).toBe('classic')
    expect(isNextUi.value).toBe(false)
    expect(window.localStorage.getItem(USER_UI_VERSION_STORAGE_KEY)).toBe('classic')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('forces unified dark mode in next UI even if classic saved light, and restores light on classic return', () => {
    window.localStorage.setItem('theme', 'light')
    setUserUiVersion('next')
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    setUserUiVersion('classic')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('respects explicit saved dark theme when returning to classic UI', () => {
    window.localStorage.setItem('theme', 'dark')
    setUserUiVersion('next')
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    setUserUiVersion('classic')
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })

  it('supports URL query override ?ui=next and persists it', () => {
    window.history.replaceState({}, '', '/dashboard?ui=next')
    __resetUserUiVersionForTest()
    const { uiVersion, isNextUi } = useUserUiVersion()
    expect(uiVersion.value).toBe('next')
    expect(isNextUi.value).toBe(true)
    expect(window.localStorage.getItem(USER_UI_VERSION_STORAGE_KEY)).toBe('next')
  })
})
