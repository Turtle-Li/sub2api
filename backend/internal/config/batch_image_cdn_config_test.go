//go:build unit

package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateBatchImageDeliveryCDNConfig(t *testing.T) {
	t.Run("disabled by default", func(t *testing.T) {
		require.NoError(t, validateBatchImageDeliveryCDNConfig(BatchImageConfig{}))
	})

	t.Run("valid configuration", func(t *testing.T) {
		require.NoError(t, validateBatchImageDeliveryCDNConfig(BatchImageConfig{
			DeliveryCDNBaseURL:             "https://img.totools.cn",
			DeliveryCDNAuthKey:             "Abc123XYZ789",
			DeliveryCDNExpireOffsetSeconds: 0,
			DeliveryCOSPrefix:              "sub2-batch-image/prod/",
		}))
	})

	for _, tc := range []struct {
		name string
		cfg  BatchImageConfig
	}{
		{
			name: "missing auth key",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "https://img.totools.cn", DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "missing base url",
			cfg:  BatchImageConfig{DeliveryCDNAuthKey: "Abc123XYZ789", DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "http scheme rejected",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "http://img.totools.cn", DeliveryCDNAuthKey: "Abc123XYZ789", DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "path rejected",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "https://img.totools.cn/sub", DeliveryCDNAuthKey: "Abc123XYZ789", DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "short auth key rejected",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "https://img.totools.cn", DeliveryCDNAuthKey: "12345", DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "non alphanumeric auth key rejected",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "https://img.totools.cn", DeliveryCDNAuthKey: "abc-123_xyz", DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "negative expire offset rejected",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "https://img.totools.cn", DeliveryCDNAuthKey: "Abc123XYZ789", DeliveryCDNExpireOffsetSeconds: -1, DeliveryCOSPrefix: "sub2-batch-image/prod/"},
		},
		{
			name: "missing cos prefix rejected",
			cfg:  BatchImageConfig{DeliveryCDNBaseURL: "https://img.totools.cn", DeliveryCDNAuthKey: "Abc123XYZ789"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Error(t, validateBatchImageDeliveryCDNConfig(tc.cfg))
		})
	}
}
