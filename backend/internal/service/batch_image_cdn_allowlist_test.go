//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsBrowserDirectImageURLAllowed(t *testing.T) {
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
