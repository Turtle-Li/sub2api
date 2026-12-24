package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/lib/pq"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const CCVideoCreate GrokMediaEndpoint = "cc_video_create"

var (
	ccNativeID            = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	ccPublicID            = regexp.MustCompile(`^ccv_[a-f0-9]{32}$`)
	ErrCCInputUnavailable = errors.New("视频参考素材需要私有 COS 存储，当前仅支持纯文本生成")
	ErrCCInputUpload      = errors.New("视频参考素材上传暂时失败或超时，本次未扣费，请稍后重试")
	errCCInvalid          = errors.New("视频参数无效，请检查模型、时长、画幅和参考素材")
	errCCUnconfirmed      = errors.New("CC video outcome unconfirmed; do not resubmit")
	errCCNotSent          = errors.New("CC video not dispatched")
)

func IsCCVideoTaskID(id string) bool { return ccPublicID.MatchString(id) }

// CCVideoSubmitDiagnostic deliberately omits database row details, request
// bodies and arbitrary wrapped error text, which may contain private media.
func CCVideoSubmitDiagnostic(err error) string {
	var pg *pq.Error
	if errors.As(err, &pg) {
		return fmt.Sprintf("SQLSTATE %s (%s) constraint=%s", pg.Code, pg.Code.Name(), pg.Constraint)
	}
	for _, known := range []error{errCCNotSent, ErrGoodPutVideoGroup, ErrBundleNoRoute, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return fmt.Sprintf("%T", err)
}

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
	spec, _ := resolveCCSpecForJob(r.Model)
	res, ratio := spec.canvas(r.Size)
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
	if err != nil || !ValidVideoStudioPrompt(r.Model, r.Prompt) {
		return nil, errCCInvalid
	}
	spec, ok := ccModelSpecFor(r.Model)
	if !ok || r.Seconds < spec.MinSeconds || r.Seconds > spec.MaxSeconds {
		return nil, errCCInvalid
	}
	if err := r.Media.ValidateForModel(r.Model); err != nil {
		return nil, err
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
		if store == nil {
			return nil, ErrCCInputUnavailable
		}
		if len(uploads) >= len(keys) {
			return nil, errCCInvalid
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
		var wg sync.WaitGroup
		var errOnce sync.Once
		signed := make([]string, len(uploads))
		fail := func(stage string, err error) {
			errOnce.Do(func() {
				slog.Warn("cc_video.input_stage_failed", "stage", stage, "job_id", j.ID, "err", CCVideoSubmitDiagnostic(err))
				cancel()
			})
		}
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
					fail("put", err)
					return
				}
				urlStr, err := store.PresignGet(uploadCtx, item.key, "", time.Hour)
				if err != nil || !strings.HasPrefix(urlStr, "https://") {
					fail("presign", err)
					return
				}
				signed[idx] = urlStr
			}(idx, item)
		}
		wg.Wait()
		if uploadCtx.Err() != nil {
			fail("upload", uploadCtx.Err())
			return nil, ErrCCInputUpload
		}
		for idx, item := range uploads {
			media[item.mediaIdx].URL = signed[idx]
		}
	}
	input := map[string]any{"prompt": r.Prompt}
	if len(media) > 0 {
		if p.ProtocolAdapter == "cc_kling_v1" || (p.ProtocolAdapter == "" && currentRegistry().models[p.LogicalModel].ProtocolAdapter == "cc_kling_v1") {
			// Upstream Kling 4.5 accepts images via type "reference_image", treating
			// the first item as first_frame and the second item as last_frame.
			normalized := make(CCMediaList, 0, len(media))
			for _, role := range []string{"first_frame", "last_frame", "reference_image"} {
				for _, m := range media {
					if m.Type == role {
						normalized = append(normalized, CCVideoMedia{Type: "reference_image", URL: m.URL})
					}
				}
			}
			media = normalized
		}
		input["media"] = media
	}
	return json.Marshal(map[string]any{"model": p.UpstreamModel, "input": input, "parameters": map[string]any{
		"duration": p.Seconds, "ratio": p.Ratio, "resolution": p.Resolution,
		"prompt_extend": false, "watermark": false,
	}})
}

type ccReceipt struct {
	ID                 string `json:"task_id"`
	AltID              string `json:"id"`
	Status             string `json:"status"`
	URL                string `json:"-"`
	Reason             string `json:"-"`
	ChannelUnavailable bool   `json:"-"`
	RateLimited        bool   `json:"-"`
	NoOverloadRetry    bool   `json:"-"`
}

const ccReceiptLimit = 256 << 10

var (
	ccLogURLPattern    = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*:)?//\S+|data:\S+`)
	ccLogSecretPattern = regexp.MustCompile(`(?i)(?:bearer\s+|(?:authorization|(?:access[_-]?)?token|api[_-]?key|secret|password|signature|prompt|input|body)"?\s*[:=]\s*|sk-)[\s\S]*`)
	ccRejectionPattern = regexp.MustCompile(`(?i)\b(?:bad request|invalid|denied|forbidden|unauthorized|not found|rejected|failed|too many requests|rate limit(?:ed| exceeded)?|payload too large|unsupported media type|unprocessable entity|insufficient (?:credits|quota|balance))\b|拒绝|无效|错误|失败|超限|限流|余额不足`)
)

func sanitizeCCDiagnostic(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = ccLogSecretPattern.ReplaceAllString(s, "[redacted]")
	s = ccLogURLPattern.ReplaceAllString(strings.ReplaceAll(s, `\/`, `/`), "[redacted-url]")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 200 {
		return string(runes[:197]) + "..."
	}
	return s
}

func decodeCCReceipt(reader io.Reader, expected string) (ccReceipt, error) {
	b, err := io.ReadAll(io.LimitReader(reader, ccReceiptLimit+1))
	if err != nil || len(b) > ccReceiptLimit {
		return ccReceipt{}, errCCUnconfirmed
	}
	return decodeCCReceiptBytes(b, expected)
}

func isCCPollTerminalFailureStatus(upperStatus string) bool {
	base, _, _ := strings.Cut(upperStatus, ":")
	switch strings.TrimSpace(base) {
	case "FAILED", "FAILURE", "CANCELLED", "CANCELED", "EXPIRED", "TIMEOUT", "TIMED_OUT":
		return true
	default:
		return false
	}
}

func decodeCCReceiptBytes(b []byte, expected string) (ccReceipt, error) {
	var r ccReceipt
	if json.Unmarshal(b, &r) != nil || ambiguousReceiptJSON(gjson.ParseBytes(b), 0) {
		return ccReceipt{}, errCCUnconfirmed
	}
	if r.ID != "" && r.AltID != "" && r.ID != r.AltID {
		return ccReceipt{}, errCCUnconfirmed
	}
	echoID := r.ID
	if echoID == "" {
		echoID = r.AltID
	}
	if expected != "" && echoID != "" && echoID != expected {
		return ccReceipt{}, errCCUnconfirmed
	}
	r.Status = strings.TrimSpace(r.Status)
	status := strings.ToUpper(r.Status)
	isExplicitFailure := status == "FAILED" || strings.HasPrefix(status, "FAILED:") || (expected != "" && isCCPollTerminalFailureStatus(status))
	if isExplicitFailure {
		var fields map[string]any
		if json.Unmarshal(b, &fields) != nil {
			return ccReceipt{}, errCCUnconfirmed
		}
		// A poll may echo the known task ID (as "task_id" or OpenAI-style "id")
		// and a non-URL resource type marker ("object": "video"). On create, even a
		// FAILED receipt carrying any ID or non-error object must go to review.
		if expected != "" {
			if r.ID == expected {
				delete(fields, "task_id")
			}
			if r.AltID == expected {
				delete(fields, "id")
			}
			if obj, ok := fields["object"].(string); ok {
				switch strings.ToLower(strings.TrimSpace(obj)) {
				case "", "error", "video", "video.task", "video_task":
					delete(fields, "object")
				}
			}
			// Normalize recognized poll-only terminal failure statuses (e.g. TIMEOUT,
			// CANCELLED, EXPIRED, FAILURE) to FAILED while preserving any ": reason"
			// suffix so conflict-evidence scanning still rejects ambiguous text.
			if rawStatus, ok := fields["status"].(string); ok {
				if _, suffix, hasSuffix := strings.Cut(strings.TrimSpace(rawStatus), ":"); hasSuffix {
					fields["status"] = "FAILED:" + suffix
				} else {
					fields["status"] = "FAILED"
				}
			}
		}
		if hasCCConflictEvidence(fields, 0) {
			return ccReceipt{}, errCCUnconfirmed
		}
		if _, reason, ok := strings.Cut(r.Status, ":"); ok {
			r.Reason = sanitizeCCDiagnostic(reason)
		}
		if r.Reason == "" {
			if errObj, ok := fields["error"].(map[string]any); ok {
				if msg, ok := errObj["message"].(string); ok {
					r.Reason = sanitizeCCDiagnostic(msg)
				}
			} else if errStr, ok := fields["error"].(string); ok {
				r.Reason = sanitizeCCDiagnostic(errStr)
			}
		}
		if r.Reason == "" {
			for _, key := range []string{"message", "reason", "detail", "msg"} {
				if msg, ok := fields[key].(string); ok && strings.TrimSpace(msg) != "" {
					r.Reason = sanitizeCCDiagnostic(msg)
					break
				}
			}
		}
		if r.Reason == "" {
			nested, _ := fields["error"].(map[string]any)
			for _, obj := range []map[string]any{nested, fields} {
				if code, ok := obj["code"].(string); ok && ccOverloadPattern.MatchString(code) {
					r.Reason = sanitizeCCDiagnostic(code)
					break
				}
			}
		}
		if r.Reason == "" && expected != "" && status != "FAILED" {
			r.Reason = sanitizeCCDiagnostic(strings.ToLower(r.Status))
		}
		r.NoOverloadRetry = (status != "FAILED" && !strings.HasPrefix(status, "FAILED:")) || ccRejectsOverloadRetry(fields)
		r.Status = "FAILED"
		return r, nil
	}
	if expected == "" && !ccNativeID.MatchString(r.ID) {
		return ccReceipt{}, errCCUnconfirmed
	}
	r.Status = status
	switch status {
	case "SUCCEEDED":
		// A missing or unusable signed URL does not negate an authenticated success.
		if object := gjson.GetBytes(b, "object"); object.Type == gjson.String {
			r.URL = object.Str
		}
		return r, nil
	case "PENDING", "QUEUED", "ACCEPTED":
		r.Status = "PENDING"
		return r, nil
	case "RUNNING", "PROCESSING", "IN_PROGRESS":
		r.Status = "RUNNING"
		return r, nil
	}
	return ccReceipt{}, errCCUnconfirmed
}

// encoding/json silently overwrites duplicate fields. Never make a paid
// retry/refund decision from a receipt that can be interpreted two ways.
func ambiguousReceiptJSON(v gjson.Result, depth int) bool {
	if depth > 8 || v.IsObject() && hasDuplicateJSONObjectKeys(v) {
		return true
	}
	var ambiguous bool
	if v.IsObject() || v.IsArray() {
		v.ForEach(func(_, child gjson.Result) bool {
			ambiguous = ambiguousReceiptJSON(child, depth+1)
			return !ambiguous
		})
	}
	return ambiguous
}

func hasCCConflictEvidence(v any, depth int) bool {
	return ccConflictEvidence(v, depth, false)
}

func ccConflictEvidence(v any, depth int, errorDomain bool) bool {
	if depth > 8 {
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		for key, child := range x {
			key = strings.ToLower(key)
			text, isText := child.(string)
			text = strings.TrimSpace(text)
			present := child != nil && (!isText || text != "")
			switch key {
			case "task_id", "taskid", "job_id", "jobid", "video_url", "videourl":
				if present {
					return true
				}
			case "id", "url":
				if present && !errorDomain {
					return true
				}
			case "object":
				if present && !strings.EqualFold(text, "error") {
					return true
				}
			case "status", "state":
				switch s := child.(type) {
				case nil:
				case bool:
					if s {
						return true
					}
				case float64:
					if s < 400 || s >= 600 || s != float64(int(s)) {
						return true
					}
				case string:
					st := strings.ToUpper(text)
					if st != "" && (isCCAmbiguousOrAcceptedText(st) || (!errorDomain && st != "ERROR" && st != "FAILED" && !strings.HasPrefix(st, "FAILED:") && st != "INVALID_ARGUMENT")) {
						return true
					}
				default:
					return true
				}
			case "success", "accepted", "queued", "processing":
				if present && child != false && !strings.EqualFold(text, "false") {
					return true
				}
			case "error", "message", "reason", "detail", "msg", "code":
				if isText && text != "" && isCCAmbiguousOrAcceptedText(text) {
					return true
				}
			}
			if ccConflictEvidence(child, depth+1, key == "error") {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if ccConflictEvidence(item, depth+1, errorDomain) {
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
		"task_id", "taskid", "job_id", "jobid", "succeeded", "running", "pending",
		"accepted", "queued", "created", "success", "processing", "in_progress", "in progress", "check later", "check_later", "please wait",
		"已受理", "排队中", "处理中", "生成中", "已创建", "已成功",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func parseCCExplicitRejection(reader io.Reader, statusCode int) (ccReceipt, bool) {
	b, err := io.ReadAll(io.LimitReader(reader, ccReceiptLimit+1))
	if err != nil || len(b) > ccReceiptLimit {
		return ccReceipt{}, false
	}
	return ccRejectionBytes(b, statusCode)
}

var (
	ccChannelUnavailable = regexp.MustCompile(`(?i)\b(?:no available channels?|channel unavailable|channel_not_found|model_not_found|model_not_available|model not found)\b|已下架|暂不可用|无可用渠道|未找到可用渠道|模型\s*(?:[a-z0-9_.-]+\s*)?(?:不存在|尚?未上架)`)
	ccUnsafe503          = regexp.MustCompile(`(?i)[<>]|timeout|timed[ _-]?out|overload|\b(?:task|job)[ _-]?id\b|\b(?:unknown|uncertain|unconfirmed|already|duplicate|retry|try[ _-]?again|later|check|lookup|outcome)\b|超时|过载|未知|不确定|未确认|重复|稍后`)
)

func normalizeCC503Key(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			_, _ = b.WriteRune(r)
		}
	}
	return b.String()
}

func isAllowedCC503Key(norm string) bool {
	switch norm {
	case "error", "message", "msg", "detail", "code", "type", "status", "param", "requestid", "traceid", "success":
		return true
	default:
		return false
	}
}

var cc503TokenReplacer = strings.NewReplacer("_", " ", "-", " ", "/", " ", ".", " ", ":", " ")

func ccUnsafe503String(s string) bool {
	if ccUnsafe503.MatchString(s) || (strings.TrimSpace(s) != "" && isCCAmbiguousOrAcceptedText(s)) {
		return true
	}
	norm := cc503TokenReplacer.Replace(s)
	return norm != s && (ccUnsafe503.MatchString(norm) || (strings.TrimSpace(norm) != "" && isCCAmbiguousOrAcceptedText(norm)))
}

// A 503 is normally ambiguous. Allow a refund only on a strictly shaped error
// envelope whose keys all belong to the known error allowlist and whose values
// carry no acceptance, partial receipt, timeout, overload, or unknown-outcome cues.
func ccValid503Object(obj map[string]any, depth int) bool {
	if obj == nil || depth > 2 {
		return false
	}
	for rawKey, child := range obj {
		norm := normalizeCC503Key(rawKey)
		if !isAllowedCC503Key(norm) {
			return false
		}
		switch norm {
		case "error":
			switch v := child.(type) {
			case nil:
			case string:
				if ccUnsafe503String(v) {
					return false
				}
			case map[string]any:
				if depth >= 1 || !ccValid503Object(v, depth+1) {
					return false
				}
			default:
				return false
			}
		case "success":
			if child != nil && child != false {
				return false
			}
		case "status":
			switch v := child.(type) {
			case nil:
			case float64:
				if v != http.StatusServiceUnavailable {
					return false
				}
			case string:
				st := strings.ToLower(strings.TrimSpace(v))
				if st != "" && st != "error" && st != "failed" {
					return false
				}
			default:
				return false
			}
		default:
			switch v := child.(type) {
			case nil:
			case string:
				if ccUnsafe503String(v) {
					return false
				}
			case float64:
			case bool:
				if v {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

func ccChannelRejection(fields map[string]any) (ccReceipt, bool) {
	if !ccValid503Object(fields, 0) {
		return ccReceipt{}, false
	}
	nested, _ := fields["error"].(map[string]any)
	for _, obj := range []map[string]any{nested, fields} {
		for _, key := range []string{"message", "error", "detail", "msg", "code", "type"} {
			if text, ok := obj[key].(string); ok && ccChannelUnavailable.MatchString(text) && !ccUnsafe503String(text) {
				return ccReceipt{Status: "FAILED", Reason: sanitizeCCDiagnostic(text), ChannelUnavailable: true}, true
			}
		}
	}
	return ccReceipt{}, false
}

func ccRejectionBytes(b []byte, statusCode int) (ccReceipt, bool) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || len(b) > ccReceiptLimit || !utf8.Valid(b) || statusCode < 400 || (statusCode >= 500 && statusCode != http.StatusServiceUnavailable) {
		return ccReceipt{}, false
	}
	// If the payload looks like JSON, parse strictly and recursively scan ALL nested
	// objects/arrays for conflicting task receipt evidence before allowing any refund.
	if trimmed[0] == '{' || trimmed[0] == '[' || trimmed[0] == '"' {
		var generic map[string]any
		if json.Unmarshal(trimmed, &generic) != nil || generic == nil {
			return ccReceipt{}, false
		}
		if ambiguousReceiptJSON(gjson.ParseBytes(trimmed), 0) || hasCCConflictEvidence(generic, 0) {
			return ccReceipt{}, false
		}
		if statusCode == http.StatusServiceUnavailable {
			return ccChannelRejection(generic)
		}
		reason := ""
		explicitFailed := false
		if rawStatus, exists := generic["status"]; exists && rawStatus != nil {
			if statusStr, ok := rawStatus.(string); ok {
				st := strings.ToUpper(strings.TrimSpace(statusStr))
				if st == "FAILED" || strings.HasPrefix(st, "FAILED:") {
					explicitFailed = true
					if strings.HasPrefix(st, "FAILED:") {
						_, detail, _ := strings.Cut(statusStr, ":")
						reason = sanitizeCCDiagnostic(detail)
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
			for _, field := range []string{"message", "reason", "detail", "msg"} {
				if v, ok := generic[field].(string); ok && strings.TrimSpace(v) != "" {
					reason = sanitizeCCDiagnostic(v)
					break
				}
			}
		}
		code, _ := generic["code"].(string)
		if reason == "" && (ccChannelUnavailable.MatchString(code) || ccOverloadPattern.MatchString(code)) {
			reason = sanitizeCCDiagnostic(code)
		}
		if reason == "" && explicitFailed {
			reason = fmt.Sprintf("http %d rejected", statusCode)
		}
		if reason == "" {
			return ccReceipt{}, false
		}
		unavailable := ccChannelUnavailable.MatchString(reason) || ccChannelUnavailable.MatchString(code)
		if obj, ok := generic["error"].(map[string]any); ok {
			code, _ := obj["code"].(string)
			unavailable = unavailable || ccChannelUnavailable.MatchString(code)
		}
		return ccReceipt{Status: "FAILED", Reason: reason, ChannelUnavailable: unavailable, NoOverloadRetry: ccRejectsOverloadRetry(generic)}, true
	}
	if statusCode == http.StatusServiceUnavailable {
		if bytes.ContainsAny(trimmed, `{}[]"`) {
			return ccReceipt{}, false
		}
		return ccChannelRejection(map[string]any{"message": string(trimmed)})
	}
	// Plain-text 4xx rejection from reverse proxy / rate limiter: fail closed on any
	// ambiguous/acceptance-like text.
	if bytes.ContainsAny(trimmed, `<>[]{}"`) || isCCAmbiguousOrAcceptedText(string(trimmed)) || (!ccRejectionPattern.Match(trimmed) && !ccChannelUnavailable.Match(trimmed) && !ccOverloadPattern.Match(trimmed)) {
		return ccReceipt{}, false
	}
	txt := sanitizeCCDiagnostic(string(trimmed))
	if txt == "" {
		return ccReceipt{}, false
	}
	return ccReceipt{Status: "FAILED", Reason: txt, ChannelUnavailable: ccChannelUnavailable.MatchString(txt)}, true
}

// Only log known field names and diagnostic vocabulary. Even an error message
// (or an arbitrary JSON key) can contain the original prompt or credentials.
var ccDiagnosticWords = regexp.MustCompile(`(?i)\b(?:[45]\d\d|internal server error|bad gateway|gateway timeout|service unavailable|overloaded|upstream|timeout|temporarily unavailable|rate limited|too many requests|invalid_argument|unauthorized|forbidden|rejected|failed|error|accepted|pending|queued|running|processing|succeeded)\b|服务不可用|超时|限流|已受理|排队中|处理中|生成中`)

func ccDiagnosticFields(b []byte, readErr error) []zap.Field {
	keys := []string{}
	var fields map[string]any
	summary := "non-JSON response"
	var texts []string
	switch {
	case readErr != nil:
		summary = "incomplete response"
	case len(b) > ccReceiptLimit:
		summary = "response exceeds limit"
	case len(bytes.TrimSpace(b)) == 0:
		summary = "empty response"
	case json.Unmarshal(b, &fields) == nil && fields != nil:
		summary = "JSON response"
		for key := range fields {
			switch key {
			case "error", "message", "msg", "detail", "code", "status", "state", "data", "result", "task_id", "taskId", "jobId", "job_id", "id", "object", "video_url", "request_id", "type", "success":
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		keys = keys[:min(len(keys), 10)]
		errFields, _ := fields["error"].(map[string]any)
		for _, m := range []map[string]any{fields, errFields} {
			for _, k := range []string{"status", "code", "error", "message", "detail", "msg"} {
				if text, ok := m[k].(string); ok {
					texts = append(texts, text)
				}
			}
		}
	default:
		texts = append(texts, string(b))
	}
	for _, text := range texts {
		if words := ccDiagnosticWords.FindAllString(sanitizeCCDiagnostic(text), 6); len(words) > 0 {
			summary += ": " + strings.Join(words, " ")
		}
	}
	return []zap.Field{zap.Int("body_len", len(b)), zap.Strings("top_keys", keys), zap.String("diagnostic", sanitizeCCDiagnostic(summary))}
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
	b, readErr := io.ReadAll(io.LimitReader(resp.Body, ccReceiptLimit+1))
	unconfirmed := func(event string) (ccReceipt, error) {
		fields := append(ccDiagnosticFields(b, readErr), zap.Int64("account_id", a.ID), zap.String("method", method), zap.Int("http_status", resp.StatusCode))
		logger.L().Warn(event, fields...)
		return ccReceipt{}, errCCUnconfirmed
	}
	complete := readErr == nil && len(b) <= ccReceiptLimit && (resp.ContentLength <= 0 || int64(len(b)) == resp.ContentLength) &&
		!strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html")
	if native == "" {
		switch resp.StatusCode {
		case http.StatusServiceUnavailable, http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
			// Only a complete, conflict-free rejection is safe to refund.
			if result, ok := ccRejectionBytes(b, resp.StatusCode); complete && ok {
				result.RateLimited = resp.StatusCode == http.StatusTooManyRequests
				if !result.RateLimited && resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusUnprocessableEntity {
					result.NoOverloadRetry = true // auth, resource, media, and channel errors
				}
				logger.L().Warn("cc_video.upstream_rejected",
					zap.Int64("account_id", a.ID),
					zap.Int("http_status", resp.StatusCode),
					zap.String("reason", result.Reason),
				)
				return result, nil
			}
			return unconfirmed("cc_video.upstream_rejected_unconfirmed")
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return unconfirmed("cc_video.upstream_non_2xx")
	}
	if complete {
		if receipt, err := decodeCCReceiptBytes(b, native); err == nil {
			return receipt, nil
		}
	}
	return unconfirmed("cc_video.upstream_receipt_unconfirmed")
}
