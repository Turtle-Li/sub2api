package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type playgroundDirectChannelDTO struct {
	ChannelID           string                            `json:"channel_id"`
	Platform            string                            `json:"platform"`
	Name                string                            `json:"name"`
	Description         string                            `json:"description"`
	DefaultModel        string                            `json:"default_model"`
	PricingGroupName    string                            `json:"pricing_group_name,omitempty"`
	RateMultiplier      float64                           `json:"rate_multiplier"`
	DisplayCurrency     string                            `json:"display_currency"`
	DisplayUSDRate      float64                           `json:"display_usd_rate"`
	FundingSource       string                            `json:"funding_source"`
	BonusBalanceAllowed bool                              `json:"bonus_balance_allowed"`
	HealthyAccountCount int                               `json:"healthy_account_count"`
	Models              []playgroundWalletCatalogModelDTO `json:"models"`
}

func buildPlaygroundDirectChannelDTO(ch *service.PlaygroundDirectChannelResolved, defaultProtocol string) playgroundDirectChannelDTO {
	models := make([]playgroundWalletCatalogModelDTO, 0, len(ch.Models))
	for _, m := range ch.Models {
		pm, ok := ch.PlazaModelsByLower[strings.ToLower(m.ID)]
		if !ok {
			pm = service.PlazaModel{
				Name:     m.ID,
				Platform: ch.Platform,
			}
		}
		_, _, caps := playgroundModelMetadata(ch.Platform, pm)

		var pricing *userSupportedModelPricing
		if pm.Pricing != nil {
			pricing = toUserPricing(pm.Pricing)
		} else if m.BaseInputPrice > 0 || m.BaseOutputPrice > 0 {
			in := m.BaseInputPrice
			out := m.BaseOutputPrice
			cacheRead := m.BaseCachedInputPrice
			pricing = &userSupportedModelPricing{
				BillingMode:    string(service.BillingModeToken),
				Currency:       "USD",
				InputPrice:     &in,
				OutputPrice:    &out,
				CacheReadPrice: &cacheRead,
				Intervals:      []userPricingIntervalDTO{},
			}
		}

		dto := modelPlazaModel{
			Name:             m.ID,
			Platform:         ch.Platform,
			Pricing:          pricing,
			OfficialPricing:  toModelPlazaOfficialPricing(pm.OfficialPricing),
			LongContextBasis: string(pm.LongContextBasis),
			TimePricing:      toModelPlazaTimePricing(pm.TimePricing),
		}
		models = append(models, playgroundWalletCatalogModelDTO{
			playgroundCatalogModel: playgroundCatalogModel{
				modelPlazaModel:    dto,
				SupportedProtocols: []string{defaultProtocol},
				DefaultProtocol:    defaultProtocol,
				Capabilities:       caps,
			},
			Recommended: m.Recommended,
			Tags:        m.Tags,
			BestFor:     m.BestFor,
		})
	}

	pricingGroupName := ""
	if ch.PricingGroup != nil {
		pricingGroupName = ch.PricingGroup.Name
	}
	usdRate := ch.DisplayUSDRate
	if usdRate <= 0 {
		usdRate = 1
	}
	currency := ch.Currency
	if currency == "" {
		currency = "USD"
	}

	return playgroundDirectChannelDTO{
		ChannelID:           ch.ChannelID,
		Platform:            ch.Platform,
		Name:                ch.Name,
		Description:         ch.Description,
		DefaultModel:        ch.DefaultModel,
		PricingGroupName:    pricingGroupName,
		RateMultiplier:      ch.EffectiveRateMultiplier,
		DisplayCurrency:     currency,
		DisplayUSDRate:      usdRate,
		FundingSource:       "permanent_balance_only",
		BonusBalanceAllowed: false,
		HealthyAccountCount: len(ch.Accounts),
		Models:              models,
	}
}

func resolvePlazaService(plazaHandler *ModelPlazaHandler) *service.ModelPlazaService {
	if plazaHandler == nil {
		return nil
	}
	return plazaHandler.plazaService
}

// PlaygroundDirectCatalog returns platform-level keyless API-key direct channels
// for Web Playground (OpenAI GPT + Google Gemini; extensible for future Claude
// Web Sonnet-only). Preserves top-level legacy OpenAI wallet fields for backward
// compatibility while adding the canonical `channels` array.
func (h *OpenAIGatewayHandler) PlaygroundDirectCatalog(
	settings *service.SettingService,
	gatewayHandler *GatewayHandler,
	plazaHandler *ModelPlazaHandler,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Login required")
			return
		}

		emptyResp := func() gin.H {
			return gin.H{
				"enabled":               false,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"models":                []playgroundWalletCatalogModelDTO{},
				"channels":              []playgroundDirectChannelDTO{},
			}
		}

		playgroundEnabled := (h != nil && h.cfg != nil && h.cfg.Gateway.PlaygroundEnabled) ||
			(gatewayHandler != nil && gatewayHandler.cfg != nil && gatewayHandler.cfg.Gateway.PlaygroundEnabled)
		if !playgroundEnabled {
			response.Success(c, emptyResp())
			return
		}

		var apiKeySvc *service.APIKeyService
		if h != nil && h.apiKeyService != nil {
			apiKeySvc = h.apiKeyService
		} else if gatewayHandler != nil && gatewayHandler.apiKeyService != nil {
			apiKeySvc = gatewayHandler.apiKeyService
		}
		if apiKeySvc == nil {
			response.Success(c, emptyResp())
			return
		}

		ctx := c.Request.Context()
		user, err := apiKeySvc.GetActiveUserByID(ctx, subject.UserID)
		if err != nil || user == nil {
			response.Success(c, emptyResp())
			return
		}

		plazaSvc := resolvePlazaService(plazaHandler)
		channels := make([]playgroundDirectChannelDTO, 0, 3)
		var openAIDTO *playgroundDirectChannelDTO

		// 1. OpenAI GPT direct channel (API-key accounts only, never Codex OAuth).
		if h != nil && h.gatewayService != nil {
			var wCfg service.CanvasDirectorWalletConfig
			if settings != nil {
				if loadedCfg, cfgErr := settings.CanvasDirectorWalletConfig(ctx); cfgErr == nil {
					wCfg = loadedCfg
				}
			}
			if openAICh, rErr := h.gatewayService.ResolvePlaygroundOpenAIDirectChannel(ctx, apiKeySvc, plazaSvc, wCfg, user); rErr == nil && openAICh != nil && len(openAICh.Models) > 0 {
				dto := buildPlaygroundDirectChannelDTO(openAICh, "openai_responses")
				channels = append(channels, dto)
				openAIDTO = &channels[len(channels)-1]
			}
		}

		// 2. Google Gemini direct channel (Gemini API-key accounts only, text models).
		if gatewayHandler != nil && gatewayHandler.gatewayService != nil {
			if geminiCh, rErr := gatewayHandler.gatewayService.ResolvePlaygroundGeminiDirectChannel(ctx, apiKeySvc, plazaSvc, user); rErr == nil && geminiCh != nil && len(geminiCh.Models) > 0 {
				channels = append(channels, buildPlaygroundDirectChannelDTO(geminiCh, "gemini_native"))
			}
		}

		// 3. Anthropic Claude web-chat-only direct channel (isolated ClewdR pool, strictly no tools/agents).
		if gatewayHandler != nil && gatewayHandler.gatewayService != nil {
			if anthropicCh, rErr := gatewayHandler.gatewayService.ResolvePlaygroundAnthropicDirectChannel(ctx, apiKeySvc, plazaSvc, user); rErr == nil && anthropicCh != nil && len(anthropicCh.Models) > 0 {
				channels = append(channels, buildPlaygroundDirectChannelDTO(anthropicCh, "anthropic_messages"))
			}
		}

		if len(channels) == 0 {
			response.Success(c, emptyResp())
			return
		}

		primary := openAIDTO
		if primary == nil {
			primary = &channels[0]
		}
		response.Success(c, gin.H{
			"enabled":               true,
			"default_model":         primary.DefaultModel,
			"pricing_group_name":    primary.PricingGroupName,
			"rate_multiplier":       primary.RateMultiplier,
			"display_currency":      primary.DisplayCurrency,
			"display_usd_rate":      primary.DisplayUSDRate,
			"funding_source":        "permanent_balance_only",
			"bonus_balance_allowed": false,
			"healthy_account_count": primary.HealthyAccountCount,
			"models":                primary.Models,
			"channels":              channels,
		})
	}
}

// PlaygroundDirectResponses streams an OpenAI /v1/responses completion through
// the resolved OpenAI API-key direct channel (configured AI Director pool or
// automatic OpenAI API-key fallback, strictly excluding Codex OAuth accounts and
// always stripping Codex-identifying client headers).
func (h *OpenAIGatewayHandler) PlaygroundDirectResponses(
	settings *service.SettingService,
	plazaHandler *ModelPlazaHandler,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Login required"}})
			return
		}
		if h == nil || h.cfg == nil || !h.cfg.Gateway.PlaygroundEnabled || h.gatewayService == nil || h.apiKeyService == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "Managed web wallet is unavailable"}})
			return
		}
		ctx := c.Request.Context()
		var wCfg service.CanvasDirectorWalletConfig
		if settings != nil {
			if loadedCfg, cfgErr := settings.CanvasDirectorWalletConfig(ctx); cfgErr == nil {
				wCfg = loadedCfg
			}
		}
		user, err := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
		if err != nil || user == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Account is unavailable"}})
			return
		}
		channel, err := h.gatewayService.ResolvePlaygroundOpenAIDirectChannel(ctx, h.apiKeyService, resolvePlazaService(plazaHandler), wCfg, user)
		if err != nil || channel == nil || len(channel.Models) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "OpenAI direct API-key channel has no available models"}})
			return
		}

		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil || len(bytes.TrimSpace(body)) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Invalid request body"}})
			return
		}
		requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if requestedModel == "" {
			requestedModel = channel.DefaultModel
		}
		if _, ok := channel.FindModel(requestedModel); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "MODEL_NOT_SUPPORTED", "message": fmt.Sprintf("Model %q is not enabled for OpenAI web direct channel", requestedModel)}})
			return
		}

		_, execErr := h.executeDirectorWalletResponses(
			c,
			channel.ToDirectorWallet(),
			user,
			requestedModel,
			body,
			"/api/v1/playground/wallet/v1/responses",
			true,
		)
		if execErr != nil && !c.Writer.Written() {
			ae := infraerrors.FromError(execErr)
			status := int(ae.Code)
			if status < 400 || status >= 600 {
				status = http.StatusBadGateway
			}
			c.JSON(status, gin.H{
				"error": gin.H{
					"type":    "api_error",
					"code":    ae.Reason,
					"message": ae.Message,
				},
			})
		}
	}
}

// PlaygroundWalletGemini forwards a keyless Gemini native v1beta request
// (generateContent / streamGenerateContent / countTokens) through healthy
// Gemini API-key accounts with permanent-balance-only single-ledger billing.
func (h *GatewayHandler) PlaygroundWalletGemini(plazaHandler *ModelPlazaHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"status": "UNAUTHENTICATED", "message": "Login required"}})
			return
		}
		if h == nil || h.cfg == nil || !h.cfg.Gateway.PlaygroundEnabled || h.gatewayService == nil || h.geminiCompatService == nil || h.apiKeyService == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"status": "UNAVAILABLE", "code": "WALLET_UNAVAILABLE", "message": "Gemini web direct channel is unavailable"}})
			return
		}

		rawModelAction := strings.TrimPrefix(c.Param("modelAction"), "/")
		modelName, action, parseErr := parseGeminiModelAction(rawModelAction)
		if parseErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"status": "INVALID_ARGUMENT", "message": "Invalid Gemini model action"}})
			return
		}
		switch action {
		case "generateContent", "streamGenerateContent", "countTokens":
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"status": "PERMISSION_DENIED", "message": "Unsupported Gemini action for playground"}})
			return
		}

		ctx := c.Request.Context()
		user, err := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
		if err != nil || user == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"status": "UNAUTHENTICATED", "message": "Account is unavailable"}})
			return
		}

		channel, err := h.gatewayService.ResolvePlaygroundGeminiDirectChannel(ctx, h.apiKeyService, resolvePlazaService(plazaHandler), user)
		if err != nil || channel == nil || len(channel.Models) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"status": "UNAVAILABLE", "code": "WALLET_UNAVAILABLE", "message": "Gemini direct API-key channel has no available models"}})
			return
		}

		modelEntry, found := channel.FindModel(modelName)
		if !found {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"status": "INVALID_ARGUMENT", "code": "MODEL_NOT_SUPPORTED", "message": fmt.Sprintf("Model %q is not enabled for Gemini web direct channel", modelName)}})
			return
		}
		candidates := channel.AccountsForModel(modelEntry.ID)
		if len(candidates) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"status": "UNAVAILABLE", "code": "WALLET_UNAVAILABLE", "message": "No healthy Gemini API-key account available for model"}})
			return
		}

		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil || len(bytes.TrimSpace(body)) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"status": "INVALID_ARGUMENT", "message": "Invalid request body"}})
			return
		}

		reqCtx := service.WithPermanentMediaFunding(ctx)
		ledgerKey, err := h.apiKeyService.DirectorWalletIdentity(reqCtx, user, channel.PricingGroup)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"status": "UNAVAILABLE", "code": "WALLET_UNAVAILABLE", "message": "Failed to resolve direct wallet ledger"}})
			return
		}

		if h.billingCacheService != nil {
			if err := h.billingCacheService.CheckBillingEligibility(reqCtx, user, ledgerKey, channel.PricingGroup, nil, service.PlatformGemini); err != nil {
				if errors.Is(err, service.ErrInsufficientBalance) {
					c.JSON(http.StatusPaymentRequired, gin.H{"error": gin.H{"status": "RESOURCE_EXHAUSTED", "code": "INSUFFICIENT_BALANCE", "message": "永久余额不足（网页直连仅支持永久余额扣费，不支持赠金/体验金）"}})
					return
				}
				ae := infraerrors.FromError(err)
				status := int(ae.Code)
				if status < 400 || status >= 600 {
					status = http.StatusBadGateway
				}
				c.JSON(status, gin.H{"error": gin.H{"status": "FAILED_PRECONDITION", "code": ae.Reason, "message": ae.Message}})
				return
			}
		}

		stream := action == "streamGenerateContent"
		if h.concurrencyHelper != nil {
			maxConc := user.Concurrency
			if maxConc <= 0 {
				maxConc = 5
			}
			releaseUser, cErr := h.concurrencyHelper.AcquireUserSlotWithWait(c, user.ID, maxConc, stream, nil)
			if cErr != nil {
				c.JSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"status": "RESOURCE_EXHAUSTED", "code": "CONCURRENCY_LIMIT", "message": "并发请求已达上限，请稍后重试"}})
				return
			}
			if releaseUser != nil {
				defer releaseUser()
			}
		}

		c.Request = c.Request.WithContext(reqCtx)
		c.Set(string(middleware.ContextKeyAPIKey), ledgerKey)

		origUA := c.GetHeader("User-Agent")
		clientIP := ip.GetClientIP(c)
		pricingAt := time.Now()
		requestPayloadHash := service.HashUsageRequestPayload(body)
		inboundEndpoint := "/api/v1/playground/wallet/v1beta/models/" + modelEntry.ID + ":" + action
		upstreamEndpoint := fmt.Sprintf("/v1beta/models/%s:%s", modelEntry.ID, action)

		var lastErr error
		for _, account := range candidates {
			if account == nil || !account.IsSchedulable() {
				continue
			}
			var acctRelease func()
			if h.concurrencyHelper != nil {
				releaseAcct, aErr := h.concurrencyHelper.AcquireAccountSlotWithWait(c, account.ID, account.Concurrency, stream, nil)
				if aErr != nil {
					lastErr = aErr
					continue
				}
				acctRelease = releaseAcct
			}

			forwardRes, fwdErr := h.geminiCompatService.ForwardNative(reqCtx, c, account, modelEntry.ID, action, stream, body)
			if acctRelease != nil {
				acctRelease()
			}

			if fwdErr != nil {
				lastErr = fwdErr
				var failoverErr *service.UpstreamFailoverError
				if errors.As(fwdErr, &failoverErr) && !c.Writer.Written() {
					continue
				}
				if !c.Writer.Written() {
					ae := infraerrors.FromError(fwdErr)
					status := int(ae.Code)
					if status < 400 || status >= 600 {
						status = http.StatusBadGateway
					}
					c.JSON(status, gin.H{"error": gin.H{"status": "INTERNAL", "code": ae.Reason, "message": ae.Message}})
				}
				return
			}

			if action != "countTokens" && forwardRes != nil {
				billCtx, cancel := context.WithTimeout(usageRecordContext(reqCtx, context.Background()), 20*time.Second)
				billCtx = service.WithPermanentMediaFunding(billCtx)
				if recErr := h.gatewayService.RecordUsage(billCtx, &service.RecordUsageInput{
					Result:             forwardRes,
					APIKey:             ledgerKey,
					User:               user,
					Account:            account,
					PricingAt:          pricingAt,
					InboundEndpoint:    inboundEndpoint,
					UpstreamEndpoint:   upstreamEndpoint,
					UserAgent:          origUA,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					APIKeyService:      h.apiKeyService,
					QuotaPlatform:      service.PlatformGemini,
				}); recErr != nil {
					slog.Warn("playground_wallet_gemini_record_usage_failed", "user_id", user.ID, "account_id", account.ID, "model", modelEntry.ID, "error", recErr)
				}
				cancel()
			}
			return
		}

		if !c.Writer.Written() {
			msg := "Gemini direct API-key channel is temporarily unavailable"
			if lastErr != nil {
				msg = lastErr.Error()
			}
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"status": "UNAVAILABLE", "code": "WALLET_UNAVAILABLE", "message": msg}})
		}
	}
}

// stripAnthropicWebChatHeaders removes CLI/Agent/SDK identifying headers before
// dispatching to web-chat-only Claude accounts (e.g. ClewdR), while preserving
// X-Client-Request-ID for authoritative billing lookup.
func stripAnthropicWebChatHeaders(h http.Header) {
	if h == nil {
		return
	}
	for k := range h {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "anthropic-beta" ||
			lk == "x-app" ||
			strings.HasPrefix(lk, "x-claude-") ||
			strings.HasPrefix(lk, "x-stainless-") ||
			strings.HasPrefix(lk, "x-anthropic-") {
			h.Del(k)
		}
	}
	h.Set("User-Agent", "sub2-playground-web/1.0")
}

// PlaygroundWalletAnthropic forwards a keyless, strictly chat-only Anthropic
// /v1/messages request through isolated playground_web_chat_only accounts
// (e.g. ClewdR web accounts). Rejects any payload containing tools, tool_choice,
// MCP servers, containers, or tool_use/tool_result blocks to protect web
// accounts from agent/CLI ban risk.
func (h *GatewayHandler) PlaygroundWalletAnthropic(plazaHandler *ModelPlazaHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"type": "error", "error": gin.H{"type": "authentication_error", "message": "Login required"}})
			return
		}
		if h == nil || h.cfg == nil || !h.cfg.Gateway.PlaygroundEnabled || h.gatewayService == nil || h.apiKeyService == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "Claude web direct channel is unavailable"}})
			return
		}

		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil || len(bytes.TrimSpace(body)) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"type": "error", "error": gin.H{"type": "invalid_request_error", "message": "Invalid request body"}})
			return
		}

		// Hard anti-ban guard: reject any tool declarations or agent tool blocks before touching accounts.
		if vErr := service.ValidateWebChatOnlyAnthropicBody(body); vErr != nil {
			c.JSON(http.StatusForbidden, gin.H{
				"type": "error",
				"error": gin.H{
					"type":    "permission_error",
					"code":    "WEB_CHAT_ONLY_NO_TOOLS",
					"message": "该 Claude 网页通道仅支持纯对话，禁止携带工具或在 Agent/CLI 中调用",
				},
			})
			return
		}

		ctx := c.Request.Context()
		user, err := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
		if err != nil || user == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"type": "error", "error": gin.H{"type": "authentication_error", "message": "Account is unavailable"}})
			return
		}

		channel, err := h.gatewayService.ResolvePlaygroundAnthropicDirectChannel(ctx, h.apiKeyService, resolvePlazaService(plazaHandler), user)
		if err != nil || channel == nil || len(channel.Models) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "Claude web direct channel has no available models"}})
			return
		}

		requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if requestedModel == "" {
			requestedModel = channel.DefaultModel
		}
		modelEntry, found := channel.FindModel(requestedModel)
		if !found {
			c.JSON(http.StatusBadRequest, gin.H{
				"type": "error",
				"error": gin.H{
					"type":    "invalid_request_error",
					"code":    "MODEL_NOT_SUPPORTED",
					"message": fmt.Sprintf("Model %q is not enabled for Claude web direct channel", requestedModel),
				},
			})
			return
		}
		candidates := channel.AccountsForModel(modelEntry.ID)
		if len(candidates) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "No healthy Claude web account available for model"}})
			return
		}

		// Canonicalize model ID and strip any CLI metadata field before forwarding.
		payloadBody, err := sjson.SetBytes(body, "model", modelEntry.ID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"type": "error", "error": gin.H{"type": "invalid_request_error", "message": "Invalid JSON payload"}})
			return
		}
		if cleaned, dErr := sjson.DeleteBytes(payloadBody, "metadata"); dErr == nil {
			payloadBody = cleaned
		}

		parsedReq, err := service.ParseGatewayRequest(service.NewRequestBodyRef(payloadBody), domain.PlatformAnthropic)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"type": "error", "error": gin.H{"type": "invalid_request_error", "message": "Invalid Anthropic Messages request payload"}})
			return
		}

		reqCtx := service.WithPlaygroundWebChatOnly(service.WithPermanentMediaFunding(ctx))
		ledgerKey, err := h.apiKeyService.DirectorWalletIdentity(reqCtx, user, channel.PricingGroup)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "Failed to resolve direct wallet ledger"}})
			return
		}

		if h.billingCacheService != nil {
			if err := h.billingCacheService.CheckBillingEligibility(reqCtx, user, ledgerKey, channel.PricingGroup, nil, service.PlatformAnthropic); err != nil {
				if errors.Is(err, service.ErrInsufficientBalance) {
					c.JSON(http.StatusPaymentRequired, gin.H{"type": "error", "error": gin.H{"type": "billing_error", "code": "INSUFFICIENT_BALANCE", "message": "永久余额不足（网页直连仅支持永久余额扣费，不支持赠金/体验金）"}})
					return
				}
				ae := infraerrors.FromError(err)
				status := int(ae.Code)
				if status < 400 || status >= 600 {
					status = http.StatusBadGateway
				}
				c.JSON(status, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": ae.Reason, "message": ae.Message}})
				return
			}
		}

		stream := parsedReq.Stream
		if h.concurrencyHelper != nil {
			maxConc := user.Concurrency
			if maxConc <= 0 {
				maxConc = 5
			}
			releaseUser, cErr := h.concurrencyHelper.AcquireUserSlotWithWait(c, user.ID, maxConc, stream, nil)
			if cErr != nil {
				c.JSON(http.StatusTooManyRequests, gin.H{"type": "error", "error": gin.H{"type": "rate_limit_error", "code": "CONCURRENCY_LIMIT", "message": "并发请求已达上限，请稍后重试"}})
				return
			}
			if releaseUser != nil {
				defer releaseUser()
			}
		}

		origUA := c.GetHeader("User-Agent")
		clientIP := ip.GetClientIP(c)
		pricingAt := time.Now()
		requestPayloadHash := service.HashUsageRequestPayload(payloadBody)

		c.Request = c.Request.WithContext(reqCtx)
		stripAnthropicWebChatHeaders(c.Request.Header)
		c.Set(string(middleware.ContextKeyAPIKey), ledgerKey)

		var lastErr error
		for _, account := range candidates {
			if account == nil || !account.IsSchedulable() || !account.IsPlaygroundWebChatOnly() {
				continue
			}
			var acctRelease func()
			if h.concurrencyHelper != nil {
				releaseAcct, aErr := h.concurrencyHelper.AcquireAccountSlotWithWait(c, account.ID, account.Concurrency, stream, nil)
				if aErr != nil {
					lastErr = aErr
					continue
				}
				acctRelease = releaseAcct
			}

			attemptParsed, pErr := service.ParseGatewayRequest(service.NewRequestBodyRef(payloadBody), domain.PlatformAnthropic)
			if pErr != nil {
				if acctRelease != nil {
					acctRelease()
				}
				lastErr = pErr
				break
			}
			attemptParsed.GroupID = &channel.PricingGroup.ID

			forwardRes, fwdErr := h.gatewayService.Forward(reqCtx, c, account, attemptParsed)
			if acctRelease != nil {
				acctRelease()
			}

			if fwdErr != nil {
				lastErr = fwdErr
				var failoverErr *service.UpstreamFailoverError
				if errors.As(fwdErr, &failoverErr) && !c.Writer.Written() {
					continue
				}
				if !c.Writer.Written() {
					ae := infraerrors.FromError(fwdErr)
					status := int(ae.Code)
					if status < 400 || status >= 600 {
						status = http.StatusBadGateway
					}
					c.JSON(status, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": ae.Reason, "message": ae.Message}})
				}
				return
			}

			if forwardRes != nil {
				billCtx, cancel := context.WithTimeout(usageRecordContext(reqCtx, context.Background()), 20*time.Second)
				billCtx = service.WithPermanentMediaFunding(billCtx)
				if recErr := h.gatewayService.RecordUsage(billCtx, &service.RecordUsageInput{
					Result:             forwardRes,
					APIKey:             ledgerKey,
					User:               user,
					Account:            account,
					PricingAt:          pricingAt,
					InboundEndpoint:    "/api/v1/playground/wallet/v1/messages",
					UpstreamEndpoint:   "/v1/messages",
					UserAgent:          origUA,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					APIKeyService:      h.apiKeyService,
					QuotaPlatform:      service.PlatformAnthropic,
				}); recErr != nil {
					slog.Warn("playground_wallet_anthropic_record_usage_failed", "user_id", user.ID, "account_id", account.ID, "model", modelEntry.ID, "error", recErr)
				}
				cancel()
			}
			return
		}

		if !c.Writer.Written() {
			msg := "Claude web direct channel is temporarily unavailable"
			if lastErr != nil {
				msg = lastErr.Error()
			}
			c.JSON(http.StatusServiceUnavailable, gin.H{"type": "error", "error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": msg}})
		}
	}
}
