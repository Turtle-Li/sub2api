export const membershipLevels = [0, 1, 2, 3, 4, 5, 6] as const
export type MembershipLevel = typeof membershipLevels[number]

export interface MembershipTierInfo {
  level: MembershipLevel
  display_name: string
  reference_concurrency: number | null
  benefit_note: string
  media_storage_quota_mb?: number | null
  media_retention_days?: number | null
  max_custom_voices?: number | null
}

export interface MembershipTier extends MembershipTierInfo { required_recharge: number | null }
export interface MembershipCatalog { revision: number; tiers: MembershipTier[] }

export interface Membership {
  level: MembershipLevel
  manual_level: MembershipLevel | null
  total_recharged: number
  account_concurrency: number
  effective_concurrency?: number
  next_upgrade: { level: MembershipLevel; target: number; remaining: number } | null
  tiers: MembershipTierInfo[] // self endpoint: current and, if eligible, the next open tier
}

export interface AdminMembership extends Membership {
  automatic_level: MembershipLevel
  assignment_reason?: string
  tiers: MembershipTier[]
}
