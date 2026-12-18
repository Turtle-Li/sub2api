package commands

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Legacy servers do not implement discovery. Keep the original strict checks
// on every quote, generation, poll, download and other request.
func newLegacyVideoTestApp(t *testing.T, h http.HandlerFunc) *App {
	t.Helper()
	return newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.RequestURI() == videoModelsPath && r.ContentLength == 0 {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	})
}

func addVideoMedia(payload map[string]any, first, last string, refs []videoReference) error {
	return legacyVideoLimits(payload["model"].(string)).addVideoMedia(payload, first, last, refs)
}

func runVideoCLI(t *testing.T, app *App, success bool, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	app.Stdout, app.Stderr = &out, &out
	code := app.Execute(t.Context(), append(args, "--json"))
	if (code == 0) != success || !json.Valid(out.Bytes()) {
		t.Fatalf("%v: exit %d: %s", args, code, out.String())
	}
	return out.String()
}

func videoTestFile(t *testing.T, name, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVideoCapabilitiesAreLossless(t *testing.T) {
	const caps = `{"modules":{"video":{"models":[{"id":"seedance-2.5","provider":"cc","min_seconds":5,"max_seconds":30,"default_seconds":5,"supports_frames":true,"reference_kinds":["image","audio","video"],"billing_strategy":"auto_optimal"}]}}}`
	app := newCanvasExportTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/cli/v1/capabilities" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprintf(w, `{"code":0,"data":%s}`, caps)
	})
	var got struct {
		Data any `json:"data"`
	}
	var want any
	if json.Unmarshal([]byte(runVideoCLI(t, app, true, "capabilities")), &got) != nil || json.Unmarshal([]byte(caps), &want) != nil || !reflect.DeepEqual(got.Data, want) {
		t.Errorf("lost capability fields: %+v", got)
	}
}

func TestVideoMaterialsAndQuoteIdentity(t *testing.T) {
	pngBytes, err := base64.StdEncoding.DecodeString(minimalQuotePNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	png := string(pngBytes)
	const wav = "RIFF0000WAVEtest"
	const mp4 = "0000ftypisomtest"
	img, audio, video := videoTestFile(t, "sample.png", png), videoTestFile(t, "sample.wav", wav), videoTestFile(t, "sample.mp4", mp4)
	url := func(mime, b string) string {
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString([]byte(b))
	}
	imageURL := url("image/png", png)
	mustSlimURL := func(raw string) string {
		t.Helper()
		s, err := lightweightMediaQuoteDataURL(raw)
		if err != nil {
			t.Fatalf("lightweightMediaQuoteDataURL(%q): %v", raw, err)
		}
		return s
	}
	file := videoTestFile(t, "studio.json", `{"model":"seedance-2.5","seconds":5,"prompt":"waves","size":"832x480","references":["`+imageURL+`"]}`)
	for _, tc := range []struct {
		name       string
		flags      []string
		refs       []any
		frames     bool
		quoteField string
	}{
		{"mixed", []string{"--model", "seedance-2.5", "--seconds", "5", "--prompt", "waves", "--size", "832x480", "--ref-audio", audio, "--ref-image", img, "--ref-video", video, "--ref", img}, []any{url("audio/wav", wav), imageURL, url("video/mp4", mp4), imageURL}, false, "pricing_revision"},
		{"frames", []string{"--model", "seedance-2.5-portrait", "--seconds", "30", "--prompt", "waves", "--size", "720x1280", "--first-frame", img, "--last-frame", img}, nil, true, "quote_id"},
		{"file", []string{"--file", file, "--ref-video", video}, []any{imageURL, url("video/mp4", mp4)}, false, "pricing_revision"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var quotes, submits int
			var quoted map[string]any
			app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("invalid video POST")
				}
				key := r.Header.Get("Idempotency-Key")
				switch r.URL.Path {
				case "/api/v1/cli/v1/video/jobs/quote":
					quotes++
					if key != "" || body["quote_id"] != nil || body["request_id"] != nil {
						t.Error("quote carried submit identifiers")
					}
					if tc.frames {
						wantFrame := mustSlimURL(imageURL)
						if body["first_frame"] != wantFrame || body["last_frame"] != wantFrame || body["references"] != nil || body["size"] != "720x1280" || body["seconds"] != 30. {
							t.Errorf("bad frames: %v", body)
						}
					} else {
						wantRefs := make([]any, len(tc.refs))
						for i, ref := range tc.refs {
							wantRefs[i] = mustSlimURL(ref.(string))
						}
						if !reflect.DeepEqual(body["references"], wantRefs) || body["size"] != "832x480" || body["seconds"] != 5. {
							t.Errorf("wrong references or settings: %v", body)
						}
					}
					quoted = body
					fmt.Fprintf(w, `{"code":0,"data":{"%s":"variant-%d"}}`, tc.quoteField, quotes)
				case "/api/v1/cli/v1/video/jobs":
					submits++
					if body["quote_id"] != "variant-2" || body["request_id"] == nil || key == "" {
						t.Errorf("bad submit identifiers: %v", body)
					}
					if tc.frames {
						if body["first_frame"] != imageURL || body["last_frame"] != imageURL {
							t.Errorf("submit did not preserve original frames: %v", body)
						}
					} else if !reflect.DeepEqual(body["references"], tc.refs) {
						t.Errorf("submit did not preserve original references: %v", body["references"])
					}
					slimBody, slimErr := lightweightVideoQuotePayload(body)
					if slimErr != nil || !reflect.DeepEqual(slimBody, quoted) {
						t.Errorf("lightweight submit payload differs from quote: err=%v", slimErr)
					}
					fmt.Fprint(w, `{"code":0,"data":{"id":"job"}}`)
				default:
					t.Errorf("unexpected %s", r.URL.Path)
				}
			})
			for _, op := range []string{"quote", "generate"} {
				runVideoCLI(t, app, true, append([]string{"video", op}, tc.flags...)...)
			}
			if quotes != 2 || submits != 1 {
				t.Fatalf("quotes=%d, submits=%d", quotes, submits)
			}
		})
	}
}

func TestVideoQuoteConflictDoesNotReplay(t *testing.T) {
	calls := 0
	app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/v1/cli/v1/video/jobs" {
			t.Error("explicit quote must not re-quote")
		}
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"code":409,"reason":"VIDEO_QUOTE_CHANGED","message":"stale"}`)
	})
	out := runVideoCLI(t, app, false, "video", "generate", "--model", "seedance-2.5", "--prompt", "x", "--size", "832x480", "--seconds", "30", "--quote-id", "old")
	if calls != 1 || !strings.Contains(out, "VIDEO_QUOTE_CHANGED") || !strings.Contains(out, "ttapi video quote") || !strings.Contains(out, "409") {
		t.Fatalf("calls=%d: %s", calls, out)
	}
}

func TestVideoInvalidLocalInputsNeverDispatch(t *testing.T) {
	app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid inputs sent to API")
		w.WriteHeader(400)
	})
	p := videoTestFile(t, "test.jpg", "\xff\xd8\xffsample")
	oversize := videoTestFile(t, "big.png", strings.Repeat("x", 8<<20+1))
	for _, flags := range [][]string{{"--seconds", "4"}, {"--seconds", "31"}, {"--last-frame", p}, {"--first-frame", p, "--first-frame", p}, {"--ref-audio", p}, {"--ref-video", p}, {"--ref-image", oversize}, {"--ref-video", videoTestFile(t, "fake.mp4", "not video")}, {"--ref", videoTestFile(t, "empty.jpg", "")}, strings.Fields(strings.Repeat("--ref x ", 51)), {"--ref-video", "https://127.0.0.1/private"}, {"--ref-audio", "http://[::1]/x"}, {"--first-frame", "https://localhost./x"}, {"--ref-image", "https://a:b@public.example.org"}} {
		runVideoCLI(t, app, false, append([]string{"video", "generate", "--model", "seedance-2.5", "--prompt", "x", "--seconds", "5"}, flags...)...)
	}
	for _, tc := range []struct {
		model string
		flags []string
	}{
		{"seedance-2.0-fast", []string{"--seconds", "3"}},
		{"seedance-2.0-fast", []string{"--seconds", "16"}},
		{"kling-4.5", []string{"--seconds", "3"}},
		{"kling-4.5", []string{"--seconds", "46"}},
		{"kling-4.5", []string{"--seconds", "5", "--ref-image", "https://cdn.example.org/a.png"}},
		{"kling-4.5-ref", []string{"--seconds", "3"}},
		{"kling-4.5-ref", []string{"--seconds", "46"}},
		{"kling-4.5-ref", []string{"--seconds", "5", "--first-frame", "https://cdn.example.org/a.png"}},
	} {
		runVideoCLI(t, app, false, append([]string{"video", "generate", "--model", tc.model, "--prompt", "x"}, tc.flags...)...)
	}
	runVideoCLI(t, app, false, "video", "quote", "--model", "h3", "--prompt", "x", "--seconds", "5", "--first-frame", p, "--ref", p)
}

func TestSeedanceMixedModesNeverDispatch(t *testing.T) {
	app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("mixed media reached API")
		w.WriteHeader(400)
	})
	check := func(args ...string) {
		t.Helper()
		out := runVideoCLI(t, app, false, args...)
		for _, hint := range []string{"Seedance", "--first-frame", "--ref-image", "图1作为开场画面"} {
			if !strings.Contains(out, hint) {
				t.Fatalf("missing %s: %s", hint, out)
			}
		}
	}
	for _, model := range []string{"seedance-2.5", "seedance-2.5-portrait", "seedance-2.5-flash", "seedance-2.0", "seedance-2.0-fast", "seedance-2.0-mini"} {
		for _, flag := range []string{"--ref", "--ref-image", "--ref-audio", "--ref-video"} {
			check("video", "quote", "--model", model, "--seconds", "5", "--prompt", "x", "--first-frame", "start.png", flag, "ref")
		}
		file := videoTestFile(t, "mixed.json", fmt.Sprintf(`{"model":%q,"seconds":5,"prompt":"x","media":[{"type":"reference_voice","url":"https://cdn.example.org/a"},{"type":"last_frame","url":"https://cdn.example.org/l"}]}`, model))
		check("video", "generate", "--file", file)
	}
}

func TestCCVideoPublicMediaQuoteCreate(t *testing.T) {
	const cdn = "https://cdn.example.org/asset?token=opaque&v=1"
	pngBytes, err := base64.StdEncoding.DecodeString(minimalQuotePNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	img := videoTestFile(t, "start.png", string(pngBytes))
	for _, model := range []string{"seedance-2.5", "seedance-2.5-portrait"} {
		var quotes, creates int
		var quoted map[string]any
		app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["references"] != nil || body["first_frame"] != nil || body["last_frame"] != nil {
				t.Error("bad typed envelope")
			}
			media, _ := body["media"].([]any)
			roles := []string{"reference_image", "reference_image", "reference_voice"}
			if quotes > 0 {
				roles = append(roles, "reference_video")
			}
			if len(media) != len(roles) {
				t.Errorf("roles: %v", media)
				w.WriteHeader(400)
				return
			}
			for i, role := range roles {
				m := media[i].(map[string]any)
				if m["type"] != role || i > 0 && m["url"] != cdn || i == 0 && !strings.HasPrefix(m["url"].(string), "data:image/png;") {
					t.Errorf("bad %s: %v", role, m)
				}
			}
			switch r.URL.Path {
			case "/api/v1/cli/v1/video/jobs/quote":
				quoted = body
				quotes++
				fmt.Fprintf(w, `{"code":0,"data":{"pricing_revision":"roles-%d"}}`, len(media))
			case "/api/v1/cli/v1/video/jobs":
				creates++
				if body["quote_id"] != "roles-4" {
					t.Error("wrong quote variant")
				}
				if first := media[0].(map[string]any)["url"].(string); first != "data:image/png;base64,"+minimalQuotePNGBase64 {
					t.Errorf("submit did not preserve original reference image: %s", first)
				}
				slimBody, slimErr := lightweightVideoQuotePayload(body)
				if slimErr != nil || !reflect.DeepEqual(slimBody, quoted) {
					t.Errorf("quoted media changed: err=%v", slimErr)
				}
				fmt.Fprint(w, `{"code":0,"data":{"id":"job"}}`)
			default:
				t.Errorf("unexpected %s", r.URL.Path)
			}
		})
		args := []string{"--model", model, "--seconds", "5", "--prompt", "waves", "--ref-image", img, "--ref-image", cdn, "--ref-audio", cdn}
		runVideoCLI(t, app, true, append([]string{"video", "quote"}, args...)...)
		args = append(args, "--ref-video", cdn)
		runVideoCLI(t, app, true, append([]string{"video", "create"}, args...)...)
		if quotes != 2 || creates != 1 {
			t.Fatalf("quotes=%d creates=%d", quotes, creates)
		}
	}
}

func TestCCVideoMediaLimits(t *testing.T) {
	const cdn = "http://cdn.example.org/asset"
	payload := func(n int) map[string]any {
		return map[string]any{"model": "seedance-2.5", "prompt": strings.Repeat("镜", n)}
	}
	var all []videoReference
	for kind, n := range map[string]int{"image": 30, "audio": 10, "video": 10} {
		var refs []videoReference
		for range n {
			refs = append(refs, videoReference{kind, cdn})
		}
		all = append(all, refs...)
		if addVideoMedia(payload(1), "", "", append(refs, refs[0])) == nil {
			t.Error("over limit", kind)
		}
	}
	p := payload(15000)
	if err := addVideoMedia(p, "", "", all); err != nil || len(p["media"].([]any)) != 50 {
		t.Fatal(err)
	}
	if addVideoMedia(payload(15001), "", "", nil) == nil {
		t.Error("long prompt accepted")
	}
	if addVideoMedia(p, "", "", all[:1]) == nil {
		t.Error("typed media mixed with flags")
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	img := videoTestFile(t, "photo.jpg", jpgBuf.String())
	if err := addVideoMedia(payload(1), img, img, nil); err != nil {
		t.Fatal(err)
	}

	// kling-4.5: supports first/last frame (max 2) via flags OR 1-2 reference_image aliases via typed media, no mixing, no audio/video.
	k45 := func() map[string]any { return map[string]any{"model": "kling-4.5", "prompt": "waves"} }
	if err := addVideoMedia(k45(), cdn, cdn, nil); err != nil {
		t.Fatalf("kling-4.5 frames rejected: %v", err)
	}
	if addVideoMedia(k45(), "", "", []videoReference{{"image", cdn}}) == nil {
		t.Error("kling-4.5 accepted --ref-image flag (must use --first-frame/--last-frame or kling-4.5-ref)")
	}
	k45Alias := map[string]any{
		"model":  "kling-4.5",
		"prompt": "waves",
		"media": []any{
			map[string]any{"type": "reference_image", "url": cdn},
			map[string]any{"type": "reference_image", "url": cdn},
		},
	}
	if err := addVideoMedia(k45Alias, "", "", nil); err != nil {
		t.Fatalf("kling-4.5 2 typed reference_image aliases rejected: %v", err)
	}
	k45Mixed := map[string]any{
		"model":  "kling-4.5",
		"prompt": "waves",
		"media": []any{
			map[string]any{"type": "first_frame", "url": cdn},
			map[string]any{"type": "reference_image", "url": cdn},
		},
	}
	if addVideoMedia(k45Mixed, "", "", nil) == nil {
		t.Error("kling-4.5 accepted mixed frame + reference_image")
	}
	k45Three := map[string]any{
		"model":  "kling-4.5",
		"prompt": "waves",
		"media": []any{
			map[string]any{"type": "reference_image", "url": cdn},
			map[string]any{"type": "reference_image", "url": cdn},
			map[string]any{"type": "reference_image", "url": cdn},
		},
	}
	if addVideoMedia(k45Three, "", "", nil) == nil {
		t.Error("kling-4.5 accepted 3 images")
	}
	if addVideoMedia(k45(), "", "", []videoReference{{"audio", cdn}}) == nil {
		t.Error("kling-4.5 accepted audio")
	}
	if addVideoMedia(k45(), "", "", []videoReference{{"video", cdn}}) == nil {
		t.Error("kling-4.5 accepted video")
	}

	// kling-4.5-ref: no frames, up to 6 reference images, no audio/video.
	k45Ref := func() map[string]any { return map[string]any{"model": "kling-4.5-ref", "prompt": "waves"} }
	six := make([]videoReference, 6)
	for i := range six {
		six[i] = videoReference{"image", cdn}
	}
	pRef := k45Ref()
	if err := addVideoMedia(pRef, "", "", six); err != nil || len(pRef["media"].([]any)) != 6 {
		t.Fatalf("kling-4.5-ref 6 images failed: %v", err)
	}
	if addVideoMedia(k45Ref(), "", "", append(six, videoReference{"image", cdn})) == nil {
		t.Error("kling-4.5-ref accepted 7 images")
	}
	if addVideoMedia(k45Ref(), cdn, "", nil) == nil {
		t.Error("kling-4.5-ref accepted first_frame")
	}
	if addVideoMedia(k45Ref(), "", "", []videoReference{{"audio", cdn}}) == nil {
		t.Error("kling-4.5-ref accepted audio")
	}
	if addVideoMedia(k45Ref(), "", "", []videoReference{{"video", cdn}}) == nil {
		t.Error("kling-4.5-ref accepted video")
	}

	// Verify 4s and 45s quote dispatches succeed on kling-4.5 / kling-4.5-ref.
	for _, tc := range []struct {
		model, seconds string
	}{
		{"kling-4.5", "4"},
		{"kling-4.5", "45"},
		{"kling-4.5-ref", "45"},
	} {
		app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"code":0,"data":{"quote_id":"ok"}}`)
		})
		runVideoCLI(t, app, true, "video", "quote", "--model", tc.model, "--prompt", "waves", "--seconds", tc.seconds)
	}
}

func TestMuseVideoCLIMultimodalAndVideoMode(t *testing.T) {
	pngBytes, err := base64.StdEncoding.DecodeString(minimalQuotePNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	img := videoTestFile(t, "muse.png", string(pngBytes))
	vid := videoTestFile(t, "muse.mp4", "0000ftypisomtest")
	aud := videoTestFile(t, "muse.wav", "RIFF0000WAVEtest")
	pdf := videoTestFile(t, "muse.pdf", "%PDF-1.7\n1 0 obj\n<<>>\nendobj\n%%EOF\n")

	var quoteBody, createBody map[string]any
	app := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode %s: %v", r.URL.Path, err)
		}
		switch r.URL.Path {
		case "/api/v1/cli/v1/video/jobs/quote":
			quoteBody = body
			fmt.Fprint(w, `{"code":0,"data":{"quote_id":"`+strings.Repeat("b", 64)+`"}}`)
		case "/api/v1/cli/v1/video/jobs":
			createBody = body
			fmt.Fprint(w, `{"code":0,"data":{"id":"muse-job-1","status":"queued"}}`)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	})

	runVideoCLI(t, app, true,
		"video", "generate",
		"--model", "muse-video",
		"--prompt", "Edit @Video1 with @Image1 and @Audio1",
		"--seconds", "30",
		"--size", "21:9",
		"--ref-image", img,
		"--ref-video", vid,
		"--ref-audio", aud,
		"--ref-file", pdf,
		"--video-mode", "EDIT",
	)

	if quoteBody == nil || createBody == nil {
		t.Fatalf("expected quote and create requests, got quote=%v create=%v", quoteBody, createBody)
	}
	if createBody["seconds"] != float64(30) || createBody["size"] != "21:9" || createBody["video_mode"] != "edit" {
		t.Fatalf("unexpected create payload metadata: %v", createBody)
	}
	refs, _ := createBody["references"].([]any)
	if len(refs) != 4 {
		t.Fatalf("expected 4 ordered references, got %d", len(refs))
	}
	if !strings.HasPrefix(refs[3].(string), "data:application/pdf;base64,") {
		t.Fatalf("expected PDF data URL at index 3, got %v", refs[3])
	}
	quoteRefs, _ := quoteBody["references"].([]any)
	if len(quoteRefs) != 4 || quoteRefs[3] != "data:application/pdf;base64,"+minimalQuotePDFBase64 {
		t.Fatalf("expected lightweight PDF placeholder in quote, got %v", quoteRefs)
	}

	// Reject invalid Muse CLI invocations before hitting the API.
	failApp := newLegacyVideoTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid Muse request reached API: %s", r.URL.Path)
		w.WriteHeader(400)
	})
	for _, args := range [][]string{
		{"video", "quote", "--model", "muse-video", "--prompt", "x", "--seconds", "3"},
		{"video", "quote", "--model", "muse-video", "--prompt", "x", "--seconds", "31"},
		{"video", "quote", "--model", "muse-video", "--prompt", "x", "--first-frame", img},
		{"video", "quote", "--model", "muse-video", "--prompt", "x", "--ref-image", img, "--video-mode", "edit"},
		{"video", "quote", "--model", "muse-video", "--prompt", "x", "--ref-video", vid, "--video-mode", "loop"},
		{"video", "quote", "--model", "minimax/h3", "--prompt", "x", "--seconds", "5", "--ref-file", pdf},
		{"video", "quote", "--model", "minimax/h3", "--prompt", "x", "--seconds", "5", "--ref-video", vid, "--video-mode", "edit"},
	} {
		runVideoCLI(t, failApp, false, args...)
	}
}
