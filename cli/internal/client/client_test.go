package client

import (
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

func TestDoJSONRefreshesOn401AndUnwrapsEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cli/oauth/token":
			_ = json.NewEncoder(w).Encode(auth.TokenResponse{
				AccessToken:  "s2cli_at_new",
				RefreshToken: "s2cli_rt_new",
				TokenType:    "Bearer",
				ExpiresIn:    600,
				Scope:        "account:read",
			})
		case "/api/v1/cli/v1/me":
			if r.Header.Get("Authorization") != "Bearer s2cli_at_new" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":401,"reason":"INVALID_CLI_TOKEN","message":"expired"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"message":"success","data":{"user_id":42,"username":"creator"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		Resource:        auth.CLIResourceURN,
		AccessToken:     "s2cli_at_stale",
		RefreshToken:    "s2cli_rt_old",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"account:read"},
	})

	cli := New(auth.NewAuthenticator(store), auth.DefaultProfile)
	raw, _, err := cli.DoJSON(context.Background(), RequestOptions{Path: "/me"})
	if err != nil {
		t.Fatalf("DoJSON failed: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal unwrapped payload: %v", err)
	}
	if payload["username"] != "creator" {
		t.Fatalf("unexpected payload: %s", string(raw))
	}
}

func TestDownloadAuthenticatedStripsBearerOnSignedRedirect(t *testing.T) {
	var externalSawAuth string
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalSawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("PNG-BYTES"))
	}))
	defer extSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s2cli_at_valid" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, extSrv.URL+"/signed-object?sig=abc", http.StatusFound)
	}))
	defer apiSrv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         apiSrv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_valid",
		RefreshToken:    "s2cli_rt_valid",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
	})

	cli := New(auth.NewAuthenticator(store), auth.DefaultProfile)
	outPath := filepath.Join(t.TempDir(), "out.png")
	n, ct, err := cli.DownloadAuthenticated(context.Background(), "/image/jobs/b1/items/i1/content", nil, outPath)
	if err != nil {
		t.Fatalf("DownloadAuthenticated failed: %v", err)
	}
	if n != 9 || ct != "image/png" {
		t.Fatalf("unexpected download stats: n=%d ct=%q", n, ct)
	}
	if externalSawAuth != "" {
		t.Fatalf("Bearer token leaked to external signed URL: %q", externalSawAuth)
	}
	data, err := os.ReadFile(outPath)
	if err != nil || string(data) != "PNG-BYTES" {
		t.Fatalf("unexpected file contents: %q, err=%v", string(data), err)
	}
}

func TestDownloadExternalSignedURLRejectsRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/other", http.StatusFound)
	}))
	defer srv.Close()

	cli := New(auth.NewAuthenticator(auth.NewStore(filepath.Join(t.TempDir(), "c.json"))), auth.DefaultProfile)
	_, _, err := cli.DownloadExternalSignedURL(context.Background(), srv.URL+"/obj", filepath.Join(t.TempDir(), "x.bin"))
	if err == nil || !strings.Contains(err.Error(), "redirects are forbidden") {
		t.Fatalf("expected redirect rejection error, got %v", err)
	}
}
