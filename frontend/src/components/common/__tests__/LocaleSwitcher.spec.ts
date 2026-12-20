import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import LocaleSwitcher from '../LocaleSwitcher.vue'

const { setLocale } = vi.hoisted(() => ({ setLocale: vi.fn() }))

vi.mock('@/i18n', () => ({
  setLocale,
  availableLocales: [
    { code: 'en', name: 'English', flag: '🇺🇸' },
    { code: 'zh', name: '中文', flag: '🇨🇳' },
  ],
}))

vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' } }) }))

const reload = vi.fn()

const mountSwitcher = (props: { reloadOnChange?: boolean; tone?: 'auto' | 'dark'; size?: 'sm' | 'md' | 'lg' } = {}) =>
  mount(LocaleSwitcher, { props })

describe('LocaleSwitcher', () => {
  beforeEach(() => {
    setLocale.mockReset().mockResolvedValue(undefined)
    reload.mockReset()
    vi.stubGlobal('location', { ...window.location, reload })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('renders a segmented 中 / EN pill without flag emojis', () => {
    const wrapper = mountSwitcher()
    const buttons = wrapper.findAll('button')

    expect(buttons.map((b) => b.text())).toEqual(['中', 'EN'])
    expect(wrapper.text()).not.toContain('🇨🇳')
    expect(wrapper.text()).not.toContain('🇺🇸')
    expect(wrapper.get('[data-test="locale-option-zh"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-test="locale-option-en"]').attributes('aria-pressed')).toBe('false')
  })

  it('switches locale seamlessly in place without reloading the page by default', async () => {
    const wrapper = mountSwitcher({ tone: 'dark', size: 'lg' })

    await wrapper.get('[data-test="locale-option-en"]').trigger('click')
    await flushPromises()

    expect(setLocale).toHaveBeenCalledWith('en')
    expect(reload).not.toHaveBeenCalled()
  })

  it('still supports opt-in full-page reload when reloadOnChange is explicitly true', async () => {
    const wrapper = mountSwitcher({ reloadOnChange: true })

    await wrapper.get('[data-test="locale-option-en"]').trigger('click')
    await flushPromises()

    expect(setLocale).toHaveBeenCalledWith('en')
    expect(reload).toHaveBeenCalledTimes(1)
    expect(setLocale.mock.invocationCallOrder[0]).toBeLessThan(reload.mock.invocationCallOrder[0])
  })

  it('does nothing when the current language segment is clicked again', async () => {
    const wrapper = mountSwitcher()

    await wrapper.get('[data-test="locale-option-zh"]').trigger('click')
    await flushPromises()

    expect(setLocale).not.toHaveBeenCalled()
    expect(reload).not.toHaveBeenCalled()
  })
})
