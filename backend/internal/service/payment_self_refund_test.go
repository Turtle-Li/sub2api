//go:build unit

package service

import (
	"context"
	"strconv"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestSelfRefundRequestAndProjection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		age, days int
		reason    string
	}{
		{"unused", 1, 7, ""}, {"expired", 8, 7, "REFUND_WINDOW_EXPIRED"}, {"unlimited", 30, 0, ""},
		{"team", 1, 7, "REFUND_ORDER_ALREADY_USED"}, {"spent", 1, 7, "REFUND_ORDER_ALREADY_USED"},
		{"missing", 1, 7, "REFUND_REQUIRES_MANUAL_REVIEW"}, {"disabled", 1, 7, "USER_REFUND_DISABLED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := newUnifiedRefundSQLiteClient(t)
			o := createPendingRefundOrderForTest(t, ctx, c, tc.name)
			anchor := time.Now().UTC().Add(-time.Duration(tc.age) * 24 * time.Hour)
			o, err := c.PaymentOrder.UpdateOneID(o.ID).SetStatus(OrderStatusCompleted).SetCompletedAt(anchor).SetRefundRequestedAmount(0).Save(ctx)
			require.NoError(t, err)
			_, err = c.PaymentProviderInstance.Update().SetAllowUserRefund(tc.name != "disabled").Save(ctx)
			require.NoError(t, err)
			_, err = c.User.UpdateOneID(o.UserID).SetBalance(100).SetWalletAvailablePaid(90).Save(ctx)
			require.NoError(t, err)
			if tc.name != "missing" {
				_, err = c.ExecContext(ctx, `INSERT INTO payment_wallet_fundings(payment_order_id,user_id,paid_credit_amount,gift_credit_amount,cash_paid_minor,currency) VALUES($1,$2,90,10,9000,'CNY')`, o.ID, o.UserID)
				require.NoError(t, err)
			}
			if tc.name == "team" {
				_, err = c.ExecContext(ctx, "INSERT INTO team_wallet_ledger(actor_user_id,entry_type,created_at) VALUES($1,'personal_transfer_in',$2)", o.UserID, anchor)
				require.NoError(t, err)
			}
			if tc.name == "spent" {
				_, err = c.ExecContext(ctx, "PRAGMA foreign_keys = OFF")
				require.NoError(t, err)
				_, err = c.UsageLog.Create().SetUserID(o.UserID).SetAPIKeyID(101).SetAccountID(102).SetModel("test").SetRequestID("cost").SetActualCost(0.01).SetCreatedAt(anchor.Add(time.Hour)).Save(ctx)
				require.NoError(t, err)
			}
			svc := &PaymentService{entClient: c, settingService: NewSettingService(&paymentFulfillmentSettingRepoStub{values: map[string]string{SettingKeyUserRefundWindowDays: strconv.Itoa(tc.days)}}, nil)}
			projection, err := svc.UserOrderPresentations(ctx, o.UserID, []*dbent.PaymentOrder{o})
			require.NoError(t, err)
			p := projection[o.ID]
			require.Equal(t, tc.reason, p.SelfRefundIneligibleReason)
			require.Equal(t, tc.reason == "", p.SelfRefundEligible)
			require.Equal(t, tc.days == 0, p.SelfRefundDeadline == nil)
			err = svc.RequestRefund(ctx, o.ID, o.UserID, "refund")
			if tc.reason == "" {
				require.NoError(t, err)
			} else {
				require.Equal(t, tc.reason, infraerrors.Reason(err), "%v", err)
			}
		})
	}
}

func TestReviewRefundChecksNetSettledAffiliateRebate(t *testing.T) {
	ctx := context.Background()
	svc, o := newReviewedBalanceRefundFixture(t, 100, 0.1)
	_, err := svc.entClient.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(o.ID, 10)).SetAction("AFFILIATE_REBATE_APPLIED").SetDetail("{}").SetOperator("system").Save(ctx)
	require.NoError(t, err)
	for _, status := range []string{"frozen", "cancelled", "settled"} {
		_, err = svc.entClient.ExecContext(ctx, `INSERT INTO user_affiliate_ledger (source_order_id,action,settlement_status,amount,cancelled_amount) VALUES($1,'accrue',$2,1,0.25)`, o.ID, status)
		require.NoError(t, err)
		review, err := svc.ReviewRefund(ctx, o.ID)
		require.NoError(t, err)
		if status == "settled" {
			require.Equal(t, "NON_REVERSIBLE_AFFILIATE_REBATE", review.ReasonCode)
		} else {
			require.True(t, review.CanRefund, review.ReasonCode)
		}
	}
}
