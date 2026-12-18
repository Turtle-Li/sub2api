//go:build unit

package repository

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/stretchr/testify/require"
)

func TestShanghaiVideoControlAndBackoff(t *testing.T) {
	const key = "root/cc-private/results/item"
	const source = "https://cdn.test/file?query=private"
	store := testBatchImageCOSStore(t, "https://cos.test")
	store.deliveryPrefix = "root"
	store.shanghaiRelayURL = "http://100.64.0.2:18486"
	var calls []string
	var failure string
	store.shanghaiHTTP = &http.Client{Transport: newInProcessTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Method == "DELETE" {
			w.WriteHeader(204)
			return
		}
		if failure != "" {
			if failure == "missing" {
				w.WriteHeader(404)
				return
			}
			w.WriteHeader(502)
			_, _ = fmt.Fprintf(w, `{"code":%q}`, failure)
			return
		}
		published := strings.HasSuffix(r.URL.Path, "/publish")
		if published {
			var in shanghaidelivery.Publish
			require.NoError(t, json.NewDecoder(r.Body).Decode(&in))
			for _, raw := range []string{in.PutURL, in.HeadURL} {
				u, err := url.Parse(raw)
				require.NoError(t, err)
				require.Equal(t, "180", u.Query().Get("X-Amz-Expires"))
				require.NotEmpty(t, u.Query().Get("X-Amz-Signature"))
				require.True(t, strings.HasSuffix(u.Path, key))
			}
		} else {
			var in shanghaidelivery.FetchRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&in))
			require.Equal(t, source, in.SourceURL)
			require.EqualValues(t, 300000000, in.MaxBytes)
		}
		require.NoError(t, json.NewEncoder(w).Encode(shanghaidelivery.FetchObjectReceipt{Bytes: 12, ContentType: "video/mp4", SHA256: strings.Repeat("a", 64), MD5Base64: "AAAAAAAAAAAAAAAAAAAAAA==", Published: published}))
	}), nil)}
	receipt, err := store.FetchAndPutCCVideoViaShanghai(t.Context(), key, source)
	require.NoError(t, err)
	require.True(t, receipt.Published)
	require.NoError(t, store.AckShanghaiFetchObject(t.Context(), key))
	endpoint := " /v1/fetch-objects/" + shanghaidelivery.ObjectID(key)
	require.Equal(t, []string{"POST" + endpoint, "POST" + endpoint + "/publish", "DELETE" + endpoint}, calls)
	for _, code := range []string{"ssrf_blocked", "not_video", "invalid_url", "too_large", "host_not_allowed"} {
		failure = code
		_, err = store.FetchAndPutCCVideoViaShanghai(t.Context(), key, source)
		require.EqualError(t, err, code)
	}
	failure = "missing"
	_, err = store.FetchAndPutCCVideoViaShanghai(t.Context(), key, source)
	require.Error(t, err)
	require.Greater(t, store.shanghaiFetchUnsupportedUntil.Load(), time.Now().Add(4*time.Minute).Unix())
	n := len(calls)
	_, err = store.FetchAndPutCCVideoViaShanghai(t.Context(), key, source)
	require.Error(t, err)
	require.Len(t, calls, n)
	require.Zero(t, store.shanghaiUnsupportedUntil.Load())
}
