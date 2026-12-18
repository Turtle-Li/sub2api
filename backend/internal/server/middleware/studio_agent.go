package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const StudioAgentKindKey = "auth.studio-agent.kind"

type studioAgentAuthMode uint8

const (
	studioAgentModeChannel studioAgentAuthMode = iota
	studioAgentModeDirectory
	studioAgentModeDirect
)

type studioAgentReader interface {
	apiKeyLastUsedToucher
	StudioAgentDirectory(context.Context, string, string) ([]service.StudioAgentChannel, error)
	ResolveStudioAgentBinding(context.Context, string, string, int64) (*service.APIKey, error)
	ResolvePlainStudioAgentKey(context.Context, string, string, int64) (*service.APIKey, error)
}

// No cookies, query-string credentials, supplied key IDs, workspace grants or fallback to JWT.
func StudioAgentAuth(keys *service.APIKeyService, cfg *config.Config, kind string, directory bool) gin.HandlerFunc {
	mode := studioAgentModeChannel
	if directory {
		mode = studioAgentModeDirectory
	}
	return studioAgentAuthWithMode(keys, cfg, kind, mode)
}

// StudioAgentDirectAuth authenticates /v1/media/{image|video}/* directly without
// requiring a /channels/:channel segment. Regular API keys resolve to their own
// bound group; single-channel legacy stm1.* keys also resolve directly.
func StudioAgentDirectAuth(keys *service.APIKeyService, cfg *config.Config, kind string) gin.HandlerFunc {
	return studioAgentAuthWithMode(keys, cfg, kind, studioAgentModeDirect)
}

func studioAgentAuthWithMode(keys *service.APIKeyService, cfg *config.Config, kind string, mode studioAgentAuthMode) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rejectInvalidAuthAbuse(c, keys) {
			AbortWithError(c, 429, "INVALID_AUTH_RATE_LIMITED", "Too many invalid authentication attempts")
			return
		}
		serveStudioAgent(c, keys, cfg, kind, mode, func() { recordInvalidAuthFailure(c, keys) })
	}
}

func serveStudioAgent(c *gin.Context, keys studioAgentReader, cfg *config.Config, kind string, mode studioAgentAuthMode, invalid func()) {
	if kind == "video" && c.Request.Method == http.MethodGet && (strings.HasSuffix(c.FullPath(), "/jobs") || strings.Contains(c.FullPath(), "/jobs/:id")) {
		c.Request = c.Request.WithContext(service.WithVideoStudioHistoryRead(c.Request.Context()))
	}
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
	raw = strings.TrimSpace(raw)
	if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" || len(raw) > service.MaxAPIKeyCredentialBytes {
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

	if strings.HasPrefix(raw, "stm1.") {
		if !strings.HasPrefix(raw, "stm1."+kind+".") || len(raw) > 128 {
			deny()
			return
		}
		switch mode {
		case studioAgentModeDirectory:
			items, e := keys.StudioAgentDirectory(c.Request.Context(), kind, raw)
			if e != nil {
				failure(e)
				return
			}
			c.JSON(200, gin.H{"data": items})
			return
		case studioAgentModeDirect:
			items, e := keys.StudioAgentDirectory(c.Request.Context(), kind, raw)
			if e != nil {
				failure(e)
				return
			}
			if len(items) == 0 {
				deny()
				return
			}
			if len(items) > 1 {
				AbortWithError(c, http.StatusBadRequest, "STUDIO_AGENT_CHANNEL_REQUIRED", "Multi-channel key requires /channels/{id}; regular API keys can call this endpoint directly")
				return
			}
			k, e := keys.ResolveStudioAgentBinding(c.Request.Context(), kind, raw, items[0].ID)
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
			return
		default:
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
			return
		}
	}

	var requiredGroup int64
	if mode == studioAgentModeChannel {
		g, e := strconv.ParseInt(c.Param("channel"), 10, 64)
		if e != nil || g <= 0 {
			deny()
			return
		}
		requiredGroup = g
	}
	k, e := keys.ResolvePlainStudioAgentKey(c.Request.Context(), kind, raw, requiredGroup)
	if e != nil {
		failure(e)
		return
	}
	if k == nil || k.ID <= 0 || k.IsExpired() || k.Status == service.StatusAPIKeyExpired {
		deny()
		return
	}
	if mode == studioAgentModeDirectory {
		if !k.IsActive() && k.Status != service.StatusAPIKeyQuotaExhausted {
			deny()
			return
		}
		if len(k.IPWhitelist) > 0 || len(k.IPBlacklist) > 0 {
			clientIP := ip.GetSecurityClientIP(c, cfg != nil && cfg.TrustForwardedIPForAPIKeyACL())
			allowed, _ := ip.CheckIPRestrictionWithCompiledRules(clientIP, k.CompiledIPWhitelist, k.CompiledIPBlacklist)
			if !allowed {
				if clientIP == "" {
					clientIP = "unknown"
				}
				AbortWithError(c, http.StatusForbidden, "ACCESS_DENIED", fmt.Sprintf("Access denied. Your IP is %s", clientIP))
				return
			}
		}
		c.JSON(200, gin.H{"data": []service.StudioAgentChannel{{ID: *k.GroupID, Name: k.Group.Name}}})
		return
	}
	c.Set(StudioAgentKindKey, kind)
	admitLoadedAPIKey(c, k, keys, nil, cfg)
}
