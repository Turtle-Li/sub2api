import apiClient from './client'
import { getStoredUserID } from './tokenRefresh'

export const imageTools = ['remove-bg', 'inpaint', 'face-restore', 'upscale'] as const
export type ImageTool = typeof imageTools[number]
export type MediaTool = ImageTool | 'transcribe'
export type Engine = 'whisper' | 'sensevoice'
export type UpscaleScale = 2 | 4
export interface Allowance {
  used: number
  remaining: number
  limit: number
  max_bytes: number
}
export interface UpscaleAllowance extends Allowance {
  enabled: boolean
  available: boolean
  max_dimension?: number
  max_pixels?: number
  scales?: UpscaleScale[]
}
export interface MediaToolsQuota {
  enabled: boolean
  available: boolean
  reset_at: string
  queue_depth: number
  max_queue: number
  per_minute_limit: number
  image: Allowance & { tools: ImageTool[] }
  stt: Allowance & { engines: Engine[] }
  upscale?: UpscaleAllowance
}
export interface ImageResult {
  blob: Blob
  model?: string
  infer_ms?: number
  output_size?: string
  faces?: number
  scale?: number
  quota: { remaining?: number; limit?: number }
}
export interface Transcript {
  model: string
  language: string
  duration_s: number
  infer_ms: number
  rtf: number
  text: string
  srt: string
  segments: { id: number; start: number; end: number; text: string; words?: { start: number; end: number; word: string; probability?: number }[] }[]
  quota: Allowance
}

const base = '/media-tools'
function config(signal?: AbortSignal) {
  return { signal, sessionUserId: getStoredUserID() ?? undefined }
}
function uploadConfig(signal?: AbortSignal) {
  return { ...config(signal), headers: { 'Content-Type': 'multipart/form-data' }, timeout: 130_000, skipAuthReplay: true }
}

export async function getMediaToolsQuota(signal?: AbortSignal) {
  return (await apiClient.get<MediaToolsQuota>(`${base}/quota`, config(signal))).data
}

async function imageRequest(tool: ImageTool, image: Blob, extra: { mask?: Blob; weight?: number; scale?: UpscaleScale }, signal?: AbortSignal): Promise<ImageResult> {
  const body = new FormData()
  body.append('image', image, 'image')
  if (extra.mask) body.append('mask', extra.mask, 'mask.png')
  if (extra.weight !== undefined) body.append('weight', String(extra.weight))
  if (extra.scale !== undefined) body.append('scale', String(extra.scale))
  const { data, headers, status } = await apiClient.post<Blob>(`${base}/${tool}`, body, {
    ...uploadConfig(signal), responseType: 'blob',
    // The common error interceptor discards Blob bodies. Keep auth failures on its normal path.
    validateStatus: code => code !== 401,
  })
  if (status !== 200 || data.type !== 'image/png') {
    let details: { code?: number; reason?: string; message?: string } = {}
    if (data.type.includes('json')) {
      const text = await new Promise<string>(resolve => {
        const reader = new FileReader()
        reader.onload = () => resolve(String(reader.result))
        reader.onerror = () => resolve('')
        reader.readAsText(data)
      })
      try { details = JSON.parse(text) } catch { /* proxy returned malformed JSON */ }
    }
    throw { ...details, status }
  }
  const header = (key: string) => headers[`x-media-tools-${key}`] || undefined
  const numeric = (key: string) => header(key) == null ? undefined : Number(header(key))
  return {
    blob: data, model: header('model'), infer_ms: numeric('infer-ms'), output_size: header('output-size'),
    faces: numeric('faces'), scale: numeric('scale'), quota: { remaining: numeric('quota-remaining'), limit: numeric('quota-limit') },
  }
}

export const runRemoveBg = (image: Blob, signal?: AbortSignal) => imageRequest('remove-bg', image, {}, signal)
export const runInpaint = (image: Blob, mask: Blob, signal?: AbortSignal) => imageRequest('inpaint', image, { mask }, signal)
export const runFaceRestore = (image: Blob, weight: number, signal?: AbortSignal) => imageRequest('face-restore', image, { weight }, signal)
export const runUpscale = (image: Blob, scale: UpscaleScale = 2, signal?: AbortSignal) => imageRequest('upscale', image, { scale }, signal)

export async function runTranscribe(file: Blob, options: { engine: Engine; language: string; word_timestamps: boolean }, signal?: AbortSignal) {
  const body = new FormData()
  body.append('file', file, 'media')
  for (const [key, value] of Object.entries(options)) body.append(key, String(value))
  return (await apiClient.post<Transcript>(`${base}/transcribe`, body, uploadConfig(signal))).data
}
