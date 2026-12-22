package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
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
	endpoint := a.cfg.ModalEndpointURL
	out, err := a.call(ctx, endpoint, a.cfg.ModalToken, dhWorkerInput(r), "")
	if err != nil {
		return nil, err
	}
	return a.finishOrPollWorker(ctx, endpoint, a.cfg.ModalToken, out, r.OutputPutURL)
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
