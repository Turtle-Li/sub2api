package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	defaultAggregatedOpenAISyncPollInterval = 1500 * time.Millisecond
	defaultAggregatedOpenAISyncPollTimeout  = 240 * time.Second
	defaultAggregatedOpenAIKeepalive        = 15 * time.Second
	maxAggregatedOpenAIInlineUploadBytes    = 20 << 20
	maxAggregatedOpenAIOutputImageBytes     = 50 << 20
	maxAggregatedOpenAIOutputs              = 10
)

type aggregatedOpenAIImageRequest struct {
	Model             string
	Prompt            string
	N                 int
	Size              string
	ExplicitImageSize string
	ExplicitRatio     string
	ResponseFormat    string
	Stream            bool
	References        []service.BatchImageReferenceInput
}

// AggregatedWalletModelIDs returns the deduplicated model IDs served by the
// configured Image Studio unified group for GET /v1/models listings.
func (h *BatchImageHandler) AggregatedWalletModelIDs(ctx context.Context, apiKey *service.APIKey) ([]string, bool) {
	if h == nil || h.service == nil || h.walletSettings == nil || apiKey == nil || apiKey.GroupID == nil || *apiKey.GroupID <= 0 || apiKey.Group == nil {
		return nil, false
	}
	cfg, err := h.walletSettings.ImageStudioWalletConfig(ctx)
	if err != nil || cfg.GroupID <= 0 || *apiKey.GroupID != cfg.GroupID || len(cfg.AccountIDs) == 0 {
		return nil, false
	}
	owner := service.BatchImageOwner{
		UserID:           apiKey.UserID,
		APIKeyID:         apiKey.ID,
		GroupID:          apiKey.GroupID,
		AggregatedWallet: true,
		StudioAccountIDs: cfg.AccountIDs,
	}
	catalog, err := h.service.ListModels(ctx, owner)
	if err != nil || catalog == nil {
		return nil, true
	}
	ids := make([]string, 0, len(catalog.Data))
	seen := make(map[string]struct{}, len(catalog.Data))
	for _, item := range catalog.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, true
}

// AggregatedOpenAIImagesMiddleware adapts OpenAI /v1/images/generations and
// /v1/images/edits requests for regular API keys bound to the configured Image
// Studio unified group:
//   - OpenAI GPT Image and Muse models inherit the wallet account pool via
//     context and continue down their native real-time handlers.
//   - Cross-platform batch-backed models (Wan, Seedream, Gemini, WorkBuddy
//     Hunyuan) are transparently executed through BatchImagePublicService and
//     returned as a standard OpenAI Images JSON response.
func (h *BatchImageHandler) AggregatedOpenAIImagesMiddleware(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if h == nil || h.walletSettings == nil {
			next(c)
			return
		}
		apiKey, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || apiKey == nil || apiKey.GroupID == nil || *apiKey.GroupID <= 0 || apiKey.Group == nil {
			next(c)
			return
		}
		cfg, err := h.walletSettings.ImageStudioWalletConfig(c.Request.Context())
		if err != nil || cfg.GroupID <= 0 || *apiKey.GroupID != cfg.GroupID || len(cfg.AccountIDs) == 0 {
			next(c)
			return
		}

		// Attach wallet pool to context so native OpenAI Images, Async Images,
		// and Muse Images handlers can schedule accounts from image_studio_wallet.
		c.Request = c.Request.WithContext(service.WithOpenAIImageWalletAccounts(c.Request.Context(), cfg.GroupID, cfg.AccountIDs))

		// Keep /async endpoints on their native async pipeline.
		if strings.HasSuffix(c.FullPath(), "/async") || ((h.service == nil || h.download == nil) && h.geminiRealtimeImages == nil) {
			next(c)
			return
		}

		body, readErr := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if readErr != nil {
			if middleware.RejectRequestBodyMemoryOverload(c, readErr) {
				return
			}
			failure := pkghttputil.DescribeRequestBodyReadFailure(c.Request, readErr)
			writeOpenAIImagesCompatError(c, failure.Status, "invalid_request_error", failure.Message)
			return
		}
		requestmodel.ResetRequestBody(c.Request, body)

		models := requestmodel.FromBodyCandidates(c.FullPath(), c.GetHeader("Content-Type"), body)
		if len(models) == 0 {
			next(c)
			return
		}
		model := strings.TrimSpace(models[0])
		if !service.IsBatchImageBridgeOrCrossPlatformModel(model) {
			next(c)
			return
		}
		h.serveAggregatedOpenAIImages(c, apiKey, cfg, body)
	}
}

func (h *BatchImageHandler) serveAggregatedOpenAIImages(
	c *gin.Context,
	apiKey *service.APIKey,
	walletCfg service.ImageStudioWalletConfig,
	body []byte,
) {
	if !service.GroupAllowsImageGeneration(apiKey.Group) {
		writeOpenAIImagesCompatError(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}

	parsed, err := parseAggregatedOpenAIImageRequest(c.GetHeader("Content-Type"), body)
	if err != nil {
		writeOpenAIImagesCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if parsed.Stream {
		writeOpenAIImagesCompatError(c, http.StatusBadRequest, "invalid_request_error", "streaming is not supported for this image model; omit stream or set stream=false")
		return
	}
	isRealtimeGemini := service.IsGeminiImageModel(parsed.Model) && h.geminiRealtimeImages != nil
	if apiKey.IsTeamCredential() && (!isRealtimeGemini || parsed.N > 1) {
		if apiKey.BundleDecision != nil {
			writeOpenAIImagesCompatError(c, http.StatusForbidden, "TEAM_ASYNC_MEDIA_NOT_SUPPORTED", "团队 API Key 不支持批量或异步生图。")
			return
		}
		writeOpenAIImagesCompatError(c, http.StatusForbidden, "TEAM_ENDPOINT_NOT_SUPPORTED", "团队 API Key 不支持批量或异步生图。")
		return
	}
	if parsed.ResponseFormat != "" && parsed.ResponseFormat != "b64_json" && (!isRealtimeGemini || parsed.ResponseFormat != "url") {
		msg := "response_format must be b64_json for this image model"
		if isRealtimeGemini {
			msg = "response_format must be b64_json or url"
		}
		writeOpenAIImagesCompatError(c, http.StatusBadRequest, "invalid_request_error", msg)
		return
	}
	if strings.TrimSpace(parsed.Prompt) == "" {
		writeOpenAIImagesCompatError(c, http.StatusBadRequest, "invalid_request_error", "prompt is required")
		return
	}
	if !apiKey.Group.ModelAllowlist.Allows(parsed.Model) {
		writeOpenAIImagesCompatError(c, http.StatusNotFound, "model_not_found", fmt.Sprintf("Model %q is not available for this group", parsed.Model))
		return
	}

	policy, err := loadMediaStudioPolicy(c)
	if err != nil {
		writeOpenAIImagesCompatError(c, http.StatusServiceUnavailable, "api_error", "Image workspace settings are unavailable")
		return
	}
	if policy.Model(service.MediaStudioImage, parsed.Model).Disabled {
		writeOpenAIImagesCompatError(c, http.StatusForbidden, "permission_error", "This image model is currently disabled")
		return
	}

	var caps *service.BatchImageModelCapabilities
	if h.service != nil {
		caps = h.service.ModelCapabilities(parsed.Model)
	}
	imageSize, aspectRatio, err := mapOpenAIImageSizeToBatchSpec(parsed.Size, parsed.ExplicitImageSize, parsed.ExplicitRatio, caps)
	if err != nil {
		writeOpenAIImagesCompatError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	// Gemini image models on OpenAI /v1/images/generations and /v1/images/edits
	// execute directly via real-time Gemini generateContent (10s-class latency)
	// rather than waiting on the offline Vertex Batch queue.
	if isRealtimeGemini {
		geminiAspectRatio := resolveAggregatedGeminiAspectRatio(parsed.Size, parsed.ExplicitRatio)
		auditReq, _ := buildAggregatedBatchSubmitRequest(parsed, imageSize, geminiAspectRatio)
		if !h.checkSecurityAuditBeforeSubmit(c, &auditReq) {
			return
		}
		h.geminiRealtimeImages(c, apiKey, walletCfg, parsed, imageSize, geminiAspectRatio)
		return
	}
	if h.service == nil || h.download == nil {
		writeOpenAIImagesCompatError(c, http.StatusServiceUnavailable, "api_error", "Image generation service is unavailable")
		return
	}

	submitReq, customIDs := buildAggregatedBatchSubmitRequest(parsed, imageSize, aspectRatio)
	if err := h.service.ValidateSubmitRequest(submitReq); err != nil {
		batchImageError(c, err)
		return
	}

	owner := service.BatchImageOwner{
		UserID:           apiKey.UserID,
		APIKeyID:         apiKey.ID,
		GroupID:          apiKey.GroupID,
		AggregatedWallet: true,
		StudioAccountIDs: walletCfg.AccountIDs,
	}
	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idempotencyKey != "" {
		replayed, replayErr := h.service.FindIdempotentSubmit(c.Request.Context(), owner, submitReq, idempotencyKey)
		if replayErr != nil {
			batchImageError(c, replayErr)
			return
		}
		if replayed != nil {
			h.awaitAndWriteAggregatedOpenAIImages(c, owner, replayed, customIDs)
			return
		}
	}

	if !h.checkSecurityAuditBeforeSubmit(c, &submitReq) {
		return
	}
	if sessionID := service.ExtractClientSessionID(c); sessionID != "" {
		submitReq.SessionID = &sessionID
	}

	job, err := h.service.Submit(c.Request.Context(), owner, submitReq, idempotencyKey)
	if err != nil {
		var modBlocked *accountModerationBlockedError
		if errors.As(err, &modBlocked) && h.openAI != nil {
			h.openAI.openAISecurityAuditError(c, modBlocked.decision)
			return
		}
		batchImageError(c, err)
		return
	}
	h.awaitAndWriteAggregatedOpenAIImages(c, owner, job, customIDs)
}

func (h *BatchImageHandler) awaitAndWriteAggregatedOpenAIImages(
	c *gin.Context,
	owner service.BatchImageOwner,
	job *service.BatchImagePublicBatch,
	customIDs []string,
) {
	if job == nil || strings.TrimSpace(job.ID) == "" {
		writeOpenAIImagesCompatError(c, http.StatusBadGateway, "upstream_error", "image generation job was not created")
		return
	}
	c.Header("X-Sub2-Batch-ID", job.ID)

	pollInterval := h.syncPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultAggregatedOpenAISyncPollInterval
	}
	pollTimeout := h.syncPollTimeout
	if pollTimeout <= 0 {
		pollTimeout = defaultAggregatedOpenAISyncPollTimeout
	}
	keepaliveInterval := defaultAggregatedOpenAIKeepalive
	if pollTimeout < keepaliveInterval {
		keepaliveInterval = 0
	}

	writerSizeBeforeKeepalive := service.OpenAIImagesJSONKeepaliveAdjustedWrittenSize(c)
	stopKeepalive := service.StartOpenAIImagesJSONKeepalive(c, keepaliveInterval)
	defer stopKeepalive()

	ctx, cancel := context.WithTimeout(c.Request.Context(), pollTimeout)
	defer cancel()

	current := job
	for {
		switch current.Status {
		case service.BatchImageJobStatusCompleted:
			stopKeepalive()
			h.writeAggregatedOpenAIImagesSuccess(c, owner, current.ID, customIDs, writerSizeBeforeKeepalive)
			return
		case service.BatchImageJobStatusFailed, service.BatchImageJobStatusCancelled, service.BatchImageJobStatusOutputDeleted, "expired":
			stopKeepalive()
			msg := "image generation failed"
			if current.Error != nil && strings.TrimSpace(current.Error.Message) != "" {
				msg = strings.TrimSpace(current.Error.Message)
			}
			writeAggregatedKeepaliveSafeError(c, http.StatusBadGateway, "upstream_error", msg, writerSizeBeforeKeepalive)
			return
		}

		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			stopKeepalive()
			if c.Request.Context().Err() != nil {
				return
			}
			msg := fmt.Sprintf("image generation is still running asynchronously (batch_id=%s); poll GET /v1/images/batches/%s or use POST /v1/images/batches directly", job.ID, job.ID)
			writeAggregatedKeepaliveSafeError(c, http.StatusGatewayTimeout, "timeout_error", msg, writerSizeBeforeKeepalive)
			return
		case <-timer.C:
		}

		nextJob, err := h.service.Get(ctx, owner, job.ID)
		if err != nil {
			if ctx.Err() != nil {
				stopKeepalive()
				if c.Request.Context().Err() != nil {
					return
				}
				msg := fmt.Sprintf("image generation is still running asynchronously (batch_id=%s); poll GET /v1/images/batches/%s or use POST /v1/images/batches directly", job.ID, job.ID)
				writeAggregatedKeepaliveSafeError(c, http.StatusGatewayTimeout, "timeout_error", msg, writerSizeBeforeKeepalive)
				return
			}
			continue
		}
		if nextJob != nil {
			current = nextJob
		}
	}
}

func (h *BatchImageHandler) writeAggregatedOpenAIImagesSuccess(
	c *gin.Context,
	owner service.BatchImageOwner,
	batchID string,
	customIDs []string,
	writerSizeBeforeKeepalive int,
) {
	data := make([]map[string]string, 0, len(customIDs))
	for _, customID := range customIDs {
		stream, err := h.download.OpenItemContent(c.Request.Context(), owner, batchID, customID, 0)
		if err != nil {
			continue
		}
		if stream == nil || stream.Reader == nil {
			continue
		}
		raw, readErr := readLimitedAll(stream.Reader, maxAggregatedOpenAIOutputImageBytes)
		_ = stream.Reader.Close()
		if readErr != nil || len(raw) == 0 {
			continue
		}
		data = append(data, map[string]string{
			"b64_json": base64.StdEncoding.EncodeToString(raw),
		})
	}
	if len(data) == 0 {
		writeAggregatedKeepaliveSafeError(c, http.StatusBadGateway, "upstream_error", "image generation completed without downloadable output", writerSizeBeforeKeepalive)
		return
	}

	payload, err := json.Marshal(map[string]any{
		"created": time.Now().Unix(),
		"data":    data,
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

func writeAggregatedKeepaliveSafeError(c *gin.Context, status int, errType, message string, writerSizeBeforeKeepalive int) {
	if c.Writer.Written() || service.OpenAIImagesJSONKeepaliveAdjustedWrittenSize(c) > writerSizeBeforeKeepalive {
		payload, _ := json.Marshal(gin.H{
			"error": gin.H{
				"type":    errType,
				"message": message,
			},
		})
		_, _ = c.Writer.Write(payload)
		return
	}
	writeOpenAIImagesCompatError(c, status, errType, message)
}

func writeOpenAIImagesCompatError(c *gin.Context, status int, errType, message string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

func readLimitedAll(r io.Reader, limit int64) ([]byte, error) {
	lr := io.LimitReader(r, limit+1)
	raw, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("image exceeds maximum size")
	}
	return raw, nil
}

func parseAggregatedOpenAIImageRequest(contentType string, body []byte) (aggregatedOpenAIImageRequest, error) {
	req := aggregatedOpenAIImageRequest{N: 1}
	mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err == nil && strings.EqualFold(mediaType, "multipart/form-data") {
		boundary := strings.TrimSpace(params["boundary"])
		if boundary == "" {
			return req, fmt.Errorf("missing multipart boundary")
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		refIndex := 0
		for {
			part, nextErr := mr.NextPart()
			if errors.Is(nextErr, io.EOF) {
				break
			}
			if nextErr != nil {
				return req, fmt.Errorf("failed to parse multipart request")
			}
			field := strings.TrimSpace(part.FormName())
			filename := strings.TrimSpace(part.FileName())
			partData, readErr := readLimitedAll(part, maxAggregatedOpenAIInlineUploadBytes)
			_ = part.Close()
			if readErr != nil {
				return req, fmt.Errorf("uploaded image exceeds 20MB limit")
			}
			if filename != "" || field == "image" || field == "image[]" {
				if len(partData) == 0 {
					continue
				}
				mimeType := normalizeAggregatedImageMIME(part.Header.Get("Content-Type"), partData)
				if mimeType == "" {
					return req, fmt.Errorf("unsupported reference image format; use PNG, JPEG, or WebP")
				}
				refIndex++
				req.References = append(req.References, service.BatchImageReferenceInput{
					ID:       fmt.Sprintf("ref-%d", refIndex),
					MimeType: mimeType,
					Data:     partData,
				})
				continue
			}
			val := strings.TrimSpace(string(partData))
			switch field {
			case "model":
				req.Model = val
			case "prompt":
				req.Prompt = val
			case "n":
				if val != "" {
					n, convErr := strconv.Atoi(val)
					if convErr != nil || n <= 0 || n > maxAggregatedOpenAIOutputs {
						return req, fmt.Errorf("n must be between 1 and %d", maxAggregatedOpenAIOutputs)
					}
					req.N = n
				}
			case "size":
				req.Size = val
			case "image_size":
				req.ExplicitImageSize = val
			case "aspect_ratio":
				req.ExplicitRatio = val
			case "response_format":
				req.ResponseFormat = strings.ToLower(val)
			case "stream":
				req.Stream = strings.EqualFold(val, "true") || val == "1"
			}
		}
		return req, nil
	}

	if len(body) == 0 || !gjson.ValidBytes(body) {
		return req, fmt.Errorf("failed to parse request body")
	}
	req.Model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
	req.Prompt = gjson.GetBytes(body, "prompt").String()
	req.Size = strings.TrimSpace(gjson.GetBytes(body, "size").String())
	req.ExplicitImageSize = strings.TrimSpace(gjson.GetBytes(body, "image_size").String())
	req.ExplicitRatio = strings.TrimSpace(gjson.GetBytes(body, "aspect_ratio").String())
	req.ResponseFormat = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "response_format").String()))
	if streamRes := gjson.GetBytes(body, "stream"); streamRes.Exists() {
		req.Stream = streamRes.Bool()
	}
	if nRes := gjson.GetBytes(body, "n"); nRes.Exists() {
		if nRes.Type != gjson.Number {
			return req, fmt.Errorf("invalid n field type")
		}
		n := int(nRes.Int())
		if n <= 0 || n > maxAggregatedOpenAIOutputs {
			return req, fmt.Errorf("n must be between 1 and %d", maxAggregatedOpenAIOutputs)
		}
		req.N = n
	}

	// Optional JSON reference images (OpenAI /v1/images/edits JSON style: images[].image_url).
	if images := gjson.GetBytes(body, "images"); images.Exists() && images.IsArray() {
		for idx, item := range images.Array() {
			imgURL := strings.TrimSpace(item.Get("image_url").String())
			if imgURL == "" {
				continue
			}
			ref, parseErr := parseDataURLReference(fmt.Sprintf("ref-%d", idx+1), imgURL)
			if parseErr != nil {
				return req, parseErr
			}
			req.References = append(req.References, ref)
		}
	} else if singleImg := strings.TrimSpace(gjson.GetBytes(body, "image").String()); strings.HasPrefix(singleImg, "data:") {
		ref, parseErr := parseDataURLReference("ref-1", singleImg)
		if parseErr != nil {
			return req, parseErr
		}
		req.References = append(req.References, ref)
	}
	return req, nil
}

func parseDataURLReference(id, raw string) (service.BatchImageReferenceInput, error) {
	if !strings.HasPrefix(raw, "data:") {
		return service.BatchImageReferenceInput{}, fmt.Errorf("only base64 data URLs or multipart image uploads are supported for edits on this model")
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return service.BatchImageReferenceInput{}, fmt.Errorf("invalid image data URL")
	}
	meta := raw[len("data:"):comma]
	if !strings.Contains(strings.ToLower(meta), ";base64") {
		return service.BatchImageReferenceInput{}, fmt.Errorf("image data URL must be base64-encoded")
	}
	mimePart := strings.TrimSpace(strings.Split(meta, ";")[0])
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw[comma+1:]))
	if err != nil || len(decoded) == 0 {
		return service.BatchImageReferenceInput{}, fmt.Errorf("invalid base64 image payload")
	}
	if int64(len(decoded)) > maxAggregatedOpenAIInlineUploadBytes {
		return service.BatchImageReferenceInput{}, fmt.Errorf("reference image exceeds 20MB limit")
	}
	mimeType := normalizeAggregatedImageMIME(mimePart, decoded)
	if mimeType == "" {
		return service.BatchImageReferenceInput{}, fmt.Errorf("unsupported reference image format; use PNG, JPEG, or WebP")
	}
	return service.BatchImageReferenceInput{
		ID:       id,
		MimeType: mimeType,
		Data:     decoded,
	}, nil
}

func normalizeAggregatedImageMIME(headerMime string, data []byte) string {
	candidates := []string{strings.ToLower(strings.TrimSpace(strings.Split(headerMime, ";")[0]))}
	if len(data) > 0 {
		candidates = append(candidates, strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0])))
	}
	for _, mt := range candidates {
		switch mt {
		case "image/png", "image/jpeg", "image/webp":
			return mt
		case "image/jpg":
			return "image/jpeg"
		}
	}
	return ""
}

func mapOpenAIImageSizeToBatchSpec(
	openAISize string,
	explicitImageSize string,
	explicitAspectRatio string,
	caps *service.BatchImageModelCapabilities,
) (string, string, error) {
	derivedSize := ""
	derivedRatio := ""
	openAISize = strings.TrimSpace(openAISize)
	if openAISize != "" && !strings.EqualFold(openAISize, "auto") {
		upper := strings.ToUpper(openAISize)
		switch upper {
		case "1K", "2K", "4K":
			derivedSize = upper
		default:
			if w, h, ok := parseWxHSize(openAISize); ok {
				maxDim := max(w, h)
				switch {
				case maxDim > 2560:
					derivedSize = "4K"
				case maxDim > 1536:
					derivedSize = "2K"
				default:
					derivedSize = "1K"
				}
				derivedRatio = nearestCommonAspectRatio(w, h)
			}
		}
	}

	imageSize := strings.ToUpper(strings.TrimSpace(explicitImageSize))
	hasExplicitTier := imageSize != ""
	if imageSize == "" {
		imageSize = derivedSize
	}
	aspectRatio := strings.TrimSpace(explicitAspectRatio)
	if aspectRatio == "" {
		aspectRatio = derivedRatio
	}

	if caps == nil {
		if imageSize == "" {
			imageSize = "1K"
		}
		return imageSize, aspectRatio, nil
	}

	// Reconcile image_size with model capabilities.
	if imageSize == "" {
		imageSize = caps.DefaultImageSize
		if imageSize == "" && len(caps.ImageSizes) > 0 {
			imageSize = caps.ImageSizes[0]
		}
		if imageSize == "" {
			imageSize = "1K"
		}
	} else if len(caps.ImageSizes) > 0 && !slices.Contains(caps.ImageSizes, imageSize) {
		if hasExplicitTier {
			return "", "", fmt.Errorf("image_size %q is not supported by this model (supported: %s)", imageSize, strings.Join(caps.ImageSizes, ", "))
		}
		// Standard OpenAI sizes like "1024x1024" default to 1K; models whose
		// minimum native tier is 2K (e.g. seedream-5-0-lite) promote cleanly to
		// their default tier instead of failing OpenAI SDK callers.
		if caps.DefaultImageSize != "" && slices.Contains(caps.ImageSizes, caps.DefaultImageSize) {
			imageSize = caps.DefaultImageSize
		} else {
			imageSize = caps.ImageSizes[0]
		}
	}

	// Reconcile aspect_ratio with model capabilities.
	if len(caps.AspectRatios) == 0 {
		// Models with empty advertised aspect ratios (e.g. Hunyuan / Gemini 1K)
		// expect an empty aspect_ratio unless explicitly supported.
		if caps.DefaultAspectRatio == "" {
			aspectRatio = ""
		}
	} else {
		if aspectRatio == "" {
			aspectRatio = caps.DefaultAspectRatio
			if aspectRatio == "" {
				aspectRatio = caps.AspectRatios[0]
			}
		} else if !slices.Contains(caps.AspectRatios, aspectRatio) {
			aspectRatio = pickClosestAllowedAspectRatio(aspectRatio, caps.AspectRatios, caps.DefaultAspectRatio)
		}
	}

	return imageSize, aspectRatio, nil
}

func parseWxHSize(raw string) (int, int, bool) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	parts := strings.Split(lower, "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func nearestCommonAspectRatio(w, h int) string {
	type candidate struct {
		label string
		val   float64
	}
	options := []candidate{
		{"1:1", 1.0},
		{"3:2", 3.0 / 2.0},
		{"2:3", 2.0 / 3.0},
		{"4:3", 4.0 / 3.0},
		{"3:4", 3.0 / 4.0},
		{"16:9", 16.0 / 9.0},
		{"9:16", 9.0 / 16.0},
	}
	target := float64(w) / float64(h)
	best := "1:1"
	bestDiff := math.MaxFloat64
	for _, opt := range options {
		diff := math.Abs(opt.val - target)
		if diff < bestDiff {
			bestDiff = diff
			best = opt.label
		}
	}
	return best
}

func pickClosestAllowedAspectRatio(requested string, allowed []string, fallback string) string {
	reqVal, ok := parseAspectRatioValue(requested)
	if !ok {
		if fallback != "" && slices.Contains(allowed, fallback) {
			return fallback
		}
		return allowed[0]
	}
	best := allowed[0]
	bestDiff := math.MaxFloat64
	for _, ratio := range allowed {
		val, valid := parseAspectRatioValue(ratio)
		if !valid {
			continue
		}
		diff := math.Abs(val - reqVal)
		if diff < bestDiff {
			bestDiff = diff
			best = ratio
		}
	}
	return best
}

func parseAspectRatioValue(ratio string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(ratio), ":")
	if len(parts) != 2 {
		return 0, false
	}
	a, errA := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	b, errB := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if errA != nil || errB != nil || a <= 0 || b <= 0 {
		return 0, false
	}
	return a / b, true
}

func buildAggregatedBatchSubmitRequest(
	parsed aggregatedOpenAIImageRequest,
	imageSize string,
	aspectRatio string,
) (service.BatchImageSubmitRequest, []string) {
	n := parsed.N
	if n <= 0 {
		n = 1
	}
	req := service.BatchImageSubmitRequest{
		Model:       parsed.Model,
		ImageSize:   imageSize,
		AspectRatio: aspectRatio,
		Items:       make([]service.BatchImageSubmitItem, 0, n),
	}
	customIDs := make([]string, 0, n)

	var itemRefs []service.BatchImageReferenceInput
	if len(parsed.References) > 0 {
		if n > 1 {
			req.SharedReferenceImages = make([]service.BatchImageSharedReferenceInput, 0, len(parsed.References))
			itemRefs = make([]service.BatchImageReferenceInput, 0, len(parsed.References))
			for idx, ref := range parsed.References {
				sharedID := ref.ID
				if sharedID == "" {
					sharedID = fmt.Sprintf("ref-%d", idx+1)
				}
				req.SharedReferenceImages = append(req.SharedReferenceImages, service.BatchImageSharedReferenceInput{
					SharedReferenceID: sharedID,
					MimeType:          ref.MimeType,
					Data:              ref.Data,
				})
				itemRefs = append(itemRefs, service.BatchImageReferenceInput{
					SharedReferenceID: sharedID,
				})
			}
		} else {
			itemRefs = parsed.References
		}
	}

	for i := 1; i <= n; i++ {
		cid := fmt.Sprintf("item-%d", i)
		customIDs = append(customIDs, cid)
		req.Items = append(req.Items, service.BatchImageSubmitItem{
			CustomID:        cid,
			Prompt:          parsed.Prompt,
			OutputCount:     1,
			ReferenceImages: itemRefs,
		})
	}
	return req, customIDs
}
