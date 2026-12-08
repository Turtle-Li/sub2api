import { describe, expect, it } from 'vitest'
import {
  capabilityBadgeClass,
  isBundleCapabilityDomain,
  normalizeKeyCapabilitiesPayload,
} from '../bundleCapabilities'

describe('bundleCapabilities utils', () => {
  it('returns empty array when restriction mode is off (inherit all)', () => {
    expect(
      normalizeKeyCapabilitiesPayload(['chat', 'image', 'video', 'tts'], ['chat'], false)
    ).toEqual([])
  })

  it('returns empty array when all declared capabilities are selected', () => {
    expect(
      normalizeKeyCapabilitiesPayload(
        ['chat', 'image', 'video', 'tts'],
        ['chat', 'image', 'video', 'tts'],
        true
      )
    ).toEqual([])
  })

  it('returns deduplicated valid strict subset when restricting capabilities', () => {
    expect(
      normalizeKeyCapabilitiesPayload(
        ['chat', 'image', 'video', 'tts'],
        ['chat', 'image', 'chat', 'unknown'],
        true
      )
    ).toEqual(['chat', 'image'])
  })

  it('falls back to empty inherit array if no valid capabilities remain', () => {
    expect(
      normalizeKeyCapabilitiesPayload(['chat', 'image'], ['bgm'], true)
    ).toEqual([])
  })

  it('validates known domains and returns badge classes safely', () => {
    expect(isBundleCapabilityDomain('video')).toBe(true)
    expect(isBundleCapabilityDomain('bgm')).toBe(true)
    expect(isBundleCapabilityDomain('other')).toBe(false)
    expect(capabilityBadgeClass('video')).toContain('amber')
    expect(capabilityBadgeClass('unknown')).toContain('gray')
  })
})
