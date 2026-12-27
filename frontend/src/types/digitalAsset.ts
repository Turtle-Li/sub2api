export type DigitalAssetType =
  | 'character_card'
  | 'voice'
  | 'character_turnaround'
  | 'digital_human_plate'
  | 'audio_asset'
  | 'reference_media'

export type CharacterCardGender = '' | 'female' | 'male' | 'neutral' | 'other'

export interface CharacterCardSpec {
  handle?: string
  role_title?: string
  gender?: CharacterCardGender
  age_range?: string
  style_tags?: string[]
  appearance_prompt?: string
  negative_prompt?: string
  personality?: string
  voice_style_instruction?: string
  bound_voice_id?: string
  bound_voice_asset_id?: string
  bound_voice_name?: string
  bound_turnaround_asset_id?: string
  bound_plate_asset_id?: string
  default_reference_slots?: string[]
}

export interface CharacterCardMediaRef {
  source_asset_id: string
  source_kind: 'self' | 'turnaround' | 'plate'
  item_id: number
  slot: string
  title?: string
  mime_type: string
  byte_size?: number
  width?: number
  height?: number
  duration_ms?: number
  asset_uri: string
  content_path: string
}

export interface CharacterCardVoiceBinding {
  voice_id?: string
  voice_asset_id?: string
  name?: string
  style_instruction?: string
  accessible: boolean
  source?: 'custom_voice' | 'system_preset' | 'unverified'
}

export interface CharacterCardCompleteness {
  has_portrait: boolean
  has_turnaround: boolean
  has_plate_video: boolean
  has_voice: boolean
  has_prompt: boolean
  score: number
}

export interface CharacterCardBundle {
  asset: DigitalAsset
  handle: string
  mention_token: string
  role_title?: string
  gender?: CharacterCardGender
  age_range?: string
  style_tags: string[]
  appearance_prompt?: string
  negative_prompt?: string
  personality?: string
  prompt_snippet?: string
  cover_media?: CharacterCardMediaRef | null
  reference_images: CharacterCardMediaRef[]
  plate_video?: CharacterCardMediaRef | null
  voice?: CharacterCardVoiceBinding | null
  completeness: CharacterCardCompleteness
  missing_bindings?: string[]
}

export interface CharacterCardAssemblePayload {
  space?: 'personal' | 'team'
  team_id?: number
  name: string
  description?: string
  tags?: string[]
  spec: CharacterCardSpec
}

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
  character_card_count?: number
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
  character_card_count?: number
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

export type CharacterResolveTarget = 'image' | 'video' | 'digital_human' | 'tts' | 'director' | 'breakdown'
export type CharacterResolveMode = 'auto' | 'prompt' | 'refs'

export interface CharacterResolveRequest {
  characters: string[]
  target: CharacterResolveTarget
  model?: string
  slots?: string[]
  character_slots?: string[]
  character_mode?: CharacterResolveMode
  no_character_prompt?: boolean
  character_revision?: string
  max_references?: number
  prompt_limit_bytes?: number
}

export interface CharacterBlockingIssue {
  code: string
  affects: string[]
  message: string
  fix: string
}

export interface CharacterAllottedRef {
  uri: string
  source_uri?: string
  source_asset_id?: string
  item_id?: number
  slot: string
  mime_type?: string
  media_kind?: 'image' | 'video' | 'audio' | string
  image_index?: number
  character_id?: string
}

export interface CharacterResolvePlateVideo {
  uri: string
  source_uri?: string
  source_asset_id?: string
  item_id?: number
  slot: string
  mime_type?: string
  duration_ms?: number
}

export interface CharacterResolveVoice {
  voice_id?: string
  voice_name?: string
  style_instruction?: string
  source?: 'custom_voice' | 'preset' | 'none' | string
  accessible: boolean
}

export interface CharacterResolveItem {
  asset_id: string
  handle: string
  mention_token: string
  name: string
  access: {
    scope: DigitalAssetAccessScope | string
    editable: boolean
  }
  ready_for: {
    image_ref: boolean
    video_ref: boolean
    digital_human_video: boolean
    digital_human_image: boolean
    tts: boolean
  }
  blocking?: CharacterBlockingIssue[]
  prompt: {
    short: string
    full: string
    negative?: string
    lang?: string
  }
  allotted_refs?: CharacterAllottedRef[]
  plate_video?: CharacterResolvePlateVideo | null
  voice?: CharacterResolveVoice | null
}

export interface CharacterDroppedRef {
  character_id?: string
  uri: string
  slot?: string
  reason: string
}

export interface CharacterMergedPlan {
  prompt_prefix: string
  negative_prompt?: string
  references?: CharacterAllottedRef[]
  plate_video_uri?: string
  plate_video_mime_type?: string
  voice_id?: string
  voice_style_instruction?: string
  dropped?: CharacterDroppedRef[]
  prompt_bytes: number
  prompt_limit_bytes: number
  prompt_truncated?: boolean
}

export interface CharacterResolveResponse {
  target: CharacterResolveTarget | string
  model?: string
  character_revision: string
  characters: CharacterResolveItem[]
  merged: CharacterMergedPlan
  usage_hints?: string[] | Record<string, string>
}

export interface CharacterHandleConflictCandidate {
  asset_id: string
  name: string
  handle: string
  access_scope: DigitalAssetAccessScope | string
  team_name?: string
}
