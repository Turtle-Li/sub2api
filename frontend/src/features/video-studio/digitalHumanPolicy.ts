export const DIGITAL_HUMAN_CANONICAL_ORDER = ['echo', 'pulse', 'aura', 'nova', 'aria'] as const

export const DIGITAL_HUMAN_LABELS: Readonly<Record<string, string>> = {
  'echo': '数字人 · Echo',
  'pulse': '数字人 · Pulse',
  'aura': '数字人 · Aura',
  'nova': '数字人 · Nova',
  'aria': '数字人 · Aria',
}

export const DIGITAL_HUMAN_LEGACY_ALIASES: ReadonlyMap<string, string> = new Map([
  ['dh-latentsync-lite', 'echo'],
  ['dh-infinitetalk-fast', 'pulse'],
  ['dh-infinitetalk-pro', 'aura'],
  ['dh-nova', 'nova'],
  ['dh-aria', 'aria'],
])

export function canonicalDigitalHumanId(id: string): string {
  const normalized = id.trim().toLowerCase()
  return DIGITAL_HUMAN_LEGACY_ALIASES.get(normalized) ?? normalized
}

export function digitalHumanOrderIndex(id: string): number {
  const index = (DIGITAL_HUMAN_CANONICAL_ORDER as readonly string[]).indexOf(canonicalDigitalHumanId(id))
  return index < 0 ? 999 : index
}

// Only call for video models. A voice can independently be named Echo or Nova.
export function publicDigitalHumanModel<T extends { id: string; label: string }>(model: T): T {
  const id = canonicalDigitalHumanId(model.id)
  if (digitalHumanOrderIndex(id) === 999) return model
  return { ...model, id, label: DIGITAL_HUMAN_LABELS[id] }
}

// False capability flags may be omitted by older catalogue serializers.
interface DigitalHumanCapabilities {
  id: string
  supports_plate_video?: boolean
  supports_portrait_image?: boolean
  long_clip_threshold_seconds?: number
  long_clip_surcharge_multiplier?: number
  max_seconds?: number
}

export function isNativeLongClipModel(id: string): boolean {
  id = canonicalDigitalHumanId(id)
  return id === 'nova' || id === 'aria'
}

export function isPortraitOnlyModel(id: string): boolean {
  return canonicalDigitalHumanId(id) === 'nova'
}

export function isStylizedVideoOnlyModel(id: string): boolean {
  return canonicalDigitalHumanId(id) === 'aria'
}

export function acceptsDigitalHumanSubject(model: DigitalHumanCapabilities, kind: 'video' | 'image'): boolean {
  const id = canonicalDigitalHumanId(model.id)
  return kind === 'video'
    ? !isPortraitOnlyModel(id) && model.supports_plate_video !== false
    : id !== 'echo' && model.supports_portrait_image !== false
}

export function digitalHumanPricing(model: DigitalHumanCapabilities) {
  const native = isNativeLongClipModel(model.id)
  const threshold = model.long_clip_threshold_seconds || (native ? 180 : 60)
  const value = model.long_clip_surcharge_multiplier
  const multiplier = typeof value === 'number' && Number.isFinite(value) && value >= 1 ? value : native ? 1 : 1.25
  return { threshold, multiplier, hasSurcharge: multiplier > 1 && threshold > 0 && threshold < (model.max_seconds || 180) }
}
