package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestProvideForkWorkersPhases(t *testing.T) {
	empty := provideForkWorkers(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	require.Empty(t, empty.Steps(forkext.StageParallel))
	require.Empty(t, empty.Steps(forkext.StagePreInfra))
	registry := provideForkWorkers(&service.SubscriptionCacheInvalidationWorker{}, &service.ModelTraceService{},
		&service.OperationalAlerts{}, &service.MediaCloudService{}, &service.RewardsService{},
		&service.PaymentRefundReconciliationService{}, &service.ProxyTimezoneBackfillService{}, &service.PaymentMonthlyResetCardDeliveryService{}, &service.AffiliateSettlementService{},
		&service.InvoiceNotificationService{}, &repository.TeamBudgetAlertWorker{}, &service.FeishuPaymentIncidentService{},
		&service.PaidFallbackOpsService{}, &service.ChannelMonitorV3GroupProber{}, &service.MediaActivityRecorder{}, &service.VoiceUpstreamReaper{})
	names := func(stage forkext.StopStage) []string {
		var result []string
		for _, step := range registry.Steps(stage) {
			require.NotNil(t, step.Fn)
			result = append(result, step.Name)
		}
		return result
	}
	require.Equal(t, []string{"SubscriptionCacheInvalidationWorker", "ProxyTimezoneBackfillService", "MediaCloudService",
		"PaymentMonthlyResetCardDeliveryService", "AffiliateSettlementService", "PaymentRefundReconciliationService", "InvoiceNotificationService",
		"TeamBudgetAlertWorker", "OperationalAlerts", "FeishuPaymentIncidentService", "PaidFallbackOpsService",
		"ChannelMonitorV3GroupProber", "VoiceUpstreamReaper", "RewardsServiceLoops"}, names(forkext.StageParallel))
	require.Equal(t, []string{"ModelTraceService"}, names(forkext.StagePostIngress))
	require.Equal(t, []string{"MediaActivityRecorder", "RewardsCardDropSink"}, names(forkext.StagePreInfra))
}

func TestRedisInternalNonceStoreClaimIsScopedAndExpires(t *testing.T) {
	m := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: m.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	require.Nil(t, NewRedisInternalNonceStore(nil))
	store := NewRedisInternalNonceStore(rdb)
	const nonce = "abcdefghijklmnop"
	claim := func(name string, want bool) {
		t.Helper()
		got, err := store.Claim(t.Context(), name, nonce, 120*time.Second)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	claim("svc-1", true)
	claim("svc-1", false)
	claim("svc-2", true)
	require.Equal(t, 120*time.Second, m.TTL("sub2:internal:nonce:svc-1:"+nonce))
	m.FastForward(120 * time.Second)
	claim("svc-1", true)
}

func TestProvideInternalAuthHandlerAvoidsTypedNilInterfaces(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := ProvideInternalAuthHandler(nil, nil, nil, nil, nil)
	r := gin.New()
	r.POST("/internal/v1/auth/introspect", h.Introspect)
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/auth/introspect", strings.NewReader(`{"token":"tok"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	require.NotPanics(t, func() {
		r.ServeHTTP(w, req)
	})
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}
