import { assertSessionOwner } from '@/api/client'

export const DIRECT_IMAGE_COS_ORIGIN = 'https://image-1309919944.cos.ap-shanghai.myqcloud.com'
export const DIRECT_IMAGE_CDN_ORIGIN = 'https://img.totools.cn'
export const ALLOWED_DIRECT_IMAGE_ORIGINS = new Set([
  DIRECT_IMAGE_COS_ORIGIN,
  DIRECT_IMAGE_CDN_ORIGIN,
])
export const DEFAULT_DIRECT_IMAGE_TIMEOUT_MS = 30_000
export const DEFAULT_DIRECT_VIDEO_TIMEOUT_MS = 120_000

const ALLOWED_DIRECT_IMAGE_MIMES = new Set(['image/png', 'image/jpeg', 'image/webp'])
const ALLOWED_DIRECT_VIDEO_MIMES = new Set(['video/mp4', 'video/webm', 'video/quicktime', 'video/3gpp'])

export interface BatchImageContentURLCapability {
  direct: boolean
  url?: string
  expires_at?: number
  content_type?: string
  filename?: string
}

export interface DirectImageFetchOptions {
  signal?: AbortSignal
  maxBytes?: number
  sessionUserId?: number
  timeoutMs?: number
}

export class DirectImageFetchError extends Error {
  readonly code: string
  readonly status?: number

  constructor(code: string, message: string, status?: number) {
    super(message)
    this.name = 'DirectImageFetchError'
    this.code = code
    this.status = status
  }
}

function mediaTooLargeError() {
  return {
    status: 413,
    code: 'MEDIA_TOO_LARGE',
    message: '文件超过工作台读取上限。',
  }
}

function directTimeoutError() {
  return new DirectImageFetchError('DIRECT_IMAGE_TIMEOUT', '图片直连下载超时，请重试。', 504)
}

function normalizeDirectImageMime(raw: string | null): string {
  if (!raw) return ''
  const mime = raw.split(';', 1)[0].trim().toLowerCase()
  const normalized = mime === 'image/jpg' ? 'image/jpeg' : mime
  return ALLOWED_DIRECT_IMAGE_MIMES.has(normalized) ? normalized : ''
}

function normalizeDirectVideoMime(raw: string | null): string {
  if (!raw) return ''
  const mime = raw.split(';', 1)[0].trim().toLowerCase()
  return ALLOWED_DIRECT_VIDEO_MIMES.has(mime) ? mime : ''
}

export function assertSafeDirectImageURL(rawUrl: unknown): URL {
  if (typeof rawUrl !== 'string' || !rawUrl.trim()) {
    throw new DirectImageFetchError('DIRECT_IMAGE_URL_INVALID', '图片直连地址无效。')
  }
  let parsed: URL
  try {
    parsed = new URL(rawUrl)
  } catch {
    throw new DirectImageFetchError('DIRECT_IMAGE_URL_INVALID', '图片直连地址格式无效。')
  }
  if (
    !ALLOWED_DIRECT_IMAGE_ORIGINS.has(parsed.origin) ||
    parsed.username !== '' ||
    parsed.password !== '' ||
    parsed.hash !== '' ||
    parsed.search.length <= 1
  ) {
    throw new DirectImageFetchError('DIRECT_IMAGE_URL_UNTRUSTED', '图片直连地址未通过安全校验。')
  }
  return parsed
}

function guardActiveSession(signal: AbortSignal, sessionUserId?: number) {
  signal.throwIfAborted()
  if (sessionUserId !== undefined) {
    assertSessionOwner({ sessionUserId })
  }
}

function signalAbortReason(signal: AbortSignal): unknown {
  return signal.reason ?? new DOMException('Aborted', 'AbortError')
}

function awaitWithSignal<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) {
    promise.catch(() => {})
    return Promise.reject(signalAbortReason(signal))
  }
  return new Promise<T>((resolve, reject) => {
    let settled = false
    const onAbort = () => {
      if (settled) return
      settled = true
      reject(signalAbortReason(signal))
    }
    signal.addEventListener('abort', onAbort, { once: true })
    promise.then(
      value => {
        if (settled) return
        settled = true
        signal.removeEventListener('abort', onAbort)
        resolve(value)
      },
      error => {
        if (settled) return
        settled = true
        signal.removeEventListener('abort', onAbort)
        reject(error)
      },
    )
  })
}

function readNextChunkWithSignal(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  signal: AbortSignal,
): Promise<ReadableStreamReadResult<Uint8Array>> {
  if (signal.aborted) {
    return Promise.reject(signal.reason ?? new DOMException('Aborted', 'AbortError'))
  }
  return new Promise<ReadableStreamReadResult<Uint8Array>>((resolve, reject) => {
    let settled = false
    const onAbort = () => {
      if (settled) return
      settled = true
      void reader.cancel().catch(() => {})
      reject(signal.reason ?? new DOMException('Aborted', 'AbortError'))
    }
    signal.addEventListener('abort', onAbort, { once: true })
    reader.read().then(
      result => {
        if (settled) return
        settled = true
        signal.removeEventListener('abort', onAbort)
        resolve(result)
      },
      error => {
        if (settled) return
        settled = true
        signal.removeEventListener('abort', onAbort)
        reject(error)
      },
    )
  })
}

async function readBoundedImageBlob(
  response: Response,
  mimeType: string,
  signal: AbortSignal,
  options: DirectImageFetchOptions,
): Promise<Blob> {
  const maxBytes = options.maxBytes !== undefined && options.maxBytes > 0 ? options.maxBytes : undefined
  const rawLength = response.headers.get('content-length')
  if (maxBytes !== undefined && rawLength !== null && /^\d+$/.test(rawLength.trim())) {
    const declaredLength = Number(rawLength.trim())
    if (Number.isFinite(declaredLength) && declaredLength > maxBytes) {
      await response.body?.cancel().catch(() => {})
      throw mediaTooLargeError()
    }
  }

  if (response.body && typeof response.body.getReader === 'function') {
    const reader = response.body.getReader()
    const chunks: BlobPart[] = []
    let totalBytes = 0
    try {
      while (true) {
        guardActiveSession(signal, options.sessionUserId)
        const { done, value } = await readNextChunkWithSignal(reader, signal)
        if (done) break
        guardActiveSession(signal, options.sessionUserId)
        if (!value || value.byteLength === 0) continue
        totalBytes += value.byteLength
        if (maxBytes !== undefined && totalBytes > maxBytes) {
          throw mediaTooLargeError()
        }
        const copy = new Uint8Array(value.byteLength)
        copy.set(value)
        chunks.push(copy)
      }
    } catch (error) {
      await reader.cancel().catch(() => {})
      throw error
    } finally {
      reader.releaseLock()
    }
    guardActiveSession(signal, options.sessionUserId)
    if (totalBytes <= 0) {
      throw new DirectImageFetchError('DIRECT_IMAGE_EMPTY', '图片响应为空。')
    }
    return new Blob(chunks, { type: mimeType })
  }

  const buffer = await awaitWithSignal(response.arrayBuffer(), signal)
  guardActiveSession(signal, options.sessionUserId)
  if (maxBytes !== undefined && buffer.byteLength > maxBytes) {
    throw mediaTooLargeError()
  }
  if (buffer.byteLength <= 0) {
    throw new DirectImageFetchError('DIRECT_IMAGE_EMPTY', '图片响应为空。')
  }
  return new Blob([buffer], { type: mimeType })
}

/**
 * Fetches an original image directly from the private COS origin using a
 * short-lived presigned capability. Enforces a single total timeout across
 * headers, optional 403 re-sign, and streamed body reads, never forwards
 * main-site credentials, and never falls back to the backend proxy on COS
 * errors, timeouts, size violations, or account switches.
 */
export async function fetchDirectImageBlob(
  initialCapability: BatchImageContentURLCapability,
  refreshCapability: (signal: AbortSignal) => Promise<BatchImageContentURLCapability>,
  options: DirectImageFetchOptions = {},
): Promise<Blob> {
  return fetchDirectMediaBlob(initialCapability, refreshCapability, {
    ...options,
    defaultTimeoutMs: DEFAULT_DIRECT_IMAGE_TIMEOUT_MS,
    normalizeMime: normalizeDirectImageMime,
    label: '图片',
  })
}

export async function fetchDirectVideoBlob(
  initialCapability: BatchImageContentURLCapability,
  refreshCapability: (signal: AbortSignal) => Promise<BatchImageContentURLCapability>,
  options: DirectImageFetchOptions = {},
): Promise<Blob> {
  return fetchDirectMediaBlob(initialCapability, refreshCapability, {
    ...options,
    defaultTimeoutMs: DEFAULT_DIRECT_VIDEO_TIMEOUT_MS,
    normalizeMime: normalizeDirectVideoMime,
    label: '视频',
  })
}

async function fetchDirectMediaBlob(
  initialCapability: BatchImageContentURLCapability,
  refreshCapability: (signal: AbortSignal) => Promise<BatchImageContentURLCapability>,
  options: DirectImageFetchOptions & {
    defaultTimeoutMs: number
    normalizeMime: (raw: string | null) => string
    label: string
  },
): Promise<Blob> {
  const timeoutMs =
    options.timeoutMs !== undefined && options.timeoutMs > 0
      ? options.timeoutMs
      : options.defaultTimeoutMs
  const controller = new AbortController()
  const onCallerAbort = () => {
    controller.abort(options.signal?.reason ?? new DOMException('Aborted', 'AbortError'))
  }
  if (options.signal?.aborted) {
    onCallerAbort()
  } else if (options.signal) {
    options.signal.addEventListener('abort', onCallerAbort, { once: true })
  }
  const timer = setTimeout(() => {
    if (!controller.signal.aborted) {
      controller.abort(directTimeoutError())
    }
  }, timeoutMs)

  try {
    let capability = initialCapability
    for (let attempt = 0; attempt < 2; attempt++) {
      guardActiveSession(controller.signal, options.sessionUserId)
      const targetUrl = assertSafeDirectImageURL(capability.url)
      let response: Response
      try {
        response = await fetch(targetUrl.toString(), {
          method: 'GET',
          credentials: 'omit',
          cache: 'no-store',
          redirect: 'error',
          referrerPolicy: 'no-referrer',
          signal: controller.signal,
        })
      } catch (error) {
        if (controller.signal.aborted && controller.signal.reason instanceof DirectImageFetchError) {
          throw controller.signal.reason
        }
        throw error
      }
      try {
        guardActiveSession(controller.signal, options.sessionUserId)
      } catch (error) {
        await response.body?.cancel().catch(() => {})
        throw error
      }
      if (response.status === 403 && attempt === 0) {
        await response.body?.cancel().catch(() => {})
        let refreshed: BatchImageContentURLCapability
        try {
          refreshed = await awaitWithSignal(refreshCapability(controller.signal), controller.signal)
        } catch (error) {
          if (controller.signal.aborted && controller.signal.reason instanceof DirectImageFetchError) {
            throw controller.signal.reason
          }
          throw error
        }
        guardActiveSession(controller.signal, options.sessionUserId)
        if (!refreshed || refreshed.direct !== true) {
          throw new DirectImageFetchError('DIRECT_IMAGE_UNAVAILABLE', `${options.label}直连签名刷新失败。`, 403)
        }
        capability = refreshed
        continue
      }
      if (!response.ok) {
        await response.body?.cancel().catch(() => {})
        throw new DirectImageFetchError(
          'DIRECT_IMAGE_HTTP_ERROR',
          response.status === 404 ? `${options.label}对象不存在或已清理。` : `${options.label}直连下载失败（HTTP ${response.status}）。`,
          response.status,
        )
      }
      const mimeType = options.normalizeMime(response.headers.get('content-type'))
      if (!mimeType) {
        await response.body?.cancel().catch(() => {})
        throw new DirectImageFetchError('DIRECT_IMAGE_INVALID_MIME', `${options.label}响应类型不受支持。`)
      }
      return await readBoundedImageBlob(response, mimeType, controller.signal, options)
    }
    throw new DirectImageFetchError('DIRECT_IMAGE_HTTP_ERROR', `${options.label}直连签名已失效。`, 403)
  } finally {
    clearTimeout(timer)
    options.signal?.removeEventListener('abort', onCallerAbort)
  }
}
