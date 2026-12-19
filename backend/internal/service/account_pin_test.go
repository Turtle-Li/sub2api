package service

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type pinTestAccountRepo struct {
	AccountRepository
	accounts       map[int64]*Account
	bulkUpdates    []AccountBulkUpdate
	bulkPinCalls   int
	useBulkPin     bool
	updateExtraErr map[int64]error
}

func newPinTestAccountRepo(accounts ...*Account) *pinTestAccountRepo {
	m := make(map[int64]*Account, len(accounts))
	for _, a := range accounts {
		cp := *a
		if a.Extra != nil {
			cp.Extra = maps.Clone(a.Extra)
		}
		if a.Credentials != nil {
			cp.Credentials = maps.Clone(a.Credentials)
		}
		m[a.ID] = &cp
	}
	return &pinTestAccountRepo{
		accounts:       m,
		updateExtraErr: make(map[int64]error),
	}
}

func (r *pinTestAccountRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	acc, ok := r.accounts[id]
	if !ok {
		return nil, ErrAccountNotFound
	}
	cp := *acc
	if acc.Extra != nil {
		cp.Extra = maps.Clone(acc.Extra)
	}
	if acc.Credentials != nil {
		cp.Credentials = maps.Clone(acc.Credentials)
	}
	return &cp, nil
}

func (r *pinTestAccountRepo) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	out := make([]*Account, 0, len(ids))
	for _, id := range ids {
		if acc, ok := r.accounts[id]; ok {
			cp := *acc
			if acc.Extra != nil {
				cp.Extra = maps.Clone(acc.Extra)
			}
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *pinTestAccountRepo) UpdateExtra(_ context.Context, id int64, updates map[string]any) error {
	if err := r.updateExtraErr[id]; err != nil {
		return err
	}
	acc, ok := r.accounts[id]
	if !ok {
		return ErrAccountNotFound
	}
	if acc.Extra == nil {
		acc.Extra = make(map[string]any)
	}
	for k, v := range updates {
		if k == AccountPinnedAtExtraKey && v == nil {
			delete(acc.Extra, k)
			continue
		}
		acc.Extra[k] = v
	}
	return nil
}

func (r *pinTestAccountRepo) Update(_ context.Context, account *Account) error {
	if _, ok := r.accounts[account.ID]; !ok {
		return ErrAccountNotFound
	}
	cp := *account
	if account.Extra != nil {
		cp.Extra = maps.Clone(account.Extra)
	}
	if account.Credentials != nil {
		cp.Credentials = maps.Clone(account.Credentials)
	}
	r.accounts[account.ID] = &cp
	return nil
}

func (r *pinTestAccountRepo) BulkUpdate(_ context.Context, ids []int64, updates AccountBulkUpdate) (int64, error) {
	r.bulkUpdates = append(r.bulkUpdates, updates)
	return int64(len(ids)), nil
}

type pinTestBulkRepo struct {
	*pinTestAccountRepo
}

func (r *pinTestBulkRepo) BulkSetPinned(_ context.Context, ids []int64, pinnedAt *string) ([]int64, error) {
	r.bulkPinCalls++
	updated := make([]int64, 0, len(ids))
	for _, id := range ids {
		acc, ok := r.accounts[id]
		if !ok {
			continue
		}
		if acc.Extra == nil {
			acc.Extra = make(map[string]any)
		}
		if pinnedAt != nil {
			acc.Extra[AccountPinnedAtExtraKey] = *pinnedAt
		} else {
			delete(acc.Extra, AccountPinnedAtExtraKey)
		}
		updated = append(updated, id)
	}
	return updated, nil
}

func TestAccount_IsPinnedAndGetPinnedAt(t *testing.T) {
	require.False(t, (*Account)(nil).IsPinned())
	require.Nil(t, (*Account)(nil).GetPinnedAt())

	require.False(t, (&Account{}).IsPinned())
	require.False(t, (&Account{Extra: map[string]any{AccountPinnedAtExtraKey: ""}}).IsPinned())
	require.False(t, (&Account{Extra: map[string]any{AccountPinnedAtExtraKey: "   "}}).IsPinned())
	require.False(t, (&Account{Extra: map[string]any{AccountPinnedAtExtraKey: true}}).IsPinned())

	ts := FormatAccountPinnedAt(time.Date(2026, 12, 19, 9, 30, 0, 123, time.UTC))
	acc := &Account{Extra: map[string]any{AccountPinnedAtExtraKey: ts}}
	require.True(t, acc.IsPinned())
	got := acc.GetPinnedAt()
	require.NotNil(t, got)
	require.Equal(t, "2026-12-19T09:30:00.000000123Z", *got)
}

func TestAdminService_SetAccountPinned(t *testing.T) {
	ctx := context.Background()
	repo := newPinTestAccountRepo(&Account{
		ID:       10,
		Name:     "openai-real-1",
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Status:   StatusActive,
		Extra:    map[string]any{"keep_me": "yes"},
	})
	svc := &adminServiceImpl{accountRepo: repo}

	pinned, err := svc.SetAccountPinned(ctx, 10, true)
	require.NoError(t, err)
	require.True(t, pinned.IsPinned())
	require.NotNil(t, pinned.GetPinnedAt())
	require.Equal(t, "yes", pinned.Extra["keep_me"])

	unpinned, err := svc.SetAccountPinned(ctx, 10, false)
	require.NoError(t, err)
	require.False(t, unpinned.IsPinned())
	require.Nil(t, unpinned.GetPinnedAt())
	require.NotContains(t, unpinned.Extra, AccountPinnedAtExtraKey)
	require.Equal(t, "yes", unpinned.Extra["keep_me"])

	_, err = svc.SetAccountPinned(ctx, 999, true)
	require.ErrorIs(t, err, ErrAccountNotFound)
}

func TestAdminService_BatchSetAccountsPinned_BulkRepoAndFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("bulk repository path", func(t *testing.T) {
		base := newPinTestAccountRepo(
			&Account{ID: 1, Name: "a"},
			&Account{ID: 2, Name: "b"},
		)
		repo := &pinTestBulkRepo{pinTestAccountRepo: base}
		svc := &adminServiceImpl{accountRepo: repo}

		res, err := svc.BatchSetAccountsPinned(ctx, []int64{2, 1, 2, 99, -1}, true)
		require.NoError(t, err)
		require.Equal(t, 1, repo.bulkPinCalls)
		require.Equal(t, 2, res.Success)
		require.Equal(t, 2, res.Failed)
		require.Equal(t, []int64{2, 1}, res.SuccessIDs)
		require.Equal(t, []int64{-1, 99}, res.FailedIDs)
		require.True(t, repo.accounts[1].IsPinned())
		require.True(t, repo.accounts[2].IsPinned())

		unpinRes, err := svc.BatchSetAccountsPinned(ctx, []int64{1, 2}, false)
		require.NoError(t, err)
		require.Equal(t, 2, unpinRes.Success)
		require.Equal(t, 0, unpinRes.Failed)
		require.False(t, repo.accounts[1].IsPinned())
		require.False(t, repo.accounts[2].IsPinned())
	})

	t.Run("fallback update extra path", func(t *testing.T) {
		repo := newPinTestAccountRepo(
			&Account{ID: 1, Name: "a"},
			&Account{ID: 2, Name: "b"},
		)
		svc := &adminServiceImpl{accountRepo: repo}

		res, err := svc.BatchSetAccountsPinned(ctx, []int64{1, 404, 2}, true)
		require.NoError(t, err)
		require.Equal(t, 2, res.Success)
		require.Equal(t, 1, res.Failed)
		require.Equal(t, []int64{1, 2}, res.SuccessIDs)
		require.Equal(t, []int64{404}, res.FailedIDs)
		require.True(t, repo.accounts[1].IsPinned())
		require.True(t, repo.accounts[2].IsPinned())
	})
}

func TestAdminService_PinProtectedAcrossAccountMutations(t *testing.T) {
	ctx := context.Background()
	const originalPinnedAt = "2026-12-19T08:00:00.000000000Z"

	t.Run("buildAccountForCreate strips injected pinned_at", func(t *testing.T) {
		account, err := buildAccountForCreate(&CreateAccountInput{
			Name:        "created",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": "sk-test"},
		}, map[string]any{
			AccountPinnedAtExtraKey: originalPinnedAt,
			"custom_flag":           true,
		})
		require.NoError(t, err)
		require.False(t, account.IsPinned())
		require.NotContains(t, account.Extra, AccountPinnedAtExtraKey)
		require.Equal(t, true, account.Extra["custom_flag"])
	})

	t.Run("duplicateAccountExtra discards pinned_at", func(t *testing.T) {
		cloned, err := duplicateAccountExtra(map[string]any{
			AccountPinnedAtExtraKey: originalPinnedAt,
			"custom_flag":           true,
		})
		require.NoError(t, err)
		require.NotContains(t, cloned, AccountPinnedAtExtraKey)
		require.Equal(t, true, cloned["custom_flag"])
	})

	t.Run("UpdateAccount preserves existing pinned_at even when extra is cleared or forged", func(t *testing.T) {
		repo := newPinTestAccountRepo(&Account{
			ID:          7,
			Name:        "openai-real",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra: map[string]any{
				AccountPinnedAtExtraKey: originalPinnedAt,
			},
		})
		svc := &adminServiceImpl{accountRepo: repo}

		updated, err := svc.UpdateAccount(ctx, 7, &UpdateAccountInput{
			Name:  "openai-real-renamed",
			Extra: map[string]any{AccountPinnedAtExtraKey: "forged"},
		})
		require.NoError(t, err)
		require.True(t, updated.IsPinned())
		require.Equal(t, originalPinnedAt, *updated.GetPinnedAt())

		updatedEmpty, err := svc.UpdateAccount(ctx, 7, &UpdateAccountInput{
			Extra: map[string]any{},
		})
		require.NoError(t, err)
		require.True(t, updatedEmpty.IsPinned())
		require.Equal(t, originalPinnedAt, *updatedEmpty.GetPinnedAt())
	})

	t.Run("BulkUpdateAccounts strips pinned_at from extra", func(t *testing.T) {
		repo := newPinTestAccountRepo(&Account{
			ID:       8,
			Name:     "openai-bulk",
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Status:   StatusActive,
		})
		svc := &adminServiceImpl{accountRepo: repo}

		_, err := svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{
			AccountIDs: []int64{8},
			Extra: map[string]any{
				AccountPinnedAtExtraKey: originalPinnedAt,
				"other":                 "ok",
			},
		})
		require.NoError(t, err)
		require.Len(t, repo.bulkUpdates, 1)
		require.NotContains(t, repo.bulkUpdates[0].Extra, AccountPinnedAtExtraKey)
		require.Equal(t, "ok", repo.bulkUpdates[0].Extra["other"])
	})
}
