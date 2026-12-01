import { describe, expect, it } from 'vitest'
import type { VideoModel } from '../api'
import { videoQuoteAmount, videoQuoteComparison, type VideoOfficialPrice } from '../quote'

const lowReference: VideoOfficialPrice = {
  amount: .3, currency: 'CNY', unit: 'second', source_name: '官方参考',
  source_url: 'https://example.test/pricing', verified_on: '2026-11-22',
}
const model: VideoModel = {
  id: 'wan/wan3.0-video', label: '万相 3.0', provider: 'wan', duration_mode: 'selectable',
  min_seconds: 2, max_seconds: 30, default_seconds: 5, sizes: ['832x480', '1280x720'],
  supports_frames: true, supports_seed: true, max_references: 0, currency: 'USD', quote_id: 'a'.repeat(64),
  quotes: { 5: 3, 6: 3.6 }, size_quotes: { '832x480': { 5: 1.2, 6: 1.44 }, '1280x720': { 5: 3 } },
  official_prices: { '832x480': lowReference, '1280x720': { ...lowReference, amount: .6 } },
}

describe('video quotes for the exact request', () => {
  it('never falls back to another size or unavailable duration', () => {
    expect(videoQuoteAmount(model, '832x480', 5)).toBe(1.2)
    expect(videoQuoteAmount(model, '832x480', 6)).toBe(1.44)
    expect(videoQuoteAmount(model, '1280x720', 6)).toBeNull()
    expect(videoQuoteAmount(model, '1920x1080', 5)).toBeNull()
    expect(videoQuoteAmount(model, '', 6)).toBe(3.6)
    expect(videoQuoteAmount({ ...model, quote_id: '' }, '832x480', 5)).toBeNull()
  })

  it('compares the same size and unit and does not claim savings at equal price', () => {
    expect(videoQuoteComparison(model, '832x480', 5, 'first_last_frame')).toEqual({ reference: lowReference, unitAmount: .24, discount: '8 折' })
    expect(videoQuoteComparison(model, '1280x720', 5, 'text')).toMatchObject({ unitAmount: .6, discount: null })
    expect(videoQuoteComparison(model, '1280x720', 6, 'text')).toBeNull()
    expect(videoQuoteComparison(model, '', 5, 'text')).toBeNull()
  })

  it('respects the material restriction and does not infer per-second automatic pricing', () => {
    const firstFrameRef = { ...lowReference, comparison_material_modes: ['text', 'first_frame', 'first_last_frame'] } as const
    const restricted = { ...model, official_prices: { '832x480': firstFrameRef } }
    expect(videoQuoteComparison(restricted, '832x480', 5, 'references')).toBeNull()
    expect(videoQuoteComparison(restricted, '832x480', 5, 'first_frame')?.discount).toBe('8 折')
    const automatic = { ...restricted, duration_mode: 'automatic' } as const
    expect(videoQuoteComparison(automatic, '832x480', 5, 'text')).toBeNull()
    expect(videoQuoteComparison({ ...automatic, official_prices: { '832x480': { ...lowReference, amount: 1.5, unit: 'video' } } }, '832x480', 5, 'text'))
      .toMatchObject({ unitAmount: 1.2, discount: '8 折' })
  })
})
