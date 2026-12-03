package handler

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Media credentials expose only posted usage for their current channel, not
// the owner's wallet balance, subscription details or other API keys.
func (h *APIKeyHandler) StudioAgentUsage(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || c.GetString(middleware.StudioAgentKindKey) == "" || key == nil || key.GroupID == nil {
		response.Unauthorized(c, "Media key required")
		return
	}
	items, err := h.apiKeyService.StudioAgentCharges(c.Request.Context(), key)
	if !response.ErrorFrom(c, err) {
		response.Success(c, gin.H{"channel_id": *key.GroupID, "window_days": 30, "items": items})
	}
}

// Management is mounted on the existing authenticated user panel, never on the bearer API.
func (h *APIKeyHandler) StudioAgentManage(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	s, ok := middleware.GetAuthSubjectFromContext(c)
	kind := c.Param("kind")
	if !ok || s.UserID <= 0 {
		response.Unauthorized(c, "Login required")
		return
	}
	if !service.StudioAgentKind(kind) {
		response.NotFound(c, "Unknown media type")
		return
	}
	ctx := c.Request.Context()
	switch c.Request.Method {
	case http.MethodGet:
		channels, k, e := h.apiKeyService.StudioAgentSettings(ctx, s.UserID, kind)
		if e == nil && kind == "image" && h.walletSettings != nil && len(channels) > 0 {
			if cfg, cfgErr := h.walletSettings.ImageStudioWalletConfig(ctx); cfgErr == nil && cfg.GroupID > 0 {
				for i := range channels {
					if channels[i].ID == cfg.GroupID {
						channels[i].Recommended = true
					}
				}
				slices.SortStableFunc(channels, func(a, b service.StudioAgentChannel) int {
					if a.Recommended == b.Recommended {
						return 0
					}
					if a.Recommended {
						return -1
					}
					return 1
				})
			}
		}
		if !response.ErrorFrom(c, e) {
			response.Success(c, gin.H{"channels": channels, "key": k})
		}
	case http.MethodPost:
		var body struct {
			GroupIDs []int64 `json:"group_ids" binding:"required,min=1,max=12"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			response.BadRequest(c, "请选择 1–12 个授权渠道")
			return
		}
		id, token, e := h.apiKeyService.IssueStudioAgentKey(ctx, s.UserID, kind, body.GroupIDs)
		if !response.ErrorFrom(c, e) {
			response.Success(c, gin.H{"id": id, "token": token})
		}
	case http.MethodDelete:
		id, e := strconv.ParseInt(c.Param("id"), 10, 64)
		if e != nil || id <= 0 {
			response.NotFound(c, "Key not found")
			return
		}
		if !response.ErrorFrom(c, h.apiKeyService.RevokeStudioAgentKey(ctx, s.UserID, kind, id)) {
			response.Success(c, gin.H{"revoked": true})
		}
	}
}
