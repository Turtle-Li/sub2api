package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestGeneratePromptShortTitle(t *testing.T) {
	tests := []struct {
		name     string
		prompt   string
		contains string
		excludes string
	}{
		{
			name:     "strips lead boilerplate and keeps subject",
			prompt:   "顶级电影级质感，暴雨深夜的紫禁红墙长廊里，玄衣皇子撑油纸伞缓步前行。",
			contains: "暴雨深夜的紫禁红墙长廊",
			excludes: "顶级电影级质感",
		},
		{
			name:     "strips storyboard timecode prefix",
			prompt:   "0到6秒：胖橘猫戴着白色厨师帽在复古中式厨房颠勺炒黄金蛋炒饭，锅气腾腾。",
			contains: "胖橘猫戴着白色厨师帽",
			excludes: "0到6秒",
		},
		{
			name:     "handles english prompt cleanly without mid-word cut",
			prompt:   "Shot 1: A cyberpunk samurai walking through a neon rain alley in Tokyo at midnight, 4k, ultra detailed, cinematic lighting",
			contains: "cyberpunk samurai",
			excludes: "4k",
		},
		{
			name:     "handles simple short chinese prompt",
			prompt:   "橘子海日落电车缓缓驶向星河",
			contains: "橘子海日落电车缓缓驶向星河",
		},
		{
			name:   "empty prompt returns empty",
			prompt: "   \n\t  ",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := GeneratePromptShortTitle(tc.prompt, DefaultPromptTitleMaxRunes)
			if tc.contains == "" {
				require.Empty(t, got)
				return
			}
			require.Contains(t, got, tc.contains)
			if tc.excludes != "" {
				require.NotContains(t, strings.ToLower(got), strings.ToLower(tc.excludes))
			}
			require.LessOrEqual(t, utf8.RuneCountInString(got), 40)
		})
	}
}

func TestTrimVideoPromptSummary(t *testing.T) {
	require.Empty(t, TrimVideoPromptSummary("  \r\n "))
	long := strings.Repeat("画", MaxVideoPromptSummaryRunes+100)
	trimmed := TrimVideoPromptSummary(long)
	require.Equal(t, MaxVideoPromptSummaryRunes, utf8.RuneCountInString(trimmed))
}
