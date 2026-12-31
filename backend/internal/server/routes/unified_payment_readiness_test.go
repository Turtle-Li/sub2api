package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type unifiedReadinessFunc func(context.Context) (bool, unifiedpay.RuntimeStatus)

func (f unifiedReadinessFunc) UnifiedPaymentReadiness(ctx context.Context) (bool, unifiedpay.RuntimeStatus) {
	return f(ctx)
}

func TestUnifiedPaymentReadinessLoopbackOnly(t *testing.T) {
	const path = "/internal/unified-payment-readiness"
	r := gin.New()
	core, logs := observer.New(zap.InfoLevel)
	r.Use(middleware.Logger(), middleware.CORS(config.CORSConfig{}))
	calls := 0
	status := unifiedpay.RuntimeStatus{State: unifiedpay.RuntimeStateReady, WebhookKeyIDs: []string{"internal-only"}, AppliedDigest: "sensitive"}
	RegisterUnifiedPaymentReadiness(r, unifiedReadinessFunc(func(ctx context.Context) (bool, unifiedpay.RuntimeStatus) {
		calls++
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
		return status.State != unifiedpay.RuntimeStateDisabled, status
	}))
	request := func(method, remote, header string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = remote
		req = req.WithContext(logger.IntoContext(req.Context(), zap.New(core)))
		if header != "" {
			req.Header[header] = []string{""}
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	for _, remote := range []string{"127.0.0.1", "[::1]", "192.0.2.1:42", "localhost:80", "127.0.0.1:", "127.0.0.1:bogus", "127.0.0.1:65536", ""} {
		require.Equal(t, 404, request("GET", remote, "").Code)
	}
	for _, header := range []string{"X-Forwarded-For", "x-FoRwArDed-host", "X-Real-IP", "Forwarded", "CF-Connecting-IP", "True-Client-IP"} {
		require.Equal(t, 404, request("GET", "127.0.0.1:80", header).Code)
	}
	for _, method := range []string{http.MethodPost, http.MethodHead, http.MethodOptions, http.MethodDelete, http.MethodPut} {
		require.Equal(t, 404, request(method, "127.0.0.1:80", "").Code)
	}
	require.Zero(t, calls)
	for _, addr := range []string{"127.0.0.1:42", "[::1]:80"} {
		w := request("GET", addr, "")
		require.Equal(t, 200, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.JSONEq(t, `{"enabled":true,"ready":true,"state":"ready"}`, w.Body.String())
	}
	status.State, status.Reason = unifiedpay.RuntimeStateBindingMetadataMismatch, unifiedpay.ReasonBindingMetadataMismatch
	require.JSONEq(t, `{"enabled":true,"ready":false,"state":"binding_metadata_mismatch","reason":"binding_metadata_mismatch"}`, request("GET", "127.0.0.1:42", "").Body.String())
	status.State, status.Reason = unifiedpay.RuntimeStateDisabled, ""
	require.JSONEq(t, `{"enabled":false,"ready":false,"state":"disabled"}`, request("GET", "127.0.0.1:42", "").Body.String())
	require.Equal(t, 4, calls)
	require.Zero(t, logs.Len())
}
