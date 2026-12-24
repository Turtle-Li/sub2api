//go:build unit

package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type openAIImagesFailoverAccountRepo struct {
	service.AccountRepository
	accounts []service.Account
}

func (r openAIImagesFailoverAccountRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			account := r.accounts[i]
			return &account, nil
		}
	}
	return nil, service.ErrNoAvailableAccounts
}

func (r openAIImagesFailoverAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, platform string) ([]service.Account, error) {
	return r.accountsForPlatform(platform), nil
}

func (r openAIImagesFailoverAccountRepo) ListSchedulableByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	return r.accountsForPlatform(platform), nil
}

func (r openAIImagesFailoverAccountRepo) ListSchedulableUngroupedByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	return r.accountsForPlatform(platform), nil
}

func (r openAIImagesFailoverAccountRepo) SetTempUnschedulable(_ context.Context, _ int64, _ time.Time, _ string) error {
	return nil
}

func (r openAIImagesFailoverAccountRepo) accountsForPlatform(platform string) []service.Account {
	out := make([]service.Account, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.Platform == platform {
			out = append(out, account)
		}
	}
	return out
}

type openAIImagesFailoverHTTPUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
}

type openAIImagesPartialHTTPUpstream struct {
	service.HTTPUpstream
}

type openAIImagesPartialBody struct {
	payload []byte
	sent    bool
}

func (b *openAIImagesPartialBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, b.payload), nil
	}
	return 0, errors.New("stream disconnected")
}

func (b *openAIImagesPartialBody) Close() error {
	return nil
}

func (u *openAIImagesPartialHTTPUpstream) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
			"X-Request-Id": []string{"req_img_partial"},
		},
		Body: &openAIImagesPartialBody{payload: []byte(
			"data: {\"type\":\"image_generation.completed\",\"created\":1710000009,\"usage\":{\"input_tokens\":3,\"output_tokens\":4,\"output_tokens_details\":{\"image_tokens\":2}},\"data\":[{\"b64_json\":\"aW1hZ2U=\"}]}\n\n",
		)},
	}, nil
}

func (u *openAIImagesFailoverHTTPUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
			"X-Request-Id": []string{"req_img_failover"},
		},
		Body: io.NopCloser(bytes.NewBufferString(
			"data: {\"type\":\"error\",\"error\":{\"type\":\"server_error\",\"code\":\"server_error\",\"message\":\"image backend unavailable\"}}\n\n",
		)),
	}, nil
}

func (u *openAIImagesFailoverHTTPUpstream) calls() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.accountIDs...)
}

func TestOpenAIGatewayHandlerImages_ServerErrorFailsOverAndReturnsClearErrorWhenExhausted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(3130)
	accounts := []service.Account{
		{
			ID:          1,
			Name:        "image-account-1",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 0,
			Priority:    0,
			Credentials: map[string]any{"access_token": "token-1"},
		},
		{
			ID:          2,
			Name:        "image-account-2",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 0,
			Priority:    1,
			Credentials: map[string]any{"access_token": "token-2"},
		},
	}
	accountRepo := openAIImagesFailoverAccountRepo{accounts: accounts}
	upstream := &openAIImagesFailoverHTTPUpstream{}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		accountRepo,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		cfg,
		nil,
		nil,
		nil,
		nil,
		nil,
		upstream,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	concurrencyService := service.NewConcurrencyService(nil)
	handler := NewOpenAIGatewayHandler(
		gatewayService,
		concurrencyService,
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil,
		nil,
		nil,
		nil,
		cfg,
	)
	handler.maxAccountSwitches = 10

	body := []byte(`{"model":"gpt-image-1","prompt":"draw a cat","quality":"high","size":"1536x1024"}`)
	core, observedLogs := observer.New(zap.DebugLevel)
	requestCtx := logger.IntoContext(context.Background(), zap.New(core))
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body)).WithContext(requestCtx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		GroupID: &groupID,
		Group: &service.Group{
			ID:                   groupID,
			AllowImageGeneration: true,
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})

	handler.Images(c)

	accountSelectingLogs := observedLogs.FilterMessage("openai.images.account_selecting").All()
	require.NotEmpty(t, accountSelectingLogs)
	loggedFields := make(map[string]string)
	for _, field := range accountSelectingLogs[0].Context {
		loggedFields[field.Key] = field.String
	}
	require.Equal(t, "high", loggedFields["img_quality"])
	require.Equal(t, "1536x1024", loggedFields["img_size"])
	require.NotContains(t, loggedFields, "prompt")

	require.Equal(t, []int64{1, 2}, upstream.calls())
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Equal(t, "upstream_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
	require.Equal(t, "Upstream service temporarily unavailable", gjson.GetBytes(rec.Body.Bytes(), "error.message").String())

	rawEvents, ok := c.Get(service.OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := rawEvents.([]*service.OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 2)
	require.Equal(t, "failover", events[0].Kind)
	require.Equal(t, "failover", events[1].Kind)
}

func TestOpenAIGatewayHandlerImages_PartialStreamFailureIsNotMarkedSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(3131)
	accounts := []service.Account{{
		ID:          7,
		Name:        "image-apikey",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":  "test-api-key",
			"base_url": "https://image-upstream.example/v1",
		},
	}}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		openAIImagesFailoverAccountRepo{accounts: accounts},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		cfg,
		nil,
		nil,
		nil,
		nil,
		nil,
		&openAIImagesPartialHTTPUpstream{},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	handler := NewOpenAIGatewayHandler(
		gatewayService,
		service.NewConcurrencyService(nil),
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil,
		nil,
		nil,
		nil,
		cfg,
	)

	body := []byte(`{"model":"gpt-image-2","prompt":"draw a cat","stream":true}`)
	core, observedLogs := observer.New(zap.DebugLevel)
	requestCtx := logger.IntoContext(context.Background(), zap.New(core))
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body)).WithContext(requestCtx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		GroupID: &groupID,
		Group: &service.Group{
			ID:                   groupID,
			AllowImageGeneration: true,
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})

	handler.Images(c)

	require.NotEmpty(t, observedLogs.FilterMessage("openai.images.forward_partial_failed").All())
	require.Empty(t, observedLogs.FilterMessage("openai.images.request_completed").All())
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "aW1hZ2U=")
}

type openAIImagesTransportFailoverHTTPUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
}

func (u *openAIImagesTransportFailoverHTTPUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	if accountID == 251 {
		return nil, errors.New("dial tcp 127.0.0.1:443: connect: connection refused")
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"application/json"},
			"X-Request-Id": []string{"req_img_transport_ok"},
		},
		Body: io.NopCloser(bytes.NewBufferString(`{"created":1710000010,"data":[{"b64_json":"aW1hZ2U="}]}`)),
	}, nil
}

func TestOpenAIGatewayHandlerImages_APIKeyTransportErrorFailsOverToNextPriorityAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(45)
	accounts := []service.Account{
		{
			ID:          251,
			Name:        "free-rainflow",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    1,
			Credentials: map[string]any{
				"api_key":       "rf-key",
				"base_url":      "https://chatgpt.rainflow.foo/studio/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6"},
			},
		},
		{
			ID:          267,
			Name:        "official-api-key",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    2,
			Credentials: map[string]any{
				"api_key":       "sk-official",
				"base_url":      "https://api.openai.com/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
			},
		},
	}
	upstream := &openAIImagesTransportFailoverHTTPUpstream{}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		openAIImagesFailoverAccountRepo{accounts: accounts},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		cfg,
		nil,
		nil,
		nil,
		nil,
		nil,
		upstream,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	handler := NewOpenAIGatewayHandler(
		gatewayService,
		service.NewConcurrencyService(nil),
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil,
		nil,
		nil,
		nil,
		cfg,
	)
	handler.maxAccountSwitches = 3

	body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"draw a cat"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		GroupID: &groupID,
		Group: &service.Group{
			ID:                   groupID,
			AllowImageGeneration: true,
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})

	handler.Images(c)

	require.Equal(t, []int64{251, 267}, upstream.accountIDs)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "aW1hZ2U=")
}

type openAIImagesTierWaterfallUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
}

func (u *openAIImagesTierWaterfallUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	if accountID != 55 {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"quota exhausted"}}`)),
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"created":1710000011,"data":[{"b64_json":"aW1hZ2U="}]}`)),
	}, nil
}

func TestOpenAIGatewayHandlerImages_PrefersAPIKeyPriorityTiersBeforeOAuthSubscriptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(6)
	accounts := []service.Account{
		{
			ID:          55, // OAuth subscription with priority 1 for chat must not preempt API-Key tiers for images.
			Name:        "oauth-sub-55",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    1,
			Credentials: map[string]any{"access_token": "tok-55"},
		},
		{
			ID:          251,
			Name:        "free-rainflow",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    1,
			Credentials: map[string]any{
				"api_key":       "rf-key",
				"base_url":      "https://chatgpt.rainflow.foo/studio/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6"},
			},
		},
		{
			ID:          267,
			Name:        "gifted-official-key",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    2,
			Credentials: map[string]any{
				"api_key":       "sk-official",
				"base_url":      "https://api.openai.com/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
			},
		},
		{
			ID:          249,
			Name:        "sub-relay-249",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    5,
			Credentials: map[string]any{
				"api_key":       "sk-sub-249",
				"base_url":      "https://sub249.internal.example/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
			},
		},
		{
			ID:          67,
			Name:        "ovooo-paid-fallback",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    1,
			Extra:       map[string]any{service.PaidFallbackExtraKey: true},
			Credentials: map[string]any{
				"api_key":       "sk-ovooo",
				"base_url":      "https://ovooo.example/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
			},
		},
	}
	upstream := &openAIImagesTierWaterfallUpstream{}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		openAIImagesFailoverAccountRepo{accounts: accounts},
		nil, nil, nil, nil, nil, nil, cfg,
		nil, nil, nil, nil, nil, upstream,
		nil, nil, nil, nil, nil, nil, nil, nil,
	)
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	handler := NewOpenAIGatewayHandler(
		gatewayService,
		service.NewConcurrencyService(nil),
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil, nil, nil, nil, cfg,
	)
	handler.maxAccountSwitches = 5

	body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"draw a sunset"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		GroupID: &groupID,
		Group:   &service.Group{ID: groupID, AllowImageGeneration: true},
		User:    &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})

	handler.Images(c)

	require.Equal(t, []int64{251, 267, 249, 55}, upstream.accountIDs)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "aW1hZ2U=")
}

type openAIImagesUnsupportedSizeUpstream struct {
	service.HTTPUpstream
	mu             sync.Mutex
	accountIDs     []int64
	rejectAllSizes bool
}

func (u *openAIImagesUnsupportedSizeUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	if accountID == 251 || u.rejectAllSizes {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(
				`{"error":{"type":"invalid_request_error","message":"不支持的图片比例"}}`,
			)),
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(
			`{"created":1710000010,"data":[{"b64_json":"aW1hZ2U="}]}`,
		)),
	}, nil
}

type openAIImagesTrackingAccountRepo struct {
	openAIImagesFailoverAccountRepo
	tempUnschedCalls []int64
	errorCalls       []int64
}

func (r *openAIImagesTrackingAccountRepo) SetTempUnschedulable(_ context.Context, id int64, _ time.Time, _ string) error {
	r.tempUnschedCalls = append(r.tempUnschedCalls, id)
	return nil
}

func (r *openAIImagesTrackingAccountRepo) SetError(_ context.Context, id int64, _ string) error {
	r.errorCalls = append(r.errorCalls, id)
	return nil
}

func TestOpenAIGatewayHandlerImages_UnsupportedSize400FailsOverWithoutDisablingRelayAndPreserves400WhenExhausted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(45)
	accounts := []service.Account{
		{
			ID:          251,
			Name:        "free-rainflow",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    1,
			Credentials: map[string]any{
				"api_key":       "rf-key",
				"base_url":      "https://chatgpt.rainflow.foo/studio/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6"},
			},
		},
		{
			ID:          267,
			Name:        "official-api-key",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Priority:    2,
			Credentials: map[string]any{
				"api_key":       "sk-official",
				"base_url":      "https://api.openai.com/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
			},
		},
	}

	run := func(t *testing.T, rejectAll bool) (*httptest.ResponseRecorder, *openAIImagesUnsupportedSizeUpstream, *openAIImagesTrackingAccountRepo) {
		t.Helper()
		repo := &openAIImagesTrackingAccountRepo{
			openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts},
		}
		upstream := &openAIImagesUnsupportedSizeUpstream{rejectAllSizes: rejectAll}
		cfg := &config.Config{RunMode: config.RunModeSimple}
		gatewayService := service.NewOpenAIGatewayService(
			repo, nil, nil, nil, nil, nil, nil, cfg,
			nil, nil, nil, nil, nil, upstream,
			nil, nil, nil, nil, nil, nil, nil, nil,
		)
		billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
		t.Cleanup(billingService.Stop)
		handler := NewOpenAIGatewayHandler(
			gatewayService,
			service.NewConcurrencyService(nil),
			billingService,
			service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
			nil, nil, nil, nil, cfg,
		)
		handler.maxAccountSwitches = 3

		body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"draw a landscape","size":"1008x672"}`)
		req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
			ID:      99,
			GroupID: &groupID,
			Group:   &service.Group{ID: groupID, AllowImageGeneration: true},
			User:    &service.User{ID: 100},
		})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})
		handler.Images(c)
		return rec, upstream, repo
	}

	t.Run("fails over to official without cooling or disabling relay", func(t *testing.T) {
		rec, upstream, repo := run(t, false)
		require.Equal(t, []int64{251, 267}, upstream.accountIDs)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), "aW1hZ2U=")
		require.Empty(t, repo.tempUnschedCalls)
		require.Empty(t, repo.errorCalls)
	})

	t.Run("preserves 400 when all accounts reject unsupported size", func(t *testing.T) {
		rec, upstream, repo := run(t, true)
		require.Equal(t, []int64{251, 267}, upstream.accountIDs)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), "不支持的图片比例")
		require.Empty(t, repo.tempUnschedCalls)
		require.Empty(t, repo.errorCalls)
	})
}

type openAIImagesMatrixUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
	fn         func(accountID int64) (*http.Response, error)
}

func (u *openAIImagesMatrixUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	return u.fn(accountID)
}

func TestOpenAIGatewayHandlerImages_ReplaySafetyMatrix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(45)

	rainflow := service.Account{
		ID:          251,
		Name:        "free-rainflow",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Priority:    1,
		Credentials: map[string]any{
			"api_key":       "rf-key",
			"base_url":      "https://chatgpt.rainflow.foo/studio/v1",
			"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6"},
		},
	}
	official := service.Account{
		ID:          267,
		Name:        "official-api-key",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Priority:    2,
		Credentials: map[string]any{
			"api_key":       "sk-official",
			"base_url":      "https://api.openai.com/v1",
			"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
		},
	}
	sub := service.Account{
		ID:          249,
		Name:        "sub-relay-249",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Priority:    5,
		Credentials: map[string]any{
			"api_key":       "sk-sub-249",
			"base_url":      "https://sub249.internal.example/v1",
			"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
		},
	}

	run := func(t *testing.T, accounts []service.Account, fn func(int64) (*http.Response, error)) (*httptest.ResponseRecorder, []int64) {
		t.Helper()
		upstream := &openAIImagesMatrixUpstream{fn: fn}
		cfg := &config.Config{RunMode: config.RunModeSimple}
		gatewayService := service.NewOpenAIGatewayService(
			openAIImagesFailoverAccountRepo{accounts: accounts},
			nil, nil, nil, nil, nil, nil, cfg,
			nil, nil, nil, nil, nil, upstream,
			nil, nil, nil, nil, nil, nil, nil, nil,
		)
		billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
		t.Cleanup(billingService.Stop)
		handler := NewOpenAIGatewayHandler(
			gatewayService,
			service.NewConcurrencyService(nil),
			billingService,
			service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
			nil, nil, nil, nil, cfg,
		)
		handler.maxAccountSwitches = 5

		body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"draw a harbor","size":"1008x672"}`)
		req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
			ID:      99,
			GroupID: &groupID,
			Group:   &service.Group{ID: groupID, AllowImageGeneration: true},
			User:    &service.User{ID: 100},
		})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})
		handler.Images(c)
		return rec, upstream.accountIDs
	}

	okResp := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"created":1710000010,"data":[{"b64_json":"aW1hZ2U="}]}`)),
		}
	}

	noReplayCases := []struct {
		name     string
		accounts []service.Account
		fn       func(int64) (*http.Response, error)
		wantIDs  []int64
	}{
		{
			name:     "official mid-request EOF never replays",
			accounts: []service.Account{official, sub},
			fn:       func(int64) (*http.Response, error) { return nil, io.ErrUnexpectedEOF },
			wantIDs:  []int64{267},
		},
		{
			name:     "official HTML Error 502 never replays",
			accounts: []service.Account{official, sub},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader("<html><title>Error 502</title></html>"))}, nil
			},
			wantIDs: []int64{267},
		},
		{
			name:     "official empty 502 never replays",
			accounts: []service.Account{official, sub},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			},
			wantIDs: []int64{267},
		},
		{
			name:     "official 524 never replays",
			accounts: []service.Account{official, sub},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: 524, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader("<html>524</html>"))}, nil
			},
			wantIDs: []int64{267},
		},
		{
			name:     "official truncated oversized 502 never replays",
			accounts: []service.Account{official, sub},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 3*1024*1024)))}, nil
			},
			wantIDs: []int64{267},
		},
		{
			name:     "rainflow mixed Chinese content_filter with size text never replays",
			accounts: []service.Account{rainflow, official},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"content_filter","message":"内容审核拒绝：不支持的图片比例"}}`))}, nil
			},
			wantIDs: []int64{251},
		},
		{
			name:     "rainflow 502 with embedded result marker never replays",
			accounts: []service.Account{rainflow, official},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"aW1hZ2U="}]}`))}, nil
			},
			wantIDs: []int64{251},
		},
		{
			name:     "R3-01 official truncated oversized 429 never replays",
			accounts: []service.Account{official, sub},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(strings.Repeat("r", 3*1024*1024)))}, nil
			},
			wantIDs: []int64{267},
		},
		{
			name: "R3-01 oauth unknown SSE error never replays",
			accounts: []service.Account{
				{
					ID: 301, Name: "oauth-1", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
					Status: service.StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{"access_token": "tok-1"},
				},
				{
					ID: 302, Name: "oauth-2", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
					Status: service.StatusActive, Schedulable: true, Priority: 2,
					Credentials: map[string]any{"access_token": "tok-2"},
				},
			},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"error\",\"error\":{\"type\":\"mystery_error\",\"code\":\"unknown_glitch\",\"message\":\"something happened\"}}\n\n")),
				}, nil
			},
			wantIDs: []int64{301},
		},
		{
			name: "R3-01 oauth response.failed with output marker never replays",
			accounts: []service.Account{
				{
					ID: 303, Name: "oauth-3", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
					Status: service.StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{"access_token": "tok-3"},
				},
				{
					ID: 304, Name: "oauth-4", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
					Status: service.StatusActive, Schedulable: true, Priority: 2,
					Credentials: map[string]any{"access_token": "tok-4"},
				},
			},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_1\",\"output\":[{\"type\":\"image_generation_call\",\"id\":\"ig_1\"}],\"error\":{\"type\":\"server_error\",\"code\":\"server_error\",\"message\":\"late failure\"}}}\n\n")),
				}, nil
			},
			wantIDs: []int64{303},
		},
		{
			name:     "R3-03 top-level content_filter with unsupported size message never replays",
			accounts: []service.Account{rainflow, official},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":"content_filter","message":"unsupported image size"}`))}, nil
			},
			wantIDs: []int64{251},
		},
		{
			name:     "R3-03 Chinese policy refusal with param=size never replays",
			accounts: []service.Account{rainflow, official},
			fn: func(int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","param":"size","message":"内容政策拒绝：不支持此尺寸"}}`))}, nil
			},
			wantIDs: []int64{251},
		},
	}

	for _, tc := range noReplayCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, ids := run(t, tc.accounts, tc.fn)
			require.Equal(t, tc.wantIDs, ids)
			require.GreaterOrEqual(t, rec.Code, 400)
		})
	}

	t.Run("rainflow real 524 and HTML 502 failover cleanly to official 267", func(t *testing.T) {
		for _, code := range []int{524, http.StatusBadGateway} {
			rec, ids := run(t, []service.Account{rainflow, official}, func(accountID int64) (*http.Response, error) {
				if accountID == 251 {
					return &http.Response{
						StatusCode: code,
						Header:     http.Header{"Content-Type": []string{"text/html"}},
						Body:       io.NopCloser(strings.NewReader("<html><title>Error</title></html>")),
					}, nil
				}
				return okResp(), nil
			})
			require.Equal(t, []int64{251, 267}, ids)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "aW1hZ2U=")
		}
	})
}
