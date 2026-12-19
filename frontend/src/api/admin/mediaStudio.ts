import { apiClient } from '../client'

const modelPolicyRoute = '/admin/media-studio/model-policy'
const agentGuideRoute = '/admin/media-studio/agent-guide'

export type MediaStudioModelKind = 'image' | 'video'

export type MediaStudioOfficialPriceCurrency = 'CNY' | 'USD'

export type MediaStudioOfficialPriceUnit = 'image' | 'second' | 'video'

/**
 * Independent official reference price for display/comparison only.
 * Never used as site billing or settlement pricing.
 */
export interface MediaStudioOfficialPrice {
  amount: number
  currency: MediaStudioOfficialPriceCurrency
  unit: MediaStudioOfficialPriceUnit
  source_name: string
  source_url: string
  verified_on: string
}

export type MediaStudioOfficialPrices = Record<string, MediaStudioOfficialPrice>

export type MediaStudioPlazaStatus = 'auto' | 'delisted' | 'hidden'

export interface MediaStudioModelPolicyEntry {
  disabled: boolean
  official_prices?: MediaStudioOfficialPrices | null
  plaza_status?: MediaStudioPlazaStatus | ''
  replacement_model?: string
  plaza_notice_until?: string
}

export interface MediaStudioModelPolicyUpdateEntry {
  disabled: boolean
  official_prices: MediaStudioOfficialPrices
  plaza_status?: MediaStudioPlazaStatus
  replacement_model?: string
  plaza_notice_until?: string
}

export interface MediaStudioModelPolicyModels {
  image: Record<string, MediaStudioModelPolicyEntry>
  video: Record<string, MediaStudioModelPolicyEntry>
}

export interface MediaStudioModelPolicySnapshot {
  revision: string
  models: MediaStudioModelPolicyModels
}

export type MediaStudioVideoPriceStorage = 'model_pricing' | 'video_model_prices'

export interface MediaStudioCCRoutingTier {
  per_second_cost?: number
  per_request_cost?: number
  ref_video_request_cost?: number
  max_request_cost?: number
  active_sku_count: number
}

export interface VideoPriceMetadata {
  provider?: string
  currency?: 'CNY' | 'USD'
  billing_strategy?: string
  pricing_mode?: string
  min_seconds?: number
  price_tiers?: readonly string[]
  managed_by?: 'manual' | 'dispatch'
}

export interface MediaStudioCCRoutingStatus extends VideoPriceMetadata {
  live: boolean
  synced_at?: string
  pricing_model?: 'per_second' | 'base_plus_second' | string
  min_seconds: number
  max_seconds: number
  tiers: Record<string, MediaStudioCCRoutingTier>
  removed_skus?: string[]
}

export interface MediaStudioVideoModel extends VideoPriceMetadata {
  id: string
  label: string
  group_id: number
  dispatch_enabled: boolean
  price_storage: MediaStudioVideoPriceStorage
  price_tiers: string[]
  official_price_tiers: string[]
  upstream_routing?: MediaStudioCCRoutingStatus
  registry_status?: string
  replacement_model?: string
  delisted_at?: string
  plaza_notice_until?: string
}

export interface MediaStudioVideoCatalog {
  enabled: boolean
  models: MediaStudioVideoModel[]
}

export interface MediaStudioModelPolicyResponse {
  policy: MediaStudioModelPolicySnapshot
  video: MediaStudioVideoCatalog
}

export interface UpdateMediaStudioModelPolicyRequest {
  expected_revision: string
  kind: MediaStudioModelKind
  model: string
  policy: MediaStudioModelPolicyUpdateEntry
}

export async function getMediaStudioModelPolicy(
  signal?: AbortSignal,
): Promise<MediaStudioModelPolicyResponse> {
  const { data } = await apiClient.get<MediaStudioModelPolicyResponse>(modelPolicyRoute, { signal })
  return data
}

/**
 * Persists a single model's workspace toggle and official reference prices.
 * Leaves 409 conflict errors from apiClient untouched for caller re-read/confirmation.
 */
export async function updateMediaStudioModelPolicy(
  change: UpdateMediaStudioModelPolicyRequest,
): Promise<MediaStudioModelPolicySnapshot> {
  const { data } = await apiClient.put<MediaStudioModelPolicySnapshot>(modelPolicyRoute, change)
  return data
}

export interface MediaStudioAgentGuideSnapshot {
  kind: MediaStudioModelKind
  markdown: string
  customized: boolean
  revision: string
}

export interface UpdateMediaStudioAgentGuideRequest {
  kind: MediaStudioModelKind
  markdown: string
  expected_revision: string
}

export async function getMediaStudioAgentGuide(
  kind: MediaStudioModelKind,
  signal?: AbortSignal,
): Promise<MediaStudioAgentGuideSnapshot> {
  const { data } = await apiClient.get<MediaStudioAgentGuideSnapshot>(agentGuideRoute, {
    params: { kind },
    signal,
  })
  return data
}

export async function updateMediaStudioAgentGuide(
  payload: UpdateMediaStudioAgentGuideRequest,
): Promise<MediaStudioAgentGuideSnapshot> {
  const { data } = await apiClient.put<MediaStudioAgentGuideSnapshot>(agentGuideRoute, payload)
  return data
}
