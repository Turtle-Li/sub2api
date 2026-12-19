package commands

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestWebPVP8XBytes(w, h int) []byte {
	// Minimal RIFF/WEBP with VP8X chunk encoding (width-1, height-1) as 24-bit little endian.
	vp8x := make([]byte, 10)
	wm1 := w - 1
	hm1 := h - 1
	vp8x[4] = byte(wm1 & 0xff)
	vp8x[5] = byte((wm1 >> 8) & 0xff)
	vp8x[6] = byte((wm1 >> 16) & 0xff)
	vp8x[7] = byte(hm1 & 0xff)
	vp8x[8] = byte((hm1 >> 8) & 0xff)
	vp8x[9] = byte((hm1 >> 16) & 0xff)
	total := 4 + 8 + len(vp8x)
	out := make([]byte, 8+total)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(total))
	copy(out[8:12], "WEBP")
	copy(out[12:16], "VP8X")
	binary.LittleEndian.PutUint32(out[16:20], uint32(len(vp8x)))
	copy(out[20:], vp8x)
	return out
}

func makeTestWebPVP8LBytes(w, h int) []byte {
	bits := uint32((w-1)&0x3fff) | (uint32((h-1)&0x3fff) << 14)
	vp8l := make([]byte, 5)
	vp8l[0] = 0x2f
	binary.LittleEndian.PutUint32(vp8l[1:5], bits)
	// pad to even length (6 bytes)
	total := 4 + 8 + 6
	out := make([]byte, 8+total)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(total))
	copy(out[8:12], "WEBP")
	copy(out[12:16], "VP8L")
	binary.LittleEndian.PutUint32(out[16:20], 5)
	copy(out[20:25], vp8l)
	return out
}

func TestProbeLocalImageFile_PNGAndWebP(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "a.png")
	if err := os.WriteFile(pngPath, makeTestPNGBytes(t, 320, 180), 0o644); err != nil {
		t.Fatal(err)
	}
	p := probeLocalImageFile(pngPath)
	if p == nil || !p.Measured || p.Width != 320 || p.Height != 180 {
		t.Fatalf("unexpected PNG probe: %+v", p)
	}

	vp8xPath := filepath.Join(dir, "x.webp")
	if err := os.WriteFile(vp8xPath, makeTestWebPVP8XBytes(1024, 576), 0o644); err != nil {
		t.Fatal(err)
	}
	px := probeLocalImageFile(vp8xPath)
	if px == nil || !px.Measured || px.Width != 1024 || px.Height != 576 {
		t.Fatalf("unexpected VP8X WebP probe: %+v", px)
	}

	vp8lPath := filepath.Join(dir, "l.webp")
	if err := os.WriteFile(vp8lPath, makeTestWebPVP8LBytes(640, 480), 0o644); err != nil {
		t.Fatal(err)
	}
	pl := probeLocalImageFile(vp8lPath)
	if pl == nil || !pl.Measured || pl.Width != 640 || pl.Height != 480 {
		t.Fatalf("unexpected VP8L WebP probe: %+v", pl)
	}
}

func TestCLIMediaContracts_BareTTSMismatchDoNotRetryAndImageArchiveSHA256(t *testing.T) {
	pngBytes0 := makeTestPNGBytes(t, 128, 96)
	pngBytes1 := makeTestPNGBytes(t, 256, 144)
	pngSHA0 := computeCLIBytesSHA256(pngBytes0)
	pngSHA1 := computeCLIBytesSHA256(pngBytes1)
	archiveLine := `{"custom_id":"item_1","response":{"body":{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(pngBytes0) + `"},{"b64_json":"` + base64.StdEncoding.EncodeToString(pngBytes1) + `"}]}}}` + "\n"
	archiveSHA := computeCLIBytesSHA256([]byte(archiveLine))
	if pngSHA0 == archiveSHA || pngSHA0 == pngSHA1 {
		t.Fatal("test invariant failed")
	}

	var extURL string
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/archive.jsonl":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = w.Write([]byte(archiveLine))
		case "/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("fake-mp4-video-stream"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer extSrv.Close()
	extURL = extSrv.URL

	videoSHA := computeCLIBytesSHA256([]byte("fake-mp4-video-stream"))
	ttsAudio := []byte("ID3-bare-tts-bytes")
	ttsSHA := computeCLIBytesSHA256(ttsAudio)
	zipPayload := []byte("PK\x03\x04fake-batch-zip-archive")
	zipSHA := computeCLIBytesSHA256(zipPayload)
	bgmAudio := []byte("ID3-bgm-take-a-audio")
	bgmSHA := computeCLIBytesSHA256(bgmAudio)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/tts":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("X-TTAPI-Operation-Id", "op_bare_1")
			w.Header().Set("X-TTAPI-Billed-Chars", "12")
			w.Header().Set("X-TTAPI-Char-Source", "local")
			w.Header().Set("X-TTAPI-Timing-Source", "unavailable")
			switch body["input"] {
			case "corrupt-me":
				w.Header().Set("X-TTAPI-Content-Sha256", strings.Repeat("0", 64))
				_, _ = w.Write(ttsAudio)
			case "malformed-sha":
				w.Header().Set("X-TTAPI-Content-Sha256", "not-valid-hex")
				_, _ = w.Write(ttsAudio)
			case "malformed-replay":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Idempotency-Replayed", "true")
				_, _ = w.Write([]byte(`{"broken-json`))
			case "replay-null":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Idempotency-Replayed", "true")
				_, _ = w.Write([]byte(`null`))
			case "replay-array":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Idempotency-Replayed", "true")
				_, _ = w.Write([]byte(`[]`))
			case "replay-error-obj":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Idempotency-Replayed", "true")
				_, _ = w.Write([]byte(`{"error":"upstream unavailable"}`))
			case "problem-json-200":
				w.Header().Set("Content-Type", "application/problem+json")
				_, _ = w.Write([]byte(`{"type":"about:blank","title":"Bad Gateway","status":502}`))
			case "html-200":
				htmlBody := []byte(`<html><body>upstream temporarily unavailable</body></html>`)
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("X-TTAPI-Content-Sha256", computeCLIBytesSHA256(htmlBody))
				_, _ = w.Write(htmlBody)
			case "non-audio-matching-sha":
				nonAudio := []byte("plain error text masquerading as audio")
				w.Header().Set("Content-Type", "audio/mpeg")
				w.Header().Set("X-TTAPI-Content-Sha256", computeCLIBytesSHA256(nonAudio))
				_, _ = w.Write(nonAudio)
			case "webp-matching-sha":
				webp := makeTestWebPVP8XBytes(320, 180)
				w.Header().Set("Content-Type", "audio/wav")
				w.Header().Set("X-TTAPI-Content-Sha256", computeCLIBytesSHA256(webp))
				_, _ = w.Write(webp)
			case "pcm-error-text":
				w.Header().Set("Content-Type", "audio/pcm")
				_, _ = w.Write([]byte("upstream service unavailable"))
			case "replay-conflicting-status", "replay-wrong-operation":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Idempotency-Replayed", "true")
				if body["input"] == "replay-conflicting-status" {
					w.Header().Del("X-TTAPI-Operation-Id")
					_, _ = w.Write([]byte(`{"code":0,"data":{"operation_id":"op_bare_1","status":"failed","generation_status":"completed","audio_replayable":false}}`))
				} else {
					_, _ = w.Write([]byte(`{"code":0,"data":{"operation_id":"op_other","status":"completed","audio_replayable":false}}`))
				}
			case "empty-audio":
				w.Header().Set("Content-Type", "audio/mpeg")
				w.WriteHeader(http.StatusOK)
			case "truncate-me":
				w.Header().Set("Content-Length", "500")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("partial"))
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
					}
				}
			case "container-only-duration":
				w.Header().Set("X-TTAPI-Content-Sha256", ttsSHA)
				w.Header().Set("X-TTAPI-Audio-Measured", "true")
				w.Header().Set("X-TTAPI-Container-Duration-Ms", "2200")
				_, _ = w.Write(ttsAudio)
			default:
				w.Header().Set("X-TTAPI-Content-Sha256", ttsSHA)
				w.Header().Set("X-TTAPI-Audio-Measured", "true")
				w.Header().Set("X-TTAPI-Audio-Duration-Ms", "1450")
				w.Header().Set("X-TTAPI-Container-Duration-Ms", "1460")
				w.Header().Set("X-TTAPI-Audio-Sample-Rate", "24000")
				w.Header().Set("X-TTAPI-Audio-Channels", "1")
				_, _ = w.Write(ttsAudio)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_arch/download":
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("X-TTAPI-Content-Sha256", zipSHA)
			_, _ = w.Write(zipPayload)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_arch/items/item_1/content":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":409,"reason":"BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED","message":"download archive"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_arch/items/item_1/thumbnail":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(makeTestPNGBytes(t, 64, 48))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_arch/result-files":
			_, _ = w.Write([]byte(`{"code":0,"data":{"data":[{"url":"` + extURL + `/archive.jsonl?sig=secret"}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_arch_308/items/item_1/content":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":409,"reason":"BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED","message":"download archive"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_arch_308/result-files":
			w.Header().Set("Location", "https://cos.example/arch.jsonl?q-signature=arch-308-json-secret")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPermanentRedirect)
			_, _ = w.Write([]byte(`{"message":"Redirect to https://cos.example/arch.jsonl?q-signature=arch-308-json-secret"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/video/jobs/vid_302/content":
			w.Header().Set("X-TTAPI-Content-Sha256", videoSHA)
			http.Redirect(w, r, extURL+"/video.mp4?sig=video-secret", http.StatusFound)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli/v1/audio/bgm":
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"bgm_a_1","status":"completed","kind":"bgm","duration_ms":30000,"media_ref":{"resource_type":"audio","resource_id":"bgm_a_1","take_id":"bgm_a_1","batch_id":"batch_bgm_1","node_id":"node_bgm_1","sibling_asset_id":"bgm_b_1","variant":"take_a","fetchable":true,"fetch_path":"/canvases/audio/assets/bgm_a_1/content"}}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/canvases/audio/assets/bgm_a_1/content":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("X-TTAPI-Content-Sha256", bgmSHA)
			_, _ = w.Write(bgmAudio)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "creds.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		Resource:        auth.CLIResourceURN,
		AccessToken:     "ttapi_at_test",
		RefreshToken:    "ttapi_rt_test",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"audio:tts", "audio:bgm", "image:read", "video:read"},
	})

	runCLI := func(args ...string) (int, map[string]any) {
		var stdout, stderr bytes.Buffer
		app := App{Auth: auth.NewAuthenticator(store), Stdout: &stdout, Stderr: &stderr}
		code := app.Execute(context.Background(), append(args, "--json"))
		var env map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("decode CLI json (code=%d stderr=%s stdout=%s): %v", code, stderr.String(), stdout.String(), err)
		}
		return code, env
	}

	// 1. Bare TTS (no --board-id): honest unavailable timing, measured probe from server headers, fetchable=false, no fetch_path.
	ttsOut := filepath.Join(t.TempDir(), "bare.mp3")
	code, env := runCLI("tts", "generate", "--model", "qwen3-tts-flash", "--voice", "Cherry", "--text", "测试旁白", "--out", ttsOut)
	if code != 0 || env["ok"] != true {
		t.Fatalf("bare tts failed: %+v", env)
	}
	data := env["data"].(map[string]any)
	if data["content_sha256"] != ttsSHA {
		t.Fatalf("unexpected tts sha: %v", data["content_sha256"])
	}
	timing := data["tts_timing"].(map[string]any)
	if timing["timing_source"] != "unavailable" || timing["actual_duration_ms"] != float64(1450) || timing["text"] != "测试旁白" {
		t.Fatalf("unexpected tts_timing: %+v", timing)
	}
	probe := data["media_probe"].(map[string]any)
	if probe["actual_audio_duration_ms"] != float64(1450) || probe["actual_duration_ms"] != float64(1460) {
		t.Fatalf("unexpected separated audio/container durations: %+v", probe)
	}
	ref := data["media_ref"].(map[string]any)
	if ref["fetchable"] != false || ref["fetch_path"] != nil {
		t.Fatalf("bare TTS must not fabricate fetch_path: %+v", ref)
	}

	// 1b. M4: Container-only duration header MUST NOT populate actual_audio_duration_ms.
	ttsContainerOut := filepath.Join(t.TempDir(), "container-only.mp3")
	code, env = runCLI("tts", "generate", "--model", "qwen3-tts-flash", "--voice", "Cherry", "--text", "container-only-duration", "--out", ttsContainerOut)
	if code != 0 || env["ok"] != true {
		t.Fatalf("container-only tts failed: %+v", env)
	}
	cProbe := env["data"].(map[string]any)["media_probe"].(map[string]any)
	if cProbe["actual_duration_ms"] != float64(2200) || cProbe["actual_audio_duration_ms"] != nil {
		t.Fatalf("container duration leaked into actual_audio_duration_ms: %+v", cProbe)
	}

	// 2. Bare TTS post-billing failures (mismatch, malformed SHA, stream truncation, write error)
	// MUST ALL preserve operation_id and retry_policy=do_not_retry.
	keepPath := filepath.Join(t.TempDir(), "keep.mp3")
	_ = os.WriteFile(keepPath, []byte("keep-original"), 0o644)

	checkPostBillingDoNotRetry := func(text, outTarget, wantCode string) {
		t.Helper()
		code, env := runCLI("tts", "generate", "--model", "qwen3-tts-flash", "--voice", "Cherry", "--text", text, "--out", outTarget)
		if code == 0 || env["ok"] != false {
			t.Fatalf("expected error for %s, got %+v", text, env)
		}
		errObj := env["error"].(map[string]any)
		if errObj["code"] != wantCode || errObj["retry_policy"] != "do_not_retry" || errObj["operation_id"] != "op_bare_1" {
			t.Fatalf("unexpected post-billing error for %s: %+v", text, errObj)
		}
	}
	checkPostBillingDoNotRetry("corrupt-me", keepPath, "CONTENT_HASH_MISMATCH")
	checkPostBillingDoNotRetry("malformed-sha", keepPath, "MALFORMED_CONTENT_HASH")
	checkPostBillingDoNotRetry("malformed-replay", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("replay-null", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("replay-array", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("replay-error-obj", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("problem-json-200", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("html-200", keepPath, "TTS_INVALID_AUDIO_PAYLOAD")
	checkPostBillingDoNotRetry("non-audio-matching-sha", keepPath, "TTS_INVALID_AUDIO_PAYLOAD")
	checkPostBillingDoNotRetry("webp-matching-sha", keepPath, "TTS_INVALID_AUDIO_PAYLOAD")
	checkPostBillingDoNotRetry("pcm-error-text", keepPath, "TTS_INVALID_AUDIO_PAYLOAD")
	checkPostBillingDoNotRetry("replay-conflicting-status", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("replay-wrong-operation", keepPath, "TTS_MALFORMED_REPLAY_RECEIPT")
	checkPostBillingDoNotRetry("empty-audio", keepPath, "TTS_EMPTY_AUDIO_RESPONSE")
	checkPostBillingDoNotRetry("truncate-me", keepPath, "TTS_RESPONSE_READ_FAILED")
	// Writing over an existing directory fails os.Rename -> must still return do_not_retry + op_bare_1.
	existingDir := t.TempDir()
	checkPostBillingDoNotRetry("normal-text", existingDir, "TTS_OUTPUT_WRITE_FAILED")

	kept, _ := os.ReadFile(keepPath)
	if string(kept) != "keep-original" {
		t.Fatalf("existing file overwritten on TTS error: %q", string(kept))
	}

	// 3. Image JSONL archive fallback: index 0 and index 1 MUST match respective extracted PNG bytes.
	imgOut0 := filepath.Join(t.TempDir(), "extracted0.png")
	code, env = runCLI("image", "download", "job_arch", "--item", "item_1", "--out", imgOut0)
	if code != 0 || env["ok"] != true {
		t.Fatalf("image archive download failed: %+v", env)
	}
	imgData := env["data"].(map[string]any)
	if imgData["content_sha256"] != pngSHA0 {
		t.Fatalf("expected extracted PNG sha %s, got %v (archive sha was %s)", pngSHA0, imgData["content_sha256"], archiveSHA)
	}
	imgProbe := imgData["media_probe"].(map[string]any)
	if imgProbe["measured"] != true || imgProbe["width"] != float64(128) || imgProbe["height"] != float64(96) {
		t.Fatalf("unexpected image media_probe: %+v", imgProbe)
	}
	imgRef := imgData["media_ref"].(map[string]any)
	if imgRef["resource_id"] != "job_arch:item_1:0" || imgRef["custom_id"] != "item_1" || imgRef["variant"] != "original" || imgRef["delivery_mode"] != "result_archive" {
		t.Fatalf("unexpected image media_ref: %+v", imgRef)
	}

	// 3b. M3: Multi-output --image-index 1 extracts second PNG with composite index 1 identity.
	imgOut1 := filepath.Join(t.TempDir(), "extracted1.png")
	code, env = runCLI("image", "download", "job_arch", "--item", "item_1", "--image-index", "1", "--out", imgOut1)
	if code != 0 || env["ok"] != true {
		t.Fatalf("image archive download index 1 failed: %+v", env)
	}
	imgData1 := env["data"].(map[string]any)
	if imgData1["content_sha256"] != pngSHA1 {
		t.Fatalf("expected index 1 PNG sha %s, got %v", pngSHA1, imgData1["content_sha256"])
	}
	imgProbe1 := imgData1["media_probe"].(map[string]any)
	if imgProbe1["width"] != float64(256) || imgProbe1["height"] != float64(144) {
		t.Fatalf("unexpected index 1 probe: %+v", imgProbe1)
	}
	imgRef1 := imgData1["media_ref"].(map[string]any)
	if imgRef1["resource_id"] != "job_arch:item_1:1" || imgRef1["take_id"] != "item_1:1" || imgRef1["output_index"] != float64(1) {
		t.Fatalf("unexpected index 1 media_ref: %+v", imgRef1)
	}

	// 3c. M2: Image download without --item downloads batch ZIP -> resource_type=archive, NO media_probe, NO output_index.
	zipOut := filepath.Join(t.TempDir(), "batch.zip")
	code, env = runCLI("image", "download", "job_arch", "--out", zipOut)
	if code != 0 || env["ok"] != true {
		t.Fatalf("batch zip download failed: %+v", env)
	}
	zipData := env["data"].(map[string]any)
	if zipData["content_sha256"] != zipSHA || zipData["media_probe"] != nil {
		t.Fatalf("unexpected batch zip download data: %+v", zipData)
	}
	zipRef := zipData["media_ref"].(map[string]any)
	if zipRef["resource_type"] != "archive" || zipRef["variant"] != "zip_archive" || zipRef["output_index"] != nil {
		t.Fatalf("batch zip must use archive media_ref without output_index: %+v", zipRef)
	}

	// 3d. M2: --thumbnail without --item MUST fail explicitly.
	code, env = runCLI("image", "download", "job_arch", "--thumbnail", "--out", zipOut)
	if code == 0 || env["ok"] != false {
		t.Fatalf("expected error for --thumbnail without --item, got %+v", env)
	}

	// 3e. H-R3-1: JSON 308 redirect on /result-files archive helper MUST NOT leak signed URLs
	// in either JSON error output or plain stderr output.
	arch308Out := filepath.Join(t.TempDir(), "arch308.png")
	code, env = runCLI("image", "download", "job_arch_308", "--item", "item_1", "--out", arch308Out)
	if code == 0 || env["ok"] != false {
		t.Fatalf("expected error for 308 /result-files, got %+v", env)
	}
	errJSON, _ := json.Marshal(env)
	if strings.Contains(string(errJSON), "arch-308-json-secret") || strings.Contains(string(errJSON), "cos.example") {
		t.Fatalf("JSON error output leaked signed URL from /result-files 308: %s", string(errJSON))
	}
	var plainOut, plainErr bytes.Buffer
	plainApp := App{Auth: auth.NewAuthenticator(store), Stdout: &plainOut, Stderr: &plainErr}
	plainCode := plainApp.Execute(context.Background(), []string{"image", "download", "job_arch_308", "--item", "item_1", "--out", arch308Out})
	if plainCode == 0 {
		t.Fatal("expected non-zero exit for plain 308 /result-files")
	}
	combinedPlain := plainOut.String() + plainErr.String()
	if strings.Contains(combinedPlain, "arch-308-json-secret") || strings.Contains(combinedPlain, "cos.example") {
		t.Fatalf("plain CLI error leaked signed URL from /result-files 308: %s", combinedPlain)
	}

	// 4. Image thumbnail download: variant=thumbnail and MUST NOT emit original media_probe.
	thumbOut := filepath.Join(t.TempDir(), "thumb.png")
	code, env = runCLI("image", "download", "job_arch", "--item", "item_1", "--thumbnail", "--out", thumbOut)
	if code != 0 || env["ok"] != true {
		t.Fatalf("thumbnail download failed: %+v", env)
	}
	thumbData := env["data"].(map[string]any)
	if thumbData["media_probe"] != nil {
		t.Fatalf("thumbnail must not emit original media_probe: %+v", thumbData["media_probe"])
	}
	thumbRef := thumbData["media_ref"].(map[string]any)
	if thumbRef["variant"] != "thumbnail" {
		t.Fatalf("expected thumbnail variant, got %+v", thumbRef)
	}

	// 5. Video download over 302 with first-hop SHA-256 verification.
	vidOut := filepath.Join(t.TempDir(), "v.mp4")
	code, env = runCLI("video", "download", "vid_302", "--out", vidOut)
	if code != 0 || env["ok"] != true {
		t.Fatalf("video download failed: %+v", env)
	}
	vidData := env["data"].(map[string]any)
	if vidData["content_sha256"] != videoSHA {
		t.Fatalf("unexpected video sha: %v", vidData["content_sha256"])
	}
	vidRef := vidData["media_ref"].(map[string]any)
	if vidRef["resource_type"] != "video" || vidRef["resource_id"] != "vid_302" || vidRef["fetchable"] != true {
		t.Fatalf("unexpected video media_ref: %+v", vidRef)
	}

	// 6. L2: bgm generate --out preserves server media_ref lineage (batch_id, node_id, sibling_asset_id, variant=take_a).
	bgmOut := filepath.Join(t.TempDir(), "bgm.mp3")
	code, env = runCLI("bgm", "generate", "--prompt", "cinematic strings", "--out", bgmOut)
	if code != 0 || env["ok"] != true {
		t.Fatalf("bgm generate --out failed: %+v", env)
	}
	bgmData := env["data"].(map[string]any)
	bgmRef := bgmData["media_ref"].(map[string]any)
	if bgmRef["variant"] != "take_a" || bgmRef["batch_id"] != "batch_bgm_1" || bgmRef["node_id"] != "node_bgm_1" || bgmRef["sibling_asset_id"] != "bgm_b_1" || bgmRef["content_sha256"] != bgmSHA {
		t.Fatalf("bgm generate --out lost server media_ref lineage: %+v", bgmRef)
	}
}

func TestTTSAudioPayloadAcceptsPCMWithoutContainer(t *testing.T) {
	if reason, ok := validateCLITTSAudioPayload(make([]byte, 512), "audio/pcm", "pcm"); !ok {
		t.Fatalf("PCM silence rejected: %s", reason)
	}
}

func TestTTSVideoOnlyPayloadPreservesDestination(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	video := filepath.Join(t.TempDir(), "silent.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=navy:s=160x90:d=1:r=24", "-c:v", "mpeg4", video).CombinedOutput(); err != nil {
		t.Fatalf("make silent video: %v, %s", err, out)
	}
	clip, err := os.ReadFile(video)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("X-TTAPI-Operation-Id", "op_silent")
		w.Header().Set("X-TTAPI-Audio-Measured", "true")
		w.Header().Set("X-TTAPI-Container-Duration-Ms", "1000")
		w.Header().Set("X-TTAPI-Content-Sha256", computeCLIBytesSHA256(clip))
		_, _ = w.Write(clip)
	}))
	defer srv.Close()
	app, stdout, _ := newTestAppWithServer(t, srv.URL)
	dir := t.TempDir()
	dest := filepath.Join(dir, "tts.m4a")
	if err := os.WriteFile(dest, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	code := app.Execute(context.Background(), []string{"tts", "generate", "--model", "qwen3-tts-flash", "--voice", "Cherry", "--text", "test", "--out", dest, "--json"})
	if code == 0 || !strings.Contains(stdout.String(), "TTS_INVALID_AUDIO_PAYLOAD") || !strings.Contains(stdout.String(), "do_not_retry") || !strings.Contains(stdout.String(), "op_silent") {
		t.Fatalf("expected non-retryable error, got %s", stdout)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "keep" {
		t.Fatalf("original destination lost: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("unexpected files after rejection: %v, %v", files, err)
	}
}

func makeCLITestPCM16(sampleRate, channels, numSamples int) []byte {
	blockAlign := channels * 2
	byteRate := sampleRate * blockAlign
	dataSize := numSamples * blockAlign
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(buf[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	return buf
}

func TestProbeLocalWAVFile_StrictValidationAndBoundedRead(t *testing.T) {
	dir := t.TempDir()
	valid := makeCLITestPCM16(48000, 2, 24000) // 500ms
	validPath := filepath.Join(dir, "ok.wav")
	_ = os.WriteFile(validPath, valid, 0o644)
	p := probeLocalWAVFile(validPath)
	if p == nil || !p.Measured || p.ActualAudioDurationMS != 500 || p.AudioSampleRate != 48000 || p.AudioChannels != 2 {
		t.Fatalf("expected valid WAV probe, got %+v", p)
	}

	// Truncated WAV must return nil.
	truncPath := filepath.Join(dir, "trunc.wav")
	_ = os.WriteFile(truncPath, valid[:len(valid)-64], 0o644)
	if got := probeLocalWAVFile(truncPath); got != nil {
		t.Fatalf("expected nil for truncated WAV, got %+v", got)
	}

	// Mismatched byteRate must return nil.
	badRate := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badRate[28:32], 11111)
	badPath := filepath.Join(dir, "badrate.wav")
	_ = os.WriteFile(badPath, badRate, 0o644)
	if got := probeLocalWAVFile(badPath); got != nil {
		t.Fatalf("expected nil for mismatched byteRate WAV, got %+v", got)
	}

	// Non-frame-aligned dataSize (stereo 16-bit blockAlign=4, dataSize=192001) MUST return nil on both parsers.
	nonAligned := make([]byte, 44+192001)
	copy(nonAligned, valid[:44])
	binary.LittleEndian.PutUint32(nonAligned[4:8], uint32(36+192001))
	binary.LittleEndian.PutUint32(nonAligned[40:44], 192001)
	nonAlignedPath := filepath.Join(dir, "nonaligned.wav")
	_ = os.WriteFile(nonAlignedPath, nonAligned, 0o644)
	if got := parseCLIWAVProbe(nonAligned); got != nil {
		t.Fatalf("parseCLIWAVProbe accepted non-frame-aligned WAV: %+v", got)
	}
	if got := probeLocalWAVFile(nonAlignedPath); got != nil {
		t.Fatalf("probeLocalWAVFile accepted non-frame-aligned WAV: %+v", got)
	}

	// Corrupt RIFF declared size extending beyond file length or cutting off data chunk MUST return nil.
	badRiffLarge := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badRiffLarge[4:8], uint32(len(valid)+64))
	badRiffLargePath := filepath.Join(dir, "badriff-large.wav")
	_ = os.WriteFile(badRiffLargePath, badRiffLarge, 0o644)
	if got := parseCLIWAVProbe(badRiffLarge); got != nil {
		t.Fatalf("parseCLIWAVProbe accepted oversized RIFF WAV: %+v", got)
	}
	if got := probeLocalWAVFile(badRiffLargePath); got != nil {
		t.Fatalf("probeLocalWAVFile accepted oversized RIFF WAV: %+v", got)
	}

	badRiffSmall := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badRiffSmall[4:8], uint32(40))
	badRiffSmallPath := filepath.Join(dir, "badriff-small.wav")
	_ = os.WriteFile(badRiffSmallPath, badRiffSmall, 0o644)
	if got := parseCLIWAVProbe(badRiffSmall); got != nil {
		t.Fatalf("parseCLIWAVProbe accepted undersized RIFF WAV: %+v", got)
	}
	if got := probeLocalWAVFile(badRiffSmallPath); got != nil {
		t.Fatalf("probeLocalWAVFile accepted undersized RIFF WAV: %+v", got)
	}
}

func TestDownloadImageJobOutputs_SingleItemThreeOutputsOutDirAndOutRejection(t *testing.T) {
	png0 := makeTestPNGBytes(t, 100, 100)
	png1 := makeTestPNGBytes(t, 120, 100)
	png2 := makeTestPNGBytes(t, 140, 100)
	shas := []string{computeCLIBytesSHA256(png0), computeCLIBytesSHA256(png1), computeCLIBytesSHA256(png2)}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_multi/items":
			_, _ = w.Write([]byte(`{"code":0,"data":{"data":[{
				"custom_id":"shot_multi",
				"status":"succeeded",
				"mime_type":"image/png",
				"file_extension":"png",
				"image_count":3,
				"media_refs":[
					{"resource_type":"image","resource_id":"job_multi:shot_multi:0","take_id":"shot_multi:0","batch_id":"job_multi","custom_id":"shot_multi","output_index":0,"fetchable":true,"fetch_path":"/image/jobs/job_multi/items/shot_multi/content"},
					{"resource_type":"image","resource_id":"job_multi:shot_multi:1","take_id":"shot_multi:1","batch_id":"job_multi","custom_id":"shot_multi","output_index":1,"fetchable":true,"fetch_path":"/image/jobs/job_multi/items/shot_multi/content?image_index=1"},
					{"resource_type":"image","resource_id":"job_multi:shot_multi:2","take_id":"shot_multi:2","batch_id":"job_multi","custom_id":"shot_multi","output_index":2,"fetchable":true,"fetch_path":"/image/jobs/job_multi/items/shot_multi/content?image_index=2"}
				]
			}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/cli/v1/image/jobs/job_multi/items/shot_multi/content":
			w.Header().Set("Content-Type", "image/png")
			switch r.URL.Query().Get("image_index") {
			case "1":
				w.Header().Set("X-TTAPI-Content-Sha256", shas[1])
				_, _ = w.Write(png1)
			case "2":
				w.Header().Set("X-TTAPI-Content-Sha256", shas[2])
				_, _ = w.Write(png2)
			default:
				w.Header().Set("X-TTAPI-Content-Sha256", shas[0])
				_, _ = w.Write(png0)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := auth.NewStore(filepath.Join(t.TempDir(), "creds.json"))
	_ = store.Save(auth.DefaultProfile, auth.ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        auth.DefaultClient,
		Resource:        auth.CLIResourceURN,
		AccessToken:     "ttapi_at_test",
		RefreshToken:    "ttapi_rt_test",
		AccessExpiresAt: time.Now().Add(10 * time.Minute),
		Scopes:          []string{"image:read"},
	})
	app := App{Auth: auth.NewAuthenticator(store)}
	api := app.api(auth.DefaultProfile)

	// 1. --out <file> MUST reject single item with 3 outputs.
	singleOut := filepath.Join(t.TempDir(), "one.png")
	_, err := downloadImageJobOutputs(context.Background(), api, "job_multi", json.RawMessage(`{"id":"job_multi"}`), singleOut, "")
	if err == nil || !strings.Contains(err.Error(), "3 images") {
		t.Fatalf("expected multi-output rejection for --out, got %v", err)
	}

	// 2. --out-dir <dir> downloads all 3 outputs into 3 distinct files with exact output_index & digests.
	outDir := t.TempDir()
	resAny, err := downloadImageJobOutputs(context.Background(), api, "job_multi", json.RawMessage(`{"id":"job_multi"}`), "", outDir)
	if err != nil {
		t.Fatalf("downloadImageJobOutputs --out-dir failed: %v", err)
	}
	resMap := resAny.(map[string]any)
	downloads := resMap["downloads"].([]map[string]any)
	if len(downloads) != 3 {
		t.Fatalf("expected 3 downloads, got %d", len(downloads))
	}
	seenPaths := map[string]bool{}
	for i, d := range downloads {
		p := d["path"].(string)
		if seenPaths[p] {
			t.Fatalf("duplicate output file path: %s", p)
		}
		seenPaths[p] = true
		if d["content_sha256"] != shas[i] {
			t.Fatalf("index %d sha mismatch: want %s got %v", i, shas[i], d["content_sha256"])
		}
		if d["image_index"] != i {
			t.Fatalf("index %d image_index mismatch: %v", i, d["image_index"])
		}
		ref := d["media_ref"].(*cliMediaAssetRef)
		if ref.OutputIndex == nil || *ref.OutputIndex != i || ref.ResourceID != "job_multi:shot_multi:"+string(rune('0'+i)) {
			t.Fatalf("index %d unexpected media_ref: %+v", i, ref)
		}
	}
}
