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

const directorWalletRoute = '/admin/media-studio/director-wallet'

export interface AdminDirectorWalletConfig {
  enabled: boolean
  pricing_group_id: number
  account_ids: number[]
  default_model?: string
  models?: string[]
}

export interface AdminDirectorWalletPricingGroup {
  id: number
  name: string
  platform: string
  rate_multiplier: number
  is_exclusive: boolean
}

export interface AdminDirectorWalletAccountOption {
  id: number
  name: string
  priority: number
  status: string
  schedulable: boolean
  group_ids: number[]
  ungrouped: boolean
  supported_models: string[]
}

export interface AdminDirectorWalletResolvedModel {
  id: string
  label?: string
  recommended?: boolean
  input_price_per_1m?: number
  output_price_per_1m?: number
  currency?: string
}

export interface AdminDirectorWalletPreview {
  ready: boolean
  error?: string
  pricing_group_name?: string
  rate_multiplier?: number
  currency?: string
  default_model?: string
  healthy_account_count?: number
  funding_source?: string
  bonus_balance_allowed?: boolean
  models: AdminDirectorWalletResolvedModel[]
}

export interface AdminDirectorWalletResponse {
  config: AdminDirectorWalletConfig
  pricing_groups: AdminDirectorWalletPricingGroup[]
  candidate_accounts: AdminDirectorWalletAccountOption[]
  resolved_preview: AdminDirectorWalletPreview
}

export async function getAdminDirectorWallet(
  signal?: AbortSignal,
): Promise<AdminDirectorWalletResponse> {
  const { data } = await apiClient.get<AdminDirectorWalletResponse>(directorWalletRoute, { signal })
  return data
}

export async function updateAdminDirectorWallet(payload: {
  expected: AdminDirectorWalletConfig
  config: AdminDirectorWalletConfig
}): Promise<AdminDirectorWalletResponse> {
  const { data } = await apiClient.put<AdminDirectorWalletResponse>(directorWalletRoute, payload)
  return data
}
