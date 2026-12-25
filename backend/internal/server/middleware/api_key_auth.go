package middleware

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const maxAPIKeyAuthorizationHeaderBytes = service.MaxAPIKeyCredentialBytes + 128

// statusClientClosedRequest 非标准状态码 499：客户端在响应前断开。
const statusClientClosedRequest = 499

// NewAPIKeyAuthMiddleware 创建 API Key 认证中间件
func NewAPIKeyAuthMiddleware(apiKeyService *service.APIKeyService, subscriptionService *service.SubscriptionService, cfg *config.Config) APIKeyAuthMiddleware {
	return APIKeyAuthMiddleware(apiKeyAuthWithSubscription(apiKeyService, subscriptionService, cfg))
}

// apiKeyAuthWithSubscription API Key认证中间件（支持订阅验证）
//
// 中间件职责分为两层：
//   - 鉴权（Authentication）：验证 Key 有效性、用户状态、IP 限制 —— 始终执行
//   - 计费执行（Billing Enforcement）：过期/配额/订阅/余额检查 —— skipBilling 时整块跳过
//
// /v1/usage、/v1/sub2api/billing 端点与已提交的异步生图和 Muse 视频查询只需鉴权。
// usage 允许过期/配额耗尽的 Key 查询自身用量，billing 用于读取当前 Key 的倍率配置，
// 异步生图查询允许已耗尽额度的 Key 拉取自身任务结果。
func apiKeyAuthWithSubscription(apiKeyService *service.APIKeyService, subscriptionService *service.SubscriptionService, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		// ── 1. 提取 API Key ──────────────────────────────────────────
		if rejectInvalidAuthAbuse(c, apiKeyService) {
			AbortWithError(c, http.StatusTooManyRequests, "INVALID_AUTH_RATE_LIMITED", "Too many invalid authentication attempts; retry later")
			return
		}

		if apiKeyHeadersTooLarge(c) {
			recordInvalidAuthFailure(c, apiKeyService)
			MarkIngressRejected(c, IngressRejectInvalidAPIKey)
			AbortWithError(c, http.StatusUnauthorized, "INVALID_API_KEY", "Invalid API key")
			return
		}

		queryKey := strings.TrimSpace(c.Query("key"))
		queryApiKey := strings.TrimSpace(c.Query("api_key"))
		if queryKey != "" || queryApiKey != "" {
			recordInvalidAuthFailure(c, apiKeyService)
			MarkIngressRejected(c, IngressRejectQueryAPIKeyDeprecated)
			AbortWithError(c, 400, "api_key_in_query_deprecated", "API key in query parameter is deprecated. Please use Authorization header instead.")
			return
		}

		// 尝试从Authorization header中提取API key (Bearer scheme)
		authHeader := c.GetHeader("Authorization")
		var apiKeyString string

		if authHeader != "" {
			// 验证Bearer scheme
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				apiKeyString = strings.TrimSpace(parts[1])
			}
		}

		// 如果Authorization header中没有，尝试从x-api-key header中提取
		if apiKeyString == "" {
			apiKeyString = c.GetHeader("x-api-key")
		}
		if len(apiKeyString) > service.MaxAPIKeyCredentialBytes {
			recordInvalidAuthFailure(c, apiKeyService)
			MarkIngressRejected(c, IngressRejectInvalidAPIKey)
			AbortWithError(c, http.StatusUnauthorized, "INVALID_API_KEY", "Invalid API key")
			return
		}

		// 如果x-api-key header中没有，尝试从x-goog-api-key header中提取（Gemini CLI兼容）
		if apiKeyString == "" {
			apiKeyString = c.GetHeader("x-goog-api-key")
		}

		// 如果所有header都没有API key
		if apiKeyString == "" {
			recordInvalidAuthFailure(c, apiKeyService)
			if hasAPIKeyCredentialInput(c) {
				MarkIngressRejected(c, IngressRejectInvalidAPIKey)
			} else {
				MarkIngressRejected(c, IngressRejectAPIKeyRequired)
			}
			AbortWithError(c, 401, "API_KEY_REQUIRED", "API key is required in Authorization header (Bearer scheme), x-api-key header, or x-goog-api-key header")
			return
		}

		// ── 2. 验证 Key 存在 ─────────────────────────────────────────

		apiKey, err := apiKeyService.GetByKey(c.Request.Context(), apiKeyString)
		if err != nil {
			if errors.Is(err, service.ErrAPIKeyNotFound) {
				recordInvalidAuthFailure(c, apiKeyService)
				MarkIngressRejected(c, IngressRejectInvalidAPIKey)
				AbortWithError(c, 401, "INVALID_API_KEY", "Invalid API key")
				return
			}
			if errors.Is(err, service.ErrAPIKeyAuthOverloaded) {
				MarkIngressRejected(c, IngressRejectAPIKeyAuthOverloaded)
				AbortWithError(c, http.StatusServiceUnavailable, "API_KEY_AUTH_OVERLOADED", "API key authentication is temporarily unavailable")
				return
			}
			if abortIfAPIKeyLookupClientGone(c, err) {
				return
			}
			AbortWithError(c, 500, "INTERNAL_ERROR", "Failed to validate API key")
			return
		}

		admitLoadedAPIKey(c, apiKey, apiKeyService, subscriptionService, cfg)
	}
}

// admitLoadedAPIKey shares authorization and billing admission across key and session credentials.
func admitLoadedAPIKey(c *gin.Context, apiKey *service.APIKey, apiKeyService apiKeyLastUsedToucher, subscriptionService *service.SubscriptionService, cfg *config.Config) {
	billingInfoRequest := c.Request.URL.Path == "/v1/sub2api/billing"
	// This exact POST only dispatches free models. Keep key expiry, ACL and
	// key quota checks; the separate user quota replaces wallet/subscription admission.
	freeSTT := c.Request.Method == http.MethodPost && c.FullPath() == "/v1/audio/transcriptions"
	boundVideoRead := isBoundOpenAIVideoTaskRead(c, apiKey)
	museImageRead := isMuseImageTaskRead(c)
	scopedMediaRead := c.Request.Method == http.MethodGet && c.GetString(StudioAgentKindKey) != ""
	usageRead := c.Request.URL.Path == "/v1/usage" || c.FullPath() == "/usage" || c.FullPath() == "/openai/v1/usage" ||
		c.FullPath() == "/antigravity/v1/usage"
	skipBilling := scopedMediaRead || usageRead || billingInfoRequest ||
		isAsyncImageTaskRead(c.Request.Method, c.Request.URL.Path) || boundVideoRead ||
		isStagedFileDelete(c.Request.Method, c.Request.URL.Path)

	apiKey, admitted := teamGate.ResolveAPIKey(c, apiKey, apiKeyService, cfg, skipBilling || freeSTT, false)
	if !admitted {
		return
	}
	// apiKey 已加载（含 User/Group）。即便后续因分组停用/Key 停用/用户停用/
	// IP 限制等早退中断，也让 Ops 错误日志能回退取到 user/group/platform。
	SetOpsFallbackAPIKey(c, apiKey)

	// ── 3. 基础鉴权（始终执行） ─────────────────────────────────

	// disabled / 未知状态 → 无条件拦截（expired 和 quota_exhausted 留给计费阶段）
	if !apiKey.IsActive() &&
		apiKey.Status != service.StatusAPIKeyExpired &&
		apiKey.Status != service.StatusAPIKeyQuotaExhausted {
		MarkIngressRejected(c, IngressRejectAPIKeyDisabled)
		AbortWithError(c, 401, "API_KEY_DISABLED", "API key is disabled")
		return
	}

	// 检查 IP 限制（白名单/黑名单）
	// 注意：错误信息故意模糊，避免暴露具体的 IP 限制机制
	if len(apiKey.IPWhitelist) > 0 || len(apiKey.IPBlacklist) > 0 {
		clientIP := ip.GetSecurityClientIP(c, cfg.TrustForwardedIPForAPIKeyACL())
		allowed, _ := ip.CheckIPRestrictionWithCompiledRules(clientIP, apiKey.CompiledIPWhitelist, apiKey.CompiledIPBlacklist)
		if !allowed {
			if clientIP == "" {
				clientIP = "unknown"
			}
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonIPRestriction)
			MarkIngressRejected(c, IngressRejectIPRestricted)
			AbortWithError(c, 403, "ACCESS_DENIED", fmt.Sprintf("Access denied. Your IP is %s", clientIP))
			return
		}
	}

	// 检查关联的用户
	if apiKey.User == nil {
		AbortWithError(c, 401, "USER_NOT_FOUND", "User associated with API key not found")
		return
	}

	// 检查用户状态
	if !apiKey.User.IsActive() {
		MarkIngressRejected(c, IngressRejectUserInactive)
		AbortWithError(c, 401, "USER_INACTIVE", "User account is not active")
		return
	}
	if abortIfAPIKeyGroupUnavailable(c, apiKey) {
		return
	}
	if abortIfAPIKeyGroupNotAllowed(c, apiKey) {
		return
	}
	ctx := service.WithPaidFallbackAPIKey(context.WithValue(c.Request.Context(), ctxkey.UserID, apiKey.User.ID), apiKey.ID)
	// 请求头覆写变量（{{user_id}} 等）的取值来源：只在此处由已认证的 Key 建立。
	ctx = service.WithHeaderOverrideRequestScope(ctx, apiKey.User.ID, apiKey.ID, apiKey.GroupID)
	c.Request = c.Request.WithContext(ctx)
	// A completed task can consume the last of the key's quota or balance.
	// Reads still require an authenticated, bound key; expired keys stay denied.
	if (boundVideoRead || museImageRead) && (apiKey.Status == service.StatusAPIKeyExpired || apiKey.IsExpired()) {
		AbortWithError(c, 403, "API_KEY_EXPIRED", "API key 已过期")
		return
	}
	// Restrict /antigravity/v1/usage skipBilling to team credentials as before.
	if c.FullPath() == "/antigravity/v1/usage" && apiKey.Team == nil {
		skipBilling = scopedMediaRead || billingInfoRequest ||
			isAsyncImageTaskRead(c.Request.Method, c.Request.URL.Path) || boundVideoRead ||
			isStagedFileDelete(c.Request.Method, c.Request.URL.Path)
	}

	// ── 4. SimpleMode → early return ─────────────────────────────

	if cfg.RunMode == config.RunModeSimple && !freeSTT {
		c.Set(string(ContextKeyAPIKey), apiKey)
		c.Set(string(ContextKeyUser), AuthSubject{
			UserID:      apiKey.User.ID,
			Concurrency: apiKey.User.EffectiveConcurrency(),
		})
		c.Set(string(ContextKeyUserRole), apiKey.User.Role)
		setGroupContext(c, apiKey.Group)
		if !billingInfoRequest {
			_ = apiKeyService.TouchLastUsed(c.Request.Context(), apiKey.ID)
		}
		c.Next()
		return
	}

	// ── 5. 按端点需要加载订阅 ───────────────────────────────────

	var subscription *service.UserSubscription
	isSubscriptionType := apiKey.Group != nil && apiKey.Group.IsSubscriptionType()

	// 倍率自省不需要订阅数据；/v1/usage 仍保留原有订阅读取行为。
	if isSubscriptionType && subscriptionService != nil && !billingInfoRequest && !freeSTT {
		sub, subErr := subscriptionService.GetActiveSubscription(
			c.Request.Context(),
			apiKey.User.ID,
			apiKey.Group.ID,
		)
		if subErr != nil {
			if !skipBilling {
				if errors.Is(subErr, service.ErrSubscriptionNotFound) {
					if subscriptionService.HasExpiredSubscription(c.Request.Context(), apiKey.User.ID, apiKey.Group.ID) {
						abortWithClientBillingError(c, 403, "SUBSCRIPTION_EXPIRED", SubscriptionExpiredMessage)
					} else {
						abortWithClientBillingError(c, 403, "SUBSCRIPTION_NOT_FOUND", subscriptionUnavailableMessage)
					}
				} else {
					AbortWithError(c, 500, "SUBSCRIPTION_LOOKUP_FAILED", subscriptionLookupFailedMessage)
				}
				return
			}
			// skipBilling: 订阅不存在也放行，handler 会返回可用的数据
		} else {
			subscription = sub
		}
	}

	// ── 6. 计费执行（skipBilling 时整块跳过） ────────────────────

	if !skipBilling {
		// Key 状态检查
		switch apiKey.Status {
		case service.StatusAPIKeyQuotaExhausted:
			abortWithAPIKeyQuotaError(c)
			return
		case service.StatusAPIKeyExpired:
			AbortWithError(c, 403, "API_KEY_EXPIRED", "API key 已过期")
			return
		}

		// 运行时过期/配额检查（即使状态是 active，也要检查时间和用量）
		if apiKey.IsExpired() {
			AbortWithError(c, 403, "API_KEY_EXPIRED", "API key 已过期")
			return
		}
		if apiKey.IsQuotaExhausted() {
			abortWithAPIKeyQuotaError(c)
			return
		}
	}
	if !skipBilling && !freeSTT {
		// 订阅模式：验证订阅限额
		if subscription != nil {
			needsMaintenance, validateErr := subscriptionService.ValidateAndCheckLimits(subscription, apiKey.Group)
			if needsMaintenance {
				refreshed, maintenanceErr := subscriptionService.EnsureWindowMaintenance(c.Request.Context(), subscription)
				if maintenanceErr != nil {
					AbortWithError(c, 500, "SUBSCRIPTION_MAINTENANCE_FAILED", "Failed to maintain subscription usage windows")
					return
				}
				subscription = refreshed
				_, validateErr = subscriptionService.ValidateAndCheckLimits(subscription, apiKey.Group)
			}
			if validateErr != nil {
				code := "SUBSCRIPTION_INVALID"
				status := 403
				message := validateErr.Error()
				if errors.Is(validateErr, service.ErrSubscriptionExpired) {
					code = "SUBSCRIPTION_EXPIRED"
					message = SubscriptionExpiredMessage
				}
				if errors.Is(validateErr, service.ErrDailyLimitExceeded) ||
					errors.Is(validateErr, service.ErrWeeklyLimitExceeded) ||
					errors.Is(validateErr, service.ErrMonthlyLimitExceeded) {
					code = "USAGE_LIMIT_EXCEEDED"
					status = 429
					message = SubscriptionUsageLimitMessage(
						c.Request.Context(),
						subscriptionService,
						subscription,
						validateErr,
					)
				}
				abortWithClientBillingError(c, status, code, message)
				return
			}
		} else if apiKey.IsSeatSubscriptionKey() {
			if err := checkAPIKeyTeamSubscriptionFunding(c.Request.Context(), apiKey, apiKeyService); err != nil {
				status, code, message := teamSubscriptionAdmissionError(c, err)
				abortWithClientBillingError(c, status, code, message)
				return
			}
		} else {
			// 非订阅模式 或 订阅模式但 subscriptionService 未注入：回退到余额检查
			balance, balanceErr := apiKeyAdmissionBalance(c, apiKey, apiKeyService)
			if balanceErr != nil {
				abortWithClientBillingError(c, http.StatusServiceUnavailable, "BILLING_SERVICE_UNAVAILABLE", "Balance verification is temporarily unavailable")
				return
			}
			if apiKeyBalanceBelowAuthThreshold(balance, cfg) {
				if apiKey.Team != nil {
					c.Header(service.TeamBillingReasonHeader, "TEAM_INSUFFICIENT_BALANCE")
					abortWithClientBillingError(c, 403, "INSUFFICIENT_BALANCE", "团队钱包余额不足，请联系团队管理员充值。")
					return
				}
				message := "Insufficient account balance"
				if isOpenAICompatibleAPIKeyRequest(c) {
					message = "账户余额不足，请充值后再试。"
				}
				abortWithClientBillingError(c, 403, "INSUFFICIENT_BALANCE", message)
				return
			}
		}
	}

	// ── 7. 设置上下文 → Next ─────────────────────────────────────

	if subscription != nil {
		c.Set(string(ContextKeySubscription), subscription)
	}
	c.Set(string(ContextKeyAPIKey), apiKey)
	c.Set(string(ContextKeyUser), AuthSubject{
		UserID:      apiKey.User.ID,
		Concurrency: apiKey.User.EffectiveConcurrency(),
	})
	c.Set(string(ContextKeyUserRole), apiKey.User.Role)
	setGroupContext(c, apiKey.Group)
	if !billingInfoRequest {
		_ = apiKeyService.TouchLastUsed(c.Request.Context(), apiKey.ID)
	}

	c.Next()
}

type apiKeyLastUsedToucher interface {
	TouchLastUsed(context.Context, int64) error
}

const (
	// SubscriptionExpiredMessage 是订阅到期的统一中文提示，网关计费复核路径同样复用。
	SubscriptionExpiredMessage      = "订阅已到期，请续费或切换至其他有效订阅分组后重试。"
	subscriptionUnavailableMessage  = "当前分组没有有效订阅，请开通订阅或切换至其他有效订阅分组后重试。"
	subscriptionLookupFailedMessage = "订阅状态查询失败，请稍后重试。"
)

// SubscriptionUsageLimitMessage returns the established localized recovery
// guidance, including the live reset-card count when it can be read.
func SubscriptionUsageLimitMessage(
	ctx context.Context,
	subscriptionService *service.SubscriptionService,
	subscription *service.UserSubscription,
	limitErr error,
) string {
	window := "订阅"
	switch {
	case errors.Is(limitErr, service.ErrDailyLimitExceeded):
		window = "订阅每日"
	case errors.Is(limitErr, service.ErrWeeklyLimitExceeded):
		window = "订阅每周"
	case errors.Is(limitErr, service.ErrMonthlyLimitExceeded):
		window = "订阅每月"
	}
	prefix := window + "额度已用完。"

	if subscriptionService == nil || subscription == nil {
		return prefix + "请前往「订阅」页面查看可用重置次数，或升级套餐/购买额外额度后再试。"
	}

	count, err := subscriptionService.GetAvailableResetCardCount(ctx, subscription.ID)
	if err != nil {
		slog.WarnContext(ctx, "failed to query reset cards for usage-limit guidance",
			"subscription_id", subscription.ID,
			"error", err,
		)
		return prefix + "请前往「订阅」页面查看可用重置次数，或升级套餐/购买额外额度后再试。"
	}
	if count > 0 {
		return fmt.Sprintf("%s你当前还有 %d 次可用重置次数，请前往「订阅」页面使用后再试。", prefix, count)
	}
	return prefix + "当前没有可用重置次数，请升级套餐或购买额外额度后再试。"
}

func apiKeyHeadersTooLarge(c *gin.Context) bool {
	if c == nil {
		return false
	}
	return len(c.GetHeader("Authorization")) > maxAPIKeyAuthorizationHeaderBytes ||
		len(c.GetHeader("x-api-key")) > service.MaxAPIKeyCredentialBytes ||
		len(c.GetHeader("x-goog-api-key")) > service.MaxAPIKeyCredentialBytes
}

func hasAPIKeyCredentialInput(c *gin.Context) bool {
	if c == nil {
		return false
	}
	return c.GetHeader("Authorization") != "" ||
		c.GetHeader("x-api-key") != "" ||
		c.GetHeader("x-goog-api-key") != ""
}

func abortWithAPIKeyQuotaError(c *gin.Context) {
	const message = "API key 额度已用完"
	if isOpenAICompatibleAPIKeyRequest(c) {
		abortWithOpenAIQuotaError(c, http.StatusTooManyRequests, message)
		return
	}
	AbortWithError(c, http.StatusTooManyRequests, "API_KEY_QUOTA_EXHAUSTED", message)
}

func isOpenAICompatibleAPIKeyRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}

	path := strings.TrimRight(c.Request.URL.Path, "/")
	for _, root := range []string{
		"/v1/responses",
		"/openai/v1/responses",
		"/responses",
		"/backend-api/codex/responses",
		"/v1/files",
		"/files",
	} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

func isAsyncImageTaskRead(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	return strings.HasPrefix(path, "/v1/images/tasks/") || strings.HasPrefix(path, "/images/tasks/")
}

const VideoStudioBoundReadKey = "video_studio_bound_read_key"
const VideoStudioBoundCCRead = "video_studio_bound_cc_read"

func isBoundOpenAIVideoTaskRead(c *gin.Context, key *service.APIKey) bool {
	if key.Group == nil || key.Group.Platform != service.PlatformOpenAI || key.Group.IsSubscriptionType() {
		return false
	}
	path := c.FullPath()
	if (c.Request.Method == http.MethodGet && (path == "/api/v1/video-studio/jobs/:id" || path == "/api/v1/video-studio/jobs/:id/content" || path == "/api/v1/video-studio/jobs/:id/direct" || path == "/api/v1/video-studio/jobs/:id/content-url" || path == "/api/v1/video-studio/jobs/:id/poster")) ||
		(c.Request.Method == http.MethodPost && path == "/api/v1/video-studio/jobs") {
		// Set only by a server-side owner lookup. An identical POST returning an existing
		// receipt is a read; a new POST (including a different ID) never sets this key.
		return key.ID > 0 && c.GetInt64(VideoStudioBoundReadKey) == key.ID && (c.GetBool(VideoStudioBoundCCRead) || key.Group.IsMuseMediaOnly() || service.IsGoodPutVideoGroup(key.Group) || service.IsKlingVideoGroup(key.Group) || service.IsCCVideoGroup(key.Group) || service.IsDigitalHumanVideoGroup(key.Group) || service.IsUnifiedVideoGroup(key.Group))
	}
	if c.Request.Method != http.MethodGet {
		return false
	}
	switch path {
	case "/v1/videos/:request_id", "/v1/videos/:request_id/content",
		"/v1/videos/generations/:request_id", "/v1/videos/generations/:request_id/content",
		"/videos/:request_id", "/videos/:request_id/content",
		"/videos/generations/:request_id", "/videos/generations/:request_id/content":
		id := c.Param("request_id")
		unified := service.IsUnifiedVideoGroup(key.Group)
		return service.IsCCVideoTaskID(id) || service.IsMuseVideoTaskID(id) || ((service.IsGoodPutVideoGroup(key.Group) || unified) && service.IsGoodPutVideoTaskID(id)) ||
			((service.IsDigitalHumanVideoGroup(key.Group) || unified) && service.IsDigitalHumanVideoTaskID(id)) ||
			((service.IsGoodPutVideoGroup(key.Group) || service.IsKlingVideoGroup(key.Group) || unified) && service.IsWorkBuddyVideoTaskID(id)) ||
			(service.IsHiAPIVideoGroup(key.Group) && service.IsHiAPIVideoTaskID(id))
	default:
		return false
	}
}

func isMuseImageTaskRead(c *gin.Context) bool {
	if c.Request.Method != http.MethodGet || !service.IsMuseImageTaskID(c.Param("task_id")) {
		return false
	}
	switch c.FullPath() {
	case "/v1/images/tasks/:task_id", "/v1/images/tasks/:task_id/content",
		"/images/tasks/:task_id", "/images/tasks/:task_id/content":
		return true
	default:
		return false
	}
}

func isStagedFileDelete(method, path string) bool {
	if method != http.MethodDelete {
		return false
	}
	return strings.HasPrefix(path, "/v1/files/") || strings.HasPrefix(path, "/files/")
}

// GetAPIKeyFromContext 从上下文中获取API key
func GetAPIKeyFromContext(c *gin.Context) (*service.APIKey, bool) {
	value, exists := c.Get(string(ContextKeyAPIKey))
	if !exists {
		return nil, false
	}
	apiKey, ok := value.(*service.APIKey)
	return apiKey, ok
}

// SetOpsFallbackAPIKey 记录已加载的 API Key，供 Ops 错误日志在鉴权早退时回退使用。
// 与 ContextKeyAPIKey 区分：写入它不代表请求已通过鉴权，因此不影响 handler、
// 审计日志等对“已鉴权”的判断。
func SetOpsFallbackAPIKey(c *gin.Context, apiKey *service.APIKey) {
	if c == nil || apiKey == nil {
		return
	}
	c.Set(string(ContextKeyOpsFallbackAPIKey), apiKey)
}

// GetOpsFallbackAPIKey 读取 Ops 错误日志专用的回退 API Key。
func GetOpsFallbackAPIKey(c *gin.Context) (*service.APIKey, bool) {
	value, exists := c.Get(string(ContextKeyOpsFallbackAPIKey))
	if !exists {
		return nil, false
	}
	apiKey, ok := value.(*service.APIKey)
	return apiKey, ok
}

// GetSubscriptionFromContext 从上下文中获取订阅信息
func GetSubscriptionFromContext(c *gin.Context) (*service.UserSubscription, bool) {
	value, exists := c.Get(string(ContextKeySubscription))
	if !exists {
		return nil, false
	}
	subscription, ok := value.(*service.UserSubscription)
	return subscription, ok
}

func setGroupContext(c *gin.Context, group *service.Group) {
	if !service.IsGroupContextValid(group) {
		return
	}
	if existing, ok := c.Request.Context().Value(ctxkey.Group).(*service.Group); ok && existing != nil && existing.ID == group.ID && service.IsGroupContextValid(existing) {
		return
	}
	ctx := context.WithValue(c.Request.Context(), ctxkey.Group, group)
	c.Request = c.Request.WithContext(ctx)
}

// apiKeyBalanceBelowAuthThreshold 保持鉴权层的历史语义：仅在余额耗尽（<=0）时拒绝。
// MinimumBalanceReserve 只作为 billing-cache 预检的保守下限，不得复用为鉴权硬门槛，
// 否则已配置该值的存量部署升级后，0 < balance < reserve 的用户会在所有端点被静默 403。
func apiKeyBalanceBelowAuthThreshold(balance float64, _ *config.Config) bool {
	return balance <= 0
}

func abortIfAPIKeyGroupUnavailable(c *gin.Context, apiKey *service.APIKey) bool {
	code, message, ok := validateAPIKeyGroupAvailable(apiKey)
	if ok {
		return false
	}
	service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonAPIKeyGroupUnavailable)
	if code == "GROUP_DELETED" {
		MarkIngressRejected(c, IngressRejectGroupDeleted)
	} else {
		MarkIngressRejected(c, IngressRejectGroupDisabled)
	}
	AbortWithError(c, 403, code, message)
	return true
}

// StudioMetadataKeyAllowed checks a private board reference without touching last-used,
// subscribing, downloading, or entering the paid admission path. Media reads still use full middleware.
func StudioMetadataKeyAllowed(c *gin.Context, cfg *config.Config, k *service.APIKey, user int64) bool {
	if k == nil || k.UserID != user || k.User == nil || k.User.ID != user || !k.User.IsActive() || k.GroupID == nil || k.Group == nil || k.Group.ID != *k.GroupID || k.IsExpired() || (!k.IsActive() && k.Status != service.StatusAPIKeyQuotaExhausted) {
		return false
	}
	if _, _, ok := validateAPIKeyGroupAvailable(k); !ok || !validateAPIKeyGroupAllowed(k) {
		return false
	}
	if len(k.IPWhitelist)+len(k.IPBlacklist) == 0 {
		return true
	}
	client := ip.GetSecurityClientIP(c, cfg.TrustForwardedIPForAPIKeyACL())
	ok, _ := ip.CheckIPRestrictionWithCompiledRules(client, k.CompiledIPWhitelist, k.CompiledIPBlacklist)
	return ok
}

func abortIfAPIKeyGroupNotAllowed(c *gin.Context, apiKey *service.APIKey) bool {
	if validateAPIKeyGroupAllowed(apiKey) {
		return false
	}
	service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonAPIKeyGroupUnavailable)
	MarkIngressRejected(c, IngressRejectGroupNotAllowed)
	AbortWithError(c, 403, "GROUP_NOT_ALLOWED", "API Key 所属专属分组不再允许当前用户使用")
	return true
}

func validateAPIKeyGroupAllowed(apiKey *service.APIKey) bool {
	if apiKey == nil || apiKey.GroupID == nil || apiKey.User == nil || apiKey.Group == nil {
		return true
	}
	group := apiKey.Group
	if group.IsSubscriptionType() {
		return true
	}
	return apiKey.User.CanBindGroup(group.ID, group.IsExclusive)
}

func validateAPIKeyGroupAvailable(apiKey *service.APIKey) (string, string, bool) {
	if apiKey == nil || apiKey.GroupID == nil {
		return "", "", true
	}
	group := apiKey.Group
	if group == nil || strings.EqualFold(group.Status, "deleted") {
		return "GROUP_DELETED", "API Key 所属分组已删除", false
	}
	if !group.IsActive() {
		return "GROUP_DISABLED", "API Key 所属分组已停用", false
	}
	return "", "", true
}

// abortIfAPIKeyLookupClientGone 处理 GetByKey 的非业务错误。
// 客户端已断开（连接关闭、HTTP/2 流被取消）时请求 ctx 被取消，查 Key 拿到的只是
// context 错误，不是服务端故障：以 499 结束并返回 true。其余错误记一行日志（不含 key），
// 由调用方按 500 处理。
func abortIfAPIKeyLookupClientGone(c *gin.Context, err error) bool {
	ctx := c.Request.Context()
	if ctx.Err() != nil {
		c.AbortWithStatus(statusClientClosedRequest)
		return true
	}
	logger.FromContext(ctx).Warn("api key lookup failed", zap.Error(err))
	return false
}

func apiKeyAdmissionBalance(c *gin.Context, key *service.APIKey, source any) (float64, error) {
	main := key.User.Balance
	if main > 0 || permanentOnlyAPIKeyRoute(c) {
		return main, nil
	}
	if balances, ok := source.(interface {
		EffectiveBalanceForAuth(context.Context, *service.User) (float64, error)
	}); ok {
		return balances.EffectiveBalanceForAuth(c.Request.Context(), key.User)
	}
	return main, nil
}

func permanentOnlyAPIKeyRoute(c *gin.Context) bool {
	if c.GetString(StudioAgentKindKey) == "video" {
		return true
	}
	path := c.FullPath()
	return strings.Contains(path, "/videos/") || strings.HasSuffix(path, "/videos") || strings.Contains(path, "/video-studio/")
}

func teamSubscriptionAdmissionError(c *gin.Context, err error) (int, string, string) {
	reason := service.TeamBillingReason(err)
	if reason == "" {
		return http.StatusServiceUnavailable, "BILLING_SERVICE_UNAVAILABLE", "Team billing is temporarily unavailable"
	}
	c.Header(service.TeamBillingReasonHeader, reason)
	code := "USAGE_LIMIT_EXCEEDED"
	if reason == "TEAM_INSUFFICIENT_BALANCE" {
		code = "INSUFFICIENT_BALANCE"
	}
	return teamSubscriptionErrorStatus(err), code, infraerrors.Message(err)
}

func teamSubscriptionErrorStatus(err error) int {
	if errors.Is(err, service.ErrTeamSeatQuotaExceeded) || errors.Is(err, service.ErrTeamOveragePoolExhausted) {
		return http.StatusTooManyRequests
	}
	return http.StatusForbidden
}

func checkAPIKeyTeamSubscriptionFunding(ctx context.Context, key *service.APIKey, source any) error {
	reader, ok := source.(interface {
		CheckTeamSubscriptionFunding(context.Context, *service.APIKey) error
	})
	if !ok {
		return service.ErrTeamBillingUnavailable
	}
	return reader.CheckTeamSubscriptionFunding(ctx, key)
}
