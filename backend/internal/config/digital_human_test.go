//go:build unit

package config

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDigitalHumanDefaultsAndEnv(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	d := cfg.DigitalHuman
	require.False(t, d.Enabled)
	require.Equal(t, []string{"vidu"}, d.C1Providers)
	require.False(t, d.ViduEnabled)
	require.Equal(t, "https://api.vidu.cn", d.ViduBaseURL)
	require.Equal(t, "vidu-s3", d.ViduModel)
	require.Equal(t, "1080p", d.ViduDefaultResolution)
	require.Equal(t, 4000, d.ViduPollIntervalMillis)
	require.Equal(t, 900, d.ViduTimeoutSeconds)
	require.Equal(t, 60, d.ViduCooldownSeconds)
	require.Equal(t, 200.0, d.ViduLowCreditsThreshold)
	require.Equal(t, 0.03125, d.ViduCreditCNYRate)
	require.Equal(t, []string{"colab_l4", "modal", "runninghub"}, d.A1Providers)
	require.Equal(t, []string{"colab_big", "modal", "runninghub"}, d.B1Providers)
	require.Equal(t, "v1", d.RunningHubAPIMode)
	require.Equal(t, "workflow", d.RunningHubTargetType)
	require.Equal(t, "default", d.RunningHubInstanceType)
	require.False(t, d.RunningHubUploadMedia)
	require.Equal(t, 60, d.RunningHubCooldownSeconds)
	require.Equal(t, 3600, d.RunningHubTimeoutSeconds)
	require.Equal(t, 1020, d.ColabRequestTimeoutSeconds)
	require.Equal(t, 3300, d.ModalTimeoutSeconds)
	require.Equal(t, "compat", d.ColabProtocolMode)
	require.Equal(t, 60, d.LongClipThresholdSeconds)
	require.Equal(t, 1.25, d.LongClipSurchargeMultiplier)
	require.Equal(t, 28.0, d.ModalMonthlyFreeBudgetUSD)
	require.Equal(t, 0.001334, d.ModalRateUSDPerSec)
	require.Equal(t, 900, d.ColabBigCooldownSeconds)
	require.Equal(t, 1.5, d.DefaultAudioGuideScale)
	require.Equal(t, 6, d.DefaultInferenceSteps)
	require.Equal(t, 4, d.DefaultFastInferenceSteps)
	require.Equal(t, 25, d.DefaultFPS)
	t.Setenv("DIGITAL_HUMAN_ENABLED", "true")
	t.Setenv("DIGITAL_HUMAN_A1_PROVIDERS", "modal, ppio")
	t.Setenv("DIGITAL_HUMAN_MODAL_MONTHLY_FREE_BUDGET_USD", "12.50")
	t.Setenv("DIGITAL_HUMAN_MODAL_ENDPOINT_URL", "https://example.org/run")
	t.Setenv("DIGITAL_HUMAN_MODAL_ENABLED", "true")
	for _, key := range []string{"MODAL_TOKEN", "COLAB_TOKEN", "RUNNINGHUB_API_KEY", "PPIO_API_KEY", "AI302_API_KEY", "VIDU_API_KEY"} {
		t.Setenv("DIGITAL_HUMAN_"+key, "test-only-value")
	}
	t.Setenv("DIGITAL_HUMAN_C1_PROVIDERS", " vidu ")
	t.Setenv("DIGITAL_HUMAN_VIDU_ENABLED", "true")
	t.Setenv("DIGITAL_HUMAN_VIDU_DEFAULT_RESOLUTION", "540p")
	for _, order := range []string{"ppio,runninghub", "runninghub,ppio"} {
		t.Setenv("DIGITAL_HUMAN_B1_PROVIDERS", order)
		cfg, err = Load()
		require.NoError(t, err)
		d = cfg.DigitalHuman
		require.True(t, d.ViduEnabled && d.ViduAPIKey == "test-only-value")
		require.Equal(t, []string{"vidu"}, d.C1Providers)
		require.Equal(t, "540p", d.ViduDefaultResolution)
		require.True(t, d.Enabled && d.ModalEnabled && d.ModalToken == "test-only-value")
		require.Equal(t, 12.5, d.ModalMonthlyFreeBudgetUSD)
		require.Equal(t, []string{"modal", "ppio"}, d.A1Providers)
		require.Equal(t, strings.Split(order, ","), d.B1Providers)
		data, err := json.Marshal(d)
		require.NoError(t, err)
		require.False(t, strings.Contains(string(data), "test-only-value"))
	}
}

func TestDigitalHumanValidation(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	for _, mutate := range []func(*DigitalHumanConfig){
		func(c *DigitalHumanConfig) { c.B1Providers = []string{"unknown"} },
		func(c *DigitalHumanConfig) { c.B1Providers = []string{"colab_l4"} },
		func(c *DigitalHumanConfig) { c.A1Providers = []string{"modal", "modal"} },
		func(c *DigitalHumanConfig) { c.ColabBaseURL = "http://example.org" },
		func(c *DigitalHumanConfig) { c.ColabProtocolMode = "v99" },
		func(c *DigitalHumanConfig) { c.ColabAgentSocket = "/tmp/bad.sock" },
		func(c *DigitalHumanConfig) { c.ColabLatentSyncBundleSHA256 = "not-a-sha" },
		func(c *DigitalHumanConfig) { c.LongClipSurchargeMultiplier = 0.5 },
		func(c *DigitalHumanConfig) { c.RunningHubBaseURL = "https://example.org/path" },
		func(c *DigitalHumanConfig) { c.RunningHubAPIMode = "v3" },
		func(c *DigitalHumanConfig) { c.RunningHubTargetType = "invalid" },
		func(c *DigitalHumanConfig) { c.RunningHubWorkflowID = "../escape" },
		func(c *DigitalHumanConfig) { c.RunningHubVideoNodeID = "12:bad field" },
		func(c *DigitalHumanConfig) { c.RunningHubCooldownSeconds = 0 },
		func(c *DigitalHumanConfig) { c.PPIOEndpointURL = "https://example.org/?key=bad" },
		func(c *DigitalHumanConfig) { c.ModalEndpointURL = "https://user:bad@example.org" },
		func(c *DigitalHumanConfig) { c.ModalMonthlyFreeBudgetUSD = -1 },
		func(c *DigitalHumanConfig) { c.ModalRateUSDPerSec = math.NaN() },
		func(c *DigitalHumanConfig) { c.PPIOTimeoutSeconds = 999999 },
		func(c *DigitalHumanConfig) { c.AI302Model = "../escape" },
	} {
		d := cfg.DigitalHuman
		mutate(&d)
		require.NoError(t, d.Validate())
		d.Enabled = true
		require.Error(t, d.Validate())
	}
}

func TestDigitalHumanColabInheritanceBoundToOrigin(t *testing.T) {
	c := DefaultDigitalHumanConfig()
	c.Enabled = true
	c.ColabEnabled = true
	up := ImageUpscaleConfig{ColabBaseURL: "https://compute.example", ColabTokenVaultRef: "vault://secret/data/test-colab#token"}
	inherited := c.WithColabDefaults(up)
	require.Equal(t, up.ColabBaseURL, inherited.ColabBaseURL)
	require.Equal(t, "/run/sub2api-upscale-vault/public.sock", inherited.ColabAgentSocket)
	require.Equal(t, up.ColabTokenVaultRef, inherited.ColabTokenVaultRef)
	require.NoError(t, inherited.Validate())
	up.ColabAgentSocket = ImageUpscaleColabHostAgentSocket
	c.ColabBaseURL = "https://COMPUTE.example:443/"
	require.Equal(t, up.ColabAgentSocket, c.WithColabDefaults(up).ColabAgentSocket)
	for _, base := range []string{"https://other.example", "https://compute.example:444"} {
		inherited.ColabBaseURL = base
		other := inherited.WithColabDefaults(up)
		require.Empty(t, other.ColabAgentSocket)
		require.Empty(t, other.ColabTokenVaultRef)
	}
}

func TestDigitalHumanViduValidation(t *testing.T) {
	c := DefaultDigitalHumanConfig()
	c.Enabled = true
	c.C1Providers = nil
	c.ViduBaseURL = ""
	c.ViduDefaultResolution = ""
	c.ViduModel = ""
	c.ViduTimeoutSeconds, c.ViduCooldownSeconds, c.ViduPollIntervalMillis = 0, 0, 0
	c.ViduLowCreditsThreshold, c.ViduCreditCNYRate = 0, 0
	require.NoError(t, c.Validate())
	c.ViduEnabled = true
	require.Error(t, c.Validate())
	c = DefaultDigitalHumanConfig()
	c.Enabled = true
	c.ViduEnabled = true
	for _, mutate := range []func(*DigitalHumanConfig){
		func(x *DigitalHumanConfig) { x.C1Providers = nil },
		func(x *DigitalHumanConfig) { x.C1Providers = []string{"modal"} },
		func(x *DigitalHumanConfig) { x.C1Providers = []string{"vidu", "vidu"} },
		func(x *DigitalHumanConfig) { x.ViduBaseURL = "http://example.org" },
		func(x *DigitalHumanConfig) { x.ViduBaseURL = "https://example.org/path" },
		func(x *DigitalHumanConfig) { x.ViduModel = "../other" },
		func(x *DigitalHumanConfig) { x.ViduDefaultResolution = "480p" },
		func(x *DigitalHumanConfig) { x.ViduTimeoutSeconds = 0 },
		func(x *DigitalHumanConfig) { x.ViduTimeoutSeconds = 10801 },
		func(x *DigitalHumanConfig) { x.ViduTimeoutSeconds = -1 },
		func(x *DigitalHumanConfig) { x.ViduCooldownSeconds = 0 },
		func(x *DigitalHumanConfig) { x.ViduCooldownSeconds = 86401 },
		func(x *DigitalHumanConfig) { x.ViduCooldownSeconds = -1 },
		func(x *DigitalHumanConfig) { x.ViduPollIntervalMillis = 0 },
		func(x *DigitalHumanConfig) { x.ViduPollIntervalMillis = 60001 },
		func(x *DigitalHumanConfig) { x.ViduPollIntervalMillis = -1 },
		func(x *DigitalHumanConfig) { x.ViduLowCreditsThreshold = -1 },
		func(x *DigitalHumanConfig) { x.ViduLowCreditsThreshold = 10000001 },
		func(x *DigitalHumanConfig) { x.ViduLowCreditsThreshold = math.NaN() },
		func(x *DigitalHumanConfig) { x.ViduCreditCNYRate = -1 },
		func(x *DigitalHumanConfig) { x.ViduCreditCNYRate = 101 },
		func(x *DigitalHumanConfig) { x.ViduCreditCNYRate = math.NaN() },
	} {
		bad := c
		mutate(&bad)
		require.Error(t, bad.Validate())
	}
	c.ViduTimeoutSeconds, c.ViduCooldownSeconds, c.ViduPollIntervalMillis = 1, 1, 1
	c.ViduDefaultResolution = "540p"
	require.NoError(t, c.Validate())
	c.ViduTimeoutSeconds, c.ViduCooldownSeconds, c.ViduPollIntervalMillis = 10800, 86400, 60000
	c.ViduLowCreditsThreshold, c.ViduCreditCNYRate = 10000000, 100
	c.ViduDefaultResolution = "1080p"
	require.NoError(t, c.Validate())
}

func TestDigitalHumanHeyGenConfig(t *testing.T) {
	resetViperWithJWTSecret(t)
	loaded, err := Load()
	require.NoError(t, err)
	c := loaded.DigitalHuman
	require.Equal(t, []string{"heygen"}, c.D1Providers)
	require.Equal(t, false, c.HeyGenEnabled)
	require.Equal(t, "https://api.heygen.com", c.HeyGenBaseURL)
	require.Equal(t, "heygen-avatar-6-turbo", c.HeyGenModel)
	require.Equal(t, "1080p", c.HeyGenDefaultResolution)
	require.Equal(t, "default", c.HeyGenServiceTier)
	require.Equal(t, "default", c.HeyGenMotionExpressiveness)
	require.Equal(t, 4000, c.HeyGenPollIntervalMillis)
	require.Equal(t, 900, c.HeyGenTimeoutSeconds)
	require.Equal(t, 60, c.HeyGenCooldownSeconds)
	require.Equal(t, 5.0, c.HeyGenLowBalanceUSDThreshold)
	require.Equal(t, 0.05, c.HeyGenRateUSDPerSec)
	t.Setenv("DIGITAL_HUMAN_ENABLED", "true")
	t.Setenv("DIGITAL_HUMAN_D1_PROVIDERS", " heygen ")
	for key, val := range map[string]string{"ENABLED": "true", "BASE_URL": "https://heygen.example", "MODEL": "heygen-avatar-6", "DEFAULT_RESOLUTION": "1080p", "SERVICE_TIER": "fast", "MOTION_EXPRESSIVENESS": "less", "POLL_INTERVAL_MILLIS": "2", "TIMEOUT_SECONDS": "3", "COOLDOWN_SECONDS": "4", "LOW_BALANCE_USD_THRESHOLD": "1.5", "RATE_USD_PER_SEC": "0.25", "API_KEY": " test-only-value "} {
		t.Setenv("DIGITAL_HUMAN_HEYGEN_"+key, val)
	}
	loaded, err = Load()
	require.NoError(t, err)
	c = loaded.DigitalHuman
	require.True(t, c.HeyGenEnabled && c.HeyGenAPIKey == "test-only-value")
	require.Equal(t, []string{"heygen"}, c.D1Providers)
	require.Equal(t, "https://heygen.example", c.HeyGenBaseURL)
	require.Equal(t, "heygen-avatar-6", c.HeyGenModel)
	require.Equal(t, "fast", c.HeyGenServiceTier)
	require.Equal(t, "less", c.HeyGenMotionExpressiveness)
	require.Equal(t, []int{2, 3, 4}, []int{c.HeyGenPollIntervalMillis, c.HeyGenTimeoutSeconds, c.HeyGenCooldownSeconds})
	require.Equal(t, 1.5, c.HeyGenLowBalanceUSDThreshold)
	require.Equal(t, 0.25, c.HeyGenRateUSDPerSec)
	b, err := json.Marshal(c)
	require.NoError(t, err)
	require.NotContains(t, string(b), "test-only-value")
	for _, bad := range []func(*DigitalHumanConfig){
		func(x *DigitalHumanConfig) { x.D1Providers = nil },
		func(x *DigitalHumanConfig) { x.D1Providers = []string{"vidu"} },
		func(x *DigitalHumanConfig) { x.D1Providers = []string{"heygen", "heygen"} },
		func(x *DigitalHumanConfig) { x.A1Providers = []string{"heygen"} },
		func(x *DigitalHumanConfig) { x.HeyGenBaseURL = "https://example.com/path" },
		func(x *DigitalHumanConfig) { x.HeyGenModel = "../bad" },
		func(x *DigitalHumanConfig) { x.HeyGenDefaultResolution = "2k" },
		func(x *DigitalHumanConfig) { x.HeyGenServiceTier = "invalid" },
		func(x *DigitalHumanConfig) { x.HeyGenMotionExpressiveness = "invalid" },
		func(x *DigitalHumanConfig) { x.HeyGenMotionExpressiveness = "medium" },
		func(x *DigitalHumanConfig) { x.HeyGenMotionExpressiveness = "high" },
		func(x *DigitalHumanConfig) { x.HeyGenTimeoutSeconds = 0 },
		func(x *DigitalHumanConfig) { x.HeyGenTimeoutSeconds = 10801 },
		func(x *DigitalHumanConfig) { x.HeyGenCooldownSeconds = 0 },
		func(x *DigitalHumanConfig) { x.HeyGenCooldownSeconds = 86401 },
		func(x *DigitalHumanConfig) { x.HeyGenPollIntervalMillis = -1 },
		func(x *DigitalHumanConfig) { x.HeyGenPollIntervalMillis = 60001 },
		func(x *DigitalHumanConfig) { x.HeyGenLowBalanceUSDThreshold = -1 },
		func(x *DigitalHumanConfig) { x.HeyGenLowBalanceUSDThreshold = 1000001 },
		func(x *DigitalHumanConfig) { x.HeyGenLowBalanceUSDThreshold = math.NaN() },
		func(x *DigitalHumanConfig) { x.HeyGenRateUSDPerSec = math.Inf(1) },
		func(x *DigitalHumanConfig) { x.HeyGenRateUSDPerSec = math.NaN() },
		func(x *DigitalHumanConfig) { x.HeyGenRateUSDPerSec = -1 },
		func(x *DigitalHumanConfig) { x.HeyGenRateUSDPerSec = 101 },
	} {
		x := c
		bad(&x)
		require.Error(t, x.Validate())
	}
	c.HeyGenDefaultResolution, c.HeyGenServiceTier, c.HeyGenMotionExpressiveness = "", "", ""
	c.HeyGenPollIntervalMillis, c.HeyGenTimeoutSeconds, c.HeyGenCooldownSeconds = 60000, 10800, 86400
	c.HeyGenLowBalanceUSDThreshold, c.HeyGenRateUSDPerSec = 1000000, 100
	require.NoError(t, c.Validate())
}
