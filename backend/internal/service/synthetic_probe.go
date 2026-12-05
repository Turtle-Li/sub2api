package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
)

type syntheticProbeKey struct{}

type syntheticProbeObservation struct {
	mu      sync.Mutex
	actions []string
}

// WithSyntheticProbe prevents account availability and health mutations while
// preserving the real forwarding path and collecting safe diagnostic categories.
func WithSyntheticProbe(ctx context.Context) context.Context {
	if IsSyntheticProbe(ctx) {
		return ctx
	}
	return context.WithValue(ctx, syntheticProbeKey{}, &syntheticProbeObservation{})
}

func IsSyntheticProbe(ctx context.Context) bool {
	return syntheticProbeFromContext(ctx) != nil
}

func syntheticProbeFromContext(ctx context.Context) *syntheticProbeObservation {
	if ctx == nil {
		return nil
	}
	probe, _ := ctx.Value(syntheticProbeKey{}).(*syntheticProbeObservation)
	return probe
}

// suppressSyntheticAccountWrite is also used just before deferred work that
// would otherwise run on a fresh context and lose request-local values.
func suppressSyntheticAccountWrite(ctx context.Context, action string) bool {
	probe := syntheticProbeFromContext(ctx)
	if probe == nil {
		return false
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if action != "" && !slices.Contains(probe.actions, action) {
		probe.actions = append(probe.actions, action)
	}
	return true
}

func syntheticProbeActions(ctx context.Context) []string {
	probe := syntheticProbeFromContext(ctx)
	if probe == nil {
		return nil
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	return slices.Clone(probe.actions)
}

// observeSyntheticUpstreamError reports policy classes, never provider text.
// Counter-based classes describe observation, not a claim that the threshold
// would already have been reached (the probe does not increment the counter).
func observeSyntheticUpstreamError(ctx context.Context, account *Account, status int, headers http.Header, body []byte, model string) {
	if account == nil || (account.Platform == PlatformGrok && isGrokContentPolicyRejection(status, body)) ||
		isUpstreamClientPolicyDenied("", body) {
		return
	}
	custom := account.IsCustomErrorCodesEnabled()
	if !account.ShouldHandleErrorCode(status) {
		return
	}
	if status != 529 && tempUnschedRulesApply(account, status, body, model) {
		if matches := matchTempUnschedulableRules(account, status, body); len(matches) > 0 {
			if tempUnschedHitUsesModelScope(account, matches[0].rule, model, status, body) {
				suppressSyntheticAccountWrite(ctx, "model_rate_limit")
			} else {
				suppressSyntheticAccountWrite(ctx, "temporary_unschedulable")
			}
			return
		}
	}
	if account.IsPoolMode() && !custom {
		return
	}
	if account.Platform == PlatformGrok && !account.IsPoolMode() {
		decision := classifyGrokUpstreamFailure(status, body, model)
		switch {
		case decision.Class == GrokFailureCompatibility:
			return
		case decision.Class == GrokFailureModelCapacity || (decision.Class == GrokFailureFreeUsage && decision.Model != "" && isGrokModelSpecificFreeUsage(strings.ToLower(decision.Reason), decision.Model)):
			suppressSyntheticAccountWrite(ctx, "model_rate_limit")
		case isGrokSpendingLimitError(body) || (decision.Class == GrokFailureBilling && strings.Contains(strings.ToLower(decision.Reason), "credits")):
			suppressSyntheticAccountWrite(ctx, "rate_limit")
		case status == http.StatusTooManyRequests:
			if _, limited := grokRateLimitResetAtForAccount(account, parseGrokQuotaSnapshot(headers, status, time.Now()), time.Now()); limited {
				suppressSyntheticAccountWrite(ctx, "rate_limit")
			} else if decision.Class == GrokFailureFreeUsage {
				suppressSyntheticAccountWrite(ctx, "temporary_unschedulable")
			}
		case decision.ShouldCooldown || status == 401 || status == 402 || status == 403 || status >= 500:
			suppressSyntheticAccountWrite(ctx, "temporary_unschedulable")
		}
		return
	}
	if custom {
		suppressSyntheticAccountWrite(ctx, "custom_error")
		return
	}
	switch status {
	case http.StatusUnauthorized:
		if account.Type == AccountTypeOAuth && strings.TrimSpace(account.GetCredential("refresh_token")) != "" &&
			gjson.GetBytes(body, "detail").String() != "Unauthorized" {
			suppressSyntheticAccountWrite(ctx, "temporary_unschedulable")
		} else {
			suppressSyntheticAccountWrite(ctx, "account_error")
		}
	case http.StatusPaymentRequired:
		if account.IsCNProvider() || account.IsOpenCodeZen() || account.IsCommandCode() {
			suppressSyntheticAccountWrite(ctx, "temporary_unschedulable")
		} else {
			suppressSyntheticAccountWrite(ctx, "account_error")
		}
	case http.StatusForbidden:
		if account.Platform == PlatformOpenAI {
			suppressSyntheticAccountWrite(ctx, "forbidden_observation")
		} else {
			suppressSyntheticAccountWrite(ctx, "account_error")
		}
	case http.StatusTooManyRequests:
		if isOpenAIOAuthAccount(account) {
			if disposition, _ := classifyOpenAIOAuth429(headers, body); disposition == openAIOAuth429Transient {
				suppressSyntheticAccountWrite(ctx, "transient_failure_observation")
				return
			}
		}
		suppressSyntheticAccountWrite(ctx, "rate_limit")
	case 529:
		suppressSyntheticAccountWrite(ctx, "overload_cooldown")
	default:
		if isOpenAIAccount(account) && shouldCooldownOpenAITransientUpstreamError(status, body) {
			suppressSyntheticAccountWrite(ctx, "transient_failure_observation")
		}
	}
}

// A connectivity observation may use the current token, but may not rotate
// shared credentials, persist refresh failures, or advance token cooldowns.
func syntheticProbeOAuthToken(ctx context.Context, account *Account) (string, error) {
	token := strings.TrimSpace(account.GetCredential("access_token"))
	expires := account.GetCredentialAsTime("expires_at")
	if token != "" && (expires == nil || time.Now().Before(*expires)) {
		return token, nil
	}
	suppressSyntheticAccountWrite(ctx, "credential_refresh")
	return "", errors.New("no usable stored OAuth token for a read-only probe")
}
