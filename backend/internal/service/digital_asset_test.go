package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDigitalAssetTypeRegistryAndValidation(t *testing.T) {
	reg := DigitalAssetTypeRegistry()
	require.Len(t, reg, 6)
	require.Equal(t, DigitalAssetType("character_card"), reg[0].Type)
	require.Equal(t, "active", reg[0].PipelineStatus)
	require.Len(t, reg[0].Slots, 6)
	for _, slot := range reg[0].Slots {
		require.False(t, slot.Required)
	}
	for _, desc := range reg {
		if desc.Type == DigitalAssetTypeCharacterTurnaround {
			require.Equal(t, "active", desc.PipelineStatus)
		}
	}
	require.True(t, IsValidDigitalAssetType("character_card"))
	require.Regexp(t, "^da_cc_[0-9a-f]{24}$", GenerateDigitalAssetPublicID("character_card"))

	require.True(t, IsValidDigitalAssetType(DigitalAssetTypeVoice))
	require.True(t, IsValidDigitalAssetType(DigitalAssetTypeCharacterTurnaround))
	require.True(t, IsValidDigitalAssetType(DigitalAssetTypeDigitalHumanPlate))
	require.True(t, IsValidDigitalAssetType(DigitalAssetTypeAudioAsset))
	require.True(t, IsValidDigitalAssetType(DigitalAssetTypeReferenceMedia))
	require.False(t, IsValidDigitalAssetType(DigitalAssetType("unknown")))

	// Restrained default persistent asset count caps per membership tier.
	require.Equal(t, 0, DefaultMaxPersistentAssets(0))
	require.Equal(t, 2, DefaultMaxPersistentAssets(1))
	require.Equal(t, 4, DefaultMaxPersistentAssets(2))
	require.Equal(t, 6, DefaultMaxPersistentAssets(3))
	require.Equal(t, 10, DefaultMaxPersistentAssets(4))
	require.Equal(t, 15, DefaultMaxPersistentAssets(5))
	require.Equal(t, 20, DefaultMaxPersistentAssets(6))
	require.Equal(t, 5, DefaultTeamMaxPersistentAssets)

	// Voice must be enrolled through dedicated voice clone flow.
	require.ErrorIs(t, (&DigitalAssetCreate{
		AssetType: DigitalAssetTypeVoice,
		Name:      "Direct Voice",
	}).Validate(), ErrDigitalAssetVoiceNativeOnly)

	// Character turnaround and digital human plate direct creation validate cleanly.
	ct := &DigitalAssetCreate{
		AssetType:   DigitalAssetTypeCharacterTurnaround,
		Name:        " 主角三视图 ",
		Description: " 标准角色设定 ",
		Tags:        []string{" 女主 ", "女主", "古风", ""},
		Items: []DigitalAssetItemInput{
			{Slot: "FRONT", MimeType: "image/png", ByteSize: 1024},
		},
	}
	require.NoError(t, ct.Validate())
	require.Equal(t, "主角三视图", ct.Name)
	require.Equal(t, []string{"女主", "古风"}, ct.Tags)
	require.Equal(t, "front", ct.Items[0].Slot)

	dh := &DigitalAssetCreate{
		AssetType: DigitalAssetTypeDigitalHumanPlate,
		Name:      "官方数字人底片",
	}
	require.NoError(t, dh.Validate())

	// Empty name rejected.
	require.ErrorIs(t, (&DigitalAssetCreate{
		AssetType: DigitalAssetTypeDigitalHumanPlate,
		Name:      "   ",
	}).Validate(), ErrDigitalAssetInvalid)

	// Security: clients must never forge arbitrary storage keys during JSON create.
	require.ErrorIs(t, (&DigitalAssetCreate{
		AssetType: DigitalAssetTypeCharacterTurnaround,
		Name:      "Attempt Forge Key",
		Items: []DigitalAssetItemInput{
			{Slot: "front", StorageKey: "digital-assets/personal/u999/da_ct_victim/front.png"},
		},
	}).Validate(), ErrDigitalAssetForbidden)

	// Slot & MIME validation.
	ext, mime, err := ValidateDigitalAssetUpload(DigitalAssetTypeCharacterTurnaround, "front", "image/png", 1024)
	require.NoError(t, err)
	require.Equal(t, ".png", ext)
	require.Equal(t, "image/png", mime)

	// Video rejected in image-only slot; image rejected in video-only slot.
	_, _, err = ValidateDigitalAssetUpload(DigitalAssetTypeCharacterTurnaround, "front", "video/mp4", 1024)
	require.ErrorIs(t, err, ErrDigitalAssetUnsupportedMedia)
	_, _, err = ValidateDigitalAssetUpload(DigitalAssetTypeDigitalHumanPlate, "plate_video", "image/png", 1024)
	require.ErrorIs(t, err, ErrDigitalAssetUnsupportedMedia)

	// Oversized file rejected.
	_, _, err = ValidateDigitalAssetUpload(DigitalAssetTypeCharacterTurnaround, "front", "image/png", DigitalAssetMaxImageBytes+1)
	require.ErrorIs(t, err, ErrDigitalAssetFileTooLarge)

	// Space-isolated object key generation & defense-in-depth prefix validation.
	mc := &MediaCloudService{}
	personalKey, err := mc.BuildDigitalAssetObjectKey(DigitalAssetSpacePersonal, 89, "da_ct_1", "front", ".png")
	require.NoError(t, err)
	require.True(t, mc.ValidateDigitalAssetObjectKey(personalKey, DigitalAssetSpacePersonal, 89, "da_ct_1"))
	require.False(t, mc.ValidateDigitalAssetObjectKey(personalKey, DigitalAssetSpacePersonal, 90, "da_ct_1"))
	require.False(t, mc.ValidateDigitalAssetObjectKey(personalKey, DigitalAssetSpaceTeam, 89, "da_ct_1"))
	require.False(t, mc.ValidateDigitalAssetObjectKey(personalKey, DigitalAssetSpacePersonal, 89, "da_ct_2"))
	require.False(t, mc.ValidateDigitalAssetObjectKey("digital-assets/personal/u89/da_ct_1/../../u90/secret.png", DigitalAssetSpacePersonal, 89, "da_ct_1"))

	// Audio & reference media slot upload validation.
	extAudio, mimeAudio, err := ValidateDigitalAssetUpload(DigitalAssetTypeAudioAsset, "audio_file", "audio/mpeg", 1024*512)
	require.NoError(t, err)
	require.Equal(t, ".mp3", extAudio)
	require.Equal(t, "audio/mpeg", mimeAudio)
	_, _, err = ValidateDigitalAssetUpload(DigitalAssetTypeAudioAsset, "audio_file", "image/png", 1024)
	require.ErrorIs(t, err, ErrDigitalAssetUnsupportedMedia)

	extRefVid, mimeRefVid, err := ValidateDigitalAssetUpload(DigitalAssetTypeReferenceMedia, "reference_video", "video/mp4", 1024*1024)
	require.NoError(t, err)
	require.Equal(t, ".mp4", extRefVid)
	require.Equal(t, "video/mp4", mimeRefVid)

	// Admin governance policy validation bounds.
	neg := -1
	huge := 1001
	okCap := 20
	require.ErrorIs(t, (&AdminUserDigitalAssetPolicyUpdate{MaxPersistentAssets: &neg}).Validate(), ErrDigitalAssetInvalid)
	require.ErrorIs(t, (&AdminUserDigitalAssetPolicyUpdate{MaxPersistentAssets: &huge}).Validate(), ErrDigitalAssetInvalid)
	require.NoError(t, (&AdminUserDigitalAssetPolicyUpdate{MaxPersistentAssets: &okCap}).Validate())
	require.ErrorIs(t, (&AdminTeamDigitalAssetPolicyUpdate{MaxPersistentAssets: &neg}).Validate(), ErrDigitalAssetInvalid)
	require.NoError(t, (&AdminTeamDigitalAssetPolicyUpdate{MaxPersistentAssets: &okCap}).Validate())
}
