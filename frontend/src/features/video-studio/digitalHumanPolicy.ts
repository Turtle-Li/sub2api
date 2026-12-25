// False capability flags may be omitted by older catalogue serializers.
interface DigitalHumanCapabilities {
  id: string
  supports_plate_video?: boolean
  supports_portrait_image?: boolean
  long_clip_threshold_seconds?: number
  long_clip_surcharge_multiplier?: number
  max_seconds?: number
}

export function isNativePortraitModel(id: string): boolean {
  return id === 'dh-nova' || id === 'dh-aria'
}

export function acceptsDigitalHumanSubject(model: DigitalHumanCapabilities, kind: 'video' | 'image'): boolean {
  return kind === 'video'
    ? model.supports_plate_video ?? !isNativePortraitModel(model.id)
    : model.supports_portrait_image ?? model.id !== 'dh-latentsync-lite'
}

export function digitalHumanPricing(model: DigitalHumanCapabilities) {
  const native = isNativePortraitModel(model.id)
  const threshold = model.long_clip_threshold_seconds || (native ? 180 : 60)
  const value = model.long_clip_surcharge_multiplier
  const multiplier = typeof value === 'number' && Number.isFinite(value) && value >= 1 ? value : native ? 1 : 1.25
  return { threshold, multiplier, hasSurcharge: multiplier > 1 && threshold > 0 && threshold < (model.max_seconds || 180) }
}
