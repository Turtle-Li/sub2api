import type {
  KBChunk,
  KBFaqItem,
  KBProjectProfile,
  KBVectorPayload,
  RetrievalHit,
  RetrievalResult,
} from './types'

const STOPWORDS = new Set([
  '的', '了', '吗', '呢', '吧', '啊', '呀', '和', '与', '或', '在', '是', '有', '我', '你', '他', '它', '们',
  '这', '那', '怎么', '如何', '什么', '为什么', '请问', '一下', '可以', '能不能', '有没有', '想问', '帮我',
  'the', 'a', 'an', 'is', 'are', 'to', 'of', 'in', 'on', 'for', 'and', 'or', 'how', 'what', 'why', 'can', 'do',
])

/**
 * 面向中英文技术文档的混合分词器：
 * - 英文/数字/报错码/CLI 参数保留原 token（如 `429`, `kling-4.5`, `qwen_han2_no_ssml`, `ccswitch://`）
 * - 中文连续片段生成单字 + 2-gram + 3-gram 组合，兼顾精准短词与长术语召回
 */
export function tokenizeMixed(input: string): string[] {
  const lower = input.toLowerCase()
  const tokens: string[] = []

  // Extract ASCII tech identifiers, error codes, flags, paths
  const asciiMatches = lower.match(/[a-z0-9][a-z0-9._:/+-]*/g) || []
  for (const raw of asciiMatches) {
    const cleaned = raw.replace(/^[._:/+-]+|[._:/+-]+$/g, '')
    if (!cleaned || STOPWORDS.has(cleaned)) continue
    tokens.push(cleaned)
    // Also split compound identifiers like `kling-4.5-ref` or `qwen_han2_no_ssml`
    const subParts = cleaned.split(/[._:/+-]+/).filter((p) => p.length >= 2 && !STOPWORDS.has(p))
    if (subParts.length > 1) {
      tokens.push(...subParts)
    }
  }

  // Extract CJK spans -> bigrams + trigrams (plus unigrams for 1-char spans)
  const cjkSpans = lower.match(/[\u4e00-\u9fff]+/g) || []
  for (const span of cjkSpans) {
    if (span.length === 1) {
      if (!STOPWORDS.has(span)) tokens.push(span)
      continue
    }
    if (span.length <= 4 && !STOPWORDS.has(span)) {
      tokens.push(span)
    }
    for (let i = 0; i < span.length - 1; i += 1) {
      const bg = span.slice(i, i + 2)
      if (!STOPWORDS.has(bg)) tokens.push(bg)
    }
    for (let i = 0; i < span.length - 2; i += 1) {
      const tg = span.slice(i, i + 3)
      tokens.push(tg)
    }
  }

  return tokens
}

function expandQueryTerms(query: string, profile: KBProjectProfile): {
  baseTerms: string[]
  expandedTerms: string[]
} {
  const lower = query.toLowerCase()
  const baseTerms = Array.from(new Set(tokenizeMixed(query)))
  const expanded = new Set<string>(baseTerms)

  for (const [trigger, aliases] of Object.entries(profile.synonyms)) {
    if (lower.includes(trigger.toLowerCase())) {
      for (const alias of aliases) {
        for (const t of tokenizeMixed(alias)) {
          expanded.add(t)
        }
      }
    }
  }

  return {
    baseTerms,
    expandedTerms: Array.from(expanded),
  }
}

function cosineSimilarity(a: number[], b: number[]): number {
  if (!a || !b || a.length !== b.length || a.length === 0) return 0
  let dot = 0
  let normA = 0
  let normB = 0
  for (let i = 0; i < a.length; i += 1) {
    dot += a[i] * b[i]
    normA += a[i] * a[i]
    normB += b[i] * b[i]
  }
  const denom = Math.sqrt(normA) * Math.sqrt(normB)
  return denom > 0 ? dot / denom : 0
}

interface IndexedDoc {
  kind: 'faq' | 'chunk'
  id: string
  title: string
  section: string
  category: string
  module: string
  url: string
  route: string
  content: string
  tf: Map<string, number>
  titleTermSet: Set<string>
  keywordTermSet: Set<string>
  length: number
}

export class HybridKBRetriever {
  private readonly profile: KBProjectProfile
  private readonly docs: IndexedDoc[] = []
  private readonly df = new Map<string, number>()
  private readonly avgLen: number
  private readonly vectors: Record<string, number[]> | null

  constructor(
    chunks: KBChunk[],
    faqs: KBFaqItem[],
    profile: KBProjectProfile,
    vectorPayload?: KBVectorPayload | null
  ) {
    this.profile = profile
    this.vectors = vectorPayload?.vectors ?? null

    // Index FAQ items (high precision direct answers)
    for (const faq of faqs) {
      const titleTokens = tokenizeMixed(faq.question)
      const kwTokens = tokenizeMixed((faq.keywords || []).join(' '))
      const bodyTokens = tokenizeMixed(`${faq.question}\n${faq.answer}`)
      this.addDoc({
        kind: 'faq',
        id: `faq:${faq.faq_id}`,
        title: faq.question,
        section: faq.question,
        category: faq.category,
        module: faq.module,
        url: faq.url,
        route: faq.url.replace(profile.docsOrigin, ''),
        content: `问：${faq.question}\n答：${faq.answer}`,
        titleTokens,
        kwTokens,
        bodyTokens,
      })
    }

    // Index semantic markdown chunks
    for (const chunk of chunks) {
      const titleTokens = tokenizeMixed(`${chunk.title} ${chunk.section}`)
      const kwTokens = tokenizeMixed((chunk.keywords || []).join(' '))
      const bodyTokens = tokenizeMixed(`${chunk.title}\n${chunk.section}\n${chunk.content}`)
      this.addDoc({
        kind: 'chunk',
        id: chunk.chunk_id,
        title: chunk.title,
        section: chunk.section,
        category: chunk.category,
        module: chunk.module,
        url: chunk.url,
        route: chunk.route,
        content: chunk.content,
        titleTokens,
        kwTokens,
        bodyTokens,
      })
    }

    const totalLen = this.docs.reduce((sum, d) => sum + d.length, 0)
    this.avgLen = this.docs.length > 0 ? totalLen / this.docs.length : 1
  }

  private addDoc(input: {
    kind: 'faq' | 'chunk'
    id: string
    title: string
    section: string
    category: string
    module: string
    url: string
    route: string
    content: string
    titleTokens: string[]
    kwTokens: string[]
    bodyTokens: string[]
  }) {
    const tf = new Map<string, number>()
    for (const t of input.bodyTokens) {
      tf.set(t, (tf.get(t) || 0) + 1)
    }
    const titleTermSet = new Set(input.titleTokens)
    const keywordTermSet = new Set(input.kwTokens)
    const uniqueDocTerms = new Set([...tf.keys(), ...titleTermSet, ...keywordTermSet])
    for (const t of uniqueDocTerms) {
      this.df.set(t, (this.df.get(t) || 0) + 1)
    }

    this.docs.push({
      kind: input.kind,
      id: input.id,
      title: input.title,
      section: input.section,
      category: input.category,
      module: input.module,
      url: input.url,
      route: input.route,
      content: input.content,
      tf,
      titleTermSet,
      keywordTermSet,
      length: Math.max(1, input.bodyTokens.length),
    })
  }

  public detectLiveIntents(query: string): Array<'pricing' | 'status' | 'cli'> {
    const intents: Array<'pricing' | 'status' | 'cli'> = []
    if (this.profile.liveIntents.pricing.test(query)) intents.push('pricing')
    if (this.profile.liveIntents.status.test(query)) intents.push('status')
    if (this.profile.liveIntents.cli.test(query)) intents.push('cli')
    return intents
  }

  /**
   * 混合检索：BM25 + 标题/关键词权重 + FAQ 精准加成 + (可选) 向量余弦 RRF 融合
   */
  public search(
    query: string,
    options?: { topK?: number; queryVector?: number[] | null }
  ): RetrievalResult {
    const topK = options?.topK ?? 6
    const { baseTerms, expandedTerms } = expandQueryTerms(query, this.profile)
    const baseSet = new Set(baseTerms)
    const liveIntents = this.detectLiveIntents(query)

    if (expandedTerms.length === 0) {
      return {
        query,
        normalizedTokens: [],
        hits: [],
        topScore: 0,
        confidence: 'low',
        liveIntents,
      }
    }

    const N = Math.max(1, this.docs.length)
    const k1 = 1.4
    const b = 0.65

    const lexicalRanked: Array<{ doc: IndexedDoc; score: number; matched: string[] }> = []

    for (const doc of this.docs) {
      let score = 0
      const matched: string[] = []
      let baseHitCount = 0

      for (const term of expandedTerms) {
        const df = this.df.get(term) || 0
        if (df === 0) continue
        const idf = Math.log(1 + (N - df + 0.5) / (df + 0.5))
        const isBase = baseSet.has(term)
        const termWeight = isBase ? 1.0 : 0.42
        // Longer exact tokens (error codes, model names, 3-char Chinese phrases) carry higher signal
        const lenBoost = term.length >= 4 ? 1.35 : term.length === 3 ? 1.15 : 1.0

        const freq = doc.tf.get(term) || 0
        const inTitle = doc.titleTermSet.has(term)
        const inKw = doc.keywordTermSet.has(term)

        if (freq > 0 || inTitle || inKw) {
          let termScore = 0
          if (freq > 0) {
            termScore += idf * ((freq * (k1 + 1)) / (freq + k1 * (1 - b + b * (doc.length / this.avgLen))))
          }
          if (inTitle) termScore += idf * 1.45
          if (inKw) termScore += idf * 0.85

          score += termScore * termWeight * lenBoost
          if (isBase) {
            baseHitCount += 1
            if (matched.length < 8) matched.push(term)
          }
        }
      }

      if (score <= 0) continue

      // Coverage boost: reward documents matching a higher fraction of user's core terms
      const coverage = baseTerms.length > 0 ? baseHitCount / baseTerms.length : 0
      score *= 1 + coverage * 0.55

      // Direct FAQ slight boost when query is a direct question match
      if (doc.kind === 'faq' && coverage >= 0.35) {
        score *= 1.18
      }

      lexicalRanked.push({ doc, score, matched })
    }

    lexicalRanked.sort((a, b) => b.score - a.score)

    // Optional RRF fusion when dense vectors are supplied
    const fusedMap = new Map<string, { doc: IndexedDoc; score: number; rawLexical: number; matched: string[] }>()
    const RRF_K = 45

    if (options?.queryVector && this.vectors) {
      const vecRanked = this.docs
        .map((doc) => ({
          doc,
          sim: cosineSimilarity(options.queryVector!, this.vectors![doc.id] || []),
        }))
        .filter((x) => x.sim > 0.25)
        .sort((a, b) => b.sim - a.sim)
        .slice(0, 30)

      lexicalRanked.slice(0, 30).forEach((item, idx) => {
        fusedMap.set(item.doc.id, {
          doc: item.doc,
          score: 1.2 / (RRF_K + idx + 1),
          rawLexical: item.score,
          matched: item.matched,
        })
      })

      vecRanked.forEach((item, idx) => {
        const prev = fusedMap.get(item.doc.id)
        const vecRrf = 1.0 / (RRF_K + idx + 1)
        if (prev) {
          prev.score += vecRrf
        } else {
          fusedMap.set(item.doc.id, {
            doc: item.doc,
            score: vecRrf,
            rawLexical: 0,
            matched: [],
          })
        }
      })
    }

    const candidates =
      fusedMap.size > 0
        ? Array.from(fusedMap.values()).sort((a, b) => b.score - a.score)
        : lexicalRanked.map((x) => ({
            doc: x.doc,
            score: x.score,
            rawLexical: x.score,
            matched: x.matched,
          }))

    // Deduplicate near-identical URL+section hits (keep strongest between FAQ and chunk)
    const seenUrls = new Set<string>()
    const hits: RetrievalHit[] = []
    for (const item of candidates) {
      const dedupeKey = `${item.doc.url}::${item.doc.kind === 'faq' ? 'faq' : item.doc.id}`
      if (seenUrls.has(item.doc.url) && hits.length >= 2) {
        continue
      }
      seenUrls.add(item.doc.url)
      seenUrls.add(dedupeKey)
      hits.push({
        kind: item.doc.kind,
        id: item.doc.id,
        title: item.doc.title,
        section: item.doc.section,
        category: item.doc.category,
        module: item.doc.module,
        url: item.doc.url,
        route: item.doc.route,
        score: Number(item.score.toFixed(4)),
        content: item.doc.content,
        matchedTerms: item.matched,
      })
      if (hits.length >= topK) break
    }

    const topLex = lexicalRanked[0]?.score ?? 0
    const confidence: 'high' | 'medium' | 'low' =
      topLex >= 11 ? 'high' : topLex >= 4.5 ? 'medium' : 'low'

    return {
      query,
      normalizedTokens: baseTerms,
      hits,
      topScore: Number(topLex.toFixed(3)),
      confidence,
      liveIntents,
    }
  }
}
