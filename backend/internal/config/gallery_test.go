package config

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGalleryDefaultsAndEnv(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.Gallery.Enabled)
	require.Equal(t, "https://gallery-cdn.ttapi.cloud", cfg.Gallery.PublicBaseURL)
	require.Equal(t, "ttapi-gallery", cfg.Gallery.R2Bucket)
	require.Equal(t, "dynamic_dual", cfg.Gallery.WatermarkMode)
	require.Equal(t, 3, cfg.Gallery.ReportHideThreshold)
	require.Equal(t, "v1", cfg.Gallery.GuidelineVersion)
	require.True(t, cfg.Gallery.SeedLikeEnabled)
	require.Equal(t, 120, cfg.Gallery.SeedLikeDailyCap)
	require.Equal(t, 45, cfg.Gallery.SeedLikePerItemCap)
	t.Setenv("GALLERY_ENABLED", "false")
	t.Setenv("GALLERY_REPORT_HIDE_THRESHOLD", "5")
	t.Setenv("GALLERY_R2_ACCOUNT_ID", "test-account")
	t.Setenv("GALLERY_SEED_LIKE_ENABLED", "false")
	t.Setenv("GALLERY_SEED_LIKE_DAILY_CAP", "80")
	t.Setenv("GALLERY_SEED_LIKE_PER_ITEM_CAP", "30")
	cfg, err = Load()
	require.NoError(t, err)
	require.False(t, cfg.Gallery.Enabled)
	require.Equal(t, 5, cfg.Gallery.ReportHideThreshold)
	require.Equal(t, "test-account", cfg.Gallery.R2AccountID)
	require.False(t, cfg.Gallery.SeedLikeEnabled)
	require.Equal(t, 80, cfg.Gallery.SeedLikeDailyCap)
	require.Equal(t, 30, cfg.Gallery.SeedLikePerItemCap)
}

func TestGalleryConfigOmitsR2CredentialsFromJSON(t *testing.T) {
	cfg := GalleryConfig{
		R2Bucket:          "gallery-test",
		R2AccessKeyID:     "test-access-id",
		R2SecretAccessKey: "test-secret",
	}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.Contains(t, string(data), cfg.R2Bucket)
	require.NotContains(t, string(data), cfg.R2AccessKeyID)
	require.NotContains(t, string(data), cfg.R2SecretAccessKey)
}
