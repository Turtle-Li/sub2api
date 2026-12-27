package service

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCharacterCardResolveBudget(t *testing.T) {
	var cards []*CharacterCardBundle
	for _, id := range []string{"a", "b", "c", "d"} {
		b := BuildCharacterCardBundle(DigitalAsset{PublicID: "da_cc_" + id, Name: "禁拼卡名"}, CharacterCardSpec{Handle: id, AppearancePrompt: strings.Repeat("白发", 600), DefaultReferenceSlots: []string{"portrait"}}, nil)
		require.NotContains(t, b.PromptSnippet, "禁拼卡名")
		b.ReferenceImages = []CharacterCardMediaRef{{Slot: "portrait", ItemID: 1, SourceAssetID: b.Asset.PublicID, AssetURI: "asset://" + b.Asset.PublicID + "#portrait"}}
		cards = append(cards, b)
	}
	p := buildCharacterPlan(CharacterResolveRequest{Target: "image"}, cards)
	require.True(t, p.Merged.PromptTruncated)
	require.LessOrEqual(t, p.Merged.PromptBytes, 8192)
	require.True(t, utf8.ValidString(p.Merged.PromptPrefix))
	require.Contains(t, p.Merged.PromptPrefix, "[@d](图4)")
	require.LessOrEqual(t, utf8.RuneCountInString(p.Characters[0].Prompt.Short), 120)
}
