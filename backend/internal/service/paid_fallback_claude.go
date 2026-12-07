package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
)

// SelectAccountWithLoadAwareness selects an account for GatewayService with
// load-awareness and wait plan, transparently escalating to paid fallback
// reserves for native Anthropic (Claude) inference requests only when the
// ordinary pool is runtime-unavailable and policy admits the group.
//
// Ordinary recovery always overrides paid fallback session affinity: every
// normal selection checks the ordinary pool first, where paid fallback accounts
// are excluded by pool isolation. Once any ordinary account recovers, it is
// selected immediately and replaces any prior fallback sticky binding.
func (s *GatewayService) SelectAccountWithLoadAwareness(
	ctx context.Context,
	groupID *int64,
	sessionHash string,
	requestedModel string,
	excludedIDs map[int64]struct{},
	metadataUserID string,
	sub2apiUserID int64,
) (*AccountSelectionResult, error) {
	if permit, _ := ctx.Value(paidFallbackPermitKey{}).(*paidFallbackPermit); permit != nil {
		ctx = context.WithValue(ctx, paidFallbackPermitKey{}, (*paidFallbackPermit)(nil))
	}

	var (
		selection *AccountSelectionResult
		err       = ErrNoAvailableAccounts
	)
	if !IsPaidFallbackOnly(ctx) {
		selection, err = s.selectAccountWithLoadAwarenessInPool(ctx, groupID, sessionHash, requestedModel, excludedIDs, metadataUserID, sub2apiUserID)
		if err == nil || !errors.Is(err, ErrNoAvailableAccounts) {
			return selection, err
		}
	}

	if !isPaidFallbackClaudeEligible(ctx) || ctx.Err() != nil {
		return selection, err
	}

	// Resolve effective group (honoring Claude Code restriction fallback group)
	// and target platform before admitting Claude paid fallback.
	group, resolvedGroupID, groupErr := s.checkClaudeCodeRestriction(ctx, groupID)
	if groupErr != nil || resolvedGroupID == nil || *resolvedGroupID <= 0 {
		return selection, err
	}
	if derefGroupID(resolvedGroupID) != derefGroupID(groupID) {
		ctx = WithoutCompositeRouteContext(ctx)
	}
	ctx, platform, hasForcePlatform, platformErr := s.resolvePlatform(ctx, resolvedGroupID, group, requestedModel)
	if platformErr != nil || hasForcePlatform || platform != PlatformAnthropic {
		return selection, err
	}
	if !s.settingService.paidFallbackAllowed(ctx, resolvedGroupID) {
		return selection, err
	}

	checkCtx := s.withGroupContext(ctx, group)
	checkCtx = s.withChannelMappedModelRateLimit(checkCtx, resolvedGroupID, requestedModel)
	checkCtx = s.withGatewayProfitControlGate(checkCtx, resolvedGroupID)
	checkCtx = withAccountGroupModelConstraint(checkCtx, platform, requestedModel)

	req := claudePaidFallbackRequest{
		GroupID:        resolvedGroupID,
		Platform:       PlatformAnthropic,
		RequestedModel: requestedModel,
		ExcludedIDs:    excludedIDs,
	}
	if !s.ordinaryClaudePoolUnavailableForPaidFallback(checkCtx, req) {
		return selection, err
	}

	keyID, _ := ctx.Value(paidFallbackAPIKeyKey{}).(int64)
	permit := &paidFallbackPermit{
		settings:      s.settingService,
		claudeGateway: s,
		claudeRequest: req,
		groupID:       *resolvedGroupID,
		apiKeyID:      keyID,
	}
	paidCtx := context.WithValue(ctx, paidFallbackPermitKey{}, permit)
	selection, err = s.selectAccountWithLoadAwarenessInPool(paidCtx, groupID, sessionHash, requestedModel, excludedIDs, metadataUserID, sub2apiUserID)
	if err == nil && selection != nil && selection.Account != nil {
		permit.accountID = selection.Account.ID
		selection.paidFallbackPermit = permit
		slog.WarnContext(ctx, "paid_fallback_selected",
			"platform", PlatformAnthropic,
			"group_id", *resolvedGroupID,
			"api_key_id", keyID,
			"account_id", permit.accountID,
			"model", requestedModel,
			"acquired", selection.Acquired,
		)
	}
	return selection, err
}

// ordinaryClaudePoolUnavailableForPaidFallback verifies with fresh repository
// data that at least one eligible ordinary account exists in the group for the
// request and that every eligible ordinary account is currently unavailable due
// to runtime failure/rate-limit/overload/quota/window/RPM conditions.
// Manual disable, expiry-only pause, busy capacity, profit veto, channel
// restriction, unknown exclusions and repository errors fail closed.
func (s *GatewayService) ordinaryClaudePoolUnavailableForPaidFallback(ctx context.Context, req claudePaidFallbackRequest) bool {
	if s == nil || s.accountRepo == nil || req.GroupID == nil || *req.GroupID <= 0 {
		return false
	}
	ctx = context.WithValue(ctx, paidFallbackPermitKey{}, (*paidFallbackPermit)(nil))
	ctx = s.withChannelMappedModelRateLimit(ctx, req.GroupID, req.RequestedModel)
	ctx = s.withGatewayProfitControlGate(ctx, req.GroupID)
	ctx = withAccountGroupModelConstraint(ctx, PlatformAnthropic, req.RequestedModel)

	if s.checkChannelPricingRestriction(ctx, req.GroupID, req.RequestedModel) {
		return false
	}

	// Include StatusError so accounts marked error by 401/403 on this or a
	// previous request still serve as failure evidence.
	accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", "", "", *req.GroupID, "")
	if err != nil {
		return false
	}

	ctx = s.withWindowCostPrefetch(ctx, accounts)
	ctx = s.withRPMPrefetch(ctx, accounts)
	needsUpstreamCheck := s.needsUpstreamChannelRestrictionCheck(ctx, req.GroupID)
	now := time.Now()

	hasFailure := false
	for i := range accounts {
		account := &accounts[i]
		if account.Status != StatusActive && account.Status != StatusError {
			continue
		}
		if !account.Schedulable && account.Status != StatusError {
			continue
		}
		if account.IsPaidFallback() {
			continue
		}
		// Admin-configured expiry pause is not a runtime failure trigger.
		if account.AutoPauseOnExpired && account.ExpiresAt != nil && !now.Before(*account.ExpiresAt) {
			continue
		}
		if !s.isAccountAllowedForPlatform(ctx, account, PlatformAnthropic, true, req.RequestedModel) {
			continue
		}
		if req.RequestedModel != "" && !s.isModelSupportedByAccountWithContext(ctx, account, req.RequestedModel) {
			continue
		}
		if needsUpstreamCheck && s.isUpstreamModelRestrictedByChannel(ctx, *req.GroupID, account, req.RequestedModel) {
			continue
		}
		if vetoed, _ := openAIProfitControlVetoReason(ctx, account); vetoed {
			return false
		}
		if _, excluded := req.ExcludedIDs[account.ID]; excluded {
			if !paidFallbackFailedAccount(ctx, account.ID) {
				return false
			}
			hasFailure = true
			continue
		}
		runtimeUnavailable := account.Status == StatusError ||
			paidFallbackFuture(account.RateLimitResetAt) ||
			paidFallbackFuture(account.OverloadUntil) ||
			paidFallbackFuture(account.TempUnschedulableUntil) ||
			(account.SupportsAccountQuota() && account.IsQuotaExceeded()) ||
			!s.isAccountSchedulableForModelSelection(ctx, account, req.RequestedModel) ||
			!s.isAccountSchedulableForWindowCost(ctx, account, false) ||
			!s.isAccountSchedulableForRPM(ctx, account, false)
		if runtimeUnavailable {
			hasFailure = true
			continue
		}
		// At least one healthy ordinary account is available (or merely busy
		// waiting for a concurrency slot): never spend on paid reserves.
		return false
	}
	return hasFailure
}

// refreshClaudePaidFallbackAdmission rechecks a selected Claude paid fallback
// account (especially after waiting for a concurrency slot) against current
// account state, group membership, model support and channel restrictions.
func (s *GatewayService) refreshClaudePaidFallbackAdmission(ctx context.Context, permit *paidFallbackPermit, selected *Account) (*Account, bool) {
	if s == nil || permit == nil || selected == nil || !selected.IsPaidFallback() {
		return selected, true
	}
	if s.accountRepo == nil {
		return selected, false
	}
	latest := selected
	if dbLatest, err := s.accountRepo.GetByID(ctx, selected.ID); err == nil && dbLatest != nil {
		latest = dbLatest
	} else {
		return selected, false
	}
	if latest == nil || !latest.IsPaidFallback() || !strings.EqualFold(strings.TrimSpace(latest.Platform), PlatformAnthropic) {
		return selected, false
	}
	req := permit.claudeRequest
	if !s.isAccountSchedulableForSelection(latest) {
		return selected, false
	}
	if req.GroupID != nil && !s.isAccountInGroup(latest, req.GroupID) {
		return selected, false
	}
	if req.RequestedModel != "" && !s.isModelSupportedByAccountWithContext(ctx, latest, req.RequestedModel) {
		return selected, false
	}
	if !s.isAccountSchedulableForModelSelection(ctx, latest, req.RequestedModel) || !s.isAccountSchedulableForQuota(latest) {
		return selected, false
	}
	if req.GroupID != nil && s.needsUpstreamChannelRestrictionCheck(ctx, req.GroupID) &&
		s.isUpstreamModelRestrictedByChannel(ctx, *req.GroupID, latest, req.RequestedModel) {
		return selected, false
	}
	// Preserve hydrated credentials from selected when snapshot returned a light copy.
	if len(latest.Credentials) == 0 && len(selected.Credentials) > 0 {
		copied := *latest
		copied.Credentials = selected.Credentials
		latest = &copied
	}
	return latest, true
}

// PaidFallbackRetryAllowed reports whether a failed ordinary attempt may be
// granted one additional paid-fallback-only selection attempt.
func (s *GatewayService) PaidFallbackRetryAllowed(ctx context.Context, groupID *int64, account *Account) bool {
	if s == nil || account == nil || account.IsPaidFallback() || ctx.Err() != nil {
		return false
	}
	if !isPaidFallbackClaudeEligible(ctx) {
		return false
	}
	_, resolvedGroupID, err := s.checkClaudeCodeRestriction(ctx, groupID)
	if err != nil || resolvedGroupID == nil || *resolvedGroupID <= 0 {
		return false
	}
	return s.settingService.paidFallbackAllowed(ctx, resolvedGroupID)
}

// IsPaidFallbackAccount reports whether accountID currently refers to a paid
// fallback account (used to force sticky rebinding when ordinary capacity
// recovers from a prior fallback session).
func (s *GatewayService) IsPaidFallbackAccount(ctx context.Context, accountID int64) bool {
	if s == nil || accountID <= 0 {
		return false
	}
	if s.schedulerSnapshot != nil {
		if acc, err := s.schedulerSnapshot.GetAccount(ctx, accountID); err == nil && acc != nil {
			return acc.IsPaidFallback()
		}
	}
	if s.accountRepo != nil {
		if acc, err := s.accountRepo.GetByID(ctx, accountID); err == nil && acc != nil {
			return acc.IsPaidFallback()
		}
	}
	return false
}

// doClaudeModelUpstream executes an upstream Claude model HTTP request with
// paid-fallback model-send and upstream-model audit context markers attached.
func (s *GatewayService) doClaudeModelUpstream(
	request *http.Request,
	proxyURL string,
	account *Account,
	tlsProfile *tlsfingerprint.Profile,
	upstreamModel string,
) (*http.Response, error) {
	ctx := WithPaidFallbackModelSend(request.Context())
	if trimmed := strings.TrimSpace(upstreamModel); trimmed != "" {
		ctx = context.WithValue(ctx, paidFallbackUpstreamModelKey{}, trimmed)
	}
	return s.httpUpstream.DoWithTLS(request.WithContext(ctx), proxyURL, account.ID, account.Concurrency, tlsProfile)
}
