package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestCLIBillingErrorFormattingAndVideoAutoQuoteInsufficient(t *testing.T) {
	var videoSubmitCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cli/v1/video/models":
			fmt.Fprint(w, `{"code":0,"data":{"items":[]}}`)
		case "/api/v1/cli/v1/video/jobs/quote":
			if strings.Contains(r.URL.RawQuery, "") {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["prompt"] == "quote-402" {
					w.WriteHeader(http.StatusPaymentRequired)
					fmt.Fprint(w, `{"reason":"TEAM_BALANCE_INSUFFICIENT","error":{"message":"团队「演示」当前可用余额不足，请联系团队管理员充值。"}}`)
					return
				}
				if body["prompt"] == "quote-soft-insufficient" {
					fmt.Fprint(w, `{"code":0,"data":{"model":"minimax-h3","estimated_max_cost":4.8,"currency":"CNY","pricing_revision":"q-rev-1","billing":{"payer":"team","team_id":12,"team_name":"演示","sufficient":false,"insufficient_code":"TEAM_BALANCE_INSUFFICIENT","message":"团队「演示」当前可用余额不足，请联系团队管理员为团队充值。"}}}`)
					return
				}
			}
			fmt.Fprint(w, `{"code":0,"data":{"model":"minimax-h3","estimated_max_cost":4.8,"currency":"CNY","pricing_revision":"q-rev-1","billing":{"payer":"team","sufficient":true,"message":"团队额度充足"}}}`)
		case "/api/v1/cli/v1/video/jobs":
			videoSubmitCalls.Add(1)
			fmt.Fprint(w, `{"code":0,"data":{"id":"vid-1","status":"queued"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.Save("default", auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "tok",
		AccessExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := App{
			Auth:   auth.NewAuthenticator(store),
			Stdout: &out,
			Stderr: &errBuf,
		}
		code := app.Execute(t.Context(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. Video generate stops cleanly when auto-quote returns billing.sufficient=false (zero /video/jobs submit).
	code, out, _ := run("video", "generate", "--model", "minimax-h3", "--prompt", "quote-soft-insufficient", "--json")
	if code == 0 {
		t.Fatalf("expected non-zero exit for insufficient team balance, got out=%s", out)
	}
	if videoSubmitCalls.Load() != 0 {
		t.Fatalf("expected zero submit calls when auto-quote reports sufficient=false, got %d", videoSubmitCalls.Load())
	}
	var env struct {
		OK    bool `json:"ok"`
		Error struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			StatusCode int    `json:"status_code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("invalid json error output: %v\n%s", err, out)
	}
	if env.OK || env.Error.Code != "TEAM_BALANCE_INSUFFICIENT" || env.Error.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("unexpected error envelope: %+v", env)
	}
	if strings.Contains(env.Error.Message, "HTTP 402") || strings.Contains(env.Error.Message, "fetch video quote") {
		t.Fatalf("expected clean user-friendly error message, got %q", env.Error.Message)
	}
	if !strings.Contains(env.Error.Message, "请联系团队管理员") {
		t.Fatalf("expected friendly Chinese guidance, got %q", env.Error.Message)
	}

	// 2. When auto-quote returns 402 with reason + nested error.message, parseAPIError preserves nested message cleanly.
	code, _, stderr := run("video", "generate", "--model", "minimax-h3", "--prompt", "quote-402")
	if code == 0 {
		t.Fatal("expected non-zero exit for 402 auto-quote")
	}
	if !strings.Contains(stderr, "Error [TEAM_BALANCE_INSUFFICIENT]: 团队「演示」当前可用余额不足") {
		t.Fatalf("expected friendly stderr output without raw HTTP prefix, got %q", stderr)
	}

	// 3. Dry-run + --out rejected consistently for bgm and director.
	if code, _, _ := run("bgm", "generate", "--preset-tag", "tech", "--dry-run", "--out", "a.mp3", "--json"); code == 0 {
		t.Fatal("expected bgm --dry-run --out to fail")
	}
	if code, _, _ := run("director", "storyboard", "--prompt", "hello", "--dry-run", "--out", "a.json", "--json"); code == 0 {
		t.Fatal("expected director --dry-run --out to fail")
	}
}
