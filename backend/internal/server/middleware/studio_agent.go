package middleware

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const StudioAgentKindKey = "auth.studio-agent.kind"

type studioAgentReader interface {
	apiKeyLastUsedToucher
	StudioAgentDirectory(context.Context, string, string) ([]service.StudioAgentChannel, error)
	ResolveStudioAgentBinding(context.Context, string, string, int64) (*service.APIKey, error)
}

// No cookies, query-string credentials, supplied key IDs, workspace grants or fallback to JWT.
func StudioAgentAuth(keys *service.APIKeyService, cfg *config.Config, kind string, directory bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rejectInvalidAuthAbuse(c, keys) {
			AbortWithError(c, 429, "INVALID_AUTH_RATE_LIMITED", "Too many invalid authentication attempts")
			return
		}
		serveStudioAgent(c, keys, cfg, kind, directory, func() { recordInvalidAuthFailure(c, keys) })
	}
}
func serveStudioAgent(c *gin.Context, keys studioAgentReader, cfg *config.Config, kind string, directory bool, invalid func()) {
	c.Header("Cache-Control", "private, no-store")
	deny := func() {
		invalid()
		AbortWithError(c, http.StatusUnauthorized, "STUDIO_AGENT_INVALID", "Use an active key for this media type and channel")
	}
	h := c.Request.Header.Values("Authorization")
	if !service.StudioAgentKind(kind) || len(h) != 1 || apiKeyHeadersTooLarge(c) || c.GetHeader("X-API-Key") != "" || c.GetHeader("X-Goog-Api-Key") != "" || c.Query("key") != "" || c.Query("api_key") != "" {
		deny()
		return
	}
	scheme, raw, ok := strings.Cut(h[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(raw, "stm1."+kind+".") || len(raw) > 128 {
		deny()
		return
	}
	failure := func(e error) {
		if errors.Is(e, service.ErrStudioAgentInvalid) {
			deny()
		} else {
			AbortWithError(c, 503, "STUDIO_AGENT_UNAVAILABLE", "Could not verify media authorization")
		}
	}
	if directory {
		items, e := keys.StudioAgentDirectory(c.Request.Context(), kind, raw)
		if e != nil {
			failure(e)
			return
		}
		c.JSON(200, gin.H{"data": items})
		return
	}
	g, e := strconv.ParseInt(c.Param("channel"), 10, 64)
	if e != nil || g <= 0 {
		deny()
		return
	}
	k, e := keys.ResolveStudioAgentBinding(c.Request.Context(), kind, raw, g)
	if e != nil {
		failure(e)
		return
	}
	if k == nil || k.ID <= 0 || k.IsExpired() || k.Status == service.StatusAPIKeyExpired {
		deny()
		return
	}
	c.Set(StudioAgentKindKey, kind)
	admitLoadedAPIKey(c, k, keys, nil, cfg)
}
