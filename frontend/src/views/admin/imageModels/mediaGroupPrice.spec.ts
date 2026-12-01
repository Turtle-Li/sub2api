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
})
