package service

import (
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
)

func TestTeamRechargePublicTierKeepsGiftAndStripsPersonalEntitlements(t *testing.T) {
	threshold := 500.0
	options := []RechargeOption{
		{Amount: 10, Enabled: true, BalanceBonus: 2, Concurrency: 50, PurchaseRules: &PurchaseRules{MinTotalRecharge: &threshold}},
		{Amount: 20, Enabled: true, PurchaseRules: &PurchaseRules{VisibleUserIDs: []int64{42}}},
		{Amount: 30, Enabled: false},
	}
	cfg := &PaymentConfig{RechargeOptions: options}
	require.NoError(t, validateTeamRechargeOption(cfg, 10))
	require.ErrorIs(t, validateTeamRechargeOption(cfg, 20), ErrPurchaseNotAllowed)
	require.Error(t, validateTeamRechargeOption(cfg, 30))
	require.Error(t, validateTeamRechargeOption(cfg, 40))
	require.NoError(t, validateTeamRechargeOption(&PaymentConfig{}, 10), "custom amount mode with no enabled preset tiers should align with personal recharge")
	require.ErrorIs(t, validateTeamRechargeOption(&PaymentConfig{RechargeOptionsInvalid: true}, 10), ErrPurchaseRulesUnavailable)
	snapshot := buildPaymentBalanceProductSnapshot(10, 12, 10, options)
	entitlements, ok := snapshot["entitlements"].(map[string]any)
	require.True(t, ok)
	entitlements["reset_card_count"] = 3
	stripTeamRechargePersonalEntitlements(snapshot)
	ent := paymentOrderEntitlements(&dbent.PaymentOrder{ProductSnapshot: snapshot})
	require.Equal(t, 2.0, ent.BalanceBonus)
	require.Zero(t, ent.Concurrency)
	require.Zero(t, ent.ResetCardCount)
	require.Equal(t, 2.0, snapshot["gift_credit_amount"])
	_, err := (&PaymentService{}).CreateTeamRechargeOrder(t.Context(), 1, 2, CreateOrderRequest{CouponCode: "personal"})
	require.Error(t, err, "coupon must be rejected before store/provider access")
}
