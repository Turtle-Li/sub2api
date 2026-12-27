package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const toolsPNG = "\x89PNG\r\n\x1a\nfixture"

type upscaleRunner struct {
	mediaToolsRunner
	scale int
}

func (*upscaleRunner) ToolAvailability(string) error { return nil }
func (u *upscaleRunner) Run(_ context.Context, _ int64, in service.MediaToolsInput) (*service.MediaToolsResult, error) {
	u.scale = in.Scale
	return &service.MediaToolsResult{Model: "Real-ESRGAN", InferMS: "123", OutputSize: "16x8", PNG: []byte(toolsPNG), Quota: service.MediaToolsAllowance{Remaining: 9, Limit: 10}}, nil
}

func TestMediaToolsUpscaleMultipartAndHeaders(t *testing.T) {
	u := &upscaleRunner{}
	h := &MediaToolsHandler{svc: u, imageLimit: 1024}
	r := studioTestRouter()
	r.POST("/upscale", h.Upscale)
	for _, bad := range []string{"", "1", "3", "02", "4x"} {
		require.Equal(t, 400, toolsRequest(t, r, "/upscale", map[string]string{"image": toolsPNG, "scale": bad}).Code)
	}
	require.Zero(t, u.scale)
	for _, scale := range []string{"2", "4"} {
		fields := map[string]string{"image": toolsPNG}
		if scale == "4" {
			fields["scale"] = scale
		}
		got := toolsRequest(t, r, "/upscale", fields)
		require.Equal(t, 200, got.Code)
		require.Equal(t, scale, fmt.Sprint(u.scale))
		require.Equal(t, "image/png", got.Header().Get("Content-Type"))
		require.Equal(t, toolsPNG, got.Body.String())
		for key, value := range map[string]string{"Scale": scale, "Model": "Real-ESRGAN", "Infer-Ms": "123", "Output-Size": "16x8", "Quota-Remaining": "9", "Quota-Limit": "10"} {
			name := "X-Media-Tools-" + key
			require.Equal(t, value, got.Header().Get(name))
			require.Contains(t, got.Header().Get("Access-Control-Expose-Headers"), name)
		}
	}
}

func toolsRouter(t *testing.T, upstream http.HandlerFunc) *gin.Engine {
	srv := httptest.NewServer(upstream)
	t.Cleanup(srv.Close)
	cfg := &config.Config{MediaTools: config.MediaToolsConfig{BaseURL: srv.URL, Enabled: true, APIKey: "private-token", MaxConcurrent: 1, MaxQueue: 6, RequestTimeoutSeconds: 4, ImageDailyLimit: 20, STTDailyLimit: 10, PerMinuteLimit: 6, MaxImageBytes: 32, MaxAudioBytes: 64}}
	h := NewMediaToolsHandler(service.NewMediaToolsService(cfg, nil), cfg)
	r := gin.New()
	r.Use(middleware.RequestBodyLimit(h.BodyLimit()), func(c *gin.Context) {
		if c.Request.Header.Get("Test-Auth") != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 23})
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 14, UserID: 23})
		}
	})
	r.GET("/quota", h.Quota)
	r.POST("/remove-bg", h.RemoveBG)
	r.POST("/inpaint", h.Inpaint)
	r.POST("/face-restore", h.FaceRestore)
	r.POST("/transcribe", h.Transcribe)
	r.POST("/v1/audio/transcriptions", h.OpenAITranscribe)
	return r
}
func toolsRequest(t *testing.T, r http.Handler, path string, fields map[string]string, granularities ...string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, v := range fields {
		switch name {
		case "file", "image", "mask":
			part, err := w.CreateFormFile(name, "private-name")
			require.NoError(t, err)
			_, err = part.Write([]byte(v))
			require.NoError(t, err)
		default:
			require.NoError(t, w.WriteField(name, v))
		}
	}
	for _, g := range granularities {
		require.NoError(t, w.WriteField("timestamp_granularities[]", g))
	}
	require.NoError(t, w.Close())
	method := "POST"
	if path == "/quota" {
		method = "GET"
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Test-Auth", "yes")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestMediaToolsTimestampGranularities(t *testing.T) {
	for _, tc := range []struct {
		values []string
		words  string
		status int
	}{
		{[]string{"word", "segment"}, "true", 200}, {[]string{"segment", "word"}, "true", 200},
		{[]string{"segment"}, "false", 200}, {[]string{"foo"}, "", 400},
		{[]string{"word", "word", "segment"}, "", 400},
	} {
		r := toolsRouter(t, func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("word_timestamps") != tc.words {
				t.Error("incorrect word_timestamps")
			}
			_, _ = fmt.Fprint(w, `{"model":"MLX Whisper large-v3-turbo","language":"zh","text":"ok"}`)
		})
		fields := map[string]string{"file": "ID3music", "word_timestamps": "false"}
		rec := toolsRequest(t, r, "/v1/audio/transcriptions", fields, tc.values...)
		require.Equal(t, tc.status, rec.Code, rec.Body.String())
		require.Equal(t, 400, toolsRequest(t, r, "/transcribe", fields, tc.values...).Code)
	}
}

func TestMediaToolsImages(t *testing.T) {
	r := toolsRouter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer private-token" || r.Header.Get("Test-Auth") != "" {
			t.Error("wrong forwarded headers")
		}
		if err := r.ParseMultipartForm(1024); err != nil {
			t.Error(err)
			return
		}
		if f := r.MultipartForm.File["image"]; len(f) != 1 || f[0].Filename != "image.png" {
			t.Error("missing image or filename leaked")
		}
		switch r.URL.Path {
		case "/api/face-restore":
			if r.FormValue("weight") != "0.4" {
				t.Error("weight")
			}
			w.Header().Set("X-Faces", "2")
		case "/api/inpaint":
			if len(r.MultipartForm.File["mask"]) != 1 {
				t.Error("mask")
			}
		case "/api/remove-bg":
		default:
			t.Error("unexpected path")
		}
		w.Header().Set("X-Model", "restorer-v1")
		w.Header().Set("X-Infer-Ms", "22.5")
		w.Header().Set("X-Output-Size", "640x480")
		w.Header().Set("X-Private", "private-token")
		_, _ = w.Write([]byte(toolsPNG))
	})
	for i, tool := range []string{"remove-bg", "inpaint", "face-restore"} {
		fields := map[string]string{"image": toolsPNG}
		if i == 1 {
			fields["mask"] = toolsPNG
		}
		if i == 2 {
			fields["weight"] = "0.4"
		}
		rec := toolsRequest(t, r, "/"+tool, fields)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.Equal(t, toolsPNG, rec.Body.String())
		require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
		require.Empty(t, rec.Header().Get("X-Private"))
		for k, v := range map[string]string{"Model": "restorer-v1", "Infer-Ms": "22.5", "Output-Size": "640x480", "Quota-Remaining": fmt.Sprint(19 - i), "Quota-Limit": "20", "Faces": map[bool]string{true: "2"}[i == 2]} {
			name := "X-Media-Tools-" + k
			require.Equal(t, v, rec.Header().Get(name))
			require.Contains(t, rec.Header().Get("Access-Control-Expose-Headers"), name)
		}
	}
	q := toolsRequest(t, r, "/quota", nil)
	require.Contains(t, q.Body.String(), `"used":3`)
	require.Contains(t, q.Body.String(), `"engines":["whisper","sensevoice"]`)
}

func TestMediaToolsTranscriptionFormatsAndSharedQuota(t *testing.T) {
	r := toolsRouter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/transcribe" || r.FormValue("language") != "zh" || r.FormValue("word_timestamps") != "true" || len(r.MultipartForm.File["file"]) != 1 {
			t.Error("wrong transcription body")
		}
		engine := r.FormValue("engine")
		if engine != "sensevoice" && engine != "whisper" {
			t.Error("bad engine")
		}
		_, _ = fmt.Fprintf(w, `{"model":"%s","language":"zh","duration_s":2.5,"infer_ms":30,"rtf":0.012,"text":"你好","segments":[{"id":1,"start":0,"end":2,"text":"你好","words":[{"word":"你好","start":0,"end":2}],"debug":"private-token"}],"srt":"字幕","url":"private-token"}`, engine)
	})
	fields := map[string]string{"file": "ID3music", "language": "zh", "engine": "sensevoice", "word_timestamps": "true"}
	rec := toolsRequest(t, r, "/transcribe", fields)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"model":"sensevoice"`)
	require.Contains(t, rec.Body.String(), `"remaining":9`)
	require.Contains(t, rec.Body.String(), `"words"`)
	require.NotContains(t, rec.Body.String(), "private-token")
	delete(fields, "engine")
	for i, f := range []string{"json", "text", "srt", "verbose_json"} {
		fields["response_format"] = f
		if i == 2 {
			fields["model"] = "sensevoice-free"
		}
		rec = toolsRequest(t, r, "/v1/audio/transcriptions", fields)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.Equal(t, fmt.Sprint(8-i), rec.Header().Get("X-Media-Tools-Quota-Remaining"))
		require.NotContains(t, rec.Body.String(), "private-token")
		switch f {
		case "json":
			require.JSONEq(t, `{"text":"你好"}`, rec.Body.String())
		case "text":
			require.Equal(t, "你好", rec.Body.String())
		case "srt":
			require.Equal(t, "字幕", rec.Body.String())
		case "verbose_json":
			require.Contains(t, rec.Body.String(), `"duration":2.5`)
			require.Contains(t, rec.Body.String(), `"segments"`)
		}
	}
}

func TestMediaToolsRejectAndRedact(t *testing.T) {
	r := toolsRouter(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-token traceback https://example.invalid", http.StatusServiceUnavailable)
	})
	for _, tc := range []struct {
		path   string
		data   map[string]string
		status int
	}{
		{"/remove-bg", map[string]string{"image": strings.Repeat("x", 33)}, 413}, {"/inpaint", map[string]string{"image": toolsPNG}, 400}, {"/face-restore", map[string]string{"image": toolsPNG, "weight": "NaN"}, 400}, {"/transcribe", map[string]string{"file": "fLaC", "word_timestamps": "bad"}, 400}, {"/v1/audio/transcriptions", map[string]string{"file": "fLaC", "model": "paid"}, 400}, {"/v1/audio/transcriptions", map[string]string{"file": "fLaC", "response_format": "xml"}, 400}, {"/remove-bg", map[string]string{"image": toolsPNG}, 503}, {"/v1/audio/transcriptions", map[string]string{"file": "fLaC"}, 503},
	} {
		rec := toolsRequest(t, r, tc.path, tc.data)
		require.Equal(t, tc.status, rec.Code)
		require.True(t, json.Valid(rec.Body.Bytes()))
		require.Contains(t, rec.Body.String(), "media_tools_")
		require.NotContains(t, rec.Body.String(), "private-token")
		require.NotContains(t, rec.Body.String(), "traceback")
		require.NotContains(t, rec.Body.String(), "https://")
	}
	q := toolsRequest(t, r, "/quota", nil)
	require.Equal(t, 2, strings.Count(q.Body.String(), `"used":0`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/quota", nil))
	require.Equal(t, 401, rec.Code)
}
