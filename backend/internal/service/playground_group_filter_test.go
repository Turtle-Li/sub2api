package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPlaygroundGroupFilter(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.VideoStudioUnifiedGroupID = 17
	for _, tc := range []struct {
		label  string
		models []string
	}{
		{"Muse", []string{MuseVideoModel, MuseImageModel}},
		{"Unified", []string{KlingVideoModel, GoodPutH3Model}},
		{"Kling", []string{KlingVideoModel}},
		{"H3", []string{GoodPutH3Model, GoodPutH3FastModel}},
		{"Wan", []string{GoodPutWanVideoModel}},
		{"HiAPI", []string{HiAPISeedanceMiniModel}},
		{"Image-only", []string{"gpt-image-2", "gemini-3-pro-image-preview"}},
		{"Image wildcard", []string{"gpt-image-*"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			group := &Group{
				ID: 1, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
				ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: tc.models},
			}
			require.True(t, IsPlaygroundGroupBlocked(cfg, group))
			group.ModelAllowlist.Models = append(group.ModelAllowlist.Models, "gpt-5.4")
			require.False(t, IsPlaygroundGroupBlocked(cfg, group), "mixed text groups remain usable")
		})
	}
	require.True(t, IsPlaygroundGroupBlocked(cfg, &Group{ID: 17}))
	require.True(t, IsPlaygroundGroupBlocked(cfg, &Group{Platform: PlatformAntigravity, SupportedModelScopes: []string{"gemini_image"}}))
	require.True(t, IsPlaygroundGroupBlocked(cfg, nil))
	for _, name := range []string{"gpt-image-2", "veo-3.1", "gemini-2.5-flash-preview-tts", "text-embedding-3-large", "bge-reranker", "gpt-4o-audio-preview"} {
		require.False(t, IsPlaygroundTextModel(PlazaModel{Name: name}), name)
	}
	for _, name := range []string{"gpt-5.4", "claude-sonnet-4-6", "gemini-3.1-pro", "deepseek-reasoner", "qwen-vl-max"} {
		require.True(t, IsPlaygroundTextModel(PlazaModel{Name: name}), name)
	}
	require.False(t, IsPlaygroundTextModel(PlazaModel{Name: "private-alias", GPTImage: true}))
	require.False(t, IsPlaygroundTextModel(PlazaModel{Name: "private-alias", UnitPricing: &PlazaUnitPricing{Unit: "second"}}))
	require.False(t, IsPlaygroundTextModel(PlazaModel{Name: "private-alias", Pricing: &ChannelModelPricing{BillingMode: BillingModeImage}}))
}

func TestPlaygroundGatewayUpstreamNeverForwardsJWT(t *testing.T) {
	const jwt = "session-test-jwt-not-for-upstream"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/playground/keys/1/v1/messages", nil)
	c.Request.Header.Set("Authorization", "Bearer "+jwt)
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	request, _, err := (&GatewayService{cfg: &config.Config{}}).buildUpstreamRequest(context.Background(), c, account,
		[]byte(`{"model":"claude-sonnet-4-6","messages":[]}`), "upstream-test-credential", "apikey", "claude-sonnet-4-6", true, false)
	require.NoError(t, err)
	for _, values := range request.Header {
		for _, value := range values {
			require.NotContains(t, value, jwt)
		}
	}
	require.Equal(t, "upstream-test-credential", getHeaderRaw(request.Header, "x-api-key"))
}

func TestPlaygroundGeminiThinkingSpec(t *testing.T) {
	cases := []struct {
		model  string
		mode   string
		levels []string
	}{
		{"gemini-3-pro-preview", "gemini_level", []string{"low", "high"}},
		{"gemini-3.1-pro-preview", "gemini_level", []string{"low", "medium", "high"}},
		{"gemini-3-flash-preview", "gemini_level", []string{"low", "medium", "high"}},
		{"gemini-4-carbon", "gemini_level", []string{"low", "medium", "high"}},
		{"gemini-4-argon", "gemini_level", []string{"low", "high"}},
		{"gemini-4-argon-high", "none", nil},
		{"gemini-2.5-pro", "gemini_budget", nil},
		{"gemini-2.0-flash", "none", nil},
	}
	for _, tc := range cases {
		mode, levels := PlaygroundGeminiThinkingSpec(tc.model)
		require.Equal(t, tc.mode, mode, tc.model)
		require.Equal(t, tc.levels, levels, tc.model)
	}
}
