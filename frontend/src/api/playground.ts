import { apiClient, buildApiUrl } from './client'
import { getStoredUserID, refreshAuthTokens } from './tokenRefresh'
import { getLocale } from '@/i18n'
import { normalizePlaygroundError } from '@/features/playground/errors'
import { PlaygroundSSEParser } from '@/features/playground/protocols'
import type {
  PlaygroundCatalogResponse,
  PlaygroundKeySummary,
  PlaygroundManagedWalletCatalog,
  PlaygroundProtocol,
  PlaygroundStreamEvent,
  PlaygroundUsageRecord,
} from '@/features/playground/types'

export async function getPlaygroundCatalog(options?: {
  signal?: AbortSignal
  sessionUserId?: number
  scope?: 'director'
}): Promise<PlaygroundCatalogResponse> {
  const params: Record<string, string> = {}
  if (options?.scope) {
    params.scope = options.scope
  }
  const { data } = await apiClient.get<PlaygroundCatalogResponse>('/playground/catalog', {
    params: Object.keys(params).length ? params : undefined,
    signal: options?.signal,
    sessionUserId: options?.sessionUserId,
  })
  return data
}

export async function getPlaygroundWalletCatalog(options?: {
  signal?: AbortSignal
  sessionUserId?: number
}): Promise<PlaygroundManagedWalletCatalog | null> {
  try {
    const { data } = await apiClient.get<PlaygroundManagedWalletCatalog>(
      '/playground/wallet/catalog',
      {
        signal: options?.signal,
        sessionUserId: options?.sessionUserId,
      }
    )
    return data
  } catch {
    return null
  }
}

export async function ensurePlaygroundKey(
  payload: { group_id: number; name?: string; force_create?: boolean },
  options?: { signal?: AbortSignal; sessionUserId?: number }
): Promise<PlaygroundKeySummary> {
  const { data } = await apiClient.post<PlaygroundKeySummary>('/playground/keys', payload, {
    signal: options?.signal,
    sessionUserId: options?.sessionUserId,
    skipAuthReplay: true,
  })
  return data
}

const PLAYGROUND_RESPONSE_ID_PATTERN = /^resp_[A-Za-z0-9_-]{4,58}$/

export async function getPlaygroundUsage(
  clientRequestId: string,
  responseId?: string,
  options?: { signal?: AbortSignal; sessionUserId?: number }
): Promise<PlaygroundUsageRecord | null> {
  try {
    const params: Record<string, string> = {}
    if (responseId && PLAYGROUND_RESPONSE_ID_PATTERN.test(responseId.trim())) {
      params.response_id = responseId.trim()
    }
    const { data } = await apiClient.get<PlaygroundUsageRecord>(
      `/playground/usage/${encodeURIComponent(clientRequestId)}`,
      {
        params,
        signal: options?.signal,
        sessionUserId: options?.sessionUserId,
      }
    )
    return data
  } catch (err: unknown) {
    const status = (err as { status?: number })?.status
    if (status === 404) {
      return null
    }
    throw err
  }
}

export interface StreamPlaygroundOptions {
  path: string
  protocol: PlaygroundProtocol
  body: Record<string, unknown>
  sessionUserId: number
  signal: AbortSignal
  onEvent: (event: PlaygroundStreamEvent) => void
}

async function readErrorBody(res: Response): Promise<unknown> {
  const text = await res.text()
  if (!text) return null
  try {
    return JSON.parse(text)
  } catch {
    return text
  }
}

/**
 * Streams a real mirrored-gateway text completion over SSE using native fetch.
 * - Verifies session owner before and after token refresh.
 * - Retries once ONLY when 401 is a JWT `TOKEN_EXPIRED` error (prior to billing).
 * - Never logs the user out on gateway API-key / user-status 401 errors.
 * - Captures `X-Client-Request-ID` response header for authoritative billing lookup.
 */
export async function streamPlaygroundInvocation(
  options: StreamPlaygroundOptions
): Promise<{ clientRequestId?: string }> {
  const url = buildApiUrl(options.path)

  const executeFetch = async (token: string | null): Promise<Response> => {
    if (!token || getStoredUserID() !== options.sessionUserId) {
      throw normalizePlaygroundError(401, {
        code: 'SESSION_CHANGED',
        message: '登录账号已变更，请刷新工作台后重试。',
      })
    }

    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      Accept: 'text/event-stream, application/json',
      Authorization: `Bearer ${token}`,
      'Accept-Language': getLocale(),
      'X-User-UI-Request': '1',
    }

    return fetch(url, {
      method: 'POST',
      headers,
      body: JSON.stringify(options.body),
      credentials: 'include',
      cache: 'no-store',
      signal: options.signal,
    })
  }

  let currentToken = localStorage.getItem('auth_token')
  let response = await executeFetch(currentToken)

  if (response.status === 401) {
    const errPayload = await readErrorBody(response)
    const normalized = normalizePlaygroundError(
      401,
      errPayload,
      response.headers.get('Retry-After')
    )
    if (normalized.isTokenExpired) {
      try {
        const refreshed = await refreshAuthTokens({ failedAccessToken: currentToken })
        currentToken = refreshed.access_token
        response = await executeFetch(currentToken)
      } catch {
        throw normalized
      }
    } else {
      throw normalized
    }
  }

  const clientRequestId =
    response.headers.get('X-Client-Request-ID') ||
    response.headers.get('x-client-request-id') ||
    undefined

  if (clientRequestId) {
    options.onEvent({ type: 'meta', clientRequestId })
  }

  if (!response.ok) {
    const errPayload = await readErrorBody(response)
    throw normalizePlaygroundError(
      response.status,
      errPayload,
      response.headers.get('Retry-After')
    )
  }

  if (!response.body) {
    throw normalizePlaygroundError(502, {
      code: 'EMPTY_STREAM_BODY',
      message: 'Empty response stream from server',
    })
  }

  const parser = new PlaygroundSSEParser(options.protocol)
  const reader = response.body.getReader()
  const decoder = new TextDecoder('utf-8')

  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      if (value && value.byteLength > 0) {
        const text = decoder.decode(value, { stream: true })
        for (const ev of parser.push(text)) {
          options.onEvent(ev)
        }
      }
    }
    const tail = decoder.decode()
    if (tail) {
      for (const ev of parser.push(tail)) {
        options.onEvent(ev)
      }
    }
    for (const ev of parser.flush()) {
      options.onEvent(ev)
    }
  } finally {
    reader.releaseLock()
  }

  return { clientRequestId }
}
