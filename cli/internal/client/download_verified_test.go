package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func newTestClientForServer(t *testing.T, baseURL string) *Client {
	t.Helper()
	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         baseURL,
		ClientID:        auth.DefaultClient,
		Resource:        auth.CLIResourceURN,
		AccessToken:     "ttapi_at_secret_token",
		RefreshToken:    "ttapi_rt_secret_token",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"video:read"},
	}); err != nil {
		t.Fatalf("save creds: %v", err)
	}
	return New(auth.NewAuthenticator(store), auth.DefaultProfile)
}

func sha256HexBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestDownloadAuthenticatedVerified_302FirstHopDigestAndNoCredentialLeak(t *testing.T) {
	payload := []byte("real-mp4-binary-payload-bytes")
	wantSHA := sha256HexBytes(payload)
	var sawAuthOnExternal bool
	var sawInternalHeaderOnExternal bool

	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			sawAuthOnExternal = true
		}
		if r.Header.Get("X-TTAPI-Content-Sha256") != "" {
			sawInternalHeaderOnExternal = true
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(payload)
	}))
	defer extSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/cli/v1/video/jobs/v1/content" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-TTAPI-Content-Sha256", wantSHA)
		http.Redirect(w, r, extSrv.URL+"/bucket/v1.mp4?q-signature=super-secret-sig", http.StatusFound)
	}))
	defer apiSrv.Close()

	c := newTestClientForServer(t, apiSrv.URL)
	outPath := filepath.Join(t.TempDir(), "video.mp4")
	res, err := c.DownloadAuthenticatedVerified(context.Background(), "/video/jobs/v1/content", nil, outPath)
	if err != nil {
		t.Fatalf("DownloadAuthenticatedVerified failed: %v", err)
	}
	if sawAuthOnExternal || sawInternalHeaderOnExternal {
		t.Fatalf("leaked auth (%v) or internal header (%v) to signed external host", sawAuthOnExternal, sawInternalHeaderOnExternal)
	}
	if !res.Verified || res.ContentSHA256 != wantSHA || res.Bytes != int64(len(payload)) {
		t.Fatalf("unexpected download result: %+v", res)
	}
	got, err := os.ReadFile(outPath)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("output mismatch: err=%v got=%q", err, string(got))
	}
}

func TestDownloadAuthenticatedVerified_302MismatchProtectsExistingTargetFile(t *testing.T) {
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("corrupted-bytes-from-cdn"))
	}))
	defer extSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-TTAPI-Content-Sha256", strings.Repeat("d", 64))
		http.Redirect(w, rStubReq(), extSrv.URL+"/bucket/v1.mp4?token=secret-query-token", http.StatusFound)
	}))
	defer apiSrv.Close()

	outPath := filepath.Join(t.TempDir(), "existing.mp4")
	if err := os.WriteFile(outPath, []byte("precious-existing-content"), 0o644); err != nil {
		t.Fatalf("seed existing file: %v", err)
	}

	c := newTestClientForServer(t, apiSrv.URL)
	_, err := c.DownloadAuthenticatedVerified(context.Background(), "/video/jobs/v1/content", nil, outPath)
	if err == nil {
		t.Fatal("expected CONTENT_HASH_MISMATCH error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "CONTENT_HASH_MISMATCH" {
		t.Fatalf("expected CONTENT_HASH_MISMATCH APIError, got %T %v", err, err)
	}
	if strings.Contains(err.Error(), "secret-query-token") {
		t.Fatalf("signed query string leaked into error: %s", err.Error())
	}
	// Pre-existing file MUST remain intact!
	preserved, readErr := os.ReadFile(outPath)
	if readErr != nil || string(preserved) != "precious-existing-content" {
		t.Fatalf("existing file was overwritten or removed: err=%v content=%q", readErr, string(preserved))
	}
}

func rStubReq() *http.Request {
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	return req
}

func TestDownloadAuthenticatedVerified_Rejects206AndRedactsSignedURLErrors(t *testing.T) {
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/partial":
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("partial"))
		default:
			// Simulate object storage echoing partial / XML-escaped signed query tokens.
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>bad q-signature=secret-part-1&amp;q-key-time=99999</Message></Error>`))
		}
	}))
	defer extSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cli/v1/video/jobs/partial/content":
			w.Header().Set("X-TTAPI-Content-Sha256", strings.Repeat("e", 64))
			http.Redirect(w, r, extSrv.URL+"/partial?sig=secret-partial", http.StatusFound)
		case "/api/v1/cli/v1/video/jobs/badloc/content":
			w.Header().Set("Location", "://bad-location?q-signature=leak-in-bad-loc")
			w.WriteHeader(http.StatusFound)
		case "/api/v1/cli/v1/video/jobs/badsha/content":
			w.Header().Set("X-TTAPI-Content-Sha256", "not-a-valid-sha")
			http.Redirect(w, r, extSrv.URL+"/denied?q-signature=should-not-hit", http.StatusFound)
		case "/api/v1/cli/v1/video/jobs/moved301/content":
			w.Header().Set("Location", "https://cos.example/v.mp4?q-signature=secret-301-sig")
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusMovedPermanently)
			_, _ = w.Write([]byte(`<html><a href="https://cos.example/v.mp4?q-signature=secret-301-sig">Moved</a></html>`))
		case "/api/v1/cli/v1/video/jobs/perm308/content":
			w.Header().Set("Location", "https://cos.example/v.mp4?q-signature=secret-308-sig")
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusPermanentRedirect)
			_, _ = w.Write([]byte(`<html><a href="https://cos.example/v.mp4?q-signature=secret-308-sig">Redirect</a></html>`))
		case "/api/v1/cli/v1/image/jobs/json301/result-files":
			w.Header().Set("Location", "https://cos.example/arch.jsonl?q-signature=json-301-secret")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusMovedPermanently)
			_, _ = w.Write([]byte(`{"code":"MOVED","message":"Redirect to https://cos.example/arch.jsonl?q-signature=json-301-secret"}`))
		case "/api/v1/cli/v1/image/jobs/json308/result-files":
			w.Header().Set("Location", "https://cos.example/arch.jsonl?q-signature=json-308-secret")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPermanentRedirect)
			_, _ = w.Write([]byte(`{"error":{"message":"Moved permanently to https://cos.example/arch.jsonl?q-signature=json-308-secret"}}`))
		default:
			http.Redirect(w, r, extSrv.URL+"/denied?q-key-time=99999&q-signature=secret-part-1", http.StatusFound)
		}
	}))
	defer apiSrv.Close()

	outPath := filepath.Join(t.TempDir(), "keep.mp4")
	if err := os.WriteFile(outPath, []byte("keep-me"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	c := newTestClientForServer(t, apiSrv.URL)
	_, err := c.DownloadAuthenticatedVerified(context.Background(), "/video/jobs/partial/content", nil, outPath)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "UNEXPECTED_PARTIAL_CONTENT" {
		t.Fatalf("expected UNEXPECTED_PARTIAL_CONTENT, got %v", err)
	}

	// External 403 XML error body MUST NOT be echoed into APIError.Message.
	_, err = c.DownloadAuthenticatedVerified(context.Background(), "/video/jobs/denied/content", nil, outPath)
	if err == nil {
		t.Fatal("expected external error")
	}
	if strings.Contains(err.Error(), "secret-part-1") || strings.Contains(err.Error(), "q-key-time") || strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("external error body or signed query leaked: %s", err.Error())
	}

	// Malformed Location header MUST NOT leak query params.
	_, err = c.DownloadAuthenticatedVerified(context.Background(), "/video/jobs/badloc/content", nil, outPath)
	if err == nil || strings.Contains(err.Error(), "leak-in-bad-loc") {
		t.Fatalf("malformed Location leaked or succeeded unexpectedly: %v", err)
	}

	// Malformed first-hop X-TTAPI-Content-Sha256 MUST fail fast as MALFORMED_CONTENT_HASH.
	_, err = c.DownloadAuthenticatedVerified(context.Background(), "/video/jobs/badsha/content", nil, outPath)
	if !errors.As(err, &apiErr) || apiErr.Code != "MALFORMED_CONTENT_HASH" {
		t.Fatalf("expected MALFORMED_CONTENT_HASH, got %v", err)
	}

	// Unsupported 301/308 redirects with signed HTML bodies MUST NOT leak signed URLs or tokens.
	for _, tc := range []struct {
		path   string
		secret string
	}{
		{"/video/jobs/moved301/content", "secret-301-sig"},
		{"/video/jobs/perm308/content", "secret-308-sig"},
	} {
		_, err = c.DownloadAuthenticatedVerified(context.Background(), tc.path, nil, outPath)
		if !errors.As(err, &apiErr) || apiErr.Code != "UNSUPPORTED_DOWNLOAD_REDIRECT" {
			t.Fatalf("expected UNSUPPORTED_DOWNLOAD_REDIRECT for %s, got %v", tc.path, err)
		}
		if strings.Contains(err.Error(), tc.secret) || strings.Contains(err.Error(), "cos.example") {
			t.Fatalf("301/308 redirect body leaked signed URL for %s: %s", tc.path, err.Error())
		}
	}

	// H-R3-1: JSON-formatted 301/308 redirects on DoJSON helper endpoints (e.g. /result-files)
	// MUST NOT parse or echo JSON message fields that may contain signed URLs.
	for _, tc := range []struct {
		path   string
		secret string
	}{
		{"/image/jobs/json301/result-files", "json-301-secret"},
		{"/image/jobs/json308/result-files", "json-308-secret"},
	} {
		_, _, err = c.DoJSON(context.Background(), RequestOptions{Method: http.MethodGet, Path: tc.path})
		if !errors.As(err, &apiErr) || apiErr.Code != "UNSUPPORTED_REDIRECT" {
			t.Fatalf("expected UNSUPPORTED_REDIRECT for DoJSON %s, got %v", tc.path, err)
		}
		if strings.Contains(err.Error(), tc.secret) || strings.Contains(err.Error(), "cos.example") {
			t.Fatalf("DoJSON 301/308 JSON body leaked signed URL for %s: %s", tc.path, err.Error())
		}
	}

	preserved, _ := os.ReadFile(outPath)
	if string(preserved) != "keep-me" {
		t.Fatalf("existing file was damaged: %q", string(preserved))
	}
}

func TestDoRawStrict_Rejects206AndPreservesHeadersOnTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cli/v1/audio/tts-partial":
			w.Header().Set("X-TTAPI-Operation-Id", "op_partial_206")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("partial-audio"))
		case "/api/v1/cli/v1/audio/tts-trunc":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("Content-Length", "100")
			w.Header().Set("X-TTAPI-Operation-Id", "op_trunc_200")
			w.Header().Set("X-TTAPI-Audio-Asset-Id", "asset-saved-1")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("short-10b!"))
			// Close connection abruptly before Content-Length is satisfied.
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTestClientForServer(t, srv.URL)

	// 1. 206 Partial Content MUST be rejected and still expose statusCode & operation_id header.
	_, status, hdr, err := c.DoRawStrict(context.Background(), RequestOptions{Method: http.MethodPost, Path: "/audio/tts-partial"})
	if err == nil || status != http.StatusPartialContent || hdr.Get("X-TTAPI-Operation-Id") != "op_partial_206" {
		t.Fatalf("expected 206 error with preserved op header, got status=%d op=%q err=%v", status, hdr.Get("X-TTAPI-Operation-Id"), err)
	}

	// 2. Truncated stream after HTTP 200 MUST return error AND preserve statusCode=200 + headers.
	_, status, hdr, err = c.DoRawStrict(context.Background(), RequestOptions{Method: http.MethodPost, Path: "/audio/tts-trunc"})
	if err == nil {
		t.Fatal("expected truncation error")
	}
	if status != http.StatusOK || hdr.Get("X-TTAPI-Operation-Id") != "op_trunc_200" || hdr.Get("X-TTAPI-Audio-Asset-Id") != "asset-saved-1" {
		t.Fatalf("expected preserved 200 headers on truncation, got status=%d op=%q asset=%q err=%v", status, hdr.Get("X-TTAPI-Operation-Id"), hdr.Get("X-TTAPI-Audio-Asset-Id"), err)
	}
}
