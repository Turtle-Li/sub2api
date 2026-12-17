import { apiClient } from '../client'

export type MediaPublishKind = 'image' | 'video' | 'tts'
export type MediaPublishPhase = 'stage' | 'live' | 'unlist'
export type MediaPublishAllowlistAction = 'add' | 'keep' | 'remove'
export type MediaPublishUpstreamMode = 'sync_explicit' | 'keep' | 'auto_all'

export interface MediaPublishRevisions {
  policy: string
  group_updated_at: string
  accounts: Record<string, string>
}

export interface MediaPublishCodeCheck {
  status: 'ok' | 'missing' | 'unknown'
  spec: boolean
  catalogue: boolean
  db_constraint: 'ok' | 'missing' | 'n/a' | 'unknown'
}

export interface MediaPublishPricingCheck {
  status: 'ok' | 'missing' | 'invalid'
  storage: string
  currency: string
  required_tiers: string[]
  present: string[]
  invalid: string[]
  current_tiers: Record<string, number>
}

export interface MediaPublishAllowlistCheck {
  status: 'ok' | 'missing' | 'disabled'
  in_allowlist: boolean
  allowlist_enabled: boolean
  group_shape_after: string
}

export interface MediaPublishAccountReadiness {
  id: number
  name: string
  platform: string
  mode: 'explicit' | 'auto_all' | 'none'
  schedulable: boolean
  shared_groups?: boolean
  missing_skus: string[]
  extra_skus: string[]
  delisted_skus: string[]
  current_skus: string[]
}

export interface MediaPublishUpstreamCheck {
  status: 'ok' | 'partial' | 'missing'
  accounts: MediaPublishAccountReadiness[]
  live_catalog_synced_at?: string
}

export interface MediaPublishPolicyCheck {
  status: 'ok' | 'paused'
  disabled: boolean
  official_tiers: string[]
}

export interface MediaPublishMarginWorst {
  model?: string
  tier: string
  seconds: number
  rate: number
  user: number
  upstream_max: number
}

export interface MediaPublishMarginCheck {
  status: 'ok' | 'warn' | 'blocker' | 'n/a'
  worst?: MediaPublishMarginWorst
}

export interface MediaPublishBundleSurface {
  id: number
  name: string
  slot: string
  reachable: boolean
  reason?: string
}

export interface MediaPublishSurfacesCheck {
  api_gateway: boolean
  web_studio: boolean
  cli: boolean
  model_plaza: boolean
  bundles: MediaPublishBundleSurface[]
}

export interface MediaPublishChecks {
  code: MediaPublishCodeCheck
  pricing: MediaPublishPricingCheck
  allowlist: MediaPublishAllowlistCheck
  upstream: MediaPublishUpstreamCheck
  policy: MediaPublishPolicyCheck
  margin: MediaPublishMarginCheck
  surfaces: MediaPublishSurfacesCheck
}

export interface MediaPublishReadinessItem {
  model: string
  label: string
  kind: MediaPublishKind
  provider: string
  group_id: number
  group_name: string
  revisions: MediaPublishRevisions
  checks: MediaPublishChecks
  blockers: string[]
  warnings: string[]
}

export interface MediaPublishReadinessResponse {
  write_enabled: boolean
  items: MediaPublishReadinessItem[]
}

export interface MediaPublishPlanRequest {
  kind: MediaPublishKind
  model: string
  group_id: number
  phase: MediaPublishPhase
  pricing?: {
    currency?: string
    tiers: Record<string, number>
  }
  allowlist?: MediaPublishAllowlistAction
  upstream?: {
    account_ids: number[]
    mode: MediaPublishUpstreamMode
    convert_empty_to_explicit?: boolean
  }
  policy?: {
    disabled?: boolean
  }
}

export interface MediaPublishEntityDiff {
  entity: 'group' | 'account' | 'policy'
  entity_id: string
  field: string
  before: unknown
  after: unknown
}

export interface MediaPublishPlanResponse {
  plan_id: string
  write_enabled: boolean
  phase: MediaPublishPhase
  kind: MediaPublishKind
  model: string
  group_id: number
  revisions: MediaPublishRevisions
  diffs: MediaPublishEntityDiff[]
  blockers: string[]
  warnings: string[]
  margin: MediaPublishMarginCheck
  surfaces: MediaPublishSurfacesCheck
}

export interface MediaPublishApplyRequest extends MediaPublishPlanRequest {
  plan_id: string
  confirm: boolean
}

export interface MediaPublishApplyResponse {
  applied: boolean
  noop: boolean
  idempotent?: boolean
  plan_id: string
  group_id: number
  model: string
  phase: MediaPublishPhase
  invalidated_group_ids: number[]
  surfaces: MediaPublishSurfacesCheck
  warnings: string[]
}

export async function getMediaPublishReadiness(
  kind?: string,
  model?: string
): Promise<MediaPublishReadinessResponse> {
  const params: Record<string, string> = {}
  if (kind) params.kind = kind
  if (model) params.model = model
  const { data } = await apiClient.get<MediaPublishReadinessResponse>(
    '/admin/media-studio/readiness',
    { params }
  )
  return data
}

export async function planMediaPublish(
  req: MediaPublishPlanRequest
): Promise<MediaPublishPlanResponse> {
  const { data } = await apiClient.post<MediaPublishPlanResponse>(
    '/admin/media-studio/publish/plan',
    req
  )
  return data
}

export async function applyMediaPublish(
  req: MediaPublishApplyRequest
): Promise<MediaPublishApplyResponse> {
  const { data } = await apiClient.post<MediaPublishApplyResponse>(
    '/admin/media-studio/publish/apply',
    req
  )
  return data
}
