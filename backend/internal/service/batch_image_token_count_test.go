//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBatchImageOutputTokenCountGemini25SupportsUpscaledTiers(t *testing.T) {
	for _, model := range []string{
		"gemini-2.5-flash-image",
		"gemini-2.5-flash-image-preview",
		"models/gemini-2.5-flash-image",
	} {
		for _, size := range []string{"", "1K", "2K", "4K", "2k"} {
			tokens, ok := batchImageOutputTokenCount(model, size)
			require.True(t, ok, "model=%s size=%s should resolve token count", model, size)
			require.Equal(t, 1290, tokens, "model=%s size=%s", model, size)
		}
		_, ok := batchImageOutputTokenCount(model, "8K")
		require.False(t, ok, "model=%s unsupported tier should fail", model)
	}

	// gemini-3.1-flash-lite-image remains 1K-only.
	tokens, ok := batchImageOutputTokenCount("gemini-3.1-flash-lite-image", "1K")
	require.True(t, ok)
	require.Equal(t, 1120, tokens)
	_, ok = batchImageOutputTokenCount("gemini-3.1-flash-lite-image", "2K")
	require.False(t, ok)
	_, ok = batchImageOutputTokenCount("gemini-3.1-flash-lite-image", "4K")
	require.False(t, ok)

	// gemini-3-pro-image & gemini-3.1-flash-image stay unchanged.
	tokens, ok = batchImageOutputTokenCount("gemini-3-pro-image", "2K")
	require.True(t, ok)
	require.Equal(t, 1120, tokens)
	tokens, ok = batchImageOutputTokenCount("gemini-3-pro-image", "4K")
	require.True(t, ok)
	require.Equal(t, 2000, tokens)
	tokens, ok = batchImageOutputTokenCount("gemini-3.1-flash-image", "2K")
	require.True(t, ok)
	require.Equal(t, 1680, tokens)
}
