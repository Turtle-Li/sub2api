package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTeamSubscriptionActionBodyContract(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"pool", `{"action":"topup_pool","pool_quota":"1.50000000","expected_cycle_id":123,"reason":"test","idempotency_key":"one"}`, true},
		{"explicit null unrelated field", `{"action":"topup_pool","pool_quota":"1","seat_count":null}`, false},
		{"unknown field", `{"action":"topup_pool","passthrough":true}`, false},
		{"cycle forbidden for subscription", `{"action":"seat_subscription","expected_cycle_id":null}`, false},
		{"amount must be a string", `{"action":"topup_pool","pool_quota":1}`, false},
		{"multiple objects", `{"action":"topup_pool"}{"action":"add_seats"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			_, ok := teamSubscriptionActionBody[service.TeamSubscriptionGrant](c, "action")
			require.Equal(t, tc.valid, ok)
			if !tc.valid {
				require.Equal(t, http.StatusBadRequest, w.Code)
				require.Contains(t, w.Body.String(), "TEAM_INVALID_INPUT")
			}
		})
	}
}

func TestTeamSubscriptionUsageIsMandatoryOnOverflow(t *testing.T) {
	pool := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{
		WorkerCount: 1, QueueSize: 1, TaskTimeout: time.Second, OverflowPolicy: config.UsageRecordOverflowPolicyDrop,
	})
	defer pool.Stop()
	started := make(chan struct{})
	unblock := make(chan struct{})
	defer close(unblock)
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, pool.Submit(func(context.Context) {
		close(started)
		<-unblock
	}))
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("usage worker never started")
	}
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, pool.Submit(func(context.Context) {}))
	h := &OpenAIGatewayHandler{usageRecordWorkerPool: pool}
	executed := false
	h.submitOpenAIUsageRecordTask(service.WithMandatoryTeamUsage(t.Context()), &service.OpenAIForwardResult{}, func(context.Context) {
		executed = true
	})
	require.True(t, executed, "a paid team turn must settle even with overflow policy drop")
}
