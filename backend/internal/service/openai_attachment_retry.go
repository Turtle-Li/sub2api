package service

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	ag "github.com/Wei-Shaw/sub2api/internal/service/attachment_gateway"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// OpenAIAttachmentTurn is created only for a real publication. A failed URL
// and its inline retry are ONE admission/settlement, not two account attempts.
type OpenAIAttachmentTurn struct {
	mu                  sync.Mutex
	permit              *ag.URLPermit
	fallback            *ag.URLFallback
	maxBytes            int64
	maxCount, maxInline int
	observeOnly         bool
	dropped             bool
}

func (h *OpenAIWSIngressHooks) attachment(turn int) *OpenAIAttachmentTurn {
	if h == nil || h.AttachmentTurn == nil {
		return nil
	}
	return h.AttachmentTurn(turn)
}

// The duplex passthrough relay cannot retract opaque socket state. Validate
// ownership at send time and keep no request bytes for that transport.
func (t *OpenAIAttachmentTurn) observePassthrough(body []byte) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fallback != nil {
		_, t.observeOnly = t.fallback.Restore(body, 0, false)
		t.fallback.DropImages()
	}
}

func NewOpenAIAttachmentTurn(permit *ag.URLPermit, fallback *ag.URLFallback, maxBytes int64, cfg config.AttachmentGatewayConfig) *OpenAIAttachmentTurn {
	if permit == nil || fallback == nil {
		return nil
	}
	t := &OpenAIAttachmentTurn{permit: permit, fallback: fallback, maxBytes: maxBytes}
	if cfg.RequestBudgetEnabled && cfg.RequestBudgetEnforce {
		t.maxCount, t.maxInline = cfg.MaxInlineAttachmentCount, cfg.MaxInlineAttachmentBytes
		if maxBytes == 0 || int64(cfg.MaxForwardBodyBytes) < maxBytes {
			t.maxBytes = int64(cfg.MaxForwardBodyBytes)
		}
	}
	return t
}

func (t *OpenAIAttachmentTurn) Finish(success bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fallback == nil {
		return
	}
	t.fallback = nil
	outcome := ag.URLInconclusive
	if success {
		outcome = ag.URLDownloaded
	}
	if state, _ := t.permit.Finish(outcome); state == "recovered" {
		logger.L().Info("openai.attachment_url_probe", zap.String("url_breaker_state", state))
	}
}

func (t *OpenAIAttachmentTurn) committed() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fallback != nil && !t.dropped {
		t.fallback.DropImages()
		t.dropped = true
	}
}

// A plugin hand-off or paid reserve may already have been billed. Keep
// ownership evidence for the breaker, but release the replay material.
func (t *OpenAIAttachmentTurn) guardResponse(ctx context.Context, account *Account, resp *http.Response) {
	if t == nil {
		return
	}
	if _, plugin := resp.Body.(*pluginResponseBody); plugin || isOpenAIPaidFallbackResetRetryBlocked(ctx, account) {
		t.committed()
	}
}

// HTTP 200 is only the transport status of an error event. Require a
// validation error, never infer rejection from arbitrary response text.
func openAIAttachmentDownloadFailure(status int, payload []byte) bool {
	if status != http.StatusBadRequest && status != http.StatusOK {
		return false
	}
	if !gjson.ValidBytes(payload) {
		return false
	}
	event := gjson.GetBytes(payload, "type").String()
	if status == http.StatusOK && event != "error" && event != "response.failed" {
		return false
	}
	code, typ, msg := parseOpenAIWSFailureEventFields(event, payload)
	switch code {
	case "", "invalid_value", "invalid_request_error", "invalid_image_url", "invalid_file_url", "image_download_failed":
	default:
		return false
	}
	if typ != "" && typ != "invalid_request_error" && typ != "invalid_request_err" {
		return false
	}
	if status == http.StatusOK && typ == "" && code == "" {
		return false
	}
	msg = strings.ToLower(msg)
	if !strings.HasPrefix(msg, "unable to download content from the provided url") &&
		strings.TrimSuffix(msg, ".") != "error while downloading file" && !strings.HasPrefix(msg, "timeout while downloading") {
		return false
	}
	for _, value := range gjson.GetManyBytes(payload, "status", "status_code", "error.status", "error.status_code", "response.error.status", "response.error.status_code") {
		if v := value.Int(); v != 0 && v != http.StatusBadRequest {
			return false
		}
	}
	return true
}

func (t *OpenAIAttachmentTurn) rejectHTTP(ctx context.Context, c *gin.Context, body []byte, status int, payload []byte, safe bool) []byte {
	if t == nil || !openAIAttachmentDownloadFailure(status, payload) {
		return nil
	}
	// Semantic failover intentionally ignores heartbeat bytes. This narrower
	// retry must join the heartbeat writer before testing the actual boundary.
	safe = safe && !StopOpenAICompactSSEKeepaliveCommitted(c) && !c.Writer.Written()
	return t.rejectConfirmed(ctx, body, payload, safe)
}

func (t *OpenAIAttachmentTurn) reject(ctx context.Context, body []byte, status int, payload []byte, safe bool) []byte {
	if t == nil || !openAIAttachmentDownloadFailure(status, payload) {
		return nil
	}
	return t.rejectConfirmed(ctx, body, payload, safe)
}

func (t *OpenAIAttachmentTurn) rejectConfirmed(ctx context.Context, body, payload []byte, safe bool) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fallback == nil {
		return nil
	}
	for _, v := range gjson.GetManyBytes(payload, "usage", "response.usage", "response.output", "output") {
		if v.Exists() && v.Type != gjson.Null && v.Raw != "[]" {
			safe = false
		}
	}
	var inline []byte
	attributable := t.observeOnly
	if !attributable {
		inline, attributable = t.fallback.Restore(body, t.maxBytes, safe && !t.dropped && ctx.Err() == nil)
	}
	if !attributable {
		return nil
	}
	t.fallback = nil
	state, cooldown := t.permit.Finish(ag.URLDownloadFailed)
	if inline != nil && t.maxCount > 0 {
		stats, err := ag.InspectInlineAttachments(inline)
		if err != nil || stats.Count > t.maxCount || stats.Bytes > t.maxInline {
			inline = nil
		}
	}
	logger.L().Warn("openai.attachment_url_download_failed", zap.String("url_breaker_state", state),
		zap.Duration("cooldown", cooldown), zap.Bool("inline_retry", inline != nil), zap.Int("inline_retry_bytes", len(inline)))
	return inline
}

type attachmentTurnKey struct{}

func WithOpenAIAttachmentTurn(ctx context.Context, t *OpenAIAttachmentTurn) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, attachmentTurnKey{}, t)
}

func attachmentTurn(ctx context.Context) *OpenAIAttachmentTurn {
	t, _ := ctx.Value(attachmentTurnKey{}).(*OpenAIAttachmentTurn)
	return t
}

// Only response readers see the mapped body. Never persist this context on
// the request, session, accounting task, or replay history.
type attachmentWireKey struct{}

func attachmentResponseContext(ctx context.Context, body []byte) context.Context {
	if attachmentTurn(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, attachmentWireKey{}, body)
}

type openAIInlineRetry struct{ body, recoveredParent []byte }

func (*openAIInlineRetry) Error() string { return "retry rejected attachment inline" }

func attachmentStreamRetry(ctx context.Context, c *gin.Context, payload []byte, safe bool) error {
	t := attachmentTurn(ctx)
	if t == nil {
		return nil
	}
	body, _ := ctx.Value(attachmentWireKey{}).([]byte)
	if inline := t.rejectHTTP(ctx, c, body, http.StatusOK, payload, safe); inline != nil {
		return &openAIInlineRetry{body: inline}
	}
	return nil
}

func attachmentBufferedRetry(ctx context.Context, c *gin.Context, data []byte) error {
	if attachmentTurn(ctx) == nil || !bodyHasSSEFraming(data) || !bytes.Contains(data, []byte(`"error"`)) {
		return nil
	}
	// A buffered response may still contain generated output before failure.
	safe := true
	var payload []byte
	forEachOpenAISSEFrame(string(data), func(event string, raw []byte) {
		switch event {
		case "error", "response.failed":
			payload = raw
		case "response.completed", "response.done":
			safe, payload = false, nil
		default:
			if !isOpenAIWSIngressPreambleMetadata(event) {
				safe = false
			}
		}
	})
	if payload == nil {
		return nil
	}
	return attachmentStreamRetry(ctx, c, payload, safe)
}
