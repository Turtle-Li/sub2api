import { apiClient } from './client'
import type {
  AdminDigitalAssetsOverview,
  AdminTeamDigitalAssetPolicyPayload,
  AdminTeamDigitalAssetUsage,
  AdminUserDigitalAssetPolicyPayload,
  AdminUserDigitalAssetUsage,
  CharacterCardAssemblePayload,
  CharacterCardBundle,
  CharacterResolveRequest,
  CharacterResolveResponse,
  DigitalAsset,
  DigitalAssetCreatePayload,
  DigitalAssetItem,
  DigitalAssetResolvedPayload,
  DigitalAssetShare,
  DigitalAssetStorageQuota,
  DigitalAssetType,
  DigitalAssetTypeDescriptor,
  DigitalAssetUpdatePayload,
  EphemeralCloudMediaView,
  PersonalDigitalAssetsView,
  PromoteEphemeralAssetPayload,
  TeamDigitalAssetsView,
} from '@/types/digitalAsset'

export function buildAssetReferenceURI(assetId: string, slot?: string): string {
  const id = String(assetId || '').trim()
  if (!id) return ''
  const s = String(slot || '').trim()
  return s ? `asset://${id}#${s}` : `asset://${id}`
}

export function formatStorageBytes(bytes: number | undefined | null): string {
  const b = Math.max(0, Number(bytes || 0))
  if (b < 1024) return `${b} B`
  if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`
  if (b < 1024 * 1024 * 1024) return `${(b / (1024 * 1024)).toFixed(1)} MB`
  return `${(b / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

export function formatStorageMB(mb: number | undefined | null): string {
  const m = Math.max(0, Number(mb || 0))
  if (m >= 1024) {
    const gb = m / 1024
    return Number.isInteger(gb) ? `${gb} GB` : `${gb.toFixed(1)} GB`
  }
  return `${m} MB`
}

function cleanParams(params?: Record<string, unknown>): Record<string, unknown> | undefined {
  if (!params) return undefined
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') {
      out[k] = v
    }
  }
  return Object.keys(out).length > 0 ? out : undefined
}

export const digitalAssetAPI = {
  async getTypes(): Promise<DigitalAssetTypeDescriptor[]> {
    const { data } = await apiClient.get<{ types: DigitalAssetTypeDescriptor[] }>('/assets/types')
    return data.types || []
  },

  async listPersonal(params?: {
    type?: DigitalAssetType | ''
    q?: string
    limit?: number
    offset?: number
  }): Promise<PersonalDigitalAssetsView> {
    const { data } = await apiClient.get<PersonalDigitalAssetsView>('/assets/personal', {
      params: cleanParams(params),
    })
    return {
      ...data,
      items: data.items || [],
      shareable_teams: data.shareable_teams || [],
      types: data.types || [],
    }
  },

  async createPersonal(payload: DigitalAssetCreatePayload): Promise<DigitalAsset> {
    const { data } = await apiClient.post<DigitalAsset>('/assets/personal', payload)
    return data
  },

  async listUsable(params?: {
    type?: DigitalAssetType | ''
    q?: string
    limit?: number
    offset?: number
  }): Promise<DigitalAsset[]> {
    const { data } = await apiClient.get<{ items: DigitalAsset[] }>('/assets/usable', {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async getAsset(publicId: string): Promise<DigitalAsset> {
    const { data } = await apiClient.get<DigitalAsset>(`/assets/${encodeURIComponent(publicId)}`)
    return data
  },

  async updateAsset(publicId: string, payload: DigitalAssetUpdatePayload): Promise<DigitalAsset> {
    const { data } = await apiClient.patch<DigitalAsset>(`/assets/${encodeURIComponent(publicId)}`, payload)
    return data
  },

  async deleteAsset(publicId: string): Promise<{ ok: boolean }> {
    const { data } = await apiClient.delete<{ ok: boolean }>(`/assets/${encodeURIComponent(publicId)}`)
    return data
  },

  async shareToTeam(publicId: string, teamId: number): Promise<DigitalAssetShare> {
    const { data } = await apiClient.post<DigitalAssetShare>(
      `/assets/${encodeURIComponent(publicId)}/shares`,
      { team_id: teamId }
    )
    return data
  },

  async unshareFromTeam(publicId: string, teamId: number): Promise<{ ok: boolean }> {
    const { data } = await apiClient.delete<{ ok: boolean }>(
      `/assets/${encodeURIComponent(publicId)}/shares/${teamId}`
    )
    return data
  },

  async listTeamAssets(
    teamId: number,
    params?: { type?: DigitalAssetType | ''; q?: string }
  ): Promise<TeamDigitalAssetsView> {
    const { data } = await apiClient.get<TeamDigitalAssetsView>(`/teams/${teamId}/assets`, {
      params: cleanParams(params),
    })
    return {
      ...data,
      team_owned: data.team_owned || [],
      shared_from_members: data.shared_from_members || [],
      types: data.types || [],
    }
  },

  async createTeamAsset(teamId: number, payload: DigitalAssetCreatePayload): Promise<DigitalAsset> {
    const { data } = await apiClient.post<DigitalAsset>(`/teams/${teamId}/assets`, payload)
    return data
  },

  async getPersonalStorageQuota(): Promise<DigitalAssetStorageQuota> {
    const { data } = await apiClient.get<DigitalAssetStorageQuota>('/assets/storage-quota')
    return data
  },

  async getTeamStorageQuota(teamId: number): Promise<DigitalAssetStorageQuota> {
    const { data } = await apiClient.get<DigitalAssetStorageQuota>(`/teams/${teamId}/storage-quota`)
    return data
  },

  async uploadItem(
    publicId: string,
    file: File,
    slot: string,
    meta?: { title?: string; width?: number; height?: number; duration_ms?: number }
  ): Promise<DigitalAssetItem> {
    const fd = new FormData()
    fd.append('file', file)
    fd.append('slot', slot)
    if (meta?.title) fd.append('title', meta.title)
    if (meta?.width) fd.append('width', String(meta.width))
    if (meta?.height) fd.append('height', String(meta.height))
    if (meta?.duration_ms) fd.append('duration_ms', String(meta.duration_ms))
    const { data } = await apiClient.post<DigitalAssetItem>(
      `/assets/${encodeURIComponent(publicId)}/items`,
      fd,
      { headers: { 'Content-Type': 'multipart/form-data' } }
    )
    return data
  },

  async deleteItem(publicId: string, itemId: number): Promise<{ ok: boolean }> {
    const { data } = await apiClient.delete<{ ok: boolean }>(
      `/assets/${encodeURIComponent(publicId)}/items/${itemId}`
    )
    return data
  },

  async resolveAsset(
    publicId: string,
    options?: { slot?: string; ttl_seconds?: number }
  ): Promise<DigitalAssetResolvedPayload> {
    const { data } = await apiClient.post<DigitalAssetResolvedPayload>(
      `/assets/${encodeURIComponent(publicId)}/resolve`,
      options || {}
    )
    return data
  },

  async fetchItemBlobUrl(publicId: string, itemId: number): Promise<string> {
    const res = await apiClient.get<Blob>(
      `/assets/${encodeURIComponent(publicId)}/items/${itemId}/content`,
      { responseType: 'blob' }
    )
    return URL.createObjectURL(res.data)
  },

  async fetchAuthorizedBlobUrl(apiPath: string): Promise<string> {
    const clean = String(apiPath || '').trim()
    if (!clean) return ''
    const rel = clean.startsWith('/api/v1/') ? clean.slice('/api/v1'.length) : clean
    const res = await apiClient.get<Blob>(rel, { responseType: 'blob' })
    return URL.createObjectURL(res.data)
  },

  async listEphemeral(params?: {
    kind?: string
    limit?: number
  }): Promise<EphemeralCloudMediaView> {
    const { data } = await apiClient.get<EphemeralCloudMediaView>('/assets/ephemeral', {
      params: cleanParams(params),
    })
    return {
      ...data,
      counts: data.counts || {},
      items: data.items || [],
    }
  },

  async promoteEphemeral(payload: PromoteEphemeralAssetPayload): Promise<DigitalAsset> {
    const { data } = await apiClient.post<DigitalAsset>('/assets/ephemeral/promote', payload)
    return data
  },

  async listCharacters(params?: {
    q?: string
    space?: 'all' | 'personal' | 'team' | 'team_shared'
    limit?: number
  }): Promise<CharacterCardBundle[]> {
    const { data } = await apiClient.get<{ items: CharacterCardBundle[] }>('/assets/characters', {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async getCharacterBundle(publicId: string): Promise<CharacterCardBundle> {
    const { data } = await apiClient.get<CharacterCardBundle>(
      `/assets/${encodeURIComponent(publicId)}/character-bundle`
    )
    return data
  },

  async assembleCharacterCard(payload: CharacterCardAssemblePayload): Promise<CharacterCardBundle> {
    const { data } = await apiClient.post<CharacterCardBundle>('/assets/characters/assemble', payload)
    return data
  },

  async resolveCharacters(payload: CharacterResolveRequest): Promise<CharacterResolveResponse> {
    const { data } = await apiClient.post<CharacterResolveResponse>('/assets/characters/resolve', payload)
    return data
  },

  async fetchContentBlob(contentPath: string): Promise<Blob> {
    const clean = String(contentPath || '').trim()
    if (!clean) throw new Error('无效的资产内容路径')
    const rel = clean.startsWith('/api/v1/') ? clean.slice('/api/v1'.length) : clean
    const res = await apiClient.get<Blob>(rel, { responseType: 'blob' })
    return res.data
  },
}

export const adminDigitalAssetAPI = {
  async getOverview(): Promise<AdminDigitalAssetsOverview> {
    const { data } = await apiClient.get<AdminDigitalAssetsOverview>('/admin/assets/overview', {
      skipAuthReplay: true,
    })
    return {
      ...data,
      by_type: data.by_type || {},
    }
  },

  async listUsers(params?: {
    q?: string
    only_restricted?: boolean
    limit?: number
    offset?: number
  }): Promise<AdminUserDigitalAssetUsage[]> {
    const { data } = await apiClient.get<{ items: AdminUserDigitalAssetUsage[] }>('/admin/assets/users', {
      params: cleanParams(params),
      skipAuthReplay: true,
    })
    return data.items || []
  },

  async updateUserPolicy(
    userId: number,
    payload: AdminUserDigitalAssetPolicyPayload
  ): Promise<{ ok: boolean }> {
    const { data } = await apiClient.patch<{ ok: boolean }>(
      `/admin/assets/users/${userId}/policy`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },

  async listTeams(params?: {
    q?: string
    only_restricted?: boolean
    limit?: number
    offset?: number
  }): Promise<AdminTeamDigitalAssetUsage[]> {
    const { data } = await apiClient.get<{ items: AdminTeamDigitalAssetUsage[] }>('/admin/assets/teams', {
      params: cleanParams(params),
      skipAuthReplay: true,
    })
    return data.items || []
  },

  async updateTeamPolicy(
    teamId: number,
    payload: AdminTeamDigitalAssetPolicyPayload
  ): Promise<{ ok: boolean }> {
    const { data } = await apiClient.patch<{ ok: boolean }>(
      `/admin/assets/teams/${teamId}/policy`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },
}

export default digitalAssetAPI
