import { extractApiErrorCode, extractApiErrorMetadata } from './apiError'

interface APIErrorLike {
  status?: number
  code?: number | string
  reason?: string
  error?: string
  message?: string
  metadata?: Record<string, unknown>
  response?: {
    status?: number
    data?: {
      detail?: string
      message?: string
      error?: string
      code?: number | string
      reason?: string
      metadata?: Record<string, unknown>
    }
  }
}

type TranslateFn = (key: string, params?: Record<string, unknown>) => string
type TranslateWithExistsFn = TranslateFn & { te?: (key: string) => boolean }

const ENGLISH_MESSAGE_REASON_RULES: ReadonlyArray<readonly [RegExp, string]> = [
  [/invalid email or password|invalid credentials/i, 'INVALID_CREDENTIALS'],
  [/^user not found$/i, 'INVALID_USER'],
  [/user is not active|account (?:has been )?disabled/i, 'USER_NOT_ACTIVE'],
  [/email already exists|email is already registered/i, 'EMAIL_EXISTS'],
  [/email is reserved/i, 'EMAIL_RESERVED'],
  [/this email address is not allowed/i, 'EMAIL_BLOCKED'],
  [/email verification is required/i, 'EMAIL_VERIFY_REQUIRED'],
  [/email verification is not enabled/i, 'EMAIL_VERIFY_NOT_ENABLED'],
  [/email suffix is not allowed/i, 'EMAIL_SUFFIX_NOT_ALLOWED'],
  [/this email domain cannot register another account/i, 'EMAIL_DOMAIN_REGISTRATION_LIMIT'],
  [/registration is currently disabled/i, 'REGISTRATION_DISABLED'],
  [/invitation code is required/i, 'INVITATION_CODE_REQUIRED'],
  [/invalid or used invitation code/i, 'INVITATION_CODE_INVALID'],
  [/invitation code required to complete oauth registration/i, 'OAUTH_INVITATION_REQUIRED'],
  [/invalid or expired verification code|invalid verify code/i, 'INVALID_VERIFY_CODE'],
  [/please wait before requesting a new code/i, 'VERIFY_CODE_TOO_FREQUENT'],
  [/too many failed attempts.*request a new code/i, 'VERIFY_CODE_MAX_ATTEMPTS'],
  [/email verification code is required/i, 'VERIFY_CODE_REQUIRED'],
  [/email (?:queue )?service not configured/i, 'EMAIL_NOT_CONFIGURED'],
  [/email queue is full/i, 'EMAIL_QUEUE_FULL'],
  [/turnstile verification failed/i, 'TURNSTILE_VERIFICATION_FAILED'],
  [/turnstile not configured/i, 'TURNSTILE_NOT_CONFIGURED'],
  [/tencent captcha verification failed/i, 'TENCENT_CAPTCHA_VERIFICATION_FAILED'],
  [/tencent captcha not configured/i, 'TENCENT_CAPTCHA_NOT_CONFIGURED'],
  [/aliyun captcha verification failed/i, 'ALIYUN_CAPTCHA_VERIFICATION_FAILED'],
  [/aliyun captcha not configured/i, 'ALIYUN_CAPTCHA_NOT_CONFIGURED'],
  [/multiple captcha providers are enabled/i, 'CAPTCHA_PROVIDER_CONFLICT'],
  [/invalid aliyun captcha credentials/i, 'CAPTCHA_INVALID_CREDENTIALS'],
  [/backend mode is active/i, 'BACKEND_MODE_ADMIN_ONLY'],
  [/invalid or expired 2fa session/i, 'TOTP_SESSION_INVALID'],
  [/invalid totp code/i, 'TOTP_INVALID_CODE'],
  [/too many verification attempts/i, 'TOTP_TOO_MANY_ATTEMPTS'],
  [/totp feature is not enabled/i, 'TOTP_NOT_ENABLED'],
  [/totp is not set up/i, 'TOTP_NOT_SETUP'],
  [/failed to verify totp code/i, 'TOTP_VERIFY_ERROR'],
  [/passkey authentication is not enabled/i, 'PASSKEY_DISABLED'],
  [/passkey not found/i, 'PASSKEY_NOT_FOUND'],
  [/passkey session is invalid/i, 'PASSKEY_SESSION_INVALID'],
  [/passkey verification failed|invalid passkey response/i, 'PASSKEY_VERIFICATION_FAILED'],
  [/password reset is not enabled/i, 'PASSWORD_RESET_DISABLED'],
  [/password reset is not configured/i, 'PASSWORD_RESET_NOT_CONFIGURED'],
  [/invalid or expired password reset token/i, 'INVALID_RESET_TOKEN'],
  [/^password is required$/i, 'PASSWORD_REQUIRED'],
  [/incorrect password|password is incorrect/i, 'PASSWORD_INCORRECT'],
  [/^invalid email$/i, 'INVALID_EMAIL'],
  [/too many requests|rate limit exceeded/i, 'RATE_LIMITED'],
  [/network error|failed to fetch/i, 'ERR_NETWORK'],
  [/timeout|timed out/i, 'REQUEST_TIMEOUT'],
  [/service temporarily unavailable/i, 'SERVICE_UNAVAILABLE'],
  [/session expired/i, 'TOKEN_EXPIRED'],
  [/token has expired/i, 'TOKEN_EXPIRED'],
  [/token has been revoked/i, 'TOKEN_REVOKED'],
  [/^invalid token$/i, 'INVALID_TOKEN'],
  [/oauth(?: login)? is disabled|wechat oauth is disabled/i, 'OAUTH_DISABLED'],
  [/oauth (?:authorize|token|userinfo|redirect|emails|frontend redirect) url (?:not configured|invalid)|oauth client (?:id|secret) not configured/i, 'OAUTH_CONFIG_INVALID'],
  [/oauth email is not verified/i, 'OAUTH_EMAIL_NOT_VERIFIED'],
  [/oauth identity belongs to a different email/i, 'AUTH_IDENTITY_EMAIL_MISMATCH'],
  [/auth identity channel already belongs to another user/i, 'AUTH_IDENTITY_CHANNEL_OWNERSHIP_CONFLICT'],
  [/auth identity already belongs to another user/i, 'AUTH_IDENTITY_OWNERSHIP_CONFLICT'],
  [/pending auth (?:registration context|session).*invalid|pending oauth session provider mismatch/i, 'PENDING_AUTH_SESSION_INVALID'],
  [/pending auth service is not ready/i, 'PENDING_AUTH_NOT_READY'],
  [/invalid oauth (?:state|provider)/i, 'INVALID_STATE'],
  [/missing code\/state/i, 'MISSING_PARAMS'],
  [/failed to exchange oauth code/i, 'TOKEN_EXCHANGE_FAILED'],
  [/failed to fetch verified email/i, 'USERINFO_FAILED'],
  [/^invalid request:/i, 'INVALID_REQUEST'],
]

function extractErrorMessage(error: unknown): string {
  const err = (error || {}) as APIErrorLike
  return err.response?.data?.detail || err.response?.data?.message || err.message || err.error || ''
}

function extractHttpStatus(error: unknown): number | undefined {
  if (!error || typeof error !== 'object') return undefined
  const err = error as APIErrorLike
  const status = err.status ?? err.response?.status
  return typeof status === 'number' ? status : undefined
}

function tryTranslateKey(
  t: TranslateFn,
  key: string,
  params?: Record<string, unknown>
): string | null {
  const te = (t as TranslateWithExistsFn).te
  if (te && !te(key)) {
    return null
  }
  const translated = params && Object.keys(params).length > 0 ? t(key, params) : t(key)
  if (!translated || translated === key) {
    return null
  }
  return translated
}

function inferErrorCodeFromText(text: string): string | undefined {
  const normalized = text.trim()
  if (!normalized) return undefined
  for (const [pattern, code] of ENGLISH_MESSAGE_REASON_RULES) {
    if (pattern.test(normalized)) {
      return code
    }
  }
  return undefined
}

function hasNonAscii(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    if (value.charCodeAt(i) > 0x7f) return true
  }
  return false
}

function isPureAsciiText(value: string): boolean {
  if (!value.length) return false
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i)
    const allowed = code === 9 || code === 10 || code === 13 || (code >= 32 && code <= 126)
    if (!allowed) return false
  }
  return true
}

export function buildAuthErrorMessage(
  error: unknown,
  options: {
    fallback: string
  }
): string {
  const { fallback } = options
  const message = extractErrorMessage(error)
  return message || fallback
}

/**
 * Resolve a localized user-facing authentication error message following the active UI locale.
 *
 * Priority:
 * 1. Structured backend `reason` / non-numeric `code` mapped via `auth.errors.<CODE>`
 * 2. Known backend English error messages mapped to `auth.errors.<CODE>` (defensive fallback)
 * 3. Transport/HTTP status codes (429 rate limit, 0 network error, 5xx service unavailable)
 * 4. Localized fallback when the active locale uses non-ASCII copy (e.g. zh) and the server
 *    only returned an unmapped raw English string, avoiding English leakage in Chinese UI.
 */
export function resolveAuthErrorMessage(
  error: unknown,
  t: TranslateFn,
  fallback: string
): string {
  const metadata = extractApiErrorMetadata(error) ?? {}
  const rawCode = extractApiErrorCode(error)
  const rawMessage = extractErrorMessage(error)
  const rawError =
    error && typeof error === 'object'
      ? String((error as APIErrorLike).error ?? (error as APIErrorLike).response?.data?.error ?? '')
      : ''
  const status = extractHttpStatus(error)

  const candidateCodes: string[] = []
  const pushCode = (code?: string) => {
    if (!code) return
    if (!candidateCodes.includes(code)) {
      candidateCodes.push(code)
    }
  }

  if (rawCode && !/^\d+$/.test(rawCode)) {
    if (rawCode === 'ECONNABORTED' || rawCode === 'ETIMEDOUT') {
      pushCode('REQUEST_TIMEOUT')
    }
    pushCode(rawCode)
  }

  pushCode(inferErrorCodeFromText(rawMessage))
  pushCode(inferErrorCodeFromText(rawError))

  if (status === 429) {
    pushCode('RATE_LIMITED')
  } else if (status === 0) {
    pushCode('ERR_NETWORK')
  } else if (status != null && status >= 500) {
    pushCode('SERVICE_UNAVAILABLE')
  }

  for (const code of candidateCodes) {
    if (code === 'EMAIL_DOMAIN_REGISTRATION_LIMIT') {
      const legacyLocalized = tryTranslateKey(t, 'auth.emailDomainRegistrationLimit', metadata)
      if (legacyLocalized) return legacyLocalized
    }
    const localized = tryTranslateKey(t, `auth.errors.${code}`, metadata)
    if (localized) {
      return localized
    }
  }

  if (rawMessage) {
    if (hasNonAscii(fallback) && isPureAsciiText(rawMessage)) {
      return fallback
    }
    return rawMessage
  }

  return fallback
}
