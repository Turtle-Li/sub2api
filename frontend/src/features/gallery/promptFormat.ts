export interface StoryboardPromptLine {
  readonly timecode?: string
  readonly text: string
}

export interface StoryboardShotItem {
  readonly timecode: string
  readonly text: string
  readonly startOffset: number
  readonly endOffset: number
}

export interface StoryboardDocument {
  readonly prefix: string
  readonly shots: readonly StoryboardShotItem[]
}

/**
 * Matches storyboard shot / time-range markers that commonly appear inline in
 * Chinese & English video prompts, e.g.:
 *   - 0到6秒： / 6到13秒: / 13至20秒：
 *   - 0-6秒： / 0~6s: / 0s-6s： / 0–5秒:
 *   - 00:00-00:06： / 0:00–0:06:
 *   - [0-6s] / 【0到6秒】 / (0-6秒) / （0到6秒）
 *   - 第1镜： / 分镜1： / 镜头1： / Shot 1: / Scene 1:
 */
const INLINE_SHOT_MARKER_RE =
  /(?:(?<=[^\s0-9.:])[ \t]*(?=(?:\d+(?:\.\d+)?\s*(?:s|秒)?\s*(?:到|至|-|–|—|~)\s*\d+(?:\.\d+)?\s*(?:s|秒)\s*[:：]|(?:\d{1,2}:\d{2})\s*(?:到|至|-|–|—|~)\s*(?:\d{1,2}:\d{2})\s*[:：]?))|(?<=\S)[ \t]*(?=(?:[\[【(（]\s*\d+(?:\.\d+)?\s*(?:s|秒)?\s*(?:到|至|-|–|—|~)\s*\d+(?:\.\d+)?\s*(?:s|秒)?\s*[\]】)）]\s*[:：]?|(?:第\s*\d+\s*[镜幕场]|(?:分镜|镜头|画面)\s*\d+|(?:Shot|Scene)\s*\d+)\s*[:：])))/gi

const LEADING_TIMECODE_RE =
  /^((?:\d+(?:\.\d+)?\s*(?:s|秒)?\s*(?:到|至|-|–|—|~)\s*\d+(?:\.\d+)?\s*(?:s|秒)|(?:\d{1,2}:\d{2})\s*(?:到|至|-|–|—|~)\s*(?:\d{1,2}:\d{2})|[\[【(（]\s*\d+(?:\.\d+)?\s*(?:s|秒)?\s*(?:到|至|-|–|—|~)\s*\d+(?:\.\d+)?\s*(?:s|秒)?\s*[\]】)）]|(?:第\s*\d+\s*[镜幕场]|(?:分镜|镜头|画面)\s*\d+|(?:Shot|Scene)\s*\d+)))\s*[:：]?\s*(.*)$/i

/**
 * Automatically puts each storyboard timecode / shot segment onto its own line,
 * keeping existing line breaks clean and leaving non-storyboard prompts untouched.
 */
export function formatStoryboardPrompt(raw?: string | null): string {
  const normalized = String(raw ?? '')
    .replace(/\r\n?/g, '\n')
    .trim()
  if (!normalized) return ''

  const lines = normalized.split('\n').flatMap((line) => {
    const trimmed = line.trim()
    if (!trimmed) return ['']
    return trimmed
      .replace(INLINE_SHOT_MARKER_RE, '\n')
      .split('\n')
      .map((part) => part.trim())
      .filter(Boolean)
  })

  return lines
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/**
 * Parse a prompt into structured lines so UI modals can render crisp timecode
 * badges alongside each storyboard shot while preserving plain intro lines.
 */
export function parseStoryboardLines(raw?: string | null): StoryboardPromptLine[] {
  const formatted = formatStoryboardPrompt(raw)
  if (!formatted) return []

  const result: StoryboardPromptLine[] = []
  for (const line of formatted.split('\n')) {
    const trimmed = line.trim()
    if (!trimmed) continue
    const match = LEADING_TIMECODE_RE.exec(trimmed)
    if (match && match[2]?.trim()) {
      const cleanCode = match[1].replace(/^[\[【(（]\s*|\s*[\]】)）]$/g, '').trim()
      result.push({
        timecode: cleanCode,
        text: match[2].trim(),
      })
    } else {
      result.push({ text: trimmed })
    }
  }
  return result
}

/**
 * Extracts intro/style prefix + timed storyboard shots together with exact
 * character offsets inside the raw string for click-to-focus navigation.
 */
export function extractStoryboardDocument(raw?: string | null): StoryboardDocument {
  const text = String(raw ?? '')
  if (!text.trim()) return { prefix: '', shots: [] }

  const prefixParts: string[] = []
  const shots: StoryboardShotItem[] = []
  const lineRe = /[^\r\n]+/g
  let m: RegExpExecArray | null
  let seenTimedShot = false

  while ((m = lineRe.exec(text)) !== null) {
    const rawLine = m[0]
    const trimmed = rawLine.trim()
    if (!trimmed) continue
    const leadingMatch = LEADING_TIMECODE_RE.exec(trimmed)
    if (leadingMatch) {
      seenTimedShot = true
      const cleanCode = leadingMatch[1].replace(/^[\[【(（]\s*|\s*[\]】)）]$/g, '').trim()
      shots.push({
        timecode: cleanCode,
        text: (leadingMatch[2] || '').trim(),
        startOffset: m.index,
        endOffset: m.index + rawLine.length,
      })
    } else if (!seenTimedShot) {
      prefixParts.push(trimmed)
    } else if (shots.length > 0) {
      const prev = shots[shots.length - 1]
      shots[shots.length - 1] = {
        ...prev,
        text: prev.text ? `${prev.text}\n${trimmed}` : trimmed,
        endOffset: m.index + rawLine.length,
      }
    }
  }

  return {
    prefix: prefixParts.join('\n').trim(),
    shots,
  }
}

export function serializeStoryboardDocument(doc: {
  readonly prefix: string
  readonly shots: ReadonlyArray<{ readonly timecode: string; readonly text: string }>
}): string {
  const parts: string[] = []
  const cleanPrefix = doc.prefix.trim()
  if (cleanPrefix) {
    parts.push(cleanPrefix)
  }
  for (const shot of doc.shots) {
    const code = shot.timecode.replace(/[:：]\s*$/, '').trim()
    const body = shot.text.trim()
    if (!code && !body) continue
    if (!code) {
      parts.push(body)
      continue
    }
    const sep = /[\u4e00-\u9fa5]/.test(code) ? '：' : ': '
    parts.push(body ? `${code}${sep}${body}` : `${code}${sep}`)
  }
  return parts.join('\n')
}

export function suggestNextShotTimecode(lastTimecode?: string, nextIndex = 1): string {
  const code = (lastTimecode || '').trim()
  const zhRange = /(\d+(?:\.\d+)?)\s*(到|至|-|–|~)\s*(\d+(?:\.\d+)?)\s*秒$/.exec(code)
  if (zhRange) {
    const start = Number(zhRange[1])
    const end = Number(zhRange[3])
    const step = Number.isFinite(end - start) && end > start ? Math.max(2, Math.round(end - start)) : 5
    return `${end}${zhRange[2]}${end + step}秒`
  }
  const enRange = /(\d+(?:\.\d+)?)\s*s?\s*(-|–|~)\s*(\d+(?:\.\d+)?)\s*s$/i.exec(code)
  if (enRange) {
    const start = Number(enRange[1])
    const end = Number(enRange[3])
    const step = Number.isFinite(end - start) && end > start ? Math.max(2, Math.round(end - start)) : 5
    return `${end}${enRange[2]}${end + step}s`
  }
  const zhShot = /^第\s*(\d+)\s*([镜幕场])$/.exec(code)
  if (zhShot) {
    return `第${Number(zhShot[1]) + 1}${zhShot[2]}`
  }
  const enShot = /^(Shot|Scene)\s*(\d+)$/i.exec(code)
  if (enShot) {
    return `${enShot[1]} ${Number(enShot[2]) + 1}`
  }
  return `第${Math.max(1, nextIndex)}镜`
}

export interface ParsedTimeRange {
  readonly start: number
  readonly end: number
  readonly style: 'zh' | 'en' | 'bracket_zh' | 'bracket_en'
  readonly sep: string
}

export interface StoryboardInlineSegment {
  readonly kind: 'text' | 'timecode'
  readonly text: string
  /** For kind === 'timecode': clean display label without trailing colon or brackets */
  readonly label?: string
  /** For kind === 'timecode': 0-based sequential index among all timecodes */
  readonly tokenIndex?: number
  /** For kind === 'timecode': parsed start/end seconds if this token is a numeric time range */
  readonly range?: ParsedTimeRange | null
}

const GLOBAL_TIMECODE_TOKEN_RE =
  /(?:(?<![0-9.:])\d+(?:\.\d+)?\s*(?:s|秒)?\s*(?:到|至|-|–|—|~)\s*\d+(?:\.\d+)?\s*(?:s|秒)\s*[:：]|(?<![0-9.:])\d{1,2}:\d{2}\s*(?:到|至|-|–|—|~)\s*\d{1,2}:\d{2}\s*[:：]?|[\[【(（]\s*\d+(?:\.\d+)?\s*(?:s|秒)?\s*(?:到|至|-|–|—|~)\s*\d+(?:\.\d+)?\s*(?:s|秒)?\s*[\]】)）]\s*[:：]?|(?:第\s*\d+\s*[镜幕场]|(?:分镜|镜头|画面)\s*\d+|(?:Shot|Scene)\s*\d+)\s*[:：])/gi

export function parseTimeRangeToken(rawToken: string): ParsedTimeRange | null {
  const trimmed = rawToken.trim().replace(/[:：]\s*$/, '').trim()
  const bracketed = /^[\[【(（]([\s\S]*)[\]】)）]$/.exec(trimmed)
  const inner = (bracketed ? bracketed[1] : trimmed).trim()

  const zh = /^(\d+(?:\.\d+)?)\s*秒?\s*(到|至|-|–|—|~)\s*(\d+(?:\.\d+)?)\s*秒$/.exec(inner)
  if (zh) {
    const start = Number(zh[1])
    const end = Number(zh[3])
    if (Number.isFinite(start) && Number.isFinite(end)) {
      return {
        start,
        end,
        style: bracketed ? 'bracket_zh' : 'zh',
        sep: zh[2],
      }
    }
  }

  const en = /^(\d+(?:\.\d+)?)\s*s?\s*(-|–|—|~)\s*(\d+(?:\.\d+)?)\s*s?$/i.exec(inner)
  if (en && (bracketed || /s$/i.test(inner))) {
    const start = Number(en[1])
    const end = Number(en[3])
    if (Number.isFinite(start) && Number.isFinite(end)) {
      return {
        start,
        end,
        style: bracketed ? 'bracket_en' : 'en',
        sep: en[2],
      }
    }
  }

  const mmss = /^(\d{1,2}):(\d{2})\s*(到|至|-|–|—|~)\s*(\d{1,2}):(\d{2})$/.exec(inner)
  if (mmss) {
    const start = Number(mmss[1]) * 60 + Number(mmss[2])
    const end = Number(mmss[4]) * 60 + Number(mmss[5])
    if (Number.isFinite(start) && Number.isFinite(end)) {
      return {
        start,
        end,
        style: bracketed ? 'bracket_en' : 'en',
        sep: '-',
      }
    }
  }

  return null
}

export function formatTimeRangeToken(
  start: number,
  end: number,
  style: ParsedTimeRange['style'] = 'zh',
  sep = '到',
): string {
  const s = Math.max(0, Math.round(start * 10) / 10)
  const e = Math.max(s + 1, Math.round(end * 10) / 10)
  switch (style) {
    case 'bracket_zh':
      return `【${s}${sep}${e}秒】`
    case 'bracket_en':
      return `[${s}-${e}s]`
    case 'en':
      return `${s}-${e}s:`
    case 'zh':
    default:
      return `${s}${sep}${e}秒：`
  }
}

export function hasInlineTimecodes(raw?: string | null): boolean {
  const text = String(raw ?? '')
  if (!text.trim()) return false
  GLOBAL_TIMECODE_TOKEN_RE.lastIndex = 0
  return GLOBAL_TIMECODE_TOKEN_RE.test(text)
}

/**
 * Splits a prompt string into alternating plain-text and atomic inline timecode tokens
 * so editors can render timecodes as clickable hyperlink-like pills right inside the prose.
 */
export function tokenizeStoryboardSegments(raw?: string | null): StoryboardInlineSegment[] {
  const text = String(raw ?? '')
  if (!text) return []

  const segments: StoryboardInlineSegment[] = []
  GLOBAL_TIMECODE_TOKEN_RE.lastIndex = 0
  let lastEnd = 0
  let tokenIndex = 0
  let match: RegExpExecArray | null

  while ((match = GLOBAL_TIMECODE_TOKEN_RE.exec(text)) !== null) {
    const start = match.index
    const rawToken = match[0]
    if (start > lastEnd) {
      segments.push({ kind: 'text', text: text.slice(lastEnd, start) })
    }
    const label = rawToken
      .trim()
      .replace(/[:：]\s*$/, '')
      .replace(/^[\[【(（]\s*|\s*[\]】)）]$/g, '')
      .trim()
    segments.push({
      kind: 'timecode',
      text: rawToken,
      label,
      tokenIndex,
      range: parseTimeRangeToken(rawToken),
    })
    tokenIndex += 1
    lastEnd = start + rawToken.length
  }

  if (lastEnd < text.length) {
    segments.push({ kind: 'text', text: text.slice(lastEnd) })
  }

  return segments
}

/**
 * Updates a specific inline timecode token in-place, optionally cascading the
 * end-time shift to all subsequent numeric time-range tokens so the timeline stays seamless.
 */
export function updateInlineTimecode(
  raw: string,
  targetIndex: number,
  next:
    | { readonly mode: 'range'; readonly start: number; readonly end: number; readonly cascade?: boolean }
    | { readonly mode: 'label'; readonly label: string }
    | { readonly mode: 'remove' },
): string {
  const segments = tokenizeStoryboardSegments(raw)
  const targetSeg = segments.find((s) => s.kind === 'timecode' && s.tokenIndex === targetIndex)
  if (!targetSeg) return raw

  const delta =
    next.mode === 'range' && targetSeg.range
      ? Math.round((next.end - targetSeg.range.end) * 10) / 10
      : 0
  const cascade = next.mode === 'range' && Boolean(next.cascade) && delta !== 0

  const out: string[] = []
  for (const seg of segments) {
    if (seg.kind !== 'timecode') {
      out.push(seg.text)
      continue
    }
    const idx = seg.tokenIndex ?? -1
    if (idx === targetIndex) {
      if (next.mode === 'remove') {
        continue
      }
      if (next.mode === 'range') {
        const style = seg.range?.style ?? 'zh'
        const sep = seg.range?.sep ?? (style === 'zh' || style === 'bracket_zh' ? '到' : '-')
        out.push(formatTimeRangeToken(next.start, next.end, style, sep))
      } else {
        const clean = next.label.trim().replace(/[:：]\s*$/, '')
        if (!clean) continue
        const trailing = /[\u4e00-\u9fa5]/.test(clean) ? '：' : ': '
        out.push(`${clean}${trailing}`)
      }
      continue
    }

    if (cascade && idx > targetIndex && seg.range) {
      const shiftedStart = Math.max(0, Math.round((seg.range.start + delta) * 10) / 10)
      const duration = Math.max(1, Math.round((seg.range.end - seg.range.start) * 10) / 10)
      const shiftedEnd = Math.max(shiftedStart + 1, Math.round((shiftedStart + duration) * 10) / 10)
      out.push(formatTimeRangeToken(shiftedStart, shiftedEnd, seg.range.style, seg.range.sep))
      continue
    }

    out.push(seg.text)
  }

  return out.join('').replace(/[ \t]+\n/g, '\n')
}
