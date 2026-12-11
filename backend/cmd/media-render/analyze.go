package main

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
)

func (s *renderServer) handleAnalyzeAudio(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.secret == "" {
		http.Error(w, "render secret not configured", http.StatusServiceUnavailable)
		return
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		http.Error(w, "render worker busy", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, canvasrender.MaxAudioAnalysisBytes+(1<<16))
	var src io.Reader = r.Body
	var ext string
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType == "multipart/form-data" {
		reader, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "invalid multipart", http.StatusBadRequest)
			return
		}
		part, err := reader.NextPart()
		if err != nil || part.FormName() != "file" {
			http.Error(w, "expected file part", http.StatusBadRequest)
			return
		}
		defer func() { _ = part.Close() }()
		src = part
		ext = filepath.Ext(part.FileName())
	}
	data, err := io.ReadAll(io.LimitReader(src, canvasrender.MaxAudioAnalysisBytes+1))
	if err != nil || len(data) > canvasrender.MaxAudioAnalysisBytes {
		http.Error(w, "audio too large or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	if !canvasrender.VerifyPayload(s.secret, r.Header.Get(canvasrender.HeaderTimestamp), r.Header.Get(canvasrender.HeaderSignature), data, time.Now()) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	a, err := canvasrender.AnalyzeAudioBytes(ctx, data, ext)
	if err != nil {
		http.Error(w, "could not analyze audio", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(a)
}
