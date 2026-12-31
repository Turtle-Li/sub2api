import { describe, expect, it } from 'vitest'
import { normalizeVideoModelLabel, supportsCombinedVideoMaterials, videoModelDisplayName, type VideoModel } from '../api'
import {
  analyzeVideoQuoteCurve,
  firstPricedSizeForModel,
  isBasePlusSecondVideoModel,
  isPerRequestVideoModel,
  pricedSecondsForSize,
  videoQuoteAmount,
  videoQuoteBaseAndStep,
  videoQuoteComparison,
  videoQuoteId,
  videoQuoteSampleMilestones,
  videoQuoteUnitRate,
  type VideoOfficialPrice,
} from '../quote'
import { hybridRampSwitchSeconds } from '@/features/model-catalog/vendors'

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

  it('quotes CC Seedance family linearly per second and keeps reference-video availability isolated without cross-fallback', () => {
    const ccModel: VideoModel = {
      id: 'seedance-2.5',
      label: 'Seedance 2.5',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'per_second',
      min_seconds: 5,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['832x480', '1280x720', '1920x1080'],
      supports_frames: true,
      supports_seed: false,
      max_references: 50,
      reference_kinds: ['image', 'audio', 'video'],
      currency: 'CNY',
      quote_id: 'c'.repeat(64),
      reference_video_quote_id: 'd'.repeat(64),
      quotes: { 5: 2.75, 15: 8.25, 30: 16.5 },
      size_quotes: {
        '1280x720': { 5: 2.75, 15: 8.25, 30: 16.5 },
        '832x480': { 5: 1.8, 30: 10.8 },
      },
      reference_video_size_quotes: {
        '1280x720': { 5: 2.75, 15: 8.25, 30: 16.5 },
      },
    }

    // No reference video -> uses size_quotes + quote_id, strictly increasing with duration
    expect(videoQuoteId(ccModel, false)).toBe('c'.repeat(64))
    expect(videoQuoteAmount(ccModel, '1280x720', 5, false)).toBe(2.75)
    expect(videoQuoteAmount(ccModel, '1280x720', 15, false)).toBe(8.25)
    expect(videoQuoteAmount(ccModel, '1280x720', 30, false)).toBe(16.5)
    expect(videoQuoteUnitRate(ccModel, '1280x720', 5, false)).toBe(0.55)
    expect(videoQuoteUnitRate(ccModel, '1280x720', 30, false)).toBe(0.55)

    // With reference video -> uses reference_video_size_quotes + reference_video_quote_id
    expect(videoQuoteId(ccModel, true)).toBe('d'.repeat(64))
    expect(videoQuoteAmount(ccModel, '1280x720', 5, true)).toBe(2.75)
    expect(videoQuoteAmount(ccModel, '1280x720', 30, true)).toBe(16.5)

    // Missing size in reference_video_size_quotes must NEVER fall back to size_quotes
    expect(videoQuoteAmount(ccModel, '832x480', 5, true)).toBeNull()
    expect(videoQuoteUnitRate(ccModel, '832x480', 5, true)).toBeNull()

    // Missing reference_video_quote_id must NEVER fall back to quote_id
    const missingRefId: VideoModel = { ...ccModel, reference_video_quote_id: '' }
    expect(videoQuoteId(missingRefId, true)).toBe('')
    expect(videoQuoteAmount(missingRefId, '1280x720', 5, true)).toBeNull()
    expect(videoQuoteAmount(missingRefId, '1280x720', 5, false)).toBe(2.75)

    // Portrait variant with reference video also increases linearly per second
    const portrait: VideoModel = {
      ...ccModel,
      id: 'seedance-2.5-portrait',
      label: 'Seedance 2.5（真人人脸免审）',
      sizes: ['832x480', '1280x720'],
      reference_video_size_quotes: {
        '1280x720': { 5: 3.25, 30: 19.5 },
      },
    }
    expect(videoQuoteAmount(portrait, '1280x720', 5, true)).toBe(3.25)
    expect(videoQuoteAmount(portrait, '1280x720', 30, true)).toBe(19.5)

    // Base+step Seedance 2.0 exposes exact base (min_seconds) and per-extra-second step
    const fast20: VideoModel = {
      ...ccModel,
      id: 'seedance-2.0-fast',
      label: 'Seedance 2.0 Fast',
      billing_strategy: 'base_plus_second',
      min_seconds: 4,
      max_seconds: 15,
      default_seconds: 5,
      sizes: ['1280x720'],
      quotes: { 4: 2.8, 5: 3.0, 10: 4.0, 15: 5.0 },
      size_quotes: {
        '1280x720': { 4: 2.8, 5: 3.0, 10: 4.0, 15: 5.0 },
      },
      reference_video_size_quotes: undefined,
    }
    expect(isBasePlusSecondVideoModel(fast20)).toBe(true)
    expect(videoQuoteBaseAndStep(fast20, '1280x720', false)).toEqual({
      minSeconds: 4,
      baseAmount: 2.8,
      stepAmount: 0.2,
    })
  })

  it('keeps Seedance modes exclusive even with missing or stale catalogue flags', () => {
    for (const id of ['seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash', 'seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini']) {
      for (const flag of [undefined, false, true]) {
        expect(supportsCombinedVideoMaterials({ id, provider: 'cc', supports_combined_frames_and_references: flag })).toBe(false)
      }
    }
  })

  it('quotes CC Kling 4.5 (480p/1080p only, no 720p) linearly and Kling 4.5 Ref as base_plus_second without combined materials', () => {
    const kling45: VideoModel = {
      id: 'kling-4.5',
      label: '可灵 4.5',
      provider: 'cc',
      duration_mode: 'selectable',
      billing_strategy: 'per_second',
      min_seconds: 4,
      max_seconds: 45,
      default_seconds: 5,
      sizes: ['832x480', '1920x1080'],
      supports_frames: true,
      supports_combined_frames_and_references: false,
      supports_seed: false,
      max_references: 0,
      currency: 'CNY',
      quote_id: 'e'.repeat(64),
      quotes: { 4: 1.16, 5: 1.45, 45: 13.05 },
      size_quotes: {
        '832x480': { 4: 1.16, 5: 1.45, 45: 13.05 },
        '1920x1080': { 4: 3.24, 5: 4.05, 45: 36.45 },
      },
    }
    const kling45Ref: VideoModel = {
      ...kling45,
      id: 'kling-4.5-ref',
      label: '可灵 4.5 多图参考',
      billing_strategy: 'base_plus_second',
      supports_frames: false,
      max_references: 6,
      max_reference_images: 6,
      reference_kinds: ['image'],
      quote_id: 'f'.repeat(64),
      quotes: { 4: 4.4, 5: 4.58, 15: 6.38, 45: 11.78 },
      size_quotes: {
        '832x480': { 4: 4.4, 5: 4.58, 15: 6.38, 45: 11.78 },
        '1920x1080': { 4: 6.9, 5: 7.2, 15: 10.2, 45: 19.2 },
      },
    }

    expect(supportsCombinedVideoMaterials(kling45)).toBe(false)
    expect(supportsCombinedVideoMaterials(kling45Ref)).toBe(false)
    expect(supportsCombinedVideoMaterials({ id: 'kling-4.5', provider: 'cc' })).toBe(false)

    // Auto size ('') resolves cleanly to the first available CC size (832x480) instead of failing on absent 1280x720
    expect(videoQuoteAmount(kling45, '', 5)).toBe(1.45)
    expect(videoQuoteUnitRate(kling45, '', 5)).toBe(0.29)
    expect(videoQuoteAmount(kling45, '1920x1080', 45)).toBe(36.45)
    expect(videoQuoteUnitRate(kling45, '1920x1080', 45)).toBe(0.81)
    expect(videoQuoteAmount(kling45, '1280x720', 5)).toBeNull()

    expect(isBasePlusSecondVideoModel(kling45Ref)).toBe(true)
    expect(videoQuoteAmount(kling45Ref, '', 4)).toBe(4.4)
    expect(videoQuoteAmount(kling45Ref, '1920x1080', 45)).toBe(19.2)
    expect(videoQuoteBaseAndStep(kling45Ref, '', false)).toEqual({
      minSeconds: 4,
      baseAmount: 4.4,
      stepAmount: 0.18,
    })
    expect(videoQuoteBaseAndStep(kling45Ref, '1920x1080', false)).toEqual({
      minSeconds: 4,
      baseAmount: 6.9,
      stepAmount: 0.3,
    })
  })

  it('quotes selectable 4-30s Muse Video 2 accurately for both per_request and per_second strategies', () => {
    const museBase: VideoModel = {
      id: 'muse-video',
      label: 'Muse',
      provider: 'muse',
      duration_mode: 'selectable',
      min_seconds: 4,
      max_seconds: 30,
      default_seconds: 6,
      sizes: ['16:9', '9:16', '1:1', '4:3', '3:4', '21:9'],
      supports_frames: false,
      supports_seed: false,
      max_references: 10,
      reference_kinds: ['image', 'video', 'audio', 'file'],
      currency: 'CNY',
      quote_id: 'm'.repeat(64),
      quotes: { 4: 0.8, 6: 0.8, 15: 0.8, 30: 0.8 },
      billing_strategy: 'per_request',
    }

    expect(isPerRequestVideoModel(museBase)).toBe(true)
    expect(videoQuoteAmount(museBase, '16:9', 30)).toBe(0.8)
    expect(videoQuoteUnitRate(museBase, '16:9', 4)).toBe(0.8)
    expect(videoQuoteUnitRate(museBase, '16:9', 30)).toBe(0.8)

    const musePerSecond: VideoModel = {
      ...museBase,
      billing_strategy: 'per_second',
      quotes: { 4: 0.4, 6: 0.6, 15: 1.5, 30: 3.0 },
    }
    expect(isPerRequestVideoModel(musePerSecond)).toBe(false)
    expect(videoQuoteAmount(musePerSecond, '21:9', 30)).toBe(3.0)
    expect(videoQuoteUnitRate(musePerSecond, '21:9', 30)).toBe(0.1)
  })

  it('picks a genuinely priced default size and fallback base second for CC models like seedance-2.6', () => {
    const sd26: VideoModel = {
      ...model,
      id: 'seedance-2.6',
      label: 'Seedance 2.6',
      provider: 'cc',
      billing_strategy: 'base_plus_second',
      min_seconds: 4,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['1280x720', '1920x1080'],
      quote_id: 's'.repeat(64),
      reference_video_quote_id: 'r'.repeat(64),
      quotes: { 5: 3.2, 6: 3.5 },
      // 1280x720 only priced for reference-video mode; standard mode priced at 1920x1080 starting at 5s
      size_quotes: {
        '1920x1080': { 5: 3.2, 6: 3.5, 10: 4.7 },
      },
      reference_video_size_quotes: {
        '1280x720': { 5: 2.5, 6: 2.8 },
      },
    }

    expect(firstPricedSizeForModel(sd26, false)).toBe('1920x1080')
    expect(firstPricedSizeForModel(sd26, true)).toBe('1280x720')
    expect(pricedSecondsForSize(sd26, '1920x1080', false)).toEqual([5, 6, 10])
    expect(videoQuoteBaseAndStep(sd26, '1920x1080', false)).toEqual({
      minSeconds: 5,
      baseAmount: 3.2,
      stepAmount: 0.3,
    })
  })

  it('analyzes base_plus_second and hybrid_ramp tiered curves with exact switch-over milestones', () => {
    // Seedance 2.6 Pro: base_plus_second 5s base 6.8 + 0.24/s
    const sd26Pro: VideoModel = {
      ...model,
      id: 'seedance-2.6',
      label: 'Seedance 2.6 Pro',
      provider: 'cc',
      billing_strategy: 'base_plus_second',
      min_seconds: 5,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['1280x720'],
      quote_id: 'p'.repeat(64),
      quotes: { 5: 6.8, 6: 7.04, 15: 9.2, 30: 12.8 },
      size_quotes: {
        '1280x720': { 5: 6.8, 6: 7.04, 10: 8.0, 15: 9.2, 30: 12.8 },
      },
    }
    expect(analyzeVideoQuoteCurve(sd26Pro, '1280x720', false)).toEqual({
      kind: 'base_plus_second',
      minSeconds: 5,
      maxSeconds: 30,
      baseAmount: 6.8,
      stepAmount: 0.24,
    })

    // Seedance 2.6 Flash 720p: hybrid_ramp min(0.29 * s, 5.3 + (s - 4) * 0.08) -> switches at 24s
    const flashQuotes: Record<number, number> = {}
    for (let s = 4; s <= 30; s++) {
      flashQuotes[s] = Number(Math.min(s * 0.29, 5.3 + (s - 4) * 0.08).toFixed(4))
    }
    const sd26Flash: VideoModel = {
      ...model,
      id: 'seedance-2.6-flash',
      label: 'Seedance 2.6 Flash',
      provider: 'cc',
      billing_strategy: 'per_second',
      min_seconds: 4,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['1280x720'],
      quote_id: 'h'.repeat(64),
      quotes: flashQuotes,
      size_quotes: { '1280x720': flashQuotes },
    }
    const curve = analyzeVideoQuoteCurve(sd26Flash, '1280x720', false)
    expect(curve).toEqual({
      kind: 'hybrid_ramp',
      minSeconds: 4,
      maxSeconds: 30,
      shortPerSecond: 0.29,
      switchAtSeconds: 24,
      switchAmount: 6.9,
      longStepAmount: 0.08,
    })
    const samples = videoQuoteSampleMilestones(sd26Flash, '1280x720', false)
    expect(samples).toContainEqual({ seconds: 24, amount: 6.9, isSwitch: true })
    expect(samples[0]).toEqual({ seconds: 4, amount: 1.16 })
    expect(samples[samples.length - 1]).toEqual({ seconds: 30, amount: 7.38 })

    // Model catalog helper resolves identical switch threshold
    expect(hybridRampSwitchSeconds({
      price_per_second: 0.29,
      base_seconds: 4,
      base_price: 5.3,
      step_price: 0.08,
    }, 4, 30)).toBe(24)
    expect(hybridRampSwitchSeconds({
      price_per_second: 0.98,
      base_seconds: 4,
      base_price: 7.2,
      step_price: 0.1,
    }, 4, 15)).toBe(8)
  })

  it('normalizes official Seedance family names while preserving custom labels', () => {
    expect(normalizeVideoModelLabel('seedance-2.6', 'Seedance 2.6')).toBe('Seedance 2.6 Pro')
    expect(normalizeVideoModelLabel('seedance-2.6-jm', 'Seedance 2.6 即梦版')).toBe('Seedance 2.6')
    expect(normalizeVideoModelLabel('seedance-2.5-flash-nv', 'Seedance 2.5 flash-nv')).toBe('Seedance 2.5 Flash Lite')
    expect(normalizeVideoModelLabel('seedance-2.5-portrait', 'Seedance 2.5（真人人脸免审）')).toBe('Seedance 2.5 Portrait（人像免审）')
    expect(normalizeVideoModelLabel('seedance-2.6', '团队专属电影版')).toBe('团队专属电影版')
    expect(videoModelDisplayName('seedance-2.6-jm', { 'seedance-2.6-jm': 'Seedance 2.6 即梦版' })).toBe('Seedance 2.6')
  })
})
