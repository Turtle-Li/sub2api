package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCharacterCardSpec(t *testing.T) {
	input := DigitalAssetCreate{AssetType: " CHARACTER_CARD ", Name: " @林 雾 ", Spec: map[string]any{
		"handle": " @ @小 雾 ", "gender": "FeMaLe", "role_title": " 侦探 ",
		"style_tags": []any{" 潮流 ", "", "潮流", "油画"}, "default_reference_slots": []string{"side", "front", "side"},
	}}
	require.NoError(t, input.Validate())
	s, err := NormalizeCharacterCardSpec(input.Name, input.Spec)
	require.NoError(t, err)
	require.Equal(t, "小雾", s.Handle)
	require.Equal(t, "female", s.Gender)
	require.Equal(t, "侦探", s.RoleTitle)
	require.Equal(t, []string{"潮流", "油画"}, s.StyleTags)
	require.Equal(t, []string{"side", "front"}, s.DefaultReferenceSlots)
	require.Equal(t, s.Map(), input.Spec)
	s, err = NormalizeCharacterCardSpec(" @"+strings.Repeat(" 雾", 40), nil)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("雾", 32), s.Handle)
	require.Equal(t, []string{"portrait", "front", "sheet", "side", "back"}, s.DefaultReferenceSlots)
	require.NotNil(t, s.StyleTags)
	for key, maxLen := range map[string]int{
		"handle": 32, "role_title": 80, "age_range": 40, "appearance_prompt": 1200, "negative_prompt": 600, "personality": 500,
		"voice_style_instruction": 240, "bound_voice_id": 128, "bound_voice_asset_id": 96, "bound_voice_name": 160,
		"bound_turnaround_asset_id": 96, "bound_plate_asset_id": 96,
	} {
		t.Run(key, func(t *testing.T) {
			value := strings.Repeat("文", maxLen)
			_, err := NormalizeCharacterCardSpec("A", map[string]any{key: value})
			require.NoError(t, err)
			_, err = NormalizeCharacterCardSpec("A", map[string]any{key: value + "文"})
			require.ErrorIs(t, err, ErrDigitalAssetInvalid)
		})
	}
	for _, raw := range []map[string]any{
		{"storage_key": "private"}, {"Storage_Key": "x"}, {"other": map[string]any{"secret": false}},
		{"appearance_prompt": 3}, {"handle": nil}, {"gender": "unspecified"}, {"style_tags": []any{nil}},
		{"style_tags": []string{strings.Repeat("字", 25)}}, {"style_tags": []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}},
		{"default_reference_slots": []string{"plate_video"}}, {"default_reference_slots": "front"},
		{"appearance_prompt": strings.Repeat(" ", 16<<10)}, {"default_reference_slots": []any{true}},
	} {
		in := DigitalAssetCreate{AssetType: DigitalAssetTypeCharacterCard, Name: "A", Spec: raw}
		require.ErrorIs(t, in.Validate(), ErrDigitalAssetInvalid)
	}
	for _, it := range []DigitalAssetItemInput{
		{Slot: "unknown"}, {Slot: "portrait", Metadata: map[string]any{"storage_key": "secret"}},
	} {
		in := DigitalAssetCreate{AssetType: DigitalAssetTypeCharacterCard, Name: "A", Items: []DigitalAssetItemInput{it}}
		require.ErrorIs(t, in.Validate(), ErrDigitalAssetInvalid)
	}
	for _, slot := range DigitalAssetTypeRegistry()[0].Slots {
		mime := "image/png"
		if slot.Slot == "plate_video" {
			mime = "video/mp4"
		}
		_, _, err := ValidateDigitalAssetUpload(DigitalAssetTypeCharacterCard, slot.Slot, mime, 20)
		require.NoError(t, err)
		_, _, err = ValidateDigitalAssetUpload(DigitalAssetTypeCharacterCard, slot.Slot, "audio/wav", 20)
		require.ErrorIs(t, err, ErrDigitalAssetUnsupportedMedia)
	}
}

func TestCharacterCardHydrateBatchAndIsolation(t *testing.T) {
	item := func(id int64, slot string) DigitalAssetItem {
		mime := "image/png"
		if slot == "plate_video" {
			mime = "video/mp4"
		}
		return DigitalAssetItem{ID: id, Slot: slot, MimeType: mime, StorageKey: "private-key", Metadata: map[string]any{"storage_key": "nested-secret"}}
	}
	card := DigitalAsset{PublicID: "da_cc_a", AssetType: DigitalAssetTypeCharacterCard, Name: "林雾", CoverStorageKey: "private-cover",
		AccessScope: DigitalAssetAccessScopeTeamShared,
		Spec: map[string]any{"appearance_prompt": "白发", "bound_turnaround_asset_id": "da_ct_x", "bound_plate_asset_id": "da_dh_x",
			"bound_voice_asset_id": "da_v_x", "bound_voice_id": "cv_stale", "bound_voice_name": "旧声纹", "voice_style_instruction": "低声"},
		Items: []DigitalAssetItem{item(1, "portrait"), item(2, "front"), item(3, "front")},
	}
	visible := CharacterCardBindings{
		"da_ct_x": {PublicID: "da_ct_x", AssetType: DigitalAssetTypeCharacterTurnaround, Items: []DigitalAssetItem{item(4, "front"), item(5, "side"), item(6, "back")}},
		"da_dh_x": {PublicID: "da_dh_x", AssetType: DigitalAssetTypeDigitalHumanPlate, Items: []DigitalAssetItem{item(7, "plate_video"), item(8, "portrait_image")}},
		"da_v_x":  {PublicID: "da_v_x", AssetType: DigitalAssetTypeVoice, Name: "新声纹", SourceRefID: "cv_1"},
	}
	cards := []DigitalAsset{card, card}
	calls := 0
	err := HydrateCharacterCards(cards, func(ids []string) (CharacterCardBindings, error) {
		calls++
		require.Equal(t, []string{"da_ct_x", "da_dh_x", "da_v_x"}, ids)
		return visible, nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	b := cards[0].CharacterCard
	require.Equal(t, 100, b.Completeness.Score)
	require.Equal(t, "@林雾", b.MentionToken)
	require.Contains(t, b.PromptSnippet, "白发")
	require.Len(t, b.ReferenceImages, 4)
	require.Equal(t, "asset://da_cc_a#portrait", b.CoverMedia.AssetURI)
	require.Equal(t, int64(2), b.ReferenceImages[1].ItemID)
	require.Equal(t, "turnaround", b.ReferenceImages[2].SourceKind)
	require.Equal(t, "/api/v1/assets/da_ct_x/items/5/content", b.ReferenceImages[2].ContentPath)
	require.Equal(t, "asset://da_dh_x#plate_video", b.PlateVideo.AssetURI)
	require.Equal(t, "custom_voice", b.Voice.Source)
	require.Equal(t, "cv_1", b.Voice.VoiceID)
	require.Equal(t, "低声", b.Voice.StyleInstruction)
	require.Equal(t, "新声纹", b.Asset.Spec["bound_voice_name"])
	require.False(t, b.Asset.CanManage)
	require.Equal(t, "private-key", cards[0].Items[0].StorageKey)
	require.Equal(t, "cv_stale", card.Spec["bound_voice_id"])
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "storage_key")
	require.NotContains(t, string(raw), "private-")
	denied := []DigitalAsset{card}
	err = HydrateCharacterCards(denied, func([]string) (CharacterCardBindings, error) {
		return CharacterCardBindings{"da_ct_x": {PublicID: "da_ct_x", AssetType: DigitalAssetTypeVoice}}, nil
	})
	require.NoError(t, err)
	b = denied[0].CharacterCard
	require.ElementsMatch(t, []string{"turnaround_inaccessible", "plate_inaccessible", "voice_inaccessible"}, b.MissingBindings)
	require.False(t, b.Voice.Accessible)
	require.Nil(t, b.PlateVideo)
	require.Len(t, b.ReferenceImages, 2)
	require.Equal(t, 40, b.Completeness.Score)
	raw, err = json.Marshal(b)
	require.NoError(t, err)
	for _, private := range []string{"da_ct_x", "da_v_x", "da_dh_x", "cv_stale", "旧声纹", "private-key", "nested-secret"} {
		require.NotContains(t, string(raw), private)
	}
	require.NotContains(t, denied[0].Spec, "bound_voice_id")
	dbErr := errors.New("query failed")
	require.ErrorIs(t, HydrateCharacterCards([]DigitalAsset{card}, func([]string) (CharacterCardBindings, error) { return nil, dbErr }), dbErr)
}

func TestCharacterCardEmptyPresetAndUnverified(t *testing.T) {
	for _, tc := range []struct {
		id, source string
		score      int
	}{
		{"", "", 0}, {"Cherry", "system_preset", 20}, {"unknown", "unverified", 0}, {"cv_denied", "unverified", 0},
	} {
		s, err := NormalizeCharacterCardSpec("A", map[string]any{"bound_voice_id": tc.id})
		require.NoError(t, err)
		b := BuildCharacterCardBundle(DigitalAsset{Name: "A"}, s, nil)
		require.NotNil(t, b.StyleTags)
		require.NotNil(t, b.ReferenceImages)
		require.Equal(t, tc.score, b.Completeness.Score)
		if tc.id == "" {
			require.Nil(t, b.Voice)
		} else {
			require.Equal(t, tc.source, b.Voice.Source)
			require.Equal(t, tc.score > 0, b.Voice.Accessible)
		}
		if tc.id == "cv_denied" {
			require.Empty(t, b.Voice.VoiceID)
			require.Equal(t, []string{"voice_inaccessible"}, b.MissingBindings)
		}
	}
}

func TestCharacterCardReferenceSelection(t *testing.T) {
	card := DigitalAsset{PublicID: "da_cc_1", AssetType: DigitalAssetTypeCharacterCard, Name: "角色",
		Items: []DigitalAssetItem{
			{ID: 1, Slot: "portrait", MimeType: "image/png", StorageKey: "self"},
			{ID: 2, Slot: "plate_video", MimeType: "video/mp4", StorageKey: "self-video"},
			{ID: 3, Slot: "sheet", MimeType: "image/png", StorageKey: "self-sheet"},
		},
	}
	s, err := NormalizeCharacterCardSpec(card.Name, map[string]any{
		"bound_plate_asset_id":    "da_dh_1",
		"default_reference_slots": []string{"sheet", "portrait", "sheet", "front"},
	})
	require.NoError(t, err)
	visible := CharacterCardBindings{"da_dh_1": {PublicID: "da_dh_1", AssetType: DigitalAssetTypeDigitalHumanPlate,
		Items: []DigitalAssetItem{
			{ID: 4, Slot: "plate_video", MimeType: "video/mp4", StorageKey: "plate-video"},
			{ID: 5, Slot: "cover_frame", MimeType: "image/png", StorageKey: "cover"},
			{ID: 6, Slot: "portrait_image", MimeType: "image/png", StorageKey: "portrait"},
		},
	}}
	b := BuildCharacterCardBundle(card, s, visible)
	require.Len(t, b.ReferenceImages, 2)
	require.Equal(t, "sheet", b.ReferenceImages[0].Slot)
	require.Equal(t, "portrait", b.ReferenceImages[1].Slot)
	require.Equal(t, "self", b.CoverMedia.SourceKind)
	require.Equal(t, "self", b.PlateVideo.SourceKind)
	require.Equal(t, 60, b.Completeness.Score)
	card.Items = nil
	b = BuildCharacterCardBundle(card, s, visible)
	require.Len(t, b.ReferenceImages, 1)
	require.Equal(t, "asset://da_dh_1#portrait_image", b.CoverMedia.AssetURI)
	require.Equal(t, "plate", b.PlateVideo.SourceKind)
	require.Equal(t, 40, b.Completeness.Score)
}
