import type {
  PlazaGroupAvailability,
  PlazaLongContextBasis,
  PlazaOfficialPricing,
  PlazaTimePricing,
} from '@/api/modelPlaza'
import type { UserSupportedModelPricing } from '@/api/channels'

export type PlaygroundProtocol =
  | 'openai_chat'
  | 'openai_responses'
  | 'anthropic_messages'
  | 'gemini_native'

export type PlaygroundThinkingMode =
  | 'none'
  | 'anthropic_adaptive'
  | 'anthropic_budget'
  | 'openai_effort'
  | 'gemini_level'
  | 'gemini_budget'
  | 'deepseek_reasoner'

export type PlaygroundPromptCacheMode =
  | 'none'
  | 'anthropic_explicit'
  | 'openai_key'
  | 'auto_observed'

export type PlaygroundReasoningEffort = 'low' | 'medium' | 'high' | 'xhigh'

export type PlaygroundCacheTTL = '5m' | '1h'

export interface PlaygroundModelCapabilities {
  supports_thinking: boolean
  thinking_mode: PlaygroundThinkingMode
  supported_thinking_levels?: string[]
  allows_temperature: boolean
  allows_top_p: boolean
  forbid_temp_and_top_p_together: boolean
  forbid_sampling_when_thinking: boolean
  supports_prompt_cache: boolean
  prompt_cache_mode: PlaygroundPromptCacheMode
  min_cache_tokens: number
  is_coding_featured: boolean
}

export type PlaygroundDirectChannelId = 'openai' | 'gemini' | 'anthropic'

export const PLAYGROUND_WALLET_GROUP_ID = -1
export const PLAYGROUND_DIRECT_OPENAI_ID = -1
export const PLAYGROUND_DIRECT_GEMINI_ID = -2
export const PLAYGROUND_DIRECT_ANTHROPIC_ID = -3

export function directChannelGroupId(channelId: string): number {
  switch (channelId.toLowerCase()) {
    case 'openai':
      return PLAYGROUND_DIRECT_OPENAI_ID
    case 'gemini':
      return PLAYGROUND_DIRECT_GEMINI_ID
    case 'anthropic':
      return PLAYGROUND_DIRECT_ANTHROPIC_ID
    default:
      return PLAYGROUND_WALLET_GROUP_ID
  }
}

export function isManagedWalletGroupId(groupId: number | null | undefined): boolean {
  return typeof groupId === 'number' && groupId < 0
}

export interface PlaygroundCatalogModel {
  name: string
  platform: string
  supported_protocols: PlaygroundProtocol[]
  default_protocol: PlaygroundProtocol
  capabilities: PlaygroundModelCapabilities
  pricing: UserSupportedModelPricing | null
  official_pricing: PlazaOfficialPricing | null
  long_context_basis?: PlazaLongContextBasis
  time_pricing?: PlazaTimePricing | null
  recommended?: boolean
  tags?: string[]
  best_for?: string
}

export interface PlaygroundCatalogGroup {
  id: number
  name: string
  description: string
  platform: string
  subscription_type: string
  rate_multiplier: number
  user_rate_multiplier?: number | null
  peak_rate_enabled: boolean
  peak_start: string
  peak_end: string
  peak_rate_multiplier: number
  is_exclusive: boolean
  long_context_pricing_enabled: boolean
  display_currency?: 'USD' | 'CNY'
  display_usd_rate?: number
  has_active_subscription: boolean
  claude_code_only?: boolean
  has_fallback_group?: boolean
  availability?: PlazaGroupAvailability | null
  models: PlaygroundCatalogModel[]
  channel_id?: PlaygroundDirectChannelId | string
  is_managed_wallet?: boolean
  funding_source?: string
  bonus_balance_allowed?: boolean
  healthy_account_count?: number
  default_model?: string
}

export interface PlaygroundDirectChannel {
  channel_id: PlaygroundDirectChannelId | string
  platform: string
  name: string
  description?: string
  default_model?: string
  pricing_group_name?: string
  rate_multiplier?: number
  display_currency?: 'USD' | 'CNY'
  display_usd_rate?: number
  funding_source?: string
  bonus_balance_allowed?: boolean
  healthy_account_count?: number
  models: PlaygroundCatalogModel[]
}

export interface PlaygroundManagedWalletCatalog {
  enabled: boolean
  default_model?: string
  pricing_group_name?: string
  rate_multiplier?: number
  display_currency?: 'USD' | 'CNY'
  display_usd_rate?: number
  funding_source?: string
  bonus_balance_allowed?: boolean
  healthy_account_count?: number
  models: PlaygroundCatalogModel[]
  channels?: PlaygroundDirectChannel[]
}

export interface PlaygroundKeySummary {
  id: number
  name: string
  group_id: number | null
  status: string
  masked_key: string
  quota: number
  quota_used: number
  expires_at: string | null
  has_ip_restriction: boolean
  created?: boolean
}

export interface PlaygroundUserSummary {
  balance: number
  concurrency: number
  is_simple_mode: boolean
  has_any_key: boolean
  active_subscription_group_ids: number[]
}

export interface PlaygroundLimits {
  max_request_body_bytes: number
  max_concurrent_runs: number
  rate_limit_per_minute: number
  default_max_tokens: number
}

export interface PlaygroundCatalogResponse {
  groups: PlaygroundCatalogGroup[]
  keys: PlaygroundKeySummary[]
  user_summary: PlaygroundUserSummary
  limits: PlaygroundLimits
}

export interface PlaygroundUsageRecord {
  request_id: string
  model: string
  requested_model?: string | null
  response_model?: string | null
  group_id?: number | null
  api_key_id: number
  input_tokens: number
  output_tokens: number
  cache_creation_tokens: number
  cache_read_tokens: number
  cache_creation_5m_tokens: number
  cache_creation_1h_tokens: number
  input_cost: number
  output_cost: number
  cache_creation_cost: number
  cache_read_cost: number
  total_cost: number
  actual_cost: number
  rate_multiplier: number
  currency: string
  billing_type: number
  billing_mode?: string | null
  cache_ttl_overridden: boolean
  long_context_billing_applied: boolean
  first_token_ms?: number | null
  duration_ms?: number | null
  cache_savings_actual: number
  cache_hit_ratio: number
  created_at: string
}

export type PlaygroundErrorAction =
  | 'none'
  | 'recharge'
  | 'subscribe'
  | 'switch_key'
  | 'create_key'
  | 'switch_model'
  | 'retry'

export interface PlaygroundNormalizedError {
  status: number
  code: string
  message: string
  isTokenExpired: boolean
  action: PlaygroundErrorAction
  retryAfterSeconds?: number
}

export type PlaygroundStreamEvent =
  | {
      type: 'meta'
      clientRequestId?: string
      responseId?: string
      responseModel?: string
    }
  | { type: 'thinking_delta'; text: string }
  | { type: 'text_delta'; text: string }
  | {
      type: 'usage'
      inputTokens?: number
      outputTokens?: number
      reasoningTokens?: number
      cacheReadTokens?: number
      cacheCreationTokens?: number
      cacheCreation5mTokens?: number
      cacheCreation1hTokens?: number
      /** OpenAI / Gemini raw prompt tokens already include cached tokens; mark normalized flag. */
      inputIncludesCache?: boolean
    }
  | { type: 'done'; finishReason?: string }
  | { type: 'error'; error: PlaygroundNormalizedError }

export interface PlaygroundParams {
  systemPrompt: string
  temperature: number | null
  topP: number | null
  maxTokens: number
  thinkingEnabled: boolean
  reasoningEffort: PlaygroundReasoningEffort
  thinkingBudget: number
  promptCachingEnabled: boolean
  cacheTTL: PlaygroundCacheTTL
}

export interface PlaygroundSlotConfig {
  groupId: number | null
  modelName: string
  protocol: PlaygroundProtocol
  apiKeyId: number | null
  params: PlaygroundParams
}

export type PlaygroundRunStatus =
  | 'idle'
  | 'waiting_first_token'
  | 'thinking'
  | 'streaming'
  | 'done'
  | 'aborted'
  | 'error'

export interface PlaygroundMessageMetrics {
  clientRequestId?: string
  responseId?: string
  responseModel?: string
  requestedGroupId?: number | null
  settledGroupId?: number | null
  ttftMs: number | null
  durationMs: number | null
  thinkingDurationMs: number | null
  tps: number | null
  inputTokens: number
  outputTokens: number
  reasoningTokens: number
  cacheReadTokens: number
  cacheCreationTokens: number
  cacheCreation5mTokens: number
  cacheCreation1hTokens: number
  estimatedCost: number | null
  estimatedCacheSavings: number | null
  billingAligned: boolean
  billingPending: boolean
  billingType: number // 0=balance, 1=subscription
  actualCost: number | null
  totalCost: number | null
  rateMultiplier: number | null
  cacheSavingsActual: number | null
  cacheHitRatio: number | null
  longContextApplied: boolean
  cacheTtlOverridden: boolean
  finishReason?: string
}

export interface PlaygroundMessage {
  id: string
  turnId?: string
  role: 'user' | 'assistant'
  content: string
  thinking?: string
  createdAt: number
  status?: PlaygroundRunStatus
  modelName?: string
  groupId?: number | null
  groupName?: string
  protocol?: PlaygroundProtocol
  error?: PlaygroundNormalizedError | null
  metrics?: PlaygroundMessageMetrics | null
}

export type PlaygroundMode = 'single' | 'compare'

export type PlaygroundLabTab = 'studio' | 'arena'

export type PlaygroundArenaVote = 'A' | 'B' | 'tie' | null

export interface PlaygroundAttachedLibraryItem {
  id: string
  refId: string
  tab: 'skills' | 'ads' | 'aso' | 'playbooks' | 'directions'
  title: string
  summary: string
  badge?: string
  category?: string
  thumb?: string
  recommendsSandbox: boolean
}

export interface PlaygroundSession {
  id: string
  userId: number
  title: string
  mode: PlaygroundMode
  createdAt: number
  updatedAt: number
  slotA: PlaygroundSlotConfig
  slotB: PlaygroundSlotConfig
  messagesA: PlaygroundMessage[]
  messagesB: PlaygroundMessage[]
}

export interface PlaygroundPreset {
  id: string
  titleKey: string
  descKey: string
  badgeKey: string
  recommendedMode: PlaygroundMode
  labTab?: PlaygroundLabTab
  recommendedCache?: boolean
  defaultVars?: Record<string, string>
  systemPrompt: string
  prompt: string
  followUpPrompt?: string
}
