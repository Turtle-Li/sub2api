//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestConfigurationSnapshotOmitsOnlyDeliveryHistory(t *testing.T) {
	ctx := context.Background()
	r := NewSettingRepository(testEntTx(t).Client())
	data := map[string]string{"notificationXemailYdelivery:neighbor": "keep", service.SettingKeySiteName: "Demo"}
	for i := range 1000 {
		data[fmt.Sprintf("%sv2:%d", service.NotificationEmailDeliveryKeyPrefix, i)] = "receipt"
	}
	require.NoError(t, r.SetMultiple(ctx, data))
	config, err := r.GetAll(ctx)
	require.NoError(t, err)
	require.Equal(t, "Demo", config[service.SettingKeySiteName])
	require.Equal(t, "keep", config["notificationXemailYdelivery:neighbor"])
	for k := range data {
		if k != service.SettingKeySiteName && k != "notificationXemailYdelivery:neighbor" {
			require.NotContains(t, config, k)
		}
	}
	value, err := r.GetValue(ctx, service.NotificationEmailDeliveryKeyPrefix+"v2:999")
	require.NoError(t, err)
	require.Equal(t, "receipt", value)
}
