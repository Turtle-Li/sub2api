package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

const museImageMaxBytes = 20 * 1024 * 1024

type museBatchMediaRequestKey struct{}

type museImageTask struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	TaskID string `json:"task_id"`
	Status string `json:"status"`
	Data   []struct {
		Base64 string `json:"b64_json"`
		Kind   string `json:"kind"`
	} `json:"data"`
}
type museImageBatchExecutor struct {
	owner   *OpenAIImagesBatchProvider
	store   BatchImageProviderObjectStore
	gateway *OpenAIGatewayService
}

func NewMuseImagesBatchProvider(store BatchImageProviderObjectStore, prefix string, gateway *OpenAIGatewayService) *OpenAIImagesBatchProvider {
	executor := &museImageBatchExecutor{store: store, gateway: gateway}
	p := NewOpenAIImagesBatchProvider(store, executor, prefix)
	p.providerName = BatchImageProviderMuse
	executor.owner = p
	return p
}
func (e *museImageBatchExecutor) Execute(ctx context.Context, account *Account, request OpenAIImageBatchItemRequest, before func() error) (*OpenAIImageBatchItemResult, error) {
	if !batchImageAccountSupportsProviderModel(BatchImageProviderMuse, account, request.Model) || len(request.ReferenceImages) > 1 || request.AspectRatio != "" {
		return nil, ErrBatchImageProviderInvalidInput
	}
	payload := map[string]any{"model": "muse-image", "prompt": request.Prompt, "n": 1, "response_format": "b64_json"}
	if len(request.ReferenceImages) == 1 {
		ref := request.ReferenceImages[0]
		if len(ref.Data) == 0 || ref.FileURI != "" {
			return nil, ErrBatchImageProviderInvalidInput
		}
		payload["reference_image"] = "data:" + ref.MimeType + ";base64," + base64.StdEncoding.EncodeToString(ref.Data)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(request.StateKey))
	task, err := e.call(ctx, account, http.MethodPost, "", body, hex.EncodeToString(digest[:]), before)
	if err != nil {
		return nil, err
	}
	if task.TaskID == "" {
		task.TaskID = task.ID
	}
	if task.TaskID == "" || len(task.TaskID) > 256 || (task.ID != "" && task.ID != task.TaskID) || (task.Kind != "" && task.Kind != "image") {
		return nil, errors.New("missing valid Muse task ID")
	}
	receipt := []byte(task.TaskID)
	if err := e.store.Put(ctx, request.StateKey, "text/plain", bytes.NewReader(receipt), int64(len(receipt))); err != nil {
		return nil, ErrBatchImageProviderStorageUnavailable.WithCause(err)
	}
	return nil, errImageBatchItemPending
}
func (e *museImageBatchExecutor) Resume(ctx context.Context, account *Account, request OpenAIImageBatchItemRequest) (*OpenAIImageBatchItemResult, error) {
	return e.owner.pollImageTask(ctx, request, func(ctx context.Context) (*OpenAIImageBatchItemResult, error) {
		return e.lookup(ctx, account, request)
	})
}

func (e *museImageBatchExecutor) lookup(ctx context.Context, account *Account, request OpenAIImageBatchItemRequest) (*OpenAIImageBatchItemResult, error) {
	exists, err := e.store.Exists(ctx, request.StateKey)
	if err != nil {
		return nil, errImageBatchPollTransient
	}
	if !exists {
		return nil, errors.New("submission outcome unknown for Muse; no durable task ID")
	}
	body, size, _, err := e.store.Open(ctx, request.StateKey)
	if err != nil {
		return nil, errImageBatchPollTransient
	}
	defer func() { _ = body.Close() }()
	if size <= 0 || size > 256 {
		return nil, fmt.Errorf("%w: invalid Muse task receipt", errImageBatchPollReview)
	}
	receipt, err := io.ReadAll(io.LimitReader(body, 257))
	if err != nil {
		return nil, errImageBatchPollTransient
	}
	if int64(len(receipt)) != size {
		return nil, errImageBatchPollTransient
	}
	id := string(receipt)
	task, err := e.call(ctx, account, http.MethodGet, id, nil, "", nil)
	if err != nil {
		if errors.Is(err, errImageBatchPollTransient) || errors.Is(err, errBatchImageOpenAIAccountBusy) || errors.Is(err, errImageBatchPollReview) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: Muse lookup unavailable", errImageBatchPollReview)
	}
	// Some queued responses contain only status. Delivered bytes, however,
	// must identify the exact durable task, and aliases must never disagree.
	if (task.ID != "" && task.ID != id) || (task.TaskID != "" && task.TaskID != id) ||
		(task.ID == "" && task.TaskID == "" && task.Status == "completed") ||
		(task.Kind != "" && task.Kind != "image") {
		return nil, fmt.Errorf("%w: Muse task identity conflict", errImageBatchPollReview)
	}
	switch task.Status {
	case "queued", "processing":
		return nil, errImageBatchItemPending
	case "failed":
		return nil, errors.New("image task failed on Muse")
	case "completed":
		if len(task.Data) != 1 || (task.Data[0].Kind != "" && task.Data[0].Kind != "image") {
			return nil, fmt.Errorf("%w: invalid Muse image output", errImageBatchPollReview)
		}
		result, err := decodeMuseImage(task.Data[0].Base64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid Muse image bytes", errImageBatchPollReview)
		}
		return result, nil
	default:
		return nil, fmt.Errorf("%w: unknown Muse status", errImageBatchPollReview)
	}
}
func decodeMuseImage(encoded string) (*OpenAIImageBatchItemResult, error) {
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(museImageMaxBytes) {
		return nil, errors.New("image from Muse exceeds size limit")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > museImageMaxBytes {
		return nil, errors.New("invalid image bytes in Muse response")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 64*1024*1024 || (format != "png" && format != "jpeg" && format != "webp") {
		return nil, errors.New("unsupported image content in Muse response")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return nil, errors.New("corrupt image content in Muse response")
	}
	return &OpenAIImageBatchItemResult{Base64Data: encoded, MimeType: "image/" + format}, nil
}
func (e *museImageBatchExecutor) call(ctx context.Context, account *Account, method, taskID string, body []byte, key string, before func() error) (*museImageTask, error) {
	if account == nil || account.Type != AccountTypeAPIKey || account.Platform != PlatformOpenAI {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	if e.gateway == nil || e.gateway.httpUpstream == nil || e.gateway.concurrencyService == nil {
		return nil, errors.New("the Muse account runtime is unavailable")
	}
	if _, err := ResolveAccountProxyURL(account); err != nil {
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
	// Slots cover one HTTP exchange including response consumption, not remote queue time.
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), 60*time.Second)
	defer cancel()
	base := strings.TrimRight(strings.TrimSpace(account.GetCredential("base_url")), "/")
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, ErrBatchImageProviderInvalidInput
	}
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/v1") + "/v1/images/tasks"
	if taskID != "" {
		if strings.ContainsAny(taskID, "/?#\\") || taskID == "." || taskID == ".." {
			return nil, ErrBatchImageProviderInvalidInput
		}
		endpoint.Path += "/" + taskID
	}
	endpoint.RawPath = ""
	ctx = context.WithValue(ctx, museBatchMediaRequestKey{}, true)
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+batchImageProviderAPIKey(account))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if before != nil {
		if err := before(); err != nil {
			return nil, err
		}
	}
	send := e.gateway.doOpenAIUpstream
	if method == http.MethodPost {
		send = e.gateway.doOpenAIModelUpstream
	}
	resp, err := send(req, "", account)
	if err != nil {
		if method == http.MethodGet {
			return nil, errImageBatchPollTransient
		}
		return nil, errors.New("transport failed for Muse")
	}
	defer func() { _ = resp.Body.Close() }()
	expected := http.StatusOK
	if method == http.MethodPost {
		expected = http.StatusAccepted
	}
	if resp.StatusCode != expected {
		if method == http.MethodGet {
			if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooEarly || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				return nil, errImageBatchPollTransient
			}
			return nil, fmt.Errorf("%w: Muse HTTP %d", errImageBatchPollReview, resp.StatusCode)
		}
		return nil, errors.New("request rejected by Muse")
	}
	limit := int64(base64.StdEncoding.EncodedLen(museImageMaxBytes) + 65536)
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil && method == http.MethodGet {
		return nil, errImageBatchPollTransient
	}
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("response from Muse exceeds size limit")
	}
	var task museImageTask
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, errors.New("invalid response from Muse")
	}
	return &task, nil
}
