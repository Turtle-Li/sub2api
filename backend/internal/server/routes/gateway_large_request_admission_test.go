package routes

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type largeBodyAdmissionTestKeyRepo struct{ service.APIKeyRepository }

func (largeBodyAdmissionTestKeyRepo) GetByKeyForAuth(_ context.Context, key string) (*service.APIKey, error) {
	if key != "gemini-fixture" {
		return nil, service.ErrAPIKeyNotFound
	}
	return &service.APIKey{
		ID: 1, Key: key, Status: service.StatusAPIKeyActive,
		GroupID: new(int64(1)), Group: &service.Group{ID: 1, Status: service.StatusActive, Platform: service.PlatformGemini},
		User: &service.User{ID: 1, Status: service.StatusActive, Concurrency: 1},
	}, nil
}

func (largeBodyAdmissionTestKeyRepo) UpdateLastUsed(context.Context, int64, time.Time) error {
	return nil
}

func TestGatewayLargeBodyAdmissionCoversAliasesAndProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		RunMode: config.RunModeSimple,
		Server:  config.ServerConfig{MaxRequestBodySize: 512},
		Gateway: config.GatewayConfig{
			MaxBodySize: 1024, TextMaxBodySize: 64, RequestBodyMemoryBudgetBytes: 4096,
			LargeRequestBodyThresholdBytes: 128, LargeRequestBodyMaxInFlight: 1,
		},
	}
	router := gin.New()
	keys := service.NewAPIKeyService(largeBodyAdmissionTestKeyRepo{}, nil, nil, nil, nil, nil, cfg)
	RegisterGatewayRoutes(router, &handler.Handlers{
		Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{},
		AsyncImage: handler.NewAsyncImageHandler(nil, nil),
	}, middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer fixture" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
			GroupID: new(int64(1)), Group: &service.Group{Platform: service.PlatformOpenAI},
		})
		c.Next()
	}), keys, nil, nil, nil, nil, cfg)

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	request := func(path string, size int64, body io.ReadCloser, key string) *http.Request {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil)
		req.ContentLength = size
		req.Body = body
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		return req
	}
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	started := make(chan struct{})
	holder := &admissionTestBody{
		read: func(p []byte) (int, error) {
			close(started)
			return reader.Read(p)
		},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		router.ServeHTTP(httptest.NewRecorder(), request("/v1/responses", 256, holder, "fixture"))
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the authenticated holder never began reading")
	}
	for _, tc := range []struct {
		path, key, marker string
		size              int64
		status            int
	}{
		{"/responses/compact", "fixture", "large_request_body_busy", 256, 503},
		{"/backend-api/codex/responses", "fixture", "large_request_body_busy", 256, 503},
		{"/chat/completions", "fixture", "large_request_body_busy", 256, 503},
		{"/images/edits", "fixture", "large_request_body_busy", 256, 503},
		{"/v1/images/edits/async", "fixture", "large_request_body_busy", 256, 503},
		{"/v1/images/batches", "fixture", "large_request_body_busy", 256, 503},
		{"/contents/generations/tasks", "fixture", "large_request_body_busy", 256, 503},
		{"/v1/messages/count_tokens", "fixture", "overloaded_error", 256, 503},
		{"/antigravity/v1/messages", "fixture", "overloaded_error", 256, 503},
		{"/v1beta/models/gemini-fixture:generateContent", "gemini-fixture", `"status":"UNAVAILABLE"`, 256, 503},
		{"/antigravity/v1beta/models/gemini-fixture:generateContent", "gemini-fixture", `"status":"UNAVAILABLE"`, 256, 503},
		{"/v1/responses", "wrong-key", "", 256, 401},
		{"/v1beta/models/gemini-fixture:generateContent", "wrong-key", `"code":401`, 256, 401},
		{"/v1/responses", "fixture", "limit is 512B", 513, 413},
		{"/v1/alpha/search", "fixture", "limit is 64B", 65, 413},
	} {
		t.Run(tc.path+"/"+tc.key, func(t *testing.T) {
			reads := 0
			notReadable := &admissionTestBody{read: func([]byte) (int, error) { reads++; return 0, io.ErrUnexpectedEOF }}
			recorder := httptest.NewRecorder()
			req := request(tc.path, tc.size, notReadable, tc.key)
			if tc.path == "/images/edits" || tc.path == "/v1/images/edits/async" {
				req.Header.Set("Content-Type", "multipart/form-data; boundary=fixture")
			}
			router.ServeHTTP(recorder, req)
			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			require.Zero(t, reads, "rejected before reading the body")
			require.Contains(t, recorder.Body.String(), tc.marker)
			if tc.status == http.StatusServiceUnavailable {
				require.Equal(t, "10", recorder.Header().Get("Retry-After"))
			} else {
				require.Empty(t, recorder.Header().Get("Retry-After"))
			}
		})
	}
	require.NoError(t, writer.CloseWithError(io.ErrUnexpectedEOF))
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("the holder did not release")
	}
}

type admissionTestBody struct{ read func([]byte) (int, error) }

func (b *admissionTestBody) Read(p []byte) (int, error) { return b.read(p) }
func (*admissionTestBody) Close() error                 { return nil }
