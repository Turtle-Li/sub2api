package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"go.uber.org/zap"
)

const CCVideoCreate GrokMediaEndpoint = "cc_video_create"

var (
	ccNativeID            = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	ccPublicID            = regexp.MustCompile(`^ccv_[a-f0-9]{32}$`)
	ErrCCInputUnavailable = errors.New("inline CC media inputs require private COS storage")
	errCCInvalid          = errors.New("invalid CC video model, duration, canvas or media")
	errCCUnconfirmed      = errors.New("CC video outcome unconfirmed; do not resubmit")
	errCCNotSent          = errors.New("CC video not dispatched")
)

func IsCCVideoTaskID(id string) bool { return ccPublicID.MatchString(id) }

type CCVideoRequest struct {
	Model   string      `json:"model"`
	Size    string      `json:"size"`
	Seconds int         `json:"seconds"`
	Prompt  string      `json:"prompt"`
	Media   CCMediaList `json:"media,omitempty"`
	QuoteID string      `json:"quote_id"`
}

func (r CCVideoRequest) hasVideo() bool { return r.Media.HasVideo() }

func (r CCVideoRequest) Info() GrokMediaRequestInfo {
	res, ratio := ccCanvas(r.Model, r.Size)
	info := GrokMediaRequestInfo{Model: r.Model, Prompt: r.Prompt, Size: r.Size, Resolution: res, AspectRatio: ratio, DurationSeconds: r.Seconds}
	for _, m := range r.Media {
		if m.Type == "first_frame" || m.Type == "last_frame" || m.Type == "reference_image" {
			info.InputImageURLs = append(info.InputImageURLs, m.URL)
		}
	}
	return info
}
func ParseCCVideoRequest(contentType string, body []byte) (*CCVideoRequest, error) {
	ct, _, err := mime.ParseMediaType(contentType)
	if err != nil || ct != "application/json" || len(body) > 24<<20 || !utf8.Valid(body) {
		return nil, errCCInvalid
	}
	if _, conflict := requestmodel.ConflictingField(contentType, body); conflict {
		return nil, errCCInvalid
	}
	r, err := parseCCFields(body)
	if err != nil || !ValidVideoStudioPrompt(r.Model, r.Prompt) || r.Seconds < 5 || r.Seconds > 30 || r.Media.Validate() != nil {
		return nil, errCCInvalid
	}
	return r, nil
}
func decodeCCMedia(value string) (string, []byte, error) {
	head, raw, _ := strings.Cut(value, ",")
	typ := strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")
	switch typ {
	case "image/png", "image/jpeg", "image/webp", "audio/mpeg", "audio/wav", "video/webm", "video/mp4":
	default:
		return "", nil, errCCInvalid
	}
	if len(raw) > base64.StdEncoding.EncodedLen(8<<20) {
		return "", nil, errCCInvalid
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) == 0 || len(b) > 8<<20 || !MatchesVideoStudioMediaType(b, typ) {
		return "", nil, errCCInvalid
	}
	return typ, b, nil
}

type ccInputStore interface {
	Put(context.Context, string, string, io.Reader, int64) error
	PresignGet(context.Context, string, string, time.Duration) (string, error)
	Delete(context.Context, []string) error
}

func (s *OpenAIGatewayService) ccStore() ccInputStore {
	if s.mediaCloud == nil {
		return nil
	}
	store, _ := s.mediaCloud.objectStore.(ccInputStore)
	return store
}
func (s *OpenAIGatewayService) ccObjectPrefix() string {
	var raw string
	if s != nil && s.mediaCloud != nil && s.mediaCloud.cfg != nil {
		raw = s.mediaCloud.cfg.BatchImage.DeliveryCOSPrefix
	} else if s != nil && s.cfg != nil {
		raw = s.cfg.BatchImage.DeliveryCOSPrefix
	}
	base := strings.Trim(strings.TrimSpace(raw), "/")
	if base == "" {
		return "cc-private"
	}
	return path.Join(base, "cc-private")
}
func ccInputKeys(prefix string, j DurableVideoJob) []string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		prefix = "cc-private"
	}
	keys := make([]string, j.CCInputCount)
	for i := range keys {
		keys[i] = fmt.Sprintf("%s/inputs/%s/%d", prefix, j.ID, i)
	}
	return keys
}
func cleanupCCInputs(ctx context.Context, store ccInputStore, prefix string, j DurableVideoJob) error {
	if j.CCInputCount == 0 {
		return nil
	}
	if store == nil {
		return ErrCCInputUnavailable
	}
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return store.Delete(clean, ccInputKeys(prefix, j))
}
func (r CCVideoRequest) body(ctx context.Context, j DurableVideoJob, store ccInputStore, prefix string) ([]byte, error) {
	p := j.CCPlan
	media := append(CCMediaList(nil), r.Media...)
	keys := ccInputKeys(prefix, j)
	type uploadJob struct {
		mediaIdx int
		key      string
		typ      string
		data     []byte
	}
	var uploads []uploadJob
	for i, m := range media {
		if !strings.HasPrefix(m.URL, "data:") {
			continue
		}
		if store == nil || len(uploads) >= len(keys) {
			return nil, fmt.Errorf("%w: store unavailable", ErrCCInputUnavailable)
		}
		typ, b, err := decodeCCMedia(m.URL)
		if err != nil {
			return nil, fmt.Errorf("decode inline media %d: %w", i, err)
		}
		uploads = append(uploads, uploadJob{
			mediaIdx: i,
			key:      keys[len(uploads)],
			typ:      typ,
			data:     b,
		})
	}
	if len(uploads) > 0 {
		uploadCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		workers := 4
		if len(uploads) < workers {
			workers = len(uploads)
		}
		sem := make(chan struct{}, workers)
		var (
			wg       sync.WaitGroup
			errOnce  sync.Once
			firstErr error
			signed   = make([]string, len(uploads))
		)
		for idx, item := range uploads {
			wg.Add(1)
			go func(idx int, item uploadJob) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-uploadCtx.Done():
					return
				}
				if uploadCtx.Err() != nil {
					return
				}
				if err := store.Put(uploadCtx, item.key, item.typ, bytes.NewReader(item.data), int64(len(item.data))); err != nil {
					errOnce.Do(func() {
						firstErr = fmt.Errorf("%w: put failed (%v)", ErrCCInputUnavailable, err)
						cancel()
					})
					return
				}
				urlStr, err := store.PresignGet(uploadCtx, item.key, "", time.Hour)
				if err != nil || !strings.HasPrefix(urlStr, "https://") {
					errOnce.Do(func() {
						firstErr = fmt.Errorf("%w: presign failed (%v)", ErrCCInputUnavailable, err)
						cancel()
					})
					return
				}
				signed[idx] = urlStr
			}(idx, item)
		}
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
		for idx, item := range uploads {
			media[item.mediaIdx].URL = signed[idx]
		}
	}
	input := map[string]any{"prompt": r.Prompt}
	if len(media) > 0 {
		input["media"] = media
	}
	return json.Marshal(map[string]any{"model": p.UpstreamModel, "input": input, "parameters": map[string]any{"duration": p.Seconds, "ratio": p.Ratio, "resolution": p.Resolution}})
}

type ccReceipt struct {
	ID     string `json:"task_id"`
	Status string `json:"status"`
	URL    string `json:"object"`
	Reason string `json:"-"`
}

var ccLogURLPattern = regexp.MustCompile(`https?://\S+`)

func sanitizeCCDiagnostic(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = ccLogURLPattern.ReplaceAllString(s, "[redacted-url]")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 200 {
		return string(runes[:200]) + "..."
	}
	return s
}

func decodeCCReceipt(reader io.Reader, expected string) (ccReceipt, error) {
	var r ccReceipt
	b, err := io.ReadAll(io.LimitReader(reader, 256<<10+1))
	if err != nil || len(b) > 256<<10 || json.Unmarshal(b, &r) != nil || expected != "" && r.ID != "" && r.ID != expected {
		return ccReceipt{}, errCCUnconfirmed
	}
	if r.Status == "FAILED" || strings.HasPrefix(r.Status, "FAILED:") {
		if r.URL != "" {
			return ccReceipt{}, errCCUnconfirmed
		}
		if strings.HasPrefix(r.Status, "FAILED:") {
			r.Reason = sanitizeCCDiagnostic(strings.TrimPrefix(r.Status, "FAILED:"))
		}
		r.Status = "FAILED"
		return r, nil
	}
	if expected == "" && !ccNativeID.MatchString(r.ID) {
		return ccReceipt{}, errCCUnconfirmed
	}
	switch r.Status {
	case "SUCCEEDED":
		if expected != "" && (!strings.HasPrefix(r.URL, "https://") || !goodPutVideoMediaURL(r.URL, "video")) {
			return ccReceipt{}, errCCUnconfirmed
		}
		return r, nil
	case "PENDING", "RUNNING":
		return r, nil
	}
	return ccReceipt{}, errCCUnconfirmed
}
func hasCCConflictEvidence(v any, depth int) bool {
	if v == nil {
		return false
	}
	// Fail closed on deeply nested payloads so hidden task receipts can never slip through.
	if depth > 8 {
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		for _, conflictKey := range []string{"task_id", "id", "job_id", "object", "video_url", "url"} {
			if rawVal, exists := x[conflictKey]; exists && rawVal != nil {
				if s, ok := rawVal.(string); !ok || strings.TrimSpace(s) != "" {
					return true
				}
			}
		}
		if rawStatus, exists := x["status"]; exists && rawStatus != nil {
			statusStr, ok := rawStatus.(string)
			if !ok {
				return true
			}
			st := strings.TrimSpace(statusStr)
			if st != "" && st != "FAILED" && !strings.HasPrefix(st, "FAILED:") {
				return true
			}
		}
		for _, child := range x {
			if hasCCConflictEvidence(child, depth+1) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasCCConflictEvidence(item, depth+1) {
				return true
			}
		}
	}
	return false
}

func isCCAmbiguousOrAcceptedText(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" || lower == "null" || lower == "ok" || lower == "true" || lower == "false" {
		return true
	}
	for _, token := range []string{
		"task_id", "job_id", "succeeded", "running", "pending",
		"accepted", "queued", "created", "success", "processing", "in_progress",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func parseCCExplicitRejection(reader io.Reader, statusCode int) (ccReceipt, bool) {
	b, err := io.ReadAll(io.LimitReader(reader, 256<<10+1))
	if err != nil || len(b) > 256<<10 {
		return ccReceipt{}, false
	}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return ccReceipt{}, false
	}
	// If the payload looks like JSON, parse strictly and recursively scan ALL nested
	// objects/arrays for conflicting task receipt evidence before allowing any refund.
	if trimmed[0] == '{' || trimmed[0] == '[' {
		var generic map[string]any
		if json.Unmarshal(trimmed, &generic) != nil || generic == nil {
			return ccReceipt{}, false
		}
		if hasCCConflictEvidence(generic, 0) {
			return ccReceipt{}, false
		}
		reason := ""
		explicitFailed := false
		if rawStatus, exists := generic["status"]; exists && rawStatus != nil {
			if statusStr, ok := rawStatus.(string); ok {
				st := strings.TrimSpace(statusStr)
				if st == "FAILED" || strings.HasPrefix(st, "FAILED:") {
					explicitFailed = true
					if strings.HasPrefix(st, "FAILED:") {
						reason = sanitizeCCDiagnostic(strings.TrimPrefix(st, "FAILED:"))
					}
				}
			}
		}
		// Extract explicit rejection reason from standard error shapes.
		if reason == "" {
			if errObj, ok := generic["error"].(map[string]any); ok {
				if msg, ok := errObj["message"].(string); ok && strings.TrimSpace(msg) != "" {
					reason = sanitizeCCDiagnostic(msg)
				} else if code, ok := errObj["code"].(string); ok && strings.TrimSpace(code) != "" {
					reason = sanitizeCCDiagnostic(code)
				}
			} else if errStr, ok := generic["error"].(string); ok && strings.TrimSpace(errStr) != "" {
				reason = sanitizeCCDiagnostic(errStr)
			}
		}
		if reason == "" {
			for _, field := range []string{"message", "detail", "msg"} {
				if v, ok := generic[field].(string); ok && strings.TrimSpace(v) != "" {
					if !explicitFailed && isCCAmbiguousOrAcceptedText(v) {
						return ccReceipt{}, false
					}
					reason = sanitizeCCDiagnostic(v)
					break
				}
			}
		}
		if reason == "" && explicitFailed {
			reason = fmt.Sprintf("http %d rejected", statusCode)
		}
		if reason == "" {
			return ccReceipt{}, false
		}
		return ccReceipt{Status: "FAILED", Reason: reason}, true
	}
	// Plain-text 4xx rejection from reverse proxy / rate limiter: fail closed on any
	// ambiguous/acceptance-like text.
	if isCCAmbiguousOrAcceptedText(string(trimmed)) {
		return ccReceipt{}, false
	}
	txt := sanitizeCCDiagnostic(string(trimmed))
	if txt == "" {
		return ccReceipt{}, false
	}
	return ccReceipt{Status: "FAILED", Reason: txt}, true
}

func (s *OpenAIGatewayService) sendCC(ctx context.Context, a *Account, native string, body []byte) (ccReceipt, error) {
	if !a.supportsCCVideo() || a.IsShadow() || native != "" && !ccNativeID.MatchString(native) || !runtimegate.SharedWorkAllowed() || ctx.Err() != nil {
		return ccReceipt{}, errCCNotSent
	}
	if _, err := s.validateUpstreamBaseURL(CCVideoOrigin); err != nil {
		return ccReceipt{}, errCCNotSent
	}
	proxy, err := ResolveAccountProxyURL(a)
	if err != nil {
		return ccReceipt{}, errCCNotSent
	}
	token := strings.TrimSpace(a.GetCredential("api_key"))
	if token == "" {
		return ccReceipt{}, errCCNotSent
	}
	target, method := CCVideoOrigin+"/v1/videos", http.MethodPost
	if native != "" {
		method = http.MethodGet
		target += "/" + native
	} else if len(body) == 0 {
		return ccReceipt{}, errCCNotSent
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(ctx))
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return ccReceipt{}, errCCNotSent
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpUpstream.Do(req, proxy, a.ID, a.Concurrency)
	if err != nil {
		logger.L().Warn("cc_video.upstream_transport_error",
			zap.Int64("account_id", a.ID),
			zap.String("method", method),
			zap.Bool("has_native_id", native != ""),
			zap.String("error", sanitizeCCDiagnostic(err.Error())),
		)
		return ccReceipt{}, errCCUnconfirmed
	}
	defer func() { _ = resp.Body.Close() }()
	if native == "" {
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
			// A rejection must not carry a conflicting task receipt; standard 4xx error
			// responses without a task ID are definitive upstream rejections and safe to refund.
			if result, ok := parseCCExplicitRejection(resp.Body, resp.StatusCode); ok {
				logger.L().Warn("cc_video.upstream_rejected",
					zap.Int64("account_id", a.ID),
					zap.Int("http_status", resp.StatusCode),
					zap.String("reason", result.Reason),
				)
				return result, nil
			}
			logger.L().Warn("cc_video.upstream_rejected_unconfirmed",
				zap.Int64("account_id", a.ID),
				zap.Int("http_status", resp.StatusCode),
			)
			return ccReceipt{}, errCCUnconfirmed
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logger.L().Warn("cc_video.upstream_non_2xx",
			zap.Int64("account_id", a.ID),
			zap.String("method", method),
			zap.Int("http_status", resp.StatusCode),
		)
		return ccReceipt{}, errCCUnconfirmed
	}
	return decodeCCReceipt(resp.Body, native)
}
