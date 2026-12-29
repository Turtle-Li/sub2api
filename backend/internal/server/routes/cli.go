package routes

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func RegisterCLIRoutes(r *gin.Engine, v1 *gin.RouterGroup, h *handler.Handlers, audit middleware.AuditLogMiddleware, settings *service.SettingService, limiter *middleware.PanelRateLimiter, keys *service.APIKeyService, subs *service.SubscriptionService, cfg *config.Config, rdb *redis.Client) {
	if h.CLIOAuth == nil {
		return
	}
	publicLimit := func(c *gin.Context) { c.AbortWithStatusJSON(503, gin.H{"error": "temporarily_unavailable"}) }
	deviceStartMinLimit := publicLimit
	deviceStartHourLimit := publicLimit
	tokenLimit := publicLimit
	if rdb != nil {
		rl := ratelimit.NewRateLimiter(rdb)
		opts := ratelimit.RateLimitOptions{FailureMode: ratelimit.RateLimitFailClose, IPv6PrefixBits: 64}
		publicLimit = rl.LimitWithOptions("cli-oauth", 60, time.Minute, opts)
		deviceStartMinLimit = rl.LimitWithOptions("cli-oauth-device-min", 5, time.Minute, opts)
		deviceStartHourLimit = rl.LimitWithOptions("cli-oauth-device-hour", 30, time.Hour, opts)
		tokenLimit = rl.LimitWithOptions("cli-oauth-token", 180, time.Minute, opts)
	}
	r.GET("/cli/skill.md", publicLimit, h.CLIOAuth.Skill)
	v1.GET("/cli/skill.md", publicLimit, h.CLIOAuth.Skill)
	r.GET("/cli/manifest.json", publicLimit, h.CLIOAuth.Manifest)
	v1.GET("/cli/manifest.json", publicLimit, h.CLIOAuth.Manifest)
	r.GET("/cli/install.sh", publicLimit, h.CLIOAuth.InstallScriptSH)
	v1.GET("/cli/install.sh", publicLimit, h.CLIOAuth.InstallScriptSH)
	r.GET("/cli/install.ps1", publicLimit, h.CLIOAuth.InstallScriptPS1)
	v1.GET("/cli/install.ps1", publicLimit, h.CLIOAuth.InstallScriptPS1)
	r.GET("/cli/downloads/:filename", publicLimit, h.CLIOAuth.DownloadBinary)
	v1.GET("/cli/downloads/:filename", publicLimit, h.CLIOAuth.DownloadBinary)
	oauth := v1.Group("/cli/oauth")
	oauth.GET("/metadata", publicLimit, h.CLIOAuth.Metadata)
	oauth.POST("/device", deviceStartMinLimit, deviceStartHourLimit, h.CLIOAuth.DeviceAuthorize)
	oauth.POST("/token", tokenLimit, h.CLIOAuth.Token)
	oauth.POST("/revoke", publicLimit, h.CLIOAuth.RevokeToken)
	var blocked func(context.Context) (bool, error)
	if settings != nil {
		blocked = settings.MachineBackendModeEnabled
	}
	if rdb == nil {
		limiter = nil
	}
	g := v1.Group("/cli/v1", middleware.CLIOAuthAuth(h.CLIOAuth.Service()), handler.CLIMediaActivityMiddleware(), middleware.CLIBackendMode(blocked), limiter.CLI(), h.CLIOAuth.CLIVersionHeaders(), gin.HandlerFunc(audit))
	registerCLIReadRoutes(g, h, settings, keys, subs, cfg)
	registerCLIWriteRoutes(g, h, settings, limiter, cfg)
}

func registerCLIWriteRoutes(g *gin.RouterGroup, h *handler.Handlers, settings *service.SettingService, limiter *middleware.PanelRateLimiter, cfg *config.Config) {
	if h.Gallery != nil {
		gallery := g.Group("/gallery", middleware.RequireCLIScope(useraccess.CanvasWrite), middleware.RequestBodyLimit(16<<10))
		gallery.POST("/publish", h.Gallery.Publish)
		gallery.DELETE("/items/:public_id", h.Gallery.Withdraw)
	}
	board := h.CreativeCanvas
	c := g.Group("/canvases", middleware.RequireCLIScope(useraccess.CanvasWrite))
	c.POST("", board.Create)
	c.PUT("/:id", board.Put)
	c.POST("/:id/duplicate", board.Duplicate)
	c.POST("/:id/storyboard", board.ApplyStoryboard)
	c.POST("/:id/director/patch", board.ApplyDirectorPatch)
	c.POST("/:id/nodes/:node/attempts", board.Bind)
	g.DELETE("/canvases/:id", middleware.RequireCLIScope(useraccess.CanvasDelete), board.Delete)
	image := h.BatchImage
	video := h.OpenAIGateway
	policy := handler.MediaStudioPolicyRoutes(settings)
	store := h.CLIOAuth.Service().PaidStore()
	limit := int64(512 << 20)
	imageLimit := int64(24 << 20)
	if cfg != nil {
		if cfg.Gateway.RequestBodyMemoryBudgetBytes > 0 {
			limit = min(limit, cfg.Gateway.RequestBodyMemoryBudgetBytes)
		}
		if cfg.Gateway.MaxBodySize > 0 {
			imageLimit = cfg.Gateway.MaxBodySize
		}
	}
	budget := httputil.NewBodyMemoryBudget(limit)
	if b := h.VideoBreakdown; b != nil {
		v := g.Group("/video-breakdown")
		v.GET("/capabilities", middleware.RequireCLIScope(useraccess.AccountRead), b.Capabilities)
		v.POST("/quote", middleware.RequireCLIScope(useraccess.AccountRead), b.Quote)
		v.POST("/jobs", middleware.RequireCLIScope(useraccess.VideoCreate), middleware.RequestBodyLimit(b.BodyLimit(), budget), b.Submit)
		v.GET("/jobs", middleware.RequireCLIScope(useraccess.AccountRead), b.List)
		v.GET("/jobs/:id", middleware.RequireCLIScope(useraccess.AccountRead), b.Get)
		v.GET("/jobs/:id/markdown", middleware.RequireCLIScope(useraccess.AccountRead), b.Markdown)
		v.POST("/jobs/:id/clone-plan", middleware.RequireCLIScope(useraccess.CanvasDirector), b.ClonePlan)
		v.POST("/jobs/:id/to-canvas", middleware.RequireCLIScope(useraccess.CanvasWrite), b.ToCanvas)
	}
	if h.MediaTools != nil {
		tools := g.Group("/media-tools", middleware.RequestBodyLimit(h.MediaTools.BodyLimit(), budget))
		tools.GET("/quota", middleware.RequireCLIScope(useraccess.AccountRead), h.MediaTools.Quota)
		tools.POST("/remove-bg", middleware.RequireCLIScope(useraccess.ImageCreate), h.MediaTools.RemoveBG)
		tools.POST("/inpaint", middleware.RequireCLIScope(useraccess.ImageCreate), h.MediaTools.Inpaint)
		tools.POST("/face-restore", middleware.RequireCLIScope(useraccess.ImageCreate), h.MediaTools.FaceRestore)
		tools.POST("/transcribe", middleware.RequireCLIScope(useraccess.AudioTTS), h.MediaTools.Transcribe)
	}
	if h.CanvasExport != nil {
		c.POST("/overlays", middleware.RequestBodyLimit(6<<20, budget), h.CanvasExport.UploadOverlay)
		c.POST("/:id/exports", middleware.RequestBodyLimit(256<<10, budget), h.CanvasExport.CreateExport)
		g.DELETE("/canvases/overlays/:overlay_id", middleware.RequireCLIScope(useraccess.CanvasDelete), h.CanvasExport.DeleteOverlay)
	}
	if h.AudioStudio != nil {
		bgm := g.Group("/audio/bgm", middleware.RequireCLIScope(useraccess.AudioBGM), middleware.RequestBodyLimit(64<<10, budget))
		bgm.POST("/quote", h.CLIOAuth.CLIBGM(h.AudioStudio, true))
		bgm.POST("", limiter.CLIPaid(), h.CLIOAuth.CLIBGM(h.AudioStudio, false))
		c.POST("/audio/assets", middleware.RequestBodyLimit(21<<20, budget), h.AudioStudio.Upload)
		g.DELETE("/canvases/audio/assets/:id", middleware.RequireCLIScope(useraccess.CanvasDelete), h.AudioStudio.DeleteAsset)
	}
	audio := g.Group("/audio/tts", middleware.RequireCLIScope(useraccess.AudioTTS), middleware.RequestBodyLimit(1<<20, budget))
	audio.Use(handler.ExpandCharacters(h.TeamWorkspace, "tts"))
	audio.POST("/quote", h.CLIOAuth.CLITTSWithAudio(video, h.Gateway, h.AudioStudio, true))
	audio.POST("", limiter.CLIPaid(), h.CLIOAuth.CLITTSWithAudio(video, h.Gateway, h.AudioStudio, false))
	director := g.Group("/director", middleware.RequireCLIScope(useraccess.CanvasDirector), middleware.RequestBodyLimit(512<<10, budget))
	director.Use(handler.ExpandCharacters(h.TeamWorkspace, "director"))
	director.POST("/quote", h.CLIOAuth.CLIDirector(video, board, true))
	director.POST("/run", limiter.CLIPaid(), h.CLIOAuth.CLIDirector(video, board, false))
	voices := g.Group("/voices", middleware.RequireCLIScope(useraccess.VoiceEnroll), middleware.RequestBodyLimit(16<<20, budget))
	voices.POST("/enroll/quote", h.CLIOAuth.CLIEnroll(video, true))
	voices.POST("", limiter.CLIPaid(), h.CLIOAuth.CLIEnroll(video, false))
	voices.PATCH("/:voice_id", limiter.CLIPaid(), video.UserUpdateCustomVoice)
	g.DELETE("/voices/:voice_id", middleware.RequireCLIScope(useraccess.VoiceDelete), limiter.CLIPaid(), h.CLIOAuth.CLIDeleteVoice(video))
	i := g.Group("/image/jobs", middleware.RequireCLIScope(useraccess.ImageCreate))
	v := g.Group("/video/jobs", middleware.RequireCLIScope(useraccess.VideoCreate))
	i.POST("/:id/cancel", image.ImageStudioWalletSession(settings, false), image.Cancel)
	for _, path := range []string{"/quote", ""} {
		// No legacy API key fallback on CLI paid writes, even on a future dispatch regression.
		bind := video.VideoStudioBind(func(c *gin.Context) {
			middleware.AbortWithError(c, 403, "CLI_GROUP_NOT_DELEGABLE", "Wallet binding required")
		})
		isQuote := path != ""
		imgChain := make([]gin.HandlerFunc, 0, 7)
		vidChain := make([]gin.HandlerFunc, 0, 8)
		if !isQuote {
			imgChain = append(imgChain, limiter.CLIPaid())
			vidChain = append(vidChain, limiter.CLIPaid())
		}
		var videoReader handler.CLIVideoJobReader
		if video != nil {
			videoReader = video.VideoStudioJobReader()
		}
		assetResolver := handler.ResolveAssetReferenceMiddleware(h.TeamWorkspace)
		imgChain = append(imgChain, middleware.RequestBodyLimit(imageLimit, budget), handler.ExpandCharacters(h.TeamWorkspace, "image"), assetResolver, handler.CLIPaidGate(store, "image:create", isQuote), image.ImageStudioWalletSession(settings, true), policy, image.CLIImagePreflight, handler.CLIDispatch(image.Submit))
		vidChain = append(vidChain, middleware.RequestBodyLimit(handler.VideoStudioBodyLimit, budget), handler.ExpandCharacters(h.TeamWorkspace, "video"), assetResolver, handler.CLIPaidGateWithVideoReader(store, videoReader, "video:create", isQuote), policy, video.PrepareVideoStudioSubmit, bind, middleware.RequireGroupAssignment(settings, middleware.OpenAIErrorWriter), handler.CLIDispatch(video.VideoStudioSubmit))
		i.POST(path, imgChain...)
		v.POST(path, vidChain...)
	}
	if h.TeamWorkspace != nil {
		assetsWrite := g.Group("/assets", middleware.RequireCLIScope(useraccess.CanvasWrite))
		assetsWrite.POST("/characters/assemble", h.TeamWorkspace.AssembleCharacterCard)
		assetsWrite.PATCH("/:public_id", h.TeamWorkspace.UpdateDigitalAsset)
		assetsWrite.POST("", h.TeamWorkspace.CLICreateDigitalAsset)
		assetsWrite.POST("/ephemeral/promote", h.TeamWorkspace.PromoteEphemeralToDigitalAsset(h.AudioStudio, h.BatchImage))
		assetsWrite.POST("/:public_id/items", h.TeamWorkspace.UploadDigitalAssetItem)
		g.DELETE("/assets/:public_id", middleware.RequireCLIScope(useraccess.CanvasDelete), h.TeamWorkspace.DeleteDigitalAsset)
	}
}
func registerCLIReadRoutes(g *gin.RouterGroup, h *handler.Handlers, settings *service.SettingService, keys *service.APIKeyService, subs *service.SubscriptionService, cfg *config.Config) {
	account := g.Group("", middleware.RequireCLIScope(useraccess.AccountRead))
	if h.Gallery != nil {
		account.GET("/gallery/items", h.Gallery.List)
	}
	if h.Library != nil {
		library := account.Group("/library")
		library.GET("/meta", h.Library.Meta)
		library.GET("/items", h.Library.ListItems)
		library.GET("/items/batch", h.Library.BatchGetItems)
		library.GET("/excluded", h.Library.ListExcludedSkills)
		library.POST("/recommend", middleware.RequestBodyLimit(8192), h.Library.RecommendWithDirector(h.OpenAIGateway, settings))
		library.GET("/items/:id", h.Library.GetItem)
	}
	account.GET("/me", h.CLIOAuth.Me)
	account.GET("/capabilities", h.CLIOAuth.Capabilities)
	account.GET("/director/capabilities", h.CLIOAuth.CLIDirectorCapabilities(h.OpenAIGateway))
	c := g.Group("/canvases", middleware.RequireCLIScope(useraccess.CanvasRead))
	c.GET("", h.CreativeCanvas.List)
	c.GET("/:id", h.CreativeCanvas.Get)
	c.GET("/director/capabilities", h.CreativeCanvas.DirectorCapabilities)
	if h.CanvasExport != nil {
		c.GET("/export-capabilities", h.CanvasExport.Capabilities)
		c.GET("/overlays", h.CanvasExport.ListOverlays)
		c.GET("/overlays/:overlay_id/content", h.CanvasExport.OverlayContent)
		c.GET("/:id/exports", h.CanvasExport.ListExports)
		c.GET("/:id/exports/:export_id", h.CanvasExport.GetExport)
		c.GET("/:id/exports/:export_id/content", h.CanvasExport.ExportContent)
	}
	if h.AudioStudio != nil {
		c.GET("/audio/catalog", h.AudioStudio.Catalog)
		c.GET("/audio/assets", h.AudioStudio.ListAssets)
		c.GET("/audio/assets/:id", h.AudioStudio.GetAsset)
		c.GET("/audio/assets/:id/content", h.AudioStudio.AssetContent)
		c.GET("/audio/presets/:preset_id/content", h.AudioStudio.PresetBGMContent)
	}
	b := h.BatchImage
	i := g.Group("/image/jobs", middleware.RequireCLIScope(useraccess.ImageRead), b.ImageStudioWalletSession(settings, false))
	i.GET("", b.List)
	i.GET("/:id", b.Get)
	i.GET("/:id/items", b.Items)
	i.GET("/:id/result-files", b.ResultFiles)
	i.GET("/:id/items/:custom_id/content", b.ItemContent)
	i.GET("/:id/items/:custom_id/thumbnail", b.ItemThumbnail)
	i.GET("/:id/download", b.Download)
	gateway := h.OpenAIGateway
	g.GET("/video/models", middleware.RequireCLIScope(useraccess.VideoRead), handler.MediaStudioPolicyRoutes(settings), gateway.VideoStudioModels)
	video := g.Group("/video/jobs", middleware.RequireCLIScope(useraccess.VideoRead))
	video.GET("", gateway.VideoStudioList)
	job := video.Group("/:id", gateway.PrepareVideoStudioRead, gateway.VideoStudioBind(middleware.OwnedSessionKeyAuth(keys, subs, cfg, handler.VideoStudioKeyID)), middleware.RequireGroupAssignment(settings, middleware.OpenAIErrorWriter))
	job.GET("", gateway.VideoStudioGet)
	job.GET("/poster", gateway.VideoStudioPoster)
	job.GET("/direct", gateway.VideoStudioContentURL)
	job.GET("/content-url", gateway.VideoStudioContentURL)
	job.GET("/content", gateway.CLIVideoStudioContent)
	voices := g.Group("/voices", middleware.RequireCLIScope(useraccess.VoiceRead))
	voices.GET("", gateway.UserListCustomVoices)
	voices.GET("/:voice_id", gateway.UserGetCustomVoice)
	if h.TeamWorkspace != nil {
		cliAssets := g.Group("/assets", middleware.RequireCLIScope(useraccess.AccountRead))
		cliAssets.GET("/characters", h.TeamWorkspace.ListCharacterCards)
		cliAssets.GET("/:public_id/character-bundle", h.TeamWorkspace.GetCharacterCardBundle)
		cliAssets.POST("/characters/resolve", h.TeamWorkspace.ResolveCharacterCards)
		cliAssets.GET("", h.TeamWorkspace.CLIListDigitalAssets)
		cliAssets.GET("/ephemeral", h.TeamWorkspace.ListEphemeralCloudMedia)
		cliAssets.GET("/:public_id", h.TeamWorkspace.CLIGetDigitalAsset)
		cliAssets.POST("/:public_id/resolve", h.TeamWorkspace.CLIResolveDigitalAsset)
	}
}
