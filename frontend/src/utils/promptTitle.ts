const DEFAULT_PROMPT_TITLE_MAX = 24

const LEAD_LABEL_RE =
  /^\s*(?:(?:\[\s*)?(?:镜头|分镜|画面|场景|主体|提示词|剧情|开场|第[一二三四五六七八九十\d]+幕?|shot|scene|prompt|video|image|subject|clip)\s*\d*\s*(?:\]\s*)?[:：\-—]\s*|(?:\[\s*)?\d{1,2}(?::\d{2})?\s*(?:[-~～至到]\s*\d{1,2}(?::\d{2})?)?\s*(?:s|sec|secs|seconds|秒)?\s*(?:\]\s*)?[:：\-—]?\s*)/i

const TECH_SUFFIX_RE =
  /(?:^|[\s,，;；/|+]+)(?:4k|8k|hd|uhd|hdr|60fps|30fps|24fps|masterpiece|best\s+quality|ultra[\s-]*detailed|photorealistic|hyper[\s-]*realistic|cinematic\s+lighting|unreal\s+engine|octane\s+render|35mm|9:16|16:9|1:1|3:4|4:3|ar\s*\d+:\d+|--\w+(?:\s+\S+)?)\b/gi

const LEAD_BOILERPLATE = [
  '顶级',
  '超写实',
  '超高清',
  '电影级',
  '电影质感',
  '电影感',
  '大师级',
  '史诗级',
  '高清',
  '极致画质',
  '高质量',
  '高画质',
  '商业大片',
  '视觉大片',
  '大片感',
  '竖屏',
  '横屏',
  '一镜到底',
  '镜头缓慢推近',
  '镜头缓缓推进',
  '镜头拉远',
  '航拍俯瞰',
  '特写镜头',
  'cinematic',
  'ultra realistic',
  'photorealistic',
  'masterpiece',
  'best quality',
  'high quality',
  'slow motion',
  'close up',
  'close-up',
  'wide shot',
  'aerial view',
]

const WRAPPER_PUNCT_RE =
  /^[\s"'“”‘’「」『』《》,，.。:：;；!！?？\-—_|/\\()（）[\]]+|[\s"'“”‘’「」『』《》,，.。:：;；!！?？\-—_|/\\()（）[\]]+$/g

const ZH_DANGLING_SUFFIXES = ['的', '在', '与', '和', '将', '向', '把', '从', '着', '了', '并', '及', '以']
const EN_DANGLING_SUFFIXES = [' with', ' of', ' in', ' on', ' at', ' to', ' and', ' the', ' a', ' an', ' for']

function trimWrapperPunct(input: string): string {
  return input.replace(WRAPPER_PUNCT_RE, '').trim()
}

function collapseSpaces(input: string): string {
  return input.replace(/\s+/g, ' ').trim()
}

function splitPromptClauses(raw: string): string[] {
  const sentences = raw
    .split(/(?:[\n\r。！？；;!?]+|(?<!\d)\.(?=\s|$))/)
    .map(part => part.trim())
    .filter(Boolean)

  if (!sentences.length) return [raw]
  const first = sentences[0]
  if (Array.from(first).length > 20) {
    const parts = first
      .split(/[，,、]+/)
      .map(part => part.trim())
      .filter(Boolean)
    if (parts.length > 1) {
      return [...parts, ...sentences.slice(1)]
    }
  }
  return sentences
}

function cleanPromptClause(clause: string): string {
  let s = clause.trim().replace(/^[#>*•·\-—\s]+/, '')
  for (let i = 0; i < 3; i += 1) {
    const next = s.replace(LEAD_LABEL_RE, '').trim()
    if (next === s) break
    s = next
  }
  s = s.replace(TECH_SUFFIX_RE, ' ')
  s = trimWrapperPunct(s)
  return collapseSpaces(s)
}

function isMostlyBoilerplate(text: string): boolean {
  let rem = text.toLowerCase().trim()
  if (!rem) return true
  for (const phrase of LEAD_BOILERPLATE) {
    rem = rem.split(phrase).join('')
  }
  rem = rem.replace(/[\s\p{P}的风格感]+/gu, '')
  return Array.from(rem).length <= 2
}

function isMostlyAscii(chars: string[]): boolean {
  if (!chars.length) return false
  let ascii = 0
  for (const ch of chars) {
    if (ch.codePointAt(0)! < 128) ascii += 1
  }
  return ascii * 10 >= chars.length * 8
}

function trimTrailingDangling(input: string): string {
  let s = input.trim()
  while (true) {
    let next = trimWrapperPunct(s)
    let changed = false
    for (const suffix of ZH_DANGLING_SUFFIXES) {
      if (next.endsWith(suffix) && Array.from(next).length > 4) {
        next = next.slice(0, -suffix.length)
        changed = true
        break
      }
    }
    const lower = next.toLowerCase()
    for (const suffix of EN_DANGLING_SUFFIXES) {
      if (lower.endsWith(suffix) && next.length > suffix.length + 4) {
        next = next.slice(0, -suffix.length)
        changed = true
        break
      }
    }
    next = next.trim()
    if (next === s && !changed) return next
    s = next
  }
}

function truncateTitleSmart(text: string, maxRunes: number): string {
  const chars = Array.from(text)
  const limit = isMostlyAscii(chars) && maxRunes < 36 ? Math.min(40, maxRunes + 12) : maxRunes
  if (chars.length <= limit) return trimTrailingDangling(text)

  let cut = chars.slice(0, limit)
  const last = cut[cut.length - 1]
  if (/[a-zA-Z]/.test(last)) {
    for (let i = cut.length - 1; i >= Math.max(4, cut.length - 10); i -= 1) {
      if (cut[i] === ' ') {
        cut = cut.slice(0, i)
        break
      }
    }
  }
  const result = trimTrailingDangling(cut.join(''))
  return result || chars.slice(0, limit).join('').trim()
}

/**
 * Generates a concise, human-friendly display title from a raw video/image prompt.
 * Mirrors backend/internal/service/prompt_title.go for instant optimistic UI parity.
 */
export function generatePromptShortTitle(
  prompt?: string | null,
  maxRunes = DEFAULT_PROMPT_TITLE_MAX,
): string {
  const raw = (prompt || '').trim()
  if (!raw) return ''
  const limit = maxRunes > 0 ? maxRunes : DEFAULT_PROMPT_TITLE_MAX

  const candidates = splitPromptClauses(raw)
  let picked = ''
  for (const clause of candidates) {
    const cleaned = cleanPromptClause(clause)
    if (!cleaned) continue
    if (!picked) {
      picked = cleaned
      if (isMostlyBoilerplate(cleaned) && Array.from(cleaned).length <= 10) {
        continue
      }
      break
    }
    if (isMostlyBoilerplate(picked)) {
      picked = cleaned
      if (!isMostlyBoilerplate(cleaned) || Array.from(cleaned).length > 10) {
        break
      }
      continue
    }
    break
  }

  if (!picked) picked = cleanPromptClause(raw)
  if (!picked) picked = collapseSpaces(trimWrapperPunct(raw))
  if (!picked) return ''

  return truncateTitleSmart(picked, limit)
}
