package service

import (
	"context"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type affiliateSettlementStub struct {
	AffiliateRepository
	calls int
}

func (r *affiliateSettlementStub) SettleFrozenQuotas(_ context.Context, userID int64, limit int) (int, []int64, error) {
	if userID != 0 || limit != 200 {
		panic("invalid settlement batch")
	}
	r.calls++
	if r.calls == 1 {
		return 200, []int64{42}, nil
	}
	if r.calls == 2 {
		return 1, []int64{9}, nil
	}
	return 0, nil, nil
}

type affiliateCacheSpy struct {
	APIKeyAuthCacheInvalidator
	ids []int64
}

func (s *affiliateCacheSpy) InvalidateAuthCacheByUserID(_ context.Context, id int64) {
	s.ids = append(s.ids, id)
}

func TestAffiliateSettlementWorkerDrainsBatchesAndHonorsLease(t *testing.T) {
	r := &affiliateSettlementStub{}
	cache := &affiliateCacheSpy{}
	svc := NewAffiliateService(r, nil, cache, nil)
	w := NewAffiliateSettlementService(svc, time.Minute)
	lock := &fakeLeaderLockCache{}
	w.SetLeaderLock(lock, nil)
	ctx := context.Background()
	acquired, err := lock.TryAcquireLeaderLock(ctx, "affiliate:auto-settlement:leader", "peer", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired)
	require.NoError(t, w.RunOnce(context.TODO()))
	require.Zero(t, r.calls)
	require.NoError(t, lock.ReleaseLeaderLock(ctx, affiliateSettlementLeaderLockKey, "peer"))
	require.NoError(t, w.RunOnce(ctx))
	require.Equal(t, 3, r.calls)
	require.Equal(t, []int64{42, 9}, cache.ids)
	require.Empty(t, lock.heldBy(affiliateSettlementLeaderLockKey))
	w.Stop()
	w.Stop()
	require.ErrorIs(t, w.ctx.Err(), context.Canceled)
}

func TestAffiliateAttributionAndRefundDefaults(t *testing.T) {
	s := &AffiliateService{}
	owner := &AffiliateSummary{UserID: 5}
	rate := 12.5
	inviter := &AffiliateSummary{UserID: 7, AffRebateRatePercent: &rate}
	for _, kind := range []string{"team_recharge", "team_admin_adjust"} {
		a := AffiliateAccrual{SourceType: kind, InitiatorID: 6}
		plan, reason := s.PlanAffiliateAccrual(context.Background(), owner, inviter, 80, a)
		require.Empty(t, reason)
		require.EqualValues(t, 5, plan.InviteeID)
		require.EqualValues(t, 7, plan.InviterID)
		require.Equal(t, 10.0, plan.Amount)
		require.Equal(t, 168, plan.FreezeHours)
		_, reason = s.PlanAffiliateAccrual(context.Background(), owner, owner, 80, a)
		require.Equal(t, "self_invite", reason)
		a.InitiatorID = 7
		_, reason = s.PlanAffiliateAccrual(context.Background(), owner, inviter, 80, a)
		require.Equal(t, "self_invite", reason)
	}
	require.True(t, AdminRechargeRebateEnabledDefault)
	for raw, want := range map[string]int{"": 7, "invalid": 7, "0": 0, "-1": 7, "400": 365, "30": 30} {
		require.Equal(t, want, parseUserRefundWindowDays(raw))
	}
}

func TestSelfRefundAnchorWindowAndUntouchedComponents(t *testing.T) {
	now := time.Now()
	at := now.Add(-7 * 24 * time.Hour)
	paid := at.Add(-time.Hour)
	order := &dbent.PaymentOrder{CompletedAt: &at, PaidAt: &paid, CreatedAt: paid.Add(-time.Hour)}
	require.NoError(t, checkSelfRefundWindow(order, 7, now))
	err := checkSelfRefundWindow(order, 7, now.Add(time.Nanosecond))
	require.Equal(t, "REFUND_WINDOW_EXPIRED", infraerrors.Reason(err))
	require.NoError(t, checkSelfRefundWindow(order, 0, now.AddDate(10, 0, 0)))
	order.CompletedAt = nil
	require.Equal(t, paid, selfRefundAnchor(order))
	order.PaidAt = nil
	require.Equal(t, order.CreatedAt, selfRefundAnchor(order))
	f := paymentWalletFunding{Paid: decimal.NewFromInt(8), Gift: decimal.NewFromInt(2)}
	u := &dbent.User{Balance: 10, WalletAvailablePaid: 8}
	require.NoError(t, checkSelfRefundFunding(&f, u, false))
	require.Equal(t, "REFUND_REQUIRES_MANUAL_REVIEW", infraerrors.Reason(checkSelfRefundFunding(nil, u, false)))
	require.Equal(t, "REFUND_ORDER_ALREADY_USED", infraerrors.Reason(checkSelfRefundFunding(&f, u, true)))
	for _, p := range []*decimal.Decimal{&f.RefundedPaid, &f.ReservedPaid, &f.ReservedGift, &f.ReclaimedGift} {
		*p = decimal.New(1, -8)
		require.Equal(t, "REFUND_ORDER_ALREADY_USED", infraerrors.Reason(checkSelfRefundFunding(&f, u, false)))
		*p = decimal.Zero
	}
	u.Balance = 9.99999999
	require.NoError(t, checkSelfRefundFunding(&f, u, false))
	u.Balance = 9
	require.Error(t, checkSelfRefundFunding(&f, u, false))
	u.Balance = 12
	u.WalletAvailablePaid = 7
	require.Error(t, checkSelfRefundFunding(&f, u, false))
}

type blockingAffiliateBatch struct {
	AffiliateRepository
	entered chan struct{}
	release chan struct{}
}

func (r *blockingAffiliateBatch) SettleFrozenQuotas(ctx context.Context, _ int64, _ int) (int, []int64, error) {
	select {
	case r.entered <- struct{}{}:
	default:
		return 0, nil, context.DeadlineExceeded
	}
	select {
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	case <-r.release:
		return 0, nil, nil
	}
}

func TestAffiliateConcurrentWorkersOnlyOneMaySettle(t *testing.T) {
	repo := &blockingAffiliateBatch{entered: make(chan struct{}, 2), release: make(chan struct{})}
	lock := &fakeLeaderLockCache{}
	svc := NewAffiliateService(repo, nil, nil, nil)
	worker := func() *AffiliateSettlementService {
		w := NewAffiliateSettlementService(svc, time.Minute)
		w.SetLeaderLock(lock, nil)
		t.Cleanup(w.Stop)
		return w
	}
	first, second := worker(), worker()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- first.RunOnce(ctx) }()
	select {
	case <-repo.entered:
	case <-ctx.Done():
		t.Fatal("leader did not enter batch")
	}
	require.NoError(t, second.RunOnce(ctx))
	require.Empty(t, repo.entered)
	close(repo.release)
	require.NoError(t, <-done)
	require.Empty(t, lock.heldBy(affiliateSettlementLeaderLockKey))
}
