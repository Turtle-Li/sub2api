import { describe, expect, it } from 'vitest'
import {
  extractStoryboardDocument,
  formatStoryboardPrompt,
  hasInlineTimecodes,
  parseStoryboardLines,
  serializeStoryboardDocument,
  suggestNextShotTimecode,
  tokenizeStoryboardSegments,
  updateInlineTimecode,
} from '../promptFormat'

describe('promptFormat', () => {
  it('automatically breaks inline Chinese time-coded storyboard shots onto separate lines', () => {
    const raw =
      '顶级日系剧场版热血二维怪兽动画大片。0到6秒：深海蔚蓝巨鲸咆哮。6到13秒：翡翠天空巨龙俯冲。13到20秒：三道光柱对撞引爆冲击波。'
    expect(formatStoryboardPrompt(raw)).toBe(
      [
        '顶级日系剧场版热血二维怪兽动画大片。',
        '0到6秒：深海蔚蓝巨鲸咆哮。',
        '6到13秒：翡翠天空巨龙俯冲。',
        '13到20秒：三道光柱对撞引爆冲击波。',
      ].join('\n'),
    )
  })

  it('parses intro + structured timecode shots for editorial rendering', () => {
    const raw = '古装权谋短剧。0-5s: 雪夜红墙。5-12s：撕封展信。[12-20秒] 投入火盆。'
    const lines = parseStoryboardLines(raw)
    expect(lines).toEqual([
      { text: '古装权谋短剧。' },
      { timecode: '0-5s', text: '雪夜红墙。' },
      { timecode: '5-12s', text: '撕封展信。' },
      { timecode: '12-20秒', text: '投入火盆。' },
    ])
  })

  it('leaves ordinary non-storyboard prompts unchanged', () => {
    const plain = '镜头缓慢推近，杯口的蒸汽向窗边飘，杯身的图案保持不变。'
    expect(formatStoryboardPrompt(plain)).toBe(plain)
    expect(parseStoryboardLines(plain)).toEqual([{ text: plain }])
  })

  it('extracts offsets, round-trips serialization, and suggests next shot timecode', () => {
    const text = '史诗动画。\n0到6秒：海面巨浪。\n6到13秒：天空巨龙。'
    const doc = extractStoryboardDocument(text)
    expect(doc.prefix).toBe('史诗动画。')
    expect(doc.shots).toHaveLength(2)
    expect(text.slice(doc.shots[0].startOffset, doc.shots[0].endOffset)).toBe('0到6秒：海面巨浪。')
    expect(text.slice(doc.shots[1].startOffset, doc.shots[1].endOffset)).toBe('6到13秒：天空巨龙。')
    expect(serializeStoryboardDocument(doc)).toBe(text)
    expect(suggestNextShotTimecode('6到13秒', 3)).toBe('13到20秒')
    expect(suggestNextShotTimecode('10-15s', 4)).toBe('15-20s')
    expect(suggestNextShotTimecode('第2镜', 3)).toBe('第3镜')
  })

  it('tokenizes inline timecodes and cascades following ranges when adjusted', () => {
    const text = '史诗动画。\n0到6秒：海面巨浪。\n6到13秒：天空巨龙。\n13到20秒：三道光柱对撞。'
    expect(hasInlineTimecodes(text)).toBe(true)
    const segs = tokenizeStoryboardSegments(text)
    const tokens = segs.filter((s) => s.kind === 'timecode')
    expect(tokens.map((t) => t.label)).toEqual(['0到6秒', '6到13秒', '13到20秒'])
    expect(tokens[0].range).toMatchObject({ start: 0, end: 6, style: 'zh' })

    // Extending shot 0 from 0-6s to 0-8s (+2s) shifts shots 1 and 2 seamlessly
    const cascaded = updateInlineTimecode(text, 0, { mode: 'range', start: 0, end: 8, cascade: true })
    expect(cascaded).toBe('史诗动画。\n0到8秒：海面巨浪。\n8到15秒：天空巨龙。\n15到22秒：三道光柱对撞。')

    // Removing shot 1's timecode keeps the prose intact
    const removed = updateInlineTimecode(text, 1, { mode: 'remove' })
    expect(removed).toBe('史诗动画。\n0到6秒：海面巨浪。\n天空巨龙。\n13到20秒：三道光柱对撞。')
  })
})
