package shanghaidelivery

import (
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type videoRoundTrip func(*http.Request) (*http.Response, error)

func (f videoRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func videoResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Header: make(http.Header)}
}

func TestShanghaiFetchBoundary(t *testing.T) {
	for _, h := range []string{"*", "*.example.org", "localhost", "::1", "127.0.0.1", ".10.0.0.1", ".cn", "example.org/", "a..org", "test.org:443", "-bad.test", "bad-.test", "https://test.org", "a.test,"} {
		_, err := ParseFetchAllowedHosts(h)
		require.Error(t, err, h)
	}
	hosts, err := ParseFetchAllowedHosts("cdn.test, .Video.Test")
	require.NoError(t, err)
	require.Equal(t, []string{"cdn.test", ".video.test"}, hosts)
	for _, ip := range []string{"127.0.0.1", "::1", "::", "10.0.0.1", "192.168.1.1", "172.16.4.4", "100.70.0.1", "169.254.169.254", "fd00::1", "fe80::1", "ff02::1", "::ffff:10.1.1.1"} {
		require.False(t, publicFetchIPs([]netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr(ip)}), ip)
	}
	require.True(t, publicFetchIPs([]netip.Addr{netip.MustParseAddr("1.1.1.1")}))
	s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2")}
	id := ObjectID("root/video-studio/file.mp4")
	endpoint := "/v1/fetch-objects/" + id
	call(t, s.Control(), "POST", endpoint, nil, 404)
	s.FetchAllowedHosts = hosts
	hits := 0
	s.FetchHTTP = &http.Client{Transport: videoRoundTrip(func(r *http.Request) (*http.Response, error) {
		hits++
		require.Empty(t, r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("Referer"))
		res := videoResponse(302, "")
		res.Request = r
		res.Header.Set("Location", "https://outside.test/path?key=secret")
		return res, nil
	})}
	h := s.Control()
	for _, raw := range []string{"http://cdn.test", "https://127.0.0.1", "https://cdn.test:444", "https://u@cdn.test", "https://notvideo.test", "https://evilcdn.test", "https://video.test"} {
		call(t, h, "POST", endpoint, jsonBytes(t, FetchRequest{raw, 30}), 502)
	}
	require.Zero(t, hits)
	payload := jsonBytes(t, FetchRequest{"https://cdn.video.test/file", 30})
	result := string(call(t, h, "POST", endpoint, payload, 502))
	require.Contains(t, result, "host_not_allowed")
	require.NotContains(t, result, "secret")
	require.Equal(t, 1, hits)
	call(t, h, "POST", endpoint, []byte(`{"source_url":"https://cdn.test","max_bytes":30,"token":"x"}`), 400)
	call(t, h, "POST", endpoint, jsonBytes(t, FetchRequest{"https://cdn.test", MaxFetchObjectBytes + 1}), 413)
	s.fetchLock(id).Lock()
	call(t, h, "POST", endpoint, payload, 409)
	s.fetchLock(id).Unlock()
	s.fetchActive = 3
	call(t, h, "POST", endpoint, payload, 503)
	s.fetchActive = 0
	for _, tc := range []struct {
		body, code string
		size       int64
	}{{"0000ftypisom", "download_incomplete", 20}, {"0000ftypheic", "not_video", 12}, {strings.Repeat("x", 36), "too_large", 36}, {"0000ftypisom" + strings.Repeat("x", 30), "too_large", -1}} {
		s.FetchHTTP.Transport = videoRoundTrip(func(*http.Request) (*http.Response, error) {
			r := videoResponse(200, tc.body)
			r.ContentLength = tc.size
			return r, nil
		})
		require.Contains(t, string(call(t, h, "POST", endpoint, payload, 502)), tc.code)
		require.NoDirExists(t, filepath.Join(s.Root, "fetch", id))
	}
}

func TestShanghaiFetchPublishReconcileAndExpire(t *testing.T) {
	const movie = "0000ftypisomhello"
	key := "root/video-studio/user/movie.mp4"
	id := ObjectID(key)
	endpoint := "/v1/fetch-objects/" + id
	s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2"), ObjectPrefix: "root", COSHost: "cos.test", FetchAllowedHosts: []string{"cdn.test"}}
	gets, puts := 0, 0
	s.FetchHTTP = &http.Client{Transport: videoRoundTrip(func(*http.Request) (*http.Response, error) { gets++; return videoResponse(200, movie), nil })}
	digest := ""
	s.HTTP = &http.Client{Transport: videoRoundTrip(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, s.COSHost, r.URL.Host)
		if r.Method == "HEAD" {
			if digest == "" {
				return videoResponse(404, ""), nil
			}
			res := videoResponse(200, movie)
			res.Header.Set("Content-Type", "video/mp4")
			res.Header.Set("X-Amz-Meta-Sub2-Sha256", digest)
			return res, nil
		}
		require.Equal(t, "PUT", r.Method)
		puts++
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, movie, string(b))
		require.NotEmpty(t, r.Header.Get("Content-MD5"))
		require.Equal(t, "true", r.Header.Get("X-Cos-Forbid-Overwrite"))
		digest = r.Header.Get("X-Cos-Meta-Sub2-Sha256")
		return nil, io.ErrUnexpectedEOF
	})}
	h := s.Control()
	body := jsonBytes(t, FetchRequest{"https://cdn.test/private?sig=secret", 100})
	var receipt FetchObjectReceipt
	for range 2 {
		require.NoError(t, json.Unmarshal(call(t, h, "POST", endpoint, body, 200), &receipt))
		require.False(t, receipt.Published)
		require.True(t, receipt.Valid())
		require.Equal(t, sha([]byte(movie)), receipt.SHA256)
	}
	require.Equal(t, 1, gets)
	require.Equal(t, int64(len(movie)), s.fetchUsageLocked())
	signed := "https://cos.test/" + key + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Signature=test&X-Amz-Expires=180"
	for _, bad := range []string{signed + "0", signed + "#f", strings.Replace(signed, "cos.test", "evil.test", 1), strings.Replace(signed, "movie", "other", 1), strings.Replace(signed, "movie", "%6dovie", 1)} {
		call(t, h, "POST", endpoint+"/publish", jsonBytes(t, Publish{signed, bad}), 400)
	}
	require.True(t, AllowedFetchObjectKey("root", "root/digital-human-staging/u89/a.mp4"))
	require.False(t, AllowedFetchObjectKey("root", "other/video-studio/a.mp4"))
	require.False(t, AllowedFetchObjectKey("root", "root/../other/a.mp4"))
	publish := jsonBytes(t, Publish{signed, signed})
	digest = "wrong"
	call(t, h, "POST", endpoint+"/publish", publish, 502)
	require.Zero(t, puts)
	digest = ""
	for range 2 {
		require.NoError(t, json.Unmarshal(call(t, h, "POST", endpoint+"/publish", publish, 200), &receipt))
		require.True(t, receipt.Published)
	}
	require.Equal(t, 1, puts)
	dir := filepath.Join(s.Root, "fetch", id)
	meta, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	require.NoError(t, err)
	require.NotContains(t, string(meta), "secret")
	s.reapFetch(time.Now().Add(FetchObjectTTL + time.Second))
	require.NoDirExists(t, dir)
	for range 2 {
		call(t, h, "DELETE", endpoint, nil, 204)
	}
}

func TestShanghaiFetchRedirectsAndRebinding(t *testing.T) {
	for _, tc := range []struct {
		location, code string
		hits           int
	}{
		{"/relative", "invalid_url", 4}, {"//user@cdn.test/b", "invalid_url", 1}, {"https://cdn.test:%xx", "invalid_url", 1}, {"https://cdn.test/private", "ssrf_blocked", 2}, {"http://cdn.test/b", "invalid_url", 1},
	} {
		t.Run(tc.location, func(t *testing.T) {
			hits := 0
			s := Server{FetchAllowedHosts: []string{"cdn.test"}, FetchHTTP: &http.Client{Transport: videoRoundTrip(func(req *http.Request) (*http.Response, error) {
				hits++
				if req.URL.Path == "/private" {
					return nil, errBlockedIP
				}
				res := videoResponse(307, "")
				res.Header.Set("Location", tc.location)
				return res, nil
			})}}
			resp, failure := s.openVideo(t.Context(), "https://cdn.test/file")
			require.Nil(t, resp)
			require.Equal(t, tc.code, failure.Code)
			require.Equal(t, tc.hits, hits)
		})
	}
}

func TestShanghaiVideoSpoolReservesImageCapacity(t *testing.T) {
	s := Server{Root: t.TempDir()}
	sparse := func(name string, size int64) {
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0700))
		require.NoError(t, os.WriteFile(name, nil, 0600))
		require.NoError(t, os.Truncate(name, size))
	}
	sparse(filepath.Join(s.Root, "fetch", ObjectID("a"), "data"), maxFetchPendingBytes)
	_, err := s.startFetch(filepath.Join(s.Root, "fetch", ObjectID("b")))
	require.Error(t, err)
	require.True(t, s.reserveObjectLocked(MaxImage))
	sparse(filepath.Join(s.Root, ObjectID("image"), "image"), maxPendingBytes-maxFetchPendingBytes)
	require.False(t, s.reserveObjectLocked(1))
}

func TestShanghaiFetchOpenPublicHostMode(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		set     bool
		enabled bool
		wantErr bool
	}{
		{"", false, false, false},
		{"true", true, true, false},
		{"1", true, true, false},
		{"FALSE", true, false, false},
		{"0", true, false, false},
		{"yes", false, false, true},
	} {
		set, enabled, err := ParseFetchEnabled(tc.raw)
		if tc.wantErr {
			require.Error(t, err, tc.raw)
			continue
		}
		require.NoError(t, err, tc.raw)
		require.Equal(t, tc.set, set, tc.raw)
		require.Equal(t, tc.enabled, enabled, tc.raw)
	}

	for _, ip := range []string{"0.0.0.1", "192.0.0.1", "192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "240.0.0.1", "64:ff9b::10.0.0.1", "100::1", "2001:db8::1"} {
		require.False(t, publicFetchIPs([]netip.Addr{netip.MustParseAddr(ip)}), ip)
	}

	s := &Server{
		Root:         t.TempDir(),
		Controller:   netip.MustParseAddr("100.64.0.2"),
		ObjectPrefix: "root",
		COSHost:      "cos.test",
		FetchEnabled: true,
	}
	id := ObjectID("root/video-studio/open-cdn.mp4")
	endpoint := "/v1/fetch-objects/" + id
	hits := 0
	const movie = "0000ftypisomopen-public-cdn"
	s.FetchHTTP = &http.Client{Transport: videoRoundTrip(func(r *http.Request) (*http.Response, error) {
		hits++
		if r.URL.Host == "dream-media.tos-cn-beijing.volces.com" {
			res := videoResponse(302, "")
			res.Header.Set("Location", "https://cdn-b.aliyuncs.com/final.mp4")
			return res, nil
		}
		require.Equal(t, "cdn-b.aliyuncs.com", r.URL.Host)
		return videoResponse(200, movie), nil
	})}
	h := s.Control()

	// Internal/reserved suffixes stay hard-blocked without dialing.
	for _, raw := range []string{
		"https://metadata.google.internal/computeMetadata",
		"https://svc.local/video.mp4",
		"https://node.ts.net/video.mp4",
		"https://app.localhost/video.mp4",
		"https://printer.home.arpa/video.mp4",
	} {
		out := string(call(t, h, "POST", endpoint, jsonBytes(t, FetchRequest{raw, 100}), 502))
		require.Contains(t, out, "ssrf_blocked")
	}
	require.Zero(t, hits)

	// Any valid public HTTPS CDN host (including cross-CDN redirect) succeeds when video container checks pass.
	var receipt FetchObjectReceipt
	raw := call(t, h, "POST", endpoint, jsonBytes(t, FetchRequest{"https://dream-media.tos-cn-beijing.volces.com/clip.mp4", 100}), 200)
	require.NoError(t, json.Unmarshal(raw, &receipt))
	require.Equal(t, "video/mp4", receipt.ContentType)
	require.Equal(t, int64(len(movie)), receipt.Bytes)
	require.Equal(t, 2, hits)
}
