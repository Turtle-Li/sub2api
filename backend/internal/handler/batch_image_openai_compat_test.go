//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubImageWalletSettings struct {
	cfg service.ImageStudioWalletConfig
	err error
}

func (s stubImageWalletSettings) ImageStudioWalletConfig(context.Context) (service.ImageStudioWalletConfig, error) {
	return s.cfg, s.err
}

func (s stubImageWalletSettings) SetImageStudioWalletConfig(_ context.Context, _, cfg service.ImageStudioWalletConfig) (service.ImageStudioWalletConfig, error) {
	return cfg, s.err
}

func TestMapOpenAIImageSizeToBatchSpec(t *testing.T) {
	// Standard 1024x1024 promotes to 2K when model minimum native tier is 2K (e.g. Seedream Lite).
	seedreamLiteCaps := &service.BatchImageModelCapabilities{
		ImageSizes:         []string{"2K", "4K"},
		AspectRatios:       []string{"1:1", "16:9", "9:16", "4:3", "3:4"},
		DefaultImageSize:   "2K",
		DefaultAspectRatio: "1:1",
	}
	sz, ratio, err := mapOpenAIImageSizeToBatchSpec("1024x1024", "", "", seedreamLiteCaps)
	require.NoError(t, err)
	require.Equal(t, "2K", sz)
	require.Equal(t, "1:1", ratio)

	// Landscape OpenAI size maps cleanly to closest supported aspect ratio.
	sz, ratio, err = mapOpenAIImageSizeToBatchSpec("1792x1024", "", "", seedreamLiteCaps)
	require.NoError(t, err)
	require.Equal(t, "2K", sz)
	require.Equal(t, "16:9", ratio)

	// Explicit unsupported image_size fails honestly instead of silently downgrading.
	hunyuanCaps := &service.BatchImageModelCapabilities{
		ImageSizes:         []string{"1K"},
		AspectRatios:       []string{},
		DefaultImageSize:   "1K",
		DefaultAspectRatio: "",
	}
	_, _, err = mapOpenAIImageSizeToBatchSpec("", "4K", "", hunyuanCaps)
	require.Error(t, err)

	// Models with empty AspectRatios clear aspect_ratio so validation succeeds.
	sz, ratio, err = mapOpenAIImageSizeToBatchSpec("1024x1024", "", "", hunyuanCaps)
	require.NoError(t, err)
	require.Equal(t, "1K", sz)
	require.Equal(t, "", ratio)
}

func TestParseAggregatedOpenAIImageRequest_JSONAndMultipart(t *testing.T) {
	// 1x1 valid PNG bytes
	pngBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	require.NoError(t, err)

	// JSON with images[].image_url data URI
	jsonBody, err := json.Marshal(map[string]any{
		"model":           "wan2.7-image",
		"prompt":          "make it sunset",
		"n":               2,
		"size":            "1536x1024",
		"response_format": "b64_json",
		"images": []map[string]string{
			{"image_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)},
		},
	})
	require.NoError(t, err)
	parsed, err := parseAggregatedOpenAIImageRequest("application/json", jsonBody)
	require.NoError(t, err)
	require.Equal(t, "wan2.7-image", parsed.Model)
	require.Equal(t, 2, parsed.N)
	require.Len(t, parsed.References, 1)
	require.Equal(t, "image/png", parsed.References[0].MimeType)
	require.Equal(t, pngBytes, parsed.References[0].Data)

	submitReq, customIDs := buildAggregatedBatchSubmitRequest(parsed, "1K", "3:2")
	require.Equal(t, []string{"item-1", "item-2"}, customIDs)
	require.Len(t, submitReq.Items, 2)
	require.Len(t, submitReq.SharedReferenceImages, 1)
	require.Equal(t, "ref-1", submitReq.SharedReferenceImages[0].SharedReferenceID)
	require.Equal(t, "ref-1", submitReq.Items[0].ReferenceImages[0].SharedReferenceID)

	// Multipart /v1/images/edits
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(t, mw.WriteField("model", "wan2.7-image"))
	require.NoError(t, mw.WriteField("prompt", "turn into watercolor"))
	fw, err := mw.CreateFormFile("image", "src.png")
	require.NoError(t, err)
	_, err = fw.Write(pngBytes)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	mpParsed, err := parseAggregatedOpenAIImageRequest(mw.FormDataContentType(), buf.Bytes())
	require.NoError(t, err)
	require.Equal(t, "wan2.7-image", mpParsed.Model)
	require.Equal(t, "turn into watercolor", mpParsed.Prompt)
	require.Len(t, mpParsed.References, 1)
	require.Equal(t, "image/png", mpParsed.References[0].MimeType)
	require.Equal(t, pngBytes, mpParsed.References[0].Data)
}

func TestAggregatedOpenAIImagesMiddleware_PassThroughAndWalletContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(45)
	otherGroupID := int64(6)

	h := &BatchImageHandler{
		walletSettings: stubImageWalletSettings{
			cfg: service.ImageStudioWalletConfig{
				GroupID:    groupID,
				AccountIDs: []int64{3, 227, 249, 250, 252, 253},
			},
		},
	}

	// Case 1: GPT Image on unified group attaches wallet context and delegates to native next handler.
	var nextCalled bool
	var capturedBody string
	r := gin.New()
	r.POST("/v1/images/generations", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
			ID:      10,
			UserID:  1,
			GroupID: &groupID,
			Group: &service.Group{
				ID:                   groupID,
				Platform:             service.PlatformOpenAI,
				AllowImageGeneration: true,
			},
		})
		c.Next()
	}, h.AggregatedOpenAIImagesMiddleware(func(c *gin.Context) {
		nextCalled = true
		raw, _ := c.GetRawData()
		capturedBody = string(raw)
		c.JSON(http.StatusOK, gin.H{"delegated": true})
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{"model":"gpt-image-2.6-sunburst","prompt":"cat"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	require.True(t, nextCalled)
	require.Contains(t, capturedBody, "gpt-image-2.6-sunburst")

	// Case 2: Non-unified group bypasses middleware completely.
	nextCalled = false
	r2 := gin.New()
	r2.POST("/v1/images/generations", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
			ID:      6,
			UserID:  1,
			GroupID: &otherGroupID,
			Group: &service.Group{
				ID:                   otherGroupID,
				Platform:             service.PlatformOpenAI,
				AllowImageGeneration: true,
			},
		})
		c.Next()
	}, h.AggregatedOpenAIImagesMiddleware(func(c *gin.Context) {
		nextCalled = true
		c.JSON(http.StatusOK, gin.H{"delegated": true})
	}))

	req2 := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{"model":"wan2.7-image","prompt":"cat"}`))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	r2.ServeHTTP(w2, req2)

	require.Equal(t, http.StatusOK, w2.Code)
	require.True(t, nextCalled)
}
