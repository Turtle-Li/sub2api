import type {
  PlaygroundCatalogGroup,
  PlaygroundCatalogModel,
  PlaygroundMessage,
  PlaygroundMessageMetrics,
  PlaygroundUsageRecord,
} from './types'

export interface TokenUnitPrices {
  input: number
  output: number
  cacheWrite: number
  cacheWrite1h: number
  cacheRead: number
}

/**
 * Resolves effective display/estimate per-token prices from Playground catalog model & group.
 * Pricing values in ModelPlaza / Playground catalog are per-token (USD reference units).
 */
export function resolveEffectiveRateMultiplier(group: PlaygroundCatalogGroup | null): number {
  if (!group) return 1
  if (typeof group.user_rate_multiplier === 'number' && group.user_rate_multiplier > 0) {
    return group.user_rate_multiplier
  }
  return group.rate_multiplier > 0 ? group.rate_multiplier : 1
}

export function resolveModelUnitPrices(
  group: PlaygroundCatalogGroup | null,
  model: PlaygroundCatalogModel | null
): TokenUnitPrices | null {
  if (!model) return null
  const p = model.pricing
  const off = model.official_pricing
  const mult = resolveEffectiveRateMultiplier(group)

  // Channel pricing DTO carries base per-token rates before group/user rate multiplier
  // (consistent with PlazaModelPricingTable.vue: paid = channel_price * effective_rate).
  const baseInput =
    typeof p?.input_price === 'number' && p.input_price >= 0
      ? p.input_price
      : typeof off?.input_price === 'number' && off.input_price >= 0
        ? off.input_price
        : null

  const baseOutput =
    typeof p?.output_price === 'number' && p.output_price >= 0
      ? p.output_price
      : typeof off?.output_price === 'number' && off.output_price >= 0
        ? off.output_price
        : null

  if (baseInput === null && baseOutput === null) return null

  const input = (baseInput ?? 0) * mult
  const output = (baseOutput ?? 0) * mult

  const baseCacheWrite =
    typeof p?.cache_write_price === 'number' && p.cache_write_price >= 0
      ? p.cache_write_price
      : typeof off?.cache_write_price === 'number' && off.cache_write_price >= 0
        ? off.cache_write_price
        : (baseInput ?? 0) * 1.25

  const baseCacheWrite1h =
    typeof p?.cache_write_1h_price === 'number' && p.cache_write_1h_price >= 0
      ? p.cache_write_1h_price
      : typeof off?.cache_write_1h_price === 'number' && off.cache_write_1h_price >= 0
        ? off.cache_write_1h_price
        : (baseInput ?? 0) * 2

  const baseCacheRead =
    typeof p?.cache_read_price === 'number' && p.cache_read_price >= 0
      ? p.cache_read_price
      : typeof off?.cache_read_price === 'number' && off.cache_read_price >= 0
        ? off.cache_read_price
        : (baseInput ?? 0) * 0.1

  return {
    input,
    output,
    cacheWrite: baseCacheWrite * mult,
    cacheWrite1h: baseCacheWrite1h * mult,
    cacheRead: baseCacheRead * mult,
  }
}

export interface EstimatedCostResult {
  estimatedCost: number
  estimatedCacheSavings: number
  cacheHitRatio: number
}

/**
 * Estimates streaming cost & Prompt Cache savings using catalog pricing before
 * authoritative server usage_logs alignment arrives.
 * Expects `inputTokens` to already be non-cached input tokens (matching usage_logs semantics).
 */
export function estimateStreamingCost(
  group: PlaygroundCatalogGroup | null,
  model: PlaygroundCatalogModel | null,
  metrics: Pick<
    PlaygroundMessageMetrics,
    | 'inputTokens'
    | 'outputTokens'
    | 'cacheReadTokens'
    | 'cacheCreationTokens'
    | 'cacheCreation5mTokens'
    | 'cacheCreation1hTokens'
  >
): EstimatedCostResult | null {
  const prices = resolveModelUnitPrices(group, model)
  if (!prices) return null

  const inputTokens = Math.max(0, metrics.inputTokens)
  const outputTokens = Math.max(0, metrics.outputTokens)
  const cacheReadTokens = Math.max(0, metrics.cacheReadTokens)
  const cacheCreation5m = Math.max(0, metrics.cacheCreation5mTokens)
  const cacheCreation1h = Math.max(0, metrics.cacheCreation1hTokens)
  const remainingCacheWrite = Math.max(
    0,
    metrics.cacheCreationTokens - cacheCreation5m - cacheCreation1h
  )

  const inputCost = inputTokens * prices.input
  const outputCost = outputTokens * prices.output
  const cacheWriteCost =
    (cacheCreation5m + remainingCacheWrite) * prices.cacheWrite +
    cacheCreation1h * prices.cacheWrite1h
  const cacheReadCost = cacheReadTokens * prices.cacheRead

  const estimatedCost = inputCost + outputCost + cacheWriteCost + cacheReadCost

  const estimatedCacheSavings =
    cacheReadTokens > 0
      ? Math.max(0, cacheReadTokens * prices.input - cacheReadCost)
      : 0

  const totalPromptTokens = inputTokens + metrics.cacheCreationTokens + cacheReadTokens
  const cacheHitRatio = totalPromptTokens > 0 ? cacheReadTokens / totalPromptTokens : 0

  return {
    estimatedCost,
    estimatedCacheSavings,
    cacheHitRatio,
  }
}

/**
 * Merges authoritative backend UsageLog billing data into client metrics.
 * Falls back to catalog unit price for cache savings only when server input_tokens == 0.
 */
export function mergeServerUsageIntoMetrics(
  prev: PlaygroundMessageMetrics,
  usage: PlaygroundUsageRecord,
  group: PlaygroundCatalogGroup | null,
  model: PlaygroundCatalogModel | null
): PlaygroundMessageMetrics {
  let cacheSavingsActual = usage.cache_savings_actual
  if (cacheSavingsActual <= 0 && usage.cache_read_tokens > 0 && usage.input_tokens === 0) {
    const prices = resolveModelUnitPrices(group, model)
    if (prices && prices.input > 0) {
      const mult =
        usage.total_cost > 0
          ? usage.actual_cost / usage.total_cost
          : usage.rate_multiplier || 1
      const fallback = prices.input * usage.cache_read_tokens - usage.cache_read_cost * mult
      cacheSavingsActual = Math.max(0, fallback)
    }
  }

  const totalPrompt =
    usage.input_tokens + usage.cache_creation_tokens + usage.cache_read_tokens
  const cacheHitRatio =
    usage.cache_hit_ratio > 0
      ? usage.cache_hit_ratio
      : totalPrompt > 0
        ? usage.cache_read_tokens / totalPrompt
        : 0

  const durationMs = prev.durationMs ?? usage.duration_ms ?? null
  const ttftMs = prev.ttftMs ?? usage.first_token_ms ?? null
  let tps = prev.tps
  if (usage.output_tokens > 0 && durationMs && durationMs > 0) {
    const genMs = ttftMs && durationMs > ttftMs ? durationMs - ttftMs : durationMs
    if (genMs > 0) {
      tps = usage.output_tokens / (genMs / 1000)
    }
  }

  return {
    ...prev,
    responseModel: usage.response_model || prev.responseModel,
    settledGroupId: usage.group_id ?? prev.settledGroupId,
    ttftMs,
    durationMs,
    tps,
    inputTokens: usage.input_tokens,
    outputTokens: usage.output_tokens,
    cacheReadTokens: usage.cache_read_tokens,
    cacheCreationTokens: usage.cache_creation_tokens,
    cacheCreation5mTokens: usage.cache_creation_5m_tokens,
    cacheCreation1hTokens: usage.cache_creation_1h_tokens,
    billingAligned: true,
    billingPending: false,
    billingType: usage.billing_type,
    actualCost: usage.actual_cost,
    totalCost: usage.total_cost,
    rateMultiplier: usage.rate_multiplier,
    cacheSavingsActual,
    cacheHitRatio,
    longContextApplied: usage.long_context_billing_applied,
    cacheTtlOverridden: usage.cache_ttl_overridden,
  }
}

/**
 * Formats credit / reference cost strictly matching UsageView's `$` convention from AGENTS.md.
 */
export function formatCreditAmount(amount: number | null | undefined): string {
  if (amount === null || amount === undefined || !Number.isFinite(amount)) return '—'
  if (amount === 0) return '$0.0000'
  if (amount < 0.0001) return `$${amount.toFixed(6)}`
  if (amount < 0.01) return `$${amount.toFixed(5)}`
  if (amount < 1) return `$${amount.toFixed(4)}`
  return `$${amount.toFixed(3)}`
}

export function formatPerMillionPrice(perToken: number | null | undefined): string {
  if (perToken === null || perToken === undefined || !Number.isFinite(perToken)) return '—'
  const perM = perToken * 1_000_000
  if (perM === 0) return '$0'
  if (perM < 0.01) return `$${perM.toFixed(4)}`
  if (perM < 1) return `$${perM.toFixed(3)}`
  return `$${perM.toFixed(2)}`
}

export function formatTokenCount(count: number | null | undefined): string {
  if (count === null || count === undefined || !Number.isFinite(count)) return '0'
  return Math.round(count).toLocaleString()
}

export function formatDurationMs(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—'
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

export interface CompareBenchmarkResult {
  fasterTtft: { winner: 'A' | 'B'; diffMs: number } | null
  fasterTps: { winner: 'A' | 'B'; ratio: number } | null
  cheaperCost: { winner: 'A' | 'B'; percent: number } | null
}

/**
 * Computes A/B benchmark summary strictly for the latest shared turn.
 * Refuses to mix assistant outputs across different turns or mix server-aligned vs estimated costs.
 */
export function computeCompareBenchmark(
  messagesA: readonly PlaygroundMessage[],
  messagesB: readonly PlaygroundMessage[]
): CompareBenchmarkResult | null {
  if (messagesA.length === 0 || messagesB.length === 0) return null

  const latestTurnA = [...messagesA].reverse().find((m) => Boolean(m.turnId))?.turnId
  const latestTurnB = [...messagesB].reverse().find((m) => Boolean(m.turnId))?.turnId

  let msgA: PlaygroundMessage | undefined
  let msgB: PlaygroundMessage | undefined

  if (latestTurnA || latestTurnB) {
    if (!latestTurnA || latestTurnA !== latestTurnB) {
      return null
    }
    msgA = [...messagesA]
      .reverse()
      .find((m) => m.turnId === latestTurnA && m.role === 'assistant')
    msgB = [...messagesB]
      .reverse()
      .find((m) => m.turnId === latestTurnB && m.role === 'assistant')
  } else {
    // Legacy persisted sessions without turnId: require matching user-turn count,
    // identical latest user prompt text, and completed tail assistant messages.
    const usersA = messagesA.filter((m) => m.role === 'user')
    const usersB = messagesB.filter((m) => m.role === 'user')
    if (usersA.length === 0 || usersA.length !== usersB.length) {
      return null
    }
    if (usersA[usersA.length - 1].content.trim() !== usersB[usersB.length - 1].content.trim()) {
      return null
    }
    const tailA = messagesA[messagesA.length - 1]
    const tailB = messagesB[messagesB.length - 1]
    if (tailA?.role !== 'assistant' || tailB?.role !== 'assistant') {
      return null
    }
    msgA = tailA
    msgB = tailB
  }

  if (!msgA || !msgB || msgA.status !== 'done' || msgB.status !== 'done') {
    return null
  }
  if (!msgA.metrics || !msgB.metrics) {
    return null
  }

  const mA = msgA.metrics
  const mB = msgB.metrics

  let fasterTtft: CompareBenchmarkResult['fasterTtft'] = null
  if (mA.ttftMs !== null && mB.ttftMs !== null && mA.ttftMs !== mB.ttftMs) {
    fasterTtft = {
      winner: mA.ttftMs < mB.ttftMs ? 'A' : 'B',
      diffMs: Math.abs(mA.ttftMs - mB.ttftMs),
    }
  }

  let fasterTps: CompareBenchmarkResult['fasterTps'] = null
  if (mA.tps && mB.tps && mA.tps > 0 && mB.tps > 0) {
    const ratio = Math.max(mA.tps, mB.tps) / Math.min(mA.tps, mB.tps)
    if (ratio >= 1.05) {
      fasterTps = {
        winner: mA.tps > mB.tps ? 'A' : 'B',
        ratio,
      }
    }
  }

  // Only compare cost when both sides share the same billing basis AND billing type
  // (never compare balance actual deductions against subscription quota usage).
  let cheaperCost: CompareBenchmarkResult['cheaperCost'] = null
  if (mA.billingAligned === mB.billingAligned && mA.billingType === mB.billingType) {
    const costA = mA.billingAligned ? mA.actualCost : mA.estimatedCost
    const costB = mB.billingAligned ? mB.actualCost : mB.estimatedCost
    if (costA !== null && costB !== null && costA > 0 && costB > 0 && costA !== costB) {
      const high = Math.max(costA, costB)
      const low = Math.min(costA, costB)
      const pct = Math.round(((high - low) / high) * 100)
      if (pct >= 2) {
        cheaperCost = {
          winner: costA < costB ? 'A' : 'B',
          percent: pct,
        }
      }
    }
  }

  if (!fasterTtft && !fasterTps && !cheaperCost) return null
  return { fasterTtft, fasterTps, cheaperCost }
}
