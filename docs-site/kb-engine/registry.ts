/**
 * Multi-KB Profile Registry & WeKnora Route Resolver
 *
 * 允许同一台服务器（WeKnora 实例）与同一套客服网关同时承载多个完全隔离的知识库项目：
 * - 每个项目通过 createKnowledgeBaseProfile 注册独立的领域锚点词、防白嫖规则、品牌文案与 Origin 白名单；
 * - 每个项目通过 WEKNORA_KB_ROUTES_JSON 或项目后缀环境变量绑定独立的 WeKnora knowledge_base_id + 只读白名单 API Key（甚至可指向不同的物理实例 baseUrl）。
 */

import type { KBGuardrailProfile, KBProjectProfile } from './types'
import type { WeKnoraConfig } from './weknora'
import { TTAPI_KB_PROFILE } from './profiles/ttapi.ts'

const NEVER_MATCH_RE = /$^/

export interface CreateKBProfileInput {
  kbId: string
  brandName: string
  docsOrigin: string
  humanSupportContact: string
  humanSupportGuidePath?: string
  enableLiveContext?: boolean
  synonyms?: Record<string, string[]>
  liveIntents?: Partial<KBProjectProfile['liveIntents']>
  guardrails: KBGuardrailProfile
}

export function createKnowledgeBaseProfile(input: CreateKBProfileInput): KBProjectProfile {
  return {
    kbId: input.kbId.trim(),
    brandName: input.brandName.trim(),
    docsOrigin: input.docsOrigin.replace(/\/+$/, ''),
    humanSupportContact: input.humanSupportContact.trim(),
    humanSupportGuidePath: input.humanSupportGuidePath || '/faq/support',
    enableLiveContext: Boolean(input.enableLiveContext),
    synonyms: input.synonyms || {},
    liveIntents: {
      pricing: input.liveIntents?.pricing || NEVER_MATCH_RE,
      status: input.liveIntents?.status || NEVER_MATCH_RE,
      cli: input.liveIntents?.cli || NEVER_MATCH_RE,
    },
    guardrails: {
      strictOffTopicGuard: true,
      ...input.guardrails,
    },
  }
}

export class KBProfileRegistry {
  private readonly profiles = new Map<string, KBProjectProfile>()
  private readonly defaultKbId: string

  constructor(initialProfiles: KBProjectProfile[], defaultKbId = 'ttapi') {
    this.defaultKbId = defaultKbId
    for (const p of initialProfiles) {
      this.register(p)
    }
  }

  register(profile: KBProjectProfile): void {
    this.profiles.set(profile.kbId.toLowerCase(), profile)
  }

  get(kbId?: string | null): KBProjectProfile | null {
    const normalized = (kbId || this.defaultKbId).trim().toLowerCase()
    return this.profiles.get(normalized) || null
  }

  listIds(): string[] {
    return [...this.profiles.keys()]
  }
}

export const DEFAULT_KB_REGISTRY = new KBProfileRegistry([TTAPI_KB_PROFILE], TTAPI_KB_PROFILE.kbId)

export interface MultiKBWeKnoraEnv {
  WEKNORA_BASE_URL?: string
  WEKNORA_API_KEY?: string
  WEKNORA_KB_ID?: string
  /**
   * 多知识库路由表 JSON（推荐）：
   * 例如：
   * {
   *   "ttapi": { "kbId": "kb-0001", "apiKey": "sk-ro-ttapi" },
   *   "project-b": { "baseUrl": "http://100.70.222.94:18180", "kbId": "kb-0002", "apiKey": "sk-ro-proj-b" }
   * }
   */
  WEKNORA_KB_ROUTES_JSON?: string
  [key: string]: string | undefined
}

interface RawRouteEntry {
  baseUrl?: string
  kbId?: string
  apiKey?: string
}

/**
 * 为指定知识库项目解析独立的 WeKnora 连接路由，确保 A 项目绝不会误用 B 项目的 KB ID 或 Key。
 */
export function resolveWeKnoraRoute(
  kbId: string,
  env: MultiKBWeKnoraEnv | undefined
): WeKnoraConfig | null {
  if (!env) return null
  const normalizedKb = kbId.trim().toLowerCase()
  const defaultBase = (env.WEKNORA_BASE_URL || '').trim()

  // 1) Explicit per-KB JSON route table (highest priority; supports multi-KB and multi-instance isolation)
  if (env.WEKNORA_KB_ROUTES_JSON) {
    try {
      const parsed = JSON.parse(env.WEKNORA_KB_ROUTES_JSON) as Record<string, RawRouteEntry>
      const entry = parsed?.[normalizedKb] || parsed?.[kbId]
      if (entry) {
        const baseUrl = (entry.baseUrl || defaultBase).trim()
        const knowledgeBaseId = (entry.kbId || '').trim()
        const apiKey = (entry.apiKey || '').trim()
        if (baseUrl && knowledgeBaseId && apiKey) {
          return { baseUrl, knowledgeBaseId, apiKey }
        }
      }
    } catch {
      // Ignore malformed JSON and fall through to explicit env keys
    }
  }

  // 2) Per-KB suffixed env vars: WEKNORA_KB_ID_<KB>, WEKNORA_API_KEY_<KB>, optional WEKNORA_BASE_URL_<KB>
  const suffix = normalizedKb.replace(/[^a-z0-9]+/g, '_').toUpperCase()
  const scopedBase = (env[`WEKNORA_BASE_URL_${suffix}`] || defaultBase).trim()
  const scopedKbId = (env[`WEKNORA_KB_ID_${suffix}`] || '').trim()
  const scopedKey = (env[`WEKNORA_API_KEY_${suffix}`] || '').trim()
  if (scopedBase && scopedKbId && scopedKey) {
    return { baseUrl: scopedBase, knowledgeBaseId: scopedKbId, apiKey: scopedKey }
  }

  // 3) Single-KB legacy env vars apply ONLY to the default 'ttapi' profile (never leak into other KBs)
  if (normalizedKb === TTAPI_KB_PROFILE.kbId) {
    const legacyKbId = (env.WEKNORA_KB_ID || '').trim()
    const legacyKey = (env.WEKNORA_API_KEY || '').trim()
    if (defaultBase && legacyKbId && legacyKey) {
      return { baseUrl: defaultBase, knowledgeBaseId: legacyKbId, apiKey: legacyKey }
    }
  }

  return null
}
