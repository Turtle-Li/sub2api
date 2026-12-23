package routes

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGatewayDigitalHumanDispatchAndUnsupportedVideo(t *testing.T) {
	const model = service.DigitalHumanModelInfiniteTalkFast
	for _, models := range [][]string{{model}, {model, service.MuseVideoModel}} {
		group := allowlistGroup(service.PlatformOpenAI, true, models...)
		group.ID, group.AllowImageGeneration = 1, true
		r := newGatewayRoutesTestRouterWithGroup(group)
		for _, tc := range []struct {
			method, path, body, message string
			status                      int
		}{
			{"POST", "/v1/videos", `{"model":"` + model + `"}`, "驱动音频", 400},
			{"GET", "/v1/videos/dhv_0123456789abcdef0123456789abcdef", "", "未找到该数字人任务", 404},
			{"GET", "/videos/generations/dhv_0123456789abcdef0123456789abcdef/content", "", "未找到该数字人任务", 404},
			{"POST", "/v1/chat/completions", `{"model":"` + model + `"}`, "only through the Videos API", 404},
		} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), tc.message)
		}
	}
	r := newGatewayRoutesTestRouterWithGroup(allowlistGroup(service.PlatformOpenAI, false))
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/videos", strings.NewReader(`{"model":"unknown-video"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "unsupported_video_lane")
}
