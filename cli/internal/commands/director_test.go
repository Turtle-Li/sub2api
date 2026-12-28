package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestDirectorCommandsAndSelfDiscovery(t *testing.T) {
	const base = "/api/v1/cli/v1"
	var runCalls, quoteCalls int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + base + "/director/capabilities":
			fmt.Fprint(w, `{"code":0,"data":{"enabled":true,"default_model":"gpt-5.4","rate_multiplier":0.3,"funding_source":"permanent_balance_only","bonus_balance_allowed":false,"models":[{"id":"gpt-5.4","recommended":true}]}}`)
		case "POST " + base + "/director/quote":
			quoteCalls++
			if r.Header.Get("Idempotency-Key") != "" {
				t.Errorf("quote must not send Idempotency-Key, got %q", r.Header.Get("Idempotency-Key"))
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode quote body: %v", err)
			}
			fmt.Fprintf(w, `{"code":0,"data":{"dry_run":true,"mode":%q,"model":"gpt-5.4","funding_source":"permanent_balance_only","estimated_min_cost":0.01,"estimated_max_cost":0.05}}`, body["mode"])
		case "POST " + base + "/director/run":
			runCalls++
			if r.Header.Get("Idempotency-Key") == "" {
				t.Error("run must send Idempotency-Key")
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode run body: %v", err)
			}
			switch body["mode"] {
			case "storyboard":
				if body["apply"] != true || body["board_id"] != "board-1" {
					t.Errorf("unexpected storyboard body: %+v", body)
				}
				fmt.Fprint(w, `{"code":0,"data":{"mode":"storyboard","model":"gpt-5.4","applied":true,"board_id":"board-1","funding_source":"permanent_balance_only","storyboard_request":{"revision":1,"graph_version":4,"title":"雨夜怀表","shots":[{"title":"镜1","prompt":"推镜","continuity":"root"}]}}}`)
			case "assistant":
				fmt.Fprint(w, `{"code":0,"data":{"mode":"assistant","model":"gpt-5.4","reply":"建议在第2镜加入缓慢推进与冷暖光对比。","funding_source":"permanent_balance_only"}}`)
			default:
				t.Errorf("unexpected mode: %v", body["mode"])
				http.Error(w, "bad mode", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	store := auth.NewStore(filepath.Join(dir, "auth.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_test",
		RefreshToken:    "s2cli_rt_test",
		AccessExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Auth:       &auth.Authenticator{Store: store, HTTPClient: srv.Client()},
			HTTPClient: srv.Client(),
			Stdout:     &out,
			Stderr:     &errBuf,
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. Help discovery checks
	code, out, errOut := run("--help")
	if code != 0 || !strings.Contains(out, "ttapi director <capabilities|quote|breakdown|storyboard|optimize|assist>") {
		t.Fatalf("root --help missing director discovery: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = run("canvas", "storyboard", "--help")
	if code != 0 || !strings.Contains(out, "ttapi director storyboard") {
		t.Fatalf("canvas storyboard --help missing director tip: code=%d out=%s err=%s", code, out, errOut)
	}

	// 2. Capabilities
	code, out, errOut = run("director", "capabilities", "--json")
	if code != 0 || !strings.Contains(out, `"default_model": "gpt-5.4"`) {
		t.Fatalf("director capabilities failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 3. Quote
	code, out, errOut = run("director", "quote", "--mode", "storyboard", "--prompt", "暴雨霓虹夜巷", "--shots", "4", "--json")
	if code != 0 || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("director quote failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 4. Storyboard with --apply and --out
	sbOut := filepath.Join(dir, "storyboard.json")
	code, out, errOut = run("director", "storyboard", "--prompt", "暴雨霓虹夜巷", "--preset", "cinematic", "--shots", "4", "--board-id", "board-1", "--apply", "--out", sbOut, "--json")
	if code != 0 || !strings.Contains(out, `"applied": true`) {
		t.Fatalf("director storyboard failed: code=%d out=%s err=%s", code, out, errOut)
	}
	saved, err := os.ReadFile(sbOut)
	if err != nil || !strings.Contains(string(saved), `"graph_version": 4`) {
		t.Fatalf("storyboard --out file invalid: err=%v content=%s", err, string(saved))
	}

	// 5. Optimize with --dry-run (uses --board-id + --node without requiring --prompt)
	code, out, errOut = run("director", "optimize", "--board-id", "board-1", "--node", "node-1", "--action", "camera", "--dry-run", "--json")
	if code != 0 || !strings.Contains(out, `"mode": "optimize"`) {
		t.Fatalf("director optimize --dry-run failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 6. Assist + canvas director alias
	code, out, errOut = run("director", "assist", "--prompt", "给第2镜加转折", "--json")
	if code != 0 || !strings.Contains(out, "缓慢推进") {
		t.Fatalf("director assist failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = run("canvas", "director", "storyboard", "--prompt", "测试别名", "--dry-run", "--json")
	if code != 0 || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("canvas director storyboard alias failed: code=%d out=%s err=%s", code, out, errOut)
	}

	if quoteCalls != 3 || runCalls != 2 {
		t.Fatalf("expected quoteCalls=3 runCalls=2, got quoteCalls=%d runCalls=%d", quoteCalls, runCalls)
	}
}
