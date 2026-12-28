export type PlaygroundArtifactKind = 'html' | 'svg' | 'json' | 'mermaid' | 'code'

export interface PlaygroundArtifact {
  id: string
  messageId: string
  index: number
  kind: PlaygroundArtifactKind
  language: string
  title: string
  content: string
  complete: boolean
  byteLength: number
}

export interface ParsedJsonArtifact {
  valid: boolean
  formatted: string
  error?: string
  topLevelType?: 'object' | 'array' | 'primitive'
  entryCount?: number
}

const PREVIEWABLE_HTML_LANGS = new Set(['html', 'htm', 'xhtml'])
const PREVIEWABLE_SVG_LANGS = new Set(['svg', 'xml+svg'])
const PREVIEWABLE_JSON_LANGS = new Set(['json', 'jsonc'])
const PREVIEWABLE_MERMAID_LANGS = new Set(['mermaid', 'mmd'])

/**
 * Extracts fenced code blocks from assistant markdown and promotes rich deliverables
 * (HTML prototypes, SVG vector graphics, JSON payloads, Mermaid diagrams, and substantial code)
 * into interactive Artifact entries. Safe for partial streaming markdown.
 */
export function extractArtifactsFromMarkdown(
  markdown: string,
  messageId: string
): PlaygroundArtifact[] {
  if (!markdown) return []

  const artifacts: PlaygroundArtifact[] = []
  const lines = markdown.split(/\r?\n/)
  let inFence = false
  let fenceChar = ''
  let fenceLen = 0
  let rawLang = ''
  let buffer: string[] = []
  let blockIndex = 0

  const flushBlock = (complete: boolean) => {
    const content = buffer.join('\n').trim()
    if (!content) return

    const lang = rawLang.trim().toLowerCase().split(/\s+/)[0] || 'text'
    const kind = classifyArtifactKind(lang, content)
    if (!kind) return

    const title = inferArtifactTitle(kind, lang, content, blockIndex)
    artifacts.push({
      id: `${messageId}:art:${blockIndex}`,
      messageId,
      index: blockIndex,
      kind,
      language: lang,
      title,
      content,
      complete,
      byteLength: new TextEncoder().encode(content).length,
    })
    blockIndex += 1
  }

  for (const line of lines) {
    if (!inFence) {
      const openMatch = line.match(/^\s*(`{3,}|~{3,})\s*([^\s`~]*).*$/)
      if (openMatch) {
        inFence = true
        fenceChar = openMatch[1][0]
        fenceLen = openMatch[1].length
        rawLang = openMatch[2] || ''
        buffer = []
      }
      continue
    }

    const closePattern = new RegExp(`^\\s*${fenceChar === '~' ? '~' : '`'}{${fenceLen},}\\s*$`)
    if (closePattern.test(line)) {
      flushBlock(true)
      inFence = false
      fenceChar = ''
      fenceLen = 0
      rawLang = ''
      buffer = []
    } else {
      buffer.push(line)
    }
  }

  // Handle still-streaming unclosed fence so users can see an artifact forming live
  if (inFence && buffer.length > 0) {
    flushBlock(false)
  }

  return artifacts
}

function classifyArtifactKind(lang: string, content: string): PlaygroundArtifactKind | null {
  if (PREVIEWABLE_HTML_LANGS.has(lang)) return 'html'
  if (PREVIEWABLE_SVG_LANGS.has(lang)) return 'svg'
  if (PREVIEWABLE_JSON_LANGS.has(lang)) return 'json'
  if (PREVIEWABLE_MERMAID_LANGS.has(lang)) return 'mermaid'

  const trimmed = content.trim()
  if (/^<!doctype\s+html/i.test(trimmed) || /^<html[\s>]/i.test(trimmed)) {
    return 'html'
  }
  if (/^<svg[\s>]/i.test(trimmed) && trimmed.includes('</svg>')) {
    return 'svg'
  }
  // Only promote non-visual code blocks when substantial (>= 5 lines)
  if (lang !== 'text' && lang !== 'txt' && content.split('\n').length >= 5) {
    return 'code'
  }
  return null
}

function inferArtifactTitle(
  kind: PlaygroundArtifactKind,
  lang: string,
  content: string,
  index: number
): string {
  if (kind === 'html') {
    const titleMatch = content.match(/<title[^>]*>([^<]{1,64})<\/title>/i)
    if (titleMatch?.[1]?.trim()) return titleMatch[1].trim()
    const h1Match = content.match(/<h1[^>]*>([^<]{1,48})<\/h1>/i)
    if (h1Match?.[1]?.trim()) return h1Match[1].trim()
    return index === 0 ? 'HTML 交互原型' : `HTML 原型 #${index + 1}`
  }
  if (kind === 'svg') {
    const titleMatch = content.match(/<title[^>]*>([^<]{1,64})<\/title>/i)
    if (titleMatch?.[1]?.trim()) return titleMatch[1].trim()
    return index === 0 ? 'SVG 矢量作品' : `SVG 图形 #${index + 1}`
  }
  if (kind === 'json') {
    return index === 0 ? '结构化 JSON' : `JSON 数据 #${index + 1}`
  }
  if (kind === 'mermaid') {
    return index === 0 ? 'Mermaid 流程图' : `流程图 #${index + 1}`
  }
  return `${lang.toUpperCase()} 代码片段`
}

export function isLiveRenderableArtifact(artifact: PlaygroundArtifact | null | undefined): boolean {
  return Boolean(artifact && (artifact.kind === 'html' || artifact.kind === 'svg'))
}

/**
 * Validates and pretty-prints a JSON artifact.
 */
export function parseJsonArtifact(raw: string): ParsedJsonArtifact {
  try {
    const parsed = JSON.parse(raw)
    const formatted = JSON.stringify(parsed, null, 2)
    if (Array.isArray(parsed)) {
      return { valid: true, formatted, topLevelType: 'array', entryCount: parsed.length }
    }
    if (parsed !== null && typeof parsed === 'object') {
      return {
        valid: true,
        formatted,
        topLevelType: 'object',
        entryCount: Object.keys(parsed as Record<string, unknown>).length,
      }
    }
    return { valid: true, formatted, topLevelType: 'primitive' }
  } catch (err) {
    return {
      valid: false,
      formatted: raw,
      error: err instanceof Error ? err.message : 'Invalid JSON',
    }
  }
}

/**
 * Strict zero-egress CSP injected into iframe srcdoc so untrusted LLM HTML/SVG
 * can render full inline styles/scripts/Canvas/SVG interactively while blocking
 * all network requests, remote images, form submissions, and host origin access.
 * Must be paired with `<iframe sandbox="allow-scripts" referrerpolicy="no-referrer">`
 * (NEVER `allow-same-origin`).
 */
export const ARTIFACT_SANDBOX_CSP =
  "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; base-uri 'none';"

function stripUnsafeMetaAndBase(raw: string): string {
  return raw
    .replace(/<meta\b[^>]*http-equiv\s*=\s*["']?(content-security-policy|refresh)["']?[^>]*>/gi, '')
    .replace(/<base\b[^>]*>/gi, '')
}

export function buildSafeSandboxHtml(
  artifact: PlaygroundArtifact,
  canvasMode: 'dark' | 'light' | 'checker' = 'dark'
): string {
  const cspTag = `<meta http-equiv="Content-Security-Policy" content="${ARTIFACT_SANDBOX_CSP}">`

  if (artifact.kind === 'svg') {
    const cleanSvg = stripUnsafeMetaAndBase(artifact.content)
    const bgStyle =
      canvasMode === 'light'
        ? '#f8fafc'
        : canvasMode === 'checker'
          ? 'repeating-conic-gradient(#1e293b 0% 25%, #0f172a 0% 50%) 50% / 20px 20px'
          : '#0b0f17'
    return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  ${cspTag}
  <style>
    html, body {
      margin: 0;
      padding: 20px;
      min-height: 100%;
      box-sizing: border-box;
      display: flex;
      align-items: center;
      justify-content: center;
      background: ${bgStyle};
      color: ${canvasMode === 'light' ? '#0f172a' : '#f8fafc'};
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
    }
    svg {
      max-width: 100%;
      max-height: calc(100vh - 40px);
      height: auto;
      display: block;
    }
  </style>
</head>
<body>${cleanSvg}</body>
</html>`
  }

  const cleaned = stripUnsafeMetaAndBase(artifact.content)
  if (/<head[\s>]/i.test(cleaned)) {
    return cleaned.replace(/<head(\s[^>]*)?>/i, (match) => `${match}\n  ${cspTag}`)
  }
  if (/<html[\s>]/i.test(cleaned)) {
    return cleaned.replace(/<html(\s[^>]*)?>/i, (match) => `${match}\n<head><meta charset="utf-8" />${cspTag}</head>`)
  }

  const fallbackBg = canvasMode === 'light' ? '#ffffff' : '#0b0f17'
  const fallbackFg = canvasMode === 'light' ? '#0f172a' : '#f8fafc'
  return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  ${cspTag}
  <style>
    html, body {
      margin: 0;
      padding: 16px;
      box-sizing: border-box;
      background: ${fallbackBg};
      color: ${fallbackFg};
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
    }
  </style>
</head>
<body>
${cleaned}
</body>
</html>`
}

export function suggestArtifactFilename(artifact: PlaygroundArtifact): string {
  const safeBase = artifact.title
    .toLowerCase()
    .replace(/[^a-z0-9\u4e00-\u9fa5_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 36) || 'artifact'

  const extMap: Record<PlaygroundArtifactKind, string> = {
    html: 'html',
    svg: 'svg',
    json: 'json',
    mermaid: 'mmd',
    code: normalizeCodeExtension(artifact.language),
  }
  return `${safeBase}.${extMap[artifact.kind]}`
}

function normalizeCodeExtension(lang: string): string {
  const map: Record<string, string> = {
    ts: 'ts',
    typescript: 'ts',
    tsx: 'tsx',
    js: 'js',
    javascript: 'js',
    jsx: 'jsx',
    vue: 'vue',
    go: 'go',
    golang: 'go',
    py: 'py',
    python: 'py',
    rust: 'rs',
    rs: 'rs',
    css: 'css',
    scss: 'scss',
    sql: 'sql',
    sh: 'sh',
    bash: 'sh',
    yaml: 'yaml',
    yml: 'yml',
    md: 'md',
    markdown: 'md',
  }
  return map[lang.toLowerCase()] || 'txt'
}

const TEMPLATE_VAR_REGEX = /\{\{\s*([a-zA-Z0-9_\u4e00-\u9fa5-]{1,32})\s*\}\}/g

/**
 * Extracts unique `{{variable}}` placeholders in order of first appearance.
 */
export function extractTemplateVariables(...texts: Array<string | undefined>): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const text of texts) {
    if (!text) continue
    TEMPLATE_VAR_REGEX.lastIndex = 0
    let match: RegExpExecArray | null
    while ((match = TEMPLATE_VAR_REGEX.exec(text)) !== null) {
      const key = match[1].trim()
      if (key && !seen.has(key)) {
        seen.add(key)
        out.push(key)
      }
    }
  }
  return out
}

/**
 * Replaces `{{variable}}` placeholders with user-filled values (unfilled ones stay intact).
 */
export function interpolateTemplate(
  template: string,
  values: Record<string, string>
): string {
  if (!template) return ''
  TEMPLATE_VAR_REGEX.lastIndex = 0
  return template.replace(TEMPLATE_VAR_REGEX, (full, rawKey: string) => {
    const key = rawKey.trim()
    const val = values[key]
    return typeof val === 'string' && val.trim().length > 0 ? val.trim() : full
  })
}
