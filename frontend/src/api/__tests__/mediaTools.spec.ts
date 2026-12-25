import { describe, expect, it, vi } from 'vitest'
import api from '../client'
import { getMediaToolsQuota, runFaceRestore, runInpaint, runRemoveBg, runTranscribe } from '../mediaTools'

vi.mock('../client', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
const image = new Blob(['image'], { type: 'image/png' })
const signal = new AbortController().signal

describe('media tools', () => {
  it('uses the server quota and byte limits', async () => {
    const data = { image: { limit: 42, max_bytes: 512 }, stt: { limit: 8, max_bytes: 2048 } }
    vi.mocked(api.get).mockResolvedValueOnce({ data })
    expect(await getMediaToolsQuota(signal)).toEqual(data)
    expect(api.get).toHaveBeenCalledWith('/media-tools/quota', expect.objectContaining({ signal }))
  })
  it('keeps PNG metadata including zero faces and uploads the mask or weight', async () => {
    vi.mocked(api.post).mockResolvedValue({ data: image, status: 200, headers: {
      'x-media-tools-model': 'ZhengPeng7/BiRefNet', 'x-media-tools-infer-ms': '2.5',
      'x-media-tools-output-size': '3x4', 'x-media-tools-faces': '0',
      'x-media-tools-quota-remaining': '4', 'x-media-tools-quota-limit': '5',
    } })
    expect(await runRemoveBg(image, signal)).toEqual({ blob: image, model: 'ZhengPeng7/BiRefNet', infer_ms: 2.5, output_size: '3x4', faces: 0, quota: { remaining: 4, limit: 5 } })
    expect(api.post).toHaveBeenCalledWith('/media-tools/remove-bg', expect.any(FormData), expect.objectContaining({ signal, timeout: 130_000, responseType: 'blob', skipAuthReplay: true }))
    await runInpaint(image, image)
    expect(vi.mocked(api.post).mock.lastCall?.[1].get('mask')).toBeInstanceOf(Blob)
    await runFaceRestore(image, 0.75)
    expect(vi.mocked(api.post).mock.lastCall?.[1].get('weight')).toBe('0.75')
  })
  it('restores the reason from a JSON blob on HTTP failure', async () => {
    const body = { code: 429, reason: 'media_tools_busy', message: '请稍后再试' }
    vi.mocked(api.post).mockResolvedValueOnce({ status: 429, data: new Blob([JSON.stringify(body)], { type: 'application/json' }) })
    await expect(runRemoveBg(image)).rejects.toMatchObject({ status: 429, ...body })
  })
  it('sends transcription options and returns the unwrapped response', async () => {
    const data = { text: 'hello', segments: [], quota: { remaining: 7 } }
    vi.mocked(api.post).mockResolvedValueOnce({ data })
    expect(await runTranscribe(image, { engine: 'whisper', language: 'auto', word_timestamps: true }, signal)).toBe(data)
    expect(vi.mocked(api.post).mock.lastCall?.[1].get('word_timestamps')).toBe('true')
  })
})
