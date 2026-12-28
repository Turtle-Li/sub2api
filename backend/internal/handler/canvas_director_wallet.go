package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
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

const directorResponseBufferMaxBytes = 4 << 20 // 4 MiB cap for buffered CLI director responses

type directorResponseBuffer struct {
	gin.ResponseWriter
	header   http.Header
	buf      bytes.Buffer
	status   int
	overflow bool
}

func newDirectorResponseBuffer(base gin.ResponseWriter) *directorResponseBuffer {
	return &directorResponseBuffer{
		ResponseWriter: base,
		header:         make(http.Header),
		status:         http.StatusOK,
	}
}

func (w *directorResponseBuffer) Header() http.Header  { return w.header }
func (w *directorResponseBuffer) WriteHeader(code int) { w.status = code }
func (w *directorResponseBuffer) WriteHeaderNow()      {}
func (w *directorResponseBuffer) Write(b []byte) (int, error) {
	if len(b) > directorResponseBufferMaxBytes-w.buf.Len() {
		w.overflow = true
		return 0, errors.New("director response exceeded buffer limit")
	}
	return w.buf.Write(b)
}
func (w *directorResponseBuffer) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *directorResponseBuffer) Size() int                         { return w.buf.Len() }
func (w *directorResponseBuffer) Status() int                       { return w.status }
func (w *directorResponseBuffer) Written() bool                     { return w.buf.Len() > 0 }
func (w *directorResponseBuffer) Flush()                            {}

// stripDirectorCodexHeaders removes any Codex-identifying client headers so
// OpenAI API-key accounts enrolled in ChatGPT promotional API credits are never
// misclassified as Codex BYOK traffic (codex_byok_restricted_by_api_credit_promo).
func stripDirectorCodexHeaders(h http.Header) {
	if h == nil {
		return
	}
	for k := range h {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "originator" ||
			lk == "x-openai-client-user-agent" ||
			strings.HasPrefix(lk, "x-codex-") ||
			strings.HasPrefix(lk, "openai-codex-") {
			h.Del(k)
		}
	}
	h.Set("User-Agent", "sub2-director/1.0")
}

// directorWalletExecutionResult summarizes a completed internal wallet call.
type directorWalletExecutionResult struct {
	ForwardResult *service.OpenAIForwardResult
	Account       *service.Account
	Body          []byte
	ActualCost    float64
	BillingErr    error
}

// executeDirectorWalletResponses forwards an OpenAI /v1/responses request
// through the internal AI Director wallet pool using permanent-balance-only
// single-ledger billing synchronized to the configured pricing group's rate.
func (h *OpenAIGatewayHandler) executeDirectorWalletResponses(
	c *gin.Context,
	wallet *service.CanvasDirectorResolvedWallet,
	user *service.User,
	modelID string,
	reqBody []byte,
	inboundEndpoint string,
	streamToClient bool,
) (*directorWalletExecutionResult, error) {
	if h == nil || h.gatewayService == nil || h.apiKeyService == nil || wallet == nil || user == nil {
		return nil, service.ErrDirectorWalletUnavailable
	}
	modelEntry, ok := wallet.FindModel(modelID)
	if !ok {
		return nil, service.ErrDirectorModelNotSupported
	}
	candidates := wallet.AccountsForModel(modelEntry.ID)
	if len(candidates) == 0 {
		return nil, service.ErrDirectorWalletUnavailable
	}

	reqCtx := service.WithPermanentMediaFunding(c.Request.Context())
	ledgerKey, err := h.apiKeyService.DirectorWalletIdentity(reqCtx, user, wallet.PricingGroup)
	if err != nil {
		return nil, err
	}

	if h.billingCacheService != nil {
		if err := h.billingCacheService.CheckBillingEligibility(reqCtx, user, ledgerKey, wallet.PricingGroup, nil, service.PlatformOpenAI); err != nil {
			if errors.Is(err, service.ErrInsufficientBalance) {
				return nil, infraerrors.New(http.StatusPaymentRequired, "INSUFFICIENT_BALANCE", "永久余额不足（AI 导演仅支持永久余额扣费，不支持赠金/体验金）")
			}
			return nil, err
		}
	}

	// Acquire user concurrency slot when configured.
	if h.concurrencyHelper != nil {
		maxConc := user.Concurrency
		if maxConc <= 0 {
			maxConc = 5
		}
		releaseUser, err := h.concurrencyHelper.AcquireUserSlotWithWait(c, user.ID, maxConc, streamToClient, nil)
		if err != nil {
			return nil, infraerrors.New(http.StatusTooManyRequests, "CONCURRENCY_LIMIT", "并发请求已达上限，请稍后重试")
		}
		if releaseUser != nil {
			defer releaseUser()
		}
	}

	// Ensure canonical model ID is written into request payload.
	payloadBody, err := sjson.SetBytes(reqBody, "model", modelEntry.ID)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_REQUEST", "Invalid JSON payload")
	}

	origUA := c.GetHeader("User-Agent")
	clientIP := ip.GetClientIP(c)
	pricingAt := time.Now()

	var lastErr error
	for _, account := range candidates {
		if account == nil || !account.IsSchedulable() {
			continue
		}
		var acctRelease func()
		if h.concurrencyHelper != nil {
			releaseAcct, aErr := h.concurrencyHelper.AcquireAccountSlotWithWait(c, account.ID, account.Concurrency, streamToClient, nil)
			if aErr != nil {
				lastErr = aErr
				continue
			}
			acctRelease = releaseAcct
		}

		execCtx := c
		var captureBuf *directorResponseBuffer
		if streamToClient {
			c.Request = c.Request.WithContext(reqCtx)
			stripDirectorCodexHeaders(c.Request.Header)
			c.Set(string(middleware.ContextKeyAPIKey), ledgerKey)
		} else {
			sub := c.Copy()
			captureBuf = newDirectorResponseBuffer(c.Writer)
			sub.Writer = captureBuf
			clonedReq := c.Request.Clone(reqCtx)
			clonedReq.URL.Path = "/v1/responses"
			clonedReq.Header = c.Request.Header.Clone()
			stripDirectorCodexHeaders(clonedReq.Header)
			clonedReq.Body = io.NopCloser(bytes.NewReader(payloadBody))
			clonedReq.ContentLength = int64(len(payloadBody))
			sub.Request = clonedReq
			sub.Set(string(middleware.ContextKeyAPIKey), ledgerKey)
			execCtx = sub
		}

		forwardRes, fwdErr := h.gatewayService.Forward(reqCtx, execCtx, account, payloadBody)
		if acctRelease != nil {
			acctRelease()
		}

		if fwdErr != nil {
			lastErr = fwdErr
			var failoverErr *service.UpstreamFailoverError
			written := streamToClient && c.Writer.Written()
			if errors.As(fwdErr, &failoverErr) && !written {
				continue
			}
			return nil, fwdErr
		}

		// Record usage synchronously with permanent-balance-only enforcement.
		billCtx, cancel := context.WithTimeout(usageRecordContext(reqCtx, context.Background()), 20*time.Second)
		billCtx = service.WithPermanentMediaFunding(billCtx)
		recordInput := &service.OpenAIRecordUsageInput{
			DisallowBonusBalance: true,
			Result:               forwardRes,
			APIKey:               ledgerKey,
			User:                 user,
			Account:              account,
			InboundEndpoint:      inboundEndpoint,
			UpstreamEndpoint:     "/v1/responses",
			UserAgent:            origUA,
			IPAddress:            clientIP,
			APIKeyService:        h.apiKeyService,
			QuotaPlatform:        service.PlatformOpenAI,
			PricingAt:            pricingAt,
		}
		billErr := h.gatewayService.RecordUsage(billCtx, recordInput)
		cancel()

		actualCost := estimateDirectorActualCost(wallet, modelEntry, forwardRes)
		var captured []byte
		if captureBuf != nil {
			captured = append([]byte(nil), captureBuf.buf.Bytes()...)
		}
		return &directorWalletExecutionResult{
			ForwardResult: forwardRes,
			Account:       account,
			Body:          captured,
			ActualCost:    actualCost,
			BillingErr:    billErr,
		}, nil
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, service.ErrDirectorWalletUnavailable
}

func estimateDirectorActualCost(wallet *service.CanvasDirectorResolvedWallet, model service.CanvasDirectorWalletModel, res *service.OpenAIForwardResult) float64 {
	if wallet == nil || res == nil {
		return 0
	}
	nonCachedIn := max(res.Usage.InputTokens-res.Usage.CacheReadInputTokens, 0)
	cost := (float64(nonCachedIn)/1e6)*model.InputPricePer1M +
		(float64(res.Usage.CacheReadInputTokens)/1e6)*model.CachedInputPricePer1M +
		(float64(res.Usage.OutputTokens)/1e6)*model.OutputPricePer1M
	if cost < 0 {
		return 0
	}
	return float64(int64(cost*1e6+0.5)) / 1e6
}

// WebDirectorCatalog returns the AI Director model directory for the Web
// Creative Canvas. When the internal AI Director wallet is enabled and healthy,
// Web runs in keyless "wallet" mode using permanent balance only; otherwise it
// signals "playground" fallback mode.
func (h *OpenAIGatewayHandler) WebDirectorCatalog(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Login required")
			return
		}
		ctx := c.Request.Context()
		playgroundEnabled := h.cfg != nil && h.cfg.Gateway.PlaygroundEnabled
		canvasEnabled := h.cfg != nil && h.cfg.Gateway.CreativeCanvasEnabled
		if !canvasEnabled {
			response.Success(c, gin.H{
				"mode":                  "disabled",
				"enabled":               false,
				"playground_enabled":    playgroundEnabled,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"models":                []any{},
			})
			return
		}
		if settings != nil && h.gatewayService != nil && h.apiKeyService != nil {
			wCfg, err := settings.CanvasDirectorWalletConfig(ctx)
			if err == nil && wCfg.Enabled {
				user, uErr := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
				if uErr == nil && user != nil {
					wallet, rErr := h.gatewayService.ResolveDirectorWallet(ctx, h.apiKeyService, wCfg, user)
					if rErr == nil && wallet != nil && len(wallet.Models) > 0 {
						response.Success(c, gin.H{
							"mode":                  "wallet",
							"enabled":               true,
							"playground_enabled":    playgroundEnabled,
							"default_model":         wallet.DefaultModel,
							"rate_multiplier":       wallet.EffectiveRateMultiplier,
							"currency":              wallet.Currency,
							"funding_source":        "permanent_balance_only",
							"bonus_balance_allowed": false,
							"models":                wallet.Models,
						})
						return
					}
				}
			}
		}
		response.Success(c, gin.H{
			"mode":                  "playground",
			"enabled":               playgroundEnabled,
			"playground_enabled":    playgroundEnabled,
			"funding_source":        "group_key",
			"bonus_balance_allowed": true,
			"models":                []any{},
		})
	}
}

// WebDirectorInvoke streams an OpenAI /v1/responses completion directly through
// the internal AI Director wallet without requiring a user API key or
// PlaygroundEnabled.
func (h *OpenAIGatewayHandler) WebDirectorInvoke(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Login required"}})
			return
		}
		if h.cfg == nil || !h.cfg.Gateway.CreativeCanvasEnabled || settings == nil || h.gatewayService == nil || h.apiKeyService == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "message": "AI Director internal wallet is unavailable"}})
			return
		}
		ctx := c.Request.Context()
		wCfg, err := settings.CanvasDirectorWalletConfig(ctx)
		if err != nil || !wCfg.Enabled {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "message": "AI Director internal wallet is not enabled"}})
			return
		}
		user, err := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Account is unavailable"}})
			return
		}
		wallet, err := h.gatewayService.ResolveDirectorWallet(ctx, h.apiKeyService, wCfg, user)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "message": "AI Director internal wallet has no available models"}})
			return
		}

		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil || len(bytes.TrimSpace(body)) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Invalid request body"}})
			return
		}
		requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if requestedModel == "" {
			requestedModel = wallet.DefaultModel
		}
		if _, ok := wallet.FindModel(requestedModel); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": fmt.Sprintf("Model %q is not enabled for AI Director", requestedModel)}})
			return
		}

		_, execErr := h.executeDirectorWalletResponses(
			c,
			wallet,
			user,
			requestedModel,
			body,
			"/api/v1/creative-canvases/director/invoke",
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

type adminDirectorWalletGroupOption struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Platform       string  `json:"platform"`
	RateMultiplier float64 `json:"rate_multiplier"`
	IsExclusive    bool    `json:"is_exclusive"`
}

type adminDirectorWalletAccountOption struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	Priority        int      `json:"priority"`
	Status          string   `json:"status"`
	Schedulable     bool     `json:"schedulable"`
	GroupIDs        []int64  `json:"group_ids"`
	Ungrouped       bool     `json:"ungrouped"`
	SupportedModels []string `json:"supported_models"`
}

// AdminDirectorWallet handles GET/PUT /api/v1/admin/media-studio/director-wallet.
func (h *OpenAIGatewayHandler) AdminDirectorWallet(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		if adminaccess.FromContext(ctx) != nil {
			response.Forbidden(c, "Full administrator required")
			return
		}
		if settings == nil || h.gatewayService == nil || h.apiKeyService == nil {
			response.ErrorFrom(c, service.ErrDirectorWalletUnavailable)
			return
		}

		cfg, err := settings.CanvasDirectorWalletConfig(ctx)
		if response.ErrorFrom(c, err) {
			return
		}

		if c.Request.Method == http.MethodPut {
			var req struct {
				Expected *service.CanvasDirectorWalletConfig `json:"expected"`
				Config   *service.CanvasDirectorWalletConfig `json:"config"`
			}
			if c.ShouldBindJSON(&req) != nil || req.Expected == nil || req.Config == nil {
				response.BadRequest(c, "Expected config and expected snapshots")
				return
			}
			if req.Config.Enabled || req.Config.PricingGroupID > 0 || len(req.Config.AccountIDs) > 0 {
				if _, _, vErr := h.gatewayService.ValidateDirectorWalletConfig(ctx, h.apiKeyService, *req.Config); vErr != nil {
					if req.Config.Enabled || !errors.Is(vErr, service.ErrDirectorWalletConfig) {
						response.ErrorFrom(c, vErr)
						return
					}
				}
				if req.Config.Enabled {
					if _, rErr := h.gatewayService.ResolveDirectorWallet(ctx, h.apiKeyService, *req.Config, nil); rErr != nil {
						response.ErrorFrom(c, rErr)
						return
					}
				}
			}
			cfg, err = settings.SetCanvasDirectorWalletConfig(ctx, *req.Expected, *req.Config)
			if response.ErrorFrom(c, err) {
				return
			}
		}

		// Build pricing group options (all active standard pay-as-you-go groups).
		pricingGroups := make([]adminDirectorWalletGroupOption, 0)
		if groups, gErr := h.apiKeyService.ListDirectorPricingGroups(ctx); gErr == nil {
			for _, g := range groups {
				pricingGroups = append(pricingGroups, adminDirectorWalletGroupOption{
					ID:             g.ID,
					Name:           g.Name,
					Platform:       g.Platform,
					RateMultiplier: g.RateMultiplier,
					IsExclusive:    g.IsExclusive,
				})
			}
		}

		// Build candidate OpenAI API-key accounts (including ungrouped accounts!).
		candidates := make([]adminDirectorWalletAccountOption, 0)
		if accounts, aErr := h.gatewayService.ListDirectorWalletCandidateAccounts(ctx); aErr == nil {
			for _, a := range accounts {
				models := make([]string, 0)
				for k := range a.GetModelMapping() {
					if service.IsDirectorWalletTextModel(k) {
						models = append(models, k)
					}
				}
				groupIDs := a.GroupIDs
				if groupIDs == nil {
					groupIDs = []int64{}
				}
				candidates = append(candidates, adminDirectorWalletAccountOption{
					ID:              a.ID,
					Name:            a.Name,
					Priority:        a.Priority,
					Status:          a.Status,
					Schedulable:     a.IsSchedulable(),
					GroupIDs:        groupIDs,
					Ungrouped:       len(groupIDs) == 0,
					SupportedModels: models,
				})
			}
		}

		// Build live resolved preview so admin sees auto-selected newest default model & live synced rate.
		preview := gin.H{
			"ready":                 false,
			"funding_source":        "permanent_balance_only",
			"bonus_balance_allowed": false,
			"models":                []service.CanvasDirectorWalletModel{},
		}
		if cfg.Enabled {
			if resolved, rErr := h.gatewayService.ResolveDirectorWallet(ctx, h.apiKeyService, cfg, nil); rErr == nil && resolved != nil {
				preview["ready"] = true
				preview["pricing_group_name"] = resolved.PricingGroup.Name
				preview["rate_multiplier"] = resolved.EffectiveRateMultiplier
				preview["currency"] = resolved.Currency
				preview["default_model"] = resolved.DefaultModel
				preview["models"] = resolved.Models
				preview["healthy_account_count"] = len(resolved.Accounts)
			} else if rErr != nil {
				preview["error"] = rErr.Error()
			}
		}

		response.Success(c, gin.H{
			"config":             cfg,
			"pricing_groups":     pricingGroups,
			"candidate_accounts": candidates,
			"resolved_preview":   preview,
		})
	}
}

type playgroundWalletCatalogModelDTO struct {
	playgroundCatalogModel
	Recommended bool     `json:"recommended,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	BestFor     string   `json:"best_for,omitempty"`
}

// PlaygroundWalletCatalog returns the managed OpenAI API-key wallet pool for
// the Web Playground when the shared internal wallet is enabled and healthy.
// Returns enabled=false gracefully when unconfigured so ordinary group routing
// continues unaffected.
func (h *OpenAIGatewayHandler) PlaygroundWalletCatalog(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Login required")
			return
		}
		if h == nil || h.cfg == nil || !h.cfg.Gateway.PlaygroundEnabled || settings == nil || h.gatewayService == nil || h.apiKeyService == nil {
			response.Success(c, gin.H{
				"enabled":               false,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"models":                []playgroundWalletCatalogModelDTO{},
			})
			return
		}
		ctx := c.Request.Context()
		wCfg, err := settings.CanvasDirectorWalletConfig(ctx)
		if err != nil || !wCfg.Enabled {
			response.Success(c, gin.H{
				"enabled":               false,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"models":                []playgroundWalletCatalogModelDTO{},
			})
			return
		}
		user, err := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
		if err != nil || user == nil {
			response.Success(c, gin.H{
				"enabled":               false,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"models":                []playgroundWalletCatalogModelDTO{},
			})
			return
		}
		wallet, err := h.gatewayService.ResolveDirectorWallet(ctx, h.apiKeyService, wCfg, user)
		if err != nil || wallet == nil || len(wallet.Models) == 0 {
			response.Success(c, gin.H{
				"enabled":               false,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"models":                []playgroundWalletCatalogModelDTO{},
			})
			return
		}

		models := make([]playgroundWalletCatalogModelDTO, 0, len(wallet.Models))
		for _, m := range wallet.Models {
			_, _, caps := playgroundModelMetadata(service.PlatformOpenAI, service.PlazaModel{
				Name:     m.ID,
				Platform: service.PlatformOpenAI,
			})
			var pricing *userSupportedModelPricing
			if m.BaseInputPrice > 0 || m.BaseOutputPrice > 0 {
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
			models = append(models, playgroundWalletCatalogModelDTO{
				playgroundCatalogModel: playgroundCatalogModel{
					modelPlazaModel: modelPlazaModel{
						Name:     m.ID,
						Platform: service.PlatformOpenAI,
						Pricing:  pricing,
					},
					SupportedProtocols: []string{"openai_responses"},
					DefaultProtocol:    "openai_responses",
					Capabilities:       caps,
				},
				Recommended: m.Recommended,
				Tags:        m.Tags,
				BestFor:     m.BestFor,
			})
		}

		pricingGroupName := ""
		if wallet.PricingGroup != nil {
			pricingGroupName = wallet.PricingGroup.Name
		}
		usdRate := wallet.DisplayUSDRate
		if usdRate <= 0 {
			usdRate = 1
		}
		response.Success(c, gin.H{
			"enabled":               true,
			"default_model":         wallet.DefaultModel,
			"pricing_group_name":    pricingGroupName,
			"rate_multiplier":       wallet.EffectiveRateMultiplier,
			"display_currency":      wallet.Currency,
			"display_usd_rate":      usdRate,
			"funding_source":        "permanent_balance_only",
			"bonus_balance_allowed": false,
			"healthy_account_count": len(wallet.Accounts),
			"models":                models,
		})
	}
}

// PlaygroundWalletResponses streams an OpenAI /v1/responses completion through
// the managed OpenAI API-key wallet pool without requiring a user API key.
// Codex-identifying headers are stripped automatically so promotional API-credit
// keys are never misclassified as Codex BYOK traffic.
func (h *OpenAIGatewayHandler) PlaygroundWalletResponses(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Login required"}})
			return
		}
		if h == nil || h.cfg == nil || !h.cfg.Gateway.PlaygroundEnabled || settings == nil || h.gatewayService == nil || h.apiKeyService == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "Managed web wallet is unavailable"}})
			return
		}
		ctx := c.Request.Context()
		wCfg, err := settings.CanvasDirectorWalletConfig(ctx)
		if err != nil || !wCfg.Enabled {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "code": "WALLET_DISABLED", "message": "Managed web wallet is not enabled"}})
			return
		}
		user, err := h.apiKeyService.GetActiveUserByID(ctx, subject.UserID)
		if err != nil || user == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Account is unavailable"}})
			return
		}
		wallet, err := h.gatewayService.ResolveDirectorWallet(ctx, h.apiKeyService, wCfg, user)
		if err != nil || wallet == nil || len(wallet.Models) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "code": "WALLET_UNAVAILABLE", "message": "Managed web wallet has no available models"}})
			return
		}

		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil || len(bytes.TrimSpace(body)) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "Invalid request body"}})
			return
		}
		requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if requestedModel == "" {
			requestedModel = wallet.DefaultModel
		}
		if _, ok := wallet.FindModel(requestedModel); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "MODEL_NOT_SUPPORTED", "message": fmt.Sprintf("Model %q is not enabled for managed web wallet", requestedModel)}})
			return
		}

		_, execErr := h.executeDirectorWalletResponses(
			c,
			wallet,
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
