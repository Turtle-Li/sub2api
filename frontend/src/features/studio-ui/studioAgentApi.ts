import { apiClient } from '@/api/client'
import type { StudioGuideKind } from './guides'

export const STUDIO_AGENT_MAX_CHANNELS = 12

export interface StudioAgentChannel {
  id: number
  name: string
}

export interface StudioAgentKeyInfo {
  id: number
  channels: StudioAgentChannel[]
}

export interface StudioAgentSettings {
  channels: StudioAgentChannel[]
  key: StudioAgentKeyInfo | null
}

export interface CreateStudioAgentKeyResult {
  id: number
  token: string
}

function normalizeChannels(raw: unknown): StudioAgentChannel[] {
  if (!Array.isArray(raw)) return []
  return raw
    .filter(
      (item): item is { id: unknown; name: unknown } =>
        Boolean(item) && typeof item === 'object' && 'id' in item && 'name' in item
    )
    .map((item) => ({
      id: Number(item.id),
      name: String(item.name)
    }))
    .filter((item) => Number.isFinite(item.id) && item.id > 0)
}

export async function getStudioAgentSettings(kind: StudioGuideKind): Promise<StudioAgentSettings> {
  const { data } = await apiClient.get<StudioAgentSettings>(`/studio-agent/${kind}/settings`)
  const channels = normalizeChannels(data?.channels)
  const rawKey = data?.key
  const key =
    rawKey && typeof rawKey === 'object' && Number.isFinite(Number(rawKey.id))
      ? {
          id: Number(rawKey.id),
          channels: normalizeChannels(rawKey.channels)
        }
      : null

  return { channels, key }
}

export async function createStudioAgentKey(
  kind: StudioGuideKind,
  groupIds: number[]
): Promise<CreateStudioAgentKeyResult> {
  const uniqueIds = Array.from(new Set(groupIds.filter((id) => Number.isFinite(id) && id > 0)))
  if (uniqueIds.length === 0 || uniqueIds.length > STUDIO_AGENT_MAX_CHANNELS) {
    throw new Error(`请选择 1 至 ${STUDIO_AGENT_MAX_CHANNELS} 个授权渠道`)
  }
  const { data } = await apiClient.post<CreateStudioAgentKeyResult>(`/studio-agent/${kind}/keys`, {
    group_ids: uniqueIds
  })
  if (!data || typeof data.token !== 'string' || !data.token) {
    throw new Error('创建成功但未返回有效密钥，请刷新后检查当前 Key 状态')
  }
  return {
    id: Number(data.id),
    token: data.token
  }
}

export async function deleteStudioAgentKey(kind: StudioGuideKind, keyId: number): Promise<void> {
  await apiClient.delete(`/studio-agent/${kind}/keys/${keyId}`)
}

export function extractStudioAgentError(err: unknown, fallback: string): string {
  if (err && typeof err === 'object') {
    const candidate = err as {
      response?: { data?: { message?: unknown; error?: unknown } }
      message?: unknown
    }
    const serverMsg = candidate.response?.data?.message ?? candidate.response?.data?.error
    if (typeof serverMsg === 'string' && serverMsg.trim()) return serverMsg.trim()
    if (typeof candidate.message === 'string' && candidate.message.trim()) {
      return candidate.message.trim()
    }
  }
  return fallback
}
