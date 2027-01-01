package admin

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAffiliateRefundSettingsDTOAndAudit(t *testing.T) {
	var req UpdateSettingsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"admin_recharge_rebate_enabled":false,"user_refund_window_days":0}`), &req))
	require.NotNil(t, req.AdminRechargeRebateEnabled)
	require.False(t, *req.AdminRechargeRebateEnabled)
	require.NotNil(t, req.UserRefundWindowDays)
	require.Zero(t, *req.UserRefundWindowDays)
	before := &service.SystemSettings{AdminRechargeRebateEnabled: true, UserRefundWindowDays: 7}
	changed := diffSettings(before, &service.SystemSettings{}, nil, nil, req)
	require.Contains(t, changed, "admin_recharge_rebate_enabled")
	require.Contains(t, changed, "user_refund_window_days")
	raw, err := json.Marshal(dto.SystemSettings{AdminRechargeRebateEnabled: true, LegacyAdminRechargeRebateEnabled: true, UserRefundWindowDays: 7})
	require.NoError(t, err)
	for _, field := range []string{`"admin_recharge_rebate_enabled":true`, `"affiliate_admin_recharge_enabled":true`, `"user_refund_window_days":7`} {
		require.Contains(t, string(raw), field)
	}
	raw, err = json.Marshal(dto.PublicSettings{UserRefundWindowDays: 0})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"user_refund_window_days":0`)
}
