import { computed, getCurrentScope, onScopeDispose, shallowRef, watch, type WatchStopHandle } from 'vue'
import type {
  PublicBGMModel,
  PublicChatModel,
  PublicImageModel,
  PublicModelCatalog,
  PublicTTSModel,
  PublicVideoModel,
} from './api'
import {
  formatCatalogMoney,
  formatRateMultiplier,
  isDigitalHumanCatalogModel,
} from './vendors'

export interface FlagshipModelSummary {
  liveHydrated: boolean
  // Video
  seedance: string
  seedanceCliId: string
  seedanceMinPriceText: string
  klingZh: string
  klingEn: string
  wanVideoZh: string
  wanVideoEn: string
  minimaxVideo: string
  digitalHumanCount: number
  // Image
  gptImage: string
  gptImageCliId: string
  seedream: string
  geminiImage: string
  wanImageZh: string
  wanImageEn: string
  // Audio
  suno: string
  qwenTts: string
  voiceClonePriceText: string
  // Chat
  gpt: string
  gptFull: string
  claude: string
  gemini: string
  geminiFull: string
  deepseek: string
  glm: string
  chatMinRateText: string
}

/**
 * Single static fallback source of truth used only before /api/v1/catalog hydrates
 * (or when the catalog endpoint is disabled / unavailable).
 */
export const FALLBACK_FLAGSHIPS: Readonly<FlagshipModelSummary> = Object.freeze({
  liveHydrated: false,
  seedance: 'Seedance 2.6',
  seedanceCliId: 'seedance-2.6',
  seedanceMinPriceText: '¥0.18/s',
  klingZh: '可灵 4.5',
  klingEn: 'Kling 4.5',
  wanVideoZh: '万相 3.0',
  wanVideoEn: 'Wan 3.0',
  minimaxVideo: 'MiniMax H3',
  digitalHumanCount: 5,
  gptImage: 'GPT Image 2.6',
  gptImageCliId: 'gpt-image-2.6',
  seedream: 'Seedream 5.5',
  geminiImage: 'Gemini 3 Pro',
  wanImageZh: '万相 2.7',
  wanImageEn: 'Wan 2.7',
  suno: 'Suno V6.1',
  qwenTts: 'Qwen 3.1 TTS',
  voiceClonePriceText: '¥0.50',
  gpt: 'GPT-6.3',
  gptFull: 'GPT-6.3 Astra',
  claude: 'Claude 5.6',
  gemini: 'Gemini 3.1',
  geminiFull: 'Gemini 3.1 Pro',
  deepseek: 'DeepSeek V4',
  glm: 'GLM-5.4',
  chatMinRateText: '0.2×',
})

const ZH_COUNT_WORDS = ['', '一', '二', '三', '四', '五', '六', '七', '八', '九', '十'] as const

export function formatDigitalHumanTierLabel(count: number, isEn: boolean): string {
  const safe = Number.isFinite(count) && count > 0 ? Math.round(count) : 5
  if (isEn) return `${safe}-tier Digital Human`
  const zhNum = safe < ZH_COUNT_WORDS.length ? ZH_COUNT_WORDS[safe] : String(safe)
  return `${zhNum}档数字人`
}

/**
 * Removes date stamps, resolution/duration tokens, and parameter-size markers
 * so version extraction never mistakes `20260501`, `4k`, `1080p`, `30s`, or `32b`
 * for a model version number.
 */
function stripVersionNoise(raw: string): string {
  return (raw || '')
    .toLowerCase()
    .replace(/\b20\d{2}[-_.]?(?:0[1-9]|1[0-2])[-_.]?(?:0[1-9]|[12]\d|3[01])\b/g, ' ')
    .replace(/(?:^|[-_\s])20\d{6}(?=$|[-_\s])/g, ' ')
    .replace(/(?:^|[-_\s])(?:2160|1440|1080|720|480)p(?=$|[-_\s])/g, ' ')
    .replace(/(?:^|[-_\s])[1248]k(?=$|[-_\s])/g, ' ')
    .replace(/(?:^|[-_\s])\d+(?:s|sec|ms|fps|b|k|m)(?=$|[-_\s])/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

function parseVersionSegment(raw: string): number[] {
  return raw
    .split(/[._-]+/)
    .map((part) => Number.parseInt(part, 10))
    .filter((num) => Number.isFinite(num) && num >= 0 && num < 1000)
}

function formatVersionTuple(tuple: number[], forceDecimalZero = false): string {
  if (!tuple.length) return ''
  if (tuple.length === 1 && forceDecimalZero) return `${tuple[0]}.0`
  return tuple.join('.')
}

function compareVersionTuples(a: number[], b: number[]): number {
  const len = Math.max(a.length, b.length)
  for (let i = 0; i < len; i++) {
    const va = a[i] ?? 0
    const vb = b[i] ?? 0
    if (va !== vb) return va - vb
  }
  return a.length - b.length
}

function extractVersionByPatterns(text: string, patterns: RegExp[]): number[] {
  const cleaned = stripVersionNoise(text)
  for (const pattern of patterns) {
    const match = cleaned.match(pattern)
    if (!match) continue
    const captured = match.slice(1).filter((part): part is string => Boolean(part))
    const tuple = parseVersionSegment(captured.join('.'))
    if (tuple.length > 0) return tuple
  }
  return []
}

function variantPriority(text: string): number {
  const low = stripVersionNoise(text)
  let score = 50
  if (/\b(astra|opus|neon|ultra|max|pro)\b/.test(low)) score += 12
  if (/\b(sunburst|flare|plus|sonnet|sol|standard)\b/.test(low)) score += 6
  if (/\b(flash|fast|turbo|air)\b/.test(low)) score -= 8
  if (/\b(mini|lite|nano|haiku|small|tiny|portrait|preview|beta|exp|experimental)\b/.test(low)) score -= 16
  return score
}

interface Candidate<T> {
  model: T
  version: number[]
  recommended: boolean
  tier: number
  id: string
}

function pickBestCandidate<T extends { id: string; label?: string; recommended?: boolean }>(
  models: readonly T[],
  matcher: (m: T, combined: string) => number[] | null,
): Candidate<T> | null {
  let best: Candidate<T> | null = null
  for (const model of models) {
    const combined = `${model.id || ''} ${model.label || ''}`
    const version = matcher(model, combined)
    if (version === null) continue
    const cand: Candidate<T> = {
      model,
      version,
      recommended: Boolean(model.recommended),
      tier: variantPriority(combined),
      id: (model.id || '').toLowerCase(),
    }
    if (!best) {
      best = cand
      continue
    }
    const verCmp = compareVersionTuples(cand.version, best.version)
    if (verCmp !== 0) {
      if (verCmp > 0) best = cand
      continue
    }
    if (cand.tier !== best.tier) {
      if (cand.tier > best.tier) best = cand
      continue
    }
    if (cand.recommended !== best.recommended) {
      if (cand.recommended) best = cand
      continue
    }
    if (cand.id.length !== best.id.length) {
      // Prefer canonical base ID over suffixed variants when version & tier tie
      if (cand.id.length < best.id.length) best = cand
    }
  }
  return best
}

function titleWord(word: string): string {
  if (!word) return ''
  return word.charAt(0).toUpperCase() + word.slice(1).toLowerCase()
}

function detectChatCodename(text: string): string {
  const low = stripVersionNoise(text)
  for (const name of ['astra', 'sol', 'terra', 'luna', 'neon', 'pro', 'opus', 'sonnet']) {
    if (new RegExp(`\\b${name}\\b`).test(low)) return titleWord(name)
  }
  return ''
}

function computeSeedanceMinPerSecondText(
  videoModels: readonly PublicVideoModel[],
  fallbackCurrency: string,
): string | null {
  let minPerSecond = Number.POSITIVE_INFINITY
  let bestCurrency = fallbackCurrency
  for (const m of videoModels) {
    if (isDigitalHumanCatalogModel(m)) continue
    if (!/seedance/i.test(`${m.id} ${m.label}`)) continue
    for (const tier of m.tiers || []) {
      if (tier.price_per_second != null && Number.isFinite(tier.price_per_second) && tier.price_per_second > 0) {
        if (tier.price_per_second < minPerSecond) {
          minPerSecond = tier.price_per_second
          bestCurrency = m.currency || fallbackCurrency
        }
      } else if (
        tier.base_price != null &&
        Number.isFinite(tier.base_price) &&
        tier.base_price > 0 &&
        (tier.base_seconds || m.min_seconds || 0) > 0
      ) {
        const secs = tier.base_seconds || m.min_seconds || 5
        const rate = tier.base_price / secs
        if (rate < minPerSecond) {
          minPerSecond = rate
          bestCurrency = m.currency || fallbackCurrency
        }
      }
    }
  }
  if (!Number.isFinite(minPerSecond)) return null
  return `${formatCatalogMoney(minPerSecond, bestCurrency)}/s`
}

function computeChatMinRateText(chatModels: readonly PublicChatModel[]): string | null {
  let minRate = Number.POSITIVE_INFINITY
  for (const m of chatModels) {
    if (Number.isFinite(m.min_rate_multiplier) && m.min_rate_multiplier > 0 && m.min_rate_multiplier < minRate) {
      minRate = m.min_rate_multiplier
    }
  }
  if (!Number.isFinite(minRate)) return null
  return `${formatRateMultiplier(minRate)}×`
}

export function resolveFlagshipsFromCatalog(
  catalog: PublicModelCatalog | null | undefined,
): FlagshipModelSummary {
  if (!catalog) return { ...FALLBACK_FLAGSHIPS }

  const chatModels = catalog.chat?.models ?? []
  const imageModels = catalog.image?.models ?? []
  const allVideoModels = catalog.video?.models ?? []
  const standardVideos = allVideoModels.filter((m) => !isDigitalHumanCatalogModel(m))
  const digitalHumanModels = allVideoModels.filter((m) => isDigitalHumanCatalogModel(m))
  const ttsModels = catalog.tts?.models ?? []
  const bgmModels = catalog.bgm?.models ?? []
  const currency = catalog.currency || 'CNY'

  // --- Video flagships ---
  const seedanceBest = pickBestCandidate(standardVideos, (_m, text) => {
    if (!/seedance/i.test(text)) return null
    return extractVersionByPatterns(text, [/seedance[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const seedanceVer = seedanceBest?.version.length ? formatVersionTuple(seedanceBest.version) : ''
  const seedance = seedanceVer ? `Seedance ${seedanceVer}` : FALLBACK_FLAGSHIPS.seedance
  const seedanceCliId = seedanceVer ? `seedance-${seedanceVer}` : FALLBACK_FLAGSHIPS.seedanceCliId
  const seedanceMinPriceText =
    computeSeedanceMinPerSecondText(standardVideos, currency) ?? FALLBACK_FLAGSHIPS.seedanceMinPriceText

  const klingBest = pickBestCandidate(standardVideos, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'kling' && !/kling|可灵/i.test(text)) return null
    return extractVersionByPatterns(text, [/(?:kling|可灵)[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const klingVer = klingBest?.version.length ? formatVersionTuple(klingBest.version) : ''
  const klingZh = klingVer ? `可灵 ${klingVer}` : FALLBACK_FLAGSHIPS.klingZh
  const klingEn = klingVer ? `Kling ${klingVer}` : FALLBACK_FLAGSHIPS.klingEn

  const wanVideoBest = pickBestCandidate(standardVideos, (_m, text) => {
    if (!/\bwan\b|wan[-_\s]?\d|万相/i.test(text)) return null
    return extractVersionByPatterns(text, [/(?:wan|万相)[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const wanVideoVer = wanVideoBest?.version.length ? formatVersionTuple(wanVideoBest.version, true) : ''
  const wanVideoZh = wanVideoVer ? `万相 ${wanVideoVer}` : FALLBACK_FLAGSHIPS.wanVideoZh
  const wanVideoEn = wanVideoVer ? `Wan ${wanVideoVer}` : FALLBACK_FLAGSHIPS.wanVideoEn

  const minimaxBest = pickBestCandidate(standardVideos, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'minimax' && !/minimax|hailuo|\bh\d/i.test(text)) return null
    return extractVersionByPatterns(text, [
      /(?:minimax[-_\s]*)?h(\d+(?:[._]\d+)?)/,
      /hailuo[-_\s]*v?(\d+(?:[._]\d+)?)/,
    ])
  })
  const minimaxVer = minimaxBest?.version.length ? formatVersionTuple(minimaxBest.version) : ''
  const minimaxVideo = minimaxVer ? `MiniMax H${minimaxVer}` : FALLBACK_FLAGSHIPS.minimaxVideo

  const digitalHumanCount =
    digitalHumanModels.length > 0 ? digitalHumanModels.length : FALLBACK_FLAGSHIPS.digitalHumanCount

  // --- Image flagships ---
  const gptImageBest = pickBestCandidate<PublicImageModel>(imageModels, (_m, text) => {
    if (!/gpt[-_\s]*image/i.test(text)) return null
    return extractVersionByPatterns(text, [/gpt[-_\s]*image[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const gptImageVer = gptImageBest?.version.length ? formatVersionTuple(gptImageBest.version) : ''
  const gptImage = gptImageVer ? `GPT Image ${gptImageVer}` : FALLBACK_FLAGSHIPS.gptImage
  const gptImageCliId = gptImageVer ? `gpt-image-${gptImageVer}` : FALLBACK_FLAGSHIPS.gptImageCliId

  const seedreamBest = pickBestCandidate<PublicImageModel>(imageModels, (_m, text) => {
    if (!/seedream/i.test(text)) return null
    return extractVersionByPatterns(text, [/seedream[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const seedreamVer = seedreamBest?.version.length ? formatVersionTuple(seedreamBest.version) : ''
  const seedream = seedreamVer ? `Seedream ${seedreamVer}` : FALLBACK_FLAGSHIPS.seedream

  const geminiImageBest = pickBestCandidate<PublicImageModel>(imageModels, (m, text) => {
    const low = text.toLowerCase()
    if (!/gemini|nano[-_\s]*banana/.test(low) && m.vendor?.toLowerCase() !== 'google') return null
    if (/imagen/.test(low) && !/gemini|nano/.test(low)) return null
    return extractVersionByPatterns(text, [
      /gemini[-_\s]*v?(\d+(?:[._]\d+)?)/,
      /nano[-_\s]*banana[-_\s]*v?(\d+(?:[._]\d+)?)/,
    ])
  })
  let geminiImage = FALLBACK_FLAGSHIPS.geminiImage
  if (geminiImageBest) {
    const combined = `${geminiImageBest.model.id} ${geminiImageBest.model.label || ''}`
    if (/nano[-_\s]*banana/i.test(combined) && !/gemini/i.test(combined)) {
      const nbVer = geminiImageBest.version.length ? formatVersionTuple(geminiImageBest.version) : ''
      geminiImage = nbVer ? `Nano Banana ${nbVer}` : 'Nano Banana Pro'
    } else if (geminiImageBest.version.length) {
      const ver = formatVersionTuple(geminiImageBest.version)
      geminiImage = /pro/i.test(combined) ? `Gemini ${ver} Pro` : `Gemini ${ver}`
    }
  }

  const wanImageBest = pickBestCandidate<PublicImageModel>(imageModels, (_m, text) => {
    if (!/\bwan\b|wan[-_\s]?\d|万相/i.test(text)) return null
    return extractVersionByPatterns(text, [/(?:wan|万相)[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const wanImageVer = wanImageBest?.version.length ? formatVersionTuple(wanImageBest.version) : ''
  const wanImageZh = wanImageVer ? `万相 ${wanImageVer}` : FALLBACK_FLAGSHIPS.wanImageZh
  const wanImageEn = wanImageVer ? `Wan ${wanImageVer}` : FALLBACK_FLAGSHIPS.wanImageEn

  // --- Audio flagships ---
  const sunoBest = pickBestCandidate<PublicBGMModel>(bgmModels, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'suno' && !/suno/i.test(text)) return null
    return extractVersionByPatterns(text, [/suno[-_\s]*v?(\d+(?:[._]\d+)?)/, /\bv(\d+(?:[._]\d+)?)/])
  })
  const sunoVer = sunoBest?.version.length ? formatVersionTuple(sunoBest.version) : ''
  const suno = sunoVer ? `Suno V${sunoVer}` : FALLBACK_FLAGSHIPS.suno

  const qwenTtsBest = pickBestCandidate<PublicTTSModel>(ttsModels, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'qwen' && !/qwen|千问/i.test(text)) return null
    return extractVersionByPatterns(text, [
      /qwen[-_\s]*(?:audio[-_\s]*)?v?(\d+(?:[._]\d+)?)/,
      /(?:千问|tts)[-_\s]*v?(\d+(?:[._]\d+)?)/,
    ])
  })
  const qwenTtsVer = qwenTtsBest?.version.length ? formatVersionTuple(qwenTtsBest.version) : ''
  const qwenTts = qwenTtsVer ? `Qwen ${qwenTtsVer} TTS` : FALLBACK_FLAGSHIPS.qwenTts

  const voiceClone = catalog.tts?.voice_clone
  const voiceClonePriceText =
    voiceClone?.enabled && Number.isFinite(voiceClone.price_per_voice) && voiceClone.price_per_voice > 0
      ? formatCatalogMoney(voiceClone.price_per_voice, voiceClone.currency || currency)
      : FALLBACK_FLAGSHIPS.voiceClonePriceText

  // --- Chat flagships ---
  const gptBest = pickBestCandidate<PublicChatModel>(chatModels, (_m, text) => {
    const low = text.toLowerCase()
    if (!/\bgpt[-_\s]?\d/.test(low) || /gpt[-_\s]*image|codex|audio|realtime|transcribe|tts/i.test(low)) {
      return null
    }
    return extractVersionByPatterns(text, [/gpt[-_\s]*(\d+(?:[._]\d+)?)/])
  })
  const gptVer = gptBest?.version.length ? formatVersionTuple(gptBest.version) : ''
  const gpt = gptVer ? `GPT-${gptVer}` : FALLBACK_FLAGSHIPS.gpt
  const gptCodename = gptBest ? detectChatCodename(`${gptBest.model.id} ${gptBest.model.label || ''}`) : ''
  const gptFull = gptVer
    ? gptCodename
      ? `GPT-${gptVer} ${gptCodename}`
      : `GPT-${gptVer}`
    : FALLBACK_FLAGSHIPS.gptFull

  const claudeBest = pickBestCandidate<PublicChatModel>(chatModels, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'anthropic' && !/claude/i.test(text)) return null
    return extractVersionByPatterns(text, [
      /claude[-_\s]*(?:opus|sonnet|haiku)[-_\s]*(\d+)[._-](\d+)/,
      /claude[-_\s]*(\d+)[._-](\d+)/,
      /claude[-_\s]*(?:opus|sonnet|haiku)[-_\s]*(\d+)/,
      /claude[-_\s]*(\d+)/,
    ])
  })
  const claudeVer = claudeBest?.version.length ? formatVersionTuple(claudeBest.version) : ''
  const claude = claudeVer ? `Claude ${claudeVer}` : FALLBACK_FLAGSHIPS.claude

  const geminiBest = pickBestCandidate<PublicChatModel>(chatModels, (m, text) => {
    const low = text.toLowerCase()
    if (m.vendor?.toLowerCase() !== 'google' && !/gemini/i.test(low)) return null
    if (!/gemini/i.test(low) || /image|tts|embedding|veo/i.test(low)) return null
    return extractVersionByPatterns(text, [/gemini[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const geminiVer = geminiBest?.version.length ? formatVersionTuple(geminiBest.version) : ''
  const gemini = geminiVer ? `Gemini ${geminiVer}` : FALLBACK_FLAGSHIPS.gemini
  const geminiCode = geminiBest ? detectChatCodename(`${geminiBest.model.id} ${geminiBest.model.label || ''}`) : ''
  const geminiFull = geminiVer
    ? geminiCode
      ? `Gemini ${geminiVer} ${geminiCode}`
      : `Gemini ${geminiVer}`
    : FALLBACK_FLAGSHIPS.geminiFull

  const deepseekBest = pickBestCandidate<PublicChatModel>(chatModels, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'deepseek' && !/deepseek/i.test(text)) return null
    return extractVersionByPatterns(text, [/deepseek[-_\s]*[vr]?(\d+(?:[._]\d+)?)/])
  })
  let deepseek = FALLBACK_FLAGSHIPS.deepseek
  if (deepseekBest?.version.length) {
    const raw = `${deepseekBest.model.id} ${deepseekBest.model.label || ''}`.toLowerCase()
    const prefix = /deepseek[-_\s]*r\d/.test(raw) ? 'R' : 'V'
    deepseek = `DeepSeek ${prefix}${formatVersionTuple(deepseekBest.version)}`
  }

  const glmBest = pickBestCandidate<PublicChatModel>(chatModels, (m, text) => {
    if (m.vendor?.toLowerCase() !== 'zhipu' && !/\bglm\b|glm[-_\s]?\d/i.test(text)) return null
    return extractVersionByPatterns(text, [/glm[-_\s]*v?(\d+(?:[._]\d+)?)/])
  })
  const glmVer = glmBest?.version.length ? formatVersionTuple(glmBest.version) : ''
  const glm = glmVer ? `GLM-${glmVer}` : FALLBACK_FLAGSHIPS.glm

  const chatMinRateText = computeChatMinRateText(chatModels) ?? FALLBACK_FLAGSHIPS.chatMinRateText

  return {
    liveHydrated: true,
    seedance,
    seedanceCliId,
    seedanceMinPriceText,
    klingZh,
    klingEn,
    wanVideoZh,
    wanVideoEn,
    minimaxVideo,
    digitalHumanCount,
    gptImage,
    gptImageCliId,
    seedream,
    geminiImage,
    wanImageZh,
    wanImageEn,
    suno,
    qwenTts,
    voiceClonePriceText,
    gpt,
    gptFull,
    claude,
    gemini,
    geminiFull,
    deepseek,
    glm,
    chatMinRateText,
  }
}

export function buildFlagshipI18nParams(
  summary: FlagshipModelSummary,
  isEn: boolean,
): Record<string, string> {
  return {
    seedance: summary.seedance,
    seedanceCliId: summary.seedanceCliId,
    videoMinPrice: summary.seedanceMinPriceText,
    kling: isEn ? summary.klingEn : summary.klingZh,
    wanVideo: isEn ? summary.wanVideoEn : summary.wanVideoZh,
    minimaxVideo: summary.minimaxVideo,
    digitalHumanTier: formatDigitalHumanTierLabel(summary.digitalHumanCount, isEn),
    gptImage: summary.gptImage,
    seedream: summary.seedream,
    geminiImage: summary.geminiImage,
    wanImage: isEn ? summary.wanImageEn : summary.wanImageZh,
    suno: summary.suno,
    qwenTts: summary.qwenTts,
    voiceClonePrice: summary.voiceClonePriceText,
    gpt: summary.gpt,
    gptFull: summary.gptFull,
    claude: summary.claude,
    gemini: summary.gemini,
    geminiFull: summary.geminiFull,
    deepseek: summary.deepseek,
    glm: summary.glm,
    chatMinRate: summary.chatMinRateText,
  }
}

// --- Shared reactive store across Home, Header, Dashboard & CLI pages ---

const RETRY_COOLDOWN_MS = 60_000
const flagshipsState = shallowRef<FlagshipModelSummary>({ ...FALLBACK_FLAGSHIPS })
let hydratedAt = 0
let lastFailedAt = 0
let inflightRefresh: Promise<void> | null = null

export function applyPublicCatalogToFlagships(
  catalog: PublicModelCatalog | null | undefined,
): FlagshipModelSummary {
  const next = resolveFlagshipsFromCatalog(catalog)
  flagshipsState.value = next
  if (next.liveHydrated) {
    hydratedAt = Date.now()
    lastFailedAt = 0
  }
  return next
}

export function resetFlagshipModelsForTest(): void {
  flagshipsState.value = { ...FALLBACK_FLAGSHIPS }
  hydratedAt = 0
  lastFailedAt = 0
  inflightRefresh = null
}

interface StoreSnapshot {
  publicSettingsLoaded?: boolean
  backendModeEnabled?: boolean
  cachedPublicSettings?: {
    model_plaza_enabled?: boolean
    model_plaza_require_auth?: boolean
    backend_mode_enabled?: boolean
  } | null
}

interface AuthSnapshot {
  isAuthenticated?: boolean
  isAdmin?: boolean
}

function canFetchPublicCatalog(
  appStore: StoreSnapshot | null | undefined,
  authStore: AuthSnapshot | null | undefined,
): boolean {
  if (!appStore) return false
  const settings = appStore.cachedPublicSettings

  // Wait until settings are loaded (or explicitly provided) before issuing a speculative fetch.
  const hasSettings = Boolean(appStore.publicSettingsLoaded || settings)
  if (!hasSettings) return false
  if (settings?.model_plaza_enabled === false) return false
  if ((appStore.backendModeEnabled || settings?.backend_mode_enabled === true) && !authStore?.isAdmin) {
    return false
  }
  if (settings?.model_plaza_require_auth === true && !authStore?.isAuthenticated) {
    return false
  }
  return true
}

export function useFlagshipModels(options?: { autoFetch?: boolean; allowInTest?: boolean }) {
  const autoFetch = options?.autoFetch !== false
  const canRunInCurrentEnv = import.meta.env.MODE !== 'test' || Boolean(options?.allowInTest)
  let disposed = false
  let stopWatch: WatchStopHandle | null = null

  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true
      stopWatch?.()
      stopWatch = null
    })
  }

  const refresh = async (): Promise<void> => {
    if (!canRunInCurrentEnv || disposed) return
    let appStore: StoreSnapshot | null = null
    let authStore: AuthSnapshot | null = null
    try {
      const stores = await import('@/stores')
      appStore = stores.useAppStore() as StoreSnapshot
      authStore = stores.useAuthStore() as AuthSnapshot
    } catch {
      return
    }
    if (disposed || !canFetchPublicCatalog(appStore, authStore)) return
    const now = Date.now()
    if (hydratedAt > 0 && now - hydratedAt < RETRY_COOLDOWN_MS) return
    if (lastFailedAt > 0 && now - lastFailedAt < RETRY_COOLDOWN_MS) return
    if (inflightRefresh) return inflightRefresh

    inflightRefresh = import('./api')
      .then(({ getPublicModelCatalog }) => getPublicModelCatalog({ silent: true }))
      .then((catalog) => {
        applyPublicCatalogToFlagships(catalog)
      })
      .catch(() => {
        lastFailedAt = Date.now()
      })
      .finally(() => {
        inflightRefresh = null
      })
    return inflightRefresh
  }

  if (autoFetch && canRunInCurrentEnv) {
    void import('@/stores')
      .then((stores) => {
        if (disposed) return
        let appStore: StoreSnapshot
        let authStore: AuthSnapshot
        try {
          appStore = stores.useAppStore() as StoreSnapshot
          authStore = stores.useAuthStore() as AuthSnapshot
        } catch {
          return
        }
        stopWatch = watch(
          [
            () => appStore.publicSettingsLoaded,
            () => appStore.cachedPublicSettings?.model_plaza_enabled,
            () => appStore.cachedPublicSettings?.model_plaza_require_auth,
            () => appStore.backendModeEnabled,
            () => authStore.isAuthenticated,
            () => authStore.isAdmin,
          ],
          () => {
            if (canFetchPublicCatalog(appStore, authStore)) {
              void refresh()
            }
          },
          { immediate: true },
        )
      })
      .catch(() => {
        /* ignore outside store context */
      })
  }

  return {
    flagships: computed(() => flagshipsState.value),
    refresh,
  }
}
