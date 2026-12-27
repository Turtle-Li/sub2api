package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// DigitalAssetType identifies a modality/category inside the unified Digital Assets framework.
type DigitalAssetType string

const (
	DigitalAssetTypeCharacterCard       DigitalAssetType = "character_card"
	DigitalAssetTypeVoice               DigitalAssetType = "voice"
	DigitalAssetTypeCharacterTurnaround DigitalAssetType = "character_turnaround"
	DigitalAssetTypeDigitalHumanPlate   DigitalAssetType = "digital_human_plate"
	DigitalAssetTypeAudioAsset          DigitalAssetType = "audio_asset"
	DigitalAssetTypeReferenceMedia      DigitalAssetType = "reference_media"
)

const (
	DigitalAssetRetentionPersistent = "persistent"
	DigitalAssetRetentionEphemeral  = "ephemeral"
)

// DigitalAssetSpace distinguishes strict ownership boundaries between personal and team spaces.
type DigitalAssetSpace string

const (
	DigitalAssetSpacePersonal DigitalAssetSpace = "personal"
	DigitalAssetSpaceTeam     DigitalAssetSpace = "team"
)

// DigitalAssetAccessScope identifies how the caller accesses an asset without ever confusing ownership.
type DigitalAssetAccessScope string

const (
	DigitalAssetAccessScopePersonal   DigitalAssetAccessScope = "personal"    // Owned by caller's personal space
	DigitalAssetAccessScopeTeam       DigitalAssetAccessScope = "team"        // Owned by caller's active team space
	DigitalAssetAccessScopeTeamShared DigitalAssetAccessScope = "team_shared" // Owned by another member's personal space and explicitly shared to caller's active team
)

const (
	DigitalAssetSourceNative      = "native"
	DigitalAssetSourceCustomVoice = "custom_voice"

	DigitalAssetSharePermissionUse = "use"

	DigitalAssetMaxImageBytes int64 = 20 << 20  // 20 MiB per reference image
	DigitalAssetMaxVideoBytes int64 = 200 << 20 // 200 MiB per digital human plate video
	DigitalAssetMaxAudioBytes int64 = 20 << 20  // 20 MiB per reference audio
)

var (
	ErrDigitalAssetNotFound                = infraerrors.NotFound("DIGITAL_ASSET_NOT_FOUND", "数字资产不存在或无权访问。")
	ErrDigitalAssetItemNotFound            = infraerrors.NotFound("DIGITAL_ASSET_ITEM_NOT_FOUND", "数字资产文件槽位不存在或无权访问。")
	ErrDigitalAssetForbidden               = infraerrors.Forbidden("DIGITAL_ASSET_FORBIDDEN", "您没有该数字资产的管理权限。")
	ErrDigitalAssetInvalid                 = infraerrors.BadRequest("DIGITAL_ASSET_INVALID", "数字资产参数无效。")
	ErrDigitalAssetShareNotAllowed         = infraerrors.BadRequest("DIGITAL_ASSET_SHARE_NOT_ALLOWED", "仅个人空间的数字资产可由所有者本人共享给所在活跃团队。")
	ErrDigitalAssetVoiceNativeOnly         = infraerrors.BadRequest("DIGITAL_ASSET_VOICE_CREATE_VIA_CLONE", "声纹资产请通过声音克隆流程创建。")
	ErrDigitalAssetUnsupportedMedia        = infraerrors.BadRequest("DIGITAL_ASSET_UNSUPPORTED_MEDIA", "上传文件类型与该资产槽位要求不匹配。")
	ErrDigitalAssetFileTooLarge            = infraerrors.New(413, "DIGITAL_ASSET_FILE_TOO_LARGE", "上传文件体积超出单文件大小上限。")
	ErrDigitalAssetStorageQuotaExceeded    = infraerrors.New(413, "DIGITAL_ASSET_STORAGE_QUOTA_EXCEEDED", "当前空间云存储配额不足，请先清理闲置资产或提升等级/团队云空间上限。")
	ErrDigitalAssetPersistentLimitExceeded = infraerrors.Conflict("DIGITAL_ASSET_PERSISTENT_LIMIT_EXCEEDED", "长期保存的数字资产数量已达当前空间上限，请先清理闲置长期资产或联系管理员扩容。")
	ErrDigitalAssetSpaceDisabled           = infraerrors.Forbidden("DIGITAL_ASSET_SPACE_DISABLED", "当前空间的数字资产创建与上传已被管理员限制，请联系管理员。")
)

// DefaultMaxPersistentAssets returns the restrained default cap on long-term saved
// non-voice digital assets (turnarounds, digital human plates, pinned reference media/audio)
// per membership tier so permanent storage stays disciplined.
func DefaultMaxPersistentAssets(level int) int {
	switch level {
	case 1:
		return 2
	case 2:
		return 4
	case 3:
		return 6
	case 4:
		return 10
	case 5:
		return 15
	case 6:
		return 20
	default:
		return 0
	}
}

// DigitalAssetSlotSpec describes an expected media attachment slot for an asset type.
type DigitalAssetSlotSpec struct {
	Slot        string `json:"slot"`
	Label       string `json:"label"`
	Required    bool   `json:"required"`
	AcceptMime  string `json:"accept_mime"`
	Description string `json:"description"`
}

// DigitalAssetTypeDescriptor describes a registered digital asset type for UI/CLI discovery.
type DigitalAssetTypeDescriptor struct {
	Type              DigitalAssetType       `json:"type"`
	Label             string                 `json:"label"`
	ShortLabel        string                 `json:"short_label"`
	Description       string                 `json:"description"`
	SupportsDirectNew bool                   `json:"supports_direct_create"`
	SupportsTeamShare bool                   `json:"supports_team_share"`
	PipelineStatus    string                 `json:"pipeline_status"` // "active" | "framework_ready"
	Slots             []DigitalAssetSlotSpec `json:"slots"`
}

// DigitalAssetTypeRegistry returns the canonical list of supported digital asset types and their slot contracts.
func DigitalAssetTypeRegistry() []DigitalAssetTypeDescriptor {
	return []DigitalAssetTypeDescriptor{
		{
			Type:  DigitalAssetTypeCharacterCard,
			Label: "IP 角色卡", ShortLabel: "角色卡",
			Description:       "统一绑定角色外观设定、多角度三视图、数字人底片与专属声纹，可在生图、视频、配音与画布中一键 @角色 召唤保持一致性。",
			SupportsDirectNew: true, SupportsTeamShare: true, PipelineStatus: "active",
			Slots: []DigitalAssetSlotSpec{
				{Slot: "portrait", Label: "主定妆照", AcceptMime: "image/*"},
				{Slot: "front", Label: "正面设定图", AcceptMime: "image/*"},
				{Slot: "side", Label: "侧面设定图", AcceptMime: "image/*"},
				{Slot: "back", Label: "背面设定图", AcceptMime: "image/*"},
				{Slot: "sheet", Label: "三视图合集板", AcceptMime: "image/*"},
				{Slot: "plate_video", Label: "数字人底片视频", AcceptMime: "video/*"},
			},
		},
		{
			Type:              DigitalAssetTypeVoice,
			Label:             "声纹资产",
			ShortLabel:        "声纹",
			Description:       "自定义克隆人声，可用于 TTS 旁白、角色对白与数字人驱动配音。",
			SupportsDirectNew: false,
			SupportsTeamShare: true,
			PipelineStatus:    "active",
			Slots: []DigitalAssetSlotSpec{
				{Slot: "reference_audio", Label: "参考音频样本", Required: false, AcceptMime: "audio/*", Description: "克隆时用于留档试听的原始干声样本"},
			},
		},
		{
			Type:              DigitalAssetTypeCharacterTurnaround,
			Label:             "角色三视图",
			ShortLabel:        "三视图",
			Description:       "多角度角色设定图（正面/侧面/背面/细节），用于在生图与视频工作流中锁定角色外观一致性。",
			SupportsDirectNew: true,
			SupportsTeamShare: true,
			PipelineStatus:    "active",
			Slots: []DigitalAssetSlotSpec{
				{Slot: "front", Label: "正面视图", Required: true, AcceptMime: "image/*", Description: "角色正面标准全身或半身设定图"},
				{Slot: "side", Label: "侧面视图", Required: false, AcceptMime: "image/*", Description: "角色侧面轮廓与发型细节参考图"},
				{Slot: "back", Label: "背面视图", Required: false, AcceptMime: "image/*", Description: "角色背面服饰与轮廓参考图"},
				{Slot: "sheet", Label: "三视图合集板", Required: false, AcceptMime: "image/*", Description: "单张拼合的完整角色三视图设定板"},
			},
		},
		{
			Type:              DigitalAssetTypeDigitalHumanPlate,
			Label:             "数字人底片",
			ShortLabel:        "数字人底片",
			Description:       "口播/主播视频底片或高精人像底片，可绑定默认声纹形成完整数字人角色包，用于视频生成与口型驱动。",
			SupportsDirectNew: true,
			SupportsTeamShare: true,
			PipelineStatus:    "active",
			Slots: []DigitalAssetSlotSpec{
				{Slot: "plate_video", Label: "底片视频", Required: false, AcceptMime: "video/*", Description: "干净背景、正脸稳定出镜的数字人驱动底片视频"},
				{Slot: "portrait_image", Label: "人像底片图", Required: false, AcceptMime: "image/*", Description: "用于 Talking-Photo 数字人驱动的高清人像底图"},
				{Slot: "cover_frame", Label: "封面帧", Required: false, AcceptMime: "image/*", Description: "资产列表展示用封面静帧"},
			},
		},
		{
			Type:              DigitalAssetTypeAudioAsset,
			Label:             "音频资产 (TTS/BGM)",
			ShortLabel:        "音频",
			Description:       "长期留存的旁白配音、品牌片头音乐或常用 BGM/音效，不受临时云盘到期清理影响。",
			SupportsDirectNew: true,
			SupportsTeamShare: true,
			PipelineStatus:    "active",
			Slots: []DigitalAssetSlotSpec{
				{Slot: "audio_file", Label: "音频文件", Required: true, AcceptMime: "audio/*", Description: "MP3/WAV/M4A/OGG/FLAC 音频主文件"},
			},
		},
		{
			Type:              DigitalAssetTypeReferenceMedia,
			Label:             "长期参考素材",
			ShortLabel:        "参考素材",
			Description:       "精选长期保留的参考图、场景设定图或万能底片视频，生图与生视频可直接凭资产 ID 免上传调用。",
			SupportsDirectNew: true,
			SupportsTeamShare: true,
			PipelineStatus:    "active",
			Slots: []DigitalAssetSlotSpec{
				{Slot: "reference_image", Label: "参考图", Required: false, AcceptMime: "image/*", Description: "风格、构图、人物或商品一致性参考图"},
				{Slot: "reference_video", Label: "参考视频", Required: false, AcceptMime: "video/*", Description: "动作迁移、运镜参考或万能视频底片"},
			},
		},
	}
}

func IsValidDigitalAssetType(t DigitalAssetType) bool {
	switch t {
	case DigitalAssetTypeCharacterCard, DigitalAssetTypeVoice,
		DigitalAssetTypeCharacterTurnaround,
		DigitalAssetTypeDigitalHumanPlate,
		DigitalAssetTypeAudioAsset,
		DigitalAssetTypeReferenceMedia:
		return true
	default:
		return false
	}
}

func GenerateDigitalAssetPublicID(assetType DigitalAssetType) string {
	prefix := "da_"
	switch assetType {
	case DigitalAssetTypeCharacterCard:
		prefix = "da_cc_"
	case DigitalAssetTypeVoice:
		prefix = "da_v_"
	case DigitalAssetTypeCharacterTurnaround:
		prefix = "da_ct_"
	case DigitalAssetTypeDigitalHumanPlate:
		prefix = "da_dh_"
	case DigitalAssetTypeAudioAsset:
		prefix = "da_au_"
	case DigitalAssetTypeReferenceMedia:
		prefix = "da_rm_"
	}
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// DigitalAssetItem represents a single media/file slot belonging to a DigitalAsset.
type DigitalAssetItem struct {
	ID         int64          `json:"id"`
	AssetID    int64          `json:"asset_id,omitempty"`
	Slot       string         `json:"slot"`
	SortOrder  int            `json:"sort_order"`
	Title      string         `json:"title,omitempty"`
	MimeType   string         `json:"mime_type,omitempty"`
	ByteSize   int64          `json:"byte_size,omitempty"`
	Width      int            `json:"width,omitempty"`
	Height     int            `json:"height,omitempty"`
	DurationMS int            `json:"duration_ms,omitempty"`
	StorageKey string         `json:"storage_key,omitempty"`
	SHA256     string         `json:"sha256,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

// DigitalAssetShare records an active personal->team sharing grant.
type DigitalAssetShare struct {
	ID             int64      `json:"id"`
	AssetID        int64      `json:"asset_id,omitempty"`
	TeamID         int64      `json:"team_id"`
	TeamName       string     `json:"team_name,omitempty"`
	SharedByUserID int64      `json:"shared_by_user_id"`
	SharedByName   string     `json:"shared_by_name,omitempty"`
	Permission     string     `json:"permission"`
	CreatedAt      time.Time  `json:"created_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
}

// DigitalAsset is the unified record across personal and team digital assets.
type DigitalAsset struct {
	// CharacterCard is a request-local view, prepared with the viewer's own access grants.
	CharacterCard   *CharacterCardBundle    `json:"-"`
	ID              int64                   `json:"-"`
	PublicID        string                  `json:"id"`
	AssetType       DigitalAssetType        `json:"asset_type"`
	OwnerSpace      DigitalAssetSpace       `json:"owner_space"`
	OwnerUserID     *int64                  `json:"owner_user_id,omitempty"`
	OwnerUserName   string                  `json:"owner_user_name,omitempty"`
	OwnerTeamID     *int64                  `json:"owner_team_id,omitempty"`
	OwnerTeamName   string                  `json:"owner_team_name,omitempty"`
	CreatedByUserID *int64                  `json:"created_by_user_id,omitempty"`
	CreatedByName   string                  `json:"created_by_name,omitempty"`
	AccessScope     DigitalAssetAccessScope `json:"access_scope"`
	CanManage       bool                    `json:"can_manage"`
	CanShare        bool                    `json:"can_share"`
	Name            string                  `json:"name"`
	Description     string                  `json:"description,omitempty"`
	Tags            []string                `json:"tags"`
	CoverStorageKey string                  `json:"cover_storage_key,omitempty"`
	CoverMimeType   string                  `json:"cover_mime_type,omitempty"`
	Status          string                  `json:"status"`
	SourceKind      string                  `json:"source_kind"`
	SourceRefID     string                  `json:"source_ref_id,omitempty"`
	Spec            map[string]any          `json:"spec,omitempty"`
	Items           []DigitalAssetItem      `json:"items,omitempty"`
	Shares          []DigitalAssetShare     `json:"shares,omitempty"`
	SharedTeamID    *int64                  `json:"shared_team_id,omitempty"`
	SharedTeamName  string                  `json:"shared_team_name,omitempty"`
	CreatedAt       time.Time               `json:"created_at"`
	UpdatedAt       time.Time               `json:"updated_at"`
}

// ShareableTeamOption describes an active team that the user can share personal assets with.
type ShareableTeamOption struct {
	TeamID   int64  `json:"team_id"`
	TeamName string `json:"team_name"`
	Role     string `json:"role"`
}

// DigitalAssetStorageQuota summarizes cloud storage capacity and live usage for either
// a personal space (governed by personal membership tier) or a team space (governed by
// team base storage quota and team recharge-tier floor).
type DigitalAssetStorageQuota struct {
	Space               DigitalAssetSpace `json:"space"`
	MembershipLevel     int               `json:"membership_level"`
	BaseQuotaMB         int               `json:"base_quota_mb"`
	MembershipQuotaMB   int               `json:"membership_quota_mb"`
	EffectiveQuotaMB    int               `json:"effective_quota_mb"`
	QuotaBytes          int64             `json:"quota_bytes"`
	UsedBytes           int64             `json:"used_bytes"`
	DigitalAssetBytes   int64             `json:"digital_asset_bytes"`
	EphemeralBytes      int64             `json:"ephemeral_bytes"`
	RemainingBytes      int64             `json:"remaining_bytes"`
	RetentionDays       int               `json:"retention_days,omitempty"`
	PersistentCount     int               `json:"persistent_count"`
	MaxPersistentAssets int               `json:"max_persistent_assets"`
	Disabled            bool              `json:"disabled"`
	DisabledReason      string            `json:"disabled_reason,omitempty"`
	StorageEnabled      bool              `json:"storage_enabled"`
}

// EphemeralCloudMediaItem summarizes a short-lived generated artifact (image batch,
// video job, TTS voiceover, or BGM track) subject to membership-tier retention cleanup.
type EphemeralCloudMediaItem struct {
	Kind         string     `json:"kind"`        // "image" | "video" | "tts" | "bgm" | "audio_upload"
	SourceKind   string     `json:"source_kind"` // "batch_image" | "video_studio" | "canvas_audio"
	SourceID     string     `json:"source_id"`
	SourceItemID string     `json:"source_item_id,omitempty"`
	Title        string     `json:"title"`
	Model        string     `json:"model,omitempty"`
	MimeType     string     `json:"mime_type,omitempty"`
	ItemCount    int        `json:"item_count,omitempty"`
	ByteSize     int64      `json:"byte_size"`
	DurationMS   int        `json:"duration_ms,omitempty"`
	Status       string     `json:"status"`
	CanPromote   bool       `json:"can_promote"`
	PreviewPath  string     `json:"preview_path,omitempty"`
	StudioPath   string     `json:"studio_path,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

// EphemeralCloudMediaView is returned by GET /api/v1/assets/ephemeral.
type EphemeralCloudMediaView struct {
	MembershipLevel int                       `json:"membership_level"`
	RetentionDays   int                       `json:"retention_days"`
	TotalBytes      int64                     `json:"total_bytes"`
	Counts          map[string]int            `json:"counts"`
	Items           []EphemeralCloudMediaItem `json:"items"`
}

// PromoteEphemeralAssetRequest copies an authorized ephemeral item into a persistent DigitalAsset
// (or appends a new slot onto an existing persistent asset via TargetAssetID without consuming an extra slot).
type PromoteEphemeralAssetRequest struct {
	SourceKind      string           `json:"source_kind"` // "batch_image" | "video_studio" | "canvas_audio"
	SourceID        string           `json:"source_id"`
	ItemID          string           `json:"item_id,omitempty"`         // batch_image custom_id (defaults to first successful item)
	ImageIndex      int              `json:"image_index,omitempty"`     // batch_image output index (default 0)
	TargetAssetID   string           `json:"target_asset_id,omitempty"` // optional existing persistent asset public_id to append slot
	TargetAssetType DigitalAssetType `json:"target_asset_type"`
	Slot            string           `json:"slot"`
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	Tags            []string         `json:"tags"`
	TargetSpace     string           `json:"target_space"` // "personal" (default) | "team"
	TeamID          int64            `json:"team_id"`
}

// EphemeralSourceObject holds the verified private storage object for an ephemeral item being promoted.
type EphemeralSourceObject struct {
	SourceKind   string
	SourceID     string
	ItemID       string
	ImageIndex   int
	StorageKey   string
	MimeType     string
	ByteSize     int64
	DurationMS   int
	Title        string
	IsAudioFS    bool // true if stored in AudioStudio local/blob storage rather than MediaCloud COS
	IsBatchImage bool // true if read via BatchImageDownloadService.OpenItemContent
}

// AdminDigitalAssetsOverview provides privacy-preserving aggregate counts and byte totals across the platform.
type AdminDigitalAssetsOverview struct {
	TotalPersistentAssets int64            `json:"total_persistent_assets"`
	PersonalAssets        int64            `json:"personal_assets"`
	TeamAssets            int64            `json:"team_assets"`
	ActiveShares          int64            `json:"active_shares"`
	ByType                map[string]int64 `json:"by_type"`
	PersistentBytes       int64            `json:"persistent_bytes"`
	EphemeralBytes        int64            `json:"ephemeral_bytes"`
	RestrictedUsers       int64            `json:"restricted_users"`
	RestrictedTeams       int64            `json:"restricted_teams"`
}

// AdminUserDigitalAssetUsage summarizes one user's cloud space usage and governance policy
// WITHOUT exposing any private asset content, titles, or URLs.
type AdminUserDigitalAssetUsage struct {
	UserID                      int64     `json:"user_id"`
	Username                    string    `json:"username"`
	Email                       string    `json:"email"`
	MembershipLevel             int       `json:"membership_level"`
	PersistentCount             int       `json:"persistent_count"`
	VoiceCount                  int       `json:"voice_count"`
	CharacterCardCount          int       `json:"character_card_count"`
	TurnaroundCount             int       `json:"turnaround_count"`
	DigitalHumanCount           int       `json:"digital_human_count"`
	AudioAssetCount             int       `json:"audio_asset_count"`
	ReferenceMediaCount         int       `json:"reference_media_count"`
	PersistentBytes             int64     `json:"persistent_bytes"`
	EphemeralBytes              int64     `json:"ephemeral_bytes"`
	EffectiveStorageQuotaMB     int       `json:"effective_storage_quota_mb"`
	EffectiveMaxPersistent      int       `json:"effective_max_persistent_assets"`
	Disabled                    bool      `json:"disabled"`
	DisabledReason              string    `json:"disabled_reason,omitempty"`
	OverrideMaxPersistentAssets *int      `json:"override_max_persistent_assets,omitempty"`
	OverrideStorageQuotaMB      *int      `json:"override_storage_quota_mb,omitempty"`
	UpdatedAt                   time.Time `json:"updated_at,omitempty"`
}

// AdminTeamDigitalAssetUsage summarizes one team's cloud space usage and governance policy.
type AdminTeamDigitalAssetUsage struct {
	TeamID                  int64  `json:"team_id"`
	TeamName                string `json:"team_name"`
	TeamStatus              string `json:"team_status"`
	MembershipLevel         int    `json:"membership_level"`
	PersistentCount         int    `json:"persistent_count"`
	VoiceCount              int    `json:"voice_count"`
	CharacterCardCount      int    `json:"character_card_count"`
	TurnaroundCount         int    `json:"turnaround_count"`
	DigitalHumanCount       int    `json:"digital_human_count"`
	AudioAssetCount         int    `json:"audio_asset_count"`
	ReferenceMediaCount     int    `json:"reference_media_count"`
	SharedInCount           int    `json:"shared_in_count"`
	PersistentBytes         int64  `json:"persistent_bytes"`
	BaseStorageQuotaMB      int    `json:"base_storage_quota_mb"`
	EffectiveStorageQuotaMB int    `json:"effective_storage_quota_mb"`
	BaseMaxPersistent       int    `json:"base_max_persistent_assets"`
	EffectiveMaxPersistent  int    `json:"effective_max_persistent_assets"`
	AssetsDisabled          bool   `json:"assets_disabled"`
	AssetsDisabledReason    string `json:"assets_disabled_reason,omitempty"`
}

// AdminUserDigitalAssetPolicyUpdate updates a single user's digital asset restrictions.
type AdminUserDigitalAssetPolicyUpdate struct {
	Disabled            *bool   `json:"disabled"`
	DisabledReason      *string `json:"disabled_reason"`
	MaxPersistentAssets *int    `json:"max_persistent_assets"`
	ClearMaxPersistent  bool    `json:"clear_max_persistent_assets"`
	StorageQuotaMB      *int    `json:"storage_quota_mb"`
	ClearStorageQuotaMB bool    `json:"clear_storage_quota_mb"`
}

func (in *AdminUserDigitalAssetPolicyUpdate) Validate() error {
	if in == nil {
		return ErrDigitalAssetInvalid
	}
	if in.MaxPersistentAssets != nil && (*in.MaxPersistentAssets < 0 || *in.MaxPersistentAssets > 1000) {
		return ErrDigitalAssetInvalid
	}
	if in.StorageQuotaMB != nil && (*in.StorageQuotaMB < 0 || *in.StorageQuotaMB > 1048576) {
		return ErrDigitalAssetInvalid
	}
	if in.DisabledReason != nil {
		v := strings.TrimSpace(*in.DisabledReason)
		if len([]rune(v)) > 500 {
			return ErrDigitalAssetInvalid
		}
		in.DisabledReason = &v
	}
	return nil
}

// AdminTeamDigitalAssetPolicyUpdate updates a single team's digital asset restrictions.
type AdminTeamDigitalAssetPolicyUpdate struct {
	AssetsDisabled       *bool   `json:"assets_disabled"`
	AssetsDisabledReason *string `json:"assets_disabled_reason"`
	MaxPersistentAssets  *int    `json:"max_persistent_assets"`
	StorageQuotaMB       *int    `json:"storage_quota_mb"`
}

func (in *AdminTeamDigitalAssetPolicyUpdate) Validate() error {
	if in == nil {
		return ErrDigitalAssetInvalid
	}
	if in.MaxPersistentAssets != nil && (*in.MaxPersistentAssets < 0 || *in.MaxPersistentAssets > 1000) {
		return ErrDigitalAssetInvalid
	}
	if in.StorageQuotaMB != nil && (*in.StorageQuotaMB < 0 || *in.StorageQuotaMB > 1048576) {
		return ErrDigitalAssetInvalid
	}
	if in.AssetsDisabledReason != nil {
		v := strings.TrimSpace(*in.AssetsDisabledReason)
		if len([]rune(v)) > 500 {
			return ErrDigitalAssetInvalid
		}
		in.AssetsDisabledReason = &v
	}
	return nil
}

// AIDigitalAssetSummary is the AI-friendly discovery entry returned by /v1/digital-assets
// and /api/v1/cli/v1/assets so Codex / API Key / CLI agents know what assets exist and how to reference them.
type AIDigitalAssetSummary struct {
	Character     *CharacterSummary       `json:"character,omitempty"`
	AssetID       string                  `json:"asset_id"`
	AssetType     DigitalAssetType        `json:"asset_type"`
	OwnerSpace    DigitalAssetSpace       `json:"owner_space"`
	AccessScope   DigitalAssetAccessScope `json:"access_scope"`
	RetentionTier string                  `json:"retention_tier"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description,omitempty"`
	Tags          []string                `json:"tags"`
	Status        string                  `json:"status"`
	DefaultURI    string                  `json:"default_uri,omitempty"`
	VoiceID       string                  `json:"voice_id,omitempty"`
	OwnerName     string                  `json:"owner_name,omitempty"`
	TeamName      string                  `json:"team_name,omitempty"`
	Slots         []AIDigitalAssetSlotRef `json:"slots,omitempty"`
	Spec          map[string]any          `json:"spec,omitempty"`
	CreatedAt     time.Time               `json:"created_at"`
}

// AIDigitalAssetSlotRef gives an AI agent the exact asset:// URI for each uploaded slot.
type AIDigitalAssetSlotRef struct {
	ItemID     int64  `json:"item_id"`
	Slot       string `json:"slot"`
	AssetURI   string `json:"asset_uri"`
	MimeType   string `json:"mime_type"`
	ByteSize   int64  `json:"byte_size"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMS int    `json:"duration_ms,omitempty"`
}

// DigitalAssetUploadTarget holds verified ownership metadata before streaming an upload
// into private object storage.
type DigitalAssetUploadTarget struct {
	AssetID    int64
	PublicID   string
	AssetType  DigitalAssetType
	OwnerSpace DigitalAssetSpace
	OwnerID    int64 // OwnerUserID for personal, OwnerTeamID for team
}

// DigitalAssetResolvedItem provides authorized downstream consumers (image/video/digital-human
// pipelines or preview UI) with direct object-storage references without re-uploading.
type DigitalAssetResolvedItem struct {
	ItemID      int64  `json:"item_id"`
	Slot        string `json:"slot"`
	Title       string `json:"title,omitempty"`
	MimeType    string `json:"mime_type"`
	ByteSize    int64  `json:"byte_size"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	DurationMS  int    `json:"duration_ms,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	ContentPath string `json:"content_path"`
	SignedURL   string `json:"signed_url,omitempty"`
	ExpiresInS  int    `json:"expires_in_seconds,omitempty"`
}

// DigitalAssetResolvedPayload is returned by POST /api/v1/assets/:public_id/resolve.
type DigitalAssetResolvedPayload struct {
	AssetID     string                     `json:"asset_id"`
	AssetType   DigitalAssetType           `json:"asset_type"`
	OwnerSpace  DigitalAssetSpace          `json:"owner_space"`
	AccessScope DigitalAssetAccessScope    `json:"access_scope"`
	Name        string                     `json:"name"`
	Spec        map[string]any             `json:"spec,omitempty"`
	Items       []DigitalAssetResolvedItem `json:"items"`
}

// PersonalDigitalAssetsView is the response payload for GET /api/v1/assets/personal.
type PersonalDigitalAssetsView struct {
	Space          DigitalAssetSpace            `json:"space"`
	Items          []DigitalAsset               `json:"items"`
	ShareableTeams []ShareableTeamOption        `json:"shareable_teams"`
	TypeCounts     map[DigitalAssetType]int     `json:"type_counts"`
	Types          []DigitalAssetTypeDescriptor `json:"types"`
	StorageQuota   *DigitalAssetStorageQuota    `json:"storage_quota,omitempty"`
}

// TeamDigitalAssetsView strictly separates team-owned assets from member-shared personal assets.
type TeamDigitalAssetsView struct {
	TeamID            int64                        `json:"team_id"`
	TeamName          string                       `json:"team_name,omitempty"`
	CanManage         bool                         `json:"can_manage"`
	TeamOwned         []DigitalAsset               `json:"team_owned"`
	SharedFromMembers []DigitalAsset               `json:"shared_from_members"`
	TypeCounts        map[DigitalAssetType]int     `json:"type_counts"`
	SharedTypeCounts  map[DigitalAssetType]int     `json:"shared_type_counts"`
	Types             []DigitalAssetTypeDescriptor `json:"types"`
	StorageQuota      *DigitalAssetStorageQuota    `json:"storage_quota,omitempty"`
}

// DigitalAssetListFilter scopes list queries.
type DigitalAssetListFilter struct {
	ExactHandle string `json:"-"`
	AccessScope DigitalAssetAccessScope
	AssetType   DigitalAssetType
	Query       string
	Limit       int
	Offset      int
}

// DigitalAssetItemInput defines an optional item slot attached during create/update.
type DigitalAssetItemInput struct {
	Slot       string         `json:"slot"`
	SortOrder  int            `json:"sort_order"`
	Title      string         `json:"title"`
	MimeType   string         `json:"mime_type"`
	ByteSize   int64          `json:"byte_size"`
	Width      int            `json:"width"`
	Height     int            `json:"height"`
	DurationMS int            `json:"duration_ms"`
	StorageKey string         `json:"storage_key"`
	SHA256     string         `json:"sha256"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

// DigitalAssetCreate creates a draft/ready asset record in personal or team space.
type DigitalAssetCreate struct {
	AssetType   DigitalAssetType        `json:"asset_type"`
	Name        string                  `json:"name"`
	Description string                  `json:"description"`
	Tags        []string                `json:"tags"`
	Spec        map[string]any          `json:"spec"`
	Items       []DigitalAssetItemInput `json:"items"`
}

func (in *DigitalAssetCreate) Validate() error {
	in.AssetType = DigitalAssetType(strings.ToLower(strings.TrimSpace(string(in.AssetType))))
	if !IsValidDigitalAssetType(in.AssetType) {
		return ErrDigitalAssetInvalid
	}
	if in.AssetType == DigitalAssetTypeVoice {
		return ErrDigitalAssetVoiceNativeOnly
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 160 {
		return ErrDigitalAssetInvalid
	}
	in.Description = strings.TrimSpace(in.Description)
	if len([]rune(in.Description)) > 2000 {
		return ErrDigitalAssetInvalid
	}
	in.Tags = normalizeDigitalAssetTags(in.Tags)
	if in.AssetType == DigitalAssetTypeCharacterCard {
		spec, err := NormalizeCharacterCardSpec(in.Name, in.Spec)
		if err != nil {
			return err
		}
		in.Spec = spec.Map()
	}
	if len(in.Items) > 20 {
		return ErrDigitalAssetInvalid
	}
	for i := range in.Items {
		in.Items[i].Slot = strings.ToLower(strings.TrimSpace(in.Items[i].Slot))
		in.Items[i].Title = strings.TrimSpace(in.Items[i].Title)
		in.Items[i].MimeType = strings.TrimSpace(in.Items[i].MimeType)
		in.Items[i].StorageKey = strings.TrimSpace(in.Items[i].StorageKey)
		// Security: clients must NEVER inject arbitrary object-storage keys during JSON create.
		// All object keys are minted exclusively by the server upload endpoint under strict space prefixes.
		if in.Items[i].StorageKey != "" {
			return ErrDigitalAssetForbidden
		}
		if in.AssetType == DigitalAssetTypeCharacterCard {
			// Only the upload endpoint can supply object metadata for a card.
			if len(in.Items[i].Metadata) != 0 || !isCharacterCardSlot(in.Items[i].Slot) {
				return ErrDigitalAssetInvalid
			}
		}
		if in.Items[i].Slot == "" || len(in.Items[i].Slot) > 48 || in.Items[i].ByteSize < 0 || in.Items[i].Width < 0 || in.Items[i].Height < 0 || in.Items[i].DurationMS < 0 {
			return ErrDigitalAssetInvalid
		}
	}
	return nil
}

// ValidateDigitalAssetUpload checks that the target slot is registered for the asset type,
// the detected media MIME matches the slot contract, and the byte size is within per-file caps.
// Returns canonical extension and normalized MIME type.
func ValidateDigitalAssetUpload(assetType DigitalAssetType, slot, detectedMIME string, byteSize int64) (ext, normalizedMIME string, err error) {
	slot = strings.ToLower(strings.TrimSpace(slot))
	if slot == "" || byteSize <= 0 {
		return "", "", ErrDigitalAssetInvalid
	}
	var spec *DigitalAssetSlotSpec
	for _, desc := range DigitalAssetTypeRegistry() {
		if desc.Type != assetType {
			continue
		}
		for i := range desc.Slots {
			if desc.Slots[i].Slot == slot {
				s := desc.Slots[i]
				spec = &s
				break
			}
		}
	}
	if spec == nil {
		return "", "", ErrDigitalAssetInvalid
	}

	mime := strings.ToLower(strings.TrimSpace(strings.Split(detectedMIME, ";")[0]))
	switch spec.AcceptMime {
	case "image/*":
		if byteSize > DigitalAssetMaxImageBytes {
			return "", "", ErrDigitalAssetFileTooLarge
		}
		switch mime {
		case "image/png":
			return ".png", mime, nil
		case "image/jpeg", "image/jpg":
			return ".jpg", "image/jpeg", nil
		case "image/webp":
			return ".webp", mime, nil
		case "image/gif":
			return ".gif", mime, nil
		default:
			return "", "", ErrDigitalAssetUnsupportedMedia
		}
	case "video/*":
		if byteSize > DigitalAssetMaxVideoBytes {
			return "", "", ErrDigitalAssetFileTooLarge
		}
		switch mime {
		case "video/mp4":
			return ".mp4", mime, nil
		case "video/webm":
			return ".webm", mime, nil
		case "video/quicktime":
			return ".mov", mime, nil
		default:
			return "", "", ErrDigitalAssetUnsupportedMedia
		}
	case "audio/*":
		if byteSize > DigitalAssetMaxAudioBytes {
			return "", "", ErrDigitalAssetFileTooLarge
		}
		switch mime {
		case "audio/mpeg", "audio/mp3":
			return ".mp3", "audio/mpeg", nil
		case "audio/wav", "audio/x-wav", "audio/wave":
			return ".wav", "audio/wav", nil
		case "audio/mp4", "audio/x-m4a", "audio/aac":
			return ".m4a", "audio/mp4", nil
		case "audio/ogg":
			return ".ogg", mime, nil
		case "audio/flac":
			return ".flac", mime, nil
		default:
			return "", "", ErrDigitalAssetUnsupportedMedia
		}
	default:
		return "", "", ErrDigitalAssetUnsupportedMedia
	}
}

// DigitalAssetUpdate edits mutable metadata of an existing asset.
type DigitalAssetUpdate struct {
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	Tags        []string       `json:"tags"`
	TagsSet     bool           `json:"-"`
	Spec        map[string]any `json:"spec"`
}

func (in *DigitalAssetUpdate) Validate() error {
	if in.Name != nil {
		v := strings.TrimSpace(*in.Name)
		if v == "" || len([]rune(v)) > 160 {
			return ErrDigitalAssetInvalid
		}
		in.Name = &v
	}
	if in.Description != nil {
		v := strings.TrimSpace(*in.Description)
		if len([]rune(v)) > 2000 {
			return ErrDigitalAssetInvalid
		}
		in.Description = &v
	}
	if in.TagsSet {
		in.Tags = normalizeDigitalAssetTags(in.Tags)
	}
	return nil
}

func normalizeDigitalAssetTags(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		v := strings.TrimSpace(t)
		if v == "" || len([]rune(v)) > 32 {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

// DigitalAssetStore is implemented by TeamWorkspaceRepository to provide unified
// personal/team asset persistence, strict access isolation, and personal->team sharing.
type DigitalAssetStore interface {
	ListPersonalDigitalAssets(ctx context.Context, userID int64, filter DigitalAssetListFilter) (*PersonalDigitalAssetsView, error)
	ListTeamDigitalAssets(ctx context.Context, teamID, actorUserID int64, filter DigitalAssetListFilter) (*TeamDigitalAssetsView, error)
	ListUsableDigitalAssets(ctx context.Context, userID int64, filter DigitalAssetListFilter) ([]DigitalAsset, error)
	GetDigitalAssetForUser(ctx context.Context, userID int64, publicID string) (*DigitalAsset, error)
	CreatePersonalDigitalAsset(ctx context.Context, userID int64, input DigitalAssetCreate) (*DigitalAsset, error)
	CreateTeamDigitalAsset(ctx context.Context, teamID, actorUserID int64, input DigitalAssetCreate) (*DigitalAsset, error)
	UpdateDigitalAsset(ctx context.Context, userID int64, publicID string, input DigitalAssetUpdate) (*DigitalAsset, error)
	DeleteDigitalAsset(ctx context.Context, userID int64, publicID string) error
	DeleteDigitalAssetWithKeys(ctx context.Context, userID int64, publicID string) ([]string, error)
	SharePersonalAssetToTeam(ctx context.Context, userID int64, publicID string, teamID int64) (*DigitalAssetShare, error)
	UnsharePersonalAssetFromTeam(ctx context.Context, actorUserID int64, publicID string, teamID int64) error
	GetPersonalStorageQuota(ctx context.Context, userID int64) (*DigitalAssetStorageQuota, error)
	GetTeamStorageQuota(ctx context.Context, teamID int64) (*DigitalAssetStorageQuota, error)
	PrepareDigitalAssetUpload(ctx context.Context, actorUserID int64, publicID, slot string, byteSize int64) (*DigitalAssetUploadTarget, error)
	CommitDigitalAssetItem(ctx context.Context, actorUserID int64, publicID string, input DigitalAssetItemInput) (*DigitalAssetItem, error)
	DeleteDigitalAssetItem(ctx context.Context, actorUserID int64, publicID string, itemID int64) (string, error)
	ListEphemeralCloudMedia(ctx context.Context, userID int64, kind string, limit int) (*EphemeralCloudMediaView, error)
	LookupEphemeralSourceForPromote(ctx context.Context, userID int64, sourceKind, sourceID, itemID string, imageIndex int) (*EphemeralSourceObject, error)
	GetAdminDigitalAssetsOverview(ctx context.Context) (*AdminDigitalAssetsOverview, error)
	ListAdminUserDigitalAssetUsage(ctx context.Context, query string, onlyRestricted bool, limit, offset int) ([]AdminUserDigitalAssetUsage, error)
	UpdateAdminUserDigitalAssetPolicy(ctx context.Context, adminActor, userID int64, input AdminUserDigitalAssetPolicyUpdate) (*AdminUserDigitalAssetUsage, error)
	ListAdminTeamDigitalAssetUsage(ctx context.Context, query string, onlyRestricted bool, limit, offset int) ([]AdminTeamDigitalAssetUsage, error)
	UpdateAdminTeamDigitalAssetPolicy(ctx context.Context, adminActor, teamID int64, input AdminTeamDigitalAssetPolicyUpdate) (*AdminTeamDigitalAssetUsage, error)
}
