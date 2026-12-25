import { createPinia } from 'pinia'
import { i18n, initI18n } from '@/i18n'
import type { MediaToolsQuota } from '@/api/mediaTools'

export const quota: MediaToolsQuota = {
  available: true, enabled: true, reset_at: '2026-12-27T00:00:00+08:00', queue_depth: 0, max_queue: 4, per_minute_limit: 5,
  image: { used: 4, remaining: 13, limit: 17, max_bytes: 3145728, tools: ['remove-bg', 'inpaint', 'face-restore'] },
  stt: { used: 2, remaining: 7, limit: 9, max_bytes: 7340032, engines: ['whisper', 'sensevoice'] },
}
export async function setupLocale() {
  i18n.global.locale.value = 'zh'
  await initI18n()
}
export function plugins() { return [createPinia(), i18n] }
