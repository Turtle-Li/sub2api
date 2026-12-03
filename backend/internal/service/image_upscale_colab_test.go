//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newColabUpscaleTestClient(t *testing.T, origin string, transport http.RoundTripper) *colabUpscaleClient {
	t.Helper()
	client := newColabUpscaleClient(config.ImageUpscaleConfig{
		ColabBaseURL: origin, ColabTokenVaultRef: "vault://secret/data/test-colab#token",
		ColabAgentSocket: config.ImageUpscaleColabHostAgentSocket, ColabRequestTimeoutSeconds: 5,
	}, transport)
	require.NotNil(t, client)
	client.loadToken = func(context.Context) ([]byte, error) { return []byte("colab-test-token"), nil }
	return client
}

func TestImageUpscaleColabMultipartAndClearsVaultToken(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 48)
	final := batchImageUpscaleTestPNG(128, 192)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/upscale", r.URL.Path)
		assert.Equal(t, "Bearer colab-test-token", r.Header.Get("Authorization"))
		assert.Greater(t, r.ContentLength, int64(len(source)))
		if err := r.ParseMultipartForm(1 << 20); !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, "4", r.FormValue("scale"))
		assert.Len(t, r.MultipartForm.Value, 1)
		assert.Len(t, r.MultipartForm.File, 1)
		file, _, err := r.FormFile("image")
		if !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		got, err := io.ReadAll(file)
		assert.NoError(t, err)
		assert.Equal(t, source, got)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(final)
	}))
	t.Cleanup(server.Close)
	client := newColabUpscaleTestClient(t, server.URL, server.Client().Transport)
	token := []byte("colab-test-token")
	client.loadToken = func(context.Context) ([]byte, error) { return token, nil }
	result, err := client.upscale(t.Context(), source, 32, 48, 4)
	require.NoError(t, err)
	require.Equal(t, &ImageUpscaleResult{Data: final, Width: 128, Height: 192, MimeType: "image/png", Scale: 4}, result)
	require.Equal(t, make([]byte, len(token)), token)
}

func TestImageUpscaleColabRefusesRedirectAndUnsafeDestination(t *testing.T) {
	var redirects atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			redirects.Add(1)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	client := newColabUpscaleTestClient(t, server.URL, server.Client().Transport)
	_, err := client.upscale(t.Context(), batchImageUpscaleTestPNG(32, 48), 32, 48, 2)
	require.Equal(t, http.StatusFound, requireImageUpscaleError(t, err, "COLAB_BAD_STATUS").StatusCode)
	require.Zero(t, redirects.Load())
	require.Nil(t, newColabUpscaleClient(config.ImageUpscaleConfig{
		ColabBaseURL: "http://scheduler.example.com", ColabTokenVaultRef: "vault://secret/data/test-colab#token",
	}, nil))
	require.Nil(t, newColabUpscaleClient(config.ImageUpscaleConfig{
		ColabBaseURL: "https://scheduler.example.com", ColabTokenVaultRef: "vault://secret/data/test-colab#token",
		ColabAgentSocket: config.ImageUpscaleAliyunHostAgentSocket,
	}, nil))
}

func TestImageUpscaleColabBoundsAndValidatesResponses(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 48)
	for _, tc := range []struct {
		name, mime, code string
		payload          []byte
		status, limit    int
	}{
		{"4xx", "application/json", "COLAB_REJECTED", []byte(`{"code":"INVALID_SOURCE_IMAGE"}`), 415, 64},
		{"503", "application/json", "COLAB_BAD_STATUS", []byte(`{"code":"COLAB_BOOT_503"}`), 503, 64},
		{"invalid bytes", "image/png", "COLAB_INVALID_RESULT", []byte("not an image"), 200, 1024},
		{"lying MIME", "image/webp", "COLAB_INVALID_RESULT", batchImageUpscaleTestPNG(64, 96), 200, 1024},
		{"too small", "image/png", "COLAB_INVALID_RESULT", batchImageUpscaleTestPNG(62, 96), 200, 1024},
		{"too large dimensions", "image/png", "COLAB_INVALID_RESULT", batchImageUpscaleTestPNG(65, 96), 200, 1024},
		{"too many bytes", "image/png", "COLAB_RESULT_TOO_LARGE", make([]byte, 1025), 200, 1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.mime)
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.payload)
			}))
			defer server.Close()
			client := newColabUpscaleTestClient(t, server.URL, server.Client().Transport)
			client.maxResultBytes = int64(tc.limit)
			result, err := client.upscale(t.Context(), source, 32, 48, 2)
			require.Nil(t, result)
			failure := requireImageUpscaleError(t, err, tc.code)
			if tc.status != http.StatusOK {
				require.Equal(t, tc.status, failure.StatusCode)
			}
		})
	}
}

func TestImageUpscaleColabTransportAndDeadline(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 48)
	t.Run("retains earlier deadline", func(t *testing.T) {
		client := newColabUpscaleTestClient(t, "https://scheduler.example.com", shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			require.True(t, ok)
			require.LessOrEqual(t, time.Until(deadline), 100*time.Millisecond)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, err := client.upscale(ctx, source, 32, 48, 2)
		requireImageUpscaleError(t, err, "COLAB_TRANSPORT_FAILED")
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
	t.Run("uses configured deadline before job budget", func(t *testing.T) {
		client := newColabUpscaleTestClient(t, "https://scheduler.example.com", shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			require.True(t, ok)
			require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
			return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
		}))
		_, err := client.upscale(t.Context(), source, 32, 48, 2)
		requireImageUpscaleError(t, err, "COLAB_TRANSPORT_FAILED")
	})
	t.Run("HTTP2 connection loss is a transport failure", func(t *testing.T) {
		client := newColabUpscaleTestClient(t, "https://scheduler.example.com", shanghaiTestTransport(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("http2: client connection lost")
		}))
		_, err := client.upscale(t.Context(), source, 32, 48, 2)
		requireImageUpscaleError(t, err, "COLAB_TRANSPORT_FAILED")
	})
	t.Run("caller cancellation is not a transport failure", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := newColabUpscaleTestClient(t, "https://scheduler.example.com", shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
			cancel()
			return nil, r.Context().Err()
		}))
		_, err := client.upscale(ctx, source, 32, 48, 2)
		requireImageUpscaleError(t, err, "COLAB_REQUEST_CANCELED")
		require.ErrorIs(t, err, context.Canceled)
	})
	t.Run("truncated response", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "4096")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(source)
		}))
		defer server.Close()
		client := newColabUpscaleTestClient(t, server.URL, server.Client().Transport)
		_, err := client.upscale(t.Context(), source, 32, 48, 2)
		requireImageUpscaleError(t, err, "COLAB_TRANSPORT_FAILED")
	})
}

func TestImageUpscaleColabCircuit(t *testing.T) {
	s := &ImageUpscaleService{cfg: config.ImageUpscaleConfig{ColabCooldownSeconds: 90}}
	badGateway := imageUpscaleError("COLAB_BAD_STATUS", http.StatusBadGateway, true, nil)
	s.recordColabResult(imageUpscaleError("COLAB_REJECTED", http.StatusBadRequest, false, nil))
	s.recordColabResult(imageUpscaleError("COLAB_REQUEST_CANCELED", 0, true, context.Canceled))
	require.False(t, s.isColabCircuitOpen())
	for range colabWorkerErrorThreshold - 1 {
		s.recordColabResult(badGateway)
	}
	require.False(t, s.isColabCircuitOpen())
	s.recordColabResult(nil)
	for range colabWorkerErrorThreshold - 1 {
		s.recordColabResult(badGateway)
		require.False(t, s.isColabCircuitOpen())
	}
	s.recordColabResult(badGateway)
	require.True(t, s.isColabCircuitOpen())
	s.recordColabResult(nil)
	require.True(t, s.isColabCircuitOpen(), "a concurrent success must not revoke the cooldown")
	s.colabCircuitUntil.Store(time.Now().Add(-time.Second).UnixNano())
	require.False(t, s.isColabCircuitOpen())
	s.recordColabResult(imageUpscaleError("COLAB_TRANSPORT_FAILED", 0, true, context.DeadlineExceeded))
	require.True(t, s.isColabCircuitOpen())
}

func TestImageUpscaleColabQueueBoundAndCooldownRecheck(t *testing.T) {
	s := &ImageUpscaleService{
		cfg:        config.ImageUpscaleConfig{ColabMaxQueue: 1, ColabCooldownSeconds: 90},
		colabSlots: make(chan struct{}, 1),
	}
	require.NoError(t, s.acquireColab(t.Context()))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := make(chan error, 1)
	go func() { waiting <- s.acquireColab(ctx) }()
	require.Eventually(t, func() bool { return s.colabWaiting.Load() == 1 }, time.Second, time.Millisecond)
	requireImageUpscaleError(t, s.acquireColab(t.Context()), "COLAB_BACKPRESSURE")
	s.recordColabResult(imageUpscaleError("COLAB_BAD_STATUS", http.StatusServiceUnavailable, true, nil))
	requireImageUpscaleError(t, s.acquireColab(t.Context()), "COLAB_COOLDOWN")
	<-s.colabSlots
	requireImageUpscaleError(t, <-waiting, "COLAB_COOLDOWN")
	require.Empty(t, s.colabSlots)
	require.Zero(t, s.colabWaiting.Load())

	s.colabCircuitUntil.Store(0)
	require.NoError(t, s.acquireColab(t.Context()))
	go func() { waiting <- s.acquireColab(ctx) }()
	require.Eventually(t, func() bool { return s.colabWaiting.Load() == 1 }, time.Second, time.Millisecond)
	cancel()
	require.ErrorIs(t, <-waiting, context.Canceled)
	require.Len(t, s.colabSlots, 1, "canceling a waiter does not release another request's slot")
	<-s.colabSlots
	require.Zero(t, s.colabWaiting.Load())
}
