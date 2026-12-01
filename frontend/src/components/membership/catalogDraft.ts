import type { MembershipLevel, MembershipTier } from '@/types/membership'

export interface TierDraft { level: MembershipLevel; display_name: string; required_recharge: string; reference_concurrency: string; benefit_note: string }
export type DraftError = { level: MembershipLevel; field: keyof Omit<TierDraft, 'level'>; message: string }

export function toDraft(t: MembershipTier): TierDraft {
  return { ...t, required_recharge: t.required_recharge?.toString() ?? '', reference_concurrency: t.reference_concurrency?.toString() ?? '' }
}

export function parseTiers(rows: TierDraft[]): { tiers: MembershipTier[]; error?: DraftError } {
  let previous = 0
  const tiers: MembershipTier[] = []
  for (const row of rows) {
    const invalid = (field: DraftError['field'], message: string) => ({ tiers: [], error: { level: row.level, field, message } })
    const display_name = row.display_name.trim(), benefit_note = row.benefit_note.trim()
    const money = row.required_recharge.trim(), slots = row.reference_concurrency.trim()
    const required_recharge = money === '' ? null : Number(money)
    const reference_concurrency = slots === '' ? null : Number(slots)
    if ([...display_name].length > 32) return invalid('display_name', 'nameError')
    if ([...benefit_note].length > 160) return invalid('benefit_note', 'noteError')
    if (required_recharge !== null) {
      if (row.level === 0 || !/^\d+(\.\d{1,2})?$/.test(money) || required_recharge <= 0 || required_recharge > 1e9) return invalid('required_recharge', 'thresholdError')
      if (required_recharge <= previous) return invalid('required_recharge', 'orderError')
      previous = required_recharge
    }
    if (reference_concurrency !== null && (!/^\d+$/.test(slots) || reference_concurrency < 1 || reference_concurrency > 10000)) return invalid('reference_concurrency', 'concurrencyError')
    tiers.push({ level: row.level, display_name, benefit_note, required_recharge, reference_concurrency })
  }
  return { tiers }
}
