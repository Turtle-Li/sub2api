package shanghaidelivery

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "studio/prod/upscaled/job/cust/00.png"

func TestReconcileCommittedCOSObjectAfterConnectionLossAndRestart(t *testing.T) {
	var puts atomic.Int32
	var saved atomic.Bool
	var digest atomic.Value
	body := makePNG(t, 8, 16)
	cos := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+testKey {
			t.Error("COS path changed")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodPut:
			puts.Add(1)
			data, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(data, body) || r.Header.Get("X-Cos-Forbid-Overwrite") != "true" || r.Header.Get("Content-MD5") == "" {
				t.Error("COS payload or the integrity headers changed")
			}
			digest.Store(r.Header.Get("X-Cos-Meta-Sub2-Sha256"))
			saved.Store(true)
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				t.Error("test server response writer cannot be hijacked")
				return
			}
			conn, _, err := hijacker.Hijack()
			if err == nil {
				_ = conn.Close() // COS committed, but the PUT response never arrived.
			}
		case http.MethodHead:
			if !saved.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Header().Set("Content-Type", "image/png")
			sum, _ := digest.Load().(string)
			w.Header().Set("X-Cos-Meta-Sub2-Sha256", sum)
		}
	}))
	defer cos.Close()
	root := t.TempDir()
	newSpool := func() *Server {
		return &Server{Root: root, Controller: netip.MustParseAddr("100.64.0.2"), COSHost: cos.Listener.Addr().String(), ObjectPrefix: "studio/prod", HTTP: cos.Client()}
	}
	ctl := newSpool().Control()
	p := "/v1/slots/" + SlotID(testKey)
	call(t, ctl, http.MethodPut, p+"/data", body, http.StatusOK)
	url := cos.URL + "/" + testKey + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=fake"
	input := jsonBytes(t, Publish{PutURL: url, HeadURL: url})
	call(t, ctl, http.MethodPost, p+"/publish", input, http.StatusBadGateway)
	ctl = newSpool().Control()
	resp := call(t, ctl, http.MethodPost, p+"/publish", input, http.StatusOK)
	var recovered Slot
	if err := json.Unmarshal(resp, &recovered); err != nil || !recovered.Published || recovered.Image == nil || recovered.Image.SHA256 != sha(body) {
		t.Fatalf("invalid recovered slot: %+v, %v", recovered, err)
	}
	if puts.Load() != 1 {
		t.Fatalf("second request repeated the same COS PUT: got %d puts", puts.Load())
	}
	preview := call(t, ctl, http.MethodGet, p+"/thumbnail", nil, http.StatusOK)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(preview))
	if err != nil || format != "jpeg" || cfg.Width != 8 || cfg.Height != 16 {
		t.Fatalf("thumbnail did not retain the expected aspect: %+v %s %v", cfg, format, err)
	}
	call(t, ctl, http.MethodDelete, p, nil, http.StatusNoContent)
	resp = call(t, ctl, http.MethodGet, p, nil, http.StatusOK)
	if err := json.Unmarshal(resp, &recovered); err != nil || bytes.Contains(resp, []byte("image")) {
		t.Fatal("acknowledgement left staged image on disk")
	}
}

func TestExpiredMiniTicketDoesNotClearTheAttemptFence(t *testing.T) {
	s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2"), IngressURL: "https://private.ts.net:18488"}
	ctl := s.Control()
	id := SlotID(testKey)
	p := "/v1/slots/" + id
	call(t, ctl, http.MethodPost, p+"/prepare", jsonBytes(t, Prepare{Width: 8, Height: 16}), http.StatusOK)
	dir := filepath.Join(s.Root, id)
	prepared, err := readTicket(dir)
	if err != nil {
		t.Fatal(err)
	}
	prepared.Expires = time.Now().Add(-time.Minute)
	if err := writeState(dir, "ticket", prepared); err != nil {
		t.Fatal(err)
	}
	call(t, ctl, http.MethodPost, p+"/cloud", nil, http.StatusConflict)
	call(t, ctl, http.MethodPost, p+"/prepare", jsonBytes(t, Prepare{Width: 8, Height: 16}), http.StatusConflict)
	job := MiniJob{ID: "aaee866b-1475-4980-aafb-5fc6351d3e18"}
	call(t, ctl, http.MethodPut, p+"/mini-job", jsonBytes(t, job), http.StatusNoContent)
	call(t, ctl, http.MethodPut, p+"/data?mini_job_id=other", makePNG(t, 8, 16), http.StatusConflict)
	call(t, ctl, http.MethodPut, p+"/data?mini_job_id="+job.ID, makePNG(t, 16, 8), http.StatusUnprocessableEntity)
	call(t, ctl, http.MethodPut, p+"/data?mini_job_id="+job.ID, makePNG(t, 8, 16), http.StatusOK)
	call(t, ctl, http.MethodPut, p+"/mini-failed", jsonBytes(t, job), http.StatusConflict)
	call(t, ctl, http.MethodPost, p+"/cloud", nil, http.StatusConflict)
}

func TestScopedMiniGrantValidatesDimensionsAndDoesNotReplaceStagedResult(t *testing.T) {
	s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2"), IngressURL: "https://private.ts.net:18488"}
	ctl := s.Control()
	id := SlotID(testKey)
	p := "/v1/slots/" + id
	prep := jsonBytes(t, Prepare{Width: 8, Height: 16})
	var grant Grant
	if err := json.Unmarshal(call(t, ctl, http.MethodPost, p+"/prepare", prep, http.StatusOK), &grant); err != nil {
		t.Fatal(err)
	}
	call(t, ctl, http.MethodPost, p+"/prepare", prep, http.StatusConflict)
	call(t, s.Ingress(), http.MethodPut, s.IngressURL+"/v1/incoming/"+id+"?ticket=bad", makePNG(t, 8, 16), http.StatusForbidden)
	call(t, s.Ingress(), http.MethodPut, grant.URL, makePNG(t, 16, 8), http.StatusUnprocessableEntity)
	body := makePNG(t, 8, 16)
	call(t, s.Ingress(), http.MethodPut, grant.URL, body, http.StatusOK)
	call(t, s.Ingress(), http.MethodPut, grant.URL, makePNG(t, 16, 8), http.StatusOK)
	call(t, ctl, http.MethodDelete, p, nil, http.StatusConflict)
	resp := call(t, ctl, http.MethodGet, p, nil, http.StatusOK)
	var got Slot
	if err := json.Unmarshal(resp, &got); err != nil || got.Image == nil || got.Image.SHA256 != sha(body) {
		t.Fatal("valid staged bytes were not recoverable through an authorized receipt")
	}
}

func TestRejectedControlPeerAndForeignCOSDestination(t *testing.T) {
	s := &Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2"), COSHost: "cos.example.com", ObjectPrefix: "studio/prod"}
	ctl := s.Control()
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.RemoteAddr = "100.64.0.3:5000"
	r.Header.Set("X-Forwarded-For", "100.64.0.2")
	w := httptest.NewRecorder()
	ctl.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal("another Tailnet peer could use the control plane")
	}
	p := "/v1/slots/" + SlotID(testKey)
	call(t, ctl, http.MethodPut, p+"/data", makePNG(t, 8, 16), http.StatusOK)
	bad := "https://foreign.example.com/" + testKey + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=fake"
	call(t, ctl, http.MethodPost, p+"/publish", jsonBytes(t, Publish{PutURL: bad, HeadURL: bad}), http.StatusBadRequest)
}

func call(t *testing.T, handler http.Handler, verb, path string, payload []byte, status int) []byte {
	t.Helper()
	r := httptest.NewRequest(verb, path, bytes.NewReader(payload))
	r.RemoteAddr = "100.64.0.2:1234"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got status %d, want %d", verb, r.URL.Path, w.Code, status)
	}
	return w.Body.Bytes()
}

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jsonBytes(t *testing.T, input any) []byte {
	t.Helper()
	b, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sha(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func TestRelayObjectUploadsToCOSAndCleansTempFile(t *testing.T) {
	root := t.TempDir()
	videoPayload := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41-video-body")
	const key = "studio/prod/video-studio/u1/job-1/video.mp4"
	var (
		gotPath string
		gotBody []byte
		gotCT   string
		gotSHA  string
		gotMD5  string
	)
	cos := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		gotSHA = r.Header.Get("X-Cos-Meta-Sub2-Sha256")
		gotMD5 = r.Header.Get("Content-MD5")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer cos.Close()

	cosHost := strings.TrimPrefix(cos.URL, "https://")
	s := &Server{
		Root:         root,
		Controller:   netip.MustParseAddr("100.64.0.2"),
		COSHost:      cosHost,
		ObjectPrefix: "studio/prod",
		HTTP:         cos.Client(),
	}
	ctl := s.Control()
	putURL := cos.URL + "/" + key + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=180&X-Amz-Signature=sig"
	req := httptest.NewRequest(http.MethodPut, "/v1/objects/"+ObjectID(key), bytes.NewReader(videoPayload))
	req.RemoteAddr = "100.64.0.2:1234"
	req.Header.Set("Content-Type", "video/mp4")
	req.Header.Set(ObjectPutHeader, putURL)
	w := httptest.NewRecorder()
	ctl.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("relayObject status=%d want 200", w.Code)
	}
	var receipt ObjectReceipt
	if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
		t.Fatalf("decode receipt: %v", err)
	}
	if receipt.Bytes != int64(len(videoPayload)) || receipt.SHA256 != sha(videoPayload) || receipt.ContentType != "video/mp4" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	if gotPath != "/"+key || !bytes.Equal(gotBody, videoPayload) || gotCT != "video/mp4" || gotSHA != sha(videoPayload) || gotMD5 == "" {
		t.Fatalf("unexpected COS PUT: path=%s ct=%s sha=%s md5=%s bodyLen=%d", gotPath, gotCT, gotSHA, gotMD5, len(gotBody))
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected spool root clean after relay, got %d entries (err=%v)", len(entries), err)
	}
}

func TestRelayObjectRejectsBadPrefixMIMEAndForeignHost(t *testing.T) {
	s := &Server{
		Root:         t.TempDir(),
		Controller:   netip.MustParseAddr("100.64.0.2"),
		COSHost:      "cos.example.com",
		ObjectPrefix: "studio/prod",
	}
	ctl := s.Control()
	for _, tc := range []struct {
		name   string
		key    string
		url    string
		mime   string
		status int
	}{
		{
			name:   "outside prefix forbidden on object endpoint",
			key:    "other/job/00.png",
			url:    "https://cos.example.com/other/job/00.png?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=sig",
			mime:   "image/png",
			status: http.StatusBadRequest,
		},
		{
			name:   "sibling prefix forbidden on object endpoint",
			key:    "studio/prod-other/job/00.png",
			url:    "https://cos.example.com/studio/prod-other/job/00.png?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=sig",
			mime:   "image/png",
			status: http.StatusBadRequest,
		},
		{
			name:   "foreign host rejected",
			key:    "studio/prod/cc-private/inputs/j1/0",
			url:    "https://evil.example.com/studio/prod/cc-private/inputs/j1/0?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=sig",
			mime:   "video/mp4",
			status: http.StatusBadRequest,
		},
		{
			name:   "malformed mime rejected",
			key:    "studio/prod/cc-private/inputs/j1/0",
			url:    "https://cos.example.com/studio/prod/cc-private/inputs/j1/0?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=sig",
			mime:   "not-a-mime",
			status: http.StatusUnsupportedMediaType,
		},
		{
			name:   "empty mime rejected",
			key:    "studio/prod/cc-private/inputs/j1/0",
			url:    "https://cos.example.com/studio/prod/cc-private/inputs/j1/0?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=sig",
			mime:   "",
			status: http.StatusUnsupportedMediaType,
		},
		{
			name:   "long presign ttl rejected",
			key:    "studio/prod/cc-private/inputs/j1/0",
			url:    "https://cos.example.com/studio/prod/cc-private/inputs/j1/0?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=900&X-Amz-Signature=sig",
			mime:   "audio/mpeg",
			status: http.StatusBadRequest,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/v1/objects/"+ObjectID(tc.key), bytes.NewReader([]byte("payload")))
			req.RemoteAddr = "100.64.0.2:1234"
			req.Header.Set("Content-Type", tc.mime)
			req.Header.Set(ObjectPutHeader, tc.url)
			w := httptest.NewRecorder()
			ctl.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("got %d want %d", w.Code, tc.status)
			}
		})
	}
}

func TestAllowedObjectKeySubprefixes(t *testing.T) {
	for _, key := range []string{
		"studio/prod/video-studio/u1/job-1/video.mp4",
		"studio/prod/cc-private/inputs/j1/0",
		"studio/prod/canvas-audio/1/asset.mp3",
		"studio/prod/canvas-bgm-spare/tech-launch/take.mp3",
		"studio/prod/canvas-exports/1/export.mp4",
		"studio/prod/upscaled/job/00.png",
		"studio/prod/digital-human-staging/u89/job-1/plate_video_abc.mp4",
		"studio/prod/digital-assets/personal/u89/asset-1/main.mp4",
		"studio/prod/future-lane/any-object.bin",
	} {
		if !AllowedObjectKey("studio/prod", key) {
			t.Fatalf("expected %q to be allowed", key)
		}
	}
	for _, key := range []string{
		"studio/prod",
		"studio/prod/",
		"studio/prod-other/job/00.png",
		"../upscaled/job/00.png",
		"other/upscaled/job/00.png",
		"studio/prod/upscaled/../other/job/00.png",
		"/studio/prod/upscaled/job/00.png",
		" studio/prod/upscaled/job/00.png",
		"studio/prod/upscaled/job/00.png ",
		`studio/prod/upscaled/job\other/00.png`,
		"studio/prod/upscaled/job/00?.png",
		"studio/prod/upscaled/job/00\x00.png",
		"studio/prod/upscaled/",
		"studio/prod/upscaled//job/00.png",
	} {
		if AllowedObjectKey("studio/prod", key) {
			t.Fatalf("expected %q to be rejected", key)
		}
	}

	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"video/mp4", "video/mp4", true},
		{"Audio/M4A; charset=utf-8", "audio/m4a", true},
		{"audio/x-m4a", "audio/x-m4a", true},
		{"application/pdf", "application/pdf", true},
		{"application/octet-stream", "application/octet-stream", true},
		{"", "", false},
		{"not-a-mime", "", false},
		{"video/", "", false},
		{"/mp4", "", false},
		{"video/mp4\r\nX-Injected: 1", "", false},
	} {
		got, ok := AllowedObjectMIME(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("AllowedObjectMIME(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}

	srv := &Server{COSHost: "cos.example.com", ObjectPrefix: "studio/prod"}
	for _, rawPath := range []string{
		"/%20studio/prod/upscaled/job/00.png",
		"/studio/prod/upscaled/job%5Cother/00.png",
		"/studio/prod/upscaled/job/00%3F.png",
	} {
		rawURL := "https://cos.example.com" + rawPath + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=sig"
		if _, ok := srv.objectDestination(rawURL, ObjectID(strings.TrimPrefix(rawPath, "/"))); ok {
			t.Fatalf("expected objectDestination to reject non-canonical path %q", rawPath)
		}
	}
}

func TestRelayObjectVideoLimitAndTimeout(t *testing.T) {
	if MaxObjectBytes != 300_000_000 || MaxImage != 48<<20 {
		t.Fatal("unexpected object or image cap")
	}
	for n, want := range map[int64]time.Duration{1: 90 * time.Second, 100_000_000: 90 * time.Second, 200_000_000: 135 * time.Second, 300_000_000: 180 * time.Second, 400_000_000: 180 * time.Second} {
		if got := ObjectPutTimeoutForSize(n); got != want {
			t.Errorf("size %d: %v", n, got)
		}
	}
}
