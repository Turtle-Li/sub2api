import { describe, expect, it } from 'vitest'
import { buildAutoSubtitleCues, formatByteSize, formatTimelineMs } from '../exportApi'

describe('Canvas M3 auto-subtitle timeline generator', () => {
  it('splits narration by punctuation and aligns timestamps across crossfaded clips', () => {
    const cues = buildAutoSubtitleCues([
      {
        enabled: true,
        durationMs: 4000,
        narration: '暴雨夜巷，黑风衣侦探缓缓停下脚步。他低头望向发光的怀表。',
      },
      {
        enabled: true,
        durationMs: 3000,
        transition: 'fade',
        transitionMs: 400,
        narration: '远处的霓虹在雨幕中闪耀。',
      },
      {
        enabled: false,
        durationMs: 5000,
        narration: '禁用镜头不应出现在字幕中。',
      },
    ])

    expect(cues.length).toBeGreaterThanOrEqual(3)
    expect(cues.some(c => c.text.includes('禁用镜头'))).toBe(false)
    // First clip spans 0..4000ms, second clip starts at 4000 - 400 = 3600ms
    const lastCue = cues[cues.length - 1]!
    expect(lastCue.text).toBe('远处的霓虹在雨幕中闪耀。')
    expect(lastCue.start_ms).toBeGreaterThanOrEqual(3600)
    expect(lastCue.end_ms).toBeLessThanOrEqual(6600)
    // All cues strictly ordered and positive length
    for (const cue of cues) {
      expect(cue.end_ms).toBeGreaterThan(cue.start_ms)
    }
  })

  it('formats timeline timestamps and byte sizes cleanly', () => {
    expect(formatTimelineMs(0)).toBe('0:00.0')
    expect(formatTimelineMs(65400)).toBe('1:05.4')
    expect(formatByteSize(1536)).toBe('1.5 KB')
    expect(formatByteSize(5 * 1024 * 1024)).toBe('5.0 MB')
  })
})
