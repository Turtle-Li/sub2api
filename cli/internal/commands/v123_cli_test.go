package commands

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func makeLargePNGFixture(t *testing.T, extraBytes int) string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	// Trailing padding after IEND keeps PNG magic + image.Decode valid while growing file size.
	buf.Write(bytes.Repeat([]byte("A"), extraBytes))
	p := filepath.Join(t.TempDir(), "large.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestV123LightweightQuotePayloadsAndLocalValidation(t *testing.T) {
	largePNG := makeLargePNGFixture(t, 512<<10)
	largeMP4 := filepath.Join(t.TempDir(), "large.mp4")
	mp4Bytes := append([]byte{0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm'}, bytes.Repeat([]byte{0x55}, 512<<10)...)
	if err := os.WriteFile(largeMP4, mp4Bytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		videoQuoteLen int
		imageQuoteLen int
		gotQuoteBody  map[string]any
		gotSubmitLen  int
	)
	app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/cli/v1/video/jobs/quote":
			videoQuoteLen = len(raw)
			_ = json.Unmarshal(raw, &gotQuoteBody)
			_, _ = w.Write([]byte(`{"code":0,"data":{"pricing_revision":"q-slim-1","estimated_max_cost":1.2}}`))
		case "/api/v1/cli/v1/video/jobs":
			gotSubmitLen = len(raw)
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_slim_1","status":"queued"}}`))
		case "/api/v1/cli/v1/image/jobs/quote":
			imageQuoteLen = len(raw)
			var req map[string]any
			_ = json.Unmarshal(raw, &req)
			items := req["items"].([]any)
			refs := items[0].(map[string]any)["reference_images"].([]any)
			ref := refs[0].(map[string]any)
			if ref["mime_type"] != "image/png" || ref["data"] != minimalQuotePNGBase64 {
				t.Errorf("expected minimal PNG placeholder in image quote, got %+v", ref)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"model":"gemini-3-pro-image","estimated_max_cost":0.4,"dry_run":true}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// Video quote + generate with 512KiB PNG and 512KiB MP4: quote must stay < 2KiB,
	// while actual generate must transmit the full original payloads (> 1MiB base64).
	runVideoCLI(t, app, true, "video", "generate", "--model", "seedance-2.5", "--seconds", "5", "--size", "832x480", "--prompt", "waves", "--ref-image", largePNG, "--ref-video", largeMP4)
	if videoQuoteLen == 0 || videoQuoteLen >= 2048 {
		t.Fatalf("expected lightweight video quote body < 2048 bytes, got %d", videoQuoteLen)
	}
	if gotSubmitLen < 1<<20 {
		t.Fatalf("expected actual video submit body > 1MiB, got %d", gotSubmitLen)
	}
	refs, _ := gotQuoteBody["references"].([]any)
	if len(refs) != 2 || refs[0] != "data:image/png;base64,"+minimalQuotePNGBase64 || refs[1] != "data:video/mp4;base64,"+minimalQuoteMP4Base64 {
		t.Fatalf("expected ordered PNG and MP4 placeholders, got %v", gotQuoteBody["references"])
	}
	gotQuoteBody = nil
	runVideoCLI(t, app, true, "video", "quote", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves", "--first-frame", largePNG)
	if gotQuoteBody["first_frame"] != "data:image/png;base64,"+minimalQuotePNGBase64 || gotQuoteBody["references"] != nil {
		t.Fatal("expected only the minimal PNG placeholder for first_frame")
	}

	// Verify placeholder PNG actually decodes with image/png (matches backend image.DecodeConfig check).
	pngBytes, err := base64.StdEncoding.DecodeString(minimalQuotePNGBase64)
	if err != nil {
		t.Fatalf("decode minimal PNG: %v", err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || format != "png" || cfg.Width != 1 || cfg.Height != 1 {
		t.Fatalf("invalid minimal PNG: format=%q %dx%d err=%v", format, cfg.Width, cfg.Height, err)
	}

	// Image quote with 512KiB reference PNG must stay < 2KiB.
	runVideoCLI(t, app, true, "image", "quote", "--model", "gemini-3-pro-image", "--size", "2K", "--prompt", "studio bottle", "--ref", largePNG)
	if imageQuoteLen == 0 || imageQuoteLen >= 2048 {
		t.Fatalf("expected lightweight image quote body < 2048 bytes, got %d", imageQuoteLen)
	}

	// Invalid local reference must still fail before any HTTP request is issued.
	badFile := videoTestFile(t, "bad.png", "not-an-image")
	truncatedPNG := videoTestFile(t, "trunc.png", "\x89PNG\r\n\x1a\nfixture")
	runVideoCLI(t, app, false, "image", "quote", "--model", "gemini-3-pro-image", "--prompt", "studio", "--ref", badFile)
	runVideoCLI(t, app, false, "image", "quote", "--model", "gemini-3-pro-image", "--prompt", "studio", "--ref", truncatedPNG)
	runVideoCLI(t, app, false, "video", "quote", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves", "--first-frame", badFile)
	runVideoCLI(t, app, false, "video", "quote", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves", "--first-frame", truncatedPNG)

	// Corrupted --file inputs must fail locally before quote (never masked by placeholders).
	badVideoB64 := videoTestFile(t, "bad_video_b64.json", `{"model":"seedance-2.5","seconds":5,"prompt":"waves","first_frame":"data:image/png;base64,%%%"}`)
	badVideoTrunc := videoTestFile(t, "bad_video_trunc.json", `{"model":"seedance-2.5","seconds":5,"prompt":"waves","first_frame":"data:image/png;base64,`+base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))+`"}`)
	badVideoMismatch := videoTestFile(t, "bad_video_mime.json", `{"model":"seedance-2.5","seconds":5,"prompt":"waves","first_frame":"data:image/jpeg;base64,`+minimalQuotePNGBase64+`"}`)
	badImageTiny := videoTestFile(t, "bad_img_tiny.json", `{"model":"gemini-3-pro-image","image_size":"1K","items":[{"custom_id":"i1","prompt":"p","reference_images":[{"mime_type":"image/png","data":"YQ=="}]}]}`)
	badImageMismatch := videoTestFile(t, "bad_img_mime.json", `{"model":"gemini-3-pro-image","image_size":"1K","items":[{"custom_id":"i1","prompt":"p","reference_images":[{"mime_type":"image/jpeg","data":"`+minimalQuotePNGBase64+`"}]}]}`)
	badImageMissingMime := videoTestFile(t, "bad_img_nomime.json", `{"model":"gemini-3-pro-image","image_size":"1K","items":[{"custom_id":"i1","prompt":"p","reference_images":[{"data":"`+minimalQuotePNGBase64+`"}]}]}`)
	badImageNumMime := videoTestFile(t, "bad_img_nummime.json", `{"model":"gemini-3-pro-image","image_size":"1K","items":[{"custom_id":"i1","prompt":"p","reference_images":[{"mime_type":123,"data":"`+minimalQuotePNGBase64+`"}]}]}`)
	// Empty RIFF/WEBP container with only a VP8X header chunk and no image data chunk.
	emptyVP8X := []byte{
		'R', 'I', 'F', 'F', 22, 0, 0, 0,
		'W', 'E', 'B', 'P',
		'V', 'P', '8', 'X', 10, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	}
	emptyVP8XFile := videoTestFile(t, "empty_vp8x.webp", string(emptyVP8X))
	badImageVP8X := videoTestFile(t, "bad_img_vp8x.json", `{"model":"gemini-3-pro-image","image_size":"1K","items":[{"custom_id":"i1","prompt":"p","reference_images":[{"mime_type":"image/webp","data":"`+base64.StdEncoding.EncodeToString(emptyVP8X)+`"}]}]}`)
	for _, f := range []string{badVideoB64, badVideoTrunc, badVideoMismatch} {
		runVideoCLI(t, app, false, "video", "quote", "--file", f)
	}
	for _, f := range []string{badImageTiny, badImageMismatch, badImageMissingMime, badImageNumMime, badImageVP8X} {
		runVideoCLI(t, app, false, "image", "quote", "--file", f)
	}
	runVideoCLI(t, app, false, "image", "quote", "--model", "gemini-3-pro-image", "--prompt", "studio", "--ref", emptyVP8XFile)
	runVideoCLI(t, app, false, "video", "quote", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves", "--first-frame", emptyVP8XFile)

	// Oversized original image quote body (>24 MiB) must fail before placeholder replacement.
	oversizeImgBody := append([]byte(`{"model":"gemini-3-pro-image","items":[]}`), bytes.Repeat([]byte(" "), 24<<20)...)
	if _, err := lightweightImageQuoteBody(oversizeImgBody); err == nil {
		t.Fatal("expected oversized (>24MiB) image quote body to fail before slimming")
	}

	// Oversized original video payload (>24 MiB) must still fail quote even though slimmed size would be small.
	oversizeFrame := "data:image/png;base64," + base64.StdEncoding.EncodeToString(func() []byte {
		b, _ := os.ReadFile(largePNG)
		return append(b, bytes.Repeat([]byte("B"), (6<<20)-len(b))...)
	}())
	oversizePayload := map[string]any{
		"model":      "seedance-2.5",
		"seconds":    5,
		"prompt":     "waves",
		"references": []any{oversizeFrame, oversizeFrame, oversizeFrame, oversizeFrame},
	}
	if _, err := lightweightVideoQuotePayload(oversizePayload); err == nil {
		t.Fatal("expected oversized (>24MiB) original payload to fail before quote slimming")
	}
}

func TestV123ImageGenerateOutAndOutDirAndVideoImplicitWait(t *testing.T) {
	pngBytes, _ := base64.StdEncoding.DecodeString(minimalQuotePNGBase64)
	archiveLine := `{"key":"img_arch","response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + minimalQuotePNGBase64 + `"}}]}}]}}` + "\n"

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/image/jobs":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			prompt := req["items"].([]any)[0].(map[string]any)["prompt"].(string)
			jobID := "imgbatch_single"
			switch prompt {
			case "archive-fallback":
				jobID = "imgbatch_archive"
			case "multi-out":
				jobID = "imgbatch_multi"
			}
			_, _ = w.Write([]byte(`{"id":"` + jobID + `","status":"queued"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/cli/v1/image/jobs/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/api/v1/cli/v1/image/jobs/"), "/"):
			jobID := strings.TrimPrefix(r.URL.Path, "/api/v1/cli/v1/image/jobs/")
			_, _ = w.Write([]byte(`{"id":"` + jobID + `","status":"completed","item_count":1,"success_count":1,"fail_count":0}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_single/items":
			_, _ = w.Write([]byte(`{"data":[{"custom_id":"img_001","status":"succeeded","mime_type":"image/png","file_extension":"png"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_single/items/img_001/content":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_archive/items":
			_, _ = w.Write([]byte(`{"data":[{"custom_id":"img_arch","status":"result_available","mime_type":"image/png"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_archive/items/img_arch/content":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED","message":"download via result-files"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_archive/result-files":
			_, _ = w.Write([]byte(`{"data":[{"url":"` + srvURL + `/signed/part-0.jsonl"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/signed/part-0.jsonl":
			_, _ = w.Write([]byte(archiveLine))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_multi/items":
			_, _ = w.Write([]byte(`{"data":[{"custom_id":"a","status":"succeeded","mime_type":"image/png"},{"custom_id":"a_","status":"succeeded","mime_type":"image/png"},{"custom_id":"a_2","status":"succeeded","mime_type":"image/png"},{"custom_id":"bad_1","status":"failed"}]}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/cli/v1/image/jobs/imgbatch_multi/items/") && strings.HasSuffix(r.URL.Path, "/content"):
			w.Header().Set("Content-Type", "image/png")
			item := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/cli/v1/image/jobs/imgbatch_multi/items/"), "/content")
			_, _ = w.Write(append(append([]byte(nil), pngBytes...), []byte(item)...))
		case r.Method == http.MethodGet && r.URL.Path == videoModelsPath:
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs/quote":
			_, _ = w.Write([]byte(`{"code":0,"data":{"pricing_revision":"vq_implicit"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_implicit","status":"queued"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_implicit":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_implicit","status":"completed"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_implicit/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("MP4-IMPLICIT"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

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

	// 1. Single image --out (implicitly waits and downloads).
	singleOut := filepath.Join(t.TempDir(), "single.png")
	code, out := run("image", "generate", "--model", "gemini-2.5-flash-image", "--prompt", "single", "--poll-interval", "5ms", "--out", singleOut, "--json")
	if code != 0 || !strings.Contains(out, `"download"`) {
		t.Fatalf("single image --out failed: code=%d out=%s", code, out)
	}
	if b, err := os.ReadFile(singleOut); err != nil || !bytes.Equal(b, pngBytes) {
		t.Fatalf("unexpected downloaded bytes: len=%d err=%v", len(b), err)
	}

	// 2. Archive fallback on 409 BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED.
	archOut := filepath.Join(t.TempDir(), "archive.png")
	code, out = run("image", "generate", "--model", "gemini-2.5-flash-image", "--prompt", "archive-fallback", "--poll-interval", "5ms", "--out", archOut, "--json")
	if code != 0 || !strings.Contains(out, `"img_arch"`) {
		t.Fatalf("archive fallback --out failed: code=%d out=%s", code, out)
	}
	if b, err := os.ReadFile(archOut); err != nil || !bytes.Equal(b, pngBytes) {
		t.Fatalf("unexpected archive bytes: len=%d err=%v", len(b), err)
	}

	// 3. Multi image --out-dir downloads all succeeded items without colliding with
	// pre-existing files or generated suffix names (a, a_, a_2).
	outDir := filepath.Join(t.TempDir(), "batch_out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "a.png"), []byte("PREEXISTING"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = run("image", "generate", "--model", "gemini-2.5-flash-image", "--prompt", "multi-out", "--poll-interval", "5ms", "--out-dir", outDir, "--json")
	if code != 0 || !strings.Contains(out, `"downloads"`) {
		t.Fatalf("multi image --out-dir failed: code=%d out=%s", code, out)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil || len(entries) != 4 {
		t.Fatalf("expected 4 distinct files in out-dir (1 preexisting + 3 downloaded), got %v err=%v", entries, err)
	}
	if orig, err := os.ReadFile(filepath.Join(outDir, "a.png")); err != nil || string(orig) != "PREEXISTING" {
		t.Fatalf("preexisting file was overwritten: %q err=%v", string(orig), err)
	}

	// 4. Multi image with --out must fail and instruct user to use --out-dir.
	code, out = run("image", "generate", "--model", "gemini-2.5-flash-image", "--prompt", "multi-out", "--poll-interval", "5ms", "--out", filepath.Join(t.TempDir(), "nope.png"), "--json")
	if code == 0 || !strings.Contains(out, "--out-dir") {
		t.Fatalf("expected multi-image --out error mentioning --out-dir, got code=%d out=%s", code, out)
	}

	// 5. Mutually exclusive flags.
	if code, _ := run("image", "generate", "--model", "m", "--prompt", "p", "--out", "a.png", "--out-dir", "dir", "--json"); code == 0 {
		t.Fatal("expected error when both --out and --out-dir are set")
	}
	if code, _ := run("image", "generate", "--model", "m", "--prompt", "p", "--dry-run", "--out", "a.png", "--json"); code == 0 {
		t.Fatal("expected error when --dry-run and --out are combined")
	}

	// 6. Video generate --out implicitly enables --wait without requiring explicit --wait.
	vidOut := filepath.Join(t.TempDir(), "implicit.mp4")
	code, out = run("video", "generate", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves", "--poll-interval", "5ms", "--out", vidOut, "--json")
	if code != 0 || !strings.Contains(out, `"download"`) {
		t.Fatalf("video generate --out (implicit wait) failed: code=%d out=%s", code, out)
	}
	if b, err := os.ReadFile(vidOut); err != nil || string(b) != "MP4-IMPLICIT" {
		t.Fatalf("unexpected video bytes: %q err=%v", string(b), err)
	}

	// 7. Concurrent --out-dir downloads targeting the same empty directory (both direct
	// and archive-fallback paths) must never overwrite each other.
	concDir := filepath.Join(t.TempDir(), "concurrent_out")
	if err := os.MkdirAll(concDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errCh := make(chan string, 4)
	for i := 0; i < 4; i++ {
		prompt := "single"
		if i%2 == 1 {
			prompt = "archive-fallback"
		}
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			c, o := run("image", "generate", "--model", "gemini-2.5-flash-image", "--prompt", p, "--poll-interval", "5ms", "--out-dir", concDir, "--json")
			if c != 0 {
				errCh <- o
			}
		}(prompt)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatalf("concurrent --out-dir download failed: %s", msg)
	}
	concEntries, err := os.ReadDir(concDir)
	if err != nil || len(concEntries) != 4 {
		t.Fatalf("expected 4 distinct files from 4 concurrent runs, got %v err=%v", concEntries, err)
	}
	for _, entry := range concEntries {
		if strings.HasPrefix(entry.Name(), ".sub2-img-") {
			t.Fatalf("leftover temp file in out-dir: %s", entry.Name())
		}
		b, err := os.ReadFile(filepath.Join(concDir, entry.Name()))
		if err != nil || !bytes.Equal(b, pngBytes) {
			t.Fatalf("corrupted concurrent file %s: len=%d err=%v", entry.Name(), len(b), err)
		}
	}
}

func TestV124VideoGenerateRetriesTransientVideoNotReadyArchiveWindow(t *testing.T) {
	var contentAttempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs/quote":
			_, _ = w.Write([]byte(`{"code":0,"data":{"pricing_revision":"vq_arch"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_arch","status":"queued"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_arch":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid_arch","status":"completed"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_arch/content":
			contentAttempts++
			if contentAttempts < 3 {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"code":"video_not_ready","message":"Video content not available"}`))
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("MP4-ARCHIVED"))
		default:
			w.WriteHeader(http.StatusNotFound)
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
	var out, errBuf bytes.Buffer
	app := &App{Auth: auth.NewAuthenticator(store), Stdout: &out, Stderr: &errBuf}
	dest := filepath.Join(t.TempDir(), "ready.mp4")
	code := app.Execute(context.Background(), []string{
		"video", "generate", "--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves",
		"--poll-interval", "5ms", "--out", dest, "--json",
	})
	if code != 0 || contentAttempts != 3 {
		t.Fatalf("expected 3 download attempts to succeed, got code=%d attempts=%d out=%s", code, contentAttempts, out.String())
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "MP4-ARCHIVED" {
		t.Fatalf("unexpected downloaded video: %q err=%v", string(b), err)
	}
}
