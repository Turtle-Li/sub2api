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
	t.Setenv("GALLERY_ENABLED", "false")
	t.Setenv("GALLERY_REPORT_HIDE_THRESHOLD", "5")
	t.Setenv("GALLERY_R2_ACCOUNT_ID", "test-account")
	cfg, err = Load()
	require.NoError(t, err)
	require.False(t, cfg.Gallery.Enabled)
	require.Equal(t, 5, cfg.Gallery.ReportHideThreshold)
	require.Equal(t, "test-account", cfg.Gallery.R2AccountID)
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
