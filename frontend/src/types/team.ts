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

export type TeamBillingMode = 'balance' | 'seat_subscription'
export type TeamOveragePolicy = 'block' | 'overage_pool' | 'fallback_balance'
export type TeamRedeemCodeAction = 'seat_subscription' | 'add_seats' | 'topup_pool'
export type TeamRedeemCodeStatus = 'unused' | 'used' | 'disabled' | 'expired'
export type TeamSubscriptionCycleStatus = 'scheduled' | 'active' | 'expired' | 'revoked'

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
  owner_email?: string
  owner_username?: string
  member_count?: number
  current_concurrency?: number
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
  my_wallet_enabled?: boolean
  my_allowed_group_ids?: number[]
  max_members?: number
  max_api_keys?: number
  max_custom_voices?: number
  storage_quota_mb?: number
  concurrency?: number
  effective_concurrency?: number
  membership_level?: number
  membership_concurrency?: number | null
  membership_max_custom_voices?: number
  effective_max_custom_voices?: number
  membership_storage_quota_mb?: number
  effective_storage_quota_mb?: number
  used_storage_bytes?: number
  used_custom_voices?: number
  pending_voice_capacity_requests?: number
  rpm_limit?: number
  balance?: number
  frozen_balance?: number
  allowed_group_ids?: number[]
  exclusive_group_ids?: number[]
  group_rate_multipliers?: Record<string, number>
  group_rate_factor?: number | null
  can_delete?: boolean
  allowed_models?: string[]
  invoice_profile?: TeamInvoiceProfile
  billing_mode?: TeamBillingMode
  overage_policy?: TeamOveragePolicy | null
  subscription_summary?: TeamSubscriptionSummary | null
}

export interface TeamAvailableGroup {
  id: number
  name: string
  description?: string
  platform: string
  rate_multiplier: number
  team_rate_multiplier?: number | null
  team_group_rate_factor?: number | null
  effective_rate_multiplier: number
  is_exclusive: boolean
  subscription_type: string
  status: string
  allow_image_generation?: boolean
  is_bundle?: boolean
  bundle_tier?: string
  bundle_template_code?: string
  bundle_capabilities?: string[]
}

export interface TeamCreateRequest {
  slug?: string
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
  details_redacted?: boolean
  daily_spent: number
  monthly_spent: number
  role: TeamMemberRole
  status: TeamMemberStatus
  wallet_enabled?: boolean
  daily_budget_cap: number
  monthly_budget_cap: number
  alert_threshold_pct: number
  concurrency_limit: number
  personal_effective_concurrency?: number
  effective_team_concurrency?: number
  rpm_limit: number
  allowed_group_ids: number[]
  allowed_models: string[]
  max_api_keys: number
  joined_at: string
  suspended_at: string | null
  removed_at: string | null
  created_at: string
  updated_at: string
  seat?: TeamSubscriptionSeat | null
}

export interface TeamMemberPatchRequest {
  role?: 'admin' | 'member'
  wallet_enabled?: boolean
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
  default_wallet_enabled?: boolean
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
  default_wallet_enabled?: boolean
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
  default_wallet_enabled?: boolean
  expires_at: string
  max_uses?: number
  remaining_uses?: number
  already_member?: boolean
  already_in_other_team?: boolean
  current_team_name?: string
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
  allowed_capabilities?: string[]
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
  is_unified_key?: boolean
  wallet_billing_mode?: 'personal' | 'team' | 'team_then_personal'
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
  allowed_capabilities?: string[]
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
  actor_username?: string
  actor_email?: string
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
  is_mobile?: boolean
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

// ===== Seat Subscriptions & Enterprise Redeem Codes (v2.0 Contract) =====

export interface TeamSubscriptionPool {
  quota: string
  used: string
  reserved: string
  remaining: string
}

export interface TeamSubscriptionCycle {
  id: number
  cycle_no: number
  status: TeamSubscriptionCycleStatus
  starts_at: string
  expires_at: string
  cycle_days: number
  seat_count: number | null
  assigned_seat_count: number | null
  default_seat_quota: string | null
  pool: TeamSubscriptionPool | null
  settled_at: string | null
}

export interface TeamSubscriptionSeat {
  id: number
  cycle_id: number
  seat_no: number
  assigned_user_id: number | null
  assigned_email?: string | null
  assigned_username?: string | null
  assignment_version: number
  quota_limit: string
  used_amount: string
  reserved_amount: string
  remaining_amount: string
  expires_at: string
}

export interface TeamSubscriptionView {
  team_id: number
  currency: string
  billing_mode: TeamBillingMode
  overage_policy: TeamOveragePolicy | null
  policy_version: number | null
  active_cycle: TeamSubscriptionCycle | null
  scheduled_cycles: TeamSubscriptionCycle[]
  recent_cycles: TeamSubscriptionCycle[]
  seats: TeamSubscriptionSeat[]
  my_seat: TeamSubscriptionSeat | null
}

export interface TeamSubscriptionSummary {
  currency: string
  active_cycle_id: number | null
  expires_at: string | null
  seat_count: number
  assigned_seat_count: number
  default_seat_quota: string | null
  overage_pool_quota: string | null
  overage_pool_used: string | null
  overage_pool_remaining: string | null
  scheduled_cycle_count: number
}

export interface TeamSubscriptionLedgerEntry {
  id: number
  cycle_id: number | null
  seat_id: number | null
  entry_type:
    | 'cycle_activated'
    | 'cycle_scheduled'
    | 'cycle_expired'
    | 'cycle_revoked'
    | 'seats_added'
    | 'seat_assigned'
    | 'seat_unassigned'
    | 'pool_topup'
    | 'policy_updated'
    | string
  amount: string
  actor_user_id: number | null
  ref_type: string
  ref_id: string
  created_at: string
  metadata: Record<string, unknown>
}

export interface TeamSubscriptionLedgerResponse {
  items: TeamSubscriptionLedgerEntry[]
  next_after: number | null
}

export interface TeamRedeemCodePreview {
  code_action: TeamRedeemCodeAction
  seat_count: number | null
  per_seat_quota: string | null
  cycle_days: number | null
  cycle_count: number | null
  pool_quota: string | null
  currency: string
  expires_at: string | null
  allow_create_team: boolean
  can_redeem: boolean
  reason: string | null
  expected_cycle_id: number | null
}

export interface TeamSubscriptionReceipt {
  code_action: TeamRedeemCodeAction
  affected_cycle_ids: number[]
}

export interface TeamRedeemCreateTeamRequest {
  code: string
  slug?: string
  name: string
  description: string
  billing_timezone: string
}

export interface TeamRedeemCreateTeamResponse {
  team: Team
  subscription: TeamSubscriptionView
  receipt: TeamSubscriptionReceipt
}

export interface TeamSubscriptionRedeemRequest {
  code: string
  expected_cycle_id?: number
}

export interface TeamSubscriptionRedeemResponse {
  subscription: TeamSubscriptionView
  receipt: TeamSubscriptionReceipt
}

export interface TeamSubscriptionPolicyPatchRequest {
  overage_policy: TeamOveragePolicy
  expected_policy_version: number
}

export interface TeamSubscriptionPolicyPatchResponse {
  billing_mode: TeamBillingMode
  overage_policy: TeamOveragePolicy
  policy_version: number
}

export interface TeamSeatAssignRequest {
  user_id: number | null
  expected_assignment_version: number
}

export interface TeamRedeemCode {
  id: number
  code?: string
  code_hint: string
  code_action: TeamRedeemCodeAction
  status: TeamRedeemCodeStatus
  seat_count: number | null
  per_seat_quota: string | null
  cycle_days: number | null
  cycle_count: number | null
  pool_quota: string | null
  currency: string
  allow_create_team: boolean
  bind_team_id: number | null
  expires_at: string | null
  used_by_team_id: number | null
  used_by_user_id: number | null
  used_at: string | null
  notes: string
  created_by_user_id: number
  created_at: string
  updated_at: string
}

export interface TeamRedeemCodeListParams {
  status?: TeamRedeemCodeStatus | ''
  code_action?: TeamRedeemCodeAction | ''
  search?: string
  page?: number
  page_size?: number
}

export interface TeamRedeemCodeListResponse {
  items: TeamRedeemCode[]
  total: number
  page: number
  page_size: number
  pages: number
}

export interface TeamRedeemCodeCreateRequest {
  count: number
  code_action: TeamRedeemCodeAction
  seat_count?: number
  per_seat_quota?: string
  cycle_days?: number
  cycle_count?: number
  pool_quota?: string
  allow_create_team?: boolean
  bind_team_id?: number
  expires_at?: string
  notes?: string
  idempotency_key: string
}

export interface TeamRedeemCodePatchRequest {
  status?: 'unused' | 'disabled'
  expires_at?: string | null
  notes?: string
}

export interface TeamAdminSubscriptionGrantRequest {
  action: TeamRedeemCodeAction
  seat_count?: number
  per_seat_quota?: string
  cycle_days?: number
  cycle_count?: number
  pool_quota?: string
  expected_cycle_id?: number
  reason: string
  idempotency_key: string
}

export interface TeamAdminSubscriptionRevokeRequest {
  reason: string
  idempotency_key: string
}

export interface TeamAdminSubscriptionRevokeResponse {
  cycle: TeamSubscriptionCycle
  subscription: TeamSubscriptionView
}

export interface TeamAdminAllowedGroupsOptions {
  group_rate_factor?: number
  clear_group_rate_factor?: boolean
}

export interface TeamAdminBillingModeRequest {
  billing_mode: TeamBillingMode
  reason?: string
}

export interface TeamVoiceQuotaSummary {
  team_id: number
  membership_level: number
  base_max_voices?: number
  membership_max_voices?: number
  max_voices: number
  used_voices: number
  reserved_grants: number
  available_voices: number
  pending_requests: number
  pending_upstream_deletes: number
  my_available_grants: number
  can_manage: boolean
  pending_capacity_request?: TeamVoiceCapacityRequest | null
}

export type TeamVoiceCapacityRequestStatus = 'pending' | 'approved' | 'rejected' | 'cancelled'

export interface TeamVoiceCapacityRequest {
  id: number
  team_id: number
  team_name?: string
  requester_user_id: number
  requester_name?: string
  requester_email?: string
  current_limit: number
  requested_limit: number
  approved_limit?: number | null
  reason: string
  status: TeamVoiceCapacityRequestStatus
  review_note?: string
  reviewed_by?: number | null
  reviewer_name?: string
  reviewed_at?: string | null
  created_at: string
  updated_at: string
}

export interface UserVoicePoolSummary {
  enrollment_price: number
  enrollment_currency: 'CNY' | 'USD' | string
  default_enroll_scope: 'team' | 'personal'
  personal_quota: {
    max: number
    used: number
    remaining: number
  }
  team_quota?: {
    team_id: number
    team_name: string
    role: string
    team_base_max: number
    team_max: number
    team_used: number
    team_reserved: number
    team_available: number
    my_approved_grants: number
    can_enroll: boolean
  }
}

export interface UserCustomVoiceRecord {
  id: string
  voice_id: string
  user_id: number
  team_id?: number | null
  owner_scope?: 'personal' | 'team'
  provider: string
  platform: string
  target_model?: string
  name: string
  description?: string
  language?: string
  status: string
  enrollment_cost?: number
  enrollment_currency?: string
  created_at: string
  updated_at: string
}

export interface TeamVoiceAsset {
  id: string
  voice_id: string
  team_id: number
  provider: string
  platform: string
  target_model: string
  name: string
  description?: string
  language?: string
  status: 'ready' | 'pending' | 'pending_reconcile' | 'disabled_locally' | string
  created_by_user_id?: number | null
  created_by_name?: string
  team_voice_grant_id?: number | null
  created_at: string
  updated_at: string
}

export type TeamVoiceQuotaRequestStatus = 'pending' | 'approved' | 'rejected' | 'revoked' | 'consumed'

export interface TeamVoiceQuotaRequest {
  id: number
  team_id: number
  requester_user_id: number
  requester_name?: string
  requester_email?: string
  requested_count: number
  approved_count: number
  consumed_count: number
  remaining_count: number
  status: TeamVoiceQuotaRequestStatus
  purpose: string
  review_note?: string
  reviewed_by?: number | null
  reviewer_name?: string
  reviewed_at?: string | null
  revoked_at?: string | null
  can_revoke?: boolean
  created_at: string
  updated_at: string
}

export interface TeamVoiceWorkspaceView {
  summary: TeamVoiceQuotaSummary
  voices: TeamVoiceAsset[]
  requests: TeamVoiceQuotaRequest[]
  capacity_requests?: TeamVoiceCapacityRequest[]
}
