package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestWriteCommandsCanvasImageVideo(t *testing.T) {
	var (
		gotImageIdemp string
		gotVideoReqID string
		gotVideoQuote string
		gotVideoIdemp string
		videoPollCnt  int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/canvases":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"canvas_1","title":"Storyboard","revision":1}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/canvases/canvas_1/nodes/n1/attempts":
			_, _ = w.Write([]byte(`{"code":0,"data":{"request_id":"req-1"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/cli/v1/canvases/canvas_1":
			if r.URL.Query().Get("revision") != "1" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"code":409,"reason":"CANVAS_REVISION_CONFLICT","message":"stale"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/image/jobs/quote":
			_, _ = w.Write([]byte(`{"code":0,"data":{"model":"gpt-image-2.6-flare","expected_output_count":1,"estimated_max_cost":0.04,"currency":"USD","pricing_revision":"rev1","funding_source":"balance_or_bonus","bonus_balance_allowed":true,"dry_run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/image/jobs":
			gotImageIdemp = r.Header.Get("Idempotency-Key")
			if gotImageIdemp == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":"IDEMPOTENCY_KEY_REQUIRED","message":"missing key"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"batch_99","status":"queued","operation_id":"op_img_1","retry_policy":"poll_resource"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs/quote":
			_, _ = w.Write([]byte(`{"code":0,"data":{"model":"seedance-2.0","resolution":"720p","duration_seconds":5,"estimated_max_cost":0.5,"currency":"USD","pricing_revision":"vq_rev_42","funding_source":"permanent_balance_only","bonus_balance_allowed":false,"dry_run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs":
			gotVideoIdemp = r.Header.Get("Idempotency-Key")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotVideoReqID, _ = body["request_id"].(string)
			gotVideoQuote, _ = body["quote_id"].(string)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_77","status":"queued","operation_id":"op_vid_1","retry_policy":"poll_resource"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_77":
			videoPollCnt++
			status := "running"
			if videoPollCnt >= 2 {
				status = "completed"
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_77","status":"` + status + `"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_77/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("VIDEO-OK"))
		default:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"IDEMPOTENCY_IN_PROGRESS","message":"wait","retry_policy":"poll_only","operation_id":"op_x","resource_id":"res_x"}`))
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_ok",
		RefreshToken:    "s2cli_rt_ok",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
	})

	run := func(args ...string) (int, string) {
		var out, errBuf bytes.Buffer
		app := &App{Auth: auth.NewAuthenticator(store), Stdout: &out, Stderr: &errBuf}
		code := app.Execute(context.Background(), args)
		return code, out.String()
	}

	if code, out := run("canvas", "create", "--title", "Storyboard", "--json"); code != 0 || !strings.Contains(out, `"canvas_1"`) {
		t.Fatalf("canvas create failed: code=%d out=%s", code, out)
	}
	if code, out := run("canvas", "bind", "canvas_1", "--node", "n1", "--request-id", "req-1", "--revision", "1", "--json"); code != 0 || !strings.Contains(out, `"req-1"`) {
		t.Fatalf("canvas bind failed: code=%d out=%s", code, out)
	}
	if code, out := run("canvas", "delete", "canvas_1", "--revision", "1", "--json"); code != 0 {
		t.Fatalf("canvas delete failed: code=%d out=%s", code, out)
	}

	if code, out := run("image", "generate", "--model", "gpt-image-2.6-flare", "--prompt", "cube", "--dry-run", "--json"); code != 0 || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("image dry-run failed: code=%d out=%s", code, out)
	}
	if code, out := run("image", "generate", "--model", "gpt-image-2.6-flare", "--prompt", "cube", "--json"); code != 0 || !strings.Contains(out, `"batch_99"`) || gotImageIdemp == "" {
		t.Fatalf("image generate failed: code=%d out=%s idemp=%q", code, out, gotImageIdemp)
	}

	outVideo := filepath.Join(t.TempDir(), "clip.mp4")
	code, out := run("video", "generate", "--model", "seedance-2.0", "--prompt", "ocean waves", "--seconds", "5", "--wait", "--poll-interval", "5ms", "--out", outVideo, "--json")
	if code != 0 {
		t.Fatalf("video generate --wait --out failed: code=%d out=%s", code, out)
	}
	if gotVideoQuote != "vq_rev_42" || gotVideoReqID == "" || gotVideoIdemp == "" {
		t.Fatalf("missing auto-populated video fields: quote=%q req=%q idemp=%q", gotVideoQuote, gotVideoReqID, gotVideoIdemp)
	}
	raw, err := os.ReadFile(outVideo)
	if err != nil || string(raw) != "VIDEO-OK" {
		t.Fatalf("expected downloaded video bytes, got %q err=%v", string(raw), err)
	}

	// Verify poll_only metadata propagation on 409 IDEMPOTENCY_IN_PROGRESS.
	code, out = run("image", "cancel", "unknown", "--json")
	if code != 1 || !strings.Contains(out, `"retry_policy": "poll_only"`) || !strings.Contains(out, `"operation_id": "op_x"`) {
		t.Fatalf("expected poll_only metadata in error output, got code=%d out=%s", code, out)
	}
}
