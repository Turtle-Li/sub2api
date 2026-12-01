package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIStandbyIsolatesSharedScheduler(t *testing.T) {
	cfg := &config.Config{}
	require.NotNil(t, ProvideSchedulerCache(nil, nil))
	require.NotNil(t, ProvideSchedulerCache(nil, cfg))
	cfg.Gateway.OpenAIStandby = config.OpenAIStandbyConfig{Enabled: true, AccountIDs: []int64{101, 202}}
	require.Nil(t, ProvideSchedulerCache(nil, cfg), "a node with a partial view must not publish a shared scheduler snapshot")
}
