package service

import (
	"context"
	"strings"
	"time"
)

// AccountPinnedAtExtraKey stores the UTC RFC3339Nano pin timestamp in accounts.extra.
// Pinning only affects admin account list ordering and never affects request scheduling.
// Current simplification: stored in JSONB extra without a dedicated column or expression index
// to preserve zero-DDL blue/green rollback safety (safe for typical account tables up to ~10k rows;
// if accounts exceed ~50k rows and list ORDER BY latency becomes measurable, promote to an indexed
// pinned_at column or partial expression index; owner: backend/admin accounts).
const AccountPinnedAtExtraKey = "pinned_at"

const accountPinnedAtLayout = "2006-01-02T15:04:05.000000000Z"

// FormatAccountPinnedAt formats a timestamp in fixed-width UTC RFC3339Nano form.
func FormatAccountPinnedAt(t time.Time) string {
	return t.UTC().Format(accountPinnedAtLayout)
}

// GetPinnedAt returns the non-empty pin timestamp when the account is pinned.
func (a *Account) GetPinnedAt() *string {
	if a == nil || a.Extra == nil {
		return nil
	}
	raw, ok := a.Extra[AccountPinnedAtExtraKey].(string)
	if !ok {
		return nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// IsPinned reports whether the account is pinned to the top of admin account lists.
func (a *Account) IsPinned() bool {
	return a.GetPinnedAt() != nil
}

// BatchPinAccountError records a per-account failure in a batch pin operation.
type BatchPinAccountError struct {
	AccountID int64  `json:"account_id"`
	Error     string `json:"error"`
}

// BatchPinAccountsResult reports the outcome of a batch pin/unpin operation.
type BatchPinAccountsResult struct {
	Success    int                    `json:"success"`
	Failed     int                    `json:"failed"`
	SuccessIDs []int64                `json:"success_ids"`
	FailedIDs  []int64                `json:"failed_ids"`
	Errors     []BatchPinAccountError `json:"errors,omitempty"`
}

type accountBulkPinRepository interface {
	BulkSetPinned(ctx context.Context, ids []int64, pinnedAt *string) ([]int64, error)
}

func (s *adminServiceImpl) SetAccountPinned(ctx context.Context, id int64, pinned bool) (*Account, error) {
	updates := map[string]any{
		AccountPinnedAtExtraKey: nil,
	}
	if pinned {
		updates[AccountPinnedAtExtraKey] = FormatAccountPinnedAt(time.Now())
	}
	if err := s.accountRepo.UpdateExtra(ctx, id, updates); err != nil {
		return nil, err
	}
	return s.accountRepo.GetByID(ctx, id)
}

func (s *adminServiceImpl) BatchSetAccountsPinned(ctx context.Context, ids []int64, pinned bool) (*BatchPinAccountsResult, error) {
	deduped := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}

	result := &BatchPinAccountsResult{
		SuccessIDs: make([]int64, 0, len(deduped)),
		FailedIDs:  make([]int64, 0),
	}
	if len(deduped) == 0 {
		return result, nil
	}

	var pinnedAt *string
	if pinned {
		ts := FormatAccountPinnedAt(time.Now())
		pinnedAt = &ts
	}

	validIDs := make([]int64, 0, len(deduped))
	for _, id := range deduped {
		if id <= 0 {
			result.Failed++
			result.FailedIDs = append(result.FailedIDs, id)
			result.Errors = append(result.Errors, BatchPinAccountError{
				AccountID: id,
				Error:     "invalid account ID",
			})
			continue
		}
		validIDs = append(validIDs, id)
	}
	if len(validIDs) == 0 {
		return result, nil
	}

	if bulkRepo, ok := s.accountRepo.(accountBulkPinRepository); ok {
		updatedIDs, err := bulkRepo.BulkSetPinned(ctx, validIDs, pinnedAt)
		if err != nil {
			return nil, err
		}
		updatedSet := make(map[int64]struct{}, len(updatedIDs))
		for _, id := range updatedIDs {
			updatedSet[id] = struct{}{}
		}
		for _, id := range validIDs {
			if _, updated := updatedSet[id]; updated {
				result.Success++
				result.SuccessIDs = append(result.SuccessIDs, id)
			} else {
				result.Failed++
				result.FailedIDs = append(result.FailedIDs, id)
				result.Errors = append(result.Errors, BatchPinAccountError{
					AccountID: id,
					Error:     ErrAccountNotFound.Error(),
				})
			}
		}
		return result, nil
	}

	updates := map[string]any{
		AccountPinnedAtExtraKey: nil,
	}
	if pinnedAt != nil {
		updates[AccountPinnedAtExtraKey] = *pinnedAt
	}
	for _, id := range validIDs {
		if err := s.accountRepo.UpdateExtra(ctx, id, updates); err != nil {
			result.Failed++
			result.FailedIDs = append(result.FailedIDs, id)
			result.Errors = append(result.Errors, BatchPinAccountError{
				AccountID: id,
				Error:     err.Error(),
			})
			continue
		}
		result.Success++
		result.SuccessIDs = append(result.SuccessIDs, id)
	}
	return result, nil
}
