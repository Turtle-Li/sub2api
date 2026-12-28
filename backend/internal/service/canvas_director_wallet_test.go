package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDirectorWalletConfigNormalizeAndValidation(t *testing.T) {
	var cfg CanvasDirectorWalletConfig
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"pricing_group_id":6,"account_ids":[270,267],"models":["gpt-5.4","gpt-5.4-mini","GPT-5.4"],"default_model":"gpt-5.4"}`), &cfg))
	norm, err := cfg.normalized()
	require.NoError(t, err)
	require.Equal(t, int64(6), norm.PricingGroupID)
	require.Equal(t, []int64{267, 270}, norm.AccountIDs)
	require.Equal(t, []string{"gpt-5.4", "gpt-5.4-mini"}, norm.Models)
	require.Equal(t, "gpt-5.4", norm.DefaultModel)

	// Invalid cases
	for _, mutate := range []func(*CanvasDirectorWalletConfig){
		func(c *CanvasDirectorWalletConfig) { c.PricingGroupID = 0 },
		func(c *CanvasDirectorWalletConfig) { c.AccountIDs = nil },
		func(c *CanvasDirectorWalletConfig) { c.AccountIDs = []int64{267, 267} },
		func(c *CanvasDirectorWalletConfig) { c.AccountIDs = []int64{-1} },
		func(c *CanvasDirectorWalletConfig) { c.DefaultModel = "gpt-4.1" },
		func(c *CanvasDirectorWalletConfig) { c.Models = []string{"gpt-5.3-codex"} },
	} {
		bad := cfg
		bad.AccountIDs = append([]int64(nil), cfg.AccountIDs...)
		bad.Models = append([]string(nil), cfg.Models...)
		mutate(&bad)
		_, err := bad.normalized()
		require.ErrorIs(t, err, ErrDirectorWalletConfig)
	}
}

func TestIsDirectorWalletTextModel(t *testing.T) {
	allowed := []string{"gpt-5.6", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.2", "gpt-4.1", "gpt-4o", "o3", "o4-mini"}
	for _, m := range allowed {
		require.True(t, IsDirectorWalletTextModel(m), "expected %s to be allowed", m)
	}
	rejected := []string{
		"", "gpt-5.3-codex", "gpt-5.2-codex", "gpt-image-2.6-flare", "gpt-image-1.5",
		"gpt-4o-mini-tts", "tts-1", "whisper-1", "text-embedding-3-large",
		"sora-2", "omni-moderation-latest", "gpt-4o-realtime-preview", "gpt-4o-audio-preview",
	}
	for _, m := range rejected {
		require.False(t, IsDirectorWalletTextModel(m), "expected %s to be rejected", m)
	}
}

func TestDirectorWalletNewestModelRanking(t *testing.T) {
	p56 := parseCanvasDirectorModelInfo("gpt-5.6", PlatformOpenAI)
	p54 := parseCanvasDirectorModelInfo("gpt-5.4", PlatformOpenAI)
	p54Mini := parseCanvasDirectorModelInfo("gpt-5.4-mini", PlatformOpenAI)
	p41 := parseCanvasDirectorModelInfo("gpt-4.1", PlatformOpenAI)
	require.Less(t, compareCanvasDirectorGenerationDesc(p56.generation, p54.generation), 0)
	require.Less(t, compareCanvasDirectorGenerationDesc(p54.generation, p41.generation), 0)
	require.Less(t, p54.variantRank, p54Mini.variantRank)
}

func TestDirectorLedgerUnauthenticatable(t *testing.T) {
	s := new(APIKeyService)
	raw := DirectorLedgerPrefix + "test"
	_, err := s.GetByKey(t.Context(), raw)
	require.ErrorIs(t, err, ErrAPIKeyNotFound)
	_, err = s.ResolvePlainStudioAgentKey(t.Context(), "image", raw, 0)
	require.ErrorIs(t, err, ErrStudioAgentInvalid)
	require.Error(t, s.ValidateCustomKey(raw))
}

func TestEstimateDirectorQuoteUsesSyncedRateAndPermanentFunding(t *testing.T) {
	wallet := &CanvasDirectorResolvedWallet{
		PricingGroup:            &Group{ID: 6, Name: "按量", RateMultiplier: 0.3},
		EffectiveRateMultiplier: 0.3,
		Currency:                "CNY",
		DefaultModel:            "gpt-5.4",
		Models: []CanvasDirectorWalletModel{
			{
				ID:                    "gpt-5.4",
				InputPricePer1M:       5.4,
				CachedInputPricePer1M: 0.54,
				OutputPricePer1M:      32.4,
				Currency:              "CNY",
				Recommended:           true,
			},
		},
	}
	gw := &OpenAIGatewayService{}
	quote, err := gw.EstimateDirectorQuote(wallet, "", CanvasDirectorModeStoryboard, "system", "赛博朋克雨夜追逐", 0)
	require.NoError(t, err)
	require.Equal(t, "gpt-5.4", quote.Model)
	require.Equal(t, "permanent_balance_only", quote.FundingSource)
	require.False(t, quote.BonusBalanceAllowed)
	require.Equal(t, 0.3, quote.RateMultiplier)
	require.Equal(t, "CNY", quote.Currency)
	require.Equal(t, 6000, quote.EstimatedMaxOutputTokens)
	require.Greater(t, quote.EstimatedMaxCost, quote.EstimatedMinCost)
	require.Greater(t, quote.EstimatedMinCost, 0.0)
	require.True(t, quote.DryRun)
}

func TestScrubDirectorContextText(t *testing.T) {
	raw := "主角手持 https://secret.example/img?sig=abc 密码 token=abc123456 sk-abcdefghijklmno123456 Bearer mysecrettoken123456"
	clean := ScrubDirectorContextText(raw, 500)
	require.NotContains(t, clean, "secret.example")
	require.NotContains(t, clean, "sk-abcdefghijklmno123456")
	require.NotContains(t, clean, "mysecrettoken123456")
	require.NotContains(t, clean, "abc123456")
	require.Contains(t, clean, "主角手持")
}

func TestBuildAndParseDirectorStoryboard(t *testing.T) {
	board := &CreativeCanvas{
		CanvasSummary: CanvasSummary{
			ID:       "11111111-1111-4111-8111-111111111111",
			Title:    "雨夜追逐",
			Revision: 3,
		},
		Document: CanvasDocument{
			Nodes: []CanvasNode{
				{ID: "22222222-2222-4222-8222-222222222222", Kind: "note", Title: "主角设定", Prompt: "黑色风衣侦探，冷蓝霓虹光"},
			},
		},
	}
	sysPrompt, userPrompt, err := BuildDirectorPrompt(CanvasDirectorRunInput{
		Mode:      CanvasDirectorModeStoryboard,
		Prompt:    "暴雨霓虹夜巷发现发光怀表",
		Preset:    "cinematic",
		ShotCount: 3,
	}, board)
	require.NoError(t, err)
	require.Contains(t, sysPrompt, "精确输出 3 个分镜")
	require.Contains(t, sysPrompt, "黑色风衣侦探")
	require.Contains(t, userPrompt, "暴雨霓虹夜巷发现发光怀表")

	rawJSON := "```json\n" + `{
  "title": "雨夜怀表",
  "group_color": "teal",
  "anchors": [
    {"key": "char_1", "title": "主角 · 林默", "content": "黑风衣短发侦探，冷蓝霓虹反光", "color": "amber"}
  ],
  "shots": [
    {"title": "镜 1 · 霓虹雨巷", "prompt": "全景缓慢推近，暴雨冲刷霓虹夜巷，黑风衣侦探低头拾起金色怀表", "narration": "午夜的雨，总是藏着不该被发现的秘密。", "continuity": "continue_prev", "anchor_keys": ["char_1"]},
    {"title": "镜 2 · 怀表亮起", "prompt": "特写镜头，金色怀表表盖弹开，蓝白光束照亮侦探眼眸", "narration": "指针逆转的那一刻，整座城市突然安静了。", "continuity": "continue_prev", "anchor_keys": ["char_1"]}
  ],
  "packaging": {
    "aspect_ratio": "16:9",
    "bgm_mood": "noir-tension",
    "bgm_preset_tag": "suspense-twist",
    "bgm_prompt": "dark rain noir synth tension",
    "climax_shot_index": 1,
    "subtitle_style": "cinematic",
    "outro_title": "雨夜怀表",
    "outro_subtitle": "时间从未停止"
  }
}` + "\n```"

	parsed, err := ParseDirectorStoryboardBlueprint(rawJSON, DirectorStoryboardParseOptions{Revision: 3})
	require.NoError(t, err)
	require.Equal(t, "雨夜怀表", parsed.Blueprint.Title)
	require.Len(t, parsed.Blueprint.Shots, 2)
	// First shot is always normalized to root
	require.Equal(t, "root", parsed.Blueprint.Shots[0].Continuity)
	require.Equal(t, "continue_prev", parsed.Blueprint.Shots[1].Continuity)
	require.Equal(t, CanvasAudioVersion, parsed.StoryboardRequest.GraphVersion)
	require.Equal(t, int64(3), parsed.StoryboardRequest.Revision)
	require.NotNil(t, parsed.StoryboardRequest.Assembly)
	require.Equal(t, "16:9", parsed.StoryboardRequest.Assembly.AspectRatio)
	require.NotNil(t, parsed.StoryboardRequest.Assembly.BGM)
	require.Equal(t, "noir-tension", parsed.StoryboardRequest.Assembly.BGM.PresetID)
}

func TestParseDirectorOptimizeAndResponsesExtraction(t *testing.T) {
	out := ParseDirectorOptimizeOutput("```json\n{\"optimized_prompt\":\"超特写缓推镜头，浓缩咖啡液落入陶瓷杯\",\"summary\":\"强化运镜与材质细节\",\"changes\":[\"增加景别\",\"细化光影\"]}\n```")
	require.Equal(t, "超特写缓推镜头，浓缩咖啡液落入陶瓷杯", out.OptimizedPrompt)
	require.Equal(t, "强化运镜与材质细节", out.Summary)
	require.Len(t, out.Changes, 2)

	plain := ParseDirectorOptimizeOutput("广角低机位跟拍，夕阳洒在海岸公路")
	require.Equal(t, "广角低机位跟拍，夕阳洒在海岸公路", plain.OptimizedPrompt)

	text, id, err := ExtractOpenAIResponsesText([]byte(`{"id":"resp_123","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello world"}]}]}`))
	require.NoError(t, err)
	require.Equal(t, "resp_123", id)
	require.Equal(t, "hello world", text)

	sse := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_sse_1"}}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"你好"}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"导演"}`,
		``,
	}, "\n")
	text, id, err = ExtractOpenAIResponsesText([]byte(sse))
	require.NoError(t, err)
	require.Equal(t, "resp_sse_1", id)
	require.Equal(t, "你好导演", text)
}

func TestSortPlaygroundModelsLatestFirst(t *testing.T) {
	gptNames := []string{"gpt-5.4", "gpt-5.4-mini", "gpt-6.2-sol", "gpt-6.3-astra"}
	gptOrder := SortPlaygroundModelsLatestFirst(PlatformOpenAI, gptNames)
	require.Equal(t, "gpt-6.3-astra", gptNames[gptOrder[0]])
	require.Equal(t, "gpt-6.2-sol", gptNames[gptOrder[1]])

	geminiNeonNames := []string{"gemini-3.1-pro", "gemini-3.8-flash", "gemini-4-carbon", "gemini-4-argon", "gemini-4-neon"}
	geminiNeonOrder := SortPlaygroundModelsLatestFirst(PlatformGemini, geminiNeonNames)
	require.Equal(t, "gemini-4-neon", geminiNeonNames[geminiNeonOrder[0]])
	require.Equal(t, "gemini-4-carbon", geminiNeonNames[geminiNeonOrder[1]])

	claudeNames := []string{"claude-sonnet-4-6", "claude-opus-4-6", "claude-sonnet-5-6"}
	claudeOrder := SortPlaygroundModelsLatestFirst(PlatformAnthropic, claudeNames)
	require.Equal(t, "claude-sonnet-5-6", claudeNames[claudeOrder[0]])
}
