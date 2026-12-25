package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

func (a *dhAdapter) ppio(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	endpoint := a.cfg.PPIOEndpointURL
	out, err := a.call(ctx, endpoint, a.cfg.PPIOAPIKey, dhWorkerInput(r), "")
	if err != nil {
		return nil, err
	}
	return a.finishOrPollWorker(ctx, endpoint, a.cfg.PPIOAPIKey, out, r.OutputPutURL, r.outputStageKey, r.onSubmission)
}

func (a *dhAdapter) finishOrPollWorker(
	ctx context.Context,
	endpoint, token string,
	out dhResponse,
	fallbackOutputURL, stageKey string,
	onSubmission func(provider, nativeID, stageKey string) error,
) (*DigitalHumanResult, error) {
	if out.status != 202 {
		if out.status == 200 && dhWorkerFailed(dhStatus(out)) {
			if a.name == "modal" && dhOutputUploaded(out) {
				// A synchronous reply bypasses the 202 receipt recorder below.
				if out.id != "" && onSubmission != nil && onSubmission(a.name, out.id, stageKey) != nil {
					return nil, a.failure("SUBMISSION_PERSIST_FAILED", out.id)
				}
				return nil, a.failure(dhPostUploadFailure, out.id)
			}
			return nil, a.terminalFailure(out)
		}
		return a.workerResult(out, fallbackOutputURL)
	}
	id := out.id
	if id == "" {
		return nil, a.failure("MISSING_JOB_ID", "")
	}
	// Persist the accepted paid receipt and exact staging key immediately before
	// polling. Never swallow persistence errors: stop and force review rather than
	// allowing an unrecorded paid job to disappear or be replayed.
	if onSubmission != nil {
		if err := onSubmission(a.name, id, stageKey); err != nil {
			return nil, a.failure("SUBMISSION_PERSIST_FAILED", id)
		}
	}
	var receipt struct {
		StatusURL string `json:"status_url"`
	}
	if json.Unmarshal(out.body, &receipt) != nil {
		return nil, a.failure("INVALID_RESPONSE", id)
	}
	location := out.location
	if location == "" {
		location = receipt.StatusURL
	}
	poll := strings.TrimRight(endpoint, "/") + "/" + id
	if location != "" {
		base, _ := url.Parse(endpoint)
		u, err := base.Parse(location)
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.Fragment != "" {
			return nil, a.failure("INVALID_POLL_URL", id)
		}
		poll = u.String()
	}
	if location == "" && a.name == "modal" {
		base, _ := url.Parse(endpoint)
		u, _ := base.Parse("/status/" + id)
		poll = u.String()
	}
	delay, budget := a.pollInterval, a.transientBudget
	if delay <= 0 {
		delay = 5 * time.Second
	}
	if budget <= 0 {
		budget = 10 * time.Minute
	}
	var since time.Time
	for {
		timeout := 20 * time.Second
		if !since.IsZero() {
			timeout = min(timeout, budget-time.Since(since))
			if timeout <= 0 {
				return nil, a.failure("POLL_TIMEOUT", id)
			}
		}
		query, cancel := context.WithTimeout(ctx, timeout)
		reply, err := a.call(query, poll, token, nil, id)
		cancel()
		if ctx.Err() != nil {
			return nil, a.failure("POLL_TIMEOUT", id)
		}
		var de *DigitalHumanError
		transient := reply.status >= 500 || reply.status == 429 || errors.As(err, &de) && de.Code == "TRANSPORT_ERROR"
		if err != nil && !transient {
			return nil, err
		}
		if err == nil {
			status := dhStatus(reply)
			switch {
			case status == "unknown":
				transient = true
			case status == "lost" && a.name == "modal" && reply.status == 200:
				return nil, a.failure("MODAL_LOST", id)
			case dhWorkerFailed(status) && reply.status == 200:
				if a.name == "modal" && dhOutputUploaded(reply) {
					return nil, a.failure(dhPostUploadFailure, id)
				}
				return nil, a.terminalFailure(reply)
			case status == "queued" || status == "running" || status == "pending" || status == "uploading" || status == "processing":
				since = time.Time{}
			case reply.status != 202:
				return a.workerResult(reply, fallbackOutputURL)
			default:
				transient = true
			}
		}
		wait := delay
		if transient {
			if since.IsZero() {
				since = time.Now()
			}
			wait = min(wait, budget-time.Since(since))
		}
		if err := a.wait(ctx, id, max(1, int(wait.Milliseconds()))); err != nil {
			return nil, err
		}
		delay = min(delay*2, 15*time.Second)
	}
}
func dhStatus(out dhResponse) string {
	var v struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(out.body, &v)
	return strings.ToLower(strings.TrimSpace(v.Status))
}
func dhWorkerFailed(status string) bool {
	switch status {
	case "failed", "error", "cancelled", "canceled", "no_output":
		return true
	}
	return false
}
