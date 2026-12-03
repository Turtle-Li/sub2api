package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	colabWorkerErrorThreshold = 3
	colabColdFallbackMinWait  = 75 * time.Second
	colabControlRequestLimit  = 5 * time.Second
)

type colabUpscaleMeta struct {
	coldStart        bool
	inferMs          int64
	idleRemainingSec float64
	hasIdleHeader    bool
}

type colabPoolStatusSnapshot struct {
	Enabled              bool    `json:"enabled"`
	Driver               string  `json:"driver"`
	State                string  `json:"state"`
	ActiveWorker         *string `json:"active_worker"`
	InFlight             int     `json:"in_flight"`
	QueueDepth           int     `json:"queue_depth"`
	IdleRemainingSec     float64 `json:"idle_remaining_sec"`
	SessionAgeSec        float64 `json:"session_age_sec"`
	CooldownRemainingSec float64 `json:"cooldown_remaining_sec"`
	TotalCompleted       int     `json:"total_completed"`
	TotalFailed          int     `json:"total_failed"`
	LastErrorCode        *string `json:"last_error_code"`
}

type colabUpscaleClient struct {
	origin          string
	endpoint        string
	prewarmEndpoint string
	statusEndpoint  string
	client          *http.Client
	loadToken       imageUpscaleAPIKeyLoader
	requestTimeout  time.Duration
	maxResultBytes  int64
}

func newColabUpscaleClient(cfg config.ImageUpscaleConfig, transport http.RoundTripper) *colabUpscaleClient {
	origin, ok := cfg.ColabOrigin()
	if !ok {
		return nil
	}
	socket := cfg.ColabAgentSocket
	if socket == "" {
		socket = imageUpscaleVaultSocket
	}
	if socket != imageUpscaleVaultSocket && socket != config.ImageUpscaleColabHostAgentSocket {
		return nil
	}
	loader := newImageUpscaleVaultLoader(socket, cfg.ColabTokenVaultRef)
	if loader == nil {
		return nil
	}
	limit := cfg.MaxResultBytes
	if limit <= 0 {
		limit = 128 * 1024 * 1024
	}
	return &colabUpscaleClient{
		origin:          origin,
		endpoint:        origin + "/v1/upscale",
		prewarmEndpoint: origin + "/v1/upscale/prewarm",
		statusEndpoint:  origin + "/v1/upscale/status",
		loadToken:       loader,
		client: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		requestTimeout: time.Duration(cfg.ColabRequestTimeoutSeconds) * time.Second,
		maxResultBytes: limit,
	}
}

// The transport can close request bodies asynchronously. Closing this body
// synchronizes with Read before the route can clear the shared source.
type colabUpscaleBody struct {
	mu sync.Mutex
	r  io.Reader
}

func (b *colabUpscaleBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.r == nil {
		return 0, io.ErrClosedPipe
	}
	return b.r.Read(p)
}

func (b *colabUpscaleBody) Close() error {
	b.mu.Lock()
	b.r = nil
	b.mu.Unlock()
	return nil
}

func (c *colabUpscaleClient) upscale(ctx context.Context, source []byte, width, height, scale int) (*ImageUpscaleResult, error) {
	result, _, err := c.upscaleDetailed(ctx, source, width, height, scale, 0)
	return result, err
}

func (c *colabUpscaleClient) upscaleDetailed(
	ctx context.Context,
	source []byte,
	width, height, scale int,
	timeoutOverride time.Duration,
) (*ImageUpscaleResult, colabUpscaleMeta, error) {
	timeout := c.requestTimeout
	if timeoutOverride > timeout {
		timeout = timeoutOverride
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	// Build only the multipart framing; stream the existing source without a
	// second image-sized buffer or a replayable HTTP request body.
	var framing bytes.Buffer
	form := multipart.NewWriter(&framing)
	if _, err := form.CreateFormFile("image", "source"+upscaleImageExtension(source)); err != nil {
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	prefixLen := framing.Len()
	if err := form.WriteField("scale", strconv.Itoa(scale)); err != nil {
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	if err := form.Close(); err != nil {
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	parts := framing.Bytes()
	body := &colabUpscaleBody{r: io.MultiReader(bytes.NewReader(parts[:prefixLen]), bytes.NewReader(source), bytes.NewReader(parts[prefixLen:]))}
	defer func() { _ = body.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, body)
	if err != nil {
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	req.ContentLength = int64(len(parts) + len(source))
	req.Header.Set("Content-Type", form.FormDataContentType())
	token, err := c.loadToken(ctx)
	if err == nil && len(token) != 0 {
		req.Header.Set("Authorization", "Bearer "+string(token))
	}
	clearBytes(token)
	if req.Header.Get("Authorization") == "" {
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_CREDENTIAL_UNAVAILABLE", 0, false, nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, colabUpscaleMeta{}, imageUpscaleError("COLAB_REQUEST_CANCELED", 0, true, err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, colabUpscaleMeta{}, colabTransportError(ctx)
	}
	if resp.StatusCode != http.StatusOK {
		remoteCode := strings.TrimSpace(resp.Header.Get("X-Colab-Error"))
		_ = resp.Body.Close()
		return nil, colabUpscaleMeta{}, classifyColabHTTPError(resp.StatusCode, remoteCode)
	}
	meta := colabUpscaleMeta{
		coldStart: strings.EqualFold(strings.TrimSpace(resp.Header.Get("X-Upscale-Cold-Start")), "true"),
	}
	if rawInfer := strings.TrimSpace(resp.Header.Get("X-Upscale-Infer-Ms")); rawInfer != "" {
		if parsed, parseErr := strconv.ParseInt(rawInfer, 10, 64); parseErr == nil && parsed >= 0 {
			meta.inferMs = parsed
		}
	}
	if rawIdle := strings.TrimSpace(resp.Header.Get("X-Upscale-Idle-Remaining-Sec")); rawIdle != "" {
		if parsed, parseErr := strconv.ParseFloat(rawIdle, 64); parseErr == nil && parsed >= 0 {
			meta.idleRemainingSec = parsed
			meta.hasIdleHeader = true
		}
	}
	data, err := readBoundedResponse(resp, c.maxResultBytes)
	if errors.Is(err, errImageUpscaleResultTooLarge) {
		return nil, meta, imageUpscaleError("COLAB_RESULT_TOO_LARGE", 0, false, nil)
	}
	if err != nil {
		return nil, meta, colabTransportError(ctx)
	}
	w, h, mime, err := decodeUpscaleImageConfig(data)
	if err != nil || mime != "image/png" || normalizeUpscaleMime(resp.Header.Get("Content-Type")) != mime || w != width*scale || h != height*scale {
		clearBytes(data)
		return nil, meta, imageUpscaleError("COLAB_INVALID_RESULT", 0, false, nil)
	}
	return &ImageUpscaleResult{Data: data, Width: w, Height: h, MimeType: mime, Scale: scale}, meta, nil
}

func classifyColabHTTPError(status int, remoteCode string) error {
	// Only input-validation 4xx responses are terminal client rejections.
	// Auth/routing/rate-limit 4xx (401/403/404/429) indicate provider or token issues
	// and must trip the Colab circuit while allowing lossless fallback to Mini.
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return imageUpscaleError("COLAB_REJECTED", status, false, nil)
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
		return imageUpscaleError("COLAB_PROVIDER_REJECTED", status, true, nil)
	case http.StatusServiceUnavailable:
		switch remoteCode {
		case "COLAB_BACKPRESSURE":
			return imageUpscaleError("COLAB_BACKPRESSURE", status, true, nil)
		case "COLAB_LOW_BALANCE":
			return imageUpscaleError("COLAB_LOW_BALANCE", status, true, nil)
		case "COLAB_COOLDOWN":
			return imageUpscaleError("COLAB_COOLDOWN", status, true, nil)
		}
		return imageUpscaleError("COLAB_BAD_STATUS", status, true, nil)
	default:
		return imageUpscaleError("COLAB_BAD_STATUS", status, true, nil)
	}
}

func (c *colabUpscaleClient) prewarm(ctx context.Context) (*colabPoolStatusSnapshot, int, error) {
	return c.controlRequest(ctx, http.MethodPost, c.prewarmEndpoint)
}

func (c *colabUpscaleClient) status(ctx context.Context) (*colabPoolStatusSnapshot, int, error) {
	return c.controlRequest(ctx, http.MethodGet, c.statusEndpoint)
}

func (c *colabUpscaleClient) controlRequest(ctx context.Context, method, target string) (*colabPoolStatusSnapshot, int, error) {
	if c == nil || target == "" {
		return nil, 0, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	reqCtx, cancel := context.WithTimeout(ctx, colabControlRequestLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, target, nil)
	if err != nil {
		return nil, 0, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	req.Header.Set("Accept", "application/json")
	token, err := c.loadToken(reqCtx)
	if err == nil && len(token) != 0 {
		req.Header.Set("Authorization", "Bearer "+string(token))
	}
	clearBytes(token)
	if req.Header.Get("Authorization") == "" {
		return nil, 0, imageUpscaleError("COLAB_CREDENTIAL_UNAVAILABLE", 0, false, nil)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, colabTransportError(reqCtx)
	}
	remoteCode := strings.TrimSpace(resp.Header.Get("X-Colab-Error"))
	body, readErr := readBoundedResponse(resp, 16*1024)
	if readErr != nil {
		return nil, resp.StatusCode, colabTransportError(reqCtx)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, resp.StatusCode, classifyColabHTTPError(resp.StatusCode, remoteCode)
	}
	var snap colabPoolStatusSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return nil, resp.StatusCode, imageUpscaleError("COLAB_INVALID_RESULT", resp.StatusCode, true, nil)
	}
	return &snap, resp.StatusCode, nil
}

func colabTransportError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return imageUpscaleError("COLAB_REQUEST_CANCELED", 0, true, context.Canceled)
	}
	// Transport and stream errors need not implement net.Error (notably HTTP/2
	// connection loss). Do not retain or log the remote error text.
	return imageUpscaleError("COLAB_TRANSPORT_FAILED", 0, true, ctx.Err())
}

func (s *ImageUpscaleService) isColabCircuitOpen() bool {
	return s.colabCircuitUntil.Load() > time.Now().UnixNano()
}

func (s *ImageUpscaleService) recordColabResult(err error) {
	if err == nil {
		// Do not let an already in-flight success erase another request's cooldown.
		s.colabWorkerErrors.Store(0)
		return
	}
	var failure *ImageUpscaleError
	if !errors.As(err, &failure) {
		return
	}
	// 503 with X-Colab-Error: COLAB_BACKPRESSURE means the T4 queue is busy,
	// not that Colab is unhealthy; fall back to Mini without tripping 90s circuit.
	if failure.Code == "COLAB_BACKPRESSURE" {
		return
	}
	open := failure.StatusCode == http.StatusServiceUnavailable ||
		failure.Code == "COLAB_PROVIDER_REJECTED" ||
		failure.Code == "COLAB_CREDENTIAL_UNAVAILABLE" ||
		failure.Code == "COLAB_LOW_BALANCE" ||
		failure.Code == "COLAB_TRANSPORT_FAILED" ||
		failure.Code == "COLAB_INVALID_RESULT" ||
		failure.Code == "COLAB_RESULT_TOO_LARGE"
	if failure.StatusCode == http.StatusBadGateway && s.colabWorkerErrors.Add(1) >= colabWorkerErrorThreshold {
		open = true
	}
	if open {
		s.colabWorkerErrors.Store(0)
		cooldownSec := s.cfg.ColabCooldownSeconds
		if cooldownSec <= 0 {
			cooldownSec = 90
		}
		until := time.Now().Add(time.Duration(cooldownSec) * time.Second).UnixNano()
		for old := s.colabCircuitUntil.Load(); until > old; old = s.colabCircuitUntil.Load() {
			if s.colabCircuitUntil.CompareAndSwap(old, until) {
				s.metrics.RecordCircuitTrip()
				break
			}
		}
		if s.dispatcher != nil {
			s.dispatcher.onColabCircuitOpened()
		}
	}
}

func (s *ImageUpscaleService) acquireColab(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return imageUpscaleError("COLAB_QUEUE_TIMEOUT", 0, true, err)
	}
	if s.isColabCircuitOpen() {
		return imageUpscaleError("COLAB_COOLDOWN", 0, true, nil)
	}
	PreventAsyncImageTaskReplay(ctx)
	select {
	case s.colabSlots <- struct{}{}:
	default:
		waiting := s.colabWaiting.Add(1)
		defer s.colabWaiting.Add(-1)
		if waiting > int64(s.cfg.ColabMaxQueue) {
			return imageUpscaleError("COLAB_BACKPRESSURE", 0, true, nil)
		}
		select {
		case s.colabSlots <- struct{}{}:
		case <-ctx.Done():
			return imageUpscaleError("COLAB_QUEUE_TIMEOUT", 0, true, ctx.Err())
		}
	}
	if s.isColabCircuitOpen() {
		<-s.colabSlots
		return imageUpscaleError("COLAB_COOLDOWN", 0, true, nil)
	}
	if err := ctx.Err(); err != nil {
		<-s.colabSlots
		return imageUpscaleError("COLAB_QUEUE_TIMEOUT", 0, true, err)
	}
	return nil
}
