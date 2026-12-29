package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
)

const (
	defaultListenAddr     = "127.0.0.1:18092"
	defaultMaxUploadBytes = canvasrender.MaxRemoteUploadBytes
	uploadReadTimeout     = 2 * time.Minute
	defaultRenderTimeoutS = 180
	defaultRenderThreads  = 2
	defaultConcurrency    = 1
)

type renderServer struct {
	secret     string
	threads    int
	timeout    time.Duration
	fontPath   string
	sem        chan struct{}
	ffmpegBin  string
	ffprobeBin string
}

func newRenderServer(secret string, concurrency, threads int, timeout time.Duration, fontPath string) *renderServer {
	if concurrency <= 0 {
		concurrency = defaultConcurrency
	}
	if threads <= 0 {
		threads = defaultRenderThreads
	}
	if timeout <= 0 {
		timeout = defaultRenderTimeoutS * time.Second
	}
	ff, _ := exec.LookPath("ffmpeg")
	fp, _ := exec.LookPath("ffprobe")
	return &renderServer{
		secret:     strings.TrimSpace(secret),
		threads:    threads,
		timeout:    timeout,
		fontPath:   strings.TrimSpace(fontPath),
		sem:        make(chan struct{}, concurrency),
		ffmpegBin:  ff,
		ffprobeBin: fp,
	}
}

func (s *renderServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/render", s.handleRender)
	mux.HandleFunc("/gallery", s.handleGallery)
	mux.HandleFunc("/analyze-audio", s.handleAnalyzeAudio)
	return mux
}

func (s *renderServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	fontDir, fontName := canvasrender.ResolveFontConfig(s.fontPath)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          s.ffmpegBin != "" && s.ffprobeBin != "",
		"ffmpeg":      s.ffmpegBin != "",
		"ffprobe":     s.ffprobeBin != "",
		"font_name":   fontName,
		"font_dir":    fontDir != "",
		"busy_slots":  len(s.sem),
		"total_slots": cap(s.sem),
		"threads":     s.threads,
		"timeout_sec": int(s.timeout.Seconds()),
	})
}

func renderUploadError(w http.ResponseWriter, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "render upload exceeds 256 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		http.Error(w, "render upload timed out", http.StatusRequestTimeout)
		return
	}
	http.Error(w, message, http.StatusBadRequest)
}

func (s *renderServer) handleRender(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.secret == "" {
		http.Error(w, "render secret not configured", http.StatusServiceUnavailable)
		return
	}

	if r.ContentLength > defaultMaxUploadBytes {
		http.Error(w, "render upload exceeds 256 MiB", http.StatusRequestEntityTooLarge)
		return
	}

	// Acquire bounded render slot (wait briefly before returning 503 busy).
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-time.After(15 * time.Second):
		http.Error(w, "render worker busy, retry shortly", http.StatusServiceUnavailable)
		return
	case <-r.Context().Done():
		return
	}

	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Now().Add(uploadReadTimeout)); err == nil {
		defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
	}
	r.Body = http.MaxBytesReader(w, r.Body, defaultMaxUploadBytes)
	workDir, err := os.MkdirTemp("", "sub2-media-render-*")
	if err != nil {
		http.Error(w, "failed to create temp dir", http.StatusInternalServerError)
		return
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid multipart request", http.StatusBadRequest)
		return
	}

	var specBytes []byte
	fileCount := 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			renderUploadError(w, err, "failed reading multipart body")
			return
		}
		field := part.FormName()
		if field == "spec" {
			data, readErr := io.ReadAll(io.LimitReader(part, 1<<20))
			_ = part.Close()
			if readErr != nil {
				renderUploadError(w, readErr, "failed reading render spec")
				return
			}
			specBytes = data
			continue
		}
		if field == "file" {
			fileCount++
			if fileCount > 40 {
				_ = part.Close()
				http.Error(w, "too many input files", http.StatusBadRequest)
				return
			}
			rel, nameErr := canvasrender.SafeRelFile(part.FileName())
			if nameErr != nil {
				_ = part.Close()
				http.Error(w, "invalid file name", http.StatusBadRequest)
				return
			}
			workRoot, rootErr := os.OpenRoot(workDir)
			if rootErr != nil {
				_ = part.Close()
				http.Error(w, "failed opening temp dir", http.StatusInternalServerError)
				return
			}
			dst, createErr := workRoot.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			_ = workRoot.Close()
			if createErr != nil {
				_ = part.Close()
				http.Error(w, "failed writing temp asset", http.StatusInternalServerError)
				return
			}
			_, copyErr := io.Copy(dst, part)
			closeErr := dst.Close()
			_ = part.Close()
			if copyErr != nil || closeErr != nil {
				renderUploadError(w, errors.Join(copyErr, closeErr), "failed saving input asset")
				return
			}
			continue
		}
		_ = part.Close()
	}

	// Multipart parsing can finish at the final boundary before the body ends.
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		renderUploadError(w, err, "failed reading multipart body")
		return
	}
	if len(specBytes) == 0 {
		http.Error(w, "missing spec part", http.StatusBadRequest)
		return
	}
	ts := r.Header.Get(canvasrender.HeaderTimestamp)
	sig := r.Header.Get(canvasrender.HeaderSignature)
	if !canvasrender.VerifyPayload(s.secret, ts, sig, specBytes, time.Now()) {
		http.Error(w, "unauthorized render request", http.StatusUnauthorized)
		return
	}

	var plan canvasrender.RenderPlan
	if err := json.Unmarshal(specBytes, &plan); err != nil {
		http.Error(w, "invalid render plan json", http.StatusBadRequest)
		return
	}

	res, err := canvasrender.Execute(r.Context(), workDir, plan, canvasrender.ExecuteOptions{
		FFmpegBin:  s.ffmpegBin,
		FFprobeBin: s.ffprobeBin,
		Threads:    s.threads,
		FontPath:   s.fontPath,
		Timeout:    s.timeout,
	})
	if err != nil {
		log.Printf("[media-render] job=%s failed: %v", plan.JobID, err)
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}

	f, err := os.Open(res.OutputPath)
	if err != nil {
		http.Error(w, "failed reading rendered mp4", http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Length", strconv.FormatInt(res.ByteSize, 10))
	w.Header().Set(canvasrender.HeaderDurationMS, strconv.Itoa(res.DurationMS))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func main() {
	addr := strings.TrimSpace(os.Getenv("MEDIA_RENDER_ADDR"))
	if addr == "" {
		addr = defaultListenAddr
	}
	secret := strings.TrimSpace(os.Getenv("MEDIA_RENDER_SECRET"))
	if secret == "" {
		log.Fatal("MEDIA_RENDER_SECRET is required")
	}
	srv := newRenderServer(
		secret,
		envInt("MEDIA_RENDER_CONCURRENCY", defaultConcurrency),
		envInt("MEDIA_RENDER_THREADS", defaultRenderThreads),
		time.Duration(envInt("MEDIA_RENDER_TIMEOUT_SEC", defaultRenderTimeoutS))*time.Second,
		os.Getenv("MEDIA_RENDER_FONT_PATH"),
	)

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 15 * time.Second,
		WriteTimeout:      srv.timeout + 30*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("[media-render] listening on %s (slots=%d threads=%d timeout=%s)", addr, cap(srv.sem), srv.threads, srv.timeout)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server error: %v", err)
	}
}
