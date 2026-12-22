package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"go.uber.org/zap"
)

const (
	ccOverloadRetryDelay  = 5 * time.Second
	ccOverloadMaxRetries  = 2
	ccOverloadRetryWindow = 30 * time.Minute
)

var (
	ccOverloadPattern  = regexp.MustCompile(`(?i)\b(?:(?:model[ _-])?overload(?:ed)?|too[ _-]many[ _-]requests|rate[ _-]?limit(?:ed|ing|_exceeded)?|model (?:is )?busy|temporarily busy|capacity)\b|过载|模型繁忙|限流`)
	ccPermanentFailure = regexp.MustCompile(`(?i)invalid|parameter|argument|bad input|unsupported|forbidden|unauthorized|denied|content[ _-]?(?:filter|policy|moderation)|policy|unsafe|safety|sensitive|moderation|quota|balance|credits|timed?[ _-]?out|uncertain|unconfirmed|duplicate|payload|file size|input length|context length|审核|违规|参数|无效|余额|配额|超时|下架`)
)

// Only decoded, conflict-free failures reach this predicate. In particular,
// neither a transport error nor arbitrary text in a 5xx is a retry signal.
func isCCOverloadFailure(r ccReceipt) bool {
	return r.Status == "FAILED" && !r.ChannelUnavailable && !r.NoOverloadRetry &&
		!ccChannelUnavailable.MatchString(r.Reason) && !ccPermanentFailure.MatchString(r.Reason) &&
		(r.RateLimited || ccOverloadPattern.MatchString(r.Reason))
}

func ccRejectsOverloadRetry(fields map[string]any) bool {
	nested, _ := fields["error"].(map[string]any)
	for _, obj := range []map[string]any{fields, nested} {
		for _, key := range []string{"code", "type", "error", "message", "reason", "detail", "msg", "status"} {
			if v, ok := obj[key].(string); ok && (ccPermanentFailure.MatchString(v) || ccChannelUnavailable.MatchString(v)) {
				return true
			}
		}
	}
	return false
}

// Keep the original roles, not the normalized upstream body. Inline data and
// signed COS links never enter the retry column. All routing comes from the hold.
type ccRetryInput struct {
	Prompt string         `json:"prompt"`
	Media  []ccRetryMedia `json:"media,omitempty"`
}

type ccRetryMedia struct {
	Type          string `json:"type"`
	URL           string `json:"url,omitempty"`
	COSInputIndex *int   `json:"cos_input_index,omitempty"`
}

func (r CCVideoRequest) ccRetryPayload() []byte {
	input := ccRetryInput{Prompt: r.Prompt}
	n := 0
	for _, m := range r.Media {
		item := ccRetryMedia{Type: m.Type, URL: m.URL}
		if strings.HasPrefix(m.URL, "data:") {
			idx := n
			item.URL, item.COSInputIndex = "", &idx
			n++
		}
		input.Media = append(input.Media, item)
	}
	b, _ := json.Marshal(input) // strings and indices only
	return b
}

func (s *OpenAIGatewayService) ccRetryBody(ctx context.Context, j DurableVideoJob) ([]byte, error) {
	var input ccRetryInput
	if json.Unmarshal(j.RetryPayload, &input) != nil || !ValidVideoStudioPrompt(j.Model, input.Prompt) {
		return nil, errCCNotSent
	}
	r := CCVideoRequest{Model: j.Model, Prompt: input.Prompt, Seconds: j.Seconds}
	store, prefix := s.ccStore(), s.ccObjectPrefix()
	keys := ccInputKeys(prefix, j)
	n := 0
	for _, m := range input.Media {
		u := m.URL
		if m.COSInputIndex != nil {
			if store == nil || u != "" || *m.COSInputIndex != n || n >= len(keys) {
				return nil, errCCNotSent
			}
			var err error
			u, err = store.PresignGet(ctx, keys[n], "", time.Hour)
			if err != nil || !strings.HasPrefix(u, "https://") {
				return nil, errCCNotSent
			}
			n++
		} else if strings.HasPrefix(u, "data:") {
			return nil, errCCNotSent
		}
		r.Media = append(r.Media, CCVideoMedia{Type: m.Type, URL: u})
	}
	if n != len(keys) || r.hasVideo() != j.CCPlan.HasReferenceVideo || r.Media.ValidateForModel(j.Model) != nil {
		return nil, errCCNotSent
	}
	return r.body(ctx, j, store, prefix)
}

func canRetryCCOverload(j DurableVideoJob, a *Account) bool {
	return j.DeliveryPhase == "" && j.UpstreamSucceededAt == nil && j.RelayOrigin == CCVideoOrigin &&
		len(j.RetryPayload) > 0 && time.Since(j.CreatedAt) < ccOverloadRetryWindow && runtimegate.SharedWorkAllowed() &&
		a.supportsCCVideo() && a.ID == j.AccountID && a.IsSchedulable() && a.matchesSchedulingGroup(&j.GroupID) && currentRegistry().canSendCC(a, j.Model, j.CCPlan)
}

func (s *OpenAIGatewayService) scheduleCCOverloadRetry(ctx context.Context, repo CCVideoJobRepository, a *Account, j DurableVideoJob) bool {
	if j.OverloadRetryCount >= ccOverloadMaxRetries || !canRetryCCOverload(j, a) {
		return false
	}
	ok, err := repo.ScheduleCCOverloadRetry(ctx, j, ccOverloadRetryDelay)
	if err != nil || !ok {
		return false
	}
	logger.L().Info("cc_video.overload_retry_scheduled", zap.String("job_id", j.ID), zap.String("public_id", j.PublicID), zap.Int("attempt", j.OverloadRetryCount+1), zap.String("reason", "upstream_overloaded"))
	return true
}

func (s *OpenAIGatewayService) reconcileCCOverloadRetry(ctx context.Context) {
	repo := s.ccVideoJobs()
	if repo == nil || !runtimegate.SharedWorkAllowed() || ctx.Err() != nil {
		return
	}
	j, err := repo.ClaimCCOverloadRetry(ctx)
	if err != nil || j == nil || j.State != "submitting" || j.NativeID != "" || j.ReviewReason != "" || j.DeliveryPhase != "" || j.UpstreamSucceededAt != nil {
		return
	}
	// The preceding refusal is definitive. Preparation failures cannot create a
	// new charge; once sent, an uncertain POST must instead go to review.
	a, receipt, sendErr := s.sendCCOverloadRetry(ctx, *j)
	if sendErr == nil && isCCOverloadFailure(receipt) && s.scheduleCCOverloadRetry(ctx, repo, a, *j) {
		return
	}
	if errors.Is(sendErr, errCCNotSent) {
		j.FailureCode, j.FailureMessage = "upstream_overloaded", VideoOverloadedMessage
	}
	_, _ = s.finishCCDispatch(ctx, repo, *j, receipt, sendErr, "overload_retry", nil)
}

func (s *OpenAIGatewayService) sendCCOverloadRetry(ctx context.Context, j DurableVideoJob) (*Account, ccReceipt, error) {
	if j.OverloadRetryCount < 1 || j.OverloadRetryCount > ccOverloadMaxRetries || s.accountRepo == nil || s.concurrencyService == nil {
		return nil, ccReceipt{}, errCCNotSent
	}
	a, err := s.accountRepo.GetByID(ctx, j.AccountID)
	if err != nil || !canRetryCCOverload(j, a) {
		return nil, ccReceipt{}, errCCNotSent
	}
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil || !slot.Acquired {
		return nil, ccReceipt{}, errCCNotSent
	}
	defer slot.ReleaseFunc()
	body, err := s.ccRetryBody(ctx, j)
	if err != nil || !canRetryCCOverload(j, a) {
		return nil, ccReceipt{}, errCCNotSent
	}
	receipt, err := s.sendCC(ctx, a, "", body)
	return a, receipt, err
}
