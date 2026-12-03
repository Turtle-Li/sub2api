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

func TestExtractGeminiGeneratedImagesSkipsThoughtDrafts(t *testing.T) {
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

	got := extractGeminiGeneratedImages(payload, nil)
	require.Equal(t, []geminiExtractedImage{
		{Base64: "FINAL_IMG_1", MimeType: "image/png"},
		{Base64: "FINAL_IMG_2", MimeType: "image/jpeg"},
	}, got)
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

	// 3) Realtime Gemini accepts response_format="url", while batch-backed Wan still rejects it with 400.
	nativeCalled = false
	capturedModel = ""
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{
		"model": "gemini-3.1-flash-lite-image",
		"prompt": "a blue triangle",
		"size": "1024x1024",
		"response_format": "url"
	}`))
	req3.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec3, req3)
	require.Equal(t, http.StatusOK, rec3.Code)
	require.Equal(t, "gemini-3.1-flash-lite-image", capturedModel)

	rec4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{
		"model": "wan2.7-image",
		"prompt": "a red lantern",
		"size": "1024x1024",
		"response_format": "url"
	}`))
	req4.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec4, req4)
	require.Equal(t, http.StatusBadRequest, rec4.Code)
	require.Contains(t, rec4.Body.String(), "response_format must be b64_json")

	// 4) When realtime Gemini handler is not wired (batch fallback active), Gemini with response_format="url" must return 400.
	hNoRealtime := &BatchImageHandler{
		service:        &service.BatchImagePublicService{},
		download:       &service.BatchImageDownloadService{},
		walletSettings: h.walletSettings,
	}
	routerNoRealtime := gin.New()
	routerNoRealtime.POST("/v1/images/generations", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Next()
	}, hNoRealtime.AggregatedOpenAIImagesMiddleware(func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"native": true})
	}))
	rec5 := httptest.NewRecorder()
	req5 := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{
		"model": "gemini-3.1-flash-lite-image",
		"prompt": "a blue triangle",
		"size": "1024x1024",
		"response_format": "url"
	}`))
	req5.Header.Set("Content-Type", "application/json")
	routerNoRealtime.ServeHTTP(rec5, req5)
	require.Equal(t, http.StatusBadRequest, rec5.Code)
	require.Contains(t, rec5.Body.String(), "response_format must be b64_json")
}

func TestExtractGeminiGeneratedImagesSupportsFileDataAndRejectsUnsafeURIs(t *testing.T) {
	const (
		trustedCOSURL = "https://image-1309919944.cos.ap-shanghai.myqcloud.com/images/2k.png"
		trustedCDNURL = "https://cdn.example.com/images/4k.jpg?sig=abc"
	)
	payload := []byte(`{
		"candidates": [{
			"content": {
				"parts": [
					{"thought": true, "fileData": {"mimeType": "image/png", "fileUri": "` + trustedCOSURL + `"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "gs://vertex-bucket/raw.png"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "http://cdn.example.com/insecure.png"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "https://127.0.0.1/loopback.png"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "https://169.254.169.254/latest/meta-data"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "https://10.0.0.5/private.png"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "https://localhost/local.png"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "https://user:pass@cdn.example.com/a.png"}},
					{"fileData": {"mimeType": "application/pdf", "fileUri": "` + trustedCOSURL + `"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "https://relay-cdn.example/x.png?expires=1h"}},
					{"fileData": {"mimeType": "image/png", "fileUri": "` + trustedCOSURL + `"}},
					{"file_data": {"mime_type": "image/jpeg", "file_uri": "` + trustedCDNURL + `"}},
					{"inlineData": {"mimeType": "image/png", "data": "INLINE_FALLBACK"}}
				]
			}
		}]
	}`)

	trusted := map[string]bool{
		trustedCOSURL:                         true,
		trustedCDNURL:                         true,
		"http://cdn.example.com/insecure.png": true, // still blocked by isSafeGeminiImageOutputURL
	}
	got := extractGeminiGeneratedImages(payload, func(u string) bool { return trusted[u] })
	require.Equal(t, []geminiExtractedImage{
		{URL: trustedCOSURL, MimeType: "image/png"},
		{URL: trustedCDNURL, MimeType: "image/jpeg"},
		{Base64: "INLINE_FALLBACK", MimeType: "image/png"},
	}, got)

	// Without a provenance checker, external fileData URLs must never be accepted.
	gotNil := extractGeminiGeneratedImages(payload, nil)
	require.Equal(t, []geminiExtractedImage{
		{Base64: "INLINE_FALLBACK", MimeType: "image/png"},
	}, gotNil)
}

func TestFormatAggregatedGeminiOpenAIImageItemMatrix(t *testing.T) {
	urlImg := geminiExtractedImage{
		URL:      "https://image-1309919944.cos.ap-shanghai.myqcloud.com/images/out.png",
		MimeType: "image/png",
	}
	// Externalized COS URL always returns {"url": ...} regardless of response_format (matching gpt-image 2K/4K).
	require.Equal(t, map[string]string{"url": urlImg.URL}, formatAggregatedGeminiOpenAIImageItem(urlImg, ""))
	require.Equal(t, map[string]string{"url": urlImg.URL}, formatAggregatedGeminiOpenAIImageItem(urlImg, "b64_json"))
	require.Equal(t, map[string]string{"url": urlImg.URL}, formatAggregatedGeminiOpenAIImageItem(urlImg, "url"))

	// Inline base64 returns {"b64_json": ...} by default/b64_json, and data URL when response_format="url".
	inlineImg := geminiExtractedImage{Base64: "QUJD", MimeType: "image/jpeg"}
	require.Equal(t, map[string]string{"b64_json": "QUJD"}, formatAggregatedGeminiOpenAIImageItem(inlineImg, ""))
	require.Equal(t, map[string]string{"b64_json": "QUJD"}, formatAggregatedGeminiOpenAIImageItem(inlineImg, "b64_json"))
	require.Equal(t, map[string]string{"url": "data:image/jpeg;base64,QUJD"}, formatAggregatedGeminiOpenAIImageItem(inlineImg, "url"))
}
