package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/tidwall/gjson"
)

const heygenAvatarPath = "/v3/models/avatars"

type HeyGenTaskState string

const (
	HeyGenTaskStateRunning HeyGenTaskState = "running"
	HeyGenTaskStateSuccess HeyGenTaskState = "success"
	HeyGenTaskStateFailed  HeyGenTaskState = "failed"
	HeyGenTaskStateUnknown HeyGenTaskState = "unknown"
)

type HeyGenTaskSnapshot struct {
	VideoID   string
	State     HeyGenTaskState
	OutputURL string `json:"-"`
	ErrorCode string
	Duration  float64
}

func heygenReady(c config.DigitalHumanConfig) bool {
	return c.HeyGenEnabled && c.HeyGenBaseURL != "" && strings.TrimSpace(c.HeyGenAPIKey) != ""
}

func (d *DigitalHumanDispatcher) heygenReader() (*dhAdapter, error) {
	c := d.Config()
	if !c.Enabled || !heygenReady(c) {
		return nil, &DigitalHumanError{Provider: "heygen", Code: "DISABLED"}
	}
	return &dhAdapter{name: "heygen", cfg: &c}, nil
}

func buildHeyGenAvatarPayload(c *config.DigitalHumanConfig, r DigitalHumanRequest) (map[string]any, error) {
	if r.InputKind != DigitalHumanInputPortraitImage && r.InputKind != DigitalHumanInputPlateVideo {
		return nil, &DigitalHumanError{Provider: "heygen", Code: "INVALID_INPUT"}
	}
	resolution := firstNonEmpty(r.TargetSize, c.HeyGenDefaultResolution, DigitalHumanSize1080P)
	if !dhMediaURL(r.VideoURL) || !dhMediaURL(r.AudioURL) || resolution != DigitalHumanSize1080P || (r.CropMode != "" && r.CropMode != DigitalHumanCropNone) {
		return nil, &DigitalHumanError{Provider: "heygen", Code: "INVALID_INPUT"}
	}
	refField := "reference_images"
	if r.InputKind == DigitalHumanInputPlateVideo {
		refField = "reference_videos"
	}
	payload := map[string]any{
		"model":      firstNonEmpty(c.HeyGenModel, "heygen-avatar-6-turbo"),
		"audio":      map[string]any{"type": "url", "url": r.AudioURL},
		refField:     []map[string]any{{"type": "url", "url": r.VideoURL}},
		"resolution": resolution,
	}
	if prompt := []rune(strings.TrimSpace(r.Prompt)); len(prompt) > 0 {
		payload["motion_prompt"] = string(prompt[:min(1200, len(prompt))])
	}
	if c.HeyGenMotionExpressiveness == "less" {
		payload["motion_expressiveness"] = "less"
	}
	if c.HeyGenServiceTier == "fast" {
		payload["service_tier"] = "fast"
	}
	return payload, nil
}

// Never surface a response body, signed URL, transport error or provider message.
func (a *dhAdapter) heygenHTTP(ctx context.Context, method, path string, body []byte, dst any) (int, time.Duration, *DigitalHumanError) {
	var reader io.Reader
	if method == http.MethodGet {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	} else {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.cfg.HeyGenBaseURL, "/")+path, reader)
	if err != nil {
		return 0, 0, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	req.Header.Set("X-Api-Key", a.cfg.HeyGenAPIKey)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := dhClient.Do(req)
	if err != nil {
		slog.Warn("digital_human.provider_transport_error", "provider", a.name, "method", method, "err_kind", dhTransportErrorKind(err))
		var op *net.OpError
		if method == http.MethodPost && errors.As(err, &op) && op.Op == "dial" && ctx.Err() == nil {
			return 0, 0, a.heygenRefusal("UNREACHABLE")
		}
		return 0, 0, a.failure("TRANSPORT_ERROR", "")
	}
	defer func() { _ = resp.Body.Close() }()
	status := resp.StatusCode
	var retry time.Duration
	if status == http.StatusTooManyRequests {
		if n, e := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); e == nil && n >= 0 {
			retry = time.Duration(min(600, max(1, n))) * time.Second
		}
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return status, retry, a.failure("INVALID_RESPONSE", "")
	}
	data = bytes.TrimSpace(data)
	object := bytes.HasPrefix(data, []byte("{"))
	if status < 200 || status >= 300 {
		slog.Warn("digital_human.provider_http_error", "provider", a.name, "method", method, "status", status)
		if method == http.MethodPost && !object && !bytes.Contains(bytes.ToLower(data), []byte("video_id")) {
			switch status {
			case 429, 503, 401, 402, 403, http.StatusUnprocessableEntity:
				return status, retry, a.heygenSubmitError(status, "", retry)
			}
		}
	}
	if !object || json.Unmarshal(data, dst) != nil || ambiguousReceiptJSON(gjson.ParseBytes(data), 0) {
		return status, retry, a.failure("INVALID_RESPONSE", "")
	}
	return status, retry, nil
}

// Decode error codes separately: an unexpected error envelope must never hide a receipt.
type heygenErrorFields struct {
	Error json.RawMessage `json:"error"`
	Code  json.RawMessage `json:"code"`
}

func (e heygenErrorFields) code() string {
	var obj struct {
		Code string `json:"code"`
	}
	var val string
	_ = json.Unmarshal(e.Error, &obj)
	if obj.Code != "" {
		return obj.Code
	}
	if json.Unmarshal(e.Error, &val) == nil && val != "" {
		return val
	}
	_ = json.Unmarshal(e.Code, &val)
	return val
}

func heygenFailureCode(raw string) string {
	code := strings.ToLower(raw)
	switch {
	case strings.Contains(code, "rate_limit"), strings.Contains(code, "concurrency"), strings.Contains(code, "quota"):
		return "QUOTA_EXCEEDED"
	case strings.Contains(code, "credit"), strings.Contains(code, "insufficient_balance"), strings.Contains(code, "payment_required"):
		return "CREDIT_INSUFFICIENT"
	case strings.Contains(code, "moderation"), strings.Contains(code, "safety"), strings.Contains(code, "audit"), strings.Contains(code, "policy"):
		return "AUDIT_REJECTED"
	case strings.Contains(code, "realistic_human"):
		return "REALISTIC_HUMAN_VIDEO_NOT_ALLOWED"
	case strings.Contains(code, "invalid_"), strings.Contains(code, "bad_request"):
		return "BAD_REQUEST"
	default:
		return "HEYGEN_FAILED"
	}
}

func (a *dhAdapter) heygenRefusal(code string) *DigitalHumanError {
	e := a.refusal(code)
	e.Stage, e.RefundEligible, e.UpstreamCode = "submit", true, dhSafeUpstreamCode(code)
	return e
}

func (a *dhAdapter) heygenSubmitError(status int, raw string, retry time.Duration) *DigitalHumanError {
	code := heygenFailureCode(raw)
	switch {
	case status >= 200 && status < 300:
		return a.failure("INVALID_RESPONSE", "")
	case status >= 500 && status != 503:
		return a.failure("SUBMIT_FAILED", "")
	case code == "REALISTIC_HUMAN_VIDEO_NOT_ALLOWED":
	case status == http.StatusUnprocessableEntity:
		// The caller has already ruled out a receipt, even on non-2xx responses.
		code = "BAD_REQUEST"
	case status == 429 || code == "QUOTA_EXCEEDED":
		e := a.heygenRefusal("QUOTA_EXCEEDED")
		if retry > 0 {
			e.CooldownHint = retry
		}
		return e
	case status == 503:
		return a.heygenRefusal("503")
	case status == 402 || code == "CREDIT_INSUFFICIENT":
		return a.heygenRefusal("CREDIT_INSUFFICIENT")
	case code == "AUDIT_REJECTED":
	case status == 400 || code == "BAD_REQUEST":
		code = "BAD_REQUEST"
	case status == 401:
		code = "UNAUTHORIZED"
	case status == 403:
		code = "FORBIDDEN"
	default:
		return a.failure("SUBMIT_FAILED", "")
	}
	return &DigitalHumanError{Provider: a.name, Code: code, Stage: "submit", UpstreamCode: code, RefundEligible: true}
}

type heygenIDs struct {
	ID      string `json:"id"`
	VideoID string `json:"video_id"`
}

func (ids heygenIDs) matches(id string) bool {
	return (ids.ID == "" || ids.ID == id) && (ids.VideoID == "" || ids.VideoID == id)
}

func (a *dhAdapter) heygen(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	payload, err := buildHeyGenAvatarPayload(a.cfg, r)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	var reply struct {
		heygenIDs
		heygenErrorFields
		Data heygenIDs `json:"data"`
	}
	status, retry, failure := a.heygenHTTP(ctx, http.MethodPost, heygenAvatarPath, body, &reply)
	if failure != nil {
		return nil, failure
	}
	// Do not trim IDs: even whitespace in a non-empty ID is ambiguous acceptance.
	id := ""
	for _, candidate := range []string{reply.Data.VideoID, reply.Data.ID, reply.VideoID, reply.ID} {
		if candidate != "" {
			id = candidate
			break
		}
	}
	if id == "" {
		return nil, a.heygenSubmitError(status, reply.code(), retry)
	}
	if a.safeID(id) == "" || !reply.matches(id) || !reply.Data.matches(id) {
		return nil, a.failure("INVALID_RESPONSE", "")
	}
	if r.onSubmission != nil && r.onSubmission(a.name, id, "") != nil {
		return nil, a.failure("SUBMISSION_PERSIST_FAILED", id)
	}
	return a.pollHeyGen(ctx, id, r.AudioSeconds)
}

type heygenVideo struct {
	heygenIDs
	Status      string  `json:"status"`
	VideoURL    string  `json:"video_url"`
	Duration    float64 `json:"duration"`
	FailureCode string  `json:"failure_code"`
}

func (d *DigitalHumanDispatcher) QueryHeyGenTask(ctx context.Context, videoID string) (*HeyGenTaskSnapshot, error) {
	a, err := d.heygenReader()
	if err != nil {
		return nil, err
	}
	return a.queryHeyGen(ctx, videoID)
}

func (a *dhAdapter) queryHeyGen(ctx context.Context, id string) (*HeyGenTaskSnapshot, error) {
	if a.safeID(id) == "" {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	var reply struct {
		heygenVideo
		Data *heygenVideo `json:"data"`
		heygenErrorFields
	}
	status, _, failure := a.heygenHTTP(ctx, http.MethodGet, "/v3/models/videos/"+id, nil, &reply)
	if failure != nil || status < 200 || status >= 300 || reply.code() != "" {
		return nil, &DigitalHumanError{Provider: a.name, Code: "QUERY_FAILED", Stage: "poll"}
	}
	v := reply.Data
	if v == nil {
		v = &reply.heygenVideo
	}
	s := &HeyGenTaskSnapshot{VideoID: id, State: HeyGenTaskStateUnknown}
	if !reply.matches(id) || !v.matches(id) || (reply.Data != nil && reply.Status != "" && !strings.EqualFold(reply.Status, v.Status)) {
		return s, nil
	}
	switch strings.ToLower(strings.TrimSpace(v.Status)) {
	case "pending", "queued", "waiting", "processing", "in_progress", "running":
		s.State = HeyGenTaskStateRunning
	case "completed", "succeeded", "success":
		if !dhMediaURL(v.VideoURL) || strings.Contains(v.VideoURL, a.cfg.HeyGenAPIKey) {
			s.ErrorCode = "INVALID_OUTPUT"
			return s, nil
		}
		s.State, s.OutputURL, s.Duration = HeyGenTaskStateSuccess, v.VideoURL, v.Duration
	case "failed", "cancelled", "canceled":
		if v.VideoURL == "" && reply.VideoURL == "" {
			s.State, s.ErrorCode = HeyGenTaskStateFailed, heygenFailureCode(v.FailureCode)
		}
	}
	return s, nil
}

func (snap *HeyGenTaskSnapshot) result(c *config.DigitalHumanConfig, audioSeconds int) *DigitalHumanResult {
	billed := snap.Duration
	if billed <= 0 {
		billed = float64(audioSeconds)
	}
	rate := c.HeyGenRateUSDPerSec
	if c.HeyGenServiceTier == "fast" {
		rate *= 2
	}
	return &DigitalHumanResult{Provider: "heygen", OutputURL: snap.OutputURL, ExternalJobID: snap.VideoID, DurationSec: snap.Duration, BilledSec: billed, EstimatedCostUSD: billed * rate}
}

func (snap *HeyGenTaskSnapshot) terminalError() *DigitalHumanError {
	return &DigitalHumanError{Provider: "heygen", ExternalJobID: snap.VideoID, Code: snap.ErrorCode, Stage: "poll", UpstreamCode: snap.ErrorCode, RefundEligible: true}
}

func (a *dhAdapter) pollHeyGen(ctx context.Context, id string, audioSeconds int) (*DigitalHumanResult, error) {
	interval, budget := a.pollInterval, a.transientBudget
	if interval <= 0 {
		interval = 4 * time.Second
	}
	if budget <= 0 {
		budget = 10 * time.Minute
	}
	var outageDeadline time.Time
	for ctx.Err() == nil {
		callCtx := ctx
		var cancel context.CancelFunc
		if !outageDeadline.IsZero() {
			if time.Until(outageDeadline) <= 0 {
				return nil, a.failure("POLL_TIMEOUT", id)
			}
			callCtx, cancel = context.WithDeadline(ctx, outageDeadline)
		}
		snap, err := a.queryHeyGen(callCtx, id)
		if cancel != nil {
			cancel()
		}
		switch {
		case err == nil && snap.ErrorCode == "INVALID_OUTPUT":
			return nil, a.failure("INVALID_OUTPUT", id)
		case err != nil || snap.State == HeyGenTaskStateUnknown:
			if outageDeadline.IsZero() {
				outageDeadline = time.Now().Add(budget)
			}
		case snap.State == HeyGenTaskStateRunning:
			outageDeadline = time.Time{}
		case snap.State == HeyGenTaskStateSuccess:
			return snap.result(a.cfg, audioSeconds), nil
		case snap.State == HeyGenTaskStateFailed:
			return nil, snap.terminalError()
		}
		waitCtx := ctx
		var waitCancel context.CancelFunc
		if !outageDeadline.IsZero() {
			waitCtx, waitCancel = context.WithDeadline(ctx, outageDeadline)
		}
		waitErr := a.wait(waitCtx, id, max(1, int(interval.Milliseconds())))
		if waitCancel != nil {
			waitCancel()
		}
		if waitErr != nil {
			return nil, waitErr
		}
	}
	return nil, a.failure("POLL_TIMEOUT", id)
}

// Only decode billing fields. In particular do not retain profile or contact data.
func (d *DigitalHumanDispatcher) ProbeHeyGenAccount(ctx context.Context) (*HeyGenAccountStatus, error) {
	a, err := d.heygenReader()
	if err != nil {
		return nil, err
	}
	type credits struct {
		Remaining float64 `json:"remaining"`
	}
	var reply struct {
		Data struct {
			BillingType string `json:"billing_type"`
			Wallet      struct {
				Currency string   `json:"currency"`
				Balance  *float64 `json:"remaining_balance"`
				Reload   struct {
					Enabled bool `json:"enabled"`
				} `json:"auto_reload"`
			} `json:"wallet"`
			Subscription struct {
				Credits struct {
					Premium credits `json:"premium_credits"`
					AddOn   credits `json:"add_on_credits"`
				} `json:"credits"`
			} `json:"subscription"`
			Usage struct {
				Current float64 `json:"spending_current_usd"`
				Cap     float64 `json:"spending_cap_usd"`
			} `json:"usage_based"`
		} `json:"data"`
		heygenErrorFields
	}
	status, _, failure := a.heygenHTTP(ctx, http.MethodGet, "/v3/users/me", nil, &reply)
	invalid := &DigitalHumanError{Provider: a.name, Code: "PROBE_FAILED"}
	if failure != nil || status < 200 || status >= 300 || reply.code() != "" {
		return nil, invalid
	}
	data := reply.Data
	result := &HeyGenAccountStatus{BillingType: data.BillingType, SubscriptionCredits: data.Subscription.Credits.Premium.Remaining + data.Subscription.Credits.AddOn.Remaining, AutoReloadEnabled: data.Wallet.Reload.Enabled}
	switch data.BillingType {
	case "wallet":
		if data.Wallet.Balance == nil {
			return nil, invalid
		}
		switch strings.ToLower(data.Wallet.Currency) {
		case "usd", "api_credit", "credit", "credits", "":
			result.Currency = data.Wallet.Currency
		default:
			return nil, invalid
		}
		result.RemainingBalanceUSD = *data.Wallet.Balance
	case "usage_based":
		// No cap means there is no finite USD balance to compare to the alert threshold.
		if data.Usage.Cap > 0 {
			result.Currency = "USD"
			result.RemainingBalanceUSD = math.Max(0, data.Usage.Cap-data.Usage.Current)
		}
	case "subscription":
	default:
		return nil, invalid
	}
	return result, nil
}

type heygenEstimateFields struct {
	Cost         *float64 `json:"estimated_cost"`
	Unit         string   `json:"cost_unit"`
	NotEstimable bool     `json:"not_estimable"`
}

func (d *DigitalHumanDispatcher) EstimateHeyGenTask(ctx context.Context, r DigitalHumanRequest) (*HeyGenPricingEstimate, error) {
	a, err := d.heygenReader()
	if err != nil {
		return nil, err
	}
	payload, err := buildHeyGenAvatarPayload(a.cfg, r)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{
		"type":             "POST " + heygenAvatarPath,
		"duration_seconds": max(1, r.AudioSeconds),
		"body":             payload,
	})
	if err != nil {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	var reply struct {
		heygenEstimateFields
		Data *heygenEstimateFields `json:"data"`
		heygenErrorFields
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	status, _, failure := a.heygenHTTP(ctx, http.MethodPost, "/v3/pricing/estimate", body, &reply)
	invalid := &DigitalHumanError{Provider: a.name, Code: "ESTIMATE_FAILED"}
	if failure != nil {
		return nil, invalid
	}
	v := reply.Data
	if v == nil {
		v = &reply.heygenEstimateFields
	}
	if strings.EqualFold(reply.code(), "not_estimable") || v.NotEstimable || reply.NotEstimable {
		return &HeyGenPricingEstimate{NotEstimable: true}, nil
	}
	if status < 200 || status >= 300 || v.Cost == nil || *v.Cost < 0 || reply.code() != "" {
		return nil, invalid
	}
	switch strings.ToLower(v.Unit) {
	case "api_credit", "usd", "plan_credit", "credit", "credits":
		return &HeyGenPricingEstimate{EstimatedCost: *v.Cost, CostUnit: v.Unit}, nil
	default:
		return nil, invalid
	}
}
