package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ModalBillingSummary represents a reconciled UTC-month spend reading from Modal's
// billing summary endpoint or CLI summary payload.
type ModalBillingSummary struct {
	MonthUTC     string  `json:"month_utc"`
	SpentUSD     float64 `json:"spent_usd"`
	BudgetUSD    float64 `json:"budget_usd,omitempty"`
	RemainingUSD float64 `json:"remaining_usd,omitempty"`
}

func (a *dhAdapter) modal(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	// Modal ASGI gateway requires a presigned HTTPS output_put_url; skip before
	// submitting so missing staging presign never triggers a 400 that marks
	// the attempt as possibly paid.
	if strings.TrimSpace(r.OutputPutURL) == "" {
		return nil, &DigitalHumanError{Provider: a.name, Code: "UNSUPPORTED_INPUT", RetryableNextProvider: true}
	}
	endpoint := a.cfg.ModalEndpointURL
	input := dhWorkerInput(r)
	input["deadline_sec"] = dhWorkerDeadline(ctx)
	out, err := a.call(ctx, endpoint, a.cfg.ModalToken, input, "")
	if err != nil {
		if out.id != "" && r.onSubmission != nil && r.onSubmission(a.name, out.id, r.outputStageKey) != nil {
			return nil, a.failure("SUBMISSION_PERSIST_FAILED", out.id)
		}
		return nil, err
	}
	return a.finishOrPollWorker(ctx, endpoint, a.cfg.ModalToken, out, r.OutputPutURL, r.outputStageKey, r.onSubmission)
}

const dhPostUploadFailure = "POST_UPLOAD_FAILURE"

func dhOutputUploaded(out dhResponse) bool {
	var v struct {
		Uploaded bool `json:"output_uploaded"`
	}
	return json.Unmarshal(out.body, &v) == nil && v.Uploaded
}

// ModalTaskSnapshot represents a single read-only GET /status/{job_id} observation.
type ModalTaskSnapshot struct {
	OutputUploaded bool
	Failure        *DigitalHumanError
	State          string // "running", "completed", "failed", "lost", "unknown"
	Result         *DigitalHumanResult
}

// QueryModalTask observes an already-accepted Modal FunctionCall by job ID via
// read-only GET /status/{job_id}. Never wakes a GPU and never resubmits work.
// Non-200 responses (including 503 transient RPC errors) and unknown payloads
// always map to State="unknown" so reconcilers never mis-refund live work.
func (d *DigitalHumanDispatcher) QueryModalTask(ctx context.Context, jobID string) (*ModalTaskSnapshot, error) {
	if d == nil {
		return nil, errors.New("digital_human: dispatcher unavailable")
	}
	jobID = strings.TrimSpace(jobID)
	if !dhJobID.MatchString(jobID) {
		return nil, errors.New("digital_human: invalid modal job id")
	}
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if !c.Enabled || !c.ModalEnabled || strings.TrimSpace(c.ModalEndpointURL) == "" || strings.TrimSpace(c.ModalToken) == "" {
		return nil, &DigitalHumanError{Provider: "modal", Code: "DISABLED"}
	}
	base, err := url.Parse(strings.TrimSpace(c.ModalEndpointURL))
	if err != nil {
		return nil, errors.New("digital_human: invalid modal endpoint")
	}
	host := strings.ToLower(strings.TrimSpace(base.Hostname()))
	validScheme := base.Scheme == "https" || (base.Scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1"))
	if err != nil || !validScheme || base.Host == "" || base.User != nil {
		return nil, errors.New("digital_human: invalid modal endpoint")
	}
	statusURL, err := base.Parse("/status/" + jobID)
	if err != nil || statusURL.Scheme != base.Scheme || statusURL.Host != base.Host || statusURL.User != nil || statusURL.Fragment != "" {
		return nil, errors.New("digital_human: invalid modal status URL")
	}
	adapter := &dhAdapter{cfg: &c, name: "modal", enabled: true, timeout: 15 * time.Second}
	qCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := adapter.call(qCtx, statusURL.String(), c.ModalToken, nil, jobID)
	if err != nil {
		return &ModalTaskSnapshot{State: "unknown"}, err
	}
	if out.status != http.StatusOK {
		return &ModalTaskSnapshot{State: "unknown"}, nil
	}
	snap := &ModalTaskSnapshot{State: "unknown", OutputUploaded: dhOutputUploaded(out)}
	status := dhStatus(out)
	if dhWorkerFailed(status) {
		if snap.OutputUploaded {
			snap.Failure = adapter.failure(dhPostUploadFailure, jobID)
		} else {
			snap.State, snap.Failure = "failed", adapter.terminalFailure(out)
		}
		return snap, nil
	}
	switch status {
	case "running", "queued", "pending", "processing", "uploading":
		snap.State = "running"
	case "lost":
		snap.State = "lost"
	case "completed", "succeeded", "success":
		res, parseErr := adapter.workerResult(out, "")
		if parseErr != nil {
			return snap, parseErr
		}
		res.Provider = "modal"
		if res.ExternalJobID == "" {
			res.ExternalJobID = jobID
		}
		snap.State, snap.Result = "completed", res
	}
	return snap, nil
}

func modalBillingURL(endpointURL, explicitBillingURL string) (string, error) {
	if raw := strings.TrimSpace(explicitBillingURL); raw != "" {
		return raw, nil
	}
	raw := strings.TrimSpace(endpointURL)
	if raw == "" {
		return "", errors.New("digital_human: modal endpoint not configured")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("digital_human: invalid modal endpoint")
	}
	u.Path = "/billing"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// ParseModalBillingSummary decodes either a custom worker /billing JSON response
// or Modal's official billing summary JSON payload into a normalized monthly spend.
func ParseModalBillingSummary(raw []byte, defaultMonthUTC string) (*ModalBillingSummary, error) {
	var body struct {
		MonthUTC       string   `json:"month_utc"`
		Month          string   `json:"month"`
		SpentUSD       *float64 `json:"spent_usd"`
		TotalCostUSD   *float64 `json:"total_cost_usd"`
		TotalCost      *float64 `json:"total_cost"`
		SpendUSD       *float64 `json:"spend_usd"`
		BudgetUSD      *float64 `json:"budget_usd"`
		CreditLimitUSD *float64 `json:"credit_limit_usd"`
		RemainingUSD   *float64 `json:"remaining_usd"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	month := strings.TrimSpace(body.MonthUTC)
	if month == "" {
		month = strings.TrimSpace(body.Month)
	}
	if month == "" {
		month = strings.TrimSpace(defaultMonthUTC)
	}
	var spent float64
	hasSpent := false
	for _, candidate := range []*float64{body.SpentUSD, body.TotalCostUSD, body.TotalCost, body.SpendUSD} {
		if candidate != nil {
			spent = *candidate
			hasSpent = true
			break
		}
	}
	if !hasSpent || math.IsNaN(spent) || math.IsInf(spent, 0) || spent < 0 || spent > 100000 {
		return nil, errors.New("digital_human: invalid modal billing spend")
	}
	summary := &ModalBillingSummary{MonthUTC: month, SpentUSD: spent}
	if body.BudgetUSD != nil && *body.BudgetUSD >= 0 && !math.IsNaN(*body.BudgetUSD) {
		summary.BudgetUSD = *body.BudgetUSD
	} else if body.CreditLimitUSD != nil && *body.CreditLimitUSD >= 0 && !math.IsNaN(*body.CreditLimitUSD) {
		summary.BudgetUSD = *body.CreditLimitUSD
	}
	if body.RemainingUSD != nil && *body.RemainingUSD >= 0 && !math.IsNaN(*body.RemainingUSD) {
		summary.RemainingUSD = *body.RemainingUSD
	} else if summary.BudgetUSD > 0 {
		summary.RemainingUSD = math.Max(0, summary.BudgetUSD-summary.SpentUSD)
	}
	return summary, nil
}

// ApplyModalBillingSummary reconciles an externally observed UTC-month Modal spend
// into the in-process budget ledger, taking the higher of local and reconciled spend
// so restarts cannot reset the free-tier ceiling.
func (d *DigitalHumanDispatcher) ApplyModalBillingSummary(monthUTC string, spentUSD float64) bool {
	if d == nil || math.IsNaN(spentUSD) || math.IsInf(spentUSD, 0) || spentUSD < 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.rollMonth(now)
	if monthUTC != "" && monthUTC != d.month {
		return false
	}
	if spentUSD > d.spent {
		d.spent = spentUSD
	}
	return true
}

// SyncModalBilling queries the configured Modal billing endpoint (or same-origin /billing)
// with a bounded timeout and reconciles the current UTC month's spend without waking any GPU.
func (d *DigitalHumanDispatcher) SyncModalBilling(ctx context.Context) (*ModalBillingSummary, error) {
	if d == nil {
		return nil, errors.New("digital_human: dispatcher unavailable")
	}
	d.mu.Lock()
	c := d.cfg
	now := d.now()
	d.mu.Unlock()
	if !c.Enabled || !c.ModalEnabled {
		return nil, &DigitalHumanError{Provider: "modal", Code: "DISABLED"}
	}
	endpoint, err := modalBillingURL(c.ModalEndpointURL, c.ModalBillingEndpointURL)
	if err != nil {
		return nil, err
	}
	adapter := &dhAdapter{cfg: &c, name: "modal", enabled: true, timeout: 10 * time.Second}
	syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := adapter.call(syncCtx, endpoint, c.ModalToken, nil, "billing-sync")
	if err != nil {
		return nil, err
	}
	summary, err := ParseModalBillingSummary(out.body, now.UTC().Format("2006-01"))
	if err != nil {
		return nil, err
	}
	d.ApplyModalBillingSummary(summary.MonthUTC, summary.SpentUSD)
	return summary, nil
}
