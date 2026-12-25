import { DIGITAL_HUMAN_LEGACY_ALIASES } from '@/features/video-studio/digitalHumanPolicy'
import { describe, expect, it } from 'vitest'

import {
  appendDigitalHumanVideoPriceDefaults,
  createVideoModelPricesForm,
  serializeVideoModelPrices,
  videoModelPriceFamilyRows
} from '../groupsVideoModelPricing'

describe('Grok video model pricing form', () => {
  it('merges legacy prices without replacing canonical rates and orders digital human rows by capability', () => {
    const [alias] = DIGITAL_HUMAN_LEGACY_ALIASES.keys()
    const form = createVideoModelPricesForm({ echo: { '480p': 0.2 }, [alias]: { '480p': 0.1 } })
    appendDigitalHumanVideoPriceDefaults(form)
    expect(form.echo['480p']).toBe(0.2)
    expect(videoModelPriceFamilyRows(form).slice(2).map(r => r.key)).toEqual(['echo', 'pulse', 'aura', 'nova', 'aria'])
  })

  it('provides editable rows for both canonical Grok video families', () => {
    const form = createVideoModelPricesForm()

    expect(videoModelPriceFamilyRows(form).map(({ key }) => key)).toEqual([
      'grok-imagine-video',
      'grok-imagine-video-1.5'
    ])
    expect(form['grok-imagine-video']['480p']).toBeNull()
    expect(form['grok-imagine-video-1.5']['1080p']).toBeNull()
  })

  it('serializes only finite non-negative prices and preserves future families', () => {
    const form = createVideoModelPricesForm({
      'grok-imagine-video-2': { '1080p': 0.4 }
    })
    form['grok-imagine-video']['480p'] = 0.05
    form['grok-imagine-video']['720p'] = ''
    form['grok-imagine-video-1.5']['1080p'] = -1

    expect(serializeVideoModelPrices(form)).toEqual({
      'grok-imagine-video': { '480p': 0.05 },
      'grok-imagine-video-2': { '1080p': 0.4 }
    })
  })

  it('round-trips unknown model families so editing does not discard them', () => {
    const form = createVideoModelPricesForm({
      'grok-imagine-video-2': { '480p': 0.2 }
    })

    expect(videoModelPriceFamilyRows(form).map(({ key }) => key)).toContain(
      'grok-imagine-video-2'
    )
    expect(serializeVideoModelPrices(form)).toMatchObject({
      'grok-imagine-video-2': { '480p': 0.2 }
    })
  })

  it('appends and serializes digital human 5-tier default prices with readable labels', () => {
    const form = createVideoModelPricesForm()
    appendDigitalHumanVideoPriceDefaults(form)

    const rows = videoModelPriceFamilyRows(form)
    expect(rows.find((r) => r.key === 'pulse')?.label).toContain('Pulse')
    expect(serializeVideoModelPrices(form)).toEqual({
      'echo': { '480p': 0.12 },
      'pulse': { '480p': 0.18, '720p': 0.22, '1080p': 0.36 },
      'aura': { '480p': 0.24, '720p': 0.32, '1080p': 0.48 },
      'nova': { '480p': 0.24, '720p': 0.36, '1080p': 0.48 },
      'aria': { '1080p': 0.68 }
    })
  })
})
