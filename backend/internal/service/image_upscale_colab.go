package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const colabWorkerErrorThreshold = 3

type colabUpscaleClient struct {
	endpoint       string
	client         *http.Client
	loadToken      imageUpscaleAPIKeyLoader
	requestTimeout time.Duration
	maxResultBytes int64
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
		endpoint: origin + "/v1/upscale", loadToken: loader,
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
	ctx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()
	// Build only the multipart framing; stream the existing source without a
	// second image-sized buffer or a replayable HTTP request body.
	var framing bytes.Buffer
	form := multipart.NewWriter(&framing)
	if _, err := form.CreateFormFile("image", "source"+upscaleImageExtension(source)); err != nil {
		return nil, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	prefixLen := framing.Len()
	if err := form.WriteField("scale", strconv.Itoa(scale)); err != nil {
		return nil, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	if err := form.Close(); err != nil {
		return nil, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	parts := framing.Bytes()
	body := &colabUpscaleBody{r: io.MultiReader(bytes.NewReader(parts[:prefixLen]), bytes.NewReader(source), bytes.NewReader(parts[prefixLen:]))}
	defer func() { _ = body.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, body)
	if err != nil {
		return nil, imageUpscaleError("COLAB_REQUEST_FAILED", 0, false, nil)
	}
	req.ContentLength = int64(len(parts) + len(source))
	req.Header.Set("Content-Type", form.FormDataContentType())
	token, err := c.loadToken(ctx)
	if err == nil && len(token) != 0 {
		req.Header.Set("Authorization", "Bearer "+string(token))
	}
	clearBytes(token)
	if req.Header.Get("Authorization") == "" {
		return nil, imageUpscaleError("COLAB_CREDENTIAL_UNAVAILABLE", 0, false, nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, imageUpscaleError("COLAB_REQUEST_CANCELED", 0, true, err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, colabTransportError(ctx)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return nil, imageUpscaleError("COLAB_REJECTED", resp.StatusCode, false, nil)
		}
		return nil, imageUpscaleError("COLAB_BAD_STATUS", resp.StatusCode, true, nil)
	}
	data, err := readBoundedResponse(resp, c.maxResultBytes)
	if errors.Is(err, errImageUpscaleResultTooLarge) {
		return nil, imageUpscaleError("COLAB_RESULT_TOO_LARGE", 0, false, nil)
	}
	if err != nil {
		return nil, colabTransportError(ctx)
	}
	w, h, mime, err := decodeUpscaleImageConfig(data)
	if err != nil || mime != "image/png" || normalizeUpscaleMime(resp.Header.Get("Content-Type")) != mime || w != width*scale || h != height*scale {
		clearBytes(data)
		return nil, imageUpscaleError("COLAB_INVALID_RESULT", 0, false, nil)
	}
	return &ImageUpscaleResult{Data: data, Width: w, Height: h, MimeType: mime, Scale: scale}, nil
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
	open := failure.StatusCode == http.StatusServiceUnavailable || failure.Code == "COLAB_TRANSPORT_FAILED" ||
		failure.Code == "COLAB_INVALID_RESULT" || failure.Code == "COLAB_RESULT_TOO_LARGE"
	if failure.StatusCode == http.StatusBadGateway && s.colabWorkerErrors.Add(1) >= colabWorkerErrorThreshold {
		open = true
	}
	if open {
		s.colabWorkerErrors.Store(0)
		until := time.Now().Add(time.Duration(s.cfg.ColabCooldownSeconds) * time.Second).UnixNano()
		for old := s.colabCircuitUntil.Load(); until > old; old = s.colabCircuitUntil.Load() {
			if s.colabCircuitUntil.CompareAndSwap(old, until) {
				s.metrics.RecordCircuitTrip()
				return
			}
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
