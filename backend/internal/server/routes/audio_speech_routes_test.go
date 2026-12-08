package routes

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUnifiedTTSRouteResolutionAcrossPlatformsAndComposite(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Verify compositeRouteResolutionRequired enforces resolution on /v1/audio/speech.
	require.True(t, compositeRouteResolutionRequired("/v1/audio/speech"))
	require.True(t, compositeRouteResolutionRequired("/audio/speech"))

	resolver := service.NewCompositeRouteResolver(compositeRouteRepoStub{
		routes: []service.CompositeModelRoute{
			{
				ID:             1,
				GroupID:        51,
				PublicModel:    "qwen-audio-3.1-tts-plus",
				MatchType:      service.CompositeRouteMatchExact,
				TargetPlatform: service.PlatformOpenAI,
				UpstreamModel:  "qwen-audio-3.1-tts-plus",
				Endpoint:       service.CompositeRouteEndpointAny,
				Priority:       10,
				Enabled:        true,
			},
			{
				ID:             2,
				GroupID:        51,
				PublicModel:    "gemini-3.8-flash-tts",
				MatchType:      service.CompositeRouteMatchExact,
				TargetPlatform: service.PlatformGemini,
				UpstreamModel:  "gemini-3.8-flash-tts",
				Endpoint:       service.CompositeRouteEndpointAny,
				Priority:       10,
				Enabled:        true,
			},
			{
				ID:             3,
				GroupID:        51,
				PublicModel:    "grok-tts",
				MatchType:      service.CompositeRouteMatchExact,
				TargetPlatform: service.PlatformGrok,
				UpstreamModel:  "grok-tts",
				Endpoint:       service.CompositeRouteEndpointAny,
				Priority:       10,
				Enabled:        true,
			},
		},
	})

	cases := []struct {
		name             string
		path             string
		groupPlatform    string
		body             string
		expectedPlatform string
		expectedStatus   int
	}{
		{
			name:             "composite audio/speech routes qwen to openai",
			path:             "/v1/audio/speech",
			groupPlatform:    service.PlatformComposite,
			body:             `{"model":"qwen-audio-3.1-tts-plus","input":"你好"}`,
			expectedPlatform: service.PlatformOpenAI,
			expectedStatus:   http.StatusOK,
		},
		{
			name:             "composite audio/speech routes gemini tts to gemini",
			path:             "/v1/audio/speech",
			groupPlatform:    service.PlatformComposite,
			body:             `{"model":"gemini-3.8-flash-tts","input":"hello"}`,
			expectedPlatform: service.PlatformGemini,
			expectedStatus:   http.StatusOK,
		},
		{
			name:             "composite tts routes grok tts to grok",
			path:             "/v1/tts",
			groupPlatform:    service.PlatformComposite,
			body:             `{"model":"grok-tts","text":"hello"}`,
			expectedPlatform: service.PlatformGrok,
			expectedStatus:   http.StatusOK,
		},
		{
			name:             "composite audio/speech rejects unknown model",
			path:             "/v1/audio/speech",
			groupPlatform:    service.PlatformComposite,
			body:             `{"model":"unknown-tts-model","input":"hello"}`,
			expectedPlatform: "",
			expectedStatus:   http.StatusBadRequest,
		},
		{
			name:             "minimax platform allowed on audio/speech",
			path:             "/v1/audio/speech",
			groupPlatform:    service.PlatformMiniMax,
			body:             `{"model":"speech-2.8-hd","input":"hello"}`,
			expectedPlatform: service.PlatformMiniMax,
			expectedStatus:   http.StatusOK,
		},
		{
			name:             "openai platform allowed on /tts",
			path:             "/tts",
			groupPlatform:    service.PlatformOpenAI,
			body:             `{"model":"qwen-audio-3.1-tts-plus","text":"hello"}`,
			expectedPlatform: service.PlatformOpenAI,
			expectedStatus:   http.StatusOK,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			gid := int64(51)
			router.Use(func(c *gin.Context) {
				c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{
					ID:      1,
					GroupID: &gid,
					Group:   &service.Group{ID: gid, Platform: tc.groupPlatform},
				})
				c.Next()
			})
			router.Use(compositeTargetPlatformMiddleware(resolver))
			var observedPlatform string
			dispatchSpy := func(c *gin.Context) {
				platform := getGroupPlatform(c)
				if platform == service.PlatformGemini || platform == service.PlatformGrok || isOpenAICompatibleGatewayFamilyPlatform(platform) {
					observedPlatform = platform
					c.Status(http.StatusOK)
					return
				}
				c.Status(http.StatusNotFound)
			}
			router.POST("/v1/audio/speech", dispatchSpy)
			router.POST("/v1/tts", dispatchSpy)
			router.POST("/tts", dispatchSpy)

			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			require.Equal(t, tc.expectedPlatform, observedPlatform)
		})
	}

	// Verify DeriveUpstreamEndpoint preserves /v1/audio/speech for OpenAI & Grok.
	require.Equal(t, handler.EndpointAudioSpeech, handler.DeriveUpstreamEndpoint(handler.EndpointAudioSpeech, "/v1/audio/speech", service.PlatformOpenAI))
	require.Equal(t, handler.EndpointAudioSpeech, handler.DeriveUpstreamEndpoint(handler.EndpointAudioSpeech, "/v1/audio/speech", service.PlatformGrok))
	require.Equal(t, handler.EndpointGeminiInteractions, handler.DeriveUpstreamEndpoint(handler.EndpointAudioSpeech, "/v1/audio/speech", service.PlatformGemini))
}

func TestUnifiedCustomVoicesRoutePlatformGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gid := int64(51)

	for _, tc := range []struct {
		platform string
		allowed  bool
	}{
		{platform: service.PlatformOpenAI, allowed: true},
		{platform: service.PlatformGrok, allowed: true},
		{platform: service.PlatformComposite, allowed: true},
		{platform: service.PlatformMiniMax, allowed: true},
		{platform: service.PlatformAnthropic, allowed: false},
		{platform: service.PlatformGemini, allowed: false},
	} {
		t.Run("platform_"+tc.platform, func(t *testing.T) {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{
					ID:      1,
					UserID:  101,
					GroupID: &gid,
					Group:   &service.Group{ID: gid, Platform: tc.platform},
				})
				c.Set(string(servermiddleware.ContextKeyUser), servermiddleware.AuthSubject{UserID: 101})
				c.Next()
			})
			h := &handler.Handlers{OpenAIGateway: &handler.OpenAIGatewayHandler{}}
			r.GET("/v1/custom-voices", unifiedCustomVoicesHandler(h, "list"))

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/custom-voices", nil))
			if tc.allowed {
				require.NotEqual(t, http.StatusNotFound, rec.Code)
			} else {
				require.Equal(t, http.StatusNotFound, rec.Code)
			}
		})
	}
}
