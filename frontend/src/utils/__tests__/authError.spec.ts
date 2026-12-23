import { describe, expect, it } from 'vitest'
import { buildAuthErrorMessage, resolveAuthErrorMessage } from '@/utils/authError'
import zhLocale from '@/i18n/locales/zh'
import enLocale from '@/i18n/locales/en'

function createTranslator(messages: Record<string, any>) {
  return (key: string): string => {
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
}

const tZh = createTranslator(zhLocale)
const tEn = createTranslator(enLocale)

describe('buildAuthErrorMessage', () => {
  it('prefers response detail message when available', () => {
    const message = buildAuthErrorMessage(
      {
        response: {
          data: {
            detail: 'detailed message',
            message: 'plain message'
          }
        },
      },
      { fallback: 'fallback' }
    )
    expect(message).toBe('detailed message')
  })

  it('falls back to response message when detail is unavailable', () => {
    const message = buildAuthErrorMessage(
      {
        response: {
          data: {
            message: 'plain message'
          }
        },
      },
      { fallback: 'fallback' }
    )
    expect(message).toBe('plain message')
  })

  it('falls back to error.message when response payload is unavailable', () => {
    const message = buildAuthErrorMessage(
      {
        message: 'error message'
      },
      { fallback: 'fallback' }
    )
    expect(message).toBe('error message')
  })

  it('uses fallback when no message can be extracted', () => {
    expect(buildAuthErrorMessage({}, { fallback: 'fallback' })).toBe('fallback')
  })
})

describe('resolveAuthErrorMessage', () => {
  it('translates structured auth error reasons according to active locale', () => {
    const invalidCredsErr = {
      status: 401,
      code: 401,
      reason: 'INVALID_CREDENTIALS',
      message: 'invalid email or password'
    }
    expect(resolveAuthErrorMessage(invalidCredsErr, tZh, tZh('auth.loginFailed'))).toBe(
      '邮箱或密码错误，请检查后重试。'
    )
    expect(resolveAuthErrorMessage(invalidCredsErr, tEn, tEn('auth.loginFailed'))).toBe(
      'Invalid email or password. Please check and try again.'
    )

    const emailExistsErr = {
      status: 409,
      code: 409,
      reason: 'EMAIL_EXISTS',
      message: 'email already exists'
    }
    expect(resolveAuthErrorMessage(emailExistsErr, tZh, tZh('auth.registrationFailed'))).toBe(
      '该邮箱已被注册，请直接登录或更换其他邮箱。'
    )
    expect(resolveAuthErrorMessage(emailExistsErr, tEn, tEn('auth.registrationFailed'))).toBe(
      'This email is already registered. Please sign in or use a different email.'
    )
  })

  it('maps legacy English backend messages and rate limit errors without reason', () => {
    expect(
      resolveAuthErrorMessage(
        { status: 401, message: 'invalid email or password' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe('邮箱或密码错误，请检查后重试。')

    expect(
      resolveAuthErrorMessage(
        { status: 409, message: 'email already exists' },
        tZh,
        tZh('auth.sendCodeFailed')
      )
    ).toBe('该邮箱已被注册，请直接登录或更换其他邮箱。')

    expect(
      resolveAuthErrorMessage(
        { status: 429, error: 'rate limit exceeded', message: 'Too many requests, please try again later' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe('操作过于频繁，请稍后再试。')

    expect(
      resolveAuthErrorMessage(
        { status: 0, code: 'ERR_NETWORK', message: 'Network error. Please check your connection.' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe('网络连接异常，请检查网络后重试。')

    expect(
      resolveAuthErrorMessage(
        { status: 400, message: 'Invalid or expired 2FA session' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe('两步验证会话无效或已过期，请重新登录。')

    expect(
      resolveAuthErrorMessage(
        { reason: 'INVALID_STATE', message: 'invalid oauth state' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe(
      '登录状态校验失败或已过期，请返回登录页重试。如刚更换域名，请确认 OAuth 回调地址与当前登录域名一致。'
    )
    expect(
      resolveAuthErrorMessage(
        { reason: 'INVALID_STATE', message: 'invalid oauth state' },
        tEn,
        tEn('auth.loginFailed')
      )
    ).toContain('Sign-in state verification failed or expired')
  })

  it('falls back to localized message instead of leaking unmapped English errors in Chinese UI', () => {
    expect(
      resolveAuthErrorMessage(
        { status: 400, message: 'Some unexpected raw english server error' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe(tZh('auth.loginFailed'))

    expect(
      resolveAuthErrorMessage(
        { status: 400, message: '管理员自定义中文提示' },
        tZh,
        tZh('auth.loginFailed')
      )
    ).toBe('管理员自定义中文提示')
  })
})
