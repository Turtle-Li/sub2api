//go:build unit

package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadImageUpscaleFromEnv(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("IMAGE_UPSCALE_ENABLED", "true")
	t.Setenv("IMAGE_UPSCALE_ALIYUN_ENABLED", "true")
	t.Setenv("IMAGE_UPSCALE_BASE_URL", "https://upscale.example.com")
	t.Setenv("IMAGE_UPSCALE_API_KEY_VAULT_REF", "vault://secret/data/infrastructure/upscale#api_key")
	t.Setenv("IMAGE_UPSCALE_VAULT_AGENT_SOCKET", "/run/sub2api-upscale-vault/public.sock")
	t.Setenv("IMAGE_UPSCALE_MAX_CONCURRENT", "1")
	t.Setenv("IMAGE_UPSCALE_MAX_QUEUE", "8")

	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.ImageUpscale.Active())
	require.True(t, cfg.ImageUpscale.AliyunEnabled)
	require.Equal(t, "https://upscale.example.com", cfg.ImageUpscale.BaseURL)
	require.Equal(t, "vault://secret/data/infrastructure/upscale#api_key", cfg.ImageUpscale.APIKeyVaultRef)
	require.Equal(t, 1, cfg.ImageUpscale.MaxConcurrent)
	require.Equal(t, 8, cfg.ImageUpscale.MaxQueue)
}

func TestImageUpscaleRejectsRawOrUnboundedConfiguration(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	cfg.ImageUpscale = ImageUpscaleConfig{
		Enabled:               true,
		BaseURL:               "http://upscale.example.com",
		APIKeyVaultRef:        "vault://secret/data/infrastructure/upscale#api_key",
		VaultAgentSocket:      "/run/sub2api-upscale-vault/public.sock",
		RequestTimeoutSeconds: 30,
		JobTimeoutSeconds:     900,
		PollIntervalMillis:    500,
		RetryMax:              3,
		MaxConcurrent:         1,
		MaxQueue:              8,
		MaxResultBytes:        128 * 1024 * 1024,
	}
	require.ErrorContains(t, cfg.Validate(), "HTTPS origin")

	cfg.ImageUpscale.BaseURL = "https://upscale.example.com"
	cfg.ImageUpscale.MaxConcurrent = 3
	require.ErrorContains(t, cfg.Validate(), "between 1 and 2")
}

func TestLoadBatchImageCOSVaultReferencesFromEnv(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF", "vault://secret/data/sub2api/batch-cos#access_key_id")
	t.Setenv("BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF", "vault://secret/data/sub2api/batch-cos#secret_access_key")
	t.Setenv("BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET", "/run/sub2api-upscale-vault/public.sock")

	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, "vault://secret/data/sub2api/batch-cos#access_key_id", cfg.BatchImage.DeliveryCOSAccessKeyVaultRef)
	require.Equal(t, "vault://secret/data/sub2api/batch-cos#secret_access_key", cfg.BatchImage.DeliveryCOSSecretAccessKeyVaultRef)
	require.Equal(t, "/run/sub2api-upscale-vault/public.sock", cfg.BatchImage.DeliveryCOSVaultAgentSocket)
}

func TestBatchImageCOSRejectsRawCredentials(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID", "legacy-access-key")
	t.Setenv("BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY", "legacy-secret-key")

	_, err := Load()
	require.ErrorContains(t, err, "raw COS credentials are not accepted")
}

func TestBatchImageCOSVaultReferencesRequireExactFieldsOnOnePath(t *testing.T) {
	validAccess := "vault://secret/data/sub2api/batch-cos#access_key_id"
	validSecret := "vault://secret/data/sub2api/batch-cos#secret_access_key"
	require.True(t, validBatchImageCOSVaultReferences(validAccess, validSecret))
	require.False(t, validBatchImageCOSVaultReferences(
		"vault://secret/data/sub2api/batch-cos#wrong",
		validSecret,
	))
	require.False(t, validBatchImageCOSVaultReferences(
		validAccess,
		"vault://secret/data/sub2api/other#secret_access_key",
	))
}

func TestAliyunFallbackIsOptInAndRequiresMini(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	require.False(t, cfg.ImageUpscale.AliyunEnabled)
	t.Setenv("IMAGE_UPSCALE_ALIYUN_ENABLED", "true")
	_, err = Load()
	require.ErrorContains(t, err, "requires image_upscale.enabled")
	t.Setenv("IMAGE_UPSCALE_ALIYUN_CREDENTIALS", "not-a-real-secret")
	_, err = Load()
	require.ErrorContains(t, err, "raw Aliyun credentials are not accepted")
	require.NotContains(t, err.Error(), "not-a-real-secret")
}

func TestAliyunHostSocketOnlyAcceptsFixedPath(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET", ImageUpscaleAliyunHostAgentSocket)
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, ImageUpscaleAliyunHostAgentSocket, cfg.ImageUpscale.AliyunAgentSocket)
	t.Setenv("IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET", "/tmp/other.sock")
	_, err = Load()
	require.ErrorContains(t, err, "must use the dedicated fixed host socket")
}

func TestImageUpscaleColabDefaultsAndEnv(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	require.False(t, cfg.ImageUpscale.ColabEnabled)
	require.True(t, cfg.ImageUpscale.ColabPreferForBatch)
	require.True(t, cfg.ImageUpscale.CentralDispatchEnabled)
	require.Equal(t, 32, cfg.ImageUpscale.CentralMaxQueue)
	require.Equal(t, 12, cfg.ImageUpscale.ColabMinSavingSeconds)
	require.Equal(t, 45, cfg.ImageUpscale.ColabRequestTimeoutSeconds)
	require.Equal(t, 2, cfg.ImageUpscale.ColabMaxConcurrent)
	require.Equal(t, 16, cfg.ImageUpscale.ColabMaxQueue)
	require.Equal(t, 90, cfg.ImageUpscale.ColabCooldownSeconds)

	t.Setenv("IMAGE_UPSCALE_COLAB_ENABLED", "true")
	_, err = Load()
	require.ErrorContains(t, err, "colab_enabled requires image_upscale.enabled")

	t.Setenv("IMAGE_UPSCALE_ENABLED", "true")
	t.Setenv("IMAGE_UPSCALE_BASE_URL", "https://mini.example.com")
	t.Setenv("IMAGE_UPSCALE_API_KEY_VAULT_REF", "vault://secret/data/test-mini#key")
	t.Setenv("IMAGE_UPSCALE_COLAB_BASE_URL", "https://scheduler.example.com:443")
	t.Setenv("IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF", "vault://secret/data/test-colab#token")
	t.Setenv("IMAGE_UPSCALE_COLAB_AGENT_SOCKET", ImageUpscaleColabHostAgentSocket)
	t.Setenv("IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS", "5")
	t.Setenv("IMAGE_UPSCALE_COLAB_MAX_CONCURRENT", "4")
	t.Setenv("IMAGE_UPSCALE_COLAB_MAX_QUEUE", "0")
	t.Setenv("IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS", "600")
	t.Setenv("IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH", "false")
	t.Setenv("IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED", "false")
	t.Setenv("IMAGE_UPSCALE_CENTRAL_MAX_QUEUE", "24")
	t.Setenv("IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS", "15")
	cfg, err = Load()
	require.NoError(t, err)
	require.True(t, cfg.ImageUpscale.ColabEnabled)
	require.False(t, cfg.ImageUpscale.ColabPreferForBatch)
	require.False(t, cfg.ImageUpscale.CentralDispatchEnabled)
	require.Equal(t, 24, cfg.ImageUpscale.CentralMaxQueue)
	require.Equal(t, 15, cfg.ImageUpscale.ColabMinSavingSeconds)
	require.Equal(t, "https://scheduler.example.com:443", cfg.ImageUpscale.ColabBaseURL)
	require.Equal(t, "vault://secret/data/test-colab#token", cfg.ImageUpscale.ColabTokenVaultRef)
	require.Equal(t, ImageUpscaleColabHostAgentSocket, cfg.ImageUpscale.ColabAgentSocket)
	require.Equal(t, 5, cfg.ImageUpscale.ColabRequestTimeoutSeconds)
	require.Equal(t, 4, cfg.ImageUpscale.ColabMaxConcurrent)
	require.Zero(t, cfg.ImageUpscale.ColabMaxQueue)
	require.Equal(t, 600, cfg.ImageUpscale.ColabCooldownSeconds)
}

func TestImageUpscaleColabRejectsRawTokenEvenWhenDisabled(t *testing.T) {
	resetViperWithJWTSecret(t)
	for _, value := range []string{"test-not-a-real-secret", ""} {
		t.Setenv("IMAGE_UPSCALE_COLAB_TOKEN", value)
		_, err := Load()
		require.ErrorContains(t, err, "raw Colab tokens are not accepted")
		require.NotContains(t, err.Error(), "test-not-a-real-secret")
	}
}

func TestImageUpscaleColabRejectsInvalidConfiguration(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("IMAGE_UPSCALE_ENABLED", "true")
	t.Setenv("IMAGE_UPSCALE_BASE_URL", "https://mini.example.com/")
	t.Setenv("IMAGE_UPSCALE_API_KEY_VAULT_REF", "vault://secret/data/test-mini#key")
	t.Setenv("IMAGE_UPSCALE_COLAB_ENABLED", "true")
	t.Setenv("IMAGE_UPSCALE_COLAB_BASE_URL", "https://scheduler.example.com")
	t.Setenv("IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF", "vault://secret/data/test-colab#token")
	t.Setenv("IMAGE_UPSCALE_COLAB_AGENT_SOCKET", "/run/sub2api-upscale-vault/public.sock")
	_, err := Load()
	require.NoError(t, err)
	for _, test := range []struct {
		key, value, want string
	}{
		{"BASE_URL", "http://scheduler.example.com", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com/", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com/v1", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com?q=x", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com?", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com#", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com#x", "HTTPS origin"},
		{"BASE_URL", "https://user:pass@scheduler.example.com", "HTTPS origin"},
		{"BASE_URL", "https://:443", "HTTPS origin"},
		{"BASE_URL", "https://scheduler.example.com:65536", "HTTPS origin"},
		{"TOKEN_VAULT_REF", "not-a-reference", "exact vault:// reference"},
		{"TOKEN_VAULT_REF", "vault://secret/../test-colab#token", "exact vault:// reference"},
		{"AGENT_SOCKET", ImageUpscaleAliyunHostAgentSocket, "approved fixed socket"},
		{"AGENT_SOCKET", "/run/sub2api-upscale-vault/colab/../public.sock", "approved fixed socket"},
		{"REQUEST_TIMEOUT_SECONDS", "4", "between 5 and 180"},
		{"REQUEST_TIMEOUT_SECONDS", "181", "between 5 and 180"},
		{"MAX_CONCURRENT", "0", "between 1 and 4"},
		{"MAX_CONCURRENT", "5", "between 1 and 4"},
		{"MAX_QUEUE", "-1", "between 0 and 64"},
		{"MAX_QUEUE", "65", "between 0 and 64"},
		{"COOLDOWN_SECONDS", "4", "between 5 and 600"},
		{"COOLDOWN_SECONDS", "601", "between 5 and 600"},
	} {
		t.Run(test.key+"="+test.value, func(t *testing.T) {
			t.Setenv("IMAGE_UPSCALE_COLAB_"+test.key, test.value)
			_, err := Load()
			require.ErrorContains(t, err, test.want)
		})
	}
	t.Run("socket checked even when disabled", func(t *testing.T) {
		t.Setenv("IMAGE_UPSCALE_COLAB_ENABLED", "false")
		t.Setenv("IMAGE_UPSCALE_COLAB_AGENT_SOCKET", "/tmp/colab.sock")
		_, err := Load()
		require.ErrorContains(t, err, "approved fixed socket")
	})
}
