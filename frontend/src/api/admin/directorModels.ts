import { apiClient } from '../client'

const directorModelsRoute = '/admin/media-studio/director-models'

export interface CanvasDirectorGroupRule {
  group_id: number
  all_models: boolean
  models?: string[]
}

export interface CanvasDirectorModelPolicy {
  restricted: boolean
  groups: CanvasDirectorGroupRule[]
}

export interface CanvasDirectorAdminGroup {
  id: number
  name: string
  description?: string
  platform: string
  rate_multiplier: number
  is_exclusive: boolean
  models: string[]
}

export interface CanvasDirectorAdminCatalog {
  creative_canvas_enabled: boolean
  playground_enabled: boolean
  groups: CanvasDirectorAdminGroup[]
}

export interface CanvasDirectorModelsResponse {
  revision: string
  policy: CanvasDirectorModelPolicy
  catalog: CanvasDirectorAdminCatalog
}

export interface CanvasDirectorModelPolicySnapshot {
  revision: string
  policy: CanvasDirectorModelPolicy
}

export interface UpdateCanvasDirectorModelsRequest {
  expected_revision: string
  policy: CanvasDirectorModelPolicy
}

export async function getCanvasDirectorModels(
  signal?: AbortSignal,
): Promise<CanvasDirectorModelsResponse> {
  const { data } = await apiClient.get<CanvasDirectorModelsResponse>(directorModelsRoute, { signal })
  return data
}

export async function updateCanvasDirectorModels(
  payload: UpdateCanvasDirectorModelsRequest,
): Promise<CanvasDirectorModelPolicySnapshot> {
  const { data } = await apiClient.put<CanvasDirectorModelPolicySnapshot>(
    directorModelsRoute,
    payload,
  )
  return data
}
