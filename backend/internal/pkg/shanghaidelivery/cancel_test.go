package shanghaidelivery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestShanghaiCancelSlot(t *testing.T) {
	var proof atomic.Value
	cos := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Error("non-HEAD request")
		}
		switch r.URL.Query().Get("status") {
		case "404":
			w.WriteHeader(http.StatusNotFound)
			return
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", "5")
		digest, _ := proof.Load().(string)
		w.Header().Set("X-Cos-Meta-Sub2-Sha256", digest)
	}))
	defer cos.Close()
	id := SlotID(testKey)
	url := cos.URL + "/" + testKey + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=fake"
	good, bad := sha([]byte("image")), sha([]byte("other"))
	for _, tc := range []struct {
		name, mode, digest string
		size               int64
		head               string
		status             int
		code               string
	}{
		{"absent", "absent", "", 0, "", 204, ""},
		{"published", "published", "", 0, "", 204, ""},
		{"pure missing CAS", "aws", "", 0, "", 412, "digest_mismatch"},
		{"pure stale CAS", "aws", bad, 5, "", 412, "digest_mismatch"},
		{"pure size mismatch", "aws", good, 4, "", 412, "digest_mismatch"},
		{"pure no proof", "aws", good, 0, "", 204, ""},
		{"mini needs proof", "mini", good, 5, "", 409, "proof_required"},
		{"cloud needs proof", "cloud", good, 5, "", 409, "proof_required"},
		{"foreign host", "mini", good, 5, "https://example.org/", 409, "proof_mismatch"},
		{"mini bad proof", "mini-bad", good, 5, url, 409, "proof_mismatch"},
		{"cloud missing object", "cloud", good, 5, url + "&status=404", 409, "proof_mismatch"},
		{"cloud HEAD unavailable", "cloud", good, 5, url + "&status=500", 503, "storage_unavailable"},
		{"mini HEAD timeout", "mini", good, 5, url + "&status=timeout", 503, "storage_unavailable"},
		{"cloud stale CAS", "cloud", bad, 5, url, 412, "digest_mismatch"},
		{"mini verified", "mini", "", 0, url, 204, ""},
		{"cloud verified", "cloud", good, 5, url, 204, ""},
		{"empty", "empty", "", 0, "", 204, ""},
		{"ticket expired", "expired", "", 0, "", 204, ""},
		{"ticket failed", "failed", "", 0, "", 204, ""},
		{"ticket in flight", "active", "", 0, "", 423, "slot_busy"},
		{"empty cloud", "claimed", "", 0, "", 204, ""},
		{"shard busy", "busy", "", 0, "", 423, "slot_busy"},
		{"bad state", "io", "", 0, "", 503, "storage_unavailable"},
		{"bad reason", "invalid", "", 0, "", 400, "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2"), COSHost: cos.Listener.Addr().String(), ObjectPrefix: "studio/prod", HTTP: cos.Client()}
			if strings.HasSuffix(tc.head, "&status=timeout") {
				s.HTTP = &http.Client{Transport: videoRoundTrip(func(*http.Request) (*http.Response, error) {
					return nil, context.DeadlineExceeded
				})}
			}
			dir := filepath.Join(s.Root, id)
			if tc.mode != "absent" {
				require.NoError(t, os.Mkdir(dir, 0700))
				for _, f := range []string{"image.writing", ".state-test"} {
					require.NoError(t, os.WriteFile(filepath.Join(dir, f), []byte("temp"), 0600))
				}
			}
			switch tc.mode {
			case "published", "aws", "mini", "mini-bad", "cloud", "io":
				require.NoError(t, os.WriteFile(filepath.Join(dir, "image"), []byte("image"), 0600))
				if tc.mode != "io" {
					require.NoError(t, writeState(dir, "slot", Slot{Published: tc.mode == "published", Image: &Image{Bytes: 5, MimeType: "image/png", SHA256: good}}))
				}
			}
			switch tc.mode {
			case "mini", "mini-bad", "active", "expired", "failed", "cloud", "claimed":
				exp := time.Now().Add(time.Hour)
				if tc.mode == "expired" {
					exp = time.Now().Add(-time.Minute)
				}
				require.NoError(t, writeState(dir, "ticket", ticket{Expires: exp, MiniFailed: tc.mode == "failed", CloudClaimed: tc.mode == "cloud" || tc.mode == "claimed"}))
			case "busy":
				lock := &s.locks[sha256.Sum256([]byte(id))[0]%byte(len(s.locks))]
				lock.Lock()
				defer lock.Unlock()
			}
			proof.Store(good)
			if tc.mode == "mini-bad" {
				proof.Store(bad)
			}
			reason := "direct_batch_aborted"
			if tc.mode == "invalid" {
				reason = "anything"
			}
			payload := jsonBytes(t, map[string]any{"reason": reason, "expected_sha256": tc.digest, "expected_bytes": tc.size, "head_url": tc.head})
			body := call(t, s.Control(), http.MethodPost, "/v1/slots/"+id+"/cancel", payload, tc.status)
			if tc.code != "" {
				var reply map[string]string
				require.NoError(t, json.Unmarshal(body, &reply))
				require.Equal(t, tc.code, reply["code"])
				require.DirExists(t, dir)
			} else {
				require.NoDirExists(t, dir)
			}
		})
	}
}

func TestShanghaiCleanupRetainsImageWithoutMetadata(t *testing.T) {
	s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2")}
	id := SlotID(testKey)
	dir := filepath.Join(s.Root, id)
	require.NoError(t, os.Mkdir(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "image"), []byte("unique"), 0600))
	require.NoError(t, writeState(dir, "slot", Slot{}))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "image.writing"), []byte("temp"), 0600))
	body := call(t, s.Control(), http.MethodPost, "/v1/slots/"+id+"/cancel",
		jsonBytes(t, CancelSlot{Reason: CancelStale}), http.StatusServiceUnavailable)
	require.JSONEq(t, `{"code":"storage_unavailable"}`, string(body))
	s.reapImageSlots(time.Now().Add(48 * time.Hour))
	require.FileExists(t, filepath.Join(dir, "image"))
	require.NoFileExists(t, filepath.Join(dir, "image.writing"))
}

func TestShanghaiReapImageSlots(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := &Server{Root: t.TempDir()}
	for _, tc := range []struct {
		name                   string
		age                    time.Duration
		ticket                 ticket
		image, published, keep bool
	}{
		{"old-published", 25 * time.Hour, ticket{}, true, true, false},
		{"fresh-published", time.Hour, ticket{}, true, true, true},
		{"no-ticket", time.Hour, ticket{}, false, false, false},
		{"no-ticket-fresh", 9 * time.Minute, ticket{}, false, false, true},
		{"no-ticket-boundary", 10 * time.Minute, ticket{}, false, false, true},
		{"empty-cloud-fresh", 29 * time.Minute, ticket{CloudClaimed: true}, false, false, true},
		{"empty-cloud-boundary", 30 * time.Minute, ticket{Expires: now.Add(-time.Hour), CloudClaimed: true}, false, false, true},
		{"empty-cloud-stale", 31 * time.Minute, ticket{CloudClaimed: true}, false, false, false},
		{"empty-mini-failed-fresh", 29 * time.Minute, ticket{Expires: now.Add(-time.Hour), MiniFailed: true}, false, false, true},
		{"empty-mini-failed-stale", 31 * time.Minute, ticket{MiniFailed: true}, false, false, false},
		{"expired", time.Hour, ticket{Expires: now.Add(-11 * time.Minute)}, false, false, false},
		{"grace", time.Hour, ticket{Expires: now.Add(-9 * time.Minute)}, false, false, true},
		{"failed", time.Hour, ticket{Expires: now.Add(time.Hour), MiniFailed: true}, false, false, false},
		{"pending-mini", 48 * time.Hour, ticket{Expires: now.Add(-time.Hour)}, true, false, true},
		{"pending-cloud", 48 * time.Hour, ticket{CloudClaimed: true}, true, false, true},
		{"pending-aws", 48 * time.Hour, ticket{}, true, false, true},
		{"active", time.Minute, ticket{Expires: now.Add(time.Hour)}, false, false, true},
		{"locked", time.Hour, ticket{}, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := sha([]byte(tc.name))
			dir := filepath.Join(s.Root, id)
			require.NoError(t, os.Mkdir(dir, 0700))
			if tc.ticket != (ticket{}) {
				require.NoError(t, writeState(dir, "ticket", tc.ticket))
			}
			if tc.image {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "image"), []byte("ok"), 0600))
				require.NoError(t, writeState(dir, "slot", Slot{Image: &Image{SHA256: strings.Repeat("a", 64)}, Published: tc.published}))
			}
			file := filepath.Join(dir, "image.writing")
			require.NoError(t, os.WriteFile(file, []byte("temp"), 0600))
			then := now.Add(-tc.age)
			require.NoError(t, os.Chtimes(file, then, then))
			require.NoError(t, os.Chtimes(dir, then, then))
			if tc.name == "locked" {
				lock := &s.locks[sha256.Sum256([]byte(id))[0]%byte(len(s.locks))]
				lock.Lock()
				defer lock.Unlock()
			}
			s.reapImageSlots(now)
			if !tc.keep {
				require.NoDirExists(t, dir)
				return
			}
			require.DirExists(t, dir)
			if tc.image {
				require.FileExists(t, filepath.Join(dir, "image"))
			}
			if tc.age > 30*time.Minute && tc.name != "locked" {
				require.NoFileExists(t, file)
			} else {
				require.FileExists(t, file)
			}
		})
	}
}
