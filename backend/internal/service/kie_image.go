package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const (
	KieSeedream55Model    = "doubao-seedream-5-5"
	KieWan27ImageProModel = "wan2.7-image-pro"

	kieSeedream55T2IModel = "seedream/5-5-text-to-image"
	kieSeedream55I2IModel = "seedream/5-5-image-to-image"
	kieWan27ImageModel    = "wan/2-7-image"
	kieWan27ImageProModel = "wan/2-7-image-pro"

	kieImageOriginHost        = "api.kie.ai"
	kieImageDefaultOriginURL  = "https://api.kie.ai"
	kieImageUploadURL         = "https://kieai.redpandaai.co/api/file-base64-upload"
	kieImageCreateTaskPath    = "/api/v1/jobs/createTask"
	kieImageRecordInfoPath    = "/api/v1/jobs/recordInfo"
	kieImageReceiptPrefix     = "kie:"
	kieImageMaxDownloadBytes  = 25 << 20
	kieImageMaxRefImageBytes  = 10 << 20
	kieImageMaxReferenceCount = 4
	kieImageUploadTimeout     = 30 * time.Second
	kieImageSubmitTimeout     = 30 * time.Second
	kieImagePollTimeout       = 20 * time.Second
	kieImageDownloadTimeout   = 60 * time.Second
)

var kieImageTaskIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

func isKieImageOriginURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u != nil && strings.EqualFold(u.Scheme, "https") &&
		strings.EqualFold(u.Hostname(), kieImageOriginHost) &&
		(u.Port() == "" || u.Port() == "443") &&
		u.RawQuery == "" && u.Fragment == ""
}

func isKieImageModel(model string) bool {
	switch strings.TrimSpace(model) {
	case KieSeedream55Model, GoodPutWanImageModel, KieWan27ImageProModel:
		return true
	default:
		return false
	}
}

func isKieImageModelMapping(requestedModel, target string) bool {
	target = strings.TrimSpace(target)
	switch strings.TrimSpace(requestedModel) {
	case KieSeedream55Model:
		return target == KieSeedream55Model ||
			target == "seedream/5-5" ||
			target == kieSeedream55T2IModel ||
			target == kieSeedream55I2IModel
	case GoodPutWanImageModel:
		return target == GoodPutWanImageModel || target == kieWan27ImageModel
	case KieWan27ImageProModel:
		return target == KieWan27ImageProModel || target == kieWan27ImageProModel
	default:
		return false
	}
}

func isKieImageAccount(a *Account, requestedModel string) bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey {
		return false
	}
	if !isKieImageModel(requestedModel) || !isKieImageOriginURL(a.GetCredential("base_url")) {
		return false
	}
	return isKieImageModelMapping(requestedModel, a.GetModelMapping()[requestedModel])
}

func isKieImageProviderAccount(providerName string, a *Account) bool {
	switch providerName {
	case BatchImageProviderSeedream:
		return isKieImageAccount(a, KieSeedream55Model)
	case BatchImageProviderWan:
		return isKieImageAccount(a, GoodPutWanImageModel) || isKieImageAccount(a, KieWan27ImageProModel)
	default:
		return false
	}
}

func defaultKieSeedream55BridgeModel() bridgeModel {
	ratios := []string{"1:1", "4:3", "3:4", "16:9", "9:16", "2:3", "3:2"}
	sizes := []bridgeSize{
		{ImageSize: "1K", AspectRatio: "1:1", Size: "1024x1024"},
		{ImageSize: "1K", AspectRatio: "4:3", Size: "1152x864"},
		{ImageSize: "1K", AspectRatio: "3:4", Size: "864x1152"},
		{ImageSize: "1K", AspectRatio: "16:9", Size: "1280x720"},
		{ImageSize: "1K", AspectRatio: "9:16", Size: "720x1280"},
		{ImageSize: "1K", AspectRatio: "2:3", Size: "832x1248"},
		{ImageSize: "1K", AspectRatio: "3:2", Size: "1248x832"},
		{ImageSize: "2K", AspectRatio: "1:1", Size: "2048x2048"},
		{ImageSize: "2K", AspectRatio: "4:3", Size: "2304x1728"},
		{ImageSize: "2K", AspectRatio: "3:4", Size: "1728x2304"},
		{ImageSize: "2K", AspectRatio: "16:9", Size: "2560x1440"},
		{ImageSize: "2K", AspectRatio: "9:16", Size: "1440x2560"},
		{ImageSize: "2K", AspectRatio: "2:3", Size: "1664x2496"},
		{ImageSize: "2K", AspectRatio: "3:2", Size: "2496x1664"},
	}
	return bridgeModel{
		Model:          KieSeedream55Model,
		ProfileVersion: "4",
		Sizes:          sizes,
		BatchImageModelCapabilities: BatchImageModelCapabilities{
			ImageSizes:         []string{"1K", "2K"},
			AspectRatios:       ratios,
			DefaultImageSize:   "2K",
			DefaultAspectRatio: "1:1",
			MaxReferenceImages: kieImageMaxReferenceCount,
			ResponseMimeTypes:  []string{"image/png", "image/jpeg"},
		},
	}
}

func defaultKieWan27ImageBridgeModel() bridgeModel {
	m := defaultGoodPutWanImageBridgeModel()
	m.MaxReferenceImages = kieImageMaxReferenceCount
	m.ResponseMimeTypes = []string{"image/png", "image/jpeg"}
	return m
}

func defaultKieWan27ImageProBridgeModel() bridgeModel {
	base := defaultKieWan27ImageBridgeModel()
	sizes := append([]bridgeSize(nil), base.Sizes...)
	sizes = append(sizes,
		bridgeSize{ImageSize: "4K", AspectRatio: "1:1", Size: "4096*4096"},
		bridgeSize{ImageSize: "4K", AspectRatio: "4:3", Size: "4608*3456"},
		bridgeSize{ImageSize: "4K", AspectRatio: "3:4", Size: "3456*4608"},
		bridgeSize{ImageSize: "4K", AspectRatio: "16:9", Size: "4096*2304"},
		bridgeSize{ImageSize: "4K", AspectRatio: "9:16", Size: "2304*4096"},
		bridgeSize{ImageSize: "4K", AspectRatio: "2:3", Size: "3072*4608"},
		bridgeSize{ImageSize: "4K", AspectRatio: "3:2", Size: "4608*3072"},
	)
	return bridgeModel{
		Model:          KieWan27ImageProModel,
		ProfileVersion: "2",
		Sizes:          sizes,
		BatchImageModelCapabilities: BatchImageModelCapabilities{
			ImageSizes:         []string{"1K", "2K", "4K"},
			AspectRatios:       slices.Clone(base.AspectRatios),
			DefaultImageSize:   "2K",
			DefaultAspectRatio: "1:1",
			MaxReferenceImages: kieImageMaxReferenceCount,
			ResponseMimeTypes:  []string{"image/png", "image/jpeg"},
		},
	}
}

func (e *bridgeImageExecutor) kieImageAvailable() bool {
	return e != nil && e.store != nil && e.gateway != nil &&
		e.gateway.httpUpstream != nil && e.gateway.concurrencyService != nil
}

func kieImageProxyURL(account *Account) (string, error) {
	proxy, err := ResolveAccountProxyURL(account)
	if err != nil {
		return "", err
	}
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return "", errors.New("kie.ai account proxy protocol unsupported")
		}
	}
	return proxy, nil
}

func kieImageAPIBase(account *Account) (string, error) {
	raw := strings.TrimRight(strings.TrimSpace(account.GetCredential("base_url")), "/")
	if raw == "" {
		raw = kieImageDefaultOriginURL
	}
	if !isKieImageOriginURL(raw) {
		return "", ErrBatchImageProviderUnsupportedAccount
	}
	return raw, nil
}

func kieImageOutputFormat(mimeType string) string {
	switch normalizeBatchImageReferenceMimeType(mimeType) {
	case "image/jpeg":
		return "jpeg"
	default:
		return "png"
	}
}

func (e *bridgeImageExecutor) validateKieImageRequest(r OpenAIImageBatchItemRequest) error {
	if !isKieImageModel(r.Model) {
		return ErrBatchImageProviderInvalidInput
	}
	m, ok := e.models[r.Model]
	if !ok {
		switch r.Model {
		case KieSeedream55Model:
			m = defaultKieSeedream55BridgeModel()
		case GoodPutWanImageModel:
			m = defaultKieWan27ImageBridgeModel()
		case KieWan27ImageProModel:
			m = defaultKieWan27ImageProBridgeModel()
		default:
			return ErrBatchImageProviderInvalidInput
		}
	}
	if strings.TrimSpace(r.Prompt) == "" || utf8.RuneCountInString(r.Prompt) > 6000 {
		return ErrBatchImageProviderInvalidInput
	}
	maxRefs := m.MaxReferenceImages
	if maxRefs > kieImageMaxReferenceCount {
		maxRefs = kieImageMaxReferenceCount
	}
	if len(r.ReferenceImages) > maxRefs {
		return ErrBatchImageProviderInvalidInput
	}
	sizeTier := strings.ToUpper(strings.TrimSpace(r.ImageSize))
	if sizeTier == "" {
		sizeTier = m.DefaultImageSize
	}
	aspectRatio := strings.TrimSpace(r.AspectRatio)
	if aspectRatio == "" {
		aspectRatio = m.DefaultAspectRatio
	}
	if m.size(sizeTier, aspectRatio) == "" {
		return ErrBatchImageProviderInvalidInput
	}
	if r.ResponseMimeType != "" && !slices.Contains(m.ResponseMimeTypes, r.ResponseMimeType) {
		return ErrBatchImageProviderInvalidInput
	}
	// Kie.ai wan/2-7-image-pro only permits 4K resolution for text-to-image without input_urls.
	if r.Model == KieWan27ImageProModel && sizeTier == "4K" && len(r.ReferenceImages) > 0 {
		return ErrBatchImageProviderInvalidInput
	}
	for _, ref := range r.ReferenceImages {
		mimeType := normalizeBatchImageReferenceMimeType(ref.MimeType)
		if ref.FileURI != "" || len(ref.Data) == 0 || len(ref.Data) > kieImageMaxRefImageBytes || mimeType == "" {
			return ErrBatchImageProviderInvalidInput
		}
	}
	return nil
}

func buildKieImageCreateTaskPayload(r OpenAIImageBatchItemRequest, uploadedURLs []string) (map[string]any, error) {
	sizeTier := strings.ToUpper(strings.TrimSpace(r.ImageSize))
	if sizeTier == "" {
		sizeTier = "2K"
	}
	aspectRatio := strings.TrimSpace(r.AspectRatio)
	if aspectRatio == "" {
		aspectRatio = "1:1"
	}
	switch r.Model {
	case KieSeedream55Model:
		input := map[string]any{
			"prompt":        strings.TrimSpace(r.Prompt),
			"aspect_ratio":  aspectRatio,
			"size":          sizeTier,
			"output_format": kieImageOutputFormat(r.ResponseMimeType),
			"background":    "auto",
			"nsfw_checker":  true,
		}
		kieModel := kieSeedream55T2IModel
		if len(uploadedURLs) > 0 {
			kieModel = kieSeedream55I2IModel
			input["image_urls"] = uploadedURLs
		}
		return map[string]any{
			"model": kieModel,
			"input": input,
		}, nil
	case GoodPutWanImageModel, KieWan27ImageProModel:
		kieModel := kieWan27ImageModel
		if r.Model == KieWan27ImageProModel {
			kieModel = kieWan27ImageProModel
		}
		input := map[string]any{
			"prompt":            strings.TrimSpace(r.Prompt),
			"aspect_ratio":      aspectRatio,
			"resolution":        sizeTier,
			"n":                 1,
			"watermark":         false,
			"enable_sequential": false,
		}
		if len(uploadedURLs) > 0 {
			input["input_urls"] = uploadedURLs
		}
		return map[string]any{
			"model": kieModel,
			"input": input,
		}, nil
	default:
		return nil, ErrBatchImageProviderInvalidInput
	}
}

func (e *bridgeImageExecutor) uploadKieReferenceImages(
	ctx context.Context,
	account *Account,
	proxy string,
	apiKey string,
	batchID string,
	refs []BatchImageReference,
) ([]string, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	urls := make([]string, 0, len(refs))
	for idx, ref := range refs {
		mimeType := normalizeBatchImageReferenceMimeType(ref.MimeType)
		ext := batchImageFileExtension(mimeType)
		if mimeType == "" || ext == "" {
			return nil, ErrBatchImageProviderInvalidInput
		}
		payload, err := json.Marshal(map[string]any{
			"base64Data": "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(ref.Data),
			"uploadPath": "sub2-image-ref",
			"fileName":   fmt.Sprintf("%s-ref-%02d.%s", sanitizeKieFileNamePrefix(batchID), idx+1, ext),
		})
		if err != nil {
			return nil, err
		}
		uploadCtx, cancel := context.WithTimeout(WithHTTPUpstreamPublicHostsOnly(ctx), kieImageUploadTimeout)
		req, err := http.NewRequestWithContext(uploadCtx, http.MethodPost, kieImageUploadURL, bytes.NewReader(payload))
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := e.gateway.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
		cancel()
		if err != nil {
			return nil, errors.New("kie.ai reference image upload unavailable")
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("kie.ai reference image upload failed with status %d", resp.StatusCode)
		}
		var parsed struct {
			Success bool `json:"success"`
			Code    int  `json:"code"`
			Data    struct {
				DownloadURL string `json:"downloadUrl"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &parsed) != nil || parsed.Code != http.StatusOK || strings.TrimSpace(parsed.Data.DownloadURL) == "" {
			return nil, errors.New("kie.ai reference image upload returned invalid download URL")
		}
		dlURL, err := url.Parse(strings.TrimSpace(parsed.Data.DownloadURL))
		if err != nil || !strings.EqualFold(dlURL.Scheme, "https") || dlURL.Host == "" {
			return nil, errors.New("kie.ai reference image upload returned unsafe download URL")
		}
		urls = append(urls, dlURL.String())
	}
	return urls, nil
}

func sanitizeKieFileNamePrefix(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "ref"
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			_, _ = b.WriteRune(r)
		}
		if b.Len() >= 48 {
			break
		}
	}
	if b.Len() == 0 {
		return "ref"
	}
	return b.String()
}

func (e *bridgeImageExecutor) executeKieImage(
	ctx context.Context,
	account *Account,
	r OpenAIImageBatchItemRequest,
	before func() error,
) (*OpenAIImageBatchItemResult, error) {
	if !e.kieImageAvailable() || !isKieImageAccount(account, r.Model) {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	if err := e.validateKieImageRequest(r); err != nil {
		return nil, err
	}
	apiBase, err := kieImageAPIBase(account)
	if err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(batchImageProviderAPIKey(account))
	if apiKey == "" {
		return nil, ErrBatchImageProviderMissingAPIKey
	}
	proxy, err := kieImageProxyURL(account)
	if err != nil {
		return nil, err
	}

	slot, err := e.gateway.tryAcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil {
		return nil, err
	}
	if slot == nil || !slot.Acquired {
		return nil, errBatchImageOpenAIAccountBusy
	}
	if slot.ReleaseFunc != nil {
		defer slot.ReleaseFunc()
	}

	// Upload reference images BEFORE persisting the durable attempt marker so
	// upload failures stay cleanly retryable and never spend generation credits.
	uploadedURLs, err := e.uploadKieReferenceImages(ctx, account, proxy, apiKey, r.BatchID, r.ReferenceImages)
	if err != nil {
		return nil, err
	}
	taskBody, err := buildKieImageCreateTaskPayload(r, uploadedURLs)
	if err != nil {
		return nil, err
	}
	rawBody, err := json.Marshal(taskBody)
	if err != nil {
		return nil, err
	}

	if before != nil {
		if err := before(); err != nil {
			return nil, err
		}
	}

	reqCtx, cancel := context.WithTimeout(WithHTTPUpstreamPublicHostsOnly(ctx), kieImageSubmitTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, apiBase+kieImageCreateTaskPath, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := e.gateway.httpUpstream.Do(httpReq, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("kie.ai image submission outcome unknown")
	}
	defer func() { _ = resp.Body.Close() }()

	const maxRespBytes = 1 << 20
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRespBytes+1))
	if readErr != nil || len(rawResp) > maxRespBytes || !utf8.Valid(rawResp) {
		return nil, errors.New("kie.ai image submission response unreadable; outcome unknown")
	}

	var fields map[string]any
	if json.Unmarshal(rawResp, &fields) != nil || fields == nil {
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, &batchImageTemporarySubmitRejection{retryAfter: parseGoodPutRetryAfter(resp.Header.Get("Retry-After"))}
		}
		return nil, errors.New("kie.ai image submission returned malformed response; outcome unknown")
	}

	var envelope struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			TaskID string `json:"taskId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rawResp, &envelope)

	if resp.StatusCode == http.StatusOK && envelope.Code == http.StatusOK {
		taskID := strings.TrimSpace(envelope.Data.TaskID)
		if !kieImageTaskIDPattern.MatchString(taskID) {
			return nil, errors.New("kie.ai image submission returned invalid task id; outcome unknown")
		}
		receipt := []byte(kieImageReceiptPrefix + taskID)
		if err := e.store.Put(ctx, r.StateKey, "text/plain", bytes.NewReader(receipt), int64(len(receipt))); err != nil {
			return nil, errors.New("kie.ai image receipt persistence failed; outcome unknown")
		}
		return nil, errImageBatchItemPending
	}

	// Refuse replay unless the response unambiguously proves the task was rejected before creation.
	ambiguous := ambiguousReceiptJSON(gjson.ParseBytes(rawResp), 0) || kieTaskEvidence(fields)
	if !ambiguous {
		if resp.StatusCode == http.StatusTooManyRequests || envelope.Code == http.StatusTooManyRequests {
			return nil, &batchImageTemporarySubmitRejection{retryAfter: parseGoodPutRetryAfter(resp.Header.Get("Retry-After"))}
		}
		if kieExplicitRejection(envelope.Code) || kieExplicitRejection(resp.StatusCode) {
			code := envelope.Code
			if code == 0 {
				code = resp.StatusCode
			}
			return nil, fmt.Errorf("kie.ai image rejected with code %d", code)
		}
	}
	return nil, errors.New("kie.ai image submission outcome unknown")
}

func (e *bridgeImageExecutor) resumeKieImage(
	ctx context.Context,
	account *Account,
	r OpenAIImageBatchItemRequest,
) (*OpenAIImageBatchItemResult, error) {
	if !e.kieImageAvailable() || !isKieImageAccount(account, r.Model) {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	exists, err := e.store.Exists(ctx, r.StateKey)
	if err != nil {
		return nil, errImageBatchItemPending
	}
	if !exists {
		return nil, errors.New("kie.ai image attempt outcome unknown; no task receipt")
	}
	body, size, _, err := e.store.Open(ctx, r.StateKey)
	if err != nil {
		return nil, errImageBatchItemPending
	}
	defer func() { _ = body.Close() }()
	if size < 1 || size > 192 {
		return nil, errors.New("invalid kie.ai image receipt")
	}
	rawReceipt, err := io.ReadAll(io.LimitReader(body, 193))
	if err != nil {
		return nil, errImageBatchItemPending
	}
	receipt := strings.TrimSpace(string(rawReceipt))
	taskID, ok := strings.CutPrefix(receipt, kieImageReceiptPrefix)
	if !ok || !kieImageTaskIDPattern.MatchString(taskID) {
		return nil, errors.New("invalid kie.ai image receipt")
	}

	apiBase, err := kieImageAPIBase(account)
	if err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(batchImageProviderAPIKey(account))
	if apiKey == "" {
		return nil, ErrBatchImageProviderMissingAPIKey
	}
	proxy, err := kieImageProxyURL(account)
	if err != nil {
		return nil, err
	}

	slot, err := e.gateway.tryAcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil {
		return nil, errImageBatchItemPending
	}
	if slot == nil || !slot.Acquired {
		return nil, errImageBatchItemPending
	}
	if slot.ReleaseFunc != nil {
		defer slot.ReleaseFunc()
	}

	pollCtx, cancel := context.WithTimeout(WithHTTPUpstreamPublicHostsOnly(ctx), kieImagePollTimeout)
	defer cancel()
	pollURL := apiBase + kieImageRecordInfoPath + "?taskId=" + url.QueryEscape(taskID)
	httpReq, err := http.NewRequestWithContext(pollCtx, http.MethodGet, pollURL, nil)
	if err != nil {
		return nil, errImageBatchItemPending
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := e.gateway.httpUpstream.Do(httpReq, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errImageBatchItemPending
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, errImageBatchItemPending
	}
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil || resp.StatusCode != http.StatusOK {
		return nil, errImageBatchItemPending
	}

	var envelope struct {
		Code int `json:"code"`
		Data struct {
			TaskID     string `json:"taskId"`
			State      string `json:"state"`
			ResultJSON string `json:"resultJson"`
			FailCode   string `json:"failCode"`
			FailMsg    string `json:"failMsg"`
		} `json:"data"`
	}
	if json.Unmarshal(rawResp, &envelope) != nil || envelope.Code != http.StatusOK {
		return nil, errImageBatchItemPending
	}

	switch strings.ToLower(strings.TrimSpace(envelope.Data.State)) {
	case "", "waiting", "queuing", "generating", "pending", "processing":
		return nil, errImageBatchItemPending
	case "fail", "failed":
		failCode := strings.TrimSpace(envelope.Data.FailCode)
		if failCode != "" {
			return nil, fmt.Errorf("kie.ai image task failed (code=%s)", sanitizeBatchImagePublicMessage(failCode))
		}
		return nil, errors.New("kie.ai image task failed")
	case "success", "completed":
		imageURL, err := parseKieImageResultURL(envelope.Data.ResultJSON)
		if err != nil {
			return nil, err
		}
		rawImage, err := e.downloadKieImageURL(ctx, account, proxy, imageURL)
		if err != nil {
			return nil, err
		}
		return decodeGoodPutImageBytes(rawImage)
	default:
		return nil, errImageBatchItemPending
	}
}

func parseKieImageResultURL(resultJSON string) (string, error) {
	resultJSON = strings.TrimSpace(resultJSON)
	if resultJSON == "" {
		return "", errors.New("kie.ai image task succeeded without resultJson")
	}
	var payload struct {
		ResultURLs []string `json:"resultUrls"`
	}
	if json.Unmarshal([]byte(resultJSON), &payload) != nil || len(payload.ResultURLs) == 0 {
		return "", errors.New("kie.ai image task succeeded without result URLs")
	}
	for _, candidate := range payload.ResultURLs {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		parsed, err := url.Parse(candidate)
		if err == nil && strings.EqualFold(parsed.Scheme, "https") && parsed.Host != "" {
			return parsed.String(), nil
		}
	}
	return "", errors.New("kie.ai image task returned invalid result URL")
}

func (e *bridgeImageExecutor) downloadKieImageURL(ctx context.Context, account *Account, proxy, rawURL string) ([]byte, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(parsedURL.Scheme, "https") || parsedURL.Host == "" {
		return nil, errors.New("kie.ai image download URL is invalid")
	}
	dlCtx, cancel := context.WithTimeout(WithHTTPUpstreamPublicHostsOnly(ctx), kieImageDownloadTimeout)
	defer cancel()
	// Never attach Kie Authorization header when fetching output CDN URLs.
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.gateway.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("failed to download kie.ai image output")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kie.ai image download returned status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, kieImageMaxDownloadBytes+1))
	if err != nil || len(data) == 0 || len(data) > kieImageMaxDownloadBytes {
		return nil, errors.New("kie.ai image download exceeds size limit")
	}
	return data, nil
}
