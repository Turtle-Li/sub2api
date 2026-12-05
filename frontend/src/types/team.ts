export type TeamStatus = 'active' | 'suspended' | 'archived'
export type TeamRole = 'owner' | 'admin' | 'member' | 'site_admin'
export type TeamMemberRole = 'owner' | 'admin' | 'member'
export type TeamMemberStatus = 'active' | 'suspended' | 'removed'
export type TeamInviteType = 'email' | 'link'
export type TeamInviteStatus = 'active' | 'revoked' | 'exhausted' | 'expired'
export type TeamKeyScope = 'member' | 'service'
export type TeamKeyBindingStatus = 'active' | 'suspended' | 'revoked'
export type TeamProjectStatus = 'active' | 'archived'
export type TeamReportDimension = 'member' | 'api_key' | 'project' | 'cost_center' | 'model' | 'group'

export interface TeamInvoiceProfile {
  title_type?: 'personal' | 'enterprise' | string
  title?: string
  tax_identifier?: string
  recipient_email?: string
  recipient_phone?: string
  remark?: string
}

export interface Team {
  id: number
  slug: string
  name: string
  description: string
  owner_user_id: number
  status: TeamStatus
  role: TeamRole
  created_at: string
  updated_at: string
  // Manager / site_admin fields
  billing_timezone?: string
  pending_billing_timezone?: string | null
  timezone_effective_at?: string | null
  daily_budget_cap?: number
  monthly_budget_cap?: number
  daily_spent?: number
  monthly_spent?: number
  alert_threshold_pct?: number
  low_balance_alert_threshold?: number
  allow_member_create_key?: boolean
  max_members?: number
  max_api_keys?: number
  concurrency?: number
  rpm_limit?: number
  balance?: number
  frozen_balance?: number
  allowed_group_ids?: number[]
  exclusive_group_ids?: number[]
  group_rate_multipliers?: Record<string, number>
  can_delete?: boolean
  allowed_models?: string[]
  invoice_profile?: TeamInvoiceProfile
}

export interface TeamAvailableGroup {
  id: number
  name: string
  description?: string
  platform: string
  rate_multiplier: number
  team_rate_multiplier?: number | null
  effective_rate_multiplier: number
  is_exclusive: boolean
  subscription_type: string
  status: string
  allow_image_generation?: boolean
}

export interface TeamCreateRequest {
  slug: string
  name: string
  description?: string
}

export interface TeamPatchRequest {
  name?: string
  description?: string
  billing_timezone?: string
  daily_budget_cap?: number
  monthly_budget_cap?: number
  alert_threshold_pct?: number
  low_balance_alert_threshold?: number
  allow_member_create_key?: boolean
  max_members?: number
  max_api_keys?: number
  concurrency?: number
  rpm_limit?: number
  allowed_models?: string[]
  invoice_profile?: TeamInvoiceProfile
}

export interface TeamMember {
  id: number
  team_id: number
  user_id: number
  email: string
  username: string
  daily_spent: number
  monthly_spent: number
  role: TeamMemberRole
  status: TeamMemberStatus
  daily_budget_cap: number
  monthly_budget_cap: number
  alert_threshold_pct: number
  concurrency_limit: number
  rpm_limit: number
  allowed_group_ids: number[]
  allowed_models: string[]
  max_api_keys: number
  joined_at: string
  suspended_at: string | null
  removed_at: string | null
  created_at: string
  updated_at: string
}

export interface TeamMemberPatchRequest {
  role?: 'admin' | 'member'
  daily_budget_cap?: number
  monthly_budget_cap?: number
  alert_threshold_pct?: number
  concurrency_limit?: number
  rpm_limit?: number
  allowed_group_ids?: number[]
  allowed_models?: string[]
  max_api_keys?: number
}

export interface TeamInvitation {
  id: number
  team_id: number
  invite_type: TeamInviteType
  target_email: string
  role: 'admin' | 'member'
  default_daily_cap: number
  default_monthly_cap: number
  max_uses: number
  used_count: number
  status: TeamInviteStatus
  expires_at: string
  created_by_user_id: number
  revoked_by_user_id: number | null
  revoked_at: string | null
  created_at: string
  updated_at: string
}

export interface TeamInvitationCreateRequest {
  invite_type: TeamInviteType
  target_email?: string
  role?: 'admin' | 'member'
  default_daily_cap?: number
  default_monthly_cap?: number
  max_uses?: number
  expires_in_hours?: number
}

export interface TeamInvitationCreated extends TeamInvitation {
  token: string
}

export interface TeamInvitePreview {
  team_id: number
  team_slug: string
  team_name: string
  team_description?: string
  role: 'admin' | 'member'
  invite_type: TeamInviteType
  expires_at: string
  max_uses?: number
  remaining_uses?: number
  already_member?: boolean
}

export interface TeamProjectSummary {
  id: number
  code: string
  name: string
  cost_center: string
  status: TeamProjectStatus
}

export interface TeamProject extends TeamProjectSummary {
  team_id?: number
  description?: string
  daily_budget_cap?: number
  monthly_budget_cap?: number
  daily_spent?: number
  monthly_spent?: number
  alert_threshold_pct?: number
  created_by_user_id?: number
  created_at?: string
  updated_at?: string
}

export interface TeamProjectPatchRequest {
  code?: string
  name?: string
  cost_center?: string
  description?: string
  daily_budget_cap?: number
  monthly_budget_cap?: number
  alert_threshold_pct?: number
}

export interface TeamKey {
  id: number
  api_key_id: number
  team_id: number
  daily_spent: number
  monthly_spent: number
  member_user_id: number | null
  key_scope: TeamKeyScope
  status: TeamKeyBindingStatus
  default_project_id: number | null
  allowed_project_ids: number[]
  allow_header_project_override: boolean
  daily_budget_cap: number
  monthly_budget_cap: number
  alert_threshold_pct: number
  concurrency_limit: number
  rpm_limit: number
  allowed_models: string[]
  created_by_user_id: number
  revoked_by_user_id: number | null
  revoked_at: string | null
  created_at: string
  updated_at: string
  name: string
  group_id: number | null
  key_status: string
  expires_at: string | null
  last_used_at: string | null
  credential_hint: string
}

export interface TeamKeyPatchRequest {
  name?: string
  group_id?: number
  default_project_id?: number
  allowed_project_ids?: number[]
  allow_header_project_override?: boolean
  daily_budget_cap?: number
  monthly_budget_cap?: number
  alert_threshold_pct?: number
  concurrency_limit?: number
  rpm_limit?: number
  allowed_models?: string[]
  expires_at?: string
}

export interface TeamKeyCreateRequest extends TeamKeyPatchRequest {
  name: string
  group_id: number
  key_scope?: TeamKeyScope
  member_user_id?: number
}

export interface TeamKeySecretResult {
  api_key: TeamKey
  key: string
}

export interface TeamWallet {
  balance: number
  frozen_balance: number
  wallet_available_paid: number
  wallet_frozen_paid: number
  wallet_component_version: number
}

export interface TeamLedgerEntry {
  id: number
  team_id: number
  entry_type:
    | 'recharge_order'
    | 'personal_transfer_in'
    | 'admin_adjust'
    | 'usage_debit'
    | 'usage_batch_debit'
    | 'refund_reserve'
    | 'refund_capture'
    | 'refund_release'
    | string
  amount: number
  balance_before: number
  balance_after: number
  actor_user_id: number | null
  ref_type: string
  ref_id: string
  metadata: Record<string, unknown>
  source: 'team_wallet_ledger' | 'wallet_principal_events'
  created_at: string
}

export interface TeamTransferInRequest {
  amount: number
  acknowledge_non_refundable: true
  reason?: string
}

export interface TeamRechargeCreateRequest {
  amount: number
  payment_type: string
  payment_source?: string
  return_url?: string
}

export interface TeamAuditEntry {
  id: number
  team_id: number
  actor_user_id: number
  action: string
  target_type: string
  target_id: string
  detail: Record<string, unknown>
  ip_address: string
  created_at: string
}

export interface TeamReportMetrics {
  request_count: number
  debited_amount: number
  total_cost: number
  actual_cost: number
  input_tokens: number
  output_tokens: number
  cache_creation_tokens: number
  cache_read_tokens: number
  image_count: number
  cache_hit_rate: number | null
}

export interface TeamReportBreakdownItem extends TeamReportMetrics {
  key: string | null
}

export interface TeamReportTrendItem extends TeamReportMetrics {
  key: string
}

export interface TeamAdminWalletAdjustRequest {
  amount: number
  reason: string
  idempotency_key: string
  paid_amount?: number
  bonus_amount?: number
}

export interface TeamAdminAllowedGroupInput {
  group_id: number
  rate_multiplier?: number
}

export interface TeamItemsResponse<T> {
  items: T[]
}

export interface TeamOkResponse {
  ok: boolean
}
