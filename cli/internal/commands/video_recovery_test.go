package commands

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func TestVideoRecoveryNeverReposts(t *testing.T) {
	for _, status := range []int{409, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var posts, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == videoModelsPath {
					http.NotFound(w, r)
					return
				}
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"resource_id":"existing"}`))
					return
				}
				if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/video/jobs/existing") {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				if gets.Add(1) <= 5 {
					w.WriteHeader(502)
					return
				}
				_, _ = w.Write([]byte(`{"id":"existing","status":"completed"}`))
			}))
			defer server.Close()
			app, out, stderr := newTestAppWithServer(t, server.URL)
			code := app.Execute(t.Context(), []string{"video", "generate", "--model", "seedance-2.5", "--prompt", "waves", "--seconds", "5", "--quote-id", "approved", "--wait", "--poll-interval", "1ms", "--json"})
			if code != 0 || posts.Load() != 1 || gets.Load() != 6 || !strings.Contains(stderr.String(), "job_id=existing") {
				t.Fatalf("exit %d, posts %d gets %d %s %s", code, posts.Load(), gets.Load(), out, stderr)
			}
		})
	}
}

func TestVideoArchivePendingRetainsOriginalJob(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/video/jobs/original/content") {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
		}
		w.WriteHeader(409)
		_, _ = w.Write([]byte(`{"code":409,"reason":"video_not_ready","retry_policy":"poll_only"}`))
	}))
	defer srv.Close()
	app, _, stderr := newTestAppWithServer(t, srv.URL)
	start := time.Now()
	_, _, err := app.downloadVideoContentWhenReady(context.Background(), client.New(app.Auth, auth.DefaultProfile), "original", filepath.Join(t.TempDir(), "movie.mp4"), time.Millisecond, 2)
	var e *client.APIError
	if !errors.As(err, &e) || e.StatusCode != 409 || e.ResourceID != "original" || e.RetryPolicy != "poll_only" || e.Code != "VIDEO_ARCHIVE_PENDING" || !strings.Contains(e.Message, "ttapi video download original --out") || !strings.Contains(stderr.String(), "请勿重复生成") || calls.Load() != 2 || time.Since(start) < time.Second {
		t.Fatalf("invalid recovery: %+v %s", err, stderr)
	}
}

func TestVideoModelUnavailableCarriesAlternativesWithoutResubmit(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == videoModelsPath {
			http.NotFound(w, r)
			return
		}
		posts.Add(1)
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"code":503,"reason":"VIDEO_MODEL_UNAVAILABLE_UPSTREAM","retry_policy":"do_not_retry","alternatives":["seedance-2.5-flash"],"available_sizes":["480p"]}`))
	}))
	defer srv.Close()
	app, out, _ := newTestAppWithServer(t, srv.URL)
	exit := app.Execute(t.Context(), []string{"video", "generate", "--model", "seedance-2.5", "--prompt", "test", "--seconds", "5", "--quote-id", "q", "--wait", "--json"})
	if exit == 0 || posts.Load() != 1 {
		t.Fatalf("expected one rejected request; exit=%d posts=%d", exit, posts.Load())
	}
	for _, part := range []string{"VIDEO_MODEL_UNAVAILABLE_UPSTREAM", "do_not_retry", "seedance-2.5-flash", "480p"} {
		if !strings.Contains(out.String(), part) {
			t.Fatalf("missing %q in %s", part, out)
		}
	}
}

func TestVideoDeliveryDelayedStopsAndRecoversOriginal(t *testing.T) {
	var posts, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == videoModelsPath {
			http.NotFound(w, r)
			return
		}
		if r.Method == "POST" {
			posts.Add(1)
			_, _ = w.Write([]byte(`{"id":"original"}`))
			return
		}
		if gets.Add(1) > 1 {
			t.Error("unexpected repoll")
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`{"status":"running","phase":"delivery_delayed","retry_policy":"poll_only"}`))
	}))
	defer srv.Close()
	app, out, stderr := newTestAppWithServer(t, srv.URL)
	exit := app.Execute(t.Context(), []string{"video", "generate", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "test", "--quote-id", "q", "--wait", "--poll-interval", "1ms", "--json"})
	if exit == 0 || posts.Load() != 1 || gets.Load() != 1 {
		t.Fatalf("unexpected exit or requests: %d %s %s", exit, out, stderr)
	}
	for _, want := range []string{"video_delivery_delayed", "job_id", "poll_only", "ttapi video get original", "ttapi video download original --out", "切勿重新生成"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
}
