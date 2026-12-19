package handler

import (
	"log/slog"
	"regexp"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ModelPlazaMediaHandler serves the read-only media & published bundle projection
// at GET /api/v1/model-plaza/media.
//
// Access rules mirror ModelPlazaHandler.Get:
//   - Requires both model plaza and settings.model_plaza_media_projection.enabled (404 otherwise).
//   - Enforces RequireAuth when enabled (401 for anonymous requests).
//   - Authenticated callers resolve group visibility (errors fail closed) and user group rates
//     (degraded to group defaults on transient error).
type ModelPlazaMediaHandler struct {
	mediaService   *service.ModelPlazaMediaService
	apiKeyService  *service.APIKeyService
	settingService *service.SettingService
}

func NewModelPlazaMediaHandler(
	mediaService *service.ModelPlazaMediaService,
	apiKeyService *service.APIKeyService,
	settingService *service.SettingService,
) *ModelPlazaMediaHandler {
	return &ModelPlazaMediaHandler{
		mediaService:   mediaService,
		apiKeyService:  apiKeyService,
		settingService: settingService,
	}
}

// Get handles GET /api/v1/model-plaza/media.
func (h *ModelPlazaMediaHandler) Get(c *gin.Context) {
	if h == nil || h.settingService == nil || h.mediaService == nil {
		response.NotFound(c, "Model plaza media projection is not enabled")
		return
	}
	ctx := c.Request.Context()
	rt := h.settingService.GetModelPlazaRuntime(ctx)
	if !rt.Enabled {
		response.NotFound(c, "Model plaza is not enabled")
		return
	}
	projCfg := h.settingService.ModelPlazaMediaProjectionConfig(ctx)
	if !projCfg.Enabled {
		response.NotFound(c, "Model plaza media projection is not enabled")
		return
	}

	subject, authed := middleware.GetAuthSubjectFromContext(c)
	if rt.RequireAuth && !authed {
		response.Unauthorized(c, "Authentication required")
		return
	}

	var allowedGroups map[int64]struct{}
	var restrictPublicGroups bool
	var userRates map[int64]float64
	if authed {
		if h.apiKeyService == nil {
			response.Error(c, 503, "Model catalog temporarily unavailable")
			return
		}
		var err error
		allowedGroups, restrictPublicGroups, err = h.apiKeyService.GetUserGroupVisibility(ctx, subject.UserID)
		if err != nil {
			response.InternalError(c, "Cannot load model catalog")
			return
		}
		userRates, err = h.apiKeyService.GetUserGroupRates(ctx, subject.UserID)
		if err != nil {
			slog.Warn("model_plaza_media_user_rates_failed", "error", err, "user_id", subject.UserID)
			userRates = nil
		}
	}

	catalog, err := h.mediaService.Project(ctx, allowedGroups, restrictPublicGroups, userRates)
	if err != nil {
		slog.Warn("model_plaza_media_projection_failed", "error", err)
		response.InternalError(c, "Cannot load model catalog")
		return
	}

	acceptLang := c.GetHeader("Accept-Language")
	for i := range catalog.Groups {
		catalog.Groups[i].Name, catalog.Groups[i].Description = catalog.Groups[i].I18n.Localize(
			acceptLang, catalog.Groups[i].Name, catalog.Groups[i].Description,
		)
	}
	for i := range catalog.Bundles {
		catalog.Bundles[i].Name, catalog.Bundles[i].Description = catalog.Bundles[i].I18n.Localize(
			acceptLang, catalog.Bundles[i].Name, catalog.Bundles[i].Description,
		)
	}

	sanitizePublicMediaCatalog(catalog)
	c.Writer.Header().Add("Vary", "Accept-Language")
	c.Header("Cache-Control", "no-store")
	response.Success(c, catalog)
}

// The projection never copies routing diagnostics. Operator-provided labels,
// references and translations are a second input, independent of that decision.
var privateMediaTerm = regexp.MustCompile(`(?i)upstream|cooling|channel|relay|上游|冷却|渠道|代理`)

func sanitizePublicMediaCatalog(c *service.MediaPlazaCatalog) {
	clean := func(s string) string {
		if privateMediaTerm.MatchString(s) {
			return ""
		}
		return s
	}
	for i := range c.Groups {
		g := &c.Groups[i]
		g.Name, g.Description = clean(g.Name), clean(g.Description)
		g.Models = slices.DeleteFunc(g.Models, func(m service.MediaPlazaModel) bool { return privateMediaTerm.MatchString(m.ID) })
		for j := range g.Models {
			m := &g.Models[j]
			m.Label, m.Provider, m.ReplacementModel = clean(m.Label), clean(m.Provider), clean(m.ReplacementModel)
			if m.Label == "" {
				m.Label = m.ID
			}
			m.Official = slices.DeleteFunc(m.Official, func(o service.MediaPlazaOfficialPrice) bool {
				return privateMediaTerm.MatchString(o.SourceName) || privateMediaTerm.MatchString(o.SourceURL) || privateMediaTerm.MatchString(o.Tier)
			})
		}
	}
	for i := range c.Bundles {
		b := &c.Bundles[i]
		b.Name, b.Description = clean(b.Name), clean(b.Description)
		for j := range b.Slots {
			s := &b.Slots[j]
			s.LeafGroupName, s.Pattern = clean(s.LeafGroupName), clean(s.Pattern)
			s.ModelPreview = slices.DeleteFunc(s.ModelPreview, privateMediaTerm.MatchString)
		}
	}
}
