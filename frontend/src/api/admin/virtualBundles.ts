import { apiClient } from '../client'
import type {
  BundleClientProfile,
  BundleClientProfileWriteRequest,
  BundleClientSelection,
  BundleClientSimulationInput,
  BundleExplainRequest,
  BundleExplainResponse,
  BundleTemplatesResponse,
  VirtualBundle,
  VirtualBundleDetail,
  VirtualBundleWriteRequest,
} from '@/types/virtualBundle'

export interface ListVirtualBundlesParams {
  state?: string
  tier?: string
  search?: string
}

export async function getTemplates(): Promise<BundleTemplatesResponse> {
  const { data } = await apiClient.get<BundleTemplatesResponse>('/admin/bundles/templates')
  return data
}

export async function listBundles(params?: ListVirtualBundlesParams): Promise<VirtualBundle[]> {
  const { data } = await apiClient.get<{ items: VirtualBundle[] }>('/admin/bundles', { params })
  return data.items ?? []
}

export async function getBundle(groupId: number): Promise<VirtualBundleDetail> {
  const { data } = await apiClient.get<VirtualBundleDetail>(`/admin/bundles/${groupId}`)
  return data
}

export async function createBundle(payload: VirtualBundleWriteRequest): Promise<VirtualBundle> {
  const { data } = await apiClient.post<VirtualBundle>('/admin/bundles', payload)
  return data
}

export async function updateBundle(
  groupId: number,
  payload: VirtualBundleWriteRequest
): Promise<VirtualBundle> {
  const { data } = await apiClient.put<VirtualBundle>(`/admin/bundles/${groupId}`, payload)
  return data
}

export async function publishBundle(groupId: number): Promise<VirtualBundle> {
  const { data } = await apiClient.post<VirtualBundle>(`/admin/bundles/${groupId}/publish`)
  return data
}

export async function setBundleState(
  groupId: number,
  state: 'published' | 'disabled'
): Promise<VirtualBundle> {
  const { data } = await apiClient.post<VirtualBundle>(`/admin/bundles/${groupId}/state`, {
    state,
  })
  return data
}

export async function deleteBundle(groupId: number): Promise<{ deleted: boolean }> {
  const { data } = await apiClient.delete<{ deleted: boolean }>(`/admin/bundles/${groupId}`)
  return data
}

export async function explainBundle(
  groupId: number,
  payload: BundleExplainRequest
): Promise<BundleExplainResponse> {
  const { data } = await apiClient.post<BundleExplainResponse>(
    `/admin/bundles/${groupId}/explain`,
    payload
  )
  return data
}

export async function listClientProfiles(): Promise<BundleClientProfile[]> {
  const { data } = await apiClient.get<{ items: BundleClientProfile[] }>(
    '/admin/bundles/client-profiles'
  )
  return data.items ?? []
}

export async function createClientProfile(
  payload: BundleClientProfileWriteRequest
): Promise<BundleClientProfile> {
  const { data } = await apiClient.post<BundleClientProfile>(
    '/admin/bundles/client-profiles',
    payload
  )
  return data
}

export async function updateClientProfile(
  id: number,
  payload: BundleClientProfileWriteRequest
): Promise<BundleClientProfile> {
  const { data } = await apiClient.put<BundleClientProfile>(
    `/admin/bundles/client-profiles/${id}`,
    payload
  )
  return data
}

export async function deleteClientProfile(id: number): Promise<{ deleted: boolean }> {
  const { data } = await apiClient.delete<{ deleted: boolean }>(
    `/admin/bundles/client-profiles/${id}`
  )
  return data
}

export async function resetClientProfile(id: number): Promise<BundleClientProfile> {
  const { data } = await apiClient.post<BundleClientProfile>(
    `/admin/bundles/client-profiles/${id}/reset`
  )
  return data
}

export async function simulateClientProfile(
  payload: BundleClientSimulationInput
): Promise<BundleClientSelection> {
  const { data } = await apiClient.post<BundleClientSelection>(
    '/admin/bundles/client-profiles/simulate',
    payload
  )
  return data
}

export const virtualBundlesAPI = {
  getTemplates,
  listBundles,
  getBundle,
  createBundle,
  updateBundle,
  publishBundle,
  setBundleState,
  deleteBundle,
  explainBundle,
  listClientProfiles,
  createClientProfile,
  updateClientProfile,
  deleteClientProfile,
  resetClientProfile,
  simulateClientProfile,
}

export default virtualBundlesAPI
