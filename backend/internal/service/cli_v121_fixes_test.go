package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestParseCCExplicitRejection(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		body       string
		wantOK     bool
		wantReason string
	}{
		{
			name:       "standard_openai_error_json",
			statusCode: 400,
			body:       `{"error":{"code":"invalid_image","message":"image size exceeds upstream limit"}}`,
			wantOK:     true,
			wantReason: "image size exceeds upstream limit",
		},
		{
			name:       "fastapi_detail_error",
			statusCode: 422,
			body:       `{"detail":"first_frame url rejected"}`,
			wantOK:     true,
			wantReason: "first_frame url rejected",
		},
		{
			name:       "cc_failed_prefix_receipt",
			statusCode: 400,
			body:       `{"status":"FAILED:content policy rejected"}`,
			wantOK:     true,
			wantReason: "content policy rejected",
		},
		{
			name:       "plain_text_429_rate_limit",
			statusCode: 429,
			body:       `Too many requests`,
			wantOK:     true,
			wantReason: "Too many requests",
		},
		{
			name:       "conflicting_receipt_with_task_id_stays_unconfirmed",
			statusCode: 400,
			body:       `{"task_id":"cc_native_123","status":"FAILED"}`,
			wantOK:     false,
		},
		{
			name:       "conflicting_running_status_stays_unconfirmed",
			statusCode: 429,
			body:       `{"status":"RUNNING"}`,
			wantOK:     false,
		},
		{
			name:       "conflicting_object_url_stays_unconfirmed",
			statusCode: 400,
			body:       `{"status":"FAILED","object":"https://cdn.example.com/a.mp4"}`,
			wantOK:     false,
		},
		{
			name:       "conflicting_task_id_with_nonstring_status_stays_unconfirmed",
			statusCode: 429,
			body:       `{"task_id":"accepted_123","status":123,"error":"rate limited"}`,
			wantOK:     false,
		},
		{
			name:       "conflicting_alt_id_with_error_stays_unconfirmed",
			statusCode: 400,
			body:       `{"id":"accepted_123","error":"rate limited"}`,
			wantOK:     false,
		},
		{
			name:       "empty_json_object_without_reason_stays_unconfirmed",
			statusCode: 400,
			body:       `{}`,
			wantOK:     false,
		},
		{
			name:       "nested_data_task_id_and_running_stays_unconfirmed",
			statusCode: 400,
			body:       `{"data":{"task_id":"accepted_123","status":"RUNNING"},"message":"request accepted"}`,
			wantOK:     false,
		},
		{
			name:       "plain_text_accepted_or_null_stays_unconfirmed",
			statusCode: 400,
			body:       `accepted`,
			wantOK:     false,
		},
		{
			name:       "plain_text_null_stays_unconfirmed",
			statusCode: 400,
			body:       `null`,
			wantOK:     false,
		},
		{
			name:       "json_message_request_accepted_stays_unconfirmed",
			statusCode: 400,
			body:       `{"message":"request accepted"}`,
			wantOK:     false,
		},
		{
			name:       "plain_text_processing_stays_unconfirmed",
			statusCode: 400,
			body:       `processing`,
			wantOK:     false,
		},
		{
			name:       "plain_text_job_id_stays_unconfirmed",
			statusCode: 400,
			body:       `job_id=123`,
			wantOK:     false,
		},
		{
			name:       "deeply_nested_json_over_depth_limit_stays_unconfirmed",
			statusCode: 400,
			body:       `{"a":{"b":{"c":{"d":{"e":{"f":{"g":{"h":{"i":{"j":{"task_id":"deep_1"}}}}}}}}}},"error":"bad"}`,
			wantOK:     false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec, ok := parseCCExplicitRejection(strings.NewReader(tc.body), tc.statusCode)
			require.Equal(t, tc.wantOK, ok)
			if tc.wantOK {
				require.Equal(t, "FAILED", rec.Status)
				require.Empty(t, rec.ID)
				require.Equal(t, tc.wantReason, rec.Reason)
			}
		})
	}
}

func TestExtractBatchImageInlineImagesSkipsThoughtParts(t *testing.T) {
	t.Parallel()

	line := `{
		"key": "img_001",
		"response": {
			"candidates": [{
				"content": {
					"parts": [
						{"thought": true, "inlineData": {"mimeType": "image/png", "data": "dGhvdWdodF9kcmFmdA=="}},
						{"inlineData": {"mimeType": "image/png", "data": "ZmluYWxfaW1hZ2U="}}
					]
				}
			}]
		}
	}`
	out, err := ExtractBatchImagePartsFromResultLine([]byte(line))
	require.NoError(t, err)
	require.Equal(t, "img_001", out.CustomID)
	require.Len(t, out.Images, 1, "thought preview image must not inflate image count for 2K/4K upscale")
	require.Equal(t, "ZmluYWxfaW1hZ2U=", out.Images[0].Base64Data)

	thoughtOnlyLine := `{
		"key": "img_002",
		"response": {
			"candidates": [{
				"content": {
					"parts": [
						{"thought": true, "inlineData": {"mimeType": "image/png", "data": "dGhvdWdodF9vbmx5"}}
					]
				}
			}]
		}
	}`
	outOnly, err := ExtractBatchImagePartsFromResultLine([]byte(thoughtOnlyLine))
	require.NoError(t, err)
	require.Empty(t, outOnly.Images)
	require.Equal(t, "EMPTY_IMAGE_OUTPUT", outOnly.ErrorCode)
	parsed, err := ParseBatchImageResultLine([]byte(thoughtOnlyLine), 1)
	require.NoError(t, err)
	require.Equal(t, BatchImageParsedStatusFailed, parsed.Status)
	require.Equal(t, "EMPTY_IMAGE_OUTPUT", parsed.ErrorCode)
	require.Zero(t, parsed.ImageCount)
}

func TestBridgeImageResultDiagnosticDetail(t *testing.T) {
	t.Parallel()

	_, err := bridgeImageResult(&bridgeResponse{
		State:    "failed",
		Category: "SEEDREAM_HTTP_ERROR",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "state=failed")
	require.Contains(t, err.Error(), "category=SEEDREAM_HTTP_ERROR")
	require.Contains(t, err.Error(), "images=0")
}

func TestCapabilitiesV121ModelMetadataAndBGMProjection(t *testing.T) {
	t.Parallel()

	pub := &BatchImagePublicService{}
	gptCaps := pub.ModelCapabilities("gpt-image-2.6-flare")
	require.NotNil(t, gptCaps)
	require.Contains(t, gptCaps.AspectRatios, "3:2")
	require.Contains(t, gptCaps.AspectRatios, "16:9")
	require.Contains(t, gptCaps.AspectRatios, "9:16")
	require.Contains(t, gptCaps.AspectRatios, "21:9")

	gemCaps := pub.ModelCapabilities("gemini-3-pro-image")
	require.NotNil(t, gemCaps)
	require.Contains(t, gemCaps.AspectRatios, "16:9")
	require.Contains(t, gemCaps.AspectRatios, "21:9")

	wanBase := CreativeCapabilityModel{ID: "wan2.7-image"}
	wanPro := CreativeCapabilityModel{ID: "wan2.7-image-pro"}
	enrichCapabilityModelGuide(MediaStudioImage, &wanBase)
	enrichCapabilityModelGuide(MediaStudioImage, &wanPro)
	require.NotEqual(t, wanBase.Label, wanPro.Label)
	require.NotEqual(t, wanBase.BestFor, wanPro.BestFor)

	sdLite := CreativeCapabilityModel{ID: "doubao-seedream-5-0-lite-260128"}
	sdPro := CreativeCapabilityModel{ID: "doubao-seedream-5-0-pro-260628"}
	enrichCapabilityModelGuide(MediaStudioImage, &sdLite)
	enrichCapabilityModelGuide(MediaStudioImage, &sdPro)
	require.NotEqual(t, sdLite.Label, sdPro.Label)
	require.NotEqual(t, sdLite.BestFor, sdPro.BestFor)

	price := 0.42
	bgm := creativeBGMModel{
		ID:              "suno-v6",
		Name:            "Suno V6",
		Label:           "Suno V6",
		Recommended:     true,
		Provider:        "kie_suno",
		PricePerRequest: 0.42,
		UnitPrice:       &price,
		PriceUnit:       "per_track",
		Currency:        "CNY",
	}
	raw, err := json.Marshal(bgm)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "supports_speed")
	require.NotContains(t, string(raw), "supports_custom_voice")
}

func TestCanvasValidationDetailedErrors(t *testing.T) {
	t.Parallel()

	n1 := uuid.NewString()
	n2 := uuid.NewString()
	v1 := uuid.NewString()
	v2 := uuid.NewString()
	doc := CanvasDocument{
		Viewport: CanvasViewport{X: 0, Y: 0, Zoom: 1},
		Nodes: []CanvasNode{
			{ID: n1, Kind: "video", X: 0, Y: 0, Title: "s1", VideoID: v1},
			{ID: n2, Kind: "video", X: 300, Y: 0, Title: "s2", VideoID: v2},
		},
		Edges: []CanvasEdge{
			{Source: n1, Target: n2},
		},
	}
	_, err := doc.ValidatedLineage()
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrCanvasInvalid))
	require.Contains(t, err.Error(), "edges[0]")
	require.Contains(t, err.Error(), "video-draft")

	badAssembly := &CanvasAssemblySpec{
		AspectRatio: "4:1",
	}
	err = badAssembly.Validate()
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrCanvasInvalid))
	require.Contains(t, err.Error(), "assembly.aspect_ratio")
}

func TestIsBatchImageSettlementRetryExhaustedSkipsPostCapture(t *testing.T) {
	t.Parallel()

	finalFail := "SETTLEMENT_FINALIZATION_FAILED"
	billingFail := "SETTLEMENT_BILLING_FAILED"
	capturedJob := &BatchImageJob{
		Status:        BatchImageJobStatusSettling,
		SuccessCount:  0,
		RetryCount:    batchImageSettlementMaxRetries,
		LastErrorCode: &finalFail,
	}
	require.False(t, isBatchImageSettlementRetryExhausted(capturedJob),
		"must never fall back to Release after Capture succeeded")

	preCaptureJob := &BatchImageJob{
		Status:        BatchImageJobStatusSettling,
		SuccessCount:  0,
		RetryCount:    batchImageSettlementMaxRetries,
		LastErrorCode: &billingFail,
	}
	require.True(t, isBatchImageSettlementRetryExhausted(preCaptureJob))
}

func TestBatchImageIndexParserSkipsThoughtPreviewParts(t *testing.T) {
	t.Parallel()

	line := `{
		"key": "img_idx_001",
		"response": {
			"candidates": [{
				"content": {
					"parts": [
						{"thought": true, "inlineData": {"mimeType": "image/jpeg", "data": "/9j/4AAQ"}},
						{"inlineData": {"mimeType": "image/png", "data": "iVBORw0KGgo="}}
					]
				}
			}]
		}
	}`
	parsed, err := ParseBatchImageResultLine([]byte(line), 1)
	require.NoError(t, err)
	require.Equal(t, BatchImageParsedStatusSucceeded, parsed.Status)
	require.Equal(t, 1, parsed.ImageCount)
	require.Equal(t, "image/png", parsed.MimeType)
}
