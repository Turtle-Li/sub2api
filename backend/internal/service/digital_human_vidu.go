package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

type ViduTaskState string

const (
	ViduTaskStateRunning ViduTaskState = "running"
	ViduTaskStateSuccess ViduTaskState = "success"
	ViduTaskStateFailed  ViduTaskState = "failed"
	ViduTaskStateUnknown ViduTaskState = "unknown"
)

type ViduTaskSnapshot struct {
	TaskID    string
	State     ViduTaskState
	OutputURL string `json:"-"`
	ErrorCode string
	Credits   float64
}

type viduTaskReply struct {
	ID        string          `json:"id"`
	TaskID    string          `json:"task_id"`
	State     string          `json:"state"`
	ErrCode   string          `json:"err_code"`
	Code      json.RawMessage `json:"code"`
	Credits   float64         `json:"credits"`
	Creations []struct {
		ID             string `json:"id"`
		URL            string `json:"url"`
		CoverURL       string `json:"cover_url"`
		WatermarkedURL string `json:"watermarked_url"`
	} `json:"creations"`
}

func (v viduTaskReply) failureCode() string {
	var code string
	_ = json.Unmarshal(v.Code, &code)
	switch firstNonEmpty(v.ErrCode, code) {
	case "AuditSubmitIllegal":
		return "AUDIT_REJECTED"
	case "CreditInsufficient":
		return "CREDIT_INSUFFICIENT"
	case "QuotaExceeded":
		return "QUOTA_EXCEEDED"
	case "BadRequest":
		return "BAD_REQUEST"
	default:
		return "VIDU_FAILED"
	}
}

// A structured timeline is forwarded only if every action is valid. Vidu's
// /ent/s_avatar/offline contract expects timeline as a serialized JSON string.
func buildViduTimeline(prompt string, audioSeconds int) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return ""
	}
	var timeline struct {
		Actions []struct {
			Text  string     `json:"text"`
			Range []*float64 `json:"time_range"`
		} `json:"actions"`
	}
	if json.Unmarshal([]byte(prompt), &timeline) == nil && len(timeline.Actions) > 0 {
		valid := true
		for _, action := range timeline.Actions {
			span := action.Range
			if strings.TrimSpace(action.Text) == "" || len(span) != 2 || span[0] == nil || span[1] == nil || *span[0] < 0 || *span[0] >= *span[1] {
				valid = false
				break
			}
		}
		if valid {
			var compact bytes.Buffer
			if json.Compact(&compact, []byte(prompt)) == nil {
				return compact.String()
			}
		}
	}
	text := []rune(prompt)
	if len(text) > 2000 {
		text = text[:2000]
	}
	b, _ := json.Marshal(map[string]any{"actions": []any{map[string]any{"text": string(text), "time_range": [2]int{0, max(5, audioSeconds)}}}})
	return string(b)
}

// viduHTTP never returns transport errors (which may include signed URLs),
// credentials, or untrusted diagnostics to a caller. POST has no retry path.
func (a *dhAdapter) viduHTTP(ctx context.Context, method, path string, body []byte, dst any) (int, *DigitalHumanError) {
	if method == http.MethodGet {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.cfg.ViduBaseURL, "/")+path, reader)
	if err != nil {
		return 0, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	req.Header.Set("Authorization", "Token "+a.cfg.ViduAPIKey)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := dhClient.Do(req)
	if err != nil {
		slog.Warn("digital_human.provider_transport_error",
			"provider", a.name,
			"method", method,
			"err_kind", dhTransportErrorKind(err),
		)
		var op *net.OpError
		if method == http.MethodPost && errors.As(err, &op) && op.Op == "dial" && ctx.Err() == nil {
			return 0, a.viduRefusal("UNREACHABLE")
		}
		return 0, a.failure("TRANSPORT_ERROR", "")
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return resp.StatusCode, a.failure("INVALID_RESPONSE", "")
	}
	trimmed := bytes.TrimSpace(data)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Warn("digital_human.provider_http_error",
			"provider", a.name,
			"method", method,
			"status", resp.StatusCode,
		)
		// Non-JSON gateway rejections (e.g. plain-text 429/503/401/403 with no
		// structured receipt) are definitive pre-acceptance rejections on POST.
		if method == http.MethodPost && !bytes.HasPrefix(trimmed, []byte("{")) && !bytes.Contains(bytes.ToLower(trimmed), []byte("task_id")) {
			switch resp.StatusCode {
			case 429:
				return resp.StatusCode, a.viduRefusal("QUOTA_EXCEEDED")
			case 503:
				return resp.StatusCode, a.viduRefusal("503")
			case 401:
				return resp.StatusCode, &DigitalHumanError{Provider: a.name, Code: "UNAUTHORIZED", RefundEligible: true, Stage: "submit", UpstreamCode: "UNAUTHORIZED"}
			case 403:
				return resp.StatusCode, &DigitalHumanError{Provider: a.name, Code: "FORBIDDEN", RefundEligible: true, Stage: "submit", UpstreamCode: "FORBIDDEN"}
			}
		}
	}
	if !bytes.HasPrefix(trimmed, []byte("{")) || json.Unmarshal(trimmed, dst) != nil {
		return resp.StatusCode, a.failure("INVALID_RESPONSE", "")
	}
	return resp.StatusCode, nil
}

func (a *dhAdapter) viduRefusal(code string) *DigitalHumanError {
	e := a.refusal(code)
	e.RefundEligible = true
	e.Stage = "submit"
	e.UpstreamCode = dhSafeUpstreamCode(code)
	return e
}

func (a *dhAdapter) viduSubmitError(status int, code string) *DigitalHumanError {
	switch {
	case status >= 200 && status < 300:
		return a.failure("INVALID_RESPONSE", "")
	case status == 429 || code == "QUOTA_EXCEEDED":
		return a.viduRefusal("QUOTA_EXCEEDED")
	case status == 503:
		return a.viduRefusal("503")
	case status >= 500:
		return a.failure("SUBMIT_FAILED", "")
	case code == "CREDIT_INSUFFICIENT":
		return a.viduRefusal(code)
	case code == "AUDIT_REJECTED":
	case code == "BAD_REQUEST" || status == 400:
		code = "BAD_REQUEST"
	case status == 401:
		code = "UNAUTHORIZED"
	case status == 403:
		code = "FORBIDDEN"
	default:
		return a.failure("SUBMIT_FAILED", "")
	}
	return &DigitalHumanError{Provider: a.name, Code: code, RefundEligible: true, Stage: "submit", UpstreamCode: code}
}

func (a *dhAdapter) vidu(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	c := a.cfg
	if r.InputKind != DigitalHumanInputPortraitImage || !dhMediaURL(r.VideoURL) || !dhMediaURL(r.AudioURL) {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	payload := map[string]any{
		"model":      firstNonEmpty(c.ViduModel, "vidu-s3"),
		"image":      r.VideoURL,
		"audio":      r.AudioURL,
		"resolution": firstNonEmpty(r.TargetSize, c.ViduDefaultResolution, DigitalHumanSize1080P),
	}
	if timeline := buildViduTimeline(r.Prompt, r.AudioSeconds); timeline != "" {
		payload["timeline"] = timeline
	}
	if id := a.safeID(r.RequestID); id != "" {
		payload["payload"] = id
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	var reply viduTaskReply
	status, failure := a.viduHTTP(ctx, http.MethodPost, "/ent/s_avatar/offline", body, &reply)
	if failure != nil {
		return nil, failure
	}
	// A receipt wins over HTTP status. An unsafe or conflicting receipt is
	// evidence of possible acceptance, never a refundable rejection.
	id := reply.TaskID
	if id == "" {
		id = reply.ID
	}
	if id == "" {
		return nil, a.viduSubmitError(status, reply.failureCode())
	}
	if a.safeID(id) == "" || (reply.ID != "" && reply.ID != id) {
		return nil, a.failure("INVALID_RESPONSE", "")
	}
	if r.onSubmission != nil && r.onSubmission(a.name, id, "") != nil {
		return nil, a.failure("SUBMISSION_PERSIST_FAILED", id)
	}
	return a.pollVidu(ctx, id)
}

func (a *dhAdapter) pollVidu(ctx context.Context, id string) (*DigitalHumanResult, error) {
	pollInterval := a.pollInterval
	if pollInterval <= 0 {
		pollInterval = 4 * time.Second
	}
	transientBudget := a.transientBudget
	if transientBudget <= 0 {
		transientBudget = 10 * time.Minute
	}
	// Bound both the wait and the next GET by the same continuous outage.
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
		snap, err := a.queryVidu(callCtx, id)
		if cancel != nil {
			cancel()
		}
		switch {
		case err == nil && snap.ErrorCode == "INVALID_OUTPUT":
			return nil, a.failure("INVALID_OUTPUT", id)
		case err != nil || snap.State == ViduTaskStateUnknown:
			if outageDeadline.IsZero() {
				outageDeadline = time.Now().Add(transientBudget)
			}
		case snap.State == ViduTaskStateRunning:
			outageDeadline = time.Time{}
		case snap.State == ViduTaskStateSuccess:
			res := &DigitalHumanResult{OutputURL: snap.OutputURL, ExternalJobID: id}
			if snap.Credits > 0 && a.cfg.ViduCreditCNYRate > 0 {
				res.EstimatedCostCNY = snap.Credits * a.cfg.ViduCreditCNYRate
			}
			return res, nil
		case snap.State == ViduTaskStateFailed:
			return nil, &DigitalHumanError{Provider: a.name, ExternalJobID: id, Code: snap.ErrorCode, Stage: "poll", UpstreamCode: snap.ErrorCode, RefundEligible: true}
		}
		waitCtx := ctx
		var waitCancel context.CancelFunc
		if !outageDeadline.IsZero() {
			waitCtx, waitCancel = context.WithDeadline(ctx, outageDeadline)
		}
		waitErr := a.wait(waitCtx, id, max(1, int(pollInterval.Milliseconds())))
		if waitCancel != nil {
			waitCancel()
		}
		if waitErr != nil {
			return nil, waitErr
		}
	}
	return nil, a.failure("POLL_TIMEOUT", id)
}

func (d *DigitalHumanDispatcher) viduReader() (*dhAdapter, error) {
	c := d.Config()
	if !c.Enabled || !c.ViduEnabled || c.ViduBaseURL == "" || strings.TrimSpace(c.ViduAPIKey) == "" {
		return nil, &DigitalHumanError{Provider: "vidu", Code: "DISABLED"}
	}
	return &dhAdapter{name: "vidu", cfg: &c}, nil
}

// QueryViduTask performs a GET only, even for ambiguous or missing outputs.
func (d *DigitalHumanDispatcher) QueryViduTask(ctx context.Context, taskID string) (*ViduTaskSnapshot, error) {
	a, err := d.viduReader()
	if err != nil {
		return nil, err
	}
	return a.queryVidu(ctx, taskID)
}

func (a *dhAdapter) queryVidu(ctx context.Context, id string) (*ViduTaskSnapshot, error) {
	if a.safeID(id) == "" {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_INPUT"}
	}
	var v viduTaskReply
	status, failure := a.viduHTTP(ctx, http.MethodGet, "/ent/v2/tasks/"+id+"/creations", nil, &v)
	if failure != nil || status < 200 || status >= 300 {
		return nil, &DigitalHumanError{Provider: a.name, Code: "QUERY_FAILED", Stage: "poll"}
	}
	s := &ViduTaskSnapshot{TaskID: id, State: ViduTaskStateUnknown}
	if (v.ID != "" && v.ID != id) || (v.TaskID != "" && v.TaskID != id) {
		return s, nil
	}
	var output string
	for _, creation := range v.Creations {
		if dhMediaURL(creation.URL) {
			output = creation.URL
			break
		}
	}
	s.Credits = v.Credits
	switch strings.ToLower(strings.TrimSpace(v.State)) {
	case "created", "queueing", "processing":
		s.State = ViduTaskStateRunning
	case "success":
		if output == "" {
			s.ErrorCode = "INVALID_OUTPUT"
			return s, nil
		}
		s.State = ViduTaskStateSuccess
		s.OutputURL = output
	case "failed":
		if output == "" {
			s.State = ViduTaskStateFailed
			s.ErrorCode = v.failureCode()
		}
	}
	return s, nil
}

// ProbeViduAccount reads the credit packages without creating a task.
func (d *DigitalHumanDispatcher) ProbeViduAccount(ctx context.Context) (*ViduAccountStatus, error) {
	a, err := d.viduReader()
	if err != nil {
		return nil, err
	}
	var reply struct {
		Remains []struct {
			Remain           float64 `json:"credit_remain"`
			Amount           float64 `json:"credit_amount"`
			Concurrency      int     `json:"concurrency"`
			ConcurrencyLimit int     `json:"concurrency_limit"`
		} `json:"remains"`
	}
	status, failure := a.viduHTTP(ctx, http.MethodGet, "/ent/v2/credits", nil, &reply)
	if failure != nil || status < 200 || status >= 300 || reply.Remains == nil {
		return nil, &DigitalHumanError{Provider: a.name, Code: "PROBE_FAILED"}
	}
	result := &ViduAccountStatus{PackageCount: len(reply.Remains)}
	for _, p := range reply.Remains {
		result.TotalRemainCredits += p.Remain
		result.TotalCreditAmount += p.Amount
		result.MaxConcurrency = max(result.MaxConcurrency, max(p.Concurrency, p.ConcurrencyLimit))
	}
	return result, nil
}
