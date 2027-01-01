//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
)

type affiliateTxRepo struct {
	paymentFulfillmentAffiliateRepoStub
	source        AffiliateAccrual
	clawbackTotal float64
	full          bool
	fail          error
}

func (r *affiliateTxRepo) AccrueQuotaWithSource(_ context.Context, a AffiliateAccrual) (float64, string, error) {
	r.source = a
	return a.Amount, "", nil
}
func (r *affiliateTxRepo) ClawbackFrozenRebateForOrderTx(ctx context.Context, oid int64, total, paid float64, full bool) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return errors.New("missing transaction")
	}
	order, err := tx.PaymentOrder.Get(ctx, oid)
	if err != nil {
		return err
	}
	if order.PayAmount != paid || (order.Status != OrderStatusRefunded && order.Status != OrderStatusPartiallyRefunded) {
		return errors.New("refund not yet finalized")
	}
	r.clawbackTotal, r.full = total, full
	return r.fail
}

func TestAffiliateAccrualInvalidatesOnlyAfterCommit(t *testing.T) {
	ctx := context.Background()
	client := newUnifiedRefundSQLiteClient(t)
	inviter := int64(7)
	team, order := int64(41), int64(43)
	repo := &affiliateTxRepo{}
	repo.inviterSummary = &AffiliateSummary{UserID: inviter}
	repo.inviteeSummary = &AffiliateSummary{UserID: 5, InviterID: &inviter, CreatedAt: time.Now()}
	cache := &affiliateCacheSpy{}
	settings := &paymentFulfillmentSettingRepoStub{values: map[string]string{SettingKeyAffiliateEnabled: "true"}}
	svc := NewAffiliateService(repo, NewSettingService(settings, nil), cache, nil)
	for _, tc := range []struct {
		freeze   string
		rollback bool
	}{{"168", false}, {"0", true}, {"0", false}} {
		settings.values[SettingKeyAffiliateRebateFreezeHours] = tc.freeze
		tx, err := client.Tx(ctx)
		require.NoError(t, err)
		amount, reason, err := svc.accrueRebate(dbent.NewTxContext(ctx, tx), 5, 10, AffiliateAccrual{SourceType: "team_recharge", SourceTeamID: &team, SourceOrderID: &order, InitiatorID: 6})
		require.NoError(t, err)
		require.Empty(t, reason)
		require.Equal(t, 2.0, amount)
		require.Equal(t, "team_recharge", repo.source.SourceType)
		require.Equal(t, team, *repo.source.SourceTeamID)
		require.Equal(t, int64(5), repo.source.InviteeID)
		require.Empty(t, cache.ids)
		if tc.rollback {
			require.NoError(t, tx.Rollback())
		} else {
			require.NoError(t, tx.Commit())
		}
	}
	require.Equal(t, []int64{7}, cache.ids)
}

func TestAffiliateRefundClawbackSharesTransaction(t *testing.T) {
	for _, tc := range []struct {
		name         string
		amount, cash float64
		fail         bool
	}{{"partial", 50, 4, false}, {"full", 100, 10, false}, {"rollback", 100, 10, true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := newUnifiedRefundSQLiteClient(t)
			order := createPendingRefundOrderForTest(t, ctx, c, tc.name)
			order, err := c.PaymentOrder.UpdateOneID(order.ID).SetStatus(OrderStatusRefunding).SetPayAmount(10).SetRefundRequestedAmount(tc.amount).Save(ctx)
			require.NoError(t, err)
			repo := &affiliateTxRepo{}
			if tc.fail {
				repo.fail = errors.New("ledger unavailable")
			}
			svc := &PaymentService{entClient: c, affiliateService: NewAffiliateService(repo, nil, nil, nil)}
			_, err = svc.markRefundOk(ctx, &RefundPlan{Order: order, OrderID: order.ID, RefundAmount: tc.amount, GatewayAmount: tc.cash})
			if tc.fail {
				require.ErrorIs(t, err, repo.fail)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.cash, repo.clawbackTotal)
			require.Equal(t, tc.amount == 100, repo.full)
			saved, err := c.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			if tc.fail {
				require.Equal(t, OrderStatusRefunding, saved.Status)
				require.Zero(t, saved.RefundAmount)
			} else {
				require.Equal(t, tc.amount, saved.RefundAmount)
			}
		})
	}
}
