import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import LoginView from '@/views/auth/LoginView.vue'
import zhLocale from '@/i18n/locales/zh'
import enLocale from '@/i18n/locales/en'

const {
  getPublicSettingsMock,
  pushMock,
  loginMock,
  login2FAMock,
  showErrorMock,
  localeRef
} = vi.hoisted(() => ({
  getPublicSettingsMock: vi.fn(),
  pushMock: vi.fn(),
  loginMock: vi.fn(),
  login2FAMock: vi.fn(),
  showErrorMock: vi.fn(),
  localeRef: { value: 'zh' as 'zh' | 'en' }
}))

function translateKey(messages: Record<string, any>, key: string): string {
  const parts = key.split('.')
  let cur: any = messages
  for (const part of parts) {
    if (cur && typeof cur === 'object' && part in cur) {
      cur = cur[part]
    } else {
      return key
    }
  }
  return typeof cur === 'string' ? cur : key
}

const publicSettings = {
  registration_enabled: true,
  turnstile_enabled: false,
  turnstile_site_key: '',
  tencent_captcha_enabled: false,
  tencent_captcha_app_id: '',
  aliyun_captcha_enabled: false,
  aliyun_captcha_scene_id: '',
  aliyun_captcha_prefix: '',
  linuxdo_oauth_enabled: false,
  dingtalk_oauth_enabled: false,
  wechat_oauth_enabled: false,
  backend_mode_enabled: false,
  oidc_oauth_enabled: false,
  oidc_oauth_provider_name: 'OIDC',
  github_oauth_enabled: false,
  google_oauth_enabled: false,
  password_reset_enabled: false,
  passkey_enabled: false,
  login_agreement_enabled: false,
  login_agreement_documents: []
}

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: pushMock,
    currentRoute: { value: { query: {} } }
  })
}))

vi.mock('vue-i18n', () => ({
  createI18n: () => ({
    global: {
      t: (key: string) => key
    }
  }),
  useI18n: () => ({
    t: (key: string) =>
      translateKey(localeRef.value === 'zh' ? zhLocale : enLocale, key)
  })
}))

vi.mock('@/stores', () => ({
  useAuthStore: () => ({
    login: (...args: unknown[]) => loginMock(...args),
    loginWithPasskey: vi.fn(),
    login2FA: (...args: unknown[]) => login2FAMock(...args)
  }),
  useAppStore: () => ({
    showError: (...args: unknown[]) => showErrorMock(...args),
    showSuccess: vi.fn(),
    showWarning: vi.fn()
  })
}))

vi.mock('@/api/auth', () => ({
  buildOAuthLoginStartURL: vi.fn(),
  getPublicSettings: (...args: unknown[]) => getPublicSettingsMock(...args),
  isTotp2FARequired: vi.fn(() => false),
  isWeChatWebOAuthEnabled: vi.fn(() => false),
  startOAuthLogin: vi.fn()
}))

function mountLogin() {
  return mount(LoginView, {
    global: {
      stubs: {
        AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
        DingTalkOAuthSection: true,
        EmailOAuthButtons: true,
        Icon: true,
        LinuxDoOAuthSection: true,
        LoginAgreementPrompt: true,
        OidcOAuthSection: true,
        RouterLink: { template: '<a><slot /></a>' },
        TotpLoginModal: true,
        TurnstileWidget: true,
        WechatOAuthSection: true,
        transition: false
      }
    }
  })
}

describe('LoginView registration entry', () => {
  beforeEach(() => {
    getPublicSettingsMock.mockReset()
    pushMock.mockReset()
    loginMock.mockReset()
    login2FAMock.mockReset()
    showErrorMock.mockReset()
    localeRef.value = 'zh'
    getPublicSettingsMock.mockResolvedValue(publicSettings)
  })

  it('shows the registration entry when registration is enabled', async () => {
    const wrapper = mountLogin()
    await flushPromises()

    expect(wrapper.text()).toContain(zhLocale.auth.signUp)
  })

  it('hides the registration entry when registration is disabled', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      registration_enabled: false
    })

    const wrapper = mountLogin()
    await flushPromises()

    expect(wrapper.text()).not.toContain(zhLocale.auth.signUp)
  })

  it('shows localized invalid credentials message following page language', async () => {
    loginMock.mockRejectedValue({
      status: 401,
      code: 401,
      reason: 'INVALID_CREDENTIALS',
      message: 'invalid email or password'
    })

    // Chinese locale
    localeRef.value = 'zh'
    const zhWrapper = mountLogin()
    await flushPromises()
    await zhWrapper.get('#email').setValue('user@example.com')
    await zhWrapper.get('#password').setValue('wrong-pass')
    await zhWrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(showErrorMock).toHaveBeenLastCalledWith('邮箱或密码错误，请检查后重试。')

    // English locale
    localeRef.value = 'en'
    const enWrapper = mountLogin()
    await flushPromises()
    await enWrapper.get('#email').setValue('user@example.com')
    await enWrapper.get('#password').setValue('wrong-pass')
    await enWrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(showErrorMock).toHaveBeenLastCalledWith(
      'Invalid email or password. Please check and try again.'
    )
  })

  it('shows localized rate limit error even when backend response lacks reason field', async () => {
    loginMock.mockRejectedValueOnce({
      status: 429,
      error: 'rate limit exceeded',
      message: 'Too many requests, please try again later'
    })

    localeRef.value = 'zh'
    const wrapper = mountLogin()
    await flushPromises()
    await wrapper.get('#email').setValue('user@example.com')
    await wrapper.get('#password').setValue('secret123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(showErrorMock).toHaveBeenLastCalledWith('操作过于频繁，请稍后再试。')
  })
})
