package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type BatchImageHandler struct {
	service              *service.BatchImagePublicService
	download             *service.BatchImageDownloadService
	cleanup              *service.BatchImageCleanupService
	openAI               *OpenAIGatewayHandler
	walletSettings       imageStudioWalletSettings
	geminiRealtimeImages func(*gin.Context, *service.APIKey, service.ImageStudioWalletConfig, aggregatedOpenAIImageRequest, string, string)
	syncPollInterval     time.Duration
	syncPollTimeout      time.Duration
}

func NewBatchImageHandler(service *service.BatchImagePublicService, download *service.BatchImageDownloadService, cleanup *service.BatchImageCleanupService) *BatchImageHandler {
	return &BatchImageHandler{service: service, download: download, cleanup: cleanup}
}

func (h *BatchImageHandler) SetImageStudioWalletSettings(settings imageStudioWalletSettings) {
	if h != nil {
		h.walletSettings = settings
	}
}

// SetGeminiRealtimeImages injects the real-time Gemini generateContent handler
// used when unified image group callers invoke OpenAI /v1/images/generations or
// /v1/images/edits with a Gemini image model.
func (h *BatchImageHandler) SetGeminiRealtimeImages(
	fn func(*gin.Context, *service.APIKey, service.ImageStudioWalletConfig, aggregatedOpenAIImageRequest, string, string),
) {
	if h != nil {
		h.geminiRealtimeImages = fn
	}
}

func (h *BatchImageHandler) Submit(c *gin.Context) {
	owner, ok, err := h.batchImageOwnerForRouting(c)
	if err != nil {
		batchImageError(c, err)
		return
	}
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	if c.GetString(middleware.StudioAgentKindKey) == "image" {
		values := c.Request.Header.Values("Idempotency-Key")
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" || len(values[0]) > 128 {
			batchImageError(c, infraerrors.BadRequest("STUDIO_IDEMPOTENCY_KEY_REQUIRED", "Provide one stable Idempotency-Key of at most 128 bytes"))
			return
		}
	}
	var req service.BatchImageSubmitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		batchImageError(c, service.ErrBatchImageInvalidItems)
		return
	}
	if err := h.service.ValidateSubmitRequest(req); err != nil {
		batchImageError(c, err)
		return
	}
	replayed, err := h.service.FindIdempotentSubmit(
		c.Request.Context(),
		owner,
		req,
		c.GetHeader("Idempotency-Key"),
	)
	if err != nil {
		batchImageError(c, err)
		return
	}
	if replayed != nil {
		c.JSON(http.StatusOK, replayed)
		return
	}
	policy, err := loadMediaStudioPolicy(c)
	if err != nil {
		batchImageError(c, infraerrors.ServiceUnavailable("MEDIA_STUDIO_POLICY_UNAVAILABLE", "Image workspace settings are unavailable").WithCause(err))
		return
	}
	if policy.Model(service.MediaStudioImage, req.Model).Disabled {
		batchImageError(c, service.ErrMediaStudioModelDisabled)
		return
	}
	if !h.checkSecurityAuditBeforeSubmit(c, &req) {
		if middleware.GetCLIPrincipal(c) != nil {
			c.Set(cliRejected, true)
		}
		return
	}
	if sessionID := service.ExtractClientSessionID(c); sessionID != "" {
		req.SessionID = &sessionID
	}
	got, err := h.service.Submit(c.Request.Context(), owner, req, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if middleware.GetCLIPrincipal(c) != nil {
			if errors.Is(err, service.ErrBatchImageInsufficientBalance) {
				c.Set(cliRejected, true)
			}
			if job, e := h.service.Repo.GetBatchImageJobByIdempotencyKey(c.Request.Context(), owner.UserID, owner.APIKeyID, c.GetHeader("Idempotency-Key")); e == nil && job != nil {
				c.Set("cli_batch_id", job.BatchID)
			}
		}
		var modBlocked *accountModerationBlockedError
		if errors.As(err, &modBlocked) && h.openAI != nil {
			h.openAI.openAISecurityAuditError(c, modBlocked.decision)
			return
		}
		batchImageError(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (h *BatchImageHandler) checkSecurityAuditBeforeSubmit(c *gin.Context, req *service.BatchImageSubmitRequest) bool {
	if h == nil || h.openAI == nil || req == nil {
		return true
	}
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	wallet, isWallet := batchImageStudioWalletContext(c)
	if (!isWallet || wallet.group == nil) && (!ok || apiKey == nil) {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return false
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusInternalServerError, "USER_CONTEXT_REQUIRED", "User context not found"))
		return false
	}
	items := make([]map[string]string, 0, len(req.Items))
	for _, item := range req.Items {
		if prompt := strings.TrimSpace(item.Prompt); prompt != "" {
			items = append(items, map[string]string{"prompt": prompt})
		}
	}
	if len(items) == 0 {
		return true
	}
	body, err := json.Marshal(map[string]any{"request": map[string]any{"items": items}})
	if err != nil {
		batchImageError(c, infraerrors.New(http.StatusBadRequest, "INVALID_BATCH_PROMPT", "batch prompts are invalid"))
		return false
	}
	fields := []zap.Field{zap.Int64("user_id", subject.UserID), zap.String("model", req.Model)}
	if isWallet {
		fields = append(fields, zap.Int64p("studio_group_id", wallet.owner.GroupID))
	} else {
		fields = append(fields, zap.Int64("api_key_id", apiKey.ID))
	}
	reqLog := requestLogger(c, "handler.batch_image.security_audit", fields...)
	decision := h.openAI.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIImages, req.Model, body)
	if decision != nil && !decision.AllowNextStage {
		h.openAI.openAISecurityAuditError(c, decision)
		return false
	}
	c.Request = c.Request.WithContext(service.WithAccountModerationHook(c.Request.Context(), func(accountID int64) error {
		if dec := checkSelectedAccountModeration(c, accountID); dec != nil && !dec.AllowNextStage {
			return &accountModerationBlockedError{decision: dec}
		}
		return nil
	}))
	return true
}

func (h *BatchImageHandler) Get(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	got, err := h.service.Get(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		batchImageError(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (h *BatchImageHandler) List(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	got, err := h.service.List(c.Request.Context(), owner, service.BatchImageJobsQuery{
		Status:     c.Query("status"),
		TaskName:   c.Query("task_name"),
		Downloaded: c.Query("downloaded"),
		From:       c.Query("from"),
		To:         c.Query("to"),
		Limit:      limit,
		Cursor:     c.Query("cursor"),
	})
	if err != nil {
		batchImageError(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (h *BatchImageHandler) Models(c *gin.Context) {
	if listing, ok := service.BundleBatchModelListingFromContext(c.Request.Context()); ok {
		h.bundleModels(c, listing)
		return
	}
	owner, ok, err := h.batchImageOwnerForRouting(c)
	if err != nil {
		batchImageError(c, err)
		return
	}
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	got, err := h.service.ListModels(c.Request.Context(), owner)
	if err != nil {
		batchImageError(c, err)
		return
	}
	// 分组级模型白名单：ListModels 已按分组账号枚举，这里再按白名单过滤一次。
	if apiKey, ok := middleware.GetAPIKeyFromContext(c); ok && apiKey != nil && apiKey.Group != nil {
		got.Data = filterBatchImageModelsByAllowlist(got.Data, apiKey.Group.ModelAllowlist)
	} else if wallet, ok := batchImageStudioWalletContext(c); ok && wallet.group != nil {
		got.Data = filterBatchImageModelsByAllowlist(got.Data, wallet.group.ModelAllowlist)
	}
	if _, scoped := c.Get(mediaStudioPolicyContext); scoped {
		policy, err := loadMediaStudioPolicy(c)
		if err != nil {
			batchImageError(c, infraerrors.ServiceUnavailable("MEDIA_STUDIO_POLICY_UNAVAILABLE", "Image workspace settings are unavailable").WithCause(err))
			return
		}
		got.Data = policy.ImageCatalogue(got.Data)
	}
	body, err := json.Marshal(got)
	if err != nil {
		batchImageError(c, err)
		return
	}
	digest := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(digest[:]) + `"`
	c.Header("Cache-Control", "private, no-cache")
	c.Writer.Header().Add("Vary", "Authorization, X-API-Key-ID")
	c.Header("ETag", etag)
	for _, tag := range strings.Split(c.GetHeader("If-None-Match"), ",") {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "W/")) == etag {
			c.Status(http.StatusNotModified)
			return
		}
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// filterBatchImageModelsByAllowlist 按分组模型白名单过滤批量生图模型列表。
// 白名单未开启时原样返回。
func (h *BatchImageHandler) bundleModels(c *gin.Context, listing service.BundleBatchModelListing) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	result := service.BatchImagePublicModelsResponse{Object: "list", Data: []service.BatchImagePublicModel{}}
	for _, groupID := range listing.LeafGroups {
		owner.GroupID = &groupID
		models, err := h.service.ListModels(c.Request.Context(), owner)
		if err != nil {
			batchImageError(c, err)
			return
		}
		for _, model := range models.Data {
			if listing.Allows(groupID, model.ID) {
				result.Data = append(result.Data, model)
			}
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, result)
}

func filterBatchImageModelsByAllowlist(models []service.BatchImagePublicModel, allowlist service.GroupModelAllowlist) []service.BatchImagePublicModel {
	if !allowlist.Enabled {
		return models
	}
	filtered := make([]service.BatchImagePublicModel, 0, len(models))
	for _, model := range models {
		if allowlist.Allows(model.ID) {
			filtered = append(filtered, model)
		}
	}
	return filtered
}

func (h *BatchImageHandler) Items(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	got, err := h.service.ListItems(c.Request.Context(), owner, c.Param("id"), service.BatchImageItemsQuery{
		CustomIDs: c.QueryArray("custom_id"),
		Status:    c.Query("status"),
		Limit:     limit,
		Cursor:    c.Query("cursor"),
	})
	if err != nil {
		batchImageError(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (h *BatchImageHandler) Cancel(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	got, err := h.service.Cancel(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		batchImageError(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (h *BatchImageHandler) OpenItemContentForUser(ctx context.Context, userID int64, batchID, customID string, imageIndex int) (*service.BatchImageContentStream, error) {
	if h == nil || h.download == nil || userID <= 0 {
		return nil, service.ErrBatchImageDownloadFailed
	}
	owner := service.BatchImageOwner{UserID: userID, APIKeyID: 0}
	return h.download.OpenItemContent(ctx, owner, batchID, customID, imageIndex)
}

func (h *BatchImageHandler) ItemContent(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	imageIndex := 0
	if raw := c.Query("image_index"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			batchImageError(c, service.ErrBatchImageItemImageIndexOutOfRange)
			return
		}
		imageIndex = parsed
	}
	stream, err := h.download.OpenItemContent(c.Request.Context(), owner, c.Param("id"), c.Param("custom_id"), imageIndex)
	if err != nil {
		batchImageError(c, err)
		return
	}
	if stream.RedirectURL != "" {
		c.Header("Cache-Control", "private, no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Location", stream.RedirectURL)
		c.Status(http.StatusFound)
		h.markDownloadedBestEffort(c, owner)
		return
	}
	if stream.Reader == nil {
		batchImageError(c, service.ErrBatchImageDownloadFailed)
		return
	}
	defer func() { _ = stream.Reader.Close() }()

	c.Header("Content-Type", stream.ContentType)
	c.Header("Content-Disposition", service.BatchImageContentDispositionAttachment(stream.Filename))
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	if stream.ContentLength != nil && *stream.ContentLength >= 0 {
		c.Header("Content-Length", strconv.FormatInt(*stream.ContentLength, 10))
	}
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, stream.Reader); err != nil {
		return
	}
	h.markDownloadedBestEffort(c, owner)
}

func (h *BatchImageHandler) ItemContentURL(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	imageIndex := 0
	if raw := c.Query("image_index"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			batchImageError(c, service.ErrBatchImageItemImageIndexOutOfRange)
			return
		}
		imageIndex = parsed
	}
	var credentialExpiresAt *time.Time
	if !owner.StudioWallet {
		if apiKey, exists := middleware.GetAPIKeyFromContext(c); exists && apiKey != nil && apiKey.ExpiresAt != nil {
			exp := *apiKey.ExpiresAt
			credentialExpiresAt = &exp
		}
		if sub, exists := middleware.GetSubscriptionFromContext(c); exists && sub != nil && !sub.ExpiresAt.IsZero() {
			if credentialExpiresAt == nil || sub.ExpiresAt.Before(*credentialExpiresAt) {
				exp := sub.ExpiresAt
				credentialExpiresAt = &exp
			}
		}
	}
	result, err := h.download.PresignItemContent(c.Request.Context(), owner, c.Param("id"), c.Param("custom_id"), imageIndex, credentialExpiresAt)
	if err != nil {
		if errors.Is(err, context.Canceled) && c.Request.Context().Err() != nil {
			c.AbortWithStatus(499)
			return
		}
		batchImageError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.JSON(http.StatusOK, result)
}

func (h *BatchImageHandler) ResultFiles(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	result, err := h.download.ResultFiles(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		if errors.Is(err, context.Canceled) && c.Request.Context().Err() != nil {
			c.AbortWithStatus(499)
			return
		}
		batchImageError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.JSON(http.StatusOK, result)
	h.markDownloadedBestEffort(c, owner)
}

// markDownloadedBestEffort 在响应体已写出后标记下载状态；
// 此时无法再向客户端返回错误，失败只能记日志（不能静默丢弃）。
// 使用 WithoutCancel + 短超时避免客户端读完响应立即关闭连接导致的无害 context canceled 告警。
func (h *BatchImageHandler) markDownloadedBestEffort(c *gin.Context, owner service.BatchImageOwner) {
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 3*time.Second)
	defer cancel()
	if err := h.service.MarkDownloaded(markCtx, owner, c.Param("id")); err != nil {
		logger.L().Warn("batch_image.mark_downloaded_failed",
			zap.String("batch_id", c.Param("id")),
			zap.Error(err),
		)
	}
}

func (h *BatchImageHandler) Download(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	maxItems, _ := strconv.Atoi(c.Query("max_items"))

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", service.BatchImageContentDispositionAttachment(c.Param("id")+".zip"))
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	result, err := h.download.StreamZip(c.Request.Context(), owner, c.Param("id"), service.BatchImageZipOptions{
		Status:          c.Query("status"),
		MaxItems:        maxItems,
		IncludeManifest: true,
	}, c.Writer)
	if err != nil {
		if result == nil || !c.Writer.Written() {
			batchImageError(c, err)
		}
		return
	}
	h.markDownloadedBestEffort(c, owner)
}

func (h *BatchImageHandler) DeleteRecord(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	if err := h.service.DeleteRecord(c.Request.Context(), owner, c.Param("id")); err != nil {
		batchImageError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *BatchImageHandler) DeleteOutputs(c *gin.Context) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok {
		batchImageError(c, infraerrors.New(http.StatusUnauthorized, "API_KEY_REQUIRED", "API key is required"))
		return
	}
	got, err := h.cleanup.DeleteOutputsForOwner(c.Request.Context(), owner, c.Param("id"))
	if err != nil {
		batchImageError(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (h *BatchImageHandler) batchImageOwnerForRouting(c *gin.Context) (service.BatchImageOwner, bool, error) {
	owner, ok := batchImageOwnerFromContext(c)
	if !ok || owner.StudioWallet {
		return owner, ok, nil
	}
	if h == nil || h.walletSettings == nil || owner.GroupID == nil || *owner.GroupID <= 0 {
		return owner, true, nil
	}
	cfg, err := h.walletSettings.ImageStudioWalletConfig(c.Request.Context())
	if err != nil {
		return service.BatchImageOwner{}, false, infraerrors.ServiceUnavailable("IMAGE_STUDIO_WALLET_UNAVAILABLE", "Image wallet configuration is unavailable").WithCause(err)
	}
	if cfg.GroupID > 0 && *owner.GroupID == cfg.GroupID && len(cfg.AccountIDs) > 0 {
		owner.AggregatedWallet = true
		owner.StudioAccountIDs = cfg.AccountIDs
	}
	return owner, true, nil
}

func batchImageOwnerFromContext(c *gin.Context) (service.BatchImageOwner, bool) {
	if wallet, ok := batchImageStudioWalletContext(c); ok {
		return wallet.owner, true
	}
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.ID <= 0 || apiKey.UserID <= 0 {
		return service.BatchImageOwner{}, false
	}
	return service.BatchImageOwner{
		UserID:   apiKey.UserID,
		APIKeyID: apiKey.ID,
		GroupID:  apiKey.GroupID,
	}, true
}

func batchImageError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrBatchImageOutputDeleted) {
		markOpsExpectedBusinessError(c)
	}
	status := infraerrors.Code(err)
	code := infraerrors.Reason(err)
	message := infraerrors.Message(err)
	if err == nil {
		status = http.StatusInternalServerError
		code = "INTERNAL_ERROR"
		message = "internal error"
	}
	if status == 0 || (status == http.StatusInternalServerError && strings.TrimSpace(code) == "") {
		status = http.StatusInternalServerError
		code = "INTERNAL_ERROR"
		message = "internal error"
	}
	if errors.Is(err, service.ErrBatchImageJobNotFound) {
		status = http.StatusNotFound
		code = "BATCH_IMAGE_NOT_FOUND"
		message = "batch image job not found"
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"type":    "invalid_request_error",
			"code":    code,
			"message": message,
		},
	})
}
