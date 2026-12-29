package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/stretchr/testify/require"
)

func TestGalleryRenderHMACAndBody(t *testing.T) {
	srv := newRenderServer("render-test", 1, 1, 30*time.Second, "")
	img, err := os.ReadFile("../../internal/canvasrender/assets/ttapi_gallery_wm_main.png")
	require.NoError(t, err)
	digest := fmt.Sprintf("%x", sha256.Sum256(img))
	call := func(body []byte, kind string, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/gallery?kind="+kind, bytes.NewReader(body))
		if signed {
			ts, sig := canvasrender.SignPayload(srv.secret, time.Now(), canvasrender.GalleryPayload("image", digest))
			r.Header.Set(canvasrender.HeaderTimestamp, ts)
			r.Header.Set(canvasrender.HeaderSignature, sig)
			r.Header.Set(canvasrender.GalleryDigestHeader, digest)
		}
		w := httptest.NewRecorder()
		srv.routes().ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, call(img, "image", false).Code)
	require.Equal(t, 401, call(img, "video", true).Code)
	require.Equal(t, 400, call(img[:10], "image", true).Code)
	if srv.ffmpegBin == "" || srv.ffprobeBin == "" {
		t.Skip("FFmpeg unavailable")
	}
	w := call(img, "image", true)
	require.Equal(t, 200, w.Code, w.Body.String())
	_, params, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	require.NoError(t, err)
	mr := multipart.NewReader(w.Body, params["boundary"])
	p, err := mr.NextPart()
	require.NoError(t, err)
	require.Equal(t, "public.webp", p.FileName())
	data, err := io.ReadAll(p)
	require.NoError(t, err)
	require.Contains(t, string(data[:16]), "WEBP")
	_, err = mr.NextPart()
	require.ErrorIs(t, err, io.EOF)
}
