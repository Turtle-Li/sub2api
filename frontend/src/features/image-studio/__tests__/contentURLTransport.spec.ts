// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import apiClient from '@/api/client'
import * as tokenRefresh from '@/api/tokenRefresh'
import {
  DIRECT_IMAGE_COS_ORIGIN,
  fetchDirectImageBlob,
  type BatchImageContentURLCapability,
} from '@/utils/batchImageDirect'
import { studioAPI } from '../api'

vi.mock('@/i18n', () => ({ getLocale: () => 'zh-CN' }))

const PNG_BYTES = Uint8Array.of(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)
const fetchMock = vi.fn<typeof globalThis.fetch>()
const original = {
  baseURL: apiClient.defaults.baseURL,
  adapter: apiClient.defaults.adapter,
  env: apiClient.defaults.env,
}

const memoryStorage = new Map<string, string>()
const storageStub: Storage = {
  get length() {
    return memoryStorage.size
  },
  clear() {
    memoryStorage.clear()
  },
  getItem(key: string) {
    return memoryStorage.get(key) ?? null
  },
  key(index: number) {
    return Array.from(memoryStorage.keys())[index] ?? null
  },
  removeItem(key: string) {
    memoryStorage.delete(key)
  },
  setItem(key: string, value: string) {
    memoryStorage.set(key, String(value))
  },
}

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock)
  vi.stubGlobal('localStorage', storageStub)
  memoryStorage.clear()
  localStorage.setItem('auth_token', 'fixture-session')
  localStorage.setItem('auth_user', JSON.stringify({ id: 17 }))
  Object.assign(apiClient.defaults, {
    baseURL: 'http://panel.invalid/api/v1',
    adapter: 'fetch',
    env: { ...original.env, fetch: fetchMock },
  })
})

afterEach(() => {
  Object.assign(apiClient.defaults, original)
  fetchMock.mockReset()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  memoryStorage.clear()
})

describe('download-url transport with real Axios interceptors', () => {
  const task = { job: { id: 'imgbatch_1' }, item: { custom_id: 'hero' } }

  it('falls back to bounded /content when legacy Gin returns plain-text 404', async () => {
    const paths: string[] = []
    fetchMock.mockImplementation(async input => {
      const req = input instanceof Request ? input : new Request(input)
      const pathname = new URL(req.url).pathname
      paths.push(pathname)
      if (pathname.endsWith('/download-url')) {
        return new Response('404 page not found', {
          status: 404,
          headers: { 'Content-Type': 'text/plain; charset=utf-8' },
        })
      }
      expect(req.headers.get('Authorization')).toBe('Bearer fixture-session')
      expect(req.headers.get('X-API-Key-ID')).toBe('43')
      return new Response(PNG_BYTES, { status: 200, headers: { 'Content-Type': 'image/png' } })
    })

    const blob = await studioAPI(43, new AbortController().signal).image(task, 0, {
      maxBytes: 8 * 1024 * 1024,
      userId: 17,
    })
    expect(blob.size).toBe(PNG_BYTES.byteLength)
    expect(paths).toEqual([
      '/api/v1/image-studio/batches/imgbatch_1/items/hero/download-url',
      '/api/v1/image-studio/batches/imgbatch_1/items/hero/content',
    ])
  })

  it('never falls back on structured business 404 JSON', async () => {
    const paths: string[] = []
    fetchMock.mockImplementation(async input => {
      const req = input instanceof Request ? input : new Request(input)
      paths.push(new URL(req.url).pathname)
      return Response.json(
        { error: { type: 'invalid_request_error', code: 'BATCH_IMAGE_NOT_FOUND', message: 'batch image job not found' } },
        { status: 404 },
      )
    })

    await expect(
      studioAPI(43, new AbortController().signal).image(task, 0, { maxBytes: 8 * 1024 * 1024, userId: 17 }),
    ).rejects.toMatchObject({
      status: 404,
      error: { code: 'BATCH_IMAGE_NOT_FOUND' },
    })
    expect(paths).toEqual(['/api/v1/image-studio/batches/imgbatch_1/items/hero/download-url'])
  })

  it.each([
    Response.json({}, { status: 200 }),
    new Response('<html>unexpected</html>', { status: 200, headers: { 'Content-Type': 'text/html' } }),
  ])('rejects malformed 200 capability payloads as protocol errors without falling back', async badResponse => {
    const paths: string[] = []
    fetchMock.mockImplementation(async input => {
      const req = input instanceof Request ? input : new Request(input)
      paths.push(new URL(req.url).pathname)
      return badResponse.clone()
    })

    await expect(
      studioAPI(43, new AbortController().signal).image(task, 0, { maxBytes: 8 * 1024 * 1024, userId: 17 }),
    ).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      code: 'DIRECT_IMAGE_PROTOCOL_ERROR',
    })
    expect(paths).toEqual(['/api/v1/image-studio/batches/imgbatch_1/items/hero/download-url'])
  })

  it('times out a 403 re-sign blocked on a shared 401 token refresh lock without canceling the refresh', async () => {
    localStorage.setItem('refresh_token', 'rt-fixture')
    let resolveRefresh!: (value: tokenRefresh.RefreshTokenResponse) => void
    const refreshPromise = new Promise<tokenRefresh.RefreshTokenResponse>(resolve => {
      resolveRefresh = resolve
    })
    const refreshSpy = vi.spyOn(tokenRefresh, 'refreshAuthTokens').mockReturnValueOnce(refreshPromise)

    const cosUrl = `${DIRECT_IMAGE_COS_ORIGIN}/sub2-batch-image/prod/imgbatch_1/hero.png?X-Amz-Signature=expired`
    fetchMock.mockImplementation(async input => {
      const req = input instanceof Request ? input : new Request(input)
      if (req.url.startsWith(DIRECT_IMAGE_COS_ORIGIN)) {
        return new Response('expired', { status: 403 })
      }
      // First re-sign request hits 401 -> enters real apiClient response interceptor -> awaits shared refreshAuthTokens
      return Response.json({ code: 401, message: 'token expired' }, { status: 401 })
    })

    try {
      await expect(
        fetchDirectImageBlob(
          { direct: true, url: cosUrl },
          signal =>
            apiClient
              .get<BatchImageContentURLCapability>('/image-studio/batches/imgbatch_1/items/hero/download-url', {
                signal,
                params: { image_index: 0 },
                sessionUserId: 17,
              })
              .then(res => res.data),
          { timeoutMs: 25, sessionUserId: 17 },
        ),
      ).rejects.toMatchObject({
        name: 'DirectImageFetchError',
        code: 'DIRECT_IMAGE_TIMEOUT',
        status: 504,
      })

      expect(refreshSpy).toHaveBeenCalledOnce()
    } finally {
      // Release the shared refresh promise cleanly after direct fetch has already timed out.
      resolveRefresh({
        access_token: 'fresh-token',
        refresh_token: 'rt-fresh',
        expires_in: 3600,
        token_type: 'Bearer',
      })
      await Promise.resolve()
    }
  })
})
