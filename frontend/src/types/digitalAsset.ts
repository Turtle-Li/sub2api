export type DigitalAssetType =
  | 'voice'
  | 'character_turnaround'
  | 'digital_human_plate'
  | 'audio_asset'
  | 'reference_media'

export type DigitalAssetRetentionTier = 'persistent' | 'ephemeral'

export type DigitalAssetSpace = 'personal' | 'team'

export type DigitalAssetAccessScope = 'personal' | 'team' | 'team_shared'

export interface DigitalAssetSlotSpec {
  slot: string
  label: string
  required: boolean
  accept_mime: string
  description: string
}

export interface DigitalAssetTypeDescriptor {
  type: DigitalAssetType
  label: string
  short_label: string
  description: string
  supports_direct_create: boolean
  supports_team_share: boolean
  pipeline_status: 'active' | 'framework_ready'
  slots: DigitalAssetSlotSpec[]
}

export interface DigitalAssetItem {
  id: number
  asset_id?: number
  slot: string
  sort_order: number
  title?: string
  mime_type?: string
  byte_size?: number
  width?: number
  height?: number
  duration_ms?: number
  storage_key?: string
  sha256?: string
  metadata?: Record<string, unknown>
  created_at: string
  updated_at: string
}

export interface DigitalAssetShare {
  id: number
  asset_id?: number
  team_id: number
  team_name?: string
  shared_by_user_id: number
  shared_by_name?: string
  permission: 'use'
  created_at: string
  revoked_at?: string | null
}

export interface DigitalAsset {
  id: string
  asset_type: DigitalAssetType
  owner_space: DigitalAssetSpace
  owner_user_id?: number
  owner_user_name?: string
  owner_team_id?: number
  owner_team_name?: string
  created_by_user_id?: number
  created_by_name?: string
  access_scope: DigitalAssetAccessScope
  can_manage: boolean
  can_share: boolean
  name: string
  description?: string
  tags: string[]
  cover_storage_key?: string
  cover_mime_type?: string
  status: string
  source_kind: string
  source_ref_id?: string
  spec?: Record<string, unknown>
  items?: DigitalAssetItem[]
  shares?: DigitalAssetShare[]
  shared_team_id?: number
  shared_team_name?: string
  created_at: string
  updated_at: string
}

export interface ShareableTeamOption {
  team_id: number
  team_name: string
  role: string
}

export interface DigitalAssetStorageQuota {
  space: DigitalAssetSpace
  membership_level: number
  base_quota_mb: number
  membership_quota_mb: number
  effective_quota_mb: number
  quota_bytes: number
  used_bytes: number
  digital_asset_bytes: number
  ephemeral_bytes?: number
  remaining_bytes: number
  retention_days?: number
  persistent_count?: number
  max_persistent_assets?: number
  disabled?: boolean
  disabled_reason?: string
  storage_enabled: boolean
}

export interface EphemeralCloudMediaItem {
  kind: 'image' | 'video' | 'tts' | 'bgm' | 'audio_upload' | string
  source_kind: 'batch_image' | 'video_studio' | 'canvas_audio' | string
  source_id: string
  source_item_id?: string
  title: string
  model?: string
  mime_type?: string
  item_count?: number
  byte_size: number
  duration_ms?: number
  status: string
  can_promote: boolean
  preview_path?: string
  studio_path?: string
  created_at: string
  expires_at?: string | null
}

export interface EphemeralCloudMediaView {
  membership_level: number
  retention_days: number
  total_bytes: number
  counts: Record<string, number>
  items: EphemeralCloudMediaItem[]
}

export interface PromoteEphemeralAssetPayload {
  source_kind: 'batch_image' | 'video_studio' | 'canvas_audio'
  source_id: string
  item_id?: string
  image_index?: number
  target_asset_id?: string
  target_asset_type?: Exclude<DigitalAssetType, 'voice'>
  slot?: string
  name?: string
  description?: string
  tags?: string[]
  target_space?: 'personal' | 'team'
  team_id?: number
}

export interface AdminDigitalAssetsOverview {
  total_persistent_assets: number
  personal_assets: number
  team_assets: number
  active_shares: number
  by_type: Record<string, number>
  persistent_bytes: number
  ephemeral_bytes: number
  restricted_users: number
  restricted_teams: number
}

export interface AdminUserDigitalAssetUsage {
  user_id: number
  username: string
  email: string
  membership_level: number
  persistent_count: number
  voice_count: number
  turnaround_count: number
  digital_human_count: number
  audio_asset_count: number
  reference_media_count: number
  persistent_bytes: number
  ephemeral_bytes: number
  effective_storage_quota_mb: number
  effective_max_persistent_assets: number
  disabled: boolean
  disabled_reason?: string
  override_max_persistent_assets?: number | null
  override_storage_quota_mb?: number | null
  updated_at?: string
}

export interface AdminTeamDigitalAssetUsage {
  team_id: number
  team_name: string
  team_status: string
  membership_level: number
  persistent_count: number
  voice_count: number
  turnaround_count: number
  digital_human_count: number
  audio_asset_count: number
  reference_media_count: number
  shared_in_count: number
  persistent_bytes: number
  base_storage_quota_mb: number
  effective_storage_quota_mb: number
  base_max_persistent_assets: number
  effective_max_persistent_assets: number
  assets_disabled: boolean
  assets_disabled_reason?: string
}

export interface AdminUserDigitalAssetPolicyPayload {
  disabled?: boolean
  disabled_reason?: string
  max_persistent_assets?: number | null
  clear_max_persistent_assets?: boolean
  storage_quota_mb?: number | null
  clear_storage_quota_mb?: boolean
}

export interface AdminTeamDigitalAssetPolicyPayload {
  assets_disabled?: boolean
  assets_disabled_reason?: string
  max_persistent_assets?: number | null
  storage_quota_mb?: number | null
}

export interface DigitalAssetResolvedItem {
  item_id: number
  slot: string
  title?: string
  mime_type: string
  byte_size: number
  width?: number
  height?: number
  duration_ms?: number
  sha256?: string
  content_path: string
  signed_url?: string
  expires_in_seconds?: number
}

export interface DigitalAssetResolvedPayload {
  asset_id: string
  asset_type: DigitalAssetType
  owner_space: DigitalAssetSpace
  access_scope: DigitalAssetAccessScope
  name: string
  spec?: Record<string, unknown>
  items: DigitalAssetResolvedItem[]
}

export interface PersonalDigitalAssetsView {
  space: 'personal'
  items: DigitalAsset[]
  shareable_teams: ShareableTeamOption[]
  type_counts: Record<DigitalAssetType, number>
  types: DigitalAssetTypeDescriptor[]
  storage_quota?: DigitalAssetStorageQuota
}

export interface TeamDigitalAssetsView {
  team_id: number
  team_name?: string
  can_manage: boolean
  team_owned: DigitalAsset[]
  shared_from_members: DigitalAsset[]
  type_counts: Record<DigitalAssetType, number>
  shared_type_counts: Record<DigitalAssetType, number>
  types: DigitalAssetTypeDescriptor[]
  storage_quota?: DigitalAssetStorageQuota
}

export interface DigitalAssetCreatePayload {
  asset_type: Exclude<DigitalAssetType, 'voice'>
  name: string
  description?: string
  tags?: string[]
  spec?: Record<string, unknown>
}

export interface DigitalAssetUpdatePayload {
  name?: string
  description?: string
  tags?: string[]
  spec?: Record<string, unknown>
}
