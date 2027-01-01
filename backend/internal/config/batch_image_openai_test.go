package config

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBatchImageOpenAIBatchConfig(t *testing.T) {
	resetViperWithJWTSecret(t)
	c, err := Load()
	require.NoError(t, err)
	b := c.BatchImage
	require.False(t, b.OpenAIBatchEnabled)
	require.True(t, b.OpenAIBatchSubmitEnabled == nil || *b.OpenAIBatchSubmitEnabled)
	require.Equal(t, DefaultOpenAIBatchModels(), b.OpenAIBatchModels)
	require.Equal(t, "prod", b.OpenAIBatchEnv)
	require.Equal(t, 1.0, b.OpenAIBatchUserDiscountMultiplier)
	require.Equal(t, 500, b.OpenAIBatchMaxItemsPerJob1K)
	require.Equal(t, 5, b.OpenAIBatchMaxInflightPerAccount)
	require.Equal(t, 48, b.OpenAIBatchOrphanFileRetentionHours)
	require.Equal(t, 1, b.OpenAIBatchHighResolutionFinalizeConcurrency)
	t.Setenv("BATCH_IMAGE_OPENAI_BATCH_SUBMIT_ENABLED", "false")
	t.Setenv("BATCH_IMAGE_OPENAI_BATCH_ENV", " Test/Blue ")
	t.Setenv("BATCH_IMAGE_OPENAI_BATCH_MAX_ITEMS_PER_JOB_1K", "100000")
	c, err = Load()
	require.NoError(t, err)
	require.False(t, *c.BatchImage.OpenAIBatchSubmitEnabled)
	require.Equal(t, "test_blue", c.BatchImage.OpenAIBatchEnv)
	require.Equal(t, 50000, c.BatchImage.OpenAIBatchMaxItemsPerJob1K)
	t.Setenv("BATCH_IMAGE_OPENAI_BATCH_BASE_URL", "https://api.openai.com.evil")
	_, err = Load()
	require.Error(t, err)
}
