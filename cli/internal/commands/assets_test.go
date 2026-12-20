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

func TestAssetsCommandsAndAssetURIPassthrough(t *testing.T) {
	var (
		gotListQuery     string
		gotGetPath       string
		gotResolvePath   string
		gotResolveBody   map[string]any
		gotImageQuote    map[string]any
		gotVideoQuote    map[string]any
		gotEphemeralQ    string
		gotPromoteBodies []map[string]any
		gotCreateBody    map[string]any
		gotUploadSlot    string
		gotUploadFile    string
		gotDeletedPath   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/assets":
			gotListQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"asset_id":"da_dh_1","asset_type":"digital_human_plate","access_scope":"team","name":"官方数字人底片","default_uri":"asset://da_dh_1#plate_video"}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/assets/ephemeral":
			gotEphemeralQ = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"code":0,"data":{"retention_days":14,"items":[{"kind":"image","source_kind":"batch_image","source_id":"batch_img_1","source_item_id":"img_001","can_promote":true}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/assets/ephemeral/promote":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			gotPromoteBodies = append(gotPromoteBodies, b)
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"da_ct_1","asset_type":"character_turnaround","items":[{"slot":"front"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/assets":
			_ = json.NewDecoder(r.Body).Decode(&gotCreateBody)
			_, _ = w.Write([]byte(`{"code":0,"data":{"asset_id":"da_rm_9","asset_type":"reference_media"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/assets/da_rm_9/items":
			_ = r.ParseMultipartForm(4 << 20)
			gotUploadSlot = r.FormValue("slot")
			if _, hdr, err := r.FormFile("file"); err == nil && hdr != nil {
				gotUploadFile = hdr.Filename
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":99,"slot":"reference_image"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/assets/da_rm_9":
			_, _ = w.Write([]byte(`{"code":0,"data":{"asset_id":"da_rm_9","default_uri":"asset://da_rm_9#reference_image"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/cli/v1/assets/da_rm_9":
			gotDeletedPath = r.URL.Path
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/assets/da_dh_1":
			gotGetPath = r.URL.Path
			_, _ = w.Write([]byte(`{"code":0,"data":{"asset_id":"da_dh_1","asset_type":"digital_human_plate","default_uri":"asset://da_dh_1#plate_video"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/assets/da_dh_1/resolve":
			gotResolvePath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&gotResolveBody)
			_, _ = w.Write([]byte(`{"code":0,"data":{"asset_id":"da_dh_1","items":[{"slot":"plate_video","signed_url":"https://cos.example.test/da_dh_1.mp4"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/image/jobs/quote":
			_ = json.NewDecoder(r.Body).Decode(&gotImageQuote)
			_, _ = w.Write([]byte(`{"code":0,"data":{"estimated_cost":0.2,"currency":"CNY"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs/quote":
			_ = json.NewDecoder(r.Body).Decode(&gotVideoQuote)
			_, _ = w.Write([]byte(`{"code":0,"data":{"pricing_revision":"rev-asset","dry_run":true}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_assets_test",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"account:read", "media:image:create", "media:video:create"},
	}); err != nil {
		t.Fatalf("save credentials: %v", err)
	}

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		app := &App{
			Auth:   auth.NewAuthenticator(store),
			Stdout: &out,
			Stderr: &errBuf,
		}
		code := app.Execute(context.Background(), args)
		return code, out.String(), errBuf.String()
	}

	// 1. Help outputs exit 0 cleanly
	for _, helpArgs := range [][]string{{"assets", "--help"}, {"assets", "list", "--help"}, {"assets", "get", "--help"}, {"assets", "resolve", "--help"}} {
		c, o, e := run(helpArgs...)
		if c != 0 || strings.TrimSpace(o) == "" || e != "" {
			t.Fatalf("help %v failed: code=%d out=%q err=%q", helpArgs, c, o, e)
		}
	}

	// 2. Invalid --scope rejected locally
	if c, _, _ := run("assets", "list", "--scope", "public", "--json"); c == 0 {
		t.Fatalf("expected invalid --scope to fail")
	}

	// 3. List, get, resolve
	c, out, errOut := run("assets", "list", "--type", "digital_human_plate", "--scope", "team", "--json")
	if c != 0 || errOut != "" || !strings.Contains(out, "asset://da_dh_1#plate_video") {
		t.Fatalf("assets list failed: code=%d out=%s err=%s", c, out, errOut)
	}
	if !strings.Contains(gotListQuery, "type=digital_human_plate") || !strings.Contains(gotListQuery, "scope=team") {
		t.Fatalf("unexpected list query: %q", gotListQuery)
	}

	c, out, errOut = run("assets", "get", "da_dh_1", "--json")
	if c != 0 || errOut != "" || gotGetPath != "/api/v1/cli/v1/assets/da_dh_1" {
		t.Fatalf("assets get failed: code=%d path=%q out=%s err=%s", c, gotGetPath, out, errOut)
	}

	c, out, errOut = run("assets", "resolve", "da_dh_1", "--slot", "plate_video", "--ttl", "300", "--json")
	if c != 0 || errOut != "" || gotResolvePath != "/api/v1/cli/v1/assets/da_dh_1/resolve" {
		t.Fatalf("assets resolve failed: code=%d path=%q out=%s err=%s", c, gotResolvePath, out, errOut)
	}
	if gotResolveBody["slot"] != "plate_video" {
		t.Fatalf("expected slot=plate_video in resolve body, got %#v", gotResolveBody)
	}

	// 4. Image quote passes asset:// reference through without local base64 validation error
	c, out, errOut = run("image", "quote", "--model", "gpt-image-2.6-flare", "--prompt", "hero shot", "--ref", "asset://da_ct_1#front", "--json")
	if c != 0 || errOut != "" {
		t.Fatalf("image quote with asset:// failed: code=%d out=%s err=%s", c, out, errOut)
	}
	items, _ := gotImageQuote["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("unexpected image quote body: %#v", gotImageQuote)
	}
	refs, _ := items[0].(map[string]any)["reference_images"].([]any)
	if len(refs) != 1 || refs[0].(map[string]any)["data"] != "asset://da_ct_1#front" {
		t.Fatalf("expected asset://da_ct_1#front in image quote body, got %#v", refs)
	}

	// 5. Video quote passes asset:// reference video through in typed media array
	c, out, errOut = run("video", "quote", "--model", "seedance-2.5", "--prompt", "digital human speaking", "--seconds", "5", "--ref-video", "asset://da_dh_1#plate_video", "--json")
	if c != 0 || errOut != "" {
		t.Fatalf("video quote with asset:// failed: code=%d out=%s err=%s", c, out, errOut)
	}
	media, _ := gotVideoQuote["media"].([]any)
	if len(media) != 1 || media[0].(map[string]any)["url"] != "asset://da_dh_1#plate_video" {
		t.Fatalf("expected asset://da_dh_1#plate_video in video quote media, got %#v", gotVideoQuote)
	}

	// 6. Ephemeral listing, promote from image (new + append slot), create+upload, and delete
	c, out, errOut = run("assets", "ephemeral", "--kind", "image", "--json")
	if c != 0 || errOut != "" || !strings.Contains(gotEphemeralQ, "kind=image") {
		t.Fatalf("assets ephemeral failed: code=%d q=%q out=%s err=%s", c, gotEphemeralQ, out, errOut)
	}

	c, out, errOut = run("assets", "promote", "--from-image", "batch_img_1", "--item", "img_001", "--type", "character_turnaround", "--slot", "front", "--name", "小夏三视图", "--json")
	if c != 0 || errOut != "" {
		t.Fatalf("assets promote new failed: code=%d out=%s err=%s", c, out, errOut)
	}
	c, out, errOut = run("assets", "promote", "--from-image", "batch_img_2", "--item", "img_002", "--asset", "da_ct_1", "--slot", "side", "--json")
	if c != 0 || errOut != "" {
		t.Fatalf("assets promote append failed: code=%d out=%s err=%s", c, out, errOut)
	}
	if len(gotPromoteBodies) != 2 || gotPromoteBodies[0]["source_kind"] != "batch_image" || gotPromoteBodies[1]["target_asset_id"] != "da_ct_1" || gotPromoteBodies[1]["slot"] != "side" {
		t.Fatalf("unexpected promote bodies: %#v", gotPromoteBodies)
	}

	sampleImg := filepath.Join(t.TempDir(), "product.png")
	if err := os.WriteFile(sampleImg, []byte("\x89PNG\r\n\x1a\nfake"), 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}
	c, out, errOut = run("assets", "create", "--type", "reference_media", "--name", "商品参考图", "--file", sampleImg, "--json")
	if c != 0 || errOut != "" || gotCreateBody["asset_type"] != "reference_media" || gotUploadSlot != "reference_image" || gotUploadFile != "product.png" {
		t.Fatalf("assets create+upload failed: code=%d create=%#v slot=%q file=%q out=%s err=%s", c, gotCreateBody, gotUploadSlot, gotUploadFile, out, errOut)
	}

	c, out, errOut = run("assets", "delete", "da_rm_9", "--json")
	if c != 0 || errOut != "" || gotDeletedPath != "/api/v1/cli/v1/assets/da_rm_9" {
		t.Fatalf("assets delete failed: code=%d path=%q out=%s err=%s", c, gotDeletedPath, out, errOut)
	}
}
