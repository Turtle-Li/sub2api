export type BundleCapabilityDomain = 'chat' | 'image' | 'video' | 'tts' | 'stt' | 'bgm'

export type BundleTier = 'domain_l1' | 'scenario_l2'

export type BundleState = 'draft' | 'published' | 'disabled'

export type BundleEndpointScope =
  | 'any'
  | 'responses'
  | 'messages'
  | 'chat_completions'
  | 'embeddings'
  | 'gemini'
  | 'images_realtime'
  | 'images_batch'
  | 'videos'
  | 'audio_speech'
  | 'audio_transcriptions'
  | 'audio_music'

export type BundleModelMatchType = 'any' | 'exact' | 'prefix'

export type BundleResponseFormat = 'openai_list' | 'codex_manifest'

export interface BundleRoute {
  id?: number
  slot_key: string
  capability_domain: BundleCapabilityDomain
  endpoint_scope: BundleEndpointScope
  model_match_type: BundleModelMatchType
  model_pattern: string
  target_group_id: number
  priority: number
  enabled: boolean
}

export interface VirtualBundle {
  group_id: number
  name: string
  description: string
  is_exclusive: boolean
  tier: BundleTier
  template_code: string
  state: BundleState
  published_revision: number
  allow_team: boolean
  capabilities: BundleCapabilityDomain[]
  draft_routes: BundleRoute[]
  published_routes: BundleRoute[]
  draft_route_count: number
  published_route_count: number
  has_unpublished_changes: boolean
  active_key_count: number
  updated_at: string
}

export interface BundleTopologyNode {
  group_id: number
  name: string
  is_bundle: boolean
  tier?: BundleTier | string
  platform?: string
}

export interface VirtualBundleDetail extends VirtualBundle {
  topology: BundleTopologyNode[]
}

export interface VirtualBundleWriteRequest {
  name?: string
  description?: string
  is_exclusive?: boolean
  tier?: BundleTier
  template_code?: string
  allow_team?: boolean
  routes?: BundleRoute[]
  expected_updated_at?: string
  publish_immediately?: boolean
}

export interface BundleTemplateSlot {
  slot_key: string
  label: string
  capability_domain: BundleCapabilityDomain
  endpoint_scope: BundleEndpointScope
  model_match_type: BundleModelMatchType
  model_pattern: string
  priority: number
  optional: boolean
  upcoming: boolean
  suggested_group_ids: number[]
}

export interface BundleTemplate {
  code: string
  name: string
  description: string
  default_tier: BundleTier
  slots: BundleTemplateSlot[]
}

export interface BundleCandidateGroup {
  id: number
  name: string
  platform: string
  status: string
  is_bundle: boolean
  is_exclusive: boolean
  subscription_type: string
  detected_capabilities: BundleCapabilityDomain[]
}

export interface BundleTemplatesResponse {
  templates: BundleTemplate[]
  candidate_groups: BundleCandidateGroup[]
}

export interface BundleProfileMatchPair {
  key: string
  value: string
}

export interface BundleMatchRules {
  paths: string[]
  query_params: BundleProfileMatchPair[]
  user_agent_prefixes: string[]
  originator_values: string[]
  header_equals: BundleProfileMatchPair[]
}

export interface BundleFilterPolicy {
  allowed_capabilities: BundleCapabilityDomain[]
  allowed_protocols: string[]
  model_include_patterns: string[]
  model_exclude_patterns: string[]
  response_format: BundleResponseFormat
}

export interface BundleClientProfile {
  id: number
  code: string
  name: string
  description: string
  enabled: boolean
  is_builtin: boolean
  priority: number
  match_rules: BundleMatchRules
  filter_policy: BundleFilterPolicy
  revision: number
}

export type BundleClientProfileWriteRequest = Omit<
  BundleClientProfile,
  'id' | 'is_builtin' | 'revision'
> & {
  revision?: number
}

export interface BundleClientSimulationInput {
  path?: string
  query?: Record<string, string | string[]>
  user_agent?: string
  originator?: string
  headers?: Record<string, string>
  query_scope?: string
  query_format?: string
}

export interface BundleClientSelection {
  matched_profile: BundleClientProfile | null
  matched_profile_code: string
  matched_profile_name: string
  reason: string
  response_format: BundleResponseFormat
  explicit_scope: string
  explicit_capabilities?: BundleCapabilityDomain[]
}

export interface BundleExplainRequest {
  use_draft: boolean
  endpoint_path: string
  http_method: string
  model: string
  simulate_client?: BundleClientSimulationInput
}

export interface BundleRouteStep {
  group_id: number
  name: string
  is_bundle: boolean
  matched_route_id?: number
  platform?: string
}

export interface BundleElimination {
  route_id: number
  target_group_id: number
  reason: string
}

export interface BundleExplainClientSimulation {
  matched_profile_code: string
  matched_profile_name: string
  response_format: BundleResponseFormat
  visible_model_count: number
  hidden_model_count: number
  sample_visible_models: string[]
  sample_hidden_models: string[]
}

export interface BundleExplainResponse {
  entry_group_id: number
  leaf_group_id: number
  leaf_group_name: string
  resolved_platform: string
  bundle_revision: number
  route_chain: BundleRouteStep[]
  eliminated_candidates: BundleElimination[]
  matched: boolean
  capability_domain: string
  endpoint_scope: string
  reject_reason: string
  client_profile_simulation?: BundleExplainClientSimulation
}

export const BUNDLE_CAPABILITY_ORDER: BundleCapabilityDomain[] = [
  'chat',
  'image',
  'video',
  'tts',
  'stt',
  'bgm',
]

export const BUNDLE_ACTIVE_CAPABILITIES: BundleCapabilityDomain[] = [
  'chat',
  'image',
  'video',
  'tts',
  'stt',
]

export const BUNDLE_ENDPOINT_SCOPES_BY_CAPABILITY: Record<
  BundleCapabilityDomain,
  BundleEndpointScope[]
> = {
  chat: ['any', 'responses', 'messages', 'chat_completions', 'embeddings', 'gemini'],
  image: ['any', 'images_realtime', 'images_batch'],
  video: ['any', 'videos'],
  tts: ['any', 'audio_speech'],
  stt: ['any', 'audio_transcriptions'],
  bgm: ['any', 'audio_music'],
}

export const BUNDLE_ALL_PROTOCOLS: string[] = [
  'responses',
  'messages',
  'chat_completions',
  'embeddings',
  'gemini',
  'images_realtime',
  'images_batch',
  'videos',
  'audio_speech',
  'audio_transcriptions',
  'audio_music',
]
