package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCCVideoBearerRejectsMixedMediaBeforeDispatch(t *testing.T) {
	for _, body := range []string{
		`{"model":"seedance-2.5","prompt":"pan","seconds":5,"first_frame_url":"https://cdn.example.org/f","imageUrls":["https://cdn.example.org/i"]}`,
		`{"model":"seedance-2.0","input":{"prompt":"pan","media":[{"type":"last_frame","url":"https://cdn.example.org/l"},{"type":"reference_audio","url":"https://cdn.example.org/a"}]},"parameters":{"duration":5}}`,
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1})
		new(OpenAIGatewayHandler).CCVideoGeneration(c)
		require.Equal(t, 400, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "invalid_request_error")
		require.Contains(t, w.Body.String(), service.ErrCCFramesAndReferencesConflict.Error())
	}
}

func TestCCVideoUnavailablePreflightResponses(t *testing.T) {
	models := []service.VideoStudioModel{{ID: service.MuseVideoModel}, {ID: service.CCVideoFlashModel}}
	for _, tc := range []struct {
		reason string
		status int
		policy string
	}{
		{"VIDEO_TIER_UNAVAILABLE_UPSTREAM", 400, "do_not_retry"},
		{"VIDEO_MODEL_UNAVAILABLE_UPSTREAM", 503, "do_not_retry"},
		{"VIDEO_UPSTREAM_TEMPORARILY_UNAVAILABLE", 503, "retry_after_delay"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			if tc.status == 400 {
				ccTierUnavailable(c, service.CCVideoModel, models, "720p", []string{"480p"})
			} else {
				ccModelUnavailable(c, service.CCVideoModel, models, tc.policy == "retry_after_delay")
			}
			require.True(t, c.IsAborted())
			require.Equal(t, tc.status, w.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			require.Equal(t, tc.reason, body["reason"])
			require.Equal(t, tc.policy, body["retry_policy"])
			require.Contains(t, body["message"], "未扣费")
			require.Equal(t, []any{service.CCVideoFlashModel, service.MuseVideoModel}, body["alternatives"])
			if tc.status == 400 {
				require.Equal(t, []any{"480p"}, body["available_sizes"])
			}
			if tc.policy == "retry_after_delay" {
				require.Equal(t, "300", w.Header().Get("Retry-After"))
				require.Equal(t, float64(300), body["retry_after"])
			}
		})
	}
}
