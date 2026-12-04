package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const (
	defaultAggregatedGeminiAccountWaitTimeout = 30 * time.Second
	defaultAggregatedGeminiCallTimeout        = 180 * time.Second
)

// ServeAggregatedGeminiOpenAIImages serves OpenAI /v1/images/generations and
// /v1/images/edits requests for Gemini image models on the configured unified
// Image Studio group by forwarding directly to real-time Gemini generateContent
// accounts (10s-class latency) instead of the offline Vertex Batch queue.
func (h *GatewayHandler) ServeAggregatedGeminiOpenAIImages(
	c *gin.Context,
	apiKey *service.APIKey,
	walletCfg service.ImageStudioWalletConfig,
	parsed aggregatedOpenAIImageRequest,
	imageSize string,
	aspectRatio string,
) {
	if h == nil || h.gatewayService == nil || h.geminiCompatService == nil {
		writeOpenAIImagesCompatError(c, http.StatusServiceUnavailable, "api_error", "Gemini real-time image service is unavailable")
		return
	}
	if apiKey == nil || apiKey.User == nil {
		writeOpenAIImagesCompatError(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		authSubject = middleware2.AuthSubject{UserID: apiKey.UserID}
	}
	subscription, _ := middleware2.GetSubscriptionFromContext(c)

	n := parsed.N
	if n <= 0 {
		n = 1
	}
	imageSize = strings.ToUpper(strings.TrimSpace(imageSize))
	if imageSize == "" {
		imageSize = service.ImageBillingSize1K
	}
	aspectRatio = normalizeAggregatedGeminiAspectRatio(aspectRatio)

	geminiBody, err := buildAggregatedGeminiGenerateContentBody(parsed, imageSize, aspectRatio)
	if err != nil {
		writeOpenAIImagesCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	reqLog := logger.FromContext(c.Request.Context()).With(
		zap.String("component", "handler.gemini_openai_images_compat"),
		zap.Int64("user_id", authSubject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
		zap.String("model", parsed.Model),
	)

	// 1) Acquire user concurrency slot when configured.
	streamStarted := false
	if h.concurrencyHelper != nil && authSubject.UserID > 0 {
		userRelease, slotErr := h.concurrencyHelper.AcquireUserSlotWithWait(c, authSubject.UserID, authSubject.Concurrency, false, &streamStarted)
		if slotErr != nil {
			reqLog.Warn("gemini_openai_images.user_slot_failed", zap.Error(slotErr))
			writeOpenAIImagesCompatError(c, http.StatusTooManyRequests, "rate_limit_error", slotErr.Error())
			return
		}
		userRelease = wrapReleaseOnDone(c.Request.Context(), userRelease)
		if userRelease != nil {
			defer userRelease()
		}
	}

	// 2) Billing eligibility check & inflight balance reservation.
	quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
	if h.billingCacheService != nil {
		if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, quotaPlatform); err != nil {
			reqLog.Info("gemini_openai_images.billing_eligibility_failed", zap.Error(err))
			status, _, message, retryAfter := billingErrorDetails(err, c)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			writeOpenAIImagesCompatError(c, status, "billing_error", message)
			return
		}
		inflightRelease, err := reserveInflightBalance(
			c,
			h.billingCacheService,
			h.gatewayService,
			apiKey,
			subscription,
			service.InflightEstimateRequest{
				Model:     parsed.Model,
				BodyBytes: len(geminiBody),
				Kind:      service.InflightEstimateImage,
				Units:     n,
				ImageSize: imageSize,
			},
		)
		if err != nil {
			reqLog.Info("gemini_openai_images.inflight_reservation_rejected", zap.Error(err))
			status, _, message, retryAfter := billingErrorDetails(err)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			writeOpenAIImagesCompatError(c, status, "billing_error", message)
			return
		}
		defer inflightRelease()
	}

	// 3) Resolve compatible Gemini accounts from the unified group and wallet pool.
	allGeminiAccounts, err := h.gatewayService.ListSchedulableAccountsByGroupOrIDsAndPlatform(
		c.Request.Context(),
		apiKey.GroupID,
		walletCfg.AccountIDs,
		service.PlatformGemini,
	)
	if err != nil {
		reqLog.Error("gemini_openai_images.list_accounts_failed", zap.Error(err))
		writeOpenAIImagesCompatError(c, http.StatusServiceUnavailable, "api_error", "No available compatible accounts")
		return
	}
	compatible := make([]*service.Account, 0, len(allGeminiAccounts))
	for _, acc := range allGeminiAccounts {
		if acc != nil && acc.IsModelSupported(parsed.Model) {
			compatible = append(compatible, acc)
		}
	}
	if len(compatible) == 0 {
		writeOpenAIImagesCompatError(c, http.StatusServiceUnavailable, "api_error", "No available compatible accounts")
		return
	}

	pricingAt := timezone.Now()
	userAgent := c.GetHeader("User-Agent")
	clientIP := ip.GetClientIP(c)
	inboundEndpoint := GetInboundEndpoint(c)
	sessionID := service.ExtractClientSessionID(c)
	requestPayloadHash := service.HashUsageRequestPayload(geminiBody)

	// 4) Keepalive while waiting for real-time Vertex/Gemini generation.
	writerSizeBeforeKeepalive := service.OpenAIImagesJSONKeepaliveAdjustedWrittenSize(c)
	stopKeepalive := service.StartOpenAIImagesJSONKeepalive(c, defaultAggregatedOpenAIKeepalive)
	defer stopKeepalive()

	images := make([]map[string]string, 0, n)
	for len(images) < n {
		turnImages, account, forwardRes, statusCode, errType, errMsg := h.executeAggregatedGeminiImageTurn(
			c,
			compatible,
			parsed.Model,
			geminiBody,
			reqLog,
		)
		if errMsg != "" {
			if c.Request.Context().Err() != nil {
				stopKeepalive()
				return
			}
			stopKeepalive()
			writeAggregatedKeepaliveSafeError(c, statusCode, errType, errMsg, writerSizeBeforeKeepalive)
			return
		}

		// Record exact image usage for every completed upstream call.
		if forwardRes != nil && account != nil {
			resCopy := *forwardRes
			resCopy.ImageEndpoint = true
			resCopy.ImageCount = len(turnImages)
			resCopy.ImageSize = imageSize
			resCopy.ImageInputSize = imageSize
			if strings.TrimSpace(resCopy.Model) == "" {
				resCopy.Model = parsed.Model
			}
			upstreamEndpoint := "/v1beta/models/" + parsed.Model + ":generateContent"
			h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
				if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
					Result:             &resCopy,
					QuotaPlatform:      quotaPlatform,
					APIKey:             apiKey,
					User:               apiKey.User,
					Account:            account,
					Subscription:       subscription,
					PricingAt:          pricingAt,
					InboundEndpoint:    inboundEndpoint,
					UpstreamEndpoint:   upstreamEndpoint,
					UserAgent:          userAgent,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					APIKeyService:      h.apiKeyService,
					SessionID:          sessionID,
				}); err != nil {
					logger.L().With(
						zap.String("component", "handler.gemini_openai_images_compat"),
						zap.Int64("user_id", authSubject.UserID),
						zap.Int64("api_key_id", apiKey.ID),
						zap.Any("group_id", apiKey.GroupID),
						zap.String("model", parsed.Model),
						zap.Int64("account_id", account.ID),
					).Error("gemini_openai_images.record_usage_failed", zap.Error(err))
				}
			})
		}

		for _, img := range turnImages {
			images = append(images, formatAggregatedGeminiOpenAIImageItem(img, parsed.ResponseFormat))
			if len(images) >= n {
				break
			}
		}
	}

	stopKeepalive()
	payload, err := json.Marshal(map[string]any{
		"created": time.Now().Unix(),
		"data":    images,
	})
	if err != nil {
		writeAggregatedKeepaliveSafeError(c, http.StatusInternalServerError, "api_error", "failed to encode image response", writerSizeBeforeKeepalive)
		return
	}
	if !c.Writer.Written() {
		c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
		return
	}
	_, _ = c.Writer.Write(payload)
}

func (h *GatewayHandler) executeAggregatedGeminiImageTurn(
	c *gin.Context,
	candidates []*service.Account,
	model string,
	geminiBody []byte,
	reqLog *zap.Logger,
) (images []geminiExtractedImage, usedAccount *service.Account, forwardRes *service.ForwardResult, statusCode int, errType string, errMsg string) {
	lastStatus := http.StatusServiceUnavailable
	lastType := "upstream_error"
	lastMsg := "No available compatible accounts"

	for _, account := range candidates {
		if c.Request.Context().Err() != nil {
			return nil, nil, nil, 499, "request_canceled", "client canceled request"
		}
		if account == nil || !account.IsSchedulable() {
			continue
		}

		// Acquire per-account concurrency slot.
		var accountRelease func()
		if h.concurrencyHelper != nil {
			slotStarted := false
			release, slotErr := h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				account.Concurrency,
				defaultAggregatedGeminiAccountWaitTimeout,
				false,
				&slotStarted,
			)
			if slotErr != nil {
				reqLog.Warn("gemini_openai_images.account_slot_busy", zap.Int64("account_id", account.ID), zap.Error(slotErr))
				lastStatus = http.StatusTooManyRequests
				lastType = "rate_limit_error"
				lastMsg = "All compatible Gemini image accounts are currently busy"
				continue
			}
			accountRelease = wrapReleaseOnDone(c.Request.Context(), release)
		}

		callCtx, cancel := context.WithTimeout(c.Request.Context(), defaultAggregatedGeminiCallTimeout)
		callCtx, isTrustedExternalURL := service.WithGeminiExternalImageURLTracker(callCtx)
		rec := httptest.NewRecorder()
		subCtx := cloneGinContextForSubrequest(c, callCtx, rec)

		res, err := h.geminiCompatService.ForwardNative(callCtx, subCtx, account, model, "generateContent", false, geminiBody)
		cancel()
		if accountRelease != nil {
			accountRelease()
		}

		if err != nil {
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				reqLog.Warn("gemini_openai_images.upstream_failover",
					zap.Int64("account_id", account.ID),
					zap.Int("status_code", failoverErr.StatusCode),
					zap.Error(err),
				)
				if !failoverErr.RequestScopedTransient && (failoverErr.RetryableOnSameAccount || failoverErr.StatusCode == http.StatusTooManyRequests || failoverErr.StatusCode >= http.StatusInternalServerError) {
					h.gatewayService.TempUnscheduleRetryableError(c.Request.Context(), account.ID, failoverErr)
				}
				lastStatus = http.StatusBadGateway
				if failoverErr.StatusCode == http.StatusTooManyRequests {
					lastStatus = http.StatusTooManyRequests
					lastType = "rate_limit_error"
				} else {
					lastType = "upstream_error"
				}
				if msg := extractUpstreamErrorMessage(failoverErr.ResponseBody); msg != "" {
					lastMsg = msg
				} else {
					lastMsg = fmt.Sprintf("Gemini upstream error (%d)", failoverErr.StatusCode)
				}
				continue
			}

			// Non-failover upstream error (e.g. 400 invalid argument / safety rejection).
			code := rec.Code
			if code < 400 || code > 599 {
				code = http.StatusBadGateway
			}
			msg := extractUpstreamErrorMessage(rec.Body.Bytes())
			if msg == "" {
				msg = err.Error()
			}
			eType := "upstream_error"
			if code >= 400 && code < 500 {
				eType = "invalid_request_error"
			}
			return nil, nil, nil, code, eType, msg
		}

		rawResp := rec.Body.Bytes()
		extracted := extractGeminiGeneratedImages(rawResp, isTrustedExternalURL)
		if len(extracted) == 0 {
			msg := extractGeminiNoImageReason(rawResp)
			if msg == "" {
				msg = "Gemini returned no image output for this prompt"
			}
			return nil, nil, nil, http.StatusBadGateway, "upstream_error", msg
		}

		return extracted, account, res, http.StatusOK, "", ""
	}

	return nil, nil, nil, lastStatus, lastType, lastMsg
}

func cloneGinContextForSubrequest(parent *gin.Context, ctx context.Context, rec *httptest.ResponseRecorder) *gin.Context {
	subCtx, _ := gin.CreateTestContext(rec)
	if parent != nil && parent.Request != nil {
		subCtx.Request = parent.Request.Clone(ctx)
	} else {
		subCtx.Request, _ = http.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
	}
	if parent != nil && len(parent.Keys) > 0 {
		subCtx.Keys = make(map[string]any, len(parent.Keys))
		for k, v := range parent.Keys {
			subCtx.Keys[k] = v
		}
	}
	return subCtx
}

func buildAggregatedGeminiGenerateContentBody(
	parsed aggregatedOpenAIImageRequest,
	imageSize string,
	aspectRatio string,
) ([]byte, error) {
	prompt := strings.TrimSpace(parsed.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	parts := make([]map[string]any, 0, 1+len(parsed.References))
	parts = append(parts, map[string]any{"text": prompt})
	for _, ref := range parsed.References {
		if len(ref.Data) == 0 {
			continue
		}
		mimeType := strings.TrimSpace(ref.MimeType)
		if mimeType == "" {
			mimeType = "image/png"
		}
		parts = append(parts, map[string]any{
			"inlineData": map[string]any{
				"mimeType": mimeType,
				"data":     base64.StdEncoding.EncodeToString(ref.Data),
			},
		})
	}

	genCfg := map[string]any{
		"responseModalities": []string{"TEXT", "IMAGE"},
	}
	imageCfg := map[string]any{}
	if aspectRatio != "" {
		imageCfg["aspectRatio"] = aspectRatio
	}
	if imageSize != "" {
		imageCfg["imageSize"] = imageSize
	}
	if len(imageCfg) > 0 {
		genCfg["imageConfig"] = imageCfg
	}

	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": parts,
			},
		},
		"generationConfig": genCfg,
	}
	return json.Marshal(payload)
}

func resolveAggregatedGeminiAspectRatio(openAISize, explicitRatio string) string {
	if r := normalizeAggregatedGeminiAspectRatio(explicitRatio); r != "" {
		return r
	}
	if w, h, ok := parseWxHSize(openAISize); ok {
		return normalizeAggregatedGeminiAspectRatio(nearestCommonAspectRatio(w, h))
	}
	return ""
}

func normalizeAggregatedGeminiAspectRatio(raw string) string {
	ratio := strings.TrimSpace(raw)
	switch ratio {
	case "1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9":
		return ratio
	default:
		return ""
	}
}

type geminiExtractedImage struct {
	Base64   string
	URL      string
	MimeType string
}

func isSafeGeminiImageOutputURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 8192 {
		return false
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Opaque != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if parsedIP := net.ParseIP(host); parsedIP != nil {
		if parsedIP.IsLoopback() || parsedIP.IsPrivate() || parsedIP.IsLinkLocalUnicast() || parsedIP.IsLinkLocalMulticast() || parsedIP.IsUnspecified() || parsedIP.IsMulticast() {
			return false
		}
	}
	return true
}

func formatAggregatedGeminiOpenAIImageItem(img geminiExtractedImage, responseFormat string) map[string]string {
	if img.URL != "" {
		return map[string]string{"url": img.URL}
	}
	if strings.EqualFold(strings.TrimSpace(responseFormat), "url") {
		mimeType := strings.TrimSpace(img.MimeType)
		if mimeType == "" {
			mimeType = "image/png"
		}
		return map[string]string{"url": "data:" + mimeType + ";base64," + img.Base64}
	}
	return map[string]string{"b64_json": img.Base64}
}

// extractGeminiGeneratedImages extracts final generated image outputs (either
// inline base64 or safe externalized HTTPS fileData URLs proven to have been
// written by our image storage rewriter during this call) from a Gemini
// generateContent response, strictly skipping thinking draft images marked
// with "thought": true.
func extractGeminiGeneratedImages(payload []byte, isTrustedExternalURL func(string) bool) []geminiExtractedImage {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return nil
	}
	var out []geminiExtractedImage
	gjson.GetBytes(payload, "candidates").ForEach(func(_, candidate gjson.Result) bool {
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			if part.Get("thought").Bool() {
				return true
			}
			matchedInline := false
			for _, key := range []string{"inlineData", "inline_data"} {
				img := part.Get(key)
				if !img.Exists() || !img.IsObject() {
					continue
				}
				mimeType := strings.ToLower(strings.TrimSpace(img.Get("mimeType").String()))
				if mimeType == "" {
					mimeType = strings.ToLower(strings.TrimSpace(img.Get("mime_type").String()))
				}
				if !strings.HasPrefix(mimeType, "image/") {
					continue
				}
				data := strings.TrimSpace(img.Get("data").String())
				if data != "" {
					out = append(out, geminiExtractedImage{Base64: data, MimeType: mimeType})
					matchedInline = true
					break
				}
			}
			if matchedInline {
				return true
			}
			for _, key := range []string{"fileData", "file_data"} {
				file := part.Get(key)
				if !file.Exists() || !file.IsObject() {
					continue
				}
				mimeType := strings.ToLower(strings.TrimSpace(file.Get("mimeType").String()))
				if mimeType == "" {
					mimeType = strings.ToLower(strings.TrimSpace(file.Get("mime_type").String()))
				}
				if !strings.HasPrefix(mimeType, "image/") {
					continue
				}
				uri := strings.TrimSpace(file.Get("fileUri").String())
				if uri == "" {
					uri = strings.TrimSpace(file.Get("file_uri").String())
				}
				if isTrustedExternalURL != nil && isTrustedExternalURL(uri) && isSafeGeminiImageOutputURL(uri) {
					out = append(out, geminiExtractedImage{URL: uri, MimeType: mimeType})
					break
				}
			}
			return true
		})
		return true
	})
	return out
}

func extractUpstreamErrorMessage(payload []byte) string {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return strings.TrimSpace(string(payload))
	}
	for _, path := range []string{"error.message", "message"} {
		if msg := strings.TrimSpace(gjson.GetBytes(payload, path).String()); msg != "" {
			return msg
		}
	}
	return ""
}

func extractGeminiNoImageReason(payload []byte) string {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return ""
	}
	if reason := strings.TrimSpace(gjson.GetBytes(payload, "promptFeedback.blockReason").String()); reason != "" {
		return fmt.Sprintf("image generation blocked by safety filter (%s)", reason)
	}
	if reason := strings.TrimSpace(gjson.GetBytes(payload, "candidates.0.finishReason").String()); reason != "" && !strings.EqualFold(reason, "STOP") {
		return fmt.Sprintf("image generation stopped without image output (%s)", reason)
	}
	var textParts []string
	gjson.GetBytes(payload, "candidates.0.content.parts").ForEach(func(_, part gjson.Result) bool {
		if part.Get("thought").Bool() {
			return true
		}
		if t := strings.TrimSpace(part.Get("text").String()); t != "" {
			textParts = append(textParts, t)
		}
		return true
	})
	if len(textParts) > 0 {
		msg := strings.Join(textParts, " ")
		if len(msg) > 240 {
			msg = msg[:240] + "..."
		}
		return "Gemini did not return an image: " + msg
	}
	return ""
}
