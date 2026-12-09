package main

import (
	"bytes"
	"encoding/json"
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
