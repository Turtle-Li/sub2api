import { describe, expect, it } from 'vitest'
import type { VideoModel } from '../api'
import { videoQuoteAmount, videoQuoteComparison, videoQuoteUnitRate, type VideoOfficialPrice } from '../quote'

const lowReference: VideoOfficialPrice = {
  amount: .3, currency: 'CNY', unit: 'second', source_name: '官方参考',
  source_url: 'https://example.test/pricing', verified_on: '2026-11-22',
}
const model: VideoModel = {
  id: 'kling-video-v3', label: '可灵 3.0', provider: 'kling', duration_mode: 'selectable',
  min_seconds: 5, max_seconds: 10, default_seconds: 5, sizes: ['832x480', '1280x720'],
  supports_frames: true, supports_seed: false, max_references: 0, currency: 'USD', quote_id: 'a'.repeat(64),
  quotes: { 5: 3, 6: 3.6 }, size_quotes: { '832x480': { 5: 1.2, 6: 1.44 }, '1280x720': { 5: 3 } },
  official_prices: { '832x480': lowReference, '1280x720': { ...lowReference, amount: .6 } },
}
const wanModel: VideoModel = {
  id: 'wan/wan3.0-video', label: '万相 3.0', provider: 'wan', duration_mode: 'selectable',
  min_seconds: 2, max_seconds: 30, default_seconds: 5, sizes: ['1280x720', '832x480', '1920x1080'],
  supports_frames: true, supports_seed: true, max_references: 0, currency: 'CNY', quote_id: 'b'.repeat(64),
  quotes: { 5: 3.35 },
  size_quotes: {
    '1280x720': { 5: 3.35 },
    '832x480': { 5: 1.65 },
    '1920x1080': { 5: 6.65 },
  },
  official_prices: {
    '1280x720': { ...lowReference, amount: .6, source_name: '百炼官网参考' },
    '832x480': { ...lowReference, amount: .3, source_name: '百炼官网参考' },
    '1920x1080': { ...lowReference, amount: 1.2, source_name: '百炼官网参考' },
  },
}

describe('video quotes for the exact request', () => {
  it('does not advertise a different duration when the selected Wan quote is missing', () => {
    expect(videoQuoteUnitRate(wanModel, '1280x720', 5)).toBe(.67)
    expect(videoQuoteUnitRate(wanModel, '1280x720', 6)).toBeNull()
    expect(videoQuoteUnitRate(wanModel, '', 6)).toBeNull()
    expect(videoQuoteUnitRate(wanModel, '1280x720')).toBe(.67)
  })

  it('never falls back to another size or unavailable duration', () => {
    expect(videoQuoteAmount(model, '832x480', 5)).toBe(1.2)
    expect(videoQuoteAmount(model, '832x480', 6)).toBe(1.44)
    expect(videoQuoteAmount(model, '1280x720', 6)).toBeNull()
    expect(videoQuoteAmount(model, '1920x1080', 5)).toBeNull()
    expect(videoQuoteAmount(model, '', 6)).toBe(3.6)
    expect(videoQuoteAmount({ ...model, quote_id: '' }, '832x480', 5)).toBeNull()
  })

  it('compares the same size and unit and does not claim savings at equal price for non-Wan models', () => {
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

  it('never returns official price comparison or infers quotes from reference data for Wan 3.0', () => {
    expect(videoQuoteAmount(wanModel, '1280x720', 5)).toBe(3.35)
    expect(videoQuoteAmount(wanModel, '832x480', 5)).toBe(1.65)
    expect(videoQuoteAmount(wanModel, '1920x1080', 5)).toBe(6.65)
    // Official reference prices remain intact on the model payload, but user comparison is suppressed across all tiers.
    expect(wanModel.official_prices?.['1280x720']?.amount).toBe(0.6)
    expect(videoQuoteComparison(wanModel, '1280x720', 5, 'text')).toBeNull()
    expect(videoQuoteComparison(wanModel, '832x480', 5, 'first_frame')).toBeNull()
    expect(videoQuoteComparison(wanModel, '1920x1080', 5, 'first_last_frame')).toBeNull()
    // Even if a tier is priced below official reference, Wan still suppresses second price / discount.
    const discountedWan: VideoModel = {
      ...wanModel,
      size_quotes: { ...wanModel.size_quotes, '832x480': { 5: 1.2 } },
    }
    expect(videoQuoteComparison(discountedWan, '832x480', 5, 'text')).toBeNull()
    // Missing quote must never fall back to official_prices.
    const unquotedWan: VideoModel = { ...wanModel, quotes: {}, size_quotes: {} }
    expect(videoQuoteAmount(unquotedWan, '1280x720', 5)).toBeNull()
    expect(videoQuoteComparison(unquotedWan, '1280x720', 5, 'text')).toBeNull()
  })
})
