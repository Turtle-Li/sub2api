package commands

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageLane(t *testing.T) {
	received := make(chan map[string]any, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]any
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		received <- q
		_, _ = w.Write([]byte(`{"id":"test"}`))
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "batch.json")
	if err := os.WriteFile(file, []byte(`{"model":"gpt-image-2.5-flare","items":[{"prompt":"lamp"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sub, lane, want string
		file            bool
	}{{"quote", " EConomy ", "economy", false}, {"generate", "REALTIME", "realtime", false}, {"generate", "economy", "economy", true}, {"quote", "", "", false}, {"generate", "bad", "error", false}} {
		app, stdout, stderr := newTestAppWithServer(t, server.URL)
		args := []string{"image", tc.sub, "--json"}
		if tc.file {
			args = append(args, "--file", file)
		} else {
			args = append(args, "--model", "gpt-image-2.5-flare", "--prompt", "lamp")
		}
		if tc.lane != "" {
			args = append(args, "--lane", tc.lane)
		}
		code := app.Execute(context.Background(), args)
		if tc.want == "error" {
			if code == 0 || !strings.Contains(stdout.String()+stderr.String(), "--lane") || len(received) != 0 {
				t.Fatal(stderr.String())
			}
			continue
		}
		if code != 0 || len(received) != 1 {
			t.Fatal(stderr.String())
		}
		q := <-received
		if tc.want == "" && q["lane"] != nil || tc.want != "" && q["lane"] != tc.want {
			t.Fatal(q)
		}
	}
}
