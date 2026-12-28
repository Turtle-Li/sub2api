//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPaymentRefundWalletHoldReview(t *testing.T) {
	const unattributed = "UNATTRIBUTED_FROZEN_HOLD_REVIEW"
	const deficit = "WALLET_FROZEN_PAID_DEFICIT"
	for _, tc := range []struct {
		name                              string
		frozen, paid                      string
		enabled, tracked, team, oldSchema bool
		want                              string
	}{
		{"refund paid deficit", "3", "1.99999998", true, false, false, false, deficit},
		{"one unit tolerance", "3.00000001", "1.99999999", false, false, false, false, ""},
		{"personal untracked during rollout", "5", "3", false, false, false, false, unattributed},
		{"personal legacy after rollout", "5", "3", true, false, false, false, ""},
		{"legacy without tables", "5", "3", false, false, false, true, unattributed},
		{"fully accounted without tables", "3", "2", false, false, false, true, ""},
		{"tracked held principal", "7", "5", false, true, false, false, ""},
		{"tracked and legacy", "9", "6", true, true, false, false, ""},
		{"missing frozen cash", "6.99999998", "5", true, true, false, false, unattributed},
		{"unexplained principal", "8", "6.00000002", true, true, false, false, unattributed},
		{"team business freeze", "15", "2", false, false, true, false, ""},
		{"team refund deficit", "15", "1", false, false, true, false, deficit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			svc, order := newReviewedBalanceRefundFixture(t, 100, 0.1)
			exec := func(query string, args ...any) {
				t.Helper()
				_, err := svc.entClient.ExecContext(ctx, query, args...)
				require.NoError(t, err)
			}
			exec("UPDATE users SET frozen_balance=$2,wallet_frozen_paid=$3 WHERE id=$1", order.UserID, tc.frozen, tc.paid)
			exec(`INSERT INTO payment_wallet_fundings(payment_order_id,user_id,paid_credit_amount,cash_paid_minor,currency,reserved_paid_amount,reserved_gift_amount)
				VALUES (-1,$1,2,200,'CNY',2,1)`, order.UserID)
			exec("UPDATE wallet_hold_component_rollout SET enabled=$1", tc.enabled)
			if tc.tracked {
				exec(`INSERT INTO wallet_hold_components(user_id,hold_scope,hold_key,total_amount,paid_amount,unpaid_amount,bonus_amount,state)
					VALUES($1,'batch_image','batch_image:a',4,3,1,25,'held'),($1,'canvas_bgm','bgm:b',9,9,0,0,'captured')`, order.UserID)
			}
			if tc.oldSchema {
				exec("DROP TABLE wallet_hold_components; DROP TABLE wallet_hold_component_rollout")
			}
			if tc.team {
				t.Cleanup(SetCLITeamInflightReadersForTest(nil, &paymentTeamInflight{}))
				exec("CREATE TABLE team_payment_orders(order_id INTEGER PRIMARY KEY,team_id INTEGER); CREATE TABLE teams(id INTEGER PRIMARY KEY,principal_user_id INTEGER)")
				exec("INSERT INTO teams VALUES(1,$1)", order.UserID)
				exec("INSERT INTO team_payment_orders VALUES($1,1)", order.ID)
			}
			review, err := svc.ReviewRefund(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.want, review.ReasonCode)
			require.Equal(t, tc.want != "", review.RequiresManualReview)
			require.Equal(t, tc.want == "", review.CanRefund)
		})
	}
}
