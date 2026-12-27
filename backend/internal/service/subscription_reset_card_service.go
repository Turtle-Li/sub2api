package service

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrResetCardRepositoryUnavailable = infraerrors.InternalServer("RESET_CARD_REPOSITORY_UNAVAILABLE", "reset card service is unavailable")
	ErrResetCardInvalidCount          = infraerrors.BadRequest("RESET_CARD_INVALID_COUNT", "reset card count must be between 1 and 1000")
	ErrResetCardInvalidExpiry         = infraerrors.BadRequest("RESET_CARD_INVALID_EXPIRY", "reset card expiry must be in the future and no later than 2099-12-31")
	ErrResetCardInvalidGroups         = infraerrors.BadRequest("RESET_CARD_INVALID_GROUPS", "at least one subscription group is required")
	ErrResetCardGroupInactive         = infraerrors.BadRequest("RESET_CARD_GROUP_INACTIVE", "reset cards can only be granted to active subscription groups")
	ErrResetCardRecipientUnavailable  = infraerrors.Conflict("RESET_CARD_RECIPIENT_UNAVAILABLE", "the subscription is no longer active or eligible for reset cards")
	ErrResetCardUnavailable           = infraerrors.Conflict("RESET_CARD_UNAVAILABLE", "no unexpired reset card is available for this subscription")
	ErrResetCardTierInsufficient      = infraerrors.Conflict("RESET_CARD_TIER_INSUFFICIENT", "available reset cards in this family are from a lower subscription tier")
)

func (s *SubscriptionService) SetResetCardRepository(repo SubscriptionResetCardRepository) {
	s.resetCardRepo = repo
}

// GetAvailableResetCardCount returns the current number of unexpired reset
// cards for one subscription. Gateway middleware calls this only after a
// subscription usage limit is reached, keeping the normal request path free of
// an additional database query.
func (s *SubscriptionService) GetAvailableResetCardCount(ctx context.Context, subscriptionID int64) (int, error) {
	if s.resetCardRepo == nil {
		return 0, ErrResetCardRepositoryUnavailable
	}
	if subscriptionID <= 0 {
		return 0, ErrSubscriptionNotFound
	}

	summaries, err := s.resetCardRepo.ListAvailable(ctx, []int64{subscriptionID}, time.Now())
	if err != nil {
		return 0, err
	}
	return summaries[subscriptionID].AvailableCount, nil
}

func (s *SubscriptionService) GrantResetCards(ctx context.Context, input *GrantSubscriptionResetCardsInput) (*GrantSubscriptionResetCardsResult, error) {
	if s.resetCardRepo == nil {
		return nil, ErrResetCardRepositoryUnavailable
	}
	if input == nil || len(input.GroupIDs) == 0 {
		return nil, ErrResetCardInvalidGroups
	}
	for _, groupID := range input.GroupIDs {
		if groupID <= 0 {
			return nil, ErrResetCardInvalidGroups
		}
	}

	now, err := validateResetCardGrant(input.Count, input.ExpiresAt)
	if err != nil {
		return nil, err
	}

	groupIDs := uniquePositiveInt64s(input.GroupIDs)
	if len(groupIDs) == 0 {
		return nil, ErrResetCardInvalidGroups
	}
	for _, groupID := range groupIDs {
		group, err := s.groupRepo.GetByID(ctx, groupID)
		if err != nil {
			return nil, err
		}
		if !group.IsSubscriptionType() {
			return nil, ErrGroupNotSubscriptionType
		}
		if !group.IsActive() {
			return nil, ErrResetCardGroupInactive
		}
	}

	byGroup, err := s.resetCardRepo.GrantToGroups(ctx, groupIDs, input.Count, input.ExpiresAt, input.IssuedBy, now)
	if err != nil {
		return nil, err
	}
	var recipients int64
	for _, count := range byGroup {
		recipients += count
	}

	return &GrantSubscriptionResetCardsResult{
		GroupIDs:          groupIDs,
		RecipientCount:    recipients,
		CardCount:         recipients * int64(input.Count),
		RecipientsByGroup: byGroup,
		ExpiresAt:         input.ExpiresAt,
	}, nil
}

// GrantResetCardsToSubscription grants cards to exactly one active user
// subscription. It is used by the per-row admin action and never fans out to
// other subscriptions owned by the same user or in the same group.
func (s *SubscriptionService) GrantResetCardsToSubscription(
	ctx context.Context,
	input *GrantSubscriptionResetCardsToSubscriptionInput,
) (*GrantSubscriptionResetCardsToSubscriptionResult, error) {
	if s.resetCardRepo == nil {
		return nil, ErrResetCardRepositoryUnavailable
	}
	if input == nil || input.SubscriptionID <= 0 {
		return nil, ErrSubscriptionNotFound
	}

	now, err := validateResetCardGrant(input.Count, input.ExpiresAt)
	if err != nil {
		return nil, err
	}
	subscription, err := s.userSubRepo.GetByID(ctx, input.SubscriptionID)
	if err != nil {
		return nil, err
	}
	if subscription.Status == SubscriptionStatusExpired || !subscription.ExpiresAt.After(now) {
		return nil, ErrSubscriptionExpired
	}
	if subscription.Status != SubscriptionStatusActive {
		return nil, ErrSubscriptionSuspended
	}

	group := subscription.Group
	if group == nil {
		group, err = s.groupRepo.GetByID(ctx, subscription.GroupID)
		if err != nil {
			return nil, err
		}
	}
	if !group.IsSubscriptionType() {
		return nil, ErrGroupNotSubscriptionType
	}
	if !group.IsActive() {
		return nil, ErrResetCardGroupInactive
	}

	bySubscription, err := s.resetCardRepo.GrantToSubscriptions(
		ctx,
		[]int64{input.SubscriptionID},
		input.Count,
		input.ExpiresAt,
		input.IssuedBy,
		now,
	)
	if err != nil {
		return nil, err
	}
	if bySubscription[input.SubscriptionID] != 1 {
		return nil, ErrResetCardRecipientUnavailable
	}

	return &GrantSubscriptionResetCardsToSubscriptionResult{
		SubscriptionID: input.SubscriptionID,
		UserID:         subscription.UserID,
		GroupID:        subscription.GroupID,
		CardCount:      int64(input.Count),
		ExpiresAt:      input.ExpiresAt,
	}, nil
}

func validateResetCardGrant(count int, expiresAt time.Time) (time.Time, error) {
	if count < 1 || count > MaxResetCardsPerGrant {
		return time.Time{}, ErrResetCardInvalidCount
	}
	now := time.Now()
	if !expiresAt.After(now) || expiresAt.After(MaxExpiresAt) {
		return time.Time{}, ErrResetCardInvalidExpiry
	}
	return now, nil
}

// ResetCardUseTransaction spans the debit, the refreshed response and, for
// keyed requests, the exact idempotency claim. All reads use its context.
type ResetCardUseTransaction interface {
	Commit() error
	Rollback() error
	MarkResetCardSucceeded(context.Context, IdempotencyExecutionClaim, int, string, time.Time) error
}

type resetCardUseRepository interface {
	BeginResetCardUse(context.Context) (context.Context, ResetCardUseTransaction, error)
}

type resetCardUseCommit struct {
	tx       ResetCardUseTransaction
	response any
}

func (m *resetCardUseCommit) IdempotencyResponseData() any { return m.response }

func (m *resetCardUseCommit) FinalizeIdempotencySuccess(ctx context.Context, claim IdempotencyExecutionClaim, status int, _ string, expires time.Time) error {
	// Preserve the complete public DTO even if the generic log redactor
	// truncates a subscription with a large number of grant batches.
	body, err := json.Marshal(m.response)
	if err != nil {
		return ErrIdempotencyStoreUnavail.WithCause(err)
	}
	if err := m.tx.MarkResetCardSucceeded(ctx, claim, status, string(body), expires); err != nil {
		return err
	}
	if err := m.tx.Commit(); err != nil {
		return ErrIdempotencyStoreUnavail.WithCause(err)
	}
	return nil
}

func (s *SubscriptionService) prepareResetCardUse(ctx context.Context, userID, subscriptionID int64) (*UserSubscription, ResetCardUseTransaction, error) {
	repo, ok := s.resetCardRepo.(resetCardUseRepository)
	if !ok || s.userSubRepo == nil {
		return nil, nil, ErrResetCardRepositoryUnavailable
	}
	if userID <= 0 || subscriptionID <= 0 {
		return nil, nil, ErrSubscriptionNotFound
	}
	txCtx, tx, err := repo.BeginResetCardUse(ctx)
	if err != nil {
		return nil, nil, err
	}
	prepared := false
	defer func() {
		if !prepared {
			_ = tx.Rollback()
		}
	}()
	now := time.Now()
	if _, err := s.resetCardRepo.ConsumeAndReset(txCtx, userID, subscriptionID, now, startOfDay(now)); err != nil {
		return nil, nil, err
	}
	sub, err := s.userSubRepo.GetByID(txCtx, subscriptionID)
	if err != nil {
		return nil, nil, err
	}
	items := []UserSubscription{*sub}
	if err := s.attachResetCardSummaries(txCtx, items); err != nil {
		return nil, nil, err
	}
	prepared = true
	return &items[0], tx, nil
}

func (s *SubscriptionService) invalidateAfterReset(userID, groupID int64) {
	if err := s.invalidateSubscriptionCaches(userID, groupID); err != nil {
		log.Printf("Warning: failed to invalidate subscription caches after reset card use: user=%d group=%d err=%v", userID, groupID, err)
	}
}

func (s *SubscriptionService) UseResetCard(ctx context.Context, userID, subscriptionID int64) (*UserSubscription, error) {
	sub, tx, err := s.prepareResetCardUse(ctx, userID, subscriptionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateAfterReset(userID, sub.GroupID)
	return sub, nil
}

// UseResetCardIdempotent owns rollback even when serialization or lease
// validation fails before the coordinator invokes the finalizer.
func (s *SubscriptionService) UseResetCardIdempotent(ctx context.Context, userID, subscriptionID int64, coordinator *IdempotencyCoordinator, opts IdempotencyExecuteOptions, present func(*UserSubscription) any) (*IdempotencyExecuteResult, error) {
	if coordinator == nil {
		return nil, ErrIdempotencyStoreUnavail
	}
	opts.RequireFencedFinalizer = true
	var pending resetCardUseCommit
	defer func() {
		if pending.tx != nil {
			_ = pending.tx.Rollback()
		}
	}()
	var groupID int64
	result, err := coordinator.Execute(ctx, opts, func(ctx context.Context) (any, error) {
		sub, tx, err := s.prepareResetCardUse(ctx, userID, subscriptionID)
		if err != nil {
			return nil, err
		}
		pending.tx = tx
		groupID = sub.GroupID
		pending.response = present(sub)
		return &pending, nil
	})
	if err != nil {
		return nil, err
	}
	if result.Replayed && s.userSubRepo != nil {
		// Repair invalidation after a lost commit acknowledgement. A failed
		// cache repair must never change a committed response into a failure.
		if sub, readErr := s.userSubRepo.GetByID(ctx, subscriptionID); readErr == nil && sub != nil {
			groupID = sub.GroupID
		}
	}
	if groupID > 0 {
		s.invalidateAfterReset(userID, groupID)
	}
	return result, nil
}

func (s *SubscriptionService) attachResetCardSummaries(ctx context.Context, subscriptions []UserSubscription) error {
	if s.resetCardRepo == nil || len(subscriptions) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(subscriptions))
	for i := range subscriptions {
		subscriptions[i].ResetCardCount = 0
		subscriptions[i].ResetCardBatches = nil
		ids = append(ids, subscriptions[i].ID)
	}
	summaries, err := s.resetCardRepo.ListAvailable(ctx, ids, time.Now())
	if err != nil {
		return err
	}
	for i := range subscriptions {
		if summary, ok := summaries[subscriptions[i].ID]; ok {
			subscriptions[i].ResetCardCount = summary.AvailableCount
			subscriptions[i].ResetCardBatches = append([]SubscriptionResetCardBatch(nil), summary.Batches...)
		}
	}
	return nil
}

func uniquePositiveInt64s(values []int64) []int64 {
	seen := make(map[int64]struct{}, len(values))
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
