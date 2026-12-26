import apiClient from './client'
import { getStoredUserID } from './tokenRefresh'

export type StudioPromptTarget = 'image' | 'video'
export type StudioPromptOptimizeMode = 'enhance' | 'camera' | 'style' | 'translate_en' | 'concise'
export type StudioPromptLanguage = 'zh' | 'en' | 'auto'

export interface StudioPromptModel {
  readonly id: string
  readonly name?: string
  readonly input_price_per_1m?: number
  readonly output_price_per_1m?: number
  readonly currency?: string
}

export interface StudioPromptCapabilities {
  readonly enabled: boolean
  readonly default_model?: string
  readonly models?: readonly StudioPromptModel[]
  readonly currency?: string
  readonly funding_source?: string
  readonly bonus_balance_allowed?: boolean
  readonly max_image_bytes?: number
}

export interface StudioPromptOptimizePayload {
  readonly target: StudioPromptTarget
  readonly mode: StudioPromptOptimizeMode
  readonly prompt: string
  readonly style_hint?: string
  readonly language?: StudioPromptLanguage
  readonly model?: string
}

export interface StudioPromptOptimizeResult {
  readonly prompt: string
  readonly negative_hint?: string
  readonly model: string
  readonly cost?: number
  readonly currency?: string
}

export interface StudioPromptDescribeResult {
  readonly prompt: string
  readonly tags?: readonly string[]
  readonly model: string
  readonly cost?: number
  readonly currency?: string
}

const base = '/studio-prompt'

function sessionConfig(signal?: AbortSignal) {
  return { signal, sessionUserId: getStoredUserID() ?? undefined }
}

let cachedCaps: { userId: number | null; at: number; data: StudioPromptCapabilities } | null = null

export async function getStudioPromptCapabilities(force = false, signal?: AbortSignal): Promise<StudioPromptCapabilities> {
  const uid = getStoredUserID()
  if (!force && cachedCaps && cachedCaps.userId === uid && Date.now() - cachedCaps.at < 60_000) {
    return cachedCaps.data
  }
  const { data } = await apiClient.get<StudioPromptCapabilities>(`${base}/capabilities`, sessionConfig(signal))
  cachedCaps = { userId: uid, at: Date.now(), data }
  return data
}

export async function optimizeStudioPrompt(
  payload: StudioPromptOptimizePayload,
  signal?: AbortSignal,
): Promise<StudioPromptOptimizeResult> {
  const { data } = await apiClient.post<StudioPromptOptimizeResult>(`${base}/optimize`, payload, {
    ...sessionConfig(signal),
    timeout: 60_000,
  })
  return data
}

export async function describeImageToPrompt(
  file: Blob,
  options: {
    readonly target: StudioPromptTarget
    readonly detail?: 'concise' | 'detailed'
    readonly language?: 'zh' | 'en'
    readonly model?: string
  },
  signal?: AbortSignal,
): Promise<StudioPromptDescribeResult> {
  const form = new FormData()
  const filename = file instanceof File && file.name ? file.name : 'reference.png'
  form.append('image', file, filename)
  form.append('target', options.target)
  form.append('detail', options.detail ?? 'detailed')
  form.append('language', options.language ?? 'zh')
  if (options.model) form.append('model', options.model)
  const { data } = await apiClient.post<StudioPromptDescribeResult>(`${base}/describe`, form, {
    ...sessionConfig(signal),
    headers: { 'Content-Type': 'multipart/form-data' },
    timeout: 75_000,
  })
  return data
}

export async function dataOrBlobUrlToImageFile(url: string, filename = 'reference.png'): Promise<File> {
  const res = await fetch(url)
  if (!res.ok) throw new Error('无法读取参考图片')
  const blob = await res.blob()
  const mime = blob.type || 'image/png'
  const ext = mime.includes('jpeg') || mime.includes('jpg') ? 'jpg' : mime.includes('webp') ? 'webp' : 'png'
  return new File([blob], filename.replace(/\.[^.]+$/, `.${ext}`), { type: mime })
}

export function formatPromptCost(cost?: number, currency = 'CNY'): string {
  if (cost == null || !Number.isFinite(cost) || cost <= 0) return ''
  const sym = currency.toUpperCase() === 'USD' ? '$' : '¥'
  if (cost < 0.0001) return `< ${sym}0.0001`
  if (cost < 0.01) return `${sym}${cost.toFixed(4)}`
  return `${sym}${cost.toFixed(3)}`
}

export function extractStudioPromptError(err: unknown, fallback: string): string {
  if (!err || typeof err !== 'object') return fallback
  const e = err as {
    response?: { status?: number; data?: { message?: string; error?: { message?: string }; reason?: string } }
    message?: string
  }
  const status = e.response?.status
  const msg = e.response?.data?.message || e.response?.data?.error?.message
  if (status === 402 || e.response?.data?.reason === 'INSUFFICIENT_BALANCE') {
    return msg || '当前永久余额不足（AI 提示词助手仅使用永久余额，不支持赠金）。'
  }
  if (status === 503) {
    return msg || 'AI 提示词助手暂未开启，请稍后再试。'
  }
  if (msg) return msg
  return e.message || fallback
}

export const IMAGE_STYLE_HINTS = [
  '商业影棚',
  '电影胶片',
  '极简海报',
  '国风写意',
  '二次元插画',
  '3D 盲盒材质',
] as const

export const VIDEO_STYLE_HINTS = [
  '电影级实拍',
  '商业广告质感',
  '柔和治愈氛围',
  '赛博霓虹夜景',
  '东方国风山水',
] as const
