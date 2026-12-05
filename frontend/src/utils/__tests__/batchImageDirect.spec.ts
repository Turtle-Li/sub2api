import axios from 'axios'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  assertSafeDirectImageURL,
  DIRECT_IMAGE_CDN_ORIGIN,
  DIRECT_IMAGE_COS_ORIGIN,
  DirectImageFetchError,
  fetchDirectImageBlob,
} from '../batchImageDirect'

const VALID_URL = `${DIRECT_IMAGE_COS_ORIGIN}/sub2-batch-image/prod/imgbatch_1/hero.png?X-Amz-Signature=sig1`
const REFRESHED_URL = `${DIRECT_IMAGE_COS_ORIGIN}/sub2-batch-image/prod/imgbatch_1/hero.png?X-Amz-Signature=sig2`
const PNG_BYTES = Uint8Array.of(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)

function signIn(userId: number) {
  localStorage.setItem('auth_token', 'session-token')
  localStorage.setItem('auth_user', JSON.stringify({ id: userId }))
}

beforeEach(() => {
  localStorage.clear()
  signIn(17)
})

afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
})

describe('assertSafeDirectImageURL', () => {
  it('accepts exact private COS origin with signature query', () => {
    const parsed = assertSafeDirectImageURL(VALID_URL)
    expect(parsed.origin).toBe(DIRECT_IMAGE_COS_ORIGIN)
    expect(parsed.search).toContain('X-Amz-Signature=sig1')
  })

  it('accepts exact Tencent CDN origin with signature query', () => {
    const cdnUrl = `${DIRECT_IMAGE_CDN_ORIGIN}/sub2-batch-image/prod/imgbatch_1/hero.png?sign=1796500120-abcd-0-deadbeef`
    const parsed = assertSafeDirectImageURL(cdnUrl)
    expect(parsed.origin).toBe(DIRECT_IMAGE_CDN_ORIGIN)
    expect(parsed.search).toContain('sign=1796500120-abcd-0-deadbeef')
  })

  it.each([
    '',
    'not-a-url',
    'http://image-1309919944.cos.ap-shanghai.myqcloud.com/a.png?sig=1',
    'http://img.totools.cn/a.png?sign=1',
    'https://img.totools.cn/a.png',
    'https://img.totools.cn:8443/a.png?sign=1',
    'https://img.lumiai.totools.cn/a.png?sign=1',
    'https://other-bucket.cos.ap-shanghai.myqcloud.com/a.png?sig=1',
    'https://image-1309919944.cos.ap-shanghai.myqcloud.com:8443/a.png?sig=1',
    'https://image-1309919944.cos.ap-shanghai.myqcloud.com/a.png',
    'https://image-1309919944.cos.ap-shanghai.myqcloud.com/a.png?sig=1#frag',
    'https://user:pass@image-1309919944.cos.ap-shanghai.myqcloud.com/a.png?sig=1',
  ])('rejects untrusted or malformed URL (%s)', candidate => {
    expect(() => assertSafeDirectImageURL(candidate)).toThrow(DirectImageFetchError)
  })
})

describe('fetchDirectImageBlob', () => {
  it('fetches directly without credentials and returns validated image blob', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(PNG_BYTES, { status: 200, headers: { 'Content-Type': 'image/png' } }),
    )
    const refresh = vi.fn()

    const blob = await fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh, { sessionUserId: 17 })

    expect(blob.type).toBe('image/png')
    expect(blob.size).toBe(PNG_BYTES.byteLength)
    expect(refresh).not.toHaveBeenCalled()
    expect(fetchSpy).toHaveBeenCalledWith(
      VALID_URL,
      expect.objectContaining({
        method: 'GET',
        credentials: 'omit',
        cache: 'no-store',
        redirect: 'error',
        referrerPolicy: 'no-referrer',
      }),
    )
    const init = fetchSpy.mock.calls[0]?.[1]
    expect(init?.headers).toBeUndefined()
  })

  it('re-signs at most once on COS 403 and fails closed if still 403', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response('expired', { status: 403 }))
      .mockResolvedValueOnce(new Response(PNG_BYTES, { status: 200, headers: { 'Content-Type': 'image/jpeg; charset=binary' } }))
    const refresh = vi.fn().mockResolvedValueOnce({ direct: true, url: REFRESHED_URL })

    const blob = await fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh)
    expect(blob.type).toBe('image/jpeg')
    expect(refresh).toHaveBeenCalledOnce()
    expect(fetchSpy).toHaveBeenCalledTimes(2)
    expect(fetchSpy.mock.calls[1]?.[0]).toBe(REFRESHED_URL)

    fetchSpy
      .mockResolvedValueOnce(new Response('denied', { status: 403 }))
      .mockResolvedValueOnce(new Response('still denied', { status: 403 }))
    const refresh2 = vi.fn().mockResolvedValue({ direct: true, url: REFRESHED_URL })
    await expect(fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh2)).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      status: 403,
    })
    expect(refresh2).toHaveBeenCalledOnce()
  })

  it('does not retry on COS 404 and rejects unsupported MIME or empty body', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    const refresh = vi.fn()

    fetchSpy.mockResolvedValueOnce(new Response('missing', { status: 404 }))
    await expect(fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh)).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      status: 404,
    })
    expect(refresh).not.toHaveBeenCalled()

    for (const mime of ['text/html', 'application/xml', 'image/svg+xml', 'application/octet-stream']) {
      fetchSpy.mockResolvedValueOnce(new Response(PNG_BYTES, { status: 200, headers: { 'Content-Type': mime } }))
      await expect(fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh)).rejects.toMatchObject({
        code: 'DIRECT_IMAGE_INVALID_MIME',
      })
    }

    fetchSpy.mockResolvedValueOnce(new Response(new Uint8Array(), { status: 200, headers: { 'Content-Type': 'image/png' } }))
    await expect(fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh)).rejects.toMatchObject({
      code: 'DIRECT_IMAGE_EMPTY',
    })
  })

  it('cancels the stream immediately when streamed bytes exceed maxBytes without Content-Length', async () => {
    let cancelled = false
    let pulls = 0
    const stream = new ReadableStream<Uint8Array>({
      pull(controller) {
        pulls++
        controller.enqueue(new Uint8Array(64))
      },
      cancel() {
        cancelled = true
      },
    })
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stream, { status: 200, headers: { 'Content-Type': 'image/png' } }),
    )

    await expect(
      fetchDirectImageBlob({ direct: true, url: VALID_URL }, vi.fn(), { maxBytes: 100, sessionUserId: 17 }),
    ).rejects.toMatchObject({ status: 413, code: 'MEDIA_TOO_LARGE' })

    expect(cancelled).toBe(true)
    expect(pulls).toBeLessThanOrEqual(3)
  })

  it('rejects immediately when declared Content-Length exceeds maxBytes', async () => {
    let cancelled = false
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new Uint8Array(16))
        controller.close()
      },
      cancel() {
        cancelled = true
      },
    })
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stream, {
        status: 200,
        headers: { 'Content-Type': 'image/png', 'Content-Length': '500' },
      }),
    )

    await expect(
      fetchDirectImageBlob({ direct: true, url: VALID_URL }, vi.fn(), { maxBytes: 100, sessionUserId: 17 }),
    ).rejects.toMatchObject({ status: 413, code: 'MEDIA_TOO_LARGE' })
    expect(cancelled).toBe(true)
  })

  it('aborts and cancels stream if session user changes mid-download', async () => {
    let cancelled = false
    let chunkCount = 0
    const stream = new ReadableStream<Uint8Array>({
      pull(controller) {
        chunkCount++
        if (chunkCount === 1) {
          controller.enqueue(new Uint8Array(8))
        } else if (chunkCount === 2) {
          localStorage.setItem('auth_user', JSON.stringify({ id: 99 }))
          controller.enqueue(new Uint8Array(8))
        } else {
          controller.close()
        }
      },
      cancel() {
        cancelled = true
      },
    })
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stream, { status: 200, headers: { 'Content-Type': 'image/png' } }),
    )

    const err = await fetchDirectImageBlob({ direct: true, url: VALID_URL }, vi.fn(), {
      maxBytes: 1024,
      sessionUserId: 17,
    }).catch(e => e)

    expect(axios.isCancel(err)).toBe(true)
    expect(cancelled).toBe(true)
  })

  it('aborts stalled headers within timeoutMs without hanging', async () => {
    let observedSignal: AbortSignal | undefined
    vi.spyOn(globalThis, 'fetch').mockImplementationOnce((_url, init) => {
      observedSignal = init?.signal ?? undefined
      return new Promise<Response>((_resolve, reject) => {
        observedSignal?.addEventListener('abort', () => reject(observedSignal?.reason), { once: true })
      })
    })

    await expect(
      fetchDirectImageBlob({ direct: true, url: VALID_URL }, vi.fn(), { timeoutMs: 30 }),
    ).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      code: 'DIRECT_IMAGE_TIMEOUT',
      status: 504,
    })
    expect(observedSignal?.aborted).toBe(true)
  })

  it('aborts and cancels a stalled COS body stream within timeoutMs', async () => {
    let cancelled = false
    let pulls = 0
    const stalledStream = new ReadableStream<Uint8Array>({
      pull(controller) {
        pulls++
        if (pulls === 1) {
          controller.enqueue(new Uint8Array(8))
          return
        }
        return new Promise<void>(() => {})
      },
      cancel() {
        cancelled = true
      },
    })
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stalledStream, { status: 200, headers: { 'Content-Type': 'image/png' } }),
    )

    await expect(
      fetchDirectImageBlob({ direct: true, url: VALID_URL }, vi.fn(), { timeoutMs: 40, sessionUserId: 17 }),
    ).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      code: 'DIRECT_IMAGE_TIMEOUT',
      status: 504,
    })
    expect(cancelled).toBe(true)
  })

  it('applies the same total timeout budget to 403 re-sign requests', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(new Response('expired', { status: 403 }))
    let refreshSignal: AbortSignal | undefined
    const refresh = vi.fn((signal: AbortSignal) => {
      refreshSignal = signal
      return new Promise<never>((_resolve, reject) => {
        signal.addEventListener('abort', () => reject(signal.reason), { once: true })
      })
    })

    await expect(
      fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh, { timeoutMs: 30 }),
    ).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      code: 'DIRECT_IMAGE_TIMEOUT',
      status: 504,
    })
    expect(refresh).toHaveBeenCalledOnce()
    expect(refreshSignal?.aborted).toBe(true)
  })

  it('rejects on timeout even when 403 re-sign promise ignores AbortSignal', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(new Response('expired', { status: 403 }))
    let settleLate!: (reason?: unknown) => void
    const refresh = vi.fn(
      () =>
        new Promise<never>((_resolve, reject) => {
          settleLate = reject
        }),
    )

    const startedAt = Date.now()
    await expect(
      fetchDirectImageBlob({ direct: true, url: VALID_URL }, refresh, { timeoutMs: 25 }),
    ).rejects.toMatchObject({
      name: 'DirectImageFetchError',
      code: 'DIRECT_IMAGE_TIMEOUT',
      status: 504,
    })
    expect(Date.now() - startedAt).toBeLessThan(500)
    expect(refresh).toHaveBeenCalledOnce()

    // Late rejection from an unabortable refresh must not cause unhandled rejection.
    settleLate(new Error('late refresh failure'))
    await Promise.resolve()
  })
})
