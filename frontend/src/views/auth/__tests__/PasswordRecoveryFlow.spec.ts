import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ForgotPasswordView from '@/views/auth/ForgotPasswordView.vue'
import ResetPasswordView from '@/views/auth/ResetPasswordView.vue'
import {
  assessPasswordStrength,
  isValidRecoveryEmail,
  resolveWebmailProvider
} from '@/utils/passwordRecovery'

const getPublicSettingsMock = vi.fn()
const forgotPasswordMock = vi.fn()
const resetPasswordMock = vi.fn()
const showErrorMock = vi.fn()
const showSuccessMock = vi.fn()
const routerPushMock = vi.fn()
const mockRouteQuery = { value: {} as Record<string, string> }

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key })
  }
})

vi.mock('vue-router', async () => {
  const actual = await vi.importActual<typeof import('vue-router')>('vue-router')
  return {
    ...actual,
    useRoute: () => ({
      get query() {
        return mockRouteQuery.value
      }
    }),
    useRouter: () => ({
      push: (...args: unknown[]) => routerPushMock(...args)
    })
  }
})

vi.mock('@/stores', () => ({
  useAppStore: () => ({
    showError: (...args: unknown[]) => showErrorMock(...args),
    showSuccess: (...args: unknown[]) => showSuccessMock(...args)
  })
}))

vi.mock('@/api/auth', () => ({
  getPublicSettings: (...args: unknown[]) => getPublicSettingsMock(...args),
  forgotPassword: (...args: unknown[]) => forgotPasswordMock(...args),
  resetPassword: (...args: unknown[]) => resetPasswordMock(...args)
}))

const commonStubs = {
  AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
  Icon: true,
  RouterLink: {
    props: ['to'],
    template: '<a :data-to="typeof to === \'string\' ? to : JSON.stringify(to)"><slot /></a>'
  },
  Transition: { template: '<div><slot /></div>' },
  TurnstileWidget: true
}

describe('passwordRecovery utilities', () => {
  it('validates emails and resolves domestic & international webmail providers dynamically', () => {
    expect(isValidRecoveryEmail('alice@qq.com')).toBe(true)
    expect(isValidRecoveryEmail('not-an-email')).toBe(false)

    expect(resolveWebmailProvider('alice@qq.com', 'zh')).toMatchObject({
      name: 'QQ 邮箱',
      url: 'https://mail.qq.com'
    })
    expect(resolveWebmailProvider('alice@qq.com', 'en')).toMatchObject({
      name: 'QQ Mail',
      url: 'https://mail.qq.com'
    })
    expect(resolveWebmailProvider('bob@163.com', 'zh')).toMatchObject({
      name: '网易 163 邮箱',
      url: 'https://mail.163.com'
    })
    expect(resolveWebmailProvider('carol@gmail.com', 'zh')).toMatchObject({
      name: 'Gmail',
      url: 'https://mail.google.com'
    })
    expect(resolveWebmailProvider('dave@outlook.com', 'zh')).toMatchObject({
      name: 'Outlook',
      url: 'https://outlook.live.com/mail'
    })
    expect(resolveWebmailProvider('eve@139.com', 'zh')).toMatchObject({
      name: '139 邮箱',
      url: 'https://mail.10086.cn'
    })
    expect(resolveWebmailProvider('frank@yahoo.com', 'zh')).toMatchObject({
      name: 'Yahoo 邮箱',
      url: 'https://mail.yahoo.com'
    })
    expect(resolveWebmailProvider('alice@custom-corp.internal', 'zh')).toBeNull()
  })

  it('assesses password strength across tiers', () => {
    expect(assessPasswordStrength('').level).toBe(0)
    expect(assessPasswordStrength('12345').hasMinLength).toBe(false)
    expect(assessPasswordStrength('12345').level).toBe(1)
    expect(assessPasswordStrength('abc123').level).toBe(2)
    expect(assessPasswordStrength('Abcdef12').level).toBe(3)
    expect(assessPasswordStrength('Abcdef12!@#').level).toBe(4)
  })
})

describe('ForgotPasswordView next-gen recovery flow', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    getPublicSettingsMock.mockReset()
    forgotPasswordMock.mockReset()
    showErrorMock.mockReset()
    showSuccessMock.mockReset()
    window.history.replaceState({}, '', '/forgot-password')
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows disabled state when public settings explicitly report password reset disabled', async () => {
    getPublicSettingsMock.mockResolvedValue({
      password_reset_enabled: false,
      backend_mode_enabled: false
    })

    const wrapper = mount(ForgotPasswordView, {
      global: { stubs: commonStubs }
    })
    await flushPromises()

    expect(wrapper.find('[data-test="forgot-password-disabled"]').exists()).toBe(true)
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('submits email, shows sent confirmation with webmail shortcut, cooldown, and allows changing email', async () => {
    getPublicSettingsMock.mockResolvedValue({
      password_reset_enabled: true,
      backend_mode_enabled: false,
      turnstile_enabled: false,
      tencent_captcha_enabled: false,
      aliyun_captcha_enabled: false
    })
    forgotPasswordMock.mockResolvedValue({ message: 'ok' })

    const wrapper = mount(ForgotPasswordView, {
      global: { stubs: commonStubs }
    })
    await flushPromises()

    await wrapper.get('#email').setValue('tester@qq.com')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(forgotPasswordMock).toHaveBeenCalledWith({
      email: 'tester@qq.com',
      turnstile_token: undefined,
      tencent_captcha_ticket: undefined,
      tencent_captcha_randstr: undefined
    })
    expect(wrapper.find('[data-test="forgot-password-submitted"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="submitted-email-display"]').text()).toContain('tester@qq.com')
    expect(wrapper.get('[data-test="open-webmail-btn"]').attributes('href')).toBe('https://mail.qq.com')

    const resendBtn = wrapper.get('[data-test="resend-reset-email-btn"]')
    expect(resendBtn.attributes('disabled')).toBeDefined()

    await wrapper.get('[data-test="change-email-btn"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('form').exists()).toBe(true)

    await wrapper.get('#email').setValue('ops@custom-company.org')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-test="open-webmail-btn"]').exists()).toBe(false)
  })
})

describe('ResetPasswordView next-gen recovery flow', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    resetPasswordMock.mockReset()
    showErrorMock.mockReset()
    showSuccessMock.mockReset()
    routerPushMock.mockReset()
    mockRouteQuery.value = {}
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('renders invalid link recovery state when email or token is missing', async () => {
    mockRouteQuery.value = { email: 'user@example.com' }

    const wrapper = mount(ResetPasswordView, {
      global: { stubs: commonStubs }
    })
    await flushPromises()

    expect(wrapper.find('[data-test="reset-password-invalid"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="request-new-link-btn"]').attributes('data-to')).toContain(
      'user@example.com'
    )
  })

  it('resets password and schedules redirect to login on success', async () => {
    mockRouteQuery.value = { email: 'user@example.com', token: 'valid-token-123' }
    resetPasswordMock.mockResolvedValue({ message: 'ok' })

    const wrapper = mount(ResetPasswordView, {
      global: { stubs: commonStubs }
    })
    await flushPromises()

    expect(wrapper.get('[data-test="reset-account-email"]').text()).toContain('user@example.com')

    await wrapper.get('#password').setValue('NewPass123!')
    await wrapper.get('#confirmPassword').setValue('NewPass123!')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(resetPasswordMock).toHaveBeenCalledWith({
      email: 'user@example.com',
      token: 'valid-token-123',
      new_password: 'NewPass123!'
    })
    expect(wrapper.find('[data-test="reset-password-success"]').exists()).toBe(true)

    vi.advanceTimersByTime(5000)
    expect(routerPushMock).toHaveBeenCalledWith('/login')
  })

  it('transitions into expired recovery state when backend rejects token as INVALID_RESET_TOKEN', async () => {
    mockRouteQuery.value = { email: 'expired@example.com', token: 'stale-token' }
    resetPasswordMock.mockRejectedValue({
      response: { data: { code: 'INVALID_RESET_TOKEN' } }
    })

    const wrapper = mount(ResetPasswordView, {
      global: { stubs: commonStubs }
    })
    await flushPromises()

    await wrapper.get('#password').setValue('NewPass123!')
    await wrapper.get('#confirmPassword').setValue('NewPass123!')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-test="reset-password-invalid"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="request-new-link-btn"]').attributes('data-to')).toContain(
      'expired@example.com'
    )
  })

  it('transitions into expired recovery state when apiClient rejects with reason INVALID_RESET_TOKEN', async () => {
    mockRouteQuery.value = { email: 'expired@example.com', token: 'stale-token' }
    resetPasswordMock.mockRejectedValue({
      status: 400,
      code: 400,
      reason: 'INVALID_RESET_TOKEN',
      message: 'invalid or expired password reset token'
    })

    const wrapper = mount(ResetPasswordView, {
      global: { stubs: commonStubs }
    })
    await flushPromises()

    await wrapper.get('#password').setValue('NewPass123!')
    await wrapper.get('#confirmPassword').setValue('NewPass123!')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-test="reset-password-invalid"]').exists()).toBe(true)
    expect(showErrorMock).toHaveBeenCalledWith('auth.invalidOrExpiredToken')
  })
})
