package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDigitalHumanBoundReadRequiresVideoGroup(t *testing.T) {
	group := &service.Group{ID: 3, Platform: service.PlatformOpenAI, AllowImageGeneration: true, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.DigitalHumanModelInfiniteTalkFast}}}
	key := &service.APIKey{ID: 42, Group: group}
	r := gin.New()
	r.GET("/v1/videos/:request_id/content", func(c *gin.Context) {
		require.Equal(t, group.AllowImageGeneration, isBoundOpenAIVideoTaskRead(c, key))
		c.Status(204)
	})
	for _, allowed := range []bool{true, false} {
		group.AllowImageGeneration = allowed
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/v1/videos/dhv_0123456789abcdef0123456789abcdef/content", nil))
		require.Equal(t, 204, w.Code)
	}
}

func TestCCVideoBoundReadAfterDelisting(t *testing.T) {
	const id = "ccv_0123456789abcdef0123456789abcdef"
	key := &service.APIKey{ID: 42, Group: &service.Group{ID: 9, Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard}}
	for _, tc := range []struct {
		method, route, path string
		bound               int64
		cc, want            bool
	}{
		{"GET", "/v1/videos/:request_id", "/v1/videos/" + id, 0, false, true},
		{"GET", "/v1/videos/:request_id/content", "/v1/videos/" + id + "/content", 0, false, true},
		{"GET", "/v1/videos/:request_id", "/v1/videos/ccv_fake", 0, false, false},
		{"GET", "/v1/videos/:request_id", "/v1/videos/dhv_0123456789abcdef0123456789abcdef", 0, false, false},
		{"POST", "/v1/videos", "/v1/videos", 0, false, false},
		{"GET", "/api/v1/video-studio/jobs/:id/poster", "/api/v1/video-studio/jobs/1/poster", 42, true, true},
		{"GET", "/api/v1/video-studio/jobs/:id", "/api/v1/video-studio/jobs/1", 43, true, false},
		{"POST", "/api/v1/video-studio/jobs", "/api/v1/video-studio/jobs", 0, true, false},
		{"POST", "/api/v1/video-studio/jobs", "/api/v1/video-studio/jobs", 42, false, false},
		{"POST", "/api/v1/video-studio/jobs", "/api/v1/video-studio/jobs", 42, true, true},
	} {
		r := gin.New()
		r.Handle(tc.method, tc.route, func(c *gin.Context) {
			c.Set(VideoStudioBoundReadKey, tc.bound)
			c.Set(VideoStudioBoundCCRead, tc.cc)
			require.Equal(t, tc.want, isBoundOpenAIVideoTaskRead(c, key), tc)
			c.Status(http.StatusNoContent)
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, http.StatusNoContent, w.Code)
	}
}
