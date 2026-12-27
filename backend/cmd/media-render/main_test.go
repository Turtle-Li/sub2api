package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/stretchr/testify/require"
)

func TestMediaRenderHealthAndHMACAuth(t *testing.T) {
	srv := newRenderServer("render-secret-xyz", 1, 2, 30*time.Second, "")
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var health map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&health))
	require.Equal(t, float64(1), health["total_slots"])

	// Unsigned render request must be rejected with 401.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("spec", `{"job_id":"j1","clips":[]}`)
	require.NoError(t, mw.Close())

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/render", &body)
	require.NoError(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	badResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = badResp.Body.Close() }()
	require.Equal(t, http.StatusUnauthorized, badResp.StatusCode)

	// Properly signed empty plan gets past HMAC auth and fails plan validation with 422.
	spec := []byte(`{"job_id":"j2","clips":[]}`)
	var body2 bytes.Buffer
	mw2 := multipart.NewWriter(&body2)
	_ = mw2.WriteField("spec", string(spec))
	require.NoError(t, mw2.Close())
	req2, err := http.NewRequest(http.MethodPost, ts.URL+"/render", &body2)
	require.NoError(t, err)
	req2.Header.Set("Content-Type", mw2.FormDataContentType())
	tStamp, sig := canvasrender.SignPayload("render-secret-xyz", time.Now(), spec)
	req2.Header.Set(canvasrender.HeaderTimestamp, tStamp)
	req2.Header.Set(canvasrender.HeaderSignature, sig)

	resp2, err := http.DefaultClient.Do(req2)
	require.NoError(t, err)
	defer func() { _ = resp2.Body.Close() }()
	require.Equal(t, http.StatusUnprocessableEntity, resp2.StatusCode)
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetReadDeadline(d time.Time) error {
	w.deadlines = append(w.deadlines, d)
	return nil
}

func TestMediaRenderOversizedUpload(t *testing.T) {
	s := newRenderServer("test", 1, 1, time.Second, "")
	t.Run("reject before waiting for a slot", func(t *testing.T) {
		s.sem <- struct{}{}
		defer func() { <-s.sem }()
		r := httptest.NewRequest(http.MethodPost, "/render", nil)
		r.ContentLength = defaultMaxUploadBytes + 1
		w := httptest.NewRecorder()
		s.handleRender(w, r)
		require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	})
	for _, field := range []string{"header", "spec", "file"} {
		t.Run(field, func(t *testing.T) {
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			p, err := mw.CreateFormFile(field, "asset.mp4")
			require.NoError(t, err)
			limit := int64(body.Len() + 1)
			if field == "header" {
				limit = 5
			}
			_, err = io.WriteString(p, "oversized")
			require.NoError(t, err)
			require.NoError(t, mw.Close())
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			r := httptest.NewRequest(http.MethodPost, "/render", &body)
			r.ContentLength = -1
			r.Header.Set("Content-Type", mw.FormDataContentType())
			// Simulate the streaming limit with a tiny body.
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			s.handleRender(w, r)
			require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
			require.Empty(t, s.sem)
			require.NotEmpty(t, w.deadlines)
			require.True(t, w.deadlines[0].After(time.Now()))
			require.True(t, w.deadlines[len(w.deadlines)-1].IsZero())
		})
	}
}
