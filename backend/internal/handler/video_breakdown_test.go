package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoBreakdownHandlerPrivacy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Cleanup(func() {
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, files)
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-credential http://10.1.2.3/", 500)
	}))
	defer upstream.Close()
	cfg := &config.Config{VideoBreakdown: config.VideoBreakdownConfig{Enabled: true, PreprocessURL: upstream.URL, PreprocessAPIKey: "private-credential", MaxVideoBytes: 32, MaxDurationSeconds: 180, MaxConcurrent: 1, JobTTLMinutes: 1, DailyLimit: 1, PerMinuteLimit: 2, ProvidersJSON: `[{"id":"edge","driver":"local_mlx","adapter_tier":"native_av","enabled":true,"notes":"private-credential"}]`}}
	h := NewVideoBreakdownHandler(service.NewVideoBreakdownService(cfg, nil, nil, nil, nil, nil, nil))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		uid := int64(7)
		if c.GetHeader("X-Other") != "" {
			uid = 8
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: uid})
	})
	r.GET("/capabilities", h.Capabilities)
	r.POST("/jobs", h.Submit)
	r.GET("/jobs/:id", h.Get)
	r.GET("/jobs/:id/markdown", h.Markdown)
	r.GET("/jobs", h.List)
	call := func(path string, other bool, file string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		if file != "" {
			var b bytes.Buffer
			mw := multipart.NewWriter(&b)
			part, e := mw.CreateFormFile("file", "upload.mp4")
			require.NoError(t, e)
			_, e = fmt.Fprint(part, file)
			require.NoError(t, e)
			require.NoError(t, mw.Close())
			req = httptest.NewRequest("POST", path, &b)
			req.Header.Set("Content-Type", mw.FormDataContentType())
		}
		if other {
			req.Header.Set("X-Other", "true")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		for _, private := range []string{"private-credential", "10.1.2.3", upstream.URL, "base_url", "api_key"} {
			require.NotContains(t, w.Body.String(), private)
		}
		return w
	}
	require.Contains(t, call("/capabilities", false, "").Body.String(), `"edge"`)
	require.Equal(t, 413, call("/jobs", false, "0000ftypisom0123456789012345678901234567").Code)
	require.Equal(t, 400, call("/jobs", false, "not-a-video").Code)
	var malformed bytes.Buffer
	writer := multipart.NewWriter(&malformed)
	part, err := writer.CreateFormFile("file", "valid.mp4")
	require.NoError(t, err)
	_, err = fmt.Fprint(part, "0000ftypisom")
	require.NoError(t, err)
	require.NoError(t, writer.WriteField("unknown", "invalid tail"))
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, "/jobs", &malformed)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, 400, rec.Code)
	w := call("/jobs", false, "0000ftypisom")
	require.Equal(t, 200, w.Code, w.Body.String())
	var resp struct{ Data service.VideoBreakdownJob }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotEmpty(t, resp.Data.JobID)
	path := "/jobs/" + resp.Data.JobID
	require.Equal(t, 404, call(path, true, "").Code)
	require.Equal(t, 404, call(path+"/markdown", true, "").Code)
	require.NotContains(t, call("/jobs", true, "").Body.String(), resp.Data.JobID)
	require.Eventually(t, func() bool {
		j, e := h.svc.GetJob(t.Context(), 7, resp.Data.JobID)
		return e == nil && j.Status == "failed"
	}, 3*time.Second, 10*time.Millisecond)
	require.Contains(t, call(path, false, "").Body.String(), "preprocess_failed")
}
