package middleware

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GatewayGroupModelAllowlist adds dedicated media endpoint policy on public gateway
// routes. Media-only surfaces like Image Studio keep the model check alone.
func GatewayGroupModelAllowlist() gin.HandlerFunc {
	allowlist := GroupModelAllowlist()
	return func(c *gin.Context) {
		key, _ := GetAPIKeyFromContext(c)
		if c.Request != nil && key != nil && key.Group.IsMuseMediaOnly() && !museMediaGroupRouteAllowed(c) {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			groupModelAllowlistErrorWriter(c)(c, http.StatusNotFound, "Muse is available only through the image and video APIs")
			c.Abort()
			return
		}
		if c.Request != nil && key != nil && !videoOnlyGroupRouteAllowed(c) {
			var model string
			switch {
			case service.IsCCVideoGroup(key.Group):
				model = "CC Video"
			case service.IsDigitalHumanVideoGroup(key.Group):
				model = "Digital human"
			case service.IsKlingVideoGroup(key.Group):
				model = "Kling 3.0"
			case service.IsGoodPutWanVideoGroup(key.Group):
				model = "Wan 3.0"
			case service.IsUnifiedVideoGroup(key.Group):
				model = "Video studio"
			}
			if model != "" {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				groupModelAllowlistErrorWriter(c)(c, http.StatusNotFound, model+" is available only through the Videos API")
				c.Abort()
				return
			}
		}
		allowlist(c)
	}
}

func videoOnlyGroupRouteAllowed(c *gin.Context) bool {
	path := strings.TrimPrefix(c.FullPath(), "/v1")
	switch c.Request.Method {
	case http.MethodPost:
		return path == "/videos" || path == "/videos/generations"
	case http.MethodGet:
		switch path {
		case "/models":
			return c.Query("client_version") == ""
		case "/models/:model", "/usage", "/sub2api/billing",
			"/videos/:request_id", "/videos/:request_id/content", "/videos/generations/:request_id", "/videos/generations/:request_id/content":
			return true
		}
	}
	return false
}

func museMediaGroupRouteAllowed(c *gin.Context) bool {
	// Use the registered route template, not a caller-controlled URL prefix.
	path := c.FullPath()
	if strings.HasPrefix(path, "/v1/") {
		path = strings.TrimPrefix(path, "/v1")
	}
	switch c.Request.Method {
	case http.MethodPost:
		switch path {
		case "/images/generations", "/images/edits", "/images/generations/async", "/images/edits/async", "/images/tasks",
			"/images/batches", "/images/batches/:id/cancel", "/videos", "/videos/generations":
			return true
		}
	case http.MethodGet:
		switch path {
		case "/models":
			return c.Query("client_version") == "" // Do not advertise a Codex manifest for a media-only group.
		case "/models/:model", "/usage", "/sub2api/billing",
			"/images/tasks/:task_id", "/images/tasks/:task_id/content",
			"/images/batches", "/images/batches/models", "/images/batches/:id", "/images/batches/:id/items",
			"/images/batches/:id/items/:custom_id/content", "/images/batches/:id/items/:custom_id/direct", "/images/batches/:id/items/:custom_id/content-url", "/images/batches/:id/result-files", "/images/batches/:id/download",
			"/videos/:request_id", "/videos/:request_id/content", "/videos/generations/:request_id", "/videos/generations/:request_id/content":
			return true
		}
	}
	return false
}
