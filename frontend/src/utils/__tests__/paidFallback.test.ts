import { describe, expect, it } from 'vitest'
import { isPaidFallback, supportsPaidFallbackPlatform } from '../paidFallback'

describe('paid fallback quarantine', () => {
  it.each([null, undefined, {}, { paid_fallback: false }])('leaves missing and false markers ordinary', extra => {
    expect(isPaidFallback(extra)).toBe(false)
  })
  it.each([true, null, 'false', 0, [], {}])('quarantines every other present value', value => {
    expect(isPaidFallback({ paid_fallback: value })).toBe(true)
  })
})

describe('paid fallback supported platforms', () => {
  it.each(['openai', 'deepseek', 'anthropic', 'ANTHROPIC'])('supports %s', platform => {
    expect(supportsPaidFallbackPlatform(platform)).toBe(true)
  })
  it.each([null, undefined, '', 'gemini', 'antigravity'])('rejects %s', platform => {
    expect(supportsPaidFallbackPlatform(platform)).toBe(false)
  })
})
