package service

import (
	"context"
	"strings"
)

// Colon is not valid in any user-supplied key. This namespace is never a bearer.
const DirectorLedgerPrefix = "director-ledger:"

func IsDirectorLedgerKey(key string) bool { return strings.HasPrefix(key, DirectorLedgerPrefix) }

// DirectorWalletIdentity resolves or provisions the hidden single-ledger APIKey
// row for internal AI Director wallet calls billed against the pricing group.
func (s *APIKeyService) DirectorWalletIdentity(ctx context.Context, u *User, pricingGroup *Group) (*APIKey, error) {
	if s == nil || u == nil || u.ID <= 0 || pricingGroup == nil || !pricingGroup.IsActive() || pricingGroup.SubscriptionType != SubscriptionTypeStandard {
		return nil, ErrDirectorWalletUnavailable
	}
	r, ok := s.apiKeyRepo.(interface {
		EnsureDirectorLedgerID(context.Context, int64, int64) (int64, error)
	})
	if !ok {
		return nil, ErrDirectorWalletUnavailable
	}
	id, err := r.EnsureDirectorLedgerID(ctx, u.ID, pricingGroup.ID)
	if err != nil {
		return nil, err
	}
	if id <= 0 {
		return nil, ErrDirectorWalletUnavailable
	}
	return &APIKey{
		ID:      id,
		UserID:  u.ID,
		User:    u,
		GroupID: &pricingGroup.ID,
		Group:   pricingGroup,
		Status:  StatusActive,
	}, nil
}

// GetActiveUserByID loads an active user for session-authenticated internal wallet flows.
func (s *APIKeyService) GetActiveUserByID(ctx context.Context, userID int64) (*User, error) {
	if s == nil || s.userRepo == nil || userID <= 0 {
		return nil, ErrDirectorWalletUnavailable
	}
	u, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil || u.ID != userID || !u.IsActive() {
		return nil, ErrUserNotFound
	}
	return u, nil
}

// ListDirectorPricingGroups returns active pay-as-you-go (standard) groups that
// can serve as the live rate-multiplier reference for AI Director wallet billing.
func (s *APIKeyService) ListDirectorPricingGroups(ctx context.Context) ([]Group, error) {
	if s == nil || s.groupRepo == nil {
		return nil, ErrDirectorWalletUnavailable
	}
	all, err := s.groupRepo.ListActive(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Group, 0, len(all))
	for _, g := range all {
		if g.IsActive() && g.SubscriptionType == SubscriptionTypeStandard {
			out = append(out, g)
		}
	}
	return out, nil
}
