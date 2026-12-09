//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func projectSelection(groups []CanvasDirectorCatalogGroupRef, sel []CanvasDirectorCatalogGroupSelection) map[int64][]string {
	out := make(map[int64][]string, len(sel))
	for _, s := range sel {
		g := groups[s.GroupIndex]
		models := make([]string, len(s.ModelIndices))
		for i, mi := range s.ModelIndices {
			models[i] = g.Models[mi]
		}
		out[g.GroupID] = models
	}
	return out
}

func selectedGroupIDs(groups []CanvasDirectorCatalogGroupRef, sel []CanvasDirectorCatalogGroupSelection) []int64 {
	ids := make([]int64, len(sel))
	for i, s := range sel {
		ids[i] = groups[s.GroupIndex].GroupID
	}
	return ids
}

func TestSelectCanvasDirectorLatestModelsKeepsTopTwoGenerationsAndPutsGPTFirst(t *testing.T) {
	groups := []CanvasDirectorCatalogGroupRef{
		{
			GroupID:        17,
			Name:           "DeepSeek",
			Platform:       PlatformDeepseek,
			RateMultiplier: 0.2,
			Models: []string{
				"deepseek-chat",
				"deepseek-r1",
				"deepseek-v3.2",
				"deepseek-v4-flash",
				"deepseek-v4-pro",
				"deepseek-v4-pro-0813",
				"deepseek-v4.1-flash",
			},
		},
		{
			GroupID:        20,
			Name:           "Gemini",
			Platform:       PlatformGemini,
			RateMultiplier: 0.5,
			Models: []string{
				"gemini-2.0-flash",
				"gemini-2.5-flash",
				"gemini-3-flash",
				"gemini-3.1-pro-preview",
				"gemini-3.6-flash",
				"gemini-3.7-flash",
				"gemini-3.8-flash",
				"gemini-3.8-flash-high",
				"gemini-3.8-flash-tiered",
				"gemini-4-argon",
				"gemini-4-argon-cyber-permissive",
				"gemini-4-carbon",
				"gemini-4-neon",
			},
		},
		{
			GroupID:        12,
			Name:           "Claude",
			Platform:       PlatformAnthropic,
			RateMultiplier: 1.0,
			Models: []string{
				"claude-3-7-sonnet-20250219",
				"claude-opus-4-20250514",
				"claude-opus-4-6",
				"claude-opus-4-8",
				"claude-sonnet-5",
				"claude-fable-5-1",
				"claude-fable-5-2",
				"claude-mythos-5-2",
				"claude-opus-5-5",
				"claude-opus-5-5-high",
				"claude-sonnet-5-5",
				"claude-haiku-5-5",
			},
		},
		{
			GroupID:        30,
			Name:           "Grok",
			Platform:       PlatformGrok,
			RateMultiplier: 0.8,
			Models: []string{
				"grok-3-mini",
				"grok-4.20-0309-reasoning",
				"grok-4.3",
				"grok-4.5",
				"grok-4.6",
				"grok-4.7",
				"grok-4.7-latest",
				"grok-4.7-fast",
			},
		},
		{
			GroupID:        6,
			Name:           "OpenAI 按量",
			Platform:       PlatformOpenAI,
			RateMultiplier: 0.9,
			Models: []string{
				"codex-auto-review",
				"gpt-3.5-turbo",
				"gpt-4o",
				"gpt-4.1",
				"o3",
				"o4-mini",
				"gpt-5",
				"gpt-5-search-api",
				"gpt-5.4",
				"gpt-5.4-2026-03-05",
				"gpt-5.6-sol",
				"gpt-6-astra",
				"gpt-6.1-terra",
				"gpt-6.1-sol",
				"gpt-6.2-sol",
				"gpt-6.2-astra",
			},
		},
		{
			GroupID:        40,
			Name:           "GLM",
			Platform:       PlatformZhipu,
			RateMultiplier: 0.3,
			Models: []string{
				"glm-4-32b",
				"glm-4.7",
				"glm-5",
				"glm-5.3-flash",
				"glm-5.4",
			},
		},
		{
			GroupID:        41,
			Name:           "Kimi",
			Platform:       PlatformKimi,
			RateMultiplier: 0.3,
			Models: []string{
				"kimi-k2.5",
				"kimi-k2.8-preview",
				"kimi-k3",
				"kimi-k3.1-pro",
			},
		},
		{
			GroupID:        42,
			Name:           "MiniMax",
			Platform:       PlatformMiniMax,
			RateMultiplier: 0.3,
			Models: []string{
				"minimax-m2.5",
				"minimax-m2.7",
				"minimax-m3",
				"minimax-m3.1-flash",
				"minimax-m4",
			},
		},
	}

	sel := SelectCanvasDirectorLatestModels(groups)
	// GPT/OpenAI must be first, followed by Claude -> Gemini -> Grok -> DeepSeek -> GLM -> Kimi -> MiniMax.
	require.Equal(t, []int64{6, 12, 20, 30, 17, 40, 41, 42}, selectedGroupIDs(groups, sel))

	byGroup := projectSelection(groups, sel)
	require.Equal(t, []string{
		"gpt-6.2-astra",
		"gpt-6.2-sol",
		"gpt-6.1-sol",
		"gpt-6.1-terra",
	}, byGroup[6])
	require.Equal(t, []string{
		"claude-sonnet-5-5",
		"claude-opus-5-5",
		"claude-haiku-5-5",
		"claude-fable-5-2",
		"claude-mythos-5-2",
	}, byGroup[12])
	require.Equal(t, []string{
		"gemini-4-neon",
		"gemini-4-carbon",
		"gemini-4-argon",
		"gemini-3.8-flash",
	}, byGroup[20])
	// grok-4.20 must be treated as 4.2 (< 4.6/4.7), and grok-4.7-latest folded when grok-4.7 exists.
	require.Equal(t, []string{
		"grok-4.7",
		"grok-4.7-fast",
		"grok-4.6",
	}, byGroup[30])
	// deepseek-v4-pro-0813 folded when deepseek-v4-pro exists; older v3.2/r1/unversioned deepseek-chat retired.
	require.Equal(t, []string{
		"deepseek-v4.1-flash",
		"deepseek-v4-pro",
		"deepseek-v4-flash",
	}, byGroup[17])
	require.Equal(t, []string{"glm-5.4", "glm-5.3-flash"}, byGroup[40])
	require.Equal(t, []string{"kimi-k3.1-pro", "kimi-k3"}, byGroup[41])
	require.Equal(t, []string{"minimax-m4", "minimax-m3.1-flash"}, byGroup[42])
}

func TestSelectCanvasDirectorLatestModelsPreservesOnlyExposedVariantsAndUnversionedAliases(t *testing.T) {
	groups := []CanvasDirectorCatalogGroupRef{
		{
			GroupID:  1,
			Name:     "Antigravity",
			Platform: PlatformAntigravity,
			Models: []string{
				"gemini-3.1-pro-preview",
				"gemini-4-argon-high",
				"gemini-4-argon-low",
			},
		},
		{
			GroupID:  2,
			Name:     "DeepSeek Official",
			Platform: PlatformDeepseek,
			Models: []string{
				"deepseek-chat",
				"deepseek-reasoner",
			},
		},
		{
			GroupID:  3,
			Name:     "Composite Mix",
			Platform: PlatformComposite,
			Models: []string{
				"claude-sonnet-4-6",
				"gpt-5.6-sol",
				"gpt-6-astra",
				"gpt-4o",
			},
		},
	}

	sel := SelectCanvasDirectorLatestModels(groups)
	// Composite group contains GPT models so it sorts above Antigravity and DeepSeek.
	require.Equal(t, []int64{3, 1, 2}, selectedGroupIDs(groups, sel))

	byGroup := projectSelection(groups, sel)
	// Inside composite group, GPT models sort first, and only latest 2 GPT generations (6.0 & 5.6) remain.
	require.Equal(t, []string{"gpt-6-astra", "gpt-5.6-sol", "claude-sonnet-4-6"}, byGroup[3])
	// Without a bare gemini-4-argon, its high/low variants must NOT be dropped.
	require.Equal(t, []string{"gemini-4-argon-high", "gemini-4-argon-low", "gemini-3.1-pro-preview"}, byGroup[1])
	// Without versioned deepseek models, deepseek-chat and deepseek-reasoner stay intact.
	require.Equal(t, []string{"deepseek-reasoner", "deepseek-chat"}, byGroup[2])
}

func TestSelectCanvasDirectorLatestModelsDropsStaleOnlyDuplicateGroup(t *testing.T) {
	groups := []CanvasDirectorCatalogGroupRef{
		{
			GroupID:  1,
			Name:     "Legacy GPT",
			Platform: PlatformOpenAI,
			Models:   []string{"gpt-4o", "gpt-5.2"},
		},
		{
			GroupID:  2,
			Name:     "Current GPT",
			Platform: PlatformOpenAI,
			Models:   []string{"gpt-6.2-sol", "gpt-6.1-sol", "gpt-5.4"},
		},
	}

	sel := SelectCanvasDirectorLatestModels(groups)
	require.Equal(t, []int64{2}, selectedGroupIDs(groups, sel))
	byGroup := projectSelection(groups, sel)
	require.Equal(t, []string{"gpt-6.2-sol", "gpt-6.1-sol"}, byGroup[2])
}
