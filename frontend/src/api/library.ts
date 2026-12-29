import { apiClient } from './client'

export type LibraryTab = 'skills' | 'ads' | 'aso' | 'playbooks' | 'directions'

export type LibrarySort = '' | 'default' | 'stars' | 'plays' | 'days' | 'rev' | 'dl' | 'rat' | 'video_first'

export interface LibraryMediaUrls {
  thumb?: string
  cover?: string
  icon?: string
  on_img?: string
  off_img?: string
  on_clip?: string
  off_clip?: string
  loop?: string
  video?: string
  report_html?: string
  report_md?: string
  md?: string
  html?: string
  thumbs?: string[]
  shots?: string[]
  slides?: string[]
  images?: string[]
  preview_images?: string[]
  demo_files?: string[]
  [key: string]: unknown
}

export interface LibraryItem {
  card_tier?: string
  card_category?: string
  compare_mode?: string
  flags?: string | string[]
  stack?: string | string[]
  keywords?: string | string[]
  card_summary?: string
  card_best_for?: string | string[]
  card_avoid?: string | string[]
  id: string
  slug?: string
  rid?: string
  app_id?: string
  title?: string
  name?: string
  native_name?: string
  app?: string
  brand?: string
  dev?: string
  one?: string
  oneliner?: string
  description?: string
  sub?: string
  cat?: string
  category?: string
  track?: string
  platform?: string
  badge?: string
  verdict?: string
  verdict_note?: string
  tier?: string
  kind?: string
  style_tier?: string
  fit_tag?: string
  grade?: string
  visual_vibe?: string | string[]
  best_for?: string | string[]
  avoid_when?: string | string[]
  tone?: string
  flow?: string
  repo?: string
  repo_url?: string
  license?: string
  install_cmd?: string
  zero_install_prompt?: string
  stars?: number | string
  plays?: number | string
  likes?: number | string
  days?: number | string
  dur?: number | string
  slides_count?: number
  rev?: number | string
  dl?: number | string
  rat?: number | string
  published_date?: string
  has_ab_video?: boolean
  has_ab_image?: boolean
  domain_tags?: string[]
  tags?: string[]
  media_urls?: LibraryMediaUrls
  [key: string]: unknown
}

export interface LibraryAISearchMeta {
  available: boolean
  model?: string
  currency?: string
  funding_source?: string
  bonus_balance_allowed?: boolean
}

export interface LibraryMeta {
  cards_meta?: { skills_enriched: number; excluded_count: number }
  enabled: boolean
  profile_name?: string
  generated_at?: string
  media_base_url?: string
  counts: Record<string, number>
  facets?: Record<string, Record<string, string[]>>
  facet_counts?: Record<string, Record<string, Record<string, number>>>
  ai_search?: LibraryAISearchMeta
}

export interface LibraryPage {
  enabled: boolean
  tab: LibraryTab
  media_base_url?: string
  total: number
  page: number
  page_size: number
  has_more: boolean
  items: LibraryItem[]
}

export interface LibraryHandoff {
  ref_id: string
  ai_prompt: string
  cli_show: string
  cli_install?: string
  cli_fetch?: string
  upstream_install?: string
  zero_install_prompt?: string
  workbench_targets?: string[]
}

export interface LibraryDetail {
  enabled: boolean
  tab: LibraryTab
  media_base_url?: string
  item: LibraryItem
  content_markdown?: string
  handoff: LibraryHandoff
}

export interface LibraryListParams {
  stack?: string
  card_tier?: string
  exclude_flag?: string
  tab: LibraryTab
  q?: string
  cat?: string
  tier?: string
  badge?: string
  tag?: string
  kind?: string
  platform?: string
  track?: string
  tone?: string
  ab_only?: boolean
  has_video?: boolean
  sort?: LibrarySort
  page?: number
  page_size?: number
}

export interface LibraryPreviewCard {
  id: string
  tab: LibraryTab
  name?: string
  title?: string
  category?: string
  badge?: string
  stars?: number | string
  plays?: number | string
  days?: number | string
  rev?: number | string
  rat?: number | string
  platform?: string
  style_tier?: string
  tone?: string
  summary?: string
  media_urls?: LibraryMediaUrls
  safe_thumb_url?: string
  safe_thumb_urls?: string[]
}

export interface LibraryPublicPreview {
  enabled: boolean
  counts: Record<string, number>
  tabs: Partial<Record<'skills' | 'ads' | 'aso', LibraryPreviewCard[]>>
}

export interface LibraryBatchItem {
  tab: LibraryTab
  item: LibraryItem
}

export interface LibraryBatchResult {
  enabled: boolean
  media_base_url: string
  items: LibraryBatchItem[]
  not_found_ids: string[]
}

export interface LibraryExcludedSkill {
  slug: string
  name: string
  stars?: string
  category?: string
  repo: string
  exclude_reason: string
  verdict?: string
  alternative_guidance?: string
  alternative_slugs?: string[]
}

export interface LibraryExcludedWarning extends LibraryExcludedSkill {
  alternatives?: LibraryItem[]
}

export interface LibraryRecommendRequest {
  stack?: string[]
  constraints?: string[]
  exclude_flags?: string[]
  include_excluded_warnings?: boolean
  idea: string
  tab?: 'all' | LibraryTab
  limit?: number
  use_ai?: boolean
  cat?: string
  tier?: string
  badge?: string
  tag?: string
  kind?: string
  platform?: string
  track?: string
  tone?: string
  ab_only?: boolean
  has_video?: boolean
}

export interface LibraryRecommendation {
  card_tier?: string
  stack?: string[]
  flags?: string[]
  avoid_note?: string
  constraint_warnings?: string[]
  tab: LibraryTab
  item: LibraryItem
  reason: string
  how_to_use: string
  matched_tags?: string[]
  score?: number
}

export interface LibraryRecommendUsage {
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
}

export interface LibraryRecommendResult {
  excluded_warnings?: LibraryExcludedWarning[]
  compare_ids?: string[]
  compare_url?: string
  applied_constraints?: string[]
  enabled: boolean
  mode: 'ai_rerank' | 'smart_match'
  idea: string
  detected_intents?: string[]
  summary: string
  items: LibraryRecommendation[]
  filtered?: boolean
  model?: string
  actual_cost?: number
  currency?: string
  funding_source?: string
  usage?: LibraryRecommendUsage
  fallback_reason?: 'insufficient_balance' | 'ai_unavailable' | 'ai_failed' | string
  billing_note?: string
}

const base = '/library'

export async function getLibraryPublicPreview(signal?: AbortSignal): Promise<LibraryPublicPreview> {
  const { data } = await apiClient.get<LibraryPublicPreview>(`${base}/preview`, { signal })
  return data
}

export async function getLibraryMeta(signal?: AbortSignal): Promise<LibraryMeta> {
  const { data } = await apiClient.get<LibraryMeta>(`${base}/meta`, { signal })
  return data
}

export async function listLibraryItems(params: LibraryListParams, signal?: AbortSignal): Promise<LibraryPage> {
  const { data } = await apiClient.get<LibraryPage>(`${base}/items`, {
    params: {
      ...params,
      ab_only: params.ab_only ? 1 : undefined,
      has_video: params.has_video ? 1 : undefined,
      sort: params.sort && params.sort !== 'default' ? params.sort : undefined,
    },
    signal,
  })
  return data
}

export async function batchGetLibraryItems(ids: string[], signal?: AbortSignal): Promise<LibraryBatchResult> {
  const { data } = await apiClient.get<LibraryBatchResult>(`${base}/items/batch`, {
    params: { ids: ids.join(',') }, signal,
  })
  return data
}

export async function listLibraryExcludedSkills(q?: string, signal?: AbortSignal) {
  const { data } = await apiClient.get<{ enabled: boolean; count: number; items: LibraryExcludedSkill[] }>(
    `${base}/excluded`, { params: { q }, signal },
  )
  return data
}

export async function getLibraryItem(id: string, signal?: AbortSignal): Promise<LibraryDetail> {
  const { data } = await apiClient.get<LibraryDetail>(`${base}/items/${encodeURIComponent(id)}`, { signal })
  return data
}

export async function recommendLibraryItems(
  payload: LibraryRecommendRequest,
  signal?: AbortSignal,
): Promise<LibraryRecommendResult> {
  const { data } = await apiClient.post<LibraryRecommendResult>(`${base}/recommend`, payload, { signal })
  return data
}

export default {
  getLibraryPublicPreview,
  getLibraryMeta,
  listLibraryItems,
  getLibraryItem,
  batchGetLibraryItems,
  listLibraryExcludedSkills,
  recommendLibraryItems,
}
