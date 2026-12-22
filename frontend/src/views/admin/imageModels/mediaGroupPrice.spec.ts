import { describe, expect, it } from 'vitest'
import type { ChannelModelPricing, PricingInterval } from '@/api/admin/channels'
import { readMediaGroupPrice, type MediaPriceTarget } from './mediaGroupPrice'

const timestamp = '2026-11-23T11:23:42.123456Z'
const h3: MediaPriceTarget = { kind: 'video', id: 'minimax/h3', groupId: 46, storage: 'model_pricing', tiers: ['720p'] }
const wan = { ...h3, id: 'wan/wan3.0-video', storage: 'video_model_prices', tiers: ['480p', '720p', '1080p'] } as const
const image = { ...h3, kind: 'image', id: 'wan2.7-image', tiers: ['1K', '2K', '4K'] } as const
const card: ChannelModelPricing = {
  platform: 'openai', models: [h3.id, 'minimax/h3-fast'], billing_mode: 'video', currency: 'USD',
  input_price: null, output_price: null, cache_read_price: null, cache_write_price: null,
  image_input_price: null, image_output_price: null, per_request_price: .25, intervals: [], time_pricing: null,
}
const group = { id: 46, platform: 'openai', updated_at: timestamp, model_pricing: [card] } as const satisfies {
  id: number; platform: 'openai'; updated_at: string; model_pricing: ChannelModelPricing[]
}
const interval: PricingInterval = {
  min_tokens: 0, max_tokens: null, tier_label: '2K', sort_order: 3, per_request_price: .45,
  input_price: null, output_price: null, cache_write_price: null, cache_read_price: null,
  input_multiplier: null, output_multiplier: null, cache_write_multiplier: null, cache_read_multiplier: null,
}

function editable(config: ReturnType<typeof readMediaGroupPrice>) {
  if (!config.editable) throw new Error(config.reason)
  return config
}

describe('media group price changes', () => {
  it.each(['per_second', 'base_plus_second'] as const)('writes registry CC %s intervals in CNY', billing_strategy => {
    const target = { ...h3, id: 'seedance-2.6', provider: 'cc', billing_strategy, price_tiers: ['480p', '720p', '1080p'] }
    const config = editable(readMediaGroupPrice(group, target))
    const names = billing_strategy === 'per_second' ? target.price_tiers : target.price_tiers.flatMap(r => [`${r}:base`, `${r}:step`])
    expect(Object.keys(config.values)).toEqual(names)
    const created = config.buildUpdate(Object.fromEntries(names.map(name => [name, 1])))?.model_pricing?.[1]
    expect(created).toMatchObject({ currency: 'CNY', billing_mode: 'video', per_request_price: null })
    expect(created?.intervals?.map(i => i.tier_label)).toEqual(names)
  })

  it('splits exactly H3 from the shared card, preserving Fast, other entries, and original timestamp', () => {
    const other = { ...card, models: ['unrelated'], per_request_price: .2 }
    const shared = { ...card, flex_multiplier: .5 }
    const current = { ...group, model_pricing: [other, shared] }
    const config = editable(readMediaGroupPrice(current, h3))

    expect(config.values).toEqual({ '720p': .25 })
    expect(config.buildUpdate({ '720p': .2 })).toEqual({
      expected_updated_at: timestamp,
      model_pricing: [other, { ...shared, models: ['minimax/h3-fast'] }, { ...shared, models: [h3.id], per_request_price: .2 }],
    })
    expect(current.model_pricing[1]?.models).toEqual([h3.id, 'minimax/h3-fast'])
  })

  it('updates only the exact Wan tier and retains existing sibling values', () => {
    const video_model_prices = { [wan.id]: { '480p': .3, '720p': .6, '1080p': 1.2 }, 'unrelated': { '720p': 2 } }
    const config = editable(readMediaGroupPrice({ ...group, video_model_prices }, wan))

    expect(config.values).toEqual(video_model_prices[wan.id])
    expect(config.buildUpdate({ '480p': .24 })).toEqual({
      expected_updated_at: timestamp,
      video_model_prices: { ...video_model_prices, [wan.id]: { ...video_model_prices[wan.id], '480p': .24 } },
    })
    expect(config.buildUpdate({ '480p': .3 })).toBeNull()
    expect(config.buildUpdate({ '4K': 1 })).toBeNull()
    expect(config.buildUpdate({ '480p': Infinity, '720p': .55 })).toBeNull()
  })

  it('keeps the image base price and overrides only the supplied resolutions', () => {
    const imageCard = { ...card, models: [image.id], billing_mode: 'per_request', currency: 'CNY', per_request_price: .25, intervals: [interval] } as const satisfies ChannelModelPricing
    const config = editable(readMediaGroupPrice({ ...group, model_pricing: [imageCard] }, image))
    expect(config.values).toEqual({ '1K': .25, '2K': .45, '4K': .25 })
    const update = config.buildUpdate({ '2K': .4, '4K': .7 })
    expect(update?.model_pricing?.[0]).toEqual({ ...imageCard, intervals: [
      { ...interval, per_request_price: .4 }, expect.objectContaining({ tier_label: '4K', per_request_price: .7 }),
    ] })
  })

  it('does not invent a write for no group, legacy billing mismatch, duplicate tiers, or overlapping wildcard', () => {
    expect(readMediaGroupPrice(group, { ...h3, groupId: 0 }).editable).toBe(false)
    expect(readMediaGroupPrice({ ...group, model_pricing: [{ ...card, billing_mode: 'token' }] }, h3).editable).toBe(false)
    expect(readMediaGroupPrice({ ...group, model_pricing: [{ ...card, models: ['minimax/*'] }] }, h3).editable).toBe(false)
    expect(readMediaGroupPrice({ ...group, model_pricing: [{ ...card, intervals: [interval, interval].map(i => ({ ...i, tier_label: '720p' })) }] }, h3).editable).toBe(false)
  })

  it('defaults new CC Seedance family cards to CNY, reads legacy per-second intervals, and normalizes edits to clean resolution tiers', () => {
    const ccTarget: MediaPriceTarget = {
      kind: 'video',
      id: 'seedance-2.5',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p', '720p', '1080p'],
    }
    const emptyGroup = { id: 50, platform: 'openai', updated_at: timestamp, model_pricing: [] }
    const fresh = editable(readMediaGroupPrice(emptyGroup, ccTarget))
    expect(fresh.currency).toBe('CNY')
    expect(fresh.values).toEqual({ '480p': null, '720p': null, '1080p': null })

    const update = fresh.buildUpdate({ '480p': 0.36, '720p': 0.55 })
    expect(update).toEqual({
      expected_updated_at: timestamp,
      model_pricing: [
        expect.objectContaining({
          models: ['seedance-2.5'],
          billing_mode: 'video',
          currency: 'CNY',
          per_request_price: null,
          intervals: [
            expect.objectContaining({ tier_label: '480p', per_request_price: 0.36 }),
            expect.objectContaining({ tier_label: '720p', per_request_price: 0.55 }),
          ],
        }),
      ],
    })

    // Non-CNY CC video card must be blocked so admin edits cannot be ignored by backend CNY pricing gate
    const usdCard: ChannelModelPricing = {
      ...card,
      models: ['seedance-2.0-fast'],
      billing_mode: 'video',
      currency: 'USD',
    }
    expect(readMediaGroupPrice({ ...emptyGroup, model_pricing: [usdCard] }, { ...ccTarget, id: 'seedance-2.0-fast', tiers: ['720p'] }).editable).toBe(false)

    // Legacy per-second intervals are read cleanly while legacy request caps are ignored and retired upon save.
    const legacyCard: ChannelModelPricing = {
      ...card,
      models: ['seedance-2.5'],
      billing_mode: 'video',
      currency: 'CNY',
      per_request_price: 9.9,
      intervals: [
        { ...interval, tier_label: '720p:nv:second', per_request_price: 0.5 },
        { ...interval, tier_label: '720p:all:request', per_request_price: 4.2 },
        { ...interval, tier_label: '480p:all:request', per_request_price: 4.4 },
      ],
    }
    const existing = editable(readMediaGroupPrice({ ...emptyGroup, model_pricing: [legacyCard] }, ccTarget))
    expect(existing.values).toEqual({ '480p': null, '720p': 0.5, '1080p': null })

    const migrated = existing.buildUpdate({ '720p': 0.58 })
    expect(migrated?.model_pricing?.[0]).toEqual(expect.objectContaining({
      per_request_price: null,
      intervals: [
        expect.objectContaining({ tier_label: '480p:all:request', per_request_price: 4.4 }),
        expect.objectContaining({ tier_label: '720p', per_request_price: 0.58 }),
      ],
    }))

    // Fresh base+step Seedance 2.0 tiers default to base+step; existing per-second cards on base_plus_second models stay editable without dropping the live key (P2-03).
    const baseStepTarget: MediaPriceTarget = {
      id: 'seedance-2.0-fast',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['720p:base', '720p:step'],
    }
    const freshBaseStep = editable(readMediaGroupPrice(emptyGroup, baseStepTarget))
    expect(freshBaseStep.values).toEqual({ '720p:base': null, '720p:step': null })
    const savedBaseStep = freshBaseStep.buildUpdate({ '720p:base': 2.8, '720p:step': 0.2 })
    expect(savedBaseStep?.model_pricing?.[0]).toEqual(expect.objectContaining({
      per_request_price: null,
      intervals: [
        expect.objectContaining({ tier_label: '720p:base', per_request_price: 2.8 }),
        expect.objectContaining({ tier_label: '720p:step', per_request_price: 0.2 }),
      ],
    }))
    const perSecOnBaseStepModel: ChannelModelPricing = {
      ...card,
      models: ['seedance-2.0-fast'],
      billing_mode: 'video',
      currency: 'CNY',
      intervals: [
        { ...interval, tier_label: '720p', per_request_price: 0.52 },
      ],
    }
    const reverseCfg = editable(readMediaGroupPrice({ ...emptyGroup, model_pricing: [perSecOnBaseStepModel] }, baseStepTarget))
    expect(reverseCfg.values).toEqual({ '720p': 0.52 })
    expect(reverseCfg.buildUpdate({ '720p': 0.58 })?.model_pricing?.[0]?.intervals).toEqual([
      expect.objectContaining({ tier_label: '720p', per_request_price: 0.58 }),
    ])

    // Single-tier legacy scalar per_request_price and :nv:second cards on base_plus_second models (P2-02)
    const legacyScalarCard: ChannelModelPricing = {
      ...card,
      models: ['seedance-2.0-fast'],
      billing_mode: 'video',
      currency: 'CNY',
      per_request_price: 0.45,
      intervals: [],
    }
    const legacyScalarCfg = editable(readMediaGroupPrice({ ...emptyGroup, model_pricing: [legacyScalarCard] }, baseStepTarget))
    expect(legacyScalarCfg.values).toEqual({ '720p': 0.45 })
    expect(legacyScalarCfg.buildUpdate({ '720p': 0.52 })?.model_pricing?.[0]).toEqual(expect.objectContaining({
      per_request_price: null,
      intervals: [expect.objectContaining({ tier_label: '720p', per_request_price: 0.52 })],
    }))

    const legacyNvSecondCard: ChannelModelPricing = {
      ...card,
      models: ['seedance-2.0-fast'],
      billing_mode: 'video',
      currency: 'CNY',
      per_request_price: null,
      intervals: [{ ...interval, tier_label: '720p:nv:second', per_request_price: 0.45 }],
    }
    const legacyNvCfg = editable(readMediaGroupPrice({ ...emptyGroup, model_pricing: [legacyNvSecondCard] }, baseStepTarget))
    expect(legacyNvCfg.values).toEqual({ '720p': 0.45 })
    expect(legacyNvCfg.buildUpdate({ '720p': 0.5 })?.model_pricing?.[0]).toEqual(expect.objectContaining({
      per_request_price: null,
      intervals: [expect.objectContaining({ tier_label: '720p', per_request_price: 0.5 })],
    }))

    // Kling 4.5 and Kling 4.5 Ref default to CNY, block USD cards, and persist 480p/1080p tiers cleanly
    const kling45Target: MediaPriceTarget = {
      id: 'kling-4.5',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p', '1080p'],
    }
    const kling45Fresh = editable(readMediaGroupPrice(emptyGroup, kling45Target))
    expect(kling45Fresh.currency).toBe('CNY')
    expect(kling45Fresh.buildUpdate({ '480p': 0.29, '1080p': 0.81 })?.model_pricing?.[0]).toEqual(expect.objectContaining({
      models: ['kling-4.5'],
      currency: 'CNY',
      intervals: [
        expect.objectContaining({ tier_label: '480p', per_request_price: 0.29 }),
        expect.objectContaining({ tier_label: '1080p', per_request_price: 0.81 }),
      ],
    }))

    const kling45RefTarget: MediaPriceTarget = {
      id: 'kling-4.5-ref',
      kind: 'video',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p:base', '480p:step', '1080p:base', '1080p:step'],
    }
    const kling45RefFresh = editable(readMediaGroupPrice(emptyGroup, kling45RefTarget))
    expect(kling45RefFresh.currency).toBe('CNY')
    expect(kling45RefFresh.buildUpdate({ '480p:base': 4.4, '480p:step': 0.18, '1080p:base': 6.9, '1080p:step': 0.3 })?.model_pricing?.[0]).toEqual(expect.objectContaining({
      models: ['kling-4.5-ref'],
      currency: 'CNY',
      intervals: [
        expect.objectContaining({ tier_label: '480p:base', per_request_price: 4.4 }),
        expect.objectContaining({ tier_label: '480p:step', per_request_price: 0.18 }),
        expect.objectContaining({ tier_label: '1080p:base', per_request_price: 6.9 }),
        expect.objectContaining({ tier_label: '1080p:step', per_request_price: 0.3 }),
      ],
    }))
    expect(readMediaGroupPrice({ ...emptyGroup, model_pricing: [{ ...card, models: ['kling-4.5'], currency: 'USD' }] }, kling45Target).editable).toBe(false)
    expect(readMediaGroupPrice({ ...emptyGroup, model_pricing: [{ ...card, models: ['kling-4.5-ref'], currency: 'USD' }] }, kling45RefTarget).editable).toBe(false)
  })

  it('switches muse-video cleanly between per_second (video/USD) and per_request (per_request/CNY)', () => {
    const museTarget: MediaPriceTarget = {
      kind: 'video',
      id: 'muse-video',
      groupId: 27,
      storage: 'model_pricing',
      tiers: ['720p'],
    }
    const perSecondCard: ChannelModelPricing = {
      ...card,
      models: ['muse-video'],
      billing_mode: 'video',
      currency: 'USD',
      per_request_price: 0.1,
      intervals: [],
    }
    const museGroup = { id: 27, platform: 'openai', updated_at: timestamp, model_pricing: [perSecondCard] }
    const fromSeconds = editable(readMediaGroupPrice(museGroup, museTarget))
    expect(fromSeconds.billingMode).toBe('per_second')
    expect(fromSeconds.values).toEqual({ '720p': 0.1 })

    const toPerRequest = fromSeconds.buildUpdate({ '720p': 0.8 }, { billingMode: 'per_request' })
    expect(toPerRequest).toEqual({
      expected_updated_at: timestamp,
      model_pricing: [
        expect.objectContaining({
          models: ['muse-video'],
          billing_mode: 'per_request',
          currency: 'CNY',
          per_request_price: 0.8,
          intervals: [],
        }),
      ],
    })

    const perRequestGroup = {
      ...museGroup,
      model_pricing: toPerRequest!.model_pricing!,
    }
    const fromRequest = editable(readMediaGroupPrice(perRequestGroup, museTarget))
    expect(fromRequest.billingMode).toBe('per_request')
    expect(fromRequest.currency).toBe('CNY')
    expect(fromRequest.values).toEqual({ '720p': 0.8 })

    const backToSeconds = fromRequest.buildUpdate({ '720p': 0.12 }, { billingMode: 'per_second' })
    expect(backToSeconds).toEqual({
      expected_updated_at: timestamp,
      model_pricing: [
        expect.objectContaining({
          models: ['muse-video'],
          billing_mode: 'video',
          currency: 'USD',
          per_request_price: 0.12,
          intervals: [],
        }),
      ],
    })
  })

  it('preserves hybrid ramp (per_sec + base + step) and single-tier degraded ramp keys on CC video cards', () => {
    const emptyGroup = { id: 50, platform: 'openai', updated_at: timestamp, model_pricing: [] as ChannelModelPricing[] }
    const hybridCard: ChannelModelPricing = {
      ...card,
      models: ['kling-4.5'],
      billing_mode: 'video',
      currency: 'CNY',
      per_request_price: null,
      intervals: [
        { ...interval, tier_label: '480p:base', per_request_price: 5.3 },
        { ...interval, tier_label: '480p:step', per_request_price: 0.06 },
        { ...interval, tier_label: '1080p', per_request_price: 0.81 },
        { ...interval, tier_label: '1080p:base', per_request_price: 8.3 },
        { ...interval, tier_label: '1080p:step', per_request_price: 0.09 },
      ],
    }
    const target: MediaPriceTarget = {
      kind: 'video',
      id: 'kling-4.5',
      groupId: 50,
      storage: 'model_pricing',
      tiers: ['480p', '1080p'],
      pricing_mode: 'per_second',
    }
    const cfg = editable(readMediaGroupPrice({ ...emptyGroup, model_pricing: [hybridCard] }, target))
    expect(cfg.values).toEqual({
      '480p:base': 5.3,
      '480p:step': 0.06,
      '1080p': 0.81,
      '1080p:base': 8.3,
      '1080p:step': 0.09,
    })
    const updated = cfg.buildUpdate({ '1080p:step': 0.1 })
    expect(updated?.model_pricing?.[0]?.intervals.map(i => [i.tier_label, i.per_request_price])).toEqual([
      ['480p:base', 5.3],
      ['480p:step', 0.06],
      ['1080p', 0.81],
      ['1080p:base', 8.3],
      ['1080p:step', 0.1],
    ])
  })
})
