package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type galleryRouteStore struct {
	service.GalleryStore
	mediaURL string
}

func (galleryRouteStore) Seed(context.Context, []service.GalleryItem) error { return nil }

func (galleryRouteStore) Status(context.Context, int64) (service.GalleryStatus, error) {
	return service.GalleryStatus{}, nil
}

func (s galleryRouteStore) List(_ context.Context, q service.GalleryQuery) ([]service.GalleryItem, int, error) {
	if q.Status != "published" {
		return nil, 0, service.ErrGalleryInvalid
	}
	return []service.GalleryItem{{
		PublicID:  "one",
		Title:     "神兽混战",
		SourceID:  "secret-key",
		UserID:    42,
		Status:    "published",
		MediaType: "video",
		MediaURL:  s.mediaURL,
		Liked:     q.Viewer == 22,
		Prompt:    "secret-prompt",
	}}, 1, nil
}

func (galleryRouteStore) Mutate(_ context.Context, id string, m service.GalleryMutation) (service.GalleryItem, error) {
	if m.Action != "remix" || id != "one" {
		return service.GalleryItem{}, service.ErrGalleryInvalid
	}
	return service.GalleryItem{Remixes: 3}, nil
}

func TestGalleryPublicScopeAndPublishGate(t *testing.T) {
	mediaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("mp4-demo-bytes"))
	}))
	defer mediaServer.Close()

	cfg := &config.Config{Gallery: config.GalleryConfig{Enabled: true, GuidelineVersion: "v1", PublicBaseURL: mediaServer.URL}}
	h := handler.NewGalleryHandler(service.NewGalleryService(cfg, galleryRouteStore{mediaURL: mediaServer.URL + "/case-library/videos/one.mp4"}, nil, nil, nil, nil))
	engine := gin.New()
	optional := func(c *gin.Context) {
		if c.GetHeader("Authorization") != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 22})
		}
		c.Next()
	}
	scope := RootScope{V1: engine.Group("/api/v1"), Handlers: &handler.Handlers{Gallery: h}, OptionalJWTAuth: optional}
	registerGalleryPublicRoutes(scope)
	engine.POST("/publish", optional, h.Publish)
	call := func(method, path string, user bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"source_type":"video_job","source_id":"job","title":"作品","channel":"video"}`))
		if user {
			r.Header.Set("Authorization", "test")
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/api/v1/gallery/items?status=removed", false)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"liked":false`)
	require.NotContains(t, w.Body.String(), "secret")
	require.NotContains(t, w.Body.String(), "user_id")
	w = call("GET", "/api/v1/gallery/items/one", true)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"liked":true`)
	w = call("GET", "/api/v1/gallery/items/one/download", false)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Header().Get("Content-Disposition"), "attachment;")
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "mp4-demo-bytes", w.Body.String())
	w = call("POST", "/api/v1/gallery/items/one/remix", false)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"remix_count":3`)
	require.Equal(t, http.StatusUnauthorized, call("POST", "/publish", false).Code)
	w = call("POST", "/publish", true)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "GALLERY_GUIDELINES_REQUIRED")
}
