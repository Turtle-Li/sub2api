import type { PlaygroundCatalogGroup, PlaygroundCatalogModel } from './types'

interface ParsedModelRank {
  familyPriority: number
  major: number
  minor: number
  variantRank: number
  isAlias: boolean
  normalized: string
}

function normalizeModelName(raw: string): string {
  let s = raw.trim().toLowerCase()
  if (s.startsWith('models/')) s = s.slice(7)
  const slash = s.lastIndexOf('/')
  if (slash >= 0) s = s.slice(slash + 1).trim()
  return s
}

function parseLeadingVersion(rest: string): [number, number] | null {
  const m = rest.match(/^(\d{1,2})(?:[.-](\d{1,2})(?![a-z]))?/i)
  if (!m) return null
  const major = Number(m[1])
  const minor = m[2] ? Number(m[2]) : 0
  if (!Number.isFinite(major)) return null
  return [major, Number.isFinite(minor) ? minor : 0]
}

function hasAliasSuffix(norm: string): boolean {
  return /(?:-\d{4}-\d{2}-\d{2}|-\d{8}|-\d{4}|-preview|-latest|-customtools|-tiered|-thinking|-xhigh|-high|-medium|-low|-none)$/i.test(
    norm
  )
}

function gptVariantRank(norm: string): number {
  if (norm.includes('-astra')) return 10
  if (norm.includes('-sol')) return 15
  if (norm.includes('-pro')) return 20
  if (norm.includes('-terra')) return 25
  if (norm.includes('-luna')) return 30
  if (norm.includes('-mini')) return 45
  if (norm.includes('-nano')) return 55
  if (norm.includes('codex')) return 60
  return 12
}

function claudeVariantRank(norm: string): number {
  if (norm.includes('sonnet')) return 10
  if (norm.includes('opus')) return 15
  if (norm.includes('fable')) return 20
  if (norm.includes('mythos')) return 25
  if (norm.includes('haiku')) return 35
  return 50
}

function geminiVariantRank(norm: string): number {
  if (norm.includes('neon')) return 10
  if (norm.includes('pro')) return 15
  if (norm.includes('carbon')) return 20
  if (norm.includes('argon')) return 25
  if (norm.includes('flash-lite')) return 40
  if (norm.includes('flash')) return 30
  if (norm.includes('hydrogen')) return 45
  return 50
}

function grokVariantRank(norm: string): number {
  if (norm.includes('build')) return 40
  if (norm.includes('fast')) return 25
  return 10
}

function deepseekVariantRank(norm: string): number {
  if (norm.includes('pro')) return 10
  if (norm.includes('reasoner')) return 15
  if (norm.includes('chat')) return 20
  if (norm.includes('flash')) return 25
  return 35
}

function genericVariantRank(norm: string): number {
  if (norm.includes('max')) return 10
  if (norm.includes('pro')) return 15
  if (norm.includes('plus')) return 20
  if (norm.includes('turbo')) return 25
  if (norm.includes('flash')) return 30
  if (norm.includes('mini') || norm.includes('lite') || norm.includes('air')) return 40
  return 12
}

function parseModelRank(raw: string): ParsedModelRank {
  const norm = normalizeModelName(raw)
  const isAlias = hasAliasSuffix(norm)

  if (norm.startsWith('gpt-') && !norm.startsWith('gpt-oss')) {
    const ver = parseLeadingVersion(norm.slice(4))
    if (ver) {
      return {
        familyPriority: 0,
        major: ver[0],
        minor: ver[1],
        variantRank: gptVariantRank(norm),
        isAlias,
        normalized: norm,
      }
    }
  }

  const oSeries = norm.match(/^o([134])(?=$|[-.])/)
  if (oSeries) {
    return {
      familyPriority: 0,
      major: 4,
      minor: 5 + Number(oSeries[1]),
      variantRank: 60,
      isAlias,
      normalized: norm,
    }
  }

  if (norm.startsWith('claude-')) {
    const rest = norm.slice(7)
    let ver: [number, number] | null = null
    for (const tier of ['opus-', 'sonnet-', 'haiku-', 'fable-', 'mythos-']) {
      if (rest.startsWith(tier)) {
        ver = parseLeadingVersion(rest.slice(tier.length))
        break
      }
    }
    if (!ver) ver = parseLeadingVersion(rest)
    return {
      familyPriority: 1,
      major: ver?.[0] ?? 0,
      minor: ver?.[1] ?? 0,
      variantRank: claudeVariantRank(norm),
      isAlias,
      normalized: norm,
    }
  }

  if (norm.startsWith('gemini-')) {
    const ver = parseLeadingVersion(norm.slice(7))
    return {
      familyPriority: 2,
      major: ver?.[0] ?? 0,
      minor: ver?.[1] ?? 0,
      variantRank: geminiVariantRank(norm),
      isAlias,
      normalized: norm,
    }
  }

  if (norm === 'grok' || norm.startsWith('grok-')) {
    const ver = norm.startsWith('grok-') ? parseLeadingVersion(norm.slice(5)) : null
    const major = ver?.[0] ?? 0
    const minor = major === 4 && ver?.[1] === 20 ? 2 : (ver?.[1] ?? 0)
    return {
      familyPriority: 3,
      major,
      minor,
      variantRank: grokVariantRank(norm),
      isAlias,
      normalized: norm,
    }
  }

  if (norm.startsWith('deepseek')) {
    const rest = norm.replace(/^deepseek-?/, '')
    const ver =
      rest.startsWith('v') || rest.startsWith('r')
        ? parseLeadingVersion(rest.slice(1))
        : parseLeadingVersion(rest)
    return {
      familyPriority: 4,
      major: ver?.[0] ?? 0,
      minor: ver?.[1] ?? 0,
      variantRank: deepseekVariantRank(norm),
      isAlias,
      normalized: norm,
    }
  }

  const genericMatch = norm.match(/-(?:v)?(\d{1,2}(?:[.-]\d{1,2})?)/)
  const genericVer = genericMatch ? parseLeadingVersion(genericMatch[1]) : null
  return {
    familyPriority: 9,
    major: genericVer?.[0] ?? 0,
    minor: genericVer?.[1] ?? 0,
    variantRank: genericVariantRank(norm),
    isAlias,
    normalized: norm,
  }
}

/**
 * Sorts a channel's models so each vendor's latest flagship generation appears first
 * (e.g. gpt-6.3-astra > gpt-6.2 > gpt-5.4; gemini-4-neon > gemini-4-carbon > gemini-3.1-pro;
 * claude-sonnet-5-6 > claude-sonnet-4-6).
 */
export function sortModelsLatestFirst(
  models: readonly PlaygroundCatalogModel[]
): PlaygroundCatalogModel[] {
  if (models.length <= 1) return [...models]
  const decorated = models.map((model, idx) => ({
    model,
    idx,
    rank: parseModelRank(model.name),
  }))

  decorated.sort((a, b) => {
    if (a.rank.familyPriority !== b.rank.familyPriority) {
      return a.rank.familyPriority - b.rank.familyPriority
    }
    if (a.rank.major !== b.rank.major) {
      return b.rank.major - a.rank.major
    }
    if (a.rank.minor !== b.rank.minor) {
      return b.rank.minor - a.rank.minor
    }
    if (a.rank.isAlias !== b.rank.isAlias) {
      return a.rank.isAlias ? 1 : -1
    }
    if (a.rank.variantRank !== b.rank.variantRank) {
      return a.rank.variantRank - b.rank.variantRank
    }
    if (a.rank.normalized !== b.rank.normalized) {
      return a.rank.normalized.localeCompare(b.rank.normalized)
    }
    return a.idx - b.idx
  })

  return decorated.map((item) => item.model)
}

/**
 * Picks the default latest model for a channel group.
 * Honors explicit managed wallet default_model when present; otherwise selects
 * the highest-generation flagship model in that group.
 */
export function pickLatestModelForGroup(
  group: PlaygroundCatalogGroup | null | undefined,
  fallbackIndex = 0
): PlaygroundCatalogModel | undefined {
  if (!group || group.models.length === 0) return undefined
  const ranked = sortModelsLatestFirst(group.models)
  if (fallbackIndex === 0 && group.is_managed_wallet && group.default_model) {
    const hit = ranked.find(
      (m) => m.name.toLowerCase() === group.default_model!.toLowerCase()
    )
    if (hit) return hit
  }
  return ranked[Math.min(fallbackIndex, ranked.length - 1)]
}
