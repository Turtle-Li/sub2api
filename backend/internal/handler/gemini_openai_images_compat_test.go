//go:build unit

package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBuildAggregatedGeminiGenerateContentBody(t *testing.T) {
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	body, err := buildAggregatedGeminiGenerateContentBody(aggregatedOpenAIImageRequest{
		Model:  "gemini-3.1-flash-lite-image",
		Prompt: "minimalist blue triangle icon",
		References: []service.BatchImageReferenceInput{
			{ID: "ref-1", MimeType: "image/png", Data: pngBytes},
		},
	}, "1K", "16:9")
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(body, &decoded))

	contents, ok := decoded["contents"].([]any)
	require.True(t, ok)
	require.Len(t, contents, 1)
	first := contents[0].(map[string]any)
	require.Equal(t, "user", first["role"])
	parts := first["parts"].([]any)
	require.Len(t, parts, 2)
	require.Equal(t, "minimalist blue triangle icon", parts[0].(map[string]any)["text"])
	inline := parts[1].(map[string]any)["inlineData"].(map[string]any)
	require.Equal(t, "image/png", inline["mimeType"])
	require.Equal(t, base64.StdEncoding.EncodeToString(pngBytes), inline["data"])

	genCfg := decoded["generationConfig"].(map[string]any)
	require.Equal(t, []any{"TEXT", "IMAGE"}, genCfg["responseModalities"])
	imgCfg := genCfg["imageConfig"].(map[string]any)
	require.Equal(t, "1K", imgCfg["imageSize"])
	require.Equal(t, "16:9", imgCfg["aspectRatio"])
}

func TestExtractGeminiGeneratedImagesBase64SkipsThoughtDrafts(t *testing.T) {
	payload := []byte(`{
		"candidates": [{
			"content": {
				"parts": [
					{"thought": true, "text": "planning layout"},
					{"thought": true, "inlineData": {"mimeType": "image/png", "data": "DRAFT_IGNORED"}},
					{"text": "Here is your image."},
					{"inlineData": {"mimeType": "image/png", "data": "FINAL_IMG_1"}},
					{"inline_data": {"mime_type": "image/jpeg", "data": "FINAL_IMG_2"}},
					{"inlineData": {"mimeType": "text/plain", "data": "NOT_AN_IMAGE"}}
				]
			}
		}]
	}`)

	got := extractGeminiGeneratedImagesBase64(payload)
	require.Equal(t, []string{"FINAL_IMG_1", "FINAL_IMG_2"}, got)
}

func TestExtractGeminiNoImageReason(t *testing.T) {
	blocked := []byte(`{"promptFeedback":{"blockReason":"SAFETY"}}`)
	require.Contains(t, extractGeminiNoImageReason(blocked), "SAFETY")

	finish := []byte(`{"candidates":[{"finishReason":"IMAGE_SAFETY"}]}`)
	require.Contains(t, extractGeminiNoImageReason(finish), "IMAGE_SAFETY")

	textOnly := []byte(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"thought":true,"text":"secret"},{"text":"I cannot draw that."}]}}]}`)
	reason := extractGeminiNoImageReason(textOnly)
	require.Contains(t, reason, "I cannot draw that.")
	require.NotContains(t, reason, "secret")
}

func TestAggregatedOpenAIImagesMiddlewareRoutesGeminiToRealtimeHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	groupID := int64(45)
	group := &service.Group{
		ID:                   groupID,
		Platform:             service.PlatformOpenAI,
		AllowImageGeneration: true,
		ModelAllowlist: service.GroupModelAllowlist{
			Enabled: true,
			Models: []string{
				"gpt-image-2.6-sunburst",
				"gemini-3.1-flash-lite-image",
				"wan2.7-image",
			},
		},
	}
	apiKey := &service.APIKey{
		ID:      101,
		UserID:  1,
		GroupID: &groupID,
		Group:   group,
		User:    &service.User{ID: 1, Status: service.StatusActive},
	}

	var (
		capturedModel string
		capturedSize  string
		capturedRatio string
		nativeCalled  bool
	)

	h := &BatchImageHandler{
		walletSettings: stubImageWalletSettings{
			cfg: service.ImageStudioWalletConfig{
				GroupID:    groupID,
				AccountIDs: []int64{3, 249, 252},
			},
		},
	}
	h.SetGeminiRealtimeImages(func(
		c *gin.Context,
		_ *service.APIKey,
		_ service.ImageStudioWalletConfig,
		parsed aggregatedOpenAIImageRequest,
		imageSize string,
		aspectRatio string,
	) {
		capturedModel = parsed.Model
		capturedSize = imageSize
		capturedRatio = aspectRatio
		c.JSON(http.StatusOK, gin.H{"created": 123, "data": []gin.H{{"b64_json": "OK_IMG"}}})
	})

	router := gin.New()
	router.POST("/v1/images/generations", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Next()
	}, h.AggregatedOpenAIImagesMiddleware(func(c *gin.Context) {
		nativeCalled = true
		c.JSON(http.StatusOK, gin.H{"native": true})
	}))

	// 1) Gemini model must route to the real-time Gemini handler with preserved aspect ratio.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{
		"model": "gemini-3.1-flash-lite-image",
		"prompt": "a blue triangle",
		"size": "1024x1024"
	}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.False(t, nativeCalled)
	require.Equal(t, "gemini-3.1-flash-lite-image", capturedModel)
	require.Equal(t, "1K", capturedSize)
	require.Equal(t, "1:1", capturedRatio)
	require.Contains(t, rec.Body.String(), "OK_IMG")

	// 2) GPT Image model must continue to the native OpenAI handler with wallet context attached.
	capturedModel = ""
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{
		"model": "gpt-image-2.6-sunburst",
		"prompt": "a red apple",
		"size": "1024x1024"
	}`))
	req2.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec2, req2)

	require.Equal(t, http.StatusOK, rec2.Code)
	require.True(t, nativeCalled)
	require.Empty(t, capturedModel)
}
