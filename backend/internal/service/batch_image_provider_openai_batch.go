package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const openAIBatchEndpoint = "/v1/images/generations"

type OpenAIBatchImageProvider struct {
	cfg    *config.Config
	client OpenAIBatchClient
}

func NewOpenAIBatchImageProvider(cfg *config.Config, client OpenAIBatchClient) *OpenAIBatchImageProvider {
	if cfg == nil {
		cfg = &config.Config{}
	}
	if client == nil {
		client = NewOpenAIBatchHTTPClient("", nil)
	}
	return &OpenAIBatchImageProvider{cfg: cfg, client: client}
}

func (*OpenAIBatchImageProvider) Name() string { return BatchImageProviderOpenAIBatch }

func (p *OpenAIBatchImageProvider) SubmissionAvailable() bool {
	b := p.cfg.BatchImage
	return b.OpenAIBatchEnabled && (b.OpenAIBatchSubmitEnabled == nil || *b.OpenAIBatchSubmitEnabled) && config.OfficialOpenAIBatchURL(b.OpenAIBatchBaseURL)
}

func (*OpenAIBatchImageProvider) SupportsAccount(a *Account) bool { return isOpenAIBatchAPIAccount(a) }

func officialBatchAccountOrigins(values map[string]any) bool {
	for key, value := range values {
		if value == nil {
			continue
		}
		if key == "api_base_urls" {
			switch origins := value.(type) {
			case map[string]any:
				for _, v := range origins {
					if s, ok := v.(string); !ok || !config.OfficialOpenAIBatchURL(s) {
						return false
					}
				}
			case map[string]string:
				for _, s := range origins {
					if !config.OfficialOpenAIBatchURL(s) {
						return false
					}
				}
			default:
				return false
			}
		} else if key == "base_url" || strings.HasSuffix(key, "_base_url") {
			if s, ok := value.(string); !ok || !config.OfficialOpenAIBatchURL(s) {
				return false
			}
		}
	}
	return true
}

func isOpenAIBatchAPIAccount(a *Account) bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.IsPaidFallback() {
		return false
	}
	key, ok := a.Credentials["api_key"].(string)
	if !ok || strings.TrimSpace(key) == "" {
		return false
	}
	enabled := a.getExtraBool("openai_batch_api_enabled") || strings.EqualFold(strings.TrimSpace(a.GetExtraString("openai_batch_api_enabled")), "true")
	return enabled && officialBatchAccountOrigins(a.Credentials) && officialBatchAccountOrigins(a.Extra) && config.OfficialOpenAIBatchURL(a.GetOpenAIBaseURL())
}

func openAIBatchCredentials(a *Account) (OpenAIBatchCredentials, error) {
	if !isOpenAIBatchAPIAccount(a) {
		return OpenAIBatchCredentials{}, ErrBatchImageProviderUnsupportedAccount
	}
	proxy, err := ResolveAccountProxyURL(a)
	if err != nil {
		return OpenAIBatchCredentials{}, ErrBatchImageProviderUnsupportedAccount
	}
	field := func(keys ...string) string {
		for _, key := range keys {
			if v := strings.TrimSpace(a.GetCredential(key)); v != "" {
				return v
			}
			if v := strings.TrimSpace(a.GetExtraString(key)); v != "" {
				return v
			}
		}
		return ""
	}
	return OpenAIBatchCredentials{APIKey: strings.TrimSpace(a.GetCredential("api_key")), Organization: field("organization_id", "organization", "openai_organization"), Project: field("project_id", "project", "openai_project"), ProxyURL: proxy}, nil
}

func effectiveOpenAIBatchModels(cfg *config.Config) []string {
	if cfg != nil && len(cfg.BatchImage.OpenAIBatchModels) > 0 {
		return cfg.BatchImage.OpenAIBatchModels
	}
	return config.DefaultOpenAIBatchModels()
}

func openAIBatchInflightLimit(cfg *config.Config) int {
	if cfg != nil && cfg.BatchImage.OpenAIBatchMaxInflightPerAccount > 0 {
		return cfg.BatchImage.OpenAIBatchMaxInflightPerAccount
	}
	return 5
}

func resolveOpenAIBatchUpstreamModel(a *Account, requested string) string {
	if a != nil {
		if m := strings.TrimSpace(a.GetMappedModel(requested)); m != "" {
			return m
		}
	}
	return strings.TrimSpace(requested)
}

type openAIBatchCapability struct {
	accountID int64
	model     string
}

// Polling workers and public submission may have separate registries in one process.
var openAIBatchUnsupported sync.Map

func openAIBatchModelListContains(models []string, target string) bool {
	target = strings.ToLower(strings.TrimSpace(target))
	for _, candidate := range models {
		if strings.ToLower(strings.TrimSpace(candidate)) == target {
			return true
		}
	}
	return false
}

func openAIBatchAccountSupportsModel(a *Account, requested string, cfg *config.Config) (string, bool) {
	if !isOpenAIBatchAPIAccount(a) || !IsGPTImageGenerationModel(requested) || !a.IsModelSupported(requested) {
		return "", false
	}
	model := strings.ToLower(resolveOpenAIBatchUpstreamModel(a, requested))
	if !IsGPTImageGenerationModel(model) || !openAIBatchModelListContains(effectiveOpenAIBatchModels(cfg), model) {
		return "", false
	}
	switch list := a.Extra["openai_batch_models"].(type) {
	case nil:
	case []string:
		if len(list) > 0 && !openAIBatchModelListContains(list, model) {
			return "", false
		}
	case []any:
		if len(list) > 0 {
			matched := false
			for _, item := range list {
				if s, ok := item.(string); ok && strings.ToLower(strings.TrimSpace(s)) == model {
					matched = true
					break
				}
			}
			if !matched {
				return "", false
			}
		}
	case string:
		raw := strings.TrimSpace(list)
		if raw != "" {
			parts := strings.Split(raw, ",")
			if !openAIBatchModelListContains(parts, model) {
				return "", false
			}
		}
	default:
		return "", false
	}
	key := openAIBatchCapability{a.ID, model}
	if until, ok := openAIBatchUnsupported.Load(key); ok {
		if untilTime, ok := until.(time.Time); ok && time.Now().Before(untilTime) {
			return "", false
		}
		openAIBatchUnsupported.CompareAndDelete(key, until)
	}
	return model, true
}

func openAIBatchJSONL(input BatchImageInput, model string) (*bytes.Buffer, error) {
	if len(input.Items) == 0 || len(input.Items) > 50000 {
		return nil, ErrBatchImageProviderInvalidInput
	}
	opts := OpenAIImageBatchItemRequest{
		Model: model, ImageSize: "1K", ResponseMimeType: input.ResponseMimeType,
		Quality: input.Quality, Background: input.Background, Complexity: input.Complexity,
		FrameCount: input.FrameCount, FrameDurationMS: input.FrameDurationMS,
	}
	if !opts.normalizeOptions(true, false) || opts.Complexity != "" || opts.FrameCount != nil || opts.FrameDurationMS != nil || batchImageGenerationOnlyMime(opts.ResponseMimeType) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	size, err := batchImageOpenAI1KSizeForAspectRatio(input.AspectRatio)
	if err != nil {
		return nil, ErrBatchImageProviderInvalidInput
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	seen := make(map[string]bool, len(input.Items))
	for _, item := range input.Items {
		if len(item.ReferenceImages) > 0 || strings.TrimSpace(item.CustomID) == "" || seen[item.CustomID] || strings.TrimSpace(item.Prompt) == "" {
			return nil, ErrBatchImageProviderInvalidInput
		}
		seen[item.CustomID] = true
		body := map[string]any{"model": model, "prompt": item.Prompt, "size": size, "n": 1, "output_format": strings.TrimPrefix(opts.ResponseMimeType, "image/")}
		if opts.Quality != "" {
			body["quality"] = opts.Quality
		}
		if opts.Background != "" {
			body["background"] = opts.Background
		}
		if err := enc.Encode(map[string]any{"custom_id": item.CustomID, "method": "POST", "url": openAIBatchEndpoint, "body": body}); err != nil || data.Len() > 190<<20 {
			return nil, ErrBatchImageProviderInvalidInput
		}
	}
	return &data, nil
}

var errOpenAIBatchCreateUncertain = errors.New("batch create requires reconciliation")

func uncertainBatchImageSubmit(err error) bool {
	var network net.Error
	return errors.Is(err, errOpenAIBatchCreateUncertain) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (p *OpenAIBatchImageProvider) Submit(ctx context.Context, j *BatchImageJob, a *Account, input BatchImageInput) (*BatchProviderJob, error) {
	return p.SubmitWithCheckpoint(ctx, j, a, input, nil)
}

func (p *OpenAIBatchImageProvider) SubmitWithCheckpoint(ctx context.Context, j *BatchImageJob, a *Account, input BatchImageInput, checkpoint func(context.Context, string) error) (*BatchProviderJob, error) {
	if !p.SubmissionAvailable() {
		return nil, ErrBatchImageNoAccountAvailable
	}
	if j == nil || !openAIBatchID.MatchString(j.BatchID) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	requested := input.Model
	if requested == "" {
		requested = j.Model
	}
	model, ok := openAIBatchAccountSupportsModel(a, requested, p.cfg)
	if !ok || !supportsBatchImageSourceSize(a, input.AspectRatio) {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return nil, err
	}
	data, err := openAIBatchJSONL(input, model)
	if err != nil {
		return nil, err
	}
	env := p.cfg.BatchImage.OpenAIBatchEnvironment()
	f, err := p.client.UploadBatchFile(ctx, cred, "sub2api-"+env+"-"+j.BatchID+"-input.jsonl", data)
	if err != nil {
		return nil, err
	}
	if f == nil || !openAIBatchID.MatchString(f.ID) {
		return nil, errBatchIncompleteResponse
	}
	discard := func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = p.client.DeleteFile(cleanup, cred, f.ID)
	}
	if checkpoint != nil {
		if err = checkpoint(ctx, f.ID); err != nil {
			discard()
			return nil, err
		}
	}
	hash := batchImageDerefString(j.RequestHash)
	req := OpenAIBatchCreateRequest{
		InputFileID: f.ID, Endpoint: openAIBatchEndpoint, CompletionWindow: "24h",
		Metadata: map[string]string{
			"sub2api_batch_id": j.BatchID,
			"sub2api_env":      env,
			"req_hash8":        hash[:min(8, len(hash))],
			"key_fp":           openAIBatchKeyFingerprint(cred),
		},
	}
	batch, err := p.client.CreateBatch(ctx, cred, req)
	if err != nil {
		var status openAIBatchHTTPError
		if errors.As(err, &status) && status >= 400 && status < 500 && status != 408 && status != 409 {
			discard()
			return nil, err
		}
		// Lost replies, 5xx and malformed success bodies cannot prove non-creation.
		return nil, errOpenAIBatchCreateUncertain
	}
	if batch == nil || !openAIBatchID.MatchString(batch.ID) {
		return nil, errOpenAIBatchCreateUncertain
	}
	batch.InputFileID = f.ID
	return openAIBatchProviderJob(batch), nil
}

func openAIBatchProviderJob(b *OpenAIBatchObject) *BatchProviderJob {
	return &BatchProviderJob{ProviderJobName: b.ID, ProviderInputRef: b.InputFileID, ProviderOutputRef: encodeOpenAIBatchOutputRef(b.OutputFileID, b.ErrorFileID), RawState: b.Status}
}

func (p *OpenAIBatchImageProvider) FindSubmitted(ctx context.Context, j *BatchImageJob, a *Account) (*BatchProviderJob, bool, error) {
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return nil, false, err
	}
	after := ""
	for range 20 {
		page, err := p.client.ListBatches(ctx, cred, after, 100)
		if err != nil {
			return nil, false, err
		}
		if page == nil {
			return nil, false, errBatchIncompleteResponse
		}
		for i := range page.Data {
			b := &page.Data[i]
			if b.CreatedAt > 0 && time.Unix(b.CreatedAt, 0).Before(j.CreatedAt.Add(-5*time.Minute)) {
				return nil, false, nil
			}
			if b.Metadata["sub2api_batch_id"] == j.BatchID && b.Metadata["sub2api_env"] == p.cfg.BatchImage.OpenAIBatchEnvironment() {
				if !openAIBatchID.MatchString(b.ID) {
					return nil, false, errBatchIncompleteResponse
				}
				if b.InputFileID == "" {
					b.InputFileID = batchImageDerefString(j.ProviderInputRef)
				}
				if b.InputFileID != "" && !openAIBatchID.MatchString(b.InputFileID) {
					return nil, false, errBatchIncompleteResponse
				}
				return openAIBatchProviderJob(b), true, nil
			}
		}
		if !page.HasMore {
			return nil, false, nil
		}
		next := page.LastID
		if next == "" && len(page.Data) > 0 {
			next = page.Data[len(page.Data)-1].ID
		}
		if next == "" || after == next {
			return nil, false, errBatchIncompleteResponse
		}
		after = next
	}
	// A bounded scan is not evidence that the batch does not exist.
	return nil, false, errBatchIncompleteResponse
}
