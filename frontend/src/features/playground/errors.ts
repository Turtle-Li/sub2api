import type { PlaygroundErrorAction, PlaygroundNormalizedError } from './types'

interface RawRecord {
  [key: string]: unknown
}

function asRecord(v: unknown): RawRecord | null {
  return v !== null && typeof v === 'object' && !Array.isArray(v) ? (v as RawRecord) : null
}

function readString(obj: RawRecord | null, ...keys: string[]): string {
  if (!obj) return ''
  for (const key of keys) {
    const val = obj[key]
    if (typeof val === 'string' && val.trim() !== '') {
      return val.trim()
    }
  }
  return ''
}

function inferAction(status: number, code: string, message: string): PlaygroundErrorAction {
  const upperCode = code.toUpperCase()
  const lowerMsg = message.toLowerCase()

  if (
    upperCode.includes('INSUFFICIENT_BALANCE') ||
    lowerMsg.includes('insufficient') ||
    lowerMsg.includes('余额不足')
  ) {
    return 'recharge'
  }
  if (
    upperCode.includes('SUBSCRIPTION_') ||
    upperCode.includes('USAGE_LIMIT_EXCEEDED') ||
    lowerMsg.includes('订阅')
  ) {
    return 'subscribe'
  }
  if (
    upperCode === 'ACCESS_DENIED' ||
    upperCode === 'API_KEY_DISABLED' ||
    upperCode === 'API_KEY_EXPIRED' ||
    upperCode === 'API_KEY_QUOTA_EXHAUSTED' ||
    upperCode === 'STUDIO_AGENT_ONLY' ||
    lowerMsg.includes('your ip is') ||
    lowerMsg.includes('ip ')
  ) {
    return 'switch_key'
  }
  if (upperCode === 'API_KEY_ID_REQUIRED' || upperCode === 'API_KEY_NOT_FOUND') {
    return 'create_key'
  }
  if (
    upperCode.includes('MODEL_NOT_ALLOWED') ||
    upperCode.includes('PLAYGROUND_GROUP_NOT_SUPPORTED') ||
    upperCode.includes('INVALID_ACTION') ||
    status === 404 ||
    lowerMsg.includes('not supported') ||
    lowerMsg.includes('not allowed')
  ) {
    return 'switch_model'
  }
  if (status === 429 || status >= 500) {
    return 'retry'
  }
  return 'none'
}

/**
 * Normalizes all 4+1 gateway / panel / SSE error formats:
 * 1. Standard Sub2API panel `{ code, message, reason }`
 * 2. OpenAI `{ error: { type, code, message } }`
 * 3. Anthropic `{ type: "error", error: { type, message } }`
 * 4. Google Gemini `{ error: { code, status, message } }`
 * 5. In-stream SSE error payloads or raw text fallback
 */
export function normalizePlaygroundError(
  status: number,
  payload: unknown,
  retryAfterHeader?: string | null
): PlaygroundNormalizedError {
  let code = ''
  let message = ''

  if (typeof payload === 'string') {
    const trimmed = payload.trim()
    if (trimmed.startsWith('{')) {
      try {
        return normalizePlaygroundError(status, JSON.parse(trimmed), retryAfterHeader)
      } catch {
        message = trimmed
      }
    } else {
      message = trimmed
    }
  } else {
    const root = asRecord(payload)
    if (root) {
      const nestedError = asRecord(root.error)
      if (nestedError) {
        // OpenAI / Anthropic / Google
        code = readString(nestedError, 'code', 'status', 'type')
        message = readString(nestedError, 'message')
      }
      if (!code) {
        const rawCode = root.code
        const reason = readString(root, 'reason')
        if (reason) {
          code = reason
        } else if (typeof rawCode === 'string' && rawCode.trim() !== '') {
          code = rawCode.trim()
        } else if (typeof rawCode === 'number' && rawCode !== 0) {
          code = String(rawCode)
        } else {
          code = readString(root, 'type', 'status')
        }
      }
      if (!message) {
        message = readString(root, 'message', 'detail', 'error')
      }
    }
  }

  if (!code) {
    code = status > 0 ? `HTTP_${status}` : 'NETWORK_ERROR'
  }
  if (!message) {
    message = status > 0 ? `Request failed with status ${status}` : 'Network request failed'
  }

  const upperCode = code.toUpperCase()

  // Strictly match ONLY the backend JWT middleware's structured TOKEN_EXPIRED code
  // (jwt_auth.go:64). Generic 401 UNAUTHORIZED or gateway key errors MUST NOT replay POST.
  const isTokenExpired = status === 401 && upperCode === 'TOKEN_EXPIRED'

  let retryAfterSeconds: number | undefined
  if (retryAfterHeader && /^\d+$/.test(retryAfterHeader.trim())) {
    retryAfterSeconds = Number(retryAfterHeader.trim())
  }

  return {
    status,
    code,
    message,
    isTokenExpired,
    action: inferAction(status, code, message),
    ...(retryAfterSeconds !== undefined ? { retryAfterSeconds } : {}),
  }
}
