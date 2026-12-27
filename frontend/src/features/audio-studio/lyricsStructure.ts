export type LyricSectionType =
  | 'intro'
  | 'verse'
  | 'pre_chorus'
  | 'chorus'
  | 'bridge'
  | 'instrumental'
  | 'outro'

export interface LyricSectionMeta {
  readonly type: LyricSectionType
  readonly label: string
  readonly sunoTag: string
  readonly hint: string
  readonly placeholder: string
  readonly instrumentalOnly?: boolean
}

export interface LyricSectionBlock {
  readonly id: string
  type: LyricSectionType
  content: string
}

export const LYRIC_SECTION_LIST: readonly LyricSectionMeta[] = [
  {
    type: 'verse',
    label: '主歌',
    sunoTag: 'Verse',
    hint: '铺垫故事与画面',
    placeholder: '写下你的主歌故事与情绪铺垫…',
  },
  {
    type: 'pre_chorus',
    label: '导歌',
    sunoTag: 'Pre-Chorus',
    hint: '情绪递进过渡',
    placeholder: '情绪逐步推升，引出接下来的副歌…',
  },
  {
    type: 'chorus',
    label: '副歌',
    sunoTag: 'Chorus',
    hint: '最抓耳的核心高潮',
    placeholder: '写下最想被唱出、记忆点最强的高潮段落…',
  },
  {
    type: 'bridge',
    label: '桥段',
    sunoTag: 'Bridge',
    hint: '转折与情感升华',
    placeholder: '写一段旋律或情绪的转折，让整首歌更有层次…',
  },
  {
    type: 'intro',
    label: '前奏',
    sunoTag: 'Intro',
    hint: '开场器乐氛围',
    placeholder: '选填：可留空，或描述开场乐器氛围（如轻柔钢琴独奏）',
    instrumentalOnly: true,
  },
  {
    type: 'instrumental',
    label: '间奏',
    sunoTag: 'Instrumental',
    hint: '纯乐器过渡',
    placeholder: '选填：可留空，或描述间奏器乐（如木吉他扫弦过渡）',
    instrumentalOnly: true,
  },
  {
    type: 'outro',
    label: '尾声',
    sunoTag: 'Outro',
    hint: '余韵收尾',
    placeholder: '写下收束全曲的尾声歌词，或留白渐弱…',
  },
] as const

export const LYRIC_SECTION_META: Readonly<Record<LyricSectionType, LyricSectionMeta>> = Object.freeze(
  LYRIC_SECTION_LIST.reduce(
    (acc, item) => {
      acc[item.type] = item
      return acc
    },
    {} as Record<LyricSectionType, LyricSectionMeta>,
  ),
)

let nextBlockSeq = 1
export function createLyricBlock(type: LyricSectionType, content = ''): LyricSectionBlock {
  return {
    id: `lb_${nextBlockSeq++}`,
    type,
    content,
  }
}

export function createDefaultLyricBlocks(): LyricSectionBlock[] {
  return [createLyricBlock('verse', ''), createLyricBlock('chorus', '')]
}

export const SAMPLE_SONG_BLOCKS: readonly { readonly type: LyricSectionType; readonly content: string }[] = [
  {
    type: 'verse',
    content: [
      '晚风轻轻拂过城市的霓虹',
      '地铁驶过灯火闪烁的夜空',
      '把白天的喧嚣折进衣袋里',
      '抬头看见一颗微亮的星',
    ].join('\n'),
  },
  {
    type: 'chorus',
    content: [
      '就让晚风带着我们往前走',
      '在所有未完的梦里停留',
      '就算世界偶尔会下雨会沉默',
      '你眼里的光总能照亮我',
    ].join('\n'),
  },
  {
    type: 'outro',
    content: '慢慢走，夜色很温柔',
  },
]

const TAG_LINE_RE = /^\s*(?:\[([^\]]+)\]|【([^】]+)】)\s*$/

interface ParsedTagInfo {
  readonly type: LyricSectionType
  readonly suffix: string
}

const TAG_ALIAS_MAP: ReadonlyArray<{ readonly pattern: RegExp; readonly type: LyricSectionType }> = [
  { pattern: /^(?:pre[\s-]*chorus|导歌|预副歌|副歌前奏|过渡段)(?:\s*(.+))?$/i, type: 'pre_chorus' },
  { pattern: /^(?:verse|主歌)(?:\s*(.+))?$/i, type: 'verse' },
  { pattern: /^(?:chorus|hook|副歌|高潮)(?:\s*(.+))?$/i, type: 'chorus' },
  { pattern: /^(?:bridge|桥段|过渡)(?:\s*(.+))?$/i, type: 'bridge' },
  { pattern: /^(?:intro|前奏|引子)(?:\s*(.+))?$/i, type: 'intro' },
  { pattern: /^(?:instrumental|interlude|solo|间奏|器乐|独奏)(?:\s*(.+))?$/i, type: 'instrumental' },
  { pattern: /^(?:outro|ending|尾声|尾奏|结尾)(?:\s*(.+))?$/i, type: 'outro' },
]

function matchSectionTag(rawInner: string): ParsedTagInfo | null {
  const cleaned = rawInner.trim()
  if (!cleaned) return null
  for (const rule of TAG_ALIAS_MAP) {
    const m = cleaned.match(rule.pattern)
    if (m) {
      return {
        type: rule.type,
        suffix: (m[1] || '').trim(),
      }
    }
  }
  return null
}

/**
 * Serializes visual Chinese lyric blocks into readable Chinese-tagged full text
 * (e.g. `[主歌]\n...\n\n[副歌]\n...`). Empty vocal blocks are omitted unless
 * instrumental markers sit alongside real lyrics.
 */
export function serializeBlocksToChineseText(blocks: readonly LyricSectionBlock[]): string {
  const hasRealContent = blocks.some(b => b.content.trim().length > 0)
  if (!hasRealContent) return ''

  const parts: string[] = []
  for (const block of blocks) {
    const meta = LYRIC_SECTION_META[block.type]
    const body = block.content.trim()
    if (!body && !meta.instrumentalOnly) continue
    parts.push(body ? `[${meta.label}]\n${body}` : `[${meta.label}]`)
  }
  return parts.join('\n\n')
}

/**
 * Parses full-text lyrics (supporting Chinese `[主歌]`/`【副歌】` or English `[Verse]`/`[Chorus]` tags,
 * or untagged free-form text) back into structured visual lyric blocks.
 */
export function parseTextToLyricBlocks(raw: string): LyricSectionBlock[] {
  const trimmed = raw.trim()
  if (!trimmed) return createDefaultLyricBlocks()

  const lines = raw.replace(/\r\n/g, '\n').split('\n')
  const blocks: LyricSectionBlock[] = []
  let currentType: LyricSectionType | null = null
  let currentLines: string[] = []

  const flush = () => {
    if (currentType === null) {
      const text = currentLines.join('\n').trim()
      if (text) {
        blocks.push(createLyricBlock('verse', text))
      }
      currentLines = []
      return
    }
    const text = currentLines.join('\n').trim()
    blocks.push(createLyricBlock(currentType, text))
    currentLines = []
  }

  for (const line of lines) {
    const match = line.match(TAG_LINE_RE)
    if (match) {
      const inner = (match[1] ?? match[2] ?? '').trim()
      const parsed = matchSectionTag(inner)
      if (parsed) {
        if (currentType !== null || currentLines.some(l => l.trim().length > 0)) {
          flush()
        }
        currentType = parsed.type
        currentLines = []
        continue
      }
    }
    currentLines.push(line)
  }
  flush()

  return blocks.length > 0 ? blocks : createDefaultLyricBlocks()
}

/**
 * Converts Chinese structure tags (`[主歌]`, `【副歌】`, `[桥段]`, `[尾声]`, etc.) into
 * standard Suno English metatags (`[Verse]`, `[Chorus]`, `[Bridge]`, `[Outro]`) right before
 * sending lyrics to the backend/Suno API, while leaving sung lines and custom tags untouched.
 */
export function normalizeLyricsForSuno(raw: string): string {
  const normalized = raw.replace(/\r\n/g, '\n').trim()
  if (!normalized) return ''
  return normalized
    .split('\n')
    .map(line => {
      const match = line.match(TAG_LINE_RE)
      if (!match) return line
      const inner = (match[1] ?? match[2] ?? '').trim()
      const parsed = matchSectionTag(inner)
      if (!parsed) return line
      const sunoTag = LYRIC_SECTION_META[parsed.type].sunoTag
      return parsed.suffix && /^[0-9a-zA-Z-]+$/.test(parsed.suffix)
        ? `[${sunoTag} ${parsed.suffix}]`
        : `[${sunoTag}]`
    })
    .join('\n')
}

/**
 * Formats stored Suno lyrics (which may contain `[Verse]`, `[Chorus]`, etc.) into
 * Chinese-friendly display headers (`【主歌】`, `【副歌】`) for track previews.
 */
export function formatLyricsForDisplay(raw: string): string {
  if (!raw) return ''
  return raw
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map(line => {
      const match = line.match(TAG_LINE_RE)
      if (!match) return line
      const inner = (match[1] ?? match[2] ?? '').trim()
      const parsed = matchSectionTag(inner)
      if (!parsed) return line
      const zhLabel = LYRIC_SECTION_META[parsed.type].label
      return parsed.suffix ? `【${zhLabel} ${parsed.suffix}】` : `【${zhLabel}】`
    })
    .join('\n')
}
