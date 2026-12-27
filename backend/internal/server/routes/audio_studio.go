package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// RegisterAudioStudioRoutes mounts JWT-authenticated zero-key Audio Studio endpoints
// (/api/v1/audio-studio/*) and wires the internal unified TTS gateway dispatcher so
// canvas TTS reuses the exact multi-platform routing, custom voice isolation,
// content moderation, and unified billing ledger of /v1/audio/speech.
func RegisterAudioStudioRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	jwtAuth middleware.JWTAuthMiddleware,
	auditLog middleware.AuditLogMiddleware,
	panelRateLimiter *middleware.PanelRateLimiter,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	settingService *service.SettingService,
	compositeResolver *service.CompositeRouteResolver,
	cfg *config.Config,
) {
	if v1 == nil || h == nil || h.AudioStudio == nil {
		return
	}
	if h.OpenAIGateway != nil || h.Gateway != nil {
		h.AudioStudio.SetTTSDispatcher(buildUnifiedAudioStudioTTSDispatcher(
			h, apiKeyService, subscriptionService, settingService, compositeResolver, cfg,
		))
	}

	group := v1.Group("/audio-studio")
	if jwtAuth != nil {
		group.Use(gin.HandlerFunc(jwtAuth))
	}
	if settingService != nil {
		group.Use(middleware.BackendModeUserGuard(settingService))
	}
	if panelRateLimiter != nil {
		group.Use(panelRateLimiter.Global())
	}

	group.GET("/catalog", h.AudioStudio.Catalog)
	group.GET("/presets/:preset_id/content", h.AudioStudio.PresetBGMContent)
	group.GET("/assets", h.AudioStudio.ListAssets)
	group.GET("/assets/:id", h.AudioStudio.GetAsset)
	group.GET("/assets/:id/content", h.AudioStudio.AssetContent)
	group.POST("/bgm/quote", h.AudioStudio.QuoteBGM)

	if auditLog != nil {
		group.POST("/tts", gin.HandlerFunc(auditLog), handler.ExpandCharacters(h.TeamWorkspace, "tts"), h.AudioStudio.GenerateTTS)
		group.POST("/upload", gin.HandlerFunc(auditLog), h.AudioStudio.Upload)
		group.POST("/bgm", gin.HandlerFunc(auditLog), h.AudioStudio.SubmitBGM)
		group.DELETE("/assets/:id", gin.HandlerFunc(auditLog), h.AudioStudio.DeleteAsset)
	} else {
		group.POST("/tts", handler.ExpandCharacters(h.TeamWorkspace, "tts"), h.AudioStudio.GenerateTTS)
		group.POST("/upload", h.AudioStudio.Upload)
		group.POST("/bgm", h.AudioStudio.SubmitBGM)
		group.DELETE("/assets/:id", h.AudioStudio.DeleteAsset)
	}
}

func buildUnifiedAudioStudioTTSDispatcher(
	h *handler.Handlers,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	settingService *service.SettingService,
	compositeResolver *service.CompositeRouteResolver,
	cfg *config.Config,
) handler.AudioStudioTTSDispatch {
	allowlist := middleware.GatewayGroupModelAllowlist()
	compositeMW := compositeTargetPlatformMiddleware(compositeResolver)
	requireGroup := middleware.RequireGroupAssignment(settingService, middleware.OpenAIErrorWriter)
	ttsExec := unifiedTTSRouteHandler(h)

	return func(parent *gin.Context, key *service.APIKey, body []byte) (int, string, []byte) {
		rec, subCtx := handler.BuildAudioStudioSubRequest(parent, body)
		handler.InboundEndpointMiddleware()(subCtx)
		if !subCtx.IsAborted() {
			middleware.AdmitOwnedSessionKey(subCtx, key, apiKeyService, subscriptionService, cfg)
		}
		if !subCtx.IsAborted() {
			allowlist(subCtx)
		}
		if !subCtx.IsAborted() {
			compositeMW(subCtx)
		}
		if !subCtx.IsAborted() {
			requireGroup(subCtx)
		}
		if !subCtx.IsAborted() {
			ttsExec(subCtx)
		}
		status := rec.Code
		if status == 0 {
			status = http.StatusOK
		}
		return status, rec.Header().Get("Content-Type"), rec.Body.Bytes()
	}
}
