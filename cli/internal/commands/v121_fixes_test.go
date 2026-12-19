package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func newTestAppWithServer(t *testing.T, baseURL string) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	store := auth.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         baseURL,
		ClientID:        auth.DefaultClient,
		AccessToken:     "s2cli_at_test",
		RefreshToken:    "s2cli_rt_test",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
	}); err != nil {
		t.Fatalf("save test creds: %v", err)
	}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	return &App{
		Auth:   auth.NewAuthenticator(store),
		Stdout: stdout,
		Stderr: stderr,
	}, stdout, stderr
}

func TestVideoGenerateWaitHandles409PollOnly(t *testing.T) {
	var postCount atomic.Int32
	var getCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == videoModelsPath:
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs":
			postCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":         "IDEMPOTENCY_IN_PROGRESS",
				"message":      "Conflict",
				"operation_id": "op-409-test",
				"resource_id":  "vid-409-recovered",
				"retry_policy": "poll_only",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid-409-recovered":
			n := getCount.Add(1)
			st := "running"
			if n >= 2 {
				st = "completed"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"id":     "vid-409-recovered",
					"status": st,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid-409-recovered/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("fake-mp4-bytes"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	app, stdout, stderr := newTestAppWithServer(t, srv.URL)
	outFile := filepath.Join(t.TempDir(), "recovered.mp4")
	code := app.Execute(context.Background(), []string{
		"video", "generate",
		"--model", "seedance-2.5",
		"--prompt", "cinematic shot",
		"--seconds", "5",
		"--quote-id", "quote-rev-1",
		"--poll-interval", "10ms",
		"--wait",
		"--out", outFile,
		"--json",
	})
	if code != 0 {
		t.Fatalf("expected exit 0 after 409 poll_only recovery, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if postCount.Load() != 1 {
		t.Fatalf("expected exactly 1 POST without resubmit, got %d", postCount.Load())
	}
	if getCount.Load() < 2 {
		t.Fatalf("expected polling GETs for vid-409-recovered, got %d", getCount.Load())
	}
	got, err := os.ReadFile(outFile)
	if err != nil || string(got) != "fake-mp4-bytes" {
		t.Fatalf("expected downloaded mp4 file, got err=%v content=%q", err, string(got))
	}
	if !strings.Contains(stderr.String(), "vid-409-recovered") {
		t.Fatalf("expected stderr notice referencing recovered resource id, got %q", stderr.String())
	}
}

func TestImageGenerateWaitFailsWhenZeroSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/image/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"id": "imgbatch_fail_1", "status": "queued"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_fail_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"id":            "imgbatch_fail_1",
					"status":        "completed",
					"item_count":    1,
					"success_count": 0,
					"fail_count":    1,
					"error":         nil,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/imgbatch_fail_1/items":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"data": []map[string]any{
						{
							"custom_id": "img_001",
							"status":    "failed",
							"error": map[string]any{
								"code":    "IMAGE_UPSCALE_SOURCE_RESULT_INVALID",
								"message": "image upscale failed",
							},
						},
					},
				},
			})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	app, stdout, _ := newTestAppWithServer(t, srv.URL)
	code := app.Execute(context.Background(), []string{
		"image", "generate",
		"--model", "gemini-3-pro-image",
		"--prompt", "test poster",
		"--size", "2K",
		"--poll-interval", "10ms",
		"--wait",
		"--json",
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit when image job completes with success_count=0, stdout=%s", stdout.String())
	}
	var env struct {
		OK    bool `json:"ok"`
		Error struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			ResourceID string `json:"resource_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v (raw=%s)", err, stdout.String())
	}
	if env.OK {
		t.Fatalf("expected ok=false")
	}
	if env.Error.Code != "IMAGE_UPSCALE_SOURCE_RESULT_INVALID" {
		t.Fatalf("expected item error code surfaced, got %q", env.Error.Code)
	}
	if env.Error.ResourceID != "imgbatch_fail_1" {
		t.Fatalf("expected resource_id=imgbatch_fail_1, got %q", env.Error.ResourceID)
	}
}

func TestCanvasAudioUploadListDeleteAndTTSBoardID(t *testing.T) {
	boardID := "c5e59bd5-ab22-49f2-a41c-d29ff1424dd3"
	assetID := "a1b2c3d4-1111-4222-8333-444455556666"
	var gotUploadKind, gotUploadBoard, gotUploadTitle, gotUploadFile string
	var gotTTSBoardID, gotTTSTitle string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/canvases/audio/assets":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			gotUploadKind = r.FormValue("kind")
			gotUploadBoard = r.FormValue("board_id")
			gotUploadTitle = r.FormValue("title")
			f, hdr, err := r.FormFile("file")
			if err != nil {
				t.Errorf("missing file part: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer func() { _ = f.Close() }()
			b, _ := io.ReadAll(f)
			gotUploadFile = hdr.Filename + ":" + string(b)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"id": assetID, "kind": gotUploadKind, "board_id": gotUploadBoard, "title": gotUploadTitle},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/canvases/audio/assets":
			if r.URL.Query().Get("board_id") != boardID || r.URL.Query().Get("kind") != "tts" {
				t.Errorf("unexpected query %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"items": []map[string]any{{"id": assetID}}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/cli/v1/canvases/audio/assets/"+assetID:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"deleted": true}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/tts":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotTTSBoardID, _ = req["board_id"].(string)
			gotTTSTitle, _ = req["title"].(string)
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("X-Sub2-Operation-Id", "op-tts-1")
			w.Header().Set("X-Sub2-Billed-Chars", "12")
			w.Header().Set("X-Sub2-Char-Source", "upstream")
			w.Header().Set("X-Sub2-Audio-Asset-Id", assetID)
			_, _ = w.Write(makeCLITestPCM16(24000, 1, 2400))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	app, stdout, stderr := newTestAppWithServer(t, srv.URL)
	wavPath := filepath.Join(t.TempDir(), "shot1.wav")
	if err := os.WriteFile(wavPath, []byte("RIFFwavdata"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. canvas audio-upload
	code := app.Execute(context.Background(), []string{
		"canvas", "audio-upload",
		"--file", wavPath,
		"--board-id", boardID,
		"--kind", "tts",
		"--title", "镜1旁白",
		"--json",
	})
	if code != 0 {
		t.Fatalf("audio-upload failed (%d): stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if gotUploadKind != "tts" || gotUploadBoard != boardID || gotUploadTitle != "镜1旁白" || gotUploadFile != "shot1.wav:RIFFwavdata" {
		t.Fatalf("unexpected upload fields: kind=%q board=%q title=%q file=%q", gotUploadKind, gotUploadBoard, gotUploadTitle, gotUploadFile)
	}

	// 2. canvas audio-list
	stdout.Reset()
	code = app.Execute(context.Background(), []string{"canvas", "audio-list", "--board-id", boardID, "--kind", "tts", "--json"})
	if code != 0 || !strings.Contains(stdout.String(), assetID) {
		t.Fatalf("audio-list failed (%d): %s", code, stdout.String())
	}

	// 3. canvas audio-delete
	stdout.Reset()
	code = app.Execute(context.Background(), []string{"canvas", "audio-delete", assetID, "--json"})
	if code != 0 {
		t.Fatalf("audio-delete failed (%d): %s", code, stdout.String())
	}

	// 4. tts generate --board-id
	stdout.Reset()
	ttsOut := filepath.Join(t.TempDir(), "tts_out.wav")
	code = app.Execute(context.Background(), []string{
		"tts", "generate",
		"--model", "qwen-audio-3.1-tts-plus",
		"--voice", "Ethan",
		"--text", "测试旁白",
		"--board-id", boardID,
		"--title", "镜1旁白",
		"--out", ttsOut,
		"--json",
	})
	if code != 0 {
		t.Fatalf("tts generate --board-id failed (%d): stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if gotTTSBoardID != boardID || gotTTSTitle != "镜1旁白" {
		t.Fatalf("expected tts board_id/title sent, got %q / %q", gotTTSBoardID, gotTTSTitle)
	}
	if !strings.Contains(stdout.String(), `"audio_asset_id": "`+assetID+`"`) {
		t.Fatalf("expected audio_asset_id in stdout, got %s", stdout.String())
	}
}

func TestVideoHelpAndCanvasAudioHelpV121(t *testing.T) {
	app := &App{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	for _, args := range [][]string{
		{"video", "--help"},
		{"canvas", "--help"},
		{"canvas", "audio-upload", "--help"},
		{"canvas", "audio-list", "--help"},
		{"canvas", "audio-delete", "--help"},
		{"tts", "generate", "--help"},
	} {
		buf := &bytes.Buffer{}
		app.Stdout = buf
		app.Stderr = &bytes.Buffer{}
		if code := app.Execute(context.Background(), args); code != 0 {
			t.Fatalf("expected exit 0 for %v, got %d (stderr=%s)", args, code, app.Stderr.(*bytes.Buffer).String())
		}
		if strings.Contains(buf.String(), "minimax/hailuo-02-fast") {
			t.Fatalf("stale model minimax/hailuo-02-fast found in %v help output", args)
		}
		_ = time.Now()
	}
}

func TestVideoGenerateWaitFailsNonZeroOnFailedAndUncertain(t *testing.T) {
	for _, tc := range []struct {
		name        string
		finalStatus string
		wantCode    string
	}{
		{name: "failed_status", finalStatus: "failed", wantCode: "VIDEO_GENERATION_FAILED"},
		{name: "uncertain_status", finalStatus: "uncertain", wantCode: "VIDEO_JOB_UNCERTAIN"},
		{name: "completed_billing_review", finalStatus: "completed", wantCode: "VIDEO_JOB_UNCERTAIN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/video/jobs":
					_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid-term-1","status":"queued"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid-term-1":
					_, _ = w.Write([]byte(`{"code":0,"data":{"id":"vid-term-1","status":"` + tc.finalStatus + `","billing_review":true}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			app, stdout, _ := newTestAppWithServer(t, srv.URL)
			code := app.Execute(context.Background(), []string{
				"video", "generate",
				"--model", "seedance-2.5",
				"--prompt", "test",
				"--seconds", "5",
				"--quote-id", "q-1",
				"--wait",
				"--poll-interval", "10ms",
				"--json",
			})
			if code == 0 {
				t.Fatalf("expected non-zero exit for video terminal status %q, got 0 (stdout=%s)", tc.finalStatus, stdout.String())
			}
			if !strings.Contains(stdout.String(), tc.wantCode) {
				t.Fatalf("expected error code %q in output, got %s", tc.wantCode, stdout.String())
			}
			if tc.finalStatus == "completed" && (!strings.Contains(stdout.String(), "poll_only") || !strings.Contains(stdout.String(), "vid-term-1") || !strings.Contains(stdout.String(), "billing_review=true")) {
				t.Fatalf("billing review lost its recovery instructions: %s", stdout.String())
			}
		})
	}
}

func TestWriteCommandsRejectExtraPositionalArgsZeroRequests(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()

	app, stdout, _ := newTestAppWithServer(t, srv.URL)
	cases := [][]string{
		{"image", "generate", "--model", "gemini-3-pro-image", "--prompt", "hi", "EXTRA", "--dry-run", "--json"},
		{"tts", "generate", "--model", "qwen-audio-3.1-tts-plus", "--voice", "Ethan", "--text", "hi", "--out", "/tmp/x.wav", "EXTRA", "--dry-run", "--json"},
		{"update", "EXTRA", "--check", "--json"},
		{"canvas", "audio-delete", "11111111-2222-3333-4444-555555555555", "--dry-run", "--json"},
	}
	for _, argv := range cases {
		stdout.Reset()
		code := app.Execute(context.Background(), argv)
		if code == 0 {
			t.Fatalf("expected non-zero exit for extra positional args %v, got 0 (stdout=%s)", argv, stdout.String())
		}
	}
	if hits != 0 {
		t.Fatalf("expected 0 HTTP requests on extra positional args, got %d", hits)
	}
}

func TestTTSGenerateBoardIDAssetSaveFailureIsSurfaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/tts" {
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("X-Sub2-Operation-Id", "op-tts-99")
			w.Header().Set("X-Sub2-Audio-Asset-Status", "failed")
			w.Header().Set("X-Sub2-Audio-Asset-Error", "blob storage timeout")
			_, _ = w.Write(makeCLITestPCM16(24000, 1, 2400))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	app, stdout, _ := newTestAppWithServer(t, srv.URL)
	outFile := filepath.Join(t.TempDir(), "saved_locally.wav")
	code := app.Execute(context.Background(), []string{
		"tts", "generate",
		"--model", "qwen-audio-3.1-tts-plus",
		"--voice", "Ethan",
		"--text", "hello",
		"--board-id", "11111111-2222-3333-4444-555555555555",
		"--out", outFile,
		"--json",
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit when --board-id save failed, got 0 (stdout=%s)", stdout.String())
	}
	if !strings.Contains(stdout.String(), "TTS_CANVAS_ASSET_SAVE_FAILED") || !strings.Contains(stdout.String(), "canvas audio-upload") {
		t.Fatalf("expected actionable recovery error, got %s", stdout.String())
	}
	if _, err := os.Stat(outFile); err != nil {
		t.Fatalf("expected local audio file to be preserved on disk: %v", err)
	}

	// Replayed JSON receipt with asset_save_status="failed" must also fail non-zero.
	replaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/tts" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Idempotency-Replayed", "true")
			_, _ = w.Write([]byte(`{"code":0,"message":"audio already generated; binary is not replayable","data":{"operation_id":"op-tts-99","status":"completed","generation_status":"completed","audio_replayable":false,"asset_save_status":"failed","asset_save_error":"blob storage timeout"}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer replaySrv.Close()

	replayApp, replayOut, _ := newTestAppWithServer(t, replaySrv.URL)
	replayCode := replayApp.Execute(context.Background(), []string{
		"tts", "generate",
		"--model", "qwen-audio-3.1-tts-plus",
		"--voice", "Ethan",
		"--text", "hello",
		"--board-id", "11111111-2222-3333-4444-555555555555",
		"--idempotency-key", "idem-replay-test-1234",
		"--out", filepath.Join(t.TempDir(), "should_not_exist.wav"),
		"--json",
	})
	if replayCode == 0 {
		t.Fatalf("expected non-zero exit when replayed --board-id save failed, got 0 (stdout=%s)", replayOut.String())
	}
	if !strings.Contains(replayOut.String(), "TTS_CANVAS_ASSET_SAVE_FAILED") || !strings.Contains(replayOut.String(), "do_not_retry") {
		t.Fatalf("expected TTS_CANVAS_ASSET_SAVE_FAILED + do_not_retry on replay, got %s", replayOut.String())
	}
}

func TestImageGenerateWaitTerminatesOnOutputDeleted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/image/jobs":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"img-del-1","status":"queued"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/img-del-1":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"img-del-1","status":"output_deleted","item_count":1,"success_count":0,"fail_count":0}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/img-del-1/items":
			_, _ = w.Write([]byte(`{"code":0,"data":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	app, stdout, _ := newTestAppWithServer(t, srv.URL)
	code := app.Execute(ctx, []string{
		"image", "generate",
		"--model", "gemini-3-pro-image",
		"--prompt", "test",
		"--wait",
		"--poll-interval", "10ms",
		"--json",
	})
	if code == 0 {
		t.Fatalf("expected non-zero exit for output_deleted, got 0 (stdout=%s)", stdout.String())
	}
	if !strings.Contains(stdout.String(), "output_deleted") {
		t.Fatalf("expected output_deleted diagnostic, got %s", stdout.String())
	}
}
