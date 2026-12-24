package commands

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func TestImageDownloadFallsBackToResultFilesArchiveDecodeOn409(t *testing.T) {
	wantPNG := []byte("\x89PNG\r\n\x1a\nFAKE-GEMINI-IMAGE-BYTES")
	thoughtPNG := []byte("\x89PNG\r\n\x1a\nTHOUGHT-DRAFT")

	var cdnGotAuth string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnGotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/x-ndjson")
		row := map[string]any{
			"key": "img_001",
			"response": map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"parts": []map[string]any{
								{
									"thought": true,
									"inlineData": map[string]any{
										"mimeType": "image/png",
										"data":     base64.StdEncoding.EncodeToString(thoughtPNG),
									},
								},
								{
									"inlineData": map[string]any{
										"mimeType": "image/png; charset=binary",
										"data":     base64.StdEncoding.EncodeToString(wantPNG),
									},
								},
							},
						},
					},
				},
			},
		}
		line, _ := json.Marshal(row)
		_, _ = w.Write(append(line, '\n'))
	}))
	defer cdn.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s2cli_at_ok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/cli/v1/image/jobs/imgbatch_gem/items/img_001/content":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":409,"reason":"BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED","message":"this result archive must be decoded by the client"}`))
		case "/api/v1/cli/v1/image/jobs/imgbatch_gem/result-files":
			w.Header().Set("Content-Type", "application/json")
			resp, _ := json.Marshal(map[string]any{
				"code": 0,
				"data": map[string]any{
					"object":   "list",
					"batch_id": "imgbatch_gem",
					"data": []map[string]any{
						{"index": 0, "url": cdn.URL + "/0000.jsonl?sign=ok"},
					},
				},
			})
			_, _ = w.Write(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         api.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_ok",
		RefreshToken:    "s2cli_rt_ok",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"media:image:read"},
	})

	var out, errBuf bytes.Buffer
	app := &App{
		Auth:   auth.NewAuthenticator(store),
		Stdout: &out,
		Stderr: &errBuf,
	}
	dest := filepath.Join(t.TempDir(), "gemini.png")
	code := app.Execute(context.Background(), []string{"image", "download", "imgbatch_gem", "--item", "img_001", "--out", dest, "--json"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if cdnGotAuth != "" {
		t.Fatalf("CDN request unexpectedly received Authorization header %q", cdnGotAuth)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, wantPNG) {
		t.Fatalf("unexpected decoded bytes: got=%q want=%q err=%v", string(got), string(wantPNG), err)
	}
}
