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
	require.Equal(t, []string{"colab_l4", "modal", "runninghub"}, d.A1Providers)
	require.Equal(t, []string{"colab_big", "modal", "runninghub"}, d.B1Providers)
	require.Equal(t, "v1", d.RunningHubAPIMode)
	require.Equal(t, "workflow", d.RunningHubTargetType)
	require.Equal(t, "default", d.RunningHubInstanceType)
	require.False(t, d.RunningHubUploadMedia)
	require.Equal(t, 60, d.RunningHubCooldownSeconds)
	require.Equal(t, 3600, d.RunningHubTimeoutSeconds)
	require.Equal(t, 3600, d.ColabRequestTimeoutSeconds)
	require.Equal(t, 2400, d.ModalTimeoutSeconds)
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
	for _, key := range []string{"MODAL_TOKEN", "COLAB_TOKEN", "RUNNINGHUB_API_KEY", "PPIO_API_KEY", "AI302_API_KEY"} {
		t.Setenv("DIGITAL_HUMAN_"+key, "test-only-value")
	}
	for _, order := range []string{"ppio,runninghub", "runninghub,ppio"} {
		t.Setenv("DIGITAL_HUMAN_B1_PROVIDERS", order)
		cfg, err = Load()
		require.NoError(t, err)
		d = cfg.DigitalHuman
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
