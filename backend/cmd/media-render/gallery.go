package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
)

func (s *renderServer) handleGallery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	kind, digest := r.URL.Query().Get("kind"), r.Header.Get(canvasrender.GalleryDigestHeader)
	if !canvasrender.VerifyPayload(s.secret, r.Header.Get(canvasrender.HeaderTimestamp), r.Header.Get(canvasrender.HeaderSignature), canvasrender.GalleryPayload(kind, digest), time.Now()) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if kind != "image" && kind != "video" {
		http.Error(w, "invalid media", http.StatusBadRequest)
		return
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-r.Context().Done():
		return
	case <-time.After(15 * time.Second):
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	dir, err := os.MkdirTemp("", "gallery-render-*")
	if err != nil {
		http.Error(w, "workspace unavailable", http.StatusInternalServerError)
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	src := filepath.Join(dir, "source")
	f, err := os.Create(src)
	if err != nil {
		http.Error(w, "workspace unavailable", http.StatusInternalServerError)
		return
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, canvasrender.GalleryMaxBytes))
	closeErr := f.Close()
	if err != nil || closeErr != nil || hex.EncodeToString(h.Sum(nil)) != digest {
		http.Error(w, "invalid media", http.StatusBadRequest)
		return
	}
	result, err := canvasrender.RenderGalleryMedia(ctx, dir, src, kind, canvasrender.ExecuteOptions{FFmpegBin: s.ffmpegBin, FFprobeBin: s.ffprobeBin, Threads: s.threads, Timeout: s.timeout})
	if err != nil {
		http.Error(w, "render failed", http.StatusUnprocessableEntity)
		return
	}
	out := multipart.NewWriter(w)
	w.Header().Set("Content-Type", out.FormDataContentType())
	w.Header().Set(canvasrender.HeaderDurationMS, strconv.FormatInt(result.DurationMS, 10))
	w.Header().Set("X-Gallery-Width", strconv.Itoa(result.Width))
	w.Header().Set("X-Gallery-Height", strconv.Itoa(result.Height))
	for _, p := range []string{result.Media, result.Poster} {
		if p == "" {
			continue
		}
		file, err := os.Open(p)
		if err != nil {
			return
		}
		part, err := out.CreateFormFile("file", filepath.Base(p))
		if err == nil {
			_, err = io.Copy(part, file)
		}
		_ = file.Close()
		if err != nil {
			return
		}
	}
	_ = out.Close()
}
