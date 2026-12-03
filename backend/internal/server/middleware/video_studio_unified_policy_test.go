//go:build unit

package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGatewayGroupModelAllowlist_UnifiedVideoGroupBlocksNonVideoRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(50)
	unifiedGroup := &service.Group{
		ID:                   groupID,
		Name:                 "生视频",
		Platform:             service.PlatformOpenAI,
		Status:               service.StatusActive,
		SubscriptionType:     service.SubscriptionTypeStandard,
		AllowImageGeneration: true,
		ModelAllowlist: service.GroupModelAllowlist{
			Enabled: true,
			Models:  []string{service.MuseVideoModel, service.GoodPutH3Model, service.GoodPutWanVideoModel, service.KlingVideoModel},
		},
	}
	apiKey := &service.APIKey{ID: 101, UserID: 9, GroupID: &groupID, Group: unifiedGroup}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyAPIKey), apiKey)
		c.Next()
	})
	router.Use(GatewayGroupModelAllowlist())
	router.POST("/v1/chat/completions", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST("/v1/responses", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST("/v1/videos", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/v1/models", func(c *gin.Context) { c.Status(http.StatusOK) })

	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"minimax/h3"}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code, "path %s must be blocked for unified video group", path)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"minimax/h3","prompt":"cat"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}
