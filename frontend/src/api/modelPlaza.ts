/**
 * Model Plaza API（公开端点，可匿名访问）
 * 以分组为中心的模型价目：分组信息 + 模型渠道定价 + LiteLLM 官方参考价。
 * 带 token 请求时后端会额外返回专属分组与用户专属倍率。
 */

import { apiClient } from './client'
import type { UserPricingInterval, UserSupportedModelPricing } from './channels'

/** 官方参考价（USD per token，与计费目录同源；字段缺失 = 目录未覆盖）。 */
export interface PlazaOfficialPricing {
  input_price: number | null
  output_price: number | null
  /** 5m 缓存写入（= LiteLLM cache_creation）。 */
  cache_write_price: number | null
  /** 1h 缓存写入（LiteLLM cache_creation_above_1hr），多数模型缺失。 */
  cache_write_1h_price?: number | null
  cache_write_12h_price?: number | null
  cache_read_price: number | null
  /** 官方长上下文阶梯（多档模型才有），不受分组开关影响。 */
  intervals?: UserPricingInterval[]
}

/**
 * 多档时的计价基准：
 * - whole_request：整单按所在档单价计价（目录阶梯、渠道区间）；
 * - marginal：仅超出阈值的部分按该档单价计价（平台旧规则）。
 */
export type PlazaLongContextBasis = 'whole_request' | 'marginal'

/** 分时倍率时段：配置时区当天 [start_time, end_time) 内整单实付乘 multiplier。 */
export interface PlazaTimePricingPeriod {
  start_time: string
  end_time: string
  multiplier: number
}

/** 计费会生效的分时倍率（仅倍率 ≠ 1 的时段，已按开始时间升序）。 */
export interface PlazaTimePricing {
  /** IANA 时区名，如 Asia/Shanghai。 */
  timezone: string
  /** true 时时段仅周一至周五生效，周末整天按标准价计费。 */
  weekdays_only?: boolean
  periods: PlazaTimePricingPeriod[]
}

export interface PlazaUnitPricing {
  unit: 'image' | 'second' | 'request'
  /** Already in display units, before the effective media rate. */
  quotes: Array<{ label: string; price: number }>
}

export type PlazaCompactUnit = 'request' | 'image' | 'second'

export interface PlazaModel {
  name: string
  platform: string
  gpt_image?: boolean
  unit_pricing?: PlazaUnitPricing
  /** 实收口径的展示定价：档位可提供绝对单价或相对基础价倍率；均为标准时段价。 */
  pricing: UserSupportedModelPricing | null
  official_pricing: PlazaOfficialPricing | null
  /** 仅多档模型返回。 */
  long_context_basis?: PlazaLongContextBasis
  /** 仅配置了分时倍率的模型返回。 */
  time_pricing?: PlazaTimePricing
}

export interface ModelPlazaGroup {
  availability?: PlazaGroupAvailability
  id: number
  name: string
  description: string
  platform: string
  catalog_provider?: 'muse'
  /** 'standard' | 'subscription' */
  subscription_type: string
  rate_multiplier: number
  /** 登录且管理员为该用户配了专属倍率时返回；生效倍率 = user_rate ?? rate_multiplier。 */
  user_rate_multiplier?: number
  peak_rate_enabled: boolean
  peak_start: string
  peak_end: string
  peak_rate_multiplier: number
  is_exclusive: boolean
  /** 生图独立倍率：true 时图片计费模型的实付倍率取 image_rate_multiplier，不取分组/专属倍率。 */
  image_rate_independent: boolean
  image_rate_multiplier: number
  /** 视频独立倍率开启时，覆盖视频模型的分组/用户专属倍率。 */
  video_rate_independent: boolean
  video_rate_multiplier: number
  /** 分组是否启用长上下文阶梯计费；false 时实付列只展示最低档，官方阶梯仅供参考。 */
  long_context_pricing_enabled: boolean
  /** 该分组价格的展示币种与汇率（与扣费口径一致）；缺省时按全站结算币种。 */
  display_currency?: 'USD' | 'CNY'
  display_usd_rate?: number
  models: PlazaModel[]
}

export interface ModelPlazaResponse {
  status_unavailable?: boolean
  /** 管理员配置的全局价格说明（Markdown）。 */
  description: string
  groups: ModelPlazaGroup[]
}

export interface PlazaGroupAvailability {
	/** Retired rolling-rate field; new servers leave it null. */
	cache_read_rate?: number | null
	cache_peak_hour_rate?: number | null
	cache_sample_state?: 'none' | 'insufficient' | 'ready' | 'below_threshold'
	cache_scope?: 'shared_account_pool'
	cache_statistic?: 'best_complete_hour'
	cache_lookback_hours?: number
	cache_hour_start?: string | null
	cache_hour_end?: string | null
	ttft_p50_ms?: number | null
	request_sample_state?: 'none' | 'insufficient' | 'ready' | 'stale'
	probe_sample_state?: 'none' | 'insufficient' | 'ready' | 'disabled' | 'stale'
	probe_metrics_version?: number
	probe_ttft_p50_ms?: number | null
	probe_latency_p50_ms?: number | null
	probe_cache_read_rate?: number | null
	probe_cache_sample_state?: 'none' | 'insufficient' | 'ready' | 'disabled' | 'stale'
	probe_cache_scope?: 'group_probe'
	probe_cache_statistic?: 'weighted_tokens'
	probe_cache_verified_at?: string | null
	probe_cache_verification_version?: number
	probe_cache_verification_window_hours?: number
	pool_quota_state?: 'limited' | 'exhausted'
	pool_quota_resets_at?: string | null
	pool_quota_observed_at?: string | null
	history_window_minutes?: number
	window_minutes?: number
	min_requests?: number
  status: 'operational' | 'degraded' | 'down' | 'unknown' | 'observed' | 'errors_observed' | 'collecting'
  source: 'requests' | 'probe' | 'shared_probe' | 'none'
  checked_at: string | null
  probe_enabled: boolean
  shared_probe?: boolean
  shared_probe_source_name?: string
  probe_model?: string
  request_success_rate: number | null
  probe_success_rate: number | null
  cells: Array<{ start: string; status: 'operational' | 'degraded' | 'down' | 'unknown' | 'insufficient' | 'observed' | 'errors_observed' | 'collecting'; source: string }>
}

/** 获取模型广场数据。开关未启用时后端返回 404。 */
export async function getModelPlaza(options?: { signal?: AbortSignal }): Promise<ModelPlazaResponse> {
  const { data } = await apiClient.get<ModelPlazaResponse>('/model-plaza', {
    signal: options?.signal
  })
  return data
}

export const modelPlazaAPI = { getModelPlaza }

export default modelPlazaAPI
