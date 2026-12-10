package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAudioWalletDefaultsAndValidation(t *testing.T) {
	var w AudioStudioWalletConfig
	require.NoError(t, json.Unmarshal([]byte(`{"group_id":2,"account_ids":[8,4]}`), &w))
	n, e := w.normalized()
	require.NoError(t, e)
	require.Equal(t, []int64{4, 8}, n.AccountIDs)
	require.Equal(t, 1, n.MaxVoicesPerUser)
	var legacy AudioStudioWalletConfig
	require.NoError(t, json.Unmarshal([]byte(`{"max_voices_per_user":5}`), &legacy))
	require.Equal(t, 5, legacy.MaxVoicesPerUser)
	require.Equal(t, 800, n.AccountVoiceSoftLimit)
	require.Equal(t, "USD", n.VoiceEnrollmentCurrency)
	for _, change := range []func(*AudioStudioWalletConfig){func(w *AudioStudioWalletConfig) { w.VoiceEnrollmentPrice = -1 }, func(w *AudioStudioWalletConfig) { w.AccountIDs = []int64{1, 1} }, func(w *AudioStudioWalletConfig) { w.AccountVoiceSoftLimit = 1001 }, func(w *AudioStudioWalletConfig) { w.MaxVoicesPerUser = 0 }, func(w *AudioStudioWalletConfig) { w.VoiceEnrollmentCurrency = "EUR" }} {
		bad := w
		change(&bad)
		_, err := bad.normalized()
		require.ErrorIs(t, err, ErrAudioWalletConfig)
	}
}
func TestAudioFundingClassification(t *testing.T) {
	for _, kind := range []string{"tts", "audio", "voice_enrollment", "video", "image", "token", "future_non_llm_media"} {
		cmd := UsageBillingCommand{MediaType: kind}
		cmd.Normalize()
		require.Equal(t, kind != "image" && kind != "token", cmd.DisallowBonusBalance)
	}
}
func TestAudioLedgerUnauthenticatable(t *testing.T) {
	s := new(APIKeyService)
	raw := AudioLedgerPrefix + "test"
	_, e := s.GetByKey(t.Context(), raw)
	require.ErrorIs(t, e, ErrAPIKeyNotFound)
	_, e = s.ResolvePlainStudioAgentKey(t.Context(), "image", raw, 0)
	require.ErrorIs(t, e, ErrStudioAgentInvalid)
	require.Error(t, s.ValidateCustomKey(raw))
}

func TestAudioPolicyAcceptsLegacySnapshotsAndAudioUnits(t *testing.T) {
	snapshot, err := decodeMediaStudioPolicy(`{"image":{"gpt-image-2":{"disabled":true}},"video":{}}`)
	require.NoError(t, err)
	require.True(t, snapshot.Models.Model(MediaStudioImage, "gpt-image-2").Disabled)
	require.False(t, snapshot.Models.Model(MediaStudioAudio, "tts-1").Disabled)
	for kind, unit := range map[MediaStudioKind]MediaStudioPriceUnit{MediaStudioAudio: "million_chars", MediaStudioVoiceClone: "enrollment"} {
		price := MediaStudioOfficialPrice{Amount: 1, Currency: "USD", SourceName: "Test", SourceURL: "https://example.test/price", VerifiedOn: "2026-12-01", Unit: unit}
		change := MediaStudioPolicyChange{Kind: kind, Model: "qwen3-tts-vc", Policy: MediaStudioModelPolicy{Disabled: true, OfficialPrices: map[string]MediaStudioOfficialPrice{"default": price}}}
		require.True(t, change.valid())
		price.Unit = MediaStudioPerImage
		change.Policy.OfficialPrices["default"] = price
		require.False(t, change.valid())
	}
}
