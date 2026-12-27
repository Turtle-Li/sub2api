package routes

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// RegisterGatewayRoutes 注册 API 网关路由（Claude/OpenAI/Gemini 兼容）
func RegisterGatewayRoutes(
	r *gin.Engine,
	h *handler.Handlers,
	apiKeyAuth middleware.APIKeyAuthMiddleware,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	opsService *service.OpsService,
	settingService *service.SettingService,
	compositeResolver *service.CompositeRouteResolver,
	cfg *config.Config,
) {
	if cfg.DigitalHuman.TokyoIngestReady() {
		r.PUT(service.DigitalHumanUploadPrefix+":ticket", h.OpenAIGateway.DigitalHumanUpload)
	}
	bodyMemoryBudget := pkghttputil.NewBodyMemoryBudget(cfg.Gateway.RequestBodyMemoryBudgetBytes)
	bodyGate := pkghttputil.NewLargeRequestBodyGate(cfg.Gateway.LargeRequestBodyThresholdBytes,
		cfg.Gateway.LargeRequestBodyMaxInFlight, cfg.Gateway.LargeRequestBodyMaxWaiters,
		time.Duration(cfg.Gateway.LargeRequestBodyWaitMs)*time.Millisecond)
	bodyLimit := middleware.GatewayRequestBodyLimit(cfg.Gateway.MaxBodySize, cfg.Server.MaxRequestBodySize, bodyMemoryBudget, bodyGate)
	textBodyLimit := middleware.GatewayRequestBodyLimit(cfg.Gateway.TextMaxBodySize, cfg.Server.MaxRequestBodySize, bodyMemoryBudget, bodyGate)
	// 分组链上的中间件（白名单、字段歧义检查、合成路由）会在 handler 之前读完
	// 请求体，路由级的上限来不及生效；纯文本入口的上限必须在分组层按路由选择。
	textBodyRoutes := map[string]bool{
		"/v1/systemone":                   true,
		"/v1/alpha/search":                true,
		"/v1/completions":                 true,
		"/v1/embeddings":                  true,
		"/backend-api/codex/alpha/search": true,
	}
	groupBodyLimit := func(c *gin.Context) {
		if textBodyRoutes[c.FullPath()] {
			textBodyLimit(c)
			return
		}
		bodyLimit(c)
	}
	clientRequestID := middleware.ClientRequestID()
	opsErrorLogger := handler.OpsErrorLoggerMiddleware(opsService)
	endpointNorm := handler.InboundEndpointMiddleware()
	if h.BatchImage != nil && settingService != nil {
		h.BatchImage.SetImageStudioWalletSettings(settingService)
		if h.Gateway != nil {
			h.Gateway.SetImageStudioWalletModels(h.BatchImage.AggregatedWalletModelIDs)
			h.BatchImage.SetGeminiRealtimeImages(h.Gateway.ServeAggregatedGeminiOpenAIImages)
		}
	}
	registerStudioAgentRoutes(r, h, apiKeyService, cfg, groupBodyLimit, bodyMemoryBudget, clientRequestID, opsErrorLogger, endpointNorm, handler.MediaStudioPolicyRoutes(settingService))
	var videoReadEnabled func(context.Context, *service.APIKey) bool
	if h != nil && h.OpenAIGateway != nil {
		videoReadEnabled = h.OpenAIGateway.IsVideoReadBridgeEnabledForAPIKey
	}
	compositeTarget := compositeTargetPlatformMiddleware(compositeResolver, videoReadEnabled)
	compositeGeminiTarget := compositeGeminiTargetPlatformMiddleware(compositeResolver)

	// 未分组 Key 拦截中间件（按协议格式区分错误响应）
	requireGroupAnthropic := middleware.RequireGroupAssignment(settingService, middleware.AnthropicErrorWriter)
	requireGroupGoogle := middleware.RequireGroupAssignment(settingService, middleware.GoogleErrorWriter)

	// 分组级模型白名单准入：在 apiKeyAuth 之后、compositeTarget 之前，
	// 保证校验发生在合成路由改写与调度之前，且只看客户端书写的模型名。
	groupModelAllowlist := middleware.GatewayGroupModelAllowlist()

	// 对所有分组拒绝重复声明的请求字段，避免计费、策略与转发解析出不同结果。
	// 保留白名单原有拒绝响应，并在合成路由改写之前校验。
	rejectConflictingFields := middleware.RejectConflictingRequestFields()
	bundles := handler.VirtualBundleHandler{Keys: apiKeyService, Settings: settingService, Gateway: h.Gateway, Composite: compositeResolver}
	bundleRoute := middleware.BundleGateway(apiKeyService, settingService, bundles.Directory, func(ctx context.Context, user, key, entry int64, scope, id string) (int64, string, error) {
		if scope == "images_realtime" && !service.IsMuseImageTaskID(id) {
			return h.AsyncImage.BundleTaskOwner(ctx, user, key, entry, id)
		}
		return h.OpenAIGateway.BundleCachedMediaOwner(ctx, user, key, entry, scope, id)
	})

	// 单目标与账号池统一走 dispatcher：池候选全属 OpenAI 兼容族进 OpenAI
	// CountTokens，其余（跨族池 / 非兼容族单目标）落通用网关。
	countTokensHandler := func(c *gin.Context) {
		dispatchOpenAICompatibleCountTokens(c, h.OpenAIGateway.CountTokens, h.OpenAIGateway.GrokCountTokens, h.Gateway.CountTokens)
	}
	codexModelsHandler := func(c *gin.Context) {
		dispatchCodexModelsGateway(c, h.OpenAIGateway.CodexModels, h.Gateway.CodexModels)
	}
	modelsHandler := func(c *gin.Context) {
		// The download UI selects the manifest format without pinning a client
		// version; the service then uses its automatically maintained identity.
		if c.Query("format") == "codex" || c.Query("client_version") != "" {
			codexModelsHandler(c)
			return
		}
		h.Gateway.Models(c)
	}
	isOpenAIOnlyEndpointGatewayPlatform := func(c *gin.Context) bool {
		return getGroupPlatform(c) == service.PlatformOpenAI
	}
	imagesHandler := func(c *gin.Context) {
		switch getGroupPlatform(c) {
		case service.PlatformOpenAI:
			h.OpenAIGateway.Images(c)
		case service.PlatformGrok:
			h.OpenAIGateway.GrokImages(c)
		default:
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{
				"error": gin.H{
					"type":    "not_found_error",
					"message": "Images API is not supported for this platform",
				},
			})
		}
	}
	batchImagesHandler := h.AsyncImage.AutoSubmitBatch(imagesHandler)
	museImagesOr := func(fallback gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			key, ok := middleware.GetAPIKeyFromContext(c)
			if ok && key != nil && key.Group != nil && key.Group.Platform == service.PlatformOpenAI &&
				key.Group.ModelAllowlist.Allows(service.MuseImageModel) {
				body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
				if err != nil {
					if middleware.RejectRequestBodyMemoryOverload(c, err) {
						return
					}
					failure := pkghttputil.DescribeRequestBodyReadFailure(c.Request, err)
					c.JSON(failure.Status, gin.H{"error": gin.H{"type": "invalid_request_error", "message": failure.Message}})
					return
				}
				requestmodel.ResetRequestBody(c.Request, body)
				models := requestmodel.FromBodyCandidates(c.FullPath(), c.GetHeader("Content-Type"), body)
				if slices.Contains(models, service.MuseImageModel) || (len(models) == 0 && groupExplicitlyAllowsMuse(key.Group, service.MuseImageModel)) {
					if key.IsTeamCredential() {
						if key.BundleDecision != nil {
							middleware.AbortWithError(c, http.StatusForbidden, "TEAM_ASYNC_MEDIA_NOT_SUPPORTED", "团队 API Key 不支持 Muse 异步生图。")
							return
						}
						middleware.AbortWithError(c, http.StatusForbidden, "TEAM_ENDPOINT_NOT_SUPPORTED", "团队 API Key 不支持 Muse 异步生图。")
						return
					}
					h.OpenAIGateway.MuseImages(c)
					return
				}
			}
			fallback(c)
		}
	}
	museImagesGeneration := museImagesOr(batchImagesHandler)
	museImagesEdit := museImagesOr(imagesHandler)
	museImagesAsync := museImagesOr(h.AsyncImage.Submit)
	if h.BatchImage != nil {
		museImagesGeneration = h.BatchImage.AggregatedOpenAIImagesMiddleware(museImagesGeneration)
		museImagesEdit = h.BatchImage.AggregatedOpenAIImagesMiddleware(museImagesEdit)
		museImagesAsync = h.BatchImage.AggregatedOpenAIImagesMiddleware(museImagesAsync)
	}
	imageTaskStatus := func(c *gin.Context) {
		if service.IsMuseImageTaskID(c.Param("task_id")) {
			h.OpenAIGateway.MuseImageStatus(c)
			return
		}
		h.AsyncImage.Get(c)
	}
	imageTaskContent := func(c *gin.Context) {
		if !service.IsMuseImageTaskID(c.Param("task_id")) {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Image task not found"}})
			return
		}
		h.OpenAIGateway.MuseImageContent(c)
	}
	videoGenerationHandler := func(c *gin.Context) {
		if key, ok := middleware.GetAPIKeyFromContext(c); ok && key != nil && key.Group != nil && key.Group.Platform == service.PlatformOpenAI {
			if service.IsCCVideoGroup(key.Group) {
				h.OpenAIGateway.CCVideoGeneration(c)
				return
			}
			if service.IsKlingVideoGroup(key.Group) {
				h.OpenAIGateway.KlingVideoGeneration(c)
				return
			}
			if service.IsHiAPIVideoGroup(key.Group) {
				h.OpenAIGateway.HiAPIVideoGeneration(c)
				return
			}
			if service.IsGoodPutVideoGroup(key.Group) {
				h.OpenAIGateway.GoodPutVideoGeneration(c)
				return
			}
			body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Failed to read request body"}})
				return
			}
			requestmodel.ResetRequestBody(c.Request, body)
			model := strings.TrimSpace(requestmodel.FromBody(c.GetHeader("Content-Type"), body))
			unified := service.IsUnifiedVideoGroup(key.Group)
			switch {
			case service.IsDigitalHumanVideoModel(model) && (unified || service.IsDigitalHumanVideoGroup(key.Group)):
				h.OpenAIGateway.DigitalHumanVideoGeneration(c, body)
			case unified && service.IsCCVideoModel(model):
				h.OpenAIGateway.CCVideoGeneration(c)
			case unified && model == service.KlingVideoModel:
				h.OpenAIGateway.KlingVideoGeneration(c)
			case unified && service.IsGoodPutVideoModel(model):
				h.OpenAIGateway.GoodPutVideoGeneration(c)
			case model == service.MuseVideoModel || (model == "" && key.Group.IsMuseMediaOnly() && groupExplicitlyAllowsMuse(key.Group, service.MuseVideoModel)):
				// Native Muse requests may omit model on a dedicated Muse key.
				h.OpenAIGateway.MuseVideoGeneration(c)
			default:
				handler.UnsupportedVideoLane(c)
			}
			return
		}
		// Video status/content lookups below already allow Composite groups; keep
		// task creation aligned so composite keys that route to Grok accounts can
		// submit video generation jobs.
		if platform := getGroupPlatform(c); platform == service.PlatformGrok || platform == service.PlatformComposite {
			h.OpenAIGateway.GrokVideoGeneration(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Videos API is not supported for this platform",
			},
		})
	}
	videoStatusHandler := func(c *gin.Context) {
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsDigitalHumanVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.DigitalHumanVideoStatus(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsWorkBuddyVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.WorkBuddyVideoStatus(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsCCVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.CCVideoStatus(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsHiAPIVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.HiAPIVideoStatus(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsGoodPutVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.GoodPutVideoStatus(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsMuseVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.MuseVideoStatus(c)
			return
		}
		// Video status requests do not carry a model, so composite groups cannot
		// be resolved by compositeTargetPlatformMiddleware. Route them through
		// the Grok handler and let scheduler/account selection enforce capacity.
		if getGroupPlatform(c) == service.PlatformGrok || getGroupPlatform(c) == service.PlatformComposite {
			h.OpenAIGateway.GrokVideoStatus(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Videos API is not supported for this platform",
			},
		})
	}
	videoContentHandler := func(c *gin.Context) {
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsDigitalHumanVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.DigitalHumanVideoContent(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsWorkBuddyVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.WorkBuddyVideoContent(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsCCVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.CCVideoContent(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsHiAPIVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.HiAPIVideoContent(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsGoodPutVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.GoodPutVideoContent(c)
			return
		}
		if getGroupPlatform(c) == service.PlatformOpenAI && service.IsMuseVideoTaskID(c.Param("request_id")) {
			h.OpenAIGateway.MuseVideoContent(c)
			return
		}
		// Video content requests do not carry a model, so composite groups cannot
		// be resolved by compositeTargetPlatformMiddleware. Route them through
		// the Grok handler just like video status lookups.
		if getGroupPlatform(c) == service.PlatformGrok || getGroupPlatform(c) == service.PlatformComposite {
			h.OpenAIGateway.GrokVideoContent(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Videos API is not supported for this platform",
			},
		})
	}
	videoEditHandler := func(c *gin.Context) {
		if getGroupPlatform(c) == service.PlatformGrok {
			h.OpenAIGateway.GrokVideoEdit(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Videos API is not supported for this platform"}})
	}
	videoExtensionHandler := func(c *gin.Context) {
		if getGroupPlatform(c) == service.PlatformGrok {
			h.OpenAIGateway.GrokVideoExtension(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Videos API is not supported for this platform"}})
	}
	// /responses/*subpath 的子路径会被转发到上游同名端点之后，因此在入口就拒掉
	// 不可转发的子路径，不让它进入调度与转发流程。可转发的判定见
	// service.IsForwardableOpenAIResponsesRequestPath 及 upstream_path_guard.go。
	guardResponsesSubpath := func(next gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			if !service.IsForwardableOpenAIResponsesRequestPath(c) {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
					"error": gin.H{
						"type":    "not_found_error",
						"message": "Unsupported responses subpath",
					},
				})
				return
			}
			if service.IsOpenAIResponsesInputTokensRequestPath(c) {
				if isOpenAIResponsesCompatibleGatewayPlatform(c) {
					h.OpenAIGateway.ResponsesInputTokens(c)
					return
				}
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
					"error": gin.H{
						"type":    "not_found_error",
						"message": "Responses input_tokens is not supported for this platform",
					},
				})
				return
			}
			next(c)
		}
	}

	// API网关（Claude API兼容）
	messagesHandler := func(c *gin.Context) {
		if isOpenAIResponsesCompatibleGatewayPlatform(c) {
			h.OpenAIGateway.Messages(c)
			return
		}
		h.Gateway.Messages(c)
	}
	responsesHandler := func(c *gin.Context) {
		if isOpenAIResponsesCompatibleGatewayPlatform(c) {
			h.OpenAIGateway.Responses(c)
			return
		}
		h.Gateway.Responses(c)
	}
	chatCompletionsHandler := func(c *gin.Context) {
		if isOpenAIResponsesCompatibleGatewayPlatform(c) {
			h.OpenAIGateway.ChatCompletions(c)
			return
		}
		h.Gateway.ChatCompletions(c)
	}
	completionsHandler := func(c *gin.Context) {
		if getGroupPlatform(c) != service.PlatformOpenAI {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Legacy Completions require an OpenAI API key upstream"}})
			return
		}
		h.OpenAIGateway.Completions(c)
	}
	embeddingsHandler := func(c *gin.Context) {
		if !isOpenAIOnlyEndpointGatewayPlatform(c) {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{
				"error": gin.H{
					"type":    "not_found_error",
					"message": "Embeddings API is not supported for this platform",
				},
			})
			return
		}
		h.OpenAIGateway.Embeddings(c)
	}

	gateway := r.Group("/v1")
	gateway.Use(groupBodyLimit)
	gateway.Use(clientRequestID)
	gateway.Use(opsErrorLogger)
	gateway.Use(endpointNorm)
	gateway.Use(gin.HandlerFunc(apiKeyAuth))
	gateway.Use(gatewayMediaBodyLimits)
	gateway.Use(bundleRoute)
	gateway.GET("/sub2api/billing", h.Gateway.KeyBillingInfo)
	// Enforce key, bundle, group allowlist, and conflicting-field policy without
	// dispatching the free transcription route to a paid composite target.
	gateway.POST("/audio/transcriptions", groupModelAllowlist, rejectConflictingFields, requireGroupAnthropic, h.MediaTools.OpenAITranscribe)
	gateway.Use(groupModelAllowlist)
	gateway.Use(rejectConflictingFields)
	gateway.Use(compositeTarget)
	gateway.Use(requireGroupAnthropic)
	{
		// /v1/messages: auto-route based on group platform
		gateway.POST("/messages", messagesHandler)
		// System One carries only JSON text; groupBodyLimit applies the text body limit.
		gateway.POST("/systemone", h.Gateway.SystemOne)
		// /v1/messages/count_tokens: OpenAI bridges upstream, Grok estimates
		// locally, and Anthropic-compatible platforms retain their existing path.
		gateway.POST("/messages/count_tokens", countTokensHandler)
		// Codex CLI / Codex app refresh their model picker from the provider's
		// /models endpoint with client_version (client negotiation) or
		// format=codex (automatic download catalog). Other clients keep the
		// OpenAI-style list.
		gateway.GET("/models", modelsHandler)
		gateway.GET("/capabilities", func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": gin.H{"code": "BUNDLE_ENDPOINT_NOT_SUPPORTED", "message": "This endpoint requires a virtual bundle key"}})
		})
		// Single-model discovery never selects the Codex client_version manifest.
		gateway.GET("/models/:model", h.Gateway.Models)
		gateway.GET("/usage", h.Gateway.Usage)
		gateway.POST("/live", h.OpenAIGateway.Live)
		gateway.GET("/live/:call_id", h.OpenAIGateway.LiveSideband)
		gateway.POST("/files", h.OpenAIGateway.UploadVideoFile)
		gateway.DELETE("/files/:file_id", h.OpenAIGateway.DeleteVideoFile)
		// OpenAI Responses API: auto-route based on group platform
		gateway.POST("/responses", responsesHandler)
		gateway.POST("/responses/*subpath", guardResponsesSubpath(responsesHandler))
		gateway.POST("/alpha/search", h.OpenAIGateway.AlphaSearch)
		gateway.GET("/responses", func(c *gin.Context) {
			h.OpenAIGateway.ResponsesWebSocket(c)
		})
		// OpenAI Chat Completions API: auto-route based on group platform
		gateway.POST("/chat/completions", chatCompletionsHandler)
		gateway.POST("/completions", completionsHandler)
		gateway.POST("/embeddings", embeddingsHandler)
		assetResolver := handler.ResolveAssetReferenceMiddleware(h.TeamWorkspace)
		gateway.POST("/images/generations", assetResolver, museImagesGeneration)
		gateway.POST("/images/edits", assetResolver, museImagesEdit)
		gateway.POST("/images/generations/async", assetResolver, museImagesAsync)
		gateway.POST("/images/edits/async", assetResolver, museImagesAsync)
		gateway.POST("/images/tasks", assetResolver, h.OpenAIGateway.MuseImages)
		gateway.GET("/images/tasks/:task_id", imageTaskStatus)
		gateway.GET("/images/tasks/:task_id/content", imageTaskContent)
		gateway.POST("/images/batches", assetResolver, h.BatchImage.Submit)
		gateway.GET("/images/batches", h.BatchImage.List)
		gateway.GET("/images/batches/models", h.BatchImage.Models)
		gateway.GET("/images/batches/:id", h.BatchImage.Get)
		gateway.GET("/images/batches/:id/items", h.BatchImage.Items)
		gateway.GET("/images/batches/:id/items/:custom_id/content", h.BatchImage.ItemContent)
		gateway.GET("/images/batches/:id/items/:custom_id/direct", h.BatchImage.ItemContentURL)
		gateway.GET("/images/batches/:id/items/:custom_id/content-url", h.BatchImage.ItemContentURL)
		gateway.GET("/images/batches/:id/result-files", h.BatchImage.ResultFiles)
		gateway.GET("/images/batches/:id/download", h.BatchImage.Download)
		gateway.POST("/images/batches/:id/cancel", h.BatchImage.Cancel)
		gateway.DELETE("/images/batches/:id", h.BatchImage.DeleteRecord)
		gateway.DELETE("/images/batches/:id/outputs", h.BatchImage.DeleteOutputs)
		// OpenAI-compatible clients may create through /videos; xAI receives the
		// canonical /videos/generations route inside the Grok media forwarder.
		gateway.POST("/videos", assetResolver, videoGenerationHandler)
		gateway.POST("/videos/generations", assetResolver, videoGenerationHandler)
		gateway.POST("/videos/edits", assetResolver, videoEditHandler)
		gateway.POST("/videos/extensions", assetResolver, videoExtensionHandler)
		gateway.GET("/videos/generations/:request_id/content", videoContentHandler)
		gateway.GET("/videos/edits/:request_id/content", videoContentHandler)
		gateway.GET("/videos/extensions/:request_id/content", videoContentHandler)
		gateway.GET("/videos/generations/:request_id", videoStatusHandler)
		gateway.GET("/videos/edits/:request_id", videoStatusHandler)
		gateway.GET("/videos/extensions/:request_id", videoStatusHandler)
		gateway.GET("/videos/:request_id", videoStatusHandler)
		gateway.GET("/videos/:request_id/content", videoContentHandler)

		// xAI Voice APIs (Grok platform only): HTTP TTS/STT + Realtime WS.
		// 统一多平台语音合成入口（/v1/audio/speech、/v1/tts）：
		// 放开 Gemini、Grok、所有 OpenAI 兼容平台（含千问 DashScope 原生 TTS）以及跨平台 composite 聚合分组。
		unifiedTTSHandler := unifiedTTSRouteHandler(h)
		// Not part of the creation-center product surface — gateway relay only.
		voiceHandler := func(endpoint string) gin.HandlerFunc {
			return func(c *gin.Context) {
				if getGroupPlatform(c) != service.PlatformGrok {
					service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
					c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Voice API is not supported for this platform"}})
					return
				}
				h.OpenAIGateway.GrokVoice(c, endpoint)
			}
		}
		gateway.POST("/tts", unifiedTTSHandler)
		gateway.POST("/stt", voiceHandler("stt"))
		gateway.POST("/custom-voices", unifiedCustomVoicesHandler(h, "create"))
		gateway.GET("/custom-voices", unifiedCustomVoicesHandler(h, "list"))
		gateway.GET("/custom-voices/:voice_id/audio", unifiedCustomVoicesHandler(h, "audio"))
		gateway.GET("/custom-voices/:voice_id", unifiedCustomVoicesHandler(h, "get"))
		gateway.PATCH("/custom-voices/:voice_id", unifiedCustomVoicesHandler(h, "update"))
		gateway.DELETE("/custom-voices/:voice_id", unifiedCustomVoicesHandler(h, "delete"))
		if h.TeamWorkspace != nil {
			gateway.GET("/digital-assets/characters", h.TeamWorkspace.ListCharacterCards)
			gateway.GET("/digital-assets/:public_id/character-bundle", h.TeamWorkspace.GetCharacterCardBundle)
			gateway.POST("/digital-assets/characters/resolve", h.TeamWorkspace.ResolveCharacterCards)
			gateway.GET("/digital-assets", h.TeamWorkspace.GatewayListDigitalAssets)
			gateway.GET("/digital-assets/:public_id", h.TeamWorkspace.GatewayGetDigitalAsset)
			gateway.POST("/digital-assets/:public_id/resolve", h.TeamWorkspace.GatewayResolveDigitalAsset)
		}
		gateway.GET("/realtime", func(c *gin.Context) {
			if getGroupPlatform(c) != service.PlatformGrok {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Realtime API is not supported for this platform"}})
				return
			}
			h.OpenAIGateway.GrokRealtime(c)
		})
		gateway.POST("/web_search", func(c *gin.Context) {
			if getGroupPlatform(c) != service.PlatformGrok {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Web Search API is not supported for this platform"}})
				return
			}
			h.Gateway.WebSearch(c)
		})
		gateway.POST("/x_search", func(c *gin.Context) {
			if getGroupPlatform(c) != service.PlatformGrok {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "X Search API is not supported for this platform"}})
				return
			}
			h.Gateway.XSearch(c)
		})
		gateway.POST("/audio/speech", unifiedTTSHandler)
	}

	// Gemini 原生 API 兼容层（Gemini SDK/CLI 直连）
	gemini := r.Group("/v1beta")
	gemini.Use(bodyLimit)
	gemini.Use(clientRequestID)
	gemini.Use(opsErrorLogger)
	gemini.Use(endpointNorm)
	gemini.Use(middleware.APIKeyAuthWithSubscriptionGoogle(apiKeyService, subscriptionService, cfg))
	gemini.Use(bundleRoute)
	gemini.Use(groupModelAllowlist)
	gemini.Use(rejectConflictingFields)
	gemini.Use(compositeGeminiTarget)
	gemini.Use(requireGroupGoogle)
	{
		gemini.GET("/models", h.Gateway.GeminiV1BetaListModels)
		gemini.GET("/models/:model", h.Gateway.GeminiV1BetaGetModel)
		// Gin treats ":" as a param marker, but Gemini uses "{model}:{action}" in the same segment.
		gemini.POST("/models/*modelAction", h.Gateway.GeminiV1BetaModels)
		// Gemini Interactions API（原生 TTS / 多模态交互透传与按 Token+WAV 兜底计费）
		gemini.POST("/interactions", h.Gateway.GeminiV1BetaInteractions)
		// 显式上下文缓存：网关自管资源 ID 与账号绑定，list/get 只读本地记录。
		gemini.POST("/cachedContents", h.Gateway.GeminiCachedContentsCreate)
		gemini.GET("/cachedContents", h.Gateway.GeminiCachedContentsList)
		gemini.GET("/cachedContents/:cacheID", h.Gateway.GeminiCachedContentsGet)
		gemini.PATCH("/cachedContents/:cacheID", h.Gateway.GeminiCachedContentsPatch)
		gemini.DELETE("/cachedContents/:cacheID", h.Gateway.GeminiCachedContentsDelete)
	}

	// OpenAI Responses API（不带v1前缀的别名）— auto-route based on group platform

	// 根路径别名共用中间件链：白名单准入在 apiKeyAuth 之后、compositeTarget
	// 之前，避免逐条路由手工维护链导致漏挂。
	rootRoute := func(method, path string, limit gin.HandlerFunc, handler gin.HandlerFunc) {
		r.Handle(method, path, limit, clientRequestID, opsErrorLogger, endpointNorm, gin.HandlerFunc(apiKeyAuth), gatewayMediaBodyLimits, bundleRoute, groupModelAllowlist, rejectConflictingFields, compositeTarget, requireGroupAnthropic, handler)
	}
	for _, prefix := range []string{"/api/v3", "/v3", "/v1", ""} {
		rootRoute(http.MethodPost, prefix+"/contents/generations/tasks", bodyLimit, h.OpenAIGateway.SeedanceTasks)
		rootRoute(http.MethodGet, prefix+"/contents/generations/tasks/:task_id", bodyLimit, h.OpenAIGateway.SeedanceTasks)
		rootRoute(http.MethodDelete, prefix+"/contents/generations/tasks/:task_id", bodyLimit, h.OpenAIGateway.SeedanceTasks)
	}
	rootRoute(http.MethodPost, "/responses", bodyLimit, responsesHandler)
	rootRoute(http.MethodPost, "/responses/*subpath", bodyLimit, guardResponsesSubpath(responsesHandler))
	rootRoute(http.MethodPost, "/files", bodyLimit, h.OpenAIGateway.UploadVideoFile)
	rootRoute(http.MethodDelete, "/files/:file_id", bodyLimit, h.OpenAIGateway.DeleteVideoFile)
	rootRoute(http.MethodPost, "/alpha/search", textBodyLimit, h.OpenAIGateway.AlphaSearch)
	rootRoute(http.MethodGet, "/responses", bodyLimit, func(c *gin.Context) {
		h.OpenAIGateway.ResponsesWebSocket(c)
	})
	rootRoute(http.MethodGet, "/models", bodyLimit, modelsHandler)
	rootRoute(http.MethodGet, "/models/:model", bodyLimit, h.Gateway.Models)
	rootRoute(http.MethodPost, "/messages/count_tokens", bodyLimit, countTokensHandler)
	codexDirect := r.Group("/backend-api/codex")
	codexDirect.Use(groupBodyLimit, clientRequestID, opsErrorLogger, endpointNorm, gin.HandlerFunc(apiKeyAuth), bundleRoute, groupModelAllowlist, rejectConflictingFields, compositeTarget, requireGroupAnthropic)
	{
		codexDirect.POST("/realtime/calls", h.OpenAIGateway.Live)
		codexDirect.GET("/:call_id", h.OpenAIGateway.LiveSideband)
		codexDirect.POST("/responses", responsesHandler)
		codexDirect.POST("/responses/*subpath", guardResponsesSubpath(responsesHandler))
		codexDirect.POST("/alpha/search", h.OpenAIGateway.AlphaSearch)
		codexDirect.GET("/responses", func(c *gin.Context) {
			h.OpenAIGateway.ResponsesWebSocket(c)
		})
		codexDirect.GET("/models", codexModelsHandler)
	}
	// OpenAI Chat Completions API（不带v1前缀的别名）— auto-route based on group platform
	rootRoute(http.MethodPost, "/chat/completions", bodyLimit, chatCompletionsHandler)
	rootRoute(http.MethodPost, "/completions", textBodyLimit, completionsHandler)
	rootRoute(http.MethodPost, "/embeddings", textBodyLimit, embeddingsHandler)
	rootRoute(http.MethodPost, "/images/generations", bodyLimit, museImagesGeneration)
	rootRoute(http.MethodPost, "/images/edits", bodyLimit, museImagesEdit)
	rootRoute(http.MethodPost, "/messages", bodyLimit, messagesHandler)
	rootRoute(http.MethodGet, "/usage", bodyLimit, h.Gateway.Usage)
	for _, route := range []struct {
		method, path string
		limit, serve gin.HandlerFunc
	}{
		{http.MethodPost, "/messages", bodyLimit, messagesHandler},
		{http.MethodPost, "/chat/completions", bodyLimit, chatCompletionsHandler},
		{http.MethodPost, "/completions", textBodyLimit, completionsHandler},
		{http.MethodPost, "/responses", bodyLimit, responsesHandler},
		{http.MethodPost, "/responses/*subpath", bodyLimit, guardResponsesSubpath(responsesHandler)},
		{http.MethodGet, "/responses", bodyLimit, h.OpenAIGateway.ResponsesWebSocket},
		{http.MethodPost, "/embeddings", textBodyLimit, embeddingsHandler},
		{http.MethodPost, "/images/generations", bodyLimit, museImagesGeneration},
		{http.MethodPost, "/images/edits", bodyLimit, museImagesEdit},
		{http.MethodGet, "/models", bodyLimit, modelsHandler},
		{http.MethodGet, "/models/:model", bodyLimit, h.Gateway.Models},
		{http.MethodGet, "/usage", bodyLimit, h.Gateway.Usage},
	} {
		rootRoute(route.method, "/openai/v1"+route.path, route.limit, route.serve)
	}
	rootRoute(http.MethodPost, "/images/generations/async", bodyLimit, museImagesAsync)
	rootRoute(http.MethodPost, "/images/edits/async", bodyLimit, museImagesAsync)
	rootRoute(http.MethodPost, "/images/tasks", bodyLimit, h.OpenAIGateway.MuseImages)
	rootRoute(http.MethodGet, "/images/tasks/:task_id", bodyLimit, imageTaskStatus)
	rootRoute(http.MethodGet, "/images/tasks/:task_id/content", bodyLimit, imageTaskContent)
	rootRoute(http.MethodPost, "/videos", bodyLimit, videoGenerationHandler)
	rootRoute(http.MethodPost, "/videos/generations", bodyLimit, videoGenerationHandler)
	rootRoute(http.MethodPost, "/videos/edits", bodyLimit, videoEditHandler)
	rootRoute(http.MethodPost, "/videos/extensions", bodyLimit, videoExtensionHandler)
	rootRoute(http.MethodGet, "/videos/generations/:request_id/content", bodyLimit, videoContentHandler)
	rootRoute(http.MethodGet, "/videos/edits/:request_id/content", bodyLimit, videoContentHandler)
	rootRoute(http.MethodGet, "/videos/extensions/:request_id/content", bodyLimit, videoContentHandler)
	rootRoute(http.MethodGet, "/videos/generations/:request_id", bodyLimit, videoStatusHandler)
	rootRoute(http.MethodGet, "/videos/edits/:request_id", bodyLimit, videoStatusHandler)
	rootRoute(http.MethodGet, "/videos/extensions/:request_id", bodyLimit, videoStatusHandler)
	rootRoute(http.MethodGet, "/videos/:request_id", bodyLimit, videoStatusHandler)
	rootRoute(http.MethodGet, "/videos/:request_id/content", bodyLimit, videoContentHandler)

	rootVoiceHandler := func(endpoint string) gin.HandlerFunc {
		return func(c *gin.Context) {
			if getGroupPlatform(c) != service.PlatformGrok {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Voice API is not supported for this platform"}})
				return
			}
			h.OpenAIGateway.GrokVoice(c, endpoint)
		}
	}
	rootTTSHandler := unifiedTTSRouteHandler(h)
	rootRoute(http.MethodPost, "/tts", bodyLimit, rootTTSHandler)
	rootRoute(http.MethodPost, "/stt", bodyLimit, rootVoiceHandler("stt"))
	rootRoute(http.MethodPost, "/audio/speech", bodyLimit, rootTTSHandler)
	rootRoute(http.MethodPost, "/custom-voices", bodyLimit, unifiedCustomVoicesHandler(h, "create"))
	rootRoute(http.MethodGet, "/custom-voices", bodyLimit, unifiedCustomVoicesHandler(h, "list"))
	rootRoute(http.MethodGet, "/custom-voices/:voice_id/audio", bodyLimit, unifiedCustomVoicesHandler(h, "audio"))
	rootRoute(http.MethodGet, "/custom-voices/:voice_id", bodyLimit, unifiedCustomVoicesHandler(h, "get"))
	rootRoute(http.MethodPatch, "/custom-voices/:voice_id", bodyLimit, unifiedCustomVoicesHandler(h, "update"))
	rootRoute(http.MethodDelete, "/custom-voices/:voice_id", bodyLimit, unifiedCustomVoicesHandler(h, "delete"))
	rootRoute(http.MethodGet, "/realtime", bodyLimit, func(c *gin.Context) {
		if getGroupPlatform(c) != service.PlatformGrok {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Realtime API is not supported for this platform"}})
			return
		}
		h.OpenAIGateway.GrokRealtime(c)
	})
	rootRoute(http.MethodPost, "/web_search", bodyLimit, func(c *gin.Context) {
		if getGroupPlatform(c) != service.PlatformGrok {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Web Search API is not supported for this platform"}})
			return
		}
		h.Gateway.WebSearch(c)
	})
	rootRoute(http.MethodPost, "/x_search", bodyLimit, func(c *gin.Context) {
		if getGroupPlatform(c) != service.PlatformGrok {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "X Search API is not supported for this platform"}})
			return
		}
		h.Gateway.XSearch(c)
	})

	// Antigravity 模型列表
	r.GET("/antigravity/models", gin.HandlerFunc(apiKeyAuth), bundleRoute, requireGroupAnthropic, h.Gateway.AntigravityModels)

	// Antigravity 专用路由（仅使用 antigravity 账户，不混合调度）
	antigravityV1 := r.Group("/antigravity/v1")
	antigravityV1.Use(bodyLimit)
	antigravityV1.Use(clientRequestID)
	antigravityV1.Use(opsErrorLogger)
	antigravityV1.Use(endpointNorm)
	antigravityV1.Use(middleware.ForcePlatform(service.PlatformAntigravity))
	antigravityV1.Use(gin.HandlerFunc(apiKeyAuth))
	antigravityV1.Use(bundleRoute)
	antigravityV1.Use(groupModelAllowlist)
	antigravityV1.Use(rejectConflictingFields)
	antigravityV1.Use(requireGroupAnthropic)
	{
		antigravityV1.POST("/messages", h.Gateway.Messages)
		antigravityV1.POST("/messages/count_tokens", h.Gateway.CountTokens)
		antigravityV1.GET("/models", h.Gateway.AntigravityModels)
		antigravityV1.GET("/usage", h.Gateway.Usage)
	}

	antigravityV1Beta := r.Group("/antigravity/v1beta")
	antigravityV1Beta.Use(bodyLimit)
	antigravityV1Beta.Use(clientRequestID)
	antigravityV1Beta.Use(opsErrorLogger)
	antigravityV1Beta.Use(endpointNorm)
	antigravityV1Beta.Use(middleware.ForcePlatform(service.PlatformAntigravity))
	antigravityV1Beta.Use(middleware.APIKeyAuthWithSubscriptionGoogle(apiKeyService, subscriptionService, cfg))
	antigravityV1Beta.Use(bundleRoute)
	antigravityV1Beta.Use(groupModelAllowlist)
	antigravityV1Beta.Use(rejectConflictingFields)
	antigravityV1Beta.Use(requireGroupGoogle)
	{
		antigravityV1Beta.GET("/models", h.Gateway.GeminiV1BetaListModels)
		antigravityV1Beta.GET("/models/:model", h.Gateway.GeminiV1BetaGetModel)
		antigravityV1Beta.POST("/models/*modelAction", h.Gateway.GeminiV1BetaModels)
	}

}

func dispatchCodexModelsGateway(c *gin.Context, openAIHandler, generatedHandler gin.HandlerFunc) {
	if getGroupPlatform(c) == service.PlatformOpenAI {
		openAIHandler(c)
		return
	}
	generatedHandler(c)
}

// getGroupPlatform extracts the group platform from the API Key stored in context.
func groupExplicitlyAllowsMuse(group *service.Group, model string) bool {
	return group != nil && group.Platform == service.PlatformOpenAI && group.ModelAllowlist.Enabled &&
		slices.Contains(group.ModelAllowlist.Models, model)
}

func gatewayMediaBodyLimits(c *gin.Context) {
	if c.Request.Method == http.MethodPost {
		key, ok := middleware.GetAPIKeyFromContext(c)
		if ok && key != nil {
			var museModel string
			switch strings.TrimPrefix(c.FullPath(), "/v1") {
			case "/images/generations", "/images/edits", "/images/generations/async", "/images/edits/async", "/images/tasks":
				museModel = service.MuseImageModel
			case "/videos", "/videos/generations":
				museModel = service.MuseVideoModel
				if service.IsKlingVideoGroup(key.Group) {
					c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.WorkBuddyVideoRequestMaxBytes)
				}
				if service.IsHiAPIVideoGroup(key.Group) {
					c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.HiAPIVideoRequestMaxBytes)
					c.Request = pkghttputil.WithLowerLargeRequestBodyWireLimit(c.Request, service.HiAPIVideoRequestMaxBytes)
				}
				if service.IsGoodPutVideoGroup(key.Group) {
					c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.GoodPutVideoRequestMaxBytes)
					c.Request = pkghttputil.WithLowerLargeRequestBodyWireLimit(c.Request, service.GoodPutVideoRequestMaxBytes)
				}
			}
			if c.GetHeader("Content-Encoding") != "" && museModel != "" && groupExplicitlyAllowsMuse(key.Group, museModel) {
				c.Request = pkghttputil.WithDecompressedRequestLimit(c.Request, service.MuseMediaRequestMaxBytes)
			}
		}
	}
	c.Next()
}

func getGroupPlatform(c *gin.Context) string {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey.Group == nil {
		return ""
	}
	if apiKey.Group.Platform == service.PlatformComposite {
		if platform, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok {
			return platform
		}
	}
	return apiKey.Group.Platform
}

// isOpenAICompatibleGatewayFamilyPlatform 报告单个平台是否经 OpenAI 网关转发
// （openai、grok 与多协议 API Key 供应商，见平台清单）。
func isOpenAICompatibleGatewayFamilyPlatform(platform string) bool {
	return domain.UsesOpenAIGateway(platform)
}

// compositePoolCandidatePlatforms 返回 composite 账号池请求的候选平台集合；
// 非池请求（未写池候选）返回 false。与 service pool 语义一致：已有明确
// resolved endpoint pin（如 Gemini fallback、显式 single 决策）时按 single
// 处理——候选数据保留在 ctx 但不作为活跃池。
func compositePoolCandidatePlatforms(c *gin.Context) ([]string, bool) {
	if c == nil || c.Request == nil {
		return nil, false
	}
	if _, resolved := service.ResolvedTargetPlatformFromContext(c.Request.Context()); resolved {
		return nil, false
	}
	candidates := service.CompositeCandidatePlatformsFromContext(c.Request.Context())
	if len(candidates) == 0 {
		return nil, false
	}
	return candidates, true
}

// writeCompositeRouteAdmissionError 按实际入站 endpoint 选择错误信封：
// messages 系列（Anthropic 协议入口）沿用 {"type":"error","error":{...}}，
// 其余 OpenAI 端点沿用 {"error":{...}}，随后 Abort。
func writeCompositeRouteAdmissionError(c *gin.Context, status int, message string) {
	service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
	envelope := gin.H{"error": gin.H{"type": "invalid_request_error", "message": message}}
	if c.Request != nil && c.Request.URL != nil && strings.Contains(c.Request.URL.Path, "/messages") {
		envelope = gin.H{"type": "error", "error": gin.H{"type": "invalid_request_error", "message": message}}
	}
	c.JSON(status, envelope)
	c.Abort()
}

// isCompositeOpenAIFamilyPool 报告账号池候选是否全部属于 OpenAI 兼容族。
// 池的 handler 家族只由族归属决定，与池大小无关。
func isCompositeOpenAIFamilyPool(candidates []string) bool {
	if len(candidates) == 0 {
		return false
	}
	for _, platform := range candidates {
		if !isOpenAICompatibleGatewayFamilyPlatform(platform) {
			return false
		}
	}
	return true
}

// isOpenAIResponsesCompatibleGatewayPlatform 报告请求是否应进入 OpenAI 兼容族
// handler。账号池请求没有单一目标平台：池候选全部属于兼容族才进入，混入其他
// 族的池返回 false 落通用网关（generic handler 按选中账号的协议能力分发，
// 不再显式拒绝），不允许按池大小或猜测选族。
func isOpenAIResponsesCompatibleGatewayPlatform(c *gin.Context) bool {
	if candidates, ok := compositePoolCandidatePlatforms(c); ok {
		return isCompositeOpenAIFamilyPool(candidates)
	}
	return isOpenAICompatibleGatewayFamilyPlatform(getGroupPlatform(c))
}

// dispatchOpenAICompatibleGateway 把文本端点（messages/responses/chat
// completions）路由进 OpenAI 兼容族：账号池候选全部属于兼容族 → OpenAI 网关；
// 其余（跨族池 / 全原生协议族池）落通用网关——generic handler 在池激活时按
// 选中账号的协议能力分发转发，不信任「一定有 anthropic 能力」；单目标沿用
// 既有族判断落通用网关。
func dispatchOpenAICompatibleGateway(c *gin.Context, openAIHandler, genericHandler gin.HandlerFunc) {
	if candidates, ok := compositePoolCandidatePlatforms(c); ok {
		if isCompositeOpenAIFamilyPool(candidates) {
			openAIHandler(c)
			return
		}
		genericHandler(c)
		return
	}
	if isOpenAICompatibleGatewayFamilyPlatform(getGroupPlatform(c)) {
		openAIHandler(c)
		return
	}
	genericHandler(c)
}

// dispatchOpenAICompatibleCountTokens 沿用 count_tokens 的既有语义：openai 与
// 国产兼容供应商走 OpenAI CountTokens，grok 走本地估算；账号池候选全部属于
// 兼容族时进入 OpenAI CountTokens（沿用其原有端点能力/不支持语义），其余池落
// 通用 CountTokens（generic 链路对不可计数账号按排除重选处理）。
func dispatchOpenAICompatibleCountTokens(c *gin.Context, compatibleHandler, grokHandler, genericHandler gin.HandlerFunc) {
	if candidates, ok := compositePoolCandidatePlatforms(c); ok {
		if isCompositeOpenAIFamilyPool(candidates) {
			compatibleHandler(c)
			return
		}
		genericHandler(c)
		return
	}
	switch platform := getGroupPlatform(c); {
	case platform == service.PlatformGrok:
		grokHandler(c)
	case isOpenAICompatibleGatewayFamilyPlatform(platform):
		compatibleHandler(c)
	default:
		genericHandler(c)
	}
}

func compositeTargetPlatformMiddleware(
	resolver *service.CompositeRouteResolver,
	videoReadEnabled ...func(context.Context, *service.APIKey) bool,
) gin.HandlerFunc {
	if resolver == nil {
		resolver = service.NewCompositeRouteResolver(nil)
	}
	var isVideoReadEnabled func(context.Context, *service.APIKey) bool
	if len(videoReadEnabled) > 0 {
		isVideoReadEnabled = videoReadEnabled[0]
	}
	return func(c *gin.Context) {
		apiKey, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || apiKey == nil || apiKey.Group == nil || apiKey.Group.Platform != service.PlatformComposite {
			c.Next()
			return
		}
		if c.Request == nil || c.Request.Method == http.MethodGet || isStagedVideoFilesRoute(c.FullPath()) {
			c.Next()
			return
		}

		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			if middleware.RejectRequestBodyReadError(c, "middleware.composite_route", err) {
				return
			}
			middleware.AbortWithRequestBodyReadFailure(c, "middleware.composite_route", err)
			return
		}

		// Live 入口按 session.model 分发并改写（与白名单准入、Live handler 的
		// 解析保持一致），避免顶层 model 别名与 session 模型不一致时改错对象。
		routePath := c.FullPath()
		model := requestmodel.FromBodyForRoute(routePath, c.GetHeader("Content-Type"), body)
		if model != "" {
			decision, err := resolver.Resolve(c.Request.Context(), apiKey.Group.ID, model, compositeRouteEndpointForPath(c.Request.URL.Path))
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": "Failed to resolve composite model route"}})
				c.Abort()
				return
			}
			// 含 OAuth 账号的跨平台歧义是分组配置错误：拒绝而不是放行。否则未解析的
			// 请求落到默认 Anthropic handler，handler 再按模型名前缀另猜平台，
			// OAuth 凭据被送进不匹配的协议管线（如 ChatGPT token 发往 Anthropic）。
			if decision.OAuthAmbiguous() {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": decision.AmbiguousMessage()}})
				return
			}
			if !decision.Matched {
				if !compositeRouteResolutionRequired(c.Request.URL.Path) {
					// 非文本端点（Seedance 任务、媒体等）由 handler 按自身平台语义处理。
					requestmodel.ResetRequestBody(c.Request, body)
					c.Next()
					return
				}
				// 文本端点的模型既无显式路由、也无账号映射/候选池可归入具体平台：
				// 继续放行只会落到通用网关并按通用协议报错。对 composite 在入口明确
				// 以请求错误拒绝（带模型名与原因），信封按入站 endpoint 协议选择。
				writeCompositeRouteAdmissionError(c, http.StatusBadRequest, fmt.Sprintf("Model %q cannot be resolved to any platform in this composite group (%s)", model, decision.Reason))
				return
			}
			if isCompositePoolResponsesContinuation(c, decision, body) {
				// 续链绑定只由 OpenAI 网关链创建，归属账号必然属于 OpenAI 兼容族：候选池收窄到
				// 兼容族后由 OpenAI handler 按归属账号钉住与守卫，避免跨族池选到无该响应状态的
				// 账号（静默丢失上下文或跨租户续链）。
				decision.CandidatePlatforms = openAICompatibleCandidatePlatforms(decision.CandidatePlatforms)
				if len(decision.CandidatePlatforms) == 0 {
					writeCompositeRouteAdmissionError(c, http.StatusBadRequest, fmt.Sprintf("Model %q has no OpenAI-compatible account in this composite group to continue previous_response_id; resend the full conversation without previous_response_id", model))
					return
				}
			} else if isCompositePoolResponsesCompact(c, decision, body) {
				// /responses/compact（含裸 /responses 的 compaction_trigger v1/v2）仅由 OpenAI 网关链
				// 支持（含 compact 归一化、渠道限制与心跳）：跨族候选池收窄到 OpenAI 兼容族，
				// 避免落入通用网关按普通 Responses 误转协议。
				decision.CandidatePlatforms = openAICompatibleCandidatePlatforms(decision.CandidatePlatforms)
				if len(decision.CandidatePlatforms) == 0 {
					writeCompositeRouteAdmissionError(c, http.StatusBadRequest, fmt.Sprintf("Model %q has no OpenAI-compatible account in this composite group to support /responses/compact", model))
					return
				}
			} else if isCompositePoolResponsesInputTokens(c, decision) {
				// /responses/input_tokens 为免计费 token 预检端点，仅由 OpenAI 网关链支持：
				// 跨族候选池收窄到 OpenAI 兼容族，防止落入通用网关触发真实推理并扣费。
				decision.CandidatePlatforms = openAICompatibleCandidatePlatforms(decision.CandidatePlatforms)
				if len(decision.CandidatePlatforms) == 0 {
					writeCompositeRouteAdmissionError(c, http.StatusBadRequest, fmt.Sprintf("Model %q has no OpenAI-compatible account in this composite group to support /responses/input_tokens", model))
					return
				}
			} else if isVideoReadEnabled != nil && isCompositePoolResponsesVideoRead(c, decision, body) && isVideoReadEnabled(c.Request.Context(), apiKey) {
				// 服务端 video_read 桥接仅支持直连 OpenAI OAuth 账号：跨族候选池收窄到 openai，
				// 避免落入通用网关或其他不具备服务端视频抽帧能力的平台。
				decision.CandidatePlatforms = openAIOnlyCandidatePlatforms(decision.CandidatePlatforms)
				if len(decision.CandidatePlatforms) == 0 {
					writeCompositeRouteAdmissionError(c, http.StatusBadRequest, fmt.Sprintf("Model %q has no OpenAI account in this composite group to support video_read", model))
					return
				}
			}
			c.Request = c.Request.WithContext(service.WithCompositeRouteDecision(c.Request.Context(), decision))
			if bd, ok := service.BundleDecisionFromContext(c.Request.Context()); ok && decision.TargetPlatform != "" {
				bd.ResolvedPlatform = decision.TargetPlatform
				c.Request = c.Request.WithContext(service.WithBundleDecision(c.Request.Context(), bd))
			}
			if upstreamModel := strings.TrimSpace(decision.UpstreamModel); upstreamModel != "" && upstreamModel != model && gjson.ValidBytes(body) {
				if _, modelPath := requestmodel.JSONModelPathForRoute(routePath, body); modelPath != "" {
					body = service.RewriteCompositeRequestModel(body, modelPath, upstreamModel)
				}
			}
		}
		requestmodel.ResetRequestBody(c.Request, body)
		c.Next()
	}
}

func isStagedVideoFilesRoute(fullPath string) bool {
	switch fullPath {
	case "/v1/files", "/files", "/v1/files/:file_id", "/files/:file_id":
		return true
	default:
		return false
	}
}

func compositeGeminiTargetPlatformMiddleware(resolver *service.CompositeRouteResolver) gin.HandlerFunc {
	if resolver == nil {
		resolver = service.NewCompositeRouteResolver(nil)
	}
	return func(c *gin.Context) {
		apiKey, ok := middleware.GetAPIKeyFromContext(c)
		if ok && apiKey != nil && apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
			model := compositeGeminiModelFromParams(c)
			if model == "" && c.Request != nil && (c.Request.Method == http.MethodPost || c.Request.Method == http.MethodPut || c.Request.Method == http.MethodPatch) {
				body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
				if err != nil {
					if middleware.RejectRequestBodyReadError(c, "middleware.composite_gemini_route", err) {
						return
					}
					middleware.AbortWithRequestBodyReadFailure(c, "middleware.composite_gemini_route", err)
					return
				}
				requestmodel.ResetRequestBody(c.Request, body)
				model = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(requestmodel.FromBodyForRoute(c.FullPath(), c.GetHeader("Content-Type"), body)), "models/"))
			}
			if model != "" {
				decision, err := resolver.Resolve(c.Request.Context(), apiKey.Group.ID, model, service.CompositeRouteEndpointGemini)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": "Failed to resolve composite model route"}})
					c.Abort()
					return
				}
				if decision.Matched {
					if narrowed, ok := narrowCompositeDecisionForGeminiEndpoint(decision); ok {
						c.Request = c.Request.WithContext(service.WithCompositeRouteDecision(c.Request.Context(), narrowed))
					}
				}
			}
			if _, resolved := service.ResolvedTargetPlatformFromContext(c.Request.Context()); !resolved {
				c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformGemini))
			}
			if bd, ok := service.BundleDecisionFromContext(c.Request.Context()); ok {
				bd.ResolvedPlatform, _ = service.ResolvedTargetPlatformFromContext(c.Request.Context())
				c.Request = c.Request.WithContext(service.WithBundleDecision(c.Request.Context(), bd))
			}
		}
		c.Next()
	}
}

// narrowCompositeDecisionForGeminiEndpoint 约束 /v1beta/* 上的非显式路由归属决策：
// 显式路由与内置 detector 原样保留；账号映射/账号池仅保留可承接 Gemini v1beta 的平台
// （gemini / antigravity），避免外平台 "*" 通配把 /v1beta 钉死到不兼容平台报 400，
// 也使 ["antigravity", "openai"] 池收窄到 antigravity 单目标继续服务。
func narrowCompositeDecisionForGeminiEndpoint(decision service.CompositeRouteDecision) (service.CompositeRouteDecision, bool) {
	if decision.Source != service.CompositeRouteSourceAccount && decision.Source != service.CompositeRouteSourceAccountPool {
		return decision, true
	}
	isGeminiCapable := func(platform string) bool {
		return platform == service.PlatformGemini || platform == service.PlatformAntigravity
	}
	if target := strings.TrimSpace(decision.TargetPlatform); target != "" {
		if !isGeminiCapable(target) {
			return service.CompositeRouteDecision{}, false
		}
		return decision, true
	}
	narrowed := make([]string, 0, len(decision.CandidatePlatforms))
	for _, p := range decision.CandidatePlatforms {
		if isGeminiCapable(p) {
			narrowed = append(narrowed, p)
		}
	}
	if len(narrowed) == 0 {
		return service.CompositeRouteDecision{}, false
	}
	decision.Source = service.CompositeRouteSourceAccount
	if len(narrowed) == 1 {
		decision.TargetPlatform = narrowed[0]
	} else {
		decision.TargetPlatform = service.PlatformGemini
	}
	decision.CandidatePlatforms = nil
	if strings.TrimSpace(decision.UpstreamModel) == "" {
		decision.UpstreamModel = decision.PublicModel
	}
	return decision, true
}

// grokCustomVoiceEndpoint derives the upstream Voice endpoint for the
// /custom-voices/:voice_id[/audio] routes.
//
// The /audio suffix must be decided from the matched route template, not from
// the raw URL path: a voice literally named "audio" makes GET
// /custom-voices/audio match /custom-voices/:voice_id, and a raw-path suffix
// check would rewrite it to custom-voices/audio/audio — turning a profile
// lookup into an audio download.
func grokCustomVoiceEndpoint(c *gin.Context) string {
	endpoint := "custom-voices/" + c.Param("voice_id")
	if strings.HasSuffix(c.FullPath(), "/:voice_id/audio") {
		endpoint += "/audio"
	}
	return endpoint
}

func compositeGeminiModelFromParams(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if model := strings.TrimSpace(c.Param("model")); model != "" {
		return model
	}
	modelAction := strings.TrimPrefix(strings.TrimSpace(c.Param("modelAction")), "/")
	if modelAction == "" {
		return ""
	}
	if idx := strings.LastIndex(modelAction, ":"); idx >= 0 {
		return strings.TrimSpace(modelAction[:idx])
	}
	return modelAction
}

// isCompositePoolResponsesContinuation 报告请求是否为 composite 账号池上的 Responses
// 续链（带 previous_response_id）。
func isCompositePoolResponsesContinuation(c *gin.Context, decision service.CompositeRouteDecision, body []byte) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil || !strings.Contains(c.Request.URL.Path, "/responses") {
		return false
	}
	if strings.TrimSpace(decision.TargetPlatform) != "" || len(decision.CandidatePlatforms) == 0 {
		return false
	}
	return strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String()) != ""
}

func isCompositePoolResponsesCompact(c *gin.Context, decision service.CompositeRouteDecision, body []byte) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	if strings.TrimSpace(decision.TargetPlatform) != "" || len(decision.CandidatePlatforms) == 0 {
		return false
	}
	path := strings.TrimRight(c.Request.URL.Path, "/")
	if strings.HasSuffix(path, "/responses/compact") {
		return true
	}
	if path == "/v1/responses" || path == "/responses" || path == "/backend-api/codex/responses" {
		return service.HasCompactionTriggerInInput(body)
	}
	return false
}

func isCompositePoolResponsesInputTokens(c *gin.Context, decision service.CompositeRouteDecision) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	if strings.TrimSpace(decision.TargetPlatform) != "" || len(decision.CandidatePlatforms) == 0 {
		return false
	}
	return service.IsOpenAIResponsesInputTokensRequestPath(c)
}

func isCompositePoolResponsesVideoRead(c *gin.Context, decision service.CompositeRouteDecision, body []byte) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	if strings.TrimSpace(decision.TargetPlatform) != "" || len(decision.CandidatePlatforms) == 0 {
		return false
	}
	path := strings.TrimRight(c.Request.URL.Path, "/")
	if path != "/v1/responses" && path != "/responses" && path != "/backend-api/codex/responses" {
		return false
	}
	if !openaivideo.MayContainVideoReference(body) {
		return false
	}
	_, matched, _ := openaivideo.Reference(body)
	return matched
}

func openAIOnlyCandidatePlatforms(candidates []string) []string {
	out := make([]string, 0, 1)
	for _, platform := range candidates {
		if platform == service.PlatformOpenAI {
			out = append(out, platform)
		}
	}
	return out
}

// openAICompatibleCandidatePlatforms 返回候选平台中经 OpenAI 网关转发的平台（保持顺序）。
func openAICompatibleCandidatePlatforms(candidates []string) []string {
	out := make([]string, 0, len(candidates))
	for _, platform := range candidates {
		if isOpenAICompatibleGatewayFamilyPlatform(platform) {
			out = append(out, platform)
		}
	}
	return out
}

// unifiedTTSRouteHandler 为 /v1/audio/speech、/audio/speech、/v1/tts、/tts 提供
// 统一的多平台语音合成路由，放开 Gemini、Grok、所有 OpenAI 兼容平台及跨平台 composite 分组。
func unifiedTTSRouteHandler(h *handler.Handlers) gin.HandlerFunc {
	return func(c *gin.Context) {
		platform := getGroupPlatform(c)
		switch {
		case platform == service.PlatformGemini:
			h.Gateway.GeminiOpenAIAudioSpeech(c)
		case platform == service.PlatformGrok:
			h.OpenAIGateway.GrokVoice(c, "tts")
		case isOpenAICompatibleGatewayFamilyPlatform(platform):
			h.OpenAIGateway.AudioSpeech(c)
		case platform == service.PlatformComposite:
			if candidates, isPool := compositePoolCandidatePlatforms(c); isPool && isCompositeOpenAIFamilyPool(candidates) {
				h.OpenAIGateway.AudioSpeech(c)
				return
			}
			writeCompositeRouteAdmissionError(c, http.StatusBadRequest, "TTS model cannot be resolved to any supported platform in this composite group")
		default:
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Audio Speech API is not supported for this platform"}})
		}
	}
}

// unifiedCustomVoicesHandler 为 /v1/custom-voices* 与 /custom-voices* 提供统一的多用户隔离音色管理路由，
// 支持 Grok、OpenAI 兼容网关族（含千问 DashScope 声音复刻）及跨平台 composite 分组。
func unifiedCustomVoicesHandler(h *handler.Handlers, action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		platform := getGroupPlatform(c)
		supported := platform == service.PlatformGrok ||
			isOpenAICompatibleGatewayFamilyPlatform(platform) ||
			platform == service.PlatformComposite
		if !supported {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Voice API is not supported for this platform"}})
			return
		}
		switch action {
		case "create":
			h.OpenAIGateway.CustomVoicesCreate(c)
		case "list":
			h.OpenAIGateway.CustomVoicesList(c)
		case "get":
			h.OpenAIGateway.CustomVoicesGet(c)
		case "update":
			h.OpenAIGateway.CustomVoicesUpdate(c)
		case "delete":
			h.OpenAIGateway.CustomVoicesDelete(c)
		case "audio":
			h.OpenAIGateway.CustomVoicesAudio(c)
		default:
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Voice API is not supported for this platform"}})
		}
	}
}

// compositeRouteResolutionRequired 报告 composite 未解析的模型是否必须在入口拒绝：
// 文本与音频合成端点放行后会被 handler 的 detector 折叠成单平台或落到通用网关错发协议。
func compositeRouteResolutionRequired(path string) bool {
	return strings.Contains(path, "/messages") ||
		strings.Contains(path, "/responses") ||
		strings.Contains(path, "/chat/completions") ||
		strings.Contains(path, "/audio/speech")
}

func compositeRouteEndpointForPath(path string) string {
	switch {
	case strings.Contains(path, "/messages/count_tokens"):
		return service.CompositeRouteEndpointCountTokens
	case strings.Contains(path, "/messages"):
		return service.CompositeRouteEndpointMessages
	case strings.Contains(path, "/responses"),
		strings.Contains(path, "/alpha/search"),
		strings.Contains(path, "/realtime/calls"),
		strings.HasSuffix(strings.TrimRight(path, "/"), "/live"):
		return service.CompositeRouteEndpointResponses
	case strings.Contains(path, "/chat/completions"):
		return service.CompositeRouteEndpointChatCompletions
	case strings.Contains(path, "/embeddings"):
		return service.CompositeRouteEndpointEmbeddings
	case strings.Contains(path, "/images/"):
		return service.CompositeRouteEndpointImages
	case strings.Contains(path, "/v1beta/"):
		return service.CompositeRouteEndpointGemini
	default:
		return service.CompositeRouteEndpointAny
	}
}
