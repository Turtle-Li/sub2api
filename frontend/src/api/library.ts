import { apiClient } from './client'

export type LibraryTab = 'skills' | 'ads' | 'aso' | 'playbooks' | 'directions'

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
  id: string
  slug?: string
  rid?: string
  app_id?: string
  title?: string
  name?: string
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
  visual_vibe?: string
  best_for?: string
  avoid_when?: string
  tone?: string
  flow?: string
  repo?: string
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

export interface LibraryMeta {
  enabled: boolean
  profile_name?: string
  generated_at?: string
  media_base_url?: string
  counts: Record<string, number>
  facets?: Record<string, Record<string, string[]>>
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
  tab: LibraryTab
  q?: string
  cat?: string
  tier?: string
  badge?: string
  tag?: string
  kind?: string
  ab_only?: boolean
  page?: number
  page_size?: number
}

const base = '/library'

export async function getLibraryMeta(signal?: AbortSignal): Promise<LibraryMeta> {
  const { data } = await apiClient.get<LibraryMeta>(`${base}/meta`, { signal })
  return data
}

export async function listLibraryItems(params: LibraryListParams, signal?: AbortSignal): Promise<LibraryPage> {
  const { data } = await apiClient.get<LibraryPage>(`${base}/items`, {
    params: {
      ...params,
      ab_only: params.ab_only ? 1 : undefined,
    },
    signal,
  })
  return data
}

export async function getLibraryItem(id: string, signal?: AbortSignal): Promise<LibraryDetail> {
  const { data } = await apiClient.get<LibraryDetail>(`${base}/items/${encodeURIComponent(id)}`, { signal })
  return data
}

export default {
  getLibraryMeta,
  listLibraryItems,
  getLibraryItem,
}
