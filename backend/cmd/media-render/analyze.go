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
		http.Error(w, "method not allowed", 405)
		return
	}
	if s.secret == "" {
		http.Error(w, "render secret not configured", 503)
		return
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		http.Error(w, "render worker busy", 503)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, canvasrender.MaxAudioAnalysisBytes+(1<<16))
	var src io.Reader = r.Body
	var ext string
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType == "multipart/form-data" {
		reader, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "invalid multipart", 400)
			return
		}
		part, err := reader.NextPart()
		if err != nil || part.FormName() != "file" {
			http.Error(w, "expected file part", 400)
			return
		}
		defer part.Close()
		src = part
		ext = filepath.Ext(part.FileName())
	}
	data, err := io.ReadAll(io.LimitReader(src, canvasrender.MaxAudioAnalysisBytes+1))
	if err != nil || len(data) > canvasrender.MaxAudioAnalysisBytes {
		http.Error(w, "audio too large or unreadable", 413)
		return
	}
	if !canvasrender.VerifyPayload(s.secret, r.Header.Get(canvasrender.HeaderTimestamp), r.Header.Get(canvasrender.HeaderSignature), data, time.Now()) {
		http.Error(w, "invalid signature", 401)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	a, err := canvasrender.AnalyzeAudioBytes(ctx, data, ext)
	if err != nil {
		http.Error(w, "could not analyze audio", 422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(a)
}
