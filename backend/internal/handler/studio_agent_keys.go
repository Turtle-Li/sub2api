package handler

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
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

func (h *APIKeyHandler) annotateStudioAgentChannels(ctx context.Context, kind string, channels []service.StudioAgentChannel) ([]service.StudioAgentChannel, *service.StudioAgentChannel) {
	if kind == "image" && h.walletSettings != nil && len(channels) > 0 {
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
	for i := range channels {
		if channels[i].Recommended {
			ch := channels[i]
			return channels, &ch
		}
	}
	return channels, nil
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
		if response.ErrorFrom(c, e) {
			return
		}
		channels, targetChannel := h.annotateStudioAgentChannels(ctx, kind, channels)
		var plainKeyDTO *dto.APIKey
		if targetChannel != nil {
			plainKey, pkErr := h.apiKeyService.FindStudioAgentPlainKey(ctx, s.UserID, targetChannel.ID)
			if response.ErrorFrom(c, pkErr) {
				return
			}
			if plainKey != nil {
				plainKeyDTO = dto.APIKeyFromService(plainKey).Localized(c.GetHeader("Accept-Language"))
			}
		}
		var guideMarkdown string
		if h.guideSettings != nil {
			if snapshot, guideErr := h.guideSettings.StudioAgentGuide(ctx, kind); guideErr == nil {
				guideMarkdown = snapshot.Markdown
			} else {
				logger.FromContext(ctx).Warn("studio_agent.guide_load_failed", zap.String("kind", kind), zap.Error(guideErr))
			}
		}
		response.Success(c, gin.H{
			"channels":       channels,
			"key":            k,
			"target_channel": targetChannel,
			"plain_key":      plainKeyDTO,
			"guide_markdown": guideMarkdown,
		})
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

// StudioAgentEnsurePlainKey returns an existing usable regular API key bound to
// the dedicated unified studio group for kind ("image" or "video"), or creates
// one automatically when none exists yet.
func (h *APIKeyHandler) StudioAgentEnsurePlainKey(c *gin.Context) {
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
	channels, err := h.apiKeyService.StudioAgentChannels(ctx, s.UserID, kind)
	if response.ErrorFrom(c, err) {
		return
	}
	_, targetChannel := h.annotateStudioAgentChannels(ctx, kind, channels)
	if targetChannel == nil {
		label := "生图"
		if kind == "video" {
			label = "生视频"
		}
		response.Forbidden(c, "当前账号暂未开通「"+label+"」分组权限")
		return
	}
	apiKey, created, err := h.apiKeyService.EnsureStudioAgentPlainKey(ctx, s.UserID, kind, targetChannel.ID)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, gin.H{
		"channel": targetChannel,
		"key":     dto.APIKeyFromService(apiKey).Localized(c.GetHeader("Accept-Language")),
		"created": created,
	})
}
