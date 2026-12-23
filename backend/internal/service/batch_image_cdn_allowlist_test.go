//go:build unit

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestIsBrowserDirectImageURLAllowed(t *testing.T) {
	cfg := &config.Config{BatchImage: config.BatchImageConfig{DeliveryCOSBucket: "image-1309919944", DeliveryCOSEndpoint: "https://cos.ap-shanghai.myqcloud.com", DeliveryCDNBaseURL: "https://img.totools.cn"}}
	isBrowserDirectImageURLAllowed := configuredBrowserDirectHosts(cfg).allows
	require.True(t, isBrowserDirectImageURLAllowed("https://image-1309919944.cos.ap-shanghai.myqcloud.com/sub2-batch-image/prod/upscaled/a/b/00.png?X-Amz-Signature=abc"))
	require.True(t, isBrowserDirectImageURLAllowed("https://img.totools.cn/sub2-batch-image/prod/upscaled/a/b/00.png?sign=1796500120-abcd-0-deadbeef"))

	for _, rejected := range []string{
		"",
		"http://img.totools.cn/sub2-batch-image/prod/a.png?sign=1",
		"https://img.totools.cn/sub2-batch-image/prod/a.png",
		"https://img.totools.cn:8443/sub2-batch-image/prod/a.png?sign=1",
		"https://img.lumiai.totools.cn/sub2-batch-image/prod/a.png?sign=1",
		"https://img.totools.cn/sub2-batch-image/prod/a.png?sign=1#frag",
		"https://user:pass@img.totools.cn/sub2-batch-image/prod/a.png?sign=1",
	} {
		require.False(t, isBrowserDirectImageURLAllowed(rejected), "expected rejection for %q", rejected)
	}
}

func TestBrowserDirectHostsFollowConfiguration(t *testing.T) {
	cfg := &config.Config{BatchImage: config.BatchImageConfig{DeliveryCOSBucket: "private-123", DeliveryCDNBaseURL: "https://media.example.com/"}}
	for _, endpoint := range []string{"https://cos.ap-beijing.myqcloud.com", "https://private-123.cos.ap-beijing.myqcloud.com/"} {
		cfg.BatchImage.DeliveryCOSEndpoint = endpoint
		hosts := configuredBrowserDirectHosts(cfg)
		require.True(t, hosts.allows("https://private-123.cos.ap-beijing.myqcloud.com/a?s=1"))
		require.True(t, hosts.allows("https://media.example.com/a?s=1"))
		require.False(t, hosts.allows("https://media.example.com.evil.org/a?s=1"))
		require.False(t, hosts.allows("https://img.totools.cn/a?s=1"))
	}
	for _, bad := range []string{"", "http://s3.example.com", "https://user@cos.example.com", "https://cos.example.com:443", "https://cos.example.com/path", "https://cos.example.com?", "https://127.0.0.1", "https://cos.internal", "https://private.ts.net"} {
		cfg.BatchImage.DeliveryCOSEndpoint = bad
		require.Empty(t, configuredBrowserDirectHosts(cfg), bad)
	}
}
