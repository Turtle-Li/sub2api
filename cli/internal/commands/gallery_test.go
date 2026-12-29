package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestGalleryCommands(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/cli/v1/gallery/items":
			if r.URL.Query().Get("tag") != "国风" || r.URL.Query().Get("sort") != "latest" {
				t.Error(r.URL)
			}
		case "POST /api/v1/cli/v1/gallery/publish":
			var b map[string]any
			if json.NewDecoder(r.Body).Decode(&b) != nil || b["source_type"] != "video_job" || b["source_id"] != "a" || b["prompt_public"] != false || b["accept_guidelines"] != true || len(b["tags"].([]any)) != 2 {
				t.Error(b)
			}
		case "DELETE /api/v1/cli/v1/gallery/items/gal_a":
		default:
			t.Errorf("unexpected %s", r.URL)
			return
		}
		calls.Add(1)
		fmt.Fprint(w, `{"code":0,"data":{"public_id":"gal_a"}}`)
	}))
	defer srv.Close()
	app, _, stderr := newTestAppWithServer(t, srv.URL)
	for _, args := range [][]string{{"list", "--tag", "国风", "--sort", "latest"}, {"publish", "--source", "video_job:a", "--title", "作品", "--channel", "video", "--tag", "国风", "--tag", "动漫", "--hide-prompt", "--accept-guidelines"}, {"withdraw", "gal_a"}} {
		if app.Execute(t.Context(), append([]string{"gallery", "--json"}, args...)) != 0 {
			t.Fatalf("%v: %s", args, stderr.String())
		}
	}
	for _, args := range [][]string{{"withdraw", "../x"}, {"publish", "--source", "upload:a", "--channel", "video", "--title", "x"}, {"list", "--limit", "61"}} {
		if app.Execute(t.Context(), append([]string{"gallery"}, args...)) == 0 {
			t.Fatal(args)
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}
