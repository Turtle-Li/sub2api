import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AuthLayout from '../AuthLayout.vue'
import { AUTH_SHOWCASE_SLIDES } from '@/config/brandMedia'

const mockAppStore = {
  siteName: 'TTAPI',
  siteLogo: '',
  publicSettingsLoaded: true,
  cachedPublicSettings: { site_subtitle: '' },
  fetchPublicSettings: vi.fn(),
}

vi.mock('@/stores', () => ({
  useAppStore: () => mockAppStore,
}))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ locale: { value: 'zh' } }),
}))

describe('AuthLayout', () => {
  beforeEach(() => {
    window.localStorage.clear()
    document.documentElement.classList.remove('dark')
    vi.clearAllMocks()
  })

  it('always renders the next-gen split theater shell with no classic fallback or toggle', () => {
    window.localStorage.setItem('tr_user_ui_version', 'classic')
    window.localStorage.setItem('theme', 'light')

    const wrapper = mount(AuthLayout, {
      slots: {
        default: '<form data-test="login-slot">Login</form>',
        footer: '<div data-test="footer-slot">Footer</div>',
      },
      global: {
        stubs: {
          'router-link': { template: '<a><slot /></a>' },
        },
      },
    })

    expect(wrapper.find('[data-test="auth-next-shell"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="auth-classic-shell"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="auth-ui-version-toggle"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="login-slot"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="footer-slot"]').exists()).toBe(true)
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(AUTH_SHOWCASE_SLIDES).toHaveLength(4)
    expect(AUTH_SHOWCASE_SLIDES.every((s) => s.type === 'video' && Boolean(s.video) && Boolean(s.poster))).toBe(true)
    wrapper.unmount()
  })
})
