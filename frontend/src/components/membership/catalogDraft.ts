import type { MembershipLevel, MembershipTier } from '@/types/membership'

export interface TierDraft {
  level: MembershipLevel
  display_name: string
  required_recharge: string
  reference_concurrency: string
  media_storage_quota_mb: string
  media_retention_days: string
  max_custom_voices: string
  benefit_note: string
}
export type DraftError = { level: MembershipLevel; field: keyof Omit<TierDraft, 'level'>; message: string }

export function toDraft(t: MembershipTier): TierDraft {
  return {
    level: t.level,
    display_name: t.display_name,
    benefit_note: t.benefit_note,
    required_recharge: t.required_recharge?.toString() ?? '',
    reference_concurrency: t.reference_concurrency?.toString() ?? '',
    media_storage_quota_mb: t.media_storage_quota_mb?.toString() ?? '',
    media_retention_days: t.media_retention_days?.toString() ?? '',
    max_custom_voices: t.max_custom_voices?.toString() ?? '',
  }
}

export function parseTiers(rows: TierDraft[]): { tiers: MembershipTier[]; error?: DraftError } {
  let previous = 0
  const tiers: MembershipTier[] = []
  for (const row of rows) {
    const invalid = (field: DraftError['field'], message: string) => ({ tiers: [], error: { level: row.level, field, message } })
    const display_name = row.display_name.trim(), benefit_note = row.benefit_note.trim()
    const money = row.required_recharge.trim(), slots = row.reference_concurrency.trim()
    const quotaText = row.media_storage_quota_mb.trim(), daysText = row.media_retention_days.trim()
    const voicesText = row.max_custom_voices.trim()
    const required_recharge = money === '' ? null : Number(money)
    const reference_concurrency = slots === '' ? null : Number(slots)
    const media_storage_quota_mb = quotaText === '' ? null : Number(quotaText)
    const media_retention_days = daysText === '' ? null : Number(daysText)
    const max_custom_voices = voicesText === '' ? null : Number(voicesText)
    if ([...display_name].length > 32) return invalid('display_name', 'nameError')
    if ([...benefit_note].length > 160) return invalid('benefit_note', 'noteError')
    if (required_recharge !== null) {
      if (row.level === 0 || !/^\d+(\.\d{1,2})?$/.test(money) || required_recharge <= 0 || required_recharge > 1e9) return invalid('required_recharge', 'thresholdError')
      if (required_recharge <= previous) return invalid('required_recharge', 'orderError')
      previous = required_recharge
    }
    if (reference_concurrency !== null && (!/^\d+$/.test(slots) || reference_concurrency < 1 || reference_concurrency > 10000)) return invalid('reference_concurrency', 'concurrencyError')
    if (media_storage_quota_mb !== null && (!/^\d+$/.test(quotaText) || media_storage_quota_mb < 50 || media_storage_quota_mb > 1048576)) return invalid('media_storage_quota_mb', 'storageQuotaError')
    if (media_retention_days !== null && (!/^\d+$/.test(daysText) || media_retention_days < 1 || media_retention_days > 3650)) return invalid('media_retention_days', 'retentionDaysError')
    if (max_custom_voices !== null && (!/^\d+$/.test(voicesText) || max_custom_voices < 0 || max_custom_voices > 20)) return invalid('max_custom_voices', 'customVoicesError')
    tiers.push({ level: row.level, display_name, benefit_note, required_recharge, reference_concurrency, media_storage_quota_mb, media_retention_days, max_custom_voices })
  }
  return { tiers }
}
