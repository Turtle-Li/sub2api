package commands

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImageNativeOptions(t *testing.T) {
	requests := make(chan map[string]any, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		body["path"] = r.URL.Path
		requests <- body
		_, _ = w.Write([]byte(`{"id":"test"}`))
	}))
	defer server.Close()
	run := func(sub string, args ...string) map[string]any {
		t.Helper()
		app, _, stderr := newTestAppWithServer(t, server.URL)
		base := []string{"image", sub, "--model", "gpt-image-2.6-flare", "--prompt", "lamp", "--json"}
		if code := app.Execute(context.Background(), append(base, args...)); code != 0 {
			t.Fatalf("%d: %s", code, stderr)
		}
		select {
		case body := <-requests:
			path := "/api/v1/cli/v1/image/jobs"
			if sub == "quote" {
				path += "/quote"
			}
			if body["path"] != path {
				t.Fatalf("unexpected path %v", body)
			}
			return body
		default:
			t.Fatal("missing request")
			return nil
		}
	}
	for _, sub := range []string{"quote", "generate"} {
		body := run(sub, "--format", "GIF", "--aspect-ratio", "21:9", "--quality", "max", "--complexity", "low", "--background", "opaque", "--frame-count", "16", "--frame-duration-ms", "20")
		for key, want := range map[string]any{"response_mime_type": "image/gif", "aspect_ratio": "21:9", "quality": "max", "complexity": "low", "background": "opaque", "frame_count": float64(16), "frame_duration_ms": float64(20)} {
			if body[key] != want {
				t.Fatalf("%s: %s = %v, want %v", sub, key, body[key], want)
			}
		}
	}
	for format, mime := range map[string]string{"png": "image/png", "jpeg": "image/jpeg", "jpg": "image/jpeg", "webp": "image/webp", "gif": "image/gif", "svg": "image/svg+xml"} {
		body := run("quote", "--format", format)
		if body["response_mime_type"] != mime || body["frame_count"] != nil || body["frame_duration_ms"] != nil || body["complexity"] != nil {
			t.Fatal(body)
		}
		ext := "." + format
		if format == "jpeg" {
			ext = ".jpg"
		}
		if imageExtensionFromMeta("", mime) != ext || imageExtensionFromMeta(format, "") != ext {
			t.Fatal(format)
		}
	}
	if body := run("quote", "--frame-count", "0"); body["frame_count"] != float64(0) || body["response_mime_type"] != nil {
		t.Fatal(body)
	}
	app, _, stderr := newTestAppWithServer(t, server.URL)
	if app.Execute(context.Background(), []string{"image", "generate", "--model", "gpt-image-2.6-flare", "--prompt", "lamp", "--format", "html"}) == 0 || !strings.Contains(stderr.String(), "--format") || len(requests) != 0 {
		t.Fatal(stderr.String())
	}
}
