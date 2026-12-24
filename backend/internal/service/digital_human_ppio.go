package service

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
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
	for {
		out, err := a.call(ctx, poll, token, nil, id)
		if err != nil {
			return nil, err
		}
		var result struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(out.body, &result) != nil {
			return nil, a.failure("POLL_ERROR", id)
		}
		switch strings.ToLower(strings.TrimSpace(result.Status)) {
		case "failed", "error", "cancelled", "canceled":
			return nil, a.failure("JOB_ERROR", id)
		case "running", "queued", "pending", "processing", "unknown":
		default:
			if out.status != 202 {
				return a.workerResult(out, fallbackOutputURL)
			}
		}
		if err := a.wait(ctx, id, 3000); err != nil {
			return nil, err
		}
	}
}
